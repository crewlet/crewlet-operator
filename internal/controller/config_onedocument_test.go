package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/engine/enginetest"
	"github.com/crewlet/crewlet-operator/internal/render"
	"github.com/crewlet/crewlet-operator/internal/secretsync"
)

// noDocumentInWork fails the test where a document stays in work, so that
// nobody can take up another one, while the caller waits for what.
func noDocumentInWork(t *testing.T, what string) {
	t.Helper()
	// Another test of the package may be at work on one of its own.
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(time.Millisecond) {
		if engine.OneDocument.TryLock() {
			engine.OneDocument.Unlock()
			return
		}
		if time.Now().After(deadline) {
			t.Errorf("a company document is in work during %s, want it put away before", what)
			return
		}
	}
}

// TestOneDocumentIsWorkedOnAtATime: each function that renders a company
// document, unpacks one or compares it waits while another document is in work,
// and goes on once that is put away. A large document takes a lot of memory
// while it is compared, and the operator looks at several Companies at once.
//
// Mutation: have any of them go on beside another, and this fails.
func TestOneDocumentIsWorkedOnAtATime(t *testing.T) {
	const document = `{"name":"Nimbus","mission":"${A}","roles":[{"handle":"ana","kind":"human"}]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"base_revision_id":"r1"}`))
	}))
	t.Cleanup(server.Close)
	company := &crewletaiv1alpha1.Company{Namespace: testTenant, Name: companyName,
		Spec: crewletaiv1alpha1.CompanySpec{CompanyName: companyDisplayName}}
	in := &render.Input{Company: company, Class: &crewletaiv1alpha1.EngineClass{}, StoreName: secretsync.StoreName}
	for name, work := range map[string]func() error{
		"render.Company": func() error {
			_, err := render.Company(in)
			return err
		},
		"render.ReportedOf": func() error {
			render.ReportedOf(in)
			return nil
		},
		"render.StartValuesOf": func() error {
			render.StartValuesOf(in)
			return nil
		},
		"render.Diff": func() error {
			_, err := render.Diff([]byte("name: Nimbus\n"), []byte(document))
			return err
		},
		"render.PlacementOf": func() error {
			_, err := render.PlacementOf([]byte(document))
			return err
		},
		"render.RolePlacements": func() error {
			_, err := render.RolePlacements([]byte(document))
			return err
		},
		"render.HumanSeatsOf": func() error {
			_, err := render.HumanSeatsOf([]byte(document))
			return err
		},
		"storeReferences": func() error {
			storeReferences([]byte(document))
			return nil
		},
		"storeNamesIn": func() error {
			storeNamesIn([]byte(document))
			return nil
		},
		"Client.ApplyConfig": func() error {
			_, err := engine.New(server.URL, "token").ApplyConfig(t.Context(), engine.ApplyRequest{Document: []byte(document), DryRun: true})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			done := make(chan error, 1)
			engine.OneDocument.Lock()
			go func() { done <- work() }()
			var early bool
			select {
			case <-done:
				early = true
			case <-time.After(100 * time.Millisecond):
			}
			engine.OneDocument.Unlock()
			if early {
				t.Fatal("it worked on a document beside another one, want it to wait")
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("it failed, so the test proves nothing: %v", err)
				}
			case <-time.After(time.Minute):
				t.Fatal("it still waits once the other document is put away")
			}
		})
	}
}

// TestNoDocumentIsInWorkWhileALookWaits: a look has no document in work at any of
// its requests to the engine, nor at any of its calls of the API server, so an
// engine that is slow to answer holds up nobody else's document.
//
// Mutation: keep a document in work over the read of the secret sync's state, over
// the request that writes a document, or over a write of a status, and this fails.
func TestNoDocumentIsInWorkWhileALookWaits(t *testing.T) {
	e := enginetest.Start(t)
	front := newSlowEngine(t, e.URL)
	front.before = func(r *http.Request) { noDocumentInWork(t, r.Method+" "+r.URL.Path) }
	front.answers(everyRequest)
	r, cluster, req := slowCompany(t, &enginesAt{at: e, url: front.URL, http: engine.NewHTTPClient()})
	calls, statuses := 0, 0
	called := func(what string) {
		calls++
		noDocumentInWork(t, what)
	}
	watched := interceptor.NewClient(cluster.(client.WithWatch), interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			called("a read of the API server's")
			return c.Get(ctx, key, obj, opts...)
		},
		List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			called("a list of the API server's")
			return c.List(ctx, list, opts...)
		},
		Apply: func(ctx context.Context, c client.WithWatch, obj runtime.ApplyConfiguration, opts ...client.ApplyOption) error {
			called("a write to the API server")
			return c.Apply(ctx, obj, opts...)
		},
		SubResourcePatch: func(ctx context.Context, c client.Client, name string, obj client.Object, patch client.Patch, opts ...client.SubResourcePatchOption) error {
			statuses++
			noDocumentInWork(t, "a write of a status")
			return c.SubResource(name).Patch(ctx, obj, patch, opts...)
		},
	})
	r.Client, r.APIReader = watched, watched
	for range 2 {
		if _, err := r.Reconcile(t.Context(), req); err != nil {
			t.Fatal(err)
		}
	}
	seen := front.requests()
	for _, want := range []string{"GET /config", "PUT /config (dry run)", "PUT /config"} {
		if !slices.Contains(seen, want) {
			t.Errorf("the looks sent %v and no %s; the test proves nothing about it", seen, want)
		}
	}
	if calls == 0 || statuses == 0 {
		t.Errorf("the looks called the API server %d times and wrote %d statuses; the test proves nothing about it", calls, statuses)
	}
}

// TestNoDocumentIsInWorkWhileOneIsRead: a document whose engine stops halfway
// through sending it is not in work yet, whichever revision it is.
//
// Mutation: have the client keep a document in work while it reads one, and this
// fails.
func TestNoDocumentIsInWorkWhileOneIsRead(t *testing.T) {
	halfway := func(w http.ResponseWriter, r *http.Request) {
		body := `{"revision_id":"r1","payload":{"name":"Nimbus"}}`
		w.Header().Set("ETag", `"r1"`)
		_, _ = w.Write([]byte(body[:len(body)/2]))
		_ = http.NewResponseController(w).Flush()
		// Long enough for the client to be reading what is there.
		time.Sleep(100 * time.Millisecond)
		noDocumentInWork(t, "the rest of "+r.URL.Path)
		_, _ = w.Write([]byte(body[len(body)/2:]))
	}
	server := httptest.NewServer(http.HandlerFunc(halfway))
	t.Cleanup(server.Close)
	c := engine.New(server.URL, "token")
	if active, err := c.ActiveConfig(t.Context()); err != nil || !strings.Contains(string(active.Document), "Nimbus") {
		t.Errorf("ActiveConfig() = %s, %v; want the document whole", active.Document, err)
	}
	if revision, err := c.Revision(t.Context(), "r1"); err != nil || !strings.Contains(string(revision.Document), "Nimbus") {
		t.Errorf("Revision() = %s, %v; want the document whole", revision.Document, err)
	}
}
