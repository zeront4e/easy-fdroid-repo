#!/bin/sh
# install-skill.sh - install the fdroid-repo agent skill (skill/) from
# https://github.com/zeront4e/easy-fdroid-repo, without cloning the repo.
#
# Pipe it from the internet, or run it from a clone:
#
#   curl -fsSL https://raw.githubusercontent.com/zeront4e/easy-fdroid-repo/main/scripts/install-skill.sh | sh -s -- --global
#   curl -fsSL https://raw.githubusercontent.com/zeront4e/easy-fdroid-repo/main/scripts/install-skill.sh | sh -s -- --project . --version 1.0.0
#   ./scripts/install-skill.sh --project . [--version 1.0.0]
#
# --version downloads the checksummed skill archive attached to that GitHub
# release. Without --version, the skill is fetched from the --ref (default:
# main) as a GitHub archive tarball, so there is no release to wait for.
# Re-running the installer updates an existing installation in place.
#
# Environment overrides (for forks and tests):
#   EASY_FDROID_REPO          owner/repo slug (default: zeront4e/easy-fdroid-repo)
#   EASY_FDROID_ARCHIVE_BASE  base for /archive/refs/... downloads
#                             (default: https://github.com/<owner>/<repo>)
#   EASY_FDROID_RELEASE_BASE  base for /<tag>/... release downloads
#                             (default: https://github.com/<owner>/<repo>/releases/download)
#   EASY_FDROID_ALLOW_UNVERIFIED_SOURCE=1
#                             permit the --version fallback to the
#                             unverified source archive when no checksummed
#                             skill archive exists for that version

set -eu

REPO="${EASY_FDROID_REPO:-zeront4e/easy-fdroid-repo}"
ARCHIVE_BASE="${EASY_FDROID_ARCHIVE_BASE:-https://github.com/$REPO}"
RELEASE_BASE="${EASY_FDROID_RELEASE_BASE:-https://github.com/$REPO/releases/download}"

MODE="global"
TOOL="opencode"
PROJECT_DIR=""
DEST=""
VERSION=""
REF="main"

usage() {
  cat <<'EOF'
Usage:
  install-skill.sh [--global | --project DIR] [--tool opencode|claude]
                   [--version X.Y.Z | --ref REF] [--dest PATH]

  --global            Install for all projects (default).
  --project DIR       Install into DIR for one project only.
  --tool TOOL         Skills layout: opencode (default) or claude.
  --version X.Y.Z     Install that release (checksummed skill archive).
  --ref REF           Branch or tag to fetch when no --version (default: main).
  --dest PATH         Explicit destination directory (overrides the rest).
  -h, --help          Show this help.

Examples:
  curl -fsSL https://raw.githubusercontent.com/zeront4e/easy-fdroid-repo/main/scripts/install-skill.sh | sh -s -- --global
  curl -fsSL https://raw.githubusercontent.com/zeront4e/easy-fdroid-repo/main/scripts/install-skill.sh | sh -s -- --project . --version 1.0.0
EOF
}

die() {
  echo "error: $*" >&2
  exit 1
}

while [ $# -gt 0 ]; do
  case "$1" in
    --global) MODE="global"; shift ;;
    --project)
      [ $# -ge 2 ] || die "--project needs a directory argument"
      MODE="project"; PROJECT_DIR="$2"; shift 2 ;;
    --tool)
      [ $# -ge 2 ] || die "--tool needs an argument (opencode|claude)"
      TOOL="$2"; shift 2 ;;
    --version)
      [ $# -ge 2 ] || die "--version needs an argument (e.g. 1.0.0)"
      VERSION="${2#v}"; shift 2 ;;
    --ref)
      [ $# -ge 2 ] || die "--ref needs an argument (branch or tag)"
      REF="$2"; shift 2 ;;
    --dest)
      [ $# -ge 2 ] || die "--dest needs a path argument"
      DEST="$2"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) die "unknown argument: $1 (try --help)" ;;
  esac
done

case "$TOOL" in
  opencode|claude) ;;
  *) die "--tool must be opencode or claude, got '$TOOL'" ;;
esac
if [ -n "$VERSION" ]; then
  # Require a full MAJOR.MINOR.PATCH version: a bare ".." or a path-like
  # value must never be interpolated into a download URL.
  printf '%s' "$VERSION" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9.+-]+)?$' \
    || die "invalid --version '$VERSION' (want e.g. 1.0.0)"
fi
# A ref is used as a URL path segment: allow branch/tag names (including
# slashes for e.g. feature/foo) but reject anything that could traverse
# or reshape the URL.
case "$REF" in
  ''|/*|*/|*//*|*'..'*|*[!A-Za-z0-9._/-]*)
    die "invalid --ref '$REF' (want a branch or tag name)" ;;
esac

# Expand a leading ~ manually: sh does not do it inside quoted arguments.
case "$DEST" in
  '~/'*) DEST="$HOME/${DEST#\~/}" ;;
  '~') DEST="$HOME" ;;
esac

