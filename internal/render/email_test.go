package render

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/engine/enginetest"
	"github.com/crewlet/crewlet-operator/internal/secretref"
)

// caseEmail is the company case whose agents have email. It is not one of
// companyCases, whose class offers none.
const caseEmail = "email"

// emailFinding is the one finding a render of in records at field, failing the
// test where it records another or none.
func emailFinding(t *testing.T, in *Input, field string) *RefError {
	t.Helper()
	_, err := Company(in)
	found := RefErrors(err)
	if len(found) != 1 || found[0].Kind != KindCompany || found[0].Field != field {
		t.Fatalf("the render records %v, want one finding at the Company's %s", err, field)
	}
	return found[0]
}

// TestEmailIsRenderedUnderCrewletsNames pins the block of a company that sets
// every field of its email, one agent's own budget, and the relay's password as
// a reference to the engine's secret store.
func TestEmailIsRenderedUnderCrewletsNames(t *testing.T) {
	doc, err := Company(companyCase{name: caseEmail}.input(t))
	if err != nil {
		t.Fatal(err)
	}
	golden(t, filepath.Join("testdata", "company", caseEmail+".yaml"), doc.YAML)
	password := secretref.Key{Namespace: testNamespace, Name: "relay", Key: "password"}
	if !slices.Contains(doc.Refs, password) {
		t.Errorf("the document refers to %v, and not to the relay's password", doc.Refs)
	}
}

// TestEmailIsRefusedWhereNothingCanCarryIt: a company that sets email up, on or
// off, on a class that offers none or an engine that has none, is told so in
// words, and the document it would run holds no block an engine refuses or a
// mail server nobody can reach.
func TestEmailIsRefusedWhereNothingCanCarryIt(t *testing.T) {
	const before = "ghcr.io/crewlet/crewlet:v1.1.0"
	for _, on := range []bool{true, false} {
		in := companyCase{name: caseEmail}.input(t)
		in.Company.Spec.Email.Enabled = &on
		in.Class.Spec.Email = nil
		if got := emailFinding(t, in, "spec.email"); got.Reason != v1alpha1.ReasonEmailNotOffered || got.Basis != ClassPolicy ||
			!strings.Contains(got.Message, "EngineClass mailed offers no email for agents") {
			t.Errorf("enabled %t on a class that offers none: %+v", on, got)
		}

		// One field alone is a setting too.
		in.Company.Spec.Email = v1alpha1.CompanyEmail{Footer: "Example Ltd."}
		if got := emailFinding(t, in, "spec.email"); got.Reason != v1alpha1.ReasonEmailNotOffered {
			t.Errorf("a footer alone on a class that offers no email: %+v", got)
		}

		in = companyCase{name: caseEmail}.input(t)
		in.Company.Spec.Email.Enabled = &on
		in.Engine = before
		if got := emailFinding(t, in, "spec.email"); got.Reason != v1alpha1.ReasonEmailUnsupported || got.Basis != ClassPolicy ||
			!strings.Contains(got.Message, before) || !strings.Contains(got.Message, ReadSince(KeyEmail)) {
			t.Errorf("enabled %t on an engine without email: %+v", on, got)
		}
	}
}

// TestAnEngineWithoutEmailReadsNoKeyOfIt: a company that leaves spec.email
// alone runs on an engine without email whatever its class offers and whatever
// budget an agent has, since such an engine refuses the keys.
func TestAnEngineWithoutEmailReadsNoKeyOfIt(t *testing.T) {
	in := companyCase{name: caseEmail}.input(t)
	in.Company.Spec.Email = v1alpha1.CompanyEmail{}
	in.Engine = "ghcr.io/crewlet/crewlet:v1.1.0"
	doc, err := Company(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(doc.YAML), "email_budget") || strings.Contains(string(doc.YAML), "\nemail:") {
		t.Errorf("the document for %s holds a key of email:\n%s", in.Engine, doc.YAML)
	}
	in.Engine = ""
	if doc, err = Company(in); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(doc.YAML), "email_budget") {
		t.Error("the document for the newest engine leaves out an agent's own budget of emails")
	}
}

// emailInput is the case for a real engine: with the switch off, boxes without
// homes, which need a cluster, and nothing that this engine's own schema has no
// key for.
func emailInput(t *testing.T) *Input {
	t.Helper()
	in := companyCase{name: caseEmail}.input(t)
	in.Class.Spec.BoxPods.Homes = v1alpha1.BoxHomes{}
	e := &in.Company.Spec.Email
	e.Enabled = nil
	defs, _ := engineSchema(t, tierCompany)["$defs"].(map[string]any)
	block, _ := defs["Email"].(map[string]any)
	keys, _ := block["properties"].(map[string]any)
	if keys["server_name"] == nil {
		t.Fatalf("the engine's schema has no email.server_name; its email has %v", slices.Sorted(maps.Keys(keys)))
	}
	for key, leave := range map[string]func(){
		"outgoing_name": func() { e.OutgoingName = "" },
		"systems":       func() { e.Systems = nil },
		"signups":       func() { e.SignUps = nil },
		"relay":         func() { e.Relay = v1alpha1.EmailRelay{} },
	} {
		if keys[key] == nil {
			t.Logf("the engine has no email.%s", key)
			leave()
		}
	}
	return in
}

