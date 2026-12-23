# Run through Git's shell on all platforms. tools/build also embeds this
# script in the marketplace MCP config so it needs no plugin path expansion.
set -eu
version=$1
program=$2
shift 2

# Git runs shell aliases from the worktree root, even in a subdirectory.
if [ -n "${GIT_PREFIX:-}" ]; then cd "./$GIT_PREFIX"; fi

fail() {
    echo "CRUMB $version: $*" >&2
    exit 1
}

case $(uname -s) in
    Linux) os=linux ;;
    Darwin) os=darwin ;;
    MINGW*|MSYS*|CYGWIN*) os=windows ;;
    *) fail "unsupported system: $(uname -s)" ;;
esac
machine=$(uname -m)
if [ "$os" = windows ]; then
    machine=${PROCESSOR_ARCHITEW6432:-${PROCESSOR_ARCHITECTURE:-$machine}}
fi
case $machine in
    x86_64|amd64|AMD64) arch=amd64 ;;
    aarch64|arm64|ARM64) arch=arm64 ;;
    *) fail "unsupported architecture: $machine" ;;
esac

name=crumb_${version}_${os}_$arch
base=$HOME/.cache/crumb/bin
bundle=$base/$name
archive=$name.tar.gz
suffix=
if [ "$os" = windows ]; then
    archive=$name.zip
    suffix=.exe
fi

matches() {
    [ "$("$1$suffix" -version 2>/dev/null)" = "$version" ] &&
        [ "$("$2$suffix" -version 2>/dev/null)" = "$version" ]
}

fetch() {
    curl -q -fsSL --proto '=https' --proto-redir '=https' --connect-timeout 10 \
        --max-time 60 -o "$tmp/$1" "https://github.com/dense-analysis/crumb/releases/download/$version/$1" ||
        fail "could not download $1 from GitHub Releases. Check network access or install both commands on PATH."
}

install_bundle() (
    umask 077
    mkdir -p "$base"
    tmp=$(mktemp -d "$base/.download.XXXXXXXX")
    trap 'rm -r "$tmp"' EXIT
    fetch SHA256SUMS
    fetch "$archive"
    expected=$(awk -v file="$archive" '$2 == file {print $1}' "$tmp/SHA256SUMS")
    if command -v sha256sum >/dev/null; then
        actual=$(sha256sum < "$tmp/$archive")
    else
        actual=$(shasum -a 256 < "$tmp/$archive")
    fi
    [ "$expected" = "${actual%% *}" ] || fail "SHA256SUMS mismatch for $archive"
    if [ "$os" != windows ]; then
        tar -xzf "$tmp/$archive" -C "$tmp"
    elif command -v unzip >/dev/null; then
        unzip -q "$tmp/$archive" -d "$tmp"
    else
        "$SYSTEMROOT/System32/tar.exe" -xf "$tmp/$archive" -C "$tmp"
    fi
    matches "$tmp/$name/crumb" "$tmp/$name/crumb-viewer" || fail "wrong executable versions in $archive"
    # Rename within one filesystem. Another first startup can win the race.
    mv "$tmp/$name" "$base/" 2>/dev/null || [ -d "$bundle" ] || fail "cannot install in $base"
)

if [ ! -d "$bundle" ]; then
    if matches crumb crumb-viewer; then exec "$program$suffix" "$@"; fi
    install_bundle
fi
matches "$bundle/crumb" "$bundle/crumb-viewer" || fail "invalid installation, remove $bundle and retry"
export PATH="$bundle:$PATH"
exec "$bundle/$program$suffix" "$@"
