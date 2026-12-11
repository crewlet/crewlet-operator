# ADR-0018: Read a company's gauges every minute in a reconciler of their own, write them only when they change, and keep each agent's busy time with the usage totals

- **Status:** accepted
- **Authority:** `internal/controller`, `gauges_controller.go` and
  `config_usage.go`; `docs/concepts/runtime.md`, "Gauges" and "Usage totals"
- **Enforced-by:** `internal/controller.TestGaugesFollowTheEngine`,
  `internal/controller.TestAnIdleCompanyIsNotWrittenEveryMinute`,
  `internal/controller.TestGaugesAreReadOnTheirIntervalAlone`,
  `internal/controller.TestAClassWithoutTheGrantDropsGaugesReported`,
  `internal/controller.TestTheGaugeGatesBringACompanyBack`,
  `internal/controller.TestEachAgentKeepsItsBusySecondsWithinASeries`,
  `internal/controller.TestTheAgentsKeptAreHeldToTheEnginesBound`,
  `internal/engine.TestGaugesReadsTheContract`,
  `internal/engine.TestUsageTotalsReadsTheContract`,
  `internal/engine.TestEngineGaugesAnswerTheGrantAlone`,
  `test/crd.TestCompanyGaugesStatus`,
  `test/crd.TestACompanyAtTheAgentBoundStaysSmall`,
  the config suite's operate spec

## Context

A company's engine serves what it does now on its operate routes
(`GET /operate/v1/gauges`, feature `operate.gauges`): the agent turns running,
the agent seats declared and the people in its directory, with the instant it
answered, or `503` while it can read one of them not at all. Its usage totals
(ADR-0013) also count each agent's busy seconds, by the seat's derived id, at
most 4,096 agents with the largest totals and how many more it left out. A
reader of the cluster that shows a company running now wants the gauges
fresher than the totals' five minutes, and one that prices or limits per
agent wants each agent's seconds.

Every look of the config reconciler renders the company document, reads the
Secrets it references from the API server and asks the engine for its
document, fleet and health. Reading the gauges there every minute would make
that whole look every minute for every company. A Company's status is
written whole to etcd and to every watcher on each write, so a write every
minute costs every reader of Companies, more so with a long agent list.

## Decision

A reconciler of its own, `CompanyGaugesReconciler`, reads the gauges every
minute less up to a fifth at random, only where the class sets
`spec.operate`, the engine runs every data pod on the current crewlet.yaml,
serves the operator its operate routes (`OperateServed`) and announces the
feature. It owns `status.gauges` and `GaugesReported` alone and writes them
with a merge patch under an optimistic lock. It writes an answer only when
its gauges differ from the ones held or `GaugesReported` was not True, so
`observedAt` is when the engine first answered the gauges held and an idle
company costs no write. A read that cannot be made or fails keeps the last
gauges and says why.

The usage totals copy `agents` and `agentsElided` with the meters, the
`busy_seconds` meter among them. This changes ADR-0013's "copies the answer
whole" for the agents alone: within a series, an agent a later answer leaves
out keeps its last figure, as the engine's contract has a reader keep it,
and the list is held to the engine's 4,096, the largest kept, ties by id. An
answered agent below its figure is the totals going back, as a meter is. The
list is atomic, so the API server keeps one managed field for it.

## Consequences

The gauges are at most a minute old while `GaugesReported` is True, at a
read of the operate credential's Secret and two small requests to the engine
a minute per company. A reader takes them as current only
while it is True, and `observedAt` as when they last changed, not as when
they were last read. The usage totals are still written every five minutes
whatever changed: what reads them (a budget that prices what could have run
since they were read) needs their `observedAt` to move. At 4,096 agents of
36-character ids the Company is about 350 KiB as stored, inside etcd's
1.5 MiB in one write; every status write of such a company is that large.
The obvious alternatives are wrong here: reading the gauges in the config
reconciler multiplies its load fivefold; writing every answer writes every
company every minute; a list keyed by agent doubles the object with managed
fields; and moving the agents to an object of their own would give every
reader a second kind to watch for a size the bound already keeps inside the
limit. This record does not decide how the engine counts, nor what a reader
does with an elided agent or a new epoch.
