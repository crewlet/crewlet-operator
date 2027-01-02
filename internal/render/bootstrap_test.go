package render

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/yaml"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// testTokens are the API tokens every bootstrap case is rendered with, and
// testObjects the S3 keys of the cases whose class names none of its own;
// testBackups are those of testBackupsBucket, which the backups are copied to.
// Each token is 43 characters, the length of the tokens the operator
// generates: Crewlet refuses a token under 26 (secrets.CheckOperatorToken).
var (
	testTokens = APITokens{
		Operator: "test-operator-token-0123456789abcdefghijklm",
		Access:   "test-access-token-0123456789abcdefghijklmno",
	}
	testObjects = S3Credentials{AccessKeyID: "test-access-key-id", SecretAccessKey: "test-secret-access-key"}
	testBackups = S3Credentials{AccessKeyID: "test-backups-key-id", SecretAccessKey: "test-backups-secret-key"}

	testBackupsBucket = v1alpha1.S3BucketSettings{Region: "eu-west-1", Bucket: "tenants-backups"}
)

// The keyring of the rotation case: rotatedKey seals, and staleKey, an id
// YAML would read as a date unless it is quoted, still opens what it sealed.
const (
	rotatedKey = "2026-10.b"
	staleKey   = "2026-01-01"
)

// otherKeyMaterial is a second key's material, so the rotation case's keys
// differ.
const otherKeyMaterial = "ZmVkY2JhOTg3NjU0MzIxMGZlZGNiYTk4NzY1NDMyMTA="

type bootstrapCase struct {
	name string
	// from names the input the case is rendered from, when it is not the
	// case's own: a case that differs only in the addresses below.
	from    string
	keyring Keyring
	objects *S3Credentials
	// external, public, artifacts and origins are the addresses the engine
	// is reached at, as the controller derives them: unset, the
	// port-forward address of a class that routes no API, the public
	// listener's address inside the cluster, and no artifact origin.
	external, public, artifacts string
	origins                     []string
	// proxies are the class's trusted proxies, which a case rendered from
	// another's input adds to that input's class.
	proxies []string
	// signIn is the class's sign-in, which a case rendered from another's
	// input gives that input's class.
	signIn v1alpha1.SignInSettings
	// dictation is the class's dictation, which a case rendered from
	// another's input gives that input's class.
	dictation v1alpha1.DictationSettings
	// founder is the Company's founder seed.
	founder *FounderInvitation
	// accessToken is the class's spec.accessToken, which a case rendered
	// from another's input gives that input's class.
	accessToken v1alpha1.AccessTokenPolicy
	// operate is the class's operate grant, which a case rendered from
	// another's input gives that input's class, with testOperateCredential.
	operate []string
	// platformMail is whether the data pod hands its platform mail to a
	// relay, with testPlatformMail's key.
	platformMail bool
	// settings are the class's engine settings, and turns its
	// data.maxConcurrentTurns, which a case rendered from another's input
	// gives that input's class.
	settings []v1alpha1.EngineSetting
	turns    int32
	// advisories are the advisories Crewlet's validator gives the Tier A,
	// about a choice of the platform's that the render carries through.
	advisories []advisory
	// engine is the engine image the document is rendered for; empty is
	// the newest engine.
	engine string
	// email is the class's offer of email for agents, nil for none.
	email *v1alpha1.EmailSettings
}

// advisoryNoTrustedProxy is Crewlet's advisory on an https api.external_url
// with no api.trusted_proxies: something in front of the engine terminates
// TLS, and unless it is named every caller shows its address. Only the
// platform knows its proxies' addresses, so a routed engine reached over
// https draws it until its class names them (spec.exposure.trustedProxies).
var advisoryNoTrustedProxy = advisory{path: "api.trusted_proxies", says: "trusts no proxy"}

// advisoryArtifactsSameSite is Crewlet's advisory on an artifact origin on the
// dashboard's site, as a port-forwarded one is.
var advisoryArtifactsSameSite = advisory{path: "api.artifacts.external_url", says: "same site as the dashboard"}

// advisoryAcknowledgedBackups is Crewlet's advisory on a class that sets
// stream.tracker_retention.backup_floor to operator: each log then grows until
// somebody acknowledges a backup of it.
var advisoryAcknowledgedBackups = advisory{
	path: "stream.tracker_retention.backup_floor", says: "as far as a backup of that log has been acknowledged",
}

// nimbusAPI, nimbusHooks and nimbusArtifacts are the addresses of the cases
// whose class routes them over HTTPS.
const (
	nimbusAPI       = "https://nimbus.api.example.com"
	nimbusHooks     = "https://nimbus.hooks.example.com"
	nimbusArtifacts = "https://{artifact}.nimbus.usercontent.example"
)

// caseNATS is the bootstrap case of the defaults: a class whose object store
// is the company's own event stream, and a Company under Enforce. The cases
// that differ from it only in where the engine is reached are rendered from
// its input.
const caseNATS = "nats"

