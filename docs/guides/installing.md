# Installing the Operator

Install the operator with its signed Helm chart, run the engine it was tested
against, and decide the few values a production cluster needs.

The operator ships as a Helm chart and an image, both signed, from every
release and every push to `main`
([RELEASING.md](../../RELEASING.md) shows how to verify them). This
page installs it on a cluster you run companies on. The
[Quickstart](../getting-started.md) does the same on a laptop, from source.

## Before you install

- Kubernetes 1.37 or 1.36. A release supports two minors of Kubernetes,
  which its release notes name: the newest that kind and envtest, which the
  tests run on, both ship, and the one before, so a cluster can be upgraded
  from one to the other under the same release. A cluster on any other minor
  is not supported. Upgrade one minor at a time, the operator first
  ([Upgrading](#upgrading)). The chart's admission policies are
  ValidatingAdmissionPolicies, and for box pods a MutatingAdmissionPolicy,
  built into the API server.
- A CNI that enforces NetworkPolicy over every address family its pods have,
  for the isolation around each engine
  ([Exposure and network policy](exposure.md#network-policy)). Amazon's on an
  IPv6 cluster needs a setting for that, which that page names.
- A default StorageClass, or the one your EngineClasses name, that provisions
  `ReadWriteOnce` volumes of at least 14Gi (11Gi for an EngineClass that keeps
  its files in S3). At that floor the engine has no room to hold what a run
  taught its harness while the data pod is down or upgrading: that memory is
  lost and named on its run. From 16Gi (12Gi) it waits until the data pod can
  store it ([Harness memory that waits](https://github.com/crewlet/crewlet/blob/main/docs/concepts/code-sandbox.md#harness-memory-that-waits-for-a-node)).
  The floor follows what a fresh engine node reserves on its
  event stream, so an operator that runs a newer engine can raise it: an
  EngineClass stored below it keeps its size, every Company created under it
  gets a volume no engine boots on, and the API refuses a change to its spec
  until its size is raised (with its files in S3, only a change of its size
  that leaves it below), so raise its `data.storage.size`. A company already
  running on such a volume needs its own claim grown
  ([The data pod is not ready](troubleshooting.md#the-data-pod-is-not-ready)).
- A way to move each company's backups off its data volume: each data pod
  backs itself up onto that volume, so losing it loses them too
  ([Backups](../concepts/runtime.md#backups)).
- For webhook routes: the Gateway API and an implementation of it, or an
  Ingress controller ([Exposure](exposure.md)). The operator detects the
  Gateway API when it starts.

Nothing else: there are no admission webhooks, so no cert-manager.

## What the operator may do

A Company may live in any namespace, so the manager's ClusterRole lets it
create, change and delete Secrets, ServiceAccounts, Services, StatefulSets,
PodDisruptionBudgets, volume claims, NetworkPolicies and routes in every
namespace, and read every Secret. RBAC cannot narrow that to the objects the operator makes, so the
chart and `dist/install.yaml` also install a ValidatingAdmissionPolicy,
`crewlet-operator-manager-writes`, which holds the manager's ServiceAccount
to them: every object it writes, changes or deletes carries
`app.kubernetes.io/managed-by: crewlet-operator` (a Secret it adopts may gain
the label, with its data unchanged), every Secret it writes is `Opaque`, and
every StatefulSet or Job runs its pods as a ServiceAccount named `*-engine`
(a company's [scheduled backup](../concepts/runtime.md#scheduled-backups)
Job as `<company>-backup`, labelled as that company's backup), without the
node's network, PID or IPC namespaces, host paths or privileged containers,
and every PodDisruptionBudget and NetworkPolicy selects a company's engine or
backup pods (by `app.kubernetes.io/name: crewlet`, a component of `data`,
`seats`, `preflight` or `backup`, and `crewlet.ai/company`), and a
NetworkPolicy may select a company's box pods instead (by exactly
`app.kubernetes.io/managed-by: crewlet` and `app.kubernetes.io/component:
box`), and nothing else. Beside its own, it deletes only the pods a
company's engine started as boxes, by those two labels. It never creates, changes or deletes a
namespace: where a company runs is the platform's to decide. Whoever takes
over the manager's token therefore cannot mint a token for another
ServiceAccount, run a pod on a node's terms, hold up every node drain with a
budget over the cluster's DNS, or cut off a namespace with a policy that
selects all of its pods. It can
still read every Secret in the cluster, and run an engine-shaped pod with any
image as a company's engine or backup ServiceAccount: protect the manager's namespace
as you would any controller with cluster-wide Secret read.

The policy matches the manager's ServiceAccount by the end of its name,
`crewlet-operator-controller-manager`; a `nameOverride` or `fullnameOverride`
that changes it leaves the manager unchecked.

### Box pods for each company's boxes

An EngineClass with `spec.boxPods` has each company's engine start its boxes
as pods in the Company's own namespace rather than in the engine pod
([Box pods](../concepts/runtime.md#box-pods)). What that needs is off by
default, so that an install with no such class never holds it: set the
chart's `boxPods.enabled: true`, or apply `kubectl apply -k config/box-pods`
beside `dist/install.yaml`. Either installs:

- the ClusterRole `crewlet-operator-box-pods` (named after the release by
  the chart), bound to the manager: it may write the ResourceQuota, the
  ConfigMaps and the RoleBinding of a company's box pods, and bind the role
  `crewlet-box-engine` without holding its rights;
- the ClusterRole `crewlet-box-engine`, which the operator binds to each
  company's engine in the Company's namespace
  ([The engine's account and its rights](../reference/box-pods.md#the-engines-account-and-its-rights));
- the ValidatingAdmissionPolicy `crewlet-operator-box-pods`, which holds
  every pod and Secret a company's engine creates, and every pod it
  deletes, to its boxes
  ([The box pods policy](../reference/box-pods.md#the-box-pods-policy));
- the MutatingAdmissionPolicy `crewlet-operator-box-disk`, which gives every
  box pod its disk.

`config/box-pods` names the manager as `config/default` installs it
(`crewlet-operator-controller-manager` in `crewlet-operator-system`): an
overlay that changes `config/default`'s namespace, `namePrefix` or the
ServiceAccount's name must change the role binding's subject there to match.

`crewlet-operator-manager-writes` holds those writes: a RoleBinding is
`crewlet-box-engine`, of the ClusterRole of that name, with one subject, the
ServiceAccount `<company>-engine` of the company its `crewlet.ai/company`
label names, in the RoleBinding's own namespace; a ResourceQuota is
`crewlet-boxes`, scoped to `Terminating` pods alone, so it can bind no
engine pod; and a ConfigMap is `crewlet-box-shape`.
It writes no LimitRange and no other quota, RoleBinding or ConfigMap.

Each engine pod then holds an API token that may create, delete and exec
into pods in the Company's namespace, and neither create nor read a Secret
there, and anything that runs in the engine pod can read it, a tenant's
`Stdio` MCP server included. `crewlet-operator-box-pods` lets it exec only
into a pod named as a box, `box-` and 12 lowercase hexadecimal digits,
which only a box pod may be, so it runs no command in the engine's own pods.
`crewlet-operator-box-pods` holds every pod the engine creates, and every
pod with the box labels whoever creates it, a cluster administrator
included, to the class's box shape: its RuntimeClass, image, nodes,
tolerations, hard time limit, size and disk, no finalizers, no node named,
no ServiceAccount token, no Secret mounted, no environment from a
Secret or a ConfigMap, and the restricted Pod Security level. It reads that
shape from the ConfigMap `crewlet-box-shape` the operator writes in the
Company's namespace before it grants the engine anything there, and leaves a
namespace without one alone. It refuses the two system priority classes and
pins no other: where a box pod naming a high priority class could preempt
other workloads, pinning priority is an admission rule of the platform's
own. Since the engine's token creates and deletes pods in its namespace,
give each Company that runs box pods a namespace of its own with nothing else
in it
([ADR-0016](../../adr/0016-run-box-pods-in-the-companys-own-namespace.md)).
Nothing else is installed for it; the cluster provides:

- the RuntimeClass the class names, a sandboxed runtime such as gVisor, and
  nodes that run it. Where its `scheduling` adds tolerations, list them in
  `spec.boxPods.tolerations` too: the box pods policy admits only the
  class's;
- a box image, by digest: by default the box base image the operator
  publishes with each build, `ghcr.io/crewlet/crewlet-operator/box`, which has
  Node.js and npm and no harness, so a harness is installed in each box as it
  starts or baked into an image built from it
  ([The box base image](../reference/box-pods.md#the-box-base-image)). An
  image of your own holds `sh`, `cat`, `dd`, `wc`, `mv`,
  `mkdir`, `rm`, `sleep`, `stat` (GNU coreutils' or BusyBox's) and the
  seats' harnesses and runs as user 10001: the engine runs every command in
  it over `pods/exec`, so nothing of Crewlet goes in it;
- a CNI that enforces NetworkPolicy, and the cluster's pod, Service and node
  networks for the class's `networkPolicy.egress.exceptCIDRs`, which a box
  never reaches;
- the API server's endpoints, for `boxPods.apiServer`:

```bash
kubectl get endpointslices -n default -l kubernetes.io/service-name=kubernetes \
  -o jsonpath='{.items[*].endpoints[*].addresses[*]}{" port "}{.items[0].ports[0].port}{"\n"}'
```

Without these rights, such a class's Companies report `RuntimeReady=False`
and `BoxesOpen=False` with `BoxEngineNotBound`, and their engines are held
as they are. Keep them while any Company of such a class exists: without
them the operator can neither withdraw a grant nor remove a deleted
Company's box pods, and keeps the Company, reporting `BoxesOpen=False` with
`BoxPodsNotWithdrawn`, until they are back.

## Install

```bash
helm install crewlet-operator oci://ghcr.io/crewlet/charts/crewlet-operator \
  --version <version> \
  --namespace crewlet-operator-system --create-namespace
```

Until the first release is published, or to run a fix that has merged since
the last, install a build of `main`: every push to `main` publishes the chart
at `0.0.0-main.sha-<sha>`, deploying the image `sha-<sha>`, both tested,
scanned and signed as a release is, with no compatibility promise between
builds ([Builds of main](../../RELEASING.md#builds-of-main)). `<sha>` is the
first 12 hex digits of a commit of `main`:

```bash
helm install crewlet-operator oci://ghcr.io/crewlet/charts/crewlet-operator \
  --version 0.0.0-main.sha-<sha> \
  --namespace crewlet-operator-system --create-namespace
```

The chart installs the CRDs and keeps them on uninstall (`crd.keep`), since
deleting a CRD deletes every company declared with it.

### Engine image

Each EngineClass names the engine image its companies run
(`spec.engine.image`). Every model a seat runs on is a harness the engine
starts in its own container, and Crewlet's image ships none, so the image a
class names to run working seats is one built from the engine's with the
harness its companies' providers drive
([The image needs the harness](harnesses.md#the-image-needs-the-harness)). The
operator is tested against Crewlet's `main`, as
Crewlet publishes it at `ghcr.io/crewlet/crewlet:main`: every test suite runs
that image, or the Crewlet commit it was built from, so the operator writes
the data pod's `crewlet.yaml` in the settings of the engine `main` runs, and
an engine refuses at start a setting it does not know. Crewlet builds the
image after a push to its `main`, for the newest commit (a merge that starts
no build, such as a Dependabot bump, waits for the next push), for
linux/amd64 and linux/arm64, labels it with the commit
(`org.opencontainers.image.revision`) and signs it from its workflow.

**With a release of the operator**, run the engine the release was tested
against. Each release copies the image its tests ran into
`ghcr.io/crewlet/crewlet-operator/engine`, under the release's version, and
signs the copy from its own workflow, as it signs the operator's image, once
every image the release publishes has passed a vulnerability scan of each
platform, by the digest it is published at (no HIGH or CRITICAL finding that
has a fix); the
release's notes name it by tag and
digest, with the Crewlet commit it was built from:

```bash
cosign verify ghcr.io/crewlet/crewlet-operator/engine:v0.2.0 \
  --certificate-identity-regexp '^https://github.com/crewlet/crewlet-operator/\.github/workflows/publish\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

```yaml
spec:
  engine:
    image: ghcr.io/crewlet/crewlet-operator/engine:v0.2.0
```

Move the engine after you move the operator, to the engine of the release
you moved to, class by class if you like: a release also runs the engine of
the release before it ([Upgrading](#upgrading)). Its tag is a semantic
version, so the operator orders it: once a
company has run one release's engine, a class that names an older release's
is refused with `DowngradeRefused`, since the engine migrates its data
forward only ([Changes, versions and
suspension](../concepts/runtime.md#changes-versions-and-suspension)).

**With a build of main**, run the engine it was tested against, which the
build keeps the same way under its own tag and signs from `publish.yml` at
`refs/heads/main`:

```bash
cosign verify ghcr.io/crewlet/crewlet-operator/engine:sha-<sha> \
  --certificate-identity 'https://github.com/crewlet/crewlet-operator/.github/workflows/publish.yml@refs/heads/main' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

```yaml
spec:
  engine:
    image: ghcr.io/crewlet/crewlet-operator/engine:sha-<sha>
```

Move the engine when you move the operator, to the engine of the build you
moved to. A `sha-` tag is no semantic version, so the operator cannot order
it and `DowngradeRefused` never protects a class that names one: never point
such a class at an older build's engine than its companies have run.

**With an operator you built from a commit of this repository**, run Crewlet's
`main` image, which that commit's CI tested on the day it ran. Check its
signature with cosign 3, or with cosign 2 and `--new-bundle-format`, since
Crewlet signs it in cosign 3's bundle format. `main` moves at a push and is
signed a moment later, so a check right after a push can fail until the
signature lands; try again a minute later.

```bash
cosign verify ghcr.io/crewlet/crewlet:main \
  --certificate-identity 'https://github.com/crewlet/crewlet/.github/workflows/main-image.yml@refs/heads/main' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

`main` is a tag that moves, and GHCR deletes the image it named once `main`
has moved on and that image is an hour old, which is usually minutes after
the next push to Crewlet's `main`
([Images from main](https://github.com/crewlet/crewlet/blob/main/RELEASING.md#images-from-main)),
so no digest of it can be pinned for long. To try the operator out, name the
tag, as the [Quickstart](../getting-started.md) does. For anything longer,
copy the image into a registry of your own while it is still `main`, both
platforms with it, and name the copy by digest. `docker buildx imagetools
create` copies the image index as it is, so the copy has the digest you
verified. It does not copy Crewlet's signature, which stays in GHCR with the
original and goes when GHCR deletes it, so verify the image before you copy
it, as here:

```bash
digest="$(docker buildx imagetools inspect ghcr.io/crewlet/crewlet:main --format '{{.Manifest.Digest}}')"
cosign verify "ghcr.io/crewlet/crewlet@$digest" \
  --certificate-identity 'https://github.com/crewlet/crewlet/.github/workflows/main-image.yml@refs/heads/main' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
commit="$(docker buildx imagetools inspect "ghcr.io/crewlet/crewlet@$digest" \
  --format '{{index (index .Image "linux/amd64").Config.Labels "org.opencontainers.image.revision"}}')"
docker buildx imagetools create --tag "<your registry>/crewlet:$commit" "ghcr.io/crewlet/crewlet@$digest"
```

and in the class:

```yaml
spec:
  engine:
    image: <your registry>/crewlet@sha256:<digest>   # crewlet <commit>
```

Move the engine when you move the operator: an operator built from a commit
of this repository was tested against the `main` of the day its CI ran,
which the CI jobs' logs name (the `Crewlet engine:` lines). An image named by
digest, by `main` or by a commit is no semantic version, so the operator
cannot tell an older Crewlet commit from a newer one, and `DowngradeRefused`
never protects a class that names one: never point such a class at an older
commit than its companies have run. To go back, restore the data volume from
a backup taken before the newer engine first ran on it.

## Values worth setting

Object names below are those of a release named `crewlet-operator`; the
chart prefixes them with the release's name otherwise.

Every value is described in the chart's
[`values.yaml`](../../dist/chart/values.yaml). These are the ones a production
install decides on:

| Value | Default | Why |
|---|---|---|
| `manager.replicas` | `2` | One replica reconciles and holds a Lease; the other takes over when it goes, after at most the lease duration. The manager elects a leader by default; never pass `--leader-elect=false` in `manager.args` with more than one replica. The replicas prefer separate nodes (`manager.affinity`). |
| `manager.resources` | 50m CPU and 128Mi requested, 512Mi memory limit | The manager caches every Company, its objects and its StatefulSet; raise the memory for thousands of companies. The engines are pods of their own, sized by their EngineClass. |
| `metrics.enabled`, `metrics.secure` | `true`, `true` | Metrics on `:8443` over HTTPS, every request authenticated and authorised against the Kubernetes API. A scraper needs the ClusterRole `crewlet-operator-metrics-reader`. |
| `prometheus.enabled` | `false` | A ServiceMonitor, for the Prometheus Operator. `certManager.enabled` makes it verify the endpoint's certificate from a Secret you issue. |
| `rbac.helpers.enabled` | `false` | Per-kind admin, editor and viewer ClusterRoles, to grant on one kind at a time. |
| `tenantProvisioner.enabled`, `.subjects` | `false`, `[]` | The ClusterRole for a control plane that provisions tenants, and whom to bind it to; see below. |

### Who may write crewlet.ai objects

Two ClusterRoles are always installed and aggregated into Kubernetes' own
roles, so that people work with crewlet.ai objects with the roles they
already have:

| ClusterRole | Aggregated into | Grants |
|---|---|---|
| `crewlet-operator-crewlet-edit` | `admin`, `edit` | Every namespaced crewlet.ai kind: create, update, patch, delete |
| `crewlet-operator-crewlet-view` | `admin`, `edit`, `view` | Every namespaced crewlet.ai kind and its status: get, list, watch |

So whoever may edit a namespace may run a company in it, with the same
limits on what it costs that the namespace's other workloads have
(ResourceQuotas apply to the engine's pod and volume). EngineClasses are not
in either role: they are the platform's, written by its administrators.
Whoever may write a Company may name any class, and the class brings what it
references with it: the platform's model keys, telemetry headers and env
values, the workload identity on the engine's ServiceAccount, and its
scheduling onto the platform's nodes. A class that carries any of that should
admit only the namespaces it is for, with `spec.allowedNamespaces`, a
namespace label selector; a Company elsewhere reports `Accepted=False
ClassNotAllowed`. Select by a label only the platform can set: a namespace's
editors cannot change its labels, since Namespaces are cluster-scoped.

> **Caution: writing EngineClasses is as good as reading any Secret in the
> cluster.** A class may reference a Secret in any namespace (model keys,
> telemetry headers, env values), and the operator copies it into each of its
> companies' namespaces or engines, where the class's author can read it
> through a Company of their own. Grant the `engineclass-editor-role` helper
> only to whoever may read every Secret.

### A tenant provisioner

A platform that hosts tenants usually has a control plane that creates each
tenant's namespace, its crewlet.ai objects and the Secrets they reference
([Hosting many tenants on the operator](multi-tenancy.md)). The chart has
roles for it, off by default:

```yaml
tenantProvisioner:
  enabled: true
  subjects:
    - kind: ServiceAccount
      name: control-plane
      namespace: platform
  namespaceLabels:
    tenant: crewlet.ai/tenant
    required:
      pod-security.kubernetes.io/enforce: restricted
    protectedPrefixes:
      - pod-security.kubernetes.io/
      - crewlet.ai/
      - app.kubernetes.io/
```

The `crewlet-operator-tenant-provisioner` ClusterRole, bound to `subjects`,
lets the control plane create namespaces, bind the
`crewlet-operator-tenant-access` ClusterRole in them, and read the crewlet.ai
objects and EngineClasses. It holds no Secret access of its own: the
tenant-access role, once bound in a tenant's namespace, grants Secrets and
the crewlet.ai kinds there. A role that could write Secrets or relabel
namespaces everywhere would be as good as cluster-admin, so the chart also
installs a ValidatingAdmissionPolicy that holds the `subjects`, and no one
else, to this:

- a namespace is created with the tenant label and, under the protected
  prefixes, exactly the `required` labels;
- only namespaces with the tenant label are changed or deleted, the tenant
  label is never removed, and labels under the protected prefixes, the
  tenant label apart, are never set, changed or removed;
- RoleBindings are made only in tenants' namespaces, and only to the
  tenant-access role;
- Secrets are written only in tenants' namespaces, and never as
  `kubernetes.io/service-account-token`, whose token the API server would
  fill in for any ServiceAccount.

`crewlet.ai/` and `app.kubernetes.io/` are the operator's and Kubernetes'
own prefixes. Add the prefix of any namespace label that grants something (a Gateway's
`allowedRoutes` selector, an EngineClass's `allowedNamespaces`) to
`protectedPrefixes` when the control plane is not the one to set it.
`subjects` is required when the provisioner is enabled, since the policy
matches by them.

### Not supported

The operator is cluster-scoped: it reads the cluster-scoped EngineClasses and
runs companies in every namespace, so it cannot run with a namespaced Role.
The chart refuses `rbac.namespaced`. To keep tenants apart, give each its own
namespace and isolate the engines with the class's network policy.

## Upgrading

A release supports two minors of Kubernetes and two of the engine: its own
engine and the previous release's
([ADR-0017](../../adr/0017-support-two-minors-of-kubernetes-and-the-engine-and-upgrade-one-at-a-time.md)).
Upgrade one minor at a time, in this order, and skip none:

1. **The operator**, to the next release. It runs the engines already
   deployed, now one minor older than its own, and the cluster's Kubernetes
   minor, now the older of the two it supports.
2. **The engines**, class by class: set each EngineClass's
   `spec.engine.image` to the new release's engine (or a Company's
   `spec.runtime.version`, where its class allows it). Each data pod restarts
   on the new image with a `crewlet.yaml` rendered for it ([The data pod's
   `crewlet.yaml`](../concepts/company-document.md#the-data-pods-crewletyaml)).
   Once a pod runs ready on it, an older engine is refused for that company
   (`DowngradeRefused`): to go back, restore the data volume from a backup.
3. **The cluster**, to the next Kubernetes minor, while the operator
   supports both.

An engine two releases older than the operator, or a cluster outside the two
minors a release names, is not supported: finish moving every class before
the next operator upgrade.

## See also

- [Quickstart](../getting-started.md) — the same on a laptop, from source
- [Exposure and Network Policy](exposure.md) — routes and the isolation around each engine
- [Hosting Many Tenants on the Operator](multi-tenancy.md) — the tenant provisioner role in use
