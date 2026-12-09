# ADR-0016: Run box pods in the Company's own namespace, and create no namespaces

- **Status:** accepted
- **Authority:** `docs/reference/box-pods.md`, the contract with the engine;
  `internal/controller`, `company_boxpods.go` and `company_boxbudget.go`;
  `internal/render`, `boxpods.go`; the API in
  `api/v1alpha1/boxpods_types.go`; the admission policies in
  `config/admission/manager_policy.yaml`,
  `config/box-pods/box_pods_policy.yaml` and
  `config/box-pods/box_disk_policy.yaml`, with the chart's copies
- **Enforced-by:**
  - `test/crd.TestEngineClassBoxPods`
  - `internal/render.TestBoxPodsPlaceEveryRunInTheKubernetesCell`
  - `internal/render.TestMirroredEngineDeclarationsAreUnchanged`, whose
    `(*KubeBoxes).start` entry fails when the engine changes what it does
    with a box's Secret
  - the controller suite's "A Company's box pods" specs, among them "lets one
    Company of a namespace run box pods, and holds the engine of a second
    until the first lets go" and "binds the engine only once the box shape
    has settled, and never waits again once it is bound"
  - `internal/controller.TestTheBoxEngineRoleGrantsTheContractAlone`
  - `test/chart.TestTheEngineMayManageOnlyItsOwnBoxes`
  - `test/chart.TestManagerBindsTheBoxEngineRoleToItsCompanysEngineAlone`
  - `test/chart.TestManagerKeepsTheBoxGuardsAlone`
  - `test/chart.TestManagerIsolatesTheBoxPodsAlone`
  - `test/chart.TestManagerSweepsTheEnginesBoxesAlone`
  - `test/chart.TestBoxPodsTakeTheClassShape`
  - `test/chart.TestTheEnginesPodsAndSecretsAreBoxes`
  - `test/chart.TestTheEngineExecsIntoItsBoxesAlone`, and
    `internal/render.TestMirroredEngineDeclarationsAreUnchanged`'s
    `kubeBoxName` entry, which fails when the engine names its box pods
    otherwise
  - `test/chart.TestTheClassSizesTheBoxDisk`
  - `test/chart.TestConfigBoxPodsPoliciesAreTheCharts`
  - `test/chart.TestBoxPodsRightsAreOptIn`

## Context

[ADR-0009](0009-create-and-guard-each-companys-namespaces-when-its-class-asks.md)
had the operator create a workload and a boxes namespace for each company of
a class that asked, guard them with a quota, a limit range and policies,
and run the engine in the workload namespace without an owner reference.
[ADR-0010](0010-keep-a-companys-namespaces-when-it-changes-class.md) kept
those namespaces across a class change,
[ADR-0011](0011-apply-a-classs-own-objects-in-each-companys-namespaces.md)
applied a class's own objects in them, and
[ADR-0014](0014-let-a-companys-engine-run-its-boxes-as-pods-in-its-boxes-namespace.md)
ran a company's boxes as pods in its boxes namespace.

That made the operator a namespace provisioner: it needed rights to create
and delete namespaces and to write quotas, limit ranges and arbitrary kinds
in them, a policy to keep everyone else off their labels, name rules so two
Companies could never meet, and a second place for every engine object to
live. A platform that hosts tenants already decides where each one runs,
and creates each tenant's namespace with the guards it wants
([multi-tenancy](../docs/guides/multi-tenancy.md)). Two provisioners of the
same namespaces is one too many, and the boxes namespace was the only part
of it that bought isolation the platform could not give.

This record supersedes ADR-0009, ADR-0010 and ADR-0011 whole, and ADR-0014
where it places the box pods in a boxes namespace, needs `PerCompany` for
them, and guards them by that namespace's quota, limit range and policies.

## Decision

**The operator never creates, labels or deletes a namespace.** A Company
runs in its own namespace, and the engine and everything the operator makes
for it are there, owned by the Company. Isolation between Companies is the
platform's: one Company per namespace, created by its provisioner (the
chart's `tenantProvisioner`). `namespaces.mode`, `status.namespaces`,
`NamespacesReady`, a class's namespace objects and the opt-in rights to
create namespaces are removed, with no migration code: a Company is moved
off `PerCompany` by recreating it, as `docs/guides/multi-tenancy.md` says.

**Box pods run in the Company's namespace.** A class's `spec.boxPods` renders
Crewlet's `providers.sandbox.kubernetes` with that namespace. It needs
`networkPolicy.mode: Isolated` and `networkPolicy.egress.exceptCIDRs`, so the
box pods' policy has the engine pods' policy to fit with and the cluster's
networks to keep the boxes from. At most one Company of a namespace may run
box pods: the role binding, the shape, the quota and the policy have fixed
names the engine and the admission policies find them by. A second Company
there whose class sets `boxPods` is held as it is (`BoxEngineNotBound`)
until the first lets go.

**RBAC cannot keep a pod's creator from mounting a Secret, so admission
does.** Whoever may create pods in a namespace may mount any Secret of it,
take environment from one, or project a ServiceAccount token, and the
engine's token can be read by anything running in an engine pod. The
ValidatingAdmissionPolicy `crewlet-operator-box-pods` (CEL, no webhook) takes
its parameters from the ConfigMap `crewlet-box-shape` the operator writes in
the Company's namespace and holds every pod carrying the box labels, and
every pod the engine's ServiceAccount creates, to the class's shape: the
engine's labels and name, the RuntimeClass, image, node selector,
tolerations and hard time limit; the default ServiceAccount with no token;
`emptyDir` volumes and the one Secret named as the pod; no `envFrom` and no
`valueFrom` but `fieldRef` and `resourceFieldRef`; the restricted Pod
Security checks, since the namespace holds the engine and cannot enforce
that level for it alone; and limits within the class's ceiling and box
disk. The engine may delete only box pods, and every Secret it creates is a
box's: named as its pod, labelled as a box, `Opaque`, immutable and owned by
that pod alone.

