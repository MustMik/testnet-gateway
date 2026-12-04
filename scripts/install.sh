#!/usr/bin/env bash
# Installs Testnet Gateway for the current user (no sudo):
#   ~/.local/bin/testnet-gateway, ~/.local/bin/testnet-gatewayd,
#   launcher entry and icon in ~/.local/share.
set -euo pipefail

cd "$(dirname "$0")/.."
BIN_DIR="$HOME/.local/bin"
APP_DIR="${XDG_DATA_HOME:-$HOME/.local/share}/applications"
ICON_DIR="${XDG_DATA_HOME:-$HOME/.local/share}/icons/hicolor/scalable/apps"
AUTOSTART="${XDG_CONFIG_HOME:-$HOME/.config}/autostart/testnet-gateway.desktop"

if [[ "${1:-}" == "--uninstall" ]]; then
  pkill -f "$BIN_DIR/testnet-gateway" 2>/dev/null || true
  rm -f "$BIN_DIR/testnet-gateway" "$BIN_DIR/testnet-gatewayd" \
        "$APP_DIR/testnet-gateway.desktop" "$ICON_DIR/testnet-gateway.svg" "$AUTOSTART"
  echo "Removed. Config is kept in ${XDG_CONFIG_HOME:-$HOME/.config}/testnet-gateway/"
  exit 0
fi

for f in bin/testnet-gateway bin/testnet-gatewayd; do
  [[ -x "$f" ]] || { echo "$f not found: run scripts/build.sh first" >&2; exit 1; }
done

mkdir -p "$BIN_DIR" "$APP_DIR" "$ICON_DIR"
install -m 0755 bin/testnet-gateway bin/testnet-gatewayd "$BIN_DIR/"
install -m 0644 internal/ui/assets/icon.svg "$ICON_DIR/testnet-gateway.svg"

cat > "$APP_DIR/testnet-gateway.desktop" <<EOF
[Desktop Entry]
Type=Application
Name=Testnet Gateway
Comment=Local ports that act as testnet nodes (BTC, LTC, BCH, TRX, DOGE, XRP, EOS, BSC, EGLD, ARB, SOL, TON)
Exec="$BIN_DIR/testnet-gateway"
Icon=testnet-gateway
Terminal=false
Categories=Development;
StartupWMClass=Testnet Gateway
EOF

# Keep an existing autostart entry pointing to the installed binary.
if [[ -f "$AUTOSTART" ]]; then
  sed -i "s|^Exec=.*|Exec=\"$BIN_DIR/testnet-gateway\" --hidden|" "$AUTOSTART"
fi

update-desktop-database "$APP_DIR" >/dev/null 2>&1 || true
gtk-update-icon-cache -q "${ICON_DIR%/scalable/apps}" >/dev/null 2>&1 || true
echo "Installed to $BIN_DIR. Launch 'Testnet Gateway' from the app menu."
