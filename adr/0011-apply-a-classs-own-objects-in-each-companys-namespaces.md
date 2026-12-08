# ADR-0011: Apply a class's own objects in each company's namespaces

- **Status:** superseded by ADR-0016, under which the operator creates no
  namespaces and a Company runs in its own
- **Authority:** `internal/controller` (`company_namespace_objects.go`), with
  the API in `api/v1alpha1/namespaces_types.go` and the rights in the chart's
  `dist/chart/templates/company-namespaces/rbac.yaml`
- **Enforced-by:** the controller suite's per-company namespaces specs on a
  class's objects, `TestClassObjectsRefuseWhatTheSchemaCannotSee`,
  `TestAppliedKindsReadTheRecord`, `TestEngineClassNamespaces`,
  `TestCompanyNamespaceObjectRules`, `TestCompanyNamespaceObjectsPolicy`,
  `TestOnlyTheOperatorLabelsACompanysNamespace`

## Context

Under a class's `namespaces.mode: PerCompany` the operator creates each
company's workload and boxes namespaces and keeps their guards
([ADR-0009](0009-create-and-guard-each-companys-namespaces-when-its-class-asks.md)).
A cluster often needs more in every tenant namespace than those guards: a
network policy of its network plugin's own kind, or a policy that gives a
namespace's pods their security groups. The operator cannot know those kinds,
and nobody else can create the objects in time: the namespaces appear when a
Company does, and the engine starts in them as soon as they are guarded.

## Decision

The class lists such objects in `namespaces.perCompany.workload.objects` and
`boxes.objects`, each whole in an entry's `manifest`, an embedded resource. The operator applies each into
the namespace with server-side apply after the namespace's own guards, with
`metadata.namespace` set and its labels (the Company's name and namespace,
and `crewlet.ai/role: object`, a role of the class's objects alone, never a
guard's) over the object's own, and fills in nothing else. An object of the
name that it did not apply is never adopted (`ObjectNameTaken`): the class's
other objects are still applied, and no engine is started until it is gone,
though one that already runs runs on.

- **What may be listed.** The schema refuses an object without a name, one
  with `generateName`, and one of a kind that runs, scales or reroutes pods
  or grants rights (`Pod`, `ReplicationController`, `Endpoints`,
  `EndpointSlice`, the `apps`, `batch`, `autoscaling` and
  `rbac.authorization.k8s.io` groups) or that the operator keeps in the
  namespaces itself, which the class's own fields set
  (`NamespaceObjectKindRefused`). What the schema cannot see, the operator
  refuses: a namespace in the object, owner references, finalizers or a
  status, more than 16 KiB, a kind and name repeated in one list, a
  cluster-scoped kind, and a kind the cluster does not serve. The class
  reports `Accepted=False` naming each object, and each of its Companies
  `NamespacesReady=False` naming the class, both `ObjectRefused`. A Company
  whose namespaces do not exist gets none and no engine, so no engine starts
  in a namespace without a guard its class asks for; one whose namespaces
  exist keeps them guarded, with the class's other objects applied and
  nothing pruned, and its engine is reconciled on, so a refused object never
  freezes a suspension or a change of the class.
- **Pruning.** The operator records the kinds it applied in each namespace's
  `crewlet.ai/applied-kinds` annotation, before it applies any, as an
  ApplySet records its kinds on its parent. It deletes each object of a
  recorded kind that carries the labels of a class's object and that the
  class no longer lists, with its UID as a precondition, then narrows the
  record to what the class lists. Neither the record nor the labels can reach
  the operator's own objects: the labels policy keeps the record the
  manager's alone to write, a recorded kind the schema refuses is never read,
  and a guard's role is not an object's. Objects it did not label are never
  touched. A recorded kind the manager may no longer list is reported as a
  Warning event and stays recorded, holding nothing up. The objects go with their namespace; under
  `deletionPolicy: Retain` the kept workload namespace keeps them with its
  other guards.
- **Rights.** The manager writes no kind it is not given: the chart's
  `companyNamespaces.objectRules` names each resource, without wildcards or
  the groups and resources the schema refuses, `crewlet.ai` or
  `admissionregistration.k8s.io`, and grants `get`, `list`, `create`, `patch`
  and `delete` on it. These rules, not the schema's list, are the boundary.
  The chart holds those writes with a ValidatingAdmissionPolicy over the same
  resources, `company-namespace-objects`: only in a namespace the manager
  created for a company, and only objects labelled as a class's. Without the
  rights the API server refuses the apply and the Companies report
  `GuardsNotApplied`.

## Consequences

The operator watches none of these kinds, which only a class names: a cache
of an arbitrary kind across the cluster would need rights to watch it and
hold every object of it. It looks at a Company again every five minutes
while its class lists objects, so one somebody changes or deletes is applied
again within that, or sooner on a change of the Company, its class or its
namespaces. Objects are listed for pruning through the API server for the
same reason.

The obvious alternative, a setting of the operator's own (a manager flag or
a chart value), would give every class the same objects, where a platform
that offers several tiers needs a policy per tier, and would split a
namespace's guards between the class and the operator's configuration. A
template language that fills more than the namespace and the labels into an
object is not offered: the objects are the platform's, and whatever they
select can select by the labels the operator adds.

This record does not let a class put objects in the Company's own namespace,
nor anywhere under namespaces mode `Shared`, where whoever creates the
namespace can create them. It does not extend the `manager-writes` admission
policy to the kinds listed, which is generated from `config/admission` and
cannot name kinds only a chart value lists: the chart's
`company-namespace-objects` policy holds them instead, and an installation
from `config/company-namespaces` writes its own for the kinds it grants, as
`docs/guides/installing.md` shows.
