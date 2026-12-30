package engine_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/engine/enginetest"
)

// TestEmailIsTakenWhereAServerSaysSo: the engine says of a company that its
// email is on before any mail server of it has passed its tests, and a door can
// be open at a server that takes none. So the operator goes by the one word a
// server has for it, and only while email is on.
//
// Mutation: go by an open door, or by one server's word while email is off.
func TestEmailIsTakenWhereAServerSaysSo(t *testing.T) {
	for _, c := range []struct {
		name, body string
		on, taken  bool
	}{
		{"off", `{"enabled":false,"on":false,"off":[{"why":"switch","said":"The switch is off."}],"stop":null,"entries":[],
			"nodes":[{"node":"n1","said":true,"carries":1,"state":"off","takes":false,"tests":[]}]}`, false, false},
		{"on, before its tests", `{"enabled":true,"on":true,"off":[],"stop":null,"entries":[],
			"nodes":[{"node":"n1","said":true,"carries":1,"state":"shut","takes":false,"tests":[{"name":"dns","answer":"no","said":"No MX entry."}]}]}`, true, false},
		{"on, one of two servers takes email", `{"enabled":true,"on":true,"off":[],"nodes":[{"node":"n1","state":"off","takes":false,"tests":[]},
			{"node":"n2","state":"open","takes":true,"address":"203.0.113.7","tests":[]}]}`, true, true},
		{"on, behind an open door that the name has left", `{"enabled":true,"on":true,"off":[],"nodes":[
			{"node":"n1","state":"open","takes":false,"address":"203.0.113.7","tests":[{"name":"address","answer":"no","said":"The name leads elsewhere."}]}]}`, true, false},
		{"off, with a door not shut yet", `{"enabled":true,"on":false,"off":[{"why":"stopped","said":"Stopped."}],
			"nodes":[{"node":"n1","state":"open","takes":true,"tests":[]}]}`, false, false},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/email/status" {
				t.Errorf("the operator asked %s %s", r.Method, r.URL.Path)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(c.body))
		}))
		got, err := engine.New(server.URL, "token").EmailStatus(t.Context())
		server.Close()
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got.On != c.on || got.Taken() != c.taken {
			t.Errorf("%s: on %t and taken %t, want %t and %t", c.name, got.On, got.Taken(), c.on, c.taken)
		}
	}
}

// TestContractAnEngineSaysWhetherItsCompanyHasEmail reads the route from the
// real engine with the operator's own token: a company that has never set email
// up is off, for the reasons the operator tells apart, each in words.
func TestContractAnEngineSaysWhetherItsCompanyHasEmail(t *testing.T) {
	e := enginetest.Start(t)
	client := e.Client()
	before, err := client.EmailStatus(t.Context())
	if err != nil {
		t.Fatalf("an engine with no company: %v", err)
	}
	if before.On || len(before.Off) == 0 {
		t.Errorf("an engine with no company answers %+v, want off with its reasons", before)
	}
	if _, err := client.ApplyConfig(t.Context(), engine.ApplyRequest{
		Document: []byte(enginetest.MinimalCompany), Summary: "enginetest: a company without email", CreateOnly: true,
	}); err != nil {
		t.Fatal(err)
	}
	// Off by its switch, or, where the engine has the route and can't run email, by
	// its version, for which it refuses the switch itself.
	off := engine.EmailOffSwitch
	_, err = client.ApplyConfig(t.Context(), engine.ApplyRequest{
		Document: []byte(enginetest.MinimalCompany + "\nemail: {enabled: true}\n"), DryRun: true,
	})
	refused, _ := errors.AsType[*engine.ValidationError](err)
	if refused == nil {
		t.Fatalf("an engine takes a switch without the names it needs: %v", err)
	}
	if slices.ContainsFunc(refused.Problems, func(p engine.Problem) bool { return p.Path == "email.enabled" }) {
		off = "version"
	}
	// The engine applies what it stored a moment after it answers.
	eventually(t, "a company without email", func() error {
		got, err := client.EmailStatus(t.Context())
		switch {
		case err != nil:
			return err
		case got.On || got.Enabled || got.Taken() || len(got.Off) != 1 || got.Off[0].Why != off || got.Off[0].Said == "":
			return fmt.Errorf("a company that never turned email on answers %+v, want off for %q, in words", got, off)
		case len(got.Nodes) != 1 || got.Nodes[0].Node == "":
			return fmt.Errorf("the engine's one node isn't among those that say how email stands: %+v", got.Nodes)
		}
		return nil
	})
	if takes := saysTakes(t, e); takes != "false" {
		t.Errorf("the engine's one node says %q of whether it takes email, want false in that word", takes)
	}
}

// saysTakes is `takes` of the engine's one node as it stands in the answer: a
// client can't tell a node that takes no email from an engine that has another
// word for it.
func saysTakes(t *testing.T, e *enginetest.Engine) string {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, e.URL+"/email/status", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+e.OperatorToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var said struct {
		Nodes []map[string]json.RawMessage `json:"nodes"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&said); err != nil || len(said.Nodes) != 1 {
		t.Fatalf("the engine's nodes are %+v (%v), want one", said.Nodes, err)
	}
	return string(said.Nodes[0]["takes"])
}
