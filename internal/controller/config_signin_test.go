package controller

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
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
	// signInPager and signInDesk are the connections of the modules.
	signInPager = "pager"
	signInDesk  = "desk"
)

// signInEngine stands in for an engine that takes agents' credentials: its app
// refuses or stays silent at will, which no app a test could reach does.
type signInEngine struct {
	// status and detail are what it answers a save, 201 when status is 0.
	status int
	detail string
	// unlisted is the status that it answers the listing of its store with.
	unlisted int
	// kept is who wrote each value it keeps, by name.
	kept map[string]string
	// saves are the values it was handed, handles whose they were, and
	// connections where.
	saves, handles, connections []string
	// silent is an app that never answers it, so that it answers nobody.
	silent atomic.Bool
	// handed is how many credentials it was handed since it was last asked.
	handed atomic.Int32
}

func (f *signInEngine) client(t *testing.T) *engine.Client {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /secrets", func(w http.ResponseWriter, _ *http.Request) {
		if f.unlisted != 0 {
			w.WriteHeader(f.unlisted)
			return
		}
		rows := make([]string, 0, len(f.kept))
		for name, by := range f.kept {
			rows = append(rows, fmt.Sprintf(`{"name":%q,"operator_id":%q,"updated_at":"2026-12-27T08:00:00Z"}`, name, by))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"secrets":[%s]}`, strings.Join(rows, ","))
	})
	mux.HandleFunc("POST /setup/integrations/{connection}/inputs", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Seat   string            `json:"seat"`
			Values map[string]string `json:"values"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		f.handed.Add(1)
		if f.silent.Load() {
			<-r.Context().Done()
			return
		}
		f.saves, f.handles = append(f.saves, body.Values[signInKey]), append(f.handles, body.Seat)
		f.connections = append(f.connections, r.PathValue("connection"))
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
		name := map[string]string{signInPager: signInName, signInDesk: "MODULE_DESK__TOKEN__ANA"}[r.PathValue("connection")]
		f.kept[name] = engine.TokenLogin(render.TokenOperator)
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprintf(w, `{"revision_id":"r1","epoch":2,"wrote_secrets":[%q]}`, name)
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
	// also are credentials of ana's beside the one at the pager.
	also []render.SeatSecret
	// look, where it is set, changes the next reconcile before it begins.
	look func(*configRun)
}

// signInAtConnection is what ana signs in with at connection, from secret.
func signInAtConnection(connection, secret string) render.SeatSecret {
	return render.SeatSecret{
		Seat: seatAna, Handle: seatAna, Connection: connection, Setting: signInKey,
		Key: secretref.Key{Namespace: "ns", Name: secret, Key: signInKey}, Field: "spec.integrations.modules[0].settings[0].secretKeyRef",
	}
}

