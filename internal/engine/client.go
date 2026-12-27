// Package engine is a typed client for the API of a Crewlet engine: its
// probes, the company document and its history under /config, the encrypted
// secret store under
// /secrets, the integration status under /integrations, the fleet's nodes and
// seat leases under /fleet, and its seats' pauses, read from its roster and
// changed through the pause tools of its operator catalogue over MCP (see
// SeatPauses).
//
// It speaks the engine's API as the engine documents it
// (docs/reference/api-endpoints.md in github.com/crewlet/crewlet) and maps
// every refusal onto a typed error: a refused document becomes a
// *ValidationError whose problems carry their place in the document, one
// refused for its size a *DocumentTooLargeError naming the sizes, a write
// that takes a held human seat away a *SeatHeldError, a lost compare-and-set
// matches ErrRevisionAdvanced, a limits write another writer got in before
// ErrStaleVersion, a refused token ErrUnauthorized, a token the
// engine will not let do this ErrForbidden, a write a managed document
// refuses this token ErrConfigManaged, a revision the engine cannot open
// ErrRevisionUnreadable, a request the engine could not answer now
// ErrUnavailable, a draining or unconfigured engine ErrNotReady, and anything
// else an *APIError with the engine's code and message.
//
// No error this package returns carries a secret value: the engine never
// echoes one, and a secret written with WriteSecret or PutSecrets travels
// only in the request body, which no error, log line or wrap here includes.
package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// DefaultTimeout bounds one request, connection to last byte, when the caller's
// context sets no earlier deadline.
//
// Every call here is small and answered from the engine's own state: the
// largest is a whole company document, of which the engine reads at most 4 MiB
// in a request and validates in well under a second. Thirty seconds is the
// engine's own bound on
// reading a request body, so a request that takes longer is one the engine
// itself has given up on; waiting past it would only hold a reconcile worker.
const DefaultTimeout = 30 * time.Second

// headerContentType is the header that says what a request's body is, and
// contentJSON its value for a JSON one.
const (
	headerContentType = "Content-Type"
	contentJSON       = "application/json"
)

// configPath is the route of the fleet's company document.
const configPath = "/config"

// secretName is the grammar the engine keys its secret store by: an
// environment-variable name, because that is what a ${NAME} in the company
// document resolves through.
var secretName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Client talks to one engine's API. It is safe for concurrent use.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
	// operate, when set, reads the engine's health, fleet and integrations
	// through its operate routes (ReadingThrough).
	operate *Client
	// end is when every request of c is over, answered or not, zero for no
	// end but each request's own (Until).
	end time.Time
}

// Until returns a copy of c whose requests are all over by end, answered or
// not: one under way then ends with ErrOutOfTime, and one made later is not
// sent. Each keeps its own DefaultTimeout besides. It is how a caller bounds
// what one engine takes of its time by more than one request at once, while its
// own context, and what else it does under it, goes on.
func (c *Client) Until(end time.Time) *Client {
	until := *c
	until.end = end
	return &until
}

// bounded is ctx ending at c.end with the cause ErrOutOfTime.
func (c *Client) bounded(ctx context.Context) (context.Context, context.CancelFunc) {
	if c.end.IsZero() {
		return ctx, func() {}
	}
	return context.WithDeadlineCause(ctx, c.end, ErrOutOfTime)
}

// outOfTime is err, which ended what was asked of the engine, as ErrOutOfTime
// where the client's time is over: the transport reports that in words of its
// own, as it does a request that took too long by itself. The clock says it, and
// not a context, since those of one call reach the same end one after another. A
// refusal is an answer, whatever ended after it.
func (c *Client) outOfTime(what string, err error) error {
	if err == nil || c.end.IsZero() || time.Now().Before(c.end) {
		return err
	}
	if _, refused := errors.AsType[*ToolError](err); refused {
		return err
	}
	if _, refused := errors.AsType[*APIError](err); refused {
		return err
	}
	return fmt.Errorf("%s: %w", what, ErrOutOfTime)
}

// ReadingThrough returns a copy of c that reads the engine's health, fleet and
// integrations through the operate routes with op, a client holding the
// operate credential, and everything else as c does. It is how the operator
// reads a company's status without the admin token's reads.
func (c *Client) ReadingThrough(op *Client) *Client {
	through := *c
	through.operate = op
	return &through
}

// operatePrefix is the path of version 1 of the engine's operate routes.
const operatePrefix = "/operate/v1/"

// Option configures a Client.
type Option func(*Client)

// WithHTTPClient makes the Client send its requests through hc instead of its
// own, for a caller that needs its own transport (TLS, a test server's client).
// hc's Timeout then bounds each request in place of DefaultTimeout.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) { c.http = hc }
}

// New returns a client for the engine whose API is served at baseURL (such as
// http://nimbus-engine.tenant.svc:8080), authenticating with token, one of the
// bearer tokens in the engine's Tier A api.auth.tokens.
//
// A baseURL that does not parse is reported by the first call, so a caller
// building clients from objects under reconciliation reports it there, against
// the object, rather than at construction.
func New(baseURL, token string, opts ...Option) *Client {
	c := &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		http:    NewHTTPClient(),
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// NewHTTPClient returns the HTTP client a Client uses unless WithHTTPClient
// gives it another: net/http's default transport with every phase of a
// connection bounded, under DefaultTimeout for the whole request, and an
// answer's headers held to 64 KiB (maxHeaderBytes).
//
// A caller that builds a Client per request, as a reconciler does for each
// engine it reaches, passes one NewHTTPClient to all of them with
// WithHTTPClient, so that they share one pool of connections instead of
// each leaving its own idle connections behind.
func NewHTTPClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	transport.TLSHandshakeTimeout = 5 * time.Second
	transport.ResponseHeaderTimeout = DefaultTimeout
	transport.MaxResponseHeaderBytes = maxHeaderBytes
	// One engine per Client, so a reconcile that makes several calls in a
	// row reuses one connection rather than opening one per call.
	transport.MaxIdleConnsPerHost = 4
	return &http.Client{Transport: transport, Timeout: DefaultTimeout, CheckRedirect: refuseRedirects}
}

