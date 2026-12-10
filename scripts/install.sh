#!/bin/sh
# Install the mink CLI from its GitHub releases.
#
#   curl -fsSL https://raw.githubusercontent.com/eomecon/mink/main/scripts/install.sh | sh
#   curl -fsSL https://raw.githubusercontent.com/eomecon/mink/main/scripts/install.sh | sh -s -- v0.0.1
#
# Environment variables:
#   MINK_VERSION      release to install, e.g. v0.0.1 (default: the latest release)
#   MINK_INSTALL_DIR  directory for the binary (default: /usr/local/bin when
#                     writable, otherwise ~/.local/bin)
#   MINK_BASE_URL     mirror root that serves mink_<version>_<os>_<arch>.tar.gz
#                     and checksums.txt; requires MINK_VERSION
#   MINK_REPO         owner/repo to download from (default: eomecon/mink)
#
# The tarball is verified against the release's checksums.txt before anything is
# written to the install directory. Only one file is installed: the binary.
set -eu

repo=${MINK_REPO:-eomecon/mink}
version=${MINK_VERSION:-}
base=${MINK_BASE_URL:-}
install_dir=${MINK_INSTALL_DIR:-}

die() {
	printf 'mink: %s\n' "$*" >&2
	exit 1
}

command -v curl >/dev/null 2>&1 || die "curl is required"
if [ $# -gt 0 ]; then
	[ -n "$version" ] || version=$1
fi

case $(uname -s) in
Darwin) os=darwin ;;
Linux) os=linux ;;
*) die "unsupported operating system: $(uname -s); releases cover linux and darwin" ;;
esac

case $(uname -m) in
x86_64 | amd64) arch=amd64 ;;
arm64 | aarch64) arch=arm64 ;;
*) die "unsupported architecture: $(uname -m); releases cover amd64 and arm64" ;;
esac

if [ -z "$version" ]; then
	[ -z "$base" ] || die "MINK_BASE_URL needs MINK_VERSION"
	# The /releases/latest redirect carries the tag, so finding the newest
	# release costs no API call and cannot hit a rate limit.
	version=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$repo/releases/latest" | sed -n 's#.*/tag/##p')
	[ -n "$version" ] || die "no release found for $repo; pass a version, e.g. sh -s -- v0.0.1"
fi

version=${version#v}
[ -n "$version" ] || die "empty version"
case $version in
[0-9]*) ;;
*) die "invalid version: $version" ;;
esac

[ -n "$base" ] || base="https://github.com/$repo/releases/download/v$version"
tarball="mink_${version}_${os}_${arch}.tar.gz"

tmp=$(mktemp -d "${TMPDIR:-/tmp}/mink-install.XXXXXX")
trap 'rm -rf "$tmp"' EXIT HUP INT TERM

printf 'Downloading %s\n' "$tarball"
curl -fsSL --retry 3 -o "$tmp/$tarball" "$base/$tarball" || die "download failed: $base/$tarball"
curl -fsSL --retry 3 -o "$tmp/checksums.txt" "$base/checksums.txt" || die "download failed: $base/checksums.txt"

if command -v sha256sum >/dev/null 2>&1; then
	sum="sha256sum"
elif command -v shasum >/dev/null 2>&1; then
	sum="shasum -a 256"
else
	sum=""
fi
if [ -n "$sum" ]; then
	line=$(grep " $tarball\$" "$tmp/checksums.txt" || true)
	[ -n "$line" ] || die "checksums.txt has no entry for $tarball"
	(cd "$tmp" && printf '%s\n' "$line" | $sum -c - >/dev/null) || die "checksum mismatch for $tarball"
else
	printf 'mink: warning: no sha256 tool found, skipping checksum verification\n' >&2
fi

tar -xzf "$tmp/$tarball" -C "$tmp" || die "cannot extract $tarball"
binary="$tmp/mink_${version}_${os}_${arch}/mink"
[ -f "$binary" ] || die "$tarball does not contain the mink binary"

if [ -z "$install_dir" ]; then
	if [ -d /usr/local/bin ] && [ -w /usr/local/bin ]; then
		install_dir=/usr/local/bin
	else
		install_dir=$HOME/.local/bin
	fi
fi
mkdir -p "$install_dir" || die "cannot create $install_dir"

if command -v install >/dev/null 2>&1; then
	install -m 0755 "$binary" "$install_dir/mink" || die "cannot write $install_dir/mink"
else
	cp "$binary" "$install_dir/mink" || die "cannot write $install_dir/mink"
	chmod 0755 "$install_dir/mink" || die "cannot chmod $install_dir/mink"
fi

case :$PATH: in
*:$install_dir:*) ;;
*)
	# The line above is meant to be pasted, so $PATH has to stay literal.
	# shellcheck disable=SC2016
	printf 'Add %s to PATH:\n  export PATH="%s:$PATH"\n' "$install_dir" "$install_dir"
	;;
esac
printf 'Installed mink %s to %s/mink\n' "$version" "$install_dir"
