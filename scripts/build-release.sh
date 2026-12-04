#!/bin/sh
# Builds the bita release artifacts into dist/:
#   bita_<version>_<os>_<arch>.tar.gz  (one per platform; .zip on windows)
#   checksums.txt                      (SHA-256 of every archive)
#
# Usage: scripts/build-release.sh v1.2.3 [dist-dir]
#
# The release workflow (.github/workflows/release.yml) runs it on every v*
# tag; it can also be run locally to try a release.
set -eu

tag="${1:?uso: scripts/build-release.sh vX.Y.Z [dist]}"
dist="${2:-dist}"
case "$tag" in
v[0-9]*.[0-9]*.[0-9]*) ;;
*) echo "versión '$tag' inválida: usa vX.Y.Z" >&2; exit 1 ;;
esac
version="${tag#v}"

# Platforms install.sh and install.ps1 know how to install. modernc SQLite is pure Go and
# git is the system binary, so cgo is not needed and every build is static.
targets="linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64"

rm -rf "$dist"
mkdir -p "$dist"
stage="$(mktemp -d)"
trap 'rm -rf "$stage"' EXIT

for target in $targets; do
	os="${target%/*}"
	arch="${target#*/}"
	ext=""
	[ "$os" = windows ] && ext=".exe"
	echo "→ $os/$arch"
	rm -rf "$stage/bin"
	mkdir -p "$stage/bin"
	CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath \
		-ldflags "-s -w -X github.com/mothylag/bitacora-cli/internal/cli.Version=$tag" \
		-o "$stage/bin/bita$ext" ./cmd/bita
	# Apache-2.0 requires shipping the license (and NOTICE) with the binary.
	cp LICENSE NOTICE "$stage/bin/"
	if [ "$os" = windows ]; then
		zipfile="$(cd "$dist" && pwd)/bita_${version}_${os}_${arch}.zip"
		(cd "$stage/bin" && zip -q "$zipfile" bita.exe LICENSE NOTICE)
	else
		tar -czf "$dist/bita_${version}_${os}_${arch}.tar.gz" -C "$stage/bin" bita LICENSE NOTICE
	fi
done

(
	cd "$dist"
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum ./*.tar.gz ./*.zip | sed 's# \./# #' >checksums.txt
	else
		shasum -a 256 ./*.tar.gz ./*.zip | sed 's# \./# #' >checksums.txt
	fi
)
echo "✔ artefactos en $dist/:"
ls -1 "$dist"
