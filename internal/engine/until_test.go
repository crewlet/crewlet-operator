package engine_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/crewlet/crewlet-operator/internal/engine"
)

// takes is an engine that takes so long over each answer.
func takes(each time.Duration, sent *int) http.RoundTripper {
	return roundTripper(func(r *http.Request) (*http.Response, error) {
		*sent++
		select {
		case <-r.Context().Done():
			return nil, context.Cause(r.Context())
		case <-time.After(each):
		}
		return &http.Response{StatusCode: http.StatusOK, Request: r, Header: http.Header{},
			Body: io.NopCloser(strings.NewReader(`{}`))}, nil
	})
}

// TestRequestsAreOverTogether gives a client's requests ninety seconds together:
// those answered by then are read, the one under way ends then and says so, and
// none is sent after it, by the operate client it reads through either. A
// request that takes too long by itself ends at its own time, and says that.
func TestRequestsAreOverTogether(t *testing.T) {
	const together = 3 * engine.DefaultTimeout
	for _, through := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			sent := 0
			hc := &http.Client{Transport: takes(25*time.Second, &sent), Timeout: engine.DefaultTimeout}
			c := engine.New("http://engine", testAuth, engine.WithHTTPClient(hc)).Until(time.Now().Add(together))
			if through {
				c = engine.New("http://engine", testAuth, engine.WithHTTPClient(hc)).ReadingThrough(c)
			}
			began := time.Now()
			for i := range 3 {
				if _, err := c.Fleet(t.Context()); err != nil {
					t.Fatalf("request %d of three that fit = %v", i+1, err)
				}
			}
			_, err := c.Fleet(t.Context())
			if took := time.Since(began); !errors.Is(err, engine.ErrOutOfTime) || took != together {
				t.Errorf("the request under way at the end = %v after %s, want ErrOutOfTime at %s", err, took, together)
			}
			if _, err := c.Fleet(t.Context()); !errors.Is(err, engine.ErrOutOfTime) || sent != 4 || time.Since(began) != together {
				t.Errorf("a request after the end = %v, with %d sent; want ErrOutOfTime at once, and four", err, sent)
			}
		})
	}
	synctest.Test(t, func(t *testing.T) {
		sent := 0
		hc := &http.Client{Transport: takes(time.Hour, &sent), Timeout: engine.DefaultTimeout}
		began := time.Now()
		_, err := engine.New("http://engine", testAuth, engine.WithHTTPClient(hc)).Until(began.Add(together)).Fleet(t.Context())
		if took := time.Since(began); err == nil || errors.Is(err, engine.ErrOutOfTime) || took != engine.DefaultTimeout {
			t.Errorf("a request that takes too long = %v after %s, want its own timeout at %s", err, took, engine.DefaultTimeout)
		}
	})
}

// TestAnAnswerIsOverWithTheOthers cuts an answer whose body never ends.
func TestAnAnswerIsOverWithTheOthers(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("GET /fleet", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"nodes":[`)
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	})
	if _, err := f.client().Until(time.Now().Add(200 * time.Millisecond)).Fleet(t.Context()); !errors.Is(err, engine.ErrOutOfTime) {
		t.Errorf("Fleet() = %v, want ErrOutOfTime", err)
	}
}

// TestAToolCallIsOverWithTheOthers holds a tool call's whole session to the
// client's time: the call, and the request that ends the session, which the MCP
// client makes under no context of the caller's.
//
// Mutation: bound only the caller's context, and the request that ends the
// session holds the caller on.
func TestAToolCallIsOverWithTheOthers(t *testing.T) {
	id := regexp.MustCompile(`"id":(\d+)`)
	for _, c := range []struct {
		name string
		// held is what the engine answers never.
		held func(method, body string) bool
		// answer is the engine's to the call, and want what it makes.
		answer string
		want   func(error) bool
	}{
		{"the call", func(_, body string) bool { return strings.Contains(body, `"method":"tools/call"`) }, "",
			func(err error) bool { return errors.Is(err, engine.ErrOutOfTime) }},
		{"the session's end", func(method, _ string) bool { return method == http.MethodDelete },
			`{"content":[{"type":"text","text":"{\"handle\":\"ana\",\"outcome\":\"applied\"}"}]}`,
			func(err error) bool { return err == nil }},
		{"the session's end after a refusal", func(method, _ string) bool { return method == http.MethodDelete },
			`{"isError":true,"content":[{"type":"text","text":"no seat ana"}]}`,
			func(err error) bool {
				refused, ok := errors.AsType[*engine.ToolError](err)
				return ok && refused.Message == "no seat ana"
			}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var held atomic.Bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				reply := func(result string) {
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":`+id.FindStringSubmatch(string(body))[1]+`,`+result+`}`)
				}
				switch {
				case c.held(r.Method, string(body)):
					held.Store(true)
					<-r.Context().Done()
				case strings.Contains(string(body), `"method":"initialize"`):
					w.Header().Set("Mcp-Session-Id", "one")
					reply(`"result":{"protocolVersion":"2025-06-18","capabilities":{"tools":{}},"serverInfo":{"name":"e","version":"1"}}`)
				case strings.Contains(string(body), `"method":"tools/call"`):
					reply(`"result":` + c.answer)
				case strings.Contains(string(body), `"method":"server/discover"`):
					reply(`"error":{"code":-32601,"message":"unknown method"}`)
				default:
					w.WriteHeader(http.StatusAccepted)
				}
			}))
			defer srv.Close()
			const together = time.Second
			began := time.Now()
			_, err := engine.New(srv.URL, testAuth).Until(began.Add(together)).ResumeSeat(t.Context(), "ana")
			if took := time.Since(began); took < together || took > 3*together {
				t.Errorf("the call took %s, want it over at %s", took, together)
			}
			if !held.Load() || !c.want(err) {
				t.Errorf("ResumeSeat() = %v with the request held: %t; want the answer it had, or ErrOutOfTime", err, held.Load())
			}
		})
	}
}
