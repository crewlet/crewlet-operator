package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/crewlet/crewlet-operator/internal/engine"
)

// The limits as an operator of the engine reads them, written out: a limit
// changed in limits.go alone fails here.
const (
	headerLimit   = 65_536
	answerLimit   = 4_194_304
	documentLimit = 8_388_608
	valueLimit    = 262_144
	entryLimit    = 16_384
	refLimit      = 65_536
	depthLimit    = 1_000
	toolLimit     = 65_536
	requestLimit  = 8
)

// listOf is a JSON list of n times entry.
func listOf(n int, entry string) string {
	return "[" + strings.TrimSuffix(strings.Repeat(entry+",", n), ",") + "]"
}

// valuesOf is a JSON object of n values, itself included, beside those of
// first, its first members. No list of it is past its own limit.
func valuesOf(n int, first string) string {
	const lists = 15
	last := n - 1 - lists*(1+entryLimit) - 1
	var b strings.Builder
	for i := range lists {
		fmt.Fprintf(&b, `"more%d":%s,`, i, listOf(entryLimit, "1"))
	}
	return `{` + first + b.String() + `"last":` + listOf(last, "1") + `}`
}

// padded is the JSON object open, whose last member is an open string, filled
// up to size bytes.
func padded(open string, size int) string {
	return open + strings.Repeat("a", size-len(open)-len(`"}`)) + `"}`
}

// TestAnAnswerIsReadUpToItsLimit sends each route's answer at a limit, which
// is read, and one past it, which is an error that names the limit.
func TestAnAnswerIsReadUpToItsLimit(t *testing.T) {
	const (
		fleetRoute    = "GET /fleet"
		configRoute   = "GET /config"
		revisionRoute = "GET /config/revisions/rev-7"
	)
	fleet := func(c *engine.Client) error {
		_, err := c.Fleet(context.Background())
		return err
	}
	activeConfig := func(c *engine.Client) error {
		_, err := c.ActiveConfig(context.Background())
		return err
	}
	for _, c := range []struct {
		name  string
		route string
		// status is the answer's, 200 when 0.
		status int
		// body is an answer that is over the limit by over.
		body  func(over int) string
		call  func(*engine.Client) error
		limit int
		// reads is what the call's error says at the limit itself, where
		// the answer is one it reports; empty for none.
		reads string
	}{
		{
			name: "bytes", route: fleetRoute, call: fleet, limit: answerLimit,
			body: func(over int) string { return padded(`{"this_node":"`, answerLimit+over) },
		},
		{
			name: "bytes of the fleet's document", route: configRoute, call: activeConfig, limit: documentLimit,
			body: func(over int) string { return padded(`{"name":"`, documentLimit+over) },
		},
		{
			name: "bytes of a revision", route: revisionRoute, limit: documentLimit,
			body: func(over int) string {
				return padded(`{"revision_id":"rev-7","payload":{},"note":"`, documentLimit+over)
			},
			call: func(c *engine.Client) error {
				_, err := c.Revision(context.Background(), "rev-7")
				return err
			},
		},
		{
			name: "bytes of a check of a document", route: "PUT /config", limit: answerLimit,
			body: func(over int) string { return padded(`{"base_revision_id":"`, answerLimit+over) },
			call: func(c *engine.Client) error {
				_, err := c.ApplyConfig(context.Background(), engine.ApplyRequest{Document: []byte("name: A\n"), DryRun: true})
				return err
			},
		},
		{
			name: "values", route: fleetRoute, call: fleet, limit: valueLimit,
			body: func(over int) string { return valuesOf(valueLimit+over, "") },
		},
		{
			name: "values of the fleet's document", route: configRoute, call: activeConfig, limit: valueLimit,
			body: func(over int) string { return valuesOf(valueLimit+over, "") },
		},
		{
			name: "values of a refusal", route: fleetRoute, status: http.StatusConflict, call: fleet, limit: valueLimit,
			reads: "conflict",
			body:  func(over int) string { return valuesOf(valueLimit+over-1, `"error":"conflict",`) },
		},
		{
			name: "references of the fleet's document", route: configRoute, call: activeConfig, limit: refLimit,
			body: func(over int) string { return `{"mission":"` + strings.Repeat("${A}", refLimit+over) + `"}` },
		},
		{
			name: "entries of a list", route: fleetRoute, call: fleet, limit: entryLimit,
			body: func(over int) string { return `{"unmanned_roles":` + listOf(entryLimit+over, `"a\",[{"`) + `}` },
		},
		{
			name: "members of an object", route: fleetRoute, call: fleet, limit: entryLimit,
			body: func(over int) string {
				var b strings.Builder
				for i := range entryLimit + over {
					fmt.Fprintf(&b, `,"%d":1`, i)
				}
				return `{` + b.String()[1:] + `}`
			},
		},
		{
			name: "levels", route: fleetRoute, call: fleet, limit: depthLimit,
			body: func(over int) string {
				lists := depthLimit - 1 + over
				return `{"x":` + strings.Repeat("[", lists) + strings.Repeat("]", lists) + `}`
			},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, over := range []int{0, 1} {
				f := newFakeEngine(t)
				body := c.body(over)
				if !json.Valid([]byte(body)) {
					t.Fatal("the answer is not JSON; the test proves nothing")
				}
				f.handle(c.route, func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("ETag", `"rev-7"`)
					w.WriteHeader(max(c.status, http.StatusOK))
					_, _ = io.WriteString(w, body)
				})
				err := c.call(f.client())
				switch {
				case over == 1:
					if err == nil || !strings.Contains(err.Error(), "than "+strconv.Itoa(c.limit)) ||
						!strings.Contains(err.Error(), "the most this client reads") {
						t.Errorf("one past the limit: %v, want an error naming %d", err, c.limit)
					}
				case c.reads != "":
					if err == nil || !strings.Contains(err.Error(), c.reads) {
						t.Errorf("at the limit: %v, want the engine's refusal %q", err, c.reads)
					}
				case err != nil:
					t.Errorf("at the limit: %v, want it read", err)
				}
			}
		})
	}
}

