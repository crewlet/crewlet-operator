package engine_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crewlet/crewlet-operator/internal/engine"
)

// The fake engine below answers with JSON written out as the engine writes it,
// so each test reads as the exchange it pins.

const (
	testAuth   = "test-bearer-value-0123456789"
	storedPath = "/secrets/K8S_A"
	storedName = "K8S_A"

	// unconfigured is the reason an engine with no company gives for not
	// being ready.
	unconfigured = "unconfigured"

	baseRevision = "rev-1"

	// revisionAdvanced is the code of a write or a reload that lost its race
	// to another writer.
	revisionAdvanced = "revision_advanced"

	// poolLabel and dataPool are the placement label the operator gives a
	// data pod, and its value.
	poolLabel = "crewlet.ai/pool"
	dataPool  = "data"

	// pager is a connected module's tool.
	pager = "pager"
)

// rolesOneLLM is the path of the second seat's llm, as segments.
var rolesOneLLM = []engine.Segment{{Key: "roles"}, {Index: 1, IsIndex: true}, {Key: "llm"}}

// fakeEngine is an httptest server that answers each "METHOD /path" with the
// handler registered for it and records every request it received.
type fakeEngine struct {
	t        *testing.T
	server   *httptest.Server
	mu       sync.Mutex
	handlers map[string]http.HandlerFunc
	seen     []seenRequest
}

type seenRequest struct {
	method, path, query string
	header              http.Header
	body                []byte
}

func newFakeEngine(t *testing.T) *fakeEngine {
	t.Helper()
	f := &fakeEngine{t: t, handlers: map[string]http.HandlerFunc{}}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeEngine) handle(route string, h http.HandlerFunc) { f.handlers[route] = h }

func (f *fakeEngine) serve(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		f.t.Errorf("reading the request body: %v", err)
	}
	f.mu.Lock()
	f.seen = append(f.seen, seenRequest{
		method: r.Method, path: r.URL.Path, query: r.URL.RawQuery, header: r.Header.Clone(), body: body,
	})
	f.mu.Unlock()
	h, ok := f.handlers[r.Method+" "+r.URL.Path]
	if !ok {
		answer(http.StatusNotFound, `{"error":"no_route"}`)(w, r)
		return
	}
	h(w, r)
}

// only returns the one request the fake received, failing the test otherwise.
func (f *fakeEngine) only() seenRequest {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.seen) != 1 {
		f.t.Fatalf("the engine received %d requests, want 1", len(f.seen))
	}
	return f.seen[0]
}

func (f *fakeEngine) requests() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.seen)
}

func (f *fakeEngine) client() *engine.Client { return engine.New(f.server.URL+"/", testAuth) }

// answer writes body, JSON, with status.
func answer(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

// answerAfter writes body, JSON, with status and a Retry-After of seconds:
// a 503 the engine writes where a wait clears what it met. The engine words a
// 503 by that header (httpjson.UnavailableWith), so a double that leaves it
// off answers with a message the engine never writes beside that body.
func answerAfter(status int, seconds, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", seconds)
		answer(status, body)(w, r)
	}
}

// page writes body as a proxy in front of the engine would: not JSON.
func page(status int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, "<html>bad gateway</html>")
	}
}

func apply(f *fakeEngine, req engine.ApplyRequest) (engine.ApplyResult, error) {
	return f.client().ApplyConfig(context.Background(), req)
}

// write is an ApplyRequest whose content no test here looks at.
var write = engine.ApplyRequest{Document: []byte("name: x\n"), Summary: "s"}

// TestEveryRequestCarriesTheBearerToken pins the one credential the engine's
// guard reads: without it every /config, /secrets and /integrations call is a
// 401.
func TestEveryRequestCarriesTheBearerToken(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("GET /secrets", answer(http.StatusOK, `{"secrets":[]}`))
	if _, err := f.client().ListSecrets(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.only().header.Get("Authorization"); got != "Bearer "+testAuth {
		t.Fatalf("Authorization = %q, want the bearer token", got)
	}
}

func TestReady(t *testing.T) {
	cases := []struct {
		name       string
		handler    http.HandlerFunc
		wantReason string // empty: ready, or not an engine's not-ready answer
		wantStatus int    // for an answer that is neither
	}{
		{name: "ready", handler: answer(http.StatusOK, `{"ready":true}`)},
		{
			name:       "unconfigured",
			handler:    answer(http.StatusServiceUnavailable, `{"ready":false,"reason":"unconfigured"}`),
			wantReason: unconfigured,
		},
		{
			name:       "draining",
			handler:    answer(http.StatusServiceUnavailable, `{"ready":false,"reason":"draining"}`),
			wantReason: "draining",
		},
		{
			name: "starting",
			handler: answer(http.StatusServiceUnavailable,
				`{"ready":false,"configured":false,"draining":false,"posture":"","reason":"starting"}`),
			wantReason: "starting",
		},
		{name: "a proxy's 502", handler: page(http.StatusBadGateway), wantStatus: http.StatusBadGateway},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeEngine(t)
			f.handle("GET /ready", tc.handler)
			err := f.client().Ready(context.Background())
			switch {
			case tc.wantReason == "" && tc.wantStatus == 0:
				if err != nil {
					t.Fatalf("Ready() = %v, want nil", err)
				}
			case tc.wantReason != "":
				var notReady *engine.NotReadyError
				if !errors.Is(err, engine.ErrNotReady) || !errors.As(err, &notReady) || notReady.Reason != tc.wantReason {
					t.Fatalf("Ready() = %v, want ErrNotReady with reason %q", err, tc.wantReason)
				}
			default:
				var apiErr *engine.APIError
				if errors.Is(err, engine.ErrNotReady) || !errors.As(err, &apiErr) || apiErr.StatusCode != tc.wantStatus {
					t.Fatalf("Ready() = %v, want an *APIError with status %d that is not ErrNotReady", err, tc.wantStatus)
				}
			}
		})
	}
}

// TestReadyUnreachableIsNotNotReady keeps "not up" apart from "up and not
// taking work": a caller waits out the second and reports the first.
func TestReadyUnreachableIsNotNotReady(t *testing.T) {
	f := newFakeEngine(t)
	url := f.server.URL
	f.server.Close()
	err := engine.New(url, testAuth).Ready(context.Background())
	if err == nil || errors.Is(err, engine.ErrNotReady) {
		t.Fatalf("Ready() against a closed server = %v, want a transport error that is not ErrNotReady", err)
	}
}

// TestActiveConfig reads the fleet's document and its revision with one
// request, GET /config alone.
func TestActiveConfig(t *testing.T) {
	f := newFakeEngine(t)
	document := "name: Acme\nproviders:\n  llm: {}\n"
	f.handle("GET /config", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("format") != "yaml" {
			t.Errorf("GET /config?%s, want format=yaml", r.URL.RawQuery)
		}
		w.Header().Set("ETag", `"rev-7"`)
		w.Header().Set("Content-Type", "application/yaml")
		_, _ = io.WriteString(w, document)
	})
	got, err := f.client().ActiveConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.RevisionID != "rev-7" || string(got.Document) != document {
		t.Fatalf("ActiveConfig() = {%q, %q}, want {rev-7, the document}", got.RevisionID, got.Document)
	}
	if seen := f.only(); seen.method != http.MethodGet || seen.path != "/config" {
		t.Fatalf("ActiveConfig() sent %s %s, want GET /config alone", seen.method, seen.path)
	}
}

func TestActiveConfigBeforeTheFirstApply(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("GET /config", answer(http.StatusNotFound, `{"error":"no_active_revision"}`))
	_, err := f.client().ActiveConfig(context.Background())
	if !errors.Is(err, engine.ErrNoActiveRevision) {
		t.Fatalf("ActiveConfig() = %v, want ErrNoActiveRevision", err)
	}
}

func TestActiveConfigWithoutAnETagIsAnError(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("GET /config", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "name: x\n") })
	if _, err := f.client().ActiveConfig(context.Background()); err == nil || !strings.Contains(err.Error(), "ETag") {
		t.Fatalf("ActiveConfig() = %v, want an error naming the missing ETag", err)
	}
}

func TestApplyConfigSendsTheDocumentAndItsPreconditions(t *testing.T) {
	cases := []struct {
		name            string
		ifMatch         string
		createOnly      bool
		wantIfMatch     string
		wantIfNoneMatch string
	}{
		{name: "unconditional"},
		{name: "if-match", ifMatch: baseRevision, wantIfMatch: `"` + baseRevision + `"`},
		{name: "create-only", createOnly: true, wantIfNoneMatch: "*"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeEngine(t)
			f.handle("PUT /config", answer(http.StatusCreated, `{
				"revision_id": "rev-2", "epoch": 3, "derived": {"seats": [], "units": null},
				"warnings": [{"kind": "dangling_reference", "path": "roles[0].manages[0]",
					"message": "seat \"CEO\" manages \"Ghost\""}]}`))
			req := write
			req.IfMatch, req.CreateOnly = tc.ifMatch, tc.createOnly
			got, err := apply(f, req)
			if err != nil {
				t.Fatal(err)
			}
			if got.RevisionID != "rev-2" || got.Epoch != 3 || !slices.Equal(got.Warnings, []string{`seat "CEO" manages "Ghost"`}) {
				t.Fatalf("ApplyConfig() = %+v, want rev-2 at epoch 3 with the warning's message", got)
			}
			sent := f.only()
			if !bytes.Equal(sent.body, write.Document) {
				t.Errorf("body = %q, want the document unchanged", sent.body)
			}
			if sent.query != "" {
				t.Errorf("query = %q, want none on a write", sent.query)
			}
			for header, want := range map[string]string{
				"X-Summary":     write.Summary,
				"Content-Type":  "application/yaml",
				"If-Match":      tc.wantIfMatch,
				"If-None-Match": tc.wantIfNoneMatch,
			} {
				if got := sent.header.Get(header); got != want {
					t.Errorf("%s = %q, want %q", header, got, want)
				}
			}
		})
	}
}

func TestApplyConfigDryRun(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("PUT /config", answer(http.StatusOK, `{"valid":true,"base_revision_id":"rev-1","warnings":[]}`))
	got, err := apply(f, engine.ApplyRequest{Document: write.Document, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if got.RevisionID != "" || got.BaseRevisionID != baseRevision || got.Warnings == nil {
		t.Fatalf("ApplyConfig(dry run) = %+v, want no revision, base rev-1 and an empty, non-nil warning list", got)
	}
	if q := f.only().query; q != "dry_run=true" {
		t.Fatalf("query = %q, want dry_run=true", q)
	}
}

func TestApplyConfigRefusesIfMatchWithCreateOnly(t *testing.T) {
	f := newFakeEngine(t)
	req := write
	req.IfMatch, req.CreateOnly = baseRevision, true
	if _, err := apply(f, req); err == nil {
		t.Fatal("ApplyConfig() with IfMatch and CreateOnly succeeded, want an error")
	}
	if n := f.requests(); n != 0 {
		t.Fatalf("the engine received %d requests, want none for a request the client refuses", n)
	}
}

// TestApplyConfigValidationErrorLocatesEveryProblem pins what attribution
// needs: each problem's path, its segments with indexes as numbers, and the
// seat or unit it is about.
func TestApplyConfigValidationErrorLocatesEveryProblem(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("PUT /config", answer(http.StatusBadRequest, `{
		"error": "validation_error",
		"detail": "roles[1].llm: value not in the allowed set\nunits[0].lead: missing",
		"hint": "the WHOLE document a write produces is validated",
		"problems": [
			{"path": "roles[1].llm", "segments": ["roles", 1, "llm"], "kind": "unknown_value",
			 "message": "roles[1].llm: value not in the allowed set", "seat": "bob"},
			{"path": "units[0].lead", "segments": ["units", 0, "lead"], "kind": "missing",
			 "message": "units[0].lead: missing", "unit": "Platform", "line": 12}
		],
		"derived": {"seats": [], "units": []}}`))
	_, err := apply(f, engine.ApplyRequest{Document: write.Document, DryRun: true})
	var invalid *engine.ValidationError
	if !errors.As(err, &invalid) {
		t.Fatalf("ApplyConfig() = %v, want a *ValidationError", err)
	}
	if invalid.Code != "validation_error" || len(invalid.Problems) != 2 {
		t.Fatalf("ValidationError = %+v, want validation_error with 2 problems", invalid)
	}
	first, second := invalid.Problems[0], invalid.Problems[1]
	if first.Path != "roles[1].llm" || !slices.Equal(first.Segments, rolesOneLLM) || first.Seat != "bob" ||
		first.Kind != "unknown_value" {
		t.Errorf("first problem = %+v", first)
	}
	if second.Unit != "Platform" || second.Line != 12 {
		t.Errorf("second problem = %+v, want unit Platform at line 12", second)
	}
	for _, p := range invalid.Problems {
		if !strings.Contains(err.Error(), p.Message) {
			t.Errorf("error %q does not name problem %q", err, p.Message)
		}
	}
}

// TestUnlocatedDocumentRefusalIsStillAValidationError keeps a refusal without
// problems attributable to the document as a whole rather than lost.
func TestUnlocatedDocumentRefusalIsStillAValidationError(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("PUT /config", answer(http.StatusBadRequest, `{"error":"invalid_body","detail":"not yaml"}`))
	_, err := apply(f, write)
	var invalid *engine.ValidationError
	if !errors.As(err, &invalid) || len(invalid.Problems) != 1 || invalid.Problems[0].Path != "" ||
		invalid.Problems[0].Message != "not yaml" {
		t.Fatalf("ApplyConfig() = %#v, want one unlocated problem carrying the detail", err)
	}
}

// documentTooLarge is the engine's refusal of a config write whose document,
// sealed as the activation's body that carries it to every node, is past what
// one value of its coordination store holds, as crewlet's configapi words it
// (refuseApply, DocumentTooLargeError) and its httpjson.Envelope sends it: the
// code's own sentence, the hint ended as a sentence (httpjson.Sentence), and
// the three sizes beside them.
// bodyTooLarge is its answer to a body past what a route reads of one request,
// which names no size, to a document and to a secret's value alike.
const (
	documentTooLarge = `{"body_bytes":6290764,"document_bytes":4718000,"error":"body_too_large","hint":"The ` +
		`company document, sealed, is past what one key of the coordination store holds; nothing was stored. Make ` +
		`the document smaller.","max_body_bytes":6290346,"message":"The request body is larger than this endpoint ` +
		`accepts. Send a smaller document, or split the change across more than one request."}`
	bodyTooLarge = `{"error":"body_too_large","message":"The request body is larger than this endpoint accepts. ` +
		`Send a smaller document, or split the change across more than one request."}`
)

// TestADocumentTooLargeNamesItsSizes reads the engine's refusal of a document
// for its size off its answer, to a write, a dry run and a reload alike: a
// *DocumentTooLargeError with the document's, its sealed body's and the bound's
// sizes and the engine's remedy, and no other refusal, so a caller tells it
// from an engine that cannot answer and from a document it finds invalid. A
// body past what the engine reads of one request is the same refusal of a
// document sent, naming the bytes sent; the same answer to a secret's write,
// and a 413 from something in front of the engine, are not.
func TestADocumentTooLargeNamesItsSizes(t *testing.T) {
	sentinels := []error{
		engine.ErrRevisionAdvanced, engine.ErrAlreadyConfigured, engine.ErrNoActiveRevision,
		engine.ErrUnauthorized, engine.ErrNotReady, engine.ErrConfigManaged, engine.ErrForbidden,
		engine.ErrUnavailable, engine.ErrRevisionUnreadable,
	}
	refusedForItsSize := func(t *testing.T, err error, want engine.DocumentTooLargeError) {
		t.Helper()
		var tooLarge *engine.DocumentTooLargeError
		if !errors.As(err, &tooLarge) || *tooLarge != want {
			t.Fatalf("error = %#v, want a *DocumentTooLargeError %+v", err, want)
		}
		var apiErr *engine.APIError
		var invalid *engine.ValidationError
		if errors.As(err, &apiErr) || errors.As(err, &invalid) {
			t.Errorf("error = %v, which is an *APIError or a *ValidationError too", err)
		}
		for _, s := range sentinels {
			if errors.Is(err, s) {
				t.Errorf("errors.Is(err, %v) = true for a document refused for its size", s)
			}
		}
	}

	sealed := engine.DocumentTooLargeError{
		DocumentBytes: 4718000, BodyBytes: 6290764, MaxBodyBytes: 6290346,
		Hint: "The company document, sealed, is past what one key of the coordination store holds; nothing was " +
			"stored. Make the document smaller.",
	}
	dryRun := write
	dryRun.DryRun = true
	for name, call := range map[string]func(*engine.Client) error{
		"a write":   func(c *engine.Client) error { _, err := c.ApplyConfig(context.Background(), write); return err },
		"a dry run": func(c *engine.Client) error { _, err := c.ApplyConfig(context.Background(), dryRun); return err },
		"a reload":  func(c *engine.Client) error { _, err := c.ReloadConfig(context.Background(), "s"); return err },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeEngine(t)
			f.handle("PUT /config", answer(http.StatusRequestEntityTooLarge, documentTooLarge))
			f.handle("POST /config/reload", answer(http.StatusRequestEntityTooLarge, documentTooLarge))
			err := call(f.client())
			refusedForItsSize(t, err, sealed)
			for _, says := range []string{"4718000", "6290764", "6290346", "body_too_large", sealed.Hint} {
				if !strings.Contains(err.Error(), says) {
					t.Errorf("error %q does not say %q", err, says)
				}
			}
		})
	}

	for name, req := range map[string]engine.ApplyRequest{"a write's body": write, "a dry run's body": dryRun} {
		t.Run(name+" past what the engine reads", func(t *testing.T) {
			f := newFakeEngine(t)
			f.handle("PUT /config", answer(http.StatusRequestEntityTooLarge, bodyTooLarge))
			_, err := apply(f, req)
			refusedForItsSize(t, err, engine.DocumentTooLargeError{DocumentBytes: len(write.Document)})
			if !strings.Contains(err.Error(), fmt.Sprintf("carried it as %d bytes", len(write.Document))) {
				t.Errorf("error %q does not name the bytes the write sent", err)
			}
		})
	}

	t.Run("a secret's value past what the engine reads", func(t *testing.T) {
		f := newFakeEngine(t)
		f.handle("PUT "+storedPath, answer(http.StatusRequestEntityTooLarge, bodyTooLarge))
		err := f.client().PutSecret(context.Background(), storedName, []byte("v"))
		var tooLarge *engine.DocumentTooLargeError
		var apiErr *engine.APIError
		if errors.As(err, &tooLarge) || !errors.As(err, &apiErr) || apiErr.Code != "body_too_large" {
			t.Fatalf("PutSecret() = %#v, want the *APIError body_too_large of a value, not a document's size", err)
		}
	})

	t.Run("a proxy's 413", func(t *testing.T) {
		f := newFakeEngine(t)
		f.handle("PUT /config", page(http.StatusRequestEntityTooLarge))
		_, err := apply(f, write)
		var tooLarge *engine.DocumentTooLargeError
		var apiErr *engine.APIError
		if errors.As(err, &tooLarge) || !errors.As(err, &apiErr) || apiErr.Code != "" {
			t.Fatalf("ApplyConfig() = %#v, want an *APIError with no code, which says nothing of the document", err)
		}
	})
}

