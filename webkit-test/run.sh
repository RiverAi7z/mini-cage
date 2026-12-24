#!/bin/sh
# Build the WebKit login test app and open it.
set -eu
cd "$(dirname "$0")"
APP=build/WebKitLoginTest.app
mkdir -p "$APP/Contents/MacOS"
swiftc -O main.swift -o "$APP/Contents/MacOS/WebKitLoginTest"
cat > "$APP/Contents/Info.plist" <<'EOF'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleExecutable</key><string>WebKitLoginTest</string>
<key>CFBundleIdentifier</key><string>local.minicage.webkit-login-test</string>
<key>CFBundleName</key><string>WebKit 登录测试</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>LSMinimumSystemVersion</key><string>14.0</string>
<key>NSHighResolutionCapable</key><true/>
</dict></plist>
EOF
codesign -s - -f "$APP"
open "$APP"
