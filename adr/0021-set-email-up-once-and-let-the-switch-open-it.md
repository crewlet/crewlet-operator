# ADR-0021: Set a company's email up once, when its class offers it, and let the company's switch open and close it alone

- **Status:** accepted
- **Authority:** `internal/render`, `email.go`; `internal/controller`,
  `company_email.go`; `docs/guides/offering-email.md`
- **Enforced-by:** `internal/controller.TestTurningEmailOnRestartsNoPod`, the
  runtime suite's specs of a class that offers email,
  `internal/controller.TestAnAgentsPodReachesNoPort25`,
  `internal/render.TestADataPodIsAMailServerOnlyWhereItsClassOffersEmail`

## Context

An engine can be its agents' mail server. Other mail servers reach it at port 25
of an address that the company's DNS entries name, so it needs a load balancer of
its own, a port on the data pod, two rules in the network policies, and an engine
that starts with the role `mail`. A company turns its email on and off in its
settings.

Were any of these made when a company turns email on, the switch would replace
the only pod that holds the company, and stop every agent for minutes. Were the
load balancer taken away when it turns email off, the address would go, and with
it the DNS entries, and the name an address earns with other mail servers over
weeks.

## Decision

Everything email needs stands from the moment the platform's `EngineClass` offers
it (`spec.email`): the role and the port in the data pod's `crewlet.yaml`, the
container's port, the Service `<company>-mail`, the rule that lets other mail
servers in, the boxes' rule without port 25, and the two ports a service mesh
leaves alone. None of it reads the Company. `Company.spec.email.enabled` is
written into the company document and nowhere else, and the engine opens and
closes its port by it.

What is inside the pod follows its engine too (`render.RunsMail`): one from
before email refuses the role. The Service and the rules follow the class alone,
so an address and a closed port 25 are there before the engine that needs them.
An image whose tag names no version counts as the newest and may be older, so a
running company's pods become mail servers, or stop being ones, only once their
image has accepted the new `crewlet.yaml` in the preflight Job, as
[ADR-0020](0020-give-the-engine-a-setting-by-name-and-have-it-judged-first.md) has
it for an engine setting.

A Service the API server refuses, or whose name somebody else has, holds nothing
back: the company runs without email, and the condition `EmailExposed` says why.
A refusal is any answer that the same request gets again, that of a policy webhook
among them; only one that may pass by itself is tried again.
The operator never deletes the Service to make it again.

## Consequences

A platform pays for a load balancer for each company of a class that offers
email, with email off too; it offers email on a class of its own where not every
company is to have it. Turning the offer on, or off, replaces the data pod of
every company of the class once.

The boxes of such a class reach no port 25 from the start, with email off as
well: a company's agents that sent email from their boxes stop when the class
offers email, and not on the day somebody turns it on. They reach it again once
the class takes the offer back, while a company's SPF entry may still name the
address they send from.