func bootstrapCases() []bootstrapCase {
	return []bootstrapCase{
		{name: caseNATS, keyring: Keyring{ActiveKeyID: "k1", Keys: map[string]string{"k1": testKeyMaterial}}},
		{
			name:    "s3",
			keyring: Keyring{ActiveKeyID: rotatedKey, Keys: map[string]string{rotatedKey: testKeyMaterial, staleKey: otherKeyMaterial}},
			objects: &testObjects,
		},
		{name: "s3-workload-identity", keyring: Keyring{ActiveKeyID: "k1", Keys: map[string]string{"k1": testKeyMaterial}}},
		// The nats case's company leaves managementPolicy to its default,
		// Enforce; these two set the others.
		{name: "observe", keyring: Keyring{ActiveKeyID: "k1", Keys: map[string]string{"k1": testKeyMaterial}}},
		{name: "seed", keyring: Keyring{ActiveKeyID: "k1", Keys: map[string]string{"k1": testKeyMaterial}}},
		// A class that allows seat pools: the data pod opens its leaf
		// listener.
		{name: caseSeatPools, keyring: Keyring{ActiveKeyID: "k1", Keys: map[string]string{"k1": testKeyMaterial}}},
		// A Company that states a port-forwarded artifact origin.
		{
			name: "artifacts-port-forward", from: caseNATS, keyring: Keyring{ActiveKeyID: "k1", Keys: map[string]string{"k1": testKeyMaterial}},
			artifacts:  fmt.Sprintf("http://localhost:%d", ArtifactsPort),
			advisories: []advisory{advisoryArtifactsSameSite},
		},
		// A class that routes the API, the webhooks and the artifacts over HTTPS.
		{
			name: "https-route", from: caseNATS, keyring: Keyring{ActiveKeyID: "k1", Keys: map[string]string{"k1": testKeyMaterial}},
			external: nimbusAPI, public: nimbusHooks, artifacts: nimbusArtifacts,
			advisories: []advisory{advisoryNoTrustedProxy},
		},
		// A Company that states where people reach the dashboard, ahead of
		// the class's API route, which stays an origin it is reached on; and
		// a shared artifact origin.
		{
			name: "route-origin", from: caseNATS, keyring: Keyring{ActiveKeyID: "k1", Keys: map[string]string{"k1": testKeyMaterial}},
			external: "https://crewlet.sso.example.com/nimbus", origins: []string{nimbusAPI},
			artifacts:  "https://artifacts.usercontent.example",
			advisories: []advisory{advisoryNoTrustedProxy},
		},
		// The https route of a class that names the proxies in front of
		// the engine, which Crewlet then has nothing to advise about.
		{
			name: "https-route-proxied", from: caseNATS, keyring: Keyring{ActiveKeyID: "k1", Keys: map[string]string{"k1": testKeyMaterial}},
			external: nimbusAPI, public: nimbusHooks, artifacts: nimbusArtifacts,
			proxies: testProxies,
		},
		// A class that lets people sign in with a password alone, reached
		// through a port-forward: on loopback, Crewlet needs no
		// acknowledgement and says nothing.
		{
			name: "sign-in-optional", from: caseNATS, keyring: Keyring{ActiveKeyID: "k1", Keys: map[string]string{"k1": testKeyMaterial}},
			signIn: v1alpha1.SignInSettings{SecondFactor: v1alpha1.SecondFactorOptional},
		},
		// The same over the class's https route, which needs the class's
		// acknowledgement, and which Crewlet then warns of at every start.
		{
			name: "sign-in-acknowledged", from: caseNATS, keyring: Keyring{ActiveKeyID: "k1", Keys: map[string]string{"k1": testKeyMaterial}},
			external: nimbusAPI, public: nimbusHooks, artifacts: nimbusArtifacts, proxies: testProxies,
			signIn:     v1alpha1.SignInSettings{SecondFactor: v1alpha1.SecondFactorOptional, AcceptInsecure: new(true)},
			advisories: []advisory{advisoryInsecureSignIn},
		},
		// A class that sets every dictation limit and a prepared recognizer.
		{
			name: "dictation", from: caseNATS, keyring: Keyring{ActiveKeyID: "k1", Keys: map[string]string{"k1": testKeyMaterial}},
			dictation: testDictation,
		},
		// A Company that seeds its first person.
		{
			name: caseFounder, from: caseNATS, keyring: Keyring{ActiveKeyID: "k1", Keys: map[string]string{"k1": testKeyMaterial}},
			founder: &testFounder,
		},
		// A class that publishes no access token, whose company seeds its
		// first person: the engine knows the operator's token alone.
		{
			name: caseNoAccessToken, from: caseNATS, keyring: Keyring{ActiveKeyID: "k1", Keys: map[string]string{"k1": testKeyMaterial}},
			founder: &testFounder, accessToken: v1alpha1.AccessTokenNone,
		},
		// A class that grants the operator the operate routes.
		{
			name: caseOperate, from: caseNATS, keyring: Keyring{ActiveKeyID: "k1", Keys: map[string]string{"k1": testKeyMaterial}},
			operate: testOperateSources,
		},
		// A class that hands its companies' platform mail to a relay, which
		// needs a company reached over https.
		{
			name: "platform-mail", from: caseNATS, keyring: Keyring{ActiveKeyID: "k1", Keys: map[string]string{"k1": testKeyMaterial}},
			external: nimbusAPI, public: nimbusHooks, platformMail: true,
			advisories: []advisory{advisoryNoTrustedProxy},
		},
		// A class that gives every engine setting it may, and says how many
		// turns its data pods run at once.
		{
			name: caseSettings, from: caseNATS, keyring: Keyring{ActiveKeyID: "k1", Keys: map[string]string{"k1": testKeyMaterial}},
			settings: testSettings, turns: 12,
			advisories: []advisory{advisoryAcknowledgedBackups},
		},
		// A class that offers its companies email for their agents.
		{
			name: caseEmail, from: caseNATS, keyring: Keyring{ActiveKeyID: "k1", Keys: map[string]string{"k1": testKeyMaterial}},
			email: &v1alpha1.EmailSettings{TrustedProxies: []string{"192.0.2.0/28", "2001:db8::/64"}},
		},
		// The defaults for an engine older than every key of the version
		// table, in a class that offers one of them: the tokens are written as
		// themselves, and the data pod is no mail server.
		{
			name: casePreviousMinor, from: caseNATS, keyring: Keyring{ActiveKeyID: "k1", Keys: map[string]string{"k1": testKeyMaterial}},
			engine: previousMinorEngine, email: &v1alpha1.EmailSettings{},
		},
	}
}

// casePreviousMinor is the bootstrap case rendered for previousMinorEngine.
const casePreviousMinor = "previous-minor"

// previousMinorEngine is an engine image of a minor before any key of the
// version table.
const previousMinorEngine = "ghcr.io/crewlet/crewlet-operator/engine:v1.0.4"

// caseFounder is the bootstrap case whose Company seeds its first person, and
// the seat that person holds.
const caseFounder = "founder"

// The keys of api.auth.founder that a test reads or sets as written.
const (
	founderEmail        = "email"
	founderInvitationID = "invitation_id"
)

// testFounder is the founder seed of that case: a link secret of 32 bytes in
// unpadded base64url, as the engine admits one.
//
//nolint:gosec // G101: a fixed test link of no company, whose secret is bytes 0 to 31.
var testFounder = FounderInvitation{
	Seat: caseFounder, Email: "founder@acme.example", InvitationID: "01937b6a-2f4c-7d8e-9a1b-2c3d4e5f6a7b",
	Secret: "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8",
}

// caseNoAccessToken is the bootstrap case whose class publishes no access
// token.
const caseNoAccessToken = "no-access-token"

// caseOperate is the bootstrap case whose class grants the operate routes.
const caseOperate = "operate"

// testOperateCredential is the operate credential of the cases whose class
// grants the operate routes: 43 characters, as the operator mints one.
const testOperateCredential = "test-operate-credential-0123456789abcdefghi"

// testOperateSources are the operate grant's allowed sources in those cases.
var testOperateSources = []string{"10.244.0.0/16", "fd00:10:244::/56"}

// testDictation is a class's dictation with every limit set, inside Crewlet's
// ranges, and a recognizer prepared on the data volume.
var testDictation = v1alpha1.DictationSettings{
	RecognizerDir: "speech", MaxConcurrent: 8, SessionSeconds: 600, IdleSeconds: 30,
}

// testProxies are the trusted proxies of the cases whose class names them.
var testProxies = []string{"10.244.0.0/16", "fd00:10:244::/56"}

// advisoryInsecureSignIn is Crewlet's advisory on api.auth.accept_insecure,
// which it gives at every start of a node that serves the API with it set:
// the acknowledgement makes the posture legal and is still said out loud.
var advisoryInsecureSignIn = advisory{path: "api.auth.accept_insecure", says: "insecure sign-in settings are allowed"}

// limitOptional is Crewlet's api.auth.limits.second_factor for a class whose
// companies may drop the second factor, spelled here rather than taken from
// the render, so that the tests hold the render to the engine's spelling.
const limitOptional = "optional"

// advisoryPlainHTTP is Crewlet's advisory on an http api.external_url whose
// host is not on loopback: the session cookie cannot be Secure there.
var advisoryPlainHTTP = advisory{path: "api.external_url", says: "uses plain http"}

func (c *bootstrapCase) input(t *testing.T) *BootstrapInput {
	t.Helper()
	o := load(t, filepath.Join("testdata", "bootstrap", cmp.Or(c.from, c.name)+".input.yaml"))
	in := reachedAtDefaults(&BootstrapInput{
		Company: o.company, Class: o.class, Keyring: c.keyring, Tokens: testTokens, Objects: c.objects,
		VolumeSize: *o.class.Spec.Data.Storage.Size, AllowedOrigins: c.origins,
	})
	in.ExternalURL = cmp.Or(c.external, in.ExternalURL)
	in.PublicURL = cmp.Or(c.public, in.PublicURL)
	in.ArtifactsURL = cmp.Or(c.artifacts, in.ArtifactsURL)
	if c.proxies != nil {
		in.Class.Spec.Exposure.TrustedProxies = c.proxies
	}
	if c.signIn != (v1alpha1.SignInSettings{}) {
		in.Class.Spec.SignIn = c.signIn
	}
	if c.dictation != (v1alpha1.DictationSettings{}) {
		in.Class.Spec.Dictation = c.dictation
	}
	if c.founder != nil {
		founder := *c.founder
		in.Founder = &founder
	}
	if c.operate != nil {
		in.Class.Spec.Operate.AllowedSources = c.operate
		in.OperateCredential = testOperateCredential
	}
	if c.accessToken != "" {
		in.Class.Spec.AccessToken = c.accessToken
	}
	if c.platformMail {
		in.PlatformMail = testPlatformMail()
	}
	in.Class.Spec.Engine.Settings = c.settings
	in.Class.Spec.Data.MaxConcurrentTurns = c.turns
	in.Engine = c.engine
	in.Class.Spec.Email = c.email
	return in
}

// reachedAtDefaults gives in the addresses the controller gives the data pod
// of a Company that states none and whose class routes nothing: where
// kubectl port-forward serves the API, and the public listener inside the
// cluster.
func reachedAtDefaults(in *BootstrapInput) *BootstrapInput {
	in.ExternalURL = fmt.Sprintf("http://localhost:%d", APIPort)
	in.PublicURL = fmt.Sprintf("http://%s-engine.%s.svc:%d", in.Company.Name, in.Company.Namespace, PublicPort)
	return in
}