func TestErrorMapping(t *testing.T) {
	// staleWrite is the write the operator makes: conditioned on the
	// revision it read, which another write has moved past.
	staleWrite := write
	staleWrite.IfMatch = "rev-1"
	cases := []struct {
		name       string
		req        *engine.ApplyRequest
		handler    http.HandlerFunc
		sentinel   error
		wantCode   string
		wantStatus int
	}{
		{
			// A failed precondition: the request named the revision it
			// was built on, and it is not the active one.
			name: "stale if-match",
			req:  &staleWrite,
			handler: answer(http.StatusPreconditionFailed,
				`{"error":"revision_advanced","current_revision_id":"rev-9","your_base":"\"rev-1\""}`),
			sentinel: engine.ErrRevisionAdvanced, wantCode: revisionAdvanced, wantStatus: http.StatusPreconditionFailed,
		},
		{
			// A conflict: a write that named no revision lost the race
			// to another. The code is the same, and so is the sentinel.
			name: "a lost race with no if-match",
			handler: answer(http.StatusConflict,
				`{"error":"revision_advanced","current_revision_id":"rev-9","stored_revision_id":"rev-10"}`),
			sentinel: engine.ErrRevisionAdvanced, wantCode: revisionAdvanced, wantStatus: http.StatusConflict,
		},
		{
			name:     "create-only on a configured engine",
			handler:  answer(http.StatusPreconditionFailed, `{"error":"already_configured","current_revision_id":"rev-9"}`),
			sentinel: engine.ErrAlreadyConfigured, wantCode: "already_configured", wantStatus: http.StatusPreconditionFailed,
		},
		{
			name:     "if-match on an unconfigured engine",
			handler:  answer(http.StatusPreconditionFailed, `{"error":"no_active_revision"}`),
			sentinel: engine.ErrNoActiveRevision, wantCode: "no_active_revision", wantStatus: http.StatusPreconditionFailed,
		},
		{
			name:     "wrong token",
			handler:  answer(http.StatusUnauthorized, `{"error":"invalid_token"}`),
			sentinel: engine.ErrUnauthorized, wantCode: "invalid_token", wantStatus: http.StatusUnauthorized,
		},
		{
			name: "a managed document",
			handler: answer(http.StatusForbidden,
				`{"error":"config_managed","managed_by":["operator"],"detail":"the company document is managed by operator"}`),
			sentinel: engine.ErrConfigManaged, wantCode: "config_managed", wantStatus: http.StatusForbidden,
		},
		{
			name: "a token without the grant",
			handler: answer(http.StatusForbidden, `{"error":"unauthorized","grants":["admin"],`+
				`"message":"You don't have the access this needs (Admin). Ask an admin for it.",`+
				`"reason":"no_grant"}`),
			sentinel: engine.ErrForbidden, wantCode: "unauthorized", wantStatus: http.StatusForbidden,
		},
		{
			name: "a verb that needs a person",
			handler: answer(http.StatusForbidden, `{"error":"token_refused","grants":["admin"],`+
				`"message":"Access tokens can't do this. Sign in and try again.","reason":"token_refused"}`),
			sentinel: engine.ErrForbidden, wantCode: "token_refused", wantStatus: http.StatusForbidden,
		},
		{
			name: "a token bound to a seat the company dropped",
			handler: answer(http.StatusForbidden, `{"detail":"Your seat, founder, is not in the org chart.",`+
				`"error":"seat_unavailable",`+
				`"message":"Your seat is no longer in the org chart. Ask an admin to move you to another seat."}`),
			sentinel: engine.ErrForbidden, wantCode: "seat_unavailable", wantStatus: http.StatusForbidden,
		},
		{
			name:       "a proxy's 403",
			handler:    page(http.StatusForbidden),
			wantStatus: http.StatusForbidden,
		},
		{
			name:     "a revision sealed under a key the keyring lost",
			handler:  answer(http.StatusConflict, unreadableRevision),
			sentinel: engine.ErrRevisionUnreadable, wantCode: "unreadable_revision", wantStatus: http.StatusConflict,
		},
		{
			name:     "a revision stored without a seal",
			handler:  answer(http.StatusConflict, unsealedRevision),
			sentinel: engine.ErrRevisionUnreadable, wantCode: "unsealed_revision", wantStatus: http.StatusConflict,
		},
		{
			name:     "the fleet's revision sealed under a key this node lacks",
			handler:  answer(http.StatusConflict, unreadableFleetRevision),
			sentinel: engine.ErrRevisionUnreadable, wantCode: "unreadable_fleet_revision", wantStatus: http.StatusConflict,
		},
		{
			name:     "the fleet's revision without a seal",
			handler:  answer(http.StatusConflict, unsealedFleetRevision),
			sentinel: engine.ErrRevisionUnreadable, wantCode: "unsealed_fleet_revision", wantStatus: http.StatusConflict,
		},
		{
			name:     "a revision sealed in a form this build does not read",
			handler:  answer(http.StatusConflict, unknownSealRevision),
			sentinel: engine.ErrRevisionUnreadable, wantCode: "unknown_seal_revision", wantStatus: http.StatusConflict,
		},
		{
			name:     "the fleet's revision sealed in a form this build does not read",
			handler:  answer(http.StatusConflict, unknownSealFleetRevision),
			sentinel: engine.ErrRevisionUnreadable, wantCode: "unknown_seal_revision", wantStatus: http.StatusConflict,
		},
		{
			name:       "a proxy's 409",
			handler:    page(http.StatusConflict),
			wantStatus: http.StatusConflict,
		},
		{
			// The authority table's unknown: two seconds, and the code's
			// own sentence, which invites the wait.
			name: "an engine that could not decide",
			handler: answerAfter(http.StatusServiceUnavailable, "2", `{"error":"unavailable",`+
				`"message":"Can't answer right now. Try again in a moment, or ask another node."}`),
			sentinel: engine.ErrUnavailable, wantCode: "unavailable", wantStatus: http.StatusServiceUnavailable,
		},
		{
			// A condition no wait clears: who holds the human seats a
			// write removes, read from the identity directory, refused on
			// this node until somebody acts. No Retry-After, and a
			// message that says waiting won't change it.
			name:     "a condition no wait clears",
			handler:  answer(http.StatusServiceUnavailable, seatHoldersUnavailableNoWait),
			sentinel: engine.ErrUnavailable, wantCode: "seat_holders_unavailable", wantStatus: http.StatusServiceUnavailable,
		},
		{
			// A 503 is retried whoever wrote it.
			name: "a proxy's 503", handler: page(http.StatusServiceUnavailable),
			sentinel: engine.ErrUnavailable, wantStatus: http.StatusServiceUnavailable,
		},
		{
			name:     "missing summary",
			handler:  answer(http.StatusBadRequest, `{"error":"summary_required","hint":"PUT /config needs an audit summary"}`),
			wantCode: "summary_required", wantStatus: http.StatusBadRequest,
		},
		{name: "a proxy's page", handler: page(http.StatusBadGateway), wantStatus: http.StatusBadGateway},
	}
	sentinels := []error{
		engine.ErrRevisionAdvanced, engine.ErrAlreadyConfigured, engine.ErrNoActiveRevision,
		engine.ErrUnauthorized, engine.ErrNotReady, engine.ErrConfigManaged, engine.ErrForbidden,
		engine.ErrUnavailable, engine.ErrRevisionUnreadable,
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeEngine(t)
			f.handle("PUT /config", tc.handler)
			req := write
			if tc.req != nil {
				req = *tc.req
			}
			_, err := apply(f, req)
			var apiErr *engine.APIError
			if !errors.As(err, &apiErr) {
				t.Fatalf("ApplyConfig() = %v, want an *APIError", err)
			}
			if apiErr.StatusCode != tc.wantStatus || apiErr.Code != tc.wantCode {
				t.Fatalf("APIError = {%d %q}, want {%d %q}", apiErr.StatusCode, apiErr.Code, tc.wantStatus, tc.wantCode)
			}
			// Each refusal matches its own sentinel and no other, so a
			// caller branching on one never mistakes another for it.
			for _, s := range sentinels {
				if got, want := errors.Is(err, s), errors.Is(s, tc.sentinel); got != want {
					t.Errorf("errors.Is(err, %v) = %v, want %v", s, got, want)
				}
			}
		})
	}
}

// unreadableRevision, unsealedRevision, unreadableFleetRevision,
// unsealedFleetRevision, unknownSealRevision and unknownSealFleetRevision are
// the engine's answers to a read of a revision it cannot open, this node's
// copy or the fleet's, which its activation pointer names, as crewlet's configapi
// words them (RefuseUnreadable, UnreadableRevisionError) and its
// httpjson.Envelope sends them, the detail and the hint each ended as a
// sentence (httpjson.Sentence): the code's own sentence, the revision, what
// happened as the detail, and the remedy as the hint. A seal the engine's
// build does not read is one code for either origin, told apart by its detail
// and its hint. Each names refusedRevision.
const (
	refusedRevision = "rev-4"

	unreadableRevision = `{"error":"unreadable_revision","message":"That revision is sealed under a key this ` +
		`node doesn't hold, so it cannot be read. The hint says what fixes it.",` +
		`"revision_id":"rev-4","detail":"This node's keyring doesn't hold the key that revision is sealed under.",` +
		`"hint":"It is sealed under a key this node does not hold; the node's warning fleet_key_shut names the ` +
		`key that its secrets.keys needs."}`
	unsealedRevision = `{"error":"unsealed_revision","message":"That revision is stored without a seal, which ` +
		`a build older than the mandatory keyring wrote, and a node reads only sealed revisions because the seal ` +
		`is what authenticates one. The hint says what brings its document back.","revision_id":"rev-4",` +
		`"detail":"This node's copy of that revision is stored without a seal, so nothing vouches for who wrote it.",` +
		`"hint":"It is stored without a seal, so nothing vouches for who wrote it and it is neither shown, edited nor ` +
		`reverted to; to replace it, an admin sends the whole document from your own copy with PUT /config, or ` +
		`imports it with ` + "`crewlet config import`" + `, either of which stores it sealed."}`
	unreadableFleetRevision = `{"error":"unreadable_fleet_revision","message":"This node doesn't hold the key ` +
		`the fleet sealed its revision under, so it can't read it. The hint says what fixes it.",` +
		`"revision_id":"rev-4","detail":"This node doesn't hold the key the fleet sealed this revision under.",` +
		`"hint":"It is sealed under a key this node does not hold; the node's warning fleet_key_shut names the ` +
		`key that its secrets.keys needs."}`
	unsealedFleetRevision = `{"error":"unsealed_fleet_revision","message":"The fleet's revision ` +
		`arrived without a seal, so this node won't read it. The hint says what to do.","revision_id":"rev-4",` +
		`"detail":"The fleet's revision arrived without a seal, so this node won't read it.",` +
		`"hint":"Every node seals what it activates, so this body came from outside the fleet and is neither shown ` +
		`nor edited; to replace it, an admin sends the whole document with PUT /config, or imports it with ` +
		"`crewlet config import`" + `, either of which stores it sealed and activates it."}`
	unknownSealRevision = `{"error":"unknown_seal_revision","message":"That revision is sealed in a form this ` +
		`build of Crewlet doesn't read, most likely by a newer build, so this node can't read or replace it. The ` +
		`hint says what fixes it.","revision_id":"rev-4",` +
		`"detail":"This node's copy of that revision is sealed in a form this build of Crewlet doesn't read.",` +
		`"hint":"A newer build of Crewlet most likely sealed it here, and no write here replaces it, since that ` +
		`would discard it unread; run that build on this node again."}`
	unknownSealFleetRevision = `{"error":"unknown_seal_revision","message":"That revision is sealed in a form ` +
		`this build of Crewlet doesn't read, most likely by a newer build, so this node can't read or replace it. ` +
		`The hint says what fixes it.","revision_id":"rev-4",` +
		`"detail":"The fleet's revision is sealed in a form this build of Crewlet doesn't read.",` +
		`"hint":"A newer build of Crewlet most likely sealed it, and no write here replaces it, since that would ` +
		`discard it unread; upgrade this node to the build the rest of the fleet runs."}`
)

