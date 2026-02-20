#!/bin/bash
# Build rehersa-client with CGO flags for Homebrew's PortAudio and opus.
# Run from repo root: ./scripts/build-client.sh

set -e
cd "$(dirname "$0")/.."

PORTAUDIO_PREFIX="${PORTAUDIO_PREFIX:-$(brew --prefix portaudio 2>/dev/null)}"
if [[ -z "$PORTAUDIO_PREFIX" || ! -d "$PORTAUDIO_PREFIX/include" ]]; then
  echo "PortAudio not found. Install with: brew install portaudio"
  exit 1
fi

export PKG_CONFIG_PATH="${PWD}/build:$(brew --prefix 2>/dev/null)/lib/pkgconfig"
export CGO_CFLAGS="-I${PORTAUDIO_PREFIX}/include"
export CGO_LDFLAGS="-L${PORTAUDIO_PREFIX}/lib"

go build -o rehersa-client ./cmd/client
echo "Built: ./rehersa-client"
