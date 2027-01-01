package controller

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/config"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/engine/enginetest"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// slowEngine stands in front of a real engine that answers only so many
// requests in the time one look has: it passes on as many as it has left, and
// holds every other one until whoever sent it gives up.
type slowEngine struct {
	*httptest.Server
	mu   sync.Mutex
	left int
	seen []string
	// before, where it is set, runs before a request is passed on.
	before func(*http.Request)
}

// everyRequest is more than any look sends.
const everyRequest = 1 << 20

// newSlowEngine passes requests on to the engine at target, "" for one that
// is held to none.
func newSlowEngine(t enginetest.T, target string) *slowEngine {
	to, err := url.Parse(target)
	if err != nil {
		t.Fatalf("the engine's URL: %v", err)
	}
	engineAt := httputil.NewSingleHostReverseProxy(to)
	s := &slowEngine{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.take(r) {
			if s.before != nil {
				s.before(r)
			}
			engineAt.ServeHTTP(w, r)
			return
		}
		// Read, or the server does not see that the sender has gone.
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *slowEngine) take(r *http.Request) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	request := r.Method + " " + r.URL.Path
	if isDryRun(r) {
		request += " (dry run)"
	}
	s.seen = append(s.seen, request)
	if s.left == 0 {
		return false
	}
	s.left--
	return true
}

func isDryRun(r *http.Request) bool { return r.URL.Query().Get("dry_run") != "" }

// answers has the engine answer the next n requests, and counts from none.
func (s *slowEngine) answers(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.left, s.seen = n, nil
}

func (s *slowEngine) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.seen)
}

// enginesAt resolves every Company to the engine at url, reached with http.
type enginesAt struct {
	at   *enginetest.Engine
	url  string
	http *http.Client
}

func (s *enginesAt) Engine(context.Context, *crewletaiv1alpha1.Company, *crewletaiv1alpha1.EngineClass) (*engine.Client, error) {
	return engine.New(s.url, s.at.OperatorToken, engine.WithHTTPClient(s.http)), nil
}

func (s *enginesAt) Operate(context.Context, *crewletaiv1alpha1.Company, *crewletaiv1alpha1.EngineClass) (*engine.Client, error) {
	return engine.New(s.url, s.at.OperateCredential, engine.WithHTTPClient(s.http)), nil
}

// slowCompanyKey is the Secret slowCompany's provider reads its key from.
const slowCompanyKey = "llm-key"

// slowCompany is a cluster with one small company, whose data pod runs as far
// as its status says, and a reconciler over it that reaches engines.
func slowCompany(t *testing.T, engines EngineResolver) (*CompanyConfigReconciler, client.Client, ctrl.Request) {
	t.Helper()
	const namespace, name, provides = "tenant", "nimbus", "llm"
	class := &crewletaiv1alpha1.EngineClass{Name: "small", Generation: 1}
	company := &crewletaiv1alpha1.Company{Namespace: namespace, Name: name, UID: "nimbus-uid", Generation: 1,
		Spec: crewletaiv1alpha1.CompanySpec{CompanyName: "Nimbus", EngineClassName: class.Name}}
	for _, c := range []metav1.Condition{
		{Type: crewletaiv1alpha1.ConditionAccepted, Status: metav1.ConditionTrue, Reason: crewletaiv1alpha1.ReasonValid},
		{Type: crewletaiv1alpha1.ConditionRuntimeReady, Status: metav1.ConditionFalse, Reason: crewletaiv1alpha1.ReasonPodsNotReady},
	} {
		c.ObservedGeneration = 1
		meta.SetStatusCondition(&company.Status.Conditions, c)
	}
	provider := &crewletaiv1alpha1.LLMProvider{Namespace: namespace, Name: provides, Generation: 1,
		Spec: crewletaiv1alpha1.LLMProviderSpec{
			CompanyRef: crewletaiv1alpha1.CompanyReference{Name: name},
			LLMProviderSettings: crewletaiv1alpha1.LLMProviderSettings{
				Harness: crewletaiv1alpha1.HarnessClaudeCode, Model: harnessModel},
			Auth: crewletaiv1alpha1.HarnessAuth{Mode: crewletaiv1alpha1.HarnessAuthAPIKey,
				APIKeySecretRef: crewletaiv1alpha1.SecretKeyReference{Name: slowCompanyKey, Key: llmKey}},
		}}
	seat := &crewletaiv1alpha1.Seat{Namespace: namespace, Name: seatAna, Generation: 1, Spec: crewletaiv1alpha1.SeatSpec{
		CompanyRef: crewletaiv1alpha1.CompanyReference{Name: name}, Goal: "Answer every question."}}
	key := &corev1.Secret{Namespace: namespace, Name: slowCompanyKey, Data: map[string][]byte{llmKey: []byte("k1")}}
	b := fakeClient().WithObjects(class, company, provider, seat, key).
		WithStatusSubresource(company, provider, seat, &crewletaiv1alpha1.Integration{})
	for _, list := range partLists() {
		b = b.WithIndex(itemsOfKind(list), companyRefIndex, indexCompanyRef)
	}
	cluster := b.Build()
	return &CompanyConfigReconciler{Client: cluster, APIReader: cluster, Engines: engines, Recorder: &eventLog{}},
		cluster, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(company)}
}

