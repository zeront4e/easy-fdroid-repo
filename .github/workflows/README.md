# GitHub Actions setup for this repository

The release pipelines in this directory are self-contained, but they are
gated by one repository-level setting that lives on GitHub, not in the code.

Workflows:

- `create-release-tag.yml` - manual only (_Actions → Create release tag →
  Run workflow_). Reads the version from `internal/version/version.go` (or
  the `version` input), tags the HEAD of the selected branch (or the default
  branch) and pushes the tag. Least-privilege: `permissions: contents: write`.
- `release.yml` - triggered by any `N.N.N` / `vN.N.N` **tag push**, plus a
  manual _Run workflow_ with a required `tag` input (the recovery path when
  GitHub drops the tag event). Builds the Linux amd64 + arm64 binaries and
  opens the GitHub release. No secrets and no Pages deployment are needed.

## Repository settings (one-time)

### Workflow permissions: Read and write

- **Where:** _Settings → Actions → General → "Workflow permissions"_
- **Set to:** **Read and write permissions**
- **Why:** with _"No access"_ GitHub does not inject `GITHUB_TOKEN` at all.
  The per-job `permissions:` blocks in the workflow files can only _narrow_
  a token that exists - they cannot re-enable a disabled one.
- **Symptom when missing:** the _Create release tag_ push step fails with
  the explicit _"GITHUB_TOKEN is empty … must be set to 'Read and write
  permissions'"_ error.

## Releasing (how the pieces fit)

1. Bump `Version` in `internal/version/version.go`, commit, push.
2. _Actions → Create release tag → Run workflow_ (leave `version` empty to
   use the one from `version.go`, set `branch` if tagging a non-default
   branch). It pushes the tag.
3. The tag push triggers `release.yml`. **If no Release run appears**
   (GitHub occasionally drops the tag event), either push the tag again or
   use the manual trigger: _Actions → Release → Run workflow_ with
   `tag: X.Y.Z`.
4. Result: a GitHub release with `easy-fdroid-repo-linux-amd64`,
   `easy-fdroid-repo-linux-arm64`, `fdroid-repo-skill-<version>.tar.gz`,
   `fdroid-repo-skill-<version>.zip` and `CHECKSUMS.txt`. Consumer projects
   download the binary once, verify it against `CHECKSUMS.txt` and commit
   it into their own repository (see `skill/SKILL.md`) - they never download
   or build it during their CI runs. The skill archives are what
   `scripts/install-skill.sh --version` and direct skill downloads use.