// refuseRedirects makes a redirect the answer, which the call then reports.
//
// The engine never redirects its API, and what answers at an engine's
// address is not to be trusted to: a data pod's address is a name behind a
// headless Service that a tenant's own pod can answer at. Following a 307 or
// 308 would send the request on to wherever it pointed, with the request's
// body (a company document, or a credential for the engine's secret store),
// and net/http keeps the Authorization header on a redirect to the same host.
func refuseRedirects(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// Ready reports whether the engine is ready for work: nil when its /ready
// answers 200, a *NotReadyError (matching ErrNotReady) naming the engine's
// reason when it answers 503 — starting, draining, unconfigured, shed, stuck
// or estate_behind among them.
//
// An engine with no company yet is not ready ("unconfigured"), yet it serves
// /config so that the first company can be applied: a caller about to apply
// the first document waits for the engine to answer, not for Ready.
//
// An engine that cannot be reached returns the transport's error, which does
// not match ErrNotReady: "not up" and "up, and not taking work" call for
// different responses.
func (c *Client) Ready(ctx context.Context) error {
	resp, err := c.roundTrip(ctx, request{method: http.MethodGet, path: "/ready"})
	if err != nil {
		return err
	}
	switch resp.status {
	case http.StatusOK:
		return nil
	case http.StatusServiceUnavailable:
		var body struct {
			Reason string `json:"reason"`
		}
		if json.Unmarshal(resp.body, &body) == nil && body.Reason != "" {
			return &NotReadyError{Reason: body.Reason}
		}
	}
	return resp.refusal()
}

// Health returns what the engine's /health says about the answering node:
// its status and config posture, the activation epoch it has applied, and
// whether the company has its first person. Its alarms are read off the
// fleet ([Client.Fleet]), every node's, never one node's count.
//
// Read through the operate routes (ReadingThrough), it is GET
// /operate/v1/health, whose health is the body /health answers.
func (c *Client) Health(ctx context.Context) (Health, error) {
	type body struct {
		Status       string `json:"status"`
		Configured   bool   `json:"configured"`
		Posture      string `json:"posture"`
		AppliedEpoch int64  `json:"applied_epoch"`
		Identity     string `json:"identity"`
	}
	var answer body
	if c.operate != nil {
		var wrapped struct {
			Health body `json:"health"`
		}
		r := request{method: http.MethodGet, path: operatePrefix + "health"}
		if err := c.operate.call(ctx, r, http.StatusOK, &wrapped); err != nil {
			return Health{}, &OperateReadError{Route: r.path, Err: err}
		}
		answer = wrapped.Health
	} else if err := c.call(ctx, request{method: http.MethodGet, path: "/health"}, http.StatusOK, &answer); err != nil {
		return Health{}, err
	}
	return Health{
		Status: answer.Status, Configured: answer.Configured, Posture: Posture(answer.Posture),
		AppliedEpoch: answer.AppliedEpoch, Identity: answer.Identity,
	}, nil
}

// Fleet returns the engine's view of its fleet, GET /fleet: every live node
// with its roles, labels, last apply, the revision it runs and the one it
// would start on, which node holds each seat's lease, and the agent seats no
// live node may run.
//
// Every node answers the same, read from the coordination store's lease
// table rather than from the node that served the request, so the answer
// describes the whole company whichever data pod the operator reaches. A
// lease table the engine cannot read is its 503, an *APIError, never an
// empty Fleet: "no node is live" is a claim, and a store blip is not
// evidence for it.
//
// Read through the operate routes (ReadingThrough), it is GET
// /operate/v1/fleet, the same answer whole.
func (c *Client) Fleet(ctx context.Context) (Fleet, error) {
	if c.operate != nil {
		fleet, err := c.operate.fleet(ctx, operatePrefix+"fleet")
		if err != nil {
			return Fleet{}, &OperateReadError{Route: operatePrefix + "fleet", Err: err}
		}
		return fleet, nil
	}
	return c.fleet(ctx, "/fleet")
}

// fleet reads the fleet at path, /fleet or its operate route.
func (c *Client) fleet(ctx context.Context, path string) (Fleet, error) {
	var answer struct {
		ThisNode string `json:"this_node"`
		Nodes    []struct {
			ID         string            `json:"id"`
			Roles      []string          `json:"roles"`
			Broker     string            `json:"broker"`
			Labels     map[string]string `json:"labels"`
			Seats      int               `json:"seats"`
			StateLogs  int               `json:"appliers_total"`
			Epoch      int64             `json:"config_epoch"`
			RevisionID string            `json:"config_revision_id"`
			Serving    string            `json:"config_serving_revision_id"`
			Boots      string            `json:"config_boot_revision_id"`
			Status     string            `json:"config_status"`
			Error      string            `json:"config_error"`
			// Absent where the node has evaluated no table yet.
			Alarms *[]fleetAlarm `json:"alarms"`
		} `json:"nodes"`
		// Absent where no node has judged them yet.
		Alarms     *[]fleetAlarm `json:"alarms"`
		MoreAlarms int           `json:"alarms_more"`
		Seats      []struct {
			Handle     string `json:"handle"`
			Node       string `json:"node"`
			Epoch      int64  `json:"epoch"`
			AcquiredAt string `json:"acquired_at"`
		} `json:"seats"`
		// Only the handle of an unplaceable seat is read: the engine
		// renders its placement for a person, and the operator knows
		// where it placed the seat.
		Unplaceable []struct {
			Handle string `json:"handle"`
		} `json:"unplaceable"`
		UnmannedRoles []string `json:"unmanned_roles"`
		TargetEpoch   int64    `json:"target_epoch"`
		Activation    *struct {
			RevisionID string `json:"revision_id"`
			Epoch      int64  `json:"epoch"`
		} `json:"activation"`
	}
	if err := c.call(ctx, request{method: http.MethodGet, path: path}, http.StatusOK, &answer); err != nil {
		return Fleet{}, err
	}
	f := Fleet{ThisNode: answer.ThisNode, UnmannedRoles: answer.UnmannedRoles, TargetEpoch: answer.TargetEpoch,
		MoreAlarms: answer.MoreAlarms}
	if a := answer.Activation; a != nil && a.RevisionID != "" {
		f.Activation = &Activation{RevisionID: a.RevisionID, Epoch: a.Epoch}
	}
	own, err := alarmsOf(answer.Alarms)
	if err != nil {
		return Fleet{}, fmt.Errorf("GET %s: %w", path, err)
	}
	f.Alarms = own
	for i := range answer.Nodes {
		n := &answer.Nodes[i]
		alarms, err := alarmsOf(n.Alarms)
		if err != nil {
			return Fleet{}, fmt.Errorf("GET %s: node %q: %w", path, n.ID, err)
		}
		node := FleetNode{
			ID: n.ID, Roles: n.Roles, Broker: BrokerKind(n.Broker), Labels: n.Labels, Seats: n.Seats,
			StateLogs: n.StateLogs, Alarms: alarms,
			Apply: ApplyRecord{
				Epoch: n.Epoch, RevisionID: n.RevisionID, Status: ApplyStatus(n.Status), Error: n.Error, Serving: n.Serving,
				Boots: n.Boots,
			},
		}
		f.Nodes = append(f.Nodes, node)
	}
	for _, s := range answer.Seats {
		lease := SeatLease{Handle: s.Handle, Node: s.Node, Epoch: s.Epoch}
		if s.AcquiredAt != "" {
			at, err := time.Parse(time.RFC3339Nano, s.AcquiredAt)
			if err != nil {
				return Fleet{}, fmt.Errorf("GET %s: seat %q: acquired_at %q is not an RFC 3339 time: %w",
					path, s.Handle, s.AcquiredAt, err)
			}
			lease.AcquiredAt = at
		}
		f.Seats = append(f.Seats, lease)
	}
	for _, u := range answer.Unplaceable {
		f.Unplaceable = append(f.Unplaceable, u.Handle)
	}
	return f, nil
}

// fleetAlarm is one alarm as the engine's fleet lists it.
type fleetAlarm struct {
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	Since string `json:"since"`
}

// alarmsOf is listed as the caller reads it: nil where the engine has not judged them, and
// empty where it found none.
func alarmsOf(listed *[]fleetAlarm) ([]FleetAlarm, error) {
	if listed == nil {
		return nil, nil
	}
	out := make([]FleetAlarm, 0, len(*listed))
	for _, a := range *listed {
		alarm := FleetAlarm{Kind: a.Kind, Name: a.Name}
		if a.Since != "" {
			at, err := time.Parse(time.RFC3339Nano, a.Since)
			if err != nil {
				return nil, fmt.Errorf("alarm %q: since %q is not an RFC 3339 time: %w", a.Kind, a.Since, err)
			}
			alarm.Since = at
		}
		out = append(out, alarm)
	}
	return out, nil
}

// ActiveConfig returns the fleet's company document, GET /config, redacted,
// with its revision: the revision the fleet's activation pointer names, which
// every node answers the same whatever it runs itself. What each node runs is
// FleetNode.Apply.Serving, and what it would start on FleetNode.Apply.Boots:
// a node applies the fleet's revision asynchronously, and one that refuses it
// goes on running the revision it ran before, and starts on the revision its
// own store names where that store outlives a restart, as a data pod's does
// (a seat pod's does not: it starts on nothing and applies the fleet's
// revision). Before the first apply it fails with ErrNoActiveRevision, and
// on an engine that cannot open the fleet's revision with
// ErrRevisionUnreadable, which names it (Unsealed reads the one a whole
// document replaces).
//
// An engine that cannot read the activation pointer from its coordination
// store answers 503 with a Retry-After, which is ErrUnavailable: "the fleet
// has no company" would send the next write to replace the one it runs, so
// the engine does not guess, and neither does a caller. Ask again.
//
// It is one request, GET /config alone: the epoch a node has applied is
// Health's AppliedEpoch, which a caller reads where it compares it, after its
// own write, so a read of the document does not pay for a /health read
// nothing compares.
func (c *Client) ActiveConfig(ctx context.Context) (ActiveConfig, error) {
	resp, err := c.roundTrip(ctx, request{
		// JSON, the form the engine answers unless it is asked for YAML, and
		// the one Revision's document has: its values are counted before
		// anybody decodes it (checkValues).
		method: http.MethodGet, path: configPath,
	})
	if err != nil {
		return ActiveConfig{}, err
	}
	if resp.status != http.StatusOK {
		return ActiveConfig{}, resp.refusal()
	}
	// The engine names the revision only in the ETag: the document is the
	// body, whole, so that it can be sent back as it is.
	revision := revisionOfETag(resp.header.Get("ETag"))
	if revision == "" {
		return ActiveConfig{}, fmt.Errorf("GET /config: the engine answered without an ETag naming the active revision; "+
			"is %s a Crewlet engine, and not a proxy that strips headers?", c.baseURL)
	}
	if !json.Valid(resp.body) {
		return ActiveConfig{}, fmt.Errorf("GET /config: the engine's %d answer is not the JSON this client reads", resp.status)
	}
	return ActiveConfig{RevisionID: revision, Document: resp.body}, nil
}

// Revision returns one revision of the company document,
// GET /config/revisions/{id}, redacted as ActiveConfig's document is: every
// reference written as a whole ${NAME} stays as it is written. The answering
// node reads it from its own history, which holds every revision the fleet's
// pointer named while the node ran on its present store, and which the
// node's retention sweep prunes by that node's marks alone: it keeps a
// revision created or last activated within the engine's revision retention
// (over a year), and, whatever their age, the revision the answering node
// boots on, the fleet's revision as that node last saw it, and the ancestors
// of each as far as their parent links reach. Whether another node runs or
// boots on a revision does not enter into it, so a revision another node
// runs that is off those chains and older than the retention, or one from
// before the answering node's store began, is not there: an *APIError with
// status 404, as is every revision the node does not hold. The operator's
// secret sync reads that as a revision it cannot read, and keeps every value
// in the store for the nodes that run it or start on it
// (secretsync.Desired.KeepUnread).
//
// It is how a caller reads a revision some node runs or would start on that
// is no longer the fleet's (FleetNode.Apply.Serving, FleetNode.Apply.Boots):
// the document of a node that refused the fleet's revision, which it goes on
// running, and the one a node starts on where its store outlives a restart,
// as a data pod's does.
func (c *Client) Revision(ctx context.Context, id string) (Revision, error) {
	if id == "" || strings.ContainsAny(id, "/?#%") {
		// The id becomes a path segment; one that is not a single segment
		// would address another route.
		return Revision{}, fmt.Errorf("revision id %q is not one the engine mints", id)
	}
	var answer struct {
		RevisionID string          `json:"revision_id"`
		Payload    json.RawMessage `json:"payload"`
	}
	if err := c.call(ctx, request{method: http.MethodGet, path: "/config/revisions/" + id}, http.StatusOK, &answer); err != nil {
		return Revision{}, err
	}
	if answer.RevisionID != id || len(answer.Payload) == 0 || bytes.Equal(answer.Payload, []byte("null")) {
		return Revision{}, fmt.Errorf("GET /config/revisions/%s: the engine answered revision %q with no document; "+
			"is %s a Crewlet engine?", id, answer.RevisionID, c.baseURL)
	}
	return Revision{ID: answer.RevisionID, Document: answer.Payload}, nil
}

// ApplyConfig replaces the engine's company document with req.Document, or,
// with req.DryRun, checks that it would.
//
// A document the engine refuses fails with a *ValidationError locating each
// problem; one it refuses for its size, the dry run as the write, with a
// *DocumentTooLargeError: sealed as the activation's body, the document is
// past what one value of the engine's coordination store holds, whose sizes
// the engine names, or req.Document is past what the engine reads of one
// request, which it names no size for, so the error names the bytes sent. The
// same error, naming the limit, is a document this client could not read back
// (checkSent), which it does not send. A
// dry run checks req.Summary as its write does, against what the activation
// pointer carries, so one that is to decide what its write would carries the
// write's. A stale req.IfMatch, or a write that lost a race with another
// writer, with ErrRevisionAdvanced (a 412 when req.IfMatch is set, a 409 when
// it is not); req.CreateOnly on a configured engine with ErrAlreadyConfigured;
// a write while the engine cannot open the fleet's revision, which the write
// reads first, with ErrRevisionUnreadable, except over one stored without a
// seal (Unsealed), which the write (a dry run included) replaces, reading
// nothing from it: that revision stays the write's base, so a req.IfMatch is
// judged against it as against any other, and a write without one replaces
// it unconditionally; and a write whose activation the engine sent and could
// not confirm with ErrUnavailable naming the revision it stored, which
// UnconfirmedActivation reads. The fleet may run that revision or may not: the
// caller keeps it until a read of the fleet's activation (Fleet.Activation)
// says which, and sends the write again, on the condition it was first sent
// on, only once that read shows the fleet still runs the revision the write
// was built on.
func (c *Client) ApplyConfig(ctx context.Context, req ApplyRequest) (ApplyResult, error) {
	if req.IfMatch != "" && req.CreateOnly {
		return ApplyResult{}, errors.New("apply the company document: IfMatch and CreateOnly are mutually exclusive: " +
			"a write cannot require both a particular active revision and none at all")
	}
	if err := checkSent(req.Document); err != nil {
		return ApplyResult{}, fmt.Errorf("PUT /config: %w", &DocumentTooLargeError{
			DocumentBytes: len(req.Document), Unread: err.Error(),
		})
	}
	header := http.Header{headerContentType: {"application/yaml"}}
	if req.Summary != "" {
		header.Set("X-Summary", req.Summary)
	}
	switch {
	case req.IfMatch != "":
		// A strong entity tag, the form the engine's ETag takes.
		header.Set("If-Match", `"`+req.IfMatch+`"`)
	case req.CreateOnly:
		header.Set("If-None-Match", "*")
	}
	r := request{method: http.MethodPut, path: configPath, header: header, body: req.Document}
	if req.DryRun {
		r.query = url.Values{"dry_run": {"true"}}
		var checked struct {
			BaseRevisionID string    `json:"base_revision_id"`
			Warnings       []warning `json:"warnings"`
		}
		if err := c.call(ctx, r, http.StatusOK, &checked); err != nil {
			return ApplyResult{}, sentDocument(err, r)
		}
		return ApplyResult{BaseRevisionID: checked.BaseRevisionID, Warnings: messages(checked.Warnings)}, nil
	}
	var applied struct {
		RevisionID string    `json:"revision_id"`
		Epoch      int64     `json:"epoch"`
		Warnings   []warning `json:"warnings"`
	}
	if err := c.call(ctx, r, http.StatusCreated, &applied); err != nil {
		return ApplyResult{}, sentDocument(err, r)
	}
	return ApplyResult{RevisionID: applied.RevisionID, Epoch: applied.Epoch, Warnings: messages(applied.Warnings)}, nil
}

// sentDocument is err, the engine's answer to r, a write whose body is a whole
// company document, with the engine's refusal of that body for its size read
// as the refusal of the document it carries: a *DocumentTooLargeError naming
// the bytes r sent. The engine answers a body past what it reads of one
// request 413 body_too_large naming no sizes, which on another route refuses
// another value (a secret's), so only the caller that sent a document can say
// it was the document. Every other error is returned as it is: a refusal that
// names the sizes is a *DocumentTooLargeError already, and a 413 something in
// front of the engine wrote, which names no code, says nothing of what the
// engine read.
func sentDocument(err error, r request) error {
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusRequestEntityTooLarge || apiErr.Code != codeBodyTooLarge {
		return err
	}
	return fmt.Errorf("%s %s: %w", r.method, r.path, &DocumentTooLargeError{DocumentBytes: len(r.body)})
}

// ReloadConfig activates the fleet's document again, unchanged, as a new
// revision (POST /config/reload), with summary as its summary when it is not
// empty.
//
// It is the engine's own gesture for a value its secret store holds that the
// running document references: the engine reads the store only when a
// revision activates, so a value written or removed since changes nothing it
// runs until one does. Nothing is sent but the request, so nothing the
// operator renders reaches the engine through it, and the caller names no
// revision: the engine stores again whichever revision the fleet's activation
// pointer names when the request lands, built on it, and activates it with a
// compare-and-set against that pointer, so a write landing inside the request
// fails it with ErrRevisionAdvanced, as any write that lost a race does. An
// engine with no active document fails with ErrNoActiveRevision, and one whose
// document, sealed, is past what one value of its coordination store holds
// with a *DocumentTooLargeError naming the sizes. The revision activated again
// carries summary in place of the one it was stored with.
func (c *Client) ReloadConfig(ctx context.Context, summary string) (ApplyResult, error) {
	header := http.Header{}
	if summary != "" {
		header.Set("X-Summary", summary)
	}
	var reloaded struct {
		RevisionID string    `json:"revision_id"`
		Epoch      int64     `json:"epoch"`
		Warnings   []warning `json:"warnings"`
	}
	if err := c.call(ctx, request{method: http.MethodPost, path: "/config/reload", header: header}, http.StatusCreated, &reloaded); err != nil {
		return ApplyResult{}, err
	}
	return ApplyResult{RevisionID: reloaded.RevisionID, Epoch: reloaded.Epoch, Warnings: messages(reloaded.Warnings)}, nil
}

// warning is the part of an engine warning this client reports.
type warning struct {
	Message string `json:"message"`
}

func messages(warnings []warning) []string {
	out := make([]string, 0, len(warnings))
	for _, w := range warnings {
		out = append(out, w.Message)
	}
	return out
}

// ListSecrets lists the values in the engine's encrypted secret store, by name.
// The engine never returns a value here.
func (c *Client) ListSecrets(ctx context.Context) ([]SecretInfo, error) {
	var listing struct {
		Secrets []struct {
			Name       string    `json:"name"`
			KeyID      string    `json:"key_id"`
			UpdatedAt  time.Time `json:"updated_at"`
			UpdatedBy  string    `json:"updated_by"`
			OperatorID string    `json:"operator_id"`
			Source     string    `json:"source"`
		} `json:"secrets"`
	}
	if err := c.call(ctx, request{method: http.MethodGet, path: "/secrets"}, http.StatusOK, &listing); err != nil {
		return nil, err
	}
	out := make([]SecretInfo, 0, len(listing.Secrets))
	for _, s := range listing.Secrets {
		out = append(out, SecretInfo{
			Name: s.Name, KeyID: s.KeyID, UpdatedAt: s.UpdatedAt, UpdatedBy: s.UpdatedBy,
			OperatorID: s.OperatorID, Source: s.Source,
		})
	}
	return out, nil
}

// PutSecret stores or rotates the value of name in the engine's encrypted
// secret store: WriteSecret, for a caller that needs no more than whether it
// was stored.
func (c *Client) PutSecret(ctx context.Context, name string, value []byte) error {
	_, err := c.WriteSecret(ctx, name, value, false)
	return err
}

// WriteSecret stores or rotates the value of name in the engine's encrypted
// secret store (PUT /secrets/{name}). When the active revision reads name,
// the engine re-activates it in the same request, so that a ${name} in the
// running document resolves to the new value from then on, and answers 200
// whatever that re-activation did: SecretsWritten.Reload says. The engine
// records who wrote it from the credential this client authenticates with,
// never from anything the request says: see SecretInfo.OperatorID.
//
// The value is the request body, sent as raw bytes: the engine stores exactly
// what it receives, and an encoding step in between is a credential the
// vendor then refuses. So this is the write for a value that is not UTF-8,
// which PutSecrets cannot carry. Nothing this returns contains it.
//
// With deferReload the engine seals the value and re-activates nothing
// (`?defer_reload=true`): SecretsWritten.Reload is Deferred, and ReadBy says
// what a later re-activation reaches. It is for a writer that re-activates
// once, at its last request, for every value it wrote.
func (c *Client) WriteSecret(ctx context.Context, name string, value []byte, deferReload bool) (SecretsWritten, error) {
	if err := checkSecretName(name); err != nil {
		return SecretsWritten{}, err
	}
	var query url.Values
	if deferReload {
		query = url.Values{"defer_reload": {"true"}}
	}
	var answer struct {
		Name   string        `json:"name"`
		ReadBy []string      `json:"read_by"`
		Reload *reloadAnswer `json:"reload"`
	}
	if err := c.call(ctx, request{
		method: http.MethodPut, path: "/secrets/" + name, query: query,
		header: http.Header{headerContentType: {"application/octet-stream"}},
		body:   value,
	}, http.StatusOK, &answer); err != nil {
		return SecretsWritten{}, err
	}
	return SecretsWritten{
		Names: []string{name}, ReadBy: map[string][]string{name: answer.ReadBy}, Reload: answer.Reload.reload(),
	}, nil
}

// MaxSecretBatch is the most values one PutSecrets writes: the engine
// refuses a `PUT /secrets` body naming more.
const MaxSecretBatch = 64

// PutSecrets stores or rotates every value of values in the engine's
// encrypted secret store in one request (PUT /secrets), and re-activates the
// active revision once if it reads any of them. A rotation of several
// credentials is then one activation, never a series that runs a mix of the
// old and the new values. The engine answers 200 whatever the
// re-activation did: SecretsWritten.Reload says, and is nil when nothing
// reads any of the names.
//
// It writes 1 to MaxSecretBatch values, each named in the store's grammar
// and valid UTF-8, since the body is JSON and a JSON string cannot carry
// other bytes unchanged (WriteSecret can); anything else is refused before a
// request is sent. The engine refuses the whole body when it refuses any
// value, so a failed batch may have sealed none of them, or, for an error
// inside the engine, some. Nothing this returns contains a value.
//
// With deferReload the engine seals the values and re-activates nothing
// (`defer_reload`), as WriteSecret's deferReload says.
func (c *Client) PutSecrets(ctx context.Context, values map[string][]byte, deferReload bool) (SecretsWritten, error) {
	if len(values) == 0 || len(values) > MaxSecretBatch {
		return SecretsWritten{}, fmt.Errorf("write %d secrets in one request: the engine takes 1 to %d",
			len(values), MaxSecretBatch)
	}
	body := struct {
		Values      map[string]string `json:"values"`
		DeferReload bool              `json:"defer_reload,omitempty"`
	}{Values: make(map[string]string, len(values)), DeferReload: deferReload}
	for name, value := range values {
		if err := checkSecretName(name); err != nil {
			return SecretsWritten{}, err
		}
		if !utf8.Valid(value) {
			return SecretsWritten{}, fmt.Errorf("the value of secret %s is not UTF-8, which a JSON body cannot carry "+
				"unchanged: write it alone, as raw bytes", name)
		}
		body.Values[name] = string(value)
	}
	// A map of strings encodes without fail.
	encoded, _ := json.Marshal(body)
	var answer struct {
		Names  []string            `json:"names"`
		ReadBy map[string][]string `json:"read_by"`
		Reload *reloadAnswer       `json:"reload"`
	}
	if err := c.call(ctx, request{
		method: http.MethodPut, path: "/secrets",
		header: http.Header{headerContentType: {contentJSON}},
		body:   encoded,
	}, http.StatusOK, &answer); err != nil {
		return SecretsWritten{}, err
	}
	return SecretsWritten{Names: answer.Names, ReadBy: answer.ReadBy, Reload: answer.Reload.reload()}, nil
}

// SaveSeatCredentials hands the engine what the seat with the handle signs in
// with at a connected module (POST /setup/integrations/{connection}/inputs),
// by the module's setting each answers, and returns the names it keeps them
// under. The engine asks the app whose they are first. It answers a credential
// it does not take, and an app that gave no answer, with an *APIError whose
// Code is CodeInvalidInput, and keeps nothing then. Nothing this returns
// contains a value.
func (c *Client) SaveSeatCredentials(
	ctx context.Context, connection, handle string, values map[string][]byte,
) ([]string, error) {
	body := struct {
		Seat    string            `json:"seat"`
		Values  map[string]string `json:"values"`
		Summary string            `json:"summary"`
	}{Seat: handle, Values: make(map[string]string, len(values)), Summary: "Credentials from the Seat's Secrets"}
	for setting, value := range values {
		if !utf8.Valid(value) {
			return nil, fmt.Errorf("the value for %s is not UTF-8, which a JSON body cannot carry unchanged", setting)
		}
		body.Values[setting] = string(value)
	}
	// Strings and a map of them encode without fail.
	encoded, _ := json.Marshal(body)
	var answer struct {
		Secrets []string `json:"wrote_secrets"`
	}
	if err := c.call(ctx, request{
		method: http.MethodPost, path: "/setup/integrations/" + url.PathEscape(connection) + "/inputs",
		header: http.Header{headerContentType: {contentJSON}},
		body:   encoded,
	}, http.StatusCreated, &answer); err != nil {
		return nil, err
	}
	return answer.Secrets, nil
}

// reloadAnswer is the engine's `reload` in the answer of a write through
// /secrets, as it writes it.
type reloadAnswer struct {
	RevisionID       string `json:"revision_id"`
	Epoch            int64  `json:"epoch"`
	Error            string `json:"error"`
	Detail           string `json:"detail"`
	StoredRevisionID string `json:"stored_revision_id"`
	Node             string `json:"node"`
	Deferred         bool   `json:"deferred"`
}

// reload is the Reload r says, nil for the engine's null.
func (r *reloadAnswer) reload() *Reload {
	if r == nil {
		return nil
	}
	return &Reload{
		RevisionID: r.RevisionID, Epoch: r.Epoch, Error: r.Error, Detail: r.Detail,
		StoredRevisionID: r.StoredRevisionID, Node: r.Node, Deferred: r.Deferred,
	}
}

// DeleteSecret removes name from the engine's secret store, and reports
// whether there was a value to remove and what that did to the running
// company. Removing a name that is not there is not an error.
//
// When the active revision reads name and a value was removed, the engine
// re-activates that revision in the same request, so that it runs without
// the value from then on, and answers 200 whatever the re-activation did:
// SecretRemoved.Reload says.
func (c *Client) DeleteSecret(ctx context.Context, name string) (SecretRemoved, error) {
	if err := checkSecretName(name); err != nil {
		return SecretRemoved{}, err
	}
	var answer struct {
		Removed bool          `json:"removed"`
		ReadBy  []string      `json:"read_by"`
		Reload  *reloadAnswer `json:"reload"`
	}
	if err := c.call(ctx, request{method: http.MethodDelete, path: "/secrets/" + name}, http.StatusOK, &answer); err != nil {
		return SecretRemoved{}, err
	}
	return SecretRemoved{Removed: answer.Removed, ReadBy: answer.ReadBy, Reload: answer.Reload.reload()}, nil
}

// checkSecretName refuses a name the engine's store cannot hold before it
// reaches a URL. The name becomes a path segment, and one such as "../config"
// would otherwise address another route with the value as its body.
func checkSecretName(name string) error {
	if !secretName.MatchString(name) {
		return fmt.Errorf("secret name %q is not an environment-variable name (letters, digits and underscores, "+
			"not starting with a digit), which is the only kind the engine's secret store holds", name)
	}
	return nil
}

// Invitations returns every invitation the engine's identity directory still
// holds, open, expired and redeemed alike, GET /iam/invitations?all=true page
// by page. It reads no address: the operator only learns where an invitation
// stands.
//
// The pages are read as one answer is: within DefaultTimeout together, and to
// maxListEntries invitations, past which it fails.
func (c *Client) Invitations(ctx context.Context) ([]Invitation, error) {
	ctx, cancel := context.WithTimeout(ctx, DefaultTimeout)
	defer cancel()
	var out []Invitation
	after := ""
	for {
		query := url.Values{"all": {strconv.FormatBool(true)}}
		if after != "" {
			query.Set("after", after)
		}
		var page struct {
			Invitations []struct {
				ID        string    `json:"id"`
				Seat      string    `json:"seat"`
				State     string    `json:"state"`
				ExpiresAt time.Time `json:"expires_at"`
			} `json:"invitations"`
			Next string `json:"next"`
		}
		r := request{method: http.MethodGet, path: "/iam/invitations", query: query}
		if err := c.call(ctx, r, http.StatusOK, &page); err != nil {
			return nil, err
		}
		if len(out)+len(page.Invitations) > maxListEntries {
			return nil, fmt.Errorf("GET /iam/invitations: the engine lists more than %d invitations, the most this client reads",
				maxListEntries)
		}
		for _, row := range page.Invitations {
			out = append(out, Invitation{ID: row.ID, Seat: row.Seat, State: row.State, ExpiresAt: row.ExpiresAt})
		}
		if page.Next == "" || page.Next == after {
			return out, nil
		}
		after = page.Next
	}
}

// OperateCapabilities returns what the engine serves on its operate routes,
// GET /operate/capabilities. The client's token must be the operate
// credential: the engine refuses every other bearer there (ErrUnauthorized),
// and answers a caller outside the grant's allowed sources, or any caller of
// an engine that grants none, as an unserved path (ErrNoRoute).
func (c *Client) OperateCapabilities(ctx context.Context) (OperateCapabilities, error) {
	var answer struct {
		Schema   int      `json:"schema"`
		Version  string   `json:"version"`
		Operate  []string `json:"operate"`
		Features []string `json:"features"`
	}
	if err := c.call(ctx, request{method: http.MethodGet, path: "/operate/capabilities"}, http.StatusOK, &answer); err != nil {
		return OperateCapabilities{}, err
	}
	return OperateCapabilities{
		Schema: answer.Schema, Version: answer.Version, Versions: answer.Operate, Features: answer.Features,
	}, nil
}

// BackupTimeout bounds POST /operate/v1/backup. The engine answers it only
// once the backup is written and verified, which for a large store takes
// minutes, so the call is not held to DefaultTimeout; the engine finishes a
// backup whose caller hung up all the same.
const BackupTimeout = time.Hour

// Backup has the engine take a backup into its operate backup directory,
// POST /operate/v1/backup, and returns what its manifest says of it. The
// client's token must be the operate credential, as for
// OperateCapabilities. The call waits for the backup to finish, up to ctx's
// deadline or BackupTimeout, whichever is sooner, so a caller makes it off
// any loop that must stay responsive. A refusal is an *APIError whose Code
// names it: backup_running while another backup runs on the node,
// backup_limit while the directory holds its limit of backups not yet moved
// away.
func (c *Client) Backup(ctx context.Context) (BackupTaken, error) {
	ctx, cancel := context.WithTimeout(ctx, BackupTimeout)
	defer cancel()
	long, done := c.unhurried()
	defer done()
	var manifest struct {
		TakenAt    string    `json:"taken_at"`
		FinishedAt time.Time `json:"finished_at"`
		NodeID     string    `json:"node_id"`
	}
	if err := long.call(ctx, request{method: http.MethodPost, path: operatePrefix + "backup"}, http.StatusOK,
		&manifest); err != nil {
		return BackupTaken{}, err
	}
	takenAt, err := time.Parse(time.RFC3339Nano, manifest.TakenAt)
	switch {
	case manifest.TakenAt == "":
		return BackupTaken{}, fmt.Errorf("POST %sbackup: the engine's manifest names no taken_at", operatePrefix)
	case err != nil || len(manifest.TakenAt) > maxTakenAtLength:
		return BackupTaken{}, fmt.Errorf("POST %sbackup: the engine's taken_at %.80q is not an RFC 3339 time", operatePrefix,
			manifest.TakenAt)
	}
	return BackupTaken{TakenAt: takenAt, TakenAtRFC3339: manifest.TakenAt, FinishedAt: manifest.FinishedAt,
		NodeID: manifest.NodeID}, nil
}

// maxTakenAtLength bounds a backup's taken_at: RFC 3339 to the nanosecond,
// with an offset, is 35 characters.
const maxTakenAtLength = 64

// unhurried is c with no bound on the wait for an answer's headers but the
// request's context: the shared transport gives up on those after
// DefaultTimeout. Its own copy of the transport is closed by done.
func (c *Client) unhurried() (*Client, func()) {
	long := *c
	transport, ok := c.http.Transport.(*http.Transport)
	if !ok {
		long.http = &http.Client{Transport: c.http.Transport, CheckRedirect: refuseRedirects}
		return &long, func() {}
	}
	clone := transport.Clone()
	clone.ResponseHeaderTimeout = 0
	long.http = &http.Client{Transport: clone, CheckRedirect: refuseRedirects}
	return &long, clone.CloseIdleConnections
}

// The grammar GET /operate/v1/usage/totals holds its answer to.
var (
	usageEpoch     = regexp.MustCompile(`^[A-Za-z0-9._-]{1,63}$`)
	usageMeterName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
)

// maxUsageMeters is the most meters an answer lists.
const maxUsageMeters = 32

// UsageTotals returns the company's cumulative usage, GET
// /operate/v1/usage/totals, which an engine serves when it announces
// FeatureUsageTotals. The client's token must be the operate credential, as
// for OperateCapabilities. An answer outside the route's contract (a total
// that is no whole number of at least 0 and at most the int64 range, no
// meter, no instant, an agent listed twice or past MaxUsageAgents) is
// ErrUsageTotalsMalformed, never part of one. An answer that lists no agents
// is an engine that counts no busy time per agent.
func (c *Client) UsageTotals(ctx context.Context) (UsageTotals, error) {
	var answer struct {
		Source     string `json:"source"`
		Epoch      string `json:"epoch"`
		ObservedAt string `json:"observed_at"`
		Meters     []struct {
			Name  string          `json:"name"`
			Total json.RawMessage `json:"total"`
		} `json:"meters"`
		Agents []struct {
			ID          string          `json:"agent_id"`
			BusySeconds json.RawMessage `json:"busy_seconds"`
		} `json:"agents"`
		AgentsElided json.RawMessage `json:"agents_elided"`
	}
	if err := c.call(ctx, request{method: http.MethodGet, path: operatePrefix + "usage/totals"}, http.StatusOK,
		&answer); err != nil {
		return UsageTotals{}, err
	}
	malformed := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s", ErrUsageTotalsMalformed, fmt.Sprintf(format, args...))
	}
	observed, err := time.Parse(time.RFC3339Nano, answer.ObservedAt)
	switch {
	case answer.Source == "" || len(answer.Source) > 253:
		return UsageTotals{}, malformed("source %q is not 1 to 253 characters", answer.Source)
	case !usageEpoch.MatchString(answer.Epoch):
		return UsageTotals{}, malformed("epoch %q is outside its grammar", answer.Epoch)
	case err != nil:
		return UsageTotals{}, malformed("observed_at %q is not RFC 3339", answer.ObservedAt)
	case observed.IsZero():
		return UsageTotals{}, malformed("observed_at %q is the zero instant", answer.ObservedAt)
	case len(answer.Meters) == 0:
		return UsageTotals{}, malformed("no meter is listed")
	case len(answer.Meters) > maxUsageMeters:
		return UsageTotals{}, malformed("%d meters, past the %d the route lists", len(answer.Meters), maxUsageMeters)
	case len(answer.Agents) > MaxUsageAgents:
		return UsageTotals{}, malformed("%d agents, past the %d the route lists", len(answer.Agents), MaxUsageAgents)
	}
	out := UsageTotals{Source: answer.Source, Epoch: answer.Epoch, ObservedAt: observed.UTC(),
		Meters: make([]UsageMeter, 0, len(answer.Meters))}
	for i, m := range answer.Meters {
		total, ok := wholeNumber(m.Total)
		switch {
		case !usageMeterName.MatchString(m.Name):
			return UsageTotals{}, malformed("meter %q is outside its grammar", m.Name)
		case !ok:
			return UsageTotals{}, malformed("meter %s has the total %s, not a whole number of at least 0", m.Name,
				string(m.Total))
		case i > 0 && m.Name <= answer.Meters[i-1].Name:
			return UsageTotals{}, malformed("meter %s is listed out of order or twice", m.Name)
		}
		out.Meters = append(out.Meters, UsageMeter{Name: m.Name, Total: total})
	}
	if len(answer.Agents) > 0 {
		out.Agents = make([]UsageAgent, 0, len(answer.Agents))
	}
	for i, a := range answer.Agents {
		seconds, ok := wholeNumber(a.BusySeconds)
		switch {
		case a.ID == "" || len(a.ID) > MaxUsageAgentID:
			return UsageTotals{}, malformed("agent %.80q is not 1 to %d bytes", a.ID, MaxUsageAgentID)
		case !ok:
			return UsageTotals{}, malformed("agent %s has the busy seconds %s, not a whole number of at least 0", a.ID,
				string(a.BusySeconds))
		case i > 0 && a.ID <= answer.Agents[i-1].ID:
			return UsageTotals{}, malformed("agent %s is listed out of order or twice", a.ID)
		}
		out.Agents = append(out.Agents, UsageAgent{ID: a.ID, BusySeconds: seconds})
	}
	if answer.AgentsElided != nil {
		elided, ok := wholeNumber(answer.AgentsElided)
		if !ok {
			return UsageTotals{}, malformed("agents_elided %s is not a whole number of at least 0",
				string(answer.AgentsElided))
		}
		out.AgentsElided = elided
	}
	return out, nil
}

