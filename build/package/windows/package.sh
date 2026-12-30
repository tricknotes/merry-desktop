#!/bin/sh
# Builds the Windows installer and zip on Linux: package.sh <version> <out dir>
# Needs `make build` first, and makensis.
set -eu
version=$1
out=$2
root=$(cd "$(dirname "$0")/../../.." && pwd)
mkdir -p "$out"
out=$(cd "$out" && pwd)
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
cp "$root/bin/merry-desktop.exe" "$root/bin/merry.exe" "$root/LICENSE" "$stage/"
"$root/build/package/notices.sh" windows amd64 "$stage/THIRD_PARTY_NOTICES.txt"
(cd "$stage" && zip -q "$out/merry-desktop-$version-windows-x64.zip" ./*)
cp "$root/build/package/icon.ico" "$stage/"
makensis -V2 "-DVERSION=$version" "-DBIN=$stage" "-DOUT=$out/merry-desktop-$version-windows-x64-setup.exe" \
  "$root/build/package/windows/installer.nsi"
