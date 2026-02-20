# rehersa-poc

POC: P2P voice call between two Go clients with minimal latency.

- **Signaling**: WebSocket server pairs two clients and relays SDP/ICE.
- **Media**: WebRTC (Pion) over UDP, Opus audio, STUN for NAT. No TURN in POC.
- **Audio**: PortAudio for mic capture and playback (default devices).

## Prerequisites

- Go 1.22+
- **pkg-config** (required for CGO to find PortAudio and libopus):
  - macOS: `brew install pkg-config`
  - Linux: `apt install pkg-config` or equivalent
- **PortAudio** (mic/speaker):
  - macOS: `brew install portaudio`
  - Linux: `apt install portaudio19-dev` or equivalent
- **libopus** (Opus codec, used by client via `gopkg.in/hraban/opus.v2`):
  - macOS: `brew install opus`
  - Linux: `apt install libopus-dev` or equivalent
- **opusfile** (optional dependency of hraban/opus; required on macOS for build):
  - macOS: `brew install opusfile`
  - Linux: `apt install libopusfile-dev` or equivalent

**macOS (Homebrew):** so that `pkg-config` finds the libraries, set before building:
```bash
export PKG_CONFIG_PATH="$(brew --prefix)/lib/pkgconfig"
```

If you get `Package 'portaudio-2.0' not found`, use the provided `.pc` file:
```bash
export PKG_CONFIG_PATH="$(pwd)/build:$(brew --prefix)/lib/pkgconfig"
```
If you get `'portaudio.h' file not found`, either run the build script (from repo root):
```bash
./scripts/build-client.sh
```
or pass CGO in one go:
```bash
CGO_CFLAGS="-I$(brew --prefix portaudio)/include" CGO_LDFLAGS="-L$(brew --prefix portaudio)/lib" go build -o rehersa-client ./cmd/client
```
(On Intel Macs, `brew --prefix portaudio` is usually `/usr/local/opt/portaudio`.)

## Build

```bash
go mod tidy
go build -o rehersa-server ./cmd/server
go build -o rehersa-client ./cmd/client
```

The client uses **CGO** (PortAudio, libopus). If you see `Package 'portaudio-2.0' not found` or `Package 'opusfile' not found`, install the missing libs and set `PKG_CONFIG_PATH` as above.

## Run

**Terminal 1 – signaling server**

```bash
./rehersa-server
# or: go run ./cmd/server
```

**Terminal 2 – first client**

```bash
./rehersa-client
# or: go run ./cmd/client
```

**Terminal 3 – second client**

```bash
./rehersa-client
```

When both clients are connected, they are paired: each hears the other’s microphone with low latency (direct P2P when possible).

## Options

- Client: `-server ws://host:port/ws` (default: `ws://localhost:8080/ws`)

## Layout

- `cmd/server` – WebSocket signaling server (pairs two clients, relays JSON: offer/answer/ICE).
- `cmd/client` – Go WebRTC client: mic → Opus → WebRTC → peer; peer track → Opus decode → playback.
- `internal/signaling` – shared signaling types and server logic.

## Latency

- Opus frame: 20 ms (configurable in client).
- Media path: P2P when STUN succeeds; no media through the server.
