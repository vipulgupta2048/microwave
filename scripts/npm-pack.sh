#!/bin/sh
# Builds the npm package for the version tag at HEAD and packs it into dist/.
# Publishing stays a manual step: npm publish dist/<tarball> --access public
set -eu
cd "$(dirname "$0")/.."

tags=$(git tag --points-at HEAD --list 'v[0-9]*' | grep -E '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$' || true)
[ -n "$tags" ] || { echo "HEAD has no vX.Y.Z tag" >&2; exit 1; }
[ "$(echo "$tags" | wc -l)" -eq 1 ] || { echo "HEAD has several vX.Y.Z tags: $tags" >&2; exit 1; }
[ -z "$(git status --porcelain --untracked-files=all)" ] || { echo "working tree is not clean" >&2; exit 1; }
version=${tags#v}

# Everything is staged in a fresh private directory, so the checkout is never
# modified and stale or ignored local files cannot end up in the tarball.
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
mkdir "$stage/pkg" "$stage/pkg/bin" "$stage/out"

# GOWORK=off and -mod=readonly: build exactly the dependencies the tag pins.
GOWORK=off CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -mod=readonly -trimpath -ldflags "-s -w" -o "$stage/pkg/bin/microwave" ./cmd/microwave
chmod 755 "$stage/pkg/bin/microwave"
got=$("$stage/pkg/bin/microwave" --version)
[ "$got" = "microwave $version" ] || { echo "binary reports '$got', expected 'microwave $version'" >&2; exit 1; }

cp LICENSE npm/README.md "$stage/pkg/"
cp npm/package.json "$stage/pkg/package.json"
(cd "$stage/pkg" && npm pkg set version="$version")
(cd "$stage/pkg" && npm pack --pack-destination "$stage/out" >/dev/null)

tarball="microwave-$version.tgz"
ls "$stage/out" | grep -qx "vipulgupta2048-$tarball" || { echo "npm pack did not produce the expected tarball" >&2; exit 1; }
tarball="vipulgupta2048-$tarball"
files=$(tar -tzf "$stage/out/$tarball" | sort | tr '\n' ' ')
[ "$files" = "package/LICENSE package/README.md package/bin/microwave package/package.json " ] || { echo "unexpected tarball contents: $files" >&2; exit 1; }

mkdir -p dist
cp "$stage/out/$tarball" "dist/.$tarball.tmp"
mv "dist/.$tarball.tmp" "dist/$tarball"
echo "dist/$tarball"
