#!/bin/sh
# Builds what a release carries, in build/darwin-arm64: the disk image for a
# first install, and the signed update archive with its manifest, which
# installed copies update themselves from. All of them are uploaded.
set -eu
cd "$(dirname "$0")"
# Installed copies accept updates signed with this key only: losing it strands
# them, so keep a copy somewhere safe. It is not in the repository.
KEY=${CAGE_UPDATE_KEY:-"$HOME/Library/Application Support/mygo/update-keys/cage/mygo-update.key"}
[ -r "$KEY" ] || { echo "no update key at $KEY" >&2; exit 1; }
./build.sh
. .tools/env
MYGO_UPDATER_PRIVATE_KEY="$(cat "$KEY")" go run github.com/egoist/mygo/cmd/mygo build -platform darwin/arm64
