#!/usr/bin/env bash
# Builds dist/testnet-gateway_<version>_amd64.deb.
#   scripts/package-deb.sh            build binaries in Docker, then package
#   scripts/package-deb.sh --no-build package existing bin/
# Install: sudo apt install ./dist/testnet-gateway_<version>_amd64.deb
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${VERSION:-$(sed -n 's/^var Version = "\(.*\)"/\1/p' internal/version/version.go)}"
ARCH=amd64
PKG=testnet-gateway
OUT="dist/${PKG}_${VERSION}_${ARCH}.deb"
# Optional package metadata, e.g.:
#   MAINTAINER="Name <email>" HOMEPAGE="https://github.com/<user>/testnet-gateway" scripts/package-deb.sh
MAINTAINER="${MAINTAINER:-Mikhail Redkin}"
HOMEPAGE="${HOMEPAGE:-}"

if [[ "${1:-}" != "--no-build" ]]; then
  VERSION="$VERSION" scripts/build.sh docker >/dev/null
fi
for f in bin/testnet-gateway bin/testnet-gatewayd; do
  [[ -x "$f" ]] || { echo "$f not found" >&2; exit 1; }
done

ROOT="$(mktemp -d)"
trap 'rm -rf "$ROOT"' EXIT
chmod 0755 "$ROOT"

install -Dm0755 bin/testnet-gateway                 "$ROOT/usr/bin/testnet-gateway"
install -Dm0755 bin/testnet-gatewayd                "$ROOT/usr/bin/testnet-gatewayd"
install -Dm0644 packaging/testnet-gateway.desktop   "$ROOT/usr/share/applications/testnet-gateway.desktop"
install -Dm0644 packaging/testnet-gateway.metainfo.xml "$ROOT/usr/share/metainfo/testnet-gateway.metainfo.xml"
if [[ -n "$HOMEPAGE" ]]; then
  sed -i "s|  <launchable|  <url type=\"homepage\">$HOMEPAGE</url>\n  <launchable|" "$ROOT/usr/share/metainfo/testnet-gateway.metainfo.xml"
fi
install -Dm0644 internal/ui/assets/icon.svg         "$ROOT/usr/share/icons/hicolor/scalable/apps/testnet-gateway.svg"
install -Dm0644 LICENSE                             "$ROOT/usr/share/doc/$PKG/copyright"
install -Dm0644 README.md                           "$ROOT/usr/share/doc/$PKG/README.md"

mkdir -p "$ROOT/DEBIAN"
SIZE_KB="$(du -sk --exclude=DEBIAN "$ROOT" | cut -f1)"
cat > "$ROOT/DEBIAN/control" <<EOF
Package: $PKG
Version: $VERSION
Section: net
Priority: optional
Architecture: $ARCH
Installed-Size: $SIZE_KB
Depends: libc6 (>= 2.38), libgl1, libwayland-client0, libx11-6, libxcursor1, libxrandr2, libxinerama1, libxi6, libxxf86vm1, libxkbcommon0
Recommends: gnome-shell-extension-appindicator
Maintainer: $MAINTAINER
${HOMEPAGE:+Homepage: $HOMEPAGE
}Description: Local testnet nodes for 16 blockchains without syncing
 Each local port acts as a testnet node: Bitcoin Core compatible RPC for
 BTC (testnet3, testnet4, signet), plus Litecoin, Bitcoin Cash, Dogecoin,
 Ethereum, Tron, Ripple, EOS, BNB Smart Chain, Polygon, MultiversX,
 Arbitrum, Hyperliquid, Solana, TON and Cardano (Rosetta API).
 Data comes from public indexers and RPC endpoints, so nothing is synced
 and no disk space is used. Desktop app with tray icon and mini panel,
 plus the headless testnet-gatewayd daemon.
EOF

# Stop running instances when the package is removed (an upgrade keeps them running).
cat > "$ROOT/DEBIAN/prerm" <<'EOF'
#!/bin/sh
set -e
if [ "$1" = "remove" ]; then
  # Match the full command line: this script's own name also starts with "testnet-gateway".
  pkill -f '^(/usr/bin/)?testnet-gatewayd?( |$)' 2>/dev/null || true
fi
exit 0
EOF
chmod 0755 "$ROOT/DEBIAN/prerm"

mkdir -p dist
dpkg-deb --root-owner-group -Zxz --build "$ROOT" "$OUT" >/dev/null
echo "Built $OUT ($(du -h "$OUT" | cut -f1))"
echo "Install:   sudo apt install ./$OUT"
echo "Uninstall: sudo apt remove $PKG"