// TestContractTheEngineKeepsEmailAsItIsWritten: the engine's own copy of a
// company with email, its texts of several lines included, is the document it was
// given, or the operator would write the document again at every look.
func TestContractTheEngineKeepsEmailAsItIsWritten(t *testing.T) {
	roundTrips(t, emailInput(t))
}

// TestTheGuideNamesTheFirstReleaseWithEmail holds the guide's version to the one
// the render goes by.
func TestTheGuideNamesTheFirstReleaseWithEmail(t *testing.T) {
	guide, err := os.ReadFile(filepath.Join("..", "..", "docs", "guides", "offering-email.md"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "**An engine that has email**: `" + ReadSince(KeyEmail) + "` or later."; !strings.Contains(string(guide), want) {
		t.Errorf("docs/guides/offering-email.md does not say %q", want)
	}
}

// TestContractTheEngineTakesEmail hands the rendered block to the engine: it
// takes the names, both checks, every budget and an agent's own, with the
// switch off, and each of its own refusals comes back at the place the operator
// wrote.
func TestContractTheEngineTakesEmail(t *testing.T) {
	client := enginetest.Start(t).Client()
	dryRun := func(t *testing.T, mutate func(*Input)) error {
		t.Helper()
		in := emailInput(t)
		mutate(in)
		doc, err := Company(in)
		if err != nil {
			t.Fatal(err)
		}
		_, err = client.ApplyConfig(t.Context(), engine.ApplyRequest{Document: doc.YAML, DryRun: true})
		return err
	}
	if err := dryRun(t, func(*Input) {}); err != nil {
		t.Errorf("the engine refuses the block the operator writes: %v", err)
	}
	for _, c := range []struct {
		name, at string
		mutate   func(*v1alpha1.CompanyEmail)
	}{
		{"a domain many owners share", "email.domain", func(e *v1alpha1.CompanyEmail) { e.Domain = "co.uk" }},
		{"a name only a private network knows", "email.server_name", func(e *v1alpha1.CompanyEmail) { e.ServerName = "mx.agents.internal" }},
		{"a contact at the agents' own domain", "email.contact", func(e *v1alpha1.CompanyEmail) { e.Contact = "help@agents.example.com" }},
		{"one model for both checks", "email.checks.second_model", func(e *v1alpha1.CompanyEmail) { e.Checks.SecondModel = e.Checks.Model }},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := dryRun(t, func(in *Input) { c.mutate(&in.Company.Spec.Email) })
			var at []string
			if refused, ok := errors.AsType[*engine.ValidationError](err); ok {
				for _, p := range refused.Problems {
					at = append(at, p.Path)
				}
			}
			if !slices.Contains(at, c.at) {
				t.Errorf("the engine answers %v, want a refusal at %s", err, c.at)
			}
		})
	}
}

// TestADataPodIsAMailServerOnlyWhereItsClassOffersEmail: the role, the port and
// whose PROXY line is believed follow the class and the engine, never the
// Company, and an engine without email is told of none of them.
func TestADataPodIsAMailServerOnlyWhereItsClassOffersEmail(t *testing.T) {
	type file struct {
		Node struct {
			Roles []string `json:"roles"`
		} `json:"node"`
		Mail *mailDoc `json:"mail"`
	}
	render := func(t *testing.T, offer *v1alpha1.EmailSettings, image string) file {
		t.Helper()
		in := bootstrapCases()[0].input(t)
		in.Class.Spec.Email, in.Engine = offer, image
		doc, err := Bootstrap(in)
		if err != nil {
			t.Fatal(err)
		}
		var out file
		if err := yaml.Unmarshal(doc.YAML, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	proxied := &v1alpha1.EmailSettings{TrustedProxies: []string{"192.0.2.0/28", "2001:db8::/64"}}
	for _, c := range []struct {
		name   string
		offer  *v1alpha1.EmailSettings
		engine string
		mail   bool
	}{
		{"no offer", nil, "", false},
		{"an offer to the newest engine", proxied, "", true},
		{"an offer to the first release with email", proxied, "ghcr.io/crewlet/crewlet:" + ReadSince(KeyEmail), true},
		{"an offer to an engine before it", proxied, "ghcr.io/crewlet/crewlet:v1.1.0", false},
	} {
		got := render(t, c.offer, c.engine)
		if slices.Contains(got.Node.Roles, "mail") != c.mail || (got.Mail != nil) != c.mail {
			t.Errorf("%s: the data pod has roles %v and mail %+v, want a mail server %t", c.name, got.Node.Roles, got.Mail, c.mail)
		}
		if c.mail && (got.Mail.Port != MailPort || !slices.Equal(got.Mail.TrustedProxies, proxied.TrustedProxies)) {
			t.Errorf("%s: mail is %+v, want port %d and the class's proxies", c.name, got.Mail, MailPort)
		}
	}
}