// TestAnUnreadableRevisionNamesItAndItsRemedy reads the engine's answer to a
// read of the fleet's document its keyring does not open: ErrRevisionUnreadable
// and no other refusal, naming the revision, with the engine's account as the
// message and its remedy as the hint, which is everything a person has to act
// on, since no wait and no request clears it.
func TestAnUnreadableRevisionNamesItAndItsRemedy(t *testing.T) {
	for _, body := range []string{unreadableRevision, unsealedRevision, unreadableFleetRevision, unsealedFleetRevision,
		unknownSealRevision, unknownSealFleetRevision} {
		f := newFakeEngine(t)
		f.handle("GET /config", answer(http.StatusConflict, body))
		_, err := f.client().ActiveConfig(context.Background())
		var apiErr *engine.APIError
		if !errors.Is(err, engine.ErrRevisionUnreadable) || !errors.As(err, &apiErr) ||
			errors.Is(err, engine.ErrUnavailable) || errors.Is(err, engine.ErrRevisionAdvanced) {
			t.Fatalf("ActiveConfig() = %v, want ErrRevisionUnreadable and no other refusal", err)
		}
		var want struct{ Detail, Hint string }
		if err := json.Unmarshal([]byte(body), &want); err != nil {
			t.Fatal(err)
		}
		if apiErr.RevisionID != refusedRevision || apiErr.Message != want.Detail || apiErr.Hint != want.Hint ||
			apiErr.RetryAfter != 0 {
			t.Errorf("APIError = {revision %q, message %q, hint %q, retry after %s}, want {rev-4, the detail, "+
				"the hint, 0}", apiErr.RevisionID, apiErr.Message, apiErr.Hint, apiErr.RetryAfter)
		}
	}
}

// TestUnsealedIsTheOneRevisionAWriteReplaces holds Unsealed to the one cause
// the engine lets a whole document replace: a revision stored without a seal,
// this node's copy or the fleet's, named by the refusal. A revision sealed
// under a key the keyring lacks, or in a form the engine's build does not
// read, is somebody's document, which the engine refuses every write over;
// read as unsealed, the operator would send a write the engine refuses, or,
// were the engine to take it, discard that document unread. A refusal that
// names no revision is no base to condition a write on.
func TestUnsealedIsTheOneRevisionAWriteReplaces(t *testing.T) {
	for _, c := range []struct {
		name, body string
		unsealed   bool
	}{
		{"this node's copy without a seal", unsealedRevision, true},
		{"the fleet's revision without a seal", unsealedFleetRevision, true},
		{"a key the keyring lost", unreadableRevision, false},
		{"a key the fleet seals under that this node lacks", unreadableFleetRevision, false},
		{"this node's copy sealed in a form its build does not read", unknownSealRevision, false},
		{"the fleet's revision sealed in a form this build does not read", unknownSealFleetRevision, false},
		{"a revision without a seal the engine does not name",
			strings.Replace(unsealedRevision, `"revision_id":"rev-4",`, "", 1), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeEngine(t)
			f.handle("GET /config", answer(http.StatusConflict, c.body))
			_, err := f.client().ActiveConfig(context.Background())
			if !errors.Is(err, engine.ErrRevisionUnreadable) {
				t.Fatalf("ActiveConfig() = %v, want ErrRevisionUnreadable", err)
			}
			revision, ok := engine.Unsealed(err)
			want := ""
			if c.unsealed {
				want = refusedRevision
			}
			if ok != c.unsealed || revision != want {
				t.Errorf("Unsealed() = %q, %t; want %q, %t", revision, ok, want, c.unsealed)
			}
		})
	}
	for _, err := range []error{nil, errors.New("dial tcp: connection refused"),
		&engine.APIError{StatusCode: http.StatusConflict, RevisionID: refusedRevision}} {
		if revision, ok := engine.Unsealed(err); ok {
			t.Errorf("Unsealed(%v) = %q, true; want false: it is no refusal of a revision without a seal", err, revision)
		}
	}
}

// TestRevisionAdvancedNamesTheCurrentRevision reads both revisions a lost
// compare-and-set names, from the answer the operator meets: its writes are
// conditioned on the revision they were built on, so the engine refuses one
// another write moved past with 412.
func TestRevisionAdvancedNamesTheCurrentRevision(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("PUT /config", answer(http.StatusPreconditionFailed,
		`{"error":"revision_advanced","current_revision_id":"rev-9","stored_revision_id":"rev-10"}`))
	req := write
	req.IfMatch = "rev-1"
	_, err := apply(f, req)
	var apiErr *engine.APIError
	if !errors.As(err, &apiErr) || apiErr.CurrentRevisionID != "rev-9" || apiErr.StoredRevisionID != "rev-10" ||
		apiErr.StatusCode != http.StatusPreconditionFailed {
		t.Fatalf("ApplyConfig() = %v, want a 412 naming the current and the stored revision", err)
	}
}

// TestRefusalMessageIsWhatTheEngineSaid pins which of the engine's sentences
// a refusal reads as its message: the detail, what the engine says about this
// request; else the message, the sentence the engine writes for the code on
// every refusal; and only an answer with neither, a proxy's, the status text.
func TestRefusalMessageIsWhatTheEngineSaid(t *testing.T) {
	for _, c := range []struct {
		name, body, want string
	}{
		{
			name: "detail and message",
			body: `{"detail":"Your seat, founder, is not in the org chart.","error":"seat_unavailable",` +
				`"message":"Your seat is no longer in the org chart. Ask an admin to move you to another seat."}`,
			want: "Your seat, founder, is not in the org chart.",
		},
		{
			name: "a message only",
			body: `{"error":"token_refused","grants":["admin"],` +
				`"message":"Access tokens can't do this. Sign in and try again.","reason":"token_refused"}`,
			want: "Access tokens can't do this. Sign in and try again.",
		},
		{name: "neither", body: `{"error":"token_refused"}`, want: "Forbidden"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeEngine(t)
			f.handle("PUT /config", answer(http.StatusForbidden, c.body))
			_, err := apply(f, write)
			var apiErr *engine.APIError
			if !errors.As(err, &apiErr) || apiErr.Message != c.want {
				t.Fatalf("ApplyConfig() = %v, want an *APIError whose message is %q", err, c.want)
			}
		})
	}
}

// TestAuthorityRefusalNamesItsGrants reads the reason and the grants of a
// refusal on authority, as the engine's authority table writes them: what a
// status message names when the operator's token lacks a grant.
func TestAuthorityRefusalNamesItsGrants(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("PUT /config", answer(http.StatusForbidden, `{"error":"unauthorized","grants":["admin"],`+
		`"message":"You don't have the access this needs (Admin). Ask an admin for it.",`+
		`"reason":"no_grant"}`))
	_, err := apply(f, write)
	var apiErr *engine.APIError
	if !errors.As(err, &apiErr) || !errors.Is(err, engine.ErrForbidden) {
		t.Fatalf("ApplyConfig() = %v, want an *APIError matching ErrForbidden", err)
	}
	if apiErr.Reason != "no_grant" || !slices.Equal(apiErr.Grants, []string{"admin"}) {
		t.Fatalf("APIError reason %q, grants %v, want no_grant and [admin]", apiErr.Reason, apiErr.Grants)
	}
}

// The engine's refusal of a write that removes a human seat when the node
// could not read the identity directory to see who holds it, under a code of
// its own (seat_holders_unavailable), as it words it under a wait
// (seatHoldersUnavailableSoon, beside a two-second Retry-After) and where no
// wait clears it (seatHoldersUnavailableNoWait, with none: the node answering
// was evicted, and its detail says who acts).
const (
	seatHoldersUnavailableSoon = `{"detail":"This node couldn't read who holds the human seats this change ` +
		`removes, so nothing was written. Try again in a moment.","error":"seat_holders_unavailable",` +
		`"message":"Can't check who holds the seats this change removes right now, so nothing was written. ` +
		`Try again in a moment.","seats":["founder"]}`
	seatHoldersUnavailableNoWait = `{"detail":"The node answering this has been evicted from the fleet, so it ` +
		`can't answer. Try another node, or have an administrator readmit the one that refused.",` +
		`"error":"seat_holders_unavailable","message":"Can't check here who holds the seats this change removes, ` +
		`so nothing was written. Waiting won't change that.","seats":["founder"]}`
)

// TestUnavailableCarriesTheEnginesRetryAfter reads when the engine asked to
// be sent a request again: a 503's Retry-After in whole seconds, which is
// what the engine writes, and none where it wrote none, which it words as a
// wait that changes nothing. A date is not read, nor is the header on
// anything but a 503.
func TestUnavailableCarriesTheEnginesRetryAfter(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int
		header string
		body   string
		want   time.Duration
	}{
		{name: "seconds", status: http.StatusServiceUnavailable, header: "2", body: seatHoldersUnavailableSoon,
			want: 2 * time.Second},
		{name: "none", status: http.StatusServiceUnavailable, body: seatHoldersUnavailableNoWait},
		{name: "a date", status: http.StatusServiceUnavailable, header: "Fri, 16 Oct 2026 23:59:00 GMT",
			body: seatHoldersUnavailableSoon},
		{name: "not a 503", status: http.StatusConflict, header: "2", body: seatHoldersUnavailableSoon},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeEngine(t)
			f.handle("PUT /config", func(w http.ResponseWriter, r *http.Request) {
				if c.header != "" {
					w.Header().Set("Retry-After", c.header)
				}
				answer(c.status, c.body)(w, r)
			})
			_, err := apply(f, write)
			var apiErr *engine.APIError
			if !errors.As(err, &apiErr) || apiErr.RetryAfter != c.want {
				t.Fatalf("ApplyConfig() = %v, want an *APIError with RetryAfter %s", err, c.want)
			}
			if got, want := errors.Is(err, engine.ErrUnavailable), c.status == http.StatusServiceUnavailable; got != want {
				t.Fatalf("errors.Is(err, ErrUnavailable) = %v, want %v", got, want)
			}
		})
	}
}

// TestWaitlessIsTheEnginesNoWait503 pins which answers Waitless reads as the
// engine's 503 for a condition no wait clears: one under a code of its own and
// no Retry-After, as crewlet#142 words it ("waiting won't change that"), and
// no other. A 503 with a Retry-After is one a wait clears; one whose write
// may have landed carries none and says to retry it; and one naming no code
// is a proxy's.
func TestWaitlessIsTheEnginesNoWait503(t *testing.T) {
	const noWait = `{"error":"unavailable","message":"This can't be done here, and waiting won't change that.",` +
		`"detail":"This node has been evicted from the fleet. Have an administrator readmit it."}`
	for _, c := range []struct {
		name    string
		handler http.HandlerFunc
		want    bool
	}{
		{"a condition no wait clears", answer(http.StatusServiceUnavailable, noWait), true},
		{"a seat-holder read no wait clears", answer(http.StatusServiceUnavailable, seatHoldersUnavailableNoWait), true},
		{"a condition a wait clears", answerAfter(http.StatusServiceUnavailable, "2",
			`{"error":"unavailable","message":"Can't answer right now. Try again in a moment, or ask another node."}`), false},
		{"a write that may have landed", answer(http.StatusServiceUnavailable,
			`{"error":"unavailable","message":"Can't answer right now. Try again in a moment, or ask another node.",`+
				`"outcome":"unknown","op_id":"op-1"}`), false},
		{"a proxy's 503", page(http.StatusServiceUnavailable), false},
		{"a refusal that is no 503", answer(http.StatusConflict, `{"error":"revision_advanced"}`), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeEngine(t)
			f.handle("PUT /config", c.handler)
			_, err := apply(f, write)
			if got := engine.Waitless(err); got != c.want {
				t.Errorf("Waitless(%v) = %t, want %t", err, got, c.want)
			}
		})
	}
	if engine.Waitless(nil) {
		t.Error("Waitless(nil) = true, want false")
	}
}

// seatFounder is the human seat the seat_held tests find a person on, and
// stageActive the stage of a person or a service account who has finished
// enrolling, both as the engine names them.
const (
	seatFounder = "founder"
	stageActive = "active"
)

// TestSeatHeldNamesEachHolderButNotTheirLogin decodes the engine's refusal of
// a write that takes held human seats away: what holds each seat, a person by
// kind and stage and an invitation as one, and nothing a status must not
// carry: neither the person's login, an email address here, nor any id.
func TestSeatHeldNamesEachHolderButNotTheirLogin(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("PUT /config", answer(http.StatusConflict, `{"detail":"This change removes human seats that `+
		`somebody still holds: ana (held by an open invitation (inv-1)), founder (held by jane.doe@nimbus.example) `+
		`and release (held by service account svc:release).",`+
		`"error":"seat_held",`+
		`"held":{"ana":{"invitation":"inv-1","expires_at":"2026-10-23T09:00:00Z"},`+
		`"founder":{"person":"p-1","kind":"person","login":"jane.doe@nimbus.example","stage":"active"},`+
		`"release":{"person":"p-2","kind":"machine","login":"svc:release","stage":"active"}},`+
		`"hint":"Move each person to another human seat (PATCH /iam/people/{person} with seat) or remove them, `+
		`unbind a service account (PATCH /iam/people/{person} with no seat), cancel an open invitation `+
		`(DELETE /iam/invitations/{id}), each an admin's gesture, then send the write again.",`+
		`"message":"This change removes a seat someone holds or is invited to. Move or remove them, or cancel `+
		`the invitation, first. The detail says who."}`))
	_, err := apply(f, write)
	var held *engine.SeatHeldError
	if !errors.As(err, &held) {
		t.Fatalf("ApplyConfig() = %v, want a *SeatHeldError", err)
	}
	want := map[string]engine.SeatHolder{
		"ana":       {Kind: engine.HolderInvitation},
		seatFounder: {Kind: engine.HolderPerson, Stage: stageActive},
		"release":   {Kind: engine.HolderServiceAccount, Stage: stageActive},
	}
	if !maps.Equal(held.Held, want) {
		t.Fatalf("Held = %v, want %v", held.Held, want)
	}
	if !strings.HasPrefix(held.Hint, "Move each person") {
		t.Fatalf("Hint = %q, want the engine's", held.Hint)
	}
	for _, leak := range []string{"jane.doe", "svc:release", "p-1", "inv-1"} {
		if strings.Contains(err.Error(), leak) {
			t.Fatalf("the error says %q: %v", leak, err)
		}
	}
	for _, said := range []string{"founder (held by a person, active)", "ana (held by an open invitation)",
		"release (held by a service account, active)"} {
		if !strings.Contains(err.Error(), said) {
			t.Fatalf("the error does not say %q: %v", said, err)
		}
	}
}

// TestDrainingWriteIsNotReady maps the 503 every write meets during a drain
// onto ErrNotReady, the condition a caller retries later.
func TestDrainingWriteIsNotReady(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("PUT /config", answer(http.StatusServiceUnavailable, `{"error":"draining","detail":"this node is draining"}`))
	if _, err := apply(f, write); !errors.Is(err, engine.ErrNotReady) {
		t.Fatalf("ApplyConfig() during a drain = %v, want ErrNotReady", err)
	}
}

