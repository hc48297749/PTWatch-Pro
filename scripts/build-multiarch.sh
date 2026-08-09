#!/bin/sh
set -eu
mkdir -p dist
for target in linux/amd64 linux/arm64 windows/amd64; do
  os=${target%/*}; arch=${target#*/}; ext=""; [ "$os" = windows ] && ext=.exe
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags="-s -w" -o "dist/ptwatch-${os}-${arch}${ext}" ./cmd/ptwatch
done
echo "Binaries written to dist/"
