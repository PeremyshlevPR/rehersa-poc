// P2P voice client: connects to signaling server, exchanges SDP/ICE, streams mic to peer and plays peer audio.
// Run: go run ./cmd/client
// Requires: signaling server running (cmd/server), PortAudio installed (e.g. brew install portaudio).
package main

import (
	"encoding/json"
	"flag"
	"log"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/gordonklaus/portaudio"
	"github.com/gorilla/websocket"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v3"
	opus "gopkg.in/hraban/opus.v2"
)

const (
	sampleRate      = 48000
	channels        = 1
	frameMs         = 20
	samplesPerFrame = sampleRate * frameMs / 1000 // 960
)

func main() {
	serverAddr := flag.String("server", "ws://localhost:8080/ws", "signaling server URL")
	flag.Parse()

	if err := portaudio.Initialize(); err != nil {
		log.Fatalf("portaudio init: %v", err)
	}
	defer portaudio.Terminate()

	conn, _, err := websocket.DefaultDialer.Dial(*serverAddr, nil)
	if err != nil {
		log.Fatalf("dial signaling: %v", err)
	}
	defer conn.Close()
	log.Println("connected to signaling server")

	config := webrtc.Configuration{
		ICEServers: []webrtc.ICEServer{{URLs: []string{"stun:stun.l.google.com:19302"}}},
	}
	peerConnection, err := webrtc.NewPeerConnection(config)
	if err != nil {
		log.Fatalf("NewPeerConnection: %v", err)
	}
	defer peerConnection.Close()

	// Track for sending: captures payload type in Bind, then we write RTP from mic.
	track := newOpusTrack()
	_, err = peerConnection.AddTrack(track)
	if err != nil {
		log.Fatalf("AddTrack: %v", err)
	}

	// Playback buffer: receive thread writes PCM, playback callback reads.
	var playBuf ringBuffer
	playBuf.init(sampleRate * 3) // 3 seconds headroom to smooth jitter

	peerConnection.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		log.Println("remote track received")
		go receiveAndPlay(track, &playBuf)
	})

	peerConnection.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		log.Println("connection state:", s)
	})

	// Start mic capture and send (waits for track to be bound).
	go sendFromMic(track)

	// Start playback from buffer (callback fills out from ring buffer).
	// Larger buffer = fewer callbacks, less chance of underrun crackling.
	framesPerBuffer := 2048
	playStream, err := portaudio.OpenDefaultStream(0, channels, float64(sampleRate), framesPerBuffer, func(_, out []float32) {
		playBuf.read(out)
	})
	if err != nil {
		log.Fatalf("open playback stream: %v", err)
	}
	defer playStream.Close()
	if err := playStream.Start(); err != nil {
		log.Fatalf("start playback: %v", err)
	}
	defer playStream.Stop()

	// Offer is sent only by the peer that receives role "offerer" (second to connect).

	// ICE: gather and send candidates.
	peerConnection.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			return
		}
		sendSignal(conn, signalMsg{Type: "ice", Candidate: c.ToJSON().Candidate})
	})

	// Read signaling: answer + ICE.
	go readSignaling(conn, peerConnection)

	log.Println("waiting for peer (start a second client). Press Ctrl+C to exit.")
	<-waitInterrupt()
	log.Println("exiting")
}

func waitInterrupt() <-chan struct{} {
	ch := make(chan struct{})
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sig
		close(ch)
	}()
	return ch
}

type signalMsg struct {
	Type      string `json:"type"`
	SDP       string `json:"sdp,omitempty"`
	Candidate string `json:"candidate,omitempty"`
	Role      string `json:"role,omitempty"`
}

func sendSignal(conn *websocket.Conn, msg signalMsg) {
	_ = conn.WriteJSON(msg)
}

func readSignaling(conn *websocket.Conn, pc *webrtc.PeerConnection) {
	var pendingICE []string
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var msg signalMsg
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		switch msg.Type {
		case "role":
			if msg.Role == "offerer" {
				offer, err := pc.CreateOffer(nil)
				if err != nil {
					log.Printf("CreateOffer: %v", err)
					continue
				}
				if err := pc.SetLocalDescription(offer); err != nil {
					log.Printf("SetLocalDescription: %v", err)
					continue
				}
				sendSignal(conn, signalMsg{Type: "offer", SDP: offer.SDP})
				log.Println("sent offer (offerer)")
			}
		case "offer":
			// Answerer receives offer (we have no local description yet).
			if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: msg.SDP}); err != nil {
				log.Printf("SetRemoteDescription(offer): %v", err)
				continue
			}
			answer, err := pc.CreateAnswer(nil)
			if err != nil {
				log.Printf("CreateAnswer: %v", err)
				continue
			}
			if err := pc.SetLocalDescription(answer); err != nil {
				log.Printf("SetLocalDescription(answer): %v", err)
				continue
			}
			sendSignal(conn, signalMsg{Type: "answer", SDP: answer.SDP})
			for _, c := range pendingICE {
				_ = pc.AddICECandidate(webrtc.ICECandidateInit{Candidate: c})
			}
			pendingICE = nil
			log.Println("received offer, sent answer")
		case "answer":
			if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: msg.SDP}); err != nil {
				log.Printf("SetRemoteDescription: %v", err)
				continue
			}
			for _, c := range pendingICE {
				_ = pc.AddICECandidate(webrtc.ICECandidateInit{Candidate: c})
			}
			pendingICE = nil
			log.Println("received answer, connection should establish")
		case "ice":
			if pc.RemoteDescription() != nil {
				if err := pc.AddICECandidate(webrtc.ICECandidateInit{Candidate: msg.Candidate}); err != nil {
					log.Printf("AddICECandidate: %v", err)
				}
			} else {
				pendingICE = append(pendingICE, msg.Candidate)
			}
		}
	}
}

