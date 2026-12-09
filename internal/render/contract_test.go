package render

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/yaml"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/engine/enginetest"
	"github.com/crewlet/crewlet-operator/internal/secretref"
	"github.com/crewlet/crewlet-operator/internal/secretsync"
	"github.com/crewlet/crewlet-operator/test/docs"
)

// The contract tests hand every rendered document to the engine's own
// validator, `crewlet validate`, from the engine build the operator is
// tested against. They are what keeps the renderer and Crewlet from drifting
// apart: a field Crewlet renamed or a rule it added fails here, not in a
// cluster.

// validation is what `crewlet validate -json` prints.
type validation struct {
	Valid    bool              `json:"valid"`
	Problems []json.RawMessage `json:"problems"`
	Warnings []json.RawMessage `json:"warnings"`
}

// validate runs `crewlet validate -json args...` with exactly env as its
// environment (and PATH and HOME), and fails the test on any problem, on any
// reference the environment did not answer, and on any warning but the
// advisories the case expects, each of which must be given: an unresolved
// reference is only a warning to Crewlet, and a missing variable would be a
// pod that boots with an empty token.
func validate(t *testing.T, env map[string]string, want []advisory, args ...string) {
	t.Helper()
	got, stdout, stderr, err := verdict(t, env, args...)
	if !got.Valid || len(got.Problems) > 0 || err != nil {
		t.Errorf("crewlet validate refused the document (exit %v):\n%s\n%s", err, stdout, stderr)
	}
	// A harness's env is resolved where the engine builds the provider, and
	// one that resolves to nothing is only logged there too: for a Hermes
	// signed in through its env, that is a harness with no key.
	for _, unresolved := range []string{"config_reference_unresolved", "harness_env_unresolved"} {
		if strings.Contains(stderr, unresolved) {
			t.Errorf("a reference resolved to nothing:\n%s", stderr)
		}
	}
	unexpected, missing := advisoriesOf(got.Warnings, want)
	for _, w := range unexpected {
		t.Errorf("crewlet validate warns: %s", w)
	}
	for _, a := range missing {
		t.Errorf("crewlet validate gave no advisory at %s saying %q; it warned %s", a.path, a.says, got.Warnings)
	}
}

// advisory is a warning Crewlet's validator is expected to give a document:
// an advisory (its kind for a setting that is valid and has a consequence),
// at path, whose sentence says says.
//
// A warning is a document Crewlet runs but doubts: a lead or a manages entry
// naming nobody, a backup nobody owns. Every rendered document is meant to
// be one Crewlet has nothing to say about, except for the advisories it
// gives about a choice that is the tenant's or the platform's to make, which
// no render can avoid. A case names each it expects, and the gate holds the
// engine to exactly those, both ways: an advisory no case expected is a
// document Crewlet doubts, and an expected one it stopped giving is a rule
// that moved under the operator's docs, which say what each means.
type advisory struct{ path, says string }

// advisoryNoHumanSeat is Crewlet's advisory on a company that declares no
// `kind: human` seat (config.peoplelessWarnings): nobody can be invited into
// it or created in it. Crewlet calls it "a warning and not a rule … a
// company its agents run alone", which is what an agent-only chart of a
// tenant's is.
var advisoryNoHumanSeat = advisory{path: keyRoles, says: "no `kind: human` seats"}

// advisoryNoUnitChannel is Crewlet's advisory on a company on Chatlet, the
// chat of one that declares no Mattermost or Slack, whose units name no
// channel (config.channelAdvisories): each channel a unit names is a room
// whose members follow the org chart, so with none no team has a room until
// somebody opens one by hand. It is said at the first unit's channel.
var advisoryNoUnitChannel = advisory{path: keyUnits + "[0].channel", says: "no unit in this company declares a `channel`"}

// The places of the first seat of a chart's roles and of its first unit's,
// which an advisory on a seat names.
var (
	firstRole     = keyRoles + "[0]"
	firstUnitRole = keyUnits + "[0]." + keyRoles + "[0]"
)

// advisoryHealthUnheld is Crewlet's advisory on a company whose agent seats
// hold no health_tools, said at the first agent seat (config.healthWarnings).
// A Seat offers no health grant in v1alpha1, so every chart with an agent
// seat draws it.
func advisoryHealthUnheld(seat string) advisory {
	return advisory{path: seat + ".health_tools", says: "no agent seat holds health_tools"}
}

// advisoryAuxiliaryModel is Crewlet's advisory on an agent seat whose
// reflection and summaries run on its executor's own model
// (config.auxiliaryWarnings): the tenant's choice, which the Seat's
// spec.llm.auxiliary moves to a smaller model.
func advisoryAuxiliaryModel(seat string) advisory {
	return advisory{path: seat + ".llm_auxiliary", says: "'s reflection and summaries run on providers.llm."}
}

// advisoryEmptyFleet is Crewlet's advisory on a seat job or the assistant set
// to a fleet with no members (config.emptyFleetWarnings): valid, and what
// runs on it waits until a member joins.
func advisoryEmptyFleet(at string) advisory {
	return advisory{path: at, says: "has no members yet"}
}

// advisoryGrantedToNobody is Crewlet's advisory on a tool server whose access
// names nobody (config.accessAdvisories): no agent is offered its tools. The
// org-chart case's archive server, the first by name, is one.
var advisoryGrantedToNobody = advisory{path: keyMCPServers + "[0].access", says: "is granted to no agent seat"}

// advisoriesOf sorts what the validator warned against what a case expects:
// the warnings no expected advisory accounts for, and the expected advisories
// no warning gave. An expected advisory accounts for one warning of kind
// advisory, at its path, whose message says what it says.
func advisoriesOf(warnings []json.RawMessage, want []advisory) (unexpected []string, missing []advisory) {
	missing = slices.Clone(want)
	for _, raw := range warnings {
		var w struct{ Kind, Path, Message string }
		if json.Unmarshal(raw, &w) != nil {
			unexpected = append(unexpected, string(raw))
			continue
		}
		i := slices.IndexFunc(missing, func(a advisory) bool {
			return w.Kind == "advisory" && w.Path == a.path && strings.Contains(w.Message, a.says)
		})
		if i < 0 {
			unexpected = append(unexpected, string(raw))
			continue
		}
		missing = slices.Delete(missing, i, i+1)
	}
	return unexpected, missing
}

// verdict runs `crewlet validate -json args...` as validate describes and
// returns what it printed, its exit error included, for a test that
// expects a refusal.
func verdict(t *testing.T, env map[string]string, args ...string) (validation, string, string, error) {
	t.Helper()
	//nolint:gosec // G204: the binary is the engine under test, chosen by whoever runs the tests.
	cmd := exec.CommandContext(t.Context(), enginetest.Binary(t), append([]string{"validate", "-json"}, args...)...)
	cmd.Dir = t.TempDir()
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + cmd.Dir}
	for name, value := range env {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatalf("running crewlet validate: %v", err)
	}

	var got validation
	if jsonErr := json.Unmarshal(stdout.Bytes(), &got); jsonErr != nil {
		t.Fatalf("crewlet validate printed no verdict (%v, exit %v):\n%s\n%s", jsonErr, err, stdout.String(), stderr.String())
	}
	return got, stdout.String(), stderr.String(), err
}

// write puts data in a file of the test's own and returns its path.
func write(t *testing.T, name string, data []byte) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// bootstrapEnv answers every variable a Tier A's pod is given: the value the
// pod is given, or for its name, which the Downward API gives it,
// nimbus-data-0.
func bootstrapEnv(doc *BootstrapDocument) map[string]string {
	env := map[string]string{}
	for _, e := range doc.Env {
		env[e.Name] = cmp.Or(e.Value, "nimbus-data-0")
	}
	return env
}

// startDataPod runs the engine as the operator configures a data pod: on the
// crewlet.yaml it renders, with the test's PATH and a HOME in the engine's
// directory (enginetest's), the environment the pod gives it (bootstrapEnv)
// and env, and nothing else. The pod's paths move into the engine's
// directory and its API onto the loopback interface. The public listener is
// dropped: its port is fixed, an engine another package's suite runs
// meanwhile may hold it, and nothing a contract test asks reaches it.
func startDataPod(t *testing.T, in *BootstrapInput, env ...string) (*enginetest.Engine, *BootstrapDocument) {
	t.Helper()
	return startDataPodOn(t, in, 0, nil, env...)
}

// startDataPodOn is startDataPod with the public listener kept, on the
// loopback interface at port public, unless public is 0.
func startDataPodOn(
	t *testing.T, in *BootstrapInput, public int, seed []byte, env ...string,
) (*enginetest.Engine, *BootstrapDocument) {
	t.Helper()
	tierA, err := Bootstrap(in)
	if err != nil {
		t.Fatal(err)
	}
	pod := make([]string, 0, len(tierA.Env)+len(env))
	for name, value := range bootstrapEnv(tierA) {
		pod = append(pod, name+"="+value)
	}
	var opts []enginetest.Option
	if seed != nil {
		opts = append(opts, enginetest.WithCompany(seed))
	}
	e := enginetest.Start(t, append(opts, enginetest.WithTierA(in.Tokens.Operator, in.Tokens.Access, func(port int, dir string) []byte {
		var doc map[string]any
		if err := yaml.Unmarshal(tierA.YAML, &doc); err != nil {
			t.Fatal(err)
		}
		api := doc["api"].(map[string]any)
		api["host"], api["port"] = "127.0.0.1", port
		// Fixed ports every case would share.
		if listener, ok := api["public"].(map[string]any); ok && public != 0 {
			listener["host"], listener["port"] = "127.0.0.1", public
		} else {
			delete(api, "public")
		}
		delete(api, "artifacts")
		doc["store"].(map[string]any)["path"] = filepath.Join(dir, "store", "crewlet.db")
		doc["stream"].(map[string]any)["store_dir"] = filepath.Join(dir, "stream")
		if operate, ok := doc["operate"].(map[string]any); ok {
			operate["backup_dir"] = filepath.Join(dir, "operate-backups")
		}
		out, err := yaml.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}, append(pod, env...)...))...)
	return e, tierA
}

// TestContractBootstrap validates every Tier A case on its own.
func TestContractBootstrap(t *testing.T) {
	for _, c := range bootstrapCases() {
		t.Run(c.name, func(t *testing.T) {
			doc, err := Bootstrap(c.input(t))
			if err != nil {
				t.Fatal(err)
			}
			validate(t, bootstrapEnv(doc), c.advisories, "-tier", "bootstrap", write(t, "crewlet.yaml", doc.YAML))
		})
	}
}

// TestContractPlatformMail hands the engine a data pod's Tier A with the
// platform_mail block a class's spec.platformMail gives it. An engine whose
// Tier A declares the block must take it as the operator renders it; one that
// does not yet refuses the document at the block, which is why the docs say a
// class that relays mail needs an engine that reads it. The engine's source
// says which of the two it is, so the day it declares the block this test
// holds the render to it.
func TestContractPlatformMail(t *testing.T) {
	c := httpsCase(t)
	in := c.input(t)
	in.PlatformMail = testPlatformMail()
	doc, err := Bootstrap(in)
	if err != nil {
		t.Fatal(err)
	}
	file := write(t, "crewlet.yaml", doc.YAML)
	if engineDeclaresPlatformMail(t) {
		validate(t, bootstrapEnv(doc), c.advisories, "-tier", "bootstrap", file)

		// The render refuses a company reached over plain http
		// (ErrPlatformMailNotHTTPS) because the engine does.
		var plain map[string]any
		if err := yaml.Unmarshal(doc.YAML, &plain); err != nil {
			t.Fatal(err)
		}
		plain["api"].(map[string]any)["external_url"] = "http://nimbus.example"
		refused, err := yaml.Marshal(plain)
		if err != nil {
			t.Fatal(err)
		}
		got, stdout, stderr, _ := verdict(t, bootstrapEnv(doc), "-tier", "bootstrap", write(t, "plain.yaml", refused))
		if got.Valid || !strings.Contains(stdout+stderr, "external_url") {
			t.Errorf("the engine takes platform_mail from a node reached over plain http:\n%s\n%s", stdout, stderr)
		}
		return
	}
	got, stdout, stderr, _ := verdict(t, bootstrapEnv(doc), "-tier", "bootstrap", file)
	if got.Valid || !strings.Contains(stdout+stderr, "platform_mail") {
		t.Errorf("an engine whose Tier A declares no platform_mail does not refuse the block:\n%s\n%s", stdout, stderr)
	}
}

// engineDeclaresPlatformMail reports whether the engine's configuration
// package declares a platform_mail block, read from the module source the
// suites run.
func engineDeclaresPlatformMail(t *testing.T) bool {
	t.Helper()
	source := openSource(t, enginetest.Source(t))
	files, err := fs.Glob(source.FS(), "internal/config/*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("reading the engine's configuration package: %v", err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		src, err := source.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(src, []byte(`yaml:"platform_mail`)) {
			return true
		}
	}
	return false
}

// TestContractSeatPod validates the Tier A of every kind of seat pod on its
// own: a Shared pool's, a PerSeat seat's (its seat label a reference the
// pod's environment answers), and one naming an S3 object store. The engine
// refuses a node without the data role whose store is not scratch, that
// keeps a stream of its own, that is a member rather than a leaf, or that
// runs ingress or workers.
func TestContractSeatPod(t *testing.T) {
	for _, c := range seatPodCases() {
		t.Run(c.name, func(t *testing.T) {
			in, _ := c.input(t)
			doc, err := SeatPodBootstrap(in)
			if err != nil {
				t.Fatal(err)
			}
			validate(t, bootstrapEnv(doc), nil, "-tier", "bootstrap", write(t, "crewlet.yaml", doc.YAML))
		})
	}
}

// TestContractRefusesListenersThatCannotOpen proves the gate that keeps the
// data pod's listeners apart is live: a Tier A whose public listener shares
// a port with the API or the leaf listener, or that opens it beside no API
// port on an ingress node, is refused by the engine, so a change of
// PublicPort, APIPort or LeafPort that let two meet would fail
// TestContractBootstrap rather than a pod at boot. No object the operator
// reads sets any of the three, which is why nothing is checked at render.
func TestContractRefusesListenersThatCannotOpen(t *testing.T) {
	// The case whose class allows seat pools, whose data pod opens the
	// leaf listener too.
	var in *BootstrapInput
	for _, c := range bootstrapCases() {
		if candidate := c.input(t); SeatPoolsAllowed(candidate.Class) {
			in = candidate
		}
	}
	if in == nil {
		t.Fatal("no bootstrap case allows seat pools")
	}
	doc, err := Bootstrap(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(doc.YAML), "leaf:") {
		t.Fatalf("the seat-pools case opens no leaf listener:\n%s", doc.YAML)
	}
	// Each case moves one port in the parsed document rather than in its
	// text, which no longer holds a listener's port at a fixed place once
	// the block carries an address beside it.
	public := func(api map[string]any) map[string]any { return api["public"].(map[string]any) }
	for _, c := range []struct {
		name   string
		mutate func(api map[string]any)
	}{
		{"public on the API port", func(api map[string]any) { public(api)["port"] = APIPort }},
		{"public on the leaf port", func(api map[string]any) { public(api)["port"] = LeafPort }},
		{"public beside no API port", func(api map[string]any) { api["port"] = 0 }},
	} {
		t.Run(c.name, func(t *testing.T) {
			var tierA map[string]any
			if err := yaml.Unmarshal(doc.YAML, &tierA); err != nil {
				t.Fatal(err)
			}
			api, ok := tierA["api"].(map[string]any)
			if _, open := api["public"].(map[string]any); !ok || !open {
				t.Fatalf("the rendered Tier A opens no public listener:\n%s", doc.YAML)
			}
			c.mutate(api)
			mutated, err := yaml.Marshal(tierA)
			if err != nil {
				t.Fatal(err)
			}
			got, stdout, _, _ := verdict(t, bootstrapEnv(doc), "-tier", "bootstrap", write(t, "crewlet.yaml", mutated))
			if got.Valid || !strings.Contains(stdout, "api.public.port") {
				t.Fatalf("crewlet validate did not refuse api.public.port:\n%s\n%s", mutated, stdout)
			}
		})
	}
}

