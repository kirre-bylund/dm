#!/bin/sh
# install.sh downloads the dm release for this machine, proves it against the
# checksums the release publishes, and puts the binary on the PATH.
#
#   sh scripts/install.sh
#
# dm targets Linux and macOS only, amd64 and arm64. Any other pair is refused
# before anything is downloaded.
#
# A release also publishes this script, so a machine without a checkout runs
# the same code:
#
#   curl -fsSL https://github.com/ladydascalie/dm/releases/latest/download/install.sh | sh
#
# The copy a release publishes carries two stamps: the tag it was cut from and
# the sha256 of that release's checksums.txt. The manifest is checked against
# the digest the script carries, so a swapped manifest is refused. A checkout
# copy carries placeholders, and says so at run time.
#
# Environment:
#   DM_INSTALL_DIR  where dm lands, default $HOME/.local/bin
#   DM_VERSION      a tag to install, with or without the leading v; default
#                   is the latest release
#   DM_RELEASE_URL  the release base, default GitHub's releases URL
#   DM_DIST_DIR     a directory that holds the tarball and checksums.txt,
#                   which is what `make dist` writes, instead of a download
#
# The tar and checksum tools are the only dependencies. curl or wget is needed
# for a download, and it is skipped when DM_DIST_DIR is set.
set -eu

# The release stamps these two lines. A placeholder means this is a checkout
# copy, which serves whichever release DM_VERSION names and trusts the
# checksums.txt it downloads.
release_tag=__RELEASE_TAG__
checksums_sha256=__CHECKSUMS_SHA256__

usage() {
	printf 'usage: sh scripts/install.sh\n'
	printf 'environment: DM_INSTALL_DIR, DM_VERSION, DM_RELEASE_URL, DM_DIST_DIR\n'
}

say() { printf 'install: %s\n' "$*"; }
warn() { printf 'install: warning: %s\n' "$*" >&2; }
die() {
	printf 'install: %s\n' "$*" >&2
	exit 1
}

case ${1:-} in
-h | --help)
	usage
	exit 0
	;;
"") ;;
*)
	die "install takes no argument: set DM_INSTALL_DIR or DM_VERSION instead"
	;;
esac

system=$(uname -s 2>/dev/null || true)
case $system in
Linux) goos=linux ;;
Darwin) goos=darwin ;;
*)
	die "dm targets Linux and macOS only: this is ${system:-an unknown system}"
	;;
esac

machine=$(uname -m 2>/dev/null || true)
case $machine in
x86_64 | amd64) goarch=amd64 ;;
aarch64 | arm64) goarch=arm64 ;;
*)
	die "dm ships amd64 and arm64 only: this is ${machine:-an unknown machine}"
	;;
esac

tarball=dm_${goos}_${goarch}.tar.gz
dir=${DM_INSTALL_DIR:-$HOME/.local/bin}
[ -n "$dir" ] || die "DM_INSTALL_DIR is empty"

tmp=$(mktemp -d "${TMPDIR:-/tmp}/dm-install.XXXXXX") || die "cannot make a temp directory"
trap 'rm -rf "$tmp"' EXIT HUP INT TERM

fetch() {
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --retry 2 -o "$2" "$1"
	elif command -v wget >/dev/null 2>&1; then
		wget -q -O "$2" "$1"
	else
		die "curl or wget is needed to download $1"
	fi
}

if [ -n "${DM_DIST_DIR:-}" ]; then
	say "reading $tarball from $DM_DIST_DIR"
	get() {
		cp "$DM_DIST_DIR/$1" "$2" || die "no $1 in $DM_DIST_DIR"
	}