**The engine's exec is held to its box pods by their name.** The engine
runs every command in a box over `pods/exec` (ADR-0014), and RBAC grants
exec into every pod of a namespace or none. Box pods share the Company's
namespace with the engine's own data and seat pods, whose processes hold
the keyring and the engine's credentials, so the same policy matches
`CONNECT` on `pods/exec` and lets the engine's ServiceAccount exec only into
a pod named `box-` and 12 lowercase hexadecimal digits, as the engine names
every box (`kubeBoxName`). An exec reaches admission as a `CONNECT` that
names the pod and carries none of it, so its labels cannot be read there;
the name stands for them because the policy holds every pod that takes a
box's name, whoever creates it, to a box. Anyone else's exec is not the
policy's. A namespace without the shape is not the policy's
(`parameterNotFoundAction: Allow`): the operator writes the shape before it
binds the engine and removes it after the binding, so no engine there may
create a pod while the shape is missing.

**The first grant waits for the shape to settle.** The API server reads the
shape through the admission policy's parameter informer, and honours the
binding through the RBAC authorizer's own watch. The two are separate
watches, so an API server could see the binding before the shape and, under
`Allow`, admit a pod no shape holds. The operator therefore binds the engine
only once the shape has existed for ten seconds (its `creationTimestamp`
against the operator's clock), and holds the engine pods until then
(`BoxGuardsSettling`). Ten seconds is far beyond a watch's usual lag, but it
is not a guarantee: an API server whose parameter informer lags further, or
an operator clock far ahead of the API server's, leaves the gap open. A
grant already made never waits again, and the shape is removed only after
the binding, so the wait covers the one moment the shape is new.
`parameterNotFoundAction: Deny` would close the gap, but it refuses every
request the policy matches in a namespace without the shape: the policy
matches every pod and Secret the engine creates and every pod with the box
labels, and nothing marks a namespace as one that runs box pods, since the
operator no longer labels namespaces. Every Company of a class without box
pods, and every namespace with no Company at all, would have its pods and
Secrets refused.

**The engine creates Secrets and reads none.** The engine creates a box's
Secret after its pod and never reads it back (`(*KubeBoxes).start`): it
reaches a box it did not start by the pod alone. The box engine role grants
`create` on Secrets and no `get`, `list` or `watch`, so the engine's token
reads no Secret of the Company's namespace. A box gets no token and mounts
only its own Secret, so the run's code reads no other.

**Box limits are counted by a quota that counts the box pods alone.** A
namespace-wide ResourceQuota or LimitRange would hold the engine's own pods
to the boxes' bounds. The ResourceQuota `crewlet-boxes` is scoped
`Terminating`: it counts only pods with `activeDeadlineSeconds`, which every
box pod has and no engine pod does. Its `hard` is the class's
`boxPods.quota` (pods, CPU and memory alone, which a scoped quota bounds),
with its pods narrowed by a box budget or a box limit as ADR-0014 decides.
The `manager-writes` policy holds every quota the manager writes to that
name and scope. A box's size is the class's `boxPods.size`, written into the
engine's document as its default and ceiling; the engine requests and limits
CPU and memory alone, so the MutatingAdmissionPolicy
`crewlet-operator-box-disk` gives each box container the class's disk
request and limit, 2Gi and 10Gi unless the size names them, and the box
pods policy refuses a box past the ceiling.

**The box pods' network is theirs.** The NetworkPolicy `crewlet-boxes`
selects the box labels: a box takes no connection, its engine's included,
since the engine drives it through the API server's `pods/exec`, and reaches
the cluster's DNS, its engine's
public port, and addresses outside the cluster but the cloud metadata
endpoints, `networkPolicy.egress.exceptCIDRs`, the API server's CIDRs and the
class's own box exceptions; never another pod of the cluster.

## Consequences

The operator's rights shrink to what it makes for a Company in that
Company's namespace, and `kubectl get namespaces` shows only the platform's.
A Company that ran under `PerCompany` must be recreated in a namespace of
the platform's, with its volumes moved; the API is v1alpha1 and no release
carried `PerCompany`'s boxes.

The obvious alternative, keeping a boxes namespace beside the Company's,
would keep the engine's Secrets out of the boxes' namespace by the
namespace's boundary. It also needs the operator to create that namespace,
and the boxes gain nothing from it that the admission policy does not give:
a box mounts no Secret but its own, holds no token and reaches no pod. The
engine's token reads no Secret in either place, and the namespace must still
hold one Company and nothing of anyone else's, since its token creates and
deletes pods there.

A LimitRange for the boxes' defaults was rejected for the same reason as an
unscoped quota: it would give the engine's pods defaults and maxima meant
for a box. Scoping the quota by a priority class would need the platform to
own a class for boxes; the `Terminating` scope needs nothing.

This record does not decide how the platform isolates tenants beyond one
namespace each, and leaves ADR-0014's budget, limit, notice, sweep, withdrawal
and finalizer decisions as they are.