// wholeNumber reads a whole number of at least 0 from its JSON digits: a
// float, an exponent, a quoted number or one past the int64 range is refused
// here rather than by the decoder, whose error would not say the answer broke
// the contract.
func wholeNumber(raw json.RawMessage) (int64, bool) {
	n, err := strconv.ParseInt(string(raw), 10, 64)
	return n, err == nil && n >= 0
}

// Gauges returns what the company holds and does now, GET
// /operate/v1/gauges, which an engine serves when it announces
// FeatureGauges. The client's token must be the operate credential, as for
// OperateCapabilities. A node that cannot read a gauge answers 503
// (ErrUnavailable), never part of the body; an answer outside the route's
// contract (a gauge that is no whole number of at least 0, no instant) is
// ErrGaugesMalformed.
func (c *Client) Gauges(ctx context.Context) (Gauges, error) {
	var answer struct {
		ObservedAt   string          `json:"observed_at"`
		RunningTurns json.RawMessage `json:"running_turns"`
		AgentSeats   json.RawMessage `json:"agent_seats"`
		People       json.RawMessage `json:"people"`
	}
	if err := c.call(ctx, request{method: http.MethodGet, path: operatePrefix + "gauges"}, http.StatusOK,
		&answer); err != nil {
		return Gauges{}, err
	}
	observed, err := time.Parse(time.RFC3339Nano, answer.ObservedAt)
	switch {
	case err != nil:
		return Gauges{}, fmt.Errorf("%w: observed_at %.80q is not RFC 3339", ErrGaugesMalformed, answer.ObservedAt)
	case observed.IsZero():
		return Gauges{}, fmt.Errorf("%w: observed_at %q is the zero instant", ErrGaugesMalformed, answer.ObservedAt)
	}
	out := Gauges{ObservedAt: observed.UTC()}
	for _, g := range []struct {
		name string
		raw  json.RawMessage
		into *int64
	}{
		{"running_turns", answer.RunningTurns, &out.RunningTurns},
		{"agent_seats", answer.AgentSeats, &out.AgentSeats},
		{"people", answer.People, &out.People},
	} {
		n, ok := wholeNumber(g.raw)
		if !ok {
			return Gauges{}, fmt.Errorf("%w: %s is %.80s, not a whole number of at least 0", ErrGaugesMalformed, g.name,
				string(g.raw))
		}
		*g.into = n
	}
	return out, nil
}

