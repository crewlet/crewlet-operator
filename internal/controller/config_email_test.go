package controller

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
)

// emailRun is a reconcile of a Company that sets spec.email in a class that
// offers it, whose engine answers GET /email/status with body, or fails where
// body is empty, and the client of that engine.
func emailRun(t *testing.T, body string) (*configRun, *engine.Client) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/email/status" || body == "" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	company := &crewletaiv1alpha1.Company{Namespace: testTenant, Name: companyName}
	company.Spec.Email = emailOfNimbus(true)
	company.Status.Engine.Image = emailEngine
	class := &crewletaiv1alpha1.EngineClass{}
	class.Spec.Email = &crewletaiv1alpha1.EmailSettings{}
	return &configRun{CompanyConfigReconciler: &CompanyConfigReconciler{}, company: company, class: class},
		engine.New(server.URL, "token")
}

// TestEmailOnSaysWhatTheEngineSays: the condition is True behind an open door
// alone. Whatever keeps email off is in the engine's words, a stop named before
// the switch it wins over and any other reason before a switch beside it, and
// each test that says no is named once, however many nodes say it. While
// somebody waits for a door to open, the engine is asked again within the
// minute it asks its tests in; a company that is off is not asked sooner.
//
// Mutation: take the engine's `on` for the condition, or let its first reason
// name it, and this fails.
func TestEmailOnSaysWhatTheEngineSays(t *testing.T) {
	t.Parallel()
	const later = 5 * time.Minute
	off := func(reasons string) string { return `{"enabled":true,"on":false,"off":[` + reasons + `],"nodes":[]}` }
	const (
		switchedOff = `{"why":"switch","said":"the switch is off","do":"Turn it on."}`
		stopped     = `{"why":"stopped","said":"an administrator stopped it","do":"Lift the stop."}`
		held        = `{"why":"held","said":"the company is on hold"}`
	)
	shut := func(tests string) string {
		node := func(name string) string { return `{"node":"` + name + `","state":"shut","tests":[` + tests + `]}` }
		return `{"enabled":true,"on":true,"off":[],"nodes":[` + node("a") + `,` + node("b") + `]}`
	}
	for _, c := range []struct {
		name, body string
		status     metav1.ConditionStatus
		reason     string
		message    string
		again      time.Duration
	}{
		{"taken", `{"enabled":true,"on":true,"off":[],"nodes":[{"node":"a","state":"open","tests":[]}]}`,
			metav1.ConditionTrue, crewletaiv1alpha1.ReasonEmailTaken, "The company's mail server takes email.", later},
		{"switched off", off(switchedOff), metav1.ConditionFalse, crewletaiv1alpha1.ReasonEmailSwitchedOff,
			"The switch is off. Turn it on.", later},
		{"stopped, with the switch off too", off(switchedOff + "," + stopped), metav1.ConditionFalse, crewletaiv1alpha1.ReasonEmailStopped,
			"An administrator stopped it. Lift the stop. The switch is off. Turn it on.", later},
		{"held, with the switch off too", off(switchedOff + "," + held), metav1.ConditionFalse, crewletaiv1alpha1.ReasonEmailOff,
			"The company is on hold. The switch is off. Turn it on.", later},
		{"off with no reason", off(""), metav1.ConditionFalse, crewletaiv1alpha1.ReasonEmailOff,
			"The engine keeps email off, and does not say why.", later},
		{"a test says no", shut(`{"name":"dns","answer":"no","said":"There is no MX entry."},{"name":"port","answer":"yes","said":"Open."},` +
			`{"name":"out_25","answer":"cant_tell","said":"No answer."}`),
			metav1.ConditionFalse, crewletaiv1alpha1.ReasonEmailNotReady,
			"Email is on, and the company's mail server takes none until each of its tests says yes. dns: There is no MX entry.", emailResyncInterval},
		{"no test has said yet", shut(""), metav1.ConditionFalse, crewletaiv1alpha1.ReasonEmailNotReady,
			"Email is on, and the company's mail server is still being tested before it takes any.", emailResyncInterval},
		{"no answer", "", metav1.ConditionUnknown, crewletaiv1alpha1.ReasonEmailNotReported,
			"The engine did not say whether the company's email is on: ", engineRetryInterval},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			run, eng := emailRun(t, c.body)
			result := run.readEmail(t.Context(), eng, ctrl.Result{RequeueAfter: later})
			got := run.emailOn
			if got == nil || got.Type != crewletaiv1alpha1.ConditionEmailOn || got.Status != c.status || got.Reason != c.reason {
				t.Fatalf("EmailOn is %+v, want %s %s", got, c.status, c.reason)
			}
			if got.Message != c.message && (c.status != metav1.ConditionUnknown || !strings.HasPrefix(got.Message, c.message)) {
				t.Errorf("EmailOn says %q, want %q", got.Message, c.message)
			}
			if result.RequeueAfter != c.again {
				t.Errorf("the engine is asked again after %s, want %s", result.RequeueAfter, c.again)
			}
		})
	}
}

// noEngine finds no engine for any Company.
type noEngine struct{}

func (noEngine) Engine(context.Context, *crewletaiv1alpha1.Company, *crewletaiv1alpha1.EngineClass) (*engine.Client, error) {
	return nil, errors.New("no address")
}

