package controller

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// TestIdentityClaimedFollowsTheEngine pins each answer IdentityClaimed gives
// for what the engine's /health says about its identity directory: a company
// somebody has joined, one nobody has, told apart from one nobody can join
// for want of a Human seat, and every answer that is no answer, which is
// never read as nobody.
func TestIdentityClaimedFollowsTheEngine(t *testing.T) {
	const (
		access  = "acme-api-access"
		dataPod = "acme-data-0"
	)
	seven := []string{seatAna, "bo", "cy", "dee", "eve", "fay", "gus"}
	for _, c := range []struct {
		name     string
		health   engine.Health
		err      error
		seats    []string
		founder  crewletaiv1alpha1.FounderSeed
		seed     *founderSeedState
		noAccess bool
		status   metav1.ConditionStatus
		reason   string
		says     []string
		saysNot  []string
	}{
		{
			name: "somebody joined", health: engine.Health{Identity: engine.IdentityReady}, seats: []string{seatFounder},
			status: metav1.ConditionTrue, reason: crewletaiv1alpha1.ReasonPersonEnrolled,
		},
		{
			name: "nobody yet", health: engine.Health{Identity: engine.IdentityUnclaimed}, seats: []string{seatFounder},
			status: metav1.ConditionFalse, reason: crewletaiv1alpha1.ReasonUnclaimed,
			says: []string{foundersSeats, "Secret " + access, "status.apiAccessSecretRef",
				"crewlet iam invite <email> -seat <handle> -grants admin -config /etc/crewlet/crewlet.yaml " +
					"-api http://127.0.0.1:8080` in pod " + dataPod},
		},
		{
			name: "nobody yet, and many seats", health: engine.Health{Identity: engine.IdentityUnclaimed}, seats: seven,
			status: metav1.ConditionFalse, reason: crewletaiv1alpha1.ReasonUnclaimed,
			says: []string{"ana, bo, cy, dee, eve and 2 more"}, saysNot: []string{"fay", "gus"},
		},
		{
			name: "nobody yet, with a founder seed's invitation open", health: engine.Health{Identity: engine.IdentityUnclaimed},
			seats: []string{seatAna, seatFounder}, founder: founderSeed, seed: &founderSeedState{id: seedID, invitation: &engine.Invitation{
				ID: seedID, Seat: seatFounder, State: engine.InvitationOpen, ExpiresAt: time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC),
			}},
			status: metav1.ConditionFalse, reason: crewletaiv1alpha1.ReasonUnclaimed,
			says: []string{"issued the invitation of its founder seed (spec.founder) onto the Human seat founder",
				"open until 2026-12-09T08:00:00Z", dashboard + inviteLinkPath,
				"Secret acme-founder's invitationID and secret, as long as", mismatchEvent, "Secret " + access},
		},
		{
			name: "nobody yet, with a founder seed not issued", health: engine.Health{Identity: engine.IdentityUnclaimed},
			seats: []string{seatFounder}, founder: founderSeed, seed: &founderSeedState{id: seedID},
			status: metav1.ConditionFalse, reason: crewletaiv1alpha1.ReasonUnclaimed,
			says:    []string{"has not issued the invitation", "yet. If this persists", "founder_seed_refused"},
			saysNot: []string{inviteLinkPath, mismatchEvent},
		},
		{
			name: "nobody yet, with a founder seed whose seat changed", health: engine.Health{Identity: engine.IdentityUnclaimed},
			seats: []string{seatAna, seatFounder}, founder: founderSeed, seed: &founderSeedState{id: seedID, invitation: &engine.Invitation{
				ID: seedID, Seat: seatAna, State: engine.InvitationOpen,
			}},
			status: metav1.ConditionFalse, reason: crewletaiv1alpha1.ReasonUnclaimed,
			says:    []string{"onto the seat ana, and the seed now names founder", mismatchEvent, "write a new invitationID"},
			saysNot: []string{inviteLinkPath},
		},
		{
			name: "nobody yet, with a founder seed spent", health: engine.Health{Identity: engine.IdentityUnclaimed},
			seats: []string{seatFounder}, founder: founderSeed, seed: &founderSeedState{id: seedID, invitation: &engine.Invitation{
				ID: seedID, Seat: seatFounder, State: engine.InvitationExpired,
			}},
			status: metav1.ConditionFalse, reason: crewletaiv1alpha1.ReasonUnclaimed,
			says:    []string{"is expired, and nobody is enrolled now", "founder_seed_spent", "write a new invitationID and secret into Secret acme-founder"},
			saysNot: []string{inviteLinkPath},
		},
		{
			name: "nobody yet, with a founder seed unread", health: engine.Health{Identity: engine.IdentityUnclaimed},
			seats: []string{seatFounder}, founder: founderSeed, seed: &founderSeedState{err: errors.New("i/o timeout")},
			status: metav1.ConditionFalse, reason: crewletaiv1alpha1.ReasonUnclaimed,
			says: []string{"could not be read: i/o timeout."},
		},
		{
			name: "nobody yet, with a founder seed on a seat the company lacks", health: engine.Health{Identity: engine.IdentityUnclaimed},
			seats: []string{seatAna}, founder: founderSeed, seed: &founderSeedState{id: seedID},
			status: metav1.ConditionFalse, reason: crewletaiv1alpha1.ReasonUnclaimed,
			says:    []string{"names the seat founder", "does not declare as a Human seat", "Its Human seats are ana."},
			saysNot: []string{inviteLinkPath},
		},
		{
			name: "somebody joined, through a founder seed", health: engine.Health{Identity: engine.IdentityReady},
			seats: []string{seatFounder}, founder: founderSeed,
			status: metav1.ConditionTrue, reason: crewletaiv1alpha1.ReasonPersonEnrolled,
			says: []string{"remove spec.founder, and then Secret acme-founder"},
		},
		{
			name: "nobody yet, and no access token", health: engine.Health{Identity: engine.IdentityUnclaimed},
			seats: []string{seatFounder}, noAccess: true,
			status: metav1.ConditionFalse, reason: crewletaiv1alpha1.ReasonUnclaimed,
			says:    []string{foundersSeats, "spec.accessToken None", "spec.founder"},
			saysNot: []string{access, "crewlet iam"},
		},
		{
			name: "nobody yet, with a founder seed and no access token", health: engine.Health{Identity: engine.IdentityUnclaimed},
			seats: []string{seatFounder}, founder: founderSeed, seed: &founderSeedState{id: seedID}, noAccess: true,
			status: metav1.ConditionFalse, reason: crewletaiv1alpha1.ReasonUnclaimed,
			says:    []string{"has not issued the invitation"},
			saysNot: []string{access, "crewlet iam"},
		},
		{
			name: "nobody can", health: engine.Health{Identity: engine.IdentityUnclaimed},
			status: metav1.ConditionFalse, reason: crewletaiv1alpha1.ReasonNoHumanSeat,
			says: []string{"no Human seat"}, saysNot: []string{access},
		},
		{
			name: "a directory the engine could not read", health: engine.Health{Identity: engine.IdentityUnknown},
			status: metav1.ConditionUnknown, reason: crewletaiv1alpha1.ReasonIdentityNotReported,
		},
		{
			name: "an engine that did not say", seats: []string{seatFounder},
			status: metav1.ConditionUnknown, reason: crewletaiv1alpha1.ReasonIdentityNotReported,
		},
		{
			name: "health not read", err: errors.New("dial tcp: connection refused"),
			status: metav1.ConditionUnknown, reason: crewletaiv1alpha1.ReasonIdentityNotReported,
			says: []string{"connection refused"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			company := &crewletaiv1alpha1.Company{Spec: crewletaiv1alpha1.CompanySpec{Founder: c.founder}}
			company.Status.Endpoints.DashboardBaseURL = dashboard
			secret := access
			if c.noAccess {
				secret = ""
			}
			got := identityClaimed(c.health, c.err, c.seats, secret, dataPod, company, c.seed)
			if got.Type != crewletaiv1alpha1.ConditionIdentityClaimed || got.Status != c.status || got.Reason != c.reason {
				t.Fatalf("identityClaimed() = %s %s %s, want %s %s", got.Type, got.Status, got.Reason, c.status, c.reason)
			}
			for _, s := range c.says {
				if !strings.Contains(got.Message, s) {
					t.Errorf("the message does not say %q: %s", s, got.Message)
				}
			}
			for _, s := range c.saysNot {
				if strings.Contains(got.Message, s) {
					t.Errorf("the message says %q: %s", s, got.Message)
				}
			}
		})
	}
}

