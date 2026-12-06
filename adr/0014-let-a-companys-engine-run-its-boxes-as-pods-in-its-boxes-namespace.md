# ADR-0014: Let a company's engine run its boxes as pods in its boxes namespace, inside guards the operator owns

- **Status:** accepted
- **Authority:** `docs/reference/box-pods.md`, the contract with the engine;
  `internal/controller`, `company_boxpods.go`; `internal/render`,
  `boxpods.go`
- **Enforced-by:**
  - `test/crd.TestEngineClassBoxPods`
  - `test/crd.TestCompanyBoxCeilings`
  - `internal/render.TestBoxPodsPlaceEveryRunInTheKubernetesCell`
  - `internal/render.TestContractKubernetesCell`
  - `internal/controller.TestTheBoxEngineRoleGrantsTheContractAlone`
  - `internal/controller.TestACeilingClosesTheQuotaAndItsMoveOpensIt`
  - `internal/controller.TestABoxPodThatFinishedOrNeverStartedIsSwept`
  - `test/chart.TestTheEngineMayManageOnlyItsOwnBoxes`
  - the runtime suite's box pods specs

## Context

Every seat's executor runs its harness in a box, and runs code the company's
people and agents supply. Under
[ADR-0008](0008-run-a-seats-executor-in-the-engine-pod-that-holds-it.md) a
box is a process tree of the engine pod that holds the seat: it can read the
engine's keyring, secret store and volume, and only the pod's boundary
confines it.
[ADR-0009](0009-create-and-guard-each-companys-namespaces-when-its-class-asks.md)
gives each company of a class a boxes namespace that holds none of the
engine's Secrets, and left open how boxes come to run there.

Crewlet's `kubernetes` cell starts each box as a pod through the Kubernetes
API of the cluster the engine runs in, with plain HTTPS calls and its pod's
own token, and drives it over the remote box protocol, served by a helper
inside the box. It needs a namespace to make pods in, an identity allowed to
make them there alone, and bounds it cannot move.

## Decision

**A class may set `spec.boxPods`, and then every run of its companies is a
box pod in the company's boxes namespace.** It needs `namespaces.mode:
PerCompany`. The class names the box image by digest, the RuntimeClass, the
node pool and the hard time limit; the boxes namespace's LimitRange gives the
default size and the ceiling, and its quota how much the company's boxes may
hold at once. The operator renders them as Crewlet's
`providers.sandbox.kubernetes` with `default_run_in: kubernetes` and no other
cell, so no run lands on an engine pod.

**The engine may manage its company's box pods and nothing else.** The
ClusterRole `crewlet-box-engine` grants pods, the creation and reading of
their Secrets, and the reading of one ConfigMap, never `exec`, `attach`, a
pod's `patch`, a Secret's `update` or another namespace, and grants nothing
until bound. The operator
binds it in the boxes namespace alone to the engine's ServiceAccount, and
gives the engine pods a projected token for it, bound to the pod and expiring
within the hour. The manager may bind that ClusterRole by name only, and the
`manager-writes` admission policy holds every RoleBinding it writes to that
one grant.

**The operator owns every bound.** The quota, the limit range, the network
policies and the role are applied again on every reconcile, and the engine
reads none of them but the ConfigMap below. A Company may set ceilings on totals a meter in the cell writes
onto its status; while one is reached the operator closes the quota to new
boxes, running ones finish, and it writes the state into the ConfigMap
`crewlet-box-limits` so the engine can say why a run is refused. A ceiling
only narrows the class's quota.

**A box is bounded by its hard time limit and the quota, and cleaned up
when its engine is gone.** Every box pod carries `activeDeadlineSeconds` from
the class. The helper in the box ends it once its engine stops touching it,
as the box protocol's lease says, which is housekeeping rather than a bound,
since the box's code runs as the helper's user. The engine deletes the pods
it is done with or finds ended; the operator sweeps box pods that finished
more than ten minutes ago or are still pending fifteen minutes after their
creation, so a run's Secret does not linger.

**The box service retires.** `crewlet-sandboxd`, its image, its rights, the
`BoxService` settings, the per-company box service accounts and tokens, and
`status.boxService` are removed: no release carried them.

## Consequences

A run no longer reads the engine's keyring, store or volume, and the boxes
namespace's guards bound it. No service stands between an engine and its
boxes: the shared part is the Kubernetes API itself, and each engine reaches
only its own boxes namespace. The price is a token in the engine pod, a box
that starts as a pod rather than a process, and an image that holds the
harnesses and the helper.

The obvious alternatives are wrong here. A box service in the cluster (what
this record replaced) holds the right to start pods and run commands in every
company's boxes, sees every company's run secrets, keeps its leases in
memory, and drives each box through the API server's `exec`, which clips
output and long commands and which the API's fairness rules do not cover. A
field on the Company naming the image, the size or the quota would let
whoever writes Company records choose what the class decides. Renewing a
lease on the pod would need `patch` of pods, which would also let an engine
drop a finalizer another party relies on; renewing it on the box's Secret
would need `update` of Secrets and a sweep keyed to a time the engine writes.
The helper keeps the lease the box protocol already has and ends its own box.

This record does not decide how the meter counts, which admission rules a
platform adds, or how many boxes a cluster runs across companies.
