#!/bin/sh
# Build the prototype, install the guest on first run, then open the window.
#   sh run.sh            Retina (sharp)
#   sh run.sh --scale 1  half resolution (lighter on the CPU)
set -eu
cd "$(dirname "$0")"
DATA="$PWD/data"
APP="$PWD/build/CageBrowser.app"
BIN="$APP/Contents/MacOS/CageBrowser"
IMAGES=https://cloud.debian.org/images/cloud/trixie/latest
TAR=debian-13-generic-arm64.tar.xz

mkdir -p "$APP/Contents/MacOS" "$DATA/img" "$DATA/ctl" "$DATA/share" "$DATA/seed"
chmod 700 "$DATA"
chmod 777 "$DATA/ctl" "$DATA/share" # the guest user has a different uid

swiftc -O main.swift -o "$BIN"
cat > "$APP/Contents/Info.plist" <<'EOF'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleExecutable</key><string>CageBrowser</string>
<key>CFBundleIdentifier</key><string>local.minicage.browser-prototype</string>
<key>CFBundleName</key><string>Cage 浏览器</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>LSMinimumSystemVersion</key><string>14.0</string>
<key>NSHighResolutionCapable</key><true/>
</dict></plist>
EOF
cat > build/entitlements.plist <<'EOF'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>com.apple.security.virtualization</key><true/></dict></plist>
EOF
codesign -s - -f --entitlements build/entitlements.plist "$APP"

if [ ! -e "$DATA/ctl/installed" ]; then
  if [ ! -e "$DATA/img/$TAR" ]; then
    curl -fL --retry 3 -o "$DATA/img/$TAR" "$IMAGES/$TAR"
    curl -fsSL -o "$DATA/img/SHA512SUMS" "$IMAGES/SHA512SUMS"
  fi
  (cd "$DATA/img" && grep " $TAR\$" SHA512SUMS | shasum -a 512 -c - && tar -xf "$TAR")
  mv "$DATA/img/disk.raw" "$DATA/disk.raw"
  truncate -s 20G "$DATA/disk.raw"
  rm -f "$DATA/efi.vars" "$DATA/ctl/FAILED"
  cp user-data "$DATA/seed/user-data"
  printf 'instance-id: cage-browser-%s\n' "$(date +%s)" > "$DATA/seed/meta-data"
  rm -f "$DATA/seed.iso"
  hdiutil makehybrid -quiet -iso -joliet -default-volume-name cidata -o "$DATA/seed.iso" "$DATA/seed"
  echo 'installing the guest system (first run only)'
  "$BIN" --data "$DATA" --install
  if [ ! -e "$DATA/ctl/installed" ]; then
    echo "install failed, see $DATA/ctl/setup.log" >&2
    exit 1
  fi
fi

cp session.sh region.py "$DATA/ctl/"
open -n "$APP" --args --data "$DATA" "$@"