// TestStartingWriteIsAskedAgainWhenTheEngineSays maps the 503 every route but
// the probes answers while an engine starts onto ErrUnavailable with the
// engine's Retry-After, so the reconcile asks again when the engine said
// rather than after its own interval. It is not ErrNotReady: the node is not
// up yet, which is a request to come back, where a draining one is leaving.
func TestStartingWriteIsAskedAgainWhenTheEngineSays(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("PUT /config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "10")
		answer(http.StatusServiceUnavailable, `{"error":"starting",`+
			`"message":"This node is still starting and is not serving yet. Try again in a moment.",`+
			`"detail":"This node is recovering what it holds (its store, its broker and its copy of the estate) `+
			`and serves nothing until it has started.",`+
			`"hint":"Retry after the Retry-After: once the node serves, /health stops answering status \"starting\" `+
			`and /ready stops naming reason \"starting\"."}`)(w, r)
	})
	_, err := apply(f, write)
	var apiErr *engine.APIError
	if !errors.Is(err, engine.ErrUnavailable) || !errors.As(err, &apiErr) || apiErr.RetryAfter != 10*time.Second {
		t.Fatalf("ApplyConfig() while the engine starts = %v, want ErrUnavailable with RetryAfter 10s", err)
	}
	if errors.Is(err, engine.ErrNotReady) {
		t.Fatalf("ApplyConfig() while the engine starts = %v, which matches ErrNotReady", err)
	}
}

func TestListSecrets(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("GET /secrets", answer(http.StatusOK, `{"secrets":[{"name":"K8S_A","key_id":"k1",
		"updated_at":"2026-10-08T19:31:10.31209515Z","updated_by":"ana","updated_by_kind":"human",
		"operator_id":"token:operator","source":"api"}]}`))
	got, err := f.client().ListSecrets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := engine.SecretInfo{
		Name: storedName, KeyID: "k1", UpdatedAt: time.Date(2026, 10, 8, 19, 31, 10, 312095150, time.UTC),
		UpdatedBy: seatAna, OperatorID: "token:operator", Source: "api",
	}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("ListSecrets() = %+v, want [%+v]", got, want)
	}
}

func TestPutSecretSendsTheRawValue(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("PUT "+storedPath, answer(http.StatusOK, `{"name":"K8S_A","bytes":9}`))
	value := []byte("line1\n\"x\"")
	if err := f.client().PutSecret(context.Background(), storedName, value); err != nil {
		t.Fatal(err)
	}
	sent := f.only()
	if !bytes.Equal(sent.body, value) {
		t.Errorf("body = %q, want the value byte for byte", sent.body)
	}
	// Who wrote the value is the engine's record of this client's
	// credential; a word in the request would be a claim, which the engine
	// refuses.
	if sent.query != "" {
		t.Errorf("query = %q, want none", sent.query)
	}
}

// TestPutSecretErrorsNeverContainTheValue holds the package's promise on every
// way a write can fail: a refusal, an error answer, a proxy's page and a
// transport failure. The engine's answers are as it words them: a value past
// what the route takes; a store too busy to take it, a condition of the node
// crewlet#142 answers 503 with, in words, where crewlet's main answered 500;
// and a fault of its own.
func TestPutSecretErrorsNeverContainTheValue(t *testing.T) {
	const value = "sk-live-do-not-leak"
	cases := map[string]http.HandlerFunc{
		"refused": answer(http.StatusRequestEntityTooLarge, `{"error":"body_too_large","message":"The request body is `+
			`larger than this endpoint accepts. Send a smaller document, or split the change across more than one request."}`),
		"a store too busy to take it": answerAfter(http.StatusServiceUnavailable, "2", `{"error":"unavailable",`+
			`"message":"Can't answer right now. Try again in a moment, or ask another node.",`+
			`"detail":"This node was too busy to take this in time. Try again in a moment."}`),
		"internal error": answer(http.StatusInternalServerError, `{"error":"internal_error",`+
			`"message":"Something went wrong inside the engine. The reason is in this node's log."}`),
		"a proxy's page": page(http.StatusBadGateway),
	}
	for name, h := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFakeEngine(t)
			f.handle("PUT "+storedPath, h)
			err := f.client().PutSecret(context.Background(), storedName, []byte(value))
			if err == nil {
				t.Fatal("PutSecret() succeeded, want an error")
			}
			if strings.Contains(err.Error(), value) {
				t.Fatalf("PutSecret() error %q contains the secret value", err)
			}
		})
	}
	t.Run("unreachable", func(t *testing.T) {
		f := newFakeEngine(t)
		url := f.server.URL
		f.server.Close()
		err := engine.New(url, testAuth).PutSecret(context.Background(), storedName, []byte(value))
		if err == nil || strings.Contains(err.Error(), value) {
			t.Fatalf("PutSecret() = %v, want an error without the value", err)
		}
	})
}

// TestPutSecretsSendsOneBody: a batch is one PUT /secrets whose JSON body
// carries every value as it is, and the engine's 200 says what the write did
// to the running company: its re-activation, landed or failed, or none.
func TestPutSecretsSendsOneBody(t *testing.T) {
	const other = "K8S_B"
	values := map[string][]byte{storedName: []byte("line1\n\"x\" <&>"), other: []byte("b")}
	for name, tc := range map[string]struct {
		reload string
		want   *engine.Reload
	}{
		"nothing reads them": {reload: `null`},
		"re-activated": {
			reload: `{"revision_id":"rev-8","epoch":7}`,
			want:   &engine.Reload{RevisionID: "rev-8", Epoch: 7},
		},
		"the re-activation lost a race": {
			reload: `{"error":"revision_advanced","detail":"another configuration write activated first",
				"stored_revision_id":"rev-3","node":"node-a"}`,
			want: &engine.Reload{Error: revisionAdvanced, Detail: "another configuration write activated first",
				StoredRevisionID: "rev-3", Node: "node-a"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeEngine(t)
			f.handle("PUT /secrets", answer(http.StatusOK, `{"names":["K8S_A","K8S_B"],"bytes":{"K8S_A":16,"K8S_B":1},
				"read_by":{"K8S_A":["providers.llm.default.auth.api_key"],"K8S_B":[]},"reload":`+tc.reload+`}`))
			got, err := f.client().PutSecrets(context.Background(), values, false)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got.Names, []string{storedName, other}) ||
				!slices.Equal(got.ReadBy[storedName], []string{"providers.llm.default.auth.api_key"}) ||
				got.ReadBy[other] == nil || len(got.ReadBy[other]) != 0 {
				t.Errorf("PutSecrets() = %+v", got)
			}
			if (got.Reload == nil) != (tc.want == nil) || (got.Reload != nil && *got.Reload != *tc.want) {
				t.Errorf("Reload = %+v, want %+v", got.Reload, tc.want)
			}
			if landed := got.Reload.Landed(); landed != (tc.want != nil && tc.want.RevisionID != "") {
				t.Errorf("Landed() = %v", landed)
			}
			sent := f.only()
			if sent.query != "" || sent.header.Get("Content-Type") != "application/json" {
				t.Errorf("query %q, Content-Type %q, want none and JSON", sent.query, sent.header.Get("Content-Type"))
			}
			var body struct {
				Values      map[string]string `json:"values"`
				DeferReload *bool             `json:"defer_reload"`
			}
			if err := json.Unmarshal(sent.body, &body); err != nil {
				t.Fatalf("the body is not JSON: %v", err)
			}
			if len(body.Values) != len(values) || body.Values[storedName] != string(values[storedName]) ||
				body.Values[other] != "b" {
				t.Errorf("body values = %q, want every value byte for byte", body.Values)
			}
			// The write re-activates: a deferred one would leave the
			// values sealed and running nowhere.
			if body.DeferReload != nil {
				t.Errorf("the body sets defer_reload")
			}
		})
	}
}

// TestPutSecretsRefusesWhatTheEngineWouldBeforeSending: no batch, one of
// more than the engine takes, a name outside the grammar and a value a JSON
// string cannot carry unchanged never reach the engine, and no error, the
// engine's included, names a value.
func TestPutSecretsRefusesWhatTheEngineWouldBeforeSending(t *testing.T) {
	const value = "sk-live-do-not-leak"
	tooMany := map[string][]byte{}
	for i := range engine.MaxSecretBatch + 1 {
		tooMany[fmt.Sprintf("K8S_%d", i)] = []byte(value)
	}
	for name, values := range map[string]map[string][]byte{
		"none":           {},
		"too many":       tooMany,
		"a bad name":     {storedName: []byte(value), "../config": []byte(value)},
		"a binary value": {storedName: []byte(value), "K8S_BINARY": []byte("\xff" + value)},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeEngine(t)
			_, err := f.client().PutSecrets(context.Background(), values, false)
			if err == nil {
				t.Fatal("PutSecrets() succeeded, want an error")
			}
			if strings.Contains(err.Error(), value) {
				t.Fatalf("PutSecrets() error %q contains a secret value", err)
			}
			if n := f.requests(); n != 0 {
				t.Fatalf("the engine received %d requests, want none", n)
			}
		})
	}
	f := newFakeEngine(t)
	f.handle("PUT /secrets", answer(http.StatusBadRequest, `{"error":"invalid_body",
		"detail":"K8S_A cannot be stored, so nothing was","invalid":{"K8S_A":"the value is too large"}}`))
	_, err := f.client().PutSecrets(context.Background(), map[string][]byte{storedName: []byte(value)}, false)
	if err == nil || strings.Contains(err.Error(), value) {
		t.Fatalf("PutSecrets() = %v, want the engine's refusal without the value", err)
	}
}

// TestSecretNamesOutsideTheGrammarNeverReachTheEngine guards the path: a name
// is a URL segment, and "../config" would address another route.
func TestSecretNamesOutsideTheGrammarNeverReachTheEngine(t *testing.T) {
	for _, name := range []string{"", "../config", "a-b", "1A", "A B", "A/B"} {
		f := newFakeEngine(t)
		if err := f.client().PutSecret(context.Background(), name, []byte("v")); err == nil {
			t.Errorf("PutSecret(%q) succeeded, want an error", name)
		}
		if _, err := f.client().DeleteSecret(context.Background(), name); err == nil {
			t.Errorf("DeleteSecret(%q) succeeded, want an error", name)
		}
		if n := f.requests(); n != 0 {
			t.Errorf("name %q: the engine received %d requests, want none", name, n)
		}
	}
}

func TestDeleteSecret(t *testing.T) {
	for _, removed := range []bool{true, false} {
		f := newFakeEngine(t)
		body, err := json.Marshal(map[string]any{"name": storedName, "removed": removed, "read_by": []string{}, "reload": nil})
		if err != nil {
			t.Fatal(err)
		}
		f.handle("DELETE "+storedPath, answer(http.StatusOK, string(body)))
		got, err := f.client().DeleteSecret(context.Background(), storedName)
		if err != nil || got.Removed != removed || got.Reload != nil || len(got.ReadBy) != 0 {
			t.Fatalf("DeleteSecret() = %+v, %v, want removed %v, nothing re-activated, nil", got, err, removed)
		}
	}
}

// TestDeleteSecretReadsTheReactivation: the removal of a value the active
// revision reads re-activates it, and the engine's 200 says how that went.
func TestDeleteSecretReadsTheReactivation(t *testing.T) {
	for name, tc := range map[string]struct {
		reload string
		want   engine.Reload
	}{
		"re-activated": {reload: `{"revision_id":"rev-9","epoch":7}`, want: engine.Reload{RevisionID: "rev-9", Epoch: 7}},
		"refused": {
			reload: `{"error":"validation_error","detail":"the company does not run without it"}`,
			want:   engine.Reload{Error: "validation_error", Detail: "the company does not run without it"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeEngine(t)
			f.handle("DELETE "+storedPath, answer(http.StatusOK, `{"name":"K8S_A","removed":true,
				"read_by":["mcp.servers[0].env.NPM_CONFIG_REGISTRY"],"reload":`+tc.reload+`}`))
			got, err := f.client().DeleteSecret(context.Background(), storedName)
			if err != nil || !got.Removed || got.Reload == nil || *got.Reload != tc.want ||
				!slices.Equal(got.ReadBy, []string{"mcp.servers[0].env.NPM_CONFIG_REGISTRY"}) {
				t.Fatalf("DeleteSecret() = %+v, %v, want the re-activation %+v", got, err, tc.want)
			}
		})
	}
}

func TestIntegrationsPutsASurfaceUnderItsTool(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("GET /integrations", answer(http.StatusOK, `{
		"traffic_known": true,
		"integrations": [
			{"key": "wiki", "configured": true, "enabled": true, "secret_present": null, "secret_usable": null,
			 "routes": null, "inbound_kind": null, "inbound_path": null},
			{"key": "pager", "configured": true, "enabled": true, "secret_present": true, "secret_usable": false,
			 "routes": true, "inbound_kind": "webhook", "inbound_path": "/webhooks/pager"}
		],
		"tools": [
			{"key": "pager", "surfaces": ["pager"], "state": "attention",
			 "label": "Secret unresolved", "reason": "the webhook secret did not resolve", "surface": "pager"},
			{"key": "wiki", "surfaces": ["wiki"], "state": "connected", "label": "Connected", "reason": "",
			 "surface": "wiki"},
			{"key": "ssh", "surfaces": ["ssh"], "state": "not_in_use", "label": "Not in use", "reason": ""}
		]}`))
	got, err := f.client().Integrations(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("Integrations() = %+v, want three tools", got)
	}
	paged, wiki, ssh := got[0], got[1], got[2]
	if paged.Key != pager || paged.State != engine.IntegrationAttention || paged.Surface != pager ||
		paged.Reason == "" || len(paged.Surfaces) != 1 {
		t.Fatalf("pager = %+v", paged)
	}
	if s := paged.Surfaces[0]; s.Key != pager || s.SecretPresent == nil || !*s.SecretPresent ||
		s.SecretUsable == nil || *s.SecretUsable || s.InboundPath != "/webhooks/pager" {
		t.Errorf("pager surface = %+v", s)
	}
	if len(wiki.Surfaces) != 1 {
		t.Fatalf("wiki = %+v, want its one surface", wiki)
	}
	if s := wiki.Surfaces[0]; s.SecretPresent != nil || s.Routes != nil || s.InboundPath != "" {
		t.Errorf("wiki surface = %+v, want its three-valued answers nil", s)
	}
	if ssh.State != engine.IntegrationNotInUse || len(ssh.Surfaces) != 0 {
		t.Errorf("ssh = %+v, want not in use with no surfaces", ssh)
	}
}

func TestIntegrationsOfAnUnconfiguredEngine(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("GET /integrations", answer(http.StatusOK, `{"integrations":[]}`))
	got, err := f.client().Integrations(context.Background())
	if err != nil || len(got) != 0 {
		t.Fatalf("Integrations() = %+v, %v, want no tools and no error", got, err)
	}
}

func TestBadBaseURLIsReportedByTheCall(t *testing.T) {
	for _, base := range []string{"engine:8080", "://nope", "ftp://engine"} {
		if err := engine.New(base, testAuth).Ready(context.Background()); err == nil {
			t.Errorf("Ready() against %q succeeded, want an error", base)
		}
	}
}

