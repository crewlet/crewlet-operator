# ADR-0014: Let a company's engine run its boxes as pods in its boxes namespace, inside guards the operator owns

- **Status:** accepted; that the box pods run in a boxes namespace, need
  `namespaces.mode: PerCompany` and are guarded by that namespace's quota,
  limit range and network policies is superseded by ADR-0016, under which
  they run in the Company's own namespace, counted by a quota scoped to
  them and held by admission policies that read the class's shape there
- **Authority:** `docs/reference/box-pods.md`, the contract with the engine;
  `internal/controller`, `company_boxpods.go` and `company_boxnotice.go`;
  `internal/render`,
  `boxpods.go`; the API in `api/v1alpha1/boxpods_types.go`; the admission
  policies in `config/admission/manager_policy.yaml` and
  `config/company-namespaces/box_pods_policy.yaml`, with the chart's copies
- **Enforced-by:**
  - `test/crd.TestEngineClassBoxPods`
  - `test/crd.TestCompanyBoxBudget`
  - `test/crd.TestCompanyBoxBudgetStatus`
  - `test/crd.TestCompanyBoxLimit`
  - `internal/render.TestBoxPodsPlaceEveryRunInTheKubernetesCell`
  - `internal/render.TestContractKubernetesCell`
  - `internal/controller.TestTheBoxEngineRoleGrantsTheContractAlone`
  - `internal/controller.TestABudgetClosesTheQuotaOnceItsCostReachesItsLimit`
  - `internal/controller.TestABudgetThatCannotBeJudgedClosesTheQuota`
  - `internal/controller.TestTheBoxesNoticeSaysWhyInWordsThatHoldStill`
  - `internal/controller.TestABoxLimitBoundsTheQuotaUntilItExpires`
  - `internal/controller.TestABoxLimitsCeilingsReachTheMembers`
  - `internal/controller.TestTheBudgetsJudgementIsWrittenOnlyWhenItMoves`
  - `internal/controller.TestBoxBudgetMovedPassesAMoveOfTheTotals`
  - `internal/controller.TestABoxPodThatFinishedOrNeverStartedIsSwept`
  - `internal/controller.TestRemovingSaysWhatHoldsWhatIsLeft`
  - `internal/controller.TestBoxesNeverReachTheAPIServer`
  - `internal/controller.TestTheDocumentWaitsForTheBoxesNamespace`
  - the controller suite's box pods specs in "A class's per-company
    namespaces", among them "keeps a deleted Company and its boxes namespace
    until a finalizer releases its last box pod"
  - `test/chart.TestTheEngineMayManageOnlyItsOwnBoxes`
  - `test/chart.TestManagerBindsTheBoxEngineRoleToItsCompanysEngineAlone`
  - `test/chart.TestManagerKeepsTheBoxShapeInABoxesNamespaceAlone`
  - `test/chart.TestManagerSweepsTheEnginesBoxesFromABoxesNamespaceAlone`
  - `test/chart.TestConfigCompanyNamespacesGrantWhatTheChartDoes`
  - `test/chart.TestBoxPodsTakeTheClassShape`
  - `test/chart.TestTheClassListsItsRuntimeClassTolerations`
  - `test/chart.TestConfigBoxPodsPolicyIsTheCharts`
  - `internal/render.TestMirroredEngineDeclarationsAreUnchanged`, which
    fails when the engine's box pod changes, so the policy is checked
    against it again
  - `internal/controller.TestTheBoxesNoticeIsWrittenWhenTheQuotaClosesAndRemovedWhenItOpens`
  - `internal/controller.TestTheBoxesNoticeIsWrittenAgainFromAFreshReadWhenAnotherWriteLandsFirst`
  - `internal/controller.TestBoxesOpenSaysWhyTheMembersAreNotTold`
  - `internal/controller.TestAWithdrawalRemovesTheBoxesNotice`
  - `internal/engine.TestSetLimitsWritesBackWhatItRead`
  - `internal/engine.TestEngineLimitsTakeANoticeAndRefuseAStaleWrite`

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
API of the cluster the engine runs in, with client-go and its pod's own
token, and runs every command, read and write in it over the API server's
`pods/exec`. It needs a namespace to make pods in, an identity allowed to
make them there alone, and bounds it cannot move.

## Decision

