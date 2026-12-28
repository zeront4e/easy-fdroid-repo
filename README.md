# easy-fdroid-repo

`github.com/zeront4e/easy-fdroid-repo` - build and sign a self-hosted,
F-Droid-compatible repository for a prebuilt Android APK.

Point the F-Droid client (or Droid-ify / Neo Store) at the repository URL and
your app installs and updates through F-Droid. The tool works for any Android
app: it reads everything about an APK from the APK itself and writes both index
formats the F-Droid client understands:

- **index-v2** (primary): `entry.jar` (signed JAR with `entry.json`) →
  `index-v2.json`
- **index-v1** (fallback for older clients): `index-v1.jar` (signed JAR with
  `index-v1.json`)

The tool is a standalone Go module with **no dependencies outside the standard
library**. It only needs the Android SDK build-tools (`aapt2` and `apksigner`,
or a JDK on PATH for the `apksigner` launcher script).

## What's in this repository

| Path                             | What                                                                                  |
| -------------------------------- | ------------------------------------------------------------------------------------- |
| `cmd/easy-fdroid-repo/`          | the tool (CLI: `add`, `init-metadata`, `version`)                                     |
| `internal/version/`              | version source of truth, stamped into release binaries                                |
| `build/build.sh`                 | builds the Linux amd64 + arm64 binaries into `dist/`                                  |
| `scripts/setup-key.sh`           | one-time generator for the repository signing key + certificate                       |
| `scripts/install-skill.sh`       | installs the agent skill from this repo, no clone needed                              |
| `scripts/package-skill.sh`       | packages `skill/` as the downloadable release archives                                |
| `examples/metadata.example.json` | metadata file template                                                                |
| `skill/`                         | an agent skill ([SKILL.md](skill/SKILL.md)) that integrates the tool into any project |
| `.github/workflows/`             | `create-release-tag.yml`, `release.yml`                                               |

## Build / install

```sh
# Prebuilt release binaries (Linux amd64 + arm64) from GitHub Releases:
# easy-fdroid-repo-linux-amd64, easy-fdroid-repo-linux-arm64, CHECKSUMS.txt

# From source, into $GOBIN:
go install github.com/zeront4e/easy-fdroid-repo/cmd/easy-fdroid-repo@latest

# Or build both architectures locally (pure Go, CGO disabled):
./build/build.sh --arch both
# -> dist/easy-fdroid-repo-linux-amd64, dist/easy-fdroid-repo-linux-arm64
```

The `apksigner` launcher needs `java` on PATH. If only `JAVA_HOME` is set, the
tool adds `$JAVA_HOME/bin` to the subprocess PATH for you. If you pass
`--apksigner /path/to/build-tools/<v>/apksigner`, `aapt2` is taken from the same
directory automatically when a sibling `aapt2` exists, and falls back to
`aapt2` from PATH otherwise.

### Install the skill (no clone needed)

**Tell your agent** - paste this into any coding agent:

> Install the `fdroid-repo` skill from
> https://github.com/zeront4e/easy-fdroid-repo into this project. Run
> `curl -fsSL https://raw.githubusercontent.com/zeront4e/easy-fdroid-repo/main/scripts/install-skill.sh | sh -s -- --project .`
> and verify that `.opencode/skills/fdroid-repo/SKILL.md` exists and declares
> `name: fdroid-repo`. Do not clone the whole repository for this.

**Or run the installer yourself** (needs only `curl` and `tar`):

```sh
# All projects (OpenCode global skills directory):
curl -fsSL https://raw.githubusercontent.com/zeront4e/easy-fdroid-repo/main/scripts/install-skill.sh | sh -s -- --global

# One project (run inside it), or pin a release:
curl -fsSL https://raw.githubusercontent.com/zeront4e/easy-fdroid-repo/main/scripts/install-skill.sh | sh -s -- --project . --version 1.0.0
```

