package controller

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// healthPath is the engine's health route, which the fake answers.
const healthPath = "/health"

// founderEngine is an engine that answers /health with identity and lists two
// invitations, the seeded one among them, counting the lists it was asked for.
func founderEngine(t *testing.T, identity string, lists *atomic.Int32) *engine.Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case healthPath:
			_, _ = io.WriteString(w, `{"status":"ok","identity":"`+identity+`"}`)
		case "/iam/invitations":
			lists.Add(1)
			_, _ = io.WriteString(w, `{"invitations":[{"id":"0193aaaa-0000-7000-8000-000000000000","seat":"bea",`+
				`"state":"expired"},{"id":"`+seedID+`","seat":"founder","state":"open",`+
				`"expires_at":"2026-12-09T08:00:00Z"}]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":"no_route"}`)
		}
	}))
	t.Cleanup(server.Close)
	return engine.New(server.URL, "operator-token")
}

// TestReadHealthReadsTheFounderSeedOnlyWhileNobodyHasJoined holds readHealth's
// gate and founderSeed: the seeded invitation is looked up, by the id the
// seed's Secret holds, only for a Company with a founder seed whose engine
// says nobody has joined; and IdentityClaimed then names that invitation.
func TestReadHealthReadsTheFounderSeedOnlyWhileNobodyHasJoined(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	const namespace = "seeded"
	reader := fake.NewClientBuilder().WithScheme(scheme).WithObjects(&corev1.Secret{
		Namespace: namespace, Name: "acme-founder",
		Data: map[string][]byte{crewletaiv1alpha1.FounderInvitationIDKey: []byte(seedID)},
	}).Build()
	document := []byte("roles:\n  - name: Founder\n    handle: founder\n    kind: human\n")
	for _, c := range []struct {
		name     string
		identity string
		founder  crewletaiv1alpha1.FounderSeed
		lists    int32
		says     string
	}{
		{"seeded, nobody yet", engine.IdentityUnclaimed, founderSeed, 1, "open until 2026-12-09T08:00:00Z"},
		{"seeded, somebody joined", engine.IdentityReady, founderSeed, 0, "remove spec.founder"},
		{"not seeded", engine.IdentityUnclaimed, crewletaiv1alpha1.FounderSeed{}, 0, "Its Human seats are founder."},
	} {
		t.Run(c.name, func(t *testing.T) {
			var lists atomic.Int32
			run := &configRun{
				CompanyConfigReconciler: &CompanyConfigReconciler{APIReader: reader},
				company: &crewletaiv1alpha1.Company{
					Namespace: namespace, Name: fleetCompany, Spec: crewletaiv1alpha1.CompanySpec{Founder: c.founder},
				},
				class: &crewletaiv1alpha1.EngineClass{Name: fleetCompany},
				doc:   &render.Document{YAML: document},
			}
			if _, err := run.readHealth(context.Background(), founderEngine(t, c.identity, &lists)); err != nil {
				t.Fatal(err)
			}
			if got := lists.Load(); got != c.lists {
				t.Errorf("the invitations were listed %d times, want %d", got, c.lists)
			}
			if !strings.Contains(run.identityClaimed.Message, c.says) {
				t.Errorf("IdentityClaimed says %q, want it to say %q", run.identityClaimed.Message, c.says)
			}
		})
	}

	t.Run("an unreadable Secret", func(t *testing.T) {
		var lists atomic.Int32
		run := &configRun{
			CompanyConfigReconciler: &CompanyConfigReconciler{APIReader: fake.NewClientBuilder().WithScheme(scheme).Build()},
			company: &crewletaiv1alpha1.Company{
				Namespace: namespace, Name: fleetCompany, Spec: crewletaiv1alpha1.CompanySpec{Founder: founderSeed},
			},
		}
		seed := run.founderSeed(context.Background(), founderEngine(t, engine.IdentityUnclaimed, &lists))
		if seed.err == nil || lists.Load() != 0 {
			t.Errorf("founderSeed() = %+v after %d lists, want the Secret's error before any", seed, lists.Load())
		}
	})
}
