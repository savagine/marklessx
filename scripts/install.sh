#!/bin/sh
# Installs the latest MarklessX release, or the one named in VERSION, into
# BIN_DIR (default ~/.local/bin). The download is checked against SHA256SUMS.
set -eu
repo=https://github.com/savagine/marklessx
dir=${BIN_DIR:-$HOME/.local/bin}

die() { echo "marklessx: $*" >&2; exit 1; }

case $(uname -s) in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  FreeBSD) os=freebsd ;;
  OpenBSD) os=openbsd ;;
  NetBSD) os=netbsd ;;
  MINGW* | MSYS* | CYGWIN*) os=windows ;;
  *) die "unsupported system $(uname -s)" ;;
esac
case $(uname -m) in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  i?86) arch=386 ;;
  armv6* | armv7*) arch=arm ;;
  riscv64) arch=riscv64 ;;
  ppc64le) arch=ppc64le ;;
  s390x) arch=s390x ;;
  loongarch64) arch=loong64 ;;
  *) die "unsupported processor $(uname -m)" ;;
esac

name=marklessx_${os}_$arch
file=$name.tar.gz
bin=marklessx
if [ "$os" = windows ]; then file=$name.zip bin=marklessx.exe; fi
base=${MARKLESSX_URL:-$repo/releases}
if [ -n "${VERSION:-}" ]; then url=$base/download/$VERSION; else url=$base/latest/download; fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
get() {
  if command -v curl >/dev/null; then curl -fsSL -o "$2" "$1"
  elif command -v wget >/dev/null; then wget -qO "$2" "$1"
  else die "curl or wget is needed"; fi
}
get "$url/$file" "$tmp/$file" || die "could not download $url/$file"
get "$url/SHA256SUMS" "$tmp/SHA256SUMS" || die "could not download the checksums"
want=$(awk -v f="$file" '$2 == f || $2 == "*" f { print $1 }' "$tmp/SHA256SUMS")
if command -v sha256sum >/dev/null; then have=$(sha256sum "$tmp/$file" | cut -d' ' -f1)
else have=$(shasum -a 256 "$tmp/$file" | cut -d' ' -f1); fi
[ -n "$want" ] && [ "$want" = "$have" ] || die "checksum mismatch, nothing was installed"

if [ "$os" = windows ]; then unzip -q "$tmp/$file" -d "$tmp"; else tar -xzf "$tmp/$file" -C "$tmp"; fi
mkdir -p "$dir"
cp "$tmp/$name/$bin" "$dir/$bin.new"
chmod 755 "$dir/$bin.new"
mv -f "$dir/$bin.new" "$dir/$bin"
echo "Installed $("$dir/$bin" version) in $dir"
case ":$PATH:" in *":$dir:"*) ;; *) echo "Add $dir to your PATH to run it as marklessx." ;; esac
