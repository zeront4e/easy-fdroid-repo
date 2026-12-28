---
name: fdroid-repo
description: "Publish an Android APK to a self-hosted, custom F-Droid repository (F-Droid, Droid-ify, Neo Store): vendor the easy-fdroid-repo tool binary into the project, generate and sign the F-Droid index (index-v2 + index-v1), set up the repository signing key and CI secrets, deploy the repo via GitHub Pages, and write the README install instructions. Use when the user wants an app installable via F-Droid, asks how F-Droid repositories work, wants a custom F-Droid repo for their releases, or needs an APK release pipeline for F-Droid."
---

# Custom F-Droid repository

Use the tool `easy-fdroid-repo` (`github.com/zeront4e/easy-fdroid-repo`).
Everything in this skill is project-agnostic - substitute the target project's
package name, URLs and paths.

## 0. Installing or updating this skill

This skill installs without cloning the repository. The user can tell their
agent to install it from `https://github.com/zeront4e/easy-fdroid-repo`, or
run the installer directly:

```sh
curl -fsSL https://raw.githubusercontent.com/zeront4e/easy-fdroid-repo/main/scripts/install-skill.sh | sh -s -- --project .   # one project
curl -fsSL https://raw.githubusercontent.com/zeront4e/easy-fdroid-repo/main/scripts/install-skill.sh | sh -s -- --global      # all projects
```

Add `--version X.Y.Z` for a checksum-verified release archive. Re-running the
installer updates in place. Full instructions (including direct downloads):
`INSTALL.md` next to this file.

## 1. Vendor the tool binary into the project

**Do not build the tool from source and do not download it during CI.**
Download a release binary once, verify it, and **commit it into the target
repository**. Consumer CI then runs the exact same file every time and never
needs the network, a Go toolchain, or the tool's repository to be reachable.
This is a deliberate stability choice: the vendored binary is the only
version that ever runs.

Canonical location in the target project:

```
tools/easy-fdroid-repo/
  easy-fdroid-repo   # linux/amd64 release binary - ALWAYS amd64
  VERSION            # the vendored release version, one line, e.g. 1.0.0
```

Always vendor the **linux/amd64** asset, even on an arm64 machine: CI
runners are amd64, and a committed arm64 binary fails with
"exec format error" there. Arm64 developers use a locally downloaded arm64
asset (or `go install`) for local runs and never commit it.

### Install (first time)

1. Pick the release version (latest, or the version the user asked for).
2. Download both files and verify before installing anything:

   ```sh
   mkdir -p tools/easy-fdroid-repo
   curl -fsSLO "https://github.com/zeront4e/easy-fdroid-repo/releases/download/<VERSION>/easy-fdroid-repo-linux-amd64"
   curl -fsSLO "https://github.com/zeront4e/easy-fdroid-repo/releases/download/<VERSION>/CHECKSUMS.txt"
   grep ' easy-fdroid-repo-linux-amd64$' CHECKSUMS.txt | sha256sum --check -
   ```

   If the checksum check fails, stop: do not install, do not overwrite an
   existing vendored binary. Note that `CHECKSUMS.txt` comes from the same
   release as the binary, so this checks integrity, not authenticity
   against a compromised upstream. Pin the expected hash out-of-band for
   higher assurance.

3. Install atomically, record the version, verify, and commit:

   ```sh
   install -m 0755 easy-fdroid-repo-linux-amd64 tools/easy-fdroid-repo/easy-fdroid-repo
   printf '<VERSION>\n' > tools/easy-fdroid-repo/VERSION
   rm easy-fdroid-repo-linux-amd64 CHECKSUMS.txt
   tools/easy-fdroid-repo/easy-fdroid-repo version   # must print: easy-fdroid-repo <VERSION>
   git add tools/easy-fdroid-repo/easy-fdroid-repo tools/easy-fdroid-repo/VERSION
   git commit -m "Vendor easy-fdroid-repo <VERSION>"
   ```

   Make sure no `.gitignore` pattern ignores the binary or `VERSION`
   (a pattern like `*.apk` is fine. A bare `tools/` or binary ignore is not).

### Update (binary already present)

1. Check what is vendored:

   ```sh
   tools/easy-fdroid-repo/easy-fdroid-repo version   # -> easy-fdroid-repo <current>
   cat tools/easy-fdroid-repo/VERSION                # must match the printed version
   ```

   A binary that will not run, or a `VERSION` that disagrees with
   `version` output, counts as "not current" - repair it via the install
   steps below (re-download and re-verify).

