#!/usr/bin/env bash
# Build a local macOS application bundle and archive on macOS.
set -euo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
bundle="$tmp/FlexiBuckets Backup.app"
mkdir -p "$bundle/Contents/MacOS" "$bundle/Contents/Resources" "$tmp/AppIcon.iconset" "$root/desktop/build"
cp "$root/desktop/packaging/Info.plist" "$bundle/Contents/Info.plist"
for size in 16 32 128 256 512; do
  sips -z "$size" "$size" "$root/desktop/packaging/icon.png" --out "$tmp/AppIcon.iconset/icon_${size}x${size}.png" >/dev/null
  doubled=$((size * 2))
  sips -z "$doubled" "$doubled" "$root/desktop/packaging/icon.png" --out "$tmp/AppIcon.iconset/icon_${size}x${size}@2x.png" >/dev/null
done
iconutil -c icns "$tmp/AppIcon.iconset" -o "$bundle/Contents/Resources/AppIcon.icns"
(cd "$root/desktop" && go build -tags production -o "$bundle/Contents/MacOS/flexibuckets-backup" .)
ditto -c -k --sequesterRsrc --keepParent "$bundle" "$root/desktop/build/flexibuckets-backup-macos.zip"
