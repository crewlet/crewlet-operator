package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
)

// othersNotice is another writer's notice, with a member this operator does
// not know, which a write must keep as it is.
// limitsVersion is the limits record's member that carries its version.
const limitsVersion = "version"

const othersNotice = `{"id":"maint-2026-12-09","kind":"maintenance","severity":"info",` +
	`"title":"Maintenance on Wednesday","ends_at":"2026-12-09T23:00:00Z","link":"https://example.com/status"}`

// limitsEngine is an engine's operate routes as far as the boxes notice
// reaches them: its capabilities, announcing operate.notices unless
// noNotices, and its limits record, kept as the engine keeps it: a write at a
// version not the current one is refused stale_version, and members a write
// leaves out keep what the record holds. race is how many of the operator's
// next writes another writer's write lands just before.
type limitsEngine struct {
	mu        sync.Mutex
	noNotices bool
	race      int

	maxPeople, maxSeats, maxStorage json.RawMessage
	notices                         []json.RawMessage
	version                         uint64

	reads, writes, refused int
	// named are the members each write named.
	named [][]string
}

func newLimitsEngine(t *testing.T) (*limitsEngine, *operateAt) {
	t.Helper()
	e := &limitsEngine{maxPeople: json.RawMessage(`25`), maxSeats: json.RawMessage(`null`),
		maxStorage: json.RawMessage(`1073741824`), notices: []json.RawMessage{json.RawMessage(othersNotice)}, version: 4}
	server := httptest.NewServer(e)
	t.Cleanup(server.Close)
	return e, &operateAt{url: server.URL}
}

func (e *limitsEngine) record() map[string]any {
	return map[string]any{"max_people": e.maxPeople, "max_agent_seats": e.maxSeats,
		"max_storage_bytes": e.maxStorage, "storage_counts_backups": true, "notices": e.notices,
		limitsVersion: e.version, "set_at": "2026-12-05T09:00:00Z"}
}

func (e *limitsEngine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	route := r.Method + " " + r.URL.Path
	switch route {
	case "GET /operate/capabilities":
		features := ""
		if !e.noNotices {
			features = `"` + engine.FeatureNotices + `"`
		}
		_, _ = fmt.Fprintf(w, `{"schema":1,"version":"v0.9.0","operate":["v1"],"features":[%s]}`, features)
	case "GET /operate/v1/limits":
		e.reads++
		_ = json.NewEncoder(w).Encode(e.record())
	case "PUT /operate/v1/limits":
		var asked map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&asked); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, `{"error":"invalid","detail":%q}`, err.Error())
			return
		}
		names := make([]string, 0, len(asked))
		for name := range asked {
			names = append(names, name)
		}
		slices.Sort(names)
		e.named = append(e.named, names)
		if e.race > 0 {
			e.race--
			e.version++
			e.notices = append(e.notices, json.RawMessage(fmt.Sprintf(
				`{"id":"raced-%d","kind":"general","severity":"info","title":"Raced"}`, e.version)))
		}
		var version uint64
		if err := json.Unmarshal(asked[limitsVersion], &version); err != nil || version != e.version {
			e.refused++
			w.WriteHeader(http.StatusConflict)
			_, _ = fmt.Fprintf(w, `{"error":"stale_version","message":"stale","version":%d}`, e.version)
			return
		}
		e.maxPeople, e.maxSeats = asked["max_people"], asked["max_agent_seats"]
		if storage, ok := asked["max_storage_bytes"]; ok {
			e.maxStorage = storage
		}
		if raw, ok := asked["notices"]; ok {
			e.notices = nil
			if err := json.Unmarshal(raw, &e.notices); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
		}
		e.version++
		e.writes++
		_ = json.NewEncoder(w).Encode(e.record())
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprint(w, `{"error":"no_route"}`)
	}
}

// held is the record's notices by id, verbatim, and its people and seat
// limits.
func (e *limitsEngine) held() (notices map[string]string, people, seats string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	notices = map[string]string{}
	for _, raw := range e.notices {
		var n struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(raw, &n)
		notices[n.ID] = string(raw)
	}
	return notices, string(e.maxPeople), string(e.maxSeats)
}

