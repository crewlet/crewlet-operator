package render

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/engine/enginetest"
)

// The keys of the issuer's sign-in policy, in the company document and in a
// data pod's crewlet.yaml.
const (
	keyIssuerFactor   = "sign_in.issuer_second_factor"
	keyPasswordSignIn = "sign_in.password_sign_in"
	limitIssuerFactor = "api.auth.limits.issuer_second_factor"
	//nolint:gosec // G101: the path of a key in crewlet.yaml, not a credential.
	limitPasswordSignIn    = "api.auth.limits.password_sign_in"
	testIssuer, testClient = "https://id.example.com", "acme-crewlet"
)

// EVERY VALUE OF THE ISSUER'S SIGN-IN POLICY MAPS ONTO THE ENGINE'S SPELLING,
// and unset onto nothing, which the engine reads as its default.
func TestEveryIssuerSignInValueMapsOntoTheEngines(t *testing.T) {
	t.Parallel()
	// The engine's spellings, written out apart from the constants the
	// mapping returns, in the API's order.
	factors := []v1alpha1.IssuerSecondFactor{
		v1alpha1.IssuerSecondFactorNone, v1alpha1.IssuerSecondFactorAdmins, v1alpha1.IssuerSecondFactorEveryone, "",
	}
	for i, want := range append(strings.Fields("none admins everyone"), "") {
		if got := issuerSecondFactor(factors[i]); got != want {
			t.Errorf("issuerSecondFactor %q renders %q, want %q", factors[i], got, want)
		}
	}
	passwords := []v1alpha1.PasswordSignIn{
		v1alpha1.PasswordSignInEveryone, v1alpha1.PasswordSignInAdmins, v1alpha1.PasswordSignInOff, "",
	}
	for i, want := range append(strings.Fields("everyone admins off"), "") {
		if got := passwordSignIn(passwords[i]); got != want {
			t.Errorf("passwordSignIn %q renders %q, want %q", passwords[i], got, want)
		}
	}
}

// TestTheIssuerSignInPolicyFollowsTheCompany writes a Company's
// issuerSecondFactor and passwordSignIn into its document's sign_in, and
// nothing for either it leaves unset, so a Company that says nothing renders
// the document it rendered before the fields existed.
//
// Mutation: drop either from signInPolicy, or render an unset value, and
// this fails.
func TestTheIssuerSignInPolicyFollowsTheCompany(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name             string
		factor           v1alpha1.IssuerSecondFactor
		password         v1alpha1.PasswordSignIn
		wantFactor, want any
	}{
		{name: "neither set"},
		{name: "admins asked, admins with a password", factor: v1alpha1.IssuerSecondFactorAdmins,
			password: v1alpha1.PasswordSignInAdmins, wantFactor: crewletAdmins, want: crewletAdmins},
		{name: "everyone asked, single sign-on only", factor: v1alpha1.IssuerSecondFactorEveryone,
			password: v1alpha1.PasswordSignInOff, wantFactor: crewletEveryone, want: crewletOff},
		{name: "nobody asked, everyone with a password", factor: v1alpha1.IssuerSecondFactorNone,
			password: v1alpha1.PasswordSignInEveryone, wantFactor: crewletNone, want: crewletEveryone},
		{name: "only who is asked", factor: v1alpha1.IssuerSecondFactorEveryone, wantFactor: crewletEveryone},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in := companyCaseNamed(t, "org-chart").input(t)
			in.Company.Spec.SignIn.IssuerSecondFactor = c.factor
			in.Company.Spec.SignIn.PasswordSignIn = c.password
			doc, err := Company(in)
			if err != nil {
				t.Fatal(err)
			}
			if got := flatten(t, doc.YAML)[keyIssuerFactor]; got != c.wantFactor {
				t.Errorf("%s = %v, want %v", keyIssuerFactor, got, c.wantFactor)
			}
			if got := flatten(t, doc.YAML)[keyPasswordSignIn]; got != c.want {
				t.Errorf("%s = %v, want %v", keyPasswordSignIn, got, c.want)
			}
		})
	}
}