func newSignInRig(t *testing.T) *signInRig {
	t.Helper()
	f := &signInEngine{kept: map[string]string{}}
	return &signInRig{
		engine: f, client: f.client(t), now: time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC), applied: appliedInRevision,
		seat: &crewletaiv1alpha1.Seat{
			Namespace: "ns", Name: seatAna, Generation: 1,
			Spec: crewletaiv1alpha1.SeatSpec{Integrations: crewletaiv1alpha1.SeatIntegrations{
				Modules: []crewletaiv1alpha1.ModuleSeatIntegration{{Connection: signInPager, Enabled: new(true)}},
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
		doc:     &render.Document{SeatSecrets: append([]render.SeatSecret{signInAtConnection(signInPager, signInSecret)}, r.also...)},
	}
	if r.look != nil {
		r.look(run)
	}
	result := run.syncSignIns(t.Context(), run.within(r.client), ctrl.Result{})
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

// TestALookCutShortLeavesSignedIn cuts a look before the engine said what became
// of a rotated credential: the Seat's status stays as it was, the generation it
// speaks of included, and the next look hands the credential over. So it does
// beside a credential whose Secret is missing, which the next look says.
//
// A Seat that has no SignedIn yet says that its credential waits.
//
// Mutation: say in any of the three that the credential waits, or that the
// engine keeps it, or say only the missing one, or say nothing of a new Seat,
// and this fails.
func TestALookCutShortLeavesSignedIn(t *testing.T) {
	for _, c := range []struct {
		name string
		// handed is how often the engine is handed the credential.
		handed int32
		// again is how soon the credentials ask for the next look.
		again time.Duration
		cut   func(*signInRig, *configRun)
	}{
		{"before the document", 0, 0, func(_ *signInRig, run *configRun) {
			run.applyUnseen()
		}},
		{"before what the engine keeps is read", 0, engineRetryInterval, func(_ *signInRig, run *configRun) {
			run.began, run.lookTimeout = time.Now().Add(-time.Second), time.Second
		}},
		{"while the app is asked", 1, engineRetryInterval, func(r *signInRig, run *configRun) {
			run.began, run.lookTimeout = time.Now(), 2*time.Second
			r.engine.silent.Store(true)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newSignInRig(t)
			_, condition := r.reconcile(t)
			wantSignedIn(t, condition, metav1.ConditionTrue, crewletaiv1alpha1.ReasonCredentialsTaken)
			said := r.seat.Status.DeepCopy()

			r.rotate("2", "pager-token-2")
			r.seat.Generation++
			r.engine.handed.Store(0)
			r.look = func(run *configRun) { c.cut(r, run) }
			again, _ := r.reconcile(t)
			if !equality.Semantic.DeepEqual(said, &r.seat.Status) || again != c.again {
				t.Errorf("the Seat's status is %+v, with the next look in %s; want it as it was, %+v, and %s", r.seat.Status, again, said, c.again)
			}
			if got := r.engine.handed.Swap(0); got != c.handed {
				t.Errorf("the engine was handed %d credentials, want %d", got, c.handed)
			}

			r.look = nil
			r.engine.silent.Store(false)
			_, condition = r.reconcile(t)
			if got := r.engine.handed.Load(); got != 1 || condition.ObservedGeneration != r.seat.Generation {
				t.Errorf("the next look handed over %d credentials, and SignedIn is %+v; want the new one", got, condition)
			}

			// A Seat that says nothing gives no credential, so a new one says it.
			r = newSignInRig(t)
			r.look = func(run *configRun) { c.cut(r, run) }
			_, condition = r.reconcile(t)
			wantSignedIn(t, condition, metav1.ConditionUnknown, crewletaiv1alpha1.ReasonCredentialsWaiting)
		})
	}
	t.Run("beside one that is missing", func(t *testing.T) {
		r := newSignInRig(t)
		_, condition := r.reconcile(t)
		said := *condition
		r.rotate("2", "pager-token-2")
		r.also = []render.SeatSecret{signInAtConnection(signInDesk, "ana-desk")}
		r.engine.silent.Store(true)
		r.look = func(run *configRun) { run.began, run.lookTimeout = time.Now(), 2*time.Second }
		if _, condition = r.reconcile(t); *condition != said {
			t.Errorf("SignedIn is %+v, want it as it was, %+v", condition, said)
		}
		r.look = nil
		r.engine.silent.Store(false)
		_, condition = r.reconcile(t)
		wantSignedIn(t, condition, metav1.ConditionFalse, crewletaiv1alpha1.ReasonSecretNotFound)
	})
}

// TestAnEnginesErrorIsSaid: only a look that ended leaves SignedIn as it was. An
// engine that answers with an error, about what it keeps or about a rotated
// credential, is said on the Seat and asked again soon.
//
// Mutation: take either error for the end of the look, and this fails.
func TestAnEnginesErrorIsSaid(t *testing.T) {
	for _, c := range []struct {
		name string
		fail func(*signInEngine)
	}{
		{"about what it keeps", func(f *signInEngine) { f.unlisted = http.StatusServiceUnavailable }},
		{"about the credential", func(f *signInEngine) { f.status = http.StatusServiceUnavailable }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newSignInRig(t)
			_, condition := r.reconcile(t)
			wantSignedIn(t, condition, metav1.ConditionTrue, crewletaiv1alpha1.ReasonCredentialsTaken)
			r.rotate("2", "pager-token-2")
			c.fail(r.engine)
			again, condition := r.reconcile(t)
			wantSignedIn(t, condition, metav1.ConditionUnknown, crewletaiv1alpha1.ReasonCredentialsWaiting)
			if again != engineRetryInterval {
				t.Errorf("the engine is asked again in %s, want %s", again, engineRetryInterval)
			}
		})
	}
}

// TestCredentialsGoInAnOrderOfChance: apps that give no answer take their time in
// every look, so the same credentials would be left over each time. What the
// Seat says keeps one order, or each look would write its status anew.
//
// Mutation: hand them over in the order of the Seats, or say them in the order
// they were handed over in, and this fails.
func TestCredentialsGoInAnOrderOfChance(t *testing.T) {
	first := map[string]bool{}
	// One order in all of forty is a chance of one in 2^39.
	for range 40 {
		r := newSignInRig(t)
		r.also = []render.SeatSecret{signInAtConnection(signInDesk, signInSecret)}
		_, condition := r.reconcile(t)
		wantSignedIn(t, condition, metav1.ConditionTrue, crewletaiv1alpha1.ReasonCredentialsTaken)
		if modules := r.seat.Status.Integrations.Modules; len(modules) != 2 || modules[0].Connection != signInPager ||
			!strings.Contains(condition.Message, "pager, desk") || len(r.engine.connections) != 2 {
			t.Fatalf("handed over at %v, the Seat says %+v and %q; want pager before desk", r.engine.connections, modules, condition.Message)
		}
		first[r.engine.connections[0]] = true
	}
	if len(first) != 2 {
		t.Errorf("the credentials are handed over in one order: %v first", first)
	}
}
