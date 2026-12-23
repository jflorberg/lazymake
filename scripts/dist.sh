#!/bin/sh
# Builds the release archives in dist/. Usage: scripts/dist.sh v0.1.0
#
# The names have no version in them, so releases/latest/download/<name> always
# works.
set -eu

version=${1:?usage: scripts/dist.sh VERSION}
platforms="darwin/amd64 darwin/arm64 linux/amd64 linux/arm64"
export CGO_ENABLED=0

mkdir -p dist

# The licenses of what is compiled in ask to be passed on with it.
{
	echo "lazymake contains the following software."
	for platform in $platforms; do
		GOOS=${platform%/*} GOARCH=${platform#*/} go list -deps \
			-f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' ./cmd/lazymake
	done | sort -u | while read -r module module_version dir; do
		printf '\n\n==== %s %s ====\n\n' "$module" "$module_version"
		cat "$dir"/LICENSE*
	done
	printf '\n\n==== Go %s ====\n\n' "$(go env GOVERSION)"
	cat "$(go env GOROOT)/LICENSE"
} >dist/THIRD_PARTY_LICENSES

# Leave the name of whoever builds this, and macOS metadata, out of the archives.
if tar --version | grep -q bsdtar; then
	tar_options="--uid 0 --gid 0 --uname root --gname root --no-xattrs --no-mac-metadata"
else
	tar_options="--owner=root:0 --group=root:0"
fi

for platform in $platforms; do
	os=${platform%/*} arch=${platform#*/}
	GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w -X main.version=$version" -o dist/lazymake ./cmd/lazymake
	# shellcheck disable=SC2086 # the options are meant to be split
	tar $tar_options -czf "dist/lazymake_${os}_${arch}.tar.gz" -C dist lazymake THIRD_PARTY_LICENSES -C .. LICENSE README.md
done
rm dist/lazymake dist/THIRD_PARTY_LICENSES

cd dist
if command -v sha256sum >/dev/null 2>&1; then
	sha256sum lazymake_*.tar.gz >checksums.txt
else
	shasum -a 256 lazymake_*.tar.gz >checksums.txt
fi
cat checksums.txt
