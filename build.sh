#!/bin/sh
# Builds build/darwin-arm64/Cage.app (Apple Silicon only) with MyGo.
set -eu
cd "$(dirname "$0")"
. .tools/env
MIHOMO=v1.19.35
CORE=.tools/dl/mihomo/mihomo-darwin-arm64-$MIHOMO
if [ ! -x "$CORE" ]; then
  mkdir -p .tools/dl/mihomo
  curl -fsSL -o "$CORE.gz" "https://github.com/MetaCubeX/mihomo/releases/download/$MIHOMO/mihomo-darwin-arm64-$MIHOMO.gz"
  echo "82964a173f0c8741e22cf361dd9b78da1e8840c02ec0a1af6b5aa849a684aed7  $CORE.gz" | shasum -a 256 -c -
  gunzip -f "$CORE.gz"
  chmod +x "$CORE"
fi
mkdir -p resources/bin resources/CageVM.app/Contents/MacOS build
cp "$CORE" resources/bin/mihomo

# Without a target it would need the macOS it was built on.
swiftc -O -target arm64-apple-macos14.0 vm/main.swift -o resources/CageVM.app/Contents/MacOS/CageVM
cat > resources/CageVM.app/Contents/Info.plist <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleExecutable</key><string>CageVM</string>
<key>CFBundleIdentifier</key><string>local.minicage.cage.vm</string>
<key>CFBundleName</key><string>Cage</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleIconFile</key><string>icon</string>
<key>LSMinimumSystemVersion</key><string>14.0</string>
<key>LSUIElement</key><true/>
<key>NSHighResolutionCapable</key><true/>
</dict></plist>
PLIST
cat > build/vm.entitlements <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>com.apple.security.virtualization</key><true/></dict></plist>
PLIST
[ -f resources/icon.png ] || swift tools/icon.swift resources/icon.png
if [ ! -f build/icon.icns ]; then
  mkdir -p build/icon.iconset
  for s in 16 32 128 256 512; do
    sips -z $s $s resources/icon.png --out build/icon.iconset/icon_${s}x${s}.png >/dev/null
    sips -z $((s * 2)) $((s * 2)) resources/icon.png --out build/icon.iconset/icon_${s}x${s}@2x.png >/dev/null
  done
  iconutil -c icns build/icon.iconset -o build/icon.icns
fi
mkdir -p resources/CageVM.app/Contents/Resources
cp build/icon.icns resources/CageVM.app/Contents/Resources/icon.icns
codesign -s - -f --entitlements build/vm.entitlements resources/CageVM.app

go test . ./internal/...
go run github.com/egoist/mygo/cmd/mygo build -platform darwin/arm64 -skip-dmg