// TestBootstrapGolden pins each Tier A and the environment it needs.
func TestBootstrapGolden(t *testing.T) {
	for _, c := range bootstrapCases() {
		t.Run(c.name, func(t *testing.T) {
			doc, err := Bootstrap(c.input(t))
			if err != nil {
				t.Fatal(err)
			}
			golden(t, filepath.Join("testdata", "bootstrap", c.name+".yaml"), doc.YAML)
			env, err := yaml.Marshal(doc.Env)
			if err != nil {
				t.Fatal(err)
			}
			golden(t, filepath.Join("testdata", "bootstrap", c.name+".env.yaml"), env)
		})
	}
}

var envPointer = regexp.MustCompile(`\$\{([A-Z0-9_]+)\}`)

// TestBootstrapEnvIsExactlyTheReferences holds Env to the document: the pod
// is given every variable the document refers to, so each reference
// resolves, and nothing else, so nothing reaches the engine's environment
// that its configuration does not name.
func TestBootstrapEnvIsExactlyTheReferences(t *testing.T) {
	for _, c := range bootstrapCases() {
		t.Run(c.name, func(t *testing.T) {
			doc, err := Bootstrap(c.input(t))
			if err != nil {
				t.Fatal(err)
			}
			var referenced []string
			for _, m := range envPointer.FindAllStringSubmatch(string(doc.YAML), -1) {
				referenced = append(referenced, m[1])
			}
			slices.Sort(referenced)
			referenced = slices.Compact(referenced)
			given := make([]string, 0, len(doc.Env))
			for _, e := range doc.Env {
				given = append(given, e.Name)
			}
			if !slices.Equal(referenced, given) {
				t.Errorf("the document refers to %v, the pod is given %v", referenced, given)
			}
		})
	}
}

// TestBootstrapKeepsEveryCredentialOutOfTheEnvironment: the engine resolves
// a ${NAME} in its company document from its environment, so a credential
// in the environment is one a writer of that document can have the engine
// send anywhere. Every credential is in the document, which the operator
// keeps in a Secret, the API tokens as their digests for an engine that reads
// them so, and the environment holds the pod's name alone.
func TestBootstrapKeepsEveryCredentialOutOfTheEnvironment(t *testing.T) {
	c := bootstrapCases()[1]
	in := c.input(t)
	doc, err := Bootstrap(in)
	if err != nil {
		t.Fatal(err)
	}
	tokens := []string{testTokens.Operator, testTokens.Access}
	if EngineReads(in.Engine, KeyTokenSHA256) {
		tokens = []string{digest(testTokens.Operator), digest(testTokens.Access)}
	}
	credentials := slices.Concat(tokens, []string{testObjects.AccessKeyID, testObjects.SecretAccessKey},
		slices.Collect(maps.Values(c.keyring.Keys)))
	for _, credential := range credentials {
		if !strings.Contains(string(doc.YAML), credential) {
			t.Errorf("the document does not hold the credential %q", credential)
		}
	}
	for _, e := range doc.Env {
		if e.Name != EnvNodeID || e.Value != "" || e.ValueFrom == nil || e.ValueFrom.FieldRef == nil ||
			e.ValueFrom.FieldRef.FieldPath != "metadata.name" {
			t.Errorf("the pod's environment holds %+v; it must hold the pod's name alone", e)
		}
	}
}

// TestBootstrapRefusesAKeyringItCannotReference covers the keyring Secret's
// ids and material, which come from a Secret anyone allowed to edit it can
// change. Each refusal is ErrKeyringInvalid, which is what the controller
// holds the pods back as KeyringInvalid on, and no other failure is.
func TestBootstrapRefusesAKeyringItCannotReference(t *testing.T) {
	for _, c := range []struct {
		name    string
		keyring Keyring
		want    string
	}{
		{"no keys", Keyring{}, "holds no key"},
		{"active key missing", Keyring{ActiveKeyID: "k2", Keys: map[string]string{"k1": testKeyMaterial}}, `no key "k2"`},
		{"not a key id", Keyring{ActiveKeyID: "k1", Keys: map[string]string{"k1": testKeyMaterial, "k:2": testKeyMaterial}}, `"k:2"`},
		{"not base64", Keyring{ActiveKeyID: "k1", Keys: map[string]string{"k1": "material"}}, `"k1" is not base64 of 32 bytes`},
		{"a short key", Keyring{ActiveKeyID: "k1", Keys: map[string]string{"k1": "c2hvcnQ="}}, `"k1" is not base64 of 32 bytes`},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := bootstrapCases()[0].input(t)
			in.Keyring = c.keyring
			_, err := Bootstrap(in)
			if !errors.Is(err, ErrKeyringInvalid) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want ErrKeyringInvalid naming %s", err, c.want)
			}
		})
	}
}

// TestBootstrapPlacesTheDataPodInTheDataPool ties the two documents
// together: every agent seat is pinned to the data pool, so the data pod
// must carry that label or no seat would ever run.
func TestBootstrapPlacesTheDataPodInTheDataPool(t *testing.T) {
	doc, err := Bootstrap(bootstrapCases()[0].input(t))
	if err != nil {
		t.Fatal(err)
	}
	if got := flatten(t, doc.YAML)["node.labels."+PoolLabel]; got != v1alpha1.DataPool {
		t.Fatalf("node.labels[%s] = %v, want %s", PoolLabel, got, v1alpha1.DataPool)
	}
}

// TestEveryEnginesFileNamesTheOperatorAsItsWriter: an engine whose file names
// nobody offers to change it, and the operator's next render takes the change
// away again.
func TestEveryEnginesFileNamesTheOperatorAsItsWriter(t *testing.T) {
	documents := map[string][]byte{}
	for _, c := range bootstrapCases() {
		doc, err := Bootstrap(c.input(t))
		if err != nil {
			t.Fatal(err)
		}
		documents["the data pod's, "+c.name] = doc.YAML
	}
	for _, c := range seatPodCases() {
		in, _ := c.input(t)
		doc, err := SeatPodBootstrap(in)
		if err != nil {
			t.Fatal(err)
		}
		documents["a seat pod's, "+c.name] = doc.YAML
	}
	for name, document := range documents {
		if got := flatten(t, document)["node.managed_by"]; got != "crewlet-operator" {
			t.Errorf("%s: node.managed_by = %v, want crewlet-operator", name, got)
		}
	}
}

// TestBootstrapServesOutsidePartiesOnTheirOwnListener pins the data pod's
// listeners: the admin API on APIPort and the routes outside parties call on
// PublicPort, opened on every data pod whatever its class routes, so that a
// class's exposure never decides which routes the admin port serves;
// artifacts on ArtifactsPort only for an artifact origin; and a seat pod
// opens neither.
func TestBootstrapServesOutsidePartiesOnTheirOwnListener(t *testing.T) {
	for _, c := range bootstrapCases() {
		t.Run(c.name, func(t *testing.T) {
			doc, err := Bootstrap(c.input(t))
			if err != nil {
				t.Fatal(err)
			}
			leaves := flatten(t, doc.YAML)
			if got := leaves["api.port"]; fmt.Sprint(got) != fmt.Sprint(APIPort) {
				t.Errorf("api.port = %v, want %d", got, APIPort)
			}
			if got := leaves["api.public.port"]; fmt.Sprint(got) != fmt.Sprint(PublicPort) {
				t.Errorf("api.public.port = %v, want %d: the webhooks would share the admin API's listener", got, PublicPort)
			}
			in := c.input(t)
			port, address := leaves["api.artifacts.port"], leaves["api.artifacts.external_url"]
			switch {
			case in.ArtifactsURL == "" && (port != nil || address != nil):
				t.Errorf("api.artifacts is port %v at %v for a Company with no artifact origin", port, address)
			case in.ArtifactsURL != "" && (fmt.Sprint(port) != fmt.Sprint(ArtifactsPort) || address != in.ArtifactsURL):
				t.Errorf("api.artifacts is port %v at %v, want %d at %s", port, address, ArtifactsPort, in.ArtifactsURL)
			}
		})
	}
	for _, c := range seatPodCases() {
		t.Run("seat pod "+c.name, func(t *testing.T) {
			in, _ := c.input(t)
			doc, err := SeatPodBootstrap(in)
			if err != nil {
				t.Fatal(err)
			}
			for key := range flatten(t, doc.YAML) {
				if strings.HasPrefix(key, "api.public") || strings.HasPrefix(key, "api.artifacts") {
					t.Errorf("a seat pod's Tier A sets %s: it serves no public route and frames nothing", key)
				}
			}
		})
	}
}

