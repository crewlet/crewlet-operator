package render

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/engine/enginetest"
	"github.com/crewlet/crewlet-operator/internal/secretsync"
)

// The org-chart case's tool servers and seats the access tests read.
const (
	serverCatalog = "catalog"
	serverArchive = "archive"
	seatWelder    = "welder"
	seatAssistant = "assistant"
	seatCaster    = "caster"
	seatSmith     = "smith"
	// accessSeats is the key Crewlet's access names seats under.
	accessSeats = "seats"
)

// reachedBy is every agent Seat the render counts server as reaching, by
// metadata.name, sorted.
func reachedBy(in *Input, server string) []string {
	r := newRenderer(in)
	s := r.mcp[server]
	var out []string
	for _, seat := range sortedByName(in.Seats) {
		if seat.Spec.Kind != v1alpha1.SeatKindHuman && r.reaches(s, seat) {
			out = append(out, seat.Name)
		}
	}
	return out
}

// TestAToolServerReachesTheSeatsItsAccessNames holds the render's reading of
// an MCPServer's access to Crewlet's MCPServer.Reach on the org-chart case:
// a Unit stands for every agent seat beneath it at any depth (smith, in
// alloys beneath metals), a Seat for itself (the assistant, at the top of the
// chart), exceptSeatRefs leaves out a seat a Unit holds (welder), seatRefs
// wins over it, an empty access reaches nobody, an absent one every agent
// seat, and a person is reached by nothing.
func TestAToolServerReachesTheSeatsItsAccessNames(t *testing.T) {
	agents := []string{seatAssistant, seatCaster, seatSmith, "vp", seatWelder}
	cases := []struct {
		name   string
		mutate func(*Input)
		server string
		want   []string
	}{
		{name: "units, a seat and a seat left out", server: serverCatalog, want: []string{seatAssistant, seatCaster, seatSmith}},
		{name: "an empty access", server: serverArchive},
		{
			name:   "no access",
			mutate: func(in *Input) { toolServer(in, serverCatalog).Spec.Access = nil },
			server: serverCatalog, want: agents,
		},
		{
			name: "a seat named and left out",
			mutate: func(in *Input) {
				a := toolServer(in, serverCatalog).Spec.Access
				a.SeatRefs = append(a.SeatRefs, v1alpha1.LocalObjectReference{Name: seatWelder})
			},
			server: serverCatalog, want: []string{seatAssistant, seatCaster, seatSmith, seatWelder},
		},
		{
			name: "the top of the chart",
			mutate: func(in *Input) {
				toolServer(in, serverCatalog).Spec.Access = &v1alpha1.MCPServerAccess{UnitRefs: localRefs("rnd")}
			},
			server: serverCatalog, want: []string{seatCaster, seatSmith, "vp", seatWelder},
		},
		{
			name: "a person named",
			mutate: func(in *Input) {
				toolServer(in, serverCatalog).Spec.Access = &v1alpha1.MCPServerAccess{SeatRefs: localRefs("wile")}
			},
			server: serverCatalog,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := companyCaseNamed(t, "org-chart").input(t)
			if c.mutate != nil {
				c.mutate(in)
			}
			if got := reachedBy(in, c.server); !slices.Equal(got, c.want) {
				t.Errorf("%s reaches %v, want %v", c.server, got, c.want)
			}
		})
	}
}

// TestContractAToolServerReachesWhomTheEngineGrants applies a company with a
// tool server of every shape of grant beside its own to a running engine, and
// holds the seats the render counts each server as reaching (markStarted's
// reaches) to the ones the engine's GET /mcp-servers/{name} says it reaches: a
// server with no access, an empty one, units with and without a seat left out, a
// seat, one turned off, and one declaring the seat credentials it reads, which
// the seats on at that integration's lane get.
func TestContractAToolServerReachesWhomTheEngineGrants(t *testing.T) {
	probe := func(name string, shared, enabled bool, access *v1alpha1.MCPServerAccess) v1alpha1.MCPServer {
		return v1alpha1.MCPServer{
			Name: name,
			Spec: v1alpha1.MCPServerSpec{
				Transport: v1alpha1.MCPTransportStdio, Command: "probe-mcp",
				Shared: new(shared), Enabled: new(enabled), Access: access,
			},
		}
	}
	tickets := probe("tickets", false, true, nil)
	tickets.Spec.SeatCredentials = []v1alpha1.MCPSeatCredential{{Kind: v1alpha1.SeatCredentialAtlassian, Key: envJiraToken}}
	for company, servers := range map[string][]v1alpha1.MCPServer{
		sampleCompany: {
			probe("every-agent", true, true, nil),
			probe("nobody", true, true, &v1alpha1.MCPServerAccess{}),
			probe("engineering", false, true, &v1alpha1.MCPServerAccess{UnitRefs: localRefs(unitEngineering)}),
			probe("platform", true, true, &v1alpha1.MCPServerAccess{UnitRefs: localRefs(unitPlatform)}),
			probe("cto-only", false, true, &v1alpha1.MCPServerAccess{SeatRefs: localRefs(seatCTO)}),
			probe("all-but-ana", true, true, &v1alpha1.MCPServerAccess{
				UnitRefs: localRefs(unitEngineering), ExceptSeatRefs: localRefs(seatAna),
			}),
			probe("off", true, false, &v1alpha1.MCPServerAccess{SeatRefs: localRefs(seatAna)}),
		},
		caseAtlassian: {tickets},
	} {
		t.Run(company, func(t *testing.T) { reachesAsTheEngine(t, company, servers) })
	}
}