// TestBootstrapIssuerSignInLimitsFollowTheClass writes a class's
// issuerSecondFactor and passwordSignIn under a data pod's api.auth.limits,
// and nothing for either it leaves unset, so a class that says nothing about
// them restarts no data pod on the operator's upgrade. A seat pod is told
// neither, as it is told no other sign-in setting (TestSeatPodsCarryNoSignIn).
//
// Mutation: drop either from signInLimits, or render an unset value, and
// this fails.
func TestBootstrapIssuerSignInLimitsFollowTheClass(t *testing.T) {
	t.Parallel()
	before, err := Bootstrap(bootstrapCases()[0].input(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name             string
		factor           v1alpha1.IssuerSecondFactor
		password         v1alpha1.PasswordSignIn
		wantFactor, want any
	}{
		{name: "neither set"},
		{name: "admins asked, admins with a password", factor: v1alpha1.IssuerSecondFactorAdmins,
			password: v1alpha1.PasswordSignInAdmins, wantFactor: crewletAdmins, want: crewletAdmins},
		{name: "everyone asked, single sign-on only", factor: v1alpha1.IssuerSecondFactorEveryone,
			password: v1alpha1.PasswordSignInOff, wantFactor: crewletEveryone, want: crewletOff},
		{name: "nobody asked, everyone with a password", factor: v1alpha1.IssuerSecondFactorNone,
			password: v1alpha1.PasswordSignInEveryone, wantFactor: crewletNone, want: crewletEveryone},
		{name: "only who may use a password", password: v1alpha1.PasswordSignInOff, want: crewletOff},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in := bootstrapCases()[0].input(t)
			in.Class.Spec.SignIn = v1alpha1.SignInSettings{
				OIDCIssuer: testIssuer, IssuerSecondFactor: c.factor, PasswordSignIn: c.password,
			}
			doc, err := Bootstrap(in)
			if err != nil {
				t.Fatal(err)
			}
			if got := flatten(t, doc.YAML)[limitIssuerFactor]; got != c.wantFactor {
				t.Errorf("%s = %v, want %v", limitIssuerFactor, got, c.wantFactor)
			}
			if got := flatten(t, doc.YAML)[limitPasswordSignIn]; got != c.want {
				t.Errorf("%s = %v, want %v", limitPasswordSignIn, got, c.want)
			}
			// The class's issuer alone signs nobody in, and so renders nothing.
			if c.wantFactor == nil && c.want == nil && doc.Hash != before.Hash {
				t.Errorf("a class that sets neither renders another crewlet.yaml:\n%s\nwant\n%s", doc.YAML, before.YAML)
			}
		})
	}
}

// TestBootstrapHoldsBackAnIssuerSettingTheEngineDoesNotRead renders a data
// pod for an engine a minor before the first that reads the issuer and its
// limits: each setting is refused, naming its field and its key, rather than
// left out, which would sign people in more loosely than asked (or give the
// engine a key it stops at); and each is rendered for the first release that
// reads it.
//
// Mutation: drop a row from engineKeys, or the call to issuerKeysRead, and
// this fails.
func TestBootstrapHoldsBackAnIssuerSettingTheEngineDoesNotRead(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, leaf string
		key        EngineKey
		field      func(*BootstrapInput) string
		set        func(*BootstrapInput)
	}{
		{
			name: "the company's client", leaf: "api.auth.oidc.client_id", key: KeyOIDC,
			field: func(in *BootstrapInput) string { return "Company " + in.Company.Name + "'s spec.signIn.oidcClientID" },
			set: func(in *BootstrapInput) {
				in.ExternalURL = nimbusAPI
				in.Class.Spec.SignIn.OIDCIssuer, in.Company.Spec.SignIn.OIDCClientID = testIssuer, testClient
			},
		},
		{
			name: "the class's floor on the second factor", leaf: limitIssuerFactor, key: KeyIssuerFactorLimit,
			field: func(in *BootstrapInput) string {
				return "EngineClass " + in.Class.Name + "'s spec.signIn.issuerSecondFactor"
			},
			set: func(in *BootstrapInput) {
				in.Class.Spec.SignIn = v1alpha1.SignInSettings{
					OIDCIssuer: testIssuer, IssuerSecondFactor: v1alpha1.IssuerSecondFactorNone,
				}
			},
		},
		{
			name: "the class's ceiling on passwords", leaf: limitPasswordSignIn, key: KeyPasswordSignInLimit,
			field: func(in *BootstrapInput) string {
				return "EngineClass " + in.Class.Name + "'s spec.signIn.passwordSignIn"
			},
			set: func(in *BootstrapInput) {
				in.Class.Spec.SignIn = v1alpha1.SignInSettings{
					OIDCIssuer: testIssuer, PasswordSignIn: v1alpha1.PasswordSignInEveryone,
				}
			},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in := bootstrapCases()[0].input(t)
			c.set(in)
			in.Engine = previousMinorEngine
			_, err := Bootstrap(in)
			unread, ok := errors.AsType[*IssuerKeyError](err)
			if !ok || !errors.Is(err, ErrIssuerSignInRefused) || unread.Key != c.key || unread.Field != c.field(in) ||
				unread.Image != previousMinorEngine {
				t.Fatalf("Bootstrap() for %s = %v, want an IssuerKeyError for %s at %s",
					previousMinorEngine, err, c.field(in), c.key)
			}
			in.Engine = "ghcr.io/crewlet/crewlet-operator/engine:" + ReadSince(c.key)
			doc, err := Bootstrap(in)
			if err != nil {
				t.Fatalf("Bootstrap() for %s: %v", in.Engine, err)
			}
			if flatten(t, doc.YAML)[c.leaf] == nil {
				t.Errorf("the crewlet.yaml for %s has no %s:\n%s", in.Engine, c.leaf, doc.YAML)
			}
		})
	}
}

