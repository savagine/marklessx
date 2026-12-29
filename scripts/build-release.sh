#!/bin/sh
# Cross-compiles every release target into dist/. Works on any machine with Go:
# there is no C code and there are no dependencies to download.
set -eu
cd "$(dirname "$0")/.."
version=${VERSION:-dev}
targets=${TARGETS:-"linux/amd64 linux/arm64 linux/386 linux/arm linux/riscv64 linux/ppc64le linux/s390x linux/loong64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64 windows/386 freebsd/amd64 freebsd/arm64 openbsd/amd64 netbsd/amd64 android/arm64"}
mkdir -p dist
rm -f dist/marklessx_* dist/SHA256SUMS
for t in $targets; do
  os=${t%/*}
  arch=${t#*/}
  ext=
  [ "$os" = windows ] && ext=.exe
  name="marklessx_${os}_${arch}"
  work="dist/$name"
  rm -rf "$work"
  mkdir -p "$work"
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch GOARM=6 go build -trimpath -buildvcs=false \
    -ldflags "-s -w -X github.com/savagine/marklessx.Version=$version" -o "$work/marklessx$ext" ./cmd/marklessx
  cp LICENSE README.md "$work/"
  if [ "$os" = windows ]; then
    (cd dist && python3 -c 'import shutil,sys; shutil.make_archive(sys.argv[1],"zip",sys.argv[1])' "$name")
  else
    tar -C dist -czf "dist/$name.tar.gz" "$name"
  fi
  rm -rf "$work"
  echo "$t"
done
cd dist
if command -v sha256sum >/dev/null; then sha256sum marklessx_* > SHA256SUMS; else shasum -a 256 marklessx_* > SHA256SUMS; fi