if [ -z "$DEST" ]; then
  case "$MODE" in
    global)
      [ -n "${HOME:-}" ] || die "HOME is not set; use --dest instead of --global"
      case "$TOOL" in
        opencode) DEST="${XDG_CONFIG_HOME:-$HOME/.config}/opencode/skills/fdroid-repo" ;;
        claude)   DEST="$HOME/.claude/skills/fdroid-repo" ;;
      esac
      ;;
    project)
      case "$PROJECT_DIR" in
        /*) project="$PROJECT_DIR" ;;
        *)  project="$PWD/$PROJECT_DIR" ;;
      esac
      case "$TOOL" in
        opencode) DEST="$project/.opencode/skills/fdroid-repo" ;;
        claude)   DEST="$project/.claude/skills/fdroid-repo" ;;
      esac
      ;;
  esac
fi

command -v curl >/dev/null 2>&1 || die "curl is required but was not found on PATH"
command -v tar >/dev/null 2>&1 || die "tar is required but was not found on PATH"

WORKDIR="$(mktemp -d "${TMPDIR:-/tmp}/install-skill.XXXXXX")"
trap 'rm -rf "$WORKDIR"' EXIT INT TERM

download() {
  # download URL DESTFILE - returns 0 on success, 2 on HTTP 404 (the only
  # case callers may treat as "try the next spelling"), and 1 on any other
  # failure. Never keeps a partial file.
  code="$(curl -sSL --retry 3 -o "$2" -w '%{http_code}' "$1" 2>/dev/null)" \
    || { rm -f "$2"; return 1; }
  case "$code" in
    200) return 0 ;;
    404) rm -f "$2"; return 2 ;;
    *) rm -f "$2"; return 1 ;;
  esac
}

sha256_of() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print $1}'
  else
    die "sha256sum or shasum is required to verify --version downloads"
  fi
}

verify_checksum() {
  # verify_checksum CHECKSUMS_FILE FILE - the line is "<hash>  <basename>".
  # Match the file name as the exact second field (not a regex), so dots
  # and '+' in the name cannot match a different entry.
  base="$(basename "$2")"
  want="$(awk -v name="$base" '$2 == name { print $1; exit }' "$1")"
  [ -n "$want" ] || die "no CHECKSUMS.txt entry for $base; refusing to install unverified"
  got="$(sha256_of "$2")"
  [ "$got" = "$want" ] || die "checksum mismatch for $(basename "$2") (expected $want, got $got); refusing to install"
}

# check_tarball rejects archives containing non-regular/non-directory
# members (symlinks, hardlinks, device nodes) or absolute / ".." paths
# before anything is extracted, rather than relying on the tar
# implementation's own path protections. Listings are written to files
# first so a failing tar cannot be masked by an empty awk input, and
# names are checked as whole lines (not a fixed awk field, which breaks
# on filenames containing spaces).
check_tarball() {
  if ! tar -tvzf "$1" > "$WORKDIR/.tar-tv"; then
    die "downloaded archive is not a readable tarball; refusing to install"
  fi

  if ! tar -tzf "$1" > "$WORKDIR/.tar-names"; then
    die "downloaded archive is not a readable tarball; refusing to install"
  fi

  if ! awk '{ type = substr($1, 1, 1); if (type != "-" && type != "d") bad = 1 } END { exit(bad ? 1 : 0) }' "$WORKDIR/.tar-tv"; then
    die "downloaded archive contains unsafe entries (symlink, hardlink, device or other special member); refusing to install"
  fi

  if ! awk '{ if ($0 ~ /^\//) bad = 1; if ($0 ~ /(^|\/)\.\.(\/|$)/) bad = 1 } END { exit(bad ? 1 : 0) }' "$WORKDIR/.tar-names"; then
    die "downloaded archive contains unsafe entries (absolute or '..' path); refusing to install"
  fi
}

install_from_tarball() {
  # install_from_tarball TARBALL EXTRACT_SUBDIR LABEL
  # EXTRACT_SUBDIR is "fdroid-repo" for release archives and the
  # "<repo>-<ref>" top directory for GitHub archive tarballs.
  check_tarball "$1"
  tar -xzf "$1" -C "$WORKDIR"
  # Release archives put the skill at fdroid-repo/; GitHub source archives
  # put it at <repo>-<ref>/skill/.
  if [ "$2" = "fdroid-repo" ]; then
    src="$WORKDIR/fdroid-repo"
  else
    src=""
    for d in "$WORKDIR"/*/skill; do
      if [ -f "$d/SKILL.md" ]; then src="$d"; break; fi
    done
  fi
  [ -n "$src" ] && [ -f "$src/SKILL.md" ] || die "skill not found in downloaded archive ($3)"
  [ -f "$src/references/fdroid-format.md" ] || die "downloaded skill is incomplete: references/fdroid-format.md missing ($3)"
  grep -q '^name: fdroid-repo$' "$src/SKILL.md" || die "downloaded SKILL.md does not declare 'name: fdroid-repo' ($3)"

  parent="$(dirname "$DEST")"
  mkdir -p "$parent"
  staging="$parent/.fdroid-repo.install.$$"
  backup="$parent/.fdroid-repo.backup.$$"
  rm -rf "$staging" "$backup"
  cp -R "$src" "$staging"

  if [ -L "$DEST" ]; then
    echo "Replacing symlink at $DEST with a real copy."
    rm "$DEST"
    mv "$staging" "$DEST"
  elif [ -e "$DEST" ]; then
    mv "$DEST" "$backup"
    if mv "$staging" "$DEST"; then
      rm -rf "$backup"
    else
      mv "$backup" "$DEST"
      die "could not install to $DEST; previous installation was kept"
    fi
  else
    mv "$staging" "$DEST"
  fi
  [ -f "$DEST/SKILL.md" ] || die "installation finished but $DEST/SKILL.md is missing"
  echo "Installed fdroid-repo skill ($3) to:"
  echo "  $DEST"
  echo
  echo "Restart or reload your agent, then ask it to use the fdroid-repo skill"
  echo "(for example: 'Set up F-Droid publishing for this app')."
  echo "To update: re-run this installer, optionally with --version <newer>."
}