// addressShapes are the addresses TestContractAddressShapes tries in every
// place a data pod's Tier A names one: the shapes Crewlet refuses at start
// (a host a browser rewrites before it sends it: IPv4 short forms, decimal,
// hexadecimal and octal, leading zeros, a trailing dot, a name whose last
// label is a number; a host outside ASCII, written as it is or
// percent-encoded, a NEL or a C1 control character among them; an IPv6
// zone; a port outside 1 to 65535; a second ':' or a bracket outside an
// IPv6 address; a scheme in upper case; a query or a fragment, with or
// without a path; no host) and their neighbours it takes (four decimal
// octets, a name with digits beside letters, punycode, IPv6 with and without
// brackets' port, a port with leading zeros, a path, a NEL or a C1 control
// character in it, a trailing slash, white space around the address, a user,
// localhost in any case), and either side of the most characters it takes,
// counted with the white space around the address removed.
// test/crd's TestAddressShapesFollowTheEngine holds the API's rules to the
// engine at shapes of its own.
var addressShapes = []string{
	"http://127.1:8080", "http://127.1", "http://2130706433", "http://0x7f.0.0.1", "http://0177.0.0.1",
	"http://192.168.010.1", "http://1.2.3.4.", "http://01.2.3.4", "http://1.2.3.04", "http://256.1.1.1",
	"http://1.2.3", "http://1.2.3.4", "http://0.0.0.0", "http://255.255.255.255", "http://127.0.0.1:8080",
	"http://foo.123", "http://foo.123.", "http://foo.123..", "http://foo.0x1f", "http://foo.0X1F", "http://foo.0x",
	"http://0x.", "http://123.", "http://.1", "http://foo123", "http://123foo", "http://foo.1x", "http://1e1.example",
	"http://example.com.", "http://" + strings.Repeat("a", 2030) + ".1",
	"https://bücher.example", "https://xn--bcher-kva.example", "http://b%C3%BCcher.example", "http://a%C3.example",
	"http://%31.2.3.4", "http://a%25b.example",
	"http://[::1]", "http://[::1]:8080", "http://[fe80::1]", "http://[::ffff:127.0.0.1]",
	"http://[fe80::1%25eth0]:8080", "http://[fe80::1%eth0]", "http://::1:8080", "http://[1.2.3.4]",
	"http://h.example:80:80", "http://x[::1]:8080", "http://[v1.x]", "http://[12345::1]",
	"http://h.example:0", "http://h.example:00000", "http://h.example:1", "http://h.example:080",
	"http://h.example:0000000000000000080", "http://h.example:65535", "http://h.example:65535/",
	"http://h.example:65536", "http://h.example:99999", "http://h.example:123456789012345678901234567890",
	"http://h.example:" + strings.Repeat("9", 2000), "http://h.example:",
	"HTTP://h.example", "Https://h.example", "ftp://h.example", "h.example", "http://", "http://:8080",
	"http://h.example/?tenant=nimbus", "http://h.example/#/worklet", "http://h.example/?", "http://h.example?",
	"http://h.example?a=b", "http://h.example#x", "http://h.example#", "http://u:p@h.example", "http://u@h.example",
	" http://h.example", "http://h.example ", "  ", "http://a b.example",
	"http://h.example/a\u0080b", "http://h.example/a\u0085b", "http://h.ex\u0085ample", "http://\u0085h.example",
	"http://h.ex\u0080ample",
	"http://h.example/", "http://h.example/nimbus/path", "http://h.example/nimbus/", "http://h.example/ü",
	"http://h.example:8080/a%2Fb", "http://localhost:8080", "http://LOCALHOST:8080", "https://crewlet.example.com",
	"*", lengthAt("http://h.example/", "", engineAddressMax), lengthAt("http://h.example/", "", engineAddressMax+1),
	" " + lengthAt("http://h.example/", "", engineAddressMax) + " ",
}

// engineAddressMax is the most characters Crewlet takes in an address
// (config.MaxExternalURLLength), written out rather than read from the
// render's copy, so that the shapes either side of it stay put when the copy
// moves.
const engineAddressMax = 2048

// lengthAt is an address of n characters: prefix, a's and dots, and suffix.
func lengthAt(prefix, suffix string, n int) string {
	fill := n - len(prefix) - len(suffix)
	return prefix + strings.Repeat("a.", fill/2) + strings.Repeat("a", fill%2) + suffix
}

// TestContractAddressShapes holds the render's verdict on the addresses a
// data pod's engine is told it is reached at to Crewlet's, both ways, at
// every shape of addressShapes in each place a Tier A names one: as
// api.external_url, as api.public.external_url and as an
// api.auth.allowed_origins entry. Bootstrap refuses a shape there with an
// AddressError naming the place exactly where `crewlet validate` refuses a
// Tier A holding the shape there, at that path, and renders it wherever the
// engine takes it; so the render holds back no data pod the engine would
// run, and starts none it would refuse to boot.
func TestContractAddressShapes(t *testing.T) {
	base := func(t *testing.T) *BootstrapInput {
		t.Helper()
		return bootstrapCases()[0].input(t)
	}
	doc, err := Bootstrap(base(t))
	if err != nil {
		t.Fatal(err)
	}
	// engineRefuses is whether the engine refuses the rendered Tier A once
	// set puts a shape in it, at path; and fails the test where it refuses
	// it for anything else.
	engineRefuses := func(t *testing.T, set func(api map[string]any), paths ...string) map[string]bool {
		t.Helper()
		var tierA map[string]any
		if err := yaml.Unmarshal(doc.YAML, &tierA); err != nil {
			t.Fatal(err)
		}
		set(tierA["api"].(map[string]any))
		// Written as the render writes, so that a shape reaches the engine
		// as the render would hand it over.
		encoded, err := json.Marshal(tierA)
		if err != nil {
			t.Fatal(err)
		}
		mutated, err := yamlOf(encoded)
		if err != nil {
			t.Fatal(err)
		}
		got, stdout, _, _ := verdict(t, bootstrapEnv(doc), "-tier", "bootstrap", write(t, "crewlet.yaml", mutated))
		refused := map[string]bool{}
		for _, raw := range got.Problems {
			var p struct{ Path string }
			if err := json.Unmarshal(raw, &p); err != nil || !slices.Contains(paths, p.Path) {
				t.Fatalf("crewlet validate refused the Tier A elsewhere than at %v:\n%s", paths, stdout)
			}
			refused[p.Path] = true
		}
		if got.Valid == (len(refused) > 0) {
			t.Fatalf("crewlet validate is valid %v with problems at %v:\n%s", got.Valid, refused, stdout)
		}
		return refused
	}
	// renderRefuses is whether Bootstrap refuses a shape at field, and fails
	// the test where it refuses it for anything else.
	renderRefuses := func(t *testing.T, in *BootstrapInput, field, shape string) bool {
		t.Helper()
		_, err := Bootstrap(in)
		refused, ok := errors.AsType[*AddressError](err)
		switch {
		case err == nil:
			return false
		case !ok || refused.Field != field || refused.Address != shape:
			t.Fatalf("Bootstrap refused %s %q with %v", field, shape, err)
		}
		return true
	}
	for _, place := range []struct {
		field string
		set   func(in *BootstrapInput, shape string)
		patch func(api map[string]any, shape string)
	}{
		{
			field: FieldExternalURL,
			set:   func(in *BootstrapInput, shape string) { in.ExternalURL = shape },
			patch: func(api map[string]any, shape string) { api["external_url"] = shape },
		},
		{
			field: FieldPublicURL,
			set:   func(in *BootstrapInput, shape string) { in.PublicURL = shape },
			patch: func(api map[string]any, shape string) { api["public"].(map[string]any)["external_url"] = shape },
		},
	} {
		t.Run(place.field, func(t *testing.T) {
			for _, shape := range addressShapes {
				t.Run(fmt.Sprintf("%.40q", shape), func(t *testing.T) {
					t.Parallel()
					engine := engineRefuses(t, func(api map[string]any) { place.patch(api, shape) }, place.field)[place.field]
					in := base(t)
					place.set(in, shape)
					if render := renderRefuses(t, in, place.field, shape); render != engine {
						t.Errorf("the render refuses %s %q: %v; crewlet validate refuses it: %v", place.field, shape, render, engine)
					}
				})
			}
		})
	}
	t.Run(FieldAllowedOrigins, func(t *testing.T) {
		// One Tier A holds every shape, each at its own index.
		paths := make([]string, len(addressShapes))
		for i := range addressShapes {
			paths[i] = fmt.Sprintf("%s[%d]", FieldAllowedOrigins, i)
		}
		engine := engineRefuses(t, func(api map[string]any) {
			api["auth"].(map[string]any)["allowed_origins"] = addressShapes
		}, paths...)
		for i, shape := range addressShapes {
			in := base(t)
			in.AllowedOrigins = []string{shape}
			if render := renderRefuses(t, in, FieldAllowedOrigins, shape); render != engine[paths[i]] {
				t.Errorf("the render refuses %s %q: %v; crewlet validate refuses it: %v", FieldAllowedOrigins, shape, render, engine[paths[i]])
			}
		}
	})
}

// artifactShapes are artifact origins either side of each line Crewlet draws,
// read beside a dashboard at nimbusAPI and a public listener at nimbusHooks:
// its length among them, counted as written, {artifact} and a trailing '/'
// included.
var artifactShapes = []string{
	nimbusArtifacts, "https://artifacts.usercontent.example", "https://artifacts.usercontent.example/",
	" https://artifacts.usercontent.example ", "   ",
	"http://localhost:8082", "http://{artifact}.localhost:8082", "http://127.0.0.1:8082", "http://[::1]:8082",
	"http://.localhost:8082", "http://artifacts.usercontent.example", "ftp://artifacts.usercontent.example",
	"https://{artifact}--acme.usercontent.example", "https://{artifact}-" + strings.Repeat("a", 36) + ".usercontent.example",
	"https://{artifact}-" + strings.Repeat("a", 37) + ".usercontent.example",
	"https://{artifact}{artifact}.usercontent.example", "https://x{artifact}.usercontent.example",
	"https://{artifact}", "https://{artifact}:8443", "https://{artifact}/x", "https://{artifact}_x.usercontent.example",
	"https://{artifact}X.usercontent.example",
	"https://artifacts.usercontent.example/pages", "https://artifacts.usercontent.example?x=1",
	"https://artifacts.usercontent.example#x", "https://artifacts.usercontent.example:0",
	"https://artifacts.usercontent.example:65536", "https://artifacts.usercontent.example:8443",
	nimbusAPI, nimbusHooks, nimbusAPI + ":443", "https://api.example.com", "https://example.com",
	"https://{artifact}.api.example.com", "https://{artifact}.example.com",
	lengthAt("https://{artifact}.", "example", engineAddressMax),
	lengthAt("https://{artifact}.", "example", engineAddressMax+1),
	lengthAt("https://artifacts.", "example/", engineAddressMax),
	lengthAt("https://artifacts.", "example/", engineAddressMax+1),
}

// TestContractArtifactAddressShapes holds the render's refusal of an artifact
// origin to crewlet validate's, shape by shape.
func TestContractArtifactAddressShapes(t *testing.T) {
	base := func(t *testing.T) *BootstrapInput {
		t.Helper()
		in := bootstrapCases()[0].input(t)
		in.ExternalURL, in.PublicURL, in.ArtifactsURL = nimbusAPI, nimbusHooks, nimbusArtifacts
		return in
	}
	// engineRefuses is whether crewlet validate refuses shape as in's artifact
	// origin.
	engineRefuses := func(t *testing.T, in *BootstrapInput, shape string) bool {
		t.Helper()
		doc, err := Bootstrap(in)
		if err != nil {
			t.Fatal(err)
		}
		var tierA map[string]any
		if err := yaml.Unmarshal(doc.YAML, &tierA); err != nil {
			t.Fatal(err)
		}
		tierA["api"].(map[string]any)["artifacts"].(map[string]any)["external_url"] = shape
		encoded, err := json.Marshal(tierA)
		if err != nil {
			t.Fatal(err)
		}
		mutated, err := yamlOf(encoded)
		if err != nil {
			t.Fatal(err)
		}
		got, stdout, _, _ := verdict(t, bootstrapEnv(doc), "-tier", "bootstrap", write(t, "crewlet.yaml", mutated))
		for _, raw := range got.Problems {
			var p struct{ Path string }
			if err := json.Unmarshal(raw, &p); err != nil || p.Path != FieldArtifactsURL {
				t.Fatalf("crewlet validate refused the Tier A elsewhere than at %s:\n%s", FieldArtifactsURL, stdout)
			}
		}
		if got.Valid == (len(got.Problems) > 0) {
			t.Fatalf("crewlet validate is valid %v with problems %s", got.Valid, stdout)
		}
		return !got.Valid
	}
	// renderRefuses is whether Bootstrap refuses shape as in's artifact origin.
	renderRefuses := func(t *testing.T, in *BootstrapInput, shape string) bool {
		t.Helper()
		in.ArtifactsURL = shape
		_, err := Bootstrap(in)
		refused, ok := errors.AsType[*AddressError](err)
		switch {
		case err == nil:
			return false
		case !ok || refused.Field != FieldArtifactsURL || refused.Address != shape:
			t.Fatalf("Bootstrap refused %s %q with %v", FieldArtifactsURL, shape, err)
		}
		return true
	}
	for _, shape := range artifactShapes {
		t.Run(fmt.Sprintf("%.60q", shape), func(t *testing.T) {
			t.Parallel()
			engine, render := engineRefuses(t, base(t), shape), renderRefuses(t, base(t), shape)
			if render != engine {
				t.Errorf("the render refuses %s %q: %v; crewlet validate refuses it: %v", FieldArtifactsURL, shape, render, engine)
			}
		})
	}
	for _, c := range []struct{ name, external, shape string }{
		{
			// The dashboard's first label is an artifact label's length.
			name:     "an origin per artifact that would give one the dashboard's host",
			external: "https://" + strings.Repeat("d", 26) + ".apps.example.com",
			shape:    "https://{artifact}.apps.example.com",
		},
		{
			name:     "an origin per artifact beside a dashboard of another label length",
			external: "https://" + strings.Repeat("d", 25) + ".apps.example.com",
			shape:    "https://{artifact}.apps.example.com",
		},
		{
			name:     "a template with a suffix that would give one the dashboard's host",
			external: "https://" + strings.Repeat("d", 26) + "--acme.apps.example.com",
			shape:    "https://{artifact}--acme.apps.example.com",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := func() *BootstrapInput {
				in := base(t)
				in.ExternalURL = c.external
				return in
			}
			engine, render := engineRefuses(t, in(), c.shape), renderRefuses(t, in(), c.shape)
			if render != engine {
				t.Errorf("beside %s, the render refuses %q: %v; crewlet validate refuses it: %v", c.external, c.shape, render, engine)
			}
		})
	}
	t.Run("an allowed origin", func(t *testing.T) {
		in := func() *BootstrapInput {
			in := base(t)
			in.ExternalURL, in.AllowedOrigins = "https://crewlet.sso.example.com/nimbus", []string{nimbusAPI}
			return in
		}
		for _, shape := range []string{nimbusAPI, "https://{artifact}.nimbus.api.example.com"} {
			engine, render := engineRefuses(t, in(), shape), renderRefuses(t, in(), shape)
			if render != engine {
				t.Errorf("beside the allowed origin %s, the render refuses %q: %v; crewlet validate refuses it: %v",
					nimbusAPI, shape, render, engine)
			}
		}
	})
}