// TestBootstrapNamesTheOperatorTheOnlyWriterUnderEnforce pins
// api.auth.company_writers per management policy: under Enforce the
// operator's own token alone may change the company document, so the engine
// refuses an edit the operator would overwrite; under Observe and Seed the
// engine's own users own the document, and no list stands in their way.
func TestBootstrapNamesTheOperatorTheOnlyWriterUnderEnforce(t *testing.T) {
	for _, c := range []struct {
		policy v1alpha1.ManagementPolicy
		want   []string
	}{
		{policy: "", want: []string{TokenOperator}},
		{policy: v1alpha1.ManagementPolicyEnforce, want: []string{TokenOperator}},
		{policy: v1alpha1.ManagementPolicyObserve},
		{policy: v1alpha1.ManagementPolicySeed},
	} {
		t.Run(cmp.Or(string(c.policy), "unset"), func(t *testing.T) {
			in := bootstrapCases()[0].input(t)
			in.Company.Spec.Config.ManagementPolicy = c.policy
			doc, err := Bootstrap(in)
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				API struct {
					Auth map[string]any `json:"auth"`
				} `json:"api"`
			}
			if err := yaml.Unmarshal(doc.YAML, &got); err != nil {
				t.Fatal(err)
			}
			writers, present := got.API.Auth["company_writers"]
			if c.want == nil {
				if present {
					t.Fatalf("api.auth.company_writers = %v under %q, want it absent", writers, c.policy)
				}
				return
			}
			if fmt.Sprint(writers) != fmt.Sprint(c.want) {
				t.Fatalf("api.auth.company_writers = %v under %q, want %v", writers, c.policy, c.want)
			}
		})
	}
}

// TestBootstrapServesAdminToBothTokens pins the data pod's authority: it
// serves admin, and each token holds exactly admin. The operator's own calls
// are all admin's in Crewlet's authority table, so a narrower grant is an
// operator the engine refuses its own document; the published token holds
// what the operator does. A grant the engine does not need would widen what
// a leaked token opens, and a posture of refuse with an admin token is one
// the engine refuses to start on.
func TestBootstrapServesAdminToBothTokens(t *testing.T) {
	for _, c := range bootstrapCases() {
		t.Run(c.name, func(t *testing.T) {
			doc, err := Bootstrap(c.input(t))
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				API struct {
					Auth struct {
						Admin  string `json:"admin"`
						Tokens []struct {
							ID     string   `json:"id"`
							Grants []string `json:"grants"`
						} `json:"tokens"`
					} `json:"auth"`
				} `json:"api"`
			}
			if err := yaml.Unmarshal(doc.YAML, &got); err != nil {
				t.Fatal(err)
			}
			if got.API.Auth.Admin != "serve" {
				t.Errorf("api.auth.admin = %q, want serve", got.API.Auth.Admin)
			}
			ids := make([]string, 0, len(got.API.Auth.Tokens))
			for _, token := range got.API.Auth.Tokens {
				ids = append(ids, token.ID)
				if !slices.Equal(token.Grants, []string{"admin"}) {
					t.Errorf("token %s holds %v, want [admin]", token.ID, token.Grants)
				}
			}
			want := []string{TokenOperator, TokenAccess}
			if !PublishesAccessToken(c.input(t).Class) {
				want = want[:1]
			}
			if !slices.Equal(ids, want) {
				t.Errorf("api.auth.tokens are %v, want %v", ids, want)
			}
		})
	}
}

// TestBootstrapNeedsTheEnginesAddresses: Crewlet refuses to start a node
// that serves the API without api.external_url, or that opens its public
// listener without api.public.external_url, so the render refuses a Tier A
// without either rather than a pod that crash-loops.
func TestBootstrapNeedsTheEnginesAddresses(t *testing.T) {
	for _, c := range []struct {
		name   string
		mutate func(*BootstrapInput)
	}{
		{"no external address", func(in *BootstrapInput) { in.ExternalURL = "" }},
		{"no public address", func(in *BootstrapInput) { in.PublicURL = "" }},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := bootstrapCases()[0].input(t)
			c.mutate(in)
			if _, err := Bootstrap(in); !errors.Is(err, ErrNoAddress) {
				t.Fatalf("Bootstrap() = %v, want ErrNoAddress", err)
			}
		})
	}
}

// loopbackCases are addresses a data pod's engine may be told people reach it
// at, each with whether Crewlet reads it as on loopback, and so lets a second
// factor be optional there without the acknowledgement. TestLoopback holds
// the render's verdict to them, and TestContractSignInPosture the engine's.
// They include what a browser would call localhost and the engine does not,
// an absolute name's trailing dot: the operator follows the engine, which is
// what refuses to start.
var loopbackCases = []struct {
	address  string
	loopback bool
}{
	{"http://localhost:8080", true},
	{"http://LOCALHOST:8080", true},
	{"http://LocalHost", true},
	{"https://localhost", true},
	{"http://localhost:8080/nimbus/", true},
	{"http://127.0.0.1:8080", true},
	{"http://127.0.0.2:8080", true},
	{"http://127.255.255.254", true},
	{"http://[::1]:8080", true},
	{"http://[::1]", true},
	{"http://[::ffff:127.0.0.1]:8080", true},
	{"http://10.1.2.3:8080", false},
	{"http://0.0.0.0:8080", false},
	{"http://[2001:db8::1]:8080", false},
	{"https://crewlet.example.com", false},
	{"https://localhost.example.com", false},
	{"http://nimbus-engine.tenant-nimbus.svc:8080", false},
	{"http://localhost.", false},
}

// TestLoopback holds the render's reading of an address to Crewlet's
// (config.API.externalLoopback): a host of localhost in any case, or a
// loopback IP of either family, and nothing else. Beyond loopbackCases, which
// the engine is asked about too, come the addresses the engine refuses for
// their shape before it asks where they are: one that does not parse is not
// on loopback, nor is an IPv4 address shortened as a browser would read it,
// which is no IP to Go; and the spaces around an address are not part of it,
// as config.API.ExternalBase trims them before the engine judges.
func TestLoopback(t *testing.T) {
	cases := append(slices.Clone(loopbackCases), []struct {
		address  string
		loopback bool
	}{
		{"http://::1:8080", false},
		{"http://[::1", false},
		{"http://127.1:8080", false},
		{" http://localhost:8080 ", true},
	}...)
	for _, c := range cases {
		t.Run(c.address, func(t *testing.T) {
			if got := loopback(c.address); got != c.loopback {
				t.Errorf("loopback(%q) = %v, want %v", c.address, got, c.loopback)
			}
		})
	}
}