if [ -n "$VERSION" ]; then
  ARCHIVE_NAME="fdroid-repo-skill-$VERSION.tar.gz"
  installed=""
  for tag in "v$VERSION" "$VERSION"; do
    rc=0; download "$RELEASE_BASE/$tag/$ARCHIVE_NAME" "$WORKDIR/$ARCHIVE_NAME" || rc=$?
    if [ "$rc" -eq 0 ]; then
      crc=0; download "$RELEASE_BASE/$tag/CHECKSUMS.txt" "$WORKDIR/CHECKSUMS.txt" || crc=$?
      if [ "$crc" -eq 0 ]; then
        verify_checksum "$WORKDIR/CHECKSUMS.txt" "$WORKDIR/$ARCHIVE_NAME"
        install_from_tarball "$WORKDIR/$ARCHIVE_NAME" fdroid-repo "release $VERSION, checksum verified"
        installed=1
        break
      fi
      rm -f "$WORKDIR/$ARCHIVE_NAME" "$WORKDIR/CHECKSUMS.txt"
      if [ "$crc" -eq 2 ]; then
        die "found $ARCHIVE_NAME for tag $tag but CHECKSUMS.txt is missing; refusing to install unverified"
      fi
      die "could not download CHECKSUMS.txt for tag $tag from $RELEASE_BASE (network/server error)"
    elif [ "$rc" -ne 2 ]; then
      # Only a confirmed 404 may fall through to the next tag spelling or
      # the source-archive fallback; other failures (network, 5xx) must
      # not silently downgrade a --version install to an unverified one.
      die "could not download $ARCHIVE_NAME for tag $tag from $RELEASE_BASE (network/server error)"
    fi
    rm -f "$WORKDIR/$ARCHIVE_NAME" "$WORKDIR/CHECKSUMS.txt"
  done
  if [ -z "$installed" ]; then
    # Old releases predate the skill archive: fall back to that version's
    # source archive, where the skill still lives under skill/. That
    # archive is NOT checksum-verified, so never fall back silently: the
    # caller must opt in explicitly with EASY_FDROID_ALLOW_UNVERIFIED_SOURCE=1.
    if [ "${EASY_FDROID_ALLOW_UNVERIFIED_SOURCE:-}" != "1" ]; then
      die "no checksummed skill archive found for version $VERSION; refusing to install the unverified source archive (set EASY_FDROID_ALLOW_UNVERIFIED_SOURCE=1 only if you accept an unverified install)"
    fi

    echo "warning: installing version $VERSION from the unverified source archive" >&2
    for tag in "v$VERSION" "$VERSION"; do
      rc=0; download "$ARCHIVE_BASE/archive/refs/tags/$tag.tar.gz" "$WORKDIR/source.tar.gz" || rc=$?
      if [ "$rc" -eq 0 ]; then
        install_from_tarball "$WORKDIR/source.tar.gz" source "version $VERSION (source archive, no skill release asset)"
        installed=1
        break
      elif [ "$rc" -ne 2 ]; then
        die "could not download the source archive for tag $tag from $ARCHIVE_BASE (network/server error)"
      fi
      rm -f "$WORKDIR/source.tar.gz"
    done
  fi
  [ -n "$installed" ] || die "could not download the fdroid-repo skill for version $VERSION from $RELEASE_BASE or $ARCHIVE_BASE"
else
  installed=""
  for url in \
    "$ARCHIVE_BASE/archive/refs/heads/$REF.tar.gz" \
    "$ARCHIVE_BASE/archive/refs/tags/$REF.tar.gz" \
    "$ARCHIVE_BASE/archive/refs/tags/v$REF.tar.gz"; do
    rc=0; download "$url" "$WORKDIR/source.tar.gz" || rc=$?
    if [ "$rc" -eq 0 ]; then
      install_from_tarball "$WORKDIR/source.tar.gz" source "ref $REF"
      installed=1
      break
    elif [ "$rc" -ne 2 ]; then
      die "could not download ref '$REF' from $ARCHIVE_BASE (network/server error)"
    fi
    rm -f "$WORKDIR/source.tar.gz"
  done
  [ -n "$installed" ] || die "could not download ref '$REF' from $ARCHIVE_BASE (is the ref name correct?)"
fi