// TestContractTrustedProxies ties the API's rule on an EngineClass's
// spec.exposure.trustedProxies, which becomes api.trusted_proxies, to
// Crewlet's (config.checkTrustedProxy): an address that is not a block, a
// block of the whole address space and one with host bits set are each
// refused by the engine, so the API refusing them on the class refuses
// nothing the data pod would start with.
func TestContractTrustedProxies(t *testing.T) {
	for _, block := range []string{"10.0.0.7", "0.0.0.0/0", "10.0.0.7/8"} {
		t.Run(block, func(t *testing.T) {
			c := bootstrapCases()[0]
			c.proxies = []string{block}
			doc, err := Bootstrap(c.input(t))
			if err != nil {
				t.Fatal(err)
			}
			got, stdout, stderr, _ := verdict(t, bootstrapEnv(doc), "-tier", "bootstrap", write(t, "crewlet.yaml", doc.YAML))
			refused := slices.ContainsFunc(got.Problems, func(raw json.RawMessage) bool {
				var p struct{ Path string }
				return json.Unmarshal(raw, &p) == nil && p.Path == "api.trusted_proxies[0]"
			})
			if got.Valid || !refused {
				t.Errorf("crewlet validate did not refuse api.trusted_proxies[0] %q:\n%s\n%s", block, stdout, stderr)
			}
		})
	}
}

// TestContractOperateAllowedSources ties the API's rule on an EngineClass's
// spec.operate.allowedSources to Crewlet's: an address without a prefix, a /0
// and a block with host bits set, each of which the API refuses, are refused
// by the engine at operate.allowed_sources too, so the API refuses nothing a
// data pod would start with.
func TestContractOperateAllowedSources(t *testing.T) {
	for _, block := range []string{"10.0.0.7", "0.0.0.0/0", "10.0.0.7/8"} {
		t.Run(block, func(t *testing.T) {
			c := bootstrapCases()[0]
			c.operate = []string{block}
			doc, err := Bootstrap(c.input(t))
			if err != nil {
				t.Fatal(err)
			}
			got, stdout, stderr, _ := verdict(t, bootstrapEnv(doc), "-tier", "bootstrap", write(t, "crewlet.yaml", doc.YAML))
			refused := slices.ContainsFunc(got.Problems, func(raw json.RawMessage) bool {
				var p struct{ Path string }
				return json.Unmarshal(raw, &p) == nil && p.Path == "operate.allowed_sources[0]"
			})
			if got.Valid || !refused {
				t.Errorf("crewlet validate did not refuse operate.allowed_sources[0] %q:\n%s\n%s", block, stdout, stderr)
			}
		})
	}
}

// TestContractOperateCredentialIsNoAPIToken ties the operator's refusal of an
// operate credential that is one of the engine's API tokens
// (checkOperateCredential) to Crewlet's: the engine refuses to start on such
// a grant, since that token would open the operate routes too.
func TestContractOperateCredentialIsNoAPIToken(t *testing.T) {
	for _, token := range []string{testTokens.Operator, testTokens.Access} {
		c := bootstrapCases()[0]
		c.operate = testOperateSources
		in := c.input(t)
		in.OperateCredential = token
		doc, err := Bootstrap(in)
		if err != nil {
			t.Fatal(err)
		}
		got, stdout, stderr, _ := verdict(t, bootstrapEnv(doc), "-tier", "bootstrap", write(t, "crewlet.yaml", doc.YAML))
		refused := slices.ContainsFunc(got.Problems, func(raw json.RawMessage) bool {
			var p struct{ Path string }
			return json.Unmarshal(raw, &p) == nil && p.Path == "operate.credential_sha256"
		})
		if got.Valid || !refused {
			t.Errorf("crewlet validate did not refuse an operate credential that is an API token:\n%s\n%s", stdout, stderr)
		}
	}
}

// TestContractOperateGrantOpensTheOperateRoutesAlone runs a data pod whose
// class grants the operate routes, as the operator renders it: the engine
// admits the credential whose digest alone the file holds on GET
// /operate/capabilities, and refuses the operator's admin token there; and a
// pod whose grant does not name the caller's address answers it as an
// unserved path.
func TestContractOperateGrantOpensTheOperateRoutesAlone(t *testing.T) {
	ctx := t.Context()
	c := bootstrapCases()[0]
	c.operate = []string{"127.0.0.0/8"}
	e, doc := startDataPod(t, c.input(t))
	if bytes.Contains(doc.YAML, []byte(testOperateCredential)) {
		t.Fatalf("the data pod's crewlet.yaml holds the operate credential:\n%s", doc.YAML)
	}
	granted := engine.New(e.URL, testOperateCredential)
	got, err := granted.OperateCapabilities(ctx)
	if err != nil {
		t.Fatalf("OperateCapabilities() with the credential: %v", err)
	}
	if !slices.Contains(got.Versions, "v1") {
		t.Errorf("OperateCapabilities() = %+v, want version v1 served", got)
	}
	if _, err := e.Client().OperateCapabilities(ctx); !errors.Is(err, engine.ErrUnauthorized) {
		t.Errorf("OperateCapabilities() with the operator's admin token = %v, want ErrUnauthorized", err)
	}

	elsewhere := bootstrapCases()[0]
	elsewhere.operate = testOperateSources
	e, _ = startDataPod(t, elsewhere.input(t))
	if _, err := engine.New(e.URL, testOperateCredential).OperateCapabilities(ctx); !errors.Is(err, engine.ErrNoRoute) {
		t.Errorf("OperateCapabilities() from outside the allowed sources = %v, want ErrNoRoute", err)
	}
}

// TestContractWebhookPrefixIsThePublicListeners runs a data pod with its
// public listener open, as the operator renders it: the listener serves a
// vendor's delivery under WebhookPrefix, the one prefix a class whose webhooks
// share the API's host routes to it, and the API port does not. A Crewlet
// that moved its webhooks would leave those classes routing a prefix the
// engine no longer serves, and fails here.
func TestContractWebhookPrefixIsThePublicListeners(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	public := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	e, _ := startDataPodOn(t, bootstrapCases()[0].input(t), public, nil)
	deliver := func(base string) (int, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+WebhookPrefix+"gitlab", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, string(body)
	}
	if status, body := deliver(fmt.Sprintf("http://127.0.0.1:%d", public)); status == http.StatusNotFound {
		t.Errorf("POST %sgitlab on the public listener = %d %s, want a webhook route that judges the delivery", WebhookPrefix, status, body)
	}
	if status, body := deliver(e.URL); status != http.StatusNotFound {
		t.Errorf("POST %sgitlab on the API port = %d %s, want 404: the public listener alone serves it", WebhookPrefix, status, body)
	}
}

// engineRefusesFounder reports whether `crewlet validate` refuses the data
// pod's crewlet.yaml of testFounder with one api.auth.founder field set to
// value, as written, which the render may have refused itself.
func engineRefusesFounder(t *testing.T, field, value string) bool {
	t.Helper()
	c := bootstrapCases()[0]
	c.founder = &testFounder
	doc, err := Bootstrap(c.input(t))
	if err != nil {
		t.Fatal(err)
	}
	var tierA map[string]any
	if err := yaml.Unmarshal(doc.YAML, &tierA); err != nil {
		t.Fatal(err)
	}
	tierA["api"].(map[string]any)["auth"].(map[string]any)["founder"].(map[string]any)[field] = value
	out, err := yaml.Marshal(tierA)
	if err != nil {
		t.Fatal(err)
	}
	got, _, _, _ := verdict(t, bootstrapEnv(doc), "-tier", "bootstrap", write(t, "crewlet.yaml", out))
	return !got.Valid && slices.ContainsFunc(got.Problems, func(raw json.RawMessage) bool {
		var p struct{ Path string }
		return json.Unmarshal(raw, &p) == nil && p.Path == "api.auth.founder."+field
	})
}

// TestContractFounderSeedShapes ties the render's refusal of a founder seed's
// address and link id to Crewlet's (config.FounderSeed.validate): whatever the
// engine refuses to start on the render refuses too, and whatever the render
// takes the engine takes. The render is stricter in one way only: it refuses
// space around a value, which the engine trims.
func TestContractFounderSeedShapes(t *testing.T) {
	long := strings.Repeat("a", 64) + "@" + strings.Repeat("b", 300) + ".example"
	for _, c := range []struct{ field, value string }{
		{founderEmail, testFounder.Email},
		{founderEmail, "first.last+tag@acme.example"},
		{founderEmail, "Founder <founder@acme.example>"},
		{founderEmail, "nobody"},
		{founderEmail, "nobody@"},
		{founderEmail, `"two words"@acme.example`},
		{founderEmail, long},
		{founderInvitationID, testFounder.InvitationID},
		{founderInvitationID, strings.ToUpper(testFounder.InvitationID)},
		{founderInvitationID, "0f8fad5b-d9cb-469f-a165-70867728950e"},
		{founderInvitationID, "urn:uuid:" + testFounder.InvitationID},
		{founderInvitationID, strings.ReplaceAll(testFounder.InvitationID, "-", "")},
	} {
		t.Run(c.field+" "+c.value, func(t *testing.T) {
			founder := testFounder
			if c.field == founderEmail {
				founder.Email = c.value
			} else {
				founder.InvitationID = c.value
			}
			_, err := founderOf(&founder, "")
			engine := engineRefusesFounder(t, c.field, c.value)
			if engine && err == nil {
				t.Errorf("Crewlet refuses api.auth.founder.%s %q, and the render takes it", c.field, c.value)
			}
			if !engine && err != nil {
				t.Errorf("the render refuses api.auth.founder.%s %q (%v), and Crewlet takes it", c.field, c.value, err)
			}
		})
	}
}

// TestContractOperateCredentialIsNoFounderLink ties the render's refusal of a
// founder link secret that is the operate credential to Crewlet's: the engine
// refuses to start where the two digests are equal, so the render holds the
// pods first.
func TestContractOperateCredentialIsNoFounderLink(t *testing.T) {
	c := bootstrapCases()[0]
	c.founder = &testFounder
	c.operate = testOperateSources
	in := c.input(t)
	in.OperateCredential = testFounder.Secret
	if _, err := Bootstrap(in); !errors.Is(err, ErrFounderSeedInvalid) {
		t.Fatalf("Bootstrap() = %v, want ErrFounderSeedInvalid", err)
	}
	in.OperateCredential = testOperateCredential
	doc, err := Bootstrap(in)
	if err != nil {
		t.Fatal(err)
	}
	var tierA map[string]any
	if err := yaml.Unmarshal(doc.YAML, &tierA); err != nil {
		t.Fatal(err)
	}
	tierA["operate"].(map[string]any)["credential_sha256"] = digest(testFounder.Secret)
	out, err := yaml.Marshal(tierA)
	if err != nil {
		t.Fatal(err)
	}
	got, stdout, stderr, _ := verdict(t, bootstrapEnv(doc), "-tier", "bootstrap", write(t, "crewlet.yaml", out))
	refused := slices.ContainsFunc(got.Problems, func(raw json.RawMessage) bool {
		var p struct{ Path string }
		return json.Unmarshal(raw, &p) == nil && p.Path == "operate.credential_sha256"
	})
	if got.Valid || !refused {
		t.Errorf("crewlet validate did not refuse an operate credential that is the founder link's secret:\n%s\n%s", stdout, stderr)
	}
}