// TestBootstrapSignInFollowsTheClass pins api.auth.limits.second_factor and
// api.auth.accept_insecure to the class's spec.signIn: Required, the API's
// default, is left out, since an unset limit is Crewlet's required and a
// written one would restart every data pod on the operator's upgrade for
// nothing; Optional is written, with accept_insecure while the class
// acknowledges it. A class that lets people sign in with a password alone at
// an address off loopback, without the acknowledgement, is refused
// (ErrSignInNotAcknowledged): Crewlet refuses to start on it.
func TestBootstrapSignInFollowsTheClass(t *testing.T) {
	const routed = nimbusAPI
	for _, c := range []struct {
		name           string
		signIn         v1alpha1.SignInSettings
		external       string
		limit          any
		acceptInsecure any
		refused        bool
	}{
		{name: "unset"},
		{name: "unset, routed", external: routed},
		{name: "Required", signIn: v1alpha1.SignInSettings{SecondFactor: v1alpha1.SecondFactorRequired}, external: routed},
		{name: "Optional on loopback", signIn: v1alpha1.SignInSettings{SecondFactor: v1alpha1.SecondFactorOptional}, limit: limitOptional},
		{
			name:   "Optional on loopback, acknowledged anyway",
			signIn: v1alpha1.SignInSettings{SecondFactor: v1alpha1.SecondFactorOptional, AcceptInsecure: new(true)},
			limit:  limitOptional, acceptInsecure: true,
		},
		{
			name:   "Optional off loopback, acknowledged",
			signIn: v1alpha1.SignInSettings{SecondFactor: v1alpha1.SecondFactorOptional, AcceptInsecure: new(true)},
			limit:  limitOptional, acceptInsecure: true, external: routed,
		},
		{
			name:     "Optional off loopback, acknowledgement false",
			signIn:   v1alpha1.SignInSettings{SecondFactor: v1alpha1.SecondFactorOptional, AcceptInsecure: new(false)},
			external: routed, refused: true,
		},
		{
			name:     "Optional off loopback, unacknowledged",
			signIn:   v1alpha1.SignInSettings{SecondFactor: v1alpha1.SecondFactorOptional},
			external: routed, refused: true,
		},
		{
			name:     "Optional on an in-cluster address, unacknowledged",
			signIn:   v1alpha1.SignInSettings{SecondFactor: v1alpha1.SecondFactorOptional},
			external: "http://nimbus-engine.tenant-nimbus.svc:8080", refused: true,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := bootstrapCases()[0].input(t)
			in.Class.Spec.SignIn = c.signIn
			in.ExternalURL = cmp.Or(c.external, in.ExternalURL)
			doc, err := Bootstrap(in)
			if c.refused {
				if !errors.Is(err, ErrSignInNotAcknowledged) {
					t.Fatalf("Bootstrap() = %v, want ErrSignInNotAcknowledged", err)
				}
				if !strings.Contains(err.Error(), in.ExternalURL) || !strings.Contains(err.Error(), in.Class.Name) {
					t.Errorf("the refusal names neither the address nor the class: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			leaves := flatten(t, doc.YAML)
			if got := leaves["api.auth.limits.second_factor"]; got != c.limit {
				t.Errorf("api.auth.limits.second_factor = %v, want %v", got, c.limit)
			}
			if got := leaves["api.auth.accept_insecure"]; got != c.acceptInsecure {
				t.Errorf("api.auth.accept_insecure = %v, want %v", got, c.acceptInsecure)
			}
		})
	}
}

// TestBootstrapSignsInThroughTheIssuerTheClassNames writes api.auth.oidc from
// the class's issuer and the Company's own client id, and only for a Company
// that names one: a class's issuer alone signs nobody in. A client id with no
// issuer on the class, or at an address that is not https, is refused
// (ErrIssuerSignInRefused): Crewlet refuses to start on either.
func TestBootstrapSignsInThroughTheIssuerTheClassNames(t *testing.T) {
	const issuer, client = "https://id.example.com", "acme-crewlet"
	for _, c := range []struct {
		name, issuer, client, external string
		rendered, refused              bool
		offline                        *bool
	}{
		{name: "neither"},
		{name: "the class's issuer alone", issuer: issuer},
		{name: "both, over https", issuer: issuer, client: client, external: nimbusAPI, rendered: true},
		{name: "both, with offline access", issuer: issuer, client: client, external: nimbusAPI, rendered: true, offline: new(true)},
		{name: "both, with offline access off", issuer: issuer, client: client, external: nimbusAPI, rendered: true, offline: new(false)},
		{name: "offline access and no client", issuer: issuer, offline: new(true)},
		{name: "a client with no issuer on the class", client: client, external: nimbusAPI, refused: true},
		{name: "both, over plain http", issuer: issuer, client: client, refused: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := bootstrapCases()[0].input(t)
			in.Class.Spec.SignIn.OIDCIssuer = c.issuer
			in.Class.Spec.SignIn.OIDCOfflineAccess = c.offline
			in.Company.Spec.SignIn.OIDCClientID = c.client
			in.ExternalURL = cmp.Or(c.external, in.ExternalURL)
			doc, err := Bootstrap(in)
			if c.refused {
				if !errors.Is(err, ErrIssuerSignInRefused) || !strings.Contains(err.Error(), in.Company.Name) {
					t.Fatalf("Bootstrap() = %v, want ErrIssuerSignInRefused naming the Company", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			leaves := flatten(t, doc.YAML)
			wantIssuer, wantClient := any(nil), any(nil)
			if c.rendered {
				wantIssuer, wantClient = issuer, client
			}
			if got := leaves["api.auth.oidc.issuer"]; got != wantIssuer {
				t.Errorf("api.auth.oidc.issuer = %v, want %v", got, wantIssuer)
			}
			if got := leaves["api.auth.oidc.client_id"]; got != wantClient {
				t.Errorf("api.auth.oidc.client_id = %v, want %v", got, wantClient)
			}
			wantOffline := any(nil)
			if c.rendered && c.offline != nil && *c.offline {
				wantOffline = true
			}
			if got := leaves["api.auth.oidc.offline_access"]; got != wantOffline {
				t.Errorf("api.auth.oidc.offline_access = %v, want %v", got, wantOffline)
			}
		})
	}
}

// TestBootstrapLeavesAnUnsetSignInAsItWas holds a class that requires a second
// factor, by saying nothing or saying Required, to the crewlet.yaml the
// operator rendered before spec.signIn existed: the bootstrap Secret's hash
// rolls the data pod, so any difference would restart every company on the
// operator's upgrade.
func TestBootstrapLeavesAnUnsetSignInAsItWas(t *testing.T) {
	in := bootstrapCases()[0].input(t)
	unset, err := Bootstrap(in)
	if err != nil {
		t.Fatal(err)
	}
	in.Class.Spec.SignIn = v1alpha1.SignInSettings{SecondFactor: v1alpha1.SecondFactorRequired}
	required, err := Bootstrap(in)
	if err != nil {
		t.Fatal(err)
	}
	if required.Hash != unset.Hash {
		t.Errorf("secondFactor Required renders another crewlet.yaml than an unset signIn:\n%s\nwant\n%s", required.YAML, unset.YAML)
	}
	for key := range flatten(t, unset.YAML) {
		if strings.HasPrefix(key, "api.auth.limits") || key == "api.auth.accept_insecure" {
			t.Errorf("a class that says nothing about sign-in renders %s", key)
		}
	}
}

// TestBootstrapSignInLimitsFollowTheClass writes each limit the class sets
// under api.auth.limits, its durations in the seconds the class states them
// in, and leaves out each it does not set. A longest grace of none is set.
func TestBootstrapSignInLimitsFollowTheClass(t *testing.T) {
	in := bootstrapCases()[0].input(t)
	in.Class.Spec.SignIn = v1alpha1.SignInSettings{MinPasswordLength: 14, MaxSessionLifetimeSeconds: 604800, MaxStepUpSeconds: 900,
		MaxIssuerGraceSeconds: new(int32(0))}
	doc, err := Bootstrap(in)
	if err != nil {
		t.Fatal(err)
	}
	leaves := flatten(t, doc.YAML)
	for key, want := range map[string]any{
		"api.auth.limits.min_password_length":  float64(14),
		"api.auth.limits.max_session_lifetime": "604800s",
		"api.auth.limits.max_step_up":          "900s",
		"api.auth.limits.max_issuer_grace":     "0s",
		"api.auth.limits.max_idle_timeout":     nil,
		"api.auth.limits.second_factor":        nil,
	} {
		if got := leaves[key]; got != want {
			t.Errorf("%s = %v (%T), want %v", key, got, got, want)
		}
	}
}

// TestSeatPodsCarryNoSignIn holds a seat pod's Tier A to the same document
// whatever the class says about sign-in: a node without the ingress role
// serves no sign-in, only its probes, so there is nothing for it to be told,
// and a difference would only restart every seat pod for nothing.
func TestSeatPodsCarryNoSignIn(t *testing.T) {
	for _, c := range seatPodCases() {
		t.Run(c.name, func(t *testing.T) {
			in, _ := c.input(t)
			before, err := SeatPodBootstrap(in)
			if err != nil {
				t.Fatal(err)
			}
			in.Class.Spec.SignIn = v1alpha1.SignInSettings{SecondFactor: v1alpha1.SecondFactorOptional, AcceptInsecure: new(true)}
			after, err := SeatPodBootstrap(in)
			if err != nil {
				t.Fatal(err)
			}
			if after.Hash != before.Hash {
				t.Errorf("a seat pod's crewlet.yaml follows the class's sign-in:\n%s", after.YAML)
			}
		})
	}
}

// TestBootstrapDictationFollowsTheClass writes each dictation setting the
// class makes, and enabled only when the class switches dictation off.
func TestBootstrapDictationFollowsTheClass(t *testing.T) {
	for _, c := range []struct {
		name      string
		dictation v1alpha1.DictationSettings
		want      map[string]any
	}{
		{name: "off", dictation: v1alpha1.DictationSettings{Enabled: new(false)}, want: map[string]any{"dictation.enabled": false}},
		{name: "limits", dictation: testDictation, want: map[string]any{
			"dictation.recognizer_dir":  "speech",
			"dictation.max_concurrent":  float64(8),
			"dictation.session_seconds": float64(600),
			"dictation.idle_seconds":    float64(30),
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := bootstrapCases()[0].input(t)
			in.Class.Spec.Dictation = c.dictation
			doc, err := Bootstrap(in)
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]any{}
			for key, value := range flatten(t, doc.YAML) {
				if strings.HasPrefix(key, "dictation.") {
					got[key] = value
				}
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("dictation renders %v, want %v", got, c.want)
			}
		})
	}
}

// TestBootstrapLeavesAnUnsetDictationAsItWas holds a class that leaves
// dictation on, by saying nothing or enabled true, to the crewlet.yaml the
// operator rendered before spec.dictation existed: the bootstrap Secret's
// hash rolls the data pod, so any difference would restart every company on
// the operator's upgrade.
func TestBootstrapLeavesAnUnsetDictationAsItWas(t *testing.T) {
	in := bootstrapCases()[0].input(t)
	unset, err := Bootstrap(in)
	if err != nil {
		t.Fatal(err)
	}
	in.Class.Spec.Dictation = v1alpha1.DictationSettings{Enabled: new(true)}
	on, err := Bootstrap(in)
	if err != nil {
		t.Fatal(err)
	}
	if on.Hash != unset.Hash {
		t.Errorf("dictation enabled renders another crewlet.yaml than an unset dictation:\n%s\nwant\n%s", on.YAML, unset.YAML)
	}
	for key := range flatten(t, unset.YAML) {
		if strings.HasPrefix(key, "dictation") {
			t.Errorf("a class that says nothing about dictation renders %s", key)
		}
	}
}

// TestBootstrapModulesFollowTheClass writes where the class has the list of
// modules read, and nothing where it says nothing: the block would restart
// every company's data pod on the operator's upgrade.
func TestBootstrapModulesFollowTheClass(t *testing.T) {
	for _, catalog := range []string{"", crewletNone, "registry.example.com/platform/modules"} {
		t.Run(cmp.Or(catalog, "unset"), func(t *testing.T) {
			in := bootstrapCases()[0].input(t)
			in.Class.Spec.Modules.Catalog = catalog
			doc, err := Bootstrap(in)
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]any{}
			for key, value := range flatten(t, doc.YAML) {
				if strings.HasPrefix(key, "modules") {
					got[key] = value
				}
			}
			want := map[string]any{}
			if catalog != "" {
				want["modules.catalog"] = catalog
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("modules renders %v, want %v", got, want)
			}
		})
	}
}

// TestBootstrapBackupFollowsTheClass writes each setting the class makes of the
// engine's own backup schedule, and enabled only when it is off: by the class's
// word, or because spec.backup has the operator take the backups and the class
// says nothing of the engine's. A spec.backup without the grant its backups are
// taken through takes none, so the engine's stay on.
func TestBootstrapBackupFollowsTheClass(t *testing.T) {
	shipped := v1alpha1.BackupSettings{IntervalSeconds: 86400, MaxAgeSeconds: 129600,
		Shipper: v1alpha1.BackupShipper{Image: "registry.example.com/shipper:v1"}}
	for _, c := range []struct {
		name string
		own  v1alpha1.EngineBackupSettings
		// keys are the Company's own of the bucket the class names.
		keys *S3Credentials
		// shipped is whether spec.backup is set, and ungranted without
		// spec.operate, which the API refuses.
		shipped, ungranted bool
		want               map[string]any
	}{
		{name: "nothing said", want: map[string]any{}},
		{name: "on", own: v1alpha1.EngineBackupSettings{Enabled: new(true)}, want: map[string]any{}},
		{name: "none of its own", own: v1alpha1.EngineBackupSettings{Enabled: new(false)}, want: map[string]any{"backup.enabled": false}},
		{
			name: "every setting",
			own:  v1alpha1.EngineBackupSettings{IntervalSeconds: 3600, KeepLast: 4, KeepDaily: new(int32(7))},
			want: map[string]any{"backup.interval": "3600s", "backup.keep_last": float64(4), "backup.keep_daily": float64(7)},
		},
		{
			name: "no daily copy",
			own:  v1alpha1.EngineBackupSettings{KeepDaily: new(int32(0))},
			want: map[string]any{"backup.keep_daily": float64(0)},
		},
		{
			name: "copied to a bucket",
			own:  v1alpha1.EngineBackupSettings{Offsite: v1alpha1.EngineBackupOffsite{S3: testBackupsBucket}},
			want: map[string]any{
				"backup.offsite.s3.region": testBackupsBucket.Region, "backup.offsite.s3.bucket": testBackupsBucket.Bucket,
				"backup.offsite.s3.prefix": "tenant-nimbus/nimbus/",
			},
		},
		{
			name: "copied with every setting of the bucket",
			own: v1alpha1.EngineBackupSettings{Offsite: v1alpha1.EngineBackupOffsite{
				S3: v1alpha1.S3BucketSettings{Endpoint: "https://minio.storage.example", Region: "us-east-1", Bucket: testBackupsBucket.Bucket,
					Prefix: "backups/{{namespace}}/{{name}}/", PathStyle: new(true)},
				KeepLast: 8, KeepDaily: new(int32(0)),
			}},
			keys: &testBackups,
			want: map[string]any{
				"backup.offsite.s3.endpoint": "https://minio.storage.example", "backup.offsite.s3.region": "us-east-1",
				"backup.offsite.s3.bucket": testBackupsBucket.Bucket, "backup.offsite.s3.prefix": "backups/tenant-nimbus/nimbus/",
				"backup.offsite.s3.path_style": true, "backup.offsite.s3.access_key_id": testBackups.AccessKeyID,
				"backup.offsite.s3.secret_access_key": testBackups.SecretAccessKey,
				"backup.offsite.keep_last":            float64(8), "backup.offsite.keep_daily": float64(0),
			},
		},
		{name: "keys of a bucket nothing is copied to", keys: &testBackups, want: map[string]any{}},
		{name: "the operator's instead", shipped: true, want: map[string]any{"backup.enabled": false}},
		{name: "the operator's beside it", shipped: true, own: v1alpha1.EngineBackupSettings{Enabled: new(true)}, want: map[string]any{}},
		{
			name: "the operator's beside one sized", shipped: true, own: v1alpha1.EngineBackupSettings{KeepLast: 1},
			want: map[string]any{"backup.keep_last": float64(1)},
		},
		{name: "the operator's, with no grant", shipped: true, ungranted: true, want: map[string]any{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := bootstrapCases()[0].input(t)
			in.Class.Spec.EngineBackup, in.Backups = c.own, c.keys
			if c.shipped {
				in.Class.Spec.Backup = shipped
				if !c.ungranted {
					in.Class.Spec.Operate = v1alpha1.OperateSettings{AllowedSources: []string{"10.244.30.0/24"}}
					in.OperateCredential = testOperateCredential
				}
			}
			doc, err := Bootstrap(in)
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]any{}
			for key, value := range flatten(t, doc.YAML) {
				if strings.HasPrefix(key, "backup") {
					got[key] = value
				}
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("the engine's own backups render %v, want %v", got, c.want)
			}
		})
	}
}

// TestSeatPodsCarryNoBackupsOfTheirOwn holds a seat pod's Tier A to the same
// document whatever the class says about backups: it holds no data, and Crewlet
// refuses to start one whose crewlet.yaml sizes a schedule for it.
func TestSeatPodsCarryNoBackupsOfTheirOwn(t *testing.T) {
	for _, c := range seatPodCases() {
		t.Run(c.name, func(t *testing.T) {
			in, _ := c.input(t)
			before, err := SeatPodBootstrap(in)
			if err != nil {
				t.Fatal(err)
			}
			in.Class.Spec.EngineBackup = v1alpha1.EngineBackupSettings{IntervalSeconds: 3600, KeepLast: 4,
				Offsite: v1alpha1.EngineBackupOffsite{S3: testBackupsBucket}}
			after, err := SeatPodBootstrap(in)
			if err != nil {
				t.Fatal(err)
			}
			if after.Hash != before.Hash {
				t.Errorf("a seat pod's crewlet.yaml follows the class's backups:\n%s", after.YAML)
			}
		})
	}
}

// TestSeatPodsCarryNothingOfTheAPIs holds a seat pod's Tier A to the same
// document whatever the class says about dictation and modules: only a node that
// serves the API serves either, and a difference would only restart every seat
// pod for nothing.
func TestSeatPodsCarryNothingOfTheAPIs(t *testing.T) {
	for _, c := range seatPodCases() {
		t.Run(c.name, func(t *testing.T) {
			in, _ := c.input(t)
			before, err := SeatPodBootstrap(in)
			if err != nil {
				t.Fatal(err)
			}
			in.Class.Spec.Dictation = v1alpha1.DictationSettings{Enabled: new(false), MaxConcurrent: 8}
			in.Class.Spec.Modules.Catalog = crewletNone
			after, err := SeatPodBootstrap(in)
			if err != nil {
				t.Fatal(err)
			}
			if after.Hash != before.Hash {
				t.Errorf("a seat pod's crewlet.yaml follows the class's dictation or modules:\n%s", after.YAML)
			}
		})
	}
}

// caseHTTPSRoute is the bootstrap case reached over the class's https route,
// as a company whose mail a relay sends must be.
const caseHTTPSRoute = "https-route"

// httpsCase is the bootstrap case named caseHTTPSRoute.
func httpsCase(t *testing.T) *bootstrapCase {
	t.Helper()
	cases := bootstrapCases()
	for i := range cases {
		if cases[i].name == caseHTTPSRoute {
			return &cases[i]
		}
	}
	t.Fatalf("no bootstrap case is named %s", caseHTTPSRoute)
	return nil
}

// testPlatformMail is a relay and a key as the operator mints one: 32 hex
// characters of id and 32 bytes of key.
func testPlatformMail() *PlatformMail {
	return &PlatformMail{
		URL:   "http://mail-relay.mail.svc:8587/v1/mail",
		KeyID: "6f1c0a9e2b7d4c3a8e5f1b2c3d4e5f60",
		Key:   bytes.Repeat([]byte{0x5a}, 32),
	}
}

// TestBootstrapGivesTheEngineItsPlatformMailKey holds the platform_mail block
// to what the relay verifies: its address, the key's id and the key in
// standard base64; and a class that relays nothing to a crewlet.yaml without
// the block, so turning it on restarts no company of another class.
func TestBootstrapGivesTheEngineItsPlatformMailKey(t *testing.T) {
	in := httpsCase(t).input(t)
	without, err := Bootstrap(in)
	if err != nil {
		t.Fatal(err)
	}
	for key := range flatten(t, without.YAML) {
		if strings.HasPrefix(key, "platform_mail") {
			t.Errorf("a data pod with no relay renders %s", key)
		}
	}

	in.PlatformMail = testPlatformMail()
	doc, err := Bootstrap(in)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]any{}
	for key, value := range flatten(t, doc.YAML) {
		if strings.HasPrefix(key, "platform_mail.") {
			got[key] = value
		}
	}
	want := map[string]any{
		"platform_mail.url":    "http://mail-relay.mail.svc:8587/v1/mail",
		"platform_mail.key_id": "6f1c0a9e2b7d4c3a8e5f1b2c3d4e5f60",
		"platform_mail.key":    base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x5a}, 32)),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("platform_mail renders %v, want %v", got, want)
	}
	if doc.Hash == without.Hash {
		t.Error("a new key does not change the hash that rolls the data pod")
	}
}

