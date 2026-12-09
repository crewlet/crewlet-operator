# Box Pods

What the operator and a company's engine agree on when the engine starts its
own boxes as pods in the Company's namespace: Crewlet's `kubernetes` cell.
The operator keeps every guard around the box pods there, from the class and
the Company; the engine creates, drives and removes its box pods inside
those guards and can change none of them. The operator's admission policies
hold every pod and Secret the engine creates to the class's shape, and the
engine counts what its boxes use from the pods' own records; both rely on
the same names, so every label, annotation, key and verb below is part of
the contract.

The decisions and why:
[ADR-0014](../../adr/0014-let-a-companys-engine-run-its-boxes-as-pods-in-its-boxes-namespace.md)
for the box pods, and
[ADR-0016](../../adr/0016-run-box-pods-in-the-companys-own-namespace.md)
for where they run and how they are bound. The engine's side: Crewlet's
[Kubernetes cell](https://github.com/crewlet/crewlet/blob/main/docs/concepts/code-sandbox.md#kubernetes-boxes).

## Where the boxes run

The engine starts its box pods in the Company's own namespace, beside the
engine pods. The operator creates no namespace: isolation between Companies
is the namespace the platform gives each
([One namespace per tenant](../guides/multi-tenancy.md#one-namespace-per-tenant)).
The guards below have fixed names, so one Company of a namespace may run box
pods; a second reports `RuntimeReady=False` and `BoxesOpen=False` with reason
`BoxEngineNotBound`, naming the Company that holds them, and its engine pods
are held as they are. Since the engine's token creates and deletes pods in
its namespace ([below](#the-engines-account-and-its-rights)), run a Company
that runs box pods in a namespace of its own, with nothing else in it.

A class with `spec.boxPods` needs `spec.networkPolicy.mode: Isolated` with
`spec.networkPolicy.egress.exceptCIDRs`, the cluster's pod, Service and node
networks, which a box never reaches; the API refuses one without.

## The engine's account and its rights

The engine runs as the ServiceAccount `<company>-engine`, as it does without
box pods. Under `spec.boxPods` its pods mount one token for it, projected
and bound to the pod:

| | |
|---|---|
| Volume | `kube-api-access`, mounted read-only at `/var/run/secrets/kubernetes.io/serviceaccount` |
| Token | `token`, audience the API server's default, expiring after 3600 seconds and rotated by the kubelet |
| Authority | `ca.crt`, the cluster's root certificate, from the `kube-root-ca.crt` ConfigMap |
| Namespace | `namespace`, from the downward API: the Company's namespace |

The engine calls the API with client-go, which reads the token file again as
the kubelet replaces it. The account's automounted token stays off. A secret store that
trusts this account for anything else must require an audience of its own,
so the engine's API token is accepted nowhere but the API server.

The ClusterRole `crewlet-box-engine` grants nothing until bound. The operator
binds it in the Company's namespace alone, with the RoleBinding
`crewlet-box-engine` whose one subject is `<company>-engine`, once every
other guard below is in place. The role:

| Resources | Verbs | Why |
|---|---|---|
| `pods` | `get`, `list`, `watch`, `create`, `delete` | a box's life |
| `pods/exec` | `create` | every command, read and write in a box |
| `secrets` | `create` | each box's Secret, which goes with its pod |
| `pods.metrics.k8s.io` | `list` | each box's CPU and memory, which the engine counts |

Nothing else: no `pods/attach`, `pods/portforward`,
`pods/ephemeralcontainers`, `pods/binding`, `pods/log`, no `patch` or
`update` of a pod, no `get`, `list`, `watch`, `update` or `delete` of a
Secret, no ServiceAccount token, no other namespace and no node. The engine cannot read
or edit the quota, the network policies, the box shape, the role or its
binding. A pod's spec cannot change after it is created, and its labels and
annotations cannot change through this role, so what admission and the
engine's box meter read of a pod is what the engine created.

Anything that runs in an engine pod can read this token: a `Stdio` MCP
server's command, a harness, and whatever an agent's tool calls have them
do. RBAC lets it create any pod and any Secret of the namespace and exec
into any pod of it, so the [box pods policy](#the-box-pods-policy) is what
holds it: every pod the engine's ServiceAccount creates must be a box pod of
the class's shape, mounting no Secret but its own and no token, every
Secret it creates must be a box's, every pod it deletes a box pod, and every
pod it execs into one named as a box, which only a box pod may be.

The manager may bind `crewlet-box-engine` and no other role, and the
`crewlet-operator-manager-writes` admission policy holds every RoleBinding it
writes to this one: named `crewlet-box-engine`, of that role, with one
subject, the ServiceAccount `<company>-engine` of the company the binding's
`crewlet.ai/company` label names, in the binding's own namespace. Where the
API server refuses the binding or a guard (the manager was not given the box
pods rights: the chart's `boxPods.enabled`, or `config/box-pods`), or a
guard's name is another's, the engine could start no box and would hold
every run, so the operator holds the engine pods as they are and the Company
reports `RuntimeReady=False` and `BoxesOpen=False`, both with reason
`BoxEngineNotBound`.

## Guards the operator owns

Every guard is in the Company's namespace, owned by the Company, labelled
`app.kubernetes.io/component: boxes`, and applied again on every reconcile
from the class and the Company. The engine reads some of them and changes
none.

- **ConfigMap** `crewlet-box-shape`: the shape every box pod must have, from
  the class's `boxPods`, and the engine's ServiceAccount, which the
  [box pods policy](#the-box-pods-policy) and the disk policy read. The
  operator writes it first, before any other guard and the grant, and
  removes it last, so that it records the grant: a namespace without it
  holds no engine that may start a box, and the operator finds a grant to
  withdraw by it whatever stopped the reconciles that made it. The first
  grant waits until it has existed for ten seconds
  ([The box pods policy](#the-box-pods-policy)).
- **ResourceQuota** `crewlet-boxes`: the class's `boxPods.quota`, scoped to
  `Terminating` pods, those with `activeDeadlineSeconds`. Every box pod has
  one (the box pods policy refuses one without) and no pod the operator
  makes for the engine does, so the quota counts the box pods alone, and
  never bounds or refuses an engine pod; a namespace-wide quota would hold
  the engine to the boxes' bound, and a closed budget would keep the engine
  from restarting. A scoped quota bounds `pods`, `cpu`, `memory`,
  `requests.cpu`, `requests.memory`, `limits.cpu` and `limits.memory`
  alone, which the API holds `quota` to. A box requests at least the
  default size and at most the ceiling, and is limited at the ceiling
  (below), so bound `pods`, `requests.cpu` and `requests.memory`, allowing
  for boxes that request up to the ceiling; a `limits.*` entry smaller than
  one ceiling refuses every box, so every run waits for room that no box's
  end can free. A box pod that ended may be kept for up to a day (Sweep,
  below), which a quota on `pods` does not count. Where the Company sets a
  box budget or a box limit (below), the operator sets `pods` to the boxes
  they admit, never more than the class's, and to `0` while they admit none
  or cannot be judged: Kubernetes then refuses every box past it, and boxes
  already running finish. It does so for a Company its class no longer
  accepts too, whose engine runs on.
- **NetworkPolicy** `crewlet-boxes`, which selects the box pods by
  `app.kubernetes.io/managed-by: crewlet` and `app.kubernetes.io/component:
  box`. It admits nothing to a box, its engine included: the engine drives
  each box through the API server's `pods/exec`. It lets a box reach the
  cluster's DNS on port 53 (`boxPods.dns`, by default
  the pods labelled `k8s-app=kube-dns` in `kube-system`), its engine's
  public port, and addresses outside the cluster, and nothing else: no
  other box, no other port of the engine's, nothing else of the cluster.
  Outside the cluster means every address of a family that
  `networkPolicy.egress.exceptCIDRs` or `boxPods.egress.exceptCIDRs` names a
  block of, except those blocks, the cloud metadata endpoint and
  `boxPods.apiServer.cidrs`, so a box never reaches the API server its
  engine starts it through; a family neither list names stays closed, since
  its whole range would include the cluster's own networks of that family.
  `boxPods.egress.to` adds in-cluster peers a box may reach; the engine's
  `networkPolicy.egress.to` is not the boxes'. The class's `Isolated`
  policy, which box pods require, keeps every engine policy from selecting
  a box. The engine pods' own policy admits the boxes to the public port,
  and lets the engine pods reach the API server's endpoints:
  `boxPods.apiServer.cidrs` on `boxPods.apiServer.port` (443
  unset, 6443 on a kubeadm or kind cluster), the addresses and port the
  `kubernetes` Service's EndpointSlice lists, since a NetworkPolicy sees a
  packet after the Service's address is translated.
- **RoleBinding** `crewlet-box-engine`: the grant
  ([above](#the-engines-account-and-its-rights)), made last.

No LimitRange: one would give every container of the namespace its
defaults and bound it, the engine's own included. A box's size is the
class's `boxPods.size`, which the engine asks for, the box pods policy
holds every box pod to, and the disk policy completes:

- `size.default` is a box's default size, which every box requests at
  least, and `size.ceiling` what every box is limited at and asks for at
  most. Each gives `cpu` and `memory`; the default's CPU is above 0 and its
  memory at least 512Mi, and the ceiling is at least the default.
- `ephemeral-storage` is a box's disk: its home, `/tmp` and state, the
  `emptyDir` volumes it writes on its node, since its root filesystem is
  read-only. The engine sets no disk of its own, so the
  MutatingAdmissionPolicy `crewlet-operator-box-disk` gives every container
  of a box pod a request of the default's `ephemeral-storage` and a limit of
  the ceiling's, over whatever the pod asked, as it admits the pod. Where
  the class names it in neither, every box requests 2Gi and is limited at
  10Gi: room for a clone, a build and a browser's shared memory, which
  Chromium keeps in `/tmp` (`--disable-dev-shm-usage`), and a bound on each
  box, so that one box cannot fill its node's disk. A class that names it
  names it in both. Raise both for seats that build large repositories or
  browse heavy pages: the kubelet evicts a box that writes past its limit,
  and its run ends with it. A quota scoped to the box pods bounds no disk;
  each box's limit and the scheduler's reservation of its request do.

## The cell the engine is given

The operator renders the class into the company document's
`providers.sandbox`, with `default_run_in: kubernetes` and no `local` block,
so no run lands on an engine pod:

```yaml
providers:
  sandbox:
    default_run_in: kubernetes
    kubernetes:
      namespace: t-acme                     # the Company's namespace
      image: registry.example.com/crewlet-box@sha256:...   # boxPods.image, by digest
      runtime_class: gvisor                 # boxPods.runtimeClassName
      node_selector: {example.com/pool: boxes}             # boxPods.nodeSelector
      tolerations:                          # boxPods.tolerations
        - {key: example.com/pool, operator: Equal, value: boxes, effect: NoSchedule}
      default_size: {cpu_millicores: 125, memory_mib: 1024}     # boxPods.size.default
      ceiling: {cpu_millicores: 8000, memory_mib: 16384}        # boxPods.size.ceiling
      max_run_seconds: 86400                # boxPods.maxRunSeconds, 86400 unset
      chromium_sandbox: waived              # boxPods.chromiumSandbox Waived, beside a browser seat alone
```

CPU is written in millicores and memory in whole MiB, rounded down, so a box
never asks for more than the box pods policy admits.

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
([above](#guards-the-operator-owns)).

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
`box-<12 lowercase hex>`, in the Company's namespace. The
[box pods policy](#the-box-pods-policy) refuses a pod or a Secret that
differs from this shape in what the class fixes; a platform's own admission
may refuse more.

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

A box pod carries no finalizers: the engine counts a box to its end before it
deletes its pod, and the box pods policy refuses a pod that carries one, so a
deleted box pod goes at once and frees its room in the quota.

### Spec

```yaml
metadata:
  name: box-<hex>
  labels: {...}                            # the table above
  annotations: {...}                       # the table above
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
      command: [sleep, "86400"]            # kubernetes.max_run_seconds
      env: [{name: HOME, value: /home/user}]
      resources:
        requests: {cpu: 125m, memory: 1024Mi, ephemeral-storage: 2Gi}   # at least kubernetes.default_size, at most kubernetes.ceiling; the disk the disk policy's
        limits: {cpu: 8000m, memory: 16384Mi, ephemeral-storage: 10Gi}  # kubernetes.ceiling; the disk the disk policy's
      securityContext:
        allowPrivilegeEscalation: false
        readOnlyRootFilesystem: true
        capabilities: {drop: [ALL]}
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
ceiling. The engine states no `ephemeral-storage`: the disk policy
`crewlet-operator-box-disk` sets the box's request and limit as it admits
the pod, before the box pods policy checks every limit against the class's.

The image holds `sh`, `cat`, `dd`, `wc`, `mv`, `mkdir`, `rm`, `sleep` and
`stat` (GNU coreutils' or BusyBox's, which name a file's inode with its
times), which the engine works in the box with over exec, beside the
container's `/proc`, and the harnesses its seats run, and runs as user
10001. Nothing of Crewlet goes in it.

### The per-run Secret

The engine creates it right after the pod, `immutable: true` and owned by the
pod (an owner reference to its UID, without `blockOwnerDeletion`, so deleting
the pod deletes it), and the kubelet starts the box only once it exists. It
carries the pod's four labels, is `Opaque`, which the box pods policy holds
every Secret the engine creates to, and holds one key, `env`: the run's
environment, its credentials among it, as a file each command sources. The
engine writes it and never reads it back; none of it is in the pod's spec.

### How the engine drives a box

The Kubernetes API carries a box's life and every command in it. The pod's
container only sleeps out its deadline; the engine runs each command, read
and write in it as one `pods/exec` of the same `/bin/sh` argv, the script and
a write's bytes on its stdin, so no command, path or credential reaches the
API server's URL or audit log. The pod shares its process namespace, so its
pause process reaps what a command leaves behind. Nothing connects to a box:
the box calls its engine for tools, telemetry and git, as every box does.

## The box pods policy

The ValidatingAdmissionPolicy `crewlet-operator-box-pods` and its binding,
installed with the box pods rights (the chart's `boxPods.enabled`, or
`config/box-pods`), are in-tree admission, no webhook. They read the shape
from the ConfigMap `crewlet-box-shape` in the request's own namespace, which
the operator writes from the class before it grants the engine anything
there; a namespace without it, whose Company runs no box pods, holds no
engine that may create a pod, and the policy leaves it alone
(`parameterNotFoundAction: Allow`). Its keys are strings, a list one item
per line.

The API server reads the shape through the policy's parameter informer and
honours the engine's RoleBinding through the RBAC authorizer's own watch,
two separate watches: one could see the binding before the other sees the
shape, and the policy would then admit a pod no shape holds. So the
operator binds the engine for the first time only once the shape has
existed for ten seconds, by its `creationTimestamp` against the operator's
clock. Until then the Company reports `BoxesOpen=False` and
`RuntimeReady=False` with `BoxGuardsSettling`, and its engine pods are held
as they are; a grant already made never waits again. Ten seconds is far
beyond a watch's usual lag, but it is not a guarantee: an API server whose
informer lags further, or an operator clock far ahead of the API server's,
leaves the gap open. `parameterNotFoundAction: Deny` cannot close it: the
policy matches every pod and Secret any engine creates and every pod with
the box labels, nothing marks the namespaces that run box pods (the
operator labels no namespace), and Deny would refuse those requests in
every namespace without a shape. [ADR-0016](../../adr/0016-run-box-pods-in-the-companys-own-namespace.md)
records the choice.


| Key | Holds |
|---|---|
| `image` | `boxPods.image` |
| `runtimeClassName` | `boxPods.runtimeClassName` |
| `maxRunSeconds` | `boxPods.maxRunSeconds` |
| `nodeSelector` | `boxPods.nodeSelector`, one `key=value` per line |
| `tolerations` | `boxPods.tolerations`, one `key\|operator\|value\|effect` per line |
| `cpu`, `memory` | `boxPods.size.ceiling`'s, in millicores and MiB, as the engine is told them |
| `diskRequest`, `diskLimit` | the disk every box is given: `size.default`'s and `size.ceiling`'s `ephemeral-storage`, or 2Gi and 10Gi |
| `engineServiceAccount` | `<company>-engine` |

Where the shape is, the policy holds every pod created with the labels
`app.kubernetes.io/managed-by: crewlet` and `app.kubernetes.io/component:
box` or a box's name, `box-` and 12 lowercase hexadecimal digits, whoever
creates it, a cluster administrator included, and every pod the engine's
ServiceAccount creates, whatever its labels and name. Such a pod is
admitted only where:

- it carries those two labels, by which the operator sweeps and withdraws
  it and its NetworkPolicy selects it;
- it is named `box-` and 12 lowercase hexadecimal digits, as the engine
  names one, which is the name of the one Secret it may mount;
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
- it carries no finalizers, so nothing holds a box pod's deletion;
- every container, init containers included, runs the class's image;
- it runs as the namespace's `default` ServiceAccount (`serviceAccountName`
  unset or `default`) with `automountServiceAccountToken: false`;
- its volumes are `emptyDir` volumes and a `secret` volume of the pod's own
  name alone: no other Secret, no projected volume, so no ServiceAccount
  token, no host path and no claim;
- no container takes its environment from a Secret, a ConfigMap or a file:
  no `envFrom`, and no `valueFrom` but `fieldRef` and `resourceFieldRef`;
- it shares none of the node's namespaces (`hostNetwork`, `hostPID`,
  `hostIPC`);
- it is within the restricted Pod Security level, which a namespace that
  holds the engine may enforce for its own pods or not: no privileged
  container, `allowPrivilegeEscalation: false`, every capability dropped
  (`ALL`) and none added but `NET_BIND_SERVICE`, `runAsNonRoot` and no user
  0, a `RuntimeDefault` or `Localhost` seccomp profile, no host port, no
  sysctl, no unmasked `/proc` and no unconfined AppArmor profile;
- its `priorityClassName` is neither `system-node-critical` nor
  `system-cluster-critical`;
- it sets no pod affinity or anti-affinity, which would place it by where
  other namespaces' pods run;
- every container, init containers included, sets `cpu`, `memory` and
  `ephemeral-storage` limits, at most the class's ceiling and disk limit.
  The disk policy gives every container its disk before this one runs.

Of the engine's other requests:

- a pod it deletes is a box pod, by the two labels;
- a pod it execs into is named `box-` and 12 lowercase hexadecimal digits.
  An exec reaches admission as a `CONNECT` of `pods/exec` that names the pod
  and carries nothing of it, so the policy judges it by that name, and holds
  every pod that takes such a name to a box (above): the engine runs no
  command in its data or seat pods, or in any other pod of the namespace.
  Anyone else's exec is not the policy's;
- a Secret it creates is a box's: named as its box pod, `box-` and 12
  hexadecimal digits, with the two labels, `Opaque` (another type, a
  ServiceAccount token's say, would be filled in by Kubernetes),
  `immutable`, and owned by that pod alone, so it goes with it.

Only creation, deletion and the engine's exec are checked. The engine may
not update, patch,
bind or add ephemeral containers to a pod, or update a Secret, so a box pod
keeps the shape it was admitted with, and the parties that change a pod
afterwards (the cluster's own controllers) are never refused. Priority
classes other than the two system ones are not held: a box pod naming a high
one could preempt other workloads of the cluster, and pinning priority, with
a ResourceQuota scoped to priority classes or a policy of its own, is the
platform's admission rule.

The operator writes the shape before it binds the engine its role, but the
API server learns of each in the background: a pod the engine created in the
moment the grant had taken effect and the policy had not yet read the shape
would not be held. That window is once, at the first grant: the shape stays
until the grant is gone.

When the class's box shape changes, the operator rewrites `crewlet-box-shape`
at once: an engine still running its previous document has the box pods it
asks for refused until it runs the new one, and reports each such run's
refusal as a configuration error.

## How a box ends

- **Its node left.** The engine's box meter ends a box whose engine node has
  been gone from the fleet for the host grace plus a minute, paused or not:
  it counts the box to its end and deletes its pod, which frees its room in
  the quota.
- **Hard time limit.** `activeDeadlineSeconds` ends a box at
  `max_run_seconds` after it started, paused or not, so the most a box can use
  is known when it starts. With the quota, it is the bound that holds whatever
  the box runs; the box budget's `committed` (below) counts a running box to
  its deadline.
- **Removal.** The engine counts a box to its end and then deletes its pod
  when it is done with the box, and does the same for one it finds ended (its
  deadline, an eviction) as soon as it sees it; it reads a
  pod that ended or is being deleted as a box that is gone. A pod whose end it
  could not count is kept for a later count. The engine gives a pod ten minutes to become ready and
  deletes it if it does not, and deletes at once one that cannot start as
  written (an image name the runtime refuses, a container it cannot create).
- **Meter removal.** The engine's box meter, which one engine node runs at a
  time over every box pod in the namespace, whichever node made it, deletes
  a pod that ended (`Succeeded` or `Failed`) more than ten minutes ago once
  it has recorded the pod's final figures. It deletes by the pod's UID, so a
  newer pod of the same name is never touched, and logs
  `kubernetes_box_ended_pod_removed`. A pod whose node left, or that its node
  never removed, then goes within minutes of its end rather than at the
  sweep, and its Secret goes with it.
- **Sweep.** For a box pod whose engine was away or could not count it, the
  operator deletes, in the Company's namespace and by the labels above and
their UIDs, the Secret of a pod that finished (`Succeeded` or `Failed`) more than
  ten minutes ago, the pod itself once it finished more than a day ago, and a
  pod still `Pending` fifteen minutes after its creation. The pod is kept for
  the day so an engine that comes back can still count it from its record,
  which is all the count needs; its Secret goes sooner, so a run's
  environment outlives its box by ten minutes at most. A deleted pod's Secret
  goes with it.

## Quota refusals and the box budget

A Company may set a budget on what its box pods cost, priced from the
engine's usage totals, which the operator copies onto `status.usageTotals`
every few minutes ([Usage totals](../concepts/runtime.md#usage-totals)). The engine counts its
boxes' box seconds, and their CPU and memory above the default size, into
three meters there (`box_seconds`, `box_cpu_above_default_millicore_seconds`
and `box_memory_above_default_mib_seconds`), from each pod's own record and
the cluster's resource metrics, never from what a box reports:

```yaml
spec:
  boxBudget:
    limit: 500000             # the most the box pods may cost, in the rates' unit
    rates:                    # one per meter of status.usageTotals, at most 16
      - meter: box_seconds
        amount: 2             # costs 2 for every `per` units, rounded up
        per: 1
      - meter: box_memory_above_default_mib_seconds
        amount: 1
        per: 1024
    remaining:                # what was left at one reading of the totals; optional
      amount: 200000
      source: 0f8e2c4a-6a52-4f8e-9d1b-3c7a9e5b2d10
      epoch: 019a3f5e-7c41-7b2a-9e6d-2f4c8a1b0e93
      totals:
        - {name: box_seconds, total: 96120}
status:
  boxBudget:                  # written by the operator alone
    judgedAt: "2026-12-05T10:00:00Z"
    charged: 1200             # what the totals add, at the rates, since remaining
    committed: 30600          # the most the box pods not yet ended can still cost
    unread: 8160              # the most the quota could have let box pods cost since the totals were read
    available: 160040         # what was left less the three
```

The figures above are for a class whose box pods' quota allows 8 pods, with
`maxRunSeconds: 3600`, the cell above (default 1024 MiB, ceiling 16384 MiB)
and CPU unrated, so a box second at the ceiling costs 2 + 15 = 17: one box
running at the ceiling with 1,800 seconds left commits 30,600, and the 8 pods
for the meters' minute of lag 8,160.

The operator judges the budget at least once a minute, whatever else its
reconcile meets, and whenever the copied totals or the budget change. It
judges the budget and writes the box pods' quota before anything else a
reconcile does can fail:

- **What was left** is `remaining.amount`, never more than `limit`, or
  `limit` where `remaining` is unset.
- **Charged** is each priced meter's total less its total in `remaining`, at
  its rate, rounded up. A meter with no rate costs nothing. A reading of
  another `source` or `epoch` than the current totals counts the current
  series from zero. The engine starts a new epoch at what it holds, not at
  zero, so that charges the series again: whatever writes the budget rewrites
  `remaining` whenever `status.usageTotals` shows a new `source` or `epoch`,
  and takes `remaining.totals` from `status.usageTotals` itself (totals read
  from the engine directly can be ahead of the copy, which leaves the budget
  unjudged until the next copy). Within one series a total below
  `remaining`'s judges nothing, so lost figures never reopen the quota.
- **Committed** is what every box pod not yet ended can still cost, from now
  to its start plus its `activeDeadlineSeconds` and its termination grace
  period (30 seconds where it states none), at its CPU and memory limits: its
  containers' together, or its largest init container's where that is more,
  the class's ceiling where a container states none, and never more than
  the ceiling. A pod not started yet has its whole run ahead, and a pod being
  deleted still counts.
- **Unread** is what the quota's `pods`, or the box pods not yet ended where
  more run, could have cost at the ceiling since
  `status.usageTotals.observedAt`, plus a minute for the engine's box meter to
  catch up. Totals that stop being copied therefore close the boxes in time.
  `observedAt` is on the engine's clock: totals read more than five minutes
  ahead of the operator's clock, or more than an hour ago, judge nothing, and
  a clock less far ahead counts from zero.

**What one box commits.** A box counts from its start at its limits to its
`activeDeadlineSeconds`, the class's `maxRunSeconds` (T), and its grace of
30 seconds. At the ceiling one box commits T + 30 `box_seconds`, (ceiling CPU
less default CPU) × (T + 30) `box_cpu_above_default_millicore_seconds` and
(ceiling memory less default memory) × (T + 30)
`box_memory_above_default_mib_seconds`, each at its rate. With the rates and
cell above that is 17 × (T + 30): 1,469,310 at the default T of 86400, more
than a whole limit of 100,000, and 61,710 at `maxRunSeconds: 3600`.

**The sized quota.** The operator sets the box pods' quota's `pods` to the box
pods not yet ended plus as many new boxes as `available` pays one box's
commitment for, never more than the class's `pods`. Above, 160,040 pays for
two boxes of 61,710, so the quota admits 3 pods, 1 of them running.
Kubernetes admits each pod against the quota as it is created, so a box
starts only where the budget, as last judged, pays for its whole run. Between
two judgements a box that ends frees its place, and another can start in it
before the operator judges again: the budget can be passed by at most those
refills, one box's commitment each, and the next judgement counts them.

`unread` never falls below the quota's pods for a minute at the ceiling, and
it rises towards the quota's pods for the copy interval and a minute just
before each copy: above, 8,160 just after a copy and 48,960 just before the
next one five minutes later. So a limit L admits one box with nothing
running and nothing charged only while L is at least 17 × (T + 30) plus
`unread`: a limit of 100,000 admits one box throughout at T = 2,940 (17 ×
2,970 = 50,490, plus 48,960), part of each copy interval at T = 3,600, and
never at the default T. A small limit therefore needs a class with a short
`maxRunSeconds`.

While `available` pays for no new box the operator sets the quota's `pods` to
`0` and reports `BoxesOpen=False` with reason `BudgetSpent`; it opens the
quota again when running boxes end, the totals are read again, or the budget
moves. A budget it cannot judge closes the quota with reason
`BudgetUnjudged`: no totals copied yet, totals read too far ahead or too
long ago, a priced meter missing from them, a total below `remaining`'s in
the same series, box pods it cannot list, a box pods' quota that bounds no
`pods` while a box meter is priced, or a cost past a 64-bit integer; it then
leaves `status.boxBudget` unset. While it pays for at least one more box it
reports `WithinBudget`, and with no budget `NoBudget`. A budget that prices no
box meter leaves the class's quota as it is while any of it is available. A
budget narrows what the class's quota allows and can never widen it, and it
lets boxes already running finish.

A budget holds only where whoever it limits cannot edit the Company: a
platform that limits a tenant writes its Companies through a role the tenant
does not hold ([Multi-tenancy](../guides/multi-tenancy.md)). Whatever writes
the budget keeps `limit`, `rates` and `remaining` in step, since the operator
reads them as one.

While the quota is closed, the operator tells the company's members why with
one notice of its own on the engine's limits record, written through the
operate routes ([Notices](https://github.com/crewlet/crewlet/blob/main/docs/guides/operate.md#notices)),
which every member sees as a banner on the dashboard. Its title names the
reason, and its body what the budget is, or the box limit's ceilings and
when their figures were read:

```json
{"id": "crewlet-operator-boxes", "kind": "limit", "severity": "warning",
 "title": "Agent work that needs a box is paused: the box budget is spent",
 "body": "The company's box budget, 40000 when last read, has no room left for another box. No new box starts until boxes open again: runs already in a box finish, and runs waiting for one start once boxes open."}
```

- **Written when it moves.** Its words name nothing that moves while the
  quota stays closed (what running boxes are charged and commit is in
  `status.boxBudget`), so the operator writes the record when the quota
  closes, its reason changes or the budget or limit moves, and removes its
  notice once the quota opens. It reads the record again every five minutes
  while nothing moves, so a notice a restore or another writer dropped comes
  back.
- **The record is shared.** Each write reads it first and writes back the
  people and agent seat limits and every other writer's notice as read,
  leaves the storage limit out, which the engine keeps, and is made again
  from a fresh read where another write landed first (`409 stale_version`),
  three times at most at one look.
- **Where nobody is told.** `BoxesOpen`'s message says whether the members
  are shown why. They are not where the class sets no `spec.operate`, the
  engine announces no `operate.notices`, or the record already holds six
  notices of other writers, the most it takes; nor until the engine runs
  (`RuntimeReady`) or its record can be written.

When the quota refuses a box, the engine holds the run, as for a provider
that is not available, and tries again later: room comes back when a box
ends, and a budget reopens without a person. Kubernetes' quota is the
enforcement; the notice is for the members alone.

### A box limit

A Company may set `spec.boxLimit` instead of, or beside, a budget: a cap
that another controller judges, from whatever it counts, and renews. The
operator prices nothing for it:

```yaml
spec:
  boxLimit:
    pods: 3                          # the most box pods the quota admits at once, running ones included
    expiresAt: "2026-12-05T10:05:00Z" # renewed before then, or the quota closes
    ceilings:                        # optional, at most 8: named in the members' notice as they are
      - {name: compute, limit: "40000", spent: "28000", committed: "8160", reached: false}
    observedAt: "2026-12-05T10:00:00Z" # when the ceilings' figures were read; optional
```

- **pods** bounds the box pods' quota's `pods`, never past the class's. `0`
  closes the quota (`BoxesOpen=False`, `LimitReached`). Unset, the class's
  quota alone bounds the boxes until the limit expires.
- **expiresAt** is a lease on the operator's clock. Once it passes, the
  operator closes the quota (`LimitExpired`) within a minute and keeps it
  closed until the limit is renewed or removed, so a writer that stops
  closes the boxes rather than leaving them as it last set them.
- **ceilings** are named in the notice as they are, as many as its body
  holds, with `observedAt` as when their figures were read. The operator
  enforces nothing from them.

With a budget as well, the narrower of the two holds, and a quota the budget
closes keeps the budget's reason. Boxes already running finish either way.
As with a budget, a limit holds only where whoever it limits cannot edit the
Company.

## Withdrawal and deletion

When the class stops setting `boxPods`, the operator withdraws the grant and
removes what was made under it: the RoleBinding first, so the engine makes
nothing more, then every pod and Secret in the Company's namespace with the
labels `app.kubernetes.io/managed-by: crewlet` and
`app.kubernetes.io/component: box`, each deleted by its UID. A pod already
being deleted is not deleted again, and keeps its own grace period. Once a
fresh look finds none of it left, it removes its notice from the engine's
limits record, once the engine runs, and then deletes the quota, the
NetworkPolicy and, last, `crewlet-box-shape`, the grant's record, so a grant is withdrawn even where every reconcile since it
was made stopped short. Until then the Company reports `BoxesOpen=False`
with reason `BoxPodsNotWithdrawn`, naming what is still there and looking
again every five seconds.

When a Company is deleted, the operator does the same once its engine has
stopped, wherever its namespace holds the Company's `crewlet-box-shape`, and
keeps the Company, through its finalizer, until a fresh look finds none of
it left, reporting the same condition: a box pod carries no owner reference
to the Company, so the garbage collector would leave it, and its Secret,
running past the Company. The guards themselves go with the Company, by
their owner references. A namespace without the Company's shape was never
granted, so no engine made a box there.

In both, the operator removes no finalizer. Once everything left has been
deleting for a minute past its `deletionTimestamp` (for a pod, the end of
its grace period), the message names what holds each object, a finalizer or
the node a pod no finalizer holds was placed on, and the operator looks
again every minute. A finalizer whose owner no longer runs keeps the
Company, or the grant's record, until an administrator removes it from the
pods ([Troubleshooting](../guides/troubleshooting.md)); a pod whose node is
lost goes once the Node is deleted, or an administrator force-deletes it.
Where the manager may not read or remove what is left (the box pods rights
were taken away), the message says so, the Company is kept, and the
operator tries again every minute.

While a deleted Company's engine stops, before its boxes are removed, the
operator no longer applies the box pods' quota: a ceiling reached in that
window does not close it.

When a Company's EngineClass is deleted, nothing governs its boxes until it
names a class again: the operator applies no ceiling (the quota stays as it
last wrote it, open or closed), sweeps no box pod and leaves `BoxesOpen` as
it was, while the engine, its grant and `crewlet-box-shape` stay, so every
box pod the engine starts still takes the shape last written. A class
created again under the name, or another class the Company moves to, has
the operator act again; one without `boxPods` withdraws the grant as above.