// TestARefusalPastALimitIsStillARefusal reads the status and the headers of an
// engine's refusal whose body is past a limit.
func TestARefusalPastALimitIsStillARefusal(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("GET /fleet", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, padded(`{"error":"`, answerLimit+1))
	})
	_, err := f.client().Fleet(context.Background())
	apiErr, ok := errors.AsType[*engine.APIError](err)
	if !ok || !errors.Is(err, engine.ErrUnavailable) || apiErr.RetryAfter != 7*time.Second ||
		!strings.Contains(err.Error(), strconv.Itoa(answerLimit)) {
		t.Errorf("Fleet() = %v, want ErrUnavailable with its Retry-After, naming the limit", err)
	}
}

// TestAnAnswerPastALimitIsNoRefusal: the engine answered 200, so what the client
// did not read of it is no refusal of the engine's.
func TestAnAnswerPastALimitIsNoRefusal(t *testing.T) {
	f := newFakeEngine(t)
	f.handle("GET /fleet", answer(http.StatusOK, padded(`{"this_node":"`, answerLimit+1)))
	_, err := f.client().Fleet(context.Background())
	if _, refused := errors.AsType[*engine.APIError](err); err == nil || refused ||
		!strings.Contains(err.Error(), strconv.Itoa(answerLimit)) {
		t.Errorf("Fleet() = %#v, want an error that names the limit and is no *APIError", err)
	}
}

