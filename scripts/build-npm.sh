#!/bin/sh
# Assembles the npm package into dist/npm.
set -eu
cd "$(dirname "$0")/.."
version=${VERSION:-0.0.0-dev}
version=${version#v}
rm -rf dist/npm
mkdir -p dist/npm
cp npm/index.js npm/index.d.ts npm/README.md LICENSE dist/npm/
cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" dist/npm/wasm_exec.js
cp npm/LICENSE-go.txt dist/npm/
GOOS=js GOARCH=wasm go build -trimpath -ldflags "-s -w -X github.com/savagine/marklessx.Version=$version" -o dist/npm/marklessx.wasm ./cmd/wasm
sed "s/\"version\": \"[^\"]*\"/\"version\": \"$version\"/" npm/package.json > dist/npm/package.json
