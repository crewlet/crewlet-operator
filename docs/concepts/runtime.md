# How a Company's Engine Runs

For every accepted Company the operator runs one Crewlet engine: a data pod
holding its estate, and the seat pools it declares, where its class allows
them.

The data pod is a StatefulSet with one replica, which holds the estate,
serves the engine's API, runs the background workers and runs the seats
placed on it; when the Company declares seat pools and its class allows them,
StatefulSets of stateless seat pods run the other seats. This page describes
what the operator creates for it, how it is reached, how it changes, and what
happens when the Company is suspended or deleted.

An engine starts unconfigured, and its pod is not ready until the config
reconciler has applied the company document: [How the document is
applied](applying.md) describes that half.

---

## What the operator creates

Every object is in the Company's namespace, named after the Company, labelled
`app.kubernetes.io/*` and `crewlet.ai/company: <name>`, and owned by the
Company, so it is deleted with it. The operator creates no namespace: the
engine runs where the Company is, in a namespace the platform made for it
([One namespace per tenant](../guides/multi-tenancy.md#one-namespace-per-tenant)).
For a Company `nimbus`:

```mermaid
flowchart LR
    C["<b>Company</b> nimbus"]
    subgraph sec["Secrets"]
        KR["nimbus-keyring"]
        TOK["nimbus-api-tokens"]
        ACC["nimbus-api-access"]
        OP["nimbus-operate"]
        BS["nimbus-bootstrap"]
        SYNC["nimbus-secret-sync"]
    end
    subgraph data["The data pod"]
        SA["<b>ServiceAccount</b><br/>nimbus-engine"]
        STS["<b>StatefulSet</b><br/>nimbus-data"]
        POD[("<b>nimbus-data-0</b><br/>data-nimbus-data-0")]
    end
    subgraph reach["How it is reached"]
        SVC["<b>Service</b> nimbus-engine<br/><i>http 8080 · public 8081 · artifacts 8082</i>"]
        HL["<b>Service</b> nimbus-data<br/><i>headless</i>"]
        RT["<b>HTTPRoute or Ingress</b><br/>nimbus-webhooks · nimbus-api"]
        MX["<b>Service</b> nimbus-mail<br/><i>a load balancer, 25 to 2525</i>"]
        NP["<b>NetworkPolicy</b><br/>nimbus-engine · nimbus-broker"]
    end
    subgraph pools["Seat pools, when declared"]
        PSTS["<b>StatefulSet</b> per pool<br/><i>or per PerSeat seat</i>"]
        PBS["<b>Secret</b> per pool<br/><i>its crewlet.yaml</i>"]
        SSVC["<b>Service</b> nimbus-seats<br/><i>headless</i>"]
        PDB["<b>PodDisruptionBudget</b>"]
        SNP["<b>NetworkPolicy</b> nimbus-seats"]
    end
    C --> sec
    C --> data
    C --> reach
    C --> pools
    STS --> POD
    BS -.->|"crewlet.yaml, mounted"| POD
    RT --> SVC --> POD
    MX -->|"where the class offers email"| POD
```

| Object | What it is |
|---|---|
| Secret `nimbus-keyring` | The keys that open the company's own, under which the engine seals everything it stores: one key per keyring key, named by the key's id (`key-1`), holding base64 of 32 random bytes, the form `crewlet secrets keygen` prints. The annotation `crewlet.ai/active-key-id` names the active one, which the pods show each other as they join. Generated once and never rewritten. Under a class keeping keyrings in Vault, each value is the key's Vault transit ciphertext instead ([A keyring kept in Vault](#a-keyring-kept-in-vault)). |
| Secret `nimbus-api-tokens` | Bearer tokens for the engine's API: `operator` (the operator's own, never handed out) and, unless the class's `accessToken` is `None`, `access` (for the company's consumers). A token is generated once and never rewritten; the `access` token is added when the class publishes one and removed when it publishes none. Where the class's `accessToken` is `None` it is not here: see [A class that publishes no access token](#a-class-that-publishes-no-access-token). |
| Secret `nimbus-api-access` | For consumers: the `access` token under `token` and the API's in-cluster URL under `url`. `status.apiAccessSecretRef` names it. Not written, and removed, where the class's `accessToken` is `None`. |
| Secret `nimbus-operate` | While the class sets `operate`: the credential that opens the engine's operate routes, under `credential`, which the data pod's `crewlet.yaml` holds the SHA-256 of. Generated once and never rewritten; see [The operate grant](#the-operate-grant). Where the class's `accessToken` is `None` it is not here: see [A class that publishes no access token](#a-class-that-publishes-no-access-token). |
| Secret `nimbus-bootstrap` | The data pod's `crewlet.yaml`, rendered as [What the engine is given](company-document.md#the-data-pods-crewletyaml) describes, rendered for the engine image the pods run, with the keyring, the API tokens (their SHA-256 alone on every engine that reads it), the object store's keys and the platform mail key in it; and the values the EngineClass takes from the platform's own Secrets for the engine's environment (the telemetry headers, `podTemplate.spec.env` values from Secrets), under `otlpHeaders` and `env.<NAME>`. |
| Secret `nimbus-secret-sync` | What the config reconciler last pushed into the engine's secret store: a keyed fingerprint of each value, never the value, by which it decides what to push or remove next ([Applying the document](applying.md)). |
| ServiceAccount `nimbus-engine` | The engine's identity, carrying the class's `serviceAccount.annotations` for a workload identity. Its token is never mounted: the engine does not call the Kubernetes API. |
| StatefulSet `nimbus-data` | The data pod. |
| Service `nimbus-engine` | ClusterIP routing to ready data pods, with three ports: `http` (8080), the engine's API, dashboard and probes, which `status.endpoints.api` and the API's route point at; `public` (8081), the engine's public listener, which the webhooks' route points at; and `artifacts` (8082), the artifact listener, which the artifacts' route points at. It carries the class's `service.annotations`, for a load balancer controller that reads a backend's health check there ([Load balancer health checks](../guides/exposure.md#load-balancer-health-checks)). |
| Service `nimbus-data` | Headless, the StatefulSet's governing Service, publishing each data pod's address before it is ready. |
| Service `nimbus-mail` | While the class offers email (`spec.email`), whether the company's is on or off: the load balancer by which other mail servers reach the engine's, port 25 to 2525 of the data pod, with `externalTrafficPolicy: Local` so that the engine reads each writer's address. `status.email` gives its address ([Offering Email to Companies](../guides/offering-email.md)). |
| HTTPRoute or Ingress `nimbus-webhooks`, `nimbus-api`, `nimbus-artifacts` | The routes the class asks for; see [Exposure](#exposure). |
| NetworkPolicy `nimbus-engine` | With the class's `networkPolicy.mode: Isolated`; see [Network policy](#network-policy). |
| NetworkPolicy `nimbus-broker` | While the class's `seatPools.policy` is `Allowed`, whatever its `networkPolicy` says: who may reach the data pods' leaf listener; see [Network policy](#network-policy). |
| Secret `nimbus-bootstrap-<pool>-<hash>` | A seat pool's `crewlet.yaml` ([A seat pod's `crewlet.yaml`](company-document.md#a-seat-pods-crewletyaml)), with the class's environment values as in `nimbus-bootstrap`. One per pool, a PerSeat pool's seats included. |
| StatefulSet `nimbus-seats-<pool>-<hash>`, `nimbus-seat-<handle>-<hash>` | A Shared pool's pods, and a PerSeat seat's own; see [Seat pools](#seat-pools). |
| Service `nimbus-seats` | Headless, with no port: the seat StatefulSets' governing Service. |
| PodDisruptionBudget `nimbus-seats-<pool>-<hash>`, `nimbus-seat-<handle>-<hash>` | `maxUnavailable: 1` for each Shared pool, and for each PerSeat seat with two pods. |
| NetworkPolicy `nimbus-seats` | While the company runs seat pods: no connection reaches one. |

The operator writes an object only if it does not exist or the Company
controls it. An object of one of these names that someone else created (a
namespace's own `nimbus-engine` Service, a default-deny policy that happens to
share the name) is left alone: the operator would otherwise rewrite it and,
through the owner reference it adds, have the garbage collector delete it with
the Company. The Company reports `RuntimeReady=False` (`Exposed=False` for a
route, `EmailExposed=False` for `nimbus-mail`), reason `NameConflict`, naming the object; rename or delete it, or give
the Company another name. Objects an earlier Company of the same name left
behind are taken over.

The keyring and the tokens are the only objects the operator generates rather
than derives. If a Secret of that name already exists it is used as it is: one
that no object controls is adopted (a [Retain](#deletion) deletion of an
earlier Company of the same name leaves its keyring behind), and one another
controller owns, such as an ExternalSecret, is left to it. That is how a
platform supplies the keyring from its own secret store instead.

Two cases are refused rather than guessed at:

- A keyring Secret that disappears while the company's data StatefulSet or
  data volume claims exist is not generated again: the pods would roll onto
  keys that cannot open the company's own, which the secret store and the
  configuration revisions on the volume are under. The operator holds the pod
  back with
  `RuntimeReady=False`, reason `KeyringMissing`, until the Secret is restored
  from a backup (with its `crewlet.ai/active-key-id` annotation), or until
  the claims are deleted, which discards the data; it then generates a new
  keyring. Back the keyring Secret up with the volumes.
- A keyring or tokens Secret that an earlier Company of the same name still
  controls (one deleted with `deletionPolicy: Delete` moments ago, whose
  objects the garbage collector has not removed yet) is not used: it is about
  to be deleted. The pod waits, with `RuntimeReady=False`, reason
  `PreviousCompanyObjects`, and starts once the Secret is gone. The objects
  the operator writes whole (Services, the API access Secret, routes) are
  simply taken over from the earlier Company.

### A keyring kept in Vault

An EngineClass with `spec.keyring.source: Vault` keeps each company's
keyring only as HashiCorp Vault transit ciphertext, wrapped under a Vault
transit key per company, so no Secret, file or etcd record in the cluster
holds a key, and only the engine's memory does
([Keeping the keyring in Vault](https://github.com/crewlet/crewlet/blob/main/docs/concepts/secret-store.md#keeping-the-keyring-in-vault)).

```yaml
spec:
  keyring:
    source: Vault
    vault:
      address: https://vault.example.com:8200
      caBundle: |
        -----BEGIN CERTIFICATE-----
        ...
      authMount: cell-a                       # JWT or Kubernetes auth, without auth/
      engineRole: "{{namespace}}.{{name}}-engine"
      operatorRole: "{{namespace}}.{{name}}-operator"
      transitKey: "{{namespace}}.{{name}}"    # transitMount defaults to transit
```

- **Names.** `engineRole` and `transitKey` must contain `{{uid}}`, or
  `{{name}}` and `{{namespace}}` joined by a `.`, so that no two companies
  share a role or a key. Prefer `{{namespace}}.{{name}}`: `{{uid}}` changes
  when a Company deleted with `deletionPolicy: Retain` is created again under
  its name, and a key or role named by it is then another one, so the
  retained `<company>-keyring`, wrapped under the old key, no longer opens.
  Expanded, each name is at most 255 characters, Crewlet's bound; a Company
  whose names come to more is held with `RuntimeReady=False`, reason
  `KeyringNamesRefused`, naming the field, and nothing is asked of Vault.

- **The operator never holds a key.** For a new company it logs in as
  `operatorRole` with its own projected service account token (audience
  `vault`, the manager's `--vault-token-file`) and asks
  `transit/datakey/wrapped/<transitKey>` for a 256-bit data key: Vault returns
  ciphertext alone, which the operator writes to `<company>-keyring` as it
  writes a generated key, with the same `crewlet.ai/active-key-id` annotation
  and the same rule that it is generated once and never rewritten. That role
  needs `update` on `<transitMount>/datakey/wrapped/<transitKey>` and never
  decrypt.
- **The engine unwraps it at start.** The bootstrap Secret carries
  `secrets.vault` in place of the keys, and each wrapped entry and the CA
  bundle as files beside `crewlet.yaml` (`/etc/crewlet/keyring/<id>`,
  `/etc/crewlet/vault-ca.crt`), so a new entry rolls the pods. Every engine
  pod gets a projected token of its service account, `<company>-engine`, with
  audience `vault` and a 10-minute lifetime, at `/var/run/secrets/vault/token`.
  `engineRole` binds that service account,
  `system:serviceaccount:<engine namespace>:<company>-engine`, and needs
  `update` on `<transitMount>/decrypt/<transitKey>` alone. The engine logs in
  once, decrypts each entry, drops its token and never calls Vault again.
- **What the engine's user can read.** For the pod's life the projected token
  and the wrapped entries stay readable by the user the engine runs as, so
  anything running as that user in the pod can log in as `engineRole` and
  decrypt them. That is no regression: under a `Secret` keyring the same user
  reads the keys in the clear from `crewlet.yaml`, with the same file mode. A
  short-lived token handed over once at start (an init container's) and then
  removed would close it, and is not built yet.
- **Vault down.** While Vault refuses or does not answer, a new company has
  no keyring: its pods are held with `RuntimeReady=False`, reason
  `KeyringUnavailable`, naming the role and mount (Vault's own words cut to
  512 characters), and the operator asks again after 5 seconds, twice as late
  each time up to 5 minutes, for each company on its own; each call to Vault
  is bounded at 10 seconds. A data key Vault answers with its plaintext, or
  with anything but a transit ciphertext, is refused the same way and nothing
  is written. A running engine is unaffected; a pod that restarts while Vault
  is down fails closed and restarts with the kubelet's backoff.
- **Never moved there.** A `<company>-keyring` holding keys in the clear under
  a Vault class is refused (`KeyringInvalid`): the operator never wraps an
  existing keyring. Rotating the transit key and rewrapping entries
  (`transit/rewrap`) are Vault's and the platform's; neither changes a key of
  the keyring.
- Under `networkPolicy` mode `Isolated`, name Vault, or the relay the engine
  reaches it through, in `networkPolicy.egress.to`.

---

## The data pod

| | The data pod |
|---|---|
| **Image** | The class's `engine.image`; with `engine.allowVersionOverride`, its tag replaced by the Company's `spec.runtime.version`. |
| **Command** | `crewlet engine -config /etc/crewlet/crewlet.yaml`: [the engine by itself](https://github.com/crewlet/crewlet/blob/main/docs/reference/cli.md#crewlet-engine), since the kubelet starts it again. The bootstrap Secret's `crewlet.yaml` is mounted read-only, readable by the engine's user alone (mode `0440`, group `fsGroup`). |
| **Storage** | One volume claim per pod (`data-nimbus-data-0`) at `/var/lib/crewlet`, from the class's `data.storage`: the store, the event stream (three quarters of the volume, [sized from the claim](company-document.md#the-data-pods-crewletyaml)), the store's native library cache (`TURSO_GO_CACHE_DIR`), so a restart does not extract it again, the copies the pod takes of itself ([Backups](#backups)), and the live output of each harness the engine runs on the pod, in the quarter the event stream leaves ([Harness output](#harness-output)). Beside it, the `scratch` `emptyDir`, of the class's `data.scratchSizeLimit` (10Gi unless set), on the node's disk, holding `/tmp` and `HOME`: what the processes the engine runs write off the data volume and outside a box, a seat's executor run's writes to `/tmp` or the engine's home and the executor sessions Crewlet keeps while each is uploaded among it. And the `sandboxes` `emptyDir` at `/var/lib/crewlet-sandboxes`, of the class's `data.sandboxSizeLimit` (20Gi unless set), on the node's disk: the boxes Crewlet makes on the pod for the seats' executor runs, one for each agent seat of the pod whose run is running and one for each run parked on a person's question, each holding the run's checkout, its harness's home and what it installs and builds. A pod that writes more to either is evicted; neither limit bounds the data volume ([Box storage](#box-storage)). |
| **Environment** | `CREWLET_NODE_ID`, the pod's name; on a [mail server](../guides/offering-email.md#what-the-operator-makes), `CREWLET_KUBERNETES_NODE`, its node; `HOME`; the OpenTelemetry variables when the class sets `telemetry`; then the class's `podTemplate.spec.env` and the Company's `runtime.env`, merged by name. No credential of the engine's own is an environment variable (see [What the engine is given](company-document.md#the-data-pods-crewletyaml)). All of it is the engine's: a stdio tool server the engine starts is handed only the part of it [Crewlet's allowlist](https://github.com/crewlet/crewlet/blob/main/docs/guides/tools-and-mcp.md#what-a-stdio-servers-environment-is) names, the proxy and TLS variables among it, a harness that part and the variables its Crewlet profile passes through, and a box Crewlet makes on the pod (a seat's executor run) that part alone ([Stdio and HTTP](../guides/tool-servers.md#stdio-and-http)). |
| **Ports** | 8080 (`http`), the API, the dashboard and the probes; 8081 (`public`), the public listener: the webhooks, the telemetry receiver, `/otlp/`, and the tool bridge, `/mcp/`, which a seat's box on the pod itself dials on loopback; 8082 (`artifacts`), the artifact listener, while the company has an artifact origin; and 7422 (`leaf`), the leaf listener seat pods join the event stream through, while the class's `seatPools.policy` is `Allowed`. The headless Service `nimbus-data` names 8080 and 7422; `nimbus-engine` names 8080, 8081 and 8082. A seat pod reads whether its leaf link is moving off that link's own socket, so nothing may terminate TCP on 7422: while the listener is open, the operator leaves 7422 out of a service mesh's inbound capture ([Out of a service mesh's capture](#out-of-a-service-meshs-capture)). |
| **Probes** | `/health` for startup and liveness, `/ready` for readiness. Startup allows at least the class's `data.startupSeconds`, counted from the container's start, or, unset, 2,243 seconds plus six seconds per GiB of the data volume. The first figure is every bound the engine puts on a data pod's boot, laid end to end, and no window is shorter: the API refuses a `startupSeconds` below it, and one an older floor admitted, which the API server keeps until the field is written again, gives way to it. Those bounds are its waits for its own broker and store, never for a peer. One of them grows with what the node holds and is left to the second figure, as the recovery is: the claim of each batch of a seat pod's events the node kept and could not settle, 15 s a batch. Each read of a state log's state counts at thirty seconds, and each read of a record at thirty seconds and the time its reply takes to be built and read, at most eleven seconds more for the largest record a log holds: the engine asks one again while the broker answers none, for that long and no longer, so a boot whose broker never answers ends by itself inside the window rather than waiting for the probe to restart it. The second is for what the engine waits out unbounded: it recovers what it holds on the volume before `/health` answers `200`, which takes longer the more it holds, and a pod restarted mid-recovery starts it again. What the company configures does not count: `/health` answers once the recovery is over, and only then does the engine read the company's secrets, start its tool servers and restore its harnesses' logins, while `/ready` answers `503` `starting` until it serves. Liveness allows a minute of failures before a restart, longer than the 45 seconds in which the engine's watchdog ends a wedged process itself. `/health` answers while the engine drains, so liveness never kills a pod finishing its turns. |
| **Stopping** | A five-second `preStop` sleep, so the endpoint is gone from the Services and Gateways before the engine drains, and the class's `data.terminationGracePeriodSeconds` for the drain and the stop after it: the turn segments the engine runs in its own process finish, waiting turns are handed back, and the engine's own stop follows, which on a pod that runs seats can take about 141 seconds, its sandbox coordinator's records among it. The default, 455 seconds, is a five-minute segment, the 150 seconds Crewlet asks for beside a pod's longest one, and the `preStop` sleep, which Kubernetes counts inside the grace ([Graceful shutdown](https://github.com/crewlet/crewlet/blob/main/docs/concepts/agent-runtime.md#graceful-shutdown)). A seat's executor run is detached from its turn and does not hold the drain: it ends with the pod, and its box with the pod's `sandboxes` volume, and Crewlet carries its round on in a fresh run once the pod is back ([When a Direct run's pod stops](#when-a-direct-runs-pod-stops)). |
| **Updates** | `RollingUpdate` with `maxUnavailable: 1`, `podManagementPolicy: Parallel`. |
| **Scheduling** | The class's `podTemplate`: labels, annotations (a service mesh's port exclusions [merged with the leaf port's](#out-of-a-service-meshs-capture)), node selector, tolerations, affinity, topology spread, runtime and priority class; and its `data.resources`. |

The pod runs under the `restricted` Pod Security Standard: as the image's
user (uid 10001, `runAsNonRoot`), with the `RuntimeDefault` seccomp profile,
no privilege escalation and every capability dropped. Its root filesystem is
read-only. The engine writes only to its data volume, its home, `/tmp` and
its sandboxes volume ([Box storage](#box-storage)). A stdio MCP server it
starts is handed the engine's `HOME` and writes to its home and `/tmp`,
which share the scratch `emptyDir` and its limit, and `HOME` is set
explicitly so an image built on another base still has a writable one. A
harness is handed a home, a `TMPDIR` and XDG directories of its seat's
own instead, under
`/var/lib/crewlet/llm-harness` on the data volume (`llm-harness-platform` for a
model the class provides). A seat's executor runs as its harness's own run in a
box: a process tree of the pod in a box on its sandboxes volume, as the
engine's user, with the pod's `PATH`, locale, `TERM`, `TZ`, TLS trust and
proxy variables and none of the rest of its environment. The sockets a harness the engine runs in the pod for a seat's
other phases reaches its seat's tools through are the engine's own, in a
directory it makes under its `TMPDIR`, open to its user alone; the operator
leaves `TMPDIR` unset, so that is `/tmp`, on a data pod and a seat pod alike
([Where a seat's executor runs](../guides/harnesses.md#where-a-seats-executor-runs)).

The pod template carries the annotation `crewlet.ai/bootstrap-hash`, the hash
of the bootstrap Secret's data, which rolls the pod when what it reads at
start changes: a token, a keyring key, the object store's keys, a platform
value, an address the engine is reached at (a Company's `dashboardBaseURL` or
`publicBaseURL`, the class's routes, a Gateway's listener turning HTTPS), or
the document itself. Kubernetes reads a Secret into an environment
variable, and the engine its `crewlet.yaml`, only when the container starts.
It hashes the values rather than naming the Secrets' versions, so a label or
an annotation written to a Secret restarts nothing. A Secret the Company's own
`runtime.env` references is read the same way, but the operator does not
watch it: restart the pod after changing one.

Where the class gives engine settings, the template also carries
`crewlet.ai/engine-settings-hash`, the hash of those the pod starts with: the
engine image judges others before a pod starts with them ([Changes, versions and
suspension](#changes-versions-and-suspension)).

### Out of a service mesh's capture

A seat pod dials two leaf links to a data pod's port 7422, the data link its
event stream rides and the lease link its leases ride, and nothing may
terminate TCP on either. Crewlet reads whether the data link is moving
off its own socket, what it has read and what the far end has
acknowledged, and refuses a seat for silence only once the link itself is
still ([Crewlet's satellite nodes guide](https://github.com/crewlet/crewlet/blob/main/docs/guides/satellite-nodes.md)).
A mesh's sidecar on either end ends the connection in its own proxy and
acknowledges what the far end has not taken, so the seat pod would read a
link stalled in the sidecar's buffer as moving, or one draining as still.
The operator renders both ends, so it leaves the port out of the capture of
Istio's and Linkerd's sidecars on every pod it renders, whether or not the
cluster runs a mesh:

| Pod | Istio | Linkerd |
|---|---|---|
| A data pod, while its leaf listener is open | `traffic.sidecar.istio.io/excludeInboundPorts` | `config.linkerd.io/skip-inbound-ports` |
| A seat pod | `traffic.sidecar.istio.io/excludeOutboundPorts` | `config.linkerd.io/skip-outbound-ports` |

A data pod whose class offers email leaves out two ports more, in the same
annotations: 2525 inbound, since a sidecar would hide the address of each writer
from the engine, and 25 outbound, since a mail server speaks first and a sidecar
waits for the side that connected.

Each annotation is a comma-separated list of ports, and a pod's own value
of one replaces what the mesh would otherwise read for it, so the operator
merges 7422 into the list the pod would carry without it rather than write
7422 alone:

- **The class's list.** One the class's `podTemplate.metadata.annotations`
  gives keeps its entries in their order, trimmed of white space and with
  the empty ones dropped, and 7422 follows them unless an entry already is
  `7422`: a class that sets
  `traffic.sidecar.istio.io/excludeOutboundPorts: " 5432 , 6379"` gives a
  seat pod `5432,6379,7422`. Only that spelling counts: Istio hands each
  entry to iptables as written, which reads `07422` as an octal number,
  another port, so `80,07422` becomes `80,07422,7422`. A duplicate excludes
  nothing more in either mesh, and nor does 7422 beside a Linkerd range that
  already covers it.
- **The namespace's list, for Linkerd.** Linkerd's proxy injector reads a
  skip list off the pod, else off the pod's namespace, else off its own
  installation. Where the class gives a Linkerd key no value (or an empty
  one), the operator merges 7422 into the value the Company's namespace
  annotation gives, so the namespace's ports stay skipped. Editing that
  annotation on the namespace rolls the company's engine pods, as editing
  the class's does. Istio reads these keys off the pod alone.
- **The mesh's installation's list.** What a mesh's installation excludes
  for every pod (Linkerd's `proxyInit.ignoreInboundPorts` and
  `ignoreOutboundPorts`, Istio's `global.proxy.excludeInboundPorts` and
  `excludeOutboundPorts`) is replaced on these pods too, and the operator
  cannot read it: list those ports in the class's
  `podTemplate.metadata.annotations` as well.

An entry that is no port, a Linkerd range such as `7000-8000` or a typo, is
kept as written. Each mesh judges its own keys' syntax when it admits the
pod, as it does without the operator, and the two differ: Linkerd reads
ranges, and Istio's injector refuses a pod whose list holds anything but
ports, which the StatefulSet's events then report as a failed create. The
class's annotations in the other direction (an inbound exclusion on a seat
pod, say) are its own, as written.

Istio applies `excludeInboundPorts` only while
`traffic.sidecar.istio.io/includeInboundPorts` is `*`, its default. A class
that sets that annotation to a list of ports captures only those, so leave
7422 out of it: listed there, the data pod's leaf listener is captured
whatever the exclusion says. The operator leaves the class's list as
written.

What follows from the exclusion:

- **No mutual TLS on the link.** The link crosses the network as it does in
  a cluster with no mesh: without the mesh's mutual TLS, admitted only on a
  key derived from the company's keyring, and only from the company's own
  seat pods ([Network policy](#network-policy)).
- **No mesh egress control on port 7422.** A seat pod's connections to port
  7422 leave its sidecar out, wherever they go, so a mesh's egress lockdown
  (Istio's `REGISTRY_ONLY`, an egress gateway, a Linkerd egress policy) does
  not hold them, and a seat pod runs code its tenant supplies. A
  NetworkPolicy still does: under the class's `networkPolicy.mode:
  Isolated` port 7422 reaches what every other port of a seat pod reaches
  ([Network policy](#network-policy)), and no further. A cluster that
  relies on its mesh alone for egress control has no control over a seat
  pod's port 7422.
- **The upgrade that adds the exclusion.** The annotations change both pod
  templates, so the first reconcile after an operator upgrade that adds them
  rolls the data pods and then the seat pods ([The seat pods follow the data
  pods](#the-seat-pods-follow-the-data-pods)). Where the leaf link ran
  through the sidecars until then, which needs a mesh that passed it with
  its mutual TLS on both ends, the data pod comes back with 7422 left out
  while the seat pods' sidecars still capture their dial: a sidecar that
  sends TLS to a listener that reads plain TCP is refused, so each seat pod
  turns unready (`broker_unlinked`) and restarts until the seat pods roll
  onto their new template, once the data pod is ready
  ([Seat pods do not run](../guides/troubleshooting.md#seat-pods-do-not-run)).
- **A policy that forbids the annotations.** A cluster policy that refuses a
  pod carrying a mesh's skip annotations (such as Kyverno's
  `prevent-linkerd-port-skipping`) refuses the engine pods, whether or not
  the cluster runs that mesh: exempt the company's namespace from it.

Other meshes that exclude by port (Consul's
`consul.hashicorp.com/transparent-proxy-exclude-inbound-ports` and
`-outbound-ports`, Kuma's `traffic.kuma.io/exclude-inbound-ports` and
`exclude-outbound-ports`) are not written by the operator: put 7422 in
both directions in the class's `podTemplate.metadata.annotations`, which
every engine pod carries. A mesh that captures a pod's traffic with no
exclusion by port, such as Istio's ambient mode, must leave the company's
engine pods out of it altogether: in ambient mode, the class's
`podTemplate.metadata.labels` can carry `istio.io/dataplane-mode: none`.

### Box storage

Every engine pod, a data pod and a seat pod alike, has a volume for the boxes
Crewlet makes on the pod itself: the seats' executor runs it places in its
`direct` cell, each a process tree of the pod with a directory of its own under
`/var/lib/crewlet-sandboxes` that holds the run's home, its checkout and
whatever it installs and builds, and, for an OpenCode run, one at a time on
the pod, the staging of a save of its session: the session's export and its
gzip. A seat runs up to its `spec.sandbox.maxConcurrentRuns` such runs at
once (two unless set; with `concurrency: Auto` and none set, as many as it takes on
and its pod has room for), and a run parked on a person's question does not hold
its place: the seat runs on, and its next run gets a box of its own. So a pod
holds a box for each run its agent seats have running, and one for each run
parked on a question, kept with its processes stopped, and their memory,
until the run resumes on its answer or its pause TTL expires: the Seat's
`spec.sandbox.pauseTTLSeconds`, else the Company's
`spec.sandbox.defaultPauseTTLSeconds` (30 minutes unless set), where 0
removes the box at once. A box is removed when its run is over, unless
Crewlet keeps it for its conversation's next turn (below).

- **A volume of its own.** Not the data volume, which is the company's
  estate, three quarters of it the event stream: a run that filled it would
  stop the store and the broker, and the company with them. Not `HOME`
  either, where Crewlet keeps its boxes by default: an engine pod's `HOME`
  is on its scratch volume, sized for what the engine's processes write
  outside a box.
- **An `emptyDir` on the node's disk.** A box's run is a process of the pod
  and ends with it. The volume keeps the box through a restart of the
  engine's container, so the run Crewlet relaunches for the round the
  restart cut short carries on in it, its working tree as the run left it,
  and goes with the pod, whose replacement has the round carried on in a
  fresh box, from what the run pushed ([When a Direct run's pod
  stops](#when-a-direct-runs-pod-stops)). A volume that outlived the pod
  would keep that working tree only by giving every engine pod, a seat pod
  too, a volume claim of its own; and a memory-backed volume would charge a
  checkout to the engine container's memory limit.
- **Bounded, not reserved.** The class's `data.sandboxSizeLimit`, for the
  data pods, and `seatPools.defaults.sandboxSizeLimit`, for every seat pod,
  cap it: 20Gi unless set, and at least 1Gi. The limits also set the
  company's `providers.sandbox.local.kept_boxes_max_bytes` (below), because
  Crewlet's free-space floor for the boxes it keeps reads the node's disk and
  cannot see an `emptyDir`'s size limit. A pod whose boxes write more is
  evicted by the kubelet, with every run and turn on it (on a data pod, the
  company's API too), and its StatefulSet starts it again on an empty
  volume. The limit takes nothing from the node until the boxes write it:
  the scheduler places the pod by the ephemeral-storage request in
  `data.resources` (`seatPools.defaults.resources`), and an
  ephemeral-storage limit there bounds the container's own writes and every
  `emptyDir` of the pod together, so a class that sets one gives it room for
  the boxes. Changing a limit rolls the pods it sizes.
- **And the boxes Crewlet keeps.** Crewlet keeps a settled box, stopped, for
  its conversation's next turn to continue in ([A conversation's next turn
  continues in the box its last turn
  left](https://github.com/crewlet/crewlet/blob/main/docs/concepts/code-sandbox.md#a-conversations-next-turn-continues-in-the-box-its-last-turn-left)),
  on this volume, within `providers.sandbox.local.kept_boxes_max_bytes`.
  Crewlet makes room for a new box by reading the node's disk, which an
  `emptyDir`'s limit is not, so the operator renders the budget from the
  limit: the limit less 5 GiB, the largest box Crewlet measured rounded up,
  for each run the pod's agent seats may hold at once (their
  `maxConcurrentRuns` together, every seat of the data pods or of a Shared
  pool counted on each of its pods), at most 16 TiB, and 0, keeping no box,
  below 5 GiB. It is 0 too where one of those seats has no such number
  (`concurrency: Auto` with no `maxConcurrentRuns`), since no limit is then sure to
  hold its runs: set one to keep boxes. Crewlet holds every node to one budget, so the document
  carries the least of the company's engine pods that run a seat. With both
  limits unset and every seat on the data pods, one seat keeps 10 GiB and two
  keep none: raise the limit to keep boxes for more, and give the node's disk
  the room, since kept boxes fill their budget. It holds in an outage too,
  when a box past it cannot be sealed first. Only a budget nobody wrote is
  exceeded then. A run parked on a question holds its box inside the same
  budget, the engine evicting kept boxes to make room. A class with `boxPods`
  keeps no box.
- **The box, not the run.** The volume bounds what a run writes inside its
  box. Crewlet confines a seat's `Direct` run to nothing: it points the
  run's home and temporary directories (`TMPDIR`, `TMP`, `TEMP`,
  `CLAUDE_CODE_TMPDIR`) into the box, and a command that names a path
  outright writes where the path is. `/tmp` and the engine's home are on the
  pod's scratch volume, whose limit (`data.scratchSizeLimit`,
  `seatPools.defaults.scratchSizeLimit`, 10Gi unless set) evicts the pod as
  this one does, on a seat pod beside its scratch store. On a data pod a
  path under `/var/lib/crewlet` is the data volume, which no `emptyDir`
  limit bounds: a run that filled it would stop the store and the broker.
  Every other place an engine pod writes is bounded, so a run that writes
  without end is stopped at its own pod and never fills the node's disk.
- **And the sessions Crewlet keeps.** The scratch volume holds each executor
  run's session while Crewlet keeps it, unless the company turns that off
  (`turn_engine.conversation_session.enabled: false` in its
  `spec.engineConfig`): taken out of the run's box when the run is
  collected, the session waits in `/tmp`, sealed, until its upload to the
  object store is done. A run's session is saved as it works, too, and as
  its pod drains, and each save waits in `/tmp` the same way, four at most
  at once (Crewlet's [A running job's session, saved as it
  works](https://github.com/crewlet/crewlet/blob/main/docs/concepts/code-sandbox.md#a-running-jobs-session-saved-as-it-works)).
  Each is a sealed text of 48 MiB at most, and each large payload it
  keeps apart (a PDF or an image a run read) sealed beside it, 94 MiB at
  most together, beside the spool its scrub keeps the session in as it
  reads it, which it gives back as the seal writes, and Crewlet holds them
  all to one room of 481 MiB a pod, the four saves and one more session at
  their bound. It rebuilds the SQLite stores a session keeps (Antigravity
  CLI's, Grok Build's) there too, in a room of 800 MiB a pod (Crewlet's
  [Each launch's session,
  kept](https://github.com/crewlet/crewlet/blob/main/docs/concepts/code-sandbox.md#each-launchs-session-kept)),
  so the two rooms come to 1281 MiB: a run's last session that finds no room
  within a minute is not kept, and the turn's next launch continues its
  newest kept one and says why, `no_spool_room` ([A run did not continue its
  session](../guides/troubleshooting.md#a-run-did-not-continue-its-session);
  Crewlet's [A session's spools on its
  node](https://github.com/crewlet/crewlet/blob/main/docs/concepts/code-sandbox.md#a-sessions-spools-on-its-node)). A launch
  that continues a session streams it from the object store into its box,
  and spools none of it. A class's `scratchSizeLimit` holds those rooms above
  what its tool servers and runs write there: the 10Gi default with plenty
  to spare, and the 1425Mi minimum beside a seat pod's [copy of its
  log](https://github.com/crewlet/crewlet/blob/main/docs/guides/fleet.md#what-a-node-logged),
  64 MiB at most, and the files of a few small processes, not a tool server's
  packages. Neither counts the temporary database and
  sort spill a data pod's store writes in `/tmp` as it copies itself for a
  snapshot or a backup, which grow with the store: give a class whose data
  pods hold a large store room for them.

### Harness output

Every harness process the engine runs in its own container rather than in a
box (a seat's reviewer and side passes, a text
function, and the short commands around them, such as a version probe or a
login check) writes its standard output and error into files, never a pipe.
Crewlet makes each file in the call's own directory under the provider's
state directory, `/var/lib/crewlet/llm-harness` (`llm-harness-platform` for a
provider the class supplies), and unlinks it before the harness starts, so
nothing can open it by name and a crash leaves none behind. Each file is
given 32 MiB of room on its volume as its process starts, and a stream read to
its end is kept 32 MiB of room ahead of the reading: each running call takes
64 MiB as it starts and up to 128 MiB, for each of a provider's
`maxConcurrent` processes. A process handed or printing a credential writes
into memory instead (`memfd_create`), which the container's memory limit
counts ([A helper that outlives the
harness](https://github.com/crewlet/crewlet/blob/main/docs/concepts/llm-backends.md#a-helper-that-outlives-the-harness)).

Crewlet bounds these files, not the kubelet:

- **On a data pod** they are on the data volume, in the quarter of it the
  event stream leaves to the store and the rest.
- **On a seat pod** they are on its scratch volume, and
  `seatPools.defaults.scratchSizeLimit` does not count them: the kubelet
  measures an `emptyDir` by the files it finds in it, and these have no name.
  Neither does an ephemeral-storage limit in `seatPools.defaults.resources`.
  They take the node's disk beside what the limit counts, so give the node
  room for them above it.

A volume that cannot give a call its room refuses the call before its harness
starts, and one that cannot keep the room ahead of a stream ends the run; each
failure names the provider's state directory, and neither evicts the pod.

### When a Direct run's pod stops

A seat's `Direct` executor run is a process tree of the engine's container:
detached from the engine's process, but not from its container, and no drain
waits for it. A run cut short that way did not fail, and its turn is not
lost: Crewlet records the run as lost with its host, and the seat's turn
carries the round on, relaunching the executor for the same round. The new run
continues the lost run's own harness session where Crewlet kept one it can take
up — the session read off the box before its ending reclaims it, where the box
is still there — told that it was cut off, what it did through the seat's tools
that the session had not been answered, and that the session may end mid-call.
A run's session is saved as it works and as its pod drains, so where its
box went with its pod the new run continues the newest of those saves, told
that the run went on past it (Crewlet's [A running job's session, saved as it
works](https://github.com/crewlet/crewlet/blob/main/docs/concepts/code-sandbox.md#a-running-jobs-session-saved-as-it-works)).
Where no save reached a run whose box went with its pod, it left no session
to read, and an earlier run's holds none of what the lost one was told; so a
turn that has kept no session of its own continues, in a box of its own, the
session its
conversation's last turn left, where the turn's first launch was handed one:
told where this turn begins, that its box is new, and that a run before it was
cut off and where to look for what it left (Crewlet's [A conversation's next
turn continues its last turn's
session](https://github.com/crewlet/crewlet/blob/main/docs/concepts/code-sandbox.md#a-conversations-next-turn-continues-its-last-turns-session)).
A turn that was handed none, or that had kept a session of an earlier run,
and every run after a second loss in the round, starts a fresh harness
session, told the same of the run before it (Crewlet's [A relaunch continues
the turn's
session](https://github.com/crewlet/crewlet/blob/main/docs/concepts/code-sandbox.md#a-relaunch-continues-the-turns-session)).
Where the new run starts turns on whether the box is still on the pod's
`sandboxes` volume:

- **The engine's container restarts in its pod**, a liveness restart or the
  container killed for its memory: the `emptyDir` keeps the box. The engine
  finds the run's processes gone with the engine that watched them
  (`engine_restarted`), charges what the run spent from its box, and the new
  run carries on in that box, its working tree as the run left it, where the
  pod that holds the seat now is the one the box is on.
- **The pod is replaced**, by a rolling update, a drain, an eviction or the
  loss of its node: the pod that comes back under the same name starts on
  an empty volume. The engine finds the box gone (`box_gone`), and the new
  run starts in a fresh box, from whatever the lost one pushed to its branch.
  The new run continues the lost one's newest save there, taken as it
  worked or, where its pod drained, within 30 seconds of the drain's start,
  where one landed; a run with no save continues the session its
  conversation's last turn left where the turn has kept none of its own and was handed one, and a fresh harness session otherwise. What
  the lost run had not pushed is gone.
- **The pod does not come back** within the Company's
  `spec.sandbox.hostGraceSeconds` (15 minutes unless set), as when a
  seat pool is scaled down or removed: once another pod holds the seat, the
  fleet records the run lost (`launch_node_gone`), and that pod carries the
  round on in a box of its own. While none does, the run waits, and one whose
  own pod is back first is carried on there, as a replaced pod's is.

Either way, a harness still running its own passes after a turn that already
answered (Crewlet's [A harness's own passes after the
turn](https://github.com/crewlet/crewlet/blob/main/docs/concepts/code-sandbox.md#a-harnesss-own-passes-after-the-turn))
has them recorded lost with the box: what they would have saved is gone, and
the launch's spend is what its answer had spent.

A run that had finished and been read is not lost: Crewlet keeps what it came
to as it reads it, so the seat's turn goes on with that result whatever became
of the box or its pod while the turn waited, for a budget or a model's limit
say.

A pod need not stop for its runs to be lost. Only the pod a box is on can
read it back, and it reads the run's record off the coordination store first:
one that stays up but cannot read that record for
`spec.sandbox.hostGraceSeconds`, while the pod that holds the seat can,
leaves a box nothing reads. The pod that holds the seat records the run lost
(`launch_node_store_silent`, logged `sandbox_collect_lost_with_host`) and
carries the round on in a box of its own, from what the lost run pushed. A
store that the pod holding the seat cannot read either carries nothing on:
the run waits for it.

A box that runs its pod out of memory takes the engine with it unless the
node says otherwise. Crewlet raises every box process's `oom_score_adj` so
the kernel picks a box before the engine, but on cgroup v2 the kubelet sets
`memory.oom.group` on every container, so the kernel's kill of any process
in the engine's container takes every process in it, the engine's own: the
container restarts as above, with every run and turn on the pod. On a node
whose kubelet sets `singleProcessOOMKill: true` the kill stays with the one
process, and the box's run ends as a failed run while the engine carries
on; on any other, give the class's `data.resources`
(`seatPools.defaults.resources`) a memory limit with room for the engine,
every box its pod runs at once and the 3,048 MiB its session stores' rebuilds
share (Crewlet's [When the host runs out of
memory](https://github.com/crewlet/crewlet/blob/main/docs/guides/deployment.md#when-the-host-runs-out-of-memory)).

A round is carried on after two such losses at most: a third ends the
seat's turn, since a run that keeps taking its pod down, past its memory
limit say, takes every other run on that pod down with it each time.
Whatever the lost run did through the seat's tools did happen, and the run
that carries the round on is told to check before doing it again.

A run that waits for a person's answer has no process to lose, unless a meet
carried it on meanwhile (Crewlet's [A run that waits for a
person](https://github.com/crewlet/crewlet/blob/main/docs/concepts/meets.md#a-run-that-waits-for-a-person)).
Lost there, it carries no round on: it leaves the meet and waits for that
person again, its question still open.

### Voice dictation

The data pod transcribes what people dictate into the dashboard's composers
with the engine's own recognizer, in a child process of the engine, and
nothing to set up: audio never leaves the pod ([Crewlet's Voice Dictation
guide](https://github.com/crewlet/crewlet/blob/main/docs/guides/dictation.md)).
A seat pod serves no dictation.

- **The recognizer comes with the image.** The published engine image
  carries its library and model, so the pod downloads nothing and its
  read-only root filesystem is enough. An image built without them downloads
  them once, on the first dictation: the library (31 to 40 MB) into the
  native-library cache, `TURSO_GO_CACHE_DIR`, and the model (188 MB) beside
  the store, under `/var/lib/crewlet/store`, both on the data volume.
- **Allow about 400 MB more memory** in the class's `data.resources` where
  people dictate: the recognizer holds about 320 MB while loaded, plus 10 to
  20 MB per live dictation, and each takes about a fifth of a core. It loads
  on the first dictation and exits after ten idle minutes, handing the memory
  back.
- **The class's `spec.dictation` sets it** for every company of the class,
  rendered as the data pod's `dictation` ([The data pod's
  `crewlet.yaml`](company-document.md#the-data-pods-crewletyaml)). Each field
  left unset takes Crewlet's default, and the engine reads them only at
  start, so a change restarts each company's data pod.

| Field | Crewlet's | Unset |
|---|---|---|
| `enabled` | `dictation.enabled` | on; `false` serves no dictation |
| `recognizerDir` | `dictation.recognizer_dir` | the image's recognizer, else a download |
| `maxConcurrent` | `dictation.max_concurrent` | 4 live dictations per available core |
| `sessionSeconds` | `dictation.session_seconds` | 300, the longest dictation |
| `idleSeconds` | `dictation.idle_seconds` | 15 without audio ends a dictation |

`recognizerDir` names a directory written by `crewlet speech prepare -dir`,
which the engine only reads: a path in an image built from the engine's, or
a relative path, which is resolved against `/var/lib/crewlet/store` on the
data volume. The API holds each field to Crewlet's bounds, an `idleSeconds`
no longer than `sessionSeconds` (each read at its default when unset), and
`recognizerDir` to 4096 bytes.

### The modules on offer

A company's Integrations page offers modules from a signed list, the store,
which the data pod reads from a container registry over https
([Crewlet's Modules](https://github.com/crewlet/crewlet/blob/main/docs/getting-started/configuration.md#modules)).
The class's `spec.modules.store` names where, for every company of the class,
rendered as the data pod's `modules.store`:

| `store` | What is offered |
|---|---|
| unset | Crewlet's own list, `ghcr.io/crewlet/integrations/store` |
| an address, `registry.example.com/platform/modules` | your copy of it, which keeps its signature |
| `none` | no list: a module is installed by its address or as a file |

The engine reads it only at start, so a change restarts each company's data
pod. What a company installed is in its own document and in its object store,
and needs neither the list nor a registry.

---

## Seat pools

A Company's `spec.topology.seatPools` are stateless pods that run seats:
Crewlet with `node.roles: [seats]` alone, a scratch store deleted at every
start, joined to the data pods' event stream as a NATS leaf. The class's
`seatPools.policy` must be `Allowed`, with a `maxPods`; its `allowPerSeat`
and `maxPods` bound what a Company may run, and its
`seatPools.defaults.resources` what each seat pod may take. Where each seat runs is decided by its `Seat`'s
`spec.placement.pool` ([Placement](company-document.md#placement)).
[Choosing where seats run](../guides/topology.md) says when a company needs
pools, and which kind.

```mermaid
flowchart LR
    subgraph datapods["StatefulSet nimbus-data"]
        D0[("<b>nimbus-data-0</b><br/>estate · API 8080 · public 8081<br/>leaf listener 7422")]
    end
    subgraph general["StatefulSet nimbus-seats-general-c53f6a26"]
        G0["<b>seat pod</b><br/>any seat of the pool"]
        G1["<b>seat pod</b><br/>any seat of the pool"]
    end
    subgraph cy["StatefulSet nimbus-seat-cy-8ae373fd"]
        CY0["<b>seat pod</b><br/>cy alone"]
    end
    G0 -->|"NATS leaf, 7422"| D0
    G1 -->|"NATS leaf, 7422"| D0
    CY0 -->|"NATS leaf, 7422"| D0
```

| | Shared pool `general` | PerSeat pool, seat `cy` |
|---|---|---|
| StatefulSet | `nimbus-seats-general-c53f6a26` | `nimbus-seat-cy-8ae373fd`, one for each seat placed in the pool |
| Replicas | the pool's `replicas`, 0 to 100 | the pool's `replicas`, 1 or 2 (a warm standby) |
| Selector | `crewlet.ai/pool: general`, and no `crewlet.ai/seat` label | `crewlet.ai/seat: cy` |
| Environment | `CREWLET_NODE_ID`, the pod's name; `HOME`; `TURSO_GO_CACHE_DIR` on the scratch volume; the OpenTelemetry variables as on a data pod; the class's and the Company's variables, as on a data pod | the same, and `CREWLET_SEAT: cy` |
| Storage | one `emptyDir` at `/var/lib/crewlet`, of the class's `seatPools.defaults.scratchSizeLimit` (10Gi unless set), holding the scratch store, the store's native library, `/tmp` and `HOME`: the limit bounds what the processes the engine runs write too, a seat's executor run's writes to `/tmp` or the engine's home and the executor sessions Crewlet keeps of the pod's seats among it, but not the live output of the harnesses it runs, which the volume holds beside what the limit counts ([Harness output](#harness-output)); and the `sandboxes` `emptyDir` at `/var/lib/crewlet-sandboxes`, of the class's `seatPools.defaults.sandboxSizeLimit` (20Gi unless set), for the boxes of the pod's seats, as on a data pod ([Box storage](#box-storage)) | the same |
| Stopping | the pool's `terminationGracePeriodSeconds`, else the class's default, else 450 seconds, a five-minute segment and the 150 seconds Crewlet asks for beside a pod's longest one: the turn segments the engine runs in its own process finish, waiting turns are handed back, and the seats are released with their mailboxes for another pod to claim, and the engine's own stop follows, which can take about 145 seconds, its sandbox coordinator's records among it. Beside the wait for turns, the drain saves the session of each `Direct` run whose session moved since its last save, for at most 30 seconds, which the grace holds wherever its segment is at least 30 seconds. A seat's executor run is not waited for: it ends with the pod, and its box with the pod's `sandboxes` volume, and Crewlet carries its round on in a fresh run once a pod of the same name is back, or, through the pod that holds the seat next, once the pod has been gone for the Company's `spec.sandbox.hostGraceSeconds` ([When a Direct run's pod stops](#when-a-direct-runs-pod-stops)) | the same |
| Port and probes | 8080, the probes, and the tool bridge and telemetry receiver of the pod's own `Direct` boxes, to loopback alone: `/health` for startup (1,703 seconds) and liveness, `/ready` for readiness; and the two leaf links it dials to the data pods' 7422, its data link and its lease link, left out of a service mesh's outbound capture ([Out of a service mesh's capture](#out-of-a-service-meshs-capture)) | the same |
| Updates | `RollingUpdate`, `maxUnavailable: 1`, `podManagementPolicy: Parallel`, `minReadySeconds: 10` | the same |
| Resources | the class's `seatPools.defaults.resources`: the class sizes every seat pod, as it sizes the data pods, and a Company chooses only how many its pools run, within `maxPods` | the same |

A seat pod runs as a data pod does, under the `restricted` Pod Security
Standard, as the engine's ServiceAccount with no token mounted, scheduled by
the class's `podTemplate`, and on the data pods' image: it never runs another
version than the data pods.

A seat pod binds **port 8080 for its probes and its own boxes**, and no
public listener. A node
without the `ingress` role serves `/health` and `/ready` on its `api.port`,
and, to a caller on the pod's own loopback alone, the tool bridge and the
telemetry receiver its seats' `Direct` boxes dial, which needs the port
bound on every interface, as the operator binds it; it refuses every other
route, and every other caller of those two, as an unknown one, with no API
token to accept. Nothing off the pod dials the port but the kubelet, which probes the pod from
its own node, and traffic from a pod's own node is not policed (Kubernetes
documents it as always allowed, and Calico and Cilium hold to that; see
[Network policy](#network-policy)): the seat pods' policy, which admits no
pod at all, leaves the probes alone. The headless Service that governs the
pods publishes no port.

The probes are the data pod's: `/health` answers while the process is alive,
through a drain, and liveness restarts it after a minute of failures, the
backstop for a process too wedged for the engine's own watchdog to end
(with code 75) within 45 seconds. Startup allows at least 1,703 seconds,
about 28 minutes: every bound the engine puts on a seat pod's boot, laid end
to end. Most of them wait on the data pod: a minute for the leaf link to
reach it and its JetStream to answer, five for the streams the seat pod uses,
a minute for the lease link to do the same, five more for the coordination
buckets and five for the company's own keys, and three for the files' bucket
on the event stream, or four and a half for the credentials and the probe of
an S3 bucket. The window counts the longer
of the two whatever the class says, since [a running company's files may move
to a bucket](../guides/troubleshooting.md#the-files-bucket-fills). Past any of
them the engine exits by itself (a seat pod that cannot reach a data pod at all
exits after the first minute), so the kubelet never ends a boot the engine
would finish. Nothing on it grows with what the company holds: the engine lists
the company's secrets after `/health` answers. `/ready` answers whether the pod
is **doing its work**, and is `503`, its JSON body naming the first reason in
`reason`, while it

- has not finished its boot (`starting`): it is building what the company
  configures, the company's secrets first, and while the secret store does
  not answer it logs `secret_store_unreadable` and asks again for as long as
  it runs;
- is stopping (`draining`);
- cannot reach the data pods' broker over its data path or its lease link
  (`broker_unlinked`);
- runs no company document yet (`unconfigured`);
- cannot apply the revision its peers run (`shed`, `stuck`);
- does not hold its presence lease, so the fleet does not count it
  (`no_presence`);
- was not admitted by its latest placement pass, every five seconds, to
  claim seats (`admission_withheld`): no data pod has answered yet that its
  copy of the company's records admits a seat, or the pod cannot serve the
  seats it holds.

A seat pod is ready, then, once it has joined the fleet and may claim seats,
and a rollout replaces the next pod only after that and
`minReadySeconds` (two placement passes, in which the pods already running
learn that it takes seats and begin to give it some of theirs).

A seat pod that is not ready may still hold seats: one its placement pass
does not admit keeps what it holds, and one that lost its link or its
presence keeps its leases until they lapse. Stopping it drains it, which
hands back what it holds.

The operator leaves a seat StatefulSet's rollout to the StatefulSet
controller. With the `MaxUnavailableStatefulSet` feature on, as it is by
default, a rolling update of a `Parallel` StatefulSet first replaces every
pod of an older template that is not available, all at once and past
`maxUnavailable`: one that is not ready, and one ready for less than
`minReadySeconds`. Then it replaces the available ones, highest ordinal
first, one at a time for a seat StatefulSet: the next once no pod of it is
unavailable. So a seat pod that only a new template would let join is
replaced as soon as that template lands. What it costs is that every seat
pod of the StatefulSet that is not available then, ready or not, stops at
once and hands back the seats it holds. A change that rolls the data pods
and the seat pods alike (an image, the keyring) gives the seat StatefulSets
their new template as soon as every data pod is ready again, so every seat
pod that has not rejoined the restarted data pods by then is replaced
together.

A seat pool's objects are named `<company>-seats-<pool>`,
`<company>-seat-<handle>` and `<company>-bootstrap-<pool>`, then a dash and
eight hexadecimal digits of a hash of the Company's name, the kind of object
and the pool or handle. The hash keeps a pool or a handle from spelling
another Company's fixed name in a shared namespace (a pool named `keyring`
of Company `a` would otherwise make `a-bootstrap-keyring`, Company
`a-bootstrap`'s keyring). Names are held to 52 characters, the most a
StatefulSet's pods' `controller-revision-hash` label leaves room for: a
longer one keeps its first 43 characters before the hash. Each Seat's
`status.placement.workload` names the StatefulSet that runs it.

### The seat pods follow the data pods

- **Start.** A seat StatefulSet is created, and a pool gains pods, only while
  every data pod is ready and runs the current template: a leaf that finds
  no data pod to join within a minute fails to start. Taking pods away
  never waits.
- **Rollout.** A change that rolls the data pods (an image, the keyring, the
  class's `seatPools.policy`) rolls them first. The seat StatefulSets keep
  their template, and their Secrets, until every data pod is ready on the
  new one, and then every seat StatefulSet takes its new template in the
  same reconcile. Meanwhile the Company reports `SeatsPlaced=False`, reason
  `RolloutBlocked`, naming each seat StatefulSet whose template differs from
  the one it would be given now, whatever differs in it. A change to a pool
  alone rolls its pods at once.
- **Suspension.** `spec.suspend` scales every seat StatefulSet to zero, and
  the data StatefulSet only once no seat pod is left: a stopping seat pod
  hands its last records to a data pod, the only kind that keeps them.
  Each seat StatefulSet records how many pods it ran
  (`crewlet.ai/suspended-replicas`). Resuming starts the data pods, and the
  seat pods once those are ready: as many as each pool's `replicas` asks,
  and for a StatefulSet kept only for the running revision, or frozen while
  the Company is refused `PoolCapacityExceeded`, as many as it ran.
- **A data pod outage.** Every seat pod turns unready (`broker_unlinked`,
  or `admission_withheld` while no data pod admits it), and the Company
  reports `SeatsPlaced=False`, `PoolEmpty`, for every pool. A seat pod that
  cannot reach the estate for more than a minute releases its seats, and one
  that restarts meanwhile crash-loops; with Kubernetes' back-off it may take
  up to about five minutes to rejoin after the data pod returns. Liveness
  does not restart a pod for the outage: `/health` answers while the process
  runs. One data pod is a single point of failure for the whole company.

### A pool removed while seats still run in it

The engine places a seat only on a pod whose labels match its pin, never
anywhere else, so a pod stopped while its seat is still pinned to it leaves
the seat held by nobody until another revision moves it. The config
reconciler records where the revision the engine runs pins its seats, in
`status.config.placement` ([What each object
reports](applying.md#what-each-object-reports)). A seat StatefulSet the
Company no longer asks for, because its pool was removed or its seat moved
elsewhere, keeps running, at the size it is, for as long as that record pins
a seat to it, and is deleted with its disruption budget and, once no
StatefulSet of the pool is left, the pool's Secret, as soon as a revision
that pins nothing to it runs. Meanwhile it still follows the data pods: it
takes their new image and keyring once they are ready on them, with the
grace period and turns its pool had when the operator last wrote it (the
annotation `crewlet.ai/seat-pool` records them), and the class's current
resources, since a pod restarted from an image or a keyring the data pods
have left would not join them. A document that cannot be applied therefore
keeps the pool running with the revision that needs it. A Seat still placed
in the removed pool does not hold the document: it is reported
(`ResolvedRefs=False`, `PoolNotFound`) and applied pinned where it runs
(`Applied=False`, `PlacementPending`, below), so the removed pool's
StatefulSet keeps running it as the operator last wrote it until the Seat
names a pool the Company declares. `SeatsPlaced` names the StatefulSets kept
that way.

A seat moved to another pool keeps running where it runs until a pod of its
new pool is ready: the config reconciler keeps it pinned where the revision
the engine runs pins it, reports `Applied=False`, reason `PlacementPending`,
on the Seat, and moves the pin with the first revision it writes once the
StatefulSet of the new pool (the seat's own, for a PerSeat pool) has a ready
pod. The old pods stay for as long as that revision pins the seat to them,
so the move is one release and one claim, a turn boundary apart, rather than
a seat held by nobody while the new pod is scheduled, pulled and started. A
pool that never gets a ready pod (one at `replicas: 0`) keeps the seat where
it is, and says so.

### What the class allows

| The class | What the operator runs |
|---|---|
| `seatPools.policy` is not `Allowed` | No new seat pod, and the Company's document is refused while it declares pools: `SeatsPlaced=False`, `SeatPoolsNotAllowed`. The engine keeps running its last revision, so the seat StatefulSets that revision pins seats to keep running, and the data pods keep their leaf listener open for them, until a revision that pins every seat to the data pods runs; then the seat pods go and the data pods roll to close the listener. A company with no seat pinned to a seat pod has its data pods rolled at once: changing the policy opens or closes the listener. |
| A Seat in a PerSeat pool without `allowPerSeat`, or one whose pods would pass `maxPods` | No pod for that seat; the Seat reports `Applied=False`. The PerSeat seats are admitted in one order: first those the running revision already runs in pods of their own, then the rest, each group oldest first (by creation, then by handle). The first seat whose pods would pass `maxPods` is refused, and so is every seat after it, so a seat moved into a full pool is refused rather than the one already running there. |
| `maxPods` that the Shared pools' replicas alone pass | Every seat StatefulSet keeps its size, and none is created: `SeatsPlaced=False`, `PoolCapacityExceeded`. Their pods still follow the data pods' image and keyring. |

A class's `seatPools.runtimeClassName` runs every seat pod under that
RuntimeClass, a sandboxed runtime such as gVisor, in place of
`podTemplate.spec.runtimeClassName`, which the data pods keep. The seat pods
run the seats' executor boxes, the tenant's code; the data pods hold the
company's stream and serve its API on the node's own runtime. The
RuntimeClass, and its runtime on the nodes the class schedules onto, are the
platform's to install. Seats not placed in a pool run on the data pods, under
their runtime, so a class that sandboxes its tenants' code places every agent
seat in a pool. A seat pod still holds the company's keyring, as every
engine pod does: running an executor in a pod of its own without it is
Crewlet's to offer.

### Disruptions

A Shared pool's StatefulSet, and a PerSeat seat's with two pods, has a
PodDisruptionBudget of `maxUnavailable: 1`, so a node drain takes one pod at
a time while the others keep the seats; a PerSeat seat with one pod has
nothing to keep and gets none. Pods that are not ready may always be
evicted (`unhealthyPodEvictionPolicy: AlwaysAllow`). Such a pod may still
hold seats, but an eviction drains it like any stop, which hands them
back, and a budget that counted it would hold up a node drain for as long
as the pod stays unready, for ever for one that cannot start. A seat that
moves from one running pod to another finishes the turn it is in first, then
does nothing until the new pod has started its tool servers and read its
memory back.

---

## Changes, versions and suspension

A change to the class or the Company that changes the pod (an image, the
resources, a toleration, the bootstrap document) rolls the data pod. The data
volume is the exception: a StatefulSet's volume claims cannot change, so a
class's `data.storage` applies to companies created after it changes, and an
existing company keeps its volume until its owner grows it.

The pods' `crewlet.yaml` is rendered for the engine image they run, so a
change of image that the engine reads more keys at changes the file in the
same roll ([Rendered for the engine it
runs](company-document.md#rendered-for-the-engine-it-runs)).

### Growing a company's data volume

A company's event stream is three quarters of its data volume, and the
engine refuses to boot on a stream smaller than what a fresh node reserves
([the class's floor](company-document.md)). A volume made under an older
floor, or before an engine that keeps more on its stream, can fall short, and
a company that keeps more than its volume holds needs room too. The operator
holds the pods of a company whose volume falls short as they are, with
`RuntimeReady=False`, reason `DataVolumeTooSmall`, naming the volume and its
claim, rather than roll them onto an engine that cannot reserve its state
logs; a pod whose image has already moved to such an engine restarts all the
same, and the condition says why. A new company made from a class stored
before the floor rose, which the API server lets keep a size it no longer
admits until the size itself is changed, has no claim yet: the condition
names the class instead, and setting the class's `data.storage.size` to at
least its floor (`14Gi`, or `11Gi` with the files in S3) clears it, since the
operator then creates the company's volume at that size. A company that has
its claim grows the claim, not the class:

1. The claim's StorageClass must allow it (`allowVolumeExpansion: true`);
   the API server refuses an expansion otherwise.
2. Expand the data pod's claim, `data-<company>-data-0`:

   ```bash
   kubectl patch pvc data-acme-data-0 -n acme \
     -p '{"spec":{"resources":{"requests":{"storage":"16Gi"}}}}'
   ```

3. Once the volume has grown (the claim's `status.capacity` shows the new
   size; some drivers finish the resize only when the pod mounts the volume
   again, which a pod the engine refused to boot does by itself), the
   operator gives the stream three quarters of it, the startup window grows
   with it, and the data pod rolls onto the new `crewlet.yaml`.

The operator reads the size the claim has, the smaller of what it asks for
and what it was given, and never less than the size it was made with, so an
expansion counts once it has landed and a provisioner that rounded a claim up
moves nothing. A claim that asks for less than the StatefulSet's template was
not made from it: it is one a `Retain` deletion kept, which a Company created
again under the same name runs on as it is, so it counts at what it asks for,
or what it was given if less. The class's `data.storage.size` is not
involved, and the StatefulSet keeps the template it was created with. A
StorageClass that cannot expand leaves only a new volume: take a backup and
keep the keyring Secret with it ([Backups](#backups)), then restore it onto a
large enough volume as Crewlet's backup guide describes.

The engine migrates its data forward only. The operator records the image the
data pod last ran *and was ready on* in `status.engine.image`, and its tag in
`status.engine.version`, and records that version on each data volume claim
as the annotation `crewlet.ai/engine-version`, which outlives the status: a
Company created again over retained volumes, or restored from a backup that
dropped its status, still knows what its data was last run on. A Company or
class that asks for an image whose tag is older, as a semantic version, than
the newest of the two is refused with `RuntimeReady=False`, reason
`DowngradeRefused`; the pod keeps running the newer image, and every other
change still applies. A version that never became ready is never recorded, so
a rollout that failed can be taken back. Tags that are not versions
(`latest`, Crewlet's `main`, a commit) are not compared, and neither is an
image named by digest alone, so nothing refuses a move back to an older
commit of Crewlet's `main`: a platform that runs one keeps its classes
moving forward, or tags its copies with versions
([Engine image](../guides/installing.md#engine-image)).
`spec.runtime.version` on a class without `allowVersionOverride` is refused
the same way, with `VersionOverrideNotAllowed`.

A running company moves to other engine settings (`spec.engine.settings`,
[Engine Settings](../reference/engine-settings.md)), and to or from a mail server
([`spec.email`](../guides/offering-email.md)), only once its engine image
has accepted the `crewlet.yaml` they make, and, under a class with
`engine.preflight: Required`, to another image only once that image has accepted
its configuration. Before anything of the data pod changes, the operator runs
the image the pod is to run as a Job, `<company>-preflight-<hash>`, named after
the image and the new `crewlet.yaml`, which runs `crewlet validate -offline` on the
`crewlet.yaml` the pod would read and on the company document the engine runs
(its redacted copy, read from the engine's API once, when the Job starts). Both
are in the Secret `<company>-preflight`, whose `crewlet.yaml` is what the
bootstrap Secret beside it will hold. `crewlet validate -offline` reads no
environment and dials nothing: it checks everything but the company's modules,
which come from a registry. So the Job runs as the engine's ServiceAccount with no token,
on the class's nodes, with no environment, and the NetworkPolicy
`<company>-preflight` admits no connection to or from its pod. Meanwhile
`RuntimeReady` is `False` with the reason `PreflightRunning`, and the data pod,
its template and its bootstrap Secret stay exactly as they are, so the running
engine never restarts onto a `crewlet.yaml` that has not been judged. A refusal,
a non-zero exit of `crewlet validate`, reports `PreflightFailed` with what the
image said, and holds the pod until the settings, the configuration or the image
changes, which runs a new Job and deletes the old ones. A Job that ends without
a verdict (it ran out of time, or its pod was taken away) runs again. A pass
rolls the pod, and once no move waits the operator deletes the Jobs, the Secret
and the policy. An engine that cannot be reached, or runs no document yet, has
its `crewlet.yaml` validated alone, so that an engine that is down never keeps
the image that would fix it. The same goes for a company whose document doesn't
fit into that Secret, which holds at most 1 MiB, the `crewlet.yaml` included: the
pod then moves to an image that has not checked the document, also under
`engine.preflight: Required`, and the operator's log says so. A company's first
start has no pod to keep and is not held.

`spec.suspend: true` scales the StatefulSet to zero and keeps the volume claim
(the StatefulSet's retention policy keeps claims on scale-down whatever
`deletionPolicy` says). A company with seat pools stops them first, and its
data pods only once no seat pod is left ([The seat pods follow the data
pods](#the-seat-pods-follow-the-data-pods)): meanwhile `RuntimeReady` is
`False` with the reason `Suspending`. Once the data pods are stopped the
Company reports `Ready=False` and `RuntimeReady=False`, both with the reason
`Suspended`. Setting it back starts the engine on the same volume. Suspending takes effect whatever else is wrong
with the Company: one that is not `Accepted` (its class is gone, or it is over
its class's limits) is still scaled to zero, so a tenant cannot keep a
suspended engine running by breaking its own Company. `Ready` says the engine
is stopped only once `RuntimeReady` reports it for the current generation.

When the operator cannot give the pod what it needs, it holds the pod back
and keeps what runs: a keyring Secret it cannot read as a keyring
(`KeyringInvalid`; the operator never rewrites a keyring, since the engine's
sealed data opens only with its keys), a tokens Secret the platform supplied
that lacks a token or holds one shorter than 43 characters or outside
base64, base64url and hex (`APITokensInvalid`), a platform Secret the
class references, or the Company's founder seed Secret or one of its keys,
that is missing (`SecretNotFound`), a founder seed the engine would refuse
or never admit (`FounderSeedInvalid`), an object-store key of
the Company's that holds a `${NAME}` reference Crewlet would replace from the
pod's environment (`ObjectCredentialsInvalid`), an engine setting of the class
that holds one (`ReferenceNotAllowed`), or a class that lets
people sign in with a password alone at an address Crewlet does not read as
loopback without acknowledging it (`InsecureSignInNotAcknowledged`; Crewlet
refuses to start so, [Two-step
verification](../guides/people.md#two-step-verification)), or an address the
engine would be told it is reached at that Crewlet refuses to start on
(`AddressRefused`): the API refuses such an address where a Company or its
class states it, so this is in practice the class's API route made of a
Company's namespace or name, whose last label is a number as
`{{name}}.{{namespace}}`'s is in a namespace named `4711` or `0x1f` ([Reach
the API from elsewhere](../guides/exposure.md#reach-the-api-from-elsewhere)),
or a data volume whose stream is under what a fresh node reserves on it
(`DataVolumeTooSmall`, [Growing a company's data
volume](#growing-a-companys-data-volume)).
Suspending still scales the pod to zero meanwhile.

---

## Exposure

A data pod's engine listens on two ports. Port 8080 (`api.port`) serves its
API, its configuration and secret store, the dashboard and the probes, and
stays inside the cluster unless the class routes the API through an
internal gateway. Port 8081 (`api.public`), the **public listener**, serves
only the routes outside parties call without an operator credential:
vendors' webhooks under `/webhooks/`, and a coding run's per-run
telemetry (`/otlp/{token}`) and tool bridge (`/mcp/{token}`). Crewlet
decides which routes are public, from one list of its own; the public
listener answers every other path as one nothing serves, and port 8080
answers a public route with `404` and a hint naming the public listener.
Every data pod opens both, whatever its class routes, so which routes each
port serves is a fact about the pod and the API port never serves
`/webhooks/`. The engine is told where each is reached (its `crewlet.yaml`'s
`api.external_url` and `api.public.external_url`), which it reads only at
start, so a class that starts or stops routing either restarts the data pod.
A change of the public address restarts the data pod alone: no seat pod is
given the address (below).

| Class `exposure.webhooks.mode` | What the operator creates | `status.endpoints.publicBaseURL` |
|---|---|---|
| `Gateway` | HTTPRoute `<name>-webhooks` on the class's Gateways: the expanded `hostname`, every path, to the engine Service's port `public` | `spec.exposure.publicBaseURL`, else `https://<hostname>` |
| `Ingress` | Ingress `<name>-webhooks`: the class's IngressClass, annotations and TLS Secret, the expanded `hostname`, every path, to port `public` | the same |
| `APIHost` | Through the API's route: HTTPRoute `<name>-webhooks` on the API's Gateways, or a rule in the API's Ingress `<name>-api`, for `/webhooks/` of the first host, to port `public` | `spec.exposure.publicBaseURL`, else `https://<status.endpoints.webhooksHost>` |
| `External` | Nothing: something outside the operator forwards to `<name>-engine:8081` | `spec.exposure.publicBaseURL`, which is required |
| `None` | Nothing | unset |

While `status.endpoints.publicBaseURL` is unset, the engine is told its public
listener is reached at its address inside the cluster,
`http://<name>-engine.<namespace>.svc:8081`, since Crewlet requires an address
of a listener it opens: a webhook address or an app manifest the engine builds
on it is one no vendor can reach.

A `Gateway` or `Ingress` route names no path prefix. The public listener is
the boundary: the admin API is not on its port to be reached by any path, and
a route that repeated the engine's list of public prefixes would only be a
second list, which a Crewlet release that serves a new public route would
outgrow with nothing to say so ([Exposure and network policy](../guides/exposure.md)).
`APIHost` routes `/webhooks/` alone, since every other path of the host is
the API's and a box calls its own routes on loopback (below). Its host is
the API route's when the operator first reconciles the Company under it, kept in
`status.endpoints.webhooksHost` whatever the API's host becomes. The operator
writes that record on its own, before it renders a route on it, and never
clears it: under another mode it is routed nowhere, and only an administrator
clears it. It holds the host against every other Company, whose webhooks are
then routed nowhere (`WebhooksHostInUse`)
([On the API's host](../guides/exposure.md#on-the-apis-host),
[ADR-0015](../../adr/0015-route-webhooks-on-the-api-host-and-keep-the-first-host.md)).

A coding run never calls the engine back at the public address. Every agent
seat's executor is its harness's run in a box on the engine pod that holds
the seat, which calls the seat's own tools back through the engine's [tool
bridge](https://github.com/crewlet/crewlet/blob/main/docs/concepts/code-sandbox.md#the-tool-bridge--a-seats-own-tools-from-inside-a-box)
at `/mcp/{token}`, each request carrying a token signed for its one run,
which expires with it, and, while the class sends the engine's telemetry to
a collector (`spec.telemetry`), exports its traces to `/otlp/{token}`, which
the engine forwards to the collector with the class's headers, which never
enter a box. It dials both on its own pod's listener on loopback, which the
engine derives itself: a data pod's public listener, and a seat pod's port
8080, which serves the routes to loopback alone. So no engine pod is handed
the public address, no pod's network policy reaches the route's proxies
([Network policy](#network-policy)), and a company with no public address
runs every seat's executor, in any pool.

`exposure.api.mode` `Gateway` or `Ingress` creates `<name>-api` the same way,
for every path of port `http`, and `status.endpoints.exposedAPI` is its
address once the route is accepted: `https://` when the Ingress has TLS or a
Gateway listener the route attaches to is HTTPS. `status.endpoints.api` is
always the in-cluster address, `http://<name>-engine.<namespace>.svc:8080`.

`exposure.artifacts.mode` `Gateway` or `Ingress` creates `<name>-artifacts`
for every path of port `artifacts` (8082, `api.artifacts`), on `*.<hostname>`
or, under `origins: Shared`, `<hostname>`. `status.endpoints.artifactsBaseURL`
is the Company's `spec.exposure.artifactsBaseURL`, else the route's address
while it serves `https`; the data pod opens the artifact listener only while
it is set ([Serve artifacts from an origin of their own](../guides/exposure.md#serve-artifacts-from-an-origin-of-their-own)).
`External` creates nothing: something outside the operator forwards to
`<name>-engine:8082`, and the Company's `spec.exposure.artifactsBaseURL` is
required.

`status.endpoints.dashboardBaseURL` is where a browser reaches the engine,
its dashboard and its people's sign-in: the Company's
`spec.exposure.dashboardBaseURL`, else the API route's address on the same
scheme as `exposedAPI`, without waiting for the route to be accepted, since a
flip of acceptance would otherwise restart the data pod, else
`http://localhost:8080`, where `kubectl port-forward svc/<name>-engine 8080`
serves it. It is the engine's `api.external_url`, never the public address,
whose listener serves no dashboard: the engine accepts a person's write only
from its origin, makes the session cookie `Secure` when it is `https`, and
builds every link a person follows on it, an invitation's included. With the
third, those links lead to a `localhost` only a port-forwarding browser
reaches, and the `Exposed` condition's message says so. When the Company's
own address is not the route's, the route stays an origin the engine accepts
(`api.auth.allowed_origins`).

The `Exposed` condition is `True` with the reason `RouteAccepted` once every
route exists and was accepted: an HTTPRoute when each Gateway it names reports
it `Accepted`, an Ingress when its controller published an address for it.
Until then it is `False` with `RouteNotAccepted` and what the controller
reported. A class that routes nothing gives `Exposed=True` with `NoRoutes`.
`External` webhooks without the Company's `publicBaseURL` are
`PublicBaseURLMissing`, `External` artifacts without its `artifactsBaseURL`
`ArtifactsBaseURLMissing`,
`APIHost` with a Company's `publicBaseURL` under a path of the routed host,
or on a port other than 443, `PublicBaseURLNotRouted`, `APIHost` on a host
another Company recorded first `WebhooksHostInUse`, and an artifacts route
with no HTTPS Gateway listener `RouteNotHTTPS`.

The Gateway API is optional. The operator checks for its HTTPRoute kind when
it starts and runs without it; a class that routes through Gateways is then
reported as `GatewayAPINotInstalled`. Install the Gateway API and restart the
operator to use it. An HTTPRoute in a tenant's namespace attaches to a Gateway
in another only if the Gateway's listener admits routes from that namespace
(`allowedRoutes.namespaces`).

---

## Network policy

With the class's `networkPolicy.mode: Isolated` (the default) the operator
creates a NetworkPolicy that selects the company's data pods and admits
traffic to port 8080 only from:

- the operator's own pods, so it can reach the engines it configures;
- the class's `networkPolicy.apiConsumers`, for a platform's own components;
- the namespaces the API's route arrives from: `exposure.api`'s
  `gateway.proxyNamespaces`, or the namespaces of its Gateways when unset
  (right for implementations that run a proxy beside each Gateway), or its
  `ingress.controllerNamespaces`, which `Isolated` requires;

and to port 8081 only from where the webhooks' route arrives from: the same
fields of `exposure.webhooks`, or its `external.forwarders`, or under
`APIHost` those of `exposure.api`; and to port 8082
only from where the artifacts' route arrives from, or the artifacts'
`external.forwarders`; and, while the class offers email, to port 2525 from
everywhere, since any mail server may write. No port admits another's
sources, so a webhook's proxy reaches no admin route and an API consumer
cannot reach the port published to the internet; under `APIHost` one route
serves both ports, so its proxies reach both. Everything
else is refused. Outward, the engine, which runs code its tenant
supplies, may reach DNS, the pods of its own namespace, the class's
`networkPolicy.egress.to`, and every address but the cloud metadata
endpoints and the class's `networkPolicy.egress.exceptCIDRs`, where the
cluster's own networks belong ([Network policy](../guides/exposure.md#network-policy)).

Two more policies come with seat pools:

- `nimbus-broker` exists while a data pod opens the leaf listener, **whatever
  `networkPolicy.mode` says**: while the data pods' template opens it (the
  class allows seat pools, or the running revision still pins a seat to a
  seat pod), and for as long as any data pod that runs, or is stopping, was
  started from a template that opened it (the pod's annotation
  `crewlet.ai/leaf-listener: open`), however long the rollout that closes it
  takes or is held back. Crewlet's leaf listener admits a link only on a
  key derived from the company's keyring, but it encrypts nothing, and
  whoever joins it reads and writes the company's whole event stream, so
  the policy keeps every other pod from reaching it at all: it selects the
  data pods and admits port 7422 only from pods labelled as this company's
  seat pods. Under
  `None` it also admits ports 8080, 8081 and 8082 from anywhere, which keeps
  the API, the public listener and the artifact listener as open as they are
  without a policy and closes only the broker.
- `nimbus-seats` exists while the company runs seat pods. It selects them and
  admits nothing: a seat pod serves no other pod, and the kubelet probes it
  from its own node, which no policy polices, nor the pod's own `Direct`
  boxes, which call it on loopback. Under `Isolated` it also holds them to
  the data pods' egress, with port 7422 of the data pods.

NetworkPolicies are additive: a pod two policies select is open to what
either admits. That is why `nimbus-engine` and `nimbus-broker` select the data
pods alone and never a seat pod, and why the isolation of the seat pods holds
only while no policy of anyone else's selects them.

> **Caution: the namespace is the trust boundary.** A policy selects pods by
> their labels, and whoever can create a pod in the namespace can give it a
> seat pod's labels and mount the company's keyring into it, which is all a
> seat pod needs to join the company's event stream: `<company>-keyring`
> holds it, and so do `<company>-bootstrap` and every
> `<company>-bootstrap-<pool>-<hash>`. The keyring also opens the company's
> secret store, and no policy governs either. Companies
> that must not read each other's streams and secrets need namespaces of
> their own, or a namespace where nobody but the operator creates pods.

Two more limits hold for every NetworkPolicy, on most CNIs (Calico and
Cilium among them): traffic from the node itself, and from `hostNetwork` pods
on the data pod's node, is not policed. And the leaf link carries the event
stream (turn transcripts, tool results) unencrypted over the pod network:
where that network is not trusted, run a CNI that encrypts it (WireGuard or
IPsec, as Calico and Cilium offer).
A CNI that enforces NetworkPolicy is required for any of this to hold. Some
Gateway implementations deliver traffic from the node rather than from a pod
(Cilium's, for example), which no NetworkPolicy can admit by namespace; with
those, set `networkPolicy.mode: None` and isolate the engines with the CNI's
own policy.

---

## Deletion

A Company carries the finalizer `crewlet.ai/company`. When it is deleted, the
operator:

1. deletes every seat StatefulSet and waits until no seat pod is left, each
   draining into a data pod as on any stop; then
2. deletes the data StatefulSet and waits until no data pod is left, each
   draining as on any stop. Under `Retain` the StatefulSet is deleted with
   the `Orphan` propagation policy and the operator deletes its pods itself:
   a claim the StatefulSet controller made while the policy was `Delete`
   carries an owner reference to the StatefulSet until that controller next
   syncs, and a background deletion would have the garbage collector delete
   the claim with it. Orphaning releases every claim first;
3. settles the data volume claims as `spec.deletionPolicy` says: `Delete`
   deletes them; `Retain` (the default) keeps them, and releases the keyring
   Secret from the Company so it is kept too, since the volumes cannot be read
   without it;
4. under a class's `spec.boxPods`, removes the engine's grant and every box
   pod and Secret it made, and keeps the Company until none is left
   ([Withdrawal and deletion](../reference/box-pods.md#withdrawal-and-deletion));
5. deletes the Company's platform mail keys from the mail relay's namespace,
   where its class relays mail ([Platform mail](#platform-mail)); then
6. removes the finalizer, after which Kubernetes deletes the rest.

A Company created again with the same name and namespace after a `Retain`
deletion adopts the kept keyring and finds its volume, and with it its estate.
Its event stream is sized from that volume as the claim has it, whatever its
class gives a new volume now.
To discard a retained company for good, delete the claims first and the
keyring Secret after them: a Company that finds its claims without its
keyring holds its pod back rather than generate a keyring that cannot open
them (`KeyringMissing`).

---

## Status

The Company's status is written by three reconcilers, each owning its own
fields and writing them with an optimistic lock, so none overwrites another:

| Field | Written by |
|---|---|
| `conditions` `Accepted`, `RuntimeReady`, `Exposed`, `SeatsPlaced`, `BackupCurrent`, `Ready` | the runtime reconciler (this page) |
| `observedGeneration`, `engine`, `topology`, `endpoints`, `apiAccessSecretRef`, `backup` | the runtime reconciler |
| `conditions` `SecretsSynced`, `ConfigApplied`, `EngineHealthy`, `IdentityClaimed`, `OperateServed`, `UsageTotalsReported`, `HoldApplied`, `WithheldApplied`; `config`, `usageTotals`, `hold`, `withheld`, `planPage` | the config reconciler, which [applies the company document](applying.md) |
| `conditions` `GaugesReported`; `gauges` | the gauges reconciler ([Gauges](#gauges)) |

`Ready` is `True` when `Accepted`, `RuntimeReady`, `Exposed` and
`ConfigApplied` all are. Otherwise its reason is the reason of the first of
them that is not, in that order, or `ConfigPending` while `ConfigApplied` has
not been reported for the Company's current generation; a suspended Company
reports `Suspended`. `ConfigApplied` is `True` only once the engine reports
the epoch of the operator's revision applied, not when the write returns
(`Applying` in between, `ApplyFailed` when the engine did not apply it). So
`Ready=True` with an `observedGeneration` equal to `metadata.generation`
means the engine runs the document of that generation, which is what a
client waiting for a change to take effect checks.

`status.topology` counts the pods: `data` the data pods', and `seatPools`
each declared pool's, every seat's StatefulSet together for a PerSeat pool,
with how many agent seats the pool runs. `SeatsPlaced` says whether every
pool an agent seat is placed in, `data` included, has a ready pod (a seat
pod is ready once it has joined the fleet and may claim seats):

| Status | Reason | When |
|---|---|---|
| True | `AllPoolsServing` | Every pool with a seat has a ready pod. |
| False | `PoolEmpty` | A pool with a seat has no ready pod: a Shared pool at zero replicas, a PerSeat seat's pods down, pods that cannot reach or are not admitted by the data pods, or pods not created yet because the data pods are not ready. The message names them; their seats' messages wait. |
| False | `RolloutBlocked` | Seat StatefulSets keep their template until the data pods are ready on theirs. |
| False | `SeatPoolsNotAllowed`, `PoolCapacityExceeded` | The class runs none of the Company's seat pods, or keeps them as they are; see [What the class allows](#what-the-class-allows). |
| False | `Suspended` | The Company is suspended. |

`SeatsPlaced` is not part of `Ready`: a Shared pool scaled to zero parks its
seats on purpose. Its message also names the seat StatefulSets kept for the
running revision, and how many Seats are refused a pool.

Which pod runs each seat is the engine's to decide, and each agent Seat
reports what the engine says: `status.placement.node` names the pod that holds
its lease, and its `Ready` is `True` (`LeaseHeld`) while one does and `False`
(`Unplaced`) while none does ([What each object
reports](applying.md#what-each-object-reports)).

`EngineHealthy` is every pod's own alarms, and the engine's own, which are on
no pod, such as one about a model, a tool server or a pod that is down, read
from the engine's `GET /fleet` each time the config reconciler reaches it:
`True` (`NoAlarms`), `False` (`Alarms`, with how many on how many pods, how
many of the engine's own, and the one standing longest with its pod or what it
is about) or `Unknown` (`AlarmsNotReported`, before every pod has evaluated
them). `Ready` does not include it: an engine with an alarm still runs the
company.

---

## The operate grant

Crewlet serves an operate surface to whatever runs an engine: routes that read
how the company runs (its health, active revision, fleet, integrations' state,
usage, members and next schedule) and write what runs or bounds the
deployment (a backup, a drain, a stop of every box, the company's limits), and
never read its work, its secrets or its people's details
([Operating an engine through its operate
grant](https://github.com/crewlet/crewlet/blob/main/docs/guides/operate.md)).
One credential opens them, and nothing else does. An EngineClass grants the
operator those routes on each of its companies' engines with `spec.operate`:

```yaml
apiVersion: crewlet.ai/v1alpha1
kind: EngineClass
metadata:
  name: standard
spec:
  operate:
    allowedSources:
      - 10.244.20.0/24      # the pod range of the node pool that runs only
                            #   the operator
```

- **One credential per company.** The operator generates it into the Secret
  `<company>-operate`, under `credential`: 32 random bytes in unpadded
  base64url. It is never rewritten, and a platform may supply the Secret
  from its own secret store instead, as it may the API tokens: an existing
  Secret another object controls is used as it is. A supplied credential is
  at least 43 characters of base64, base64url or hex, and none of the
  engine's API tokens, which Crewlet refuses to start on; the data pod is
  held as it is otherwise (`RuntimeReady=False OperateCredentialInvalid`).
  When the class drops the grant, the operator deletes a Secret it generated
  or adopted and leaves a supplied one to its supplier.
- **Only its digest reaches the engine.** The data pod's `crewlet.yaml` holds
  its SHA-256 ([The data pod's
  `crewlet.yaml`](company-document.md#the-data-pods-crewletyaml)), so neither
  that file nor a backup of it opens the routes. Changing the Secret restarts
  the data pod onto the new digest, and the old credential stops working at
  that restart.
- **To rotate it**, delete `<company>-operate`: the operator generates a new
  credential and rolls the data pod onto its digest. A platform that supplies
  the Secret writes the new value into it instead, with the same effect.
- **`allowedSources` are where the operator's pods call from**, as the engine
  sees the caller. **Every address in them may call the operate routes with
  the credential**, so list the narrowest blocks that hold only the
  operator's pods: their own addresses where they are stable, or the pod
  range of a node pool that runs nothing else. Never the whole pod network,
  which holds the data pod itself, whose tool servers and sandbox runs reach
  its API at its own address, and under `networkPolicy.mode: None` every
  workload of the cluster. The engine answers every other caller as if it
  served no operate route. The check needs the caller's real address: a
  service mesh that preserves it (transparent proxy capture, for example)
  keeps it working. Behind a mesh that rewrites the source, as sidecar
  redirect capture does, every inbound connection arrives from the sidecar's
  loopback address, and the check has no effect: the credential is then the
  only gate. Never name the sidecar's address, which would admit every caller
  the mesh admits.
- **No route forwards them.** The class's API route keeps `/operate/` to
  itself: its HTTPRoute answers that prefix at the Gateway and forwards
  nothing. An Ingress cannot leave out a path, and behind either the engine
  sees the route's proxy as the caller of every routed request unless the
  proxy is trusted, so a class that routes the API (`exposure.api.mode`
  `Gateway` or `Ingress`) and grants the operate routes must name its
  proxies in `exposure.trustedProxies`; the API refuses the class otherwise
  ([Name the proxies in front of the
  engine](../guides/exposure.md#name-the-proxies-in-front-of-the-engine)).
- **The data pod alone serves them.** It is the node the operator reaches a
  company through; a seat pod's `crewlet.yaml` holds no grant. Adding,
  changing or removing `spec.operate` restarts each company's data pod.
- **A backup taken through them stays on the data volume**, under
  `/var/lib/crewlet/operate-backups`, a new directory each, and each is a
  whole copy of the company's store. The engine deletes none of them: it
  keeps at most three there and refuses a fourth until one is moved away, and
  they count against the volume like the store itself. Move each off the
  volume once it is written, or have the operator take them on a schedule and
  ship each one ([Scheduled backups](#scheduled-backups)).

Each time the config reconciler reaches the engine, it asks
`GET /operate/capabilities` with the credential and reports the answer as
`OperateServed`, which a Company whose class sets no grant does not carry:

| Status | Reason | When |
|---|---|---|
| True | `OperateServed` | The engine admits the credential. The message names the operate versions and features it serves. |
| False | `OperateUnserved` | The engine answers the operator as a path it does not serve: the address the operator's pod calls from is outside `allowedSources`. |
| False | `OperateCredentialRefused` | The engine refuses the credential in `<company>-operate` (under a class that publishes no access token, `<company namespace>.<company>-operate` in the operator's namespace): the data pod runs a `crewlet.yaml` holding another credential's digest, as after a hand edit of the Secret, until the pod has restarted onto it. |
| Unknown | `OperateNotReported` | The data pods do not all run the current `crewlet.yaml` yet (`RuntimeReady` not `True`), which may not hold the grant, so the operator waits to ask; or the engine could not be asked. |
| Unknown | `OperateReadFailed` | Under a class whose `accessToken` is `None`, a status read through the operate routes failed; the message names the route and the status it answered. |

`Ready` does not include it: the operate routes run the deployment, not the
company.

### Usage totals

Whatever reads the company from the cluster (a dashboard, a report) gets
its cumulative usage from `status.usageTotals`, without calling the engine.
Where the class sets `spec.operate` and the engine announces the
`operate.usage_totals` feature, the config reconciler reads
[`GET /operate/v1/usage/totals`](https://github.com/crewlet/crewlet/blob/main/docs/guides/operate.md#usage-totals)
with the operate credential every five minutes, each read brought forward by
up to a fifth of that at random so that companies do not read in step, and
copies the answer whole
([ADR-0013](../../adr/0013-copy-a-companys-usage-totals-onto-its-status.md)),
but for an agent it leaves out, which keeps its last figure
([ADR-0018](../../adr/0018-read-a-companys-gauges-every-minute-and-keep-each-agents-busy-time.md)):

```yaml
status:
  usageTotals:
    source: 0f8e2c4a-6a52-4f8e-9d1b-3c7a9e5b2d10
    epoch: 019a3f5e-7c41-7b2a-9e6d-2f4c8a1b0e93
    observedAt: "2026-12-01T08:30:00.123456Z"
    meters:
    - name: agent_runs
      total: 1840
    - name: busy_seconds
      total: 1730415
    - name: compute_seconds
      total: 512330
    - name: llm_input_tokens
      total: 98213004
    - name: llm_output_tokens
      total: 4120577
    - name: tool_calls
      total: 22918
    agents:
    - agentID: 3f1c9a52-7d0e-5b8a-8f47-2a6d1e9b7c40
      busySeconds: 1204410
    - agentID: 8a0e4b11-2c3d-5e6f-9a1b-4c7d2e8f0a63
      busySeconds: 526005
```

- **A series is a `source` and an `epoch`.** Within one, no total ever
  decreases, an agent's included; a new epoch (after a restore of the
  engine) is a new series, whose totals may start lower and whose agents are
  its own. `observedAt` is the answering engine node's clock when it
  answered, the reading's time, kept to the microsecond.
- **Every meter the engine lists is copied**, sorted by name, a meter a later
  engine adds included; ignore one you do not know. `busy_seconds` is the
  time agent turns were in progress, less their waits on a person, every
  agent's summed.
- **`agents` are each agent's busy seconds**, sorted by `agentID`, the seat's
  id the engine derives (never a person or a display name). An agent is
  listed once it has worked; a seat removed keeps its figure, frozen. An
  engine lists at most 4,096 agents, those with the largest totals, and says
  in `agentsElided` how many more it counts, whose seconds are in
  `busy_seconds` alone: while `agentsElided` is set, the list is incomplete.
  Within a series, an agent a later answer leaves out keeps its last figure
  here, and the list is held to the same 4,096, the largest kept, ties by
  id. An engine that counts no busy time per agent lists none.
- **The list's size.** At 4,096 agents, each with a 36-character id, the
  Company is about 350 KiB as stored (`TestACompanyAtTheAgentBoundStaysSmall`
  holds it under 512 KiB), well inside the 1.5 MiB etcd takes in one write:
  the list is atomic, so the API server keeps one managed field for it
  rather than one per agent. Every write of the Company's status carries the
  whole object to etcd and to every watcher, so a company with thousands of
  agents makes each of its status writes that large; a company with tens of
  agents adds a few KiB. The list counts every agent that worked in the
  epoch, a seat removed or given a new handle included, so it can be longer
  than the agent seats the company holds now.
- **Nothing is made up.** The totals are read on their interval whatever
  became of the document: while the engine is down, rolling out or refusing
  a document, a read that is due and cannot be made, or fails, keeps the
  last answer, with its `observedAt`, and the condition turns Unknown and
  says why. An answer the engine gives outside its contract (no meter, a
  total that is not a whole number from 0 up, the zero instant) is not
  recorded. A read never fails the reconcile.
- **No total here ever falls.** Under the series held, an answer with a
  total below the one held, an agent's included, or without a meter held, is
  not recorded. A meter missing counts as going back: recording the answer
  would drop a total a reader holds. Until the engine lists that meter again
  or begins a new epoch (as after it was rolled back past the release that
  added the meter), no answer is recorded and every meter's total stays
  where it is. An agent missing does not: the engine lists only the agents
  with the largest totals, and the one left out keeps its figure here.
- **`observedAt` moves on every read**, even where no total did: what reads
  the totals may judge how long ago they were read, so an idle company's
  totals are written every five minutes.
- The status is patched with the config reconciler's other fields, under an
  optimistic lock, so no other writer's fields are touched. A write that
  meets a newer Company weighs the answer again against the totals it holds.

`UsageTotalsReported`, which a Company whose class sets no grant does not
carry (its last `usageTotals` stay). Read `status.usageTotals` as current
only while it is True: any other status, False `UsageTotalsUnserved` and
False `UsageTotalsWentBack` included, means the totals are the last ones
recorded, as of their `observedAt`, and not the engine's now.

| Status | Reason | When |
|---|---|---|
| True | `UsageTotalsReported` | `status.usageTotals` is the engine's latest answer. |
| False | `UsageTotalsUnserved` | The engine does not announce `operate.usage_totals`: it is a version that serves no totals. It is read again on the next interval. |
| False | `UsageTotalsWentBack` | Under the source and epoch held, the engine answered a total below the one held, an agent's included, or no longer lists a meter held, which it never does within a series. The answer is not recorded, and none is until the engine lists every meter held at least as high again or begins a new epoch. |
| Unknown | `UsageTotalsNotReported` | A read was due and could not be made or failed: the engine does not run, its data pods do not all run the current crewlet.yaml (`RuntimeReady`), it does not serve its operate routes to the operator (`OperateServed`), or its answer could not be read or broke the contract. The message says why and names the answer kept. |

`Ready` does not include it.

### Gauges

Whatever shows what a company does now reads `status.gauges`: the agent
turns running now, the agent seats its active revision declares and the
people in its directory, counts that name no turn, seat or person. Where the
class sets `spec.operate` and the engine announces the `operate.gauges`
feature, the gauges reconciler reads
[`GET /operate/v1/gauges`](https://github.com/crewlet/crewlet/blob/main/docs/guides/operate.md#gauges)
with the operate credential every minute, each read brought forward by up to
a fifth of that at random
([ADR-0018](../../adr/0018-read-a-companys-gauges-every-minute-and-keep-each-agents-busy-time.md)):

```yaml
status:
  gauges:
    observedAt: "2026-12-01T08:30:00.123456Z"
    runningTurns: 2
    agentSeats: 9
    people: 4
```

- **`runningTurns`** is the agent turns running on every node, not those
  waiting on a person's answer; **`agentSeats`** the agent seats the active
  revision declares, 0 before the first; **`people`** every person in the
  directory but a retired one, not an open invitation or a service account.
- **Written only when they change.** An answer whose gauges are the ones
  held, while `GaugesReported` is True, is not written, so an idle company
  costs no write a minute. `observedAt` is when the engine first answered
  the gauges held, on its answering node's clock; while `GaugesReported` is
  True, every read since has agreed, so they are the engine's now, read
  within the minute.
- **A reconciler of its own.** Every look of the config reconciler renders
  the document, reads its Secrets and asks the engine for much more, so the
  gauges are read apart from it: a read of the operate credential's Secret
  and two small requests to the engine (its capabilities, then the gauges) a
  minute per company, four companies at a time. Each read is given ten
  seconds for both requests, so an engine that does not answer holds one
  worker for at most that and delays no other company's read past its
  minute.
- **Nothing is made up.** A read that cannot be made (the engine does not
  run, rolls out, or does not serve the operator its operate routes, or the
  Company's class cannot be resolved) or
  fails, a `503` from a node that cannot read a gauge among them, keeps the
  last gauges and their `observedAt`, and the condition turns Unknown and
  says why. An answer outside the engine's contract is not recorded.

`GaugesReported`, which a Company whose class sets no grant does not carry
(its last `gauges` stay):

| Status | Reason | When |
|---|---|---|
| True | `GaugesReported` | `status.gauges` is what the engine answers now. |
| False | `GaugesUnserved` | The engine does not announce `operate.gauges`: it is a version that serves no gauges. It is read again on the next interval. |
| Unknown | `GaugesNotReported` | A read was due and could not be made or failed: the engine does not run, its data pods do not all run the current crewlet.yaml (`RuntimeReady`), it does not serve its operate routes to the operator (`OperateServed`), or its answer was a `503`, could not be read or broke the contract. The message says why and names the answer kept. |

`Ready` does not include it.

### Holding the company

A host that must stop a company's new work for a while (a declined
payment, a spending limit reached, maintenance) without stopping its engine
sets `spec.hold`. Where the class sets `spec.operate` and the engine
announces the `operate.hold` feature, the config reconciler writes
[the engine's hold](https://github.com/crewlet/crewlet/blob/main/docs/guides/operate.md#holding-the-company)
on its limits record with the operate credential, and in the same write a
notice that every member sees on the dashboard:

```yaml
spec:
  hold:
    reason: Billing
    message: A payment was declined. An owner can update the card to resume work.
```

While the company is held, no node starts a new turn: a seat's mail waits on
its inbox, a schedule that comes due is skipped, and the Dashboard Assistant
answers no new question. Every turn already running finishes. The engine
stays up, people still sign in, and nothing is lost.

- **`reason`** is `Maintenance`, `Limit`, `Billing` or `General`, the
  engine's reason (`maintenance`, `limit`, `billing`, `general`), which it
  names in its refusals. Changing it keeps when the company was first held.
- **`message`** is the notice's body, at most 160 characters; unset, the
  notice says that running work finishes and nothing new starts until the
  hold is lifted. Its title follows the reason. The notice's id is
  `crewlet-operator-hold`.
- **Removing `spec.hold` lifts the hold** and removes the notice, in one
  write; the work that waited starts.
- **The Company is the record.** The operator writes the hold only when the
  engine's differs from `spec.hold`, so a hold written on the limits record
  by any other means is brought back to `spec.hold` at the next look: a
  host that held companies through the operate routes itself moves each hold
  to `spec.hold` first, or the operator's first look lifts it. It never
  writes when the hold began: the engine keeps it.
- **The record is shared.** Each write reads the record first and writes
  back its limits and every other writer's notice as read, at the version
  read; a write another writer got in before is read and made again, up to
  three times a look. The hold goes in the same write as the
  [withheld features](#withholding-features), where either changes. A
  record already holding six notices of other writers, the most it takes,
  still takes the hold, and `HoldApplied` says the members are not told
  why.
- **When it is looked at:** at every new generation of the Company, and
  every five minutes after (bringing back a hold a restore or another
  writer changed); a look that fails is made again within 30 seconds, or
  after five minutes where it took longer than that.

`status.hold` is the hold the engine last reported, unset where it holds
nothing. It stays as last reported while the operator cannot reach the
record (no operate grant, or the engine down or failing to answer):

```yaml
status:
  hold:
    reason: Billing
    since: "2026-12-01T08:30:00Z"
```

`HoldApplied` says whether the engine holds the company as `spec.hold`
asks. A Company carries it while `spec.hold` or `status.hold` names a hold,
and while its class sets `spec.operate` and the engine announces
`operate.hold`.

| Status | Reason | When |
|---|---|---|
| True | `Held` | The engine holds the company with `spec.hold`'s reason (`status.hold`). The message says whether the members are shown why. |
| True | `NotHeld` | `spec.hold` is not set and the engine holds nothing. |
| False | `HoldUnserved` | The operator cannot write `spec.hold`, or lift the hold `status.hold` reports: the class grants no operate routes (`spec.operate`), and `status.hold` keeps what the engine last reported; or the engine does not announce `operate.hold`, so the company is not held and an engine that does is held once it runs. |
| Unknown | `HoldPending` | The hold could not be written, or the hold `status.hold` reports lifted, yet: the engine does not run or is rolling out (`RuntimeReady`), it does not serve its operate routes to the operator (`OperateServed`), the write failed, or the engine answered a hold other than the one written. The message says why; it is tried again within 30 seconds. `status.hold` keeps what the engine last reported. |

`Ready` does not include it: a held company runs, and only starts no new work.

### Withholding features

A host can withhold some of the engine's features from a company, and give
the page where its plan is changed, with `spec.withheld` and
`spec.planPage`. Where the class sets `spec.operate` and the engine
announces the `operate.withheld` feature, the config reconciler writes
them on the engine's limits record with the operate credential, in the
same write as the [hold](#holding-the-company) where both change
([the engine's withheld features](https://github.com/crewlet/crewlet/blob/main/docs/guides/operate.md#withholding-features)):

```yaml
spec:
  withheld:
    - Approvals
    - AuditExport
  planPage: https://console.example.com/companies/c1/plan
```

The engine refuses every use of a withheld feature (`409
feature_withheld`), and its dashboard shows the refusal as a notice that
links to the plan page with the feature asked for added as `want`
(`https://console.example.com/companies/c1/plan?want=audit_export`).
Withholding a feature never deletes what the company holds of it: the
operate guide says, feature by feature, what is kept and what is enforced.

- **`withheld`** lists each feature once, at least one: `Approvals`
  (delegated decisions, `approvals`), `TeamBudgets` (the seat and
  per-person token ceilings, `team_budgets`), `AuditLog` (the identity
  trail and each artifact's trail, `audit_log`) and `AuditExport` (the
  audit download, `audit_export`). Leave it out to withhold nothing.
- **`planPage`** is an https address with a host, of at most 1024 bytes
  as the engine stores it, where each `&` takes six, holding only the
  characters a URI may, with no user information, no fragment and no
  `want` in its query, which the engine sets. Unset, a refusal links
  nowhere.
- **Removing them gives the features back** and clears the plan page, in
  one write; the refusals end on every node at once.
- **The Company is the record**, as for the hold: the operator writes the
  features and the page only when the engine's differ from the Company's,
  in any order, so a feature withheld or given back on the limits record
  by any other means is brought back to the Company at the next look.
- **When it is looked at:** with the hold, at every new generation of the
  Company and every five minutes after; a look that fails is made again
  within 30 seconds, or after five minutes where it took longer than that.

`status.withheld` and `status.planPage` are what the engine last reported,
in the engine's order and in this API's spelling (a feature a later engine
adds is its own name in PascalCase), unset where it withholds nothing and
has no plan page. They stay as last reported while the operator cannot
reach the record:

```yaml
status:
  withheld:
    - Approvals
    - AuditExport
  planPage: https://console.example.com/companies/c1/plan
```

`WithheldApplied` says whether the engine withholds what `spec.withheld`
lists and links to `spec.planPage`. A Company carries it while the spec or
the status names either, and while its class sets `spec.operate` and the
engine announces `operate.withheld`.

| Status | Reason | When |
|---|---|---|
| True | `Withheld` | The engine withholds the features `spec.withheld` lists (`status.withheld`) and links their refusals to `spec.planPage`, where it is set. |
| True | `NoneWithheld` | `spec.withheld` is not set and the engine withholds nothing; its plan page is `spec.planPage`'s. |
| False | `WithheldUnserved` | The operator cannot write `spec.withheld` or `spec.planPage`, or clear what the status reports: the class grants no operate routes (`spec.operate`), and the status keeps what the engine last reported; or the engine does not announce `operate.withheld`, so it withholds nothing, and an engine that does is told once it runs. Meanwhile the hold is still written where the engine announces `operate.hold`. |
| Unknown | `WithheldPending` | The features could not be written, or those the status reports cleared, yet: the engine does not run or is rolling out (`RuntimeReady`), it does not serve its operate routes to the operator (`OperateServed`), the write failed, including the engine refusing it, or the engine answered features or a plan page other than those written. The message says why; it is tried again within 30 seconds. `status.withheld` and `status.planPage` keep what the engine last reported. |

`Ready` does not include it: a company with features withheld runs.

---

## Platform mail

An engine sends some mail on the platform's behalf, an invitation to the
company, say. A platform that runs a mail relay of its own has each company's
engine hand that mail to the relay instead of sending it, with the
EngineClass's `spec.platformMail`:

```yaml
spec:
  platformMail:
    # The relay's Service, on the port it listens on.
    url: http://mail-relay.mail.svc:8587/v1/mail
    # The domains companies of the class may be reached under, which the
    # relay then accepts links to.
    allowedLinkDomains: [example.com]
    keysNamespace: mail
    keyRotationSeconds: 7776000   # 90 days; unset rotates no key on a schedule
  networkPolicy:
    mode: Isolated
    egress:
      to:
      # The relay's pods, which the data pods post the mail to on 8587:
      # a peer here is admitted on every port.
      - namespaceSelector: {matchLabels: {kubernetes.io/metadata.name: mail}}
        podSelector: {matchLabels: {app: mail-relay}}
```

The engine signs each mail with a key of its company's own, so the relay
tells the companies apart by the key alone
([ADR-0012](../../adr/0012-give-each-companys-engine-a-mail-key-of-its-own.md)). The operator mints each key (an
id of 32 hex characters and 32 random bytes) and holds it in two places:

- the data pod's `crewlet.yaml`, as `platform_mail` with the relay's `url`,
  the key's id and the key, the active key alone
  ([The data pod's `crewlet.yaml`](company-document.md#the-data-pods-crewletyaml));
- a Secret in the relay's namespace, `keysNamespace`, named
  `<company namespace>.<company>` (`tenant-nimbus.nimbus`), which holds
  every key the relay accepts from the company, each under its id. It is
  labelled `crewlet.ai/notification-keys: "true"`, which the relay lists and
  watches Secrets by, and annotated with the Company's identity:
  `crewlet.ai/company-uid`, `crewlet.ai/company` and
  `crewlet.ai/company-namespace`, and `crewlet.ai/link-hosts`, the host of
  `status.endpoints.dashboardBaseURL`, kept current, which the links in a
  mail point at. Its `crewlet.ai/active-key-id`, `crewlet.ai/active-key-since`,
  `crewlet.ai/active-key-running-since`, `crewlet.ai/next-key-id`,
  `crewlet.ai/next-key-since` and `crewlet.ai/link-host-running-since` are
  the operator's record of a rotation and of an address move.

The Secret is written before the `crewlet.yaml`, so the relay knows a key
before any engine signs with it. A rotation, every `keyRotationSeconds`,
keeps a window in which the relay accepts both keys:

1. the new key is added to the Secret beside the old one;
2. five minutes later, the data pods are given it, which restarts them;
3. an hour after every data pod runs with it, the old key leaves the Secret.

A key whose entry leaves the Secret, or the Secret itself, is replaced at
once by a new one and the data pods restart onto it: that is how a key that
leaked is withdrawn. The operator deletes the Secret when the class stops
relaying mail or moves `keysNamespace` (where it writes it again), and when
the Company is deleted, once its data pods have stopped. A Secret of that
name it did not make is never written over (`RuntimeReady=False
NameConflict`), and one it cannot write, in a namespace that does not exist,
say, holds the pods back as they are (`RuntimeReady=False
PlatformMailKeysNotPublished`).

The relay accepts links to the host the Secret names, and whoever writes a
Company chooses that host (`spec.exposure.dashboardBaseURL`), so the class
bounds it: the host must be one of `allowedLinkDomains` or under one, on a
label boundary (`example.com` allows `nimbus.example.com` and not
`nimbusexample.com`); each domain has at least two labels, and its last is
not a number, so no address is one. For a company reached at any other host,
or at an address written with a final dot (`https://nimbus.example.com.`),
which every link the engine builds keeps and the relay takes as no link host,
the operator writes no key and holds its pods back as they are
(`RuntimeReady=False PlatformMailLinkHostRefused`), and a Secret it wrote
before keeps the hosts it named, which the engine those pods run still uses.

When the address moves to another allowed host, the Secret names the new host
first and keeps the earlier ones for an hour after every data pod runs with
the new address, as a key rotation keeps the old key
(`crewlet.ai/link-host-running-since` records when they all did): mail
queued before the move, while the relay could not be reached, say, and mail
from a data pod not yet restarted still links to an earlier host. A move
before that hour is over starts it again for the newest host, and the
Secret keeps the four newest earlier hosts at most, so repeated moves cannot
grow it. An earlier host the class no longer allows is dropped at once.

Every link a mail carries is built on where people reach the company
(`status.endpoints.dashboardBaseURL`), and the relay takes https links on the
default port alone, so Crewlet refuses to start with `platform_mail` on any
other address: the operator holds such a company's pods back as they are
(`RuntimeReady=False PlatformMailLinksNotHTTPS`) until it is reached over
https, through the class's API route or the Company's
`spec.exposure.dashboardBaseURL`. The relay's own `url` may be plain http
inside the cluster, with no query or fragment.

The data pods must reach the relay on the port its `url` names (8587 in the
example): under `networkPolicy.mode: Isolated`, name its pods in
`networkPolicy.egress.to`, which admits every port of the pods it names, so
a relay that listens on a port of its own needs nothing more there. An engine whose Tier A does not
declare `platform_mail` refuses to start with the block, so set
`spec.platformMail` only on a class whose engine reads it.

---

## Box pods

Every seat's executor runs in a box. Without more, a box is a process tree of
the engine pod that holds the seat
([ADR-0008](../../adr/0008-run-a-seats-executor-in-the-engine-pod-that-holds-it.md)).
A class with `spec.boxPods` has each company's engine start every box as a
pod of its own in the Company's namespace instead, away from the engine's
keyring and volume
([ADR-0014](../../adr/0014-let-a-companys-engine-run-its-boxes-as-pods-in-its-boxes-namespace.md),
[ADR-0016](../../adr/0016-run-box-pods-in-the-companys-own-namespace.md)):
Crewlet's [kubernetes cell](https://github.com/crewlet/crewlet/blob/main/docs/concepts/code-sandbox.md#kubernetes-boxes),
whose every command runs over the API server's `pods/exec`, so the box image
needs nothing of Crewlet. It needs the class's `networkPolicy` `Isolated` with
the cluster's networks in `networkPolicy.egress.exceptCIDRs`, which a box
never reaches:

```yaml
spec:
  networkPolicy:
    mode: Isolated
    egress:
      exceptCIDRs: [10.0.0.0/8]             # the cluster's pod, Service and node networks
  boxPods:
    image: registry.example.com/crewlet-box@sha256:...   # by digest
    runtimeClassName: gvisor
    nodeSelector: {example.com/pool: boxes}
    tolerations:
      - {key: example.com/pool, operator: Equal, value: boxes, effect: NoSchedule}
    maxRunSeconds: 86400                    # every box's hard time limit; unset is 86400
    size:
      default: {cpu: 500m, memory: 1Gi, ephemeral-storage: 2Gi}   # every box requests at least this
      ceiling: {cpu: "2", memory: 4Gi, ephemeral-storage: 10Gi}   # and is limited at this
    quota: {pods: "8", requests.cpu: "8", requests.memory: 16Gi}  # the box pods together
    apiServer:                              # the kubernetes Service's endpoints
      cidrs: [10.0.0.1/32]
      port: 6443                            # unset is 443
    homes:                                  # optional: each conversation's home kept on a claim
      storageClassName: encrypted-homes     # WaitForFirstConsumer, reclaimPolicy Delete
      size: 10Gi                            # 1Gi to 1Ti; unset is 10Gi
```

The company document places every run in the `kubernetes` cell, with
`default_run_in: kubernetes` and no `local` block, so no run lands on an
engine pod. Every engine pod is given a projected token for its
ServiceAccount, bound to the pod and expiring within the hour, and the
address a box reaches its engine at, the engine's Service on the public
port, as `CREWLET_MCP_BRIDGE_URL` and, where the class sends telemetry,
`CREWLET_SANDBOX_OTEL_RECEIVER_URL`. A harness in a box signs in with a key:
Crewlet refuses a model entry placed in the cell that signs in with a login
kept on the engine host.

The operator keeps every bound the engine works within, on every reconcile,
each an object of the Company's namespace that the Company owns. Their names
are fixed, so one Company of a namespace may run box pods; a second reports
`RuntimeReady=False` and `BoxesOpen=False` with `BoxEngineNotBound`:

- **Shape.** It writes the class's box shape (image, RuntimeClass, node
  selector, tolerations, `maxRunSeconds`, ceiling, disk, the homes' class
  and size and the engine's ServiceAccount) into the ConfigMap
  `crewlet-box-shape`, first, which the admission policy
  `crewlet-operator-box-pods` reads to refuse any pod the engine creates, or
  any pod with the box labels, that does not take it, any claim it makes,
  changes or deletes that is not a box home's, and any exec of the engine's
  into a pod not named as a box: the engine's token, which code
  in an engine pod can read, starts nothing else and runs no command in the
  engine's own pods. The
  policy `crewlet-operator-box-disk` gives every box pod its disk from it.
- **Rights.** Once the other guards are in place it binds the ClusterRole
  `crewlet-box-engine` (pods, exec into them, their homes' claims and
  a list of the quotas) to the
  engine's ServiceAccount with the RoleBinding `crewlet-box-engine`. The
  manager needs the box pods rights for it, which the chart's
  `boxPods.enabled` and `config/box-pods` install
  with the ClusterRole and the policies, and the `manager-writes` admission
  policy holds every RoleBinding it writes to that one grant. A guard or a
  binding the API server refuses holds the engine pods as they are
  (`RuntimeReady=False` and `BoxesOpen=False`, `BoxEngineNotBound`). The
  first binding waits until the box shape has existed for ten seconds, so
  that the box pods policy has read it, and holds the engine pods until then
  (`BoxGuardsSettling`).
- **Network.** The engine pods may reach the API server at `apiServer`,
  which `networkPolicy.egress.exceptCIDRs` would otherwise keep them off, and
  drive their boxes through it alone: the NetworkPolicy `crewlet-boxes`
  admits nothing to a box. A box reaches the cluster's DNS, its engine's
  public port and addresses outside the cluster, and nothing else of the
  engine's, never another box or the API server. One that Ask Crewlet answers
  in reaches nothing at all (`crewlet-question-boxes`).
- **Quota and limit.** The ResourceQuota `crewlet-boxes`, `boxPods.quota`
  scoped to pods with a hard time limit (`Terminating`), which every box pod
  has and no engine pod does, bounds the boxes together and never the
  engine. A Company may set `spec.boxLimit`, a number of box pods with a
  lease that another controller judges, from `status.usageTotals` or
  anything else it counts, and renews. The quota holds to it, never past the
  class's; a limit of no pods, or one whose lease lapsed, closes the quota to
  new boxes (`BoxesOpen=False`, `LimitReached` or `LimitExpired`), and
  running ones finish.
- **Homes.** Where the class sets `boxPods.homes`, the engine keeps each
  conversation's home on a claim of its StorageClass, for the
  conversation's next turn on any engine node. The operator names the class
  to the engine only while it binds at a box's first pod and deletes what
  it releases (`BoxHomesKept`), counts the class's claims with the
  ResourceQuota `crewlet-box-homes`, one home for each box `quota.pods`
  admits beside the namespace's other claims of the class, and deletes the
  homes wherever the engine is not to keep them
  ([Kept homes](../reference/box-pods.md#kept-homes)).
- **Notice.** The engine holds a message a closed quota has no box for as it
  holds one a full quota has none for, and tells its writer that the quota
  has no room, but not why. So while the quota is closed the operator tells
  the company's members, with one
  [notice](https://github.com/crewlet/crewlet/blob/main/docs/guides/operate.md#notices)
  on the engine's limits record, through the operate routes, and removes it
  once the quota opens; `BoxesOpen` says whether they are told.
- **Sweep.** It deletes what an engine that was away left: a box pod a day after
  it finished, so the engine can still count it, and a pod still pending fifteen
  minutes after its creation.

The engine's token creates and deletes pods in the Company's namespace, and
reads no Secret there: give each Company that runs box pods a namespace of
its own with nothing else in it
([The engine's account and its rights](../reference/box-pods.md#the-engines-account-and-its-rights)).

When the class stops setting `boxPods`, the operator withdraws the grant and
deletes the box pods, its notice and its guards, the shape last; when the
Company is deleted it deletes the box pods once the engine has stopped, and
keeps the Company until no box pod is left. Neither ever removes a
finalizer: an object a finalizer holds stays until the finalizer's owner releases it
(`BoxesOpen=False`, `BoxPodsNotWithdrawn`). Every name, label and verb the
engine and admission rely on is in [Box pods](../reference/box-pods.md).

---

## Backups

Each data pod backs itself up. Every six hours the engine writes a verified
copy of all it holds under
`/var/lib/crewlet/store/backups/<company>-data-0`, on its data volume, and it
keeps the newest two and the last of each of the newest three days. The first
is taken within half an hour of the pod's start.

Crewlet needs them for more than recovery: it trims every one of its state
logs only behind a verified backup younger than its
`stream.tracker_retention.backup_max_age`, 24 hours by default, which the
operator leaves as it is
([a company that never backs up never trims](https://github.com/crewlet/crewlet/blob/main/docs/guides/retention.md#a-company-that-never-backs-up-never-trims)).
Without one the logs grow until they reach the ceilings the data volume is
sized for, and the engine then refuses ordinary writes.

**A copy takes only the room the volume has to spare.** The oldest go before
the volume runs short, and one that doesn't fit is skipped. The engine raises
`backup_age` once the newest is older than 24 hours, which
`EngineHealthy=False Alarms` shows, and the data pod's log says why it took
none: `backup_schedule_skipped`, where `no_room` asks for a larger volume
([Growing a company's data volume](#growing-a-companys-data-volume)), or
`backup_schedule_failed`.

**A copy is lost with the volume it is on.** Name a bucket each data pod copies
its backups to ([Off the volume, to a bucket](#off-the-volume-to-a-bucket)), have
the operator hand them to a shipper of yours
([Scheduled backups](#scheduled-backups)), or copy one off every day yourself
(`kubectl cp`).

The class's `spec.engineBackup` sets the schedule for every company of the
class, rendered as the data pod's `backup` ([The data pod's
`crewlet.yaml`](company-document.md#the-data-pods-crewletyaml)). The engine
reads it only at start, so a change restarts each company's data pod.

| Field | Crewlet's | Unset |
|---|---|---|
| `enabled` | `backup.enabled` | on; off in a class that sets `spec.backup` and leaves `spec.engineBackup` out |
| `intervalSeconds` | `backup.interval` | 21600, six hours; at most 43200, half of the 24 hours the trim waits |
| `keepLast` | `backup.keep_last` | 2 |
| `keepDaily` | `backup.keep_daily` | 3 |
| `offsite` | `backup.offsite` | nowhere ([Off the volume, to a bucket](#off-the-volume-to-a-bucket)) |

To take one now, before an upgrade say, run `crewlet backup`, which writes one
into a directory on the data pod's volume without stopping the engine. Like
every command that reaches a
running node it takes the node's address with `-api` and its token from
`CREWLET_API_TOKEN` alone, never a flag, so pipe in the access token the
Company publishes ([Reaching the engine](#reaching-the-engine)); the
directory is named on your machine, so the timestamp is its clock's, in UTC:

```bash
dir=/var/lib/crewlet/backups/$(date -u +%Y-%m-%dT%H-%M)
kubectl get secret acme-api-access -n acme -o jsonpath='{.data.token}' | base64 -d |
  kubectl exec -i -n acme acme-data-0 -- sh -c 'CREWLET_API_TOKEN=$(cat) exec crewlet backup \
    -config /etc/crewlet/crewlet.yaml -api http://127.0.0.1:8080 -dir "$1"' sh "$dir"
```

The engine never deletes a backup you took: delete old ones from the volume,
since they count against its size.

> **Back up the keyring with the volume.** Back up the `<company>-keyring`
> Secret with the volume's copies: one opens nothing without the other.

Crewlet's own guide, [Backups & Restore](https://github.com/crewlet/crewlet/blob/main/docs/guides/backup.md),
covers what a backup holds and how to restore one.

### Off the volume, to a bucket

`spec.engineBackup.offsite` has each data pod copy its backups to an
S3-compatible bucket, as soon as each is finished:

```yaml
spec:
  engineBackup:
    offsite:
      s3:
        region: eu-west-1
        bucket: acme-backups
        prefix: "{{namespace}}/{{name}}/"
      keepLast: 4      # how many of the newest are kept there
      keepDaily: 14    # and the last of each of so many days
```

`s3` takes the fields `spec.objects.s3` does. In the files' own bucket it needs a
prefix beside theirs, such as `backups/{{namespace}}/{{name}}/`; a bucket of its
own, in another account, is better. Each Company names keys of its own
(`spec.engineBackup.credentialsSecretRef`,
[The backups' bucket](../guides/credentials.md#the-backups-bucket)). A pod keeps to
`<prefix><company>-data-0/` there and removes what the two counts let go, so put
no expiry rule on it. A bucket that takes nothing stops no pod: the data pod's
log says why (`backup_copy_failed`), and its dashboard names one that has waited
a day.

What is there needs no engine to be read, and outlives the Company: delete it
yourself when the company's data must go. Crewlet's own guide has its layout and
[the way back](https://github.com/crewlet/crewlet/blob/main/docs/guides/backup.md#restoring-from-a-bucket).

### Scheduled backups

A class that grants the operate routes (`spec.operate`, [The operate
grant](#the-operate-grant)) may have the operator take each company's backups
on a schedule and hand every one to a shipper of the platform's choosing,
which moves it off the node. The data pod then takes none of its own, whose
copies could leave the next one no room, unless the class sets
`spec.engineBackup`; so setting or removing `spec.backup` restarts each
company's data pod.

```yaml
spec:
  operate:
    allowedSources: [10.244.0.0/16]
  backup:
    intervalSeconds: 86400   # a backup a day
    maxAgeSeconds: 129600    # BackupCurrent turns False after 36 hours
    shipper:
      image: registry.example.com/backup-shipper@sha256:...
      env:
        - { name: BACKUP_BUCKET, value: company-backups }
      serviceAccountAnnotations:
        cloud.example.com/identity: backup-writer
      egress:
        - ports: [{ protocol: UDP, port: 53 }, { protocol: TCP, port: 53 }]
          to: [{ namespaceSelector: {}, podSelector: { matchLabels: { k8s-app: kube-dns } } }]
        - ports: [{ protocol: TCP, port: 443 }]
          to: [{ ipBlock: { cidr: 0.0.0.0/0, except: [10.0.0.0/8, 169.254.169.254/32] } }]
```

Once the engine runs (`RuntimeReady=True`) and a backup is due, the operator
checks that the engine announces the `operate.backup` feature
(`GET /operate/capabilities`) and asks the first data pod for one,
`POST /operate/v1/backup` with the operate credential. The engine writes it
under `/var/lib/crewlet/operate-backups` on its data volume and answers once
it is written and verified, which for a
large store takes minutes, so the operator waits for the answer away from
its reconcile. It then runs the shipper as a Job, `<company>-backup-<time>`,
in the namespace the engine runs in:

- **On the engine's node.** The data volume can be mounted by one node at a
  time, so the Job's pod is pinned to the node of `<company>-data-0` by the
  node's name. It takes the class's runtime class, priority class, node
  selector and tolerations, but not its affinity or spread constraints,
  which could keep it off that node.
- **The backups and nothing else.** Only the volume's `operate-backups`
  directory is mounted, at the path `CREWLET_BACKUP_DIR` names, writable
  because the shipper removes each backup it shipped; the store beside it is
  not in the pod. The pod runs as the engine's user and group, which own what
  the engine wrote, with a read-only root filesystem and no capabilities.
- **Its own identity.** It runs as the ServiceAccount `<company>-backup`,
  with `serviceAccountAnnotations` and no Kubernetes token mounted. Grant it
  the destination through your cloud's workload identity, never a credential
  in `env`. Where your cloud binds an identity to a namespace and
  ServiceAccount by a record of its own rather than an annotation, make that
  record for each company's `<company>-backup`.
- **Its own network.** The NetworkPolicy `<company>-backup` admits nothing to
  the shipper's pod and lets it out only by `egress`, so list the cluster's
  DNS, the destination and your cloud's workload identity endpoint.
- **What it is given.** `CREWLET_BACKUP_DIR`, `CREWLET_COMPANY` (the
  Company's name), `CREWLET_NAMESPACE` (the namespace it runs in),
  `CREWLET_BACKUP_TAKEN_AT` (the `taken_at` of the backup the Job is for,
  verbatim as the engine answered it, in RFC 3339 to the engine's fraction of
  a second; unset for a Job that only drains a full directory) and the
  class's `env`; a class may set no variable starting `CREWLET_`. Each backup
  the engine finished is a directory there holding `manifest.json`, which
  the engine writes last; one without it is a backup still being written or
  one that failed.

The shipper ships every finished backup and removes each once it has verified
the copy. It exits `0` once the one `CREWLET_BACKUP_TAKEN_AT` names is
shipped, so a Job that succeeds proves that backup was shipped; another backup
it could not ship is its own to report, and does not fail that Job. A Job that
only drains the directory exits `0` once every backup there is shipped. It
exits `3` when no backup taken at that time is on the volume (shipped or
removed before), which fails the Job at once. Any other
exit fails the Job after one more try (a pod the cluster took away is not
counted), and what the shipper printed last is the failure's message. While a
Job runs, the operator asks for no other backup. Past
`shipper.activeDeadlineSeconds`, an hour by default, the Job is stopped. The
newest finished Job is kept for you to read, for up to a week.

A running shipper holds the data volume on its node. If `<company>-data-0` is
made again and is pending, or is placed on another node, it cannot attach the
volume until the shipper ends, so the operator stops the Job at once and
records a failure. Nothing is lost: the shipper removes a backup only once
every object of it is verified, and a later Job ships it.

A Company's first backup is due at an instant within the first
`intervalSeconds` that its UID decides, recorded once as
`status.backup.firstDueTime`, so the Companies a class turns backups on for at
once are spread over the interval instead of all asking at the same time. A
class that stops taking backups clears both `firstDueTime` and
`lastAttemptTime`, so turning them on again spreads its Companies the same
way. Each later one is due `intervalSeconds` after the last attempt, or a
quarter of that after a failure, never sooner than 15 minutes. After a failed
shipment the next attempt ships the same backup again with a new Job, without
asking the engine for another: a new full backup on every failed attempt would
fill the data volume while shipping fails. The operator asks for a new backup
once the last one is shipped, or once its shipper exits `3`. A directory
already holding the engine's limit of backups (three by default) refuses the
next one; the operator then runs the shipper alone, to ship what is there and
make room, and asks again after the shorter wait. The status says what came of
it:

| Field | What |
|---|---|
| `status.backup.lastAttemptTime` | When the operator last asked the engine for a backup, or ran a shipper again for one taken but not shipped; cleared once the class takes none. |
| `status.backup.firstDueTime` | When the Company's first backup is due, recorded once its class takes backups for it, and cleared once it takes none. |
| `status.backup.lastTakenAt` | When the engine took the newest backup it was asked for: its manifest's `taken_at`, verbatim, which a Job that ships that backup again is given. |
| `status.backup.lastSuccessfulTime` | When the engine took the newest backup a shipper shipped: the age `BackupCurrent` measures. |
| `status.backup.lastFailureTime`, `lastFailure` | When the last backup that could not be taken or shipped failed, and why: the engine's refusal, or the shipper's last words. |
| `status.backup.job` | The newest backup's Job. |

`BackupCurrent` compares the newest shipped backup's age with `maxAgeSeconds`:

| Status | Reason | When |
|---|---|---|
| True | `Current` | The newest shipped backup is younger than `maxAgeSeconds`. |
| False | `Stale` | It is older. The message names the last failure since, if any. |
| Unknown | `NotYetShipped` | None was shipped yet, and the Company is younger than `maxAgeSeconds`. |
| False | `NeverShipped` | None was shipped, and the Company is older than `maxAgeSeconds`. |
| False | `Unsupported` | The engine announces no `operate.backup` feature, so it takes no backup, and no shipped backup is younger than `maxAgeSeconds`. Run an engine release that serves `POST /operate/v1/backup`. |

Each message stays the same until the condition changes, so the status is not
rewritten on every look.

`Ready` does not include it: a company without a recent backup still runs,
and the condition is what to alert on. A suspended Company takes no backup,
so its condition turns `Stale` in time. A class that stops setting
`spec.backup` has the operator delete the Jobs, `<company>-backup` and its
NetworkPolicy, and drop the condition; the backups already on the volume
stay there, and unless `spec.engineBackup` says otherwise each data pod backs
itself up again. Each shipper Job counts against the namespace's quota and limits
beside the engine, so leave room for it (`shipper.resources`).

Back up the `<company>-keyring` Secret too: the shipper ships what the engine
wrote, which opens nothing without the keyring.

---

## Reaching the engine

A consumer in the cluster reads the Secret `status.apiAccessSecretRef` names
and sends its `token` as a bearer token to its `url`, from a pod the class's
`networkPolicy.apiConsumers` admit when the class isolates the engine.
The token holds Crewlet's `admin` grant, which takes in every app, so whoever
holds it can rewrite the company document where the operator does not manage
it, reveal every value in the secret store, platform model keys included, and
invite or create the company's people. Grant read on that Secret by
`resourceNames` to whoever may do that, and to no one else.

The `nimbus-engine` Service routes only to a ready pod, and an engine is ready
only once it runs a document; a client that has to reach an engine before
that, as the operator does to apply the first one, addresses the pod directly
through the headless Service:
`http://nimbus-data-0.nimbus-data.<namespace>.svc:8080`.

### A class that publishes no access token

An EngineClass with `spec.accessToken: None` gives its companies' engines the
operator's own token alone: the operator mints no access token, writes no
`<company>-api-access`, leaves `status.apiAccessSecretRef` unset, and takes
away an access token and its Secret that an earlier setting of the class left,
restarting the data pod onto a `crewlet.yaml` without it.

The operator keeps its own token and the operate credential in its own
namespace, as the Secrets `<company namespace>.<company>-api-tokens` and
`<company namespace>.<company>-operate`, where the chart's tenant-access role
reads no Secret, and deletes the copies beside the engine. The data pod's
`crewlet.yaml` holds the SHA-256 of each and never the value (the operator's
token as `api.auth.tokens[].token_sha256`), so neither the bootstrap Secret
nor the engine pod, where the tenant's code runs, holds a credential to the
API. A class switched to `None` mints both anew there, since the earlier ones
were readable beside the engine, and one switched back to `Publish` mints
them beside the engine again. The operator's namespace must not be one the
platform lets a tenant read Secrets in.

A token the class withdrew stops working on every return of a reconcile of a
Company that is not being deleted (whose deletion stops the engine anyway), an
error or a crash of the reconcile included, from the first read of the
Company's namespace on, whatever else keeps the operator from writing the
data pods a new `crewlet.yaml`: a hold, an object in its way that it does not
own, a Company that is not accepted, a suspension. It acts on what each pass finds, never on a condition an earlier
pass stored: a suspended engine whose pods still run is stopped there and
then, seat pods first. It stops first and cleans up after, so a failing
cleanup never keeps a withdrawn token admitted. Each time, it removes its
credentials and `<company>-api-access` from beside the engine and unsets
`status.apiAccessSecretRef`, and writes that to the Company's status even when
the rest of the reconcile failed. It records in `status.apiTokens`, which only it
writes, the class the data pods' `crewlet.yaml` was written under and the id
and SHA-256 of each token it admits, and decides from that record alone,
never from the bootstrap Secret:

- While the `crewlet.yaml` in the data pods' template still admits a
  withdrawn token, the engine is stopped (`RuntimeReady=False`,
  `AccessTokenWithdrawn`) until the operator can write one without it, and
  the condition says so on every pass, after the pods are gone too.
- A data pod still on an earlier template that admits one is deleted, to come
  back on the current one. The StatefulSet is read from the API server first,
  so a pod already on the current template is never taken.
- The class judged is the one the Company names while it is accepted, and
  otherwise the one the template was written under, whatever the Company
  names then. A Company with nothing recorded (as after an upgrade) records
  the class it is accepted under on its first pass, held or not, so its
  template is judged by the class it is first accepted under: naming a
  class that does not exist, or one that does not admit the namespace,
  does not keep a token working when the class it ran under stops
  publishing, and a change of that class reaches the Company at once.
- Where neither is known to exist, the Company is judged as under a class
  that publishes no token, never skipped: fail closed. That is so when no
  class is recorded (as for a Company the operator ran before it kept this
  record, after an upgrade) and the class it names does not exist, and when
  the recorded class was deleted and the named one does not exist either. Its
  engine is then stopped and its published token and Secrets beside the
  engine removed, until a class it names exists. A class that cannot be read
  (the API server or the cache failing) proves nothing missing: the pass acts
  on nothing and tries again.
- An unfinished rollout whose earlier tokens would be more than the record
  holds (16) stops the engine (`RuntimeReady=False`, `TokenRecordFull`) until
  no data pod runs an earlier `crewlet.yaml`, rather than forget one.

The engine's Secrets are beside the Company, in the tenant's namespace. None
of them holds a credential to the API, and no `crewlet.yaml` the operator
wrote keeps a withdrawn token admitted. But a tenant who can write Secrets
there, as the chart's tenant-access role can, can rewrite
`<company>-bootstrap` and have the data pods admit a token of its own the
next time they start, as it can rewrite every other Secret the engine runs
on. That is by design: such a tenant administers its engine
([What a tenant can
read](../guides/multi-tenancy.md#what-a-tenant-can-read)). Where nobody but
the company's own people may reach the API, give the tenant no right to
write Secrets in its namespace, and keep the Company under a class that
publishes no token: a tenant may name any class that admits its namespace
(or none, for the default class), and under one that publishes a token it
receives a freshly minted one. The classes' `allowedNamespaces` decide which
a tenant may take.

That is the API alone. The tenant's code in the engine pod still reads the
`crewlet.yaml` and the keyring, so it can open the secret store on the data
volume.

Such a class needs an engine image of Crewlet v1.1.0 or later, the first to
admit `token_sha256`, and the class is the authority: it never falls back to
publishing a token. Where the image the data pods would run (after any
`spec.runtime.version` the class allows, and after a downgrade it refuses) is
tagged with an older version, the engine is not run: it is stopped, or not
started (`RuntimeReady=False`, `AccessTokenModeUnsupported`, naming the
version). One reading of versions serves this and the downgrade floor: a
tag of two parts reads as its `.0` release (`v1.0` is `v1.0.0`), and a
pre-release orders before its release, so `v1.1.0-rc.1` is refused. A
version a Company names in `spec.runtime.version` must be one: `v1`,
`V1.0.0`, `v1.0.0_1`, `v01.0` and `main` are refused there, failing closed.
Only the class's own image may carry a tag that is no version (`main`, a
digest), which is taken as able, and the platform answers for it.

So raise the class's engine image to v1.1.0 or later, and every version its
Companies name with `spec.runtime.version`, before switching it to `None`.
The class reports `AccessTokenModeSupported=False`,
`EngineVersionsUnsupported` while its image is older, or while it allows
`spec.runtime.version`, with which a Company may name an older one.

A Secret the operator did not make, left where the class's other mode keeps
the credentials (a supplied `<company>-api-tokens` beside the engine under
`None`, or one in the operator's namespace under `Publish`), is neither read
nor deleted; the Company reports it as `CredentialsPlaced=False`,
`CredentialsLeftBehind`, naming it, until it is gone.

```yaml
apiVersion: crewlet.ai/v1alpha1
kind: EngineClass
metadata:
  name: standard
spec:
  accessToken: None
  operate:
    allowedSources:
      - 10.244.20.0/24      # the pod range of the node pool that runs only
                            #   the operator
```

Such a class must grant [the operate routes](#the-operate-grant) (the API
refuses `accessToken: None` without `operate`), because the operator then
reads each engine's status through them, with the credential it minted, and
not with its own admin token:

| What the operator reads | Admin route it would read | Operate route it reads instead |
|---|---|---|
| The node's status, posture, applied epoch and whether anybody has joined (`ConfigApplied`, `IdentityClaimed`) | `GET /health` | `GET /operate/v1/health` |
| Every node's alarms and runs, the seats' leases and the activation (`EngineHealthy`, the seats' placement) | `GET /fleet` | `GET /operate/v1/fleet` |
| Each integration's state (an Integration's `Healthy`) | `GET /integrations` | `GET /operate/v1/integrations` |

The operate integrations read carries each tool's state and label and never
the engine's reason, so an Integration's `Healthy` message under such a class
says less about why a tool needs attention. When a read through the operate
routes fails (a `401` or a `404` that does not go away), no condition keeps
its last answer: `EngineHealthy`, `IdentityClaimed`, `OperateServed` and each
Integration's `Healthy` turn `Unknown`, `OperateReadFailed`, the message
naming the route and the status it answered. The operator's own token stays in
the engine for what only it can do: writing the company document and the
secret store, pausing seats, and reading where a founder seed's invitation
stands, which no operate route answers.

What such a platform reads about a company it reads from the Company's
status, which the operator writes from what it reads of the engine:
`RuntimeReady`, `ConfigApplied`, `EngineHealthy`, `IdentityClaimed` and
`OperateServed`. A company's first person comes from its founder
seed ([Or seeded with the
Company](../guides/people.md#or-seeded-with-the-company)), which
`IdentityClaimed` points at while nobody has joined. Switching the class back
to `Publish` mints a new access token and publishes it.

---

## See also

- [Exposure and Network Policy](../guides/exposure.md) — the routes and policies, set up
- [Choosing Where Seats Run](../guides/topology.md) — whether a company needs seat pools
- [How the Document Is Applied](applying.md) — the half that configures the engine
- [Crewlet's backups](https://github.com/crewlet/crewlet/blob/main/docs/guides/backup.md) — what a backup holds and how to restore one