**Or download it directly**: on the
[Releases](https://github.com/zeront4e/easy-fdroid-repo/releases) page,
download `fdroid-repo-skill-<version>.tar.gz` (or `.zip`), verify it against
`CHECKSUMS.txt`, extract it, and move the resulting `fdroid-repo/` directory
into a skills folder (`~/.config/opencode/skills/fdroid-repo/` globally, or
`<project>/.opencode/skills/fdroid-repo/` for one project). With
`--tool claude`, the `.claude/skills/` layout is used instead. Re-running the installer updates an
existing installation in place. From a clone, a symlink still works:
`ln -s "$(pwd)/skill" ~/.config/opencode/skills/fdroid-repo`. See
[`skill/INSTALL.md`](skill/INSTALL.md) for all variants.

## Using it from another project: vendor the binary

Do **not** build the tool inside your project's CI. Instead, download a
release binary once, verify it and **commit it into your repository**, so
your CI runs the exact same file every time and never needs the network,
a Go toolchain, or this repository to be reachable:

```
tools/easy-fdroid-repo/
  easy-fdroid-repo   # linux/amd64 release binary (always amd64 for GitHub: CI runners are amd64)
  VERSION            # the release version, e.g. 1.0.0
```

```sh
# Download, check against CHECKSUMS.txt, install, record the version:
mkdir -p tools/easy-fdroid-repo
curl -fsSLO https://github.com/zeront4e/easy-fdroid-repo/releases/download/1.0.0/easy-fdroid-repo-linux-amd64
curl -fsSLO https://github.com/zeront4e/easy-fdroid-repo/releases/download/1.0.0/CHECKSUMS.txt
grep ' easy-fdroid-repo-linux-amd64$' CHECKSUMS.txt | sha256sum --check -
install -m 0755 easy-fdroid-repo-linux-amd64 tools/easy-fdroid-repo/easy-fdroid-repo
printf '1.0.0\n' > tools/easy-fdroid-repo/VERSION
rm easy-fdroid-repo-linux-amd64 CHECKSUMS.txt
tools/easy-fdroid-repo/easy-fdroid-repo version   # -> easy-fdroid-repo 1.0.0
```

Then your release workflow calls `./tools/easy-fdroid-repo/easy-fdroid-repo add …`
directly. To update, repeat with the new tag (the binary is replaced only
after its checksum checks). Note that `CHECKSUMS.txt` comes from the same
release as the binary, so this checks integrity (truncation or tampering in
transit), not authenticity against a compromised upstream. For higher
assurance, pin the expected hash out-of-band before downloading. The agent
skill in [`skill/`](skill/) does all of this, including detecting an outdated
vendored copy. arm64 builds are for local use only - never commit them, or
amd64 CI runners fail with "exec format error".

## Quick start (any app)

1. **Create a repository signing key** (once. The key signs the index, not the
   APK. Keep it secret, e.g. in CI secrets):

   ```sh
   scripts/setup-key.sh --out ./fdroid-repo-signing
   ```

   It prints the certificate **SHA-256 fingerprint** (users compare this when
   adding the repo) and the base64 values for the `FDROID_REPO_KEY` /
   `FDROID_REPO_CERT` secrets.

2. **Write a metadata file** (`app.json`) - start from the skeleton:

   ```sh
   easy-fdroid-repo init-metadata --apk app.apk > app.json
   # edit: summary, description, license, sourceCode, ...
   ```

   See [`examples/metadata.example.json`](examples/metadata.example.json) and
   the field table below.

3. **Generate the repository directory** for a release APK:

   ```sh
   easy-fdroid-repo add \
     --repo-dir site/fdroid/repo \
     --address https://<owner>.github.io/<project>/fdroid/repo \
     --apk dist/app-android-arm64-v1.2.3.apk \
     --metadata app.json \
     --icon icon.png \
     --key fdroid-repo-signing/repo-key.pk8 \
     --cert fdroid-repo-signing/repo-cert.pem
   ```

   `--address` is the URL the index records and the F-Droid client fetches
   from. It must be the URL the client normalizes to when the user adds the
   repository - see [Repository URL](#repository-url-the-fdroid-repo-gotcha).

4. **Host the directory** at that URL over HTTPS (GitHub Pages via Actions is
   the recommended way - see [Hosting](#hosting)). With GitHub Pages and
   `--repo-dir site/fdroid/repo` deployed at the site root, users enter
   `https://<owner>.github.io/<project>` and the client appends `/fdroid/repo`
   itself.

5. **Add the repo in F-Droid**: Settings → Repositories → `+` → enter
   `https://<owner>.github.io/<project>` → confirm the fingerprint shown matches
   the one from `setup-key.sh` → refresh → search for the app → install.

## Repository URL (the `/fdroid/repo` gotcha)

The F-Droid client normalizes the URL a user types
(`RepoUriGetter.getUri` in fdroidclient): if the path does **not** end in
`repo`, `archive` or `fdroid`, it appends `/fdroid/repo` (a URL ending in
`fdroid` gets `/repo` appended). So:

| User types                                  | Client fetches from                                     |
| ------------------------------------------- | ------------------------------------------------------- |
| `https://example.github.io/app`             | `https://example.github.io/app/fdroid/repo/entry.jar` … |
| `https://example.github.io/app/fdroid/repo` | same (used as is)                                       |
| `https://host/repo`                         | `https://host/repo/entry.jar` … (used as is)            |

Therefore:

- Host the files under `<site-root>/fdroid/repo/` and set
  `--address https://<site-root>/fdroid/repo`; tell users to enter the short
  `<site-root>` URL. This is the default layout the tool expects
  (`--repo-dir site/fdroid/repo`).
- The index's `repo.address` should equal the normalized URL (the client
  compares them. A mismatch makes it treat the entered URL as a mirror).
- Every file referenced by the index (`/entry.jar` is not referenced, but
  `/index-v2.json`, `/icons/<name>.png`, `/<apk-name>`) is fetched by appending
  its path to the repo URL. **APK paths are relative path segments** - you
  cannot point the index at absolute URLs such as GitHub release assets. The
  APK has to live under the repository URL (a byte-identical copy of your
  release artifact is fine).

## CLI reference

### `easy-fdroid-repo add`

```
easy-fdroid-repo add --repo-dir DIR --address URL --apk FILE --metadata FILE \
                 --icon PNG --key KEY --cert CERT \
                 [--apksigner PATH] [--aapt2 PATH] [--keep N] [--timestamp MS]
```

| Flag          | Meaning                                                                                                                       |
| ------------- | ----------------------------------------------------------------------------------------------------------------------------- |
| `--repo-dir`  | Directory the repository files are written to (created if missing).                                                           |
| `--address`   | Repository URL stored in the index (`repo.address`), no trailing slash.                                                       |
| `--apk`       | The APK to publish. It is copied into `--repo-dir` under its base name.                                                       |
| `--metadata`  | Metadata JSON file (see below).                                                                                               |
| `--icon`      | PNG app icon (also used as the repository icon).                                                                              |
| `--key`       | Repository signing private key, PKCS#8 DER (from `setup-key.sh`).                                                             |
| `--cert`      | Repository signing certificate, PEM or DER.                                                                                   |
| `--apksigner` | `apksigner` binary. Default: `apksigner` from PATH (with `java` from PATH or `$JAVA_HOME/bin`).                               |
| `--aapt2`     | `aapt2` binary. Default: next to `apksigner`, else from PATH.                                                                 |
| `--keep N`    | Keep only the N newest versions (by `versionCode`) in the index and delete the pruned APKs from disk. Default `0` = keep all. |
| `--timestamp` | Index timestamp in unix milliseconds. Default: now. The tool always bumps it above the previous timestamp.                    |

What it does:

1. Reads the APK: package name, `versionCode`, `versionName`, min/target SDK,
   permissions (incl. `uses-permission-sdk-23` and `maxSdkVersion`), native
   code, features, application label (`aapt2 dump badging`) and the APK
   signer certificate SHA-256 (`apksigner verify --print-certs`).
2. Validates the metadata file (`packageName` must match the APK if set).
3. Copies the APK to `--repo-dir/<apk-name>` and the icon to
   `--repo-dir/icons/<package>.png`, overwriting an existing file.
4. If `--repo-dir/index-v2.json` exists, keeps the older versions from it and
   updates the app metadata (the `added` date is carried over). The repo
   directory hosts a single app.
5. Writes `index-v2.json`, `index-v1.json` and `entry.json` (each via temp
   file + rename in a staging directory), then creates and signs `entry.jar`
   and `index-v1.jar` with `apksigner` (JAR-only v1 signature, SHA-256
   digests, algorithms chosen for min/max SDK 23/24 - the same way
   `fdroidserver` signs indexes).
6. Renames the staged files over the live ones (backing up live files first,
   so a rename error rolls back to the previous repository), then re-opens
   each signed JAR and cryptographically verifies its manifest, `.SF` digest
   values and PKCS#7 signature, and removes the APK files of pruned
   versions.

Output files in `--repo-dir`:

```
entry.jar           signed JAR containing entry.json
entry.json          {timestamp, version, index: {name, sha256, size, numPackages}, diffs}
index-v2.json       repo + packages.<id>.metadata + versions.<apk-sha256>
index-v1.jar        signed JAR containing index-v1.json
index-v1.json       legacy index (apps + packages)
icons/<pkg>.png     app + repo icon
<apk-name>          the APK
```

### `easy-fdroid-repo init-metadata`

```
easy-fdroid-repo init-metadata --apk FILE [--out FILE] [--apksigner PATH] [--aapt2 PATH]
```

Prints a metadata JSON skeleton with `packageName`, `name` (the APK's
application label) and an example category pre-filled.

### `easy-fdroid-repo version`

Prints `easy-fdroid-repo <version>` (the version stamped at build time, or
`1.0.0` from a plain source build). Used by the skill to check whether a
vendored binary is current.

## Metadata file (`--metadata app.json`)

| Field                                        | Required | Notes                                                                             |
| -------------------------------------------- | -------- | --------------------------------------------------------------------------------- |
| `name`                                       | yes      | App name.                                                                         |
| `summary`                                    | yes      | One-line summary.                                                                 |
| `description`                                | yes      | Longer description.                                                               |
| `license`                                    | yes      | SPDX identifier, e.g. `MIT`, `Apache-2.0`, `GPL-3.0-or-later`.                    |
| `packageName`                                | no       | If set it must equal the APK's package name; otherwise the APK's package is used. |
| `sourceCode`, `issueTracker`, `webSite`      | no       | HTTPS URLs shown on the app page.                                                 |
| `categories`                                 | no       | e.g. `["Internet"]`, `["Security"]`, `["Development"]`.                           |
| `authorName`, `authorEmail`, `authorWebSite` | no       | Author information.                                                               |
| `donate`                                     | no       | Donation URL.                                                                     |
| `repoName`, `repoDescription`                | no       | Name/description of the repository itself; default to `name` and `summary`.       |

Unknown JSON fields are rejected (catches typos). See
[`examples/metadata.example.json`](examples/metadata.example.json).

## Hosting

### GitHub Pages via Actions (recommended)

The repository directory is just static files. A typical release workflow:

1. In the job that builds the APK, decode the two secrets to files and run
   `./tools/easy-fdroid-repo/easy-fdroid-repo add --repo-dir fdroid-site/fdroid/repo ...`
   (vendored binary, see above), then upload `fdroid-site` with
   `actions/upload-artifact`.
2. In a deploy job (`permissions: pages: write`, `id-token: write`,
   `environment: github-pages`), download the artifact and use
   `actions/configure-pages`, `actions/upload-pages-artifact` (path
   `fdroid-site`) and `actions/deploy-pages`.

One-time repository settings: **Settings → Pages → Build and deployment →
Source: GitHub Actions**. The site URL is `https://<owner>.github.io/<project>`
and the repo files are at `/fdroid/repo/`, so `--address` is
`https://<owner>.github.io/<project>/fdroid/repo` and users add
`https://<owner>.github.io/<project>`.

A ready-to-adapt, action-SHA-pinned workflow snippet lives in
[`skill/assets/release-workflow.yml`](skill/assets/release-workflow.yml).

### Any other static host / branch

Any HTTPS static host works (GitHub Pages from a branch, Cloudflare Pages,
Netlify, S3+CDN, nginx, …) as long as `index-v2.json`, `entry.jar`,
`index-v1.json`, `index-v1.jar`, `icons/` and the APKs are served from the
`--address` path. For GitHub Pages from a branch, add an empty `.nojekyll` file
at the site root so Jekyll does not touch the files, keep the repository files
in a directory (e.g. `fdroid/repo`) and point Pages at the branch - running
`easy-fdroid-repo add --repo-dir fdroid/repo ...` without `--keep` keeps old versions
in place across releases.

## Signing keys and trust

- **APK signing key**: your app's own signing key. The tool records the APK's
  signer certificate SHA-256 in the index (`manifest.signer.sha256`,
  `preferredSigner`, and the v1 `signer` field). Android and the F-Droid client
  require the signer to stay the same across updates. A debug-signed APK works
  in a self-hosted repository.
- **Repository signing key** (`setup-key.sh`): signs `entry.jar` and
  `index-v1.jar`. The F-Droid client requires a JAR signature with a single
  signer certificate and a single-certificate chain. On first add it shows the
  certificate's SHA-256 fingerprint (trust on first use) and pins it. Publish
  the fingerprint in your README so users can compare. The key does not have to
  be the same as the APK key, and it should never be committed - keep it in
  CI secrets. Rotating it changes the fingerprint, so users have to re-add the
  repository.
- The index JARs are zip archives with a single JSON entry, signed by
  `apksigner` with `--v1-signing-enabled true --v2-signing-enabled false
--v3-signing-enabled false --v4-signing-enabled false --min-sdk-version 23
--max-sdk-version 24` (SHA-256 digests. The client rejects MD5/SHA-1
  manifests in index-v2).

## Verifying a generated repository

```sh
jarsigner -verify site/fdroid/repo/entry.jar site/fdroid/repo/index-v1.jar
jq . site/fdroid/repo/entry.json site/fdroid/repo/index-v2.json
```

Checks that matter (all enforced by the F-Droid client):

- `entry.json` → `index.sha256` equals the SHA-256 of `index-v2.json`, and
  `index.size` its byte size.
- Every `versions.<sha256>.file.sha256` and `size` matches the APK file, and
  `manifest.signer.sha256[0]` matches `apksigner verify --print-certs <apk>`.
- `entry.timestamp` is newer than the previously pushed index (the tool
  guarantees this when it reads the previous `index-v2.json`/`entry.json`).
- `repo.address` equals the URL the client fetches (see
  [Repository URL](#repository-url-the-fdroid-repo-gotcha)).
- The signed JAR contains the exact `entry.json` / `index-v1.json` on disk.

To test without a device, serve the site root locally over HTTPS (the client
requires HTTPS or localhost) and add `https://…/fdroid/repo` in the F-Droid
client.

## Limitations

- One app (package) per repository directory.
- Only the JSON fields the tool knows are preserved from an existing
  `index-v2.json`. The directory should be managed by `easy-fdroid-repo` (not mixed
  with an `fdroidserver`-generated repo in the same directory).
- No incremental `diff/` files in index-v2 (the full index is small and is
  downloaded each update). No `archive` repository. No screenshots/feature
  graphics. One locale (`en-US`).
- ABI is not restricted by the tool - it indexes whatever APK you give it
  (the `nativecode` field reflects the APK). An APK that only contains
  `arm64-v8a` native libraries is shown as such by the client.
- Version codes must increase across releases for clients to offer updates
  (that is up to your build).

## Releasing this tool

1. Bump `Version` in `internal/version/version.go`, commit, push.
2. _Actions → Create release tag → Run workflow_ (leave `version` empty to
   use the one from `version.go`). It pushes the tag.
3. The tag push triggers `release.yml`, which builds the amd64 + arm64
   binaries and opens the GitHub release.

## Agent skill

[`skill/`](skill/) contains an OpenCode/agent skill (`fdroid-repo`) that
vendors the tool into another project, generates the repository signing key
and CI secrets, writes the metadata file, wires up the release workflow with
GitHub Pages, and writes the README install instructions. A deep dive on the
index format and client verification rules is in
[`skill/references/fdroid-format.md`](skill/references/fdroid-format.md).
