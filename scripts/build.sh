#!/usr/bin/env bash
# Build helper (no make needed).
#   scripts/build.sh docker   GUI inside an Ubuntu 24.04 container + daemon (no sudo on the host)
#   scripts/build.sh host     GUI + daemon on the host (needs: sudo apt install gcc libgl1-mesa-dev xorg-dev libwayland-dev libxkbcommon-dev wayland-protocols)
#   scripts/build.sh daemon   headless binary only (no cgo)
#   scripts/build.sh vet      go vet for the non-GUI packages
set -euo pipefail
cd "$(dirname "$0")/.."

GO="$(command -v go || echo "$HOME/.local/go/bin/go")"
VERSION="${VERSION:-$(sed -n 's/^var Version = "\(.*\)"/\1/p' internal/version/version.go)}"
LDFLAGS="-s -w -X testnet-gateway/internal/version.Version=$VERSION"
IMAGE=testnet-gateway-build

daemon() { CGO_ENABLED=0 "$GO" build -ldflags "$LDFLAGS" -o bin/testnet-gatewayd ./cmd/testnet-gatewayd; }
gui_host() { "$GO" build -ldflags "$LDFLAGS" -o bin/testnet-gateway ./cmd/testnet-gateway; }
gui_docker() {
  docker build -q -t "$IMAGE" build >/dev/null
  mkdir -p "$("$GO" env GOMODCACHE)" "$("$GO" env GOCACHE)"
  docker run --rm -u "$(id -u):$(id -g)" \
    -v "$("$GO" env GOROOT)":/usr/local/go:ro \
    -v "$("$GO" env GOMODCACHE)":/gomod \
    -v "$("$GO" env GOCACHE)":/gocache \
    -v "$PWD":/src -w /src \
    -e HOME=/tmp -e GOMODCACHE=/gomod -e GOCACHE=/gocache -e GOTOOLCHAIN=local \
    "$IMAGE" /usr/local/go/bin/go build -ldflags "$LDFLAGS" -o bin/testnet-gateway ./cmd/testnet-gateway
}
vet() {
  CGO_ENABLED=0 "$GO" vet ./internal/btc/... ./internal/cardano/... ./internal/i18n/... ./internal/update/... ./internal/version/... ./internal/chains/... ./internal/config/... ./internal/gateway/... \
    ./internal/proxy/... ./internal/reqlog/... ./internal/upstream/... ./cmd/testnet-gatewayd/
}

case "${1:-docker}" in
  docker) daemon; gui_docker ;;
  host)   daemon; gui_host ;;
  daemon) daemon ;;
  vet)    vet ;;
  *) echo "usage: $0 [docker|host|daemon|vet]" >&2; exit 2 ;;
esac
ls -la bin