func (e *limitsEngine) counts() (reads, writes, refused int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.reads, e.writes, e.refused
}

// firstWrite is the members the first write named.
func (e *limitsEngine) firstWrite() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.named) == 0 {
		return nil
	}
	return e.named[0]
}

// noticeClass is a class with box pods whose operate routes the operator is
// granted.
func noticeClass() *crewletaiv1alpha1.EngineClass {
	class := boxPodsClass()
	class.Spec.Operate = crewletaiv1alpha1.OperateSettings{AllowedSources: []string{testOperateSource}}
	return class
}

// withEngineRunning is c with its engine running, so its operate routes are
// reached.
func withEngineRunning(c *crewletaiv1alpha1.Company) *crewletaiv1alpha1.Company {
	c.UID = testCompanyUID
	meta.SetStatusCondition(&c.Status.Conditions, metav1.Condition{Type: crewletaiv1alpha1.ConditionRuntimeReady,
		Status: metav1.ConditionTrue, Reason: "Running"})
	return c
}

// closedLimit and openLimit are judgements of c's box limit, admitting no
// box and admitting several.
func closedLimit(c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass) *boxLimitJudgement {
	c.Spec.BoxLimit = crewletaiv1alpha1.BoxLimit{Pods: new(int64(0)), ExpiresAt: &metav1.Time{Time: boxPodsTestNow.Add(time.Hour)}}
	j := judgeBoxLimit(c, class, boxPodsTestNow)
	return &j
}

func openLimit(c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass) *boxLimitJudgement {
	c.Spec.BoxLimit = crewletaiv1alpha1.BoxLimit{Pods: new(int64(3)), ExpiresAt: &metav1.Time{Time: boxPodsTestNow.Add(time.Hour)}}
	j := judgeBoxLimit(c, class, boxPodsTestNow)
	return &j
}

// boxesOpenMessage is the message of c's BoxesOpen.
func boxesOpenMessage(c *crewletaiv1alpha1.Company) string {
	if condition := meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionBoxesOpen); condition != nil {
		return condition.Message
	}
	return ""
}

// TestTheBoxesNoticeIsWrittenWhenTheQuotaClosesAndRemovedWhenItOpens: a
// closed quota writes the operator's notice once, beside another writer's
// notice kept byte for byte, with the people and seat limits written back as
// read and the storage limit left out; a look at the same judgement writes
// nothing, read again only after boxesNoticeRecheck; the quota opening
// removes the notice alone.
//
// Mutation: write the notice on every look, drop another writer's notice or
// a member of it, write the people limit as null, or keep the notice once the
// quota opens, and this fails.
func TestTheBoxesNoticeIsWrittenWhenTheQuotaClosesAndRemovedWhenItOpens(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, engines := newLimitsEngine(t)
	clock := boxPodsTestNow
	r := &CompanyReconciler{Engines: engines, Clock: func() time.Time { return clock }}
	class := noticeClass()
	c := withEngineRunning(&crewletaiv1alpha1.Company{Namespace: boxPodsTestNamespace, Name: boxPodsTestCompany})

	j := closedLimit(c, class)
	r.recordBoxes(ctx, c, class, j)
	if !strings.Contains(boxesOpenMessage(c), "The company's members are shown why on the dashboard (notice "+
		boxesNoticeID+").") {
		t.Errorf("BoxesOpen says %q, want it to say the members are shown why", boxesOpenMessage(c))
	}
	notices, people, seats := e.held()
	if notices["maint-2026-12-09"] != othersNotice || people != "25" || seats != jsonNull {
		t.Errorf("the record holds %v, max_people %s, max_agent_seats %s; want the other writer's notice as it was "+
			"and the limits as read", notices, people, seats)
	}
	var written engine.Notice
	if err := json.Unmarshal([]byte(notices[boxesNoticeID]), &written); err != nil || !written.Same(boxesNotice(c, j)) {
		t.Errorf("the record holds the operator's notice %s (%v), want %+v", notices[boxesNoticeID], err, boxesNotice(c, j))
	}
	if named := e.firstWrite(); !slices.Equal(named, []string{"max_agent_seats", "max_people", "notices", limitsVersion}) {
		t.Errorf("the write named %v, want the people and seat limits, the notices and the version, and no "+
			"storage limit", named)
	}

	clock = clock.Add(time.Minute)
	r.recordBoxes(ctx, c, class, j)
	if reads, writes, _ := e.counts(); reads != 1 || writes != 1 {
		t.Errorf("a look at the same judgement a minute on read the record %d times and wrote it %d, want 1 and 1",
			reads, writes)
	}
	clock = clock.Add(boxesNoticeRecheck)
	r.recordBoxes(ctx, c, class, j)
	if reads, writes, _ := e.counts(); reads != 2 || writes != 1 {
		t.Errorf("a look past the recheck read the record %d times and wrote it %d, want 2 and 1", reads, writes)
	}

	r.recordBoxes(ctx, c, class, openLimit(c, class))
	notices, people, _ = e.held()
	if _, held := notices[boxesNoticeID]; held || notices["maint-2026-12-09"] != othersNotice || people != "25" {
		t.Errorf("once the quota opens the record holds %v and max_people %s; want the other writer's notice alone",
			notices, people)
	}
	if strings.Contains(boxesOpenMessage(c), "members") {
		t.Errorf("an open BoxesOpen says %q, want nothing of the members", boxesOpenMessage(c))
	}
}

