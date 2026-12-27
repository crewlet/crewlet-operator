package controller

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/render"
	"github.com/crewlet/crewlet-operator/internal/secretref"
)

// The credential the tests hand over, and the name the engine keeps it under.
const (
	signInSecret = "ana-pager"
	signInKey    = "token"
	signInName   = "MODULE_PAGER__TOKEN__ANA"
	signInValue  = "pager-token-1"
)

// signInEngine stands in for an engine that takes agents' credentials: its app
// refuses or stays silent at will, which no app a test could reach does.
type signInEngine struct {
	// status and detail are what it answers a save, 201 when status is 0.
	status int
	detail string
	// kept is who wrote each value it keeps, by name.
	kept map[string]string
	// saves are the values it was handed, and handles whose they were.
	saves, handles []string
}

func (f *signInEngine) client(t *testing.T) *engine.Client {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /secrets", func(w http.ResponseWriter, _ *http.Request) {
		rows := make([]string, 0, len(f.kept))
		for name, by := range f.kept {
			rows = append(rows, fmt.Sprintf(`{"name":%q,"operator_id":%q,"updated_at":"2026-12-27T08:00:00Z"}`, name, by))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"secrets":[%s]}`, strings.Join(rows, ","))
	})
	mux.HandleFunc("POST /setup/integrations/pager/inputs", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Seat   string            `json:"seat"`
			Values map[string]string `json:"values"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		f.saves, f.handles = append(f.saves, body.Values[signInKey]), append(f.handles, body.Seat)
		w.Header().Set("Content-Type", "application/json")
		if f.status != 0 {
			w.WriteHeader(f.status)
			code := engine.CodeInvalidInput
			if f.status == http.StatusServiceUnavailable {
				code = "busy"
			}
			_, _ = fmt.Fprintf(w, `{"error":%q,"message":"No.","detail":%q,"field":%q}`, code, f.detail, signInKey)
			return
		}
		f.kept[signInName] = engine.TokenLogin(render.TokenOperator)
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprintf(w, `{"revision_id":"r1","epoch":2,"wrote_secrets":[%q]}`, signInName)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return engine.New(server.URL, "test-bearer-value-0123456789")
}

// signInRig is a company whose one agent, ana, signs in to a connected module
// with a Secret, and whose clock the test turns.
type signInRig struct {
	engine  *signInEngine
	client  *engine.Client
	seat    *crewletaiv1alpha1.Seat
	secret  *corev1.Secret
	now     time.Time
	applied appliedKind
}

func newSignInRig(t *testing.T) *signInRig {
	t.Helper()
	f := &signInEngine{kept: map[string]string{}}
	return &signInRig{
		engine: f, client: f.client(t), now: time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC), applied: appliedInRevision,
		seat: &crewletaiv1alpha1.Seat{
			Namespace: "ns", Name: seatAna, Generation: 1,
			Spec: crewletaiv1alpha1.SeatSpec{Integrations: crewletaiv1alpha1.SeatIntegrations{
				Modules: []crewletaiv1alpha1.ModuleSeatIntegration{{Connection: "pager", Enabled: new(true)}},
			}},
		},
		secret: &corev1.Secret{
			Namespace: "ns", Name: signInSecret, UID: "u1", ResourceVersion: "1",
			Data: map[string][]byte{signInKey: []byte(signInValue)},
		},
	}
}

// reconcile looks at the seat's credentials once, writes the Seat's status and
// returns how soon to look again and the SignedIn condition.
func (r *signInRig) reconcile(t *testing.T) (time.Duration, *metav1.Condition) {
	t.Helper()
	builder := fake.NewClientBuilder()
	if r.secret != nil {
		builder = builder.WithObjects(r.secret.DeepCopy())
	}
	p := newPart(r.seat)
	run := &configRun{
		CompanyConfigReconciler: &CompanyConfigReconciler{
			APIReader: builder.Build(), Recorder: events.NewFakeRecorder(10), now: func() time.Time { return r.now },
		},
		company: &crewletaiv1alpha1.Company{
			Namespace: "ns", Name: fleetCompany,
			Spec: crewletaiv1alpha1.CompanySpec{
				Config: crewletaiv1alpha1.ConfigSettings{ManagementPolicy: crewletaiv1alpha1.ManagementPolicyEnforce},
			},
		},
		parts:   []*part{p},
		applied: appliedVerdict{kind: r.applied},
		doc: &render.Document{SeatSecrets: []render.SeatSecret{{
			Seat: seatAna, Handle: seatAna, Connection: "pager", Setting: signInKey,
			Key: secretref.Key{Namespace: "ns", Name: signInSecret, Key: signInKey}, Field: "spec.integrations.modules[0].settings[0].secretKeyRef",
		}}},
	}
	result := run.syncSignIns(t.Context(), r.client, ctrl.Result{})
	modules := r.seat.Status.Integrations.Modules
	r.seat.Status.Integrations = crewletaiv1alpha1.SeatIntegrationsStatus{}
	run.decideSignIns(p, r.seat, modules)
	return result.RequeueAfter, meta.FindStatusCondition(r.seat.Status.Conditions, crewletaiv1alpha1.ConditionSignedIn)
}

func (r *signInRig) rotate(version, value string) {
	r.secret.ResourceVersion, r.secret.Data = version, map[string][]byte{signInKey: []byte(value)}
}

func wantSignedIn(t *testing.T, c *metav1.Condition, status metav1.ConditionStatus, reason string) {
	t.Helper()
	if c == nil || c.Status != status || c.Reason != reason {
		t.Fatalf("SignedIn = %+v, want %s %s", c, status, reason)
	}
	if strings.Contains(c.Message, signInValue) {
		t.Fatalf("SignedIn holds the credential: %s", c.Message)
	}
}