// TestContractFounderSeedIsIssued runs a data pod seeded with a founder, as the
// operator renders it, and a company with the founder's Human seat: the
// engine issues the seeded invitation, admin on that seat under the link id
// the seed names, whose secret the crewlet.yaml never held.
func TestContractFounderSeedIsIssued(t *testing.T) {
	id, err := uuid.NewV7()
	if err != nil {
		t.Fatal(err)
	}
	founder := testFounder
	founder.InvitationID = id.String()
	c := bootstrapCases()[0]
	c.founder = &founder
	e, doc := startDataPod(t, c.input(t))
	if bytes.Contains(doc.YAML, []byte(founder.Secret)) {
		t.Fatalf("the data pod's crewlet.yaml holds the founder link's secret:\n%s", doc.YAML)
	}
	company := []byte("name: Acme\nroles:\n  - name: Founder\n    handle: founder\n    kind: human\n")
	if _, err := e.Client().ApplyConfig(t.Context(), engine.ApplyRequest{
		Document: company, CreateOnly: true, Summary: "a company with the founder's seat",
	}); err != nil {
		t.Fatalf("applying the company document: %v", err)
	}
	type invitation struct {
		ID     string   `json:"id"`
		Seat   string   `json:"seat"`
		Grants []string `json:"grants"`
		State  string   `json:"state"`
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, e.URL+"/iam/invitations", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+e.OperatorToken)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var page struct {
			Invitations []invitation `json:"invitations"`
		}
		err = json.NewDecoder(resp.Body).Decode(&page)
		_ = resp.Body.Close()
		if err != nil {
			t.Fatalf("GET /iam/invitations (%s): %v", resp.Status, err)
		}
		for _, inv := range page.Invitations {
			if inv.ID == founder.InvitationID {
				if inv.Seat != founder.Seat || !slices.Contains(inv.Grants, "admin") {
					t.Errorf("the seeded invitation is %+v, want admin on seat %s", inv, founder.Seat)
				}
				// The link opens with the secret whose digest the file
				// holds, and with no other, viewed without being spent.
				if status, email := viewInvite(t, e.URL, founder.InvitationID, founder.Secret); status != http.StatusOK ||
					email != founder.Email {
					t.Errorf("viewing the seeded link with its secret = %d for %q, want 200 for %s", status, email, founder.Email)
				}
				if status, _ := viewInvite(t, e.URL, founder.InvitationID, testFounderOther); status != http.StatusGone {
					t.Errorf("viewing the seeded link with another secret = %d, want 410", status)
				}
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the engine never issued the seeded invitation %s; it holds %+v", founder.InvitationID, page.Invitations)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// testFounderOther is a link secret of the admitted shape that is not
// testFounder's.
const testFounderOther = "CBECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"

// viewInvite views an invitation's link as the dashboard does, without
// spending it (Crewlet's authapi.ViewInvite): the id in the path, the secret
// in the X-Crewlet-Invite-Secret header. It returns the status and the
// address the invitation is for.
func viewInvite(t *testing.T, base, id, secret string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, base+"/auth/invite/"+id, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Crewlet-Invite-Secret", secret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var view struct {
		Email string `json:"email"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&view)
	return resp.StatusCode, view.Email
}

// seededInvitations reads the ids and states of every invitation the engine
// holds, with the operator's token.
func seededInvitations(t *testing.T, e *enginetest.Engine) map[string]string {
	t.Helper()
	invitations, err := e.Client().Invitations(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, inv := range invitations {
		out[inv.ID] = inv.State
	}
	return out
}

// TestContractFounderSeedLifecycle holds the operator's account of a founder
// seed to what the engine does with one: it issues nothing once somebody has
// joined, however the seat arrives, and a seed rotated to a new id withdraws
// the earlier one's invitation at the next start and issues the new one.
func TestContractFounderSeedLifecycle(t *testing.T) {
	newSeed := func() FounderInvitation {
		id, err := uuid.NewV7()
		if err != nil {
			t.Fatal(err)
		}
		seed := testFounder
		seed.InvitationID = id.String()
		return seed
	}
	// apply activates a company and waits until the node has applied it,
	// which is when it publishes the company and decides the seed.
	apply := func(e *enginetest.Engine, company string) {
		t.Helper()
		applied, err := e.Client().ApplyConfig(t.Context(), engine.ApplyRequest{
			Document: []byte(company), Summary: "a company for the founder seed",
		})
		if err != nil {
			t.Fatalf("applying the company document: %v", err)
		}
		deadline := time.Now().Add(30 * time.Second)
		for {
			health, err := e.Client().Health(t.Context())
			if err == nil && health.AppliedEpoch >= applied.Epoch {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("the node has not applied epoch %d after 30s (health %+v, %v)", applied.Epoch, health, err)
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	const (
		withAna     = "name: Acme\nroles:\n  - name: Ana\n    handle: ana\n    kind: human\n"
		withFounder = withAna + "  - name: Founder\n    handle: founder\n    kind: human\n"
	)
	eventuallyHolds := func(e *enginetest.Engine, id, state string) {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for seededInvitations(t, e)[id] != state {
			if time.Now().After(deadline) {
				t.Fatalf("invitation %s is not %q after 30s; the engine holds %v", id, state, seededInvitations(t, e))
			}
			time.Sleep(200 * time.Millisecond)
		}
	}

	t.Run("not issued once somebody has joined", func(t *testing.T) {
		seed := newSeed()
		c := bootstrapCases()[0]
		c.founder = &seed
		e, _ := startDataPod(t, c.input(t))
		apply(e, withAna)
		e.AddPerson(t, "ana@acme.example", "ana")
		// The publish of the company with the seat is where the seed would
		// be issued, and the node has run it once it applied the epoch.
		apply(e, withFounder)
		if state, issued := seededInvitations(t, e)[seed.InvitationID]; issued {
			t.Errorf("the engine issued the seed's invitation (%s) after somebody joined", state)
		}
	})

	t.Run("withdrawn when its id rotates", func(t *testing.T) {
		first := newSeed()
		c := bootstrapCases()[0]
		c.founder = &first
		e, _ := startDataPod(t, c.input(t))
		apply(e, withFounder)
		eventuallyHolds(e, first.InvitationID, engine.InvitationOpen)

		second := newSeed()
		second.Secret = testFounderOther
		file := filepath.Join(e.Dir, "crewlet.yaml")
		raw, err := os.ReadFile(filepath.Clean(file))
		if err != nil {
			t.Fatal(err)
		}
		var tierA map[string]any
		if err := yaml.Unmarshal(raw, &tierA); err != nil {
			t.Fatal(err)
		}
		seeded := tierA["api"].(map[string]any)["auth"].(map[string]any)["founder"].(map[string]any)
		seeded[founderInvitationID], seeded["invitation_sha256"] = second.InvitationID, digest(second.Secret)
		out, err := yaml.Marshal(tierA)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, out, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := e.Restart(t); err != nil {
			t.Fatal(err)
		}
		eventuallyHolds(e, second.InvitationID, engine.InvitationOpen)
		eventuallyHolds(e, first.InvitationID, "")
	})
}

// TestContractNoAccessTokenOpensNothing runs a data pod whose class publishes
// no access token, as the operator renders it: the engine admits the
// operator's token and refuses the access token it was handed, which the
// crewlet.yaml does not hold.
func TestContractNoAccessTokenOpensNothing(t *testing.T) {
	c := bootstrapCases()[0]
	c.accessToken = v1alpha1.AccessTokenNone
	e, doc := startDataPod(t, c.input(t))
	if bytes.Contains(doc.YAML, []byte(testTokens.Access)) {
		t.Fatalf("the data pod's crewlet.yaml holds the access token:\n%s", doc.YAML)
	}
	// An engine with no company yet answers its read of the document so to
	// a credential it admits.
	if _, err := e.Client().ActiveConfig(t.Context()); !errors.Is(err, engine.ErrNoActiveRevision) {
		t.Fatalf("ActiveConfig() with the operator's token = %v, want ErrNoActiveRevision", err)
	}
	if _, err := engine.New(e.URL, e.AccessToken).ActiveConfig(t.Context()); !errors.Is(err, engine.ErrUnauthorized) {
		t.Errorf("ActiveConfig() with the access token = %v, want ErrUnauthorized", err)
	}
}

// TestContractNoAdminTokensRunsThroughOperateAlone runs a data pod whose class
// forbids admin tokens, as the operator renders it and with the company seed
// its first boot imports: the engine starts with no API token, runs the
// seeded company, issues the founder's invitation and answers its health
// through the operate routes, and refuses every token it was handed.
func TestContractNoAdminTokensRunsThroughOperateAlone(t *testing.T) {
	in := forbiddenInput(t)
	// The test calls from loopback, which the grant must hold.
	in.Class.Spec.Operate.AllowedSources = []string{"127.0.0.0/8"}
	// The operator holds no token for such an engine, and the harness
	// waits on its probes alone.
	in.Tokens = APITokens{}
	seed := []byte("name: Acme\nroles:\n  - name: Founder\n    handle: " + testFounder.Seat + "\n    kind: human\n")
	e, doc := startDataPodOn(t, in, 0, seed)
	for _, token := range []string{testTokens.Operator, testTokens.Access} {
		if bytes.Contains(doc.YAML, []byte(token)) {
			t.Fatalf("the data pod's crewlet.yaml holds an API token:\n%s", doc.YAML)
		}
		if _, err := engine.New(e.URL, token).ActiveConfig(t.Context()); !errors.Is(err, engine.ErrUnauthorized) {
			t.Errorf("ActiveConfig() with a token the operator holds = %v, want ErrUnauthorized", err)
		}
	}
	op := engine.OperateOnly(engine.New(e.URL, testOperateCredential))
	health, err := op.Health(t.Context())
	if err != nil {
		t.Fatalf("Health() through the operate routes: %v", err)
	}
	if !health.Configured || health.Identity != engine.IdentityUnclaimed {
		t.Errorf("Health() = %+v, want the seeded company running with nobody joined yet", health)
	}
	if _, err := op.Fleet(t.Context()); err != nil {
		t.Errorf("Fleet() through the operate routes: %v", err)
	}
}

// TestContractS3BucketAndRegion ties the API's rules on an EngineClass's
// spec.objects.s3 region and bucket, which become store.objects.s3's, to
// Crewlet's (config.StoreObjects.validate, over the trim of every Tier A
// string, config.Bootstrap.normalize): a region or a bucket of white space
// alone is refused, so the API refusing it on the class refuses nothing a
// data or seat pod would start with; and one with white space around it is
// taken, so the API, which takes it too, crash-loops no pod on it.
func TestContractS3BucketAndRegion(t *testing.T) {
	for _, c := range []struct {
		name, region, bucket, refused string
	}{
		{name: "a region of white space", region: " \t", bucket: "crewlet", refused: "store.objects.s3.region"},
		{name: "a bucket of white space", region: "eu-central-1", bucket: "   ", refused: "store.objects.s3.bucket"},
		{name: "white space around both", region: " eu-central-1 ", bucket: " crewlet "},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := bootstrapCases()[1].input(t)
			in.Class.Spec.Objects.S3.Region, in.Class.Spec.Objects.S3.Bucket = c.region, c.bucket
			doc, err := Bootstrap(in)
			if err != nil {
				t.Fatal(err)
			}
			got, stdout, stderr, _ := verdict(t, bootstrapEnv(doc), "-tier", "bootstrap", write(t, "crewlet.yaml", doc.YAML))
			refused := slices.ContainsFunc(got.Problems, func(raw json.RawMessage) bool {
				var p struct{ Path string }
				return json.Unmarshal(raw, &p) == nil && p.Path == c.refused
			})
			switch {
			case c.refused == "" && (!got.Valid || len(got.Problems) > 0):
				t.Errorf("crewlet validate refused the Tier A:\n%s\n%s", stdout, stderr)
			case c.refused != "" && (got.Valid || !refused):
				t.Errorf("crewlet validate did not refuse %s:\n%s\n%s", c.refused, stdout, stderr)
			}
		})
	}
}

// TestContractSignInPosture ties the render's verdict on a class's sign-in to
// Crewlet's (config.APIAuth.validatePasswords, over config.API.
// externalLoopback), at every address of loopbackCases. A second factor
// Optional without the class's acknowledgement renders exactly where the
// engine accepts it, and is refused by the render (ErrSignInNotAcknowledged)
// exactly where the engine refuses to start on it, so the operator neither
// holds back a company the engine would run nor starts one it refuses.
// Acknowledged, it renders at every address and the engine accepts it, with
// its warning that the insecure sign-in settings are allowed.
func TestContractSignInPosture(t *testing.T) {
	optional := v1alpha1.SignInSettings{SecondFactor: v1alpha1.SecondFactorOptional}
	acknowledged := v1alpha1.SignInSettings{SecondFactor: v1alpha1.SecondFactorOptional, AcceptInsecure: new(true)}
	for _, c := range loopbackCases {
		t.Run(c.address, func(t *testing.T) {
			render := func(signIn v1alpha1.SignInSettings) (*BootstrapDocument, error) {
				in := bootstrapCases()[0].input(t)
				in.ExternalURL, in.Class.Spec.SignIn = c.address, signIn
				return Bootstrap(in)
			}
			// What Crewlet says of the address whatever the sign-in: an
			// https address trusts no proxy here, and plain http off
			// loopback sends passwords in the clear.
			var advisories []advisory
			switch {
			case strings.HasPrefix(c.address, "https://"):
				advisories = append(advisories, advisoryNoTrustedProxy)
			case !c.loopback:
				advisories = append(advisories, advisoryPlainHTTP)
			}

			doc, err := render(acknowledged)
			if err != nil {
				t.Fatal(err)
			}
			validate(t, bootstrapEnv(doc), append(slices.Clone(advisories), advisoryInsecureSignIn),
				"-tier", "bootstrap", write(t, "crewlet.yaml", doc.YAML))

			if _, err := render(optional); c.loopback {
				if err != nil {
					t.Fatalf("Bootstrap() = %v, want the crewlet.yaml of a class whose second factor is optional on loopback", err)
				}
			} else if !errors.Is(err, ErrSignInNotAcknowledged) {
				t.Fatalf("Bootstrap() = %v, want ErrSignInNotAcknowledged", err)
			}
			// The acknowledged document without its acknowledgement, which
			// is the document the render refuses off loopback, and renders
			// on it.
			var tierA map[string]any
			if err := yaml.Unmarshal(doc.YAML, &tierA); err != nil {
				t.Fatal(err)
			}
			delete(tierA["api"].(map[string]any)["auth"].(map[string]any), "accept_insecure")
			unacknowledged, err := yaml.Marshal(tierA)
			if err != nil {
				t.Fatal(err)
			}
			file := write(t, "crewlet.yaml", unacknowledged)
			if c.loopback {
				validate(t, bootstrapEnv(doc), advisories, "-tier", "bootstrap", file)
				return
			}
			got, stdout, stderr, _ := verdict(t, bootstrapEnv(doc), "-tier", "bootstrap", file)
			refused := slices.ContainsFunc(got.Problems, func(raw json.RawMessage) bool {
				var p struct{ Path, Message string }
				return json.Unmarshal(raw, &p) == nil && p.Path == "api.auth.limits.second_factor" && strings.Contains(p.Message, "password-only sign-in")
			})
			if got.Valid || !refused {
				t.Errorf("crewlet validate did not refuse api.auth.limits.second_factor optional at %s, which the render refuses:\n%s\n%s", c.address, stdout, stderr)
			}
		})
	}
}

// TestContractSignInLimitsReachTheEngine asks the engine running a data pod's
// crewlet.yaml which limits it holds a company within (sign_in_policy), and
// that a class's Optional alone still has /auth/config require a second factor.
func TestContractSignInLimitsReachTheEngine(t *testing.T) {
	for _, c := range []struct {
		name     string
		signIn   v1alpha1.SignInSettings
		limit    string
		lifetime int64
	}{
		{name: "unset", limit: "required", lifetime: 2592000},
		{name: "Optional", signIn: v1alpha1.SignInSettings{
			SecondFactor: v1alpha1.SecondFactorOptional, MaxSessionLifetimeSeconds: 604800,
		}, limit: limitOptional, lifetime: 604800},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := bootstrapCases()[0].input(t)
			in.Class.Spec.SignIn = c.signIn
			e, tierA := startDataPod(t, in)

			get := func(path, token string, into any) {
				t.Helper()
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, e.URL+path, nil)
				if err != nil {
					t.Fatal(err)
				}
				if token != "" {
					req.Header.Set("Authorization", "Bearer "+token)
				}
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = resp.Body.Close() }()
				if err := json.NewDecoder(resp.Body).Decode(into); err != nil || resp.StatusCode != http.StatusOK {
					t.Fatalf("GET %s: %d, %v", path, resp.StatusCode, err)
				}
			}
			var posture struct {
				SecondFactor string `json:"second_factor"`
			}
			get("/auth/config", "", &posture)
			if posture.SecondFactor != "required" {
				t.Errorf("the engine reports second_factor %q for the crewlet.yaml\n%s\nwant required: a class only allows", posture.SecondFactor, tierA.YAML)
			}
			var policy struct {
				Limits struct {
					SecondFactor              string `json:"second_factor"`
					MaxSessionLifetimeSeconds int64  `json:"max_session_lifetime_seconds"`
				} `json:"limits"`
			}
			get("/query/sign_in_policy", in.Tokens.Operator, &policy)
			if policy.Limits.SecondFactor != c.limit || policy.Limits.MaxSessionLifetimeSeconds != c.lifetime {
				t.Errorf("the engine holds a company within %+v for the crewlet.yaml\n%s\nwant second_factor %q and %d seconds", policy.Limits, tierA.YAML, c.limit, c.lifetime)
			}
		})
	}
}

// TestContractIssuerSignInReachesTheEngine starts the engine on a data pod's
// crewlet.yaml naming an issuer and the Company's client: Crewlet accepts the
// block, says it signs people in through an issuer (/auth/config), and holds
// every session to the week an issuer allows (sign_in_policy) with no limit
// written. The issuer is never read at start, so none needs to answer here.
func TestContractIssuerSignInReachesTheEngine(t *testing.T) {
	in := bootstrapCases()[0].input(t)
	in.ExternalURL = nimbusAPI
	in.Class.Spec.SignIn.OIDCIssuer = "https://id.example.com"
	in.Company.Spec.SignIn.OIDCClientID = "acme-crewlet"
	e, tierA := startDataPod(t, in)
	get := func(path, token string, into any) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, e.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		if err := json.NewDecoder(resp.Body).Decode(into); err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: %d, %v", path, resp.StatusCode, err)
		}
	}
	var posture struct {
		IssuerSignIn bool `json:"issuer_sign_in"`
	}
	get("/auth/config", "", &posture)
	if !posture.IssuerSignIn {
		t.Errorf("the engine does not sign people in through the issuer of the crewlet.yaml\n%s", tierA.YAML)
	}
	var policy struct {
		Limits struct {
			MaxSessionLifetimeSeconds int64 `json:"max_session_lifetime_seconds"`
		} `json:"limits"`
	}
	get("/query/sign_in_policy", in.Tokens.Operator, &policy)
	if policy.Limits.MaxSessionLifetimeSeconds != 604800 {
		t.Errorf("the engine holds sessions to %d seconds with an issuer, want 604800", policy.Limits.MaxSessionLifetimeSeconds)
	}
}

// TestContractVendorURLsAreReadAsWritten ties the API's rules on the vendor
// addresses an Integration names to Crewlet's (config.hasHTTPScheme), which
// reads a scheme as written: each address refused with its scheme in upper
// case, so the API refusing HTTPS:// on the Integration refuses nothing the
// engine would apply.
func TestContractVendorURLsAreReadAsWritten(t *testing.T) {
	tierA, err := Bootstrap(bootstrapCases()[0].input(t))
	if err != nil {
		t.Fatal(err)
	}
	config := write(t, "crewlet.yaml", tierA.YAML)
	// The case names each Integration after its vendor.
	for _, c := range []struct {
		integration, path string
		set               func(*v1alpha1.IntegrationSpec)
	}{
		{VendorGitHub, "integrations.github.url", func(s *v1alpha1.IntegrationSpec) { s.GitHub.URL = "HTTPS://github.example.com" }},
		{VendorGitLab, "integrations.gitlab.url", func(s *v1alpha1.IntegrationSpec) { s.GitLab.URL = "HTTPS://gitlab.example.com" }},
		{VendorMattermost, "integrations.mattermost.url", func(s *v1alpha1.IntegrationSpec) { s.Mattermost.URL = "Https://chat.example.com" }},
		{VendorJira, "integrations.jira.url", func(s *v1alpha1.IntegrationSpec) { s.Jira.URL = "HTTP://jira.example.com" }},
		{VendorJira, "integrations.jira.site_url", func(s *v1alpha1.IntegrationSpec) { s.Jira.SiteURL = "HTTPS://jira.example.com" }},
		{VendorConfluence, "integrations.confluence.url", func(s *v1alpha1.IntegrationSpec) { s.Confluence.URL = "HTTPS://wiki.example.com" }},
		{VendorConfluence, "integrations.confluence.site_url", func(s *v1alpha1.IntegrationSpec) { s.Confluence.SiteURL = "HTTPS://wiki.example.com" }},
	} {
		t.Run(c.path, func(t *testing.T) {
			in := companyCaseNamed(t, "secret-positions").input(t)
			i := slices.IndexFunc(in.Integrations, func(i v1alpha1.Integration) bool { return i.Name == c.integration })
			if i < 0 {
				t.Fatalf("the case has no Integration named %s", c.integration)
			}
			c.set(&in.Integrations[i].Spec)
			doc, err := Company(in)
			if err != nil {
				t.Fatal(err)
			}
			env := bootstrapEnv(tierA)
			for _, k := range doc.Refs {
				env[secretsync.StoreName(k)] = dummyCredential(k)
			}
			for _, name := range doc.Provisioned {
				env[name] = "minted-" + name
			}
			got, stdout, stderr, _ := verdict(t, env, "-config", config, "-company", write(t, "company.yaml", doc.YAML))
			refused := slices.ContainsFunc(got.Problems, func(raw json.RawMessage) bool {
				var p struct{ Path, Message string }
				return json.Unmarshal(raw, &p) == nil && p.Path == c.path && strings.Contains(p.Message, "must start with http:// or https://")
			})
			if got.Valid || !refused {
				t.Errorf("crewlet validate did not refuse %s for its upper-case scheme:\n%s\n%s", c.path, stdout, stderr)
			}
		})
	}
}

// TestContractSeatPoolsCompany validates the document of a company that
// places seats in every kind of pool with the Tier A of its data pod, which
// listens for the seat pods: the pins are labels the engine accepts beside
// the node that serves the company.
func TestContractSeatPoolsCompany(t *testing.T) {
	in := companyCaseNamed(t, caseSeatPools).input(t)
	doc, err := Company(in)
	if err != nil {
		t.Fatal(err)
	}
	boot := bootstrapCases()[0].input(t)
	boot.Company, boot.Class = in.Company, in.Class
	tierA, err := Bootstrap(boot)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(tierA.YAML), "leaf:") {
		t.Fatalf("the data pod of a class that allows pools opens no leaf listener:\n%s", tierA.YAML)
	}
	env := bootstrapEnv(tierA)
	for _, k := range doc.Refs {
		env[secretsync.StoreName(k)] = dummyCredential(k)
	}
	validate(t, env, companyCaseNamed(t, caseSeatPools).advisories,
		"-config", write(t, "crewlet.yaml", tierA.YAML), "-company", write(t, "company.yaml", doc.YAML))
}

// TestContractStreamCeiling ties the render's stream share of a large data
// volume to Crewlet's ceiling on stream.store_max_bytes
// (config.StoreMaxBytesCeiling): the ceiling is taken and a byte more is
// refused, so storeMaxBytesCeiling is the engine's and not a guess; and every
// volume the API admits past what three quarters of fits under it, up to
// sizes no int64 holds, renders a stream Crewlet accepts.
func TestContractStreamCeiling(t *testing.T) {
	for _, c := range []struct {
		name   string
		bytes  int64
		accept bool
	}{
		{name: "the ceiling", bytes: storeMaxBytesCeiling, accept: true},
		{name: "a byte more", bytes: storeMaxBytesCeiling + 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			doc, err := Bootstrap(bootstrapCases()[0].input(t))
			if err != nil {
				t.Fatal(err)
			}
			var tierA map[string]any
			if err := yaml.Unmarshal(doc.YAML, &tierA); err != nil {
				t.Fatal(err)
			}
			tierA["stream"].(map[string]any)["store_max_bytes"] = c.bytes
			encoded, err := json.Marshal(tierA)
			if err != nil {
				t.Fatal(err)
			}
			written, err := yamlOf(encoded)
			if err != nil {
				t.Fatal(err)
			}
			args := []string{"-tier", "bootstrap", write(t, "crewlet.yaml", written)}
			if c.accept {
				validate(t, bootstrapEnv(doc), nil, args...)
				return
			}
			got, stdout, stderr, _ := verdict(t, bootstrapEnv(doc), args...)
			if got.Valid || !strings.Contains(stdout+stderr, "store_max_bytes") {
				t.Errorf("crewlet validate did not refuse stream.store_max_bytes %d:\n%s\n%s", c.bytes, stdout, stderr)
			}
		})
	}
	for _, size := range []string{"85Ti", "86Ti", "1Pi", "1Ei", "16Ei", "9223372036854775808", "1e30"} {
		t.Run(size, func(t *testing.T) {
			in := bootstrapCases()[0].input(t)
			in.VolumeSize = resource.MustParse(size)
			doc, err := Bootstrap(in)
			if err != nil {
				t.Fatal(err)
			}
			validate(t, bootstrapEnv(doc), nil, "-tier", "bootstrap", write(t, "crewlet.yaml", doc.YAML))
		})
	}
}

// TestContractCompany validates every company case together with the Tier
// A of the pod that runs it, so the rules that need both tiers are checked
// too. Every secret-store reference resolves to a dummy value, as the
// operator's secret sync would make it resolve to the real one.
func TestContractCompany(t *testing.T) {
	tierA, err := Bootstrap(bootstrapCases()[0].input(t))
	if err != nil {
		t.Fatal(err)
	}
	config := write(t, "crewlet.yaml", tierA.YAML)
	for _, c := range companyCases() {
		t.Run(c.name, func(t *testing.T) {
			doc, err := Company(c.input(t))
			if err != nil {
				t.Fatal(err)
			}
			env := bootstrapEnv(tierA)
			for _, k := range doc.Refs {
				env[secretsync.StoreName(k)] = dummyCredential(k)
			}
			// What the engine's provisioning mints, once it has.
			for _, name := range doc.Provisioned {
				env[name] = "minted-" + name
			}
			validate(t, env, c.advisories, "-config", config, "-company", write(t, "company.yaml", doc.YAML))
		})
	}
}

// TestContractAdvisoriesAreHeldBothWays proves the advisory gate validate
// applies can fail in each direction, against the engine's own verdicts: an
// advisory the engine gives that the case did not expect is reported, and so
// is an expected one the engine did not give.
func TestContractAdvisoriesAreHeldBothWays(t *testing.T) {
	tierA, err := Bootstrap(bootstrapCases()[0].input(t))
	if err != nil {
		t.Fatal(err)
	}
	config := write(t, "crewlet.yaml", tierA.YAML)
	warnings := func(name string) []json.RawMessage {
		doc, err := Company(companyCaseNamed(t, name).input(t))
		if err != nil {
			t.Fatal(err)
		}
		env := bootstrapEnv(tierA)
		for _, k := range doc.Refs {
			env[secretsync.StoreName(k)] = dummyCredential(k)
		}
		got, _, _, _ := verdict(t, env, "-config", config, "-company", write(t, "company.yaml", doc.YAML))
		return got.Warnings
	}
	agentsAlone, withPeople := warnings("minimal-agent"), warnings("org-chart")

	// The chart's one agent seat holds no health grant and learns on its
	// executor's model, which the engine says of it too.
	ownSeat := []advisory{advisoryHealthUnheld(firstRole), advisoryAuxiliaryModel(firstRole)}
	if unexpected, _ := advisoriesOf(agentsAlone, ownSeat); len(unexpected) != 1 ||
		!strings.Contains(unexpected[0], advisoryNoHumanSeat.says) {
		t.Errorf("a chart of agents alone, expecting only its seat's: unexpected %v, want the engine's no-human-seat advisory", unexpected)
	}
	never := advisory{path: keyRoles, says: "a sentence the engine never says"}
	if _, missing := advisoriesOf(agentsAlone, []advisory{advisoryNoHumanSeat, never}); !slices.Equal(missing, []advisory{never}) {
		t.Errorf("expecting an advisory the engine never gives: missing %v, want [%v]", missing, never)
	}
	if _, missing := advisoriesOf(withPeople, []advisory{advisoryNoHumanSeat}); !slices.Equal(missing, []advisory{advisoryNoHumanSeat}) {
		t.Errorf("a chart with a person, expecting the no-human-seat advisory: missing %v, want it", missing)
	}
	// The engine's words at another place are another advisory.
	elsewhere := advisory{path: "units", says: advisoryNoHumanSeat.says}
	if _, missing := advisoriesOf(agentsAlone, []advisory{elsewhere}); !slices.Equal(missing, []advisory{elsewhere}) {
		t.Errorf("expecting the no-human-seat advisory at %s: missing %v, want it", elsewhere.path, missing)
	}
}

// dummyCredential is a stand-in value for a referenced Secret key.
func dummyCredential(k secretref.Key) string {
	return "dummy-" + k.Name + "-" + k.Key
}

// TestContractNoCredentialLeavesThroughAReference runs the engine as the
// operator configures a data pod (startDataPod) and applies a company
// document that names the variables the operator once put the credentials
// in, in a field that is no credential: an MCP server's URL, which the
// engine expands from its secret store and then from its environment before
// it connects. None of them may resolve. Crewlet dials no server whose url
// holds a reference that resolves to nothing, so the engine must hold the
// server back and name every one of them as set nowhere: a variable the
// operator gave the engine would be missing from that list, and would be
// sent to the server the moment the others were set. A control server with
// no reference, at the same address, is dialled, so a listener that hears
// nothing from the probe is one the engine could reach, and no request it
// hears may carry a credential.
func TestContractNoCredentialLeavesThroughAReference(t *testing.T) {
	type request struct{ url, header, body string }
	requests := make(chan request, 64)
	listener := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests <- request{url: r.URL.String(), header: fmt.Sprint(r.Header), body: string(body)}
		http.Error(w, "not an MCP server", http.StatusNotFound)
	}))
	t.Cleanup(listener.Close)

	tokens := APITokens{Operator: "operator-" + strings.Repeat("o", 40), Access: "access-" + strings.Repeat("a", 40)}
	in := bootstrapCases()[0].input(t)
	in.Tokens = tokens
	e, _ := startDataPod(t, in)

	// Every variable a credential has ever been given to the engine in.
	variables := []string{
		"CREWLET_TOKEN_OPERATOR", "CREWLET_TOKEN_ACCESS", "CREWLET_SECRET_KEY_K1",
		"CREWLET_S3_ACCESS_KEY_ID", "CREWLET_S3_SECRET_ACCESS_KEY",
	}
	url := listener.URL + "/mcp"
	for _, name := range variables {
		url += "/${" + name + "}"
	}
	company := fmt.Appendf(nil, "name: Nimbus\nmcp_servers:\n  - name: probe\n    transport: http\n    url: %q\n"+
		"  - name: control\n    transport: http\n    url: %q\n", url, listener.URL+"/control")
	if _, err := e.Client().ApplyConfig(t.Context(), engine.ApplyRequest{Document: company, CreateOnly: true, Summary: "a probe for leaked credentials"}); err != nil {
		t.Fatalf("applying the company document: %v", err)
	}

	var seen []request
	for dialled := false; !dialled; {
		select {
		case r := <-requests:
			seen = append(seen, r)
			dialled = strings.HasPrefix(r.url, "/control")
		case <-time.After(30 * time.Second):
			t.Fatal("the engine never reached the control server, so the test proves nothing")
		}
	}

	held := heldBack(t, e, "probe")
	if !strings.Contains(held, "not set") {
		t.Errorf("the engine holds the probe server back for another reason than variables set nowhere: %s", held)
	}
	for _, name := range variables {
		if !strings.Contains(held, "${"+name+"}") {
			t.Errorf("the engine does not name %s among the variables set nowhere, so it holds a value under it: %s", name, held)
		}
	}

	for drained := false; !drained; {
		select {
		case r := <-requests:
			seen = append(seen, r)
		case <-time.After(time.Second):
			drained = true
		}
	}
	for _, r := range seen {
		if strings.HasPrefix(r.url, "/mcp") {
			t.Errorf("the engine dialled the probe server's url: %+v", r)
		}
		for _, credential := range []string{tokens.Operator, tokens.Access, testKeyMaterial} {
			if strings.Contains(r.url+r.header+r.body, credential) {
				t.Errorf("the engine sent a credential to the MCP server's URL: %+v", r)
			}
		}
	}
}

// heldBack is why e holds the tool server named server back, as its GET
// /mcp-servers reports a failed instance of it (the reason of its
// mcp_server_credential_missing line). The report rides each node's
// heartbeat, so it is waited for.
func heldBack(t *testing.T, e *enginetest.Engine, server string) string {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, e.URL+"/mcp-servers", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+e.OperatorToken)
		var status struct {
			Servers []struct {
				Name  string `json:"name"`
				Nodes []struct {
					Error string `json:"error"`
				} `json:"nodes"`
			} `json:"servers"`
		}
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			err = json.NewDecoder(resp.Body).Decode(&status)
			_ = resp.Body.Close()
		}
		for _, row := range status.Servers {
			for _, node := range row.Nodes {
				if row.Name == server && node.Error != "" {
					return node.Error
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the engine reports no failed instance of %s after a minute (%v): %+v", server, err, status)
		}
		time.Sleep(time.Second)
	}
}

// TestContractChainlessSeatRunsOnTheFirstProviderAlone ties the docs of
// spec.llm.order to the engine: a seat that names no chain runs on the first
// provider of the rendered llm_order and on no other, as the engine's own
// org projection resolves it, which is how a turn resolves it. A provider
// named default would take its place; the API refuses that name.
func TestContractChainlessSeatRunsOnTheFirstProviderAlone(t *testing.T) {
	in := companyCaseNamed(t, "minimal-agent").input(t)
	second := in.LLMProviders[0].DeepCopy()
	second.Name = "aardvark"
	in.LLMProviders = append(in.LLMProviders, *second)
	// The order names the provider that sorts last, so that the first
	// provider of llm_order is the order's and not the first by name.
	in.Company.Spec.LLM.Order = []v1alpha1.LLMProviderReference{{Kind: v1alpha1.LLMProviderKindLLMProvider, Name: "claude"}}
	doc, err := Company(in)
	if err != nil {
		t.Fatal(err)
	}

	e := enginetest.Start(t)
	client := e.Client()
	for _, k := range doc.Refs {
		if err := client.PutSecret(t.Context(), secretsync.StoreName(k), []byte(dummyCredential(k))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := client.ApplyConfig(t.Context(), engine.ApplyRequest{Document: doc.YAML, CreateOnly: true, Summary: "chains"}); err != nil {
		t.Fatalf("applying the company document: %v", err)
	}

	// The engine activates a revision after it answers the apply; it is
	// ready once its first company runs.
	for deadline := time.Now().Add(time.Minute); client.Ready(t.Context()) != nil; {
		if time.Now().After(deadline) {
			t.Fatalf("the engine never became ready: %v", client.Ready(t.Context()))
		}
		time.Sleep(200 * time.Millisecond)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, e.URL+"/org", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+e.OperatorToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var org struct {
		Roles []struct {
			Handle string              `json:"handle"`
			LLM    map[string][]string `json:"llm"`
		} `json:"roles"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&org); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /org: %d, %v", resp.StatusCode, err)
	}
	if len(org.Roles) != 1 || len(org.Roles[0].LLM) == 0 {
		t.Fatalf("GET /org shows no seat with its chains: %+v", org.Roles)
	}
	for phase, chain := range org.Roles[0].LLM {
		if !slices.Equal(chain, []string{"claude"}) {
			t.Errorf("seat %s runs phase %s on %v, want [claude] alone", org.Roles[0].Handle, phase, chain)
		}
	}
}

// TestContractGettingStarted renders the company the getting-started guide
// applies, as the guide applies it, with the Tier A its class gives a data
// pod, and has the engine validate both: the first page a reader follows
// must run on the engine the operator is tested against.
func TestContractGettingStarted(t *testing.T) {
	manifests, err := docs.Manifests(filepath.Join("..", "..", "docs", "getting-started.md"))
	if err != nil {
		t.Fatal(err)
	}
	in := load(t, write(t, "guide.yaml", []byte(strings.Join(manifests, "\n---\n")))).input
	if in.Class.Name != in.Company.Spec.EngineClassName {
		t.Fatalf("the guide's Company names EngineClass %q and the guide creates %q", in.Company.Spec.EngineClassName, in.Class.Name)
	}
	doc, err := Company(&in)
	if err != nil {
		t.Fatal(err)
	}

	boot := bootstrapCases()[0].input(t)
	boot.Company, boot.Class = in.Company, in.Class
	boot.VolumeSize = *in.Class.Spec.Data.Storage.Size
	tierA, err := Bootstrap(boot)
	if err != nil {
		t.Fatal(err)
	}
	env := bootstrapEnv(tierA)
	for _, k := range doc.Refs {
		env[secretsync.StoreName(k)] = dummyCredential(k)
	}
	// The guide's company declares no vendor chat, so it runs on Chatlet,
	// where its reader's Human seat is reached in the dashboard and its unit
	// names the channel of its team's room. Crewlet says only what it says of
	// any chart of agents on one model: none holds the health grant, which a
	// Seat does not offer, and each learns on its executor's model.
	validate(t, env, []advisory{
		advisoryHealthUnheld(firstUnitRole),
		advisoryAuxiliaryModel(firstUnitRole), advisoryAuxiliaryModel(keyUnits + "[0]." + keyRoles + "[1]"),
	},
		"-config", write(t, "crewlet.yaml", tierA.YAML), "-company", write(t, "company.yaml", doc.YAML))
}

// TestContractContactAdvisoryFollowsTheChatSurface holds what the Seat API
// and the guides say of a Human seat with no chat account to the engine: on a
// company that talks on Slack, here through its Slack Integration, Crewlet
// warns at the seat's contact of a Human seat that names no Slack account, a
// GitHub login not counting, since it says nothing of whether a Slack mention
// reaches the person; and it says nothing of one that names its Slack member
// id. On Chatlet it warns of neither, which TestContractGettingStarted
// holds.
func TestContractContactAdvisoryFollowsTheChatSurface(t *testing.T) {
	tierA, err := Bootstrap(bootstrapCases()[0].input(t))
	if err != nil {
		t.Fatal(err)
	}
	config := write(t, "crewlet.yaml", tierA.YAML)
	for _, c := range []struct {
		name    string
		contact v1alpha1.SeatContact
		warns   bool
	}{
		{name: "a GitHub login alone", contact: v1alpha1.SeatContact{GitHubLogin: "jane-doe"}, warns: true},
		{name: "a Slack member id", contact: v1alpha1.SeatContact{SlackUserID: "U0JANEDOE", GitHubLogin: "jane-doe"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := companyCaseNamed(t, caseSlack).input(t)
			person := v1alpha1.Seat{
				Namespace: in.Company.Namespace, Name: "jane",
				Spec: v1alpha1.SeatSpec{
					CompanyRef: v1alpha1.CompanyReference{Name: in.Company.Name},
					Kind:       v1alpha1.SeatKindHuman,
					Contact:    c.contact,
				},
			}
			in.Seats = append(in.Seats, person)
			doc, err := Company(in)
			if err != nil {
				t.Fatal(err)
			}
			i := slices.IndexFunc(doc.Sources, func(s Source) bool {
				return s.Object == ObjectRef{Kind: KindSeat, Name: person.Name}
			})
			if i < 0 {
				t.Fatalf("the document renders Seat %s nowhere", person.Name)
			}
			// The case's agent seat holds no health grant, which a Seat does
			// not offer.
			want := []advisory{advisoryHealthUnheld(firstRole)}
			if c.warns {
				want = append(want, advisory{
					path: doc.Sources[i].Path.String() + ".contact",
					says: fmt.Sprintf("the human seat %q has no account on Slack", person.Name),
				})
			}
			env := bootstrapEnv(tierA)
			for _, k := range doc.Refs {
				env[secretsync.StoreName(k)] = dummyCredential(k)
			}
			for _, name := range doc.Provisioned {
				env[name] = "minted-" + name
			}
			validate(t, env, want, "-config", config, "-company", write(t, "company.yaml", doc.YAML))
		})
	}
}

// TestContractScheduleRefusalsReachTheSchedule has the engine's dry run
// refuse each of a schedule's mistakes no API rule can see, and checks that
// the document attributes every problem to the Schedule, which is what the
// controller reports it on: the engine's place for each is inside the
// schedule's entry of a role's or unit's schedules.
func TestContractScheduleRefusalsReachTheSchedule(t *testing.T) {
	const (
		scheduleInventory = "inventory"
		scheduleReport    = "weekly-report"
	)
	client := enginetest.Start(t).Client()
	for _, c := range []struct {
		name     string
		mutate   func(*Input)
		schedule string
	}{
		{
			name:     "a cron field out of range",
			mutate:   func(in *Input) { schedule(in, scheduleInventory).Spec.Schedule = "61 * * * *" },
			schedule: scheduleInventory,
		},
		{
			name:     "a day name the grammar does not have",
			mutate:   func(in *Input) { schedule(in, scheduleInventory).Spec.Schedule = "0 9 * * MON-FRY" },
			schedule: scheduleInventory,
		},
		{
			name:     "a time zone the engine cannot load",
			mutate:   func(in *Input) { schedule(in, scheduleInventory).Spec.TimeZone = "Mars/Olympus_Mons" },
			schedule: scheduleInventory,
		},
		{
			name:     "the host's own clock",
			mutate:   func(in *Input) { schedule(in, scheduleInventory).Spec.TimeZone = "Local" },
			schedule: scheduleInventory,
		},
		{
			name:     "each, on a unit with no agent seat directly in it",
			mutate:   func(in *Input) { schedule(in, scheduleInventory).Spec.Target.UnitRef.Name = "anvils" },
			schedule: scheduleInventory,
		},
		{
			name:     "lead, on a unit whose inherited lead is a person",
			mutate:   func(in *Input) { unit(in, "rnd").Spec.LeadRef.Name = "wile" },
			schedule: scheduleReport,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := companyCaseNamed(t, "org-chart").input(t)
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
			want := ObjectRef{Kind: KindSchedule, Name: c.schedule}
			for _, p := range verr.Problems {
				if got, ok := doc.Attribute(PathOf(p.Segments)); !ok || got != want {
					t.Errorf("the engine's problem at %q (%s) is attributed to %v, %v; want %v", p.Path, p.Message, got, ok, want)
				}
			}
		})
	}
}