// reachesAsTheEngine holds whom the render counts each tool server of company,
// and each of servers beside them, as reaching to what a running engine says.
func reachesAsTheEngine(t *testing.T, company string, servers []v1alpha1.MCPServer) {
	t.Helper()
	in := companyCaseNamed(t, company).input(t)
	for i := range servers {
		s := &servers[i]
		s.Namespace, s.Spec.CompanyRef.Name = in.Company.Namespace, in.Company.Name
	}
	in.MCPServers = append(in.MCPServers, servers...)
	if company == caseAtlassian {
		// One more agent, on at neither of Atlassian's lanes: the credential is
		// not everybody's.
		off := *seat(in, "triage").DeepCopy()
		off.Name, off.Spec.Integrations = "idle", v1alpha1.SeatIntegrations{}
		in.Seats = append(in.Seats, off)
	}
	e := enginetest.Start(t)
	addModules(t, e, in)
	doc, err := Company(in)
	if err != nil {
		t.Fatal(err)
	}

	client := e.Client()
	for _, k := range doc.Refs {
		if err := client.PutSecret(t.Context(), secretsync.StoreName(k), []byte(dummyCredential(k))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := client.ApplyConfig(t.Context(), engine.ApplyRequest{Document: doc.YAML, CreateOnly: true, Summary: "grants"}); err != nil {
		t.Fatalf("applying the company document: %v", err)
	}
	for deadline := time.Now().Add(time.Minute); client.Ready(t.Context()) != nil; {
		if time.Now().After(deadline) {
			t.Fatalf("the engine never became ready: %v", client.Ready(t.Context()))
		}
		time.Sleep(200 * time.Millisecond)
	}

	r := newRenderer(in)
	for _, s := range sortedByName(in.MCPServers) {
		t.Run(s.Name, func(t *testing.T) {
			var want []string
			for _, seat := range sortedByName(in.Seats) {
				if seat.Spec.Kind != v1alpha1.SeatKindHuman && r.reaches(s, seat) {
					want = append(want, SeatHandle(seat))
				}
			}
			got := engineReaches(t, e, s.Name)
			if !slices.Equal(got, want) {
				t.Errorf("the engine grants %s to %v, and the render counts %v", s.Name, got, want)
			}
		})
	}
}

// engineReaches is the handles of the agent seats e's GET /mcp-servers/{name}
// says server reaches, sorted.
func engineReaches(t *testing.T, e *enginetest.Engine, server string) []string {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, e.URL+"/mcp-servers/"+server, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+e.OperatorToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var detail struct {
		Reaches []struct {
			Seat string `json:"seat"`
		} `json:"reaches"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&detail); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /mcp-servers/%s: %d, %v", server, resp.StatusCode, err)
	}
	out := make([]string, 0, len(detail.Reaches))
	for _, reach := range detail.Reaches {
		out = append(out, reach.Seat)
	}
	slices.Sort(out)
	return out
}

// TestContractAccessRefusalsReachTheirObject has the engine's dry run refuse
// what it alone refuses of a tool server's grant, as no object's own spec
// shows it and the render does not copy the engine's recognition of a server
// by its command or address, and checks that the document attributes every
// problem to the object that holds the setting, which is where the controller
// reports it (Invalid): a Seat's spec.mcp entry or its box's mcpServerRefs
// entry for a server that does not reach the seat, a Unit's spec.mcp entry for
// one that reaches none of its own agent seats, access on a server the engine
// recognises as reading a vendor's per-seat credential, and a server the
// engine recognises by its address whose required header nothing sends (its
// headers, its integration, or the block of an agent seat it reaches:
// crewlet/crewlet#2091).
func TestContractAccessRefusalsReachTheirObject(t *testing.T) {
	e := enginetest.Start(t)
	client := e.Client()
	// recognised is a server started by the command the engine knows Atlassian's by.
	const recognised = "work-tools"
	// valuesFor is what a seat gives the server of that name, and nothing else.
	valuesFor := func(in *Input, name, server string) []v1alpha1.MCPCredentials {
		return slices.DeleteFunc(slices.Clone(seat(in, name).Spec.MCP), func(c v1alpha1.MCPCredentials) bool { return c.Name != server })
	}
	// Linear granted to the CTO alone: the CTO gives it a key, as Ana gives
	// hers while it reaches her, or Linear's server would refuse every request.
	ctoOnly := func(in *Input) {
		toolServer(in, sampleLinear).Spec.Access = &v1alpha1.MCPServerAccess{SeatRefs: localRefs(seatCTO)}
		cto := seat(in, seatCTO)
		cto.Spec.MCP = append(cto.Spec.MCP, v1alpha1.MCPCredentials{Name: sampleLinear, Env: []v1alpha1.MCPCredentialValue{{
			Name: "Authorization", ValueFrom: v1alpha1.SecretValueSource{SecretKeyRef: v1alpha1.SecretKeyReference{
				Name: "cto-linear", Key: "authorization"}},
		}}})
	}
	for _, c := range []struct {
		name   string
		mutate func(*Input)
		want   ObjectRef
	}{
		{
			name:   "a seat's values for a server not granted to it",
			mutate: ctoOnly,
			want:   ObjectRef{Kind: KindSeat, Name: seatAna},
		},
		{
			name: "a unit's values for a server granted to none of its seats",
			mutate: func(in *Input) {
				ctoOnly(in)
				unit(in, unitPlatform).Spec.MCP = valuesFor(in, seatAna, sampleLinear)
				seat(in, seatAna).Spec.MCP = valuesFor(in, seatAna, sampleGitHub)
			},
			want: ObjectRef{Kind: KindUnit, Name: unitPlatform},
		},
		{
			name: "a box given a server not granted to its seat",
			mutate: func(in *Input) {
				ctoOnly(in)
				seat(in, seatAna).Spec.MCP = valuesFor(in, seatAna, sampleGitHub)
				toolServer(in, sampleLinear).Spec.Tools = v1alpha1.MCPTools{Default: v1alpha1.MCPToolLevelAllow}
				seat(in, seatAna).Spec.Sandbox.MCPServerRefs = localRefs(sampleGitHub, sampleLinear)
			},
			want: ObjectRef{Kind: KindSeat, Name: seatAna},
		},
		{
			name: "a grant on a server the engine recognises as reading a seat credential",
			mutate: func(in *Input) {
				work := *toolServer(in, sampleGitHub).DeepCopy()
				work.Name, work.Spec.ToolPrefix, work.Spec.URL, work.Spec.Headers = recognised, "", "", nil
				work.Spec.Transport, work.Spec.Command = v1alpha1.MCPTransportStdio, "mcp-atlassian"
				work.Spec.Access = &v1alpha1.MCPServerAccess{SeatRefs: localRefs(seatAna)}
				in.MCPServers = append(in.MCPServers, work)
			},
			want: ObjectRef{Kind: KindMCPServer, Name: recognised},
		},
		{
			name:   "a recognised server whose required header nothing sends",
			mutate: func(in *Input) { seat(in, seatAna).Spec.MCP = valuesFor(in, seatAna, sampleGitHub) },
			want:   ObjectRef{Kind: KindMCPServer, Name: sampleLinear},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := companyCaseNamed(t, sampleCompany).input(t)
			addModules(t, e, in)
			c.mutate(in)
			doc, err := Company(in)
			if err != nil {
				t.Fatal(err)
			}
			_, err = client.ApplyConfig(t.Context(), engine.ApplyRequest{Document: doc.YAML, DryRun: true})
			verr, ok := errors.AsType[*engine.ValidationError](err)
			if !ok {
				t.Fatalf("the dry run answered %v, want a refusal", err)
			}
			if len(verr.Problems) == 0 {
				t.Fatalf("the refusal names no problem: %v", verr)
			}
			for _, p := range verr.Problems {
				if got, ok := doc.Attribute(PathOf(p.Segments)); !ok || got != c.want {
					t.Errorf("the engine's problem at %q (%s) is attributed to %v, %v; want %v", p.Path, p.Message, got, ok, c.want)
				}
			}
		})
	}
}