// TestADocumentIsSentWhereItCanBeReadBack sends a document at what the client
// reads back of one, with room for what the engine fills in, and none past it.
func TestADocumentIsSentWhereItCanBeReadBack(t *testing.T) {
	const filled = 4096
	for _, c := range []struct {
		name, document string
		sent           bool
	}{
		{"at the values", valuesOf(valueLimit-filled, ""), true},
		{"past the values", valuesOf(valueLimit-filled+1, ""), false},
		{"at the references", "mission: \"" + strings.Repeat("${A}", refLimit) + "\"\n", true},
		{"past the references", "mission: \"" + strings.Repeat("${A}", refLimit+1) + "\"\n", false},
		{"past the entries", "roles: " + listOf(entryLimit+1, "a") + "\n", false},
		{"that is not YAML", "name: [", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeEngine(t)
			f.handle("PUT /config", answer(http.StatusCreated, `{"revision_id":"r2","epoch":2}`))
			_, err := f.client().ApplyConfig(context.Background(), engine.ApplyRequest{Document: []byte(c.document)})
			tooLarge, ok := errors.AsType[*engine.DocumentTooLargeError](err)
			switch {
			case c.sent && (err != nil || f.requests() != 1):
				t.Errorf("ApplyConfig() = %v after %d requests, want it sent", err, f.requests())
			case !c.sent && (!ok || tooLarge.Unread == "" || f.requests() != 0):
				t.Errorf("ApplyConfig() = %v after %d requests, want a *DocumentTooLargeError naming the limit, and nothing sent",
					err, f.requests())
			case !c.sent && tooLarge.Error() != "the company document was not sent, since the operator could not read it back: "+
				tooLarge.Unread:
				t.Errorf("ApplyConfig() says %q, want it to say why the document was not sent", tooLarge)
			}
		})
	}
}

// TestAnAnswersHeadersAreReadUpToTheirLimit holds every request to it, a
// backup's included, whose client waits longer for them.
func TestAnAnswersHeadersAreReadUpToTheirLimit(t *testing.T) {
	calls := map[string]func(*engine.Client) error{
		"GET /fleet": func(c *engine.Client) error {
			_, err := c.Fleet(context.Background())
			return err
		},
		"POST /operate/v1/backup": func(c *engine.Client) error {
			_, err := c.Backup(context.Background())
			return err
		},
		"POST " + engine.OperatorMCPPath: func(c *engine.Client) error {
			_, err := c.PauseSeat(context.Background(), "ana", "", false)
			return err
		},
	}
	for route, call := range calls {
		t.Run(route, func(t *testing.T) {
			for _, tc := range []struct {
				size    int
				refused bool
			}{{headerLimit - 1024, false}, {headerLimit + 1024, true}} {
				f := newFakeEngine(t)
				f.handle(route, func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("X-Note", strings.Repeat("a", tc.size))
					_, _ = io.WriteString(w, `{}`)
				})
				err := call(f.client())
				if refused := err != nil && strings.Contains(err.Error(), "headers exceeded "+strconv.Itoa(headerLimit)); refused != tc.refused {
					t.Errorf("an answer with %d bytes of headers: %v, want it refused for them: %t", tc.size, err, tc.refused)
				}
			}
		})
	}
}

// TestAToolAnswerIsReadUpToItsLimit holds the answers of a tool call's session
// to their limit, whatever the status and the content type they come with.
func TestAToolAnswerIsReadUpToItsLimit(t *testing.T) {
	const jsonType = "application/json"
	for _, c := range []struct {
		name, contentType, open string
		status                  int
	}{
		{"an answer", jsonType, `{"jsonrpc":"2.0","note":"`, http.StatusOK},
		{"a refusal", jsonType, `{"jsonrpc":"2.0","note":"`, http.StatusBadRequest},
		{"an event stream", "text/event-stream", `data: {"jsonrpc":"2.0","note":"`, http.StatusOK},
	} {
		t.Run(c.name, func(t *testing.T) {
			for over, refused := range []bool{false, true} {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", c.contentType)
					w.WriteHeader(c.status)
					_, _ = io.WriteString(w, padded(c.open, toolLimit+over))
				}))
				_, err := engine.New(srv.URL, testAuth).PauseSeat(context.Background(), "ana", "", false)
				srv.Close()
				if err == nil {
					t.Fatal("PauseSeat() succeeded on an answer to no call; the test proves nothing")
				}
				if got := strings.Contains(err.Error(), "larger than "+strconv.Itoa(toolLimit)+" bytes"); got != refused {
					t.Errorf("an answer of %d bytes: %v, want it refused for its size: %t", toolLimit+over, err, refused)
				}
			}
		})
	}
}

