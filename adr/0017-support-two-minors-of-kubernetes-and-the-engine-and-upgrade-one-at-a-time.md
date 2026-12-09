# ADR-0017 — Support two minors of Kubernetes and of the engine, and upgrade one minor at a time

- **Status:** proposed
- **Authority:** `CONTRIBUTING.md`, "Latest versions" (the minors and every
  place they are written), and `internal/render` (`version.go`, the engine
  version table)
- **Enforced-by:** the `test (envtest, previous Kubernetes)` job in
  `.github/workflows/ci.yml` (`make test-k8s-previous`),
  `internal/render.TestEachEngineMinorGetsTheKeysItReads`,
  `internal/render.TestEveryKeyOfTheVersionTableNamesARelease`, the
  `previous-minor` bootstrap golden and the contract tests over it

## Context

A platform that runs many companies does not upgrade everything at once. It
upgrades its clusters one Kubernetes minor at a time, because Kubernetes
supports nothing else, and it moves its companies' engines in waves, class by
class, so one bad engine reaches a fraction of them. Each of those moves
happens while the operator keeps running: the operator has to work on the
cluster before and after the cluster's upgrade, and drive engines of the
release before and after the wave.

Until now a release supported exactly one of each: the Kubernetes minor its
suites ran on (`ENVTEST_K8S_VERSION`), and the engine its release workflow
copied from Crewlet's `main` (ADR-0002). A cluster upgrade then left the
operator unsupported on one side of it, and an engine one minor older than
the operator was run on whatever the operator rendered for the newest one.
Crewlet decodes `crewlet.yaml` with unknown fields refused, so a key the
older engine does not know stops it at start.

## Decision

**Two Kubernetes minors.** A release supports the newest minor that both the
pinned kind (its default node image) and setup-envtest offer
(`ENVTEST_K8S_VERSION`, as before) and the minor before it
(`ENVTEST_K8S_PREVIOUS_VERSION`, the newest release of that minor
setup-envtest offers). Every suite runs on the newest minor, as before. The
previous minor runs the suites whose outcome is the API server's own:
`test/crd` (every CEL rule, default and sample) and `test/chart` (the RBAC
and admission policies, acting as the subjects they bind), as `make
test-k8s-previous`, a CI job of its own beside `test (envtest)`. A rule or
policy one minor's API server refuses fails there. Both minors move together
when kind and setup-envtest ship the next one, and code kept only for the
minor that drops out goes with the move. A release's notes name both.

**Two engine minors.** A release supports the engine its workflow copied and
tested (`ghcr.io/crewlet/crewlet-operator/engine:<release>`) and engines one
minor older. The operator renders each pod's `crewlet.yaml` for the engine
image the pod runs: one table in `internal/render` names every key not every
supported engine reads, with the first release that reads it, and a key is
rendered only for an engine that reads it, or, where nothing safe can stand
in for it, the engine is not run. A tag that is no version is the newest
engine. A row goes once its release is older than every engine a release
supports, so the table holds at most one minor of history.

**One minor at a time, operator first.** A platform upgrades in this order,
and never skips a minor of either:

1. The operator, to the next release. It runs the engines already deployed,
   now one minor older than its own, and the cluster's minor, now the older
   of its two.
2. The engines, class by class: set `spec.engine.image` to the release's
   engine (or a Company's `spec.runtime.version`, where the class allows
   it). Each data pod rolls onto the image and a `crewlet.yaml` rendered for
   it. Once a pod runs ready on it, the version is recorded on the data
   volume claim (`crewlet.ai/engine-version`), and an older one is refused
   from then on (`DowngradeRefused`): the engine migrates its data forward
   only, so going back is a restore.
3. The cluster, to the next Kubernetes minor, while the operator supports
   both.

The next operator release may then follow. An operator two minors ahead of
an engine, or a cluster two minors ahead of the operator's older one, is
outside what any release supports.

## Consequences

- A cluster upgrade and an engine wave no longer need an operator release
  timed to them, and a class can stay on the previous engine for a full
  release while the platform watches the new one on another class.
- The previous Kubernetes minor is proven for the API server's rules alone.
  The controller suite (about eight minutes under the race detector, against
  a real engine) and the kind suites run on the newest minor only: running
  them twice would double the longest jobs of every pull request. A behaviour
  of the API server the controllers depend on that changed between the two
  minors is caught by nothing until a platform meets it. The follow-up is a
  kind run on the previous minor's node image in the release workflow, where
  it runs once per release rather than per pull request.
- The previous engine minor is proven by the render tests, which hold the
  table to what each minor is given, and by the contract tests, which have
  the engine validate the document rendered for the previous minor. That
  engine is Crewlet's `main` (ADR-0002), not the previous release's engine,
  because no operator release has shipped one yet. The follow-up, once one
  has: the release workflow runs the `internal/render` contract tests with
  `CREWLET_VERSION` set to the Crewlet commit the previous release's engine
  was built from, which its release notes name.
- The table orders engines by their image tag, which names a Crewlet release.
  The engine an operator release copies is tagged with the operator's
  release instead, which orders against Crewlet's releases only by chance.
  Until Crewlet publishes releases of its own, a class that names the copy is
  rendered for whatever that tag reads as; the copy should also carry the
  version the engine reports (`crewlet version`), and the installing guide
  name that tag. This record does not decide how.
- The engine table is not a feature switch: it never turns off what the
  engine reads, and a Company cannot choose a rendering. `GET
  /operate/capabilities` is not used for it, because `crewlet.yaml` must be
  right before the engine starts, when there is nothing to ask.
- Not decided here: how long a release is supported, or whether fixes are
  backported to one.
