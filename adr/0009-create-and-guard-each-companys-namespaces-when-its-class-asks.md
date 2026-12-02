# ADR-0009: Create and guard each company's namespaces when its class asks

- **Status:** proposed
- **Authority:** `internal/controller` (`company_namespaces.go`), with the
  API in `api/v1alpha1/namespaces_types.go` and the manager's admission
  policy in `config/admission/manager_policy.yaml`
- **Enforced-by:** the controller suite's "A class's per-company namespaces"
  specs, `TestEngineClassNamespaces`, `TestManagerCompanyNamespaces`

## Context

Until now the operator never created a namespace. Whoever wrote a Company
first made its namespace, labelled it, and kept one Company per namespace,
because within a namespace nothing keeps two Companies apart: whoever can
create a pod there can mount either's keyring. A provisioner that
writes Company records therefore needed rights to create namespaces, bind
roles and write quotas and network policies across the cluster, far more
than writing a record and reading its status.

A company's boxes run code its people and agents supply. A box in the
engine's namespace could mount the engine's Secrets, so a box needs a
namespace of its own that holds none.

## Decision

An EngineClass may set `spec.namespaces.mode: PerCompany`. For each
accepted Company of such a class, the operator creates two namespaces:
`<namePrefix><company>`, the workload namespace, for the engine, its
Secrets, volumes, routes and policies; and `<namePrefix><company>-box`, the
boxes namespace, for the company's boxes alone. The default, `Shared`,
keeps today's behaviour.

- **What it creates and keeps.** Each namespace carries the restricted Pod
  Security level (enforce, audit and warn, at `latest`), the class's labels,
  and the operator's own: `app.kubernetes.io/managed-by`,
  `app.kubernetes.io/component` (`workload` or `boxes`), `crewlet.ai/company`
  and `crewlet.ai/company-namespace`. In each it keeps a ResourceQuota and a
  LimitRange from the class. The workload namespace gets a policy that
  denies whatever the engine's own policies do not admit, and one that
  admits the boxes namespace to the data pods' public port. The boxes
  namespace gets one policy: nothing reaches a box, and a box reaches DNS,
  its engine's public port and the egress path (the class's
  `boxes.egress`, else its `networkPolicy.egress`) alone. Every guard is
  applied on each reconcile, so a change to one is taken back.
- **Guards on the operator itself.** A namespace of the name that does not
  carry this Company's labels is never adopted (`NamespacesReady=False`,
  `NamespaceTaken`), nor is one still being deleted
  (`NamespaceTerminating`). The manager's admission policy lets it create a
  namespace only with the company labels and the restricted level, and
  write a ResourceQuota, a LimitRange or a policy over every pod only in a
  namespace it created for a company.
- **Clean-up.** An owner reference cannot point from a namespace to a
  namespaced Company, so the labels tie them. The Company's finalizer, once
  the engine has stopped, deletes the boxes namespace, and the workload
  namespace under `deletionPolicy: Delete`. Under `Retain` the workload
  namespace stays, for a Company created again with the same name in the
  same namespace, which adopts it by its labels.
- **References across the namespaces.** The Company and every object a
  person writes for it (Seats, Units, LLMProviders, MCPServers and the
  Secrets they reference) stay in the Company's namespace, under the
  same-namespace rule, which this record keeps. The engine's objects belong
  in the workload namespace, where the operator writes them from what it
  reads in the Company's. Nothing in either created namespace references
  the other: a box reaches its engine over the network alone.
- **What the record may ask for.** A Company names its class, as before,
  and its `deletionPolicy` decides whether the workload namespace is kept.
  It cannot name its namespaces, their labels, quota, limits or network
  rules: those are the class's, which only the cluster's administrators
  write, so whoever writes Company records cannot widen its own guards.
- **Status.** `status.namespaces.workload` and `status.namespaces.boxes`
  name the namespaces once both are guarded, and `NamespacesReady` reports
  them. Ready waits on it. Under any other mode neither is set.

## Consequences

The manager gains create, patch and delete on namespaces and write on
ResourceQuotas and LimitRanges cluster-wide. RBAC cannot narrow that, so the
admission policy does, as it does for every other kind the manager writes.

`PerCompany` needs `networkPolicy.mode: Isolated`, which the API holds: the
workload namespace denies what no policy admits, and only `Isolated` admits
the engine's own traffic.

A class that stops asking for the namespaces stops guarding them and
reports none; they stay until the Company is deleted, because the workload
namespace may hold what the engine needs.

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
