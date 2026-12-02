#!/bin/sh
set -eu
release=0.76.2
case "$(uname -s)-$(uname -m)" in
    Linux-x86_64) platform=Linux-64bit ;;
    Linux-aarch64) platform=Linux-ARM64 ;;
    Darwin-arm64) platform=macOS-ARM64 ;;
    Darwin-x86_64) platform=macOS-64bit ;;
    *) printf '%s\n' 'Install Trivy 0.76.2 for your platform.' >&2; exit 2 ;;
esac
base="https://github.com/aquasecurity/trivy/releases/download/v$release"
archive="trivy_${release}_$platform.tar.gz"
sums="trivy_${release}_checksums.txt"
mkdir -p .tools/trivy
cd .tools/trivy
curl -fsSL --retry 2 "$base/$archive" -o "$archive"
curl -fsSL --retry 2 "$base/$sums" -o "$sums"
test -s "$archive"
test -s "$sums"
awk -v target="$archive" '$2 == target { print; found=1 } END { exit !found }' "$sums" > selected.sha256
if command -v sha256sum >/dev/null 2>&1; then sha256sum -c selected.sha256; else shasum -a 256 -c selected.sha256; fi
tar -xzf "$archive" trivy
./trivy --version