// configAppliedNow is the Company's ConfigApplied as the cluster holds it.
func configAppliedNow(t *testing.T, cluster client.Client, key types.NamespacedName) metav1.Condition {
	t.Helper()
	company := &crewletaiv1alpha1.Company{}
	if err := cluster.Get(t.Context(), key, company); err != nil {
		t.Fatal(err)
	}
	applied := meta.FindStatusCondition(company.Status.Conditions, crewletaiv1alpha1.ConditionConfigApplied)
	if applied == nil {
		t.Fatal("the Company has no ConfigApplied condition")
	}
	return *applied
}

// seatApplied is the Applied condition of the company's one Seat, nil for none.
func seatApplied(t *testing.T, cluster client.Client, namespace string) *metav1.Condition {
	t.Helper()
	seat := &crewletaiv1alpha1.Seat{}
	if err := cluster.Get(t.Context(), types.NamespacedName{Namespace: namespace, Name: seatAna}, seat); err != nil {
		t.Fatal(err)
	}
	return meta.FindStatusCondition(seat.Status.Conditions, crewletaiv1alpha1.ConditionApplied)
}

// TestASlowEngineGetsItsDocument looks at a company whose engine answers six
// requests in the time one look has, as one does that takes as long over each
// as a request may (engineLookTimeout), and holds the look to doing what is
// left: the first writes the value the document reads and is cut before the
// document, the second finds the value there and writes the document, and the
// third, which comes soon after, finds it applied. Nothing says that the
// document runs before that one.
//
// Mutation: a look that takes a request more before its write, or that begins
// again with what the one before it did, never writes the document.
func TestASlowEngineGetsItsDocument(t *testing.T) {
	t.Parallel()
	const answers = int(engineLookTimeout / engine.DefaultTimeout)
	e := enginetest.Start(t)
	slow := newSlowEngine(t, e.URL)
	r, cluster, req := slowCompany(t, &enginesAt{at: e, url: slow.URL, http: engine.NewHTTPClient()})
	// What a real engine takes over six answers, many times over.
	r.lookTimeout, r.slowAfter = 5*time.Second, 4*time.Second

	look := func() (ctrl.Result, metav1.Condition) {
		t.Helper()
		slow.answers(answers)
		result, err := r.Reconcile(t.Context(), req)
		if err != nil {
			t.Fatalf("Reconcile() = %v after %v", err, slow.requests())
		}
		return result, configAppliedNow(t, cluster, req.NamespacedName)
	}
	cut := func(result ctrl.Result, applied metav1.Condition, next time.Duration) {
		t.Helper()
		if applied.Status != metav1.ConditionFalse || applied.Reason != crewletaiv1alpha1.ReasonEngineUnavailable ||
			!strings.Contains(applied.Message, "within 5s, the longest one look takes") ||
			!strings.Contains(applied.Message, "looks again in "+next.String()+",") {
			t.Errorf("ConfigApplied is %s %s: %q; want it to say the look's time was over and when the next one comes",
				applied.Status, applied.Reason, applied.Message)
		}
		if result.RequeueAfter != next {
			t.Errorf("the next look comes in %s, want %s", result.RequeueAfter, next)
		}
		if seat := seatApplied(t, cluster, req.Namespace); seat != nil {
			t.Errorf("the Seat's Applied is %s: %q before a look saw the document applied; want none", seat.Status, seat.Message)
		}
	}
	documents := func() int { return len(e.Revisions(t)) }

	result, applied := look()
	cut(result, applied, driftCheckInterval)
	stored, err := e.Client().ListSecrets(t.Context())
	if err != nil || len(stored) != 1 || documents() != 0 {
		t.Fatalf("the first look left %d values (%v) and %d documents after %v; want the value alone",
			len(stored), err, documents(), slow.requests())
	}

	result, applied = look()
	cut(result, applied, engineRetryInterval)
	if documents() != 1 {
		t.Fatalf("the second look left %d documents after %v, want 1", documents(), slow.requests())
	}
	if slices.Contains(slow.requests(), "PUT /secrets") {
		t.Errorf("the second look wrote the value again: %v", slow.requests())
	}

	if _, applied = look(); applied.Status != metav1.ConditionTrue || documents() != 1 {
		t.Errorf("after the third look ConfigApplied is %s %s: %q, with %d documents; want True, with the one",
			applied.Status, applied.Reason, applied.Message, documents())
	}
	if seat := seatApplied(t, cluster, req.Namespace); seat == nil || seat.Status != metav1.ConditionTrue {
		t.Errorf("after the third look the Seat's Applied is %+v, want True", seat)
	}
	log := r.Recorder.(*eventLog)
	if events := log.of(req.Name); !slices.ContainsFunc(events, func(e string) bool {
		return strings.Contains(e, "The engine applied revision ")
	}) {
		t.Errorf("no event says that the engine applied the document: %q", events)
	}
}