// TestTheBoxesNoticeIsWrittenAgainFromAFreshReadWhenAnotherWriteLandsFirst:
// a write refused stale_version is made again from a fresh read, keeping the
// notice the other writer added; one lost boxesNoticeWrites times in a row is
// left to the next look, said on BoxesOpen.
//
// Mutation: give up on the first stale_version, or write again from the
// record as first read, and this fails.
func TestTheBoxesNoticeIsWrittenAgainFromAFreshReadWhenAnotherWriteLandsFirst(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	class := noticeClass()

	e, engines := newLimitsEngine(t)
	e.race = 1
	r := &CompanyReconciler{Engines: engines, Clock: func() time.Time { return boxPodsTestNow }}
	c := withEngineRunning(&crewletaiv1alpha1.Company{Namespace: boxPodsTestNamespace, Name: boxPodsTestCompany})
	r.recordBoxes(ctx, c, class, closedLimit(c, class))
	notices, _, _ := e.held()
	if _, _, refused := e.counts(); refused != 1 || notices[boxesNoticeID] == "" || notices["raced-5"] == "" {
		t.Errorf("after %d refusals the record holds %v; want the operator's notice beside the one that raced it",
			refused, notices)
	}

	hammered, engines := newLimitsEngine(t)
	hammered.race = boxesNoticeWrites
	r = &CompanyReconciler{Engines: engines, Clock: func() time.Time { return boxPodsTestNow }}
	c = withEngineRunning(&crewletaiv1alpha1.Company{Namespace: boxPodsTestNamespace, Name: boxPodsTestCompany})
	r.recordBoxes(ctx, c, class, closedLimit(c, class))
	notices, _, _ = hammered.held()
	if _, _, refused := hammered.counts(); refused != boxesNoticeWrites || notices[boxesNoticeID] != "" {
		t.Errorf("a record another writer changed before each of %d writes was refused %d times and holds %v",
			boxesNoticeWrites, refused, notices)
	}
	if !strings.Contains(boxesOpenMessage(c), "The company's members are not told why yet: ") {
		t.Errorf("BoxesOpen says %q, want it to say the members are not told why yet", boxesOpenMessage(c))
	}
}