func TestOversizedAnswerIsRefused(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("GET /integrations", func(w http.ResponseWriter, _ *http.Request) {
		chunk := strings.Repeat("x", 1<<20)
		for range 17 {
			_, _ = io.WriteString(w, chunk)
		}
	})
	if _, err := f.client().Integrations(context.Background()); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("Integrations() = %v, want the oversized answer refused", err)
	}
}

func TestContextCancellationStopsTheCall(t *testing.T) {
	f := newFakeEngine(t)
	release := make(chan struct{})
	f.handle("GET /ready", func(w http.ResponseWriter, _ *http.Request) {
		<-release
		w.WriteHeader(http.StatusOK)
	})
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := f.client().Ready(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Ready() = %v, want the context's deadline", err)
	}
}

func TestSegmentRefusesAnythingButAKeyOrAnIndex(t *testing.T) {
	var s engine.Segment
	if err := json.Unmarshal([]byte(`{"a":1}`), &s); err == nil {
		t.Fatal("an object decoded as a path segment, want an error")
	}
	if err := json.Unmarshal([]byte(`0`), &s); err != nil || !s.IsIndex || s.Index != 0 || s.String() != "[0]" {
		t.Fatalf("index 0 decoded as %+v, %v", s, err)
	}
	if err := json.Unmarshal([]byte(`"roles"`), &s); err != nil || s.IsIndex || s.String() != "roles" {
		t.Fatalf(`"roles" decoded as %+v, %v`, s, err)
	}
}

// TestRedirectsAreNotFollowed pins that a redirect from whatever answers at
// an engine's address is the answer: the request, its token and its body (a
// credential, for PutSecret) never reach where it points.
func TestRedirectsAreNotFollowed(t *testing.T) {
	elsewhere := newFakeEngine(t)
	for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			f := newFakeEngine(t)
			redirect := func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, elsewhere.server.URL+"/elsewhere", status)
			}
			f.handle("PUT /secrets/GITHUB_TOKEN", redirect)
			f.handle("PUT /config", redirect)
			f.handle("GET /ready", redirect)

			calls := map[string]error{
				"PutSecret": f.client().PutSecret(context.Background(), "GITHUB_TOKEN", []byte("ghp_value")),
				"Ready":     f.client().Ready(context.Background()),
			}
			_, calls["ApplyConfig"] = apply(f, write)
			for name, err := range calls {
				if apiErr, ok := errors.AsType[*engine.APIError](err); !ok || apiErr.StatusCode != status {
					t.Errorf("%s: got %v, want an *APIError with status %d", name, err, status)
				} else if !strings.Contains(err.Error(), "does not follow") {
					t.Errorf("%s: %q does not say the redirect was not followed", name, err)
				}
			}
			if n := elsewhere.requests(); n != 0 {
				t.Fatalf("the redirect's target received %d requests, want none", n)
			}
		})
	}
}

// TestFleetReadsEachNodesAlarms pins the alarms the operator reports on the
// Company to each node's row of the fleet: absent until the node has
// evaluated its table, an empty list a real none, and each firing alarm with
// when its node raised it. Those about a model, a tool server or a node that
// is down are the fleet's, by its name, and absent until a node has judged them.
func TestFleetReadsEachNodesAlarms(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("GET /fleet", answer(http.StatusOK, `{"this_node":"acme-data-0","nodes":[`+
		`{"id":"acme-data-0","alarms":[]},`+
		`{"id":"acme-pool-0","alarms":[{"kind":"objective_burn","since":"2026-11-25T09:00:00Z"},{"kind":"a_newer_kind","since":""}]},`+
		`{"id":"acme-pool-1"}],"alarms":[{"kind":"mcp_server_failing","name":"linear","since":"2026-11-25T08:00:00Z",`+
		`"about":"tool_server"},{"kind":"a_newer_kind","name":"x","since":""}],"alarms_more":3}`))
	got, err := f.client().Fleet(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	own := []engine.FleetAlarm{{Kind: "mcp_server_failing", Name: "linear",
		Since: time.Date(2026, 11, 25, 8, 0, 0, 0, time.UTC)}, {Kind: "a_newer_kind", Name: "x"}}
	if !reflect.DeepEqual(got.Alarms, own) || got.MoreAlarms != 3 {
		t.Errorf("the engine's own alarms = %#v and %d more, want %#v and 3", got.Alarms, got.MoreAlarms, own)
	}
	for body, judged := range map[string]bool{`{"nodes":[]}`: false, `{"nodes":[],"alarms":[]}`: true} {
		quiet := newFakeEngine(t)
		quiet.handle("GET /fleet", answer(http.StatusOK, body))
		if got, err := quiet.client().Fleet(context.Background()); err != nil || len(got.Alarms) != 0 ||
			(got.Alarms != nil) != judged {
			t.Errorf("%s reads as %#v, %v; want none, judged: %t", body, got.Alarms, err, judged)
		}
	}
	want := map[string][]engine.FleetAlarm{
		"acme-data-0": {},
		"acme-pool-0": {{Kind: "objective_burn", Since: time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)}, {Kind: "a_newer_kind"}},
		"acme-pool-1": nil,
	}
	for _, n := range got.Nodes {
		if !reflect.DeepEqual(n.Alarms, want[n.ID]) || (n.Alarms == nil) != (want[n.ID] == nil) {
			t.Errorf("%s's alarms = %#v, want %#v", n.ID, n.Alarms, want[n.ID])
		}
	}

	for _, body := range []string{`{"nodes":[{"id":"n","alarms":[{"kind":"k","since":"yesterday"}]}]}`,
		`{"nodes":[],"alarms":[{"kind":"k","name":"linear","since":"yesterday"}]}`} {
		bad := newFakeEngine(t)
		bad.handle("GET /fleet", answer(http.StatusOK, body))
		if _, err := bad.client().Fleet(context.Background()); err == nil || !strings.Contains(err.Error(), "yesterday") {
			t.Errorf("an alarm dated %q read with error %v, want one naming it", "yesterday", err)
		}
	}
}

// TestHealthReadsWhetherAnybodyHasJoined pins the read of /health's identity:
// the engine's word as it wrote it, and empty from an engine that left it out.
func TestHealthReadsWhetherAnybodyHasJoined(t *testing.T) {
	for _, c := range []struct{ name, body, want string }{
		{"enrolled", `{"status":"ok","identity":"ready"}`, engine.IdentityReady},
		{"nobody joined", `{"status":"ok","identity":"unclaimed"}`, engine.IdentityUnclaimed},
		{"unreadable", `{"status":"ok","identity":"unknown"}`, engine.IdentityUnknown},
		{"not said", `{"status":"ok"}`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeEngine(t)
			f.handle("GET /health", answer(http.StatusOK, c.body))
			got, err := f.client().Health(context.Background())
			if err != nil || got.Identity != c.want {
				t.Fatalf("Health() = %+v, %v; want identity %q", got, err, c.want)
			}
		})
	}
}

