#!/bin/sh
set -eu
release=0.76.2
repo="$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd -P)"
go_cmd="${GO:-go}"
if test -x "$repo/.tools/go/bin/go"; then go_cmd="$repo/.tools/go/bin/go"; fi
case "$(uname -s)-$(uname -m)" in
    Linux-x86_64) platform=Linux-64bit ;;
    Linux-aarch64) platform=Linux-ARM64 ;;
    Darwin-arm64) platform=macOS-ARM64 ;;
    Darwin-x86_64) platform=macOS-64bit ;;
    *) printf '%s\n' 'Install a pinned Trivy release for your platform.' >&2; exit 2 ;;
esac
base="https://github.com/aquasecurity/trivy/releases/download/v$release"
archive="trivy_${release}_$platform.tar.gz"
sums="trivy_${release}_checksums.txt"
mkdir -p "$repo/.tools/trivy"
cd "$repo/.tools/trivy"
if test -x trivy &&
   { ./trivy --version | grep -Fxq "Version: $release" ||
     "$go_cmd" version -m ./trivy | awk -v v="v$release" '$1=="mod" && $2=="github.com/aquasecurity/trivy" && $3==v {ok=1} END {exit !ok}'; }; then
    printf 'Trivy v%s is installed.\n' "$release"
    exit 0
fi
if curl -fsSL --retry 2 "$base/$archive" -o "$archive" &&
   curl -fsSL --retry 2 "$base/$sums" -o "$sums" &&
   test -s "$archive" && test -s "$sums"; then
    awk -v target="$archive" '$2 == target { print; found=1 } END { exit !found }' "$sums" > selected.sha256
    if command -v sha256sum >/dev/null 2>&1; then sha256sum -c selected.sha256; else shasum -a 256 -c selected.sha256; fi
    tar -xzf "$archive" trivy
else
    # Build the same release through the verified Go module cache if binary
    # release downloads are unavailable.
    GOBIN="$PWD" GOMODCACHE="${GOMODCACHE:-$repo/.cache/go-mod}" GOCACHE="${GOCACHE:-$repo/.cache/go-build}" \
        GOTELEMETRY=off "$go_cmd" install "github.com/aquasecurity/trivy/cmd/trivy@v$release"
fi
./trivy --version
