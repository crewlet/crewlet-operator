# Box Pods

What the operator and a company's engine agree on when the engine starts its
own boxes as pods in the Company's namespace: Crewlet's `kubernetes` cell.
The operator keeps every guard around the box pods there, from the class and
the Company; the engine creates, drives and removes its box pods inside
those guards and can change none of them. The operator's admission policies
hold every pod and claim the engine creates to the class's shape, and the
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
| `pods/exec` | `get`, `create` | every command, read and write in a box, over WebSocket, which an API server authorises as both |
| `pods.metrics.k8s.io` | `list` | each box's CPU and memory, which the engine counts |
| `resourcequotas` | `list` | how much of the boxes' quota is taken, which [a run waits on](#quota-refusals-and-the-box-limit) and the engine shows an admin |
| `persistentvolumeclaims` | `get`, `list`, `create`, `update`, `delete` | each conversation's [kept home](#kept-homes) |

Nothing else: no `pods/attach`, `pods/portforward`,
`pods/ephemeralcontainers`, `pods/binding`, `pods/log`, no `patch` or
`update` of a pod, no Secret, no `watch` or `patch` of a claim or its
status, no StorageClass or PersistentVolume, no ServiceAccount token, no other namespace and no node.
The claim rights are granted whether or not the class keeps homes, since one
ClusterRole is bound to every company's engine; the box pods policy refuses
every claim the engine makes while the class keeps none. The engine can read the
namespace's quotas and edit none of them, and can neither read nor edit the
network policies, the box shape, the role or its binding. A pod's spec cannot
change after it is created, and its labels and annotations cannot change through
this role, so what admission and the engine's box meter read of a pod is what
the engine created.