// TestBootstrapRefusesAPlatformMailKeyTheRelayWould holds the render to the
// relay's bounds on a key, at each edge, and to an engine reached over https
// on the default port, which every link a mail carries is built on.
func TestBootstrapRefusesAPlatformMailKeyTheRelayWould(t *testing.T) {
	for _, c := range []struct {
		name     string
		mail     func(*PlatformMail)
		external string
		valid    bool
		refusal  error
	}{
		{name: "https on its default port named", mail: func(*PlatformMail) {}, external: "https://nimbus.example:443", valid: true},
		{
			name: "plain http", mail: func(*PlatformMail) {}, external: "http://nimbus.example",
			refusal: ErrPlatformMailNotHTTPS,
		},
		{
			name: "https on another port", mail: func(*PlatformMail) {}, external: "https://nimbus.example:8443",
			refusal: ErrPlatformMailNotHTTPS,
		},
		{name: "the shortest id", mail: func(m *PlatformMail) { m.KeyID = strings.Repeat("a", 16) }, valid: true},
		{name: "the longest id", mail: func(m *PlatformMail) { m.KeyID = strings.Repeat("9", 64) }, valid: true},
		{name: "the longest key", mail: func(m *PlatformMail) { m.Key = make([]byte, 64) }, valid: true},
		{name: "a short id", mail: func(m *PlatformMail) { m.KeyID = strings.Repeat("a", 15) }},
		{name: "a long id", mail: func(m *PlatformMail) { m.KeyID = strings.Repeat("a", 65) }},
		{name: "an id in capitals", mail: func(m *PlatformMail) { m.KeyID = strings.Repeat("A", 32) }},
		{name: "an id with a dash", mail: func(m *PlatformMail) { m.KeyID = "6f1c0a9e-2b7d4c3a8e5f1b2c3d4e5f6" }},
		{name: "a short key", mail: func(m *PlatformMail) { m.Key = make([]byte, 31) }},
		{name: "a long key", mail: func(m *PlatformMail) { m.Key = make([]byte, 65) }},
		{name: "no relay", mail: func(m *PlatformMail) { m.URL = "" }},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := httpsCase(t).input(t)
			in.PlatformMail = testPlatformMail()
			c.mail(in.PlatformMail)
			if c.external != "" {
				in.ExternalURL = c.external
			}
			_, err := Bootstrap(in)
			refusal := cmp.Or(c.refusal, ErrPlatformMailKeyInvalid)
			if c.valid && err != nil {
				t.Errorf("refused: %v", err)
			}
			if !c.valid && !errors.Is(err, refusal) {
				t.Errorf("rendered, or refused for another reason than %v: %v", refusal, err)
			}
		})
	}
}