// TestHealthReadsThePosture pins the fields the config reconciler decides
// ConfigApplied from: the status, whether a revision is active, the
// posture, and the applied epoch, and which postures say the node failed to
// apply the current epoch rather than not reached it yet.
func TestHealthReadsThePosture(t *testing.T) {
	for _, c := range []struct {
		posture  engine.Posture
		diverged bool
	}{
		{engine.PostureServe, false},
		{engine.PostureWait, false},
		{engine.PostureShed, true},
		{engine.PostureIsolated, true},
		{engine.PostureStuck, true},
		{"", false},
	} {
		t.Run(string(c.posture), func(t *testing.T) {
			f := newFakeEngine(t)
			f.handle("GET /health", answer(http.StatusOK,
				fmt.Sprintf(`{"status":"isolated","configured":true,"posture":%q,"applied_epoch":7}`, c.posture)))
			got, err := f.client().Health(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			want := engine.Health{Status: "isolated", Configured: true, Posture: c.posture, AppliedEpoch: 7}
			if got != want {
				t.Errorf("Health() = %+v, want %+v", got, want)
			}
			if got.Posture.Diverged() != c.diverged {
				t.Errorf("Posture(%q).Diverged() = %t, want %t", c.posture, got.Posture.Diverged(), c.diverged)
			}
		})
	}
}

// TestFleetReadsNodesAndSeatLeases pins the read of /fleet as the engine
// writes it: each node's roles, broker, labels and apply record, which node
// holds each seat since when, and the seats no node takes.
// The data node's record names the revision it would start on apart from the
// one it runs, as the engine's does while its write of the first is being
// retried; the seat node's names none, as a scratch store's never does.
func TestFleetReadsNodesAndSeatLeases(t *testing.T) {
	// seatsNode is the node that answers, a pod of a seat pool, and holds
	// two of the leases the answer names.
	const seatsNode = "nimbus-seats-general-0"
	const fleet = `{
  "nodes": [
    {"id": "nimbus-data-0", "roles": ["data", "ingress", "seats", "workers"], "broker": "member",
     "labels": {"crewlet.ai/pool": "data"}, "owner": "nimbus-data-0:8f2a", "protocol": 4, "seats": 1, "expires_in": 41,
     "config_epoch": 7, "config_status": "ok", "config_error": "", "config_revision_id": "r7",
     "config_serving_revision_id": "r7", "config_boot_revision_id": "r6",
     "config_reported_at": "2026-09-23T08:02:11.482Z", "in_flight": 0,
     "draining": false},
    {"id": "nimbus-seats-general-0", "roles": ["seats"], "broker": "leaf",
     "labels": {"crewlet.ai/pool": "general"}, "owner": "nimbus-seats-general-0:11aa", "protocol": 4, "seats": 1,
     "expires_in": 40, "config_epoch": 7, "config_status": "error", "config_error": "engine: apply: no such provider",
     "config_revision_id": "r7", "config_serving_revision_id": "r6", "config_reported_at": ""}
  ],
  "seats": [
    {"handle": "ana", "node": "nimbus-data-0", "owner": "nimbus-data-0:8f2a", "epoch": 4, "expires_in": 41,
     "acquired_at": "2026-09-23T08:02:11.482Z"},
    {"handle": "bo", "node": "nimbus-seats-general-0", "owner": "nimbus-seats-general-0:11aa", "epoch": 2,
     "expires_in": 40, "acquired_at": ""},
    {"handle": "0f6d6a43-5d3c-5a8e-9d8b-6a1f0c2e4b7d", "node": "nimbus-seats-general-0",
     "owner": "nimbus-seats-general-0:11aa", "epoch": 1, "expires_in": 40, "acquired_at": ""}
  ],
  "duties": [{"duty": "maintenance", "node": "nimbus-data-0", "expires_in": 41}],
  "unplaceable": [{"handle": "cy", "placement": {"Node": "", "Labels": {"crewlet.ai/seat": "cy"}}}],
  "unmanned_roles": [],
  "this_node": "nimbus-seats-general-0",
  "target_epoch": 7,
  "activation": {"epoch": 7, "revision_id": "r7", "at": "2026-09-23T08:00:00Z", "summary": "crewlet-operator"}
}`
	f := newFakeEngine(t)
	f.handle("GET /fleet", answer(http.StatusOK, fleet))
	got, err := f.client().Fleet(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.ThisNode != seatsNode || got.TargetEpoch != 7 || len(got.UnmannedRoles) != 0 {
		t.Errorf("Fleet() = this node %q, target %d, unmanned %v", got.ThisNode, got.TargetEpoch, got.UnmannedRoles)
	}
	data, ok := got.Node("nimbus-data-0")
	if !ok || data.Broker != engine.BrokerMember || data.Seats != 1 || data.Labels[poolLabel] != dataPool ||
		!slices.Equal(data.Roles, []string{dataPool, "ingress", "seats", "workers"}) ||
		data.Apply != (engine.ApplyRecord{Epoch: 7, RevisionID: "r7", Status: engine.ApplyOK, Serving: "r7", Boots: "r6"}) {
		t.Errorf("Node(nimbus-data-0) = %+v, %t", data, ok)
	}
	if _, ok := got.Node("nimbus-data-1"); ok {
		t.Error("Node(nimbus-data-1) found a node the fleet does not list")
	}
	ana, ok := got.Holder("ana", "")
	if want := time.Date(2026, 9, 23, 8, 2, 11, 482_000_000, time.UTC); !ok || ana.Node != "nimbus-data-0" || ana.Epoch != 4 ||
		!ana.AcquiredAt.Equal(want) {
		t.Errorf("Holder(ana) = %+v, %t, want nimbus-data-0 at epoch 4 since %s", ana, ok, want)
	}
	if bo, ok := got.Holder("bo", ""); !ok || bo.Node != seatsNode || !bo.AcquiredAt.IsZero() {
		t.Errorf("Holder(bo) = %+v, %t, want nimbus-seats-general-0 with no tenure", bo, ok)
	}
	// A lease the answering node names by the seat's id, as a node that does
	// not have the seat in the company it runs does: found by the id, and
	// not by the handle alone.
	const deeID = "0f6d6a43-5d3c-5a8e-9d8b-6a1f0c2e4b7d"
	if dee, ok := got.Holder("dee", deeID); !ok || dee.Node != seatsNode || dee.Epoch != 1 {
		t.Errorf("Holder(dee, %s) = %+v, %t, want nimbus-seats-general-0 at epoch 1", deeID, dee, ok)
	}
	if _, ok := got.Holder("dee", ""); ok {
		t.Error("Holder(dee) without its id found a lease named by an id")
	}
	_, held := got.Holder("cy", "")
	if _, unplaced := got.Unplaced("cy"); held || !unplaced {
		t.Errorf("cy: held %t, unplaced %t; want held by nobody and unplaced", held, unplaced)
	}
	// The answering node's own record, failed: it attempted r7 and runs r6,
	// the revision before it, still, and starts on nothing.
	record := got.LastApply()
	if want := (engine.ApplyRecord{
		Epoch: 7, RevisionID: "r7", Status: engine.ApplyError, Error: "engine: apply: no such provider", Serving: "r6",
	}); record != want || !record.Status.Failed() {
		t.Errorf("LastApply() = %+v, want %+v, failed", record, want)
	}
	want := engine.Activation{RevisionID: "r7", Epoch: 7}
	if a := got.Activation; a == nil || *a != want {
		t.Errorf("Activation = %+v, want %+v", a, want)
	}
}

// TestFleetSaysWhyNoNodeTakesASeat pins what the engine says of each seat that
// no node takes: nothing where none carries the label of its placement, the
// nodes that could run it and take nobody, or what each node is without and
// whom the seat waits for.
func TestFleetSaysWhyNoNodeTakesASeat(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("GET /fleet", answer(http.StatusOK, `{"seats": [{"handle": "ana", "node": "pool-a-0", "epoch": 4, "expires_in": 41}],
  "unplaceable": [
    {"handle": "cy", "placement": {"Node": "", "Labels": {"crewlet.ai/seat": "cy"}}},
    {"handle": "di", "placement": {}, "closed": ["pool-a-1"]},
    {"handle": "ed", "placement": {}, "waits_for": "pool-a-2",
     "missing": [{"node": "pool-a-3", "lacks": [{"kind": "program", "name": "codex"}, {"kind": "cell", "name": "kubernetes"}]}]}
  ]}`))
	got, err := f.client().Fleet(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for handle, want := range map[string]engine.UnplaceableSeat{
		"cy": {Handle: "cy"},
		"di": {Handle: "di", Closed: []string{"pool-a-1"}},
		"ed": {Handle: "ed", WaitsFor: "pool-a-2", Missing: []engine.NodeLacks{{Node: "pool-a-3", Lacks: []engine.MachineThing{
			{Kind: engine.MachineProgram, Name: "codex"}, {Kind: engine.MachineCell, Name: "kubernetes"},
		}}}},
	} {
		if seat, ok := got.Unplaced(handle); !ok || !reflect.DeepEqual(seat, want) {
			t.Errorf("Unplaced(%s) = %+v, %t, want %+v", handle, seat, ok, want)
		}
	}
	if seat, ok := got.Unplaced("ana"); ok {
		t.Errorf("Unplaced(ana) = %+v, want none: a node holds it", seat)
	}
}

// TestFleetWithNoActivationNamesNone pins that a fleet whose activation
// pointer names nothing, which the engine answers as null both when nothing
// has been activated and when it could not read the pointer, has no
// Activation rather than one naming the empty revision.
func TestFleetWithNoActivationNamesNone(t *testing.T) {
	for _, body := range []string{
		`{"this_node":"node-0","nodes":[],"target_epoch":0,"activation":null}`,
		`{"this_node":"node-0","nodes":[],"target_epoch":0}`,
	} {
		f := newFakeEngine(t)
		f.handle("GET /fleet", answer(http.StatusOK, body))
		got, err := f.client().Fleet(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if got.Activation != nil {
			t.Errorf("Fleet() of %s has Activation %+v, want none", body, got.Activation)
		}
	}
}

// TestRevisionReadsTheStoredDocument pins the read of one stored revision,
// GET /config/revisions/{id}: the document is the answer's payload, as the
// engine encodes it, with every whole ${NAME} reference as it is written;
// a revision the answering node does not hold is its 404; and an id that is
// not one path segment is refused before it reaches a URL.
func TestRevisionReadsTheStoredDocument(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("GET /config/revisions/r6", answer(http.StatusOK, `{"revision_id":"r6","created_at":"2026-09-23T08:00:00Z",
"created_by":"token:operator","source":"api","summary":"crewlet-operator","is_active":false,
"payload":{"name":"Acme","providers":{"llm":{"claude":{"auth":{"api_key":"${K8S_ACME_ANTHROPIC_KEY_AAAAAAAAAAAA}"}}}}}}`))
	f.handle("GET /config/revisions/r5", answer(http.StatusNotFound, `{"error":"not_found","message":"no such revision"}`))
	got, err := f.client().Revision(context.Background(), "r6")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "r6" || !bytes.Contains(got.Document, []byte(`"api_key":"${K8S_ACME_ANTHROPIC_KEY_AAAAAAAAAAAA}"`)) {
		t.Errorf("Revision(r6) = {%q, %s}, want r6's payload with its reference whole", got.ID, got.Document)
	}
	_, err = f.client().Revision(context.Background(), "r5")
	if apiErr, ok := errors.AsType[*engine.APIError](err); !ok || apiErr.StatusCode != http.StatusNotFound {
		t.Errorf("Revision(r5) = %v, want an *APIError with status 404", err)
	}
	before := f.requests()
	if _, err := f.client().Revision(context.Background(), "../secrets"); err == nil || f.requests() != before {
		t.Errorf("Revision(../secrets) = %v after %d requests, want a refusal that sends nothing", err, f.requests()-before)
	}
}

// TestActiveConfigWhileTheFleetCannotBeRead pins what an engine that cannot
// read its activation pointer answers GET /config with, as crewlet#142
// answers a condition of the node on a read: 503 unavailable with a
// Retry-After, the five seconds of its health tick, and the condition in words
// as the detail, never a guess. The client's error is ErrUnavailable with that
// delay and those words, which the config reconciler retries at, and quotes,
// rather than reporting a fault.
func TestActiveConfigWhileTheFleetCannotBeRead(t *testing.T) {
	const said = "This node couldn't reach the rest of the fleet. Try again in a moment."
	f := newFakeEngine(t)
	f.handle("GET /config", answerAfter(http.StatusServiceUnavailable, "5", `{"error":"unavailable",`+
		`"message":"Can't answer right now. Try again in a moment, or ask another node.","detail":"`+said+`"}`))
	_, err := f.client().ActiveConfig(context.Background())
	apiErr, ok := errors.AsType[*engine.APIError](err)
	if !errors.Is(err, engine.ErrUnavailable) || !ok || apiErr.RetryAfter != 5*time.Second || apiErr.Message != said {
		t.Fatalf("ActiveConfig() = %v, want ErrUnavailable asking again in 5s, in the engine's words", err)
	}
}

// unknownOutcome is the engine's answer to a write it stored and whose
// activation its coordination store did not answer (crewlet's
// internal/api/configapi, RefuseActivationUnknown): 503 unavailable with the
// unknown outcome, the revision it stored, the node whose history alone holds
// it, the revision the write was built on, and a hint saying how to look
// first, ended as httpjson.Sentence ends it.
func unknownOutcome(stored, node, base string) string {
	hint := fmt.Sprintf("Revision %[1]s was stored on node %[2]s, and the coordination store did not answer its "+
		"activation, so whether the fleet runs it is unknown. GET /config names the active revision once the store "+
		"answers again. If it is not %[1]s, the revision is in node %[2]s's history alone: send GET "+
		"/config/revisions/%[1]s/diff, and POST /config/revisions/%[1]s/revert to make it the company, to that "+
		"node — by its own address where a shared one fronts several, since any other node holds no copy and "+
		"answers 404. Sending the write again makes another revision.", stored, node)
	body, _ := json.Marshal(map[string]string{
		"error": "unavailable", "message": "Can't answer right now. Try again in a moment, or ask another node.",
		"outcome": "unknown", "stored_revision_id": stored, "node": node, "your_base": base, "hint": hint,
	})
	return string(body)
}

// TestUnconfirmedActivationIsTheEnginesUnknownOutcome pins which answers to a
// write UnconfirmedActivation reads as one whose activation the engine sent
// and could not confirm: the 503 naming the revision it stored, and no
// other. A lost race names a stored revision too, but the engine knows it
// did not activate, and a 503 naming none stored nothing to look for.
//
// It also pins how that answer decodes: ErrUnavailable and not
// ErrRevisionAdvanced, the Retry-After of an undecided answer, and the
// engine's hint, which names the node whose history alone holds the revision.
// Read as a lost race it would send the operator to render again over a
// revision that may be its own; the wait is when a read may tell, never a
// cue to send the same write again, which from the same base loses to its
// own first attempt.
func TestUnconfirmedActivationIsTheEnginesUnknownOutcome(t *testing.T) {
	for _, c := range []struct {
		name, body string
		status     int
		retryAfter string
		stored     string
	}{
		{name: "an activation whose answer was lost", status: http.StatusServiceUnavailable, retryAfter: "2",
			stored: "rev-10", body: unknownOutcome("rev-10", "node-0", "rev-9")},
		{name: "a write that lost the race", status: http.StatusConflict,
			body: `{"error":"revision_advanced","current_revision_id":"rev-9","stored_revision_id":"rev-10"}`},
		{name: "a seed another write beat", status: http.StatusPreconditionFailed,
			body: `{"error":"already_configured","current_revision_id":"rev-9","stored_revision_id":"rev-10"}`},
		{name: "an engine that could not store it", status: http.StatusServiceUnavailable, retryAfter: "2",
			body: `{"error":"unavailable","message":"Can't answer right now. Try again in a moment, or ask another node.",` +
				`"detail":"This node couldn't reach the rest of the fleet. Try again in a moment."}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeEngine(t)
			if c.retryAfter != "" {
				f.handle("PUT /config", answerAfter(c.status, c.retryAfter, c.body))
			} else {
				f.handle("PUT /config", answer(c.status, c.body))
			}
			_, err := apply(f, write)
			stored, ok := engine.UnconfirmedActivation(err)
			if ok != (c.stored != "") || stored != c.stored {
				t.Errorf("UnconfirmedActivation(%v) = %q, %t; want %q, %t", err, stored, ok, c.stored, c.stored != "")
			}
			if c.stored == "" {
				return
			}
			var apiErr *engine.APIError
			if !errors.As(err, &apiErr) || !errors.Is(err, engine.ErrUnavailable) ||
				errors.Is(err, engine.ErrRevisionAdvanced) {
				t.Fatalf("ApplyConfig() = %v, want an *APIError matching ErrUnavailable and not ErrRevisionAdvanced", err)
			}
			var want struct{ Hint string }
			if err := json.Unmarshal([]byte(c.body), &want); err != nil {
				t.Fatal(err)
			}
			if apiErr.RetryAfter != 2*time.Second || apiErr.Hint != want.Hint || !strings.Contains(apiErr.Hint, "node-0") {
				t.Errorf("APIError = {retry after %s, hint %q}, want {2s, the engine's hint naming node-0}",
					apiErr.RetryAfter, apiErr.Hint)
			}
		})
	}
	if stored, ok := engine.UnconfirmedActivation(nil); ok || stored != "" {
		t.Errorf("UnconfirmedActivation(nil) = %q, %t; want nothing", stored, ok)
	}
}

// TestAReloadThatLosesItsRaceIsRevisionAdvanced pins that a reload, which
// names no revision, is a write that races others: one that loses its
// activation to another write is ErrRevisionAdvanced, as the engine answers it
// (409 revision_advanced, naming the revision it stored and the one that won).
func TestAReloadThatLosesItsRaceIsRevisionAdvanced(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("POST /config/reload", answer(http.StatusConflict,
		`{"error":"revision_advanced","current_revision_id":"rev-9","stored_revision_id":"rev-10"}`))
	if _, err := f.client().ReloadConfig(context.Background(), "a reload that loses"); !errors.Is(err, engine.ErrRevisionAdvanced) {
		t.Errorf("ReloadConfig() = %v, want ErrRevisionAdvanced", err)
	}
}

// TestFleetLastApplyOfAnUnlistedNodeIsNone pins that a node the fleet does
// not list yet has recorded nothing, rather than another node's record.
func TestFleetLastApplyOfAnUnlistedNodeIsNone(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("GET /fleet", answer(http.StatusOK, `{"this_node":"node-2","nodes":[{"id":"node-0","config_status":"error"}]}`))
	got, err := f.client().Fleet(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if record := got.LastApply(); record != (engine.ApplyRecord{}) || record.Status.Failed() {
		t.Fatalf("LastApply() of an unlisted node = %+v, want the zero record", record)
	}
}

// TestFleetRefusals pins that a fleet the engine cannot read, or one it
// describes with a tenure that is not a time, is an error and never an
// empty fleet: an empty one would read as every seat unplaced.
func TestFleetRefusals(t *testing.T) {
	unavailable := newFakeEngine(t)
	// The lease table is the coordination store's, and one that did not
	// answer clears by the health tick's five seconds.
	unavailable.handle("GET /fleet", answerAfter(http.StatusServiceUnavailable, "5",
		`{"detail":"This node couldn't reach the rest of the fleet. Try again in a moment.","error":"unavailable",`+
			`"message":"Can't answer right now. Try again in a moment, or ask another node."}`))
	if got, err := unavailable.client().Fleet(context.Background()); err == nil {
		t.Errorf("Fleet() of an engine answering 503 = %+v, want an error", got)
	} else if apiErr, ok := errors.AsType[*engine.APIError](err); !ok || apiErr.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("Fleet() of an engine answering 503 = %v, want an *APIError with status 503", err)
	}

	malformed := newFakeEngine(t)
	malformed.handle("GET /fleet", answer(http.StatusOK, `{"this_node":"n","seats":[{"handle":"ana","node":"n","acquired_at":"yesterday"}]}`))
	if got, err := malformed.client().Fleet(context.Background()); err == nil || !strings.Contains(err.Error(), "acquired_at") {
		t.Errorf("Fleet() with a malformed acquired_at = %+v, %v, want an error naming acquired_at", got, err)
	}
}

// TestADeferredWriteAsksTheEngineToActivateNothing: a write a sync defers
// (every write but its last) says so to the engine, a batch in its body and a
// value written alone in the query, and nothing else does; the engine's
// deferred answer is read as such.
func TestADeferredWriteAsksTheEngineToActivateNothing(t *testing.T) {
	for _, deferReload := range []bool{false, true} {
		t.Run(fmt.Sprintf("deferred %v", deferReload), func(t *testing.T) {
			reload := `null`
			if deferReload {
				reload = `{"deferred":true}`
			}
			f := newFakeEngine(t)
			f.handle("PUT /secrets", answer(http.StatusOK, `{"names":["K8S_A"],"read_by":{"K8S_A":[]},"reload":`+reload+`}`))
			batch, err := f.client().PutSecrets(context.Background(), map[string][]byte{storedName: []byte("v")}, deferReload)
			if err != nil {
				t.Fatal(err)
			}
			seen := f.only()
			if got := strings.Contains(string(seen.body), `"defer_reload":true`); got != deferReload {
				t.Errorf("the batch's body %s, want defer_reload %v", seen.body, deferReload)
			}
			if (batch.Reload != nil && batch.Reload.Deferred) != deferReload {
				t.Errorf("the batch's reload = %+v", batch.Reload)
			}

			f = newFakeEngine(t)
			f.handle("PUT /secrets/"+storedName, answer(http.StatusOK, `{"name":"K8S_A","read_by":[],"reload":`+reload+`}`))
			alone, err := f.client().WriteSecret(context.Background(), storedName, []byte{0xff}, deferReload)
			if err != nil {
				t.Fatal(err)
			}
			seen = f.only()
			if got := seen.query == "defer_reload=true"; got != deferReload {
				t.Errorf("the single write's query %q, want defer_reload %v", seen.query, deferReload)
			}
			if (alone.Reload != nil && alone.Reload.Deferred) != deferReload {
				t.Errorf("the single write's reload = %+v", alone.Reload)
			}
		})
	}
}

// TestInvitationsReadsEveryPage pins GET /iam/invitations?all=true: every
// page, followed by its next, open, expired and redeemed invitations alike,
// and no address read.
func TestInvitationsReadsEveryPage(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("GET /iam/invitations", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("all") != "true" {
			t.Errorf("the read asked for %q, want every invitation", r.URL.RawQuery)
		}
		switch r.URL.Query().Get("after") {
		case "":
			answer(http.StatusOK, `{"invitations":[{"id":"a","seat":"founder","state":"open",`+
				`"expires_at":"2026-12-09T08:00:00Z","email":"x@acme.example"}],"next":"a"}`)(w, r)
		case "a":
			answer(http.StatusOK, `{"invitations":[{"id":"b","seat":"bea","state":"expired"}]}`)(w, r)
		default:
			t.Errorf("the read asked after %q", r.URL.Query().Get("after"))
		}
	})
	got, err := f.client().Invitations(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []engine.Invitation{
		{ID: "a", Seat: "founder", State: engine.InvitationOpen, ExpiresAt: time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)},
		{ID: "b", Seat: "bea", State: engine.InvitationExpired},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Invitations() = %+v, want %+v", got, want)
	}
}

// TestOperateCapabilitiesReadsTheDocument pins GET /operate/capabilities: the
// versions and features the engine serves, under the client's credential.
func TestOperateCapabilitiesReadsTheDocument(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("GET /operate/capabilities", answer(http.StatusOK,
		`{"schema":1,"version":"v0.2.0","operate":["v1"],"features":["operate.health","operate.backup"]}`))
	got, err := f.client().OperateCapabilities(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := engine.OperateCapabilities{
		Schema: 1, Version: "v0.2.0", Versions: []string{"v1"}, Features: []string{"operate.health", "operate.backup"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("OperateCapabilities() = %+v, want %+v", got, want)
	}
	if auth := f.only().header.Get("Authorization"); auth != "Bearer "+testAuth {
		t.Errorf("Authorization = %q, want the client's credential", auth)
	}
}

// TestOperateCapabilitiesTellsTheRefusalsApart holds the two refusals of the
// operate routes apart: an unserved path (a caller outside the allowed
// sources, or an engine that grants none) and a credential the engine does
// not admit. A proxy's 404, which carries no code, is neither.
func TestOperateCapabilitiesTellsTheRefusalsApart(t *testing.T) {
	for _, c := range []struct {
		name         string
		status       int
		body         string
		noRoute, bad bool
	}{
		{"unserved", http.StatusNotFound, `{"error":"no_route"}`, true, false},
		{"credential refused", http.StatusUnauthorized, `{"error":"invalid_token"}`, false, true},
		{"a proxy's 404", http.StatusNotFound, `not found`, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeEngine(t)
			f.handle("GET /operate/capabilities", answer(c.status, c.body))
			_, err := f.client().OperateCapabilities(context.Background())
			if err == nil {
				t.Fatal("OperateCapabilities() succeeded on a refusal")
			}
			if errors.Is(err, engine.ErrNoRoute) != c.noRoute || errors.Is(err, engine.ErrUnauthorized) != c.bad {
				t.Errorf("OperateCapabilities() = %v: ErrNoRoute %v, ErrUnauthorized %v; want %v, %v",
					err, errors.Is(err, engine.ErrNoRoute), errors.Is(err, engine.ErrUnauthorized), c.noRoute, c.bad)
			}
		})
	}
}

// TestReadingThroughSendsTheStatusReadsToTheOperateRoutes pins what a client
// ReadingThrough an operate client reads: the health, the fleet and the
// integrations at their operate routes, with the operate credential, and
// nothing at the admin routes.
func TestReadingThroughSendsTheStatusReadsToTheOperateRoutes(t *testing.T) {
	const credential = "operate-credential-0123456789abcdefghijklmn"
	f := newFakeEngine(t)
	f.handle("GET /operate/v1/health", answer(http.StatusOK,
		`{"health":{"status":"ok","configured":true,"applied_epoch":7,"identity":"unclaimed"},"readiness":{}}`))
	f.handle("GET /operate/v1/fleet", answer(http.StatusOK, `{"this_node":"n1","nodes":[{"id":"n1"}]}`))
	f.handle("GET /operate/v1/integrations", answer(http.StatusOK,
		`{"integrations":[{"key":"github","state":"attention","label":"needs attention"}]}`))
	ctx := context.Background()
	c := f.client().ReadingThrough(engine.New(f.server.URL, credential))

	health, err := c.Health(ctx)
	if err != nil || health.AppliedEpoch != 7 || health.Identity != engine.IdentityUnclaimed || !health.Configured {
		t.Errorf("Health() = %+v, %v; want epoch 7, configured, unclaimed", health, err)
	}
	fleet, err := c.Fleet(ctx)
	if err != nil || len(fleet.Nodes) != 1 || fleet.Nodes[0].ID != "n1" {
		t.Errorf("Fleet() = %+v, %v; want node n1", fleet, err)
	}
	tools, err := c.Integrations(ctx)
	want := []engine.IntegrationStatus{{Key: "github", State: engine.IntegrationState("attention"), Label: "needs attention"}}
	if err != nil || !reflect.DeepEqual(tools, want) {
		t.Errorf("Integrations() = %+v, %v; want %+v", tools, err, want)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.seen {
		if !strings.HasPrefix(r.path, "/operate/v1/") || r.header.Get("Authorization") != "Bearer "+credential {
			t.Errorf("%s %s carried %q, want an operate route with the operate credential",
				r.method, r.path, r.header.Get("Authorization"))
		}
	}
}

// TestAFailedReadThroughTheOperateRoutesNamesItsRoute pins that a status read
// through the operate routes fails as an OperateReadError naming the route and
// the status it answered, still matching the refusal it wraps.
func TestAFailedReadThroughTheOperateRoutesNamesItsRoute(t *testing.T) {
	f := newFakeEngine(t)
	routes := []string{"/operate/v1/health", "/operate/v1/fleet", "/operate/v1/integrations"}
	for _, route := range routes {
		f.handle("GET "+route, answer(http.StatusUnauthorized, `{"error":"invalid_token"}`))
	}
	ctx := context.Background()
	c := f.client().ReadingThrough(engine.New(f.server.URL, "operate-credential-0123456789abcdefghijklmn"))
	_, healthErr := c.Health(ctx)
	_, fleetErr := c.Fleet(ctx)
	_, toolsErr := c.Integrations(ctx)
	for i, err := range []error{healthErr, fleetErr, toolsErr} {
		route := routes[i]
		failed, ok := errors.AsType[*engine.OperateReadError](err)
		if !ok || failed.Route != route || failed.StatusCode() != http.StatusUnauthorized {
			t.Errorf("reading %s answered %v, want an OperateReadError naming it with 401", route, err)
			continue
		}
		if !errors.Is(err, engine.ErrUnauthorized) {
			t.Errorf("reading %s answered %v, which no longer matches ErrUnauthorized", route, err)
		}
	}
}

// TestUsageTotalsReadsTheContract pins GET /operate/v1/usage/totals: the
// answer is read whole with the client's credential, and one outside the
// route's contract is ErrUsageTotalsMalformed rather than part of an answer.
func TestUsageTotalsReadsTheContract(t *testing.T) {
	const good = `{"source":"0f8e2c4a","epoch":"019a3f5e-7c41","observed_at":"2026-12-01T08:30:00.5Z",` +
		`"meters":[{"name":"agent_runs","total":4},{"name":"busy_seconds","total":75},{"name":"compute_seconds","total":0},` +
		`{"name":"llm_input_tokens","total":900}],"agents":[{"agent_id":"3f1c9a52-7d0e-5b8a-8f47-2a6d1e9b7c40",` +
		`"busy_seconds":70,"unknown":1},{"agent_id":"8a0e4b11-2c3d-5e6f-9a1b-4c7d2e8f0a63","busy_seconds":5}],` +
		`"agents_elided":2,"unknown":true}`
	f := newFakeEngine(t)
	f.handle("GET /operate/v1/usage/totals", answer(http.StatusOK, good))
	got, err := f.client().UsageTotals(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := engine.UsageTotals{Source: "0f8e2c4a", Epoch: "019a3f5e-7c41",
		ObservedAt: time.Date(2026, 12, 1, 8, 30, 0, 500_000_000, time.UTC),
		Meters: []engine.UsageMeter{{Name: "agent_runs", Total: 4}, {Name: "busy_seconds", Total: 75},
			{Name: "compute_seconds"}, {Name: "llm_input_tokens", Total: 900}},
		Agents: []engine.UsageAgent{{ID: "3f1c9a52-7d0e-5b8a-8f47-2a6d1e9b7c40", BusySeconds: 70},
			{ID: "8a0e4b11-2c3d-5e6f-9a1b-4c7d2e8f0a63", BusySeconds: 5}},
		AgentsElided: 2}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("UsageTotals() = %+v, want %+v", got, want)
	}
	if auth := f.only().header.Get("Authorization"); auth != "Bearer "+testAuth {
		t.Errorf("Authorization = %q, want the client's credential", auth)
	}

	const perSeatless = `{"source":"s","epoch":"e","observed_at":"2026-12-01T08:30:00Z","meters":[{"name":"runs","total":1}]}`
	f = newFakeEngine(t)
	f.handle("GET /operate/v1/usage/totals", answer(http.StatusOK, perSeatless))
	if got, err := f.client().UsageTotals(context.Background()); err != nil || got.Agents != nil || got.AgentsElided != 0 {
		t.Errorf("UsageTotals() of an engine that counts no agents = %+v, %v; want no agents", got, err)
	}

	for name, body := range map[string]string{
		"no source":        `{"source":"","epoch":"e","observed_at":"2026-12-01T08:30:00Z","meters":[]}`,
		"an epoch's space": `{"source":"s","epoch":"e 1","observed_at":"2026-12-01T08:30:00Z","meters":[]}`,
		"no observed_at":   `{"source":"s","epoch":"e","meters":[]}`,
		"a meter's case":   `{"source":"s","epoch":"e","observed_at":"2026-12-01T08:30:00Z","meters":[{"name":"Runs","total":1}]}`,
		"no total":         `{"source":"s","epoch":"e","observed_at":"2026-12-01T08:30:00Z","meters":[{"name":"runs"}]}`,
		"a negative total": `{"source":"s","epoch":"e","observed_at":"2026-12-01T08:30:00Z","meters":[{"name":"runs","total":-1}]}`,
		"a meter twice": `{"source":"s","epoch":"e","observed_at":"2026-12-01T08:30:00Z",` +
			`"meters":[{"name":"runs","total":1},{"name":"runs","total":2}]}`,
		"meters out of order": `{"source":"s","epoch":"e","observed_at":"2026-12-01T08:30:00Z",` +
			`"meters":[{"name":"runs","total":1},{"name":"calls","total":2}]}`,
		"no meter":         `{"source":"s","epoch":"e","observed_at":"2026-12-01T08:30:00Z","meters":[]}`,
		"meters absent":    `{"source":"s","epoch":"e","observed_at":"2026-12-01T08:30:00Z"}`,
		"the zero instant": `{"source":"s","epoch":"e","observed_at":"0001-01-01T00:00:00Z","meters":[{"name":"runs","total":1}]}`,
		"an instant not RFC 3339": `{"source":"s","epoch":"e","observed_at":"2026-12-01 08:30:00",` +
			`"meters":[{"name":"runs","total":1}]}`,
		"a source of 254 characters": `{"source":"` + strings.Repeat("s", 254) + `","epoch":"e",` +
			`"observed_at":"2026-12-01T08:30:00Z","meters":[{"name":"runs","total":1}]}`,
		"a total past int64": `{"source":"s","epoch":"e","observed_at":"2026-12-01T08:30:00Z",` +
			`"meters":[{"name":"runs","total":9223372036854775808}]}`,
		"a fractional total": `{"source":"s","epoch":"e","observed_at":"2026-12-01T08:30:00Z",` +
			`"meters":[{"name":"runs","total":1.5}]}`,
		"an exponent":    `{"source":"s","epoch":"e","observed_at":"2026-12-01T08:30:00Z","meters":[{"name":"runs","total":1e3}]}`,
		"a quoted total": `{"source":"s","epoch":"e","observed_at":"2026-12-01T08:30:00Z","meters":[{"name":"runs","total":"3"}]}`,
		"33 meters":      thirtyThreeMeters(),
		"an agent without an id": `{"source":"s","epoch":"e","observed_at":"2026-12-01T08:30:00Z",` +
			`"meters":[{"name":"runs","total":1}],"agents":[{"agent_id":"","busy_seconds":1}]}`,
		"an agent id of 37 bytes": `{"source":"s","epoch":"e","observed_at":"2026-12-01T08:30:00Z",` +
			`"meters":[{"name":"runs","total":1}],"agents":[{"agent_id":"` + strings.Repeat("a", 37) + `","busy_seconds":1}]}`,
		"an agent without seconds": `{"source":"s","epoch":"e","observed_at":"2026-12-01T08:30:00Z",` +
			`"meters":[{"name":"runs","total":1}],"agents":[{"agent_id":"a"}]}`,
		"an agent's negative seconds": `{"source":"s","epoch":"e","observed_at":"2026-12-01T08:30:00Z",` +
			`"meters":[{"name":"runs","total":1}],"agents":[{"agent_id":"a","busy_seconds":-1}]}`,
		"an agent's fractional seconds": `{"source":"s","epoch":"e","observed_at":"2026-12-01T08:30:00Z",` +
			`"meters":[{"name":"runs","total":1}],"agents":[{"agent_id":"a","busy_seconds":0.5}]}`,
		"an agent twice": `{"source":"s","epoch":"e","observed_at":"2026-12-01T08:30:00Z",` +
			`"meters":[{"name":"runs","total":1}],"agents":[{"agent_id":"a","busy_seconds":1},{"agent_id":"a","busy_seconds":2}]}`,
		"agents out of order": `{"source":"s","epoch":"e","observed_at":"2026-12-01T08:30:00Z",` +
			`"meters":[{"name":"runs","total":1}],"agents":[{"agent_id":"b","busy_seconds":1},{"agent_id":"a","busy_seconds":2}]}`,
		"a negative elision": `{"source":"s","epoch":"e","observed_at":"2026-12-01T08:30:00Z",` +
			`"meters":[{"name":"runs","total":1}],"agents":[],"agents_elided":-1}`,
		"a null elision": `{"source":"s","epoch":"e","observed_at":"2026-12-01T08:30:00Z",` +
			`"meters":[{"name":"runs","total":1}],"agents":[],"agents_elided":null}`,
		"4,097 agents": agentsPastTheBound(),
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeEngine(t)
			f.handle("GET /operate/v1/usage/totals", answer(http.StatusOK, body))
			if _, err := f.client().UsageTotals(context.Background()); !errors.Is(err, engine.ErrUsageTotalsMalformed) {
				t.Errorf("UsageTotals() = %v, want ErrUsageTotalsMalformed", err)
			}
		})
	}

	unserved := newFakeEngine(t)
	if _, err := unserved.client().UsageTotals(context.Background()); !errors.Is(err, engine.ErrNoRoute) {
		t.Errorf("UsageTotals() of an engine without the route = %v, want ErrNoRoute", err)
	}
}

// agentsPastTheBound is an answer listing one agent past the route's 4,096.
func agentsPastTheBound() string {
	agents := make([]string, 0, engine.MaxUsageAgents+1)
	for i := range engine.MaxUsageAgents + 1 {
		agents = append(agents, fmt.Sprintf(`{"agent_id":"a%05d","busy_seconds":%d}`, i, i))
	}
	return `{"source":"s","epoch":"e","observed_at":"2026-12-01T08:30:00Z","meters":[{"name":"runs","total":1}],` +
		`"agents":[` + strings.Join(agents, ",") + `]}`
}

// TestGaugesReadsTheContract pins GET /operate/v1/gauges: the operate
// credential, the three gauges and the instant read whatever else the answer
// lists, a 503 as ErrUnavailable, and an answer outside the route's contract
// as ErrGaugesMalformed rather than part of one.
func TestGaugesReadsTheContract(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("GET /operate/v1/gauges", answer(http.StatusOK,
		`{"observed_at":"2026-12-01T08:30:00.25Z","running_turns":2,"agent_seats":9,"people":0,"unknown":[1]}`))
	got, err := f.client().Gauges(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := engine.Gauges{ObservedAt: time.Date(2026, 12, 1, 8, 30, 0, 250_000_000, time.UTC), RunningTurns: 2,
		AgentSeats: 9}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Gauges() = %+v, want %+v", got, want)
	}
	if auth := f.only().header.Get("Authorization"); auth != "Bearer "+testAuth {
		t.Errorf("Authorization = %q, want the client's credential", auth)
	}

	for name, body := range map[string]string{
		"no observed_at":      `{"running_turns":0,"agent_seats":0,"people":0}`,
		"the zero instant":    `{"observed_at":"0001-01-01T00:00:00Z","running_turns":0,"agent_seats":0,"people":0}`,
		"no running turns":    `{"observed_at":"2026-12-01T08:30:00Z","agent_seats":0,"people":0}`,
		"no agent seats":      `{"observed_at":"2026-12-01T08:30:00Z","running_turns":0,"people":0}`,
		"no people":           `{"observed_at":"2026-12-01T08:30:00Z","running_turns":0,"agent_seats":0}`,
		"a negative gauge":    `{"observed_at":"2026-12-01T08:30:00Z","running_turns":-1,"agent_seats":0,"people":0}`,
		"a fractional gauge":  `{"observed_at":"2026-12-01T08:30:00Z","running_turns":0,"agent_seats":1.5,"people":0}`,
		"a quoted gauge":      `{"observed_at":"2026-12-01T08:30:00Z","running_turns":0,"agent_seats":0,"people":"3"}`,
		"a null gauge":        `{"observed_at":"2026-12-01T08:30:00Z","running_turns":null,"agent_seats":0,"people":0}`,
		"a gauge past int64":  `{"observed_at":"2026-12-01T08:30:00Z","running_turns":9223372036854775808,"agent_seats":0,"people":0}`,
		"an instant not 3339": `{"observed_at":"2026-12-01 08:30:00","running_turns":0,"agent_seats":0,"people":0}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeEngine(t)
			f.handle("GET /operate/v1/gauges", answer(http.StatusOK, body))
			if _, err := f.client().Gauges(context.Background()); !errors.Is(err, engine.ErrGaugesMalformed) {
				t.Errorf("Gauges() = %v, want ErrGaugesMalformed", err)
			}
		})
	}

	down := newFakeEngine(t)
	down.handle("GET /operate/v1/gauges", answer(http.StatusServiceUnavailable,
		`{"error":"unavailable","message":"The engine could not answer now."}`))
	if _, err := down.client().Gauges(context.Background()); !errors.Is(err, engine.ErrUnavailable) {
		t.Errorf("Gauges() of a node that cannot read a gauge = %v, want ErrUnavailable", err)
	}
	unserved := newFakeEngine(t)
	if _, err := unserved.client().Gauges(context.Background()); !errors.Is(err, engine.ErrNoRoute) {
		t.Errorf("Gauges() of an engine without the route = %v, want ErrNoRoute", err)
	}
}

// thirtyThreeMeters is an answer listing one meter past the route's 32.
func thirtyThreeMeters() string {
	meters := make([]string, 0, 33)
	for i := range 33 {
		meters = append(meters, fmt.Sprintf(`{"name":"m%02d","total":%d}`, i, i))
	}
	return `{"source":"s","epoch":"e","observed_at":"2026-12-01T08:30:00Z","meters":[` + strings.Join(meters, ",") + `]}`
}

// TestBackupReadsTheManifest pins POST /operate/v1/backup: the operate
// credential on a POST to the route, and the manifest's taken_at, finished_at
// and node_id read back, whatever else it lists.
func TestBackupReadsTheManifest(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("POST /operate/v1/backup", answer(http.StatusOK,
		`{"taken_at":"2026-12-04T03:00:00.250000000Z","finished_at":"2026-12-04T03:00:02Z","node_id":"node-0",`+
			`"engine_version":"v0.9.0","stores":[{"file":"store.db"}]}`))
	got, err := f.client().Backup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := engine.BackupTaken{
		TakenAt:        time.Date(2026, 12, 4, 3, 0, 0, 250_000_000, time.UTC),
		TakenAtRFC3339: "2026-12-04T03:00:00.250000000Z",
		FinishedAt:     time.Date(2026, 12, 4, 3, 0, 2, 0, time.UTC),
		NodeID:         "node-0",
	}
	if !got.TakenAt.Equal(want.TakenAt) || !got.FinishedAt.Equal(want.FinishedAt) || got.NodeID != want.NodeID {
		t.Errorf("Backup() = %+v, want %+v", got, want)
	}
	if got.TakenAtRFC3339 != want.TakenAtRFC3339 {
		t.Errorf("Backup() kept taken_at as %q, want the engine's %q verbatim", got.TakenAtRFC3339, want.TakenAtRFC3339)
	}
	if seen := f.only(); seen.header.Get("Authorization") != "Bearer "+testAuth || len(seen.body) != 0 {
		t.Errorf("Backup() sent Authorization %q and body %q, want the client's credential and no body",
			seen.header.Get("Authorization"), seen.body)
	}
}

// TestBackupWaitsPastTheSharedHeaderTimeout holds Backup to waiting for a
// backup that takes longer than the transport of the client it was built
// with allows for an answer's headers: the engine answers only once the
// backup is written, and a large store takes minutes.
func TestBackupWaitsPastTheSharedHeaderTimeout(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("POST /operate/v1/backup", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		answer(http.StatusOK, `{"taken_at":"2026-12-04T03:00:00Z","finished_at":"2026-12-04T03:00:09Z"}`)(w, r)
	})
	hurried := engine.NewHTTPClient()
	hurried.Timeout = 100 * time.Millisecond
	hurried.Transport.(*http.Transport).ResponseHeaderTimeout = 100 * time.Millisecond
	c := engine.New(f.server.URL, testAuth, engine.WithHTTPClient(hurried))
	if _, err := c.Backup(context.Background()); err != nil {
		t.Fatalf("Backup() = %v, want the slow backup's manifest", err)
	}
	if _, err := c.OperateCapabilities(context.Background()); err == nil {
		t.Fatal("the hurried client's other calls kept no bound; the test proves nothing")
	}
}

// TestBackupRefusalsCarryTheirCode keeps the two refusals a scheduler acts on
// apart, by the engine's code, and refuses a manifest without taken_at.
func TestBackupRefusalsCarryTheirCode(t *testing.T) {
	for _, c := range []struct {
		name, body, code string
		status           int
	}{
		{"another backup runs", `{"error":"backup_running","hint":"a backup is already running on this node"}`, engine.CodeBackupRunning, http.StatusConflict},
		{"the directory is full", `{"error":"backup_limit","hint":"move a backup out of operate.backup_dir"}`, engine.CodeBackupLimit, http.StatusConflict},
		{"no taken_at", `{"finished_at":"2026-12-04T03:00:09Z"}`, "", http.StatusOK},
		{"taken_at not a time", `{"taken_at":"yesterday","finished_at":"2026-12-04T03:00:09Z"}`, "", http.StatusOK},
		{"taken_at too long", `{"taken_at":"2026-12-04T03:00:00.` + strings.Repeat("0", 60) + `Z"}`, "", http.StatusOK},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeEngine(t)
			f.handle("POST /operate/v1/backup", answer(c.status, c.body))
			_, err := f.client().Backup(context.Background())
			if err == nil {
				t.Fatal("Backup() succeeded on a refusal")
			}
			if apiErr, ok := errors.AsType[*engine.APIError](err); ok {
				if apiErr.Code != c.code {
					t.Errorf("Backup() = %v with code %q, want %q", err, apiErr.Code, c.code)
				}
			} else if c.code != "" {
				t.Errorf("Backup() = %v, want an *APIError with code %q", err, c.code)
			}
		})
	}
}