// limitsAnswer is the limits record as GET and PUT /operate/v1/limits answer
// it, as far as the operator reads it, and as a write sends it.
type limitsAnswer struct {
	MaxPeople     *int64      `json:"max_people"`
	MaxAgentSeats *int64      `json:"max_agent_seats"`
	Notices       []Notice    `json:"notices"`
	Hold          *holdAnswer `json:"hold"`
	// Withheld is what an engine with FeatureWithheld answers, [] where it
	// withholds nothing, and PlanPage null where it has none.
	Withheld []WithheldFeature `json:"withheld"`
	PlanPage *string           `json:"plan_page"`
	Version  uint64            `json:"version"`
}

// holdAnswer is the hold as the record answers it.
type holdAnswer struct {
	Reason NoticeKind `json:"reason"`
	Since  time.Time  `json:"since"`
}

func (a *limitsAnswer) limits() Limits {
	l := Limits{MaxPeople: a.MaxPeople, MaxAgentSeats: a.MaxAgentSeats, Notices: a.Notices,
		Withheld: a.Withheld, Version: a.Version}
	if a.Hold != nil {
		l.Hold = &Hold{Reason: a.Hold.Reason, Since: a.Hold.Since}
	}
	if a.PlanPage != nil {
		l.PlanPage = *a.PlanPage
	}
	return l
}