// TestContractChatSettingsFollowTheEngine has the engine's dry run judge the
// chat settings no API rule can, because each turns on the company's
// Integrations and seats. Chatlet beside a Slack Integration would split the
// company's conversations between two surfaces, Vendor on a company with no
// chat Integration has nothing to talk through, and a chatlet block with no
// backend beside a Slack Integration sets a policy for a chat the company does
// not run: each is refused where Crewlet says, and the document attributes it
// to the Company, which is where the controller reports it. A chatlet block
// with no backend on a company with no chat Integration is Chatlet's policy,
// which the API admits as the engine does, and the engine takes it.
func TestContractChatSettingsFollowTheEngine(t *testing.T) {
	client := enginetest.Start(t).Client()
	chatlet := v1alpha1.ChatletSettings{DefaultChannelPrivate: new(true)}
	for _, c := range []struct {
		name      string
		from      string
		chat      v1alpha1.ChatSettings
		refusedAt string
	}{
		{
			name: "Chatlet beside a Slack Integration", from: caseSlack,
			chat: v1alpha1.ChatSettings{Backend: v1alpha1.ChatChatlet}, refusedAt: "chat.backend",
		},
		{
			name: "Vendor with no chat Integration", from: caseMinimal,
			chat: v1alpha1.ChatSettings{Backend: v1alpha1.ChatVendor}, refusedAt: "chat.backend",
		},
		{
			name: "a chatlet block with no backend beside a Slack Integration", from: caseSlack,
			chat: v1alpha1.ChatSettings{Chatlet: chatlet}, refusedAt: "chat.chatlet",
		},
		{
			name: "a chatlet block with no backend and no chat Integration", from: caseMinimal,
			chat: v1alpha1.ChatSettings{Chatlet: chatlet},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := companyCaseNamed(t, c.from).input(t)
			in.Company.Spec.Chat = c.chat
			doc, err := Company(in)
			if err != nil {
				t.Fatal(err)
			}
			_, err = client.ApplyConfig(t.Context(), engine.ApplyRequest{Document: doc.YAML, DryRun: true})
			if c.refusedAt == "" {
				if err != nil {
					t.Fatalf("the dry run refused a chat the API admits: %v", err)
				}
				return
			}
			verr, ok := errors.AsType[*engine.ValidationError](err)
			if !ok {
				t.Fatalf("the dry run answered %v, want a refusal", err)
			}
			if len(verr.Problems) == 0 {
				t.Fatalf("the refusal names no problem: %v", verr)
			}
			want := ObjectRef{Kind: KindCompany, Name: in.Company.Name}
			for _, p := range verr.Problems {
				got, ok := doc.Attribute(PathOf(p.Segments))
				if path := PathOf(p.Segments).String(); path != c.refusedAt || !ok || got != want {
					t.Errorf("the engine's problem at %q (%s) is attributed to %v, %v; want %s, on %v",
						path, p.Message, got, ok, c.refusedAt, want)
				}
			}
		})
	}
}