// The least whole-GiB data volumes whose stream share holds what a fresh node
// reserves, by where a class keeps its files: the broker's bucket beside the
// logs, or S3 (leastDataVolume of freshNodeBucketFloor and
// freshNodeLogsFloor), which the EngineClass's floors on data.storage.size
// are.
const (
	leastBucketVolume = "14Gi"
	leastLogsVolume   = "11Gi"
)

// TestBootstrapBoundsTheStreamByTheVolume pins the event stream's share of
// the volume: three quarters of the claim the pod runs on, whatever the
// class says now, since the claim is what the pod was given, and never more
// than the engine's ceiling, however large the claim, a size no int64 holds
// included.
func TestBootstrapBoundsTheStreamByTheVolume(t *testing.T) {
	for _, c := range []struct {
		size string
		want int64
	}{
		{size: leastBucketVolume, want: 14 << 30 / 4 * 3},
		{size: "85Ti", want: 85 << 40 / 4 * 3},
		{size: "93824992236884", want: 70368744177663},
		{size: "93824992236888", want: storeMaxBytesCeiling},
		{size: "86Ti", want: storeMaxBytesCeiling},
		{size: "16Ei", want: storeMaxBytesCeiling},
		{size: "9223372036854775808", want: storeMaxBytesCeiling},
		{size: "1e30", want: storeMaxBytesCeiling},
	} {
		t.Run(c.size, func(t *testing.T) {
			in := bootstrapCases()[0].input(t)
			in.VolumeSize = resource.MustParse(c.size)
			doc, err := Bootstrap(in)
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Stream struct {
					StoreMaxBytes int64 `json:"store_max_bytes"`
				} `json:"stream"`
			}
			if err := yaml.Unmarshal(doc.YAML, &got); err != nil {
				t.Fatal(err)
			}
			if got.Stream.StoreMaxBytes != c.want {
				t.Fatalf("stream.store_max_bytes = %d for a %s volume, want %d", got.Stream.StoreMaxBytes, c.size, c.want)
			}
		})
	}
}

