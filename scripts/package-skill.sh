#!/usr/bin/env bash
#
# package-skill.sh - package skill/ as a standalone, downloadable skill.
#
# The archives hold a single top-level fdroid-repo/ directory, so extracting
# one and moving that directory into a skills folder installs the skill with
# no clone of this repository. Attached to every GitHub release, they are
# also what scripts/install-skill.sh --version downloads (checksum-verified
# against dist/CHECKSUMS.txt).
#
# Usage:
#   ./scripts/package-skill.sh [--version X.Y.Z] [--out DIR]
#
# Outputs (default DIR: ./dist):
#   fdroid-repo-skill-<version>.tar.gz
#   fdroid-repo-skill-<version>.zip
#
# Appends SHA-256 lines for the archives to DIR/CHECKSUMS.txt (replacing
# stale lines for the same filenames, if any).
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"

MODULE_VERSION="$(sed -n 's/.*Version = "\([^"]*\)".*/\1/p' "$REPO_ROOT/internal/version/version.go" | head -1)"
VERSION="${MODULE_VERSION}"
if [ -z "$VERSION" ]; then
  echo "error: could not determine version from internal/version/version.go (use --version)" >&2
  exit 2
fi
OUT="$REPO_ROOT/dist"

usage() {
  cat <<'EOF'
Usage:
  package-skill.sh [--version X.Y.Z] [--out DIR]

Packages skill/ as fdroid-repo-skill-<version>.tar.gz and .zip in DIR
(default: ./dist), each holding a top-level fdroid-repo/ directory.
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --version)
      [ $# -ge 2 ] || { echo "error: --version needs an argument" >&2; exit 2; }
      VERSION="$2"; shift 2 ;;
    --out)
      [ $# -ge 2 ] || { echo "error: --out needs an argument" >&2; exit 2; }
      OUT="$2"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown argument: $1 (try --help)" >&2; exit 2 ;;
  esac
done

VERSION="${VERSION#v}"
if ! printf '%s' "$VERSION" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9.+-]+)?$'; then
  echo "error: invalid --version '$VERSION' (want MAJOR.MINOR.PATCH with an optional -prerelease suffix)" >&2
  exit 2
fi

# Canonicalize --out to an absolute path: the zip and checksum steps cd
# elsewhere, so a relative --out would resolve against the wrong directory.
mkdir -p "$OUT"
OUT="$(cd "$OUT" && pwd)"
[ -f "$REPO_ROOT/skill/SKILL.md" ] || {
  echo "error: $REPO_ROOT/skill/SKILL.md not found" >&2; exit 1; }
# The .zip needs either the zip binary or python3 (its zipfile module).
if ! command -v zip >/dev/null 2>&1 && ! command -v python3 >/dev/null 2>&1; then
  echo "error: zip or python3 is required to build the .zip archive" >&2; exit 1
fi

STAGE="$(mktemp -d "${TMPDIR:-/tmp}/package-skill.XXXXXX")"
trap 'rm -rf "$STAGE"' EXIT
mkdir -p "$STAGE/fdroid-repo"
cp -R "$REPO_ROOT/skill/." "$STAGE/fdroid-repo/"

TAR_NAME="fdroid-repo-skill-$VERSION.tar.gz"
ZIP_NAME="fdroid-repo-skill-$VERSION.zip"
rm -f "$OUT/$TAR_NAME" "$OUT/$ZIP_NAME"

# Normalize file timestamps so the archives are reproducible: the tar
# itself uses a fixed mtime and gzip -n omits the header timestamp.
find "$STAGE/fdroid-repo" -exec touch -h -t 198001010000 {} +
tar --sort=name --owner=0 --group=0 --numeric-owner --mtime='UTC 1970-01-01' \
  -cf - -C "$STAGE" fdroid-repo | gzip -n > "$OUT/$TAR_NAME"
rm -f "$OUT/$ZIP_NAME"
if command -v zip >/dev/null 2>&1; then
  ( cd "$STAGE" && zip -q -X -r "$OUT/$ZIP_NAME" fdroid-repo )
else
  # Fallback without the zip binary: deterministic python3 zipfile output.
  python3 - "$STAGE" "$OUT/$ZIP_NAME" <<'PY'
import os, sys, zipfile
stage, out = sys.argv[1], sys.argv[2]
with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as z:
    for root, dirs, files in os.walk(os.path.join(stage, "fdroid-repo")):
        dirs.sort()
        for name in sorted(files):
            path = os.path.join(root, name)
            info = zipfile.ZipInfo(os.path.relpath(path, stage), date_time=(1980, 1, 1, 0, 0, 0))
            info.external_attr = 0o644 << 16
            info.compress_type = zipfile.ZIP_DEFLATED
            z.writestr(info, open(path, "rb").read())
PY
fi

# Self-check: the archives must extract to a valid skill.
VERIFY="$(mktemp -d "${TMPDIR:-/tmp}/package-skill-verify.XXXXXX")"
trap 'rm -rf "$STAGE" "$VERIFY"' EXIT
tar -xzf "$OUT/$TAR_NAME" -C "$VERIFY"
[ -f "$VERIFY/fdroid-repo/SKILL.md" ] || {
  echo "error: $TAR_NAME does not contain fdroid-repo/SKILL.md" >&2; exit 1; }
grep -q '^name: fdroid-repo$' "$VERIFY/fdroid-repo/SKILL.md" || {
  echo "error: packaged SKILL.md does not declare 'name: fdroid-repo'" >&2; exit 1; }
if command -v unzip >/dev/null 2>&1; then
  unzip -l "$OUT/$ZIP_NAME" | grep -q 'fdroid-repo/SKILL.md$' || {
    echo "error: $ZIP_NAME does not contain fdroid-repo/SKILL.md" >&2; exit 1; }
else
  python3 -m zipfile -l "$OUT/$ZIP_NAME" | grep -q 'fdroid-repo/SKILL.md' || {
    echo "error: $ZIP_NAME does not contain fdroid-repo/SKILL.md" >&2; exit 1; }
fi

# Record checksums (append, replacing stale lines for these two files).
# Match the file name as the exact second field (not a regex), so dots and
# '+' in version names cannot match unrelated lines.
CHECKSUMS="$OUT/CHECKSUMS.txt"
if [ -f "$CHECKSUMS" ]; then
  awk -v tar="$TAR_NAME" -v zip="$ZIP_NAME" \
    'length($0) > length($2) && substr($0, length($0) - length($2) + 1) == $2 && substr($0, length($0) - length($2) - 1, 2) == "  " && ($2 == tar || $2 == zip) { next } { print }' \
    "$CHECKSUMS" > "$STAGE/CHECKSUMS.new"
  mv "$STAGE/CHECKSUMS.new" "$CHECKSUMS"
fi
( cd "$OUT" && sha256sum "$TAR_NAME" "$ZIP_NAME" >> "$CHECKSUMS" )

echo "Packaged skill $VERSION:"
ls -lh "$OUT/$TAR_NAME" "$OUT/$ZIP_NAME"
