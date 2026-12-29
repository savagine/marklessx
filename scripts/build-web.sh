#!/bin/sh
# Builds the static site (web interface plus WebAssembly engine) into dist/web.
set -eu
cd "$(dirname "$0")/.."
version=${VERSION:-dev}
rm -rf dist/web
mkdir -p dist/web
cp -r internal/webui/static/* dist/web/
cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" dist/web/
GOOS=js GOARCH=wasm go build -trimpath -ldflags "-s -w -X github.com/savagine/marklessx.Version=$version" -o dist/web/marklessx.wasm ./cmd/wasm
sed "s/__VERSION__/$version/" internal/webui/static/sw.js > dist/web/sw.js
