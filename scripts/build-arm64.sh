#!/bin/sh
set -eu
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$ROOT"
mkdir -p dist
gofmt -w cmd internal
go test ./...
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o dist/ptwatch-linux-arm64 ./cmd/ptwatch
echo "Built: dist/ptwatch-linux-arm64"
