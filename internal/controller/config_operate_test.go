package controller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// TestOperateServedFollowsTheEngine pins each answer OperateServed gives for
// what an engine whose data pods all run the current crewlet.yaml answered
// the operator's GET /operate/capabilities.
func TestOperateServedFollowsTheEngine(t *testing.T) {
	for _, c := range []struct {
		name   string
		err    error
		status metav1.ConditionStatus
		reason string
		says   string
	}{
		{"served", nil, metav1.ConditionTrue, crewletaiv1alpha1.ReasonOperateServed, "version v1; features operate.health"},
		{
			"outside the allowed sources", &engine.APIError{StatusCode: http.StatusNotFound, Code: "no_route"},
			metav1.ConditionFalse, crewletaiv1alpha1.ReasonOperateUnserved, "EngineClass " + fleetCompany + "'s spec.operate.allowedSources",
		},
		{
			"the credential refused", &engine.APIError{StatusCode: http.StatusUnauthorized, Code: "invalid_token"},
			metav1.ConditionFalse, crewletaiv1alpha1.ReasonOperateCredentialRefused, "Secret " + fleetCompany + "-operate",
		},
		{
			"a proxy's 404", &engine.APIError{StatusCode: http.StatusNotFound},
			metav1.ConditionUnknown, crewletaiv1alpha1.ReasonOperateNotReported, "could not be read",
		},
		{
			"no answer", errors.New("dial tcp: i/o timeout"),
			metav1.ConditionUnknown, crewletaiv1alpha1.ReasonOperateNotReported, "i/o timeout",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			capabilities := engine.OperateCapabilities{Versions: []string{"v1"}, Features: []string{"operate.health"}}
			got := operateServed(capabilities, c.err, fleetCompany, fleetCompany+"-operate")
			if got.Type != crewletaiv1alpha1.ConditionOperateServed || got.Status != c.status || got.Reason != c.reason {
				t.Fatalf("operateServed() = %s %s %s, want %s %s", got.Type, got.Status, got.Reason, c.status, c.reason)
			}
			if !strings.Contains(got.Message, c.says) {
				t.Errorf("the message does not say %q: %s", c.says, got.Message)
			}
		})
	}
}

// askedEngines fails a reconcile that asks for an engine at all.
type askedEngines struct{ t *testing.T }

func (a askedEngines) Engine(context.Context, *crewletaiv1alpha1.Company) (*engine.Client, error) {
	a.t.Error("the reconcile asked for the engine")
	return nil, errors.New("not asked for")
}

func (a askedEngines) Operate(context.Context, *crewletaiv1alpha1.Company) (*engine.Client, error) {
	a.t.Error("the reconcile asked for the engine's operate routes before its data pods rolled")
	return nil, errors.New("not asked for")
}

// TestReadOperateWaitsForTheRollout: while the data pods do not all run the
// current crewlet.yaml, the operate routes are not asked, and OperateServed
// says it waits; a class without the grant is not asked either.
func TestReadOperateWaitsForTheRollout(t *testing.T) {
	granted := &crewletaiv1alpha1.EngineClass{Name: fleetCompany}
	granted.Spec.Operate.AllowedSources = []string{operatorPods}
	run := &configRun{
		CompanyConfigReconciler: &CompanyConfigReconciler{Engines: askedEngines{t}},
		company:                 &crewletaiv1alpha1.Company{Name: fleetCompany},
		class:                   granted,
	}
	run.readOperate(context.Background())
	if c := run.operateServed; c == nil || c.Status != metav1.ConditionUnknown || c.Reason != crewletaiv1alpha1.ReasonOperateNotReported {
		t.Errorf("OperateServed before the rollout = %+v, want Unknown OperateNotReported", c)
	}

	run = &configRun{
		CompanyConfigReconciler: &CompanyConfigReconciler{Engines: askedEngines{t}},
		company:                 &crewletaiv1alpha1.Company{Name: fleetCompany},
		class:                   &crewletaiv1alpha1.EngineClass{Name: fleetCompany},
		operateUngranted:        true,
	}
	run.readOperate(context.Background())
	if run.operateServed != nil {
		t.Errorf("OperateServed for a class without the grant = %+v, want none", run.operateServed)
	}
}

// presented records what a request carried and answers it as an engine that
// serves operate v1.
type presented struct{ host, auth string }

func (p *presented) RoundTrip(r *http.Request) (*http.Response, error) {
	p.host, p.auth = r.URL.Host, r.Header.Get("Authorization")
	return &http.Response{
		StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
		Body:    io.NopCloser(strings.NewReader(`{"schema":1,"version":"v0.2.0","operate":["v1"],"features":[]}`)),
		Request: r,
	}, nil
}

