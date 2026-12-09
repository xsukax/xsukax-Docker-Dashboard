#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
output=${1:-dist}
platforms=scripts/linux-platforms.txt
export LC_ALL=C
expected=$(go tool dist list | sed -n '/^linux\//p' | sort -u)
configured=$(cut -d / -f 1,2 "$platforms" | sort -u)
if [ "$configured" != "$expected" ]; then
  echo 'The release platform list does not match the Go toolchain Linux targets.' >&2
  exit 1
fi

mkdir -p "$output"
export CGO_ENABLED=0 GOOS=linux
while IFS= read -r platform; do
  target=${platform#linux/}
  export GOARCH=${target%%/*}
  if [ "$GOARCH" = arm ]; then
    variant=${target#*/v}
    export GOARM=$variant
  fi
  name=$(printf '%s' "$platform" | tr / -)
  go build -trimpath -ldflags='-s -w' -o "$output/dashboard-$name" .
  printf 'Built %s\n' "$platform"
done < "$platforms"