// TestACredentialIsHandedOverOnce: the engine asks the app about a credential
// each time it is handed one, so a reconcile hands over only what changed: the
// Secret, or what the engine keeps.
func TestACredentialIsHandedOverOnce(t *testing.T) {
	r := newSignInRig(t)
	for range 3 {
		_, c := r.reconcile(t)
		wantSignedIn(t, c, metav1.ConditionTrue, crewletaiv1alpha1.ReasonCredentialsTaken)
	}
	if len(r.engine.saves) != 1 || r.engine.saves[0] != signInValue || r.engine.handles[0] != seatAna {
		t.Fatalf("the engine was handed %d credentials for %v, want one for ana", len(r.engine.saves), r.engine.handles)
	}
	r.rotate("2", "pager-token-2")
	r.reconcile(t)
	if len(r.engine.saves) != 2 || r.engine.saves[1] != "pager-token-2" {
		t.Fatalf("after a rotation the engine was handed %d credentials, want the new one too", len(r.engine.saves))
	}
	delete(r.engine.kept, signInName)
	r.reconcile(t)
	if len(r.engine.saves) != 3 {
		t.Fatal("a credential the engine no longer keeps was not handed over again")
	}
	r.engine.kept[signInName] = "token:somebody"
	r.reconcile(t)
	if len(r.engine.saves) != 4 {
		t.Fatal("a credential somebody else replaced was not handed over again")
	}
}

// TestARefusedCredentialIsAnAnswer: an app's refusal is told on the Seat in the
// engine's words and stands, rather than being asked for at every reconcile,
// until the Secret or the Seat changes or its time is up.
func TestARefusedCredentialIsAnAnswer(t *testing.T) {
	const says = "Acme Pager refuses this token."
	for _, c := range []struct {
		name, reason string
		status       int
		stands       time.Duration
	}{
		{"refused", crewletaiv1alpha1.ReasonCredentialRefused, http.StatusBadRequest, refusedRetryInterval},
		{"unanswered", crewletaiv1alpha1.ReasonAppUnanswered, http.StatusBadGateway, unansweredRetryInterval},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newSignInRig(t)
			r.engine.status, r.engine.detail = c.status, says
			again, condition := r.reconcile(t)
			wantSignedIn(t, condition, metav1.ConditionFalse, c.reason)
			if !strings.Contains(condition.Message, says) || again != c.stands {
				t.Fatalf("SignedIn says %q and looks again in %s, want the engine's words and %s", condition.Message, again, c.stands)
			}
			r.now = r.now.Add(c.stands - time.Minute)
			if again, condition = r.reconcile(t); len(r.engine.saves) != 1 || again != time.Minute {
				t.Fatalf("asked %d times, next in %s; want the answer to stand a minute more", len(r.engine.saves), again)
			}
			wantSignedIn(t, condition, metav1.ConditionFalse, c.reason)
			r.now = r.now.Add(time.Minute)
			if r.reconcile(t); len(r.engine.saves) != 2 {
				t.Fatal("the engine was not asked again once the answer's time was up")
			}
			r.seat.Generation++
			if r.reconcile(t); len(r.engine.saves) != 3 {
				t.Fatal("the engine was not asked again once the Seat changed")
			}
			r.engine.status = 0
			r.rotate("2", "pager-token-2")
			_, condition = r.reconcile(t)
			wantSignedIn(t, condition, metav1.ConditionTrue, crewletaiv1alpha1.ReasonCredentialsTaken)
		})
	}
}

// TestAValueThatIsNoCredentialIsNotHandedOver: above all one that names another
// value of the engine's store, which the engine would resolve and send to the
// module's app.
func TestAValueThatIsNoCredentialIsNotHandedOver(t *testing.T) {
	for name, value := range map[string]string{
		"a reference": " ${K8S_PLATFORM_LLM_ANTHROPIC}\n", "nothing": " \n", "not text": "\xff\xfe",
	} {
		t.Run(name, func(t *testing.T) {
			r := newSignInRig(t)
			r.rotate("1", value)
			_, c := r.reconcile(t)
			wantSignedIn(t, c, metav1.ConditionFalse, crewletaiv1alpha1.ReasonCredentialRefused)
			if len(r.engine.saves) != 0 {
				t.Fatal("the engine was handed the value")
			}
			said := r.seat.Status.DeepCopy()
			r.now = r.now.Add(time.Minute)
			if r.reconcile(t); !equality.Semantic.DeepEqual(said, &r.seat.Status) {
				t.Fatal("a second look at the same value changed the Seat's status")
			}
		})
	}
}

// TestCredentialsWaitForTheRevision: the engine takes a credential only for an
// agent it runs, so none is handed over before, and one it can't take now is
// asked about again soon.
func TestCredentialsWaitForTheRevision(t *testing.T) {
	r := newSignInRig(t)
	r.applied = appliedPending
	_, c := r.reconcile(t)
	wantSignedIn(t, c, metav1.ConditionUnknown, crewletaiv1alpha1.ReasonCredentialsWaiting)
	if len(r.engine.saves) != 0 {
		t.Fatal("a credential was handed over before the engine ran the revision")
	}
	r.applied, r.engine.status = appliedInRevision, http.StatusServiceUnavailable
	again, c := r.reconcile(t)
	wantSignedIn(t, c, metav1.ConditionUnknown, crewletaiv1alpha1.ReasonCredentialsWaiting)
	if again != engineRetryInterval {
		t.Fatalf("an engine that did not answer is asked again in %s, want %s", again, engineRetryInterval)
	}
	r.secret = nil
	_, c = r.reconcile(t)
	wantSignedIn(t, c, metav1.ConditionFalse, crewletaiv1alpha1.ReasonSecretNotFound)
}
