package controller

import (
	"context"
	"errors"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/render"
	"github.com/crewlet/crewlet-operator/internal/secretref"
	"github.com/crewlet/crewlet-operator/internal/secretsync"
)

// The Company and class of the seed tests: a class that forbids admin tokens.
const (
	seedNamespace = "seeded"
	seedClass     = "no-admin-tokens"
)

// seedRun is a config run of Company acme under a class that forbids admin
// tokens, rendering document, against a fake API server holding objs.
func seedRun(t *testing.T, document string, objs ...client.Object) *configRun {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := crewletaiv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
	company := &crewletaiv1alpha1.Company{Namespace: seedNamespace, Name: fleetCompany, UID: "acme-uid"}
	class := &crewletaiv1alpha1.EngineClass{Name: seedClass}
	class.Spec.AdminTokens = crewletaiv1alpha1.AdminTokensForbidden
	return &configRun{
		CompanyConfigReconciler: &CompanyConfigReconciler{Client: c, APIReader: c},
		company:                 company, class: class,
		doc: &render.Document{YAML: []byte(document)},
	}
}

// seedKey is where a run's seed Secret is.
func seedKey(run *configRun) types.NamespacedName {
	return types.NamespacedName{Namespace: seedNamespace, Name: companySeedSecretName(run.company)}
}

// TestTheSeedIsTheRenderedDocument: under a class that forbids admin tokens
// the rendered document is written to the seed Secret beside the engine.
func TestTheSeedIsTheRenderedDocument(t *testing.T) {
	const document = "name: Acme\nroles:\n  - name: Founder\n    handle: founder\n    kind: human\n"
	run := seedRun(t, document)
	written, err := run.writeSeed(context.Background())
	if err != nil || !written {
		t.Fatalf("writeSeed() = %v, %v; want the seed written", written, err)
	}
	seed := &corev1.Secret{}
	if err := run.APIReader.Get(context.Background(), seedKey(run), seed); err != nil {
		t.Fatal(err)
	}
	if got := string(seed.Data[companySeedFile]); got != document {
		t.Errorf("the seed holds %q, want the rendered document", got)
	}
	if !metav1.IsControlledBy(seed, run.company) {
		t.Errorf("the seed is not the Company's: labels %v, owners %v", seed.Labels, seed.OwnerReferences)
	}
}

// TestASeedReferencingASecretIsRefused: no admin token can put a Secret's
// value in the engine's store, so a document that references one is not
// written, and ConfigApplied names the reference.
func TestASeedReferencingASecretIsRefused(t *testing.T) {
	name := secretsync.StoreName(secretref.Key{Namespace: seedNamespace, Name: "github", Key: "app-key"})
	run := seedRun(t, "name: Acme\nintegrations:\n  github:\n    token: ${"+name+"}\n")
	written, err := run.writeSeed(context.Background())
	if err != nil || written {
		t.Fatalf("writeSeed() = %v, %v; want the seed refused", written, err)
	}
	if c := run.configApplied; c == nil || c.Reason != crewletaiv1alpha1.ReasonSeedRefused || !strings.Contains(c.Message, name) {
		t.Errorf("ConfigApplied = %+v, want SeedRefused naming %s", c, name)
	}
	err = run.APIReader.Get(context.Background(), seedKey(run), &corev1.Secret{})
	if !apierrors.IsNotFound(err) {
		t.Errorf("a seed was written (err=%v)", err)
	}
}