2. If the current version is already the requested/latest one, do nothing.
3. Otherwise repeat the install steps above with the new version, replacing
   the binary only **after** the checksum verifies, then update `VERSION`,
   re-run `version`, and commit with a message like
   `"Update vendored easy-fdroid-repo to <VERSION>"`.

### Local use without vendoring

On an arm64 machine (or for a quick local run), download the matching
`easy-fdroid-repo-linux-arm64` asset to a scratch path instead - never into
`tools/easy-fdroid-repo/`. Alternatively:
`go install github.com/zeront4e/easy-fdroid-repo/cmd/easy-fdroid-repo@latest`.

The tool needs the Android SDK build-tools (`aapt2` + `apksigner`, or
`apksigner` on PATH plus a `java` on PATH / `$JAVA_HOME`) when it runs.

## 2. Decide the repository URL and hosting

- **Hosting (recommended): GitHub Pages via Actions.** The release workflow
  generates the repo directory as an artifact and deploys it with
  `actions/upload-pages-artifact` + `actions/deploy-pages`. One-time setting:
  repo **Settings → Pages → Build and deployment → Source: GitHub Actions**.
- **The `/fdroid/repo` gotcha**: the F-Droid client appends `/fdroid/repo` to
  any repo URL that does not already end in `repo`, `archive` or `fdroid`. So
  host the files under `<site-root>/fdroid/repo/` and set the index address to
  `https://<owner>.github.io/<project>/fdroid/repo`. Users then enter the short
  `https://<owner>.github.io/<project>` URL.
- **APKs cannot be linked from GitHub release assets**: the client resolves
  every index file name (`/<apk>`, `/index-v2.json`, `/icons/…`) by appending
  it as a path segment to the repo URL. The APK (a byte-identical copy of the
  release artifact is fine) must be deployed under the repo URL.
- Alternative hosting: any HTTPS static host, or a GitHub Pages branch
  (`--repo-dir fdroid/repo` in the branch, empty `.nojekyll` at the branch
  root). With a persistent repo directory, `easy-fdroid-repo add` merges the
  existing `index-v2.json` and keeps old versions (`--keep N` prunes).

## 3. Repository signing key (once)

The index JARs (`entry.jar`, `index-v1.jar`) must be signed by a dedicated
repository key. The F-Droid client shows its certificate SHA-256 fingerprint
when a user adds the repo and pins it afterwards. Never commit the private key.

```sh
# From a clone of https://github.com/zeront4e/easy-fdroid-repo (or any
# machine with the script):
scripts/setup-key.sh --out ./fdroid-repo-signing
```

It creates `repo-key.pk8`, `repo-cert.pem`, their base64 forms, prints the
**fingerprint** and the commands to add the CI secrets:

```sh
gh secret set FDROID_REPO_KEY  < ./fdroid-repo-signing/repo-key.b64
gh secret set FDROID_REPO_CERT < ./fdroid-repo-signing/repo-cert.b64
```

Add `fdroid-repo-signing/` to the project's `.gitignore`. In CI, decode the
secrets with `base64 -d` into `$RUNNER_TEMP` (chmod 700, umask 077) and pass
`--key` / `--cert` to the tool. If the secrets are missing, fail the job with
a message pointing to `setup-key.sh`.

## 4. App metadata and icon

```sh
tools/easy-fdroid-repo/easy-fdroid-repo init-metadata --apk app.apk --out app.json
```

Edit `app.json` (fields: required `name`, `summary`, `description`, `license`.
Optional `packageName`, `sourceCode`, `issueTracker`, `webSite`, `categories`,
`authorName`, `authorEmail`, `authorWebSite`, `donate`, `repoName`,
`repoDescription`). Unknown fields are rejected. Provide a PNG icon.
See `assets/metadata.example.json` in this skill.

## 5. CI: generate the repo and deploy it

In the job that already builds the APK (it has the Android build-tools and the
`apksigner`/`aapt2` paths):