// TestContractIssuerSignInLimitsAreTheEngines hands the engine's validator a
// data pod's crewlet.yaml with each value a class's limits on the issuer's
// sign-in render, which it must take as written: a value it does not name is
// refused.
func TestContractIssuerSignInLimitsAreTheEngines(t *testing.T) {
	t.Parallel()
	limits := map[string]v1alpha1.SignInSettings{}
	for _, f := range []v1alpha1.IssuerSecondFactor{
		v1alpha1.IssuerSecondFactorNone, v1alpha1.IssuerSecondFactorAdmins, v1alpha1.IssuerSecondFactorEveryone,
	} {
		limits["issuerSecondFactor "+string(f)] = v1alpha1.SignInSettings{OIDCIssuer: testIssuer, IssuerSecondFactor: f}
	}
	for _, p := range []v1alpha1.PasswordSignIn{
		v1alpha1.PasswordSignInEveryone, v1alpha1.PasswordSignInAdmins, v1alpha1.PasswordSignInOff,
	} {
		limits["passwordSignIn "+string(p)] = v1alpha1.SignInSettings{OIDCIssuer: testIssuer, PasswordSignIn: p}
	}
	for name, l := range limits {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			in := bootstrapCases()[0].input(t)
			in.Class.Spec.SignIn = l
			doc, err := Bootstrap(in)
			if err != nil {
				t.Fatal(err)
			}
			validate(t, bootstrapEnv(doc), nil, "-tier", "bootstrap", write(t, "crewlet.yaml", doc.YAML))
		})
	}
}

// TestContractIssuerSignInPolicyReachesTheEngine runs a data pod on a class
// that holds its companies to asking admins for a second factor after the
// issuer and to letting at most admins use a password, and applies the
// Company's sign-in policy to it as the operator renders it. The engine reads
// the class's limits from the crewlet.yaml, takes a company value within
// them, serves it back as rendered and signs people in by it (/auth/config),
// and refuses one past either, naming the key the Company's field renders,
// which the controller reports as the Company's ConfigApplied=False Invalid.
func TestContractIssuerSignInPolicyReachesTheEngine(t *testing.T) {
	e := startIssuerDataPod(t, &v1alpha1.SignInSettings{
		OIDCIssuer:         testIssuer,
		IssuerSecondFactor: v1alpha1.IssuerSecondFactorAdmins,
		PasswordSignIn:     v1alpha1.PasswordSignInAdmins,
	}, testClient)
	// The cases run in order on the one engine: each is a write from the one
	// before, and the engine refuses only a value the write changes.
	for _, c := range []struct {
		name             string
		factor           v1alpha1.IssuerSecondFactor
		password         v1alpha1.PasswordSignIn
		refused, inForce string
	}{
		{name: "inside the class's limits", factor: v1alpha1.IssuerSecondFactorEveryone,
			password: v1alpha1.PasswordSignInOff, inForce: crewletOff},
		{name: "at the class's limits", factor: v1alpha1.IssuerSecondFactorAdmins,
			password: v1alpha1.PasswordSignInAdmins, inForce: crewletAdmins},
		{name: "a second factor asked of fewer than the class asks", factor: v1alpha1.IssuerSecondFactorNone,
			password: v1alpha1.PasswordSignInAdmins, refused: keyIssuerFactor},
		{name: "a password allowed to more than the class allows", factor: v1alpha1.IssuerSecondFactorAdmins,
			password: v1alpha1.PasswordSignInEveryone, refused: keyPasswordSignIn},
	} {
		t.Run(c.name, func(t *testing.T) {
			doc := issuerCompany(t, v1alpha1.CompanySignInSettings{
				OIDCClientID: testClient, IssuerSecondFactor: c.factor, PasswordSignIn: c.password,
			})
			req := engine.ApplyRequest{Document: doc.YAML, Summary: "the issuer's sign-in policy"}
			if c.refused == "" {
				active := applyAndWait(t, e, req)
				if diff, err := Diff(doc.YAML, active.Document); err != nil || len(diff) > 0 {
					t.Errorf("the engine serves the document back differing at %q (%v):\n%s", paths(diff), err, active.Document)
				}
				if got := passwordSignInInForce(t, e); got != c.inForce {
					t.Errorf("the engine lets %q sign in with a password, want %q", got, c.inForce)
				}
				return
			}
			_, err := e.Client().ApplyConfig(t.Context(), req)
			refusal, ok := errors.AsType[*engine.ValidationError](err)
			if !ok {
				t.Fatalf("applying %s past the class's limit = %v, want the engine's refusal of the document", c.refused, err)
			}
			limit := "api.auth.limits." + strings.TrimPrefix(c.refused, "sign_in.")
			if len(refusal.Problems) != 1 || refusal.Problems[0].Path != c.refused ||
				!strings.Contains(refusal.Problems[0].Message, limit) {
				t.Fatalf("the engine refused %+v, want %s alone, past %s", refusal.Problems, c.refused, limit)
			}
			if ref, ok := doc.Attribute(PathOf(refusal.Problems[0].Segments)); !ok || ref.Kind != KindCompany {
				t.Errorf("the refusal at %s is attributed to %v, want the Company", c.refused, ref)
			}
		})
	}
}

