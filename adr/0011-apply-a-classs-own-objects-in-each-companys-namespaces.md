# ADR-0011: Apply a class's own objects in each company's namespaces

- **Status:** accepted
- **Authority:** `internal/controller` (`company_namespace_objects.go`), with
  the API in `api/v1alpha1/namespaces_types.go` and the rights in the chart's
  `dist/chart/templates/company-namespaces/rbac.yaml`
- **Enforced-by:** the controller suite's per-company namespaces specs on a
  class's objects, `TestClassObjectsRefuseWhatTheSchemaCannotSee`,
  `TestAppliedKindsReadTheRecord`, `TestEngineClassNamespaces`,
  `TestCompanyNamespaceObjectRules`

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
`metadata.namespace` set and its guard labels (the Company's name and
namespace, `crewlet.ai/role: guard`) over the object's own, and fills in
nothing else.

- **What may be listed.** The schema refuses an object without a name, one
  with `generateName`, and one of a kind that runs pods or grants rights
  (`Pod`, `ReplicationController`, the `apps`, `batch` and
  `rbac.authorization.k8s.io` groups) or that the operator keeps in the
  namespaces itself, which the class's own fields set
  (`NamespaceObjectKindRefused`). What the schema cannot see, the operator
  refuses before it creates or guards either namespace: a namespace in the
  object, a kind and name repeated in one list, a cluster-scoped kind, and a
  kind the cluster does not serve. The class reports `Accepted=False` and
  each of its Companies `NamespacesReady=False`, both `ObjectRefused`, so no
  engine starts in a namespace without a guard its class asks for.
- **Pruning.** The operator records the kinds it applied in each namespace's
  `crewlet.ai/applied-kinds` annotation, before it applies any, as an
  ApplySet records its kinds on its parent. It deletes each object of a
  recorded kind that carries its guard labels and that the class no longer
  lists, then narrows the record to what the class lists. Objects it did not
  label are never touched. The objects go with their namespace; under
  `deletionPolicy: Retain` the kept workload namespace keeps them with its
  other guards.
- **Rights.** The manager writes no kind it is not given: the chart's
  `companyNamespaces.objectRules` names each resource, without wildcards, and
  grants `get`, `list`, `create`, `patch` and `delete` on it. Without them the
  API server refuses the apply and the Companies report `GuardsNotApplied`.

## Consequences

The operator watches none of these kinds, which only a class names: a cache
of an arbitrary kind across the cluster would need rights to watch it and
hold every object of it. An object somebody changes or deletes is applied
again on the Company's next reconcile, which a change of the Company, its
class or its namespaces starts, and the manager's resync period bounds.
Objects are listed for pruning through the API server for the same reason.

The obvious alternative, a setting of the operator's own (a manager flag or
a chart value), would give every class the same objects, where a platform
that offers several tiers needs a policy per tier, and would split a
namespace's guards between the class and the operator's configuration. A
template language that fills more than the namespace and the labels into an
object is not offered: the objects are the platform's, and whatever they
select can select by the labels the operator adds.

This record does not let a class put objects in the Company's own namespace,
nor anywhere under namespaces mode `Shared`, where whoever creates the
namespace can create them; and it does not extend the `manager-writes`
admission policy to the kinds listed: the policy is generated from
`config/admission`, which cannot name kinds only a chart value lists.
