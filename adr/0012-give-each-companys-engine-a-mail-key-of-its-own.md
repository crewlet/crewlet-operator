# ADR-0012: Give each company's engine a platform mail key of its own, published to the relay before the engine signs with it

- **Status:** accepted
- **Authority:** `internal/controller`, `company_platformmail.go`;
  `docs/concepts/runtime.md`, "Platform mail"
- **Enforced-by:** `internal/controller.TestPlatformMailKeysRotateWithAnOverlap`,
  `internal/controller.TestPlatformMailKeysThatLeaveTheRelayAreReplaced`,
  `internal/controller.TestLinkHostAllowed`,
  `test/chart.TestManagerWrites`,
  the runtime suite's platform mail specs,
  `internal/render.TestBootstrapGivesTheEngineItsPlatformMailKey`,
  `internal/render.TestBootstrapRefusesAPlatformMailKeyTheRelayWould`,
  `internal/render.TestContractPlatformMail`

## Context

An engine sends some mail on the platform's behalf, an invitation to the
company, say. A platform that runs many companies may want that mail sent by
a relay of its own rather than by each engine: one sender, its own templates
and rate limits, and no mail credential in any engine. The relay then has to
know which company a mail is from, and a company must not be able to send as
another, although every company's engine runs code its people and agents
supply.

The engine reaches the relay over the cluster network and signs each mail
with an HMAC key (Crewlet's Tier A `platform_mail`). The engine never calls
the Kubernetes API, and the relay should not read any company's namespace.
The engine reads its `crewlet.yaml` only at start, so a new key reaches it
by a restart of its data pods.

## Decision

An EngineClass may set `spec.platformMail` (the relay's `url`, its
`keysNamespace`, and an optional `keyRotationSeconds`). For each Company of
such a class the operator mints a key of the Company's own (an id of 32 hex
characters, 32 random bytes) and holds it in exactly two places: the active
key in the data pods' `crewlet.yaml`, and every key the relay accepts in one
Secret in `keysNamespace`, named `<company namespace>.<company>`, labelled
`crewlet.ai/notification-keys: "true"` and annotated with the Company's UID,
name and namespace and the host its links point at. The relay finds the
company by the key alone, so no mail can name another company.

- **Who decides what the relay trusts.** The relay accepts links to the host
  the Secret names, and that host is where people reach the company, which
  whoever writes the Company may state (`spec.exposure.dashboardBaseURL`).
  So the class, which only the cluster's administrators write, bounds it
  with `allowedLinkDomains`, matched on a label boundary; for any other host
  the operator writes no key and holds the data pods back as they are
  (`PlatformMailLinkHostRefused`). A Company writer can point its mail's links
  at any host under the class's domains and nowhere else, and the relay
  trusts the Secret because only the operator writes it.
- **Order.** The Secret is written before the `crewlet.yaml`, so the relay
  knows a key before any engine signs with it. A Secret the operator cannot
  write holds the data pods back as they are
  (`PlatformMailKeysNotPublished`), and one of the name it did not make is
  never written over (`NameConflict`).
- **Rotation keeps an overlap.** A new key enters the relay's Secret first,
  the engine is given it five minutes later, and the old key leaves an hour
  after every data pod runs the `crewlet.yaml` that holds the new one, which
  the operator records when the data StatefulSet's rollout completes. The
  record lives in annotations on the relay's Secret beside the keys.
- **A key the relay no longer holds is never given to the engine.** One
  whose entry, or whose Secret, is removed is replaced by a new key at once:
  that is how a key that leaked is withdrawn.
- **Removal.** The Secret goes when the class stops relaying, moves
  `keysNamespace` (where it is written again), or the Company is deleted,
  after its data pods have stopped. It carries no owner reference, which
  cannot cross namespaces; the Company's labels find it.

## Consequences

Every rotation restarts the company's data pods, so the class sets how often
(`keyRotationSeconds`, at least a day), and unset rotates on no schedule.

The operator writes Secrets into a namespace that is neither the Company's
nor its own. Its rights already cover Secrets in every namespace, and the
`manager-writes` admission policy holds it to Secrets it labels; nothing new
is granted.

An engine whose Tier A does not declare `platform_mail` refuses to start with
the block, so the setting is for classes whose engine reads it;
`TestContractPlatformMail` reads the engine's source to know which engine it
runs, and validates the block once the engine declares it.

The obvious alternatives are wrong here. A manager flag would put the
relay on every company of the cluster, where the class already decides each
company's `crewlet.yaml` and its egress, and only the cluster-scoped class may
name another namespace. One key for every company would let any company send
as another. A key the engine minted itself would need the engine to publish
it, which means Kubernetes rights in every engine.

This record does not decide what the relay does with a mail, how it
authenticates further, or which mail the engine hands it.