// TestBoxesOpenSaysWhyTheMembersAreNotTold: a closed quota whose notice the
// operator cannot write says why on BoxesOpen, and writes nothing: a class
// that grants no operate routes, an engine not running, one that announces no
// operate.notices, and a record already holding the most notices it takes.
//
// Mutation: write past the record's six notices, or to an engine that
// announces no notices, and this fails.
func TestBoxesOpenSaysWhyTheMembersAreNotTold(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		mutate func(*limitsEngine, *crewletaiv1alpha1.EngineClass, *crewletaiv1alpha1.Company)
		says   string
	}{
		{"no operate grant", func(_ *limitsEngine, class *crewletaiv1alpha1.EngineClass, _ *crewletaiv1alpha1.Company) {
			class.Spec.Operate = crewletaiv1alpha1.OperateSettings{}
		}, "not told why: the class grants the operator no operate routes (spec.operate)."},
		{"an engine not running", func(_ *limitsEngine, _ *crewletaiv1alpha1.EngineClass, c *crewletaiv1alpha1.Company) {
			meta.RemoveStatusCondition(&c.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady)
		}, "not told why yet: the operator reaches the engine's limits record once the engine runs (RuntimeReady)."},
		{"no notices served", func(e *limitsEngine, _ *crewletaiv1alpha1.EngineClass, _ *crewletaiv1alpha1.Company) {
			e.noNotices = true
		}, "not told why: the engine announces no " + engine.FeatureNotices + " operate feature"},
		{"a full record", func(e *limitsEngine, _ *crewletaiv1alpha1.EngineClass, _ *crewletaiv1alpha1.Company) {
			for i := range engine.MaxNotices - 1 {
				e.notices = append(e.notices, json.RawMessage(fmt.Sprintf(
					`{"id":"other-%d","kind":"general","severity":"info","title":"Other"}`, i)))
			}
		}, fmt.Sprintf("not told why: the engine's limits record holds %d notices of other writers", engine.MaxNotices)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, engines := newLimitsEngine(t)
			class := noticeClass()
			c := withEngineRunning(&crewletaiv1alpha1.Company{Namespace: boxPodsTestNamespace, Name: boxPodsTestCompany})
			tc.mutate(e, class, c)
			r := &CompanyReconciler{Engines: engines, Clock: func() time.Time { return boxPodsTestNow }}
			r.recordBoxes(ctx, c, class, closedLimit(c, class))
			if !strings.Contains(boxesOpenMessage(c), "The company's members are "+tc.says) {
				t.Errorf("BoxesOpen says %q, want it to say the members are %s", boxesOpenMessage(c), tc.says)
			}
			if _, writes, _ := e.counts(); writes != 0 {
				t.Errorf("the record was written %d times, want none", writes)
			}
		})
	}
}

