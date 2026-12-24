#!/bin/bash
# Builds the release archives into dist/. Usage: scripts/build.sh <version>
set -euo pipefail
version=${1:?usage: scripts/build.sh <version>}
cd "$(dirname "$0")/.."
rm -rf dist
mkdir dist
export CGO_ENABLED=0 GOOS=darwin COPYFILE_DISABLE=1

for arch in arm64 amd64; do
  export GOARCH=$arch
  stage=$(mktemp -d)
  go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$stage/runintosh" .
  cp LICENSE NOTICE "$stage/"
  # The binary contains these modules, and their licences require their notices to travel with it.
  go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' . | sort -u |
    while read -r path ver dir; do
      printf '=== %s %s\n\n' "$path" "$ver"
      found=no
      for f in "$dir"/LICENSE* "$dir"/COPYING*; do
        if [ -f "$f" ]; then cat "$f"; echo; found=yes; fi
      done
      [ "$found" = yes ] || { echo "no licence file found for $path" >&2; exit 1; }
    done > "$stage/THIRD_PARTY_LICENSES"
  tar -czf "dist/runintosh_darwin_$arch.tar.gz" -C "$stage" runintosh LICENSE NOTICE THIRD_PARTY_LICENSES
  rm -rf "$stage"
done
cd dist
shasum -a 256 ./*.tar.gz | sed 's| \./| |' > checksums.txt
cat checksums.txt