// founderSeed is a Company's founder seed on the seat founder, and dashboard
// the address its people reach the engine at.
var founderSeed = crewletaiv1alpha1.FounderSeed{
	Seat: seatFounder, InvitationSecretRef: crewletaiv1alpha1.SecretReference{Name: "acme-founder"},
}

const dashboard = "https://acme.example.com"

// mismatchEvent is the engine's log line for a seed it issued with other
// values.
const mismatchEvent = "founder_seed_mismatch"

// foundersSeats is how IdentityClaimed names a company's one Human seat,
// founder.
const foundersSeats = "Its Human seats are founder."

// seedID is the founder seed's invitation id.
const seedID = "01937b6a-2f4c-7d8e-9a1b-2c3d4e5f6a7b"

// TestHumanSeatsAreTheRunningDocuments holds IdentityClaimed to the seats of
// the company the engine runs once the reconcile is done: the rendered
// document when the reconcile activated it, so a Human seat it just added is
// named at once; else the document the engine ran when the reconcile read
// it, which a refusal or another policy keeps from being the rendered one.
func TestHumanSeatsAreTheRunningDocuments(t *testing.T) {
	const (
		rendered = "roles:\n  - name: Founder\n    handle: founder\n    kind: human\n"
		running  = "roles:\n  - name: Ana\n    handle: ana\n    kind: human\n"
	)
	for _, c := range []struct {
		name   string
		active string
		wrote  bool
		want   []string
	}{
		{name: "the engine had no document", wrote: true, want: []string{seatFounder}},
		{name: "the reconcile activated the rendered one", active: running, wrote: true, want: []string{seatFounder}},
		{name: "the engine runs another", active: running, want: []string{seatAna}},
	} {
		t.Run(c.name, func(t *testing.T) {
			run := &configRun{doc: &render.Document{YAML: []byte(rendered)}, wrote: c.wrote}
			if c.active != "" {
				run.active = []byte(c.active)
			}
			if got := run.humanSeats(context.Background()); !slices.Equal(got, c.want) {
				t.Fatalf("humanSeats() = %v, want %v", got, c.want)
			}
		})
	}
}