func (noEngine) Operate(context.Context, *crewletaiv1alpha1.Company, *crewletaiv1alpha1.EngineClass) (*engine.Client, error) {
	return nil, errors.New("no address")
}

// TestAnEngineOutOfReachIsNotSaidToTakeEmail: a Company whose engine is not
// found says that nobody knows, and not what an engine said before it was gone.
//
// Mutation: leave the condition as it was, and this fails.
func TestAnEngineOutOfReachIsNotSaidToTakeEmail(t *testing.T) {
	t.Parallel()
	run, _ := emailRun(t, "")
	run.Engines = noEngine{}
	run.company.Status.Conditions = []metav1.Condition{
		{Type: crewletaiv1alpha1.ConditionAccepted, Status: metav1.ConditionTrue, Reason: crewletaiv1alpha1.ReasonValid},
		{Type: crewletaiv1alpha1.ConditionRuntimeReady, Status: metav1.ConditionTrue, Reason: crewletaiv1alpha1.ReasonPodsReady},
	}
	scheme := runtime.NewScheme()
	if err := crewletaiv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	// The class the Company names is gone from the cache's view, so nothing
	// of the document is decided and only the engine is looked for.
	run.Client = fake.NewClientBuilder().WithScheme(scheme).Build()
	if _, err := run.reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := run.emailOn; got == nil || got.Status != metav1.ConditionUnknown || got.Reason != crewletaiv1alpha1.ReasonEmailNotReported {
		t.Errorf("EmailOn is %+v, want Unknown", got)
	}
}

// TestEmailOnIsSaidOfACompanyWithEmailAlone: a Company that says nothing of
// email, whose class offers none or whose engine has none is not asked about,
// and what an earlier reconcile said of it is taken away; one that is
// suspended says so, since its mail server is stopped with its engine.
//
// Mutation: keep the condition of a Company that no longer has email, or a
// suspended one's as it was, and this fails.
func TestEmailOnIsSaidOfACompanyWithEmailAlone(t *testing.T) {
	t.Parallel()
	scheme := runtime.NewScheme()
	if err := crewletaiv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name   string
		change func(*crewletaiv1alpha1.Company, *crewletaiv1alpha1.EngineClass)
		reason string
	}{
		{"nothing changed", func(*crewletaiv1alpha1.Company, *crewletaiv1alpha1.EngineClass) {}, crewletaiv1alpha1.ReasonEmailTaken},
		{"no spec.email", func(company *crewletaiv1alpha1.Company, _ *crewletaiv1alpha1.EngineClass) {
			company.Spec.Email = crewletaiv1alpha1.CompanyEmail{}
		}, ""},
		{"no offer", func(_ *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass) { class.Spec.Email = nil }, ""},
		{"an engine without email", func(company *crewletaiv1alpha1.Company, _ *crewletaiv1alpha1.EngineClass) {
			company.Status.Engine.Image = "ghcr.io/crewlet/crewlet:v1.1.0"
		}, ""},
		{"a suspended company", func(company *crewletaiv1alpha1.Company, _ *crewletaiv1alpha1.EngineClass) {
			company.Spec.Suspend = new(true)
		}, crewletaiv1alpha1.ReasonSuspended},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			run, _ := emailRun(t, "")
			company := run.company
			company.Status.Conditions = []metav1.Condition{{
				Type: crewletaiv1alpha1.ConditionEmailOn, Status: metav1.ConditionTrue, Reason: crewletaiv1alpha1.ReasonEmailTaken,
			}}
			c.change(company, run.class)
			kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(company).WithStatusSubresource(company).Build()
			run.CompanyConfigReconciler = &CompanyConfigReconciler{Client: kube, APIReader: kube}
			run.emailUnset = !hasEmail(company, run.class)
			run.emailSuspended()
			if err := run.patchCompanyStatus(context.Background()); err != nil {
				t.Fatal(err)
			}
			got := &crewletaiv1alpha1.Company{}
			if err := kube.Get(t.Context(), client.ObjectKeyFromObject(company), got); err != nil {
				t.Fatal(err)
			}
			said := meta.FindStatusCondition(got.Status.Conditions, crewletaiv1alpha1.ConditionEmailOn)
			switch {
			case c.reason == "" && said != nil:
				t.Errorf("EmailOn is %+v, want none", said)
			case c.reason != "" && (said == nil || said.Reason != c.reason):
				t.Errorf("EmailOn is %+v, want the reason %s", said, c.reason)
			}
		})
	}
}

// TestADocumentIsRenderedForTheEngineThatTakesIt: a company's first document
// is rendered for the engine its class starts, since an engine that refuses a
// key of it never becomes ready to say what it is, and every later one for the
// engine its pods were last ready with, whatever the class says by now.
func TestADocumentIsRenderedForTheEngineThatTakesIt(t *testing.T) {
	t.Parallel()
	const old = "ghcr.io/crewlet/crewlet:v1.1.0"
	company, class := &crewletaiv1alpha1.Company{}, &crewletaiv1alpha1.EngineClass{}
	class.Spec.Engine.Image = old
	if got := documentEngine(company, class); got != old {
		t.Errorf("before any pod was ready the document is rendered for %q, want %q", got, old)
	}
	class.Spec.Engine.Image, company.Status.Engine.Image = emailEngine, old
	if got := documentEngine(company, class); got != old {
		t.Errorf("while the pods run %s the document is rendered for %q", old, got)
	}
}
