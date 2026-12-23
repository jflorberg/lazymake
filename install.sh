#!/bin/sh
# Installs the latest lazymake release:
#
#   curl -fsSL https://raw.githubusercontent.com/jflorberg/lazymake/main/install.sh | sh
#
# It goes to ~/.local/bin. Set LAZYMAKE_DIR for another directory, or
# LAZYMAKE_VERSION (such as v0.1.0) for another version.
set -eu

fail() {
	echo "lazymake: $*" >&2
	exit 1
}

fetch() { # url, file
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL -o "$2" "$1"
	elif command -v wget >/dev/null 2>&1; then
		wget -q -O "$2" "$1"
	else
		fail "curl or wget is needed"
	fi || fail "could not download $1"
}

checksum() { # file
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1"
	else
		shasum -a 256 "$1"
	fi | cut -d ' ' -f 1
}

# Everything is in a function, so a download cut short runs nothing.
main() {
	case "$(uname -s)" in
	Darwin) os=darwin ;;
	Linux) os=linux ;;
	*) fail "only macOS and Linux are supported; on Windows, use WSL" ;;
	esac
	case "$(uname -m)" in
	x86_64 | amd64) arch=amd64 ;;
	arm64 | aarch64) arch=arm64 ;;
	*) fail "there is no build for $(uname -m)" ;;
	esac

	releases=${LAZYMAKE_URL:-https://github.com/jflorberg/lazymake/releases}
	if [ -n "${LAZYMAKE_VERSION:-}" ]; then
		from=$releases/download/$LAZYMAKE_VERSION
	else
		from=$releases/latest/download
	fi
	dir=${LAZYMAKE_DIR:-$HOME/.local/bin}
	archive=lazymake_${os}_${arch}.tar.gz

	tmp=$(mktemp -d)
	trap 'rm -r -- "${tmp:?}"' EXIT
	fetch "$from/$archive" "$tmp/$archive"
	fetch "$from/checksums.txt" "$tmp/checksums.txt"
	want=$(grep " $archive\$" "$tmp/checksums.txt" | cut -d ' ' -f 1)
	[ -n "$want" ] || fail "no checksum for $archive"
	[ "$want" = "$(checksum "$tmp/$archive")" ] || fail "the checksum of $archive is wrong; nothing was installed"

	tar -xzf "$tmp/$archive" -C "$tmp" lazymake
	mkdir -p "$dir"
	# Replace rather than overwrite, in case lazymake is running.
	cp "$tmp/lazymake" "$dir/.lazymake.new"
	chmod 755 "$dir/.lazymake.new"
	mv -f "$dir/.lazymake.new" "$dir/lazymake"
	echo "Installed $("$dir/lazymake" -version) in $dir"

	case ":$PATH:" in
	*":$dir:"*) ;;
	*)
		echo
		echo "$dir is not in your PATH. Add this line to ~/.zshrc or ~/.bashrc, then open a new terminal:"
		echo "  export PATH=\"\$PATH:$dir\""
		;;
	esac
	command -v make >/dev/null 2>&1 || echo "Note: lazymake needs make, which was not found."
}

main
