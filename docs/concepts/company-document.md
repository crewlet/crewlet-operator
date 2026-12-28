# What the Engine Is Given

The operator renders two documents from the `crewlet.ai` objects: the company
document the engine runs, and the `crewlet.yaml` each engine pod boots from.

The **company document** (Crewlet's Tier B: the company, its org chart,
models, tools and integrations) is applied over the engine's API. Each engine
pod's **`crewlet.yaml`** (Tier A: how the node boots), a data pod's or a seat
pool's, is kept in a Secret and mounted into the pod. This page says what they
contain, so that what the engine reports can be traced back to an object.

```mermaid
flowchart LR
    subgraph objects["crewlet.ai objects"]
        CO["<b>Company</b>"]
        PARTS["<b>Unit · Seat · LLMProvider</b><br/><b>MCPServer · Integration · Schedule</b>"]
        EC["<b>EngineClass</b><br/><i>platform providers, pods</i>"]
    end
    R{{"<b>render</b><br/><i>the same objects,<br/>the same bytes</i>"}}
    CO --> R
    PARTS --> R
    EC --> R
    R -->|"Tier B, over the API,<br/>applied whole"| DOC["<b>Company document</b><br/><i>org chart, models, tools,<br/>integrations</i>"]
    R -->|"Tier A, in a Secret,<br/>read at start"| BOOT["<b>crewlet.yaml</b><br/><i>the data pod's,<br/>each seat pool's</i>"]
    SEC[("<b>Secrets</b><br/>the referenced keys")] -->|"values, pushed"| STORE[("<b>Secret store</b><br/>encrypted, in the engine")]
    DOC -.->|"references by name"| STORE
```

Both documents are rendered deterministically: the same objects always give
the same bytes, whatever order the API server lists them in. Keys are
sorted, units and their child units are ordered by `metadata.name`, seats by
handle, and model providers and tool servers by name.

---

## The company document

| Object | Becomes |
|---|---|
| `Company` | `name`, `mission`, `vision`, `policies`, `timezone`, `tracker`, `knowledge`, `inbox`, `atlas`, `diagnostics`, `chat`, `token_budget`, `providers.sandbox`, `providers.llm_order`, `providers.llm_fleets` (each of `spec.llm.fleets`), `integrations.check_interval_seconds`, `modules`, `mcp_registry`, and one top-level key per `spec.engineConfig` entry |
| `EngineClass` | `providers.llm.<name>` for each of its `platformLLMProviders`, when the Company sets `spec.llm.usePlatformProviders`; its `state_dir` is `/var/lib/crewlet/llm-harness-platform/<name>`, on the data volume |
| `LLMProvider` | `providers.llm.<metadata.name>`; its `state_dir` is `/var/lib/crewlet/llm-harness/<loginName>`, on the data volume |
| `MCPServer` | one entry of `mcp_servers`, named by its `metadata.name` |
| `Integration` | one of `integrations.slack`, `github`, `jira`, `confluence`, `aws`, `google_cloud`, `google_analytics`, `google_ads`, `search_console`, `google_play`, `admob`, `adsense` and `atlassian`, or a module's connection, by its name; a Seat it names (Google Analytics', Google Ads', Search Console's, Google Play's, AdMob's and AdSense's `approverRefs`) by the seat's handle |
| `Unit` | one entry of `units`, or of its parent's `children` |
| `Seat` | one entry of its Unit's `roles`, or of the top-level `roles` when it has no Unit; its `spec.integrations` are the role's `integrations`, one block per vendor or connected module, each with its `enabled`, and without the credentials it gives a module, which the operator hands to the engine apart |
| `Schedule` | one entry of the `schedules` of the Seat's role or the Unit it targets, named by its `metadata.name` |