// TestSetLimitsWritesBackWhatItRead pins GET and PUT /operate/v1/limits: the
// people and seat limits are written back as read, null included, another
// writer's notice byte for byte with the members this client does not know,
// no notices as [] rather than left out (which would keep them), and the
// storage limit never; a write that lost its race is ErrStaleVersion, and a
// proxy's 409 is not.
//
// Mutation: omit the notices when there are none, decode another writer's
// notice into its known fields alone, or send the storage limit, and this
// fails.
func TestSetLimitsWritesBackWhatItRead(t *testing.T) {
	const others = `{"id":"maint","kind":"maintenance","severity":"info","title":"Maintenance","link":"https://example.com/s"}`
	f := newFakeEngine(t)
	f.handle("GET /operate/v1/limits", answer(http.StatusOK, `{"max_people":25,"max_agent_seats":null,`+
		`"max_storage_bytes":1073741824,"storage_counts_backups":true,"notices":[`+others+`],"version":4,`+
		`"set_at":"2026-12-05T09:00:00Z","storage":{"bytes":1,"backup_bytes":0,"counted_at":"2026-12-05T09:00:00Z"}}`))
	f.handle("PUT /operate/v1/limits", answer(http.StatusOK, `{"max_people":25,"max_agent_seats":null,"notices":[],"version":5}`))
	c := f.client()
	read, err := c.Limits(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if read.MaxPeople == nil || *read.MaxPeople != 25 || read.MaxAgentSeats != nil || read.Version != 4 ||
		len(read.Notices) != 1 || read.Notices[0].ID != "maint" || read.Notices[0].Title != "Maintenance" {
		t.Fatalf("Limits() = %+v, want 25 people, no seat limit, version 4 and the notice maint", read)
	}
	ours := engine.Notice{ID: "ours", Kind: engine.NoticeLimit, Severity: engine.SeverityWarning, Title: "Paused"}
	read.Notices = append(read.Notices, ours)
	stored, err := c.SetLimits(context.Background(), &read)
	if err != nil || stored.Version != 5 {
		t.Fatalf("SetLimits() = %+v, %v; want the record as stored, at version 5", stored, err)
	}
	f.mu.Lock()
	sent := f.seen[1].body
	contentType := f.seen[1].header.Get("Content-Type")
	f.mu.Unlock()
	want := `{"max_people":25,"max_agent_seats":null,"notices":[` + others +
		`,{"id":"ours","kind":"limit","severity":"warning","title":"Paused"}],"version":4}`
	if string(sent) != want || contentType != "application/json" {
		t.Errorf("SetLimits() sent %s as %q, want %s as application/json", sent, contentType, want)
	}

	read.Notices = nil
	if _, err := c.SetLimits(context.Background(), &read); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	cleared := f.seen[2].body
	f.mu.Unlock()
	if !bytes.Contains(cleared, []byte(`"notices":[]`)) {
		t.Errorf("SetLimits() with no notices sent %s, want notices as [], which clears them", cleared)
	}

	for _, tc := range []struct {
		name, body string
		stale      bool
	}{
		{"the engine's", `{"error":"stale_version","message":"stale","version":6}`, true},
		{"a proxy's", `conflict`, false},
	} {
		raced := newFakeEngine(t)
		raced.handle("PUT /operate/v1/limits", answer(http.StatusConflict, tc.body))
		if _, err := raced.client().SetLimits(context.Background(), &read); errors.Is(err, engine.ErrStaleVersion) != tc.stale {
			t.Errorf("SetLimits() refused 409 by %s answer = %v, want ErrStaleVersion %t", tc.name, err, tc.stale)
		}
	}
}

// TestSetLimitsWritesTheHoldOnlyWhenAsked pins the hold on GET and PUT
// /operate/v1/limits: it is read with its reason and when it began, and a
// write names it only with WriteHold, by its reason alone (the engine refuses
// a write of since), null lifting it; left out, the engine keeps it, and an
// engine without operate.hold refuses the member.
//
// Mutation: always send the hold, send since, or send nothing for a lift,
// and this fails.
func TestSetLimitsWritesTheHoldOnlyWhenAsked(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("GET /operate/v1/limits", answer(http.StatusOK, `{"max_people":null,"max_agent_seats":null,`+
		`"notices":[],"hold":{"reason":"billing","since":"2026-12-05T09:00:00Z"},"version":4}`))
	f.handle("PUT /operate/v1/limits", answer(http.StatusOK, `{"max_people":null,"max_agent_seats":null,`+
		`"notices":[],"hold":null,"version":5}`))
	c := f.client()
	read, err := c.Limits(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if read.Hold == nil || read.Hold.Reason != engine.NoticeBilling ||
		!read.Hold.Since.Equal(time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)) || read.WriteHold {
		t.Fatalf("Limits() = %+v, want the billing hold since 09:00 and no write asked", read)
	}

	kept := read
	held := read
	held.Hold, held.WriteHold = &engine.Hold{Reason: engine.NoticeMaintenance, Since: time.Now()}, true
	lifted := read
	lifted.Hold, lifted.WriteHold = nil, true
	for i, tc := range []struct {
		name  string
		write engine.Limits
		want  string
	}{
		{"kept", kept, `{"max_people":null,"max_agent_seats":null,"notices":[],"version":4}`},
		{"held", held, `{"max_people":null,"max_agent_seats":null,"notices":[],"hold":{"reason":"maintenance"},"version":4}`},
		{"lifted", lifted, `{"max_people":null,"max_agent_seats":null,"notices":[],"hold":null,"version":4}`},
	} {
		stored, err := c.SetLimits(context.Background(), &tc.write)
		if err != nil || stored.Hold != nil || stored.Version != 5 {
			t.Fatalf("%s: SetLimits() = %+v, %v; want the record as stored, unheld at version 5", tc.name, stored, err)
		}
		f.mu.Lock()
		sent := f.seen[i+1].body
		f.mu.Unlock()
		if string(sent) != tc.want {
			t.Errorf("%s: SetLimits() sent %s, want %s", tc.name, sent, tc.want)
		}
	}
}

// TestSetLimitsWritesWithheldOnlyWhenAsked pins the withheld features and the
// plan page on GET and PUT /operate/v1/limits: they are read as the engine
// answers them, and a write names them only with WriteWithheld, both at once,
// none written as [] and null; left out, the engine keeps them, and an engine
// without operate.withheld refuses the members.
//
// Mutation: always send them, send one without the other, or leave either
// out of a write that clears it, and this fails.
func TestSetLimitsWritesWithheldOnlyWhenAsked(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("GET /operate/v1/limits", answer(http.StatusOK, `{"max_people":null,"max_agent_seats":null,`+
		`"notices":[],"hold":null,"withheld":["approvals","audit_log"],`+
		`"plan_page":"https://console.example.com/plan?c=1&d=2","version":4}`))
	f.handle("PUT /operate/v1/limits", answer(http.StatusOK, `{"max_people":null,"max_agent_seats":null,`+
		`"notices":[],"hold":null,"withheld":[],"plan_page":null,"version":5}`))
	c := f.client()
	read, err := c.Limits(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(read.Withheld, []engine.WithheldFeature{engine.WithheldApprovals, engine.WithheldAuditLog}) ||
		read.PlanPage != "https://console.example.com/plan?c=1&d=2" || read.WriteWithheld {
		t.Fatalf("Limits() = %+v, want approvals and audit_log withheld, the plan page, and no write asked", read)
	}

	kept := read
	changed := read
	changed.Withheld, changed.PlanPage, changed.WriteWithheld = []engine.WithheldFeature{engine.WithheldAuditExport},
		"https://console.example.com/p", true
	cleared := read
	cleared.Withheld, cleared.PlanPage, cleared.WriteWithheld = nil, "", true
	for i, tc := range []struct {
		name  string
		write engine.Limits
		want  string
	}{
		{"kept", kept, `{"max_people":null,"max_agent_seats":null,"notices":[],"version":4}`},
		{"changed", changed, `{"max_people":null,"max_agent_seats":null,"notices":[],` +
			`"withheld":["audit_export"],"plan_page":"https://console.example.com/p","version":4}`},
		{"cleared", cleared, `{"max_people":null,"max_agent_seats":null,"notices":[],` +
			`"withheld":[],"plan_page":null,"version":4}`},
	} {
		stored, err := c.SetLimits(context.Background(), &tc.write)
		if err != nil || len(stored.Withheld) != 0 || stored.PlanPage != "" || stored.Version != 5 {
			t.Fatalf("%s: SetLimits() = %+v, %v; want the record as stored, nothing withheld at version 5",
				tc.name, stored, err)
		}
		f.mu.Lock()
		sent := f.seen[i+1].body
		f.mu.Unlock()
		if string(sent) != tc.want {
			t.Errorf("%s: SetLimits() sent %s, want %s", tc.name, sent, tc.want)
		}
	}
}
