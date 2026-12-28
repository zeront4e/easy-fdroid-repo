# Installing the fdroid-repo skill

No clone of this repository is needed. Pick one route, then restart or reload
your agent and ask it to use the `fdroid-repo` skill.

## 1. Tell your agent (easiest)

Paste this into any coding agent:

> Install the `fdroid-repo` skill from
> https://github.com/zeront4e/easy-fdroid-repo into this project. Run
> `curl -fsSL https://raw.githubusercontent.com/zeront4e/easy-fdroid-repo/main/scripts/install-skill.sh | sh -s -- --project .`
> and verify that `.opencode/skills/fdroid-repo/SKILL.md` exists and declares
> `name: fdroid-repo`. Do not clone the whole repository for this.

For all projects instead of one, use `--global` (installs to
`~/.config/opencode/skills/fdroid-repo`). For Claude Code layouts use
`--tool claude` (`.claude/skills/fdroid-repo`).

## 2. One command yourself

```sh
# All projects (OpenCode):
curl -fsSL https://raw.githubusercontent.com/zeront4e/easy-fdroid-repo/main/scripts/install-skill.sh | sh -s -- --global

# One project (run inside it):
curl -fsSL https://raw.githubusercontent.com/zeront4e/easy-fdroid-repo/main/scripts/install-skill.sh | sh -s -- --project .

# A specific release (checksum-verified skill archive):
curl -fsSL https://raw.githubusercontent.com/zeront4e/easy-fdroid-repo/main/scripts/install-skill.sh | sh -s -- --project . --version 1.0.0
```

Re-running the installer updates the installation in place. The installer
only needs `curl` and `tar`.

## 3. Download the skill directly

On the [Releases](https://github.com/zeront4e/easy-fdroid-repo/releases)
page, download `fdroid-repo-skill-<version>.tar.gz` (or `.zip`), extract it,
and move the resulting `fdroid-repo/` directory into a skills folder:

| Scope | Destination |
| --- | --- |
| OpenCode, all projects | `~/.config/opencode/skills/fdroid-repo/` |
| OpenCode, one project | `<project>/.opencode/skills/fdroid-repo/` |
| Claude Code, all projects | `~/.claude/skills/fdroid-repo/` |
| Claude Code, one project | `<project>/.claude/skills/fdroid-repo/` |

Verify the archive against the release's `CHECKSUMS.txt` before moving it.

## 4. From a clone (contributors)

```sh
ln -s "$(pwd)/skill" ~/.config/opencode/skills/fdroid-repo
# or copy into a single project:
cp -r skill <project>/.opencode/skills/fdroid-repo
```

A symlink tracks the clone, so it updates whenever you pull. The installer
and downloads above copy a snapshot instead.
