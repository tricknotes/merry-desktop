#!/bin/sh
# Builds "Merry Desktop.app" and its disk image on macOS: package.sh <version> <out dir>
# The app is signed ad hoc: Apple Silicon runs nothing unsigned, but macOS asks
# the user to allow it because it is not notarized.
set -eu
version=$1
out=$2
root=$(cd "$(dirname "$0")/../../.." && pwd)
mkdir -p "$out"
out=$(cd "$out" && pwd)
pkg="github.com/tricknotes/merry-desktop"
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
app="$stage/Merry Desktop.app"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"

cd "$root"
export MACOSX_DEPLOYMENT_TARGET=12.0 CGO_ENABLED=1 GOARCH=arm64
export CGO_CFLAGS="-mmacosx-version-min=12.0" CGO_LDFLAGS="-mmacosx-version-min=12.0"
ldflags="-w -s -X $pkg/internal/appinfo.Version=$version"
go build -tags production -trimpath -ldflags="$ldflags" -o "$app/Contents/MacOS/merry-desktop" ./cmd/merry-desktop
go build -trimpath -ldflags="$ldflags" -o "$app/Contents/MacOS/merry" ./cmd/merry

iconset="$stage/icon.iconset"
mkdir "$iconset"
for size in 16 32 128 256 512; do
  sips -z $size $size build/package/icon.png --out "$iconset/icon_${size}x${size}.png" >/dev/null
  sips -z $((size * 2)) $((size * 2)) build/package/icon.png --out "$iconset/icon_${size}x${size}@2x.png" >/dev/null
done
iconutil -c icns "$iconset" -o "$app/Contents/Resources/icon.icns"
cp LICENSE "$app/Contents/Resources/"
build/package/notices.sh darwin arm64 "$app/Contents/Resources/THIRD_PARTY_NOTICES.txt"
sed "s/@VERSION@/${version%%-*}/g" build/package/macos/Info.plist >"$app/Contents/Info.plist"
plutil -lint "$app/Contents/Info.plist"
codesign --force --sign - "$app/Contents/MacOS/merry"
codesign --force --sign - "$app"
codesign --verify --strict "$app"

image="$stage/image"
mkdir "$image"
cp -R "$app" "$image/"
ln -s /Applications "$image/Applications"
hdiutil create -quiet -volname "Merry Desktop" -srcfolder "$image" -format UDZO -ov "$out/merry-desktop-$version-macos-arm64.dmg"
