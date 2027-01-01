# Releasing

Maintainer runbook for publishing the Crewlet Operator. Releases are driven by
tags, and there are two kinds; every push to `main` is published too, as a
[build of main](#builds-of-main):

| Ref | Publishes | How |
|---|---|---|
| `vX.Y.Z` | the operator: image, Helm chart, GitHub Release | [`.github/workflows/release.yml`](.github/workflows/release.yml), calling [`publish.yml`](.github/workflows/publish.yml) |
| `main` | a build of main: image, Helm chart, no Release | [`.github/workflows/main-build.yml`](.github/workflows/main-build.yml), calling [`publish.yml`](.github/workflows/publish.yml) |
| `main`, daily | [the box base image](#the-box-base-image) alone, rebuilt | [`.github/workflows/box-rebuild.yml`](.github/workflows/box-rebuild.yml), calling [`publish.yml`](.github/workflows/publish.yml) |
| `api/vX.Y.Z` | the Go module `github.com/crewlet/crewlet-operator/api` | the tag itself; Go's module proxy serves it |

Nothing in the tree records a version, so there is no version bump to make and
nothing for a tag to disagree with: **the tag is the version.**

## The operator: `v*` tags

`release.yml` checks the tag, calls `publish.yml` for the box base image, then
again for the rest of the build (the `engine`, `gate`, `image`, `scan`,
`publish` and `chart` jobs below), both named from the tag, then creates the
GitHub Release.

```mermaid
flowchart TD
    T["git push origin v0.2.0"] --> M
    M["on main<br/>the tagged commit is on main, before anything is pushed"] --> B
    B["box<br/>the box base image: built, scanned, signed, attested<br/>then tagged :v0.2.0"] --> E
    B --> I
    E["engine<br/>ghcr.io/crewlet/crewlet:main resolved to a digest<br/>Crewlet's signature checked<br/>copied to ghcr.io/crewlet/crewlet-operator/engine<br/>tagged with its Crewlet commit"] --> G
    E --> V
    I["image<br/>buildx: linux/amd64 + linux/arm64<br/>the manager image pushed by digest, no tag"] --> V
    G["gate<br/>make check passes on the tagged commit, against that Crewlet commit"] --> S
    V["scan<br/>the manager image and the engine copy, each platform, by digest<br/>no fixable HIGH or CRITICAL vulnerability"] --> S
    S["publish<br/>cosign keyless signature and GitHub build-provenance<br/>attestation on the scanned digest<br/>both listed by the registry, both checked as a user would<br/>then tagged :v0.2.0, :v0.2, :latest<br/>the engine signed and tagged v0.2.0"] --> C
    C["chart<br/>helm package --version 0.2.0 --app-version v0.2.0<br/>push to oci://ghcr.io/crewlet/charts, sign"] --> R
    R["GitHub Release<br/>notes: the engine and the Kubernetes minor, then the merged pull requests<br/>install.yaml with the image pinned by digest"]
```

What a release publishes:

- **The image** `ghcr.io/crewlet/crewlet-operator`, for linux/amd64 and
  linux/arm64, tagged `vX.Y.Z`, `vX.Y` and `latest`. A pre-release tag
  (`vX.Y.Z-rc.N`) publishes the image under that tag alone: no `vX.Y`, no
  `latest`. It carries an SBOM, a keyless cosign signature and a
  GitHub build-provenance attestation, all bound to the manifest digest.
- **The engine image** the release was tested against,
  `ghcr.io/crewlet/crewlet-operator/engine:vX.Y.Z`: Crewlet's `main` image
  as the `gate` job tested it, copied whole (both platforms, the same
  digest) and signed by this workflow like the operator's image. The
  operator runs no engine of its own, so this is what an installer names in
  an EngineClass ([Installing](docs/guides/installing.md#engine-image)), and
  the operator orders its tag: a class moved back to an older release's
  engine is refused.
- **The box base image** `ghcr.io/crewlet/crewlet-operator/box:vX.Y.Z`, for
  both platforms, signed and attested like the operator's image
  ([The box base image](#the-box-base-image)).
- **The Helm chart** `oci://ghcr.io/crewlet/charts/crewlet-operator`, at
  version `X.Y.Z` (SemVer has no `v`) with appVersion `vX.Y.Z`. The chart's
  default image tag is empty, which means its appVersion, so a released chart
  deploys the image built from the same tag. The chart is signed with cosign
  too.
- **The GitHub Release**, with notes GitHub generates from the titles of the
  pull requests merged since the previous tag (sorted by
  [`.github/release.yml`](.github/release.yml)) after a line naming the
  engine image by tag and digest and the Crewlet commit it was built from,
  and one naming the two Kubernetes minors the release supports
  (`ENVTEST_K8S_VERSION`'s, which every suite of the `gate` job's `make
  check` runs on, and `ENVTEST_K8S_PREVIOUS_VERSION`'s, which its CRD and
  chart suites run on as well; ADR-0017); and `install.yaml`: the kustomize-rendered CRDs and
  manager, with the image pinned by digest.

A tag with a pre-release suffix (`v0.2.0-rc.1`) is published as a GitHub
pre-release and does not move `latest`.

The first job, `on-main`, publishes nothing and holds no write permission:
it fails the release unless the tagged commit is an ancestor of `main`, and
every job that pushes anything, even an untagged image, waits for it. A tag
on an unmerged branch pushes nothing, so a mistaken tag costs only its
deletion.

The `engine` job keeps the engine the release is tested against.
Every suite runs Crewlet's `main` image (ADR-0002), a tag that moves with
every build of Crewlet's `main`, and GHCR deletes the image it named once
`main` has moved and that image is an hour old, often minutes after the
move ([Images from main](https://github.com/crewlet/crewlet/blob/main/RELEASING.md#images-from-main)):
sooner than the gate takes, and long before anybody installs the release.
So the job resolves the tag to one digest, checks Crewlet's signature on it
for the commit its label names, and copies it by that digest into
`ghcr.io/crewlet/crewlet-operator/engine`, tagged with that commit, before
anything is tested. The copy names a Crewlet commit and nothing about the
release, so one a failed release leaves behind claims nothing.

The `gate` job publishes nothing: it fails the release unless `make check`
passes on the tagged commit, against the Crewlet commit the `engine` job kept
(`CREWLET_VERSION`). A tag on a commit that broke since it merged releases
nothing of the operator, only the box base image, which is out by then
([If a release goes wrong](#if-a-release-goes-wrong)). Nor does a tag pushed
while Crewlet's `main` breaks the operator. Once Crewlet's `main` is
fixed, re-run all of the release's jobs, so that the `engine` job reads
`main` again (re-running the failed `gate` alone tests the same engine); if
the operator needed the fix instead, delete the tag and tag the commit that
carries it ([If a release goes wrong](#if-a-release-goes-wrong)).
Once the gate passes, the `publish` job tags the kept engine with the
release's version and signs it, and the Release's notes name it.

The `image` job, beside them once the box is published, builds the manager
image for both platforms and pushes it by digest with no tag, so it names
nothing either, and one a failed release leaves behind claims nothing. The
`scan` job publishes nothing: it holds every image to
[the image scan](#the-image-scan). The `publish` job waits for the gate and
the scan, then signs the image's digest, attests it, checks both and tags it.

The check is there because a signature can be lost with every step green.
cosign and `actions/attest` write to one list in the registry, and while the
registry doesn't show that list yet, the attestation is written over the
signature. `cosign verify` doesn't notice, since it passes on the attestation
too. So the job first finds both in one read of the list
(`scripts/check-signed.sh`), then runs the commands under
[Verifying a release](#verifying-a-release), and only then tags the image.
`test/workflows` holds that order, and runs these steps' scripts with
stand-ins for the registry.

### The image scan

Every image a release publishes is scanned with [Trivy](https://trivy.dev)
first, on both platforms, by the digest it is published at: the manager
image its job pushed with no tag, and the engine copy.
Only then does the `publish` job sign and tag them. The scan
covers the OS packages and the Go binaries, and fails on a HIGH or CRITICAL
finding that has a fixed version (`--ignore-unfixed`). The job holds no token
that can push or sign, since the scanner and its database are fetched as it
runs; it reads the packages and logs in to the registry to pull them, so it
scans a private package as it does a public one (GHCR creates a package
private on its first push). `ci.yml`'s `image scan` job runs the same scan on its own platform's
manager image, so a finding shows on the pull request or push to `main` that
meets it rather than first on a tag. It is a job of its own that restores and
saves no Actions cache, so nothing the scanner runs can reach a cache that
jobs holding more restore, `publish.yml`'s `engine` job among them.

The engine's findings are Crewlet's: its own image workflows hold every image
they publish to the same scan (its RELEASING.md, "The image scan").
A finding in the engine that a fix has reached since its image was built is
cleared by a new image of Crewlet's `main`, whose build takes every Debian
fix; then re-run all of the release's jobs, as for a failed `gate`. A finding
in the manager image is cleared on `main` here: an indirect Go
module is raised to the fixed release
([CONTRIBUTING.md](CONTRIBUTING.md#latest-versions)). The box base image has
a scan of its own, with the same settings, in `publish.yml` and in `ci.yml`'s
`box image scan` job: a finding in a Debian package is cleared by the next
build, which takes every Debian fix, and one in Node.js or npm by the Node.js
release that carries the fix (`box/Dockerfile`).

Neither the engine nor the manager image has accepted findings. The box has:
npm bundles its own `tar`, and no npm release carries one with the fixes yet,
all but one of which are in a new major version alone, so a box with npm cannot
pass without them.
`box/.trivyignore.yaml` lists each by its id, at npm's copy alone, with the
reason and a date it ends on, and only the two box scans name it, so any other
finding in the box, and these in any other image, still fail. When a scan of
the box fails, whether on a new finding or on that date:

1. If a Node.js release has the fix, take it in `box/Dockerfile` and drop the
   entries it clears, and the file with the last of them.
2. If none has, read the advisory against how a box uses npm. Only where it
   gives a package nothing the package's own code would not have, add or
   extend the entry, by a month at most, in a pull request that says so.

### Cutting a release

1. Make sure `main` is green (the `on-main` and `gate` jobs refuse a commit
   that is not on `main` or does not pass `make check`, but finding out from a failed
   release is slower), and that the pull request titles since the last
   tag read as release notes (`gh pr list --state merged --base main`); fix a
   title before tagging, because the notes are generated from them. The
   line naming the engine is written by the release itself.
2. Choose the version. While the API is `v1alpha1`, releases are `v0.Y.Z`:
   bump `Y` for anything that changes the API or behaviour, `Z` for fixes.
3. Tag `main` and push the tag:

   ```bash
   git switch main && git pull --ff-only
   git tag -s v0.2.0 -m "v0.2.0"
   git push origin v0.2.0
   ```

4. Watch the `release` workflow. When it finishes, check the Release page and
   verify the artifacts as below.

If the API changed since its last tag, tag the API module in the same sitting
(below), so a consumer can depend on the API the operator release serves.

### Verifying a release

```bash
# The image signature: signed by this repository's publish workflow, at a v* tag.
cosign verify ghcr.io/crewlet/crewlet-operator:v0.2.0 \
  --certificate-identity-regexp '^https://github.com/crewlet/crewlet-operator/\.github/workflows/publish\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

# The build provenance.
gh attestation verify oci://ghcr.io/crewlet/crewlet-operator:v0.2.0 --repo crewlet/crewlet-operator

# The engine it was tested against, signed by the same workflow.
cosign verify ghcr.io/crewlet/crewlet-operator/engine:v0.2.0 \
  --certificate-identity-regexp '^https://github.com/crewlet/crewlet-operator/\.github/workflows/publish\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

# The chart.
helm pull oci://ghcr.io/crewlet/charts/crewlet-operator --version 0.2.0
cosign verify ghcr.io/crewlet/charts/crewlet-operator:0.2.0 \
  --certificate-identity-regexp '^https://github.com/crewlet/crewlet-operator/\.github/workflows/publish\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

### One-time setup

The workflows publish with the run's own `GITHUB_TOKEN`; there are no stored
secrets. After the first build of main, two settings live in GitHub rather
than in the tree:

- make the `crewlet-operator`, `crewlet-operator/engine` and
  `crewlet-operator/box` container
  packages and the `charts/crewlet-operator` package public, and link them
  to this repository (Package settings), so a pull needs no credentials;
- protect `v*` and `api/v*` tags so only maintainers can create them.

The first release also changes what the README says about itself: put a
Release badge in front of the others, in the form the engine's README uses,

```markdown
[![Release](https://img.shields.io/github/v/release/crewlet/crewlet-operator?style=flat-square&color=7c56ff&label=release)](https://github.com/crewlet/crewlet-operator/releases)
```

and drop "and nothing is released yet" from its alpha callout and "and has
no release yet" from its Status section. Until a release exists the badge
reads "no releases or repo not found", which is why it is not there now.
The Quickstart says it too: its step 2 (`docs/getting-started.md`) builds
the operator's image from a checkout because "the operator has no release
yet". The documentation site publishes each release's copy of the docs under
that release's version, so rewrite the step in the tree the tag is cut from,
to install the released image and chart.

### If a release goes wrong

A tag that produced broken artifacts is not moved or reused: the image and
chart may already have been pulled, and their signatures name the tag. Fix
the problem on `main` and release the next patch version. If the workflow
failed before publishing anything of the operator (a failed `on-main`, `gate` or
`scan` publishes nothing of it; an
untagged image the `image` job pushed claims nothing), delete the tag
(`git push --delete origin vX.Y.Z`), fix, and tag again. A `publish` job that
failed before it tagged the image, on a lost signature for one, left the image
public by its digest alone: re-run the job, which signs and attests again.
The box base image is published first, so a release that fails after it leaves
`box:vX.Y.Z` behind, signed for the tagged commit. It is good as a box image and
claims nothing of the operator; the same version tagged again moves it to the
new build's.

## Builds of main

Every push to `main` runs `main-build.yml`, which calls `publish.yml` as a
release does: the engine kept, `make check` against it, both images scanned
by digest, then signed, attested and tagged, and the chart pushed and signed.
Beside that it calls it for the box base image, and neither waits for the
other: a finding in the box fails the box alone.
A build that fails a gate publishes nothing of the operator under its own names,
and its box base image all the same. Builds run one at a
time in push order; a push that arrives while another already waits replaces
it, and that commit gets no build of its own.

What a build of main publishes, `<sha>` being the first 12 hex digits of the
commit:

- **The image** `ghcr.io/crewlet/crewlet-operator:sha-<sha>`, which is kept
  and is what an installation pins, by digest, and `:main`, which moves to
  each newer build. A build re-run after `main` has moved on publishes its
  `sha-` tag alone, so `:main` never goes back.
- **The engine image** it was tested against,
  `ghcr.io/crewlet/crewlet-operator/engine:sha-<sha>`, kept here because
  Crewlet's own `main` images are deleted within the hour. It is no semantic
  version, so `DowngradeRefused` does not order it
  ([Engine image](docs/guides/installing.md#engine-image)).
- **The box base image** `ghcr.io/crewlet/crewlet-operator/box:sha-<sha>`.
- **The Helm chart** `oci://ghcr.io/crewlet/charts/crewlet-operator` at
  version `0.0.0-main.sha-<sha>`, appVersion `sha-<sha>`: a pre-release below
  every release, so `helm` never takes it for one, and deploying the `sha-`
  image, never `:main`.

A build of main is tested and scanned like a release, and promises nothing
more: no compatibility between builds, no release notes, no support window.
Its signatures name `publish.yml` at `refs/heads/main`, where a release's
name it at `refs/tags/v…`, so a verifier picks releases, builds of main, or
both:

```bash
cosign verify ghcr.io/crewlet/crewlet-operator:sha-<sha> \
  --certificate-identity 'https://github.com/crewlet/crewlet-operator/.github/workflows/publish.yml@refs/heads/main' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

The engine copy and the chart (`ghcr.io/crewlet/charts/crewlet-operator:0.0.0-main.sha-<sha>`)
verify the same way; `gh attestation verify` checks the image's provenance as
for a release.

## The box base image

`ghcr.io/crewlet/crewlet-operator/box` is what an executor box needs besides a
harness ([The box base image](docs/reference/box-pods.md#the-box-base-image)),
built from `box/Dockerfile` for linux/amd64 and linux/arm64. It is the half of
`publish.yml` a caller asks for with `box: true`: the `box` job builds it and
pushes it by digest with no tag, `box-scan` holds that digest to
[the image scan](#the-image-scan) on each platform, and `box-publish` signs it,
attests it, checks both and tags it. `make check` reads nothing in it, so what
holds it is the checks its Dockerfile runs on each platform and the scan;
`ci.yml` runs both on every pull request, and `make test-e2e-box-pods` starts a
harness in it.

| Published by | Tag |
|---|---|
| a release | `vX.Y.Z` |
| a push to `main` | `sha-<sha>` |
| the daily rebuild | `sha-<sha>-<yyyymmdd>`, the day in UTC |

The daily rebuild (`box-rebuild.yml`) builds `main`'s newest commit again, so
Debian's security fixes reach the image within a day while `main` is quiet.
That commit may have no build of its own: its push may have been replaced by a
newer one while it waited, or may have failed `make check`. The rebuild
does not look, since it takes nothing from the rest of a build. So a rebuild's
tag says which `box/Dockerfile` it was built from, and nothing of an operator
or an engine of that commit. GitHub stops the schedule of a repository nobody
has pushed to for 60 days; enable the workflow again in the Actions tab.

All three are signed by `publish.yml`, a rebuild at `refs/heads/main` as a
build of main is, for the commit it was built from:

```bash
cosign verify ghcr.io/crewlet/crewlet-operator/box:sha-<sha>-<yyyymmdd> \
  --certificate-identity 'https://github.com/crewlet/crewlet-operator/.github/workflows/publish.yml@refs/heads/main' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
gh attestation verify oci://ghcr.io/crewlet/crewlet-operator/box:sha-<sha>-<yyyymmdd> --repo crewlet/crewlet-operator
```

## The API module: `api/v*` tags

The API types are the Go module `github.com/crewlet/crewlet-operator/api`
(see [CONTRIBUTING.md](CONTRIBUTING.md#two-go-modules)). Go resolves a module
in a subdirectory from tags prefixed with that directory, so the API is
released by pushing a tag of the form `api/vX.Y.Z`:

```bash
git tag -s api/v0.2.0 -m "api/v0.2.0"
git push origin api/v0.2.0
```

Consumers then run `go get github.com/crewlet/crewlet-operator/api@v0.2.0`.

API module versions are independent of operator versions. Choose them by what
changed in `api/` alone:

- while the API is `v1alpha1`, `v0.Y.Z`: bump `Y` for a change to the types,
  `Z` for documentation or validation fixes that change no field;
- once a `v1` API is served, the module follows SemVer: a removal or a
  change of meaning to an exported type is a new major version.

The operator module keeps requiring the API through `replace ./api`, so it
always builds against the types in the same commit; the tag is for consumers.
