#!/usr/bin/env bash
#
# test-install-skill.sh - end-to-end test of install-skill.sh against a
# local HTTP server, so no network or GitHub access is needed.
#
# Builds a fake release (via package-skill.sh) and a fake GitHub archive
# tarball, serves them from a loopback python3 http.server, and exercises:
#   --version (checksummed release archive), --ref (source archive),
#   --global / --project with both --tool layouts, re-install over a
#   symlink, and rejection of a checksum-tampered release.
#
# Usage: ./scripts/test-install-skill.sh
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
WORK="$(mktemp -d "${TMPDIR:-/tmp}/install-skill-test.XXXXXX")"
PORT="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1]); s.close()')"
SERVER_PID=""

cleanup() {
  [ -n "$SERVER_PID" ] && kill "$SERVER_PID" 2>/dev/null || true
  rm -rf "$WORK"
}
trap cleanup EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }
assert_file() { [ -f "$1" ] || fail "expected file $1"; }

# --- Fixtures ---------------------------------------------------------------
# Release layout: <base>/releases/download/<tag>/fdroid-repo-skill-1.2.3.tar.gz
#                 <base>/releases/download/<tag>/CHECKSUMS.txt
mkdir -p "$WORK/site/releases/download/1.2.3" "$WORK/site/releases/download/v1.2.3"
"$REPO_ROOT/scripts/package-skill.sh" --version 1.2.3 --out "$WORK/site/releases/download/1.2.3" >/dev/null
cp "$WORK/site/releases/download/1.2.3/fdroid-repo-skill-1.2.3.tar.gz" \
   "$WORK/site/releases/download/v1.2.3/"
cp "$WORK/site/releases/download/1.2.3/CHECKSUMS.txt" \
   "$WORK/site/releases/download/v1.2.3/"

# Source-archive layout: <base>/archive/refs/heads/main.tar.gz with a
# <repo>-<ref>/skill/ top directory, plus a stray file to prove only the
# skill is installed.
mkdir -p "$WORK/src/easy-fdroid-repo-main"
cp -R "$REPO_ROOT/skill" "$WORK/src/easy-fdroid-repo-main/skill"
printf 'not part of the skill\n' > "$WORK/src/easy-fdroid-repo-main/README.md"
mkdir -p "$WORK/site/archive/refs/heads"
tar -czf "$WORK/site/archive/refs/heads/main.tar.gz" -C "$WORK/src" easy-fdroid-repo-main

python3 -m http.server --bind 127.0.0.1 "$PORT" -d "$WORK/site" >/dev/null 2>&1 &
SERVER_PID=$!
for _ in $(seq 1 50); do
  curl -fsS -o /dev/null "http://127.0.0.1:$PORT/archive/refs/heads/main.tar.gz" 2>/dev/null && break
  sleep 0.1
done

export EASY_FDROID_ARCHIVE_BASE="http://127.0.0.1:$PORT"
export EASY_FDROID_RELEASE_BASE="http://127.0.0.1:$PORT/releases/download"
export EASY_FDROID_REPO="test/repo"

run_install() {
  sh "$REPO_ROOT/scripts/install-skill.sh" "$@"
}

# --- 1. --global (opencode) from a checksummed release ----------------------
HOME="$WORK/home" run_install --global --version 1.2.3
DEST="$WORK/home/.config/opencode/skills/fdroid-repo"
assert_file "$DEST/SKILL.md"
assert_file "$DEST/references/fdroid-format.md"
assert_file "$DEST/assets/release-workflow.yml"
grep -q '^name: fdroid-repo$' "$DEST/SKILL.md" || fail "installed SKILL.md frontmatter mismatch"
echo "ok: --global --version 1.2.3"

# --- 2. --project (claude) from the source archive ---------------------------
mkdir -p "$WORK/proj"
run_install --project "$WORK/proj" --tool claude --ref main
DEST="$WORK/proj/.claude/skills/fdroid-repo"
assert_file "$DEST/SKILL.md"
assert_file "$DEST/references/fdroid-format.md"
[ ! -e "$DEST/README.md" ] || fail "stray repo files leaked into the skill install"
echo "ok: --project --tool claude --ref main"