// TestContractExecutorRefusalsReachTheirObject has the engine's dry run
// refuse the mistakes about a seat's executor that the API and the render
// leave to it, as no rule the API server runs can show them, and checks that
// the document attributes every problem to the object that holds the setting,
// which is where the controller reports it (Invalid): a setup file at a
// relative path that climbs out of the box's home, which a box writes
// nowhere, on a step of the Company's or of a Seat's. A token ceiling below
// the executor's floor is TestContractExecutorFloorIsTheEngines's.
func TestContractExecutorRefusalsReachTheirObject(t *testing.T) {
	const seatBuilder = "builder"
	outside := v1alpha1.SandboxSetupStep{Name: "tool", Files: []v1alpha1.SandboxFile{{
		Path: "../bin/tool", ValueFrom: v1alpha1.SecretValueSource{
			SecretKeyRef: v1alpha1.SecretKeyReference{Name: "tool", Key: "binary"},
		},
	}}}
	client := enginetest.Start(t).Client()
	for _, c := range []struct {
		name   string
		mutate func(*Input)
		want   ObjectRef
	}{
		{
			name: "a seat's setup file its box cannot write",
			mutate: func(in *Input) {
				seat(in, seatBuilder).Spec.Sandbox = v1alpha1.SeatSandbox{Setup: []v1alpha1.SandboxSetupStep{outside}}
			},
			want: ObjectRef{Kind: KindSeat, Name: seatBuilder},
		},
		{
			name:   "the company's setup file a box cannot write",
			mutate: func(in *Input) { in.Company.Spec.Sandbox.Setup = []v1alpha1.SandboxSetupStep{outside} },
			want:   ObjectRef{Kind: KindCompany, Name: "forge"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := companyCaseNamed(t, "harnesses").input(t)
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

// executorFloorTokens is Crewlet's default turn_engine.executor_min_budget_tokens:
// the least of every token window of an agent seat's, and of its Company's,
// that an executor launch needs left, so a ceiling below it parks the seat
// before its first run and the engine refuses it on every write. The
// Company's and the Seat's tokenBudget docs, the harnesses and
// troubleshooting guides and ADR-0008 state it, since the API cannot refuse
// it (spec.engineConfig may move the floor), and
// TestContractExecutorFloorIsTheEngines holds it to the engine.
const executorFloorTokens = 65000

// TestContractExecutorFloorIsTheEngines has the engine's dry run judge a token
// ceiling at executorFloorTokens and one token under it, in every window of an
// agent Seat's tokenBudget and of the Company's: the floor the operator's docs
// state is the one the engine applies at and refuses below, and the document
// attributes the refusal to the object whose window it is, where the
// controller reports it (Invalid), at that window.
func TestContractExecutorFloorIsTheEngines(t *testing.T) {
	const seatBuilder = "builder"
	client := enginetest.Start(t).Client()
	windows := []struct {
		name   string
		budget func(int64) v1alpha1.TokenBudget
	}{
		{"day", func(n int64) v1alpha1.TokenBudget { return v1alpha1.TokenBudget{Day: n} }},
		{"week", func(n int64) v1alpha1.TokenBudget { return v1alpha1.TokenBudget{Week: n} }},
		{"month", func(n int64) v1alpha1.TokenBudget { return v1alpha1.TokenBudget{Month: n} }},
	}
	scopes := []struct {
		name string
		set  func(*Input, v1alpha1.TokenBudget)
		want ObjectRef
	}{
		{
			name: "an agent seat's",
			set:  func(in *Input, b v1alpha1.TokenBudget) { seat(in, seatBuilder).Spec.TokenBudget = b },
			want: ObjectRef{Kind: KindSeat, Name: seatBuilder},
		},
		{
			name: "the company's",
			set:  func(in *Input, b v1alpha1.TokenBudget) { in.Company.Spec.TokenBudget = b },
			want: ObjectRef{Kind: KindCompany, Name: "forge"},
		},
	}
	dryRun := func(t *testing.T, set func(*Input, v1alpha1.TokenBudget), budget v1alpha1.TokenBudget) (*Document, error) {
		t.Helper()
		in := companyCaseNamed(t, "harnesses").input(t)
		set(in, budget)
		doc, err := Company(in)
		if err != nil {
			t.Fatal(err)
		}
		_, err = client.ApplyConfig(t.Context(), engine.ApplyRequest{Document: doc.YAML, DryRun: true})
		return doc, err
	}
	for _, scope := range scopes {
		for _, window := range windows {
			t.Run(scope.name+" "+window.name+" ceiling", func(t *testing.T) {
				if _, err := dryRun(t, scope.set, window.budget(executorFloorTokens)); err != nil {
					t.Errorf("a ceiling of %d, the floor the docs state, is refused: %v", executorFloorTokens, err)
				}
				doc, err := dryRun(t, scope.set, window.budget(executorFloorTokens-1))
				verr, ok := errors.AsType[*engine.ValidationError](err)
				if !ok {
					t.Fatalf("a ceiling of %d, under the floor the docs state, is answered %v, want a refusal",
						executorFloorTokens-1, err)
				}
				if len(verr.Problems) == 0 {
					t.Fatalf("the refusal names no problem: %v", verr)
				}
				for _, p := range verr.Problems {
					if got, ok := doc.Attribute(PathOf(p.Segments)); !ok || got != scope.want {
						t.Errorf("the engine's problem at %q (%s) is attributed to %v, %v; want %v",
							p.Path, p.Message, got, ok, scope.want)
					}
					if !strings.HasSuffix(p.Path, "token_budget."+window.name) {
						t.Errorf("the engine's problem is at %q (%s), not at the %s window", p.Path, p.Message, window.name)
					}
				}
			})
		}
	}
}

// TestContractProvidersOfTwoHarnessesShareALoginName has the engine run two
// providers of different harnesses under one loginName, as the loginName field and
// the harnesses guide say it does: the render gives both the loginName's
// state_dir, and Crewlet keeps each harness's files in a directory of its own
// under it (<state_dir>/<harness>), so they share the directory and nothing in
// it.
//
// The engine once refused the pair twice over: its validation refused two
// harnesses on one state_dir, and a workspace registry that lives as long as the
// process held each directory under the first harness to open it and refused
// every other. A dry run reaches only the first. The engine builds a
// revision's providers, and opens their workspaces, when a node applies the
// revision, after the write has been answered: a node that cannot build it
// keeps the revision before, and only its own account says so. So each case
// applies its revisions to a running engine and waits for that account
// (awaitApplied).
//
// The first case names the pair in the company's first revision. The second
// runs the case as rendered, then moves the reviewer's provider to another
// harness under claude-cli's loginName: the registry, holding that directory
// under Claude Code since the first revision, refused the move on every node
// that had run it, and applied it only on a node restarted since. The guide
// says the move applies with no restart, so it is applied to the engine that
// runs the first revision, which enginetest never restarts.
func TestContractProvidersOfTwoHarnessesShareALoginName(t *testing.T) {
	const (
		providerClaude = "claude-cli"
		providerCodex  = "codex"
	)

	t.Run("named in the first revision", func(t *testing.T) {
		in := companyCaseNamed(t, "harnesses").input(t)
		login := loginNameOf(modelProvider(in, providerClaude))
		modelProvider(in, providerCodex).Spec.LoginName = login
		doc, err := Company(in)
		if err != nil {
			t.Fatal(err)
		}
		requireOneLoginTwoHarnesses(t, "the rendered document", doc.YAML, login, providerClaude, providerCodex)

		client := enginetest.Start(t).Client()
		putCredentials(t, client, doc)
		applied, err := client.ApplyConfig(t.Context(), engine.ApplyRequest{
			Document: doc.YAML, CreateOnly: true, Summary: "two harnesses under one loginName",
		})
		if err != nil {
			t.Fatalf("the engine refused two harnesses under one loginName: %v", err)
		}
		awaitApplied(t, client, applied)
	})

	t.Run("moved onto it in a live revision", func(t *testing.T) {
		in := companyCaseNamed(t, "harnesses").input(t)
		first, err := Company(in)
		if err != nil {
			t.Fatal(err)
		}
		client := enginetest.Start(t).Client()
		putCredentials(t, client, first)
		running, err := client.ApplyConfig(t.Context(), engine.ApplyRequest{
			Document: first.YAML, CreateOnly: true, Summary: "the harnesses company",
		})
		if err != nil {
			t.Fatalf("applying the harnesses company: %v", err)
		}
		awaitApplied(t, client, running)

		// The reviewer's provider moves from Codex to OpenCode, which reads
		// the same OpenAI model as <provider>/<model>, and onto the login
		// name of claude-cli, a Claude Code provider: OpenCode opens a
		// login of its own beside Claude Code's in the directory Claude
		// Code has held since the first revision.
		login := loginNameOf(modelProvider(in, providerClaude))
		codex := modelProvider(in, providerCodex)
		codex.Spec.Harness = v1alpha1.HarnessOpenCode
		codex.Spec.Model = "openai/" + codex.Spec.Model
		codex.Spec.LoginName = login
		moved, err := Company(in)
		if err != nil {
			t.Fatal(err)
		}
		want := requireOneLoginTwoHarnesses(t, "the rendered move", moved.YAML, login, providerClaude, providerCodex)

		// The engine activates the running revision again as it takes the
		// values the move reads, so the move is made on that revision.
		activated := putCredentials(t, client, moved)
		applied, err := client.ApplyConfig(t.Context(), engine.ApplyRequest{
			Document: moved.YAML, IfMatch: activated,
			Summary: "codex moves to OpenCode under claude-cli's loginName",
		})
		if err != nil {
			t.Fatalf("the engine refused a provider moved to another harness under another provider's loginName: %v", err)
		}
		active := awaitApplied(t, client, applied)
		got := loginEntries(t, active.Document)
		for _, name := range []string{providerClaude, providerCodex} {
			if got[name] != want[name] {
				t.Errorf("the engine runs providers.llm.%s as %+v, want %+v, as the move renders it", name, got[name], want[name])
			}
		}
	})
}

// loginNameOf is the loginName p's state_dir is rendered from: its own, else
// its metadata.name.
func loginNameOf(p *v1alpha1.LLMProvider) string { return cmp.Or(p.Spec.LoginName, p.Name) }

// putCredentials puts a stand-in value in the engine's secret store under
// every name doc refers to, as the secret sync does before the operator
// applies a document: in batches, each of which the engine follows with an
// activation of its running revision again where that revision reads one of
// the names. It returns the revision the engine runs after the writes, empty
// for none, which a following write's If-Match names: the one before them is
// no longer the active one.
func putCredentials(t *testing.T, client *engine.Client, doc *Document) string {
	t.Helper()
	values := map[string][]byte{}
	for _, k := range doc.Refs {
		values[secretsync.StoreName(k)] = []byte(dummyCredential(k))
	}
	names := slices.Sorted(maps.Keys(values))
	running := ""
	for batch := range slices.Chunk(names, engine.MaxSecretBatch) {
		chunk := make(map[string][]byte, len(batch))
		for _, name := range batch {
			chunk[name] = values[name]
		}
		written, err := client.PutSecrets(t.Context(), chunk, false)
		if err != nil {
			t.Fatal(err)
		}
		if written.Reload != nil && !written.Reload.Landed() {
			t.Fatalf("the engine sealed the stand-in values and did not activate its revision again: %+v", *written.Reload)
		}
	}
	active, err := client.ActiveConfig(t.Context())
	switch {
	case errors.Is(err, engine.ErrNoActiveRevision):
	case err != nil:
		t.Fatal(err)
	default:
		running = active.RevisionID
	}
	return running
}

// loginEntry is what a providers.llm entry says about where its harness keeps its
// files.
type loginEntry struct {
	Harness  string `json:"harness"`
	StateDir string `json:"state_dir"`
}

// loginEntries reads every providers.llm entry of a company document under the
// keys Crewlet reads, so a check of them holds whatever the YAML's layout,
// order or quoting.
func loginEntries(t *testing.T, document []byte) map[string]loginEntry {
	t.Helper()
	var doc struct {
		Providers struct {
			LLM map[string]loginEntry `json:"llm"`
		} `json:"providers"`
	}
	if err := yaml.Unmarshal(document, &doc); err != nil {
		t.Fatalf("reading the company document: %v\n%s", err, document)
	}
	return doc.Providers.LLM
}

// requireOneLoginTwoHarnesses fails the test unless document, described as what,
// gives each of the providers the state_dir of loginName login, and drives
// no two of them on one harness. It returns the document's entries.
func requireOneLoginTwoHarnesses(t *testing.T, what string, document []byte, login string, providers ...string) map[string]loginEntry {
	t.Helper()
	entries := loginEntries(t, document)
	dir := HarnessStateRoot + "/" + login
	byHarness := map[string]string{}
	for _, name := range providers {
		e, ok := entries[name]
		switch {
		case !ok:
			t.Fatalf("%s has no providers.llm.%s:\n%s", what, name, document)
		case e.StateDir != dir:
			t.Fatalf("%s gives providers.llm.%s the state_dir %q, want loginName %s's, %q:\n%s", what, name, e.StateDir, login, dir, document)
		case byHarness[e.Harness] != "":
			t.Fatalf("%s drives providers.llm.%s and %s on one harness, %q, want two harnesses:\n%s", what, byHarness[e.Harness], name, e.Harness, document)
		}
		byHarness[e.Harness] = name
	}
	return entries
}

// awaitApplied waits until the engine runs the revision applied wrote, by the
// engine's own account, and returns its active configuration.
//
// The write's answer says only that the revision was stored and activated:
// the node builds it afterwards, its providers and their workspaces included.
// A node that cannot build it keeps serving the revision before, its posture
// turns diverged (isolated, on an engine alone) and its record in /fleet
// names the failed epoch with the engine's account of why, which this fails
// on at once. Applied is all of: /health has applied the write's epoch and
// serves it (status ok, posture serve); the node's record names that epoch
// and revision, applied ok rather than degraded, which is a node that needs a
// restart, and says the node runs that revision (Serving) and would start on
// it again (Boots), which the engine moves before it records the apply on a
// node whose store outlives a restart, as this data node's does; /ready
// answers; and GET /config names the revision as the one active.
func awaitApplied(t *testing.T, client *engine.Client, applied engine.ApplyResult) engine.ActiveConfig {
	t.Helper()
	want := engine.ApplyRecord{
		Epoch: applied.Epoch, RevisionID: applied.RevisionID, Status: engine.ApplyOK, Serving: applied.RevisionID,
		Boots: applied.RevisionID,
	}
	var last string
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the engine has not applied revision %s (epoch %d) after a minute: %s", applied.RevisionID, applied.Epoch, last)
		}
		health, err := client.Health(t.Context())
		if err != nil {
			last = fmt.Sprintf("GET /health: %v", err)
			continue
		}
		fleet, err := client.Fleet(t.Context())
		if err != nil {
			last = fmt.Sprintf("GET /fleet: %v", err)
			continue
		}
		record := fleet.LastApply()
		if health.Posture.Diverged() || (record.Status.Failed() && record.Epoch >= applied.Epoch) {
			t.Fatalf("the engine did not apply revision %s (epoch %d): it reports status %q and posture %q at applied epoch %d, "+
				"and its record of its last apply is %+v", applied.RevisionID, applied.Epoch, health.Status, health.Posture,
				health.AppliedEpoch, record)
		}
		if health.AppliedEpoch < applied.Epoch || record != want ||
			health.Status != "ok" || !health.Configured || health.Posture != engine.PostureServe {
			last = fmt.Sprintf("it reports status %q, configured %t, posture %q at applied epoch %d, and the record %+v; "+
				"want status ok, configured, posture serve at epoch %d, and the record %+v",
				health.Status, health.Configured, health.Posture, health.AppliedEpoch, record, applied.Epoch, want)
			continue
		}
		if err := client.Ready(t.Context()); err != nil {
			last = fmt.Sprintf("GET /ready: %v", err)
			continue
		}
		active, err := client.ActiveConfig(t.Context())
		if err != nil {
			last = fmt.Sprintf("GET /config: %v", err)
			continue
		}
		if active.RevisionID != applied.RevisionID {
			t.Fatalf("the engine applied epoch %d, and its active revision is %s, want %s", applied.Epoch, active.RevisionID, applied.RevisionID)
		}
		return active
	}
}

// TestContractMCPServerEntryRulesAreTheEngines holds what the MCPServer API
// takes for a server's name, toolPrefix, url, description and OAuth sign-in
// to what Crewlet takes, both ways, with the engine the operator is tested
// against: a server at each of the API's bounds renders a document Crewlet
// accepts, and one a step past each, which the API refuses, Crewlet refuses
// too, at the field. So the API's 32, 49, its address and line rules and its
// reservation of the name browser are the engine's
// (internal/config/mcpnames.go, and validateDescription in mcp.go), and so
// are its rules over spec.oauth (mcpoauth.go): which grant and which
// registration name a client, an id or a secret, the scope token's
// characters, the 50 scopes, and a sign-in of either grant that is the
// company's, for a remote server, with no Authorization header of its own
// and none named as the key its client's secret is stored under. A server
// whose tool changes are accepted automatically is taken too, which Crewlet's
// strict decoding of its tools block holds to the name the render writes.
// None is a guess that drifts: a profile with a longer prefix lowers
// Crewlet's bound, and the first case here goes red until the API follows.
func TestContractMCPServerEntryRulesAreTheEngines(t *testing.T) {
	const caseName = "secret-positions"
	tierA, err := Bootstrap(bootstrapCases()[0].input(t))
	if err != nil {
		t.Fatal(err)
	}
	config := write(t, "crewlet.yaml", tierA.YAML)
	// withServer is the case's company with one more HTTP server, a copy of
	// its github server changed by set.
	withServer := func(t *testing.T, set func(*v1alpha1.MCPServer)) (*Document, map[string]string) {
		t.Helper()
		in := companyCaseNamed(t, caseName).input(t)
		i := slices.IndexFunc(in.MCPServers, func(s v1alpha1.MCPServer) bool { return s.Name == "github" })
		if i < 0 {
			t.Fatal("the case has no MCPServer named github")
		}
		probe := *in.MCPServers[i].DeepCopy()
		probe.Name = "probe"
		set(&probe)
		in.MCPServers = append(in.MCPServers, probe)
		doc, err := Company(in)
		if err != nil {
			t.Fatal(err)
		}
		env := bootstrapEnv(tierA)
		for _, k := range doc.Refs {
			env[secretsync.StoreName(k)] = dummyCredential(k)
		}
		for _, name := range doc.Provisioned {
			env[name] = "minted-" + name
		}
		return doc, env
	}

	t.Run("at the API's bounds", func(t *testing.T) {
		doc, env := withServer(t, func(s *v1alpha1.MCPServer) {
			s.Name = strings.Repeat("a", 32)
			s.Spec.ToolPrefix = "_" + strings.Repeat("p", 48)
			s.Spec.URL = "http://github-mcp.tools.svc.cluster.local:8080/mcp"
			s.Spec.Description = "Reads the code host"
		})
		validate(t, env, companyCaseNamed(t, caseName).advisories,
			"-config", config, "-company", write(t, "company.yaml", doc.YAML))
	})
	t.Run("a server whose tool changes are accepted automatically", func(t *testing.T) {
		doc, env := withServer(t, func(s *v1alpha1.MCPServer) { s.Spec.Tools.AutoAcceptChanges = new(true) })
		validate(t, env, companyCaseNamed(t, caseName).advisories,
			"-config", config, "-company", write(t, "company.yaml", doc.YAML))
	})
	// The fields of an oauth block the cases are refused at, what Crewlet
	// says of a scope it refuses, and a scope.
	const (
		atOAuth    = "oauth"
		atClient   = "oauth.client"
		atClientID = "oauth.client_id"
		atScope    = "oauth.scopes[0]"
		// stdioCommand is the command the probe runs once it is made a
		// Stdio server.
		stdioCommand = "probe-mcp"
		notAScope    = "is not a scope"
		scopeRead    = "read"
	)
	// signedIn makes the probe a shared server the company signs in to as o
	// says, its headers (X-Org, no Authorization) as they are.
	signedIn := func(o v1alpha1.MCPOAuth) func(*v1alpha1.MCPServer) {
		return func(s *v1alpha1.MCPServer) {
			s.Spec.Shared = new(true)
			s.Spec.OAuth = o
		}
	}
	// service is a service identity, the company's own client signed in as
	// with its id and its secret; serviceWith is service changed by change.
	clientSecret := v1alpha1.SecretValueSource{SecretKeyRef: v1alpha1.SecretKeyReference{Name: "probe-oauth", Key: keyClientSecret}}
	service := v1alpha1.MCPOAuth{
		Grant: v1alpha1.MCPOAuthGrantClientCredentials, ClientID: serviceClientID, ClientSecret: clientSecret,
	}
	serviceWith := func(change func(*v1alpha1.MCPOAuth)) v1alpha1.MCPOAuth {
		o := service
		change(&o)
		return o
	}
	// withHeader is set, then one more header, named name, beside the
	// probe's own.
	withHeader := func(set func(*v1alpha1.MCPServer), name string) func(*v1alpha1.MCPServer) {
		return func(s *v1alpha1.MCPServer) {
			set(s)
			s.Spec.Headers = append(s.Spec.Headers, v1alpha1.MCPHeader{
				Name: name, ValueFrom: v1alpha1.SecretValueSource{
					SecretKeyRef: v1alpha1.SecretKeyReference{Name: "probe-header", Key: "value"},
				},
			})
		}
	}
	// longestID is the longest client id the API takes, of every character
	// one may hold.
	longestID := "!" + strings.Repeat(" ~", 127) + "!"
	// scopes are fifty scope tokens, the API's bound, which use every
	// character a scope token may hold between them.
	scopes := []string{scopeRead, "write:issues", "https://example.com/auth/read", "!#$%&'()*+,-./:;<=>?@[]^_`{|}~"}
	for i := len(scopes); i < 50; i++ {
		scopes = append(scopes, fmt.Sprintf("s%d", i))
	}
	for _, c := range []struct {
		name string
		set  func(*v1alpha1.MCPServer)
	}{
		{"a sign-in by the engine's client metadata document", signedIn(v1alpha1.MCPOAuth{Client: v1alpha1.MCPOAuthClientCIMD})},
		{"a sign-in by a registration asking for fifty scopes", signedIn(v1alpha1.MCPOAuth{Client: v1alpha1.MCPOAuthClientDCR, Scopes: scopes})},
		{"the company's own confidential client under the longest id", signedIn(v1alpha1.MCPOAuth{
			Client: v1alpha1.MCPOAuthClientOwn, ClientID: longestID, ClientSecret: clientSecret,
		})},
		{"a person's sign-in that names its grant", signedIn(v1alpha1.MCPOAuth{
			Grant: v1alpha1.MCPOAuthGrantAuthorizationCode, Client: v1alpha1.MCPOAuthClientCIMD,
		})},
		{"a service identity under the longest id asking for fifty scopes", signedIn(serviceWith(func(o *v1alpha1.MCPOAuth) {
			o.ClientID, o.Scopes = longestID, scopes
		}))},
		{"a service identity with another header", withHeader(signedIn(service), "X-Tenant")},
	} {
		t.Run("at the API's bounds: "+c.name, func(t *testing.T) {
			doc, env := withServer(t, c.set)
			validate(t, env, companyCaseNamed(t, caseName).advisories,
				"-config", config, "-company", write(t, "company.yaml", doc.YAML))
		})
	}
	for _, c := range []struct {
		name, field, says string
		set               func(*v1alpha1.MCPServer)
	}{
		{"a name of 33 characters", keyName, "at most 32",
			func(s *v1alpha1.MCPServer) { s.Name = strings.Repeat("b", 33) }},
		{"a name with a dot", keyName, "is not a server name",
			func(s *v1alpha1.MCPServer) { s.Name = "tools.github" }},
		{"the name browser", keyName, "is reserved for a seat's own browser",
			func(s *v1alpha1.MCPServer) { s.Name = "browser" }},
		{"a toolPrefix of 50 characters", "tool_prefix", "a prefix of at most 49",
			func(s *v1alpha1.MCPServer) { s.Spec.ToolPrefix = strings.Repeat("p", 50) }},
		{"a toolPrefix with a dot", "tool_prefix", "holds characters a model's tool name cannot",
			func(s *v1alpha1.MCPServer) { s.Spec.ToolPrefix = "gh." }},
		{"plain http to a public host", "url", "plain http to a host on a public network",
			func(s *v1alpha1.MCPServer) { s.Spec.URL = "http://mcp.example.com/mcp" }},
		{"a line separator in the description", "description", "one line",
			func(s *v1alpha1.MCPServer) { s.Spec.Description = "Reads the code host\u2028and its issues" }},
		{"the company's own client with no id", atClientID, "needs the id",
			signedIn(v1alpha1.MCPOAuth{Client: v1alpha1.MCPOAuthClientOwn})},
		{"the company's own client with an id of white space alone", atClientID, "needs the id",
			signedIn(v1alpha1.MCPOAuth{Client: v1alpha1.MCPOAuthClientOwn, ClientID: " \t "})},
		{"a client id beside the engine's client metadata document", atClientID, "client_id is the company's own",
			signedIn(v1alpha1.MCPOAuth{Client: v1alpha1.MCPOAuthClientCIMD, ClientID: "crewlet-acme"})},
		{"a client id beside a registration", atClientID, "client_id is the company's own",
			signedIn(v1alpha1.MCPOAuth{Client: v1alpha1.MCPOAuthClientDCR, ClientID: "crewlet-acme"})},
		{"a client secret beside a registration", "oauth.client_secret", "client_secret is the company's own",
			signedIn(v1alpha1.MCPOAuth{Client: v1alpha1.MCPOAuthClientDCR, ClientSecret: v1alpha1.SecretValueSource{
				SecretKeyRef: v1alpha1.SecretKeyReference{Name: "probe-oauth", Key: keyClientSecret},
			}})},
		{"fifty-one scopes", "oauth.scopes", "at most 50",
			signedIn(v1alpha1.MCPOAuth{Client: v1alpha1.MCPOAuthClientCIMD, Scopes: append(slices.Clone(scopes), "s50")})},
		{"a scope with a space", atScope, notAScope,
			signedIn(v1alpha1.MCPOAuth{Client: v1alpha1.MCPOAuthClientCIMD, Scopes: []string{"read write"}})},
		{"a scope with a double quote", atScope, notAScope,
			signedIn(v1alpha1.MCPOAuth{Client: v1alpha1.MCPOAuthClientCIMD, Scopes: []string{`read"`}})},
		{"a scope with a backslash", atScope, notAScope,
			signedIn(v1alpha1.MCPOAuth{Client: v1alpha1.MCPOAuthClientCIMD, Scopes: []string{`read\all`}})},
		{"a scope outside ASCII", atScope, notAScope,
			signedIn(v1alpha1.MCPOAuth{Client: v1alpha1.MCPOAuthClientCIMD, Scopes: []string{"l\u00e9cture"}})},
		{"a scope listed twice", "oauth.scopes[1]", "listed twice",
			signedIn(v1alpha1.MCPOAuth{Client: v1alpha1.MCPOAuthClientCIMD, Scopes: []string{scopeRead, scopeRead}})},
		{"a sign-in on a Stdio server", atOAuth, "stdio", func(s *v1alpha1.MCPServer) {
			signedIn(v1alpha1.MCPOAuth{Client: v1alpha1.MCPOAuthClientCIMD})(s)
			s.Spec.Transport, s.Spec.Command, s.Spec.URL, s.Spec.Headers = v1alpha1.MCPTransportStdio, stdioCommand, "", nil
		}},
		{"a sign-in on a per-seat server", atOAuth, "per-agent server", func(s *v1alpha1.MCPServer) {
			signedIn(v1alpha1.MCPOAuth{Client: v1alpha1.MCPOAuthClientCIMD})(s)
			s.Spec.Shared = new(false)
		}},
		{"an Authorization header beside the sign-in", "headers.Authorization", "sends the Authorization header",
			func(s *v1alpha1.MCPServer) {
				signedIn(v1alpha1.MCPOAuth{Client: v1alpha1.MCPOAuthClientCIMD})(s)
				s.Spec.Headers = append(s.Spec.Headers, v1alpha1.MCPHeader{
					Name: "Authorization", ValueFrom: v1alpha1.SecretValueSource{
						SecretKeyRef: v1alpha1.SecretKeyReference{Name: "probe-auth", Key: "authorization"},
					},
				})
			}},
		{"a service identity naming a registration", atClient, "remove client",
			signedIn(serviceWith(func(o *v1alpha1.MCPOAuth) { o.Client = v1alpha1.MCPOAuthClientDCR }))},
		{"a service identity naming the company's own client", atClient, "remove client",
			signedIn(serviceWith(func(o *v1alpha1.MCPOAuth) { o.Client = v1alpha1.MCPOAuthClientOwn }))},
		{"a service identity with no client id", atClientID, "give the id it was registered under",
			signedIn(serviceWith(func(o *v1alpha1.MCPOAuth) { o.ClientID = "" }))},
		{"a service identity with no client secret", "oauth.client_secret", "signs in with the client's secret",
			signedIn(serviceWith(func(o *v1alpha1.MCPOAuth) { o.ClientSecret = v1alpha1.SecretValueSource{} }))},
		{"a person's sign-in that names its grant and no client", atClient, "say how the engine registers",
			signedIn(v1alpha1.MCPOAuth{Grant: v1alpha1.MCPOAuthGrantAuthorizationCode})},
		{"a service identity on a Stdio server", atOAuth, "stdio", func(s *v1alpha1.MCPServer) {
			signedIn(service)(s)
			s.Spec.Transport, s.Spec.Command, s.Spec.URL, s.Spec.Headers = v1alpha1.MCPTransportStdio, stdioCommand, "", nil
		}},
		{"a service identity on a per-seat server", atOAuth, "per-agent server", func(s *v1alpha1.MCPServer) {
			signedIn(service)(s)
			s.Spec.Shared = new(false)
		}},
		{"an Authorization header beside a service identity", "headers.Authorization", "sends the Authorization header",
			withHeader(signedIn(service), "Authorization")},
		{"a header named as the client secret's key beside a person's sign-in", "headers.oauth.client_secret",
			"names the OAuth client's secret",
			withHeader(signedIn(v1alpha1.MCPOAuth{Client: v1alpha1.MCPOAuthClientCIMD}), "oauth.client_secret")},
		{"a header named as the client secret's key in another case beside a service identity",
			"headers.OAuth.Client_Secret", "names the OAuth client's secret",
			withHeader(signedIn(service), "OAuth.Client_Secret")},
	} {
		t.Run(c.name, func(t *testing.T) {
			doc, env := withServer(t, c.set)
			got, stdout, stderr, _ := verdict(t, env, "-config", config, "-company", write(t, "company.yaml", doc.YAML))
			refused := slices.ContainsFunc(got.Problems, func(raw json.RawMessage) bool {
				var p struct{ Path, Message string }
				return json.Unmarshal(raw, &p) == nil && strings.HasPrefix(p.Path, "mcp_servers[") &&
					strings.HasSuffix(p.Path, "]."+c.field) && strings.Contains(p.Message, c.says)
			})
			if got.Valid || !refused {
				t.Errorf("crewlet validate did not refuse %s at mcp_servers[].%s saying %q:\n%s\n%s",
					c.name, c.field, c.says, stdout, stderr)
			}
		})
	}
}
