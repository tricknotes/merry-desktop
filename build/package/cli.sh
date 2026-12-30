#!/bin/sh
# Builds the merry command for Linux and macOS: cli.sh <version> <out dir>
# Needs `make frontend agent` first.
set -eu
version=$1
out=$2
root=$(cd "$(dirname "$0")/../.." && pwd)
mkdir -p "$out"
out=$(cd "$out" && pwd)
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
cd "$root"
cp LICENSE "$stage/"
for target in linux/amd64 linux/arm64 darwin/arm64; do
  os=${target%/*}
  arch=${target#*/}
  GOOS=$os GOARCH=$arch CGO_ENABLED=0 go build -trimpath \
    -ldflags="-w -s -X github.com/tricknotes/merry-desktop/internal/appinfo.Version=$version" -o "$stage/merry" ./cmd/merry
  build/package/notices.sh "$os" "$arch" "$stage/THIRD_PARTY_NOTICES.txt"
  tar -C "$stage" -czf "$out/merry-$version-$os-$arch.tar.gz" merry LICENSE THIRD_PARTY_NOTICES.txt
done
