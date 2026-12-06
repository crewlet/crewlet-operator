# Box Pods

What the operator and a company's engine agree on when the engine starts its
own boxes as pods in the company's boxes namespace: Crewlet's `kubernetes`
cell. The operator builds the namespace and every guard around it from the
class and the Company; the engine creates, drives and removes its box pods
inside those guards and can change none of them. The operator's admission
policy holds every pod of the namespace to the class's shape, and a usage
meter is a separate party; both rely on the same names, so every label,
annotation, key and verb below is part of the contract.

The decision and why: [ADR-0014](../../adr/0014-let-a-companys-engine-run-its-boxes-as-pods-in-its-boxes-namespace.md).
The engine's side: Crewlet's
[Kubernetes cell](https://github.com/crewlet/crewlet/blob/main/docs/concepts/code-sandbox.md#kubernetes-boxes).

## Namespaces

A class with `spec.boxPods` needs `spec.namespaces.mode: PerCompany`, which
gives each Company two namespaces
([ADR-0009](../../adr/0009-create-and-guard-each-companys-namespaces-when-its-class-asks.md)):

| Namespace | Name | Holds |
|---|---|---|
| Workload | `<namePrefix><company>` | the engine, its Secrets and volumes |
| Boxes | `<namePrefix><company>-box` | the company's box pods and their per-run Secrets, nothing else |

`status.namespaces.boxes` names the boxes namespace. The operator starts no
engine for the Company, and so no box, until `NamespacesReady` is True, and
renders no company document until `status.namespaces.boxes` is set, since the
document names it.

## The engine's account and its rights

The engine runs as the ServiceAccount `<company>-engine` in the workload
namespace, as it does without box pods. Under `spec.boxPods` its pods mount
one token for it, projected and bound to the pod:

| | |
|---|---|
| Volume | `kube-api-access`, mounted read-only at `/var/run/secrets/kubernetes.io/serviceaccount` |
| Token | `token`, audience the API server's default, expiring after 3600 seconds and rotated by the kubelet |
| Authority | `ca.crt`, the cluster's root certificate, from the `kube-root-ca.crt` ConfigMap |
| Namespace | `namespace`, from the downward API: the workload namespace |

The engine reads the token file again before every call, since the kubelet
replaces it. The account's automounted token stays off. A secret store that
trusts this account for anything else must require an audience of its own,
so the engine's API token is accepted nowhere but the API server.

Anything that runs in an engine pod can read this token: a `Stdio` MCP
server's command, a harness, and whatever an agent's tool calls have them
do. With it, such code can do what the role below grants, in the boxes
namespace alone, and no more: the [box pods policy](#the-box-pods-policy)
refuses any pod it creates there that does not take the class's shape, so
it cannot run code outside the class's RuntimeClass, nodes, image, hard time
limit and finalizers.

The ClusterRole `crewlet-box-engine` grants nothing until bound. The operator
binds it in the boxes namespace alone, with the RoleBinding
`crewlet-box-engine` whose one subject is `<company>-engine` in the workload
namespace, having first recorded the grant on the boxes namespace as the
annotation `crewlet.ai/box-engine-grant: <workload namespace>/<company>-engine`,
so that it can withdraw a grant whatever stopped the reconciles that made it
(below). The role:

| Resources | Verbs | Why |
|---|---|---|
| `pods` | `get`, `list`, `watch`, `create`, `delete` | a box's life |
| `secrets` | `get`, `create` | each box's Secret, which goes with its pod |
| `configmaps`, named `crewlet-box-limits` | `get` | the company's ceilings and totals |

Nothing else: no `pods/exec`, `pods/attach`, `pods/portforward`,
`pods/ephemeralcontainers`, `pods/binding`, `pods/log`, no `patch` or
`update` of a pod, no `update`, `delete` or `list` of a Secret, no other
namespace, no node, and no Secret of the workload namespace. The engine
cannot read or edit the quota, the limit range, the network policies, the
box shape, the role or its binding. A pod's
spec cannot change after it is created, and its labels, annotations and
finalizers cannot change through this role, so what admission and the meter
read of a pod is what the engine created.

The manager may bind `crewlet-box-engine` and no other role, and the
`crewlet-operator-manager-writes` admission policy holds every RoleBinding it
writes to this one: named `crewlet-box-engine`, in a boxes namespace, to that
role, with one subject, the ServiceAccount `<company>-engine` the namespace's
`crewlet.ai/company` label names, in the matching workload namespace. Where
the API server refuses the binding (the manager was not given the right to
bind the role), the engine could start no box and would hold every run, so
the operator holds the engine pods as they are and the Company reports
`RuntimeReady=False` and `BoxesOpen=False`, both with reason
`BoxEngineNotBound`.

## Guards the operator owns

Every guard is applied again on every reconcile, from the class and the
Company. The engine reads some of them and changes none.

- **ResourceQuota** `crewlet-company`: the class's
  `namespaces.perCompany.boxes.quota`. A box requests at least the default
  size and at most the ceiling, and is limited at the ceiling (below), so
  bound `pods`, `requests.cpu` and `requests.memory` here, allowing for
  boxes that request up to the ceiling, and `requests.ephemeral-storage` for
  their disk, which every box requests at the LimitRange's
  `defaultRequest` (2Gi where the class names no disk, below); a `limits.*`
  entry smaller than one ceiling, or than one box's disk limit (10Gi where
  the class names no disk), refuses every box, so every run waits for room
  that no box's end can free. While a ceiling is reached (below), the operator sets `pods` to
  `0`: Kubernetes then refuses every new box, and boxes already running
  finish. It does so for a Company its class no longer accepts too, whose
  engine runs on.
- **LimitRange** `crewlet-company`: the class's
  `namespaces.perCompany.boxes.containers`. `defaultRequest` is a box's
  default size, which Kubernetes falls back on for a container that sets no
  request, and `max` its ceiling. The engine sets every box's requests
  itself, from the default size up to `max`. A class with `boxPods` must give
  both `cpu` and `memory` in each.

  `ephemeral-storage` is a box's disk: its home, `/tmp` and state, the
  `emptyDir` volumes it writes on its node, since its root filesystem is
  read-only. The engine sets no disk of its own, so Kubernetes gives every
  box a request of `defaultRequest` and a limit of `default`, else `max`,
  which the API server makes the default limit, as it admits the pod. Where the class names
  `ephemeral-storage` in none of `default`, `defaultRequest` and `max`, the
  operator gives every box a request of 2Gi and a limit of 10Gi: room for a
  clone, a build and a browser's shared memory, which Chromium keeps in
  `/tmp` (`--disable-dev-shm-usage`), and a bound on each box, so that one
  box cannot fill its node's disk. A class that names it names it in both
  `defaultRequest` and `max`. Raise both for seats that build large
  repositories or browse heavy pages: the kubelet evicts a box that writes
  past its limit, and its run ends with it.
- **NetworkPolicies**: the boxes namespace's `crewlet-default-deny` admits
  nothing; `crewlet-boxes` lets a box reach the cluster's DNS, its engine's
  public port and the internet outside the class's excepted blocks and,
  under `boxPods`, outside `boxPods.apiServer.cidrs` too, so a box never
  reaches the API server its engine starts it through; those blocks open no
  address family of their own. Under `boxPods` it admits the workload
  namespace's engine pods to a box on TCP 8443. In the workload namespace, `crewlet-boxes-to-engine` admits the
  boxes to the engine's public port, and the engine pods' policy lets them
  reach the boxes namespace on TCP 8443 and the API server's endpoints:
  `boxPods.apiServer.cidrs` on `boxPods.apiServer.port` (443 unset, 6443 on
  a kubeadm or kind cluster), the addresses and port the `kubernetes`
  Service's EndpointSlice lists, since a NetworkPolicy sees a packet after
  the Service's address is translated.
- **ConfigMap** `crewlet-box-shape`: the shape every box pod must have, from
  the class's `boxPods`, which the [box pods policy](#the-box-pods-policy)
  reads. The operator writes it before it grants the engine the namespace.
- **ConfigMap** `crewlet-box-limits`: the company's ceilings and totals
  (below). Both names are the operator's in a boxes namespace: a class's
  `spec.objects` may not use them there.

## The cell the engine is given

The operator renders the class into the company document's
`providers.sandbox`, with `default_run_in: kubernetes` and no `local` or
`remote` block, so no run lands on an engine pod:

```yaml
providers:
  sandbox:
    default_run_in: kubernetes
    kubernetes:
      namespace: t-acme-box                 # status.namespaces.boxes
      image: registry.example.com/crewlet-box@sha256:...   # boxPods.image, by digest
      runtime_class: gvisor                 # boxPods.runtimeClassName
      node_selector: {example.com/pool: boxes}             # boxPods.nodeSelector
      tolerations:                          # boxPods.tolerations
        - {key: example.com/pool, operator: Equal, value: boxes, effect: NoSchedule}
      default_size: {cpu_millicores: 125, memory_mib: 1024}     # LimitRange defaultRequest
      ceiling: {cpu_millicores: 8000, memory_mib: 16384}        # LimitRange max
      max_run_seconds: 86400                # boxPods.maxRunSeconds, 86400 unset
      finalizers: [meter.example.com/usage] # boxPods.finalizers
      chromium_sandbox: waived              # boxPods.chromiumSandbox Waived, beside a browser seat alone
```

CPU is written in millicores and memory in whole MiB, rounded down, so a box
never asks for more than the LimitRange allows.

Every engine pod is also given its company's Service on the public port as
`CREWLET_MCP_BRIDGE_URL`, and as `CREWLET_SANDBOX_OTEL_RECEIVER_URL` where the
class sends telemetry: the addresses a box reaches its engine at. No engine
pod is given `CREWLET_BOX_GIT_URL`, Gitlet's address for a box, since the
operator does not offer Gitlet ([below](#what-the-cell-does-not-run)).

### A seat's browser

A Seat with `spec.sandbox.browser` gets a headless Chromium in its box pod,
which its harness drives through the box's own MCP server named `browser`
(Crewlet's `role.sandbox.browser`). The engine runs it only in this cell, so
its dry run refuses such a Seat, as `Invalid` on the Seat, under a class
without `boxPods`, and on a model provider whose `webTools` is `Denied`. The
box image then also holds Node.js 22 or later, npm and a Chromium. A box's
home starts empty, so each box's npm installs Playwright MCP into it: the
boxes reach the npm registry or a mirror, or the image carries the whole
locked npm cache
([what the box must carry](https://github.com/crewlet/crewlet/blob/main/docs/concepts/code-sandbox.md#what-the-box-must-carry)).
Where neither holds, the engine withholds the browser from every run.

Chromium runs with its own sandbox unless the class's
`boxPods.chromiumSandbox` is `Waived`, which runs it with `--no-sandbox`.
Waived, a page that exploits Chromium's renderer runs as the box's user,
beside the run's credentials and workspace, and the RuntimeClass only keeps
it off the node and away from other boxes. Waive it only where
`runtimeClassName` names a sandboxed runtime (gVisor, Kata Containers),
which the operator cannot check. Required, where the runtime's default
seccomp profile refuses the user namespaces Chromium's sandbox makes, as it
does on many runtimes, the engine withholds the browser from each run with
the cause `seccomp`, and the run goes on without it. The operator writes `chromium_sandbox: waived` only
while one of the company's seats has a browser and launches a box, on a
model provider or on a fleet with a member, since the engine refuses a
`chromium_sandbox` no browser seat's box reads, and never writes
`required`, the default. Chromium keeps its shared memory
in `/tmp` (`--disable-dev-shm-usage`), which counts against the box's disk
(the LimitRange above).

## What the cell does not run

In a company whose runs all land in this cell, the engine's own validation
refuses a model entry that signs its harness in with a login the engine
host keeps (`auth.mode: subscription` on a harness that keeps one): a login
file never leaves the engine host, so such an entry needs a key.

The operator does not check this itself: the engine refuses such a document
as it refuses any it cannot run.

Gitlet, the engine's own git host, is not offered (`engineConfig` may not set
`code`), so no code check runs in this cell. The engine makes a dry-run
create of a box pod only to ask whether a check's box has room, so it makes
none here either.

## A box pod

The engine creates a box as one pod and one Secret of the same name,
`box-<12 lowercase hex>`, in the boxes namespace. The
[box pods policy](#the-box-pods-policy) refuses a pod that differs from this
shape in what the class fixes; a platform's own admission may refuse more.

### Labels and annotations

| Key | On | Value |
|---|---|---|
| label `app.kubernetes.io/managed-by` | pod, Secret | `crewlet` |
| label `app.kubernetes.io/component` | pod, Secret | `box` |
| label `crewlet.ai/box-owner` | pod, Secret | a label-safe digest of the engine node that drives the box |
| label `crewlet.ai/box-for` | pod, Secret | `run` or `check` |
| annotation `crewlet.ai/box-owner` | pod | the node's own name |
| annotation `crewlet.ai/box-turn` | pod | the run's turn, for a run |
| annotation `crewlet.ai/box-check` | pod | the check attempt, for a check |
| annotation `crewlet.ai/box-seat` | pod | the agent id of the run's seat, on a run's box where the engine sets it, never on a check's |

The engine sets the class's finalizers (`kubernetes.finalizers`, from
`boxPods.finalizers`) on every box pod when it creates it, and removes none;
nor does the operator. Each finalizer's owner, a usage meter for example,
releases the pod once it has read it, and until then the engine reads a pod
that is being deleted as a box that is gone.

### Spec

```yaml
metadata:
  name: box-<hex>
  labels: {...}                            # the table above
  annotations: {...}                       # the table above
  finalizers: [meter.example.com/usage]    # kubernetes.finalizers, set at create
spec:
  runtimeClassName: gvisor                 # kubernetes.runtime_class
  nodeSelector: {example.com/pool: boxes}  # kubernetes.node_selector
  tolerations: [...]                       # kubernetes.tolerations
  activeDeadlineSeconds: 86400             # kubernetes.max_run_seconds: the hard time limit
  restartPolicy: Never
  serviceAccountName: default
  automountServiceAccountToken: false
  enableServiceLinks: false
  shareProcessNamespace: true              # the pause process reaps the box's orphans
  hostNetwork: false
  hostPID: false
  hostIPC: false
  terminationGracePeriodSeconds: 10
  securityContext:
    runAsNonRoot: true
    runAsUser: 10001
    runAsGroup: 10001
    fsGroup: 10001
    seccompProfile: {type: RuntimeDefault}
  containers:
    - name: box
      image: registry.example.com/crewlet-box@sha256:...   # kubernetes.image
      command: [crewlet, box-serve]
      ports: [{name: box, containerPort: 8443, protocol: TCP}]
      resources:
        requests: {cpu: 125m, memory: 1024Mi}   # at least kubernetes.default_size, at most kubernetes.ceiling
        limits: {cpu: 8000m, memory: 16384Mi}   # kubernetes.ceiling
      securityContext:
        allowPrivilegeEscalation: false
        readOnlyRootFilesystem: true
        capabilities: {drop: [ALL]}
      readinessProbe:
        tcpSocket: {port: 8443}
        periodSeconds: 1
      volumeMounts:
        - {name: run, mountPath: /run/crewlet/box, readOnly: true}
        - {name: home, mountPath: /home/user}
        - {name: tmp, mountPath: /tmp}
        - {name: state, mountPath: /var/lib/crewlet}
  volumes:
    - name: run
      secret: {secretName: box-<hex>, defaultMode: 0440}   # group 10001 through fsGroup
    - {name: home, emptyDir: {}}
    - {name: tmp, emptyDir: {}}
    - {name: state, emptyDir: {}}
```

The engine requests at least the default size for every box and limits it
at the ceiling. It may raise a box's requests within the default size and
the ceiling from what its seat's recent boxes used; the limits stay at the
ceiling. Kubernetes adds the box's `ephemeral-storage` request and limit
from the LimitRange as it admits the pod, before the box pods policy, which
holds no resources.

The image holds `crewlet` on its `PATH`, `sh`, and the harnesses its seats
run, and runs as user 10001: an image built from the engine image is one.

### The per-run Secret

The engine creates it right after the pod, `immutable: true` and owned by the
pod (an owner reference to its UID, without `blockOwnerDeletion`, so deleting
the pod deletes it), and the kubelet starts the box only once it exists. It
carries the pod's four labels. Every value a run is handed lives here and
never in the pod's spec:

| Key | Holds |
|---|---|
| `create.json` | the box as the protocol creates it (`POST /v1/boxes`'s body), the run's environment and credentials among it |
| `token` | the bearer token the engine presents to the box |
| `tls.crt`, `tls.key` | a self-signed certificate for the pod's name alone, which the engine pins |

### How the engine drives a box

The Kubernetes API carries a box's life alone. `crewlet box-serve`, the
helper in the box, serves Crewlet's
[remote box protocol](https://github.com/crewlet/crewlet/blob/main/docs/reference/box-protocol.md)
for that one box over TLS 1.3 on port 8443, with the Secret's certificate, to
a caller presenting the Secret's token. The helper makes the box from
`create.json` when it starts, so the pod is ready once the box is. The engine
dials the pod's IP, checks the certificate against the pod's name, and
accepts that certificate and no other. Commands, files and output travel
between the engine and the helper alone; the box calls its engine for tools,
telemetry and git, as every box does.

## The box pods policy

The ValidatingAdmissionPolicy `crewlet-operator-box-pods` and its binding,
installed with the company namespace rights (the chart's
`companyNamespaces.enabled`, or `config/company-namespaces`), check every pod
created in a namespace labelled `app.kubernetes.io/managed-by:
crewlet-operator` and `app.kubernetes.io/component: boxes`, whoever creates
it: the engine, anything that holds its token, and a cluster administrator
alike. A hand-made pod in a boxes namespace is refused like any other that
does not take the shape. The binding reads the shape from the ConfigMap
`crewlet-box-shape` in the pod's own namespace, which the operator writes
from the class; a boxes namespace without it, such as one whose class sets
no `boxPods`, admits no pod at all. Its keys are strings, a list one item
per line:

| Key | Holds |
|---|---|
| `image` | `boxPods.image` |
| `runtimeClassName` | `boxPods.runtimeClassName` |
| `maxRunSeconds` | `boxPods.maxRunSeconds` |
| `nodeSelector` | `boxPods.nodeSelector`, one `key=value` per line |
| `tolerations` | `boxPods.tolerations`, one `key\|operator\|value\|effect` per line |
| `finalizers` | `boxPods.finalizers` |

A pod is admitted only where:

- it carries `app.kubernetes.io/managed-by: crewlet` and
  `app.kubernetes.io/component: box`, by which the operator sweeps and
  withdraws it;
- its `runtimeClassName` is the class's;
- it names no node (`spec.nodeName`), so the scheduler places it;
- its `nodeSelector` holds the class's, and may hold more, such as the keys
  a RuntimeClass's scheduling adds;
- every toleration is one of the class's, or one of the two the cluster
  gives every pod for a node that is not ready or unreachable
  (`node.kubernetes.io/not-ready` and `node.kubernetes.io/unreachable`,
  operator `Exists`, effect `NoExecute`, with `tolerationSeconds`). A
  RuntimeClass whose scheduling adds tolerations, as some sandboxed
  runtimes' do, needs them listed in `boxPods.tolerations` too: until they
  are, every box pod is refused, and the refusal names each toleration;
- `activeDeadlineSeconds` is set, above 0 and at most `maxRunSeconds`;
- `terminationGracePeriodSeconds` is at most 30 (the engine sets 10, and
  unset is 30): past its deadline the kubelet stops a pod with the pod's own
  grace period, so a longer one would let it run on;
- it carries the class's finalizers and no others, so nothing but their
  owners holds a box pod's deletion;
- every container, init containers included, runs the class's image;
- it runs as the namespace's `default` ServiceAccount (`serviceAccountName`
  unset or `default`) with `automountServiceAccountToken: false`;
- its volumes are `emptyDir` and `secret` volumes alone, so no projected
  ServiceAccount token, host path or claim;
- it shares none of the node's namespaces (`hostNetwork`, `hostPID`,
  `hostIPC`). The restricted Pod Security level the operator sets on the
  namespace refuses these too, with host paths, host ports and privileged
  containers;
- its `priorityClassName` is neither `system-node-critical` nor
  `system-cluster-critical`;
- it sets no pod affinity or anti-affinity, which would place it by where
  other namespaces' pods run.

Only creation is checked. The engine may not update, patch, bind or add
ephemeral containers to a pod, so a box pod keeps the shape it was admitted
with, and the parties that change a pod afterwards (a meter removing its
finalizer, the cluster's own controllers) are never refused. A box's size is
the LimitRange's and the quota's to bound. Priority classes other than the
two system ones are not held: a box pod naming a high one could preempt
other workloads of the cluster, and pinning priority, with a ResourceQuota
scoped to priority classes or a policy of its own, is the platform's
admission rule.

When the class's box shape changes, the operator rewrites `crewlet-box-shape`
at once: an engine still running its previous document has the box pods it
asks for refused until it runs the new one, and reports each such run's
refusal as a configuration error.

## How a box ends

- **Lease.** The helper keeps the box protocol's lease: while its engine
  drives the box it touches it, and a box left untouched past the engine's
  host grace plus a minute (and the pause TTL as well while it is paused) is
  ended by its helper, which then exits. The pod stops and frees its room in
  the quota. The lease is housekeeping, not a bound on the box's own code,
  which runs as the helper's user and could keep it alive.
- **Hard time limit.** `activeDeadlineSeconds` ends a box at
  `max_run_seconds` after it started, paused or not, so the most a box can use
  is known when it starts. With the quota, it is the bound that holds whatever
  the box runs; a meter's `committed` total (below) counts a running box to
  its deadline.
- **Removal.** The engine deletes a box pod when it is done with the box, and
  deletes one it finds ended (its deadline, its helper's exit, an eviction)
  as soon as it sees it; it reads a pod that ended or is being deleted as a
  box that is gone. The engine gives a pod ten minutes to become ready and
  deletes it if it does not, and deletes at once one that cannot start as
  written (an image name the runtime refuses, a container it cannot create).
- **Sweep.** For a box pod whose engine is gone, the operator deletes, in the
  boxes namespace and by the labels above, a pod that finished
  (`Succeeded` or `Failed`) more than ten minutes ago, and a pod still
  `Pending` fifteen minutes after its creation. A deleted pod's Secret goes
  with it, so a run's credentials outlive its box by ten minutes at most,
  unless the class names finalizers: the pod's Secret, with the run's
  environment, then stays until each finalizer's owner releases the pod.

## Quota refusals and ceilings

A Company may set ceilings on running totals that a meter in the cell
counts. Each limit is a whole number, in whatever unit the meter counts, with
the window the meter counts its total in:

```yaml
spec:
  boxCeilings:                # written with the Company, at most 8
    - name: compute
      limit: 360000
      window:
        start: "2026-12-01T00:00:00Z"
        end: "2027-01-01T00:00:00Z"
status:
  meter:                      # written by the meter alone
    observedAt: "2026-12-05T10:00:00Z"
    totals:                   # at most 8, by name
      - name: compute
        windowStart: "2026-12-01T00:00:00Z"
        spent: 351000         # what ended boxes used in the window
        committed: 9000       # the most running boxes can still use, to their deadlines
        previous:             # the window before, as it closed; unset until the first move
          windowStart: "2026-11-01T00:00:00Z"
          spent: 298000
```

The meter writes `status.meter` with server-side apply on the status
subresource, as the field manager `usage-meter`. The operator never writes
it, and its own status writes leave it as the meter wrote it. It reads only
the totals and when they were counted: a ceiling's `window`, and a total's
`previous`, are the meter's own, and so is a total with no ceiling of its
name, which the operator ignores. What the meter keeps of each box pod it
counts is its own to keep, outside the Company.

A ceiling is reached when its total's `spent` plus `committed` is at least
its `limit`. While any ceiling is reached the operator closes the quota
(`pods: 0`, above) and reports `BoxesOpen=False` with reason
`CeilingReached`; when the ceiling moves above the total, or is removed, it
opens the quota again. A ceiling with no total of its name closes nothing,
and the Company reports `BoxesOpen=True` with reason `Unmetered`; with no
ceiling it reports `NoCeilings`, and with every total below its ceiling
`WithinCeilings`. A ceiling narrows what the class's quota allows and can
never widen it. The operator looks at the totals at least once a minute,
and at once when a change to the Company changes which ceilings are reached.

A meter writes `observedAt` with its totals, and is expected to write again
within a few minutes. While a ceiling has a total and `observedAt` is more
than five minutes old, or unset, the totals may be behind what the boxes
used: `BoxesOpen` keeps the status they decide, and the quota stays open or
closed as they decide, but its reason is `MeterStale`, and its message
names when the meter last counted. A stale meter never opens or closes the
quota by itself.

A ceiling holds only where whoever it caps cannot edit the Company: a
platform that caps a tenant writes its Companies through a role the tenant
does not hold ([Multi-tenancy](../guides/multi-tenancy.md)).

The operator writes the ConfigMap `crewlet-box-limits` in the boxes
namespace, key `limits.json`, for the engine to read. Each amount is a
base-10 integer string, `reached` marks each ceiling that is, a ceiling with
no total omits `spent` and `committed`, and `observed_at` is the meter's
`observedAt`, omitted where the meter wrote none:

```json
{
  "closed": true,
  "ceilings": [
    {"name": "compute", "limit": "360000", "spent": "351000", "committed": "9000", "reached": true}
  ],
  "observed_at": "2026-12-05T10:00:00Z"
}
```

When the quota refuses a box, the engine holds the run, as for a provider
that is not available, and tries again later: room comes back when a box
ends, and a ceiling reopens without a person. Where `closed` is true the
held run's message names each reached ceiling and its totals. Kubernetes'
quota is the enforcement; the engine's reading is for its message alone.

## Withdrawal and deletion

When the class stops setting `boxPods`, the operator withdraws the grant and
removes what was made under it: the RoleBinding first, so the engine makes
nothing more there, then every pod and Secret in the boxes namespace with
the labels `app.kubernetes.io/managed-by: crewlet` and
`app.kubernetes.io/component: box`, and the ConfigMaps `crewlet-box-shape`
and `crewlet-box-limits`, each deleted by its UID. A pod already being deleted is not deleted again,
and keeps its own grace period. The operator removes the grant's record once
a fresh look finds none of it left, so a grant is withdrawn even where every
reconcile since it was made stopped short. Until then the Company reports
`BoxesOpen=False` with reason `BoxPodsNotWithdrawn`, naming what is still
there and looking again every five seconds.

When a Company is deleted, the operator does the same once its engine has
stopped, wherever the boxes namespace carries the grant's record, and keeps
the Company, through its finalizer, and the boxes namespace until a fresh
look finds none of it left, reporting the same condition. Only then does it
delete the boxes namespace and finish the deletion: a box pod a finalizer
holds would otherwise outlive the Company in a namespace that never
finishes terminating. A boxes namespace without the record was never
granted, so no engine made a box there.

In both, the operator removes no finalizer. Once everything left has been
deleting for a minute past its `deletionTimestamp` (for a pod, the end of
its grace period), the message names what holds each object, a finalizer or
the node a pod no finalizer holds was placed on, and the operator looks
again every minute. A finalizer whose owner no longer runs keeps the
Company, or the grant's record, until an administrator removes it from the
pods ([Troubleshooting](../guides/troubleshooting.md)); a pod whose node is
lost goes once the Node is deleted, or an administrator force-deletes it. Where the manager may
not read or remove what is left, a withdrawal says so on `BoxesOpen`, and a
deletion reports `NamespacesReady=False` with reason `NamespacesNotDeleted`
and a Warning event, as for namespaces it may not delete; either tries again
every minute.

While a deleted Company's engine stops, before its boxes are removed, the
operator no longer applies the boxes quota: a ceiling reached in that window
does not close it.

When a Company's EngineClass is deleted, nothing governs its boxes until it
names a class again: the operator applies no ceiling (the quota stays as it
last wrote it, open or closed), sweeps no box pod and leaves `BoxesOpen` as
it was, while the engine, its grant and `crewlet-box-shape` stay, so every
box pod the engine starts still takes the shape last written. A class
created again under the name, or another class the Company moves to, has
the operator act again; one without `boxPods` withdraws the grant as above.
