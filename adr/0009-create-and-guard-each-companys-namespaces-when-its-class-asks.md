# ADR-0009: Create and guard each company's namespaces when its class asks

- **Status:** superseded by ADR-0016, under which the operator creates no
  namespaces and a Company runs in its own; before that, that a Company
  whose class changes to another PerCompany class with another `namePrefix`
  is refused (`NamespacesClassChanged`) was superseded by ADR-0010, which
  kept its namespaces, and that boxes still run in the engine pod was
  superseded, for a class that sets `spec.boxPods`, by ADR-0014, under which
  the engine started them as pods in the boxes namespace
- **Authority:** `internal/controller` (`company_namespaces.go`, `company_place.go`), with the
  API in `api/v1alpha1/namespaces_types.go` and the admission policies in
  `config/admission/manager_policy.yaml` and
  `config/admission/company_namespace_labels.yaml`
- **Enforced-by:** the controller suite's "A class's per-company namespaces"
  specs, `TestCompanyNamespaceNames`,
  `TestCompanyOfLabelsMapsWhatTheOperatorLabelled`,
  `TestTheEngineRunsWhereStatusNamesItsWorkloadNamespace`,
  `TestEngineClassNamespaces`, `TestManagerCompanyNamespaces`,
  `TestOnlyTheOperatorLabelsACompanysNamespace`,
  `TestCompanyNamespaceRightsAreOptIn`

## Context

Until now the operator never created a namespace. Whoever wrote a Company
first made its namespace, labelled it, and kept one Company per namespace,
because within a namespace nothing keeps two Companies apart: whoever can
create a pod there can mount either's keyring. A provisioner that writes
Company records therefore needed rights to create namespaces, bind roles and
write quotas and network policies across the cluster, far more than writing
a record and reading its status.

A company's boxes run code its people and agents supply. A box in the
engine's namespace could mount the engine's Secrets, so a box needs a
namespace of its own that holds none.

## Decision

An EngineClass may set `spec.namespaces.mode: PerCompany`. For each
accepted Company of such a class, the operator creates two namespaces: a
workload namespace that the engine runs in, with its Secrets, volumes,
routes and policies, and a boxes namespace meant for the company's boxes
alone. The
default, `Shared`, creates none. The mode and the class's `namePrefix`
cannot change once the class exists.

The engine runs in the workload namespace. Boxes still run in the engine
pod ([ADR-0008](0008-run-a-seats-executor-in-the-engine-pod-that-holds-it.md)),
unless the class's `spec.boxPods` has the engine start them in the boxes
namespace
([ADR-0014](0014-let-a-companys-engine-run-its-boxes-as-pods-in-its-boxes-namespace.md)),
under the constraints below.

- **Names.** The workload namespace is `<namePrefix><company>`, the boxes
  namespace `<namePrefix><company>-box`, both within 63 characters since a
  prefix is at most 12 and a Company's name 47. No two Companies share one,
  by refusal rather than by the form of the name: a Company of the class
  whose name ends in `-box` is refused (`NameReserved`), so no workload name
  equals a boxes name; one name in several namespaces of a class stays with
  the Company whose UID its namespaces carry, whatever Company of the name
  appears or switches to the class later, and a name whose namespaces do
  not exist goes to the oldest Company the class admits, by creation then
  UID, read from the API server whichever is reconciled first; the others
  report `NamespaceTaken`; and a
  PerCompany class whose prefix starts, or is started by, an older
  PerCompany class's is refused (`PrefixConflict` on its Accepted condition
  and on its Companies), so `co-` with `x-y` and `co-x-` with `y` never meet.
  No refusal names the other Company or its namespace.
- **Ownership.** A namespace is the Company's when it carries the operator's
  labels (`app.kubernetes.io/managed-by`, `app.kubernetes.io/component`,
  `crewlet.ai/company`, `crewlet.ai/company-namespace`) and
  `crewlet.ai/company-uid` with the Company's UID. The operator decides this
  from the API server, never its cache. It creates an absent namespace with a
  create, which fails if the name was taken meanwhile, and updates an
  existing one only at the resourceVersion it checked. A namespace of the
  name that is not the Company's is never adopted (`NamespaceTaken`, whose
  message does not name it). Two admission policies make the labels proof:
  `manager-writes` lets the manager create a namespace only named
  `<prefix><company>` (with `-box` for the boxes) after its labels, with all
  of them and the restricted Pod Security level, and
  never change them afterwards; `company-namespace-labels`, installed with
  the manager's company namespace rights, keeps everyone else, the manager
  by its exact user name and the `system:masters` group apart, from setting,
  changing or removing them. The chart's tenant provisioner protects
  `crewlet.ai/` and `app.kubernetes.io/` by default too.
- **Guards.** Each namespace carries the restricted Pod Security level
  (enforced, audited and warned at `latest`) and the class's labels, a
  ResourceQuota and a LimitRange from the class, a default ServiceAccount
  that mounts no token, and `crewlet-default-deny`, which admits nothing.
  The workload namespace also admits the boxes namespace to the data pods'
  public port. In the boxes namespace a box may reach the cluster's DNS pods
  on port 53, its engine's public port, and addresses outside the cluster in
  each family the class's `networkPolicy.egress.exceptCIDRs` or the boxes'
  own exceptCIDRs name a block of, except those blocks and the cloud metadata
  endpoint, and the boxes' own `egress.to`. The class must list its cluster
  networks in `networkPolicy.egress.exceptCIDRs` and use `networkPolicy.mode:
  Isolated`. Every guard is applied again on every reconcile, and changes to
  them reach the Company through watches on their labels.