// TestAToolCallsSessionHasALimitOfRequests answers a tool call's session with a
// stream that asks the client to answer pings beside the session's own four
// requests: as many as the limit leaves room for, and one more.
func TestAToolCallsSessionHasALimitOfRequests(t *testing.T) {
	for over, refused := range []bool{false, true} {
		var requests atomic.Int32
		full := make(chan struct{})
		id := regexp.MustCompile(`"id":(\d+)`)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if requests.Add(1) == requestLimit {
				close(full)
			}
			body, _ := io.ReadAll(r.Body)
			reply := func(result string) string {
				return `{"jsonrpc":"2.0","id":` + id.FindStringSubmatch(string(body))[1] + `,` + result + `}`
			}
			switch {
			case strings.Contains(string(body), `"method":"initialize"`):
				w.Header().Set("Content-Type", "text/event-stream")
				for i := range requestLimit - 4 + over {
					_, _ = fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"id\":%d,\"method\":\"ping\"}\n\n", 100+i)
				}
				_, _ = io.WriteString(w, "data: "+reply(`"result":{"protocolVersion":"2025-06-18","capabilities":{"tools":{}},"serverInfo":{"name":"e","version":"1"}}`)+"\n\n")
			case strings.Contains(string(body), `"method":"tools/call"`):
				// The call is answered once every ping has been.
				select {
				case <-full:
				case <-r.Context().Done():
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, reply(`"result":{"content":[{"type":"text","text":"{\"handle\":\"ana\",\"outcome\":\"applied\"}"}]}`))
			case strings.Contains(string(body), `"method":"server/discover"`):
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, reply(`"error":{"code":-32601,"message":"unknown method"}`))
			default:
				w.WriteHeader(http.StatusAccepted)
			}
		}))
		_, err := engine.New(srv.URL, testAuth).PauseSeat(context.Background(), "ana", "", false)
		srv.Close()
		if got := requests.Load(); got != requestLimit {
			t.Errorf("the engine was sent %d requests (%v), want %d", got, err, requestLimit)
		}
		if !refused && err != nil {
			t.Errorf("PauseSeat() at the limit = %v, want the engine's answer", err)
		}
	}
}

// TestInvitationsAreReadUpToTheirLimit reads a listing over its pages up to the
// limit, which holds over all of them.
func TestInvitationsAreReadUpToTheirLimit(t *testing.T) {
	const perPage = 128
	for over, refused := range []bool{false, true} {
		f := newFakeEngine(t)
		f.handle("GET /iam/invitations", func(w http.ResponseWriter, r *http.Request) {
			page, _ := strconv.Atoi(r.URL.Query().Get("after"))
			rows, next := perPage, strconv.Itoa(page+1)
			if page == entryLimit/perPage-1 {
				rows, next = perPage+over, ""
			}
			answer(http.StatusOK, `{"invitations":`+listOf(rows, `{"id":"a"}`)+`,"next":"`+next+`"}`)(w, r)
		})
		got, err := f.client().Invitations(context.Background())
		switch {
		case refused:
			if err == nil || !strings.Contains(err.Error(), "more than "+strconv.Itoa(entryLimit)+" invitations") {
				t.Errorf("Invitations() of one past the limit = %d of them, %v, want an error naming %d", len(got), err, entryLimit)
			}
		case err != nil || len(got) != entryLimit:
			t.Errorf("Invitations() at the limit = %d of them, %v, want all %d", len(got), err, entryLimit)
		}
	}
}

// roundTripper is an http.RoundTripper that is a function.
type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestInvitationsAreReadWithinOneTimeout reads a listing each page of which
// comes within DefaultTimeout and which goes on past it.
func TestInvitationsAreReadWithinOneTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		begin := time.Now()
		pages := 0
		slow := roundTripper(func(r *http.Request) (*http.Response, error) {
			pages++
			select {
			case <-r.Context().Done():
				return nil, r.Context().Err()
			case <-time.After(engine.DefaultTimeout / 3):
			}
			next := strconv.Itoa(pages)
			if pages == 10 {
				next = ""
			}
			return &http.Response{StatusCode: http.StatusOK, Request: r,
				Body: io.NopCloser(strings.NewReader(`{"invitations":[],"next":"` + next + `"}`))}, nil
		})
		c := engine.New("http://engine", testAuth, engine.WithHTTPClient(&http.Client{Transport: slow}))
		_, err := c.Invitations(context.Background())
		if took := time.Since(begin); !errors.Is(err, context.DeadlineExceeded) || took != engine.DefaultTimeout {
			t.Errorf("Invitations() = %v after %s, want it given up at %s", err, took, engine.DefaultTimeout)
		}
	})
}

