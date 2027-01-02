package engine_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/engine/enginetest"
)

// These tests run the client against the real engine every suite runs
// (see enginetest), so a change in the engine's API that the client does not
// follow fails here rather than in a cluster.

// eventually polls check until it returns nil or the deadline passes.
func eventually(t *testing.T, what string, check func() error) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		err := check()
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: still failing after 30s: %v", what, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// TestEngineReadyFollowsTheFirstApply pins what Ready means on an engine: an
// engine with no company answers, and is not ready, until a company has been
// applied.
func TestEngineReadyFollowsTheFirstApply(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	client := enginetest.Start(t).Client()

	err := client.Ready(ctx)
	var notReady *engine.NotReadyError
	if !errors.Is(err, engine.ErrNotReady) || !errors.As(err, &notReady) || notReady.Reason != unconfigured {
		t.Fatalf("Ready() before the first apply = %v, want ErrNotReady with reason unconfigured", err)
	}
	if _, err := client.ActiveConfig(ctx); !errors.Is(err, engine.ErrNoActiveRevision) {
		t.Fatalf("ActiveConfig() before the first apply = %v, want ErrNoActiveRevision", err)
	}

	if _, err := client.ApplyConfig(ctx, engine.ApplyRequest{
		Document: []byte(enginetest.MinimalCompany), Summary: "enginetest: first company", CreateOnly: true,
	}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "Ready() after the first apply", func() error { return client.Ready(ctx) })
}