// opusTrack wraps TrackLocalStaticRTP to capture the RTP writer + payload type in Bind.
type opusTrack struct {
	*webrtc.TrackLocalStaticRTP
	writerChan chan writeStreamPayload
}

type writeStreamPayload struct {
	writer      webrtc.TrackLocalWriter
	payloadType uint8
	ssrc        uint32
}

func newOpusTrack() *opusTrack {
	track, err := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus}, "audio", "rehersa")
	if err != nil {
		panic(err)
	}
	return &opusTrack{TrackLocalStaticRTP: track, writerChan: make(chan writeStreamPayload, 1)}
}

func (t *opusTrack) Bind(ctx webrtc.TrackLocalContext) (webrtc.RTPCodecParameters, error) {
	params, err := t.TrackLocalStaticRTP.Bind(ctx)
	if err != nil {
		return params, err
	}
	pt := uint8(params.PayloadType)
	select {
	case t.writerChan <- writeStreamPayload{writer: ctx.WriteStream(), payloadType: pt, ssrc: uint32(ctx.SSRC())}:
	default:
	}
	return params, nil
}

func (t *opusTrack) Unbind(ctx webrtc.TrackLocalContext) error {
	return t.TrackLocalStaticRTP.Unbind(ctx)
}

func sendFromMic(track *opusTrack) {
	ws, ok := <-track.writerChan
	if !ok {
		return
	}
	writer, payloadType, ssrc := ws.writer, ws.payloadType, ws.ssrc

	enc, err := opus.NewEncoder(sampleRate, channels, opus.Application(2048)) // 2048 = OPUS_APPLICATION_VOIP
	if err != nil {
		log.Printf("opus encoder: %v", err)
		return
	}

	inBuf := make([]int16, samplesPerFrame)
	encBuf := make([]byte, 1000)
	var seq uint16
	ts := uint32(0)
	stream, err := portaudio.OpenDefaultStream(1, 0, float64(sampleRate), samplesPerFrame, func(in []float32, _ []float32) {
		for i := range in {
			if i < len(inBuf) {
				inBuf[i] = int16(in[i] * 32767)
			}
		}
		n, err := enc.Encode(inBuf, encBuf)
		if err != nil {
			return
		}
		ts += samplesPerFrame
		hdr := &rtp.Header{
			Version:        2,
			PayloadType:    payloadType,
			SequenceNumber: seq,
			Timestamp:      ts,
			SSRC:           ssrc,
		}
		seq++
		_, _ = writer.WriteRTP(hdr, encBuf[:n])
	})
	if err != nil {
		log.Printf("open mic: %v", err)
		return
	}
	defer stream.Close()
	if err := stream.Start(); err != nil {
		log.Printf("start mic: %v", err)
		return
	}
	defer stream.Stop()
	select {}
}

func receiveAndPlay(track *webrtc.TrackRemote, playBuf *ringBuffer) {
	dec, err := opus.NewDecoder(sampleRate, channels)
	if err != nil {
		log.Printf("opus decoder: %v", err)
		return
	}
	outBuf := make([]int16, 4096)
	buf := make([]byte, 1500)
	for {
		n, _, err := track.Read(buf)
		if err != nil {
			return
		}
		pkt := &rtp.Packet{}
		if err := pkt.Unmarshal(buf[:n]); err != nil {
			continue
		}
		nSamples, err := dec.Decode(pkt.Payload, outBuf)
		if err != nil {
			continue
		}
		playBuf.writeSamples(outBuf[:nSamples])
	}
}

// ringBuffer: int16 PCM, single producer (receive), single consumer (playback callback).
type ringBuffer struct {
	mu      sync.Mutex
	buf     []int16
	writeAt int
	readAt  int
	bufSize int
}

func (r *ringBuffer) init(size int) {
	r.buf = make([]int16, size)
	r.bufSize = size
}

func (r *ringBuffer) write(s int16) {
	r.mu.Lock()
	r.buf[r.writeAt] = s
	r.writeAt = (r.writeAt + 1) % r.bufSize
	if r.writeAt == r.readAt {
		r.readAt = (r.readAt + 1) % r.bufSize
	}
	r.mu.Unlock()
}

// writeSamples writes a batch under one lock (reduces contention with playback callback).
func (r *ringBuffer) writeSamples(samples []int16) {
	if len(samples) == 0 {
		return
	}
	r.mu.Lock()
	for _, s := range samples {
		r.buf[r.writeAt] = s
		r.writeAt = (r.writeAt + 1) % r.bufSize
		if r.writeAt == r.readAt {
			r.readAt = (r.readAt + 1) % r.bufSize
		}
	}
	r.mu.Unlock()
}

// read fills out with samples from the ring buffer. On underrun fills the rest with silence
// so PortAudio never plays garbage (which causes crackling).
func (r *ringBuffer) read(out []float32) int {
	r.mu.Lock()
	n := 0
	for n < len(out) && r.readAt != r.writeAt {
		out[n] = float32(r.buf[r.readAt]) / 32768
		r.readAt = (r.readAt + 1) % r.bufSize
		n++
	}
	r.mu.Unlock()
	// Fill the rest with silence to avoid crackling from uninitialized data
	for i := n; i < len(out); i++ {
		out[i] = 0
	}
	return n
}
