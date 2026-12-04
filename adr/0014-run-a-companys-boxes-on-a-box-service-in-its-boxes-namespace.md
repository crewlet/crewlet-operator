# ADR-0014: Run a company's boxes on a box service in its boxes namespace when its class names one

- **Status:** accepted
- **Authority:** `internal/controller`, `company_boxservice.go` and
  `company_boxservice_wiring.go`; `internal/render`, `boxservice.go`;
  `internal/boxaccount`; `internal/sandboxd`; `docs/concepts/runtime.md`,
  "Box service"
- **Enforced-by:**
  - `test/crd.TestEngineClassBoxService`
  - `internal/render.TestBoxServicePlacesEveryRunInTheRemoteCell`
  - `internal/render.TestContractRemoteCell`
  - `internal/render.TestCredentialsDocListsThePositions`
  - `internal/controller.TestBoxServiceTokensRotateWithAnOverlap`
  - `internal/controller.TestBoxServiceTokensThatLeaveTheAccountAreReplaced`
  - `internal/boxaccount.TestAnAccountAcceptsTheTokensItHoldsTheDigestsOf`
  - the runtime suite's box service specs
  - `internal/boxproto.TestTheWireFollowsTheEngine`
  - `internal/sandboxd.TestTheServiceMakesBoxesOnlyInABoxesNamespace`
  - `internal/sandboxd.TestABoxBelongsToTheAccountThatMadeIt`
  - `internal/sandboxd.TestLimitsRefuseABoxAsAtCapacity`
  - `internal/sandboxd.TestASweepRemovesWhatNobodyTouchesAndReportsEachAccount`
  - `internal/sandboxd.TestABoxPodIsSizedAndPlacedByItsAccount`
  - `internal/controller.TestABoxServiceCertificateIsIssuedForItsNameAlone`
  - `test/chart.TestManagerGrantsABoxServiceItsBoxesNamespaceAlone`
  - `test/chart.TestBoxServiceRightsAreOptIn`
  - the e2e box service spec

## Context

Every seat's executor runs its harness, with its own shell, in a box, and
runs code the company's people and agents supply. Under
[ADR-0008](0008-run-a-seats-executor-in-the-engine-pod-that-holds-it.md) a
box is a process tree of the engine pod that holds the seat, as the
engine's user: it can read the keyring, the secret store and, on a data
pod, the company's volume, and only the pod's boundary confines it.
[ADR-0009](0009-create-and-guard-each-companys-namespaces-when-its-class-asks.md)
gives each company of a class a boxes namespace that holds none of the
engine's Secrets, and leaves how boxes come to run there open.