// limitsWrite is a write of the limits record: limitsAnswer's members, and
// the hold by its reason alone, since writing when it began is refused. The
// hold, the withheld features and the plan page are left out unless written,
// which keeps what the record holds.
type limitsWrite struct {
	MaxPeople     *int64             `json:"max_people"`
	MaxAgentSeats *int64             `json:"max_agent_seats"`
	Notices       []Notice           `json:"notices"`
	Hold          json.RawMessage    `json:"hold,omitempty"`
	Withheld      *[]WithheldFeature `json:"withheld,omitempty"`
	PlanPage      json.RawMessage    `json:"plan_page,omitempty"`
	Version       uint64             `json:"version"`
}

// Limits returns the company's limits record, GET /operate/v1/limits, with
// its notices where the engine announces FeatureNotices. The client's token
// must be the operate credential, as for OperateCapabilities.
func (c *Client) Limits(ctx context.Context) (Limits, error) {
	var answer limitsAnswer
	if err := c.call(ctx, request{method: http.MethodGet, path: operatePrefix + "limits"}, http.StatusOK,
		&answer); err != nil {
		return Limits{}, err
	}
	return answer.limits(), nil
}

// SetLimits replaces the company's limits record at l.Version, the version
// last read, PUT /operate/v1/limits, and returns the record as stored. It
// writes MaxPeople and MaxAgentSeats as l holds them and Notices whole, none
// clearing every notice; the storage limit is left out, which the engine
// keeps, as are the hold unless l.WriteHold (nil lifting it) and the withheld
// features and plan page unless l.WriteWithheld (empty clearing each). A
// record changed since l was read is refused ErrStaleVersion: read it again.
func (c *Client) SetLimits(ctx context.Context, l *Limits) (Limits, error) {
	notices := l.Notices
	if notices == nil {
		// Left out, the engine would keep the notices it holds.
		notices = []Notice{}
	}
	write := limitsWrite{MaxPeople: l.MaxPeople, MaxAgentSeats: l.MaxAgentSeats, Notices: notices,
		Version: l.Version}
	if l.WriteHold {
		write.Hold = json.RawMessage("null")
		if l.Hold != nil {
			reason, err := json.Marshal(struct {
				Reason NoticeKind `json:"reason"`
			}{l.Hold.Reason})
			if err != nil {
				return Limits{}, fmt.Errorf("PUT %slimits: encoding the hold: %w", operatePrefix, err)
			}
			write.Hold = reason
		}
	}
	if l.WriteWithheld {
		withheld := l.Withheld
		if withheld == nil {
			// Left out, the engine would keep the features it withholds.
			withheld = []WithheldFeature{}
		}
		write.Withheld = &withheld
		write.PlanPage = json.RawMessage("null")
		if l.PlanPage != "" {
			page, err := json.Marshal(l.PlanPage)
			if err != nil {
				return Limits{}, fmt.Errorf("PUT %slimits: encoding the plan page: %w", operatePrefix, err)
			}
			write.PlanPage = page
		}
	}
	body, err := json.Marshal(write)
	if err != nil {
		return Limits{}, fmt.Errorf("PUT %slimits: encoding the limits: %w", operatePrefix, err)
	}
	var answer limitsAnswer
	if err := c.call(ctx, request{method: http.MethodPut, path: operatePrefix + "limits",
		header: http.Header{headerContentType: {contentJSON}}, body: body}, http.StatusOK, &answer); err != nil {
		return Limits{}, err
	}
	return answer.limits(), nil
}