- **Status.** `status.namespaces` names the namespaces the operator created
  for the Company, read on every reconcile from the namespaces that carry its
  UID and full identity, never from status and never cleared by a refusal or
  an error: it is where the engine runs, which the finalizer, a suspension and
  the operator's calls to the engine rely on. `NamespacesReady` reports them: `Guarded`, `NamespaceTaken`,
  `NamespaceRetained`, `NamespaceTerminating` (with since when and what holds
  it), `NameReserved` (a name ending in `-box`, or one that would give an
  engine object a guard's name), `PrefixConflict`, or `GuardsNotApplied` when the API
  server refused a write. Neither
  name is created until both are checked. `Ready` waits on it, and the
  operator runs no engine for the Company until it is `True`.
- **Clean-up.** The Company's finalizer finds the workload namespace by the
  Company's UID, stops the engine there, and keeps the Company while it
  cannot read where the engine runs. It then deletes the boxes namespace,
  and the workload namespace under `deletionPolicy: Delete`, each with its UID
  as a precondition. Under `Retain` the workload namespace stays with exactly
  the volumes and the keyring that opens them: the routes, which hold the
  company's hostnames, the Services, network policies, disruption budgets,
  preflight Jobs, the ServiceAccount and every other Secret (the bootstrap
  Secrets with the class's and the Company's values, the tokens and the
  operate credential) are deleted. A Company created again with the same name and namespace finds it
  and reports `NamespaceRetained`: it is never adopted on its own, but by an
  administrator who deletes it or labels it with the new Company's UID.
- **References across the namespaces.** The Company and every object a
  person writes for it (Seats, Units, LLMProviders, MCPServers and the
  Secrets they reference) stay in the Company's namespace, under the
  same-namespace rule, which this record keeps. Everything the operator
  makes for the engine (its keyring and token Secrets, bootstrap Secrets,
  ServiceAccount, Services, StatefulSets and their volumes, preflight Jobs,
  disruption budgets, routes and network policies) is in the workload
  namespace, written from what it reads in the Company's, and the operator
  reaches the engine there. An object there carries no owner reference,
  which names an owner in its own namespace and whose absence the garbage
  collector would read as a deleted owner: `crewlet.ai/company` and
  `crewlet.ai/company-namespace` tie it to the Company, `crewlet.ai/role:
  engine` tells it from the namespace's guards (`crewlet.ai/role: guard`),
  which the operator never takes for one of the engine's objects, and
  deleting the namespace deletes it. A pod reads Secrets of its own namespace only, so a
  value the Company's `runtime.env` takes from its own Secret is copied into
  the engine's bootstrap Secret, as a class's values are; the class's
  `engine.imagePullSecrets`, which name Secrets in the engine's namespace, are
  refused with this mode. The API access Secret that `status.apiAccessSecretRef`
  names stays in the Company's namespace, where a consumer of the Company
  reads it. Nothing in either created namespace references the other: a box
  reaches its engine over the network alone.
- **A Company that changes class.** A Company whose class, named or the
  default, changes to one that would run its engine elsewhere than where it
  ran is refused rather than given a second engine on a new keyring and new
  volumes beside the first, which would keep running unmanaged:
  `NamespacesModeChanged` for a class of the other mode (in its own namespace,
  or in a workload namespace), `NamespacesClassChanged` for a PerCompany
  class whose prefix names another workload namespace. Moving its data is not
  the operator's to decide, and it is created again to move.
  (Superseded in part by
  [ADR-0010](0010-keep-a-companys-namespaces-when-it-changes-class.md): a
  Company that changes to another PerCompany class keeps its namespaces, and
  only `NamespacesModeChanged` remains.)
- **What the record may ask for.** A Company names its class, as before,
  and its `deletionPolicy` decides whether the workload namespace is kept. It
  cannot name its namespaces or set their labels, quota, limits or network
  rules: those are the class's, which only the cluster's administrators
  write, so whoever writes Company records cannot widen its own guards.
- **Constraints on the changes that move the engine and boxes.** No role is
  bound in the boxes namespace to a workload ServiceAccount beyond the ones
  the change names; a box pod sets `automountServiceAccountToken: false`;
  and no box is started before `status.namespaces.boxes` is set.

## Consequences

Creating and deleting namespaces and writing ResourceQuotas and LimitRanges
are rights the manager holds only where they are asked for: the chart's
`companyNamespaces.enabled`, or `config/company-namespaces` beside
`dist/install.yaml`. Without them such a class's Companies report
`GuardsNotApplied`, and a deleted one is kept, reporting
`NamespacesNotDeleted`, until they are back: they must stay while any
Company of such a class exists.

A box reaches neither IPv6 nor IPv4 unless a block of that family is named,
because "everything" of a family would include the cluster's own networks
of it.

The obvious alternative, a provisioner creating the namespaces as the
chart's tenant provisioner role allows, keeps that writer's identity broad
and leaves the boxes namespace and its rules to each platform to get right.
A separate controller that copies each Company into a namespace it creates
would keep the operator's rules intact but doubles every record and its
status.

This record does not decide how boxes are started in the boxes namespace,
nor which identity the engine uses there; it does not add timed deletion,
and it does not require one Company per namespace for Companies outside
this mode.