// TestEngineReloadActivatesTheDocumentAgain pins the gesture the config
// reconciler makes after it removes a value from the engine's store while the
// next document cannot be applied: the active document is activated again,
// unchanged, as a new revision at a later epoch, so the engine reads its
// store again; with no document there is none to activate.
func TestEngineReloadActivatesTheDocumentAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	client := enginetest.Start(t).Client()

	if _, err := client.ReloadConfig(ctx, "enginetest: nothing to reload"); !errors.Is(err, engine.ErrNoActiveRevision) {
		t.Fatalf("ReloadConfig() before the first apply = %v, want ErrNoActiveRevision", err)
	}
	applied, err := client.ApplyConfig(ctx, engine.ApplyRequest{
		Document: []byte(enginetest.MinimalCompany), Summary: "enginetest: reload", CreateOnly: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	before, err := client.ActiveConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const summary = "enginetest: read the store again"
	reloaded, err := client.ReloadConfig(ctx, summary)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.RevisionID == "" || reloaded.RevisionID == applied.RevisionID || reloaded.Epoch <= applied.Epoch {
		t.Fatalf("ReloadConfig() = %+v after the apply's %+v, want a new revision at a later epoch", reloaded, applied)
	}
	// READ ONCE: GET /config answers the fleet's activation pointer, which
	// the reload moved before it answered, whatever the node has applied.
	after, err := client.ActiveConfig(ctx)
	switch {
	case err != nil:
		t.Fatal(err)
	case after.RevisionID != reloaded.RevisionID:
		t.Fatalf("the active revision right after the reload is %s, want %s", after.RevisionID, reloaded.RevisionID)
	case !bytes.Equal(after.Document, before.Document):
		t.Fatalf("the reloaded document differs:\n%s\nwant\n%s", after.Document, before.Document)
	}
}

// TestEngineHealthReportsTheAppliedEpoch pins what the config reconciler
// waits for after a write: the engine applies the revision asynchronously,
// never reading a diverged posture while it does, and its /health then
// reports it applied, converged (posture serve) and ok, with an applied epoch
// that reaches the epoch the write returned; and the node's record in /fleet,
// which follows /health and is waited for as it is, names that epoch, its
// revision and a clean outcome, and that revision as the one it runs and, a
// data node's store outliving a restart, the one it would start on: the
// engine moves what it starts on before it records the apply, so no record
// names the applied revision as run and not as started on.
func TestEngineHealthReportsTheAppliedEpoch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	client := enginetest.Start(t).Client()

	before, err := client.Health(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if before.Status != unconfigured || before.Configured {
		t.Fatalf("Health() before the first apply = %+v, want status unconfigured and not configured", before)
	}

	applied, err := client.ApplyConfig(ctx, engine.ApplyRequest{
		Document: []byte(enginetest.MinimalCompany), Summary: "enginetest: health", CreateOnly: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var diverged []engine.Health
	eventually(t, "the engine reporting the write's epoch applied", func() error {
		h, err := client.Health(ctx)
		switch {
		case err != nil:
			return err
		case h.AppliedEpoch < applied.Epoch && h.Posture.Diverged():
			// The config reconciler reads a diverged posture as a failed
			// apply: one that applies reads wait until it has.
			diverged = append(diverged, h)
			return fmt.Errorf("applied epoch %d is behind the write's %d, posture %q", h.AppliedEpoch, applied.Epoch, h.Posture)
		case h.AppliedEpoch < applied.Epoch:
			return fmt.Errorf("applied epoch %d is behind the write's %d", h.AppliedEpoch, applied.Epoch)
		case h.Status != "ok" || !h.Configured || h.Posture != engine.PostureServe:
			return fmt.Errorf("Health() = %+v, want status ok, configured, posture serve", h)
		}
		return nil
	})
	if len(diverged) > 0 {
		t.Errorf("Health() read a diverged posture during an apply that succeeded: %+v", diverged)
	}
	// THE PEERS' RECORD FOLLOWS /health, waited for as /health was. The
	// engine moves its own progress, which /health reads, then writes its
	// boot row to its own store, and only then the record its peers read in
	// /fleet to the coordination store (Crewlet's internal/engine
	// Reconciler.apply), so a read between finds the record not yet written.
	want := engine.ApplyRecord{
		Epoch: applied.Epoch, RevisionID: applied.RevisionID, Status: engine.ApplyOK, Serving: applied.RevisionID,
		Boots: applied.RevisionID,
	}
	eventually(t, "the engine's /fleet record of the apply", func() error {
		fleet, err := client.Fleet(ctx)
		if err != nil {
			return err
		}
		record := fleet.LastApply()
		settled, err := recordSettled(&record, &want)
		if err != nil {
			t.Fatal(err)
		}
		if !settled {
			return fmt.Errorf("LastApply() = %+v, not yet the apply's record", record)
		}
		return nil
	})
}

// recordSettled reports whether record, a node's /fleet record of its last
// apply, is want, the record of the apply the case made: false while the
// record is behind want's epoch, which is a record not yet written (the zero
// record) or one of an earlier apply, and an error naming the record for one
// at want's epoch or later that is not want, which waiting will not change.
// FAILING FAST THERE IS ON PURPOSE: an error record at the apply's epoch is the
// engine's account of a failed apply, not a lag, so do not turn it into a wait.
func recordSettled(record, want *engine.ApplyRecord) (bool, error) {
	switch {
	case *record == *want:
		return true, nil
	case record.Epoch < want.Epoch:
		return false, nil
	}
	return false, fmt.Errorf("LastApply() = %+v, want %+v", *record, *want)
}

// A RECORD NOT YET WRITTEN IS WAITED FOR, AND A WRONG ONE FAILS AT ONCE: the
// zero record and an earlier apply's are the lag between the engine's own
// progress and its peers' record; a record at the apply's epoch that names
// another revision, or a failure, is not, and fails naming itself.
func TestARecordOfTheApplyIsWaitedForAndAWrongOneFails(t *testing.T) {
	t.Parallel()
	const applied, before, another = "applied-revision", "earlier-revision", "another-revision"
	want := engine.ApplyRecord{Epoch: 3, RevisionID: applied, Status: engine.ApplyOK, Serving: applied, Boots: applied}
	earlier := engine.ApplyRecord{Epoch: 2, RevisionID: before, Status: engine.ApplyOK, Serving: before, Boots: before}
	other := want
	other.RevisionID, other.Serving, other.Boots = another, another, another
	failed := want
	failed.Status, failed.Serving, failed.Boots = engine.ApplyError, before, before
	for _, tc := range []struct {
		name    string
		record  engine.ApplyRecord
		settled bool
		wrong   bool
	}{
		{"not yet written", engine.ApplyRecord{}, false, false},
		{"an earlier apply's", earlier, false, false},
		{"the apply's", want, true, false},
		{"another revision at the apply's epoch", other, false, true},
		{"a failure at the apply's epoch", failed, false, true},
	} {
		settled, err := recordSettled(&tc.record, &want)
		if settled != tc.settled || (err != nil) != tc.wrong {
			t.Errorf("%s: recordSettled = (%v, %v), want settled %v, wrong %v", tc.name, settled, err, tc.settled, tc.wrong)
		}
		if tc.wrong && (err == nil || !strings.Contains(err.Error(), tc.record.RevisionID)) {
			t.Errorf("%s: the failure %v does not name the record", tc.name, err)
		}
	}
}

// TestEngineFleetNamesTheSeatsHolder pins the read of /fleet against the
// engine: the answering node, its roles, broker and labels, the seat it holds
// because its labels match the seat's placement, the two it takes not, one
// whose placement no node matches and one whose harness the node is without,
// each with why, and the fleet's activation, which names the fleet's revision
// at its epoch.
func TestEngineFleetNamesTheSeatsHolder(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const node = "nimbus-data-0"
	labels := map[string]string{poolLabel: dataPool}
	absent := filepath.Join(t.TempDir(), "claude")
	company := strings.Replace(enginetest.MinimalCompany, "providers:\n  llm:\n", `providers:
  llm:
    absent:
      model: sonnet
      auth: {mode: api-key, api_key: "${ENGINETEST_LLM_API_KEY}"}
      overrides: {binary: `+absent+`}
`, 1) + `    placement:
      labels: {crewlet.ai/pool: data}
  - name: Bo
    goal: "Answer what Ana cannot"
    placement:
      labels: {crewlet.ai/pool: general}
  - name: Cy
    goal: "Answer what Bo cannot"
    llm: absent
`
	client := enginetest.Start(t, enginetest.WithNode(node, labels), enginetest.WithCompany([]byte(company))).Client()

	var fleet engine.Fleet
	eventually(t, "the node holding ana", func() error {
		var err error
		if fleet, err = client.Fleet(ctx); err != nil {
			return err
		}
		if lease, ok := fleet.Holder("ana", ""); !ok || lease.Node != node || lease.Epoch < 1 || lease.AcquiredAt.IsZero() {
			return fmt.Errorf("Holder(ana) = %+v, %t, want %s with an epoch and a tenure", lease, ok, node)
		}
		// What a node is without stands in its presence row, which follows its
		// reading of its machine.
		if cy, ok := fleet.Unplaced("cy"); !ok || len(cy.Missing) == 0 {
			return fmt.Errorf("Unplaced(cy) = %+v, %t, want what %s is without", cy, ok, node)
		}
		return nil
	})
	self, ok := fleet.Node(node)
	if fleet.ThisNode != node || !ok || self.Broker != engine.BrokerMember || self.Labels[poolLabel] != dataPool ||
		!slices.Contains(self.Roles, "seats") || self.Seats != 1 {
		t.Errorf("Fleet() = this node %q, node %+v (%t); want %s, a member labelled for data that holds one seat",
			fleet.ThisNode, self, ok, node)
	}
	bo, ok := fleet.Unplaced("bo")
	if _, held := fleet.Holder("bo", ""); held || !ok || len(bo.Missing) > 0 || bo.WaitsFor != "" {
		t.Errorf("bo: held %t, unplaceable %+v (%t); want held by nobody and unplaceable, as no node is labelled for its pool",
			held, bo, ok)
	}
	cy, _ := fleet.Unplaced("cy")
	program := engine.MachineThing{Kind: engine.MachineProgram, Name: absent}
	if _, held := fleet.Holder("cy", ""); held || len(cy.Missing) != 1 || cy.Missing[0].Node != node ||
		!slices.Contains(cy.Missing[0].Lacks, program) {
		t.Errorf("cy: held %t, unplaceable %+v; want held by nobody, as %s is without %+v", held, cy, node, program)
	}
	// The fleet's activation names the revision GET /config answers, at its
	// epoch: the one read that says which epoch a revision the operator did
	// not activate itself activated as, and that settles a write the engine
	// could not confirm.
	active, err := client.ActiveConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if a := fleet.Activation; a == nil || a.RevisionID != active.RevisionID || a.Epoch < 1 {
		t.Errorf("Fleet().Activation = %+v, want the fleet's revision %s at its epoch", a, active.RevisionID)
	}
}

// TestEngineApplyActivatesTheRevision pins the write's answer to what the engine
// then runs: the revision it names is the active one, at the epoch it names.
func TestEngineApplyActivatesTheRevision(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	client := enginetest.Start(t).Client()

	applied, err := client.ApplyConfig(ctx, engine.ApplyRequest{
		Document: []byte(enginetest.MinimalCompany), Summary: "enginetest: apply", CreateOnly: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if applied.RevisionID == "" || applied.Epoch == 0 || applied.Warnings == nil {
		t.Fatalf("ApplyConfig() = %+v, want a revision, an epoch and a non-nil warning list", applied)
	}
	eventually(t, "the engine applying the revision", func() error {
		active, err := client.ActiveConfig(ctx)
		if err != nil {
			return err
		}
		health, err := client.Health(ctx)
		switch {
		case err != nil:
			return err
		case active.RevisionID != applied.RevisionID:
			t.Fatalf("active revision = %q, want the applied %q", active.RevisionID, applied.RevisionID)
		case !strings.Contains(string(active.Document), "name: Acme"):
			t.Fatalf("active document does not carry the company's name:\n%s", active.Document)
		case health.AppliedEpoch < applied.Epoch:
			return fmt.Errorf("applied epoch %d is behind the write's %d", health.AppliedEpoch, applied.Epoch)
		}
		return nil
	})

	if _, err := client.ApplyConfig(ctx, engine.ApplyRequest{
		Document: []byte(enginetest.MinimalCompany), Summary: "enginetest: again", CreateOnly: true,
	}); !errors.Is(err, engine.ErrAlreadyConfigured) {
		t.Fatalf("a second create-only apply = %v, want ErrAlreadyConfigured", err)
	}
}

// TestEngineStaleIfMatchIsRevisionAdvanced pins the compare-and-set the operator
// relies on to never overwrite a revision it has not seen.
func TestEngineStaleIfMatchIsRevisionAdvanced(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	client := enginetest.Start(t, enginetest.WithCompany([]byte(enginetest.MinimalCompany))).Client()

	seeded, err := client.ActiveConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	next, err := client.ApplyConfig(ctx, engine.ApplyRequest{
		Document: []byte(enginetest.MinimalCompany + "mission: \"Ship\"\n"),
		Summary:  "enginetest: on top of the seed", IfMatch: seeded.RevisionID,
	})
	if err != nil {
		t.Fatalf("ApplyConfig() with a current If-Match = %v", err)
	}

	_, err = client.ApplyConfig(ctx, engine.ApplyRequest{
		Document: []byte(enginetest.MinimalCompany), Summary: "enginetest: stale", IfMatch: seeded.RevisionID,
	})
	if !errors.Is(err, engine.ErrRevisionAdvanced) {
		t.Fatalf("ApplyConfig() with a stale If-Match = %v, want ErrRevisionAdvanced", err)
	}
	var apiErr *engine.APIError
	if !errors.As(err, &apiErr) || apiErr.CurrentRevisionID != next.RevisionID {
		t.Fatalf("ApplyConfig() with a stale If-Match = %v, want the current revision %q named", err, next.RevisionID)
	}
	// A failed precondition, as HTTP says of a condition the request
	// stated: only a write that named no revision loses with a 409.
	if apiErr.StatusCode != http.StatusPreconditionFailed {
		t.Errorf("ApplyConfig() with a stale If-Match answered %d, want 412", apiErr.StatusCode)
	}
}

// TestEngineDryRunLocatesProblems pins what attribution is built on: the engine
// refuses an invalid document with each problem's path and seat, and a dry run
// changes nothing.
func TestEngineDryRunLocatesProblems(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	client := enginetest.Start(t, enginetest.WithCompany([]byte(enginetest.MinimalCompany))).Client()
	before, err := client.ActiveConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}

	valid, err := client.ApplyConfig(ctx, engine.ApplyRequest{Document: []byte(enginetest.MinimalCompany), DryRun: true})
	if err != nil {
		t.Fatalf("dry run of a valid document = %v", err)
	}
	if valid.BaseRevisionID != before.RevisionID || valid.RevisionID != "" {
		t.Fatalf("dry run = %+v, want it checked against %q and nothing stored", valid, before.RevisionID)
	}

	invalid := enginetest.MinimalCompany + `  - name: Bob
    goal: "Review the work"
    llm: nowhere
`
	_, err = client.ApplyConfig(ctx, engine.ApplyRequest{Document: []byte(invalid), DryRun: true})
	var verr *engine.ValidationError
	if !errors.As(err, &verr) {
		t.Fatalf("dry run of an invalid document = %v, want a *ValidationError", err)
	}
	i := slices.IndexFunc(verr.Problems, func(p engine.Problem) bool { return p.Path == "roles[1].llm" })
	if i < 0 {
		t.Fatalf("problems %+v, want one at roles[1].llm", verr.Problems)
	}
	p := verr.Problems[i]
	if p.Seat != "bob" || !slices.Equal(p.Segments, rolesOneLLM) {
		t.Fatalf("problem = %+v, want it on seat bob at %v", p, rolesOneLLM)
	}

	after, err := client.ActiveConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after.RevisionID != before.RevisionID {
		t.Fatalf("the active revision moved from %q to %q on dry runs", before.RevisionID, after.RevisionID)
	}
}

// TestEngineRefusesADocumentTooLargeToActivate pins the refusal the operator
// reports as the document's size, as the engine makes it: a document whose
// body the engine reads whole, but which, sealed as the engine stores it as
// the activation's body, is past what one value of its coordination store
// holds, is refused with the sizes, its
// dry run as its write; and a body past what the engine reads of one request
// is refused naming none, the client naming the bytes it sent. Neither stores
// anything.
func TestEngineRefusesADocumentTooLargeToActivate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	client := enginetest.Start(t, enginetest.WithCompany([]byte(enginetest.MinimalCompany))).Client()
	before, err := client.ActiveConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// A seat's goal of a mebibyte of <, which the engine stores as JSON, six
	// bytes each: a document of six mebibytes, sealed a third larger, from a
	// body of one.
	escaped := []byte(enginetest.MinimalCompany + "  - name: Bob\n    goal: \"" + strings.Repeat("<", 1<<20) + "\"\n")
	for _, dryRun := range []bool{true, false} {
		_, err := client.ApplyConfig(ctx, engine.ApplyRequest{
			Document: escaped, Summary: "enginetest: past what the body carries", IfMatch: before.RevisionID,
			DryRun: dryRun,
		})
		var tooLarge *engine.DocumentTooLargeError
		if !errors.As(err, &tooLarge) {
			t.Fatalf("ApplyConfig(dry run %v) of a document past what its activation carries = %v, want a "+
				"*DocumentTooLargeError", dryRun, err)
		}
		if tooLarge.DocumentBytes <= len(escaped) || tooLarge.MaxBodyBytes == 0 ||
			tooLarge.BodyBytes <= tooLarge.MaxBodyBytes || tooLarge.Hint == "" {
			t.Fatalf("ApplyConfig(dry run %v) refused %+v, want the document as the engine stores it, larger than the "+
				"%d bytes sent, a sealed body past the bound, and a remedy", dryRun, tooLarge, len(escaped))
		}
	}

	oversized := []byte(enginetest.MinimalCompany + "  - name: Bob\n    goal: \"" + strings.Repeat("a", 5<<20) + "\"\n")
	_, err = client.ApplyConfig(ctx, engine.ApplyRequest{Document: oversized, DryRun: true})
	var tooLarge *engine.DocumentTooLargeError
	if !errors.As(err, &tooLarge) || *tooLarge != (engine.DocumentTooLargeError{DocumentBytes: len(oversized)}) {
		t.Fatalf("ApplyConfig() of a body past what the engine reads = %#v, want a *DocumentTooLargeError of the %d "+
			"bytes sent", err, len(oversized))
	}

	after, err := client.ActiveConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after.RevisionID != before.RevisionID {
		t.Fatalf("the active revision moved from %q to %q on refused writes", before.RevisionID, after.RevisionID)
	}
}

// TestEngineSecretsRoundTrip pins the secret store's surface: a put is listed
// with its author and the credential it authenticated with, a delete says
// whether it removed anything.
func TestEngineSecretsRoundTrip(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	client := enginetest.Start(t).Client()
	const name = "K8S_SECRET_SLACK_BOTTOKEN_ABCD"

	if err := client.PutSecret(ctx, name, []byte("xoxb-not-a-real-token\n")); err != nil {
		t.Fatal(err)
	}
	listed, err := client.ListSecrets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(listed, func(s engine.SecretInfo) bool { return s.Name == name })
	if i < 0 {
		t.Fatalf("ListSecrets() = %+v, want %s listed", listed, name)
	}
	self := engine.TokenLogin(enginetest.OperatorTokenID)
	if s := listed[i]; s.Source != "api" || s.UpdatedBy != self || s.OperatorID != self || s.KeyID == "" ||
		s.UpdatedAt.IsZero() {
		t.Fatalf("listed secret = %+v, want source api, written by and with %s, sealed and timestamped", s, self)
	}

	for _, want := range []bool{true, false} {
		removed, err := client.DeleteSecret(ctx, name)
		if err != nil || removed.Removed != want || removed.Reload != nil {
			t.Fatalf("DeleteSecret() = %+v, %v, want removed %v, nothing re-activated, nil", removed, err, want)
		}
	}
	listed, err = client.ListSecrets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(listed, func(s engine.SecretInfo) bool { return s.Name == name }) {
		t.Fatalf("ListSecrets() after the delete = %+v, still lists %s", listed, name)
	}
}

// TestEngineASecretWriteReactivatesTheRevisionThatReadsIt pins what the
// operator's secret sync and withdrawals rest on (Crewlet's ADR-0070): a
// batch write of values the active revision reads is one re-activation of it,
// unchanged, which the 200 names and the engine then runs; a write or a
// removal of a value nothing reads re-activates nothing; and a removal of a
// value the revision reads re-activates it as a write does.
func TestEngineASecretWriteReactivatesTheRevisionThatReadsIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	eng := enginetest.Start(t)
	client := eng.Client()
	const read, unread = "ENGINETEST_LLM_API_KEY", "ENGINETEST_READ_BY_NOTHING"

	first, err := client.ApplyConfig(ctx, engine.ApplyRequest{
		Document: []byte(enginetest.MinimalCompany), Summary: "enginetest: reads " + read, CreateOnly: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	before, err := client.ActiveConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// One re-activation is one revision on top of the history: an epoch only
	// says which activation came later (enginetest's Revisions).
	history := eng.Revisions(t)
	reactivated := func(what string, reload *engine.Reload, after int64) {
		t.Helper()
		if !reload.Landed() || reload.Epoch <= after {
			t.Fatalf("%s: reload = %+v, want one re-activation, at an epoch past %d", what, reload, after)
		}
		now := eng.Revisions(t)
		if !slices.Equal(now, append([]string{reload.RevisionID}, history...)) {
			t.Fatalf("%s: the engine holds revisions %v, want the one re-activation %s on top of %v",
				what, now, reload.RevisionID, history)
		}
		history = now
		active, err := client.ActiveConfig(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if active.RevisionID != reload.RevisionID || !bytes.Equal(active.Document, before.Document) {
			t.Fatalf("%s: the engine runs revision %s, want the re-activation %s of the same document",
				what, active.RevisionID, reload.RevisionID)
		}
	}

	written, err := client.PutSecrets(ctx, map[string][]byte{read: []byte("sk-enginetest-not-a-key"), unread: []byte("x")}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(written.Names, []string{read, unread}) || len(written.ReadBy[read]) == 0 ||
		written.ReadBy[unread] == nil || len(written.ReadBy[unread]) != 0 {
		t.Fatalf("PutSecrets() = %+v, want both written, %s read and %s read by nothing", written, read, unread)
	}
	reactivated("the batch", written.Reload, first.Epoch)
	batch := written.Reload.Epoch

	written, err = client.PutSecrets(ctx, map[string][]byte{unread: []byte("y")}, false)
	if err != nil || written.Reload != nil {
		t.Fatalf("PutSecrets() of a value nothing reads = %+v, %v; want nothing re-activated", written, err)
	}
	removed, err := client.DeleteSecret(ctx, unread)
	if err != nil || !removed.Removed || removed.Reload != nil || len(removed.ReadBy) != 0 {
		t.Fatalf("DeleteSecret() of a value nothing reads = %+v, %v; want it removed and nothing re-activated", removed, err)
	}

	removed, err = client.DeleteSecret(ctx, read)
	if err != nil || !removed.Removed || len(removed.ReadBy) == 0 {
		t.Fatalf("DeleteSecret() of %s = %+v, %v; want it removed and read", read, removed, err)
	}
	reactivated("the removal", removed.Reload, batch)
}

// TestEngineDeferredWritesActivateNothingUntilTheLiveOne pins, against the
// real engine, what a secret sync's one activation rests on (Crewlet's
// ADR-0070, PUT /secrets/{name}?defer_reload=true): a batch written with
// defer_reload and a value written alone, as raw bytes, with defer_reload,
// both of a name the active revision reads, re-activate nothing and say so,
// and the one live write after them re-activates the revision exactly once,
// an epoch past where the deferred ones left it.
func TestEngineDeferredWritesActivateNothingUntilTheLiveOne(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	eng := enginetest.Start(t)
	client := eng.Client()
	const read = "ENGINETEST_LLM_API_KEY"

	first, err := client.ApplyConfig(ctx, engine.ApplyRequest{
		Document: []byte(enginetest.MinimalCompany), Summary: "enginetest: reads " + read, CreateOnly: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	history := eng.Revisions(t)
	deferred := func(what string, written engine.SecretsWritten) {
		t.Helper()
		if written.Reload == nil || !written.Reload.Deferred || written.Reload.Landed() || len(written.ReadBy[read]) == 0 {
			t.Fatalf("%s = %+v, want it deferred, nothing re-activated, and %s read", what, written, read)
		}
	}
	batch, err := client.PutSecrets(ctx, map[string][]byte{read: []byte("sk-enginetest-deferred")}, true)
	if err != nil {
		t.Fatal(err)
	}
	deferred("the deferred batch", batch)
	alone, err := client.WriteSecret(ctx, read, []byte{0xff, 0xfe, 's', 'k'}, true)
	if err != nil {
		t.Fatal(err)
	}
	deferred("the deferred single write", alone)
	if active, err := client.ActiveConfig(ctx); err != nil || active.RevisionID != first.RevisionID {
		t.Fatalf("after the deferred writes the engine runs %+v (%v), want revision %s still", active, err,
			first.RevisionID)
	}

	live, err := client.PutSecrets(ctx, map[string][]byte{read: []byte("sk-enginetest-live")}, false)
	if err != nil {
		t.Fatal(err)
	}
	// Exactly one: one revision on top of the history, since an epoch only
	// says which activation came later (enginetest's Revisions).
	if !live.Reload.Landed() || live.Reload.Epoch <= first.Epoch {
		t.Fatalf("the live write = %+v, want one re-activation, at an epoch past %d", live.Reload, first.Epoch)
	}
	if now := eng.Revisions(t); !slices.Equal(now, append([]string{live.Reload.RevisionID}, history...)) {
		t.Fatalf("after the live write the engine holds revisions %v, want its one re-activation %s on top of %v",
			now, live.Reload.RevisionID, history)
	}
	active, err := client.ActiveConfig(ctx)
	if err != nil || active.RevisionID != live.Reload.RevisionID {
		t.Fatalf("after the live write the engine runs %+v (%v), want its re-activation %s", active, err,
			live.Reload.RevisionID)
	}
}

// TestEngineIntegrationsOfACompanyWithoutAny pins the empty answers: no company
// reports no tools, and a company with no integration reports every tool as
// not in use.
func TestEngineIntegrationsOfACompanyWithoutAny(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	client := enginetest.Start(t).Client()

	tools, err := client.Integrations(ctx)
	if err != nil || len(tools) != 0 {
		t.Fatalf("Integrations() with no company = %+v, %v, want none", tools, err)
	}
	if _, err := client.ApplyConfig(ctx, engine.ApplyRequest{
		Document: []byte(enginetest.MinimalCompany), Summary: "enginetest: company", CreateOnly: true,
	}); err != nil {
		t.Fatal(err)
	}
	// The engine reports on the company it RUNS, which it does once it has
	// applied the revision, not when the write returns.
	eventually(t, "Ready() after the apply", func() error { return client.Ready(ctx) })
	tools, err = client.Integrations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(tools))
	for _, tool := range tools {
		keys = append(keys, tool.Key)
		if tool.State != engine.IntegrationNotInUse || len(tool.Surfaces) != 0 {
			t.Errorf("tool %+v, want not in use with no surfaces", tool)
		}
	}
	if !slices.Contains(keys, "ssh") {
		t.Errorf("Integrations() reports tools %v, want ssh among them", keys)
	}
}

// TestEngineRefusesAWrongToken pins ErrUnauthorized against the engine's guard,
// and that the second token the harness configures is accepted.
func TestEngineRefusesAWrongToken(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := enginetest.Start(t, enginetest.WithCompanyWriters(enginetest.OperatorTokenID))
	if _, err := engine.New(e.URL, "not-"+e.OperatorToken).ListSecrets(ctx); !errors.Is(err, engine.ErrUnauthorized) {
		t.Fatalf("ListSecrets() with a wrong token = %v, want ErrUnauthorized", err)
	}
	if _, err := engine.New(e.URL, e.AccessToken).ListSecrets(ctx); err != nil {
		t.Fatalf("ListSecrets() with the access token = %v", err)
	}
}

// TestEngineRefusesAManagedDocumentToEveryOtherToken pins what the operator
// relies on when it renders api.auth.company_writers under Enforce: the token
// the list names writes the company document as before, while every other
// token is refused any change to it, a dry run included, with
// ErrConfigManaged naming the writers, and the document stays as it was. The
// same token still reads the document and writes the secret store, which a
// person keeps for rotating a leaked credential.
func TestEngineRefusesAManagedDocumentToEveryOtherToken(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := enginetest.Start(t, enginetest.WithCompanyWriters(enginetest.OperatorTokenID))
	operator := e.Client()
	access := engine.New(e.URL, e.AccessToken)

	refused := func(what string, err error) {
		t.Helper()
		var apiErr *engine.APIError
		if !errors.Is(err, engine.ErrConfigManaged) || !errors.As(err, &apiErr) ||
			!slices.Equal(apiErr.ManagedBy, []string{enginetest.OperatorTokenID}) {
			t.Fatalf("%s with the access token = %v, want ErrConfigManaged naming %s as the writer", what, err, enginetest.OperatorTokenID)
		}
	}
	_, err := access.ApplyConfig(ctx, engine.ApplyRequest{
		Document: []byte(enginetest.MinimalCompany), Summary: "enginetest: not a writer", CreateOnly: true,
	})
	refused("the first apply", err)

	first, err := operator.ApplyConfig(ctx, engine.ApplyRequest{
		Document: []byte(enginetest.MinimalCompany), Summary: "enginetest: the writer", CreateOnly: true,
	})
	if err != nil {
		t.Fatalf("the first apply with the operator token: %v", err)
	}

	edited := []byte(strings.Replace(enginetest.MinimalCompany, "name: Acme", "name: Edited", 1))
	_, err = access.ApplyConfig(ctx, engine.ApplyRequest{Document: edited, DryRun: true})
	refused("a dry run", err)
	_, err = access.ApplyConfig(ctx, engine.ApplyRequest{Document: edited, Summary: "enginetest: an edit", IfMatch: first.RevisionID})
	refused("an edit", err)

	active, err := access.ActiveConfig(ctx)
	if err != nil {
		t.Fatalf("reading the managed document with the access token: %v", err)
	}
	if active.RevisionID != first.RevisionID || strings.Contains(string(active.Document), "Edited") {
		t.Fatalf("the engine runs revision %s:\n%s\nwant the operator's %s, unchanged", active.RevisionID, active.Document, first.RevisionID)
	}
	if err := access.PutSecret(ctx, "ENGINETEST_ROTATED", []byte("rotated")); err != nil {
		t.Fatalf("writing the secret store with the access token: %v", err)
	}

	second, err := operator.ApplyConfig(ctx, engine.ApplyRequest{Document: edited, Summary: "enginetest: the writer edits", IfMatch: first.RevisionID})
	if err != nil {
		t.Fatalf("an edit with the operator token: %v", err)
	}
	// READ ONCE, right after the write: GET /config answers the fleet's
	// activation pointer, which the write moved, never the revision this
	// node is still applying, so the read after a write is the write.
	active, err = operator.ActiveConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if active.RevisionID != second.RevisionID {
		t.Fatalf("GET /config right after the operator's edit answers revision %s, want %s", active.RevisionID, second.RevisionID)
	}
}

// TestEngineARefusedRevisionKeepsServingTheOneBefore pins what the secret sync
// keeps for: a node that refuses the fleet's revision goes on running the
// revision it ran before, says so in /fleet, and, its store outliving the
// restart as a data pod's does, says it would start on that revision (Boots)
// and boots on it again when it restarts, which it can only while the secret
// store holds what that revision references. GET /config answers the fleet's
// revision all along, and GET /config/revisions/{id} the document of the one
// the node runs, its references whole, which is how the operator learns what
// that node needs.
func TestEngineARefusedRevisionKeepsServingTheOneBefore(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := enginetest.Start(t)
	client := e.Client()
	const kept, unset = "ENGINETEST_MODEL_SERVED", "ENGINETEST_MODEL_NEVER_SET"

	if err := client.PutSecret(ctx, kept, []byte(enginetest.StoredModelValue)); err != nil {
		t.Fatal(err)
	}
	served, err := client.ApplyConfig(ctx, engine.ApplyRequest{
		Document: enginetest.StoredModelCompany(kept), Summary: "enginetest: the revision that runs", CreateOnly: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the engine applying the first revision", func() error { return client.Ready(ctx) })

	// The next revision drops the value the first one references, and
	// references one the store does not hold, which the dry run accepts
	// and the apply refuses.
	refused, err := client.ApplyConfig(ctx, engine.ApplyRequest{
		Document: enginetest.StoredModelCompany(unset), Summary: "enginetest: the revision it refuses", IfMatch: served.RevisionID,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := func(record engine.ApplyRecord) error {
		if record.RevisionID != refused.RevisionID || record.Epoch != refused.Epoch || record.Status != engine.ApplyError ||
			record.Serving != served.RevisionID || record.Boots != served.RevisionID {
			return fmt.Errorf("LastApply() = %+v, want revision %s refused at epoch %d, serving and booting on %s",
				record, refused.RevisionID, refused.Epoch, served.RevisionID)
		}
		return nil
	}
	eventually(t, "the node refusing the second revision", func() error {
		fleet, err := client.Fleet(ctx)
		if err != nil {
			return err
		}
		return want(fleet.LastApply())
	})
	active, err := client.ActiveConfig(ctx)
	if err != nil || active.RevisionID != refused.RevisionID {
		t.Fatalf("ActiveConfig() = %s, %v; want the fleet's revision %s, which the node refused", active.RevisionID, err, refused.RevisionID)
	}
	running, err := client.Revision(ctx, served.RevisionID)
	if err != nil {
		t.Fatal(err)
	}
	if running.ID != served.RevisionID || !bytes.Contains(running.Document, []byte("${"+kept+"}")) {
		t.Fatalf("Revision(%s) = {%s, %s}, want its document, referencing ${%s}", served.RevisionID, running.ID, running.Document, kept)
	}

	// Restarted, the node starts on the revision it ran, and refuses the
	// fleet's again: it is ready, and says it runs the first.
	if err := e.Restart(t); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the restarted node ready", func() error { return client.Ready(ctx) })
	eventually(t, "the restarted node refusing the second revision again", func() error {
		fleet, err := client.Fleet(ctx)
		if err != nil {
			return err
		}
		return want(fleet.LastApply())
	})

	// Without the value the revision it runs references, it does not start
	// at all: the value the secret sync keeps for it.
	if _, err := client.DeleteSecret(ctx, kept); err != nil {
		t.Fatal(err)
	}
	if err := e.Restart(t); err == nil {
		t.Fatalf("the node started on revision %s with %s gone from its secret store, which its document references",
			served.RevisionID, kept)
	}
}

// TestEngineANodeThatRefusedEveryRevisionRunsNoCompany pins the row the secret
// sync reads as a node that runs no company, an attempt recorded (Status) and
// no revision served or started on (Serving and Boots ""), and what such a node
// boots on. keepServing's branch for that row (internal/controller) lets every
// delete from the store go ahead beside the node, because the node needs
// nothing of the store but the fleet's revision. That holds only while the
// engine keeps both halves: a node that has run nothing and refuses the fleet's
// revision records the attempt, rather than staying the zero record of a node
// that has not said, which keeps every value for as long as it runs; and
// restarted, with no revision it applied, it boots on nothing, not on the
// fleet's revision it refused, and tries that one again. This is the node that
// joined on an empty store, which one engine can be; a seat pod, whose store is
// scratch, boots on nothing at every start whatever it ran.
func TestEngineANodeThatRefusedEveryRevisionRunsNoCompany(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := enginetest.Start(t)
	client := e.Client()
	const unset = "ENGINETEST_MODEL_NEVER_SET"

	// The first revision references a value the store does not hold,
	// which the dry run accepts and the apply refuses.
	refused, err := client.ApplyConfig(ctx, engine.ApplyRequest{
		Document: enginetest.StoredModelCompany(unset), Summary: "enginetest: the revision it refuses", CreateOnly: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	runsNone := func() error {
		fleet, err := client.Fleet(ctx)
		if err != nil {
			return err
		}
		if record := fleet.LastApply(); record.RevisionID != refused.RevisionID || record.Epoch != refused.Epoch ||
			record.Status != engine.ApplyError || record.Serving != "" || record.Boots != "" {
			return fmt.Errorf("LastApply() = %+v, want revision %s refused at epoch %d, serving and booting on none",
				record, refused.RevisionID, refused.Epoch)
		}
		health, err := client.Health(ctx)
		if err != nil {
			return err
		}
		if health.Configured {
			return fmt.Errorf("Health() = %+v, want a node that runs no company", health)
		}
		return nil
	}
	eventually(t, "the node refusing the first revision", runsNone)

	// Restarted, it starts, which it would not on the revision it refused,
	// runs nothing, and says so beside its attempt at that revision again.
	if err := e.Restart(t); err != nil {
		t.Fatalf("the node that runs no company did not start again: %v", err)
	}
	eventually(t, "the restarted node running no company", runsNone)
}

// founderCompany is MinimalCompany with a human seat, founder, which a test
// puts a person on.
const founderCompany = enginetest.MinimalCompany + `  - name: Founder
    handle: founder
    kind: human
`

// TestEngineRefusesToTakeAHeldSeat pins what the operator reports as
// SeatHeld: once a person holds a human seat, a document that drops the seat,
// or makes it an agent's, is refused, a dry run included, as a
// *SeatHeldError that names the seat and a person on it, and the engine keeps
// the revision it runs.
func TestEngineRefusesToTakeAHeldSeat(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := enginetest.Start(t, enginetest.WithCompany([]byte(founderCompany)))
	client := e.Client()
	eventually(t, "Ready() on the seeded company", func() error { return client.Ready(ctx) })
	seeded, err := client.ActiveConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	e.AddPerson(t, "founder@acme.example", seatFounder)

	agent := strings.Replace(founderCompany, "    kind: human\n", "    kind: agent\n    goal: \"Found the company\"\n", 1)
	for _, c := range []struct{ name, document string }{
		{"a document without the seat", enginetest.MinimalCompany},
		{"a document that makes it an agent's", agent},
	} {
		for _, dryRun := range []bool{true, false} {
			_, err := client.ApplyConfig(ctx, engine.ApplyRequest{
				Document: []byte(c.document), Summary: "enginetest: " + c.name, DryRun: dryRun, IfMatch: seeded.RevisionID,
			})
			var held *engine.SeatHeldError
			if !errors.As(err, &held) {
				t.Fatalf("%s (dry run %v) = %v, want a *SeatHeldError", c.name, dryRun, err)
			}
			want := map[string]engine.SeatHolder{seatFounder: {Kind: engine.HolderPerson, Stage: stageActive}}
			if !maps.Equal(held.Held, want) {
				t.Fatalf("%s (dry run %v) names %v as held, want %v", c.name, dryRun, held.Held, want)
			}
		}
	}
	if active, err := client.ActiveConfig(ctx); err != nil || active.RevisionID != seeded.RevisionID {
		t.Fatalf("ActiveConfig() = %+v, %v; want the seeded revision %s, unchanged", active, err, seeded.RevisionID)
	}
}

// TestEngineOperateCapabilitiesAnswerTheGrantAlone pins what the operate grant
// opens on the real engine: GET /operate/capabilities answers its credential,
// from an allowed source, with every version and feature the engine serves;
// the operator's admin token is refused there; and a caller outside the
// allowed sources meets an unserved path, as every caller of an engine that
// grants none does.
func TestEngineOperateCapabilitiesAnswerTheGrantAlone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	granted := enginetest.Start(t, enginetest.WithOperate("127.0.0.0/8"))
	got, err := granted.OperateClient().OperateCapabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(got.Versions, "v1") || !slices.Contains(got.Features, "operate.health") || got.Schema < 1 {
		t.Errorf("OperateCapabilities() = %+v, want schema 1 or later serving v1 and operate.health", got)
	}
	if _, err := granted.Client().OperateCapabilities(ctx); !errors.Is(err, engine.ErrUnauthorized) {
		t.Errorf("OperateCapabilities() with the operator's admin token = %v, want ErrUnauthorized", err)
	}

	elsewhere := enginetest.Start(t, enginetest.WithOperate("10.0.0.0/8"))
	if _, err := elsewhere.OperateClient().OperateCapabilities(ctx); !errors.Is(err, engine.ErrNoRoute) {
		t.Errorf("OperateCapabilities() from outside the allowed sources = %v, want ErrNoRoute", err)
	}
	if _, err := enginetest.Start(t).Client().OperateCapabilities(ctx); !errors.Is(err, engine.ErrNoRoute) {
		t.Errorf("OperateCapabilities() of an engine that grants none = %v, want ErrNoRoute", err)
	}
}

// TestEngineUsageTotalsAnswerTheGrantAlone runs GET /operate/v1/usage/totals
// against the real engine: it announces the feature, answers the operate
// credential within the route's contract under one source and epoch, with
// every meter at zero before any use, and refuses the operator's admin token.
func TestEngineUsageTotalsAnswerTheGrantAlone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := enginetest.Start(t, enginetest.WithOperate("127.0.0.0/8"))
	capabilities, err := e.OperateClient().OperateCapabilities(ctx)
	if err != nil || !slices.Contains(capabilities.Features, engine.FeatureUsageTotals) {
		t.Fatalf("OperateCapabilities() = %+v, %v; want %s announced", capabilities, err, engine.FeatureUsageTotals)
	}
	first, err := e.OperateClient().UsageTotals(ctx)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(first.Meters))
	for _, m := range first.Meters {
		names = append(names, m.Name)
		if m.Total != 0 {
			t.Errorf("meter %s of an engine nobody has used is %d, want 0", m.Name, m.Total)
		}
	}
	for _, want := range []string{"agent_runs", "busy_seconds", "compute_seconds", "llm_input_tokens",
		"llm_output_tokens", "tool_calls"} {
		if !slices.Contains(names, want) {
			t.Errorf("UsageTotals() lists %v, want %s among them", names, want)
		}
	}
	if len(first.Agents) != 0 || first.AgentsElided != 0 {
		t.Errorf("UsageTotals() of an engine nobody has used lists agents %+v, %d elided; want none", first.Agents,
			first.AgentsElided)
	}
	again, err := e.OperateClient().UsageTotals(ctx)
	if err != nil || again.Source != first.Source || again.Epoch != first.Epoch {
		t.Errorf("a second UsageTotals() = %+v, %v; want the first's source %s and epoch %s", again, err, first.Source,
			first.Epoch)
	}
	if _, err := e.Client().UsageTotals(ctx); !errors.Is(err, engine.ErrUnauthorized) {
		t.Errorf("UsageTotals() with the operator's admin token = %v, want ErrUnauthorized", err)
	}
}

// TestEngineGaugesAnswerTheGrantAlone runs GET /operate/v1/gauges against the
// real engine: announced as operate.gauges, read with the operate credential,
// counting no turn running before any, and refused to the operator's admin
// token.
func TestEngineGaugesAnswerTheGrantAlone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := enginetest.Start(t, enginetest.WithOperate("127.0.0.0/8"))
	capabilities, err := e.OperateClient().OperateCapabilities(ctx)
	if err != nil || !slices.Contains(capabilities.Features, engine.FeatureGauges) {
		t.Fatalf("OperateCapabilities() = %+v, %v; want %s announced", capabilities, err, engine.FeatureGauges)
	}
	admin := e.Client()
	if _, err := admin.ApplyConfig(ctx, engine.ApplyRequest{
		Document: []byte(enginetest.MinimalCompany), Summary: "enginetest: a company to count", CreateOnly: true,
	}); err != nil {
		t.Fatal(err)
	}
	// The people are counted from a directory copy that holds every change
	// the identity log held when asked, which a node that has just started
	// may not yet: until then the engine answers 503.
	var got engine.Gauges
	eventually(t, "Gauges() answered", func() error {
		got, err = e.OperateClient().Gauges(ctx)
		return err
	})
	if got.RunningTurns != 0 || got.ObservedAt.IsZero() {
		t.Errorf("Gauges() of an engine nobody has used = %+v, want no turn running and its instant", got)
	}
	if _, err := admin.Gauges(ctx); !errors.Is(err, engine.ErrUnauthorized) {
		t.Errorf("Gauges() with the operator's admin token = %v, want ErrUnauthorized", err)
	}
}

// TestEngineStatusReadsThroughTheOperateRoutes runs ReadingThrough against the
// real engine: the health, fleet and integrations it reads through the grant
// are the ones the admin routes answer, and a credential the engine does not
// hold is refused there, so the reads take no other way.
func TestEngineStatusReadsThroughTheOperateRoutes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := enginetest.Start(t, enginetest.WithOperate("127.0.0.0/8"))
	admin := e.Client()
	if _, err := admin.ApplyConfig(ctx, engine.ApplyRequest{
		Document: []byte(enginetest.MinimalCompany), Summary: "enginetest: a company to read", CreateOnly: true,
	}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "Ready() after the first apply", func() error { return admin.Ready(ctx) })
	through := admin.ReadingThrough(e.OperateClient())

	// The node applies its first revision after it answers ready, so the
	// two reads are compared once they agree on a settled node.
	eventually(t, "the same health through either route", func() error {
		direct, err := admin.Health(ctx)
		if err != nil {
			return err
		}
		got, err := through.Health(ctx)
		if err != nil {
			return err
		}
		if got != direct || !got.Configured {
			return fmt.Errorf("through operate %+v, the admin route %+v", got, direct)
		}
		return nil
	})
	fleet, err := through.Fleet(ctx)
	if err != nil || len(fleet.Nodes) == 0 {
		t.Errorf("Fleet() through operate = %+v, %v; want the live node", fleet, err)
	}
	tools, err := through.Integrations(ctx)
	if err != nil || len(tools) == 0 {
		t.Errorf("Integrations() through operate = %+v, %v; want every tool's state", tools, err)
	}
	for _, tool := range tools {
		if tool.Key == "" || tool.State == "" {
			t.Errorf("Integrations() through operate holds %+v, want a key and a state", tool)
		}
	}

	wrong := admin.ReadingThrough(engine.New(e.URL, strings.Repeat("w", 43)))
	if _, err := wrong.Health(ctx); !errors.Is(err, engine.ErrUnauthorized) {
		t.Errorf("Health() through operate with another credential = %v, want ErrUnauthorized", err)
	}
}

// TestEngineBackupTakesOneIntoTheOperateDirectory runs POST
// /operate/v1/backup against the real engine: it announces the feature, takes
// a backup with the operate credential into a directory of its own under the
// grant's backup directory, with the manifest written, refuses the operator's
// admin token, and refuses one more once the directory holds its limit.
func TestEngineBackupTakesOneIntoTheOperateDirectory(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := enginetest.Start(t, enginetest.WithOperate("127.0.0.0/8"))
	capabilities, err := e.OperateClient().OperateCapabilities(ctx)
	if err != nil || !slices.Contains(capabilities.Features, engine.FeatureBackup) {
		t.Fatalf("OperateCapabilities() = %+v, %v; want %s announced", capabilities, err, engine.FeatureBackup)
	}
	before := time.Now().Add(-time.Second)
	taken, err := e.OperateClient().Backup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if taken.TakenAt.Before(before) || taken.FinishedAt.Before(taken.TakenAt) {
		t.Errorf("Backup() = %+v, want taken after %s and finished after it was taken", taken, before)
	}
	if verbatim, err := time.Parse(time.RFC3339Nano, taken.TakenAtRFC3339); err != nil || !verbatim.Equal(taken.TakenAt) {
		t.Errorf("Backup() kept taken_at as %q (%v), want the engine's own text of %s", taken.TakenAtRFC3339, err, taken.TakenAt)
	}
	manifests, err := filepath.Glob(filepath.Join(e.Dir, "operate-backups", "*", "manifest.json"))
	if err != nil || len(manifests) != 1 {
		t.Errorf("the operate backup directory holds manifests %v (%v), want one", manifests, err)
	}
	if _, err := e.Client().Backup(ctx); !errors.Is(err, engine.ErrUnauthorized) {
		t.Errorf("Backup() with the operator's admin token = %v, want ErrUnauthorized", err)
	}
	var refused error
	for range 3 {
		if _, refused = e.OperateClient().Backup(ctx); refused != nil {
			break
		}
	}
	var apiErr *engine.APIError
	if !errors.As(refused, &apiErr) || apiErr.Code != engine.CodeBackupLimit {
		t.Errorf("Backup() past the directory's limit = %v, want code %s", refused, engine.CodeBackupLimit)
	}
}

// TestEngineLimitsTakeANoticeAndRefuseAStaleWrite runs GET and PUT
// /operate/v1/limits against the real engine: it announces operate.notices,
// stores a notice written at the version read and answers it back, keeps a
// people limit written back as read, refuses a write at the version it
// replaced as ErrStaleVersion, and refuses the operator's admin token.
func TestEngineLimitsTakeANoticeAndRefuseAStaleWrite(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := enginetest.Start(t, enginetest.WithOperate("127.0.0.0/8"))
	op := e.OperateClient()
	capabilities, err := op.OperateCapabilities(ctx)
	if err != nil || !slices.Contains(capabilities.Features, engine.FeatureNotices) {
		t.Fatalf("OperateCapabilities() = %+v, %v; want %s announced", capabilities, err, engine.FeatureNotices)
	}
	read, err := op.Limits(ctx)
	if err != nil {
		t.Fatal(err)
	}
	read.MaxPeople = new(int64(25))
	read.Notices = append(read.Notices, engine.Notice{ID: "crewlet-operator-boxes", Kind: engine.NoticeLimit,
		Severity: engine.SeverityWarning, Title: "Agent work that needs a box is paused", Body: "Runs wait."})
	stored, err := op.SetLimits(ctx, &read)
	if err != nil {
		t.Fatal(err)
	}
	again, err := op.Limits(ctx)
	switch {
	case err != nil:
		t.Fatal(err)
	case again.Version != stored.Version || again.Version == read.Version:
		t.Errorf("the record is at version %d after a write at %d stored %d, want the stored one", again.Version,
			read.Version, stored.Version)
	case again.MaxPeople == nil || *again.MaxPeople != 25 || len(again.Notices) != 1 ||
		!again.Notices[0].Same(&read.Notices[len(read.Notices)-1]):
		t.Errorf("Limits() = %+v after the write, want 25 people and the notice written", again)
	}
	if _, err := op.SetLimits(ctx, &read); !errors.Is(err, engine.ErrStaleVersion) {
		t.Errorf("SetLimits() at the version it replaced = %v, want ErrStaleVersion", err)
	}
	if _, err := e.Client().Limits(ctx); !errors.Is(err, engine.ErrUnauthorized) {
		t.Errorf("Limits() with the operator's admin token = %v, want ErrUnauthorized", err)
	}
}

// TestEngineLimitsHoldTheCompany runs the hold against the real engine: it
// announces operate.hold, holds the company with a reason written at the
// version read and answers when the hold began, keeps that time when the
// reason changes and when a write leaves the hold out, and lifts it on null.
func TestEngineLimitsHoldTheCompany(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := enginetest.Start(t, enginetest.WithOperate("127.0.0.0/8"))
	op := e.OperateClient()
	capabilities, err := op.OperateCapabilities(ctx)
	if err != nil || !slices.Contains(capabilities.Features, engine.FeatureHold) {
		t.Fatalf("OperateCapabilities() = %+v, %v; want %s announced", capabilities, err, engine.FeatureHold)
	}
	write := func(hold *engine.Hold, writeHold bool) engine.Limits {
		t.Helper()
		read, err := op.Limits(ctx)
		if err != nil {
			t.Fatal(err)
		}
		read.Hold, read.WriteHold = hold, writeHold
		stored, err := op.SetLimits(ctx, &read)
		if err != nil {
			t.Fatal(err)
		}
		return stored
	}
	// The hold and its notice in one write, the notice's body the longest
	// message a Company takes (160 characters), each stored as six bytes.
	read, err := op.Limits(ctx)
	if err != nil {
		t.Fatal(err)
	}
	read.Hold, read.WriteHold = &engine.Hold{Reason: engine.NoticeBilling}, true
	read.Notices = []engine.Notice{{ID: "crewlet-operator-hold", Kind: engine.NoticeBilling,
		Severity: engine.SeverityWarning, Title: "New work is on hold: a billing problem",
		Body: strings.Repeat("<", 160)}}
	held, err := op.SetLimits(ctx, &read)
	if err != nil {
		t.Fatal(err)
	}
	if held.Hold == nil || held.Hold.Reason != engine.NoticeBilling || held.Hold.Since.IsZero() ||
		len(held.Notices) != 1 {
		t.Fatalf("SetLimits() held = %+v with %d notices, want the billing hold, when it began, and the notice",
			held.Hold, len(held.Notices))
	}
	since := held.Hold.Since
	if changed := write(&engine.Hold{Reason: engine.NoticeMaintenance}, true); changed.Hold == nil ||
		changed.Hold.Reason != engine.NoticeMaintenance || !changed.Hold.Since.Equal(since) {
		t.Errorf("a new reason = %+v, want maintenance since %s", changed.Hold, since)
	}
	if kept := write(nil, false); kept.Hold == nil || !kept.Hold.Since.Equal(since) {
		t.Errorf("a write that leaves the hold out = %+v, want it kept since %s", kept.Hold, since)
	}
	if lifted := write(nil, true); lifted.Hold != nil {
		t.Errorf("a write of no hold = %+v, want it lifted", lifted.Hold)
	}
}

// planPageStoring is an https plan page that takes exactly n bytes as the
// engine stores it, each `&` of its query six.
func planPageStoring(n int) string {
	page := "https://console.example.com/plan?c=1"
	stored := func() int { return len(page) + 5*strings.Count(page, "&") }
	for stored()+7 <= n {
		page += "&a"
	}
	for stored() < n {
		page += "a"
	}
	return page
}

// TestEngineLimitsWithholdFeatures runs the withheld features against the
// real engine: it announces operate.withheld, takes every feature this client
// names in any order and answers them in its own, with the widest plan page a
// Company takes, keeps both when a write leaves them out, refuses a page one
// byte wider and every page the Company's rules refuse for its reasons, and
// clears both on [] and null.
func TestEngineLimitsWithholdFeatures(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := enginetest.Start(t, enginetest.WithOperate("127.0.0.0/8"))
	op := e.OperateClient()
	capabilities, err := op.OperateCapabilities(ctx)
	if err != nil || !slices.Contains(capabilities.Features, engine.FeatureWithheld) {
		t.Fatalf("OperateCapabilities() = %+v, %v; want %s announced", capabilities, err, engine.FeatureWithheld)
	}
	write := func(features []engine.WithheldFeature, page string, writeWithheld bool) (engine.Limits, error) {
		t.Helper()
		read, err := op.Limits(ctx)
		if err != nil {
			t.Fatal(err)
		}
		read.Withheld, read.PlanPage, read.WriteWithheld = features, page, writeWithheld
		return op.SetLimits(ctx, &read)
	}
	ordered := []engine.WithheldFeature{engine.WithheldApprovals, engine.WithheldTeamBudgets,
		engine.WithheldAuditLog, engine.WithheldAuditExport}
	widest := planPageStoring(engine.MaxPlanPageBytes)
	reversed := slices.Clone(ordered)
	slices.Reverse(reversed)
	stored, err := write(reversed, widest, true)
	if err != nil || !slices.Equal(stored.Withheld, ordered) || stored.PlanPage != widest {
		t.Fatalf("SetLimits() = %v and %q, %v; want every feature in the engine's order and the widest page",
			stored.Withheld, stored.PlanPage, err)
	}
	if kept, err := write(nil, "", false); err != nil || !slices.Equal(kept.Withheld, ordered) ||
		kept.PlanPage != widest {
		t.Errorf("a write that leaves them out = %v and %q, %v; want both kept", kept.Withheld, kept.PlanPage, err)
	}
	// The pages test/crd's TestCompanyWithheld admits at the edges of its
	// rules, and the ones it refuses for the engine's reasons.
	if _, err := write(ordered, "https://console.example.com:8443/plan/%7Bc1%7D?ids[]=1;x=@y", true); err != nil {
		t.Errorf("a plan page with a port, a path and brackets: %v, want it taken", err)
	}
	for _, page := range []string{planPageStoring(engine.MaxPlanPageBytes + 1), "http://console.example.com/plan",
		"https://ops@console.example.com/plan", "https://console.example.com/plan#plans",
		"https://console.example.com/plan?w%61nt=", "https://console.example.com/my plan"} {
		var refused *engine.APIError
		if _, err := write(ordered, page, true); !errors.As(err, &refused) || refused.Code != "invalid" {
			t.Errorf("the plan page %.60q = %v, want 400 invalid", page, err)
		}
	}
	if cleared, err := write(nil, "", true); err != nil || len(cleared.Withheld) != 0 || cleared.PlanPage != "" {
		t.Errorf("a write of none = %v and %q, %v; want both cleared", cleared.Withheld, cleared.PlanPage, err)
	}
}

// pagerModule is an installed module whose agents sign in with a token of
// their own. It has no check, so the engine takes a token without asking
// anybody.
const pagerModule = `format: 1
name: pager
version: 0.1.0
title: Acme Pager
summary: Pages an agent, which answers as itself.
category: work
hosts: [api.pager.example.com]
agent:
  settings:
    token: {kind: secret, label: Token}
auth:
  agent:
    headers: {Authorization: "Bearer {agent.token}"}
tools:
  incident:
    about: The incident that is open.
    get: https://api.pager.example.com/incident
`

// TestTheOperatorHandsOverAnAgentsCredential holds SaveSeatCredentials to the
// engine: on a document only the operator's token may write, that token saves
// what an agent signs in with at a connected module, again when the credential
// is rotated, and the document stays as it was. The engine names the operator
// as who wrote the value, by which a later reconcile knows it for its own.
func TestTheOperatorHandsOverAnAgentsCredential(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	e := enginetest.Start(t, enginetest.WithCompanyWriters(enginetest.OperatorTokenID))
	client := e.Client()
	if _, err := client.ApplyConfig(ctx, engine.ApplyRequest{
		Document: []byte(enginetest.MinimalCompany), Summary: "enginetest: the company", CreateOnly: true,
	}); err != nil {
		t.Fatal(err)
	}

	document := enginetest.MinimalCompany + fmt.Sprintf(`    integrations:
      pager:
        enabled: true
integrations:
  pager: {}
modules:
  pager:
    version: 0.1.0
    digest: %s
`, e.AddModule(t, []byte(pagerModule), nil))
	active, err := client.ActiveConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.ApplyConfig(ctx, engine.ApplyRequest{
		Document: []byte(document), Summary: "enginetest: connect the module", IfMatch: active.RevisionID,
	}); err != nil {
		t.Fatal(err)
	}
	connected, err := client.ActiveConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}

	for _, token := range []string{"pager-token-1", "pager-token-2"} {
		var names []string
		// A node takes the credential once it has applied the revision that
		// connects the agent.
		eventually(t, "the engine takes the agent's credential", func() (err error) {
			names, err = client.SaveSeatCredentials(ctx, "pager", "ana", map[string][]byte{"token": []byte(token)})
			return err
		})
		if len(names) != 1 {
			t.Fatalf("the engine keeps the credential as %v, want one name", names)
		}
		listed, err := client.ListSecrets(ctx)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(listed, func(s engine.SecretInfo) bool { return s.Name == names[0] })
		if i < 0 || listed[i].OperatorID != engine.TokenLogin(enginetest.OperatorTokenID) {
			t.Fatalf("the engine lists %+v, want %s written by the operator's token", listed, names[0])
		}
	}
	after, err := client.ActiveConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Another revision, since every node reads the new value by applying the
	// document again, and the same document: a difference would be drift.
	if !bytes.Equal(after.Document, connected.Document) {
		t.Errorf("saving a credential changed the document from\n%s\nto\n%s", connected.Document, after.Document)
	}

	var refused *engine.APIError
	_, err = client.SaveSeatCredentials(ctx, "pager", "nobody", map[string][]byte{"token": []byte("pager-token-3")})
	if !errors.As(err, &refused) || refused.Code != engine.CodeInvalidInput {
		t.Errorf("a credential for an agent the company does not have = %v, want %s", err, engine.CodeInvalidInput)
	}
}