else
	base=${DM_RELEASE_URL:-https://github.com/ladydascalie/dm/releases}
	# A stamped script belongs to one tag. Installing another version from it
	# would compare that release's manifest with this tag's digest, so refuse
	# by name instead of failing the digest check with a riddle.
	case $release_tag in
	'' | *[!0-9A-Za-z.+-]*) ;;
	*)
		if [ -n "${DM_VERSION:-}" ] && [ "v${DM_VERSION#v}" != "$release_tag" ]; then
			die "this install.sh is stamped for $release_tag: fetch that release's install.sh, or run a checkout copy, to install ${DM_VERSION}"
		fi
		;;
	esac
	base=${base%/}
	if [ -n "${DM_VERSION:-}" ]; then
		base=$base/download/v${DM_VERSION#v}
	else
		base=$base/latest/download
	fi
	say "downloading $tarball from $base"
	get() {
		fetch "$base/$1" "$2" || die "cannot download $base/$1"
	}
fi

get "$tarball" "$tmp/$tarball"
get checksums.txt "$tmp/checksums.txt"

sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d' ' -f1
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | cut -d' ' -f1
	elif command -v openssl >/dev/null 2>&1; then
		openssl dgst -sha256 "$1" | sed 's/.*= *//'
	else
		die "no sha256 tool: install sha256sum, shasum or openssl"
	fi
}

# A published copy carries the sha256 of the checksums.txt it was stamped
# with, so the manifest is checked against a digest the script itself holds.
# A checkout copy carries a placeholder and trusts the file as downloaded.
case $checksums_sha256 in
'' | *[!0-9a-f]*)
	warn "this install.sh copy is not stamped: checksums.txt is trusted as downloaded"
	;;
*)
	got_manifest=$(sha256 "$tmp/checksums.txt")
	[ "$got_manifest" = "$checksums_sha256" ] ||
		die "checksums.txt is not the file this script was stamped with: the script says $checksums_sha256, the download is $got_manifest"
	say "checksums.txt matches the digest this script was stamped with"
	;;
esac

# checksums.txt is in sha256sum format: the digest, two spaces, the file name.
# A name may carry the binary-mode star, so drop it before comparing.
want=$(awk -v name="$tarball" '
	{ file = $2; sub(/^\*/, "", file); if (file == name) print $1 }
' "$tmp/checksums.txt")
[ -n "$want" ] || die "checksums.txt has no line for $tarball"
got=$(sha256 "$tmp/$tarball")
[ "$got" = "$want" ] || die "sha256 mismatch on $tarball: the release says $want, the download is $got"
say "sha256 $got matches checksums.txt"

# The release tarball holds one regular file, dm, at its root.
members=$(tar -tzf "$tmp/$tarball" | sed 's|^\./||')
[ "$members" = dm ] || die "$tarball does not hold one file named dm: $(printf '%s' "$members" | tr '\n' ' ')"
tar -xzf "$tmp/$tarball" -C "$tmp"

# Copy beside the target and rename it over, so an installed dm that is running
# is replaced in one step rather than truncated under a live client or server.
mkdir -p "$dir" || die "cannot create $dir"
staged=$dir/.dm.new.$$
cp "$tmp/dm" "$staged" || die "cannot write $staged"
chmod 0755 "$staged" || die "cannot make $staged executable"
mv -f "$staged" "$dir/dm" || {
	rm -f "$staged"
	die "cannot move $staged to $dir/dm"
}
target=$dir/dm
say "installed $target"

# Run what was installed, not what is on the PATH: an older dm may be first.
built=$("$target" version) || die "the installed dm does not run: $built"
say "$built"

if "$target" help 2>/dev/null | grep -Eq '^  dm doctor( |$)'; then
	"$target" doctor || warn "dm doctor reported a problem: the install stands, fix what it names"
else
	say "this dm has no doctor verb: the version line above is the whole check"
fi

# Provision is best effort. The install stands whatever it reports, because a
# harness root may be absent and dm can be provisioned later.
if ! "$target" provision; then
	warn "dm provision did not finish: run dm provision from a dm checkout once your harness is there"
fi

case ":${PATH}:" in
*":$dir:"*) ;;
*) warn "$dir is not on PATH: add it to your shell profile" ;;
esac
