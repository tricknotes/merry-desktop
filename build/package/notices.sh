#!/bin/sh
# Collects the license texts of what the programs contain: notices.sh <os> <arch> <out file>
# Fails if a dependency has no license file. Needs `npm ci` in frontend first.
set -eu
os=$1
arch=$2
out=$3
cd "$(dirname "$0")/../.."
add() { # name, folder
  license=$(find "$2" -maxdepth 1 -type f \( -iname 'license*' -o -iname 'copying*' \) | head -n 1)
  if [ -z "$license" ]; then
    echo "no license file: $1" >&2
    exit 1
  fi
  printf '\n%s\n%s\n\n' "==== $1" "" >>"$out"
  cat "$license" >>"$out"
}
echo "Merry Desktop contains the following software." >"$out"
add "Go standard library" "$(go env GOROOT)"
packages="./cmd/merry"
[ "$os" = linux ] || packages="$packages ./cmd/merry-desktop"
# shellcheck disable=SC2086 # a list of packages
GOOS=$os GOARCH=$arch go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}|{{.Dir}}{{end}}{{end}}' $packages |
  sort -u | while IFS='|' read -r name dir; do
  if [ -n "$name" ]; then add "$name" "$dir"; fi
done
# The npm package has no license file; it is part of the Wails repository.
add "@wailsio/runtime" "$(go list -m -f '{{.Dir}}' github.com/wailsapp/wails/v3)"
for name in preact @dagrejs/dagre @dagrejs/graphlib @xterm/xterm @xterm/addon-fit; do
  add "$name" "frontend/node_modules/$name"
done
