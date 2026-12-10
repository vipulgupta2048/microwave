#!/bin/sh
# Builds the npm package for the version tag at HEAD and packs it into dist/.
# Publishing stays a manual step: npm publish dist/<tarball> --access public
set -eu
cd "$(dirname "$0")/.."

tag=$(git describe --tags --exact-match 2>/dev/null) || { echo "HEAD has no version tag (vX.Y.Z)" >&2; exit 1; }
[ -z "$(git status --porcelain)" ] || { echo "working tree is not clean" >&2; exit 1; }
version=${tag#v}

CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o npm/bin/microwave ./cmd/microwave
got=$(npm/bin/microwave --version)
[ "$got" = "microwave $version" ] || { echo "binary reports '$got', expected 'microwave $version'" >&2; exit 1; }

cp LICENSE npm/LICENSE
(cd npm && npm pkg set version="$version")
mkdir -p dist
(cd npm && npm pack --pack-destination ../dist)
git checkout -- npm/package.json