// TestIdentityResyncWaitsLittleForTheFirstPerson holds the reconciler to
// looking at the engine again within identityPollInterval while nobody has
// joined, since the first person joins where no watch can see it, and to
// leaving every other look as it was decided.
func TestIdentityResyncWaitsLittleForTheFirstPerson(t *testing.T) {
	condition := func(reason string) *metav1.Condition {
		return &metav1.Condition{Type: crewletaiv1alpha1.ConditionIdentityClaimed, Reason: reason}
	}
	for _, c := range []struct {
		name     string
		claimed  *metav1.Condition
		decided  time.Duration
		expected time.Duration
	}{
		{"nobody yet, at the drift check", condition(crewletaiv1alpha1.ReasonUnclaimed), driftCheckInterval, identityPollInterval},
		{"nobody yet, and no look decided", condition(crewletaiv1alpha1.ReasonUnclaimed), 0, identityPollInterval},
		{"nobody yet, and a sooner look decided", condition(crewletaiv1alpha1.ReasonUnclaimed), applyPollInterval, applyPollInterval},
		{"somebody joined", condition(crewletaiv1alpha1.ReasonPersonEnrolled), driftCheckInterval, driftCheckInterval},
		{"nobody can join", condition(crewletaiv1alpha1.ReasonNoHumanSeat), driftCheckInterval, driftCheckInterval},
		{"health not read", nil, driftCheckInterval, driftCheckInterval},
	} {
		t.Run(c.name, func(t *testing.T) {
			run := &configRun{identityClaimed: c.claimed}
			if got := run.identityResync(ctrl.Result{RequeueAfter: c.decided}).RequeueAfter; got != c.expected {
				t.Fatalf("identityResync() looks again after %s, want %s", got, c.expected)
			}
		})
	}
}