// TestBootstrapRefusesAVolumeUnderTheStreamFloor holds the render to what a
// fresh node of Crewlet reserves on its stream, for each place a class keeps
// its files: a volume whose share is under it, which a company keeps from an
// older floor, is refused as a *VolumeError naming the volume, the stream it
// gives, what a fresh node reserves and the least whole-GiB volume that holds
// it, rather than rendered into a crewlet.yaml no node with a state log to
// create boots on; the least such volume renders.
func TestBootstrapRefusesAVolumeUnderTheStreamFloor(t *testing.T) {
	for _, c := range []struct {
		bootstrap, size, least string
		stream, floor          int64
	}{
		{bootstrap: caseNATS, size: "12Gi", stream: 12 << 30 / 4 * 3, floor: freshNodeBucketFloor, least: leastBucketVolume},
		{bootstrap: caseNATS, size: "13Gi", stream: 13 << 30 / 4 * 3, floor: freshNodeBucketFloor, least: leastBucketVolume},
		// A byte under the least volume whose share holds the reservation.
		{bootstrap: caseNATS, size: "15032385535", stream: 15032385535 / 4 * 3, floor: freshNodeBucketFloor,
			least: leastBucketVolume},
		{bootstrap: caseNATS, size: "0", stream: 0, floor: freshNodeBucketFloor, least: leastBucketVolume},
		{bootstrap: "s3", size: "10Gi", stream: 10 << 30 / 4 * 3, floor: freshNodeLogsFloor, least: leastLogsVolume},
		{bootstrap: "s3", size: "11274289151", stream: 11274289151 / 4 * 3, floor: freshNodeLogsFloor, least: leastLogsVolume},
	} {
		t.Run(c.bootstrap+"/"+c.size, func(t *testing.T) {
			in := bootstrapCaseNamed(t, c.bootstrap).input(t)
			in.VolumeSize = resource.MustParse(c.size)
			doc, err := Bootstrap(in)
			refused, ok := errors.AsType[*VolumeError](err)
			if !ok || !errors.Is(err, ErrVolumeTooSmall) || doc != nil {
				t.Fatalf("Bootstrap of a %s volume = %v, %v; want a *VolumeError", c.size, doc, err)
			}
			if !refused.Volume.Equal(in.VolumeSize) || refused.Stream != c.stream || refused.Floor != c.floor ||
				refused.Least.String() != c.least {
				t.Errorf("the refusal of a %s volume names %s, a stream of %d under %d and a least volume of %s; "+
					"want %s, %d under %d and %s", c.size, refused.Volume.String(), refused.Stream, refused.Floor,
					refused.Least.String(), c.size, c.stream, c.floor, c.least)
			}
		})
	}
	for _, c := range []struct{ bootstrap, size string }{
		{bootstrap: caseNATS, size: "15032385536"}, {bootstrap: caseNATS, size: leastBucketVolume},
		{bootstrap: "s3", size: "11274289152"}, {bootstrap: "s3", size: leastLogsVolume},
	} {
		in := bootstrapCaseNamed(t, c.bootstrap).input(t)
		in.VolumeSize = resource.MustParse(c.size)
		if _, err := Bootstrap(in); err != nil {
			t.Errorf("Bootstrap refuses a %s volume with files in %s, whose share holds a fresh node: %v", c.size,
				c.bootstrap, err)
		}
	}
}

// TestFormattingAVolumeErrorWritesNothing holds a *VolumeError read-only to
// whoever formats it, so goroutines may share one. Neither size is cached at
// parse (a whole GiB count that is a multiple of eight), so String would.
func TestFormattingAVolumeErrorWritesNothing(t *testing.T) {
	t.Parallel()
	refused := &VolumeError{Volume: resource.MustParse("16Gi"), Stream: 12884901888, Floor: 16702650595,
		Least: resource.MustParse("32Gi")}
	before := *refused
	volume, least := refused.Sizes()
	message := refused.Error()
	if volume != "16Gi" || least != "32Gi" || !strings.Contains(message, "a data volume of 16Gi") ||
		!strings.Contains(message, "needs at least 32Gi") {
		t.Errorf("a VolumeError formats as %q and %q, %q; want 16Gi and 32Gi", volume, least, message)
	}
	if !reflect.DeepEqual(*refused, before) {
		t.Errorf("formatting a VolumeError wrote to it: %#v, was %#v", *refused, before)
	}
}

// TestDataPodsKeepTheirLeafListenerForPinnedSeats holds the data pods' leaf
// listener open while the revision the engine runs pins a seat to a seat pod,
// whatever the class says now: the engine keeps running that revision while
// the next one is refused for its pools, and closing the listener would leave
// the seats it pins held by nobody.
func TestDataPodsKeepTheirLeafListenerForPinnedSeats(t *testing.T) {
	for _, c := range []struct {
		name    string
		policy  v1alpha1.SeatPoolPolicy
		pinned  v1alpha1.RevisionPlacement
		want    bool
		because string
	}{
		{name: "pools allowed", policy: v1alpha1.SeatPoolsAllowed, want: true, because: "the class allows seat pools"},
		{name: "pools forbidden", policy: v1alpha1.SeatPoolsForbidden, because: "nothing joins it"},
		{
			name: "pools forbidden, every seat on the data pods", policy: v1alpha1.SeatPoolsForbidden,
			pinned: v1alpha1.RevisionPlacement{Pools: []string{v1alpha1.DataPool}}, because: "no seat runs on a seat pod",
		},
		{
			name: "pools forbidden, a seat in a Shared pool", policy: v1alpha1.SeatPoolsForbidden,
			pinned: v1alpha1.RevisionPlacement{Pools: []string{v1alpha1.DataPool, "general"}}, want: true,
			because: "the running revision pins a seat to a Shared pool's pods",
		},
		{
			name: "pools forbidden, a seat of its own", policy: v1alpha1.SeatPoolsForbidden,
			pinned: v1alpha1.RevisionPlacement{Seats: []string{"cy"}}, want: true,
			because: "the running revision pins a seat to its own pods",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := bootstrapCases()[0].input(t)
			in.Class.Spec.SeatPools = v1alpha1.SeatPoolSettings{Policy: c.policy}
			in.Company.Status.Config.Placement = c.pinned
			doc, err := Bootstrap(in)
			if err != nil {
				t.Fatal(err)
			}
			var tierA struct {
				Stream struct {
					Leaf *struct {
						Port int `json:"port"`
					} `json:"leaf"`
				} `json:"stream"`
			}
			if err := yaml.Unmarshal(doc.YAML, &tierA); err != nil {
				t.Fatal(err)
			}
			if got := tierA.Stream.Leaf != nil && tierA.Stream.Leaf.Port == LeafPort; got != c.want {
				t.Errorf("the data pods open the leaf listener: %v, want %v: %s", got, c.want, c.because)
			}
			if got := LeafOpen(in.Company, in.Class); got != c.want {
				t.Errorf("LeafOpen = %v, want %v: %s", got, c.want, c.because)
			}
		})
	}
}