Anything that runs in an engine pod can read this token: a `Stdio` MCP
server's command, a harness, and whatever an agent's tool calls have them
do. RBAC lets it create any pod and claim of the namespace, change
and delete any claim, and exec into any pod of it, so the
[box pods policy](#the-box-pods-policy) is what holds it: every pod the
engine's ServiceAccount creates must be a box pod of the class's shape,
mounting no Secret, no claim but its home and no token, every claim it creates, changes or
deletes a box home, every pod it deletes a box pod, and every pod it execs
into one named as a box, which only a box pod may be.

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
  the engine to the boxes' bound, and a closed limit would keep the engine
  from restarting. A scoped quota bounds `pods`, `cpu`, `memory`,
  `requests.cpu`, `requests.memory`, `limits.cpu` and `limits.memory`
  alone, which the API holds `quota` to. A box requests at least the
  default size and at most the ceiling, and is limited at the ceiling
  (below), so bound `pods`, `requests.cpu` and `requests.memory`, allowing
  for boxes that request up to the ceiling; a `limits.*` entry smaller than
  one ceiling refuses every box, so every run waits for room that no box's
  end can free. A box pod that ended may be kept for up to a day (Sweep,
  below), which a quota on `pods` does not count. Ask Crewlet's boxes do
  count: one for each answer, and one that an engine pod keeps ready for ten
  minutes after a question, or once somebody opens Ask Crewlet, and gives up
  within half a minute where the quota has no room left. So does the box that
  the engine of a company with email makes to try port 25 from (below), for a
  moment and at most once an hour while that port is shut. Where the Company
  sets a box limit (below), the operator sets `pods` to the boxes it admits,
  never more than the class's, and to `0` while it admits none or has lapsed:
  Kubernetes then refuses every box past it, and boxes already running
  finish. It does so for a Company its class no longer
  accepts too, whose engine runs on.
- **NetworkPolicy** `crewlet-boxes`, which selects the box pods by
  `app.kubernetes.io/managed-by: crewlet` and `app.kubernetes.io/component:
  box`, all but those that Ask Crewlet answers in (below). It admits nothing
  to a box, its engine included: the engine drives each box through the API
  server's `pods/exec`. It lets a box reach the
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
  `networkPolicy.egress.to` is not the boxes'. In a class that offers email
  (`spec.email`), both rules name their ports, TCP 1 to 24, TCP 26 to 65535 and
  every one of UDP, so that no agent sends an email past the engine's checks; a
  box then reaches no other protocol, `ping`'s among them. While the company's
  email is on, its engine tries port 25 from inside each box before a run is in
  it, and deletes a box that reaches it, as one does where the network plugin
  enforces no policy. The class's `Isolated`
  policy, which box pods require, keeps every engine policy from selecting
  a box. The engine pods' own policy admits the boxes to the public port,
  and lets the engine pods reach the API server's endpoints:
  `boxPods.apiServer.cidrs` on `boxPods.apiServer.port` (443
  unset, 6443 on a kubeadm or kind cluster), the addresses and port the
  `kubernetes` Service's EndpointSlice lists, since a NetworkPolicy sees a
  packet after the Service's address is translated.
- **NetworkPolicy** `crewlet-question-boxes`, which selects the box pods that
  Ask Crewlet answers in (`crewlet.ai/box-for: question`) and lets them reach
  nothing. The engine carries what such a box says to its model and to the
  engine's tools over `pods/exec`, and gives it no work before it has shown,
  from inside, that nothing answers it. A pod may do what any policy that
  selects it allows. So `crewlet-boxes` leaves these out, and a policy of the
  platform's own that lets every pod of the namespace out, to the cluster's
  DNS for example, opens them: Ask Crewlet then answers without a box, and
  the engine logs `assistant_box_not_made` with what answered.
- **ResourceQuota** `crewlet-box-homes`, only while the class sets
  `boxPods.homes`: the number of claims of the homes' StorageClass in the
  namespace ([Kept homes](#kept-homes)).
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
      storage_class: encrypted-homes        # boxPods.homes.storageClassName, once the class fits
      home_bytes: 10737418240               # boxPods.homes.size, 10Gi unset, with storage_class alone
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

The engine creates a box as one pod, `box-<12 lowercase hex>`, in the Company's namespace. The
[box pods policy](#the-box-pods-policy) refuses a pod that
differs from this shape in what the class fixes; a platform's own admission
may refuse more.

### Labels and annotations

| Key | On | Value |
|---|---|---|
| label `app.kubernetes.io/managed-by` | pod | `crewlet` |
| label `app.kubernetes.io/component` | pod | `box` |
| label `crewlet.ai/box-owner` | pod | a label-safe digest of the engine node that drives the box |
| label `crewlet.ai/box-for` | pod | `run`, `check`, `question` for an answer of Ask Crewlet's, or `try` for a look at what the first two reach |
| annotation `crewlet.ai/box-owner` | pod | the node's own name |
| annotation `crewlet.ai/box-turn` | pod | the run's turn, for a run |
| annotation `crewlet.ai/box-check` | pod | the check attempt, for a check |
| annotation `crewlet.ai/box-seat` | pod | the agent id of the run's seat, on a run's box where the engine sets it, never on a check's |
| annotation `crewlet.ai/box-seat-epoch` | pod, claim | the epoch of the seat's lease the run was launched under, on a box whose home is on a claim, and on a claim a later turn took until it is kept again |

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
        - {name: home, mountPath: /home/user}
        - {name: tmp, mountPath: /tmp}
        - {name: state, mountPath: /var/lib/crewlet}
  volumes:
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

### The box base image

The operator publishes an image with all of that but the harnesses, for
linux/amd64 and linux/arm64, and it is the one to name unless you need another:
`ghcr.io/crewlet/crewlet-operator/box`. It is Debian, as the engine image is,
with every fix Debian has published when it is built, plus Node.js LTS and npm,
`git`, `tar`, `gzip` and `find`. It runs as user 10001 with `HOME=/home/user`.
It has no Chromium, which [a seat's browser](#a-seats-browser) needs.

Each build of the operator publishes one under its own tag, `vX.Y.Z` for a
release and `sha-<sha>` for a build of `main`, and a daily rebuild of `main`'s
newest commit publishes one as `sha-<sha>-<yyyymmdd>`, so Debian's fixes reach
the image within a day. Each is scanned and signed as the engine copy is
([The box base image](../../RELEASING.md#the-box-base-image) in RELEASING.md
has the commands that verify it). Take the operator build's own, or a newer
rebuild, by the digest a class has to name:

```bash
docker buildx imagetools inspect ghcr.io/crewlet/crewlet-operator/box:<tag> --format '{{.Manifest.Digest}}'
```

It has no harness, so each box needs one before its run starts. Either way, pin
the harness with a lock (`package.json` and `package-lock.json`), which `npm ci`
installs exactly:

- **Install it as the box starts**, with a step of the Company's
  `spec.sandbox.setup`, or of a Seat's, that writes the two files into the
  box's home, runs `npm ci --ignore-scripts` there and puts the harness on the
  login `PATH` through `~/.profile`. The image stays the published one, and
  every new box downloads the harness, so the boxes need a way out to the npm
  registry or a mirror. The box Ask Crewlet answers in runs no setup step and
  reaches nothing, so the provider it runs on needs its harness baked in.
- **Bake it into an image of your own**, built `FROM` this one, which you
  host where the nodes can pull it and rebuild when the base moves:

```dockerfile
FROM ghcr.io/crewlet/crewlet-operator/box@sha256:<digest>
USER root
WORKDIR /opt/harness
COPY package.json package-lock.json ./
# Linked into /usr/local/bin, which a login shell searches.
RUN HOME=/tmp/npm npm ci --ignore-scripts && rm -rf /tmp/npm \
    && ln -s /opt/harness/node_modules/.bin/<harness> /usr/local/bin/<harness>
USER 10001:10001
WORKDIR /home/user
```

A harness that is no npm package goes the same two ways, with its own download
in place of `npm ci`. [Running Seats on a Harness](../guides/harnesses.md) has
the release Crewlet drives of each.

### How the engine drives a box

The Kubernetes API carries a box's life and every command in it. The pod's
container only sleeps out its deadline; the engine runs each command, read
and write in it as one `pods/exec` of the same `/bin/sh` argv, the script and
a write's bytes on its stdin, the run's environment ahead of them, so no
command, path or credential reaches the API server's URL or audit log, and
none of them is in the pod's spec or a Secret. The pod shares its process namespace, so its
pause process reaps what a command leaves behind. Nothing connects to a box:
the box calls its engine for tools, telemetry and git, as every box does.

## Kept homes

By default a box's home is an `emptyDir` volume, gone with its pod. A class
that sets `boxPods.homes` has the engine keep each conversation's home on a
PersistentVolumeClaim, so the conversation's next turn starts in the files
its last one left, on whichever engine node takes it
([Crewlet's kept homes](https://github.com/crewlet/crewlet/blob/main/docs/concepts/code-sandbox.md#kubernetes-boxes);
the decisions and why:
[ADR-0019](../../adr/0019-keep-a-box-home-on-a-claim-of-a-checked-class-counted-by-claims.md)):

```yaml
spec:
  boxPods:
    quota: {pods: "10"}                  # required with homes: it counts them
    homes:
      storageClassName: encrypted-homes  # a StorageClass's name
      size: 20Gi                         # 1Gi to 1Ti, 10Gi unset
```

### The StorageClass

Before it names the class to the engine, the operator reads the StorageClass
and reports what it found on the Company's `BoxHomesKept` condition, looking
again every minute. The engine is told `storage_class` and `home_bytes` only
while the condition is `True`; otherwise it keeps no home, every box's home
is an `emptyDir` again, and the operator deletes the homes left in the
namespace ([below](#when-homes-are-let-go)).

The class must also encrypt its volumes at rest with a key you control (your
cloud's KMS key, say), as `encrypted-homes` in the example does: a kept home
holds the conversation's files in plaintext
([Crewlet's Kubernetes boxes](https://github.com/crewlet/crewlet/blob/main/docs/concepts/code-sandbox.md#kubernetes-boxes)).
The operator cannot tell encryption from a StorageClass, so `BoxHomesKept`
does not report it and nothing refuses an unencrypted class.

Which kind of class is the engine's trade-off: a node-local class
(`local-path`, local volumes) resumes fastest, with no attach, but its homes
go with their node (`claim_unreachable`), while a network class (EBS,
Persistent Disk) survives the node at the cost of an attach, which the take
waits for.

| Status | Reason | The class |
|---|---|---|
| True | `StorageClassFits` | binds at a box's first pod and deletes the volume its claim releases |
| False | `StorageClassNotFound` | does not exist: create it, or name another |
| False | `StorageClassBindsEarly` | has `volumeBindingMode` `Immediate`: a home's volume would be made before its box is placed, perhaps where the box cannot run. Use `WaitForFirstConsumer` |
| False | `StorageClassKeepsVolumes` | has `reclaimPolicy` `Retain`: every home let go would leave its volume behind. Use `Delete` |
| False | `StorageClassUnread` | could not be read: the manager may not `get` StorageClasses (the box pods rights grant it), or the API server failed |

The condition is not part of `Ready`, and is absent while the class sets no
homes. A home's volume is made where its box first runs. A network-attached
class lets a later turn's box run on any node that reaches it; a node-local
one (kind's `standard`, `local-path`) has every later turn of the
conversation scheduled on the node that holds its home.

### The claim

The engine makes each conversation's claim before the conversation's first
box pod, and mounts it as the pod's `home` volume:

| | |
|---|---|
| Name | `home-` and its first box pod's name: `home-box-<12 lowercase hex>` |
| Labels | `app.kubernetes.io/managed-by: crewlet`, `app.kubernetes.io/component: home`, and the engine's `crewlet.ai/` labels |
| Spec | `storageClassName` the homes', `accessModes: [ReadWriteOnce]`, `requests.storage` the homes' size |
| Owner | the box pod that mounts it, neither controller nor blocking, while the box runs; none once its home is kept |
| Pod | `crewlet.ai/box-claim` names the claim, and its `home` volume is `persistentVolumeClaim` of that name |

Owned by its pod, a home goes with a box that ends unkept, by the garbage
collector. Kept, it has no owner and waits for the conversation's next turn,
whose box takes it. A taken home goes to the launch under the seat's newest
lease (`crewlet.ai/box-seat-epoch`), which ends any other pod on it first.
The engine deletes a home it lets go, and changes only its `crewlet.ai/`
labels and annotations and its owner in between. The
[box pods policy](#the-box-pods-policy) holds it to all of this.

### The homes' quota

The ResourceQuota `crewlet-box-homes`, unscoped, sets one hard limit: the
number of claims of the homes' StorageClass,
`<class>.storageclass.storage.k8s.io/persistentvolumeclaims`. It is the
class's `boxPods.quota.pods`, as many homes as boxes may run at once,
running and kept together, plus every other claim of that StorageClass in
the namespace: the Company's data claims, those its StatefulSet is about to
make included, and anyone else's. A data claim is never refused and never
takes a home's place. Where the engine's claim is refused by it, the engine
lets go its oldest kept home and tries once more, and runs the box with an
`emptyDir` home if that is refused too.

It counts claims, not bytes: the box pods policy holds every home to the
homes' size and refuses the engine a resize, so the homes' bytes are at most
`quota.pods` times the size, and a bound on the class's bytes would also
bound data claims that grow. Only a person with update rights on claims in
the namespace can resize a home, and that person can edit the quota too.
Size the StorageClass's capacity for `quota.pods` homes of `size` beside the
namespace's data volumes.

### When homes are let go

Wherever the engine keeps no homes (the class sets no `boxPods.homes`, or
its StorageClass does not fit), the operator deletes every claim in the
namespace labelled `app.kubernetes.io/managed-by: crewlet` and
`app.kubernetes.io/component: home`, by its UID, and the homes' quota with
it: a kept home has no owner, and would otherwise hold its volume for good.
A claim a box pod still mounts goes once that pod does.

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
policy matches every pod any engine creates and every pod with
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
| `homeClass`, `homeSize` | `boxPods.homes`' StorageClass, and its size in bytes, while its class fits; empty otherwise |

Where the shape is, the policy holds every pod created with the labels
`app.kubernetes.io/managed-by: crewlet` and `app.kubernetes.io/component:
box` or a box's name, `box-` and 12 lowercase hexadecimal digits, whoever
creates it, a cluster administrator included, and every pod the engine's
ServiceAccount creates, whatever its labels and name. Such a pod is
admitted only where:

- it carries those two labels, by which the operator sweeps and withdraws
  it and its NetworkPolicy selects it;
- it is named `box-` and 12 lowercase hexadecimal digits, as the engine
  names one;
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
- its volumes are `emptyDir` volumes and, named `home`, the box home claim (`home-box-` and 12 lowercase
  hexadecimal digits) its `crewlet.ai/box-claim` annotation names, alone: no
  Secret, no projected volume, so no ServiceAccount token, no host
  path and no other claim;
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
- a claim it changes is a box home, by its name and the two home labels,
  and it changes neither the claim's spec nor its finalizers, nor any label
  or annotation outside `crewlet.ai/`, and gives it one box pod as its
  owner, neither controller nor blocking its deletion, or no owner: an owner
  given to a data claim would have the garbage collector delete it;
- a claim it deletes is a box home, by its name and the two home labels.

Every claim the engine creates, and every claim named `home-box-` and 12
lowercase hexadecimal digits or labelled `app.kubernetes.io/managed-by:
crewlet` and `app.kubernetes.io/component: home`, whoever creates it, is a
box home's: named and labelled so, of `homeClass` (none is admitted while
it is empty), `ReadWriteOnce`, asking for at most `homeSize`, with no
`volumeName`, `selector`, `dataSource` or `dataSourceRef`, so its volume is
a new one made where its box runs, no owner, and the finalizer
`kubernetes.io/pvc-protection` alone, which Kubernetes adds to every claim.

Only creation, deletion, the engine's exec and the engine's change of a
claim are checked. The engine may not update, patch,
bind or add ephemeral containers to a pod, so a box pod
keeps the shape it was admitted with, and the parties that change a pod or
a claim afterwards (the cluster's own controllers, the scheduler and the
garbage collector) are never refused. Priority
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
  run no engine for the host grace plus a minute, paused or not, a node whose
  starts keep failing included: it counts the box to its end and deletes its
  pod, which frees its room in the quota.
- **Hard time limit.** `activeDeadlineSeconds` ends a box at
  `max_run_seconds` after it started, paused or not, so the most a box can use
  is known when it starts. With the quota, it is the bound that holds whatever
  the box runs.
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
  sweep.
- **Sweep.** For a box pod whose engine was away or could not count it, the
  operator deletes, in the Company's namespace and by the labels above and
  their UIDs, a pod that finished (`Succeeded` or `Failed`) more than a day
  ago, and a pod still `Pending` fifteen minutes after its creation. The pod is kept for
  the day so an engine that comes back can still count it from its record,
  which is all the count needs.

## Quota refusals and the box limit

A Company may set `spec.boxLimit`: a cap on its box pods that another
controller judges, from whatever it counts, and renews. The operator prices
nothing. A controller that charges for boxes reads what they used from the
engine's usage totals, which the operator copies onto `status.usageTotals`
every few minutes ([Usage totals](../concepts/runtime.md#usage-totals)): the
engine counts its boxes' box seconds, and their CPU and memory above the
default size, into three meters there (`box_seconds`,
`box_cpu_above_default_millicore_seconds` and
`box_memory_above_default_mib_seconds`), from each pod's own record and the
cluster's resource metrics, never from what a box reports. A fourth,
`box_home_gib_seconds`, counts the storage its homes' claims hold, in whole
GiB-seconds, from each claim's creation to its deletion, kept homes waiting
for their next turn included. It can list the
box pods for what is still running, and writes what it decides as a limit:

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

The operator judges the limit at least once a minute, whatever else its
reconcile meets, and whenever the Company changes, and writes the box pods'
quota before anything else a reconcile does can fail. While the limit is
current and admits boxes it reports `BoxesOpen=True` with reason
`WithinLimit`, and with no limit `NoLimit`. A limit narrows what the class's
quota allows and can never widen it, and it lets boxes already running
finish. Kubernetes admits each pod against the quota as it is created, so
how many boxes run at once is bounded by the limit as last judged; what
those boxes cost is the writer's to bound, by the `pods` it sets and how
often it renews them.

A limit holds only where whoever it limits cannot edit the Company: a
platform that limits a tenant writes its Companies through a role the tenant
does not hold ([Multi-tenancy](../guides/multi-tenancy.md)).

While the quota is closed, the operator tells the company's members why with
one notice of its own on the engine's limits record, written through the
operate routes ([Notices](https://github.com/crewlet/crewlet/blob/main/docs/guides/operate.md#notices)),
which every member sees as a banner on the dashboard. Its title names the
reason, and its body the limit's ceilings and when their figures were read:

```json
{"id": "crewlet-operator-boxes", "kind": "limit", "severity": "warning",
 "title": "Agent work that needs a box is paused: the box limit admits no box",
 "body": "The company's box limit admits no box. No new box starts until boxes open again: runs already in a box finish, and runs waiting for one start once boxes open. compute: 28000 spent and 8160 committed of 40000, reached. Figures as of 2026-12-05T10:00:00Z."}
```

- **Written when it moves.** Its words name only the limit itself, so the
  operator writes the record when the quota closes, its reason changes or
  the limit moves, and removes its notice once the quota opens. It reads the
  record again every five minutes while nothing moves, so a notice a restore
  or another writer dropped comes back.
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

The engine reads the quota before a message starts a run, and one whose box
the quota has no room for [waits on its agent's
inbox](https://github.com/crewlet/crewlet/blob/main/docs/concepts/code-sandbox.md#a-message-waits-for-room-in-the-boxes-quota):
room comes back when a box ends, and a renewed limit reopens the boxes
without a person. After ten minutes the engine raises its `box_quota_held`
alarm. Kubernetes' quota is the enforcement; the notice is for the members
alone.

## Withdrawal and deletion

When the class stops setting `boxPods`, the operator withdraws the grant and
removes what was made under it: the RoleBinding first, so the engine makes
nothing more, then every pod in the Company's namespace with the
labels `app.kubernetes.io/managed-by: crewlet` and
`app.kubernetes.io/component: box`, and every claim labelled
`app.kubernetes.io/component: home` beside the first, each deleted by its
UID. A pod already
being deleted is not deleted again, and keeps its own grace period. Once a
fresh look finds none of it left, it removes its notice from the engine's
limits record, once the engine runs, and then deletes the quotas, the
NetworkPolicy and, last, `crewlet-box-shape`, the grant's record, so a grant is withdrawn even where every reconcile since it
was made stopped short. Until then the Company reports `BoxesOpen=False`
with reason `BoxPodsNotWithdrawn`, naming what is still there and looking
again every five seconds.

When a Company is deleted, the operator does the same once its engine has
stopped, wherever its namespace holds the Company's `crewlet-box-shape`, and
keeps the Company, through its finalizer, until a fresh look finds none of
it left, reporting the same condition: a box pod carries no owner reference
to the Company, so the garbage collector would leave it running
past the Company. The guards themselves go with the Company, by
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
