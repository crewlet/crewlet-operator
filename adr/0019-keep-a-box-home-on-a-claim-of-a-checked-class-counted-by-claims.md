# ADR-0019: Keep a box's home on a claim of a class the operator checks, count the homes by claims, and hold every claim the engine touches to a home

- **Status:** accepted
- **Authority:** `docs/reference/box-pods.md`, "Kept homes", the contract
  with the engine; `internal/controller`, `company_boxhomes.go`; the API in
  `api/v1alpha1/boxpods_types.go` (`BoxHomes`); the admission policies in
  `config/box-pods/box_pods_policy.yaml` and
  `config/admission/manager_policy.yaml`, with the chart's copies
- **Enforced-by:**
  - `test/crd.TestEngineClassBoxHomes`
  - `internal/render.TestKeptHomesAreNamedOnlyOnceTheirClassFits`
  - `internal/controller.TestAHomesClassMustBindAtItsFirstPodAndDeleteWhatItReleases`
  - `internal/controller.TestADataClaimNeverMeetsTheHomesBound`
  - `internal/controller.TestTheHomesAreKeptOnAClassThatFitsAlone`
  - `internal/controller.TestHomesAreLetGoWhereTheEngineKeepsNone`
  - `internal/controller.TestTheBoxEngineRoleGrantsTheContractAlone`
  - the controller suite's "A Company's box pods" spec "keeps the homes'
    quota, and names their class to the engine only while it binds at the
    first pod and deletes what it releases"
  - `test/chart.TestTheEnginesClaimsAreBoxHomes`
  - `test/chart.TestNoHomeIsMadeWhereTheClassKeepsNone`
  - `test/chart.TestTheEngineMayManageOnlyItsOwnBoxes`
  - `test/chart.TestManagerKeepsTheBoxGuardsAlone`
  - `test/chart.TestManagerSweepsTheEnginesBoxesAlone`

## Context

Crewlet's kubernetes cell can keep a conversation's box home on a
PersistentVolumeClaim, so the conversation's next turn starts, on any engine
node, in the files its last one left. The engine is told a StorageClass and a
size, makes each claim itself, owns it by its box pod while the box runs,
and keeps, takes and deletes it after. It is namespace-only and may not read
StorageClasses, so it takes the class it is told on trust.

Under [ADR-0016](0016-run-box-pods-in-the-companys-own-namespace.md) the
engine's token, which anything in an engine pod can read, already creates
pods and Secrets that only admission holds to a box. Claim rights are wider:
an update can give any claim of the namespace an owner, and the garbage
collector then deletes it, the Company's data claim included. A
StorageClass that binds early places a home where its box may not run, and
one that retains volumes keeps every home let go. And a namespace quota
counts claims and bytes per class, beside the Company's data claims, which
grow.

## Decision

`spec.boxPods.homes` names the StorageClass and the size, from 1Gi to 1Ti.
The operator reads the StorageClass, reports it on the Company's
`BoxHomesKept`, and names it to the engine only while it binds at the first
pod (`WaitForFirstConsumer`) and deletes what it releases (`Delete`);
otherwise, and wherever the class sets no homes, it deletes every home claim
in the namespace, since a kept home has no owner. The manager alone reads
the StorageClass; the engine is granted no StorageClass.

The engine's one ClusterRole grants claim `get`, `list`, `create`, `update`
and `delete`, never `watch` or `patch`, whatever the class: it is bound to
every company's engine, and a role per setting would be a second role and
binding to keep. The box pods policy makes the grant safe: it admits a claim
the engine creates only of the shape's homes class and size, named and
labelled as a home, on a volume of its own, with no owner; an engine update
only of a home, changing no spec, finalizer, or label or annotation outside
`crewlet.ai/`, and owning it by one box pod at most, neither controller nor
blocking; and an engine delete only of a home. A claim's update and delete
are held for the engine's identity alone, so the volume controllers and the
garbage collector are never refused.

The homes' ResourceQuota `crewlet-box-homes` counts the homes' class's
claims, unscoped: `quota.pods`, which the API requires beside homes, plus
every other claim of the class in the namespace, those the data StatefulSet
is about to make included.

## Consequences

A count, not bytes: every home is created at most the homes' size and the
engine may not grow one, so the homes' bytes are bounded by `quota.pods`
times the size without a byte limit (only a person with update rights on
claims can resize a home, and that person can edit the quota too), and a byte limit on the class would
also bound data claims that grow, which a namespace's quota cannot tell
apart. A separate homes count would state the boxes' budget twice. The
StorageClass's capacity is the platform's to size.

A claim of the homes' class that someone other than the operator makes in
the namespace is counted only on the next reconcile, and may meet the
homes' bound before then; one Company per namespace, with nothing else in
it (ADR-0016), is the supported shape.

The class check reads the StorageClass on the box pods' resync, every
minute; a class changed in place is judged within it, and a StorageClass's
binding mode and reclaim policy cannot change once it is made.