// Integrations returns the engine's verdict on every tool it can integrate
// with, each with the surfaces of it the company document turns on. A tool the
// company does not use is reported as IntegrationNotInUse; an engine with no
// company yet reports no tools at all.
//
// Read through the operate routes (ReadingThrough), it is GET
// /operate/v1/integrations: each tool's key, state and label, with no reason
// and no surfaces, which that route never answers.
func (c *Client) Integrations(ctx context.Context) ([]IntegrationStatus, error) {
	if c.operate != nil {
		var answer struct {
			Integrations []struct {
				Key   string           `json:"key"`
				State IntegrationState `json:"state"`
				Label string           `json:"label"`
			} `json:"integrations"`
		}
		r := request{method: http.MethodGet, path: operatePrefix + "integrations"}
		if err := c.operate.call(ctx, r, http.StatusOK, &answer); err != nil {
			return nil, &OperateReadError{Route: r.path, Err: err}
		}
		out := make([]IntegrationStatus, 0, len(answer.Integrations))
		for _, tool := range answer.Integrations {
			out = append(out, IntegrationStatus{Key: tool.Key, State: tool.State, Label: tool.Label})
		}
		return out, nil
	}
	var answer struct {
		Integrations []struct {
			Key           string   `json:"key"`
			Enabled       bool     `json:"enabled"`
			SecretPresent *bool    `json:"secret_present"`
			SecretUsable  *bool    `json:"secret_usable"`
			Routes        *bool    `json:"routes"`
			InboundPath   *string  `json:"inbound_path"`
			Seats         []string `json:"seats"`
		} `json:"integrations"`
		Tools []struct {
			Key      string           `json:"key"`
			Surfaces []string         `json:"surfaces"`
			State    IntegrationState `json:"state"`
			Label    string           `json:"label"`
			Reason   string           `json:"reason"`
			Surface  string           `json:"surface"`
		} `json:"tools"`
	}
	if err := c.call(ctx, request{method: http.MethodGet, path: "/integrations"}, http.StatusOK, &answer); err != nil {
		return nil, err
	}
	surfaces := make(map[string]IntegrationSurface, len(answer.Integrations))
	for _, row := range answer.Integrations {
		s := IntegrationSurface{
			Key: row.Key, Enabled: row.Enabled, SecretPresent: row.SecretPresent,
			SecretUsable: row.SecretUsable, Routes: row.Routes, Seats: row.Seats,
		}
		if row.InboundPath != nil {
			s.InboundPath = *row.InboundPath
		}
		surfaces[row.Key] = s
	}
	out := make([]IntegrationStatus, 0, len(answer.Tools))
	for _, tool := range answer.Tools {
		status := IntegrationStatus{
			Key: tool.Key, State: tool.State, Label: tool.Label, Reason: tool.Reason, Surface: tool.Surface,
		}
		// In the tool's own order of its surfaces, which is the order the
		// engine weighs them in.
		for _, key := range tool.Surfaces {
			if s, ok := surfaces[key]; ok {
				status.Surfaces = append(status.Surfaces, s)
			}
		}
		out = append(out, status)
	}
	return out, nil
}