// TestALargeCompanysAnswersAreRead reads the roster, the fleet and the secret
// store's listing of 4,096 seats, with what the engine says of each, on 1,000
// pods, and a document of 1,200 seats with every list of theirs full.
func TestALargeCompanysAnswersAreRead(t *testing.T) {
	const seats, nodes = 4096, 1000
	rows := func(n int, row string) string {
		out := make([]string, n)
		for i := range out {
			out[i] = strings.ReplaceAll(row, "#", strconv.Itoa(i))
		}
		return "[" + strings.Join(out, ",") + "]"
	}
	f := newFakeEngine(t)
	f.handle("GET /agents", answer(http.StatusOK, rows(seats, `{"activity":"idle","agent_id":"def8dc82-fcee-5d2e-934a-#",`+
		`"budget":null,"current_iteration":0,"current_phase":null,"handle":"seat-#","id":"seat-#","last_error":null,`+
		`"last_turn":null,"paused":{"by":"token:operator","at":"2026-06-08T07:30:02Z","reason":"`+strings.Repeat("a", 200)+`",`+
		`"stop_running":false},"provider_limit":null,"role":"Seat #","stopped_reason":null,"turns":[],`+
		`"waiting":{"priority":0,"background":0}}`)))
	f.handle("GET /fleet", answer(http.StatusOK, `{"nodes":`+rows(nodes, `{"admin":"serve","alarms":[],"appliers_ready":13,`+
		`"appliers_total":13,"broker":"member","config_epoch":3,"config_error":"","config_revision_id":"r","draining":false,`+
		`"id":"node-#","in_flight":0,"labels":{"crewlet.ai/pool":"general","crewlet.ai/seat":"seat-#"},"roles":["seats"],"seats":1,`+
		`"machine":{"cpu":{"cores":4,"limited":true,"used":0.19},"memory":{"total_bytes":8589934592,"used_bytes":317025672},`+
		`"volumes":[{"mount":"/","holds":["store","temp"],"total_bytes":832006885376,"used_bytes":198228176896}]}}`)+
		`,"seats":`+rows(seats, `{"handle":"seat-#","node":"node-#","epoch":7,"acquired_at":"2026-06-08T07:30:02Z"}`)+`}`))
	pauses, err := f.client().SeatPauses(context.Background())
	if err != nil || len(pauses) != seats {
		t.Errorf("SeatPauses() = %d seats, %v, want %d", len(pauses), err, seats)
	}
	fleet, err := f.client().Fleet(context.Background())
	if err != nil || len(fleet.Nodes) != nodes || len(fleet.Seats) != seats {
		t.Errorf("Fleet() = %d nodes and %d seats, %v, want %d and %d", len(fleet.Nodes), len(fleet.Seats), err, nodes, seats)
	}
	f.handle("GET /secrets", answer(http.StatusOK, `{"secrets":`+rows(3*seats, `{"name":"K8S_TOOL_#_AAAAAAAAAAAA","key_id":"k1",`+
		`"updated_at":"2026-06-08T07:30:02.123456789Z","updated_by":"token:operator","updated_by_kind":"operator",`+
		`"operator_id":"token:operator","source":"api","write_only":true}`)+`}`))
	secrets, err := f.client().ListSecrets(context.Background())
	if err != nil || len(secrets) != 3*seats {
		t.Errorf("ListSecrets() = %d values, %v, want %d", len(secrets), err, 3*seats)
	}
	list := listOf(32, `"Answers what it is asked."`)
	schedules := listOf(8, `{"name":"daily","cron":"0 9 * * 1","timezone":"UTC","task":"Look at the queue.","enabled":true}`)
	f.handle("GET /config", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("ETag", `"rev-7"`)
		_, _ = io.WriteString(w, `{"name":"Acme","roles":`+rows(1200, `{"name":"Seat #","handle":"seat-#","kind":"agent",`+
			`"goal":"Help.","responsibilities":`+list+`,"guidelines":`+list+`,"schedules":`+schedules+`}`)+`}`)
	})
	if _, err := f.client().ActiveConfig(context.Background()); err != nil {
		t.Errorf("ActiveConfig() = %v, want the document", err)
	}
}
