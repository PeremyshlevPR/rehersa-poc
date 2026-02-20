package signaling

import (
	"log"
	"sync"

	"github.com/gorilla/websocket"
)

// Message types for SDP and ICE exchange.
const (
	TypeOffer  = "offer"
	TypeAnswer = "answer"
	TypeICE    = "ice"
	TypeRole   = "role"
)

// Message is a signaling message (offer, answer, ICE candidate, or role).
type Message struct {
	Type      string `json:"type"`
	SDP       string `json:"sdp,omitempty"`
	Candidate string `json:"candidate,omitempty"`
	Role      string `json:"role,omitempty"` // "offerer" or "answerer"
}

// Server pairs two WebSocket clients and relays all messages between them.
type Server struct {
	mu      sync.Mutex
	clients []*websocket.Conn
}

// NewServer returns a new signaling server.
func NewServer() *Server {
	return &Server{clients: make([]*websocket.Conn, 0, 2)}
}

// Handle adds a client. When two clients are connected, messages are relayed between them.
func (s *Server) Handle(conn *websocket.Conn) {
	s.mu.Lock()
	if len(s.clients) >= 2 {
		s.mu.Unlock()
		conn.Close()
		return
	}
	peer := (*websocket.Conn)(nil)
	if len(s.clients) == 1 {
		peer = s.clients[0]
	}
	s.clients = append(s.clients, conn)
	s.mu.Unlock()

	if peer != nil {
		log.Println("two clients connected, pairing")
		// First client = answerer, second = offerer (so only one sends offer).
		_ = peer.WriteJSON(Message{Type: TypeRole, Role: "answerer"})
		_ = conn.WriteJSON(Message{Type: TypeRole, Role: "offerer"})
	}

	defer func() {
		s.mu.Lock()
		for i, c := range s.clients {
			if c == conn {
				s.clients = append(s.clients[:i], s.clients[i+1:]...)
				break
			}
		}
		s.mu.Unlock()
		conn.Close()
	}()

	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		s.mu.Lock()
		for _, c := range s.clients {
			if c != conn && c != nil {
				if err := c.WriteMessage(websocket.TextMessage, data); err != nil {
					_ = c.Close()
				}
				break
			}
		}
		s.mu.Unlock()
	}
}