// request is one call to the engine.
type request struct {
	method string
	path   string
	query  url.Values
	header http.Header
	body   []byte
}

// response is an engine's answer, read whole.
type response struct {
	method string
	path   string
	status int
	header http.Header
	body   []byte
}

// refusal is the error for an answer the caller did not expect, prefixed with
// the request it answered.
func (r *response) refusal() error {
	if r.status >= 300 && r.status < 400 {
		// The client follows no redirect (refuseRedirects), and the engine
		// sends none, so a 3xx is something else answering at its address.
		return fmt.Errorf("%s %s: %w", r.method, r.path, &APIError{
			StatusCode: r.status,
			Message: fmt.Sprintf("%s to %q, which this client does not follow, since the engine never redirects",
				http.StatusText(r.status), r.header.Get("Location")),
		})
	}
	return fmt.Errorf("%s %s: %w", r.method, r.path, errorFromResponse(r.status, r.header, r.body))
}

// call sends r and decodes a `want` answer's JSON body into out (unless out is
// nil); any other status is the engine's refusal.
func (c *Client) call(ctx context.Context, r request, want int, out any) error {
	resp, err := c.roundTrip(ctx, r)
	if err != nil {
		return err
	}
	if resp.status != want {
		return resp.refusal()
	}
	if out != nil {
		if err := json.Unmarshal(resp.body, out); err != nil {
			return fmt.Errorf("%s %s: the engine's %d answer is not the JSON this client reads: %w",
				r.method, r.path, resp.status, err)
		}
	}
	return nil
}

