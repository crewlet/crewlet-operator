# ADR-0013: Copy a company's usage totals onto its status, whole, on a jittered interval, and never lower one within a series

- **Status:** accepted; ADR-0018 changes "copies the answer whole" for the
  agents an answer lists: one a later answer leaves out keeps its last figure
- **Authority:** `internal/controller`, `config_usage.go`;
  `docs/concepts/runtime.md`, "Usage totals"
- **Enforced-by:** `internal/controller.TestUsageTotalsFollowTheEngine`,
  `internal/controller.TestUsageTotalsAreReadOnTheirIntervalAlone`,
  `internal/controller.TestAUsageReadIsJittered`,
  `internal/controller.TestNoTotalEverFallsWithinASeries`,
  `internal/controller.TestUsageTotalsAreReadWhateverBecameOfTheDocument`,
  `internal/controller.TestAReconcileThatNeverReachesTheEngineStillReadsItsTotals`,
  `internal/controller.TestAConflictedStatusWriteWeighsTheAnswerAgain`,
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
every five minutes less up to a fifth at random, never on every reconcile,
and on every path of the reconcile: the totals are the engine's, whatever
became of the document, so a read that is due while the engine is down,
rolling out or refusing the document turns the condition Unknown. It writes
through the merge patch that carries its other status fields, so it touches
no field another writer owns, and weighs the answer again against the
Company a conflicted write reads anew. It never makes a total up: a read
that fails, or an answer outside the engine's contract, keeps the last
answer and says why, without failing the reconcile, and an answer under the
source and epoch held with a total below the one held, or without a meter
held, is not recorded.

## Consequences

A reader keys a series by source and epoch, takes `observedAt` as the
reading's time (to the microsecond), ignores a meter it does not know, and
reads the totals as current only while `UsageTotalsReported` is True. A
meter the engine stops listing within a series freezes every total until it
is listed again or a new epoch begins, since recording the answer would drop
a total a reader holds. The totals are up to
an interval old, and an operator that restarts reads them at its first
reconcile of each company. The obvious alternative, a reader calling each
engine itself, hands every reader the operate credential and a route into
each company. Recording the larger of two answers meter by meter is ruled
out too: it would put totals in status that no single answer held. This
record does not decide how the engine counts, nor what a reader does with
an epoch change; both are the engine's and the reader's.
