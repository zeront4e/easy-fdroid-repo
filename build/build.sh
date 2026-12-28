#!/usr/bin/env bash
#
# build.sh - build self-contained easy-fdroid-repo binaries for Linux
# (amd64 + arm64).
#
# The tool is pure Go (standard library only), so both targets are
# cross-compiled with CGO disabled from any host with a Go toolchain.
# Version is read from internal/version/version.go unless --version pins
# one, and is stamped into the binary with -ldflags -X.
#
# Outputs (in ./dist):
#   easy-fdroid-repo-linux-amd64
#   easy-fdroid-repo-linux-arm64
#   CHECKSUMS.txt   SHA-256 of every binary above
#
# Usage:
#   ./build/build.sh                    build amd64 + arm64
#   ./build/build.sh --arch amd64       only build for the given arch
#   ./build/build.sh --arch arm64       (amd64|arm64|both)
#   ./build/build.sh --version 1.2.3    pin a specific version into the binary
set -euo pipefail

# Resolve the repo root and cd there first: the version is read from
# internal/version/version.go, which must be found regardless of the
# caller's working directory.
REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$REPO_ROOT"

MODULE_VERSION="$(sed -n 's/.*Version = "\([^"]*\)".*/\1/p' internal/version/version.go | head -1)"
VERSION=""
ARCH_ARG="both"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --version)
      [ $# -ge 2 ] || { echo "error: --version needs an argument" >&2; exit 2; }
      VERSION="$2"; shift 2 ;;
    --arch)
      [ $# -ge 2 ] || { echo "error: --arch needs an argument" >&2; exit 2; }
      ARCH_ARG="$2"; shift 2 ;;
    -h|--help) grep '^# ' "$0" | sed 's/^# //'; exit 0 ;;
    *) echo "unknown argument: $1" >&2; exit 2 ;;
  esac
done
VERSION="${VERSION:-${MODULE_VERSION}}"
if [ -z "$VERSION" ]; then
  echo "error: could not determine version from internal/version/version.go (use --version)" >&2
  exit 2
fi
VERSION="${VERSION#v}"
if ! printf '%s' "$VERSION" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9.+-]+)?$'; then
  echo "error: invalid --version '$VERSION' (want MAJOR.MINOR.PATCH with an optional -prerelease suffix)" >&2
  exit 2
fi

declare -a TARGETS=()
case "$ARCH_ARG" in
  amd64) TARGETS=(linux/amd64) ;;
  arm64) TARGETS=(linux/arm64) ;;
  both)  TARGETS=(linux/amd64 linux/arm64) ;;
  *) echo "invalid --arch: $ARCH_ARG (want amd64|arm64|both)" >&2; exit 2 ;;
esac

LD_FLAGS="-s -w -X github.com/zeront4e/easy-fdroid-repo/internal/version.Version=${VERSION}"

# Build into a staging directory and only replace dist/ once every target
# succeeded, so a failed build does not destroy the last good artifacts.
DIST="$REPO_ROOT/dist"
STAGE="$(mktemp -d "${TMPDIR:-/tmp}/easy-fdroid-repo-build.XXXXXX")"
trap 'rm -rf "$STAGE"' EXIT

echo "easy-fdroid-repo build  version=${VERSION}  native=$(go env GOOS)/$(go env GOARCH)"
for t in "${TARGETS[@]}"; do
  IFS=/ read -r goos goarch <<<"$t"
  out="$STAGE/easy-fdroid-repo-${goos}-${goarch}"
  echo "  -> $(basename "$out")  goos=${goos} goarch=${goarch} cgo=0"
  if ! GOOS="$goos" GOARCH="$goarch" CGO_ENABLED=0 go build -trimpath -ldflags "$LD_FLAGS" -o "$out" ./cmd/easy-fdroid-repo; then
    echo "error: build failed for ${goos}/${goarch}" >&2
    exit 1
  fi
  printf '       %s  %s\n' "$(du -h "$out" | cut -f1)" "$out"
done

mkdir -p "$DIST"
# Only replace the architectures built in this run: a single-arch build
# must not delete a previously built binary of the other architecture.
for t in "${TARGETS[@]}"; do
  IFS=/ read -r goos goarch <<<"$t"
  rm -f "$DIST/easy-fdroid-repo-${goos}-${goarch}"
done
cp "$STAGE"/easy-fdroid-repo-linux-* "$DIST"/

# Checksums over every binary in dist/ (the file is written last, so it
# never hashes itself).
(
  cd "$DIST"
  sha256sum easy-fdroid-repo-linux-* > CHECKSUMS.txt
)
cat "$DIST/CHECKSUMS.txt"
echo
echo "Artifacts in: $DIST"
ls -1 "$DIST"
