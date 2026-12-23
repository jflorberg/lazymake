#!/bin/sh
# Tests, builds and publishes a release from this computer, without GitHub
# Actions. Usage: scripts/release.sh v0.1.0
set -eu

fail() {
	echo "release: $*" >&2
	exit 1
}

version=${1:-}
echo "$version" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$' || fail "give a version, such as VERSION=v0.1.0"
command -v gh >/dev/null 2>&1 || fail "gh is needed (https://cli.github.com)"

# What is published must be what everyone can see on main.
[ -z "$(git status --porcelain)" ] || fail "there are uncommitted changes"
git fetch --quiet --tags origin main
commit=$(git rev-parse HEAD)
[ "$commit" = "$(git rev-parse FETCH_HEAD)" ] || fail "this is not the latest main; run: git switch main && git pull"
! git rev-parse --quiet --verify "refs/tags/$version" >/dev/null || fail "$version already exists"

make check
scripts/dist.sh "$version"

# This creates the tag as well. The tag starts the workflow on GitHub, which
# leaves a release that already exists alone.
gh release create "$version" dist/lazymake_*.tar.gz dist/checksums.txt \
	--target "$commit" --title "$version" --generate-notes
git fetch --quiet --tags origin
scripts/tap.sh "$version" || fail "$version is published, but not in the Homebrew tap; try: make tap VERSION=$version"