Where the engine is reached is not part of the document: the engine reads its
addresses from the data pod's `crewlet.yaml`
([below](#the-data-pods-crewletyaml)), since its sign-in and the origin it
accepts a person's write from are decided before any document is loaded.

### The charter

`spec.mission`, `spec.vision` and `spec.policies` are the company's charter,
which every seat reads word for word on every turn. The API holds them to
[Crewlet's bounds](https://github.com/crewlet/crewlet/blob/main/docs/concepts/configuration.md#mission-vision-and-policies),
counted in characters on the value with the space around it trimmed, as the
engine counts them:

| Field | Bound |
|---|---|
| `mission` | at most 1024 characters, on one line |
| `vision` | at most 2048 characters; paragraphs allowed |
| `policies` | at most 25 |
| each policy | at most 1024 characters, on one line, not blank, and not a repeat of another |

A line break is a line feed, a carriage return, a vertical tab, a form feed,
U+0085, U+2028 or U+2029, judged on the trimmed value, so a trailing newline
is not one.

**Only a change is judged**, as Crewlet judges a charter, so a Company written
before these bounds is never locked out of its settings:

- the mission and the vision when an update changes them (the space around
  them aside), and every field on create;
- a policy only when the Company did not already hold it, so reordering and
  removing policies are never refused; the count only when it passes 25 and
  grows; a repeat only when the update adds a copy.

An update that leaves a faulty field as it was, or changes any other field,
is admitted; one that edits a faulty part and leaves it at fault is refused
naming the rule. The fields keep the `maxLength` and `maxItems` they had
before (2048 for `mission`, 8192 for `vision`, 64 policies of 2048), so a
Company written under them stays valid; those also bound the rules' cost.

One difference is forced by the API server's budget for a rule's cost: the
API recognises a policy it already held, and a repeat, by its **exact** text,
where Crewlet compares them trimmed. Two policies that differ only in the
space around them are admitted here and refused by Crewlet's write, which the
Company reports as `Applied=False` with Crewlet's message.

### Names and identities

- A Unit's `metadata.name` is its Crewlet `id`, and its `displayName` (or,
  unset, its `metadata.name`) its Crewlet `name`.
- A Seat's handle is always written out (`spec.handle`, or its
  `metadata.name`), so its identity never depends on how Crewlet would derive
  one from its name. Its Crewlet `name` is its `displayName`, or its handle,
  and its `title` (what it does, such as "Platform Engineer") is Crewlet's
  `title`, written only when set.
- A unit's `lead` names its Seat by **handle**, and a seat's `manages`
  entries name a Seat by handle and a Unit by its `metadata.name`, its key.
  Crewlet refuses anything else there, and holds no display name unique, so
  two Seats or two Units may share one. It reads a token that is both a
  seat's handle and a unit's key as the seat, so a Seat that manages a Unit
  whose name is another Seat's handle cannot be rendered (see below).
- Each Seat's `spec.email` is its own: Crewlet finds a seat by its address,
  compared lower-cased and with any plus tag dropped, and refuses two seats
  that declare one.

### Models

`providers.llm_order` is written out in full: the Company's `spec.llm.order`,
then its own `LLMProvider`s by name, then the class's platform providers by
name. A seat with no `default` chain runs on the first one alone: Crewlet
tries no other provider of the order when that one fails or sits out a spent
plan, so a seat that needs a fallback names a chain. No provider may be named
`default`, since Crewlet would run every such seat on the provider keyed
`default` instead, whatever the order says.

Each Seat's `spec.llm` becomes Crewlet's per-phase `llm` mapping, each chain
naming providers by their key in `providers.llm`.

Each of the Company's `spec.llm.fleets` becomes an entry of
`providers.llm_fleets` under its `name`: its `displayName` (else its `name`)
as `name`, its `strategy` lower-cased, its `members` by their key, and its
`thresholdPoints` as `threshold_points`. A chain, or the assistant's `model`,
that names a fleet (`kind: LLMFleet`) is written `fleet:<name>`, alone, and
Crewlet picks the member with room for each piece of work. `default-fleet`
exists without being listed, with no members, as Crewlet synthesises it; it
is written only when the Company lists it, since Crewlet never serves the
synthesised one, so drift against the running revision stays clean. Once it
has a member, a seat with no `default` chain runs on it rather than the head
of `llm_order`. A fleet with no members is valid: a seat or Ask Crewlet on it
waits until one joins, and the engine says so as an advisory. Crewlet holds a
fleet's members to one harness in the dry run before every apply, reported on
the Company.

The Company's `spec.assistant` becomes Crewlet's `assistant` block, its
`model` naming one provider by its key exactly as a seat's chain does; unset,
the block has no `model` and Ask Crewlet is off. A provider it names that the
document does not hold blocks the document, as a seat's does, because Crewlet
refuses such a model where `llm_order` would only drop the key. Crewlet runs
that provider for Ask Crewlet with its web tools off whatever its `webTools`
says, so a provider's stance is its seats' alone: `webTools: Denied` becomes
its entry's `overrides: {web_tools: denied}`, the one profile override the
API offers
([Running Seats on a Harness](../guides/harnesses.md#a-provider-for-ask-crewlet)).
Its `tokenBudget` becomes the block's `token_budget`, and its `instructions`
the block's `instructions`, each preset in Crewlet's spelling (`Brief` is
`brief`, `TLDR` is `tldr`). Nothing configures Ask
Crewlet's web: the engine reads any public https page for it, with no
credentials, and it searches through a run of its own model's harness with
that harness's web search alone, where the harness has one
([Running Seats on a Harness](../guides/harnesses.md#a-provider-for-ask-crewlet)).

### Gitlet

[Gitlet](https://github.com/crewlet/crewlet/blob/main/docs/concepts/gitlet.md),
the engine's own git host, which keeps the company's git repositories in the
engine (its top-level `code` block: `backend`, `repos`, `limits`), is not
offered in v1alpha1, and the API refuses a `spec.engineConfig` entry named
`code`. Gitlet serves its repositories only from a node with the `gitlet` role
and a cache of them on its volume, and no pod the operator runs has either:
a document that set the block would declare repositories nothing can clone
or push. The tier a seat's role caps its work on Gitlet at (Crewlet's
`code.access`) belongs to Gitlet, so no Seat field states one and the render
writes none. A seat's access on GitHub is its
`spec.integrations.github.permissions`, the permissions its GitHub App is
registered with.

### Email

The Company's `spec.email` becomes Crewlet's top-level `email` block, which gives
every agent an address at the engine's own mail server
([Email for a Company's Agents](../guides/agents-email.md)). It is written only
where the EngineClass offers email (`spec.email`) and the engine has it; a
Company that sets it anywhere else holds its document (see [What blocks a
document](#what-blocks-a-document)). Every key is written under Crewlet's name:
`serverName` as `server_name`, `outgoingName` as `outgoing_name`,
`postmasterRef` as `postmaster`, naming its Seat by handle, as each of
`systems` names its `agent`, `signUps` as `signups`, and the relay's password as
a reference to the engine's secret store. The two checks' models are written as
a seat's chain writes one: a provider by its key, a fleet as `fleet:<name>`. A
Seat's `spec.emailBudget` becomes its role's `email_budget`, and is left out for
an engine without email, since such an engine refuses the key.

Turning email on or off changes `enabled` in this document and nothing else: no
object of the runtime and no pod reads the switch
([ADR-0021](../../adr/0021-set-email-up-once-and-let-the-switch-open-it.md)).

### Schedules

A Schedule is written into the entry of what it targets: a Seat's role, or a
Unit. Within one, schedules are ordered by `metadata.name`, which is also the
schedule's Crewlet `name`, half of the identity the engine claims each fire
under; since a `metadata.name` never changes, editing a Schedule never lets a
fire run twice.

The name is also the schedule's **session line**. Crewlet keeps a schedule as
a conversation of each seat that runs it, so each fire continues the session
the schedule's previous fire left on that seat, and is told how the earlier
fires ended, while `turn_engine.conversation_session.retention_days` keeps
that session (30 days unless `spec.engineConfig` sets `turn_engine`); every
request of its run pays for that context. A Schedule of another name, which
is what renaming one makes, starts its line afresh, and so does moving it
between a `seatRef` and a `unitRef`; one deleted and created again under the
same name, on the same seat or unit, continues the line while the retention
still keeps its last session; and an edit to its `prompt`, `schedule`,
`timeZone`, `timeoutSeconds`, `suspend` or `catchUp` keeps it
([Each fire continues the last fire's session](https://github.com/crewlet/crewlet/blob/main/docs/concepts/scheduling.md#each-fire-continues-the-last-fires-session)).

| Field | Crewlet's | Notes |
|---|---|---|
| `spec.schedule` | `cron` | Five fields. The API checks the shape; the engine's dry run checks each field's values against the grammar its scheduler evaluates with |
| `spec.timeZone` | `timezone` | Unset fires on the company's clock (`timezone`, from the Company's `spec.timeZone`) |
| `spec.prompt` | `task` | |
| `spec.target.fanOut` | `target` | `each` or `lead`; a unit's schedule only. Unset is Crewlet's own default, `each` |
| `spec.suspend: true` | `enabled: false` | Unset or `false` is left out: Crewlet's default fires the schedule |
| `spec.timeoutSeconds` | `timeout_seconds` | Unset is Crewlet's default, 1800 seconds |
| `spec.catchUp` | `catchup` | Unset is Crewlet's default, `true` |

Crewlet refuses a schedule on a person's seat, since it runs no turn for a
person: a Schedule whose `target.seatRef` names a Human seat holds the
document, and reports `ResolvedRefs=False` with the reason `HumanSeat`. The
mistakes only the engine can see — a cron value out of range, a zone it
cannot load, `Each` on a unit with no agent seat directly in it, `Lead` on a
unit whose lead is a person — are refused by its dry run at the schedule's
own place in the document, and so reported on the Schedule.

The engine does not report when a schedule last fired in a form a status
field could carry: its record of the fires it dispatched is each node's own
table, which the answering node serves, while the fleet's claim on each fire
is internal to its coordination store. A Schedule therefore has no
`lastScheduleTime`; the engine's dashboard (**Company › Schedules**) shows
each schedule's next fire and its history.

### Placement

Every agent seat runs in a pool: the one its Seat's `spec.placement.pool`
names, or else the Company's `spec.topology.defaultSeatPool` (`data` unless
it says otherwise). `data` is the data pods; any other pool is one of the
Company's `spec.topology.seatPools`, stateless pods that run seats and hold
nothing (see [A seat pod's `crewlet.yaml`](#a-seat-pods-crewletyaml)). Each
agent seat is rendered with Crewlet's `role.placement`, a hard pin: the engine
runs the seat only on a node carrying every label it names, and never widens
it, so a seat whose pool has no pod runs nowhere and its messages wait.

| The seat is placed in | Its `placement` | The `node.labels` of the pods that run it |
|---|---|---|
| `data` | `{labels: {crewlet.ai/pool: data}}` | the data pods: `{crewlet.ai/pool: data}` |
| a Shared pool `P` | `{labels: {crewlet.ai/pool: P}}` | every pod of `P`: `{crewlet.ai/pool: P}` |
| a PerSeat pool, as seat `h` | `{labels: {crewlet.ai/seat: h}}` | the seat's own pods: `{crewlet.ai/seat: h}` |
| a pool `U` the Company does not declare | `{labels: {crewlet.ai/undeclared-pool: U}}` | none: no pod carries the label |

Every agent seat is pinned, those on the data pods included: an unpinned
seat could land on any pod that runs seats, a seat pod among them, which
cannot serve everything a data pod does (a tool bridge on loopback for a
`Direct` executor run, a login kept as a credential bundle; see
[Running seats on a harness](../guides/harnesses.md#seat-pools)).
Every pod that runs seats carries exactly one of these labels, so the operator
can read where a seat runs, and whether its pool is settled, off one workload
per pod. Which of a pool's pods runs a seat is Crewlet's to decide, by [what the
seats' runs use and what each pod has for
them](https://github.com/crewlet/crewlet/blob/main/docs/concepts/seat-ownership.md#placement).
Pins are literal values, since Crewlet expands no `${NAME}` in a
placement. Human seats are never run by the engine and have no placement.

A seat in a pool the Company does not declare is pinned to a label of its
own rather than to `crewlet.ai/pool: U`, because the pods of `U`, once the
Company declares it, carry that label: the engine would place the seat on
them under the revision it already runs, before a revision placing it there
had been checked against what those pods can run (a harness login kept as a
credential bundle holds that revision; see [What blocks a
document](#what-blocks-a-document)). The label is no pool's either, so it
keeps no seat pool's StatefulSet running and opens no listener on the data
pods.

### Credentials

Every credential position holds a reference, `${NAME}`, to an entry of the
engine's encrypted secret store, never a value. Each referenced Secret key
gets its own entry, whose value the operator pushes into the store.
[Credential Positions](credentials.md) lists every position and the field
that fills it.

---

## The data pod's `crewlet.yaml`

The data pod holds the company's estate, serves the API on port 8080
(`api.port`), the routes outside parties call on port 8081 (`api.public`,
which every data pod opens, whatever its class routes), and, while the
company has an artifact origin, artifacts on port 8082 (`api.artifacts`), runs
the background workers and runs the seats placed in `data` (`node.roles:
[data, ingress, seats, workers]`, with `mail` beside them where the class [offers
email](../guides/offering-email.md), and `node.labels: {crewlet.ai/pool: data}`),
as many of their turn segments at once as the class's
`data.maxConcurrentTurns` says (`node.max_concurrent`, left to the engine's
default of 32 when it says nothing).
Its `crewlet.yaml` is shaped for a company that adds seat pods, so that
adding them moves nothing on the data pod's disk: coordination is Crewlet's
replicated `embedded-kv`, and the event stream is persisted on the data
volume under `/var/lib/crewlet`.

It names its writer, `node.managed_by: crewlet-operator`, as a seat pod's
does. The engine then [changes nothing in its own
file](https://github.com/crewlet/crewlet/blob/main/docs/guides/node-settings.md#when-another-tool-writes-the-file)
and sends whoever asks it to the operator: a setting of an engine is changed
on its EngineClass or its Company.

It tells the engine where it is reached, which Crewlet requires of a node
that serves its API and reads only at start:

| Key | Where it is reached | From |
|---|---|---|
| `api.external_url` | Where a browser reaches the engine: its dashboard and its people's sign-in. The engine takes from it the origin a person's write must come from, whether the session cookie is `Secure`, and every link a person follows, an invitation's included. | The Company's `status.endpoints.dashboardBaseURL`: its `spec.exposure.dashboardBaseURL`, else the class's API route, else `http://localhost:8080`, the address `kubectl port-forward` serves it at |
| `api.public.external_url` | Where vendors and sandboxes reach the public listener: the base of every webhook address and app manifest the engine builds. | The Company's `status.endpoints.publicBaseURL`, else the listener's address inside the cluster, `http://<company>-engine.<namespace>.svc:8081`, which no vendor reaches |
| `api.auth.allowed_origins` | Another origin a browser reaches the engine on. | The class's API route, when the Company's `spec.exposure.dashboardBaseURL` is somewhere else |
| `api.artifacts.external_url` | Where a browser reaches the artifact listener (`api.artifacts.port: 8082`), written only for a company that has one. | The Company's `status.endpoints.artifactsBaseURL` ([ADR-0007](../../adr/0007-open-the-artifact-origin-only-where-it-is-reached.md)) |

A change of any of them restarts the data pod
([ADR-0006](../../adr/0006-tell-the-engine-an-address-it-is-reached-at.md)
records why each is chosen as it is). Crewlet refuses to start on an address
of a shape no client can use, such as a browser's address whose host a
browser rewrites before it sends it or a port outside 1 to 65535: the API
refuses each where a Company or its class states it, and the operator holds
the pods back on one it derives (`RuntimeReady=False AddressRefused`;
[Where people reach the
dashboard](../guides/exposure.md#where-people-reach-the-dashboard)).

When the EngineClass's `seatPools.policy` is `Allowed`, the data pod also
opens the leaf listener seat pods join the event stream through
(`stream.leaf.port: 7422`), from its first start and whether or not the
Company has a pool yet: the class decides it, not the Company, so a company
that adds its first pool restarts nothing, and a class that changes its
policy restarts its companies' data pods. Like every port of Crewlet's
embedded broker, the listener admits a link only when it presents a key
derived from the company's keyring, which the operator writes into every
data pod's and seat pod's `crewlet.yaml`: each pod presents the active key
and accepts every key of the keyring it started with. The link carries no
TLS ([The fleet's broker admits only its own
nodes](https://github.com/crewlet/crewlet/blob/main/docs/guides/deployment.md#the-fleets-broker-admits-only-its-own-nodes)).

The event stream is given three quarters of the data volume
(`stream.store_max_bytes`), measured from the size the pod's volume claim
requests. Left unset, Crewlet would take three quarters of the free space it
finds on the filesystem, which is the volume only when the volume is a disk
of its own: a provisioner that carves claims out of one node filesystem
(local-path, hostPath, kind's default) shows every engine on the node the
node's whole free space, and engines that share it over-commit it until the
last one is refused with `insufficient storage resources available`. A fresh
node reserves what it keeps on the stream when it starts, and refuses to boot
on a stream that cannot hold it
([the minimum room for a fresh node](https://github.com/crewlet/crewlet/blob/main/docs/guides/deployment.md#the-minimum-room-for-a-fresh-node)):
the ceilings of its fourteen state logs, 8455716864 bytes at their smallest
(Gitlet's code log and the agents' email log among them, which a node reserves
whether or not the company hosts code or has email), and, with the class's
`objects.backend` `NATS` (the default), the object store's bucket beside them
at a quarter of the stream, 11274289151 bytes in all. So an EngineClass's
`data.storage.size` is at least `14Gi`, whose three quarters is 10.5 GiB, or
`11Gi` for a class that keeps its files in S3. That is the least that boots:
the mailboxes and the coordination buckets grow into what is left. Nor does
Crewlet start on more than 64 TiB, a guard against a unit mistake rather than a
limit on the volume, so a volume larger than about 85 TiB gives the stream
64 TiB and leaves the rest to the store and its snapshots.

It holds the node's credentials as values: every key of the secret store's
keyring, and
the object store's keys when the class keeps files in S3 and the Company
names its own (`spec.objects.credentialsSecretRef`), the keys of the bucket its
backups are copied to (`spec.engineBackup.credentialsSecretRef`), and the key it
signs its platform mail with when the class relays it (`spec.platformMail`). That is why it lives in a Secret,
`<company>-bootstrap`, and why the pod mounts that one key of it, readable
by the engine's user alone. Its one reference is `${CREWLET_NODE_ID}`, the
pod's name and the node's stable identity, which the pod's environment
carries. The API tokens (the operator's own, and the one published for
consumers in `status.apiAccessSecretRef`, unless the class's `accessToken` is
`None`) are written as their SHA-256 alone (`api.auth.tokens[].token_sha256`),
which opens nothing, on every engine that reads that; an engine older than
the first that does is given the tokens themselves ([Rendered for the engine
it runs](#rendered-for-the-engine-it-runs)).

It tells every engine to log JSON (`logging.format: json`), one object a line,
which a cluster's log collector parses as it parses the operator's own lines;
the engine's default is columns and colour for a person at a terminal. A seat
pod's `crewlet.yaml` says the same.

> **None of these credentials is an environment variable, on purpose.** Crewlet
> resolves a `${NAME}` in the company document from its secret store and then
> from its process environment, and it does so in fields that hold no
> credential as well, such as an MCP server's `url` or a model's name. A
> credential in the engine's environment would be one anyone who can write
> such a field, or hold the API's access token, could have the engine send to
> a server of their choosing.

Every route of the engine's API needs a credential but its health probes,
the vendors' webhooks and a sandbox's per-run endpoints: its reads include
every seat's conversations and memory. A person signs in at the engine's
dashboard; a machine sends a bearer token. The data pod serves admin
(`api.auth.admin: serve`): it is the company's only API node and the one the
operator administers the company through, and Crewlet refuses a token granted
admin on a node that refuses it. Each token holds admin
(`grants: [admin]`). Every route the operator calls (the document, the secret
store, the fleet, the integrations and the pause tools) is admin's in
Crewlet's authority table, and admin cannot be split, so it is the least the
operator's token can hold; the access token holds what the operator does, so
that a platform can do the same, the company's first person included. A class
whose `accessToken` is `None` lists the operator's token alone ([A class that
publishes no access token](runtime.md#a-class-that-publishes-no-access-token)).

Under the management policy `Enforce` it also names the operator's token the
company document's only writer (`api.auth.company_writers: [operator]`), so the
engine refuses every other credential a change to the document, which the
operator would otherwise overwrite at its next look: the access token, a
person signed in at the dashboard (whatever they signed in with), and a
person's own machine token. Under `Observe` and `Seed` the list is absent:
there Crewlet's authority table decides who may change the document, an
administrator or a lead inside their own part of the chart. The pod reads
`crewlet.yaml` only at start, so changing the policy to or from `Enforce`
restarts it ([Switching policies](../guides/management-policies.md#switching-policies)).

The limits a company's sign-in policy is held within are the class's
(`spec.signIn`), rendered as `api.auth.limits`: `secondFactor: Optional` is
`second_factor: optional`, each `max…Seconds` a duration in seconds
(`max_session_lifetime: 604800s`), and `minPasswordLength` the same number.
`Required`, the default, and every limit left unset are left out: an absent
limit is Crewlet's own, and written out it would change, and so restart, every
data pod whose class says nothing about sign-in. Its `acceptInsecure: true` is
`api.auth.accept_insecure: true`. A class that lets its companies allow sign-in
with a password alone at an address Crewlet does not read as loopback, without
the acknowledgement, renders no new `crewlet.yaml`: Crewlet refuses to start
on one, so the pod is held as it is, on the one it runs ([Two-step
verification](../guides/people.md#two-step-verification)). The policy itself is
the Company's `spec.signIn`, rendered into the company document as `sign_in`.

Voice dictation is the class's too (`spec.dictation`), rendered as
`dictation`: `recognizerDir`, `maxConcurrent`, `sessionSeconds` and
`idleSeconds` are `recognizer_dir`, `max_concurrent`, `session_seconds` and
`idle_seconds`, as written. `enabled: false` is written; `true`, the
default, and every field left unset are left out, so a class that says
nothing about dictation restarts no data pod ([Voice
dictation](runtime.md#voice-dictation)). So is where the list of modules on
offer is read (`spec.modules.store`), rendered as `modules.store`.

The Company's founder seed (`spec.founder`) is `api.auth.founder`: the seat
as written, and from the Secret it names, the address, the link's id and the
SHA-256 of the link's secret, never the secret ([Or seeded with the
Company](../guides/people.md#or-seeded-with-the-company)).

The operate grant is the class's too (`spec.operate`), rendered as `operate`
([Operating an engine through its operate
grant](https://github.com/crewlet/crewlet/blob/main/docs/guides/operate.md)):
`credential_sha256` is the SHA-256 of the credential in the Secret
`<company>-operate`, never the credential, so the file opens no operate route;
`allowed_sources` are the class's `allowedSources`; and `backup_dir` is
`/var/lib/crewlet/operate-backups`, on the data volume. A class without it
renders no block, and the engine serves no operate route ([The operate
grant](runtime.md#the-operate-grant)).

The schedule the engine backs itself up on is the class's too
(`spec.engineBackup`), rendered as `backup`: `intervalSeconds` is `interval`, a
duration in seconds (`interval: 21600s`), and `keepLast` and `keepDaily` are
`keep_last` and `keep_daily`, as written. `enabled: false` is written; `true`,
the default, and every field left unset are left out. `offsite` is written with
its bucket as `store.objects.s3` is, the prefix expanded and the Company's own
keys beside it (`spec.engineBackup.credentialsSecretRef`). A class that sets
`spec.backup` and leaves `spec.engineBackup` out renders `enabled: false`: the
operator's backups take the place of the engine's own
([Backups](runtime.md#backups)).

Platform mail is the class's too (`spec.platformMail`), rendered as
`platform_mail`: `url` is the class's `url`, `key_id` the id of the
company's active key, and `key` the key in standard base64. Only the active
key is there, and only in the data pod's `crewlet.yaml`, so a rotation
restarts the data pods and no seat pod. A class without it renders no block
([Platform mail](runtime.md#platform-mail)). Crewlet takes the block only
from a node whose `api.external_url` is https on the default port, which the
links a mail carries are built on, so the operator holds back the pods of a
company reached otherwise (`RuntimeReady=False PlatformMailLinksNotHTTPS`). An engine whose Tier A does not
declare `platform_mail` refuses to start on a `crewlet.yaml` that has it, so
a class that relays mail needs an engine that reads the block.

What the class gives by name (`spec.engine.settings`) stands in the file where
its name says, as written. [Engine Settings](../reference/engine-settings.md)
lists those names, and where every other setting of the file comes from.

---

## A seat pod's `crewlet.yaml`

A seat pool's pods hold no data: they run seats and nothing else
(`node.roles: [seats]`), and need no company document, since they take the
one the data pod runs from the company's coordination store. Each pool's
pods share one `crewlet.yaml`, kept like the data pod's in a Secret,
`<company>-bootstrap-<pool>-<hash>` ([Seat pools](runtime.md#seat-pools)):

| Block | What it holds, and why |
|---|---|
| `node` | `id: ${CREWLET_NODE_ID}`, the pod's name; the pool's placement label, `crewlet.ai/pool: <pool>` for a Shared pool and `crewlet.ai/seat: ${CREWLET_SEAT}` for a PerSeat pool, whose pods are each given their seat's handle in `CREWLET_SEAT`; `managed_by: crewlet-operator`, as in the data pod's; and `max_concurrent`, the pool's `maxConcurrentTurns` or the class's `seatPools.defaults.maxConcurrentTurns`, left to the engine's default of 32 when neither says. No `boxes`: nothing shares the pod's container with the engine, so the container's own limits, the class's `seatPools.defaults.resources`, are what its Direct runs are given. |
| `store` | `scratch: true`: the store at `/var/lib/crewlet/store/crewlet.db` is deleted at every start. It is a cache of the pod's seats' memory and its working rows, rebuilt from the event stream when the pod claims a seat; the pod's tracker and audit records go to a data pod. `objects` is the data pod's block, value for value: every node checks the object store it names against the one the company recorded and refuses to start on another. |
| `stream` | `type: embedded` with `leaf.urls`, one `nats-leaf://` URL on port 7422 for every data pod, by its name in the data StatefulSet's headless Service: the pod's broker joins the data pods' as a leaf, with JetStream off, holding nothing and voting in nothing, through any member that answers. `replicas` is the data pod's, since a leaf that is first to use a stream creates it on the members with its own count. |
| `coordination` | `embedded-kv`: its buckets over the same link, and its leases over a second leaf link to the same port, the lease link. |
| `secrets` | The company's keyring, as the data pod has it: the pod opens the company document and the secret store itself. |
| `retention` | The class's `backupOwner`, as the data pod has it. |

Its `api` block is `host: 0.0.0.0` and `port: 8080`, with no `auth`, no API
token and no `public` listener: a node without the `ingress` role serves
only `/health` and `/ready` on its `api.port`, which the pod's probes ask,
and refuses every other route as an unknown one. Nobody signs in or
dictates on it, so nothing of the class's `spec.signIn` or `spec.dictation`
reaches it either, nor what `spec.engine.settings` gives under `api.`; the
class's other settings by name are in it as in the data pod's. Without the
port the
engine would bind nothing, and nothing could tell a seat pod that has joined
the fleet from one still starting ([Seat pools](runtime.md#seat-pools)).

### Rendered for the engine it runs

One operator release runs engines of two minors at once, its own engine's
and the one before, so a platform moves its classes from one engine to the
next while the operator stays put. Crewlet refuses a `crewlet.yaml` that holds
a key it does not know, so the operator renders each pod's file for the
engine image the pod runs: the image's tag is the engine's version. A tag that
is no version (`main`, a commit, an image named by digest alone) is the
newest engine, the one the operator is built and tested against.

One table in the operator names every key not every engine it runs reads, with
the first engine release that reads it:

| Key not every engine reads | First engine release | Older engines |
|---|---|---|
| `api.auth.tokens[].token_sha256` | v1.1.0 | Given the tokens themselves, under `api.auth.tokens[].token`. A class whose `accessToken` is `None` never falls back: its engine is not run ([A class that publishes no access token](runtime.md#a-class-that-publishes-no-access-token)). |
| `email`: the role `mail` and the block `mail` in `crewlet.yaml`, and in the company document the block `email` and a role's `email_budget` | v1.2.0 | Given no role and no block, on a class that offers email too. A Company that sets `spec.email` holds its document (`EmailUnsupported`), and a Seat's `spec.emailBudget` is left out. |

A data pod's file is rendered for the image its StatefulSet runs: the class's
image, or the version a Company names in `spec.runtime.version`, and while a
change of image is refused (a downgrade, an override the class does not
allow), the image the pods keep running. A seat pod follows the data pods'
image. Moving to an engine that reads more of the table changes the file, so
the data pod rolls onto it with the new image, once.

---

## What blocks a document

A document is applied whole or not at all, so a finding that holds it holds
the next revision for the whole company, and the last good revision keeps
running. The operator holds it for three reasons only
([ADR-0005](../../adr/0005-hold-a-document-only-for-what-cannot-be-applied-safely.md)):

- **Engine**: the engine cannot take the object as it is. It refuses the
  document on a write, or the document has no place to write the object.
  Holding it first only says so on the object at fault.
- **Harm**: applied, it would harm more than the object at fault: another
  object's identity, authority, credentials or work.
- **Class**: the EngineClass's administrator forbids it.

Anything else is applied and reported on the object at fault (see below).
The API server checks each object on its own; what only the set of objects
can show is found when the document is rendered, and reported on the object
that holds the reference:

| On | When | Reason | Holds for |
|---|---|---|---|
| `Seat` | a `spec.llm` entry names an `LLMProvider` that does not exist, or a platform provider while the Company does not set `spec.llm.usePlatformProviders`, which leaves every platform provider out of the document | `RefNotFound` | Engine |
| `Seat` | a `spec.llm` entry names a platform provider the class does not offer | `RefNotFound` | Class |
| `Seat` | a `spec.llm` entry names a fleet the Company's `spec.llm.fleets` does not list, other than `default-fleet` | `RefNotFound` | Engine |
| `Seat` | `unitRef` names a Unit that does not exist: placed anywhere else, its unit's members and lead would change, and a running seat would retire | `RefNotFound` | Harm |
| `Seat` | a `manages` entry, a `spec.mcp` entry, a `spec.mcpLimits` entry or a `sandbox.mcpServerRefs` entry names an object that does not exist: written by its name, the authority, the credentials or the limit would go to whichever object takes the name later | `RefNotFound` | Harm |
| `Seat` | a `manages` entry names a Unit whose key, its `metadata.name`, is also a Seat's handle, which Crewlet would read as the Seat | `Conflict` | Harm |
| `Seat` | another Seat has its handle, its email address (compared lower-cased, with any plus tag dropped), or one of its contact accounts | `Conflict` (on `Accepted`) | Engine |
| `Seat` | it is placed in a PerSeat pool, and the class does not set `seatPools.allowPerSeat` (reported on `Applied`) | `PerSeatNotAllowed` | Class |
| `Seat` | it is placed in a PerSeat pool, and the company's seat pods, its own included, would number more than the class's `seatPools.maxPods` with the PerSeat seats admitted before it: those the running revision already runs in pods of their own, then the older ones; every seat after the first refused is refused too (reported on `Applied`) | `PoolCapacityExceeded` | Class |
| `Seat` | it is placed in a seat pool, and a chain of it names an `LLMProvider` signed in with a credential bundle, or a fleet with such a member, which every seat pod would restore and refresh on its own, logging out every seat on that login, the data pod's included (reported on `Applied`) | `HarnessAuthNotPortable` | Harm |
| `Company` | it declares `spec.topology.seatPools`, and its class's `seatPools.policy` is not `Allowed` | `SeatPoolsNotAllowed` | Class |
| `Company` | its Shared pools' replicas alone number more than the class's `seatPools.maxPods` | `PoolCapacityExceeded` | Class |
| `Company` | `spec.llm.order` names an `LLMProvider` that does not exist, or a platform provider while it does not set `spec.llm.usePlatformProviders`: Crewlet drops the key, so every seat with no chain of its own would run on whichever provider comes first instead | `RefNotFound` | Harm |
| `Company` | `spec.llm.order` names a platform provider the class does not offer | `RefNotFound` | Class |
| `Company` | a member of one of `spec.llm.fleets` names an `LLMProvider` that does not exist, or a platform provider while it does not set `spec.llm.usePlatformProviders`, or `spec.assistant.model` names a fleet it does not list: Crewlet refuses either | `RefNotFound` | Engine |
| `Company` | it sets `spec.email`, on or off, and its class offers no email for agents | `EmailNotOffered` | Class |
| `Company` | it sets `spec.email`, and the engine it runs is older than the first release with email | `EmailUnsupported` | Class |
| `Company` | `spec.email.postmasterRef` or an entry of `spec.email.systems` names a Seat that does not exist, or a Human seat: only an agent has an address, and Crewlet refuses either | `RefNotFound`, `HumanSeat` | Engine |
| `Company` | `spec.email.checks` names an `LLMProvider` that does not exist, a platform provider while the Company does not set `spec.llm.usePlatformProviders`, or a fleet it does not list: Crewlet refuses each | `RefNotFound` | Engine |
| `Unit` | `parentRef` names a Unit that does not exist, or its chain of parents leads back to it: left out, its whole subtree would go | `RefNotFound`, `Cycle` | Harm |
| `Unit` | `leadRef` names a Seat that does not exist: Crewlet would run the unit, and every unit below that inherits its lead, with no lead | `RefNotFound` | Harm |
| `Unit` | a `spec.mcp` or `spec.mcpLimits` entry names an MCPServer that does not exist | `RefNotFound` | Harm |
| `LLMProvider` | its name is also the name of a platform provider the company uses: one would replace the other | `Conflict` | Harm |
| `MCPServer` | an `optionalKeys` entry names a key no value read from a Secret, or provisioned, is written under, not by its own `env` or `headers` nor by any Seat's or Unit's `spec.mcp` for it (none at all, or literal `value`s only, which are never missing): nothing is left out for it, and the key it was meant for stays one the server is not started without | `OptionalKeyUnused` | Engine |
| `Seat` | a `spec.mcp` entry spells a header unlike the Seat's Unit spells it for the same HTTP server (`authorization` beside `Authorization`): Crewlet lays the unit's values under the member's by the name as written, and the server would be sent either | `Conflict` (on `Accepted`) | Engine |
| `Seat` | its `spec.sandbox.mcpServerRefs` names an MCPServer not every tool of which runs at `Allow` (`spec.tools` sets no `default: Allow`, or holds a tool back): a sandbox reaches a server whole, past the engine, so a tool held back would be reached there, or one at `Approve` called without asking | `Conflict` (on `Accepted`) | Engine |
| `Seat` | a `sandbox.mcpServerRefs` entry names an MCPServer the company signs in to with OAuth (`spec.oauth`), by a person's grant or as a service identity, turned off or not: a box is handed a server's credentials once, at its launch, and could not have a new access token when one runs out, so Crewlet refuses the entry, and the box reaches the server's tools through its tool bridge instead | `Conflict` (on `Accepted`) | Engine |
| `Integration` | another Integration of the company, earlier by name, connects the same vendor, or gives a module the same connection name: a new one would displace the running one | `Conflict` | Harm |
| `Integration`, `Seat` | a module's connection is named like one of the engine's own integrations, whose block it would be read as | `Conflict` | Harm |
| `Integration`, `Seat` | a module setting's `seatRef` names a Seat that does not exist: the answer would go to whichever seat takes the name later | `RefNotFound` | Harm |
| `Integration` | Google Analytics', Google Ads', Search Console's, Google Play's, AdMob's, AdSense's or a module's `approverRefs` names a Seat that does not exist, or an Agent seat: only a person is asked to approve an agent's held acts | `RefNotFound`, `AgentSeat` | Engine |
| `Integration` | Apple Ads' or Meta Ads' `approverRefs` names a Seat that does not exist: Crewlet asks only a person's seat first, and the asks would go to whichever seat took the name as its handle later | `RefNotFound` | Engine |
| `MCPServer` | `access.unitRefs`, `access.seatRefs` or `access.exceptSeatRefs` names a Unit or a Seat that does not exist, or a Human seat: Crewlet refuses a grant naming what its chart does not hold, which would reach whichever object takes the name later, and a person, who runs no tools | `RefNotFound`, `HumanSeat` | Engine |
| `Schedule` | `target.seatRef` or `target.unitRef` names a Seat or Unit that does not exist: a schedule is written inside the entry of what runs it, so the document has no place for it | `RefNotFound` | Engine |
| `Schedule` | `target.seatRef` names a Human seat | `HumanSeat` | Engine |
| any, the `Company` included | a string it renders into the document, `engineConfig` included, holds a `${NAME}` reference | `ReferenceNotAllowed` | Harm |

The last row is the operator's, not Crewlet's. Crewlet resolves a `${NAME}`
from the engine's secret store and then its environment in many fields that
hold no credential (an MCP server's `url`, a model's name, a skill
variable), so a reference an object holds itself would name values that are
not its own: the class's platform model keys in the store, or the engine's
environment. The only references in a rendered document are the ones the
operator writes for a Secret key the object references, and for a seat's
credentials the engine provisions
([Credential Positions](credentials.md#credentials-the-engine-provisions)).
The operator refuses every other reference, in the strings Crewlet passes
on as written too, such as a sandbox setup command and a stdio server's
`command` and `args`, so a field Crewlet starts expanding names nothing the
day it does. The API server refuses one in many typed fields as they are
written; the render check covers every string. Crewlet expands nothing in a
sandbox setup command: the sandbox's shell does, from the run's own
environment, so a command writes a variable as `$NAME`, and keeps shell
syntax such as `${1:-x}`.

Everything else Crewlet checks itself, when the operator dry-runs the
rendered document. Crewlet locates each problem by its path in the document
(`units[0].roles[1].llm`), and the operator traces that path back to the
object that rendered that part of it. A part (a Seat, Unit, LLMProvider,
MCPServer, Integration or Schedule) reports `Applied=False` with the reason
`Invalid` and the engine's own words; a place the Company renders itself (its
own fields, `spec.sandbox` and its setup steps) is
reported only in the Company's `ConfigApplied=False Invalid` message, which
carries every problem. The secret sync holds the
document too, before the engine is asked: for a referenced value over the
64 KiB the engine's store takes (`SecretTooLarge`, Engine), and for a
referenced Secret or key that does not exist (`SecretNotFound`, Harm: one
store entry serves every object that references the key, and a deleted
Secret is often a revoked credential, which applying would either leave
working or take from every object that uses it), unless every value that
reads it is one a tool server or a seat's executor run is started with under a key
the `optionalKeys` that governs it lists: such a value is left out, below.
[How the document is applied](applying.md) covers the rest of what is
reported where.

What the operator applies and reports instead holds nothing back, so that
one object that cannot do its job does not hold the company's next
revision:

- A reference that names what is not there, which the engine applies and only
  the object at fault suffers, reported as `ResolvedRefs=False` while `Applied`
  is `True`: a Seat placed in a pool that is neither `data` nor one of the
  Company's `spec.topology.seatPools` (`PoolNotFound`), which is pinned to the
  label `crewlet.ai/undeclared-pool`, which no pod carries, and so runs nowhere,
  or keeps running where it ran, until the Company declares the pool and a
  revision placing it there is applied; it reports `Ready=False`, `PoolNotFound`
  too while no pod holds it; a Seat that names a provisioned credential while
  the company has no Integration of the vendor (`NoProvisioner`), which goes
  without the value until it has: its tool server that takes it is not started,
  unless the MCPServer's `optionalKeys` lets it go without it, and its executor
  runs and its chat app run without it; and a person's
  `contact.atlassianAccount` that is no Atlassian account id, such as an email
  address, while the company reaches Jira or Confluence on Atlassian Cloud,
  which names a person by account id alone (`NotAnAccountID`): what the person
  does there reaches nobody's seat, and an agent's mention of them names nobody
  ([A person's accounts](../guides/integrations.md#a-persons-accounts)).
- A value a tool server or a seat's executor run is started with, read from a Secret
  under a key the `optionalKeys` that governs it lists (the MCPServer's for
  a tool server's value, whichever object gives it; the Seat's
  `spec.sandbox` or a setup step's for a run's), whose Secret or key
  does not exist, or whose value is empty: nothing is missing, as with an
  `optional` `secretKeyRef` in a pod. The engine's secret store holds no
  value for a missing one, and, under `Enforce`, the operator deletes a value
  it held for a Secret deleted since and has the engine read the store again
  without it, even while the document is held for another object; so the
  engine leaves the key out and starts the server or the run without it. The
  one exception is a revision the engine runs that reads the key as
  required, as one from before the key was listed does, or whose reading the
  operator does not know, another document somebody else activated: that
  revision keeps the value it holds until the next document runs, as the last
  good revision keeps every value it requires, and the value goes then, the
  next revision activating once with it and then again without it
  ([How the document is applied](applying.md#what-one-reconcile-does)).
  The object that gives the value reports `ResolvedRefs=True`, its message
  naming each value it goes without and the list that lets it, and the
  Company's `SecretsSynced` message counts the missing ones, and names those
  of its own setup steps. Once the Secret holds
  the key, the operator pushes it and applies the document again, as for a
  rotated value
  ([A key that may go without its value](../guides/tool-servers.md#a-key-that-may-go-without-its-value)).
- A value a tool server or a seat's executor run is started with, read from a Secret
  key that holds an empty value, under a key no `optionalKeys` lists
  (`SecretValueEmpty`): Crewlet starts no tool server with a value that
  resolves to nothing, so the engine applies the document and the server,
  the company's or the seat's, is not started, and each of the seat's
  executor runs starts without it. The engine says
  so on its own dashboard and in its log alone, so the object that gives
  the value reports it, as `ResolvedRefs=False` while `Applied` is `True`,
  with a Warning event; the Company's own setup steps have no
  `ResolvedRefs`, and its `SecretsSynced` message says it for them.

Each is applied (`Applied=True`), and the operator records a Warning event
on the object when it turns so. The table in `internal/render/basis_test.go`
classifies every place the render finds one, `TestTheDocsStateTheBases`
holds this page's table and list to it, and the engine's contract tests hold
each held for the engine's sake, and each reported one, to the engine the
operator is tested against, Crewlet's `main`.

---

## See also

- [How the Document Is Applied](applying.md) — how the rendered document reaches the engine
- [Credential Positions](credentials.md) — every credential position and the field that fills it
- [Choosing Where Seats Run](../guides/topology.md) — when a company needs seat pools
- [Crewlet's configuration](https://github.com/crewlet/crewlet/blob/main/docs/concepts/configuration.md) — the engine's own account of both tiers
