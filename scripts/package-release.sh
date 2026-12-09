#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
output=${1:-dist}
version=$(cat VERSION)
mkdir -p "$output"
output=$(cd "$output" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

./scripts/cross-build.sh "$work/binaries"
go_root=$(go env GOROOT)
set --
while IFS= read -r platform; do
  target=$(printf '%s' "$platform" | tr / -)
  name="xsukax-docker-dashboard-$version-$target"
  mkdir "$work/$name"
  cp "$work/binaries/dashboard-$target" "$work/$name/dashboard"
  cp LICENSE NOTICE README.md "$work/$name/"
  cp "$go_root/LICENSE" "$work/$name/Go-LICENSE"
  cp "$go_root/PATENTS" "$work/$name/Go-PATENTS"
  tar -czf "$output/$name.tar.gz" -C "$work" "$name"
  set -- "$@" "$name.tar.gz"
done < scripts/linux-platforms.txt

cd "$output"
if command -v sha256sum >/dev/null 2>&1; then
  sha256sum "$@" > SHA256SUMS
else
  shasum -a 256 "$@" > SHA256SUMS
fi