Crewlet's remote cell drives a box on a box service it does not run, over
an open, authenticated HTTP protocol (Crewlet's ADR-0188): the engine asks
the service to make a box for a run, to run commands and detached jobs in
it, to read and write its files, to pause and to remove it. The service
knows the engine by a bearer token, which Crewlet marks as a credential
(`providers.sandbox.remote.token`), and gives each token's account its own
boxes. A box reaches its run only at the engine addresses it is handed.

## Decision

**A class may name a box service, and then every run of its companies is a
box there.** `EngineClass.spec.boxService` names a service in the cluster
(its `namespace`, `serviceName` and `port`), the image and RuntimeClass of
every box, each box's CPU, memory and disk, and how many boxes a company may
have at once. It needs `namespaces.mode: PerCompany`. For such a class the
company document writes `providers.sandbox.remote`, the service at
`https://<serviceName>.<namespace>.svc:<port>` and the company's token as a
store reference, with `default_run_in: remote` and no `local` block, so no
run lands on an engine pod. Every engine pod is given the engine's Service on
the public port as `CREWLET_MCP_BRIDGE_URL`, and as
`CREWLET_SANDBOX_OTEL_RECEIVER_URL` where the class sends telemetry, which
any data pod serves and the boxes namespace already reaches. ADR-0008 holds
for every class that names no box service.

**Each company presents a token of its own, and the service is given only
its digest.** The operator mints the token and keeps it in the Secret
`<company>-box-service` beside the engine, which the secret sync pushes into
the engine's store, so a new token reaches the running engine without a
restart. It keeps the company's account in the service's namespace, a Secret
named `<company namespace>.<company>` and labelled
`crewlet.ai/box-service-account=true`: the SHA-256 of every token the
service is to accept, never a token, so a reader of the service's namespace
holds nothing it could present; the company's boxes namespace, the only one
its boxes may be made in; and the class's limits, defaults filled in
(`internal/boxaccount` is the contract). The account is the company's
identity on the service, so a box belongs to the company, whichever of its
tokens made it.

- **Order.** The account is written before the token Secret, so the service
  knows a token before any engine presents it. A Secret of either name the
  operator did not make is never written over (`NameConflict`), and one it
  cannot write holds the pods back as they are
  (`BoxServiceAccountNotPublished`).
- **Rotation keeps an overlap.** A new token's digest enters the account
  first, the engine is given the token a minute later, and the old digest
  leaves an hour after that. The record lives in annotations on the account.
- **A token whose digest the account no longer holds is never given to the
  engine.** Its replacement is minted at once: that is how a token that
  leaked is withdrawn.
- **Removal.** The account goes when the class stops naming a service or
  moves its namespace (where it is written again), and when the Company is
  deleted, after its engine has stopped. It carries no owner reference,
  which cannot cross namespaces; the Company's labels find it.

**A company's size is its class.** The class states the box size and the
boxes per company; whoever writes a Company states neither, so it cannot
widen its share of the cluster. A service bounds the boxes it runs across
every company on its own.

**crewlet-sandboxd ships with the operator as such a service**, an image of
its own built from this repository. It reads the accounts in its namespace,
makes each box a pod in its company's boxes namespace under the class's
image, RuntimeClass and size, refuses a box past the company's count, its
own `--max-boxes` or a cluster with no room as at capacity, removes a box
nobody touched for its lease, and reports each company's boxes and running
totals in a ConfigMap of its namespace. Its identity may make pods only
where a RoleBinding in a boxes namespace grants it the ClusterRole
`crewlet-box-runner`, which grants nothing until bound; in its own namespace
it reads the accounts and writes the reports alone. It reaches a box only
through the API server's exec of its agent, never over the box's network.
`internal/sandboxd` holds the detail.

## Consequences

A run no longer reads the engine's keyring, store or volume, and the boxes
namespace's guards (its quota, limits and default-deny policy) bound it. The
price is a service to run, an image that holds the harnesses, and a box that
starts as a pod rather than a process. A harness in a remote box signs in
with a key: Crewlet never sends a login kept on the engine host to a
service, and refuses a provider placed in the remote cell that signs in with
one, which the operator reports on the object that names it as it reports
any refusal of the engine's.

The operator writes Secrets into a namespace that is neither the Company's
nor its own, as for platform mail
([ADR-0012](0012-give-each-companys-engine-a-mail-key-of-its-own.md)). Its
rights already cover Secrets in every namespace, and the `manager-writes`
admission policy holds it to Secrets it labels; nothing new is granted.

**The operator wires the way between them.** It grants the service the
company's boxes namespace alone: a RoleBinding there binds
`crewlet-box-runner` to the service's ServiceAccount, named as its Service,
and the `manager-writes` admission policy holds every RoleBinding the
manager writes to that one grant, so the right to bind it, which the
manager's opt-in box service rights carry, grants nothing else. It issues
the service's certificate from an authority that may vouch for the service's
names alone, since every engine of the class adds it to the authorities it
trusts every server by, and gives each engine pod that authority through
its bootstrap Secret, so a new one rolls the pods; a certificate Secret the
platform supplies is used as it is. Under `networkPolicy.mode: Isolated` the
engine pods may reach the service's namespace on its port. It copies the
service's report of each company onto `status.boxService`, and reports on
`BoxServiceReported`, outside `Ready`, whether it is fresh: a service that
stops reporting holds no engine back, as an engine runs its other phases
without boxes.

The obvious alternatives are wrong here. A field on the Company naming the
service, or its box count, would let whoever writes Company records choose
what the platform's class decides. One token for every company of a class
would let any company drive another's boxes. A token the service minted
itself would need the service to write into every workload namespace. The
token itself in the service's namespace, rather than its digest, would turn
a read of that namespace into a way to act as every company.

The engine dials the service over https, which Crewlet requires of a service
off its host. An authority the engines trust that may vouch for any name
would let whoever holds its key stand in for any server they dial, which is
why the operator's is constrained to the service's names; a platform that
supplies a broader authority of its own extends that trust itself.

This record does not decide how another service isolates, places or images
a box, how many boxes it runs at once across companies, or what it reports.