// TestASeedSecretOfAnotherIsLeftAlone: a Secret of the seed's name that is
// not the Company's is neither overwritten nor taken over.
func TestASeedSecretOfAnotherIsLeftAlone(t *testing.T) {
	theirs := &corev1.Secret{
		Namespace: seedNamespace, Name: fleetCompany + "-company-seed",
		Data: map[string][]byte{companySeedFile: []byte("theirs")},
	}
	run := seedRun(t, "name: Acme\n", theirs)
	written, err := run.writeSeed(context.Background())
	if err != nil || written {
		t.Fatalf("writeSeed() = %v, %v; want the seed refused", written, err)
	}
	if c := run.configApplied; c == nil || c.Reason != crewletaiv1alpha1.ReasonNameConflict {
		t.Errorf("ConfigApplied = %+v, want NameConflict", c)
	}
	got := &corev1.Secret{}
	if err := run.APIReader.Get(context.Background(), client.ObjectKeyFromObject(theirs), got); err != nil {
		t.Fatal(err)
	}
	if string(got.Data[companySeedFile]) != "theirs" {
		t.Errorf("the Secret was overwritten: %q", got.Data[companySeedFile])
	}
}

// TestSeedConditionFollowsTheEngine: ConfigApplied is True once the engine
// runs a company, and Unknown before or while that cannot be read.
func TestSeedConditionFollowsTheEngine(t *testing.T) {
	company := &crewletaiv1alpha1.Company{Name: fleetCompany}
	class := &crewletaiv1alpha1.EngineClass{Name: seedClass}
	for _, c := range []struct {
		name   string
		health *engine.Health
		err    error
		status metav1.ConditionStatus
		reason string
	}{
		{"configured", &engine.Health{Configured: true}, nil, metav1.ConditionTrue, crewletaiv1alpha1.ReasonSeeded},
		{"no company yet", &engine.Health{}, nil, metav1.ConditionUnknown, crewletaiv1alpha1.ReasonNotManaged},
		{"unread", nil, errors.New("dial tcp: i/o timeout"), metav1.ConditionUnknown, crewletaiv1alpha1.ReasonNotManaged},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := seedCondition(company, class, c.health, c.err)
			if got.Status != c.status || got.Reason != c.reason || !strings.Contains(got.Message, companySeedSecretName(company)) {
				t.Errorf("seedCondition() = %s %s %q, want %s %s naming the seed", got.Status, got.Reason, got.Message, c.status, c.reason)
			}
		})
	}
}

// TestAdminlessIdentityClaimedNamesTheFoundersLink: while nobody has joined,
// the condition points at the founder seed's link and reads no seat; without
// a seed it says nobody can join.
func TestAdminlessIdentityClaimedNamesTheFoundersLink(t *testing.T) {
	class := &crewletaiv1alpha1.EngineClass{Name: seedClass}
	company := &crewletaiv1alpha1.Company{}
	company.Status.Endpoints.DashboardBaseURL = "https://acme.example.com"
	unclaimed := engine.Health{Identity: engine.IdentityUnclaimed}

	got := adminlessIdentityClaimed(unclaimed, nil, company, class)
	if got.Reason != crewletaiv1alpha1.ReasonUnclaimed || !strings.Contains(got.Message, "Set it") {
		t.Errorf("without a seed: %s %q, want Unclaimed asking for spec.founder", got.Reason, got.Message)
	}

	company.Spec.Founder = crewletaiv1alpha1.FounderSeed{
		Seat: seatFounder, InvitationSecretRef: crewletaiv1alpha1.SecretReference{Name: "acme-founder-link"},
	}
	got = adminlessIdentityClaimed(unclaimed, nil, company, class)
	if got.Reason != crewletaiv1alpha1.ReasonUnclaimed || !strings.Contains(got.Message, "https://acme.example.com"+inviteLinkPath) ||
		!strings.Contains(got.Message, "founder_seed_not_issued") {
		t.Errorf("with a seed: %s %q, want Unclaimed naming the link and the engine's log", got.Reason, got.Message)
	}

	got = adminlessIdentityClaimed(engine.Health{Identity: engine.IdentityReady}, nil, company, class)
	if got.Status != metav1.ConditionTrue || got.Reason != crewletaiv1alpha1.ReasonPersonEnrolled {
		t.Errorf("once somebody joined: %s %s, want True PersonEnrolled", got.Status, got.Reason)
	}
}
