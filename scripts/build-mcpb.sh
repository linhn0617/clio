#!/usr/bin/env bash
# Packs release binaries into dist/clio.mcpb (an MCP Bundle: a zip with a
# manifest.json) and prints the bundle's SHA-256 for server.json.
#
#   scripts/build-mcpb.sh <version> [dist-dir]
#
# <version> is the release tag with or without the leading "v". [dist-dir]
# (default: dist) must already hold clio-darwin-amd64, clio-darwin-arm64 and
# clio-windows-amd64.exe, as the release workflow builds them.
#
# debt: no Linux binary in the bundle; the manifest can pick a binary per OS but
# not per CPU, and Linux has no universal-binary format. Add one if an MCPB
# client on Linux appears.
set -euo pipefail

if [ $# -lt 1 ]; then
  echo "usage: $0 <version> [dist-dir]" >&2
  exit 2
fi
version="${1#v}"
dist="$(cd "${2:-dist}" && pwd)"
repo="$(cd "$(dirname "$0")/.." && pwd)"

lipo="$(command -v lipo || command -v llvm-lipo || true)"
if [ -z "$lipo" ]; then
  echo "error: lipo (macOS) or llvm-lipo is needed to make the universal macOS binary" >&2
  exit 1
fi
for f in clio-darwin-amd64 clio-darwin-arm64 clio-windows-amd64.exe; do
  if [ ! -f "$dist/$f" ]; then
    echo "error: $dist/$f not found" >&2
    exit 1
  fi
done

stage="$(mktemp -d)"
trap 'rm -r "$stage"' EXIT
mkdir "$stage/server"
"$lipo" -create -output "$stage/server/clio" "$dist/clio-darwin-amd64" "$dist/clio-darwin-arm64"
cp "$dist/clio-windows-amd64.exe" "$stage/server/clio.exe"
chmod 755 "$stage/server/clio" "$stage/server/clio.exe"
jq --arg v "$version" '.version = $v' "$repo/packaging/mcpb/manifest.json" > "$stage/manifest.json"

out="$dist/clio.mcpb"
tmp="$out.tmp"
rm -f "$tmp"
(cd "$stage" && zip -q -X -r "$tmp" manifest.json server)
mv "$tmp" "$out"

echo "$out"
shasum -a 256 "$out" | cut -d' ' -f1