// TestAWriteIsNotBegunAtTheEndOfALook has the engine take so long over the dry
// run that less is left of the look than one request may take: the write is left
// to the next look, which makes it.
//
// Mutation: begin the write whatever is left, and this fails.
func TestAWriteIsNotBegunAtTheEndOfALook(t *testing.T) {
	t.Parallel()
	const write = "PUT /config"
	e := enginetest.Start(t)
	slow := newSlowEngine(t, e.URL)
	r, _, req := slowCompany(t, &enginesAt{at: e, url: slow.URL, http: engine.NewHTTPClient()})
	r.lookTimeout = lookRequests * 2 * time.Second
	began := time.Now()
	slow.before = func(r *http.Request) {
		if isDryRun(r) {
			time.Sleep(time.Until(began.Add(5*2*time.Second + 500*time.Millisecond)))
		}
	}
	slow.answers(everyRequest)
	if _, err := r.Reconcile(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if seen := slow.requests(); !slices.Contains(seen, write+" (dry run)") || slices.Contains(seen, write) {
		t.Errorf("the look sent %v, want its dry run and no write", seen)
	}
	if _, err := r.Reconcile(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if seen := slow.requests(); !slices.Contains(seen, write) || len(e.Revisions(t)) != 1 {
		t.Errorf("the looks sent %v, want the second to write the document", seen)
	}
}

// TestASlowLookAtAChangeIsFollowedSoon: a slow look that wrote a change of the
// Company's is followed by the one that sees it applied, and pauses a Seat the
// change added. A document that differs again at each look is written at each, and
// is not looked at again soon for the change it had already, though the engine
// says at once that it applied it.
//
// Mutation: follow every write soon, or none, and this fails.
func TestASlowLookAtAChangeIsFollowedSoon(t *testing.T) {
	t.Parallel()
	e := enginetest.Start(t)
	atOnce := engine.NewHTTPClient()
	atOnce.Transport = &appliedAtOnce{atOnce.Transport}
	r, cluster, req := slowCompany(t, &enginesAt{at: e, url: e.URL, http: atOnce})
	r.slowAfter = time.Nanosecond
	edit := func(goal string) {
		t.Helper()
		c := engine.New(e.URL, e.AccessToken)
		active, err := c.ActiveConfig(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		document := strings.Replace(string(active.Document), "Answer every question.", goal, 1)
		if document == string(active.Document) {
			t.Fatal("the edit changes nothing; the test proves nothing")
		}
		if _, err := c.ApplyConfig(t.Context(), engine.ApplyRequest{Document: []byte(document), Summary: "An edit"}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 4 {
		before := 0
		if i > 0 {
			edit("Shown at look " + strconv.Itoa(i) + ".")
			before = len(e.Revisions(t))
		}
		result, err := r.Reconcile(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(e.Revisions(t)); got != before+1 {
			t.Fatalf("look %d wrote %d revisions, want one", i, got-before)
		}
		if applied := configAppliedNow(t, cluster, req.NamespacedName); applied.Status != metav1.ConditionTrue {
			t.Fatalf("after look %d ConfigApplied is %s %s: %q; want True, or the test proves nothing", i, applied.Status,
				applied.Reason, applied.Message)
		}
		if soon := result.RequeueAfter <= engineRetryInterval; soon != (i == 0) {
			t.Errorf("the look after look %d comes in %s; want it soon only after the first, which wrote the change",
				i, result.RequeueAfter)
		}
	}
}

// appliedAtOnce is an engine that has applied every revision by the time it is
// asked.
type appliedAtOnce struct{ next http.RoundTripper }

func (a *appliedAtOnce) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path != healthPath {
		return a.next.RoundTrip(r)
	}
	return &http.Response{StatusCode: http.StatusOK, Request: r, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(
		`{"status":"ok","configured":true,"posture":"serve","applied_epoch":1000,"identity":"unclaimed"}`))}, nil
}

// TestWhichSlowLookIsFollowedSoon holds the exception to its conditions, and
// what fails within a slow look to its wait.
//
// Mutation: drop any of the conditions, or let engineRetry answer without
// asking, and this fails.
func TestWhichSlowLookIsFollowedSoon(t *testing.T) {
	for _, c := range []struct {
		name                       string
		wrote, holding, same, soon bool
	}{
		{name: "a change written", wrote: true, soon: true},
		{name: "nothing written"},
		{name: "the same document written again", wrote: true, same: true},
		{name: "a document that holds a moving seat's pin", wrote: true, holding: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			run := &configRun{CompanyConfigReconciler: &CompanyConfigReconciler{}, company: &crewletaiv1alpha1.Company{},
				began: time.Now().Add(-slowLook - time.Second), wrote: c.wrote, holding: c.holding,
				config: &crewletaiv1alpha1.ConfigStatus{AppliedHash: "new"}}
			if c.same {
				run.company.Status.Config.AppliedHash = "new"
			}
			want := driftCheckInterval
			if c.soon {
				want = engineRetryInterval
			}
			if got := run.engineRetry(engine.ErrOutOfTime); run.slow() == c.soon || got != want {
				t.Errorf("slow() = %t and the engine is asked again in %s; want %t and %s", run.slow(), got, !c.soon, want)
			}
		})
	}
}

// TestAWriteWhoseRecordIsLostIsNotSaidToRun fails the save behind a write at the
// API server, in a slow look: nothing says that the engine runs the document,
// which no look has seen, and the next look, which comes soon, does.
//
// Mutation: leave ConfigApplied and the parts as the write had them, or wait
// after it, and this fails.
func TestAWriteWhoseRecordIsLostIsNotSaidToRun(t *testing.T) {
	t.Parallel()
	e := enginetest.Start(t)
	r, cluster, req := slowCompany(t, &enginesAt{at: e, url: e.URL, http: engine.NewHTTPClient()})
	r.slowAfter = time.Nanosecond
	refusing := &noSecret{Client: cluster, refuse: func() bool { return len(e.Revisions(t)) > 0 }}
	r.Client = refusing
	if _, err := r.Reconcile(t.Context(), req); err == nil || len(e.Revisions(t)) != 1 {
		t.Fatalf("Reconcile() = %v with %d revisions; want the document written, and the API server's error for a retry",
			err, len(e.Revisions(t)))
	}
	company := &crewletaiv1alpha1.Company{}
	if err := cluster.Get(t.Context(), req.NamespacedName, company); err != nil {
		t.Fatal(err)
	}
	if c := meta.FindStatusCondition(company.Status.Conditions, crewletaiv1alpha1.ConditionConfigApplied); c != nil {
		t.Errorf("ConfigApplied is %s %s: %q; want none before a look saw it applied", c.Status, c.Reason, c.Message)
	}
	if seat := seatApplied(t, cluster, req.Namespace); seat != nil {
		t.Errorf("the Seat's Applied is %+v, want none", seat)
	}
	refusing.refuse = func() bool { return false }
	r.slowAfter = time.Hour
	for range 20 {
		if _, err := r.Reconcile(t.Context(), req); err != nil {
			t.Fatal(err)
		}
		if configAppliedNow(t, cluster, req.NamespacedName).Status == metav1.ConditionTrue {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Error("ConfigApplied is not True in the looks after")
}

// TestAChangeTheStatusDoesNotHoldIsNotFollowedSoon: by the hash in status the
// next look knows a change it has followed already.
//
// Mutation: go by what the look wrote alone, and this fails.
func TestAChangeTheStatusDoesNotHoldIsNotFollowedSoon(t *testing.T) {
	t.Parallel()
	e := enginetest.Start(t)
	r, cluster, req := slowCompany(t, &enginesAt{at: e, url: e.URL, http: engine.NewHTTPClient()})
	r.slowAfter = time.Nanosecond
	r.Client = &noStatus{Client: cluster, refuse: func() bool { return len(e.Revisions(t)) > 0 }}
	result, err := r.Reconcile(t.Context(), req)
	if err != nil || result.RequeueAfter != driftCheckInterval || len(e.Revisions(t)) != 1 {
		t.Errorf("Reconcile() = %+v, %v with %d revisions; want the document written, and the next look in %s", result, err,
			len(e.Revisions(t)), driftCheckInterval)
	}
}

// noSecret is a cluster that takes no Secret while refuse says so.
type noSecret struct {
	client.Client
	refuse func() bool
}

func (n *noSecret) Apply(ctx context.Context, obj runtime.ApplyConfiguration, opts ...client.ApplyOption) error {
	if n.refuse() {
		return apierrors.NewServiceUnavailable("the API server is not there")
	}
	return n.Client.Apply(ctx, obj, opts...)
}

// TestTheEnginesOwnActivationIsNotSomebodys rotates a value the engine's document
// reads and changes the document, and cuts the look behind the write of the
// value, which has the engine activate its document again: the next look takes
// that revision for the operator's, and not for an edit it corrects.
//
// Mutation: record nothing where the look ends there, and this fails.
func TestTheEnginesOwnActivationIsNotSomebodys(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		// answers is how many the look gets: the document, the fleet, the
		// store's listing, the value, and its revision read back.
		answers int
	}{
		{"cut before the revision is read back", 4},
		{"cut before the dry run", 5},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := enginetest.Start(t)
			front := newSlowEngine(t, e.URL)
			r, cluster, req := slowCompany(t, &enginesAt{at: e, url: front.URL, http: engine.NewHTTPClient()})
			look := func(answers int) {
				t.Helper()
				front.answers(answers)
				if _, err := r.Reconcile(t.Context(), req); err != nil {
					t.Fatal(err)
				}
			}
			settled := func() {
				t.Helper()
				for range 50 {
					look(everyRequest)
					if configAppliedNow(t, cluster, req.NamespacedName).Status == metav1.ConditionTrue {
						return
					}
					time.Sleep(100 * time.Millisecond)
				}
				t.Fatalf("ConfigApplied stays %+v", configAppliedNow(t, cluster, req.NamespacedName))
			}
			settled()

			key := &corev1.Secret{Namespace: req.Namespace, Name: slowCompanyKey, Data: map[string][]byte{llmKey: []byte("k2")}}
			seat := &crewletaiv1alpha1.Seat{}
			if err := cluster.Update(t.Context(), key); err != nil {
				t.Fatal(err)
			}
			if err := cluster.Get(t.Context(), types.NamespacedName{Namespace: req.Namespace, Name: seatAna}, seat); err != nil {
				t.Fatal(err)
			}
			seat.Spec.Goal = "Answer them all again."
			if err := cluster.Update(t.Context(), seat); err != nil {
				t.Fatal(err)
			}
			r.lookTimeout = 3 * time.Second
			look(c.answers)
			if seen, runs := front.requests(), len(e.Revisions(t)); !slices.Contains(seen, "PUT /secrets") || runs != 2 {
				t.Fatalf("the look sent %v and left %d revisions; want the value written and activated by the engine", seen, runs)
			}
			r.lookTimeout = 0
			settled()
			for _, event := range r.Recorder.(*eventLog).of(req.Name) {
				if strings.Contains(event, crewletaiv1alpha1.ReasonDrifted) {
					t.Errorf("the operator's own document is reported as somebody's: %s", event)
				}
			}
			if applied := configAppliedNow(t, cluster, req.NamespacedName); applied.Reason != crewletaiv1alpha1.ReasonApplied {
				t.Errorf("ConfigApplied is %s: %q, want Applied", applied.Reason, applied.Message)
			}
		})
	}
}

// TestAnActivationBehindTheWriteIsNotSomebodys cuts the look behind its write of
// the document, once the engine has activated that again for a value the look
// deleted: the next look takes the revision for the operator's.
//
// Mutation: remember only an activation before the write, and this fails.
func TestAnActivationBehindTheWriteIsNotSomebodys(t *testing.T) {
	w := newWithdrawal(t, runningRequires)
	// One more value to delete, after the registry's, at which the look is cut.
	unread := w.registry[:len(w.registry)-1] + "Z"
	w.engine.afterApply = func(e *storeEngine) { e.store[unread] = "left" }
	w.engine.afterSecretsReload = func(e *storeEngine) { e.secretsDown = true }
	_, err := w.run.converge(t.Context(), w.client)
	if err == nil || !w.run.wrote || w.engine.active().id != "r3" {
		t.Fatalf("converge() = %v with %s running; want it cut behind its write r2, activated again as r3", err, w.engine.active().id)
	}
	w.run.engineFailed(t.Context(), w.client, err)
	company := w.statusWritten()
	w.engine.secretsDown = false
	drained(w.events)
	w.again(t, company)
	// A document that differs, or whose the revision is makes no difference.
	w.run.company.Spec.Mission = "Changed since."
	if w.run.doc, err = render.Company(w.run.input()); err != nil {
		t.Fatal(err)
	}
	reconcileOnce(t, w)
	if recorded := drained(w.events); !told(recorded, "Activated") || warned(recorded, crewletaiv1alpha1.ReasonDrifted) {
		t.Errorf("events %q, want the change written, and the operator's own document not reported as somebody's", recorded)
	}
}

// askedModule is an installed module whose agents sign in with a token of their
// own.
const askedModule = `format: 1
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

// TestAPauseGoesBeforeTheCredentials pauses a Seat and writes a new value into
// the Secret it signs in to a module with, whose app then gives no answer: the
// engine asks the app before it answers the operator, so the credential takes
// all that is left of a look, and of each one after it. The pause goes through
// all the same, the engine still says how the company's email stands, asked after
// the pause, and SignedIn stays what it was.
//
// Mutation: hand over the credentials before the pauses or before the question
// about email, or ask that before the pauses, and this fails.
func TestAPauseGoesBeforeTheCredentials(t *testing.T) {
	t.Parallel()
	e := enginetest.Start(t)
	front := newSlowEngine(t, e.URL)
	var silent atomic.Bool
	var handed atomic.Int32
	front.before = func(r *http.Request) {
		if r.URL.Path != "/setup/integrations/"+signInPager+"/inputs" {
			return
		}
		handed.Add(1)
		if silent.Load() {
			// Read, or the server does not see that the sender has gone.
			_, _ = io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
		}
	}
	front.answers(everyRequest)
	r, cluster, req := slowCompany(t, &enginesAt{at: e, url: front.URL, http: engine.NewHTTPClient()})

	company, seat := &crewletaiv1alpha1.Company{}, &crewletaiv1alpha1.Seat{}
	ana := types.NamespacedName{Namespace: req.Namespace, Name: seatAna}
	get := func(key types.NamespacedName, obj client.Object) {
		t.Helper()
		if err := cluster.Get(t.Context(), key, obj); err != nil {
			t.Fatal(err)
		}
	}
	get(req.NamespacedName, company)
	get(ana, seat)
	// Email switched off is email the engine is asked about.
	class := &crewletaiv1alpha1.EngineClass{}
	get(types.NamespacedName{Name: company.Spec.EngineClassName}, class)
	class.Spec.Email = &crewletaiv1alpha1.EmailSettings{}
	company.Spec.Email.Enabled = new(false)
	company.Spec.Modules = []crewletaiv1alpha1.CompanyModule{{Name: signInPager, Version: "0.1.0", Digest: e.AddModule(t, []byte(askedModule), nil)}}
	seat.Spec.Integrations.Modules = []crewletaiv1alpha1.ModuleSeatIntegration{{Connection: signInPager, Enabled: new(true),
		Settings: []crewletaiv1alpha1.ModuleSetting{{Name: signInKey, SecretKeyRef: crewletaiv1alpha1.SecretKeyReference{Name: signInSecret, Key: signInKey}}}}}
	token := &corev1.Secret{Namespace: req.Namespace, Name: signInSecret, Data: map[string][]byte{signInKey: []byte(signInValue)}}
	connection := &crewletaiv1alpha1.Integration{Namespace: req.Namespace, Name: signInPager, Generation: 1, Spec: crewletaiv1alpha1.IntegrationSpec{
		CompanyRef: crewletaiv1alpha1.CompanyReference{Name: req.Name}, Module: crewletaiv1alpha1.ModuleIntegration{Name: signInPager}}}
	for _, err := range []error{cluster.Update(t.Context(), class), cluster.Update(t.Context(), company), cluster.Update(t.Context(), seat),
		cluster.Create(t.Context(), token), cluster.Create(t.Context(), connection)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	company.Status.Engine.Image = emailEngine
	if err := cluster.Status().Update(t.Context(), company); err != nil {
		t.Fatal(err)
	}
	look := func() {
		t.Helper()
		if _, err := r.Reconcile(t.Context(), req); err != nil {
			t.Fatal(err)
		}
		get(ana, seat)
		get(req.NamespacedName, company)
	}
	emailSaid := func() bool {
		c := meta.FindStatusCondition(company.Status.Conditions, crewletaiv1alpha1.ConditionEmailOn)
		return c != nil && c.Status == metav1.ConditionFalse
	}
	condition := func(kind string) metav1.ConditionStatus {
		if c := meta.FindStatusCondition(seat.Status.Conditions, kind); c != nil {
			return c.Status
		}
		return ""
	}
	// Until a look has nothing left to do: the engine activates its document
	// again for the credential it took.
	settled := func() bool {
		asked := handed.Load()
		look()
		return handed.Load() == asked && condition(crewletaiv1alpha1.ConditionSignedIn) == metav1.ConditionTrue && emailSaid() &&
			configAppliedNow(t, cluster, req.NamespacedName).Status == metav1.ConditionTrue
	}
	for i := 0; !settled(); i++ {
		if i == 50 {
			t.Fatalf("the Seat's conditions stay %+v, and the Company's %+v; want it signed in", seat.Status.Conditions,
				company.Status.Conditions)
		}
		time.Sleep(100 * time.Millisecond)
	}
	before := *meta.FindStatusCondition(seat.Status.Conditions, crewletaiv1alpha1.ConditionSignedIn)

	seat.Spec.Paused = new(true)
	token.Data[signInKey] = []byte("pager-token-2")
	for _, err := range []error{cluster.Update(t.Context(), seat), cluster.Update(t.Context(), token)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	silent.Store(true)
	handed.Store(0)
	r.lookTimeout, r.slowAfter = 5*time.Second, 4*time.Second
	for i := range 2 {
		front.answers(everyRequest)
		look()
		if int(handed.Load()) != i+1 {
			t.Fatalf("after look %d the credential was handed over %d times; want once in each, or the test proves nothing", i, handed.Load())
		}
		if condition(crewletaiv1alpha1.ConditionPaused) != metav1.ConditionTrue {
			t.Errorf("after look %d the Seat's Paused is %+v, want True", i,
				meta.FindStatusCondition(seat.Status.Conditions, crewletaiv1alpha1.ConditionPaused))
		}
		if !emailSaid() {
			t.Errorf("after look %d the Company's conditions are %+v, want EmailOn as the engine says it", i, company.Status.Conditions)
		}
		sent := front.requests()
		if pause := slices.Index(sent, "POST "+engine.OperatorMCPPath); i == 0 && (pause < 0 || pause > slices.Index(sent, "GET /email/status")) {
			t.Errorf("the look that pauses the Seat sent %v, want the pause before the question about email", sent)
		}
		if now := meta.FindStatusCondition(seat.Status.Conditions, crewletaiv1alpha1.ConditionSignedIn); now == nil || *now != before {
			t.Errorf("after look %d the Seat's SignedIn is %+v, want what it was, %+v", i, now, before)
		}
	}
}

// TestTheLookAfterASlowOneWaits holds the next look to the resync interval once
// a look took longer than slowLook, and the status to saying so: an engine that
// answers nothing takes each request's own time, and the look can end before
// its own is over.
//
// Mutation: decide the wait only for a look whose time ran out, or before
// everything that shortens it, and this fails.
func TestTheLookAfterASlowOneWaits(t *testing.T) {
	for _, c := range []struct {
		name      string
		slowAfter time.Duration
		next      time.Duration
	}{
		{"a slow look", 50 * time.Millisecond, driftCheckInterval},
		{"a quick one", time.Hour, engineRetryInterval},
	} {
		t.Run(c.name, func(t *testing.T) {
			held := newSlowEngine(t, "")
			impatient := engine.NewHTTPClient()
			impatient.Timeout = 100 * time.Millisecond
			r, cluster, req := slowCompany(t, &enginesAt{at: &enginetest.Engine{}, url: held.URL, http: impatient})
			r.slowAfter = c.slowAfter
			result, err := r.Reconcile(t.Context(), req)
			if err != nil || result.RequeueAfter != c.next {
				t.Errorf("Reconcile() = %+v, %v; want the next look in %s", result, err, c.next)
			}
			applied := configAppliedNow(t, cluster, req.NamespacedName)
			if !strings.Contains(applied.Message, "it tries again in "+c.next.String()+":") {
				t.Errorf("ConfigApplied says %q, want it to say the next look comes in %s", applied.Message, c.next)
			}
		})
	}
}

// TestEveryClientOfALookIsOverWithIt holds the requests that the document takes
// no part in to the look's time as well: those of the operate routes, and those
// for the seats' pauses where the document does not get as far as the engine.
//
// Mutation: leave either client without the look's end, and this fails.
func TestEveryClientOfALookIsOverWithIt(t *testing.T) {
	t.Parallel()
	held := newSlowEngine(t, "")
	r, cluster, req := slowCompany(t, &enginesAt{at: &enginetest.Engine{}, url: held.URL, http: engine.NewHTTPClient()})
	r.lookTimeout = 300 * time.Millisecond

	run := &configRun{CompanyConfigReconciler: r, company: &crewletaiv1alpha1.Company{}, began: time.Now()}
	op, err := run.operate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := op.Limits(t.Context()); !errors.Is(err, engine.ErrOutOfTime) {
		t.Errorf("the limits record's read = %v, want ErrOutOfTime", err)
	}

	key := &corev1.Secret{Namespace: req.Namespace, Name: slowCompanyKey}
	if err := cluster.Delete(t.Context(), key); err != nil {
		t.Fatal(err)
	}
	asked, began := len(held.requests()), time.Now()
	if _, err := r.Reconcile(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); len(held.requests()) == asked || took > engine.DefaultTimeout/2 {
		t.Errorf("a look at a company whose Secret is missing took %s over %v, want its pauses asked for and over in %s",
			took, held.requests()[asked:], r.lookTimeout)
	}
}

// TestAnUnconfirmedWriteNamesTheNextLook: a write that the engine could not
// confirm is answered before the look turns out slow, and what it says of the
// next look follows.
//
// Mutation: say the wait as it was then, and this fails.
func TestAnUnconfirmedWriteNamesTheNextLook(t *testing.T) {
	run := &configRun{CompanyConfigReconciler: &CompanyConfigReconciler{}, company: &crewletaiv1alpha1.Company{}, began: time.Now()}
	run.unconfirmed("r2", writeAttempt{}, io.ErrUnexpectedEOF)
	run.restateWaits()
	if got := run.configApplied.Message; !strings.Contains(got, "again, in 5m0s: ") {
		t.Errorf("ConfigApplied says %q, want it to say the next look comes in %s", got, driftCheckInterval)
	}
}

// TestASlowLookThatTheAPIServerFailsWaitsToo: an error is retried at once, and
// a slow engine would be asked again as often.
//
// Mutation: return the error of a slow look, and this fails.
func TestASlowLookThatTheAPIServerFailsWaitsToo(t *testing.T) {
	held := newSlowEngine(t, "")
	impatient := engine.NewHTTPClient()
	impatient.Timeout = 100 * time.Millisecond
	r, cluster, req := slowCompany(t, &enginesAt{at: &enginetest.Engine{}, url: held.URL, http: impatient})
	r.slowAfter = 50 * time.Millisecond
	r.Client = &noStatus{Client: cluster, refuse: func() bool { return true }}
	if result, err := r.Reconcile(t.Context(), req); err != nil || result.RequeueAfter != driftCheckInterval {
		t.Errorf("Reconcile() = %+v, %v; want the next look in %s", result, err, driftCheckInterval)
	}
	r.slowAfter = time.Hour
	if _, err := r.Reconcile(t.Context(), req); err == nil {
		t.Error("Reconcile() hid the API server's error after a quick look")
	}
}

// noStatus is a cluster that takes no status while refuse says so.
type noStatus struct {
	client.Client
	refuse func() bool
}

func (n *noStatus) Status() client.SubResourceWriter {
	if n.refuse() {
		return refusedStatus{n.Client.Status()}
	}
	return n.Client.Status()
}

type refusedStatus struct{ client.SubResourceWriter }

func (refusedStatus) Patch(context.Context, client.Object, client.Patch, ...client.SubResourcePatchOption) error {
	return io.ErrUnexpectedEOF
}

// companyWorkers apply every company's document, so the specs run them in a
// manager, as cmd/main.go does, and have as many engines that do not answer: the
// next company waits for what a look at one of them takes. Beside one engine
// fewer, a worker is left for it, and the limit of a look has nothing to show.
var _ = Describe("Company config beside engines that do not answer", Ordered, func() {
	const lookTime = 10 * time.Second
	var (
		namespace string
		class     *crewletaiv1alpha1.EngineClass
		engines   = &besideEngines{at: map[string]*enginesAt{}}
	)

	BeforeAll(func() {
		ns := &corev1.Namespace{GenerateName: "slow-"}
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
		namespace = ns.Name
		Expect(client.IgnoreAlreadyExists(k8sClient.Create(ctx, &corev1.Namespace{Name: operatorNamespace}))).To(Succeed())
		_, class = sampleParts(namespace)
		class.Name, class.Annotations = namespace, nil
		Expect(k8sClient.Create(ctx, class)).To(Succeed())
		DeferCleanup(func() { Expect(k8sClient.Delete(ctx, class)).To(Succeed()) })

		mgr, err := ctrl.NewManager(cfg, ctrl.Options{
			Scheme:                 scheme.Scheme,
			Metrics:                metricsserver.Options{BindAddress: "0"},
			HealthProbeBindAddress: "0",
			Cache: func() cache.Options {
				opts := CacheOptions()
				opts.DefaultNamespaces = map[string]cache.Config{namespace: {}, operatorNamespace: {}}
				return opts
			}(),
			// The other specs register a controller of the same name in a
			// manager of their own.
			Controller: config.Controller{SkipNameValidation: new(true)},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect((&CompanyConfigReconciler{
			Client:      mgr.GetClient(),
			APIReader:   mgr.GetAPIReader(),
			Engines:     engines,
			Recorder:    &eventLog{},
			lookTimeout: lookTime,
			slowAfter:   lookTime / 2,
		}).SetupWithManager(mgr)).To(Succeed())
		managerCtx, stop := context.WithCancel(ctx)
		done := make(chan error)
		go func() {
			defer GinkgoRecover()
			done <- mgr.Start(managerCtx)
		}()
		DeferCleanup(func() {
			stop()
			Expect(<-done).To(Succeed())
		})
	})

	It("applies another company's change within the time of one look, and the next ones at once", func() {
		company := func(name string) (*crewletaiv1alpha1.Company, *slowEngine, *enginetest.Engine) {
			GinkgoHelper()
			e := enginetest.Start(GinkgoT())
			front := newSlowEngine(GinkgoT(), e.URL)
			front.answers(everyRequest)
			engines.set(name, &enginesAt{at: e, url: front.URL, http: engine.NewHTTPClient()})
			c := &crewletaiv1alpha1.Company{Namespace: namespace, Name: name, Spec: crewletaiv1alpha1.CompanySpec{
				CompanyName: "Acme " + name, EngineClassName: class.Name}}
			Expect(k8sClient.Create(ctx, c)).To(Succeed())
			Expect(k8sClient.Create(ctx, &corev1.Secret{Namespace: namespace, Name: name + "-llm",
				StringData: map[string]string{llmKey: "k1"}})).To(Succeed())
			Expect(k8sClient.Create(ctx, &crewletaiv1alpha1.LLMProvider{Namespace: namespace, Name: name + "-llm",
				Spec: crewletaiv1alpha1.LLMProviderSpec{
					CompanyRef: crewletaiv1alpha1.CompanyReference{Name: name},
					LLMProviderSettings: crewletaiv1alpha1.LLMProviderSettings{
						Harness: crewletaiv1alpha1.HarnessClaudeCode, Model: harnessModel},
					Auth: crewletaiv1alpha1.HarnessAuth{Mode: crewletaiv1alpha1.HarnessAuthAPIKey,
						APIKeySecretRef: crewletaiv1alpha1.SecretKeyReference{Name: name + "-llm", Key: llmKey}},
				}})).To(Succeed())
			newSeat(namespace, name, "ana")
			updateStatusLive(&crewletaiv1alpha1.Company{Namespace: namespace, Name: name}, func(c *crewletaiv1alpha1.Company) {
				for _, k := range []metav1.Condition{
					{Type: crewletaiv1alpha1.ConditionAccepted, Status: metav1.ConditionTrue, Reason: crewletaiv1alpha1.ReasonValid},
					{Type: crewletaiv1alpha1.ConditionRuntimeReady, Status: metav1.ConditionFalse, Reason: crewletaiv1alpha1.ReasonPodsNotReady},
				} {
					k.ObservedGeneration = c.Generation
					meta.SetStatusCondition(&c.Status.Conditions, k)
				}
			})
			return c, front, e
		}
		change := func(company, goal string) {
			GinkgoHelper()
			updateLive(&crewletaiv1alpha1.Seat{Namespace: namespace, Name: company + "-ana"},
				func(s *crewletaiv1alpha1.Seat) { s.Spec.Goal = goal })
		}
		runs := func(e *enginetest.Engine, text string) func() bool {
			return func() bool {
				active, err := e.Client().ActiveConfig(ctx)
				return err == nil && strings.Contains(string(active.Document), text)
			}
		}
		configApplied := func(c *crewletaiv1alpha1.Company) func(Gomega) metav1.Condition {
			return func(g Gomega) metav1.Condition {
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), c)).To(Succeed())
				applied := meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionConfigApplied)
				g.Expect(applied).NotTo(BeNil())
				return *applied
			}
		}
		normal, _, well := company("normal")
		Eventually(configApplied(normal)).WithTimeout(time.Minute).Should(HaveField("Status", metav1.ConditionTrue))
		hung := make([]*crewletaiv1alpha1.Company, 0, companyWorkers)
		held := make([]*slowEngine, 0, companyWorkers)
		for i := range companyWorkers {
			c, front, _ := company("hung-" + strconv.Itoa(i))
			hung, held = append(hung, c), append(held, front)
			Eventually(configApplied(c)).WithTimeout(time.Minute).Should(HaveField("Status", metav1.ConditionTrue))
		}
		asked := func() int {
			requests := 0
			for _, front := range held {
				requests += len(front.requests())
			}
			return requests
		}

		By("looking at the engines that do not answer")
		for i, c := range hung {
			held[i].answers(0)
			change(c.Name, "Held by its engine.")
		}
		for _, front := range held {
			Eventually(front.requests).WithTimeout(time.Minute).ShouldNot(BeEmpty())
		}
		change("normal", "Changed meanwhile.")
		Eventually(runs(well, "Changed meanwhile.")).WithTimeout(3 * lookTime).Should(BeTrue())
		for _, c := range hung {
			Eventually(configApplied(c)).WithTimeout(2 * lookTime).Should(And(
				HaveField("Status", metav1.ConditionFalse),
				HaveField("Message", ContainSubstring("within 10s, the longest one look takes")),
				HaveField("Message", ContainSubstring("looks again in 5m0s"))))
		}

		By("not looking at them again for the changes after that")
		before := asked()
		change("normal", "Changed again.")
		Eventually(runs(well, "Changed again.")).WithTimeout(3 * lookTime).Should(BeTrue())
		// Past the interval an engine that failed quickly is asked again at.
		Consistently(asked).WithTimeout(engineRetryInterval + 2*time.Second).WithPolling(time.Second).Should(Equal(before))

		By("looking at once when an object of a company changes")
		held[0].answers(everyRequest)
		change(hung[0].Name, "Answering again.")
		Eventually(configApplied(hung[0])).WithTimeout(time.Minute).Should(HaveField("Status", metav1.ConditionTrue))
	})
})

// besideEngines resolves each Company to an engine of its own, by name.
type besideEngines struct {
	mu sync.Mutex
	at map[string]*enginesAt
}

func (b *besideEngines) set(company string, engines *enginesAt) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.at[company] = engines
}

func (b *besideEngines) of(company string) *enginesAt {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.at[company]
}

func (b *besideEngines) Engine(ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass) (*engine.Client, error) {
	return b.of(c.Name).Engine(ctx, c, class)
}

func (b *besideEngines) Operate(ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass) (*engine.Client, error) {
	return b.of(c.Name).Operate(ctx, c, class)
}