**A class may set `spec.boxPods`, and then every run of its companies is a
box pod in the company's boxes namespace.** It needs `namespaces.mode:
PerCompany`. The class names the box image by digest, the RuntimeClass, the
node pool, the hard time limit, and the API server's endpoints the engine
pods may reach; the boxes
namespace's LimitRange gives the default size and the ceiling, and its quota
how much the company's boxes may hold at once. The operator renders them as
Crewlet's `providers.sandbox.kubernetes` with `default_run_in: kubernetes`
and no other cell, so no run lands on an engine pod, and renders no document
before the boxes namespace exists.

**The engine may manage its company's box pods and nothing else.** The
ClusterRole `crewlet-box-engine` grants pods, exec into them, the creation
of their Secrets and the reading of the pods' resource metrics, never
`attach`, a pod's `patch`, a Secret's read or `update` or another namespace,
and grants nothing until bound. The operator
binds it in the boxes namespace alone to the engine's ServiceAccount, and
gives the engine pods a projected token for it, bound to the pod and expiring
within the hour. The manager may bind that ClusterRole by name only, and the
`manager-writes` admission policy holds every RoleBinding it writes to that
one grant, whose one subject is the engine ServiceAccount the boxes
namespace's company label names. A binding the API server refuses holds the
engine pods as they are (`BoxEngineNotBound`): an engine that could start no
box would hold every run.

**The operator owns every bound.** The quota, the limit range, the network
policies and the role are applied again on every reconcile, and the engine
reads none of them. The engine counts what its
boxes use into its usage totals, from each pod's record and the cluster's
resource metrics, and the operator copies those totals whole onto
`status.usageTotals` (ADR-0013). A Company may set a box budget: a limit,
rates on the totals' meters and what was left at one reading of them. What
is available is what was left less what the totals add since at the rates,
what the box pods not yet ended can still cost to their hard time limits
and grace, and what the quota could have let box pods cost since the totals
were read. The operator sizes the quota's pods, for a Company its class no
longer accepts too, to the live box pods and the new ones what is available
pays a whole run at the ceiling for, so Kubernetes' admission bounds what new
boxes commit; running ones finish. It judges the budget and writes the quota
first in every reconcile, and at least once a minute whatever else fails, so
the budget can be passed by at most the boxes that refill freed places
between two judgements. A reading of another series counts the current one
from zero. A budget it cannot judge closes the quota: totals that stop being
copied grow what is unread until it closes. It writes the judgement onto
`status.boxBudget`. A budget only narrows the class's quota.

**The members are told why their boxes are closed.** The engine holds a run
a closed quota refuses as it holds one a full quota has no room for, and
says nothing of why. So while the quota is closed the operator writes one
notice of its own, `crewlet-operator-boxes` (kind `limit`, severity
`warning`), on the engine's limits record through the operate routes
(ADR-0013), which every member sees on the dashboard, and removes it once
the quota opens. Its words move only with the judgement, never with the
charges of running boxes, so it is written when the quota closes or the
budget or limit moves. The record is shared: every write reads it first and
writes back the people and seat limits and every other writer's notice as
read, again from a fresh read where another write lands first. An engine
that takes no notice, or a class that grants no operate routes, tells
nobody, and `BoxesOpen` says so.

A Company may instead, or as well, set a box limit that another controller
judges and renews: a number of box pods, a lease and the ceilings the
members are told of. The operator prices nothing for it: it holds the quota's pods
to the limit, closes the quota once the lease lapses so a writer that stops
fails closed, and names the ceilings in the notice as they are. With both,
the narrower holds.

**Every pod created in a boxes namespace takes the class's shape, whoever
creates it.** The engine pod's token can be read by anything that runs
there, the company's own code included, so the role alone would let that
code start any pod in the boxes namespace. The admission policy
`crewlet-operator-box-pods`, shipped with the company namespace rights,
matches every pod creation in a boxes namespace and admits only one that
carries the box labels, no finalizers, the class's RuntimeClass, image
(init containers included) and node selector (the pod's may hold
more, such as what the RuntimeClass adds), an `activeDeadlineSeconds` above
zero and at most the class's `maxRunSeconds`, a grace period of at most 30
seconds, the namespace's `default` ServiceAccount with no token mounted, and
`emptyDir` and Secret volumes only, and that names no node, shares none of
the node's namespaces, takes neither system priority class and sets no pod
affinity or anti-affinity. A pod tolerates only what the class lists, and
the two `NoExecute` tolerations for not-ready and unreachable nodes the API
server adds to every pod; a RuntimeClass's scheduling tolerations are
refused until the class lists them, by name. The policy reads the shape from
the ConfigMap `crewlet-box-shape` the operator writes in each boxes
namespace, which the engine cannot read or write, and refuses every pod
where it is missing. It has no exemption: a pod an administrator makes by
hand in a boxes namespace is refused too, and the engine is granted neither
`pods/binding` nor `pods/ephemeralcontainers`, the two ways to change where
or what a created pod runs. The policy holds the boxes to their sandbox,
nodes, time and identity without any admission a platform adds. It refuses
the two system priority classes and holds no other: a box naming a high one
could preempt other workloads, and pinning priority is the platform's
admission rule.

**A box pod carries no finalizer.** The engine counts a box to its end
before it deletes its pod, so nothing need hold a deleted box pod, and a
deleted one frees its room in the quota at once.

**A box is bounded by its hard time limit and the quota, and cleaned up
when its engine is gone.** Every box pod carries `activeDeadlineSeconds` from
the class. The engine's box meter ends a box whose engine node has left the
fleet, which is housekeeping rather than a bound. The engine deletes the pods
it is done with or finds ended, once it has counted them; the operator
deletes the Secret of a box pod that finished more than ten minutes ago, so a
run's environment does not linger, the pod a day after it finished, so an
engine that was away can still count it, and a pod still pending fifteen
minutes after its creation.

**Nothing made under a grant outlives it.** When the class drops `boxPods`,
the operator deletes the RoleBinding, then the box pods and Secrets by their
labels and UIDs, its ConfigMap and its notice on the engine's limits record,
and keeps the grant's record on the namespace until a fresh look finds none
of them. When a Company is deleted,
it does the same once the engine has stopped, wherever the namespace carries
the grant's record, and keeps the Company and its boxes namespace until none
of them is left, a finalizer's hold included; only then does the namespace
go. A deletion that may not remove them is reported as one that may not
delete the namespaces (`NamespacesNotDeleted`). A finalizer whose owner never
runs keeps the Company until an administrator removes it from the pods.

**The box service retires.** `crewlet-sandboxd`, its image, its rights, the
`BoxService` settings, the per-company box service accounts and tokens, and
`status.boxService` are removed: no release carried them.

## Consequences

A run no longer reads the engine's keyring, store or volume, and the boxes
namespace's guards bound it. No service stands between an engine and its
boxes: the shared part is the Kubernetes API itself, and each engine reaches
only its own boxes namespace. The price is a token in the engine pod, a box
that starts as a pod rather than a process, and an image that holds the
harnesses.

The obvious alternatives are wrong here. A box service in the cluster (what
this record replaced) holds the right to start pods and run commands in every
company's boxes, sees every company's run secrets and keeps its leases in
memory. A helper in the box serving the engine would put Crewlet in every
box image and a port in every box's network policy; over `exec` the box
image holds no part of Crewlet and nothing connects to a box, and a
command's script and credentials ride its stdin, out of the API server's
audit log. A
field on the Company naming the image, the size or the quota would let
whoever writes Company records choose what the class decides. Renewing a
lease on the pod would need `patch` of pods, which would also let an engine
change the labels the operator sweeps and withdraws its boxes by; renewing it on the box's Secret
would need `update` of Secrets and a sweep keyed to a time the engine writes.
Instead the engine's box meter ends a box whose node has left the fleet, as
the fleet's own roster says, and needs neither.

A finalizer held by a usage meter would make the meter part of every box's
end: while it did not run, deleted box pods, the run Secrets they own and a
deleted Company would stay. Counting a box before its pod is deleted, from
the pod's own record, gives the same guarantee and holds nothing.

The shape is proved rule by rule against a real API server, which runs the
RuntimeClass and default toleration admission before the policy; the
ServiceAccount admission it does not run is stood in for by a pod naming the
`default` ServiceAccount. No end-to-end test starts a box on a cluster with a
RuntimeClass and a network plugin.

This record does not decide how the engine counts its boxes, what a budget's
rates are, which admission rules a platform adds beyond the box shape, or how many boxes a cluster runs across
companies.
