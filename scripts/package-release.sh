#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 2 || ! $1 =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
  printf 'Usage: %s vMAJOR.MINOR.PATCH OUTPUT_DIR\n' "$0" >&2
  exit 2
fi

tag="$1"
version="${tag#v}"
mkdir -p "$2"
output="$(cd "$2" && pwd)"
cd "$(dirname "$0")/.."

provider="terraform-provider-pipecatcloud"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

targets=(linux_amd64 linux_arm64 darwin_amd64 darwin_arm64 windows_amd64 windows_arm64)
checksums=()
for target in "${targets[@]}"; do
  os="${target%_*}"
  arch="${target#*_}"
  name="${provider}_${tag}"
  if [[ "$os" == windows ]]; then
    name+=".exe"
  fi
  package="$work/$target"
  mkdir "$package"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -o "$package/$name" .
  cp LICENSE "$package/"
  archive="${provider}_${version}_${target}.zip"
  (cd "$package" && zip -q -X "$output/$archive" "$name" LICENSE)
  checksums+=("$archive")
done

manifest="${provider}_${version}_manifest.json"
cp terraform-registry-manifest.json "$output/$manifest"
checksums+=("$manifest")
(
  cd "$output"
  shasum -a 256 "${checksums[@]}" > "${provider}_${version}_SHA256SUMS"
)
