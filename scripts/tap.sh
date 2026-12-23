#!/bin/sh
# Points the Homebrew tap at a published release. Usage: scripts/tap.sh v0.1.0
#
# With --print the formula is only written to standard output.
set -eu

repo=jflorberg/lazymake
tap=jflorberg/homebrew-tap
path=Formula/lazymake.rb

print=
if [ "${1:-}" = --print ]; then
	print=yes
	shift
fi
version=${1:?usage: scripts/tap.sh [--print] VERSION}

# From the release itself, so they are the checksums of what people download.
checksums=$(gh release download "$version" --repo "$repo" --pattern checksums.txt --output -)

source_for() { # os_arch
	archive=lazymake_$1.tar.gz
	sum=$(echo "$checksums" | grep " $archive\$" | cut -d ' ' -f 1)
	[ -n "$sum" ] || {
		echo "tap: $version has no checksum for $archive" >&2
		exit 1
	}
	echo "      url \"https://github.com/$repo/releases/download/$version/$archive\""
	echo "      sha256 \"$sum\""
}
# Separate assignments, so that a missing checksum stops the script.
darwin_arm64=$(source_for darwin_arm64)
darwin_amd64=$(source_for darwin_amd64)
linux_arm64=$(source_for linux_arm64)
linux_amd64=$(source_for linux_amd64)

# The version is spelled out because some versions of Homebrew read "64" from
# "arm64" in the file name, and would then never upgrade.
formula=$(
	cat <<RUBY
# Written by scripts/tap.sh in https://github.com/$repo; changes here are overwritten.
class Lazymake < Formula
  desc "Terminal UI for Makefiles: browse, run and watch targets"
  homepage "https://github.com/$repo"
  version "${version#v}"
  license "MIT"

  on_macos do
    on_arm do
$darwin_arm64
    end
    on_intel do
$darwin_amd64
    end
  end

  on_linux do
    on_arm do
$linux_arm64
    end
    on_intel do
$linux_amd64
    end
  end

  def install
    bin.install "lazymake"
    doc.install "THIRD_PARTY_LICENSES"
  end

  test do
    (testpath/"Makefile").write "hello: ## Say hello\n\techo hello\n"
    assert_match "Say hello", shell_output("#{bin}/lazymake -list")
    assert_match version.to_s, shell_output("#{bin}/lazymake -version")
  end
end
RUBY
)

if [ -n "$print" ]; then
	printf '%s\n' "$formula"
	exit
fi

content=$(printf '%s\n' "$formula" | base64 | tr -d '\n')
old=$(gh api "repos/$tap/contents/$path" --jq '.sha + " " + (.content | gsub("\n"; ""))' 2>/dev/null || true)
case "$old" in
*" $content")
	echo "The tap already has $version."
	exit
	;;
"{"*) old= ;; # an error message: there is no such file yet
esac
sha=${old%% *}
gh api --silent --method PUT "repos/$tap/contents/$path" \
	-f message="lazymake $version" -f content="$content" ${sha:+-f sha="$sha"}
echo "The tap now has $version."