// roundTrip sends r and reads the answer, whatever its status, held to the
// limits of limits.go, and to the time the client has (Until).
//
// Every error it returns names the method and path and never the body, which
// for WriteSecret and PutSecrets is a credential.
func (c *Client) roundTrip(ctx context.Context, r request) (*response, error) {
	ctx, cancel := c.bounded(ctx)
	defer cancel()
	err := ctx.Err()
	var resp *response
	if err == nil {
		resp, err = c.exchange(ctx, r)
	}
	return resp, c.outOfTime(r.method+" "+r.path, err)
}

// exchange is roundTrip under ctx alone.
func (c *Client) exchange(ctx context.Context, r request) (*response, error) {
	target, err := url.Parse(c.baseURL + r.path)
	if err != nil {
		return nil, fmt.Errorf("engine URL %q: %w", c.baseURL, err)
	}
	if target.Scheme != "http" && target.Scheme != "https" {
		return nil, fmt.Errorf("engine URL %q: want an http or https URL", c.baseURL)
	}
	target.RawQuery = r.query.Encode()
	var body io.Reader
	if r.body != nil {
		body = bytes.NewReader(r.body)
	}
	req, err := http.NewRequestWithContext(ctx, r.method, target.String(), body)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", r.method, r.path, err)
	}
	maps.Copy(req.Header, r.header)
	req.Header.Set("Accept", contentJSON)
	req.Header.Set("User-Agent", "crewlet-operator")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		// *url.Error names the method and the URL, which hold no secret: a
		// secret's name is in the path, its value only in the body.
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	document := r.method == http.MethodGet && (r.path == configPath || strings.HasPrefix(r.path, "/config/revisions/"))
	data, err := readAnswer(resp.Body, document)
	if _, ok := errors.AsType[*limitError](err); ok && (resp.StatusCode < 200 || resp.StatusCode > 299) {
		// A refusal still, of which the status and the headers are read.
		return nil, fmt.Errorf("%s %s: %w (its answer is not read: %w)", r.method, r.path,
			errorFromResponse(resp.StatusCode, resp.Header, nil), err)
	}
	if err != nil {
		return nil, fmt.Errorf("%s %s: the engine's %d answer: %w", r.method, r.path, resp.StatusCode, err)
	}
	return &response{method: r.method, path: r.path, status: resp.StatusCode, header: resp.Header, body: data}, nil
}

// revisionOfETag reads the revision id out of the engine's ETag, a strong
// entity tag holding it.
func revisionOfETag(tag string) string {
	tag = strings.TrimSpace(tag)
	tag = strings.TrimPrefix(tag, "W/")
	return strings.Trim(tag, `"`)
}
