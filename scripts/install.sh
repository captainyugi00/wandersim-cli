#!/bin/sh
# Install or upgrade wandersim on Linux and macOS.
#
#   curl -fsSL https://raw.githubusercontent.com/captainyugi00/wandersim-cli/main/scripts/install.sh | sh
#
# Options (flags after `sh -s --`, or environment variables):
#   --version vX.Y.Z   INSTALL_WANDERSIM_VERSION   release to install (default: latest)
#   --dir DIR          INSTALL_WANDERSIM_DIR       install directory (default: ~/.local/bin)
#   --no-setup         INSTALL_WANDERSIM_NO_SETUP=1  skip `wandersim setup` (sidecar Python, obscura)
#
# The variables are not prefixed WANDERSIM_: that prefix is reserved for
# the CLI's own configuration overrides.
#
# Re-running upgrades in place. Needs curl or wget, tar, and sha256sum or
# shasum. If cosign is installed and the release ships a signature for
# checksums.txt, the signature is verified too.
set -eu

REPO="captainyugi00/wandersim-cli"
BINARY="wandersim"
BASE="https://github.com/${REPO}/releases"
IDENTITY="^https://github.com/${REPO}/\\.github/workflows/release\\.yml@"
ISSUER="https://token.actions.githubusercontent.com"

version="${INSTALL_WANDERSIM_VERSION:-}"
dir="${INSTALL_WANDERSIM_DIR:-${HOME}/.local/bin}"
setup="yes"
[ -n "${INSTALL_WANDERSIM_NO_SETUP:-}" ] && setup="no"

say() { printf 'wandersim-install: %s\n' "$*"; }
die() {
	printf 'wandersim-install: error: %s\n' "$*" >&2
	exit 1
}

while [ $# -gt 0 ]; do
	case "$1" in
	--version)
		[ $# -ge 2 ] || die "--version needs a value"
		version="$2"
		shift 2
		;;
	--dir)
		[ $# -ge 2 ] || die "--dir needs a value"
		dir="$2"
		shift 2
		;;
	--no-setup)
		setup="no"
		shift
		;;
	-h | --help)
		sed -n '2,16p' "$0" 2>/dev/null || true
		exit 0
		;;
	*) die "unknown option: $1" ;;
	esac
done

case "$(uname -s)" in
Linux) os="linux" ;;
Darwin) os="darwin" ;;
*) die "unsupported OS $(uname -s); on Windows use scripts/install.ps1" ;;
esac
case "$(uname -m)" in
x86_64 | amd64) arch="amd64" ;;
aarch64 | arm64) arch="arm64" ;;
*) die "unsupported architecture $(uname -m)" ;;
esac

# fetch URL FILE downloads URL to FILE.
if command -v curl >/dev/null 2>&1; then
	fetch() { curl -fsSL --retry 3 -o "$2" "$1"; }
elif command -v wget >/dev/null 2>&1; then
	fetch() { wget -q -O "$2" "$1"; }
else
	die "needs curl or wget"
fi

if command -v sha256sum >/dev/null 2>&1; then
	sha256() { sha256sum "$1" | cut -d' ' -f1; }
elif command -v shasum >/dev/null 2>&1; then
	sha256() { shasum -a 256 "$1" | cut -d' ' -f1; }
else
	die "needs sha256sum or shasum to verify the download"
fi

tmp="$(mktemp -d 2>/dev/null || mktemp -d -t wandersim)"
trap 'rm -rf "$tmp"' EXIT
trap 'exit 130' INT TERM

# Without a pinned version, checksums.txt of the latest release (a plain
# redirect, no API token) names the archive and so the version.
if [ -z "$version" ]; then
	say "resolving the latest release"
	fetch "${BASE}/latest/download/checksums.txt" "$tmp/checksums.txt" ||
		die "could not download ${BASE}/latest/download/checksums.txt"
	archive="$(grep "_${os}_${arch}\\.tar\\.gz\$" "$tmp/checksums.txt" | head -n1 | awk '{print $2}')"
	[ -n "$archive" ] || die "the latest release has no archive for ${os}/${arch}"
	version="${archive#"${BINARY}_"}"
	version="v${version%"_${os}_${arch}.tar.gz"}"
fi
case "$version" in
v*) ;;
*) version="v${version}" ;;
esac
archive="${BINARY}_${version#v}_${os}_${arch}.tar.gz"
url="${BASE}/download/${version}"

say "installing ${BINARY} ${version} (${os}/${arch}) into ${dir}"
fetch "${url}/checksums.txt" "$tmp/checksums.txt" || die "release ${version} not found at ${url}"
fetch "${url}/${archive}" "$tmp/${archive}" || die "could not download ${url}/${archive}"

if command -v cosign >/dev/null 2>&1; then
	if fetch "${url}/checksums.txt.sigstore.json" "$tmp/checksums.txt.sigstore.json" 2>/dev/null; then
		cosign verify-blob --bundle "$tmp/checksums.txt.sigstore.json" \
			--certificate-identity-regexp "$IDENTITY" \
			--certificate-oidc-issuer "$ISSUER" \
			"$tmp/checksums.txt" >/dev/null 2>&1 ||
			die "the cosign signature of checksums.txt does not verify"
		say "cosign signature of checksums.txt verified"
	else
		say "note: release ${version} has no cosign signature; skipped"
	fi
else
	say "note: cosign not found; skipped the signature check (sha-256 is still verified)"
fi

want="$(awk -v f="$archive" '$2 == f {print $1}' "$tmp/checksums.txt")"
[ -n "$want" ] || die "checksums.txt has no entry for ${archive}"
got="$(sha256 "$tmp/${archive}")"
[ "$want" = "$got" ] || die "sha-256 mismatch for ${archive}: want ${want}, got ${got}"
say "sha-256 verified"

mkdir -p "$tmp/x"
tar -xzf "$tmp/${archive}" -C "$tmp/x"
[ -f "$tmp/x/${BINARY}" ] || die "${archive} has no ${BINARY} binary"
mkdir -p "$dir"
# Copy then rename, so a running wandersim keeps its file and the swap is
# atomic.
cp "$tmp/x/${BINARY}" "$dir/.${BINARY}.new"
chmod 0755 "$dir/.${BINARY}.new"
mv -f "$dir/.${BINARY}.new" "$dir/${BINARY}"

"$dir/${BINARY}" --version

# Releases that know `setup` list it in their help; older ones would
# start the interactive shell instead.
if [ "$setup" = "yes" ] && "$dir/${BINARY}" --help 2>&1 | grep -q 'setup'; then
	"$dir/${BINARY}" setup || say "note: setup did not finish; run '${BINARY} setup' or '${BINARY} doctor' later"
fi

case ":${PATH}:" in
*":${dir}:"*) ;;
*)
	say "${dir} is not on your PATH; add this line to your shell profile:"
	printf "\n    export PATH=\"%s:\$PATH\"\n\n" "$dir"
	;;
esac
say "done: run '${BINARY}' to start"