// TestAWithdrawalRemovesTheBoxesNotice: once the class drops box pods, the
// shape, which records the grant, stays until the operator's notice is off
// the engine's limits record, which an engine that does not run cannot be
// asked; then the notice goes, alone, and the shape with it.
//
// Mutation: remove the shape before the notice is removed, or leave the
// notice, and this fails.
func TestAWithdrawalRemovesTheBoxesNotice(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, engines := newLimitsEngine(t)
	e.notices = append(e.notices, json.RawMessage(`{"id":"`+boxesNoticeID+`","kind":"limit","severity":"warning",`+
		`"title":"Agent work that needs a box is paused"}`))
	c := &crewletaiv1alpha1.Company{Namespace: boxPodsTestNamespace, Name: boxPodsTestCompany, UID: testCompanyUID}
	shape := &corev1.ConfigMap{Namespace: c.Namespace, Name: boxShapeName}
	owner := ownerReference(c)
	shape.OwnerReferences = []metav1.OwnerReference{{APIVersion: *owner.APIVersion, Kind: *owner.Kind,
		Name: *owner.Name, UID: *owner.UID, Controller: owner.Controller}}
	cluster := fakeClient().WithObjects(shape).Build()
	r := &CompanyReconciler{Client: cluster, APIReader: cluster, Engines: engines,
		Clock: func() time.Time { return boxPodsTestNow }}
	class := noticeClass()
	class.Spec.BoxPods = crewletaiv1alpha1.BoxPodsSettings{}
	meta.SetStatusCondition(&c.Status.Conditions, metav1.Condition{Type: crewletaiv1alpha1.ConditionBoxesOpen,
		Status: metav1.ConditionFalse, Reason: crewletaiv1alpha1.ReasonLimitReached})
	shapeKept := func() bool {
		t.Helper()
		err := cluster.Get(ctx, client.ObjectKeyFromObject(shape), &corev1.ConfigMap{})
		if err != nil && !apierrors.IsNotFound(err) {
			t.Fatal(err)
		}
		return err == nil
	}

	left, err := r.withdrawBoxEngine(ctx, c, class)
	if err != nil || !strings.Contains(left.message, "Notice "+boxesNoticeID+" may still be on the record") ||
		!shapeKept() {
		t.Errorf("a withdrawal from an engine not running left %+v and %v, the shape kept %t; want it to wait "+
			"for the notice, keeping the shape", left, err, shapeKept())
	}

	withEngineRunning(c)
	left, err = r.withdrawBoxEngine(ctx, c, class)
	notices, _, _ := e.held()
	if _, held := notices[boxesNoticeID]; err != nil || left.message != "" || held || shapeKept() ||
		notices["maint-2026-12-09"] != othersNotice {
		t.Errorf("a withdrawal from a running engine left %+v, %v and the notices %v, the shape kept %t; want "+
			"the operator's notice gone, the other writer's kept, and the shape removed", left, err, notices, shapeKept())
	}
}

// TestAnEngineThatDoesNotAnswerIsNotAskedForTheNoticeAtEachLook: all requests
// of one look at the notice end together, BoxesOpen says why the members are
// not told, and the engine is asked for the same notice again only after
// boxesNoticeRecheck, or at once for another one.
//
// Mutation: leave each request its own time alone, or forget a look that took
// long and failed, and this fails.
func TestAnEngineThatDoesNotAnswerIsNotAskedForTheNoticeAtEachLook(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	held := newSlowEngine(t, "")
	class := noticeClass()
	c := withEngineRunning(&crewletaiv1alpha1.Company{Namespace: boxPodsTestNamespace, Name: boxPodsTestCompany,
		UID: testCompanyUID})
	now := boxPodsTestNow
	r := &CompanyReconciler{Engines: &operateAt{url: held.URL}, Clock: func() time.Time { return now },
		noticeTimeout: 200 * time.Millisecond, slowNotice: 100 * time.Millisecond}
	asked := func(what string, j *boxLimitJudgement, want int) {
		t.Helper()
		began := time.Now()
		r.recordBoxes(ctx, c, class, j)
		if took := time.Since(began); took > engine.DefaultTimeout/2 {
			t.Errorf("%s: the look took %s", what, took)
		}
		if got := len(held.requests()); got != want {
			t.Errorf("%s: the engine was asked %d times in all, want %d", what, got, want)
		}
	}
	closed := closedLimit(c, class)
	for _, what := range []string{"the first look", "the next look"} {
		asked(what, closed, 1)
		if !strings.Contains(boxesOpenMessage(c), "not told why yet: the engine's limits record could not be written") ||
			!strings.Contains(boxesOpenMessage(c), engine.ErrOutOfTime.Error()) {
			t.Errorf("%s: BoxesOpen says %q, want it to say why the members are not told", what, boxesOpenMessage(c))
		}
	}
	asked("another notice", openLimit(c, class), 2)
	now = now.Add(boxesNoticeRecheck)
	asked("the look after the recheck", openLimit(c, class), 3)

	quick := &CompanyReconciler{Engines: r.Engines, Clock: r.Clock, noticeTimeout: r.noticeTimeout}
	for i := range 2 {
		quick.recordBoxes(ctx, c, class, closed)
		if got := len(held.requests()); got != 4+i {
			t.Errorf("look %d that failed quickly: the engine was asked %d times in all, want %d", i, got, 4+i)
		}
	}
}
