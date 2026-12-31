package controller

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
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
// alone, and names what a test of that server says no to, since emails can wait
// for it. Whatever keeps email off is in the engine's words, a stop named before
// the switch it wins over and any other reason before a switch beside it. Behind
// a shut door each test that says no, and then each that can't tell, is named
// once, however many nodes say it. While somebody waits for a door to open, the
// engine is asked again within the minute it asks its tests in; a company that is
// off is not asked sooner.
//
// Mutation: take the engine's `on` for the condition, let its first reason name
// it, or leave out a test that can't tell, and this fails.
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
		{"taken", `{"enabled":true,"on":true,"off":[],"nodes":[{"node":"a","state":"open","takes":true,"tests":[]}]}`,
			metav1.ConditionTrue, crewletaiv1alpha1.ReasonEmailTaken, "The company's mail server takes email.", later},
		{"taken, and what agents send waits", `{"enabled":true,"on":true,"off":[],"nodes":[` +
			`{"node":"a","state":"open","takes":true,"tests":[{"name":"out_25","answer":"no","said":"Port 25 is shut."},{"name":"dns","answer":"cant_tell"}]},` +
			`{"node":"b","state":"open","takes":false,"tests":[{"name":"address","answer":"no","said":"The name leads to another node."}]}]}`,
			metav1.ConditionTrue, crewletaiv1alpha1.ReasonEmailTaken, "The company's mail server takes email. What agents send can " +
				"wait until each of its tests says yes. out_25: Port 25 is shut.", later},
		{"behind an open door that the name has left", `{"enabled":true,"on":true,"off":[],"nodes":[` +
			`{"node":"a","state":"open","takes":false,"tests":[{"name":"address","answer":"no","said":"The name leads to 192.0.2.7."}]}]}`,
			metav1.ConditionFalse, crewletaiv1alpha1.ReasonEmailNotReady, "Email is on, and the company's mail server takes none now, " +
				"since not every test of it says yes. address: The name leads to 192.0.2.7.", emailResyncInterval},
		{"switched off", off(switchedOff), metav1.ConditionFalse, crewletaiv1alpha1.ReasonEmailSwitchedOff,
			"The switch is off. Turn it on.", later},
		{"stopped, with the switch off too", off(switchedOff + "," + stopped), metav1.ConditionFalse, crewletaiv1alpha1.ReasonEmailStopped,
			"An administrator stopped it. Lift the stop. The switch is off. Turn it on.", later},
		{"held, with the switch off too", off(switchedOff + "," + held), metav1.ConditionFalse, crewletaiv1alpha1.ReasonEmailOff,
			"The company is on hold. The switch is off. Turn it on.", later},
		{"off with no reason", off(""), metav1.ConditionFalse, crewletaiv1alpha1.ReasonEmailOff,
			"The engine keeps email off, and does not say why.", later},
		{"a test says no", shut(`{"name":"out_25","answer":"cant_tell","said":"No answer."},{"name":"port","answer":"yes","said":"Open."},` +
			`{"name":"dns","answer":"no","said":"There is no MX entry."},{"name":"lock","answer":"cant_tell"}`),
			metav1.ConditionFalse, crewletaiv1alpha1.ReasonEmailNotReady,
			"Email is on, and the company's mail server takes none now, since not every test of it says yes. dns: There is no MX entry. " +
				"out_25 can't tell: No answer. lock can't tell.", emailResyncInterval},
		{"no test says no, and one can't tell", shut(`{"name":"dns","answer":"yes"},{"name":"boxes_25","answer":"cant_tell","said":"No box runs."}`),
			metav1.ConditionFalse, crewletaiv1alpha1.ReasonEmailNotReady,
			"Email is on, and the company's mail server takes none now, since not every test of it says yes. boxes_25 can't tell: No box runs.",
			emailResyncInterval},
		{"no test has said yet", shut(""), metav1.ConditionFalse, crewletaiv1alpha1.ReasonEmailNotReady,
			"Email is on, and the company's mail server is still being tested before it takes any.", emailResyncInterval},
		{"an engine that is out of reach", "", metav1.ConditionUnknown, crewletaiv1alpha1.ReasonEmailNotReported,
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

// TestAStalledEngineHoldsTheQuestionOfEmailForItsDeadlineAlone: the company
// chooses the name servers that the engine waits for, and an engine that never
// answers holds a worker for the question's own deadline, not for the client's.
//
// Mutation: ask without the deadline, and this fails.
func TestAStalledEngineHoldsTheQuestionOfEmailForItsDeadlineAlone(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	t.Cleanup(server.Close)
	run, _ := emailRun(t, "")
	run.EmailReadTimeout = 200 * time.Millisecond
	start := time.Now()
	run.readEmail(t.Context(), engine.New(server.URL, "token"), ctrl.Result{})
	if took := time.Since(start); took > emailReadTimeout/2 {
		t.Errorf("a stalled engine held the question for %s, want about its 200ms", took)
	}
	if got := run.emailOn; got == nil || got.Reason != crewletaiv1alpha1.ReasonEmailNotReported {
		t.Errorf("EmailOn is %+v, want Unknown", got)
	}
	if engineWaits := 5 * time.Second; emailReadTimeout <= engineWaits || emailReadTimeout > emailResyncInterval/4 {
		t.Errorf("the question may take %s: an engine answers after up to %s, and is asked again after %s",
			emailReadTimeout, engineWaits, emailResyncInterval)
	}
}

// TestEmailIsNotReportedOnceTheLookIsOver: a look whose time is over asks nothing
// more, so nobody knows whether the mail server still takes email, whatever the
// engine said of it before.
//
// Mutation: ask past the look's end, or leave the condition as it was, and this
// fails.
func TestEmailIsNotReportedOnceTheLookIsOver(t *testing.T) {
	t.Parallel()
	var asked atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	run, _ := emailRun(t, "")
	run.began, run.lookTimeout = time.Now().Add(-time.Second), time.Second
	run.readEmail(t.Context(), run.within(engine.New(server.URL, "token")), ctrl.Result{})
	got := run.emailOn
	if got == nil || got.Status != metav1.ConditionUnknown || got.Reason != crewletaiv1alpha1.ReasonEmailNotReported ||
		!strings.Contains(got.Message, engine.ErrOutOfTime.Error()) {
		t.Errorf("EmailOn is %+v, want Unknown, since the look's time was over", got)
	}
	if asked.Load() != 0 {
		t.Errorf("the engine was asked %d times after the look's end, want none", asked.Load())
	}
}

// oneEngine is the engine of every Company.
type oneEngine struct{ client *engine.Client }

func (e oneEngine) Engine(context.Context, *crewletaiv1alpha1.Company, *crewletaiv1alpha1.EngineClass) (*engine.Client, error) {
	return e.client, nil
}

func (e oneEngine) Operate(context.Context, *crewletaiv1alpha1.Company, *crewletaiv1alpha1.EngineClass) (*engine.Client, error) {
	return nil, errors.New("no operate routes")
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

// TestEmailOnIsSaidOfACompanyWithEmailAlone: a reconcile writes what the engine
// says of a Company's email. A Company that says nothing of email, whose class
// offers none or whose engine has none is not asked about, and what an earlier
// reconcile said of it is taken away; one that is suspended says so, since its
// mail server is stopped with its engine. An engine that has none is not given
// the settings either, and the Company says why.
//
// Mutation: ask no engine, keep the condition of a Company that no longer has
// email, or a suspended one's as it was, or render the document for another
// engine than the pods', and this fails.
func TestEmailOnIsSaidOfACompanyWithEmailAlone(t *testing.T) {
	t.Parallel()
	scheme := runtime.NewScheme()
	if err := errors.Join(crewletaiv1alpha1.AddToScheme(scheme), corev1.AddToScheme(scheme)); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name   string
		change func(*crewletaiv1alpha1.Company, *crewletaiv1alpha1.EngineClass)
		// reason is EmailOn's, empty where there is none, and refused is
		// ConfigApplied's where the document is refused over email.
		reason, refused string
	}{
		{"an engine that takes email", func(*crewletaiv1alpha1.Company, *crewletaiv1alpha1.EngineClass) {}, crewletaiv1alpha1.ReasonEmailTaken, ""},
		{"no spec.email", func(company *crewletaiv1alpha1.Company, _ *crewletaiv1alpha1.EngineClass) {
			company.Spec.Email = crewletaiv1alpha1.CompanyEmail{}
		}, "", ""},
		{"no offer", func(_ *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass) { class.Spec.Email = nil }, "",
			crewletaiv1alpha1.ReasonEmailNotOffered},
		{"an engine without email", func(company *crewletaiv1alpha1.Company, _ *crewletaiv1alpha1.EngineClass) {
			company.Status.Engine.Image = engineImageV110
		}, "", crewletaiv1alpha1.ReasonEmailUnsupported},
		{"a suspended company", func(company *crewletaiv1alpha1.Company, _ *crewletaiv1alpha1.EngineClass) {
			company.Spec.Suspend = new(true)
		}, crewletaiv1alpha1.ReasonSuspended, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			run, eng := emailRun(t, `{"enabled":true,"on":true,"off":[],"nodes":[{"node":"a","state":"open","takes":true,"tests":[]}]}`)
			company, class := run.company, run.class
			class.Name = "with-email"
			company.Spec.EngineClassName = class.Name
			company.Status.Conditions = []metav1.Condition{
				{Type: crewletaiv1alpha1.ConditionAccepted, Status: metav1.ConditionTrue, Reason: crewletaiv1alpha1.ReasonValid},
				{Type: crewletaiv1alpha1.ConditionRuntimeReady, Status: metav1.ConditionTrue, Reason: crewletaiv1alpha1.ReasonPodsReady},
				{Type: crewletaiv1alpha1.ConditionEmailOn, Status: metav1.ConditionFalse, Reason: crewletaiv1alpha1.ReasonEmailNotReady},
			}
			c.change(company, class)
			kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(company, class).WithStatusSubresource(company).Build()
			run = &configRun{
				CompanyConfigReconciler: &CompanyConfigReconciler{Client: kube, APIReader: kube, Engines: oneEngine{eng}},
				company:                 company,
			}
			if _, err := run.reconcile(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := run.writeStatus(t.Context()); err != nil {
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
			applied := meta.FindStatusCondition(got.Status.Conditions, crewletaiv1alpha1.ConditionConfigApplied)
			if c.refused != "" && (applied == nil || applied.Reason != c.refused) {
				t.Errorf("ConfigApplied is %+v, want the reason %s", applied, c.refused)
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
	company, class := &crewletaiv1alpha1.Company{}, &crewletaiv1alpha1.EngineClass{}
	class.Spec.Engine.Image = engineImageV110
	if got := documentEngine(company, class); got != engineImageV110 {
		t.Errorf("before any pod was ready the document is rendered for %q, want %q", got, engineImageV110)
	}
	class.Spec.Engine.Image, company.Status.Engine.Image = emailEngine, engineImageV110
	if got := documentEngine(company, class); got != engineImageV110 {
		t.Errorf("while the pods run %s the document is rendered for %q", engineImageV110, got)
	}
}