// TestInClusterEnginesPresentTheOperateCredential holds the manager's resolver
// to the operate Secret: it presents that Secret's credential, never the API
// tokens', to the first data pod, and reports a Secret that does not exist or
// holds no credential.
func TestInClusterEnginesPresentTheOperateCredential(t *testing.T) {
	const tenant = "operated"
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	company := &crewletaiv1alpha1.Company{Namespace: tenant, Name: fleetCompany}
	credential := strings.Repeat("c", 43)
	reader := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&corev1.Secret{Namespace: tenant, Name: fleetCompany + "-operate", Data: map[string][]byte{
			crewletaiv1alpha1.OperateCredentialKey: []byte(credential),
		}},
		&corev1.Secret{Namespace: tenant, Name: fleetCompany + "-api-tokens", Data: map[string][]byte{render.TokenOperator: []byte("operator-token")}},
	).Build()
	seen := &presented{}
	engines := &InClusterEngines{Reader: reader, HTTPClient: &http.Client{Transport: seen}}
	eng, err := engines.Operate(context.Background(), company)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.OperateCapabilities(context.Background()); err != nil {
		t.Fatal(err)
	}
	if seen.auth != "Bearer "+credential {
		t.Errorf("the operate request carried %q, want the operate Secret's credential", seen.auth)
	}
	if want := fmt.Sprintf("%[1]s-data-0.%[1]s-data.%[2]s.svc:%d", fleetCompany, tenant, 8080); seen.host != want {
		t.Errorf("the operate request went to %s, want %s", seen.host, want)
	}

	for _, c := range []struct {
		name   string
		secret *corev1.Secret
		says   string
	}{
		{"no Secret", nil, "does not exist yet"},
		{"no credential", &corev1.Secret{Namespace: tenant, Name: fleetCompany + "-operate"}, `has no "credential" key`},
	} {
		t.Run(c.name, func(t *testing.T) {
			builder := fake.NewClientBuilder().WithScheme(scheme)
			if c.secret != nil {
				builder = builder.WithObjects(c.secret)
			}
			engines := &InClusterEngines{Reader: builder.Build(), HTTPClient: &http.Client{Transport: seen}}
			if _, err := engines.Operate(context.Background(), company); err == nil || !strings.Contains(err.Error(), c.says) {
				t.Errorf("Operate() = %v, want an error saying %q", err, c.says)
			}
		})
	}
}

// TestAnIntegrationsHealthIsUnknownWhenTheOperateRoutesFail: a status read
// through the operate routes that failed leaves no Integration Healthy as it
// was, but Unknown, naming the route and its status.
func TestAnIntegrationsHealthIsUnknownWhenTheOperateRoutesFail(t *testing.T) {
	in := &crewletaiv1alpha1.Integration{}
	in.Status.Conditions = []metav1.Condition{{Type: crewletaiv1alpha1.ConditionHealthy, Status: metav1.ConditionTrue,
		Reason: crewletaiv1alpha1.ReasonCheckPassed}}
	run := &configRun{
		company: &crewletaiv1alpha1.Company{Name: fleetCompany},
		operateFailed: &engine.OperateReadError{Route: "/operate/v1/integrations",
			Err: &engine.APIError{StatusCode: http.StatusNotFound, Code: "no_route"}},
	}
	run.decideHealthy(&part{obj: in}, "github", "https://crewlet.example.com")
	got := in.Status.Conditions[0]
	if got.Status != metav1.ConditionUnknown || got.Reason != crewletaiv1alpha1.ReasonOperateReadFailed {
		t.Fatalf("Healthy = %s %s, want Unknown %s", got.Status, got.Reason, crewletaiv1alpha1.ReasonOperateReadFailed)
	}
	for _, says := range []string{"GET /operate/v1/integrations", "answered 404"} {
		if !strings.Contains(got.Message, says) {
			t.Errorf("the message does not say %q: %s", says, got.Message)
		}
	}
}

// TestInClusterEnginesPreferTheOperatorsOwnNamespace: where the operator keeps
// a Company's credentials in its own namespace, as under a class that
// publishes no access token, the resolver presents those, never the copies
// beside the engine.
func TestInClusterEnginesPreferTheOperatorsOwnNamespace(t *testing.T) {
	const tenant, own = "tokenless", "crewlet-system"
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	company := &crewletaiv1alpha1.Company{Namespace: tenant, Name: fleetCompany}
	keyOf := func(name string) (string, string) {
		k := operatorSecretKey(company, own, name)
		return k.Namespace, k.Name
	}
	tokensNS, tokensName := keyOf(fleetCompany + "-api-tokens")
	operateNS, operateName := keyOf(fleetCompany + "-operate")
	reader := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&corev1.Secret{Namespace: tenant, Name: fleetCompany + "-api-tokens", Data: map[string][]byte{render.TokenOperator: []byte("beside")}},
		&corev1.Secret{Namespace: tenant, Name: fleetCompany + "-operate", Data: map[string][]byte{
			crewletaiv1alpha1.OperateCredentialKey: []byte("beside")}},
		&corev1.Secret{Namespace: tokensNS, Name: tokensName, Data: map[string][]byte{render.TokenOperator: []byte("own-token")}},
		&corev1.Secret{Namespace: operateNS, Name: operateName, Data: map[string][]byte{
			crewletaiv1alpha1.OperateCredentialKey: []byte("own-credential")}},
	).Build()
	seen := &presented{}
	engines := &InClusterEngines{Reader: reader, HTTPClient: &http.Client{Transport: seen}, OperatorNamespace: own}
	ctx := context.Background()
	for want, resolve := range map[string]func(context.Context, *crewletaiv1alpha1.Company) (*engine.Client, error){
		"own-token": engines.Engine, "own-credential": engines.Operate,
	} {
		eng, err := resolve(ctx, company)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := eng.OperateCapabilities(ctx); err != nil {
			t.Fatal(err)
		}
		if seen.auth != "Bearer "+want {
			t.Errorf("the request carried %q, want %q from the operator's own namespace", seen.auth, want)
		}
	}
}
