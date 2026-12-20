#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

GO_BIN="${GO_BIN:-}"
if [[ -z "$GO_BIN" ]]; then
  if [[ -x /usr/local/go/bin/go ]]; then
    GO_BIN=/usr/local/go/bin/go
  else
    GO_BIN="$(command -v go)"
  fi
fi

mkdir -p bin

echo "==> Using Go: $("$GO_BIN" version)"
echo "==> Running unit & loopback integration tests..."
"$GO_BIN" test -v ./...

echo "==> Building Ubuntu / Linux (amd64) -> bin/netpulse"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 "$GO_BIN" build -trimpath -ldflags="-s -w" -o bin/netpulse .

echo "==> Building Windows PowerShell (amd64) -> bin/netpulse.exe"
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 "$GO_BIN" build -trimpath -ldflags="-s -w" -o bin/netpulse.exe .

if [[ "${BUILD_ARM64:-0}" == "1" ]]; then
  echo "==> Building Linux (arm64) -> bin/netpulse-linux-arm64"
  CGO_ENABLED=0 GOOS=linux GOARCH=arm64 "$GO_BIN" build -trimpath -ldflags="-s -w" -o bin/netpulse-linux-arm64 .
  echo "==> Building Windows (arm64) -> bin/netpulse-windows-arm64.exe"
  CGO_ENABLED=0 GOOS=windows GOARCH=arm64 "$GO_BIN" build -trimpath -ldflags="-s -w" -o bin/netpulse-windows-arm64.exe .
fi

echo
echo "Build complete!"
ls -lh bin/