# --- 3. Re-install replaces a symlink with a real directory ------------------
mkdir -p "$WORK/real-skill"
ln -s "$WORK/real-skill" "$WORK/home/.config/opencode/skills/fdroid-repo"
HOME="$WORK/home" run_install --global --version 1.2.3
[ ! -L "$WORK/home/.config/opencode/skills/fdroid-repo" ] || fail "symlink was not replaced"
assert_file "$WORK/home/.config/opencode/skills/fdroid-repo/SKILL.md"
echo "ok: re-install replaces symlink"

# --- 3b. --dest installs exactly where told ----------------------------------
run_install --dest "$WORK/custom/skills/fdroid-repo" --version 1.2.3
assert_file "$WORK/custom/skills/fdroid-repo/SKILL.md"
echo "ok: --dest"

# --- 3c. package-skill.sh with a relative --out ------------------------------
# The zip/checksum steps cd elsewhere, so a relative --out must be
# canonicalized before they run.
mkdir -p "$WORK/relcwd"
( cd "$WORK/relcwd" && "$REPO_ROOT/scripts/package-skill.sh" --version 2.0.0 --out relout >/dev/null )
assert_file "$WORK/relcwd/relout/fdroid-repo-skill-2.0.0.tar.gz"
assert_file "$WORK/relcwd/relout/fdroid-repo-skill-2.0.0.zip"
assert_file "$WORK/relcwd/relout/CHECKSUMS.txt"
grep -q 'fdroid-repo-skill-2.0.0.tar.gz$' "$WORK/relcwd/relout/CHECKSUMS.txt" \
  || fail "relative --out CHECKSUMS.txt missing tar entry"
grep -q 'fdroid-repo-skill-2.0.0.zip$' "$WORK/relcwd/relout/CHECKSUMS.txt" \
  || fail "relative --out CHECKSUMS.txt missing zip entry"
echo "ok: package-skill --out relative"

# --- 4. --help ---------------------------------------------------------------
run_install --help >/dev/null
echo "ok: --help"

# --- 5. Checksum mismatch is rejected and installs nothing -------------------
# Tamper both tag spellings: the installer tries v1.2.3 before 1.2.3.
printf 'tampered' >> "$WORK/site/releases/download/1.2.3/fdroid-repo-skill-1.2.3.tar.gz"
printf 'tampered' >> "$WORK/site/releases/download/v1.2.3/fdroid-repo-skill-1.2.3.tar.gz"
if HOME="$WORK/other-home" run_install --global --version 1.2.3 2>"$WORK/err"; then
  fail "tampered release archive was accepted"
fi
grep -qi 'checksum' "$WORK/err" || fail "checksum failure did not say why: $(cat "$WORK/err")"
[ ! -e "$WORK/other-home/.config/opencode/skills/fdroid-repo" ] \
  || fail "failed install left a destination behind"
echo "ok: tampered release rejected"

# --- 6. Archive with a symlink member is rejected --------------------------
mkdir -p "$WORK/site/archive/refs/heads"
python3 - "$WORK/site/archive/refs/heads/evil.tar.gz" <<'PY'
import tarfile, io, sys
tf = tarfile.open(sys.argv[1], "w:gz")
ti = tarfile.TarInfo("fdroid-repo/link"); ti.type = tarfile.SYMTYPE; ti.linkname = "/etc/passwd"
tf.addfile(ti)
ti = tarfile.TarInfo("fdroid-repo/SKILL.md"); ti.size = 1
tf.addfile(ti, io.BytesIO(b"x"))
tf.close()
PY
if HOME="$WORK/evil-home" run_install --global --ref evil 2>"$WORK/err"; then
  fail "archive with symlink member was accepted"
fi
grep -qi 'unsafe' "$WORK/err" || fail "symlink rejection did not say why: $(cat "$WORK/err")"
[ ! -e "$WORK/evil-home/.config/opencode/skills/fdroid-repo" ] \
  || fail "rejected archive left a destination behind"
echo "ok: symlink archive rejected"

echo "All install-skill tests passed."