// TestContractPasswordSignInFollowsTheIssuer holds what the API and the docs
// say of passwordSignIn to who the engine lets sign in with a password
// (/auth/config): admins where the Company says nothing, the class's limit
// over a Company that says nothing, and everyone on a data pod that signs
// nobody in through an issuer, whatever the company document says, which is
// why the API refuses the field without oidcClientID.
func TestContractPasswordSignInFollowsTheIssuer(t *testing.T) {
	for _, c := range []struct {
		name, client, inForce string
		limits                v1alpha1.SignInSettings
		signIn                v1alpha1.CompanySignInSettings
	}{
		{name: "a company that says nothing", client: testClient,
			limits: v1alpha1.SignInSettings{OIDCIssuer: testIssuer}, inForce: crewletAdmins},
		{name: "a company that says nothing, on a class of single sign-on only", client: testClient,
			limits:  v1alpha1.SignInSettings{OIDCIssuer: testIssuer, PasswordSignIn: v1alpha1.PasswordSignInOff},
			inForce: crewletOff},
		// The API refuses this Company; its document is rendered all the
		// same, to show the engine does nothing with the value.
		{name: "a company with no client at the issuer",
			limits:  v1alpha1.SignInSettings{OIDCIssuer: testIssuer},
			signIn:  v1alpha1.CompanySignInSettings{PasswordSignIn: v1alpha1.PasswordSignInOff},
			inForce: crewletEveryone},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := startIssuerDataPod(t, &c.limits, c.client)
			c.signIn.OIDCClientID = c.client
			applyAndWait(t, e, engine.ApplyRequest{Document: issuerCompany(t, c.signIn).YAML, Summary: "a company"})
			if got := passwordSignInInForce(t, e); got != c.inForce {
				t.Errorf("the engine lets %q sign in with a password, want %q", got, c.inForce)
			}
		})
	}
}

// startIssuerDataPod runs a data pod, reached over https, of a class whose
// sign-in is limits, for a Company whose client at the issuer is client
// (none, for "").
func startIssuerDataPod(t *testing.T, limits *v1alpha1.SignInSettings, client string) *enginetest.Engine {
	t.Helper()
	in := bootstrapCases()[0].input(t)
	in.ExternalURL = nimbusAPI
	in.Class.Spec.SignIn = *limits
	in.Company.Spec.SignIn.OIDCClientID = client
	e, _ := startDataPod(t, in)
	return e
}

// issuerCompany is the minimal company's document with signIn as its
// Company's spec.signIn.
func issuerCompany(t *testing.T, signIn v1alpha1.CompanySignInSettings) *Document {
	t.Helper()
	in := companyCaseNamed(t, caseMinimal).input(t)
	in.Company.Spec.SignIn = signIn
	doc, err := Company(in)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// applyAndWait applies req and waits until the node has applied it, which
// is when its sign-ins follow the document, and returns what it serves.
func applyAndWait(t *testing.T, e *enginetest.Engine, req engine.ApplyRequest) engine.ActiveConfig {
	t.Helper()
	applied, err := e.Client().ApplyConfig(t.Context(), req)
	if err != nil {
		t.Fatalf("applying the company document: %v", err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		health, err := e.Client().Health(t.Context())
		if err == nil && health.AppliedEpoch >= applied.Epoch {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the node has not applied epoch %d after 30s (health %+v, %v)", applied.Epoch, health, err)
		}
		time.Sleep(200 * time.Millisecond)
	}
	active, err := e.Client().ActiveConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return active
}

// passwordSignInInForce is who the engine says may sign in with a password,
// as a sign-in page reads it before anybody has signed in.
func passwordSignInInForce(t *testing.T, e *enginetest.Engine) string {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, e.URL+"/auth/config", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var posture struct {
		PasswordSignIn string `json:"password_sign_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&posture); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /auth/config: %d, %v", resp.StatusCode, err)
	}
	return posture.PasswordSignIn
}
