# Hosting Many Tenants on the Operator

With the operator, a platform's control plane runs no engines: it writes
Kubernetes objects, a namespace per tenant, and reads back what they report.

Such a control plane decides which tenants exist and which service tier each
runs on, connects each company to its people's Slack and GitHub, and shows
them their company. This guide describes what the operator does for it, and
what the control plane has to do itself.

```mermaid
sequenceDiagram
    participant P as The company's people
    participant CP as Control plane
    participant K as Kubernetes API
    participant O as Crewlet Operator
    participant E as Engine
    P->>CP: a new company, on a tier
    CP->>K: Namespace, Company, Units, Seats, LLMProviders (server-side apply)
    K-->>O: watch
    O->>E: StatefulSet, Services, routes, the company document
    O->>K: status: endpoints, apiAccessSecretRef, Seat URLs
    CP->>K: read status
    CP-->>P: "Create your Slack app with this request URL"
    P->>CP: the Slack app installed
    CP->>K: Secret lead-slack (botToken, signingSecret)
    O->>E: the credentials, a new revision
```

## The platform's side

The platform's administrators install the operator
([Installing](installing.md)) and write each service tier as an
`EngineClass` (a tier here has nothing to do with Crewlet's Tier A and Tier B
configuration): the engine image, the size of a company's data pod and
volume, how webhooks reach it, limits on seats and tool servers, and the
model providers the platform offers. A class is cluster-scoped and
references the platform's own Secrets in the platform's namespace. Tenants cannot read those Secrets, but
every value a class gives an engine reaches the tenant: see
[What a tenant can read](#what-a-tenant-can-read).

```yaml
apiVersion: crewlet.ai/v1alpha1
kind: EngineClass
metadata:
  name: team
spec:
  # Only the namespaces the control plane put on this tier.
  allowedNamespaces:
    matchLabels: {example.com/tier: team}
  engine:
    image: <your registry>/crewlet@sha256:<digest>   # crewlet <commit>
  data:
    resources:
      requests: {cpu: 500m, memory: 1Gi}
      limits: {memory: 4Gi}
    storage: {size: 20Gi}
  exposure:
    webhooks:
      mode: Gateway
      gateway:
        parentRefs: [{namespace: gateway-system, name: public}]
      hostname: "{{uid}}.hooks.example.com"
  networkPolicy:
    mode: Isolated
    # The control plane calls every engine of the class.
    apiConsumers:
      - namespaceSelector: {matchLabels: {kubernetes.io/metadata.name: platform}}
        podSelector: {matchLabels: {app: control-plane}}
    # The cluster's pod, Service and node networks: an engine runs code its
    # tenant supplies.
    egress:
      exceptCIDRs: [10.0.0.0/8]
  limits:
    maxSeats: 20
    maxMCPServers: 10
  platformLLMProviders:
    # Every opted-in tenant can read this key: give the class a gateway's
    # per-tenant virtual key, never the platform's own.
    - name: platform-claude
      harness: ClaudeCode
      model: claude-sonnet-5
      auth:
        mode: APIKey
        apiKeySecretRef: {namespace: platform, name: llm-gateway-team, key: apiKey}
      env:
        # The gateway Claude Code calls in place of Anthropic's API, in every
        # phase, a seat's executor run included.
        - name: ANTHROPIC_BASE_URL
          valueFrom:
            secretKeyRef: {namespace: platform, name: llm-gateway-team, key: baseURL}
```

A Company opts in to the class's model providers with
`spec.llm.usePlatformProviders: true`; its seats and its model order then
name them with kind `PlatformLLMProvider`. A platform provider is a coding
harness, as a tenant's own `LLMProvider` is, so the class's engine image carries
it ([The image needs the harness](harnesses.md#the-image-needs-the-harness)). It
signs in with a key alone: `auth.mode: APIKey` with `auth.apiKeySecretRef`;
`auth.mode: Env`, whose `env` alone signs the harness in, such as Claude Code on
the gateway's `ANTHROPIC_BASE_URL` with the per-tenant token it issued in
`ANTHROPIC_AUTH_TOKEN`
([A cloud provider or a gateway](harnesses.md#a-cloud-provider-or-a-gateway));
or, for Hermes, Pi and OpenCode, their model provider's key in `env`. A
subscription's headless token or login is one account's, which every tenant
of the class would share, so the API refuses one there: it belongs on a
tenant's own `LLMProvider`. A seat's executor run launched on a platform
provider runs on the tenant's engine pod that holds the seat, and the
provider's key and the rest of its `env`, the gateway's `ANTHROPIC_BASE_URL`
above included, follow the run into its box ([What a coding box
carries](credentials.md#what-a-coding-box-carries)), so a seat's executor
reaches its model through the gateway as the provider's other phases do. It
keeps its seats' homes on each company's data volume under
`/var/lib/crewlet/llm-harness-platform/<name>`.

The control plane runs with the chart's tenant provisioner role
(`tenantProvisioner` in the chart's values). It creates each tenant's
namespace, with the tenant label (`crewlet.ai/tenant` unless
`tenantProvisioner.namespaceLabels.tenant` names another) and exactly the
labels the chart requires under its protected prefixes (the Pod Security
level, by default), and binds the chart's tenant-access role in it, which is
how it writes that tenant's Secrets and crewlet.ai objects. An admission
policy the chart installs with the role keeps those writes to tenants'
namespaces: the control plane cannot write a Secret, bind a role, or relabel
or delete a namespace anywhere else, may not set, change or remove a label
under a protected prefix, and holds no access to the operator's namespace,
to the engines' pods, or to write EngineClasses
([A tenant provisioner](installing.md#a-tenant-provisioner)). A label that
grants something the control plane is not the one to decide, such as a
Gateway's `allowedRoutes` selector, belongs under a protected prefix; the
tier label above is the control plane's to set, so it does not.

## One namespace per tenant

Give every tenant a namespace of its own, and create it before anything in
it: the operator creates no namespace unless the tenant's class asks
([Namespaces the operator creates](#namespaces-the-operator-creates)). A namespace is what keeps tenants
apart:

- Every reference in a tenant's objects stays in its namespace, so one
  tenant's objects cannot name another's Secrets.
- The engine's NetworkPolicy refuses traffic from other tenants' namespaces,
  and, given the cluster's networks in the class's
  `networkPolicy.egress.exceptCIDRs`, keeps the engine, which runs code the
  tenant supplies, from reaching other tenants, the API server, the nodes and
  the cloud metadata endpoint ([Network policy](exposure.md#network-policy)).
- ResourceQuotas and LimitRanges bound what a tenant's engine may use, as
  they do any workload.
- Deleting the namespace deletes the tenant, after each Company's finalizer
  has stopped its engine.

Within a namespace nothing keeps two Companies apart: whoever can create a
pod there can mount either's keyring, which opens its secret store and is
the key its event stream admits (`<company>-keyring` holds it, and so does
each of the Company's bootstrap Secrets), and label the pod as either's seat
pod to reach that stream, which no NetworkPolicy prevents. Run one
Company per tenant namespace, and let nobody but the operator create pods
in it ([Network policy](../concepts/runtime.md#network-policy)).

Label tenant namespaces so a Gateway admits their routes, a class admits
their Companies and your policies can select them. Namespaces are
cluster-scoped, so a tenant's own editors cannot change these labels:

```yaml
apiVersion: v1
kind: Namespace
metadata:
  name: tenant-7f3a9c
  labels:
    crewlet.ai/tenant: "true"
    example.com/tier: team
    pod-security.kubernetes.io/enforce: restricted
```

Use an opaque id for the namespace, not the tenant's name: namespace names
appear in DNS names, logs and metrics. The Company's `metadata.name` becomes
part of the engine's object names; `spec.companyName` is the name people see,
and it cannot change, because Crewlet derives every seat's identity from it.

## Namespaces the operator creates

A class can have the operator create and guard two namespaces for each of
its companies
([ADR-0009](../../adr/0009-create-and-guard-each-companys-namespaces-when-its-class-asks.md)):
a workload namespace, meant for the engine, its Secrets, volumes, routes and
policies, and a boxes namespace, meant for its boxes alone. Whoever writes
the Company records then needs no right to create namespaces, bind roles or
write quotas and policies.

The operator runs the engine in the workload namespace, with everything it
makes for it: the keyring and token Secrets, the bootstrap Secrets, the
ServiceAccount, the Services, the StatefulSets and their volumes, the
preflight Jobs, the disruption budgets, the routes and the network policies.
`status.endpoints.api` is the engine's address there. The Company, its Seats,
Units, LLMProviders, MCPServers and the Secrets they reference stay in the
Company's namespace, and so does the API access Secret
(`status.apiAccessSecretRef`). A value `spec.runtime.env` takes from a Secret
is copied into the engine's bootstrap Secret, since a pod reads Secrets of
its own namespace only. Boxes run in the boxes namespace, as pods the engine
starts, where the class sets `spec.boxPods`
([Box pods](../concepts/runtime.md#box-pods)), and in the engine pod
otherwise.

Two things a class with this mode does differently:

- a Gateway its routes attach to must admit the workload namespaces, for
  example by the class's `labels` in its `allowedRoutes`;
- `engine.imagePullSecrets` is refused, since nobody can put a pull Secret
  into a namespace the operator creates: pull through a registry the nodes
  are credentialed for.

A Company may change to another class with this mode, whether it names
another class or the default annotation moves: it keeps the namespaces it
has, named with the prefix of the class that created them, and its engine
keeps running there on its volumes and keyring. Everything else follows the
new class: the namespaces' labels (the old class's are removed), the quota,
the limits and the boxes' network rules, and the engine pods, which roll
with the new class's image, resources and scheduling. A Company cannot
change to a class of the other mode, which would run its engine elsewhere:
its engine and data stay where they ran, and it reports `Accepted=False`
with `NamespacesModeChanged` until it runs with a class of its old mode
again, or is deleted and created again.

The namespaces a Company owns are the ones that carry its UID, and they must
name one place: one workload namespace and one boxes namespace named after
it with `-box`. Only an administrator's relabelling can make more, and then
the Company reports `Accepted=False` with `NamespacesAmbiguous`, naming
them, and its engine is left as it is until the `crewlet.ai/company-uid`
label is taken off the namespaces that are not the Company's.

The manager needs the rights to create namespaces and write quotas and
limit ranges, which are off by default
([Namespaces for each company](installing.md#namespaces-for-each-company)).

```yaml
apiVersion: crewlet.ai/v1alpha1
kind: EngineClass
metadata:
  name: isolated
spec:
  # ... engine, data, exposure as above
  networkPolicy:
    mode: Isolated
    egress:
      # The cluster's pod, Service and node networks: required, since a box
      # may never reach them.
      exceptCIDRs: [10.0.0.0/8]
  namespaces:
    mode: PerCompany
    perCompany:
      namePrefix: co-
      labels: {example.com/group: blue}
      workload:
        quota: {requests.cpu: "4", requests.memory: 8Gi, limits.memory: 16Gi}
        containers:
          defaultRequest: {cpu: 100m, memory: 256Mi}
          default: {memory: 1Gi}
      boxes:
        quota: {pods: "8", requests.cpu: "4", limits.memory: 16Gi}
        containers:
          defaultRequest: {cpu: 250m, memory: 512Mi}
          default: {memory: 2Gi}
          max: {memory: 4Gi}
```

`namespaces.mode` and `namePrefix` cannot change once the class exists. The
workload namespace is `<namePrefix><company>` and the boxes namespace
`<namePrefix><company>-box`, the Company's `metadata.name` in both, with the
prefix of the class the Company ran with when they were created: a Company
that changes class keeps them; `status.namespaces` names them. So that no two Companies ever share a
namespace, the operator refuses what would make them:

- a Company of the class whose name ends in `-box` (`NameReserved`), which
  every boxes namespace's does;
- a second Company of the same name in another namespace of the class: the
  Company whose namespaces exist keeps them, whichever Company of the name
  appears or switches to the class later; while none exist, the oldest
  Company the class admits (`spec.allowedNamespaces`) that has none of its
  own gets them (one that moved from another class keeps its own). The
  others report `NamespaceTaken`. Keep a
  PerCompany class to one namespace of Company records with
  `spec.allowedNamespaces`;
- a PerCompany class whose `namePrefix` starts, or is started by, an older
  PerCompany class's (`co-` and `co-x-` would both name `co-x-y`): the newer
  class reports `Accepted=False` with `PrefixConflict`, and its Companies
  get no namespaces until one of the two classes is deleted.

The operator keeps these guards on both, applies them again on every
reconcile, and so takes back a change to any of them:

- the restricted Pod Security level, enforced, audited and warned at
  `latest`;
- a ResourceQuota (`quota`) and a LimitRange for each container
  (`containers`), both named `crewlet-company`. A quota on CPU or memory
  refuses a pod that does not state them, so give the containers defaults;
- a `default` ServiceAccount that mounts no token;
- `crewlet-default-deny`, which admits no connection the namespace's other
  policies do not;
- in the workload namespace, `crewlet-boxes-to-engine`, which admits the
  boxes namespace to the data pods' public port, for when boxes run there;
- in the boxes namespace, `crewlet-boxes`, which lets a box reach the
  cluster's DNS pods on port 53 (`boxes.dns`, by default the pods labelled
  `k8s-app=kube-dns` in `kube-system`), its engine's public port, and
  addresses outside the cluster, and nothing else: no other box and nothing
  else in the cluster. Outside the cluster means every address of a family
  that `networkPolicy.egress.exceptCIDRs` or `boxes.egress.exceptCIDRs`
  names a block of, except those blocks and the cloud metadata endpoint; a
  family neither names stays closed, since its whole range would include the
  cluster's own networks of that family. `boxes.egress.to` adds in-cluster
  peers a box may reach; the engine's `networkPolicy.egress.to` is not the
  boxes'.

### Objects of the platform's own

A cluster may need an object in every tenant namespace that the operator
does not know about: a network policy of its network plugin's own kind, say,
or one that gives a namespace's pods their security groups. List them on the
class under `workload.objects` and `boxes.objects`, each whole in an entry's
`manifest`:

```yaml
  namespaces:
    mode: PerCompany
    perCompany:
      namePrefix: co-
      workload:
        quota: {requests.cpu: "4", requests.memory: 8Gi, limits.memory: 16Gi}
        containers:
          defaultRequest: {cpu: 100m, memory: 256Mi}
          default: {memory: 1Gi}
        objects:
          - manifest:
              apiVersion: example.com/v1
              kind: PodPolicy
              metadata:
                name: tenant-egress
              spec:
                securityGroups: [sg-tenant]
      boxes:
        # ... quota and containers as above
        objects:
          - manifest:
              apiVersion: example.com/v1
              kind: PodPolicy
              metadata:
                name: boxes-egress
              spec:
                securityGroups: [sg-boxes]
```

The operator applies each into its namespace with server-side apply, after
the namespace's own guards, sets `metadata.namespace`, and puts its labels
over the object's: `app.kubernetes.io/managed-by: crewlet-operator`,
`app.kubernetes.io/component` (`workload` or `boxes`), `crewlet.ai/role:
object`, and `crewlet.ai/company` and `crewlet.ai/company-namespace`, the
Company's name and namespace. Nothing else in the object is filled in. It
applies them again whenever it reconciles the Company: on a change of the
Company, its class or its namespaces, and every five minutes while the class
lists objects. It does not watch kinds only a class names, so a change
somebody makes to one, or its deletion, stands until then. An object of the
name that it did not apply is never adopted: the Company reports
`NamespacesReady=False` with `ObjectNameTaken`, naming it, until it is
deleted. Every other object of the class is still applied in both
namespaces, and the namespaces stay guarded; an engine that already runs
runs on, and none is started for a Company that has none yet.

It records the kinds it applied in the namespace's `crewlet.ai/applied-kinds`
annotation, which only the operator may write (the labels policy below), and
deletes each object of those kinds that carries the `crewlet.ai/role:
object` label with the Company's and that the class no longer lists, whether
the class drops the object or its whole kind; an object it did not label, a
guard among them, is left alone, and the record never names a kind the
schema refuses. A recorded kind the class no longer lists and the manager may
no longer list holds nothing up: the Company gets a Warning event,
`ObjectsNotPruned`, and the kind stays recorded until it can be pruned. The
objects go with their namespace: the boxes namespace's when the Company is
deleted, the workload namespace's under `deletionPolicy: Delete`. Under
`Retain` they stay in the kept workload namespace with its other guards.

The schema refuses an object without `metadata.name`, one with
`metadata.generateName`, and one of a kind that runs, scales or reroutes
pods or grants rights (`Pod`, `ReplicationController`, `Endpoints`,
`EndpointSlice`, the `apps`, `batch`, `autoscaling` and
`rbac.authorization.k8s.io` groups) or that the operator keeps in the
namespaces itself (`Secret`, `ServiceAccount`, `Service`,
`PersistentVolumeClaim`, `ResourceQuota`, `LimitRange`,
`PodDisruptionBudget`, `Ingress`, `NetworkPolicy`, `HTTPRoute`): the class's
own fields set those. What the schema cannot see, the operator refuses: an
object that names a namespace, since the operator puts it in each company's,
one that sets `metadata.ownerReferences`, `metadata.finalizers` or a
`status`, one larger than 16 KiB as JSON, two objects of one list with the
same kind and name, and an object of a cluster-scoped kind or of one the
cluster does not serve. The class then reports `Accepted=False` with
`ObjectRefused`, naming each object, and each of its Companies
`NamespacesReady=False` with `ObjectRefused`, naming the class: a tenant who
reads its Company is told where to look, not the class's objects. A Company
whose namespaces do not exist yet gets none, and no engine, until the class
is corrected. One whose namespaces exist keeps them guarded: the operator
applies their guards and the class's other objects, prunes nothing while the
class is refused (an object it dropped may only be one it refuses), and runs
the engine on, so a suspension or a change of the class still reaches it.
While a kind is not served the class is checked again every minute, and its
Companies every five minutes, so installing the kind's definition is enough.

The schema's list of kinds is a guard against mistakes, not the boundary:
the manager may write only kinds it is given the rights to, in the chart's
`companyNamespaces.objectRules`
([Namespaces for each company](installing.md#namespaces-for-each-company)),
and those rules are what bound it. Grant only kinds whose objects sit
inertly in a namespace. Some kinds the schema admits are hazards in a
company's namespace:

- custom resources that run workloads through a controller of their own (a
  serverless platform's services, a pipeline tool's runs, a delivery tool's
  syncs), which would start pods the class never sees;
- a network plugin's own policy kinds, whose rules can admit what
  `crewlet-default-deny` refuses;
- a ConfigMap named `kube-root-ca.crt`, which Kubernetes keeps in every
  namespace;
- route kinds other than `HTTPRoute`, which can expose the engine on hosts
  the class does not route;
- kinds that copy Secrets in from elsewhere, which would put credentials
  where the engine runs;
- `crewlet.ai` kinds, which are the tenant's and the operator's to write.

The chart refuses `objectRules` that name the groups and resources the
schema refuses, `crewlet.ai`, or `admissionregistration.k8s.io`, and renders
a ValidatingAdmissionPolicy over the kinds they name,
`<release>-company-namespace-objects`: the manager writes an object of those
kinds only in a namespace it created for a company and only labelled
`app.kubernetes.io/managed-by: crewlet-operator` and `crewlet.ai/role:
object`, and changes or deletes only such an object. Beside
`config/company-namespaces`, write the same policy for your kinds
([Namespaces for each company](installing.md#namespaces-for-each-company)).
An object of a kind the manager may not write is refused by the API server,
and the Companies report `GuardsNotApplied` with the API server's message.
Like any guard the API server refuses, it holds back every change to a
running engine (a new image, resources, a class's change) until the rights
are granted; a suspension still goes through.

Each namespace carries the class's `labels`, and the operator's own:
`app.kubernetes.io/managed-by: crewlet-operator`,
`app.kubernetes.io/component` (`workload` or `boxes`), `crewlet.ai/company`
and `crewlet.ai/company-namespace` (the Company's name and namespace), and
`crewlet.ai/company-uid`, the Company's UID. A namespace is the Company's
only when it carries all of them with the Company's UID; the operator reads
them from the API server, and two admission policies keep anyone else from
writing them ([What the operator may do](installing.md#namespaces-for-each-company)).
It never adopts any other namespace of the name.

A Company cannot ask for any of this: its namespaces' names, labels, quota,
limits and network rules are the class's, which only the cluster's
administrators write. The Company names its class, and its
`spec.deletionPolicy` decides what its deletion keeps.

`NamespacesReady` reports the namespaces, and `Ready` waits on it; the
operator starts no engine for the Company until it is `True`, and changes a
running one only while it is, or while only a class's object is held back
(`ObjectRefused`, `ObjectNameTaken`): an engine whose data StatefulSet
exists runs on, and none is started. A suspended Company keeps its data
StatefulSet, so resuming it while an object is held back starts its engine
again. A suspension reaches the engine whatever it says:

| Status | Reason | When |
|---|---|---|
| True | `Guarded` | Both namespaces exist with every guard. |
| False | `NamespaceTaken` | A namespace of one of the names exists that the operator did not create for this Company, or an older Company of the class with the same name and no namespaces of its own is to have them. Neither is named. A namespace is never adopted; delete it for the operator to create the Company's. |
| False | `NamespaceRetained` | The workload namespace a deleted Company of the same name and namespace kept under `Retain` exists; see below. |
| False | `NamespaceTerminating` | A namespace of one of the names is still being deleted; the message says since when and what holds it. |
| False | `NameReserved` | The Company's name ends in `-box`, or would give one of its engine's objects the name of a guard (`crewlet-boxes-to` would name its policy `crewlet-boxes-to-engine`). |
| False | `PrefixConflict` | The class's prefix conflicts with an older class's. |
| False | `NamespacesNotDeleted` | The Company was deleted and the operator may not delete its namespaces, or the box pods in its boxes namespace: the company namespace rights were taken away. The Company is kept until they are back. |
| False | `ObjectRefused` | An object the class lists for each company's namespaces is refused ([Objects of the platform's own](#objects-of-the-platforms-own)); the message names the class, whose `Accepted` condition names the object. Namespaces that exist stay guarded and an engine that already runs runs on; no namespace is created and no engine started. |
| False | `ObjectNameTaken` | An object of a name the class's objects give exists in one of the namespaces and is not one the operator applied; the message names it. It is never adopted; every other object is applied, the namespaces stay guarded, an engine that already runs runs on, and none is started. |
| False | `GuardsNotApplied` | The API server refused a namespace, a guard or a class's object, for example because the manager lacks the rights; the message says why, and the operator retries. Changes to a running engine wait; a suspension goes through. |

Neither namespace is created until both names are free or the Company's.

When the Company is deleted, its finalizer deletes the boxes namespace once
the engine has stopped and, under `spec.boxPods`, every box pod there is
gone, a finalizer's hold included
([Box pods](../reference/box-pods.md#withdrawal-and-deletion)), and the
workload namespace under `deletionPolicy: Delete`. Under `Retain` the workload namespace stays, with
the Company's UID on it, its guards, and exactly the data volumes and the
keyring that opens them: the operator deletes the engine's routes (freeing
its hostnames), Services, network policies, disruption budgets, preflight
Jobs, ServiceAccount and every other Secret, the bootstrap Secrets with the
class's and the Company's values among them. The finalizer finds the
workload namespace by the Company's UID, and keeps the Company until it
knows the engine there has stopped. A Company created again with the same name in the
same namespace finds it and reports `NamespaceRetained`, naming it, under
any class with this mode: it is found by its labels, not its name, so a kept
namespace named with the prefix of a class the deleted Company moved from is
found too. It is never adopted on its own. To let the new Company go on, an administrator either deletes
the kept namespace:

```sh
kubectl delete namespace <namespace from the condition's message>
```

or gives it to the new Company. The label policy lets only the manager and
the `system:masters` group write that label; the administrators of a managed
cluster are usually not in that group, so there deleting the namespace is
the step. With `<kept-namespace>` the namespace from the condition's message,
`<company>` the Company's name and `<records-namespace>` the namespace the
Company is in:

```sh
kubectl label namespace <kept-namespace> --overwrite \
  crewlet.ai/company-uid=$(kubectl get company <company> -n <records-namespace> -o jsonpath='{.metadata.uid}')
```

Keep the manager's company namespace rights while any Company of such a
class exists: a deleted Company whose namespaces the operator may not delete
is kept, with `NamespacesReady=False` (`NamespacesNotDeleted`) and a Warning
event, until the rights are back.

## Writing the objects: server-side apply

Write every object with server-side apply under a field manager of your own,
and resend the whole desired object on every change. The API server then
owns the merge: fields you stop sending are removed, fields another manager
set (one of the platform's administrators running `kubectl`, a policy
engine) are left alone, and two writers that disagree get a conflict instead
of overwriting each other.

The types are the Go module `github.com/crewlet/crewlet-operator/api`, which
depends on `k8s.io/api` and `k8s.io/apimachinery` only. It has no generated
apply configurations, because they would bring in `k8s.io/client-go`; apply
the typed objects themselves. Encode them with `encoding/json`, which drops
every optional field that is unset, so the request carries exactly the fields
you mean to own. With controller-runtime's client:

```go
import (
	"context"
	"encoding/json"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const fieldManager = "platform-control-plane"

// apply server-side applies a typed object under the control plane's field
// manager.
func apply(ctx context.Context, c client.Client, obj client.Object) error {
	gvk, err := c.GroupVersionKindFor(obj)
	if err != nil {
		return err
	}
	obj.GetObjectKind().SetGroupVersionKind(gvk)
	data, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	u := &unstructured.Unstructured{}
	if err := u.UnmarshalJSON(data); err != nil {
		return err
	}
	return c.Apply(ctx, client.ApplyConfigurationFromUnstructured(u),
		client.FieldOwner(fieldManager), client.ForceOwnership)
}
```

```go
err := apply(ctx, c, &crewletv1.Seat{
	ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "lead"},
	Spec: crewletv1.SeatSpec{
		CompanyRef:  crewletv1.CompanyReference{Name: "acme"},
		DisplayName: "Engineering Lead",
		UnitRef:     crewletv1.LocalObjectReference{Name: "engineering"},
		Goal:        "Decide what Acme builds next.",
	},
})
```

The client's scheme needs the API's types (`crewletv1.AddToScheme`).

`ForceOwnership` makes the control plane win a conflict over the fields it
sends, which is right when it is the source of truth for them; leave it out
to be told about the conflict instead. The operator's end-to-end suite writes
its objects exactly this way.

Lists that more than one writer may share are keyed, so each entry has its
own owner: a Seat's or a Unit's `spec.mcp` by server name, a Company's
`spec.engineConfig` by name, and `env` and `headers` by name. A control plane
can own the GitHub server's entry in `spec.mcp` while a person adds another.

The operator coalesces writes: after a change it waits for two quiet seconds
and then applies everything as one revision, so a tenant provisioned with
twenty Seats becomes one revision, not twenty
([How the document is applied](../concepts/applying.md)). There is no need
to batch on your side.

## Reading what the operator reports

Wait for the Company's `Ready` condition, for the generation your last
write produced, before telling the company's people that it runs. `kubectl
wait --for=condition=Ready` alone may answer from the status of an earlier
generation, so wait for `status.observedGeneration` to reach it first:

```bash
gen=$(kubectl get company/acme -n tenant-7f3a9c -o jsonpath='{.metadata.generation}')
kubectl wait company/acme -n tenant-7f3a9c --timeout=10m \
  --for=jsonpath='{.status.observedGeneration}'="$gen"
kubectl wait company/acme -n tenant-7f3a9c --for=condition=Ready --timeout=10m
```

| Field | What the control plane does with it |
|---|---|
| `Company.status.conditions` | `Ready` is the summary; when it is `False`, its reason is that of the first condition that is not `True`. Show the company's people the message of the one at fault ([Troubleshooting](troubleshooting.md)). |
| `Company.status.endpoints.api` | The engine's API inside the cluster, `http://<company>-engine.<namespace>.svc:8080`. |
| `Company.status.endpoints.publicBaseURL` | Where vendors deliver webhooks: the engine's public listener, which serves nothing else a vendor or a sandbox does not call. |
| `Company.status.endpoints.dashboardBaseURL` | Where a browser reaches the engine, its dashboard and its people's sign-in: `spec.exposure.dashboardBaseURL`, else the API's route, else `http://localhost:8080` through a port-forward. The engine accepts a person's write only from its origin and the route's, makes the session cookie `Secure` on `https`, and builds every link a person follows on it, an invitation's included. A control plane that fronts its tenants' engines sets `spec.exposure.dashboardBaseURL` to the address it serves each one's at, which must serve the engine there, its `/dashboard` and `/auth` routes included ([Where people reach the dashboard](exposure.md#where-people-reach-the-dashboard)). |
| `Company.status.apiAccessSecretRef` | A Secret with the engine's API token under `token` and the API's address under `url`, for the control plane's own calls to the engine: its dashboard data, its seats' activity, and the tenant's first person (`POST /iam/invitations`, naming a Human seat). Unset where the class's `accessToken` is `None`. |
| `Company` condition `IdentityClaimed` | Whether anybody has joined the tenant's company: `False`, `Unclaimed`, until its first person is invited or added onto a Human seat ([Bringing people in](people.md)). |
| `Company.status.config.revisionID` | The revision the engine runs. Every part reports the revision it is in. |
| `Company.status.topology` | The pods that run the company: the data pod's, and each seat pool's. `SeatsPlaced` says whether every pool with a seat has a ready pod. |
| `Seat.status.seatID` | The seat's identity in the engine, derived from the company's name and the seat's handle: stable for the seat's life, and the same if a deleted Seat is created again with the handle. Key your own records about a seat by it. |
| `Seat.status.placement`, a Seat's `Ready` | The pool and StatefulSet that run the seat, and the pod whose engine holds it as the engine reports it: `Ready=False Unplaced` while none does and the seat's messages wait; `Ready=False PoolNotFound` while its pool is not one the Company declares, which no wait fixes. `Ready=True LeaseHeld` names the provider and the harness its executor runs on, and the pod its box is on. Show the message, which names the field to change. |
| `Seat.status.integrations.slack.requestURL` | The request URL of the seat's own Slack app, for the app's manifest. |
| `Seat.status.integrations.github.webhookURL` | The webhook URL of the seat's own GitHub App. |
| `Integration.status.webhookURL` | The company-wide address a vendor delivers to (GitHub's organization webhook). |
| each object's `Accepted`, `ResolvedRefs`, `Applied` | `Applied` says whether that object is in the running revision, and if not, why. `ResolvedRefs=False` while `Applied` is `True` holds nothing: the object is applied, and the reason (`PoolNotFound`, `NoProvisioner`, `SecretValueEmpty`, `NotAnAccountID`, `HumanSeat` on a GitLab access level) is what it cannot do until it is fixed ([What blocks a document](../concepts/company-document.md#what-blocks-a-document)). |

The Seat's URLs are set as soon as the Company has the vendor's `Integration`
and a public address, before the seat has any credentials, so the control
plane can create the vendor app with the right URL first and supply its
credentials after.

To call the engine's API, admit the control plane's pods in each class's
`networkPolicy.apiConsumers`, which the engines' NetworkPolicy admits, and
read the token from the Secret `apiAccessSecretRef` names in the tenant's
namespace. The operator uses a token of its own, so rotating the consumers'
token never locks the operator out. Hand that token to no one the platform
would not let administer the engine (see
[What a tenant can read](#what-a-tenant-can-read)): a tenant's own dashboard
should call the engine through the control plane, not with the token.

A tenant's company starts with nobody in it, and the token is what brings
its first person in ([Bringing people in](people.md)). From a pod the class
admits as an API consumer, the control plane posts an invitation to
`/iam/invitations` with the token, naming the person's address, a vacant
Human seat by its handle and their grants (`admin` for a tenant's first
person, who invites the rest), under an `Idempotency-Key` that is a UUIDv7
the control plane keeps until it has the answer, so that a retry is the same
invitation rather than a second one. The answer carries the invitation's
link, built on `status.endpoints.dashboardBaseURL` and good for a week, while
the invitation holds the seat; no read returns it, and only a retry under the
same key answers it again. Hand it to the person through the control plane's
own channel, and keep it nowhere else: it is a credential to their account.
The Company turns `IdentityClaimed=True` once they have joined.

A class can publish no token at all (`spec.accessToken: None`): the engine
then knows the operator's own token alone, and only as its SHA-256; the
operator keeps that token and the operate credential in its own namespace,
which the tenant-access role reads no Secret in, so nothing a tenant can read
opens the engine's API (what a tenant who can write the engine's Secrets can
still do is under [What a tenant can read](#what-a-tenant-can-read)). The
operator reads each engine's status through the
operate routes the class must grant beside it, whatever provisions the
tenants reads each company from its status, and the first person comes from
a founder seed
([A class that publishes no access
token](../concepts/runtime.md#a-class-that-publishes-no-access-token)).

Or seed the first person with the Company, so that bringing them in uses no
token at all: mint the invitation link's id and secret, write them and the
person's address into a Secret in the tenant's namespace, and name it in the
Company's `spec.founder` with the Human seat they hold
([Or seeded with the Company](people.md#or-seeded-with-the-company)). The
engine issues the invitation itself while nobody has joined, and
`IdentityClaimed` says whether it has; whatever provisions the tenant delivers
the link it minted.

## Handing credentials to the operator

Each agent seat is its own Slack app and its own GitHub App, so it posts,
reviews and is mentioned as itself. The control plane typically creates the
app from a manifest (with the request URL from the Seat's status), has the
company's people install it through the vendor's own flow, and receives the
credentials. It writes them into a Secret in the tenant's namespace and
references it from the Seat:

```go
secret := &corev1.Secret{
	ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "lead-slack"},
	Type:       corev1.SecretTypeOpaque,
	Data: map[string][]byte{
		crewletv1.SlackBotTokenKey:      botToken,
		crewletv1.SlackSigningSecretKey: signingSecret,
	},
}
// apply(ctx, c, secret), then the Seat with
// Spec.Integrations.Slack.CredentialsSecretRef = crewletv1.SecretReference{Name: "lead-slack"}
```

Write the Secret first, or in the same burst: until it exists, the Seat
reports `ResolvedRefs=False SecretNotFound` and the next revision waits. A
refreshed token is a rewrite of the same Secret; the operator applies it
without restarting anything ([Supplying credentials](credentials.md#rotating-a-credential)).
The Secret keys are constants in the API module (`SlackBotTokenKey`,
`GitHubAppPrivateKeyKey`, ...), so the control plane never repeats the
strings.

Keep credentials out of everything else: the control plane's own database
needs the Secret's name, not its value. The operator pushes a referenced
value into the engine's encrypted store and nowhere else; the values the
engine's pod itself needs (its keyring, its API tokens, its object-store
keys, the class's telemetry headers and env) go into the Secret
`<company>-bootstrap` in the tenant's namespace.

## Who owns the company's document

A control plane that writes its tenants' objects is the source of truth for
them, which is what `Company.spec.config.managementPolicy: Enforce`, the
default, is for: the engine refuses every credential but the operator's own
token a change to the company document (`403 config_managed`), the access
token in `apiAccessSecretRef` and the company's people signed in at its
dashboard included, and the dashboard shows the document read-only. The
company's people change their company through the control plane, which
writes the objects. A revision the operator did not write is
applied over, recorded as a `Drifted` event, and reported as
`ConfigApplied=True DriftCorrected`.

Two other policies hand the document to the engine's own dashboard instead.
`Seed` writes it once, into an engine that has none, and then leaves it to
the company's people: every object reports `Applied=False NotManaged`, and a
rotated Secret is no longer applied. `Observe` writes nothing and reports how
the engine's document differs from the objects, which is how a company run
from its dashboard, or created again over the volumes a `Retain` deletion
kept, is taken back under `Enforce`. A switch to or from `Enforce` restarts
the data pod. A seat's pause follows `Seat.spec.paused` under `Enforce` when
the Seat sets it, and is left to the dashboard when it does not
([Choosing a management policy](management-policies.md)).

## What a tenant can read

Treat a tenant's namespace and its engine's pod as readable by the tenant.
The engine runs the tenant's code in its own pod: a `Stdio` MCP server's
command, a harness, and whatever an agent's tool calls have them do. That
code runs as the engine's user. The engine hands it only an allowlist of its
environment, but it can read the rest of it, and the engine's
`crewlet.yaml`, and open the secret store on the data volume with the
keyring the pod holds.
Under a class whose `accessToken` is `None` none of that holds a credential
to the engine's API; it is still the keyring and the secret store. Where the
engine runs in the tenant's namespace (the class's `namespaces.mode` is
`Shared`), a tenant who can write Secrets there, as the tenant-access role
can, can also rewrite the engine's `crewlet.yaml` (`<company>-bootstrap`) and
have it admit a token of its own the next time the data pods start: it
administers its engine. Only under `PerCompany`, whose workload namespace a
tenant neither reads nor writes, does nobody but the company's own people
reach the API ([A class that publishes no access
token](../concepts/runtime.md#a-class-that-publishes-no-access-token)).
And the access token in `status.apiAccessSecretRef` holds Crewlet's `admin`
grant, which takes in every app, so whoever holds it can reveal every value
in the secret store, write new ones, and invite or create the company's
people. Under `Enforce` the
engine refuses it a change to the company document (the operator's own token
is the document's only writer), but that keeps the document from drifting
rather than the token from the company: a value the document references can
still be rewritten in the secret store and picked up with a reload.

Under a class that sets `spec.boxPods`, the engine pod also holds an API
server token, scoped to the company's boxes namespace, that the tenant's
code can read as well. It may create, read, exec into and delete pods there,
create the Secrets they mount, and read the company's ceilings, and nothing
else: no node, no binding, no ephemeral container, no other namespace. The
operator's `crewlet-operator-box-pods` policy holds every pod created there
to the shape the class gives a box pod, whoever creates it: the class's
image, RuntimeClass, node selector, tolerations, finalizers and run time,
the namespace's `default` ServiceAccount with no token mounted, `emptyDir`
and Secret volumes only, and none of the node's namespaces. A tenant holding
the token can still start boxes of that shape, up to the boxes namespace's
quota, run commands in the boxes there, reading each run's environment and
credentials, and delete the boxes, its other agents' included. The policy refuses the two system priority classes
and holds no other: a box naming a high one could preempt other workloads,
so pin priority in the platform's own admission ([The box pods
policy](../reference/box-pods.md#the-box-pods-policy)).

So whatever a class gives its companies' engines reaches every tenant of the
class:

- **Platform model providers** (`platformLLMProviders`): their keys are in
  each opted-in engine's secret store, and a platform provider a seat's
  executor launches on puts its key into every run of that seat, in the
  tenant's engine pod, where the tenant's harness, with every permission,
  reads it
  ([What a coding box
  carries](credentials.md#what-a-coding-box-carries)). Give the class keys
  you would hand each tenant: one per tenant, or the per-tenant virtual
  keys of an LLM gateway with a spend limit, never the platform's own. A
  gateway's address in the provider's `env` reaches no executor run, so
  a gateway's key fails every agent seat's executor unless the runs are
  given the address another way
  ([The platform's side](#the-platforms-side)).
- **Object storage**: give each Company keys of its own
  (`spec.objects.credentialsSecretRef`), with a policy that admits its
  prefix of the bucket only. A workload identity set through the class's
  `serviceAccount.annotations` is every company's: scope it per tenant (a
  role per company, or a session policy on the company's prefix).
- **Telemetry headers and class env from Secrets**: in every engine's
  environment, the seat pods' included, copied into the bootstrap Secret of
  each pod they are given to. Use credentials that may only write telemetry.

Within a tenant's namespace, grant the people and services that call the
engine `get` on `<company>-api-access` by `resourceNames`: read on every
Secret of the namespace also exposes `<company>-api-tokens` (the operator's
own token), `<company>-operate` (its operate credential, where the class
grants one), `<company>-keyring`, `<company>-bootstrap` and each seat pool's
`<company>-bootstrap-<pool>-<hash>`, which hold the keyring, the object-store
keys and the class's env values too. Write on them is more: the operator
rolls the engine onto whatever a Secret it generated or adopted holds, so
write on `<company>-operate` chooses who may call the operate routes, and
write on `<company>-api-tokens` who holds `admin`.

## Tiers, limits and offboarding

- **Moving a tenant to another tier** is changing
  `Company.spec.engineClassName`. The new class's pod settings roll the data
  pod; its volume keeps the size it was created with. Any Company may name
  any class, so give each class `spec.allowedNamespaces`, selecting the
  tenant namespaces on that tier by a label the control plane sets
  (`example.com/tier: team` above), and relabel the namespace in the same
  move; a Company in a namespace the class does not select reports
  `Accepted=False ClassNotAllowed`.
- **Limits** are the class's: a Company over `maxSeats` or `maxMCPServers`
  reports `Accepted=False LimitExceeded` and its next revision waits. They
  are the cluster's defence in depth; the control plane stays the place the
  company's people are told what their tier admits.
- **Seat pools** are a tier's too:
  - A class with `seatPools.policy: Allowed` lets its Companies declare
    `spec.topology.seatPools`, stateless pods that run seats beside the data
    pod (more concurrent turns, a pod that can fail without stopping the
    company).
  - `maxPods`, which a class that allows pools must set, caps a company's seat
    pods; `defaults.resources` sizes every one of them (a Company chooses how
    many its pools run, never how large); and `allowPerSeat` admits a pod for
    one seat alone.
  - A move to a class that allows pools restarts the data pod once, to open
    the listener seat pods join; adding a pool afterwards restarts nothing.
  - A move to a class that forbids them stops nothing at once: the company's
    next revision is refused while it declares pools, and the seat pods its
    running revision pins seats to keep running, listener and all, until the
    tenant's Seats are moved to `data` and that revision runs.
  - Scale a Shared pool by writing `spec.topology.seatPools[name=P].replicas`
    with server-side apply: the operator never scales one itself, and moving
    seats between pods interrupts them
    ([Seat pools](../concepts/runtime.md#seat-pools)). Own `replicas` from the
    control plane's field manager, and only that field of the pool if a person
    may change the rest.
  - Tiers map onto a class's `seatPools`: the smallest forbids pools and runs
    every seat on the data pod; a larger one allows Shared pools up to a
    `maxPods`; the largest adds `allowPerSeat` for chosen agents.
    [Choosing where seats run](topology.md) says what each shape buys, and
    what a pod of its own does not isolate: every pod of a company can read
    all of its credentials.
- **Disk for the executor runs** is a tier's too. The executor runs Crewlet
  places on an engine pod itself (`Direct`) keep a box each (the run's checkout, its
  harness's home, what it installs and builds) in an `emptyDir` of the pod,
  capped by the class's `data.sandboxSizeLimit` on the data pod and
  `seatPools.defaults.sandboxSizeLimit` on every seat pod, 20Gi each unless
  set. A pod whose boxes pass it is evicted, with every turn on it, so size
  it for the largest repositories and builds the tier's seats work on. The
  limit reserves nothing: give `data.resources` (and `defaults.resources`)
  an `ephemeral-storage` request for the scheduler to place the pod by, and
  any `ephemeral-storage` limit there room for the boxes beside the
  container's own writes ([Box storage](../concepts/runtime.md#box-storage)).
  The boxes' limit bounds a box, not every write of its run: Crewlet confines
  a `Direct` run to nothing, so what the run writes to `/tmp` or the
  engine's home outright counts against the pod's scratch volume
  (`data.scratchSizeLimit`, `seatPools.defaults.scratchSizeLimit`, 10Gi
  each unless set), beside its stdio tool servers' packages and the
  executor sessions Crewlet keeps while each is uploaded, and evicts the
  pod there, with every seat it holds; and on a data pod what it writes
  under `/var/lib/crewlet` counts against the data volume, which a tier that
  must keep runs off it avoids with seat pools.
- **Sign-in limits** are a tier's too: a class's `spec.signIn` bounds how far
  its companies may weaken their own sign-in policy, and
  `secondFactor: Optional` lets a company drop the second factor, which only
  the platform decides; a tenant chooses within that on its Company. Off
  loopback it needs the class's `acceptInsecure: true` as well, and the
  engine warns of it at every start
  ([Two-step verification](people.md#two-step-verification)). Keep it to a
  tier meant for testing.
- **Voice dictation** is on for every tier unless its class's
  `spec.dictation` switches it off or bounds it. A tier whose people
  dictate needs about 400 MB more memory in `data.resources`
  ([Voice dictation](../concepts/runtime.md#voice-dictation)).
- **Suspending** a tenant's company is `spec.suspend: true`: the engine stops
  and its volume is kept, whatever else the Company reports, so a tenant
  cannot keep a suspended engine running by declaring more than its class
  allows. The Company reports `Ready=False Suspended` meanwhile. Vendors keep
  delivering webhooks to a suspended engine, and some disable the
  subscription after a long run of failed deliveries, so a company back from
  a long suspension may need its vendors' subscriptions enabled again.
  Setting it back resumes it on the same data.
- **Offboarding** is deleting the Company, then the namespace.
  `spec.deletionPolicy` says what the Company's deletion does with the data
  volume: `Delete` deletes it with the Company; `Retain`, the default, keeps
  the volume claims and the keyring Secret that opens them in the namespace.
  A Company created again with the same name in that namespace adopts both
  and runs on the same data, so keep the namespace for as long as the
  company may come back, and delete it when that grace period ends, which
  deletes what was kept ([Deletion](../concepts/runtime.md#deletion)). Two
  things can outlive it: a volume whose StorageClass has
  `reclaimPolicy: Retain` survives its claim, and the operator never deletes
  the company's prefix of an S3 bucket (the class's `objects.s3.prefix`).
  Delete both yourself when the company's data must go.

## See also

- [Installing the Operator](installing.md#a-tenant-provisioner) — the chart's tenant provisioner role
- [Choosing Where Seats Run](topology.md) — seat pools as a tier
- [Credential Positions](../concepts/credentials.md#who-can-read-a-value) — what a tenant can read