1. Run the **vendored** binary - no build step, no download:

   ```sh
   tools/easy-fdroid-repo/easy-fdroid-repo version   # sanity: expected version
   tools/easy-fdroid-repo/easy-fdroid-repo add \
     --repo-dir fdroid-site/fdroid/repo \
     --address "https://${OWNER}.github.io/${PROJECT}/fdroid/repo" \
     --apk "dist/<release-apk-name>.apk" \
     --metadata app.json \
     --icon icon.png \
     --key "$RUNNER_TEMP/fdroid-signing/repo-key.pk8" \
     --cert "$RUNNER_TEMP/fdroid-signing/repo-cert.pem" \
     --apksigner "$ANDROID_BUILD_TOOLS/apksigner" \
     --keep 1
   ```

   First decode the `FDROID_REPO_KEY` / `FDROID_REPO_CERT` secrets into
   `$RUNNER_TEMP/fdroid-signing` (chmod 700, umask 077, trap-cleanup) and set
   `JAVA_HOME`/PATH to a JDK, as in the snippet. `--keep 1` keeps only the
   latest version (good for fresh-deploy hosting like the Actions Pages
   artifact, where each run starts from an empty dir). The tool derives
   package, versionCode/versionName, SDK versions, permissions, native code
   and the APK signer SHA-256 from the APK itself, writes `index-v2.json`,
   `entry.json`, `index-v1.json`, `entry.jar`, `index-v1.jar`, the copied APK
   and `icons/<package>.png`, and self-checks the signed JARs.

2. Upload `fdroid-site` (artifact `fdroid-repo`). Skip this for prereleases.
3. In a `publish-fdroid` job (`needs: [build-android-job, release]`, only for
   stable releases. `permissions: pages: write` + `id-token: write`,
   `environment: github-pages`, `concurrency: group: pages`): download the
   artifact to `fdroid-site`, then `actions/configure-pages`,
   `actions/upload-pages-artifact` (path `fdroid-site`), `actions/deploy-pages`.
   Pin the actions to full commit SHAs like the rest of the workflow.

A ready-to-adapt snippet is in `assets/release-workflow.yml`.

## 6. README: install instructions

Add a short section under the Android/install area (template:
`assets/install-readme-snippet.md`):

1. Install F-Droid (<https://f-droid.org>) - Droid-ify and Neo Store accept
   the same repository URL.
2. Settings → Repositories → `+` → add the short URL
   `https://<owner>.github.io/<project>`.
3. Compare the fingerprint shown with the repository certificate's SHA-256
   fingerprint (from `setup-key.sh`. Put the value in the README) and confirm.
4. Refresh, search for the app and install. Updates arrive through F-Droid on
   every stable release (prereleases are not published).

Also document the maintainer setup (secrets, Pages source = GitHub Actions,
where the fingerprint comes from, and that the tool binary is vendored under
`tools/easy-fdroid-repo/`) in the project's releasing/maintainer docs.

## 7. Verify

- Run the tool locally once against a real APK with a scratch key and inspect
  the output: `jq . fdroid-site/fdroid/repo/entry.json fdroid-site/fdroid/repo/index-v2.json`,
  `jarsigner -verify fdroid-site/fdroid/repo/entry.jar fdroid-site/fdroid/repo/index-v1.jar`.
- Check `entry.json.index.sha256`/`size` match `index-v2.json`, that each
  version's `file.sha256`/`size` match the APK, and that
  `manifest.signer.sha256[0]` equals `apksigner verify --print-certs <apk>`.
- Check `repo.address` equals the URL the client fetches (short URL +
  `/fdroid/repo`), and that `entry.timestamp` increases on every publish.
- After the first release, fetch
  `https://<owner>.github.io/<project>/fdroid/repo/entry.jar` (200) and add the
  short URL in the F-Droid client. The fingerprint must match the README.

## Pitfalls

- Index JARs must be signed by a **single** signer with a single-certificate
  chain and SHA-256 digests (the tool handles this via `apksigner` v1-only
  signing. Do not replace it with a stock `jar cf` + arbitrary signing setup).
- The APK signer must stay the same across updates (Android and the client
  enforce it). A debug-signed APK is accepted by the client. The index records
  the actual signer.
- `versionCode` must increase per release. The index timestamp must increase
  (the tool bumps it automatically when it sees the previous index).
- The F-Droid client needs HTTPS (or localhost) for repositories.
- Never commit an arm64 binary into `tools/easy-fdroid-repo/` (CI is amd64),
  and never replace a vendored binary before its `CHECKSUMS.txt` entry
  verifies - a bad swap breaks every release until it is noticed.
- More background on the formats and client verification rules:
  `references/fdroid-format.md`. Full tool manual: the README of
  `https://github.com/zeront4e/easy-fdroid-repo`.
