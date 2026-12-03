# ADR-0013: Copy a company's usage totals onto its status, whole, on a jittered interval, and never lower one within a series

- **Status:** accepted
- **Authority:** `internal/controller`, `config_usage.go`;
  `docs/concepts/runtime.md`, "Usage totals"
- **Enforced-by:** `internal/controller.TestUsageTotalsFollowTheEngine`,
  `internal/controller.TestUsageTotalsAreReadOnTheirIntervalAlone`,
  `internal/controller.TestAUsageReadIsJittered`,
  `internal/controller.TestNoTotalEverFallsWithinASeries`,
  `internal/engine.TestUsageTotalsReadsTheContract`,
  `internal/engine.TestEngineUsageTotalsAnswerTheGrantAlone`,
  `test/crd.TestCompanyUsageTotalsStatus`,
  the config suite's operate spec

## Context

A company's engine serves its cumulative usage on its operate routes
(`GET /operate/v1/usage/totals`, feature `operate.usage_totals`): a source,
an epoch, the instant it answered and a total per meter, none of which falls
within one source and epoch. Whatever reads companies from the cluster wants
those totals without reaching into each company's engine, which would need
the operate credential and a route to every data pod.

## Decision

The config reconciler copies the answer onto `status.usageTotals`, whole and
as the engine gives it, with `UsageTotalsReported` saying whether it is the
latest. It reads only where the class sets `spec.operate` and the engine
announces the feature, with the operate credential it already holds, once
every five minutes less up to a fifth at random, never on every reconcile.
It writes through the merge patch that carries its other status fields, so
it touches no field another writer owns. It never makes a total up: a read
that fails keeps the last answer and says why, without failing the
reconcile, and an answer under the source and epoch held with a total below
the one held is not recorded.

## Consequences

A reader keys a series by source and epoch, takes `observedAt` as the
reading's time, and ignores a meter it does not know. The totals are up to
an interval old, and an operator that restarts reads them at its first
reconcile of each company. The obvious alternative, a reader calling each
engine itself, hands every reader the operate credential and a route into
each company. Recording the larger of two answers meter by meter is ruled
out too: it would put totals in status that no single answer held. This
record does not decide how the engine counts, nor what a reader does with
an epoch change; both are the engine's and the reader's.
