package render

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/yaml"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/secretsync"
)

// caseBoxPods is the company case whose class has its engines start their
// boxes as pods. It is not one of companyCases: the engine the other
// contract tests run may not have the kubernetes cell, so
// TestContractKubernetesCell alone hands it to the engine.
const caseBoxPods = "box-pods"

// sandboxOf is the document's providers.sandbox.
func sandboxOf(t *testing.T, doc *Document) map[string]any {
	t.Helper()
	var tree struct {
		Providers struct {
			Sandbox map[string]any `json:"sandbox"`
		} `json:"providers"`
	}
	if err := yaml.Unmarshal(doc.YAML, &tree); err != nil {
		t.Fatal(err)
	}
	return tree.Providers.Sandbox
}

// TestBoxPodsPlaceEveryRunInTheKubernetesCell holds the document of a
// company whose class sets boxPods to placing every run in the kubernetes
// cell: the cell as the default, the Company's own namespace, the class's
// pod shape, a size in the units the engine reads with memory rounded down,
// and no local block, so no run can land on the engine pod. The executor
// statement says where the box runs, and a class without boxPods keeps the
// direct cell.
//
// Mutation: keep the local block beside the kubernetes one, or round a
// box's memory up, and the document differs.
func TestBoxPodsPlaceEveryRunInTheKubernetesCell(t *testing.T) {
	in := companyCase{name: caseBoxPods}.input(t)
	doc, err := Company(in)
	if err != nil {
		t.Fatalf("the render refuses the document: %v", err)
	}
	golden(t, filepath.Join("testdata", "company", caseBoxPods+".yaml"), doc.YAML)

	var want map[string]any
	if err := yaml.Unmarshal([]byte(`
default_run_in: kubernetes
kubernetes:
  namespace: `+testNamespace+`
  image: registry.example.com/crewlet-box@sha256:3f1c9e2a4b5d6c7e8f9a0b1c2d3e4f5a6b7c8d9e0f1a2b3c4d5e6f7a8b9c0d1e
  runtime_class: gvisor
  node_selector: {example.com/pool: boxes}
  tolerations:
  - {key: example.com/boxes, operator: Equal, value: "true", effect: NoSchedule}
  - {operator: Exists, effect: NoExecute}
  default_size: {cpu_millicores: 500, memory_mib: 1525}
  ceiling: {cpu_millicores: 2000, memory_mib: 4096}
  max_run_seconds: 7200
`), &want); err != nil {
		t.Fatal(err)
	}
	if got := sandboxOf(t, doc); !reflect.DeepEqual(got, want) {
		t.Errorf("the document's providers.sandbox is %v, want %v", got, want)
	}

	for seat, e := range ExecutorOf(in) {
		const says = "in a box pod the engine starts in Company solo's namespace " + testNamespace
		if !strings.Contains(e.Message, says) {
			t.Errorf("the executor statement on %s does not say %q: %s", seat, says, e.Message)
		}
	}

	in.Class.Spec.BoxPods = v1alpha1.BoxPodsSettings{}
	doc, err = Company(in)
	if err != nil {
		t.Fatal(err)
	}
	if got := sandboxOf(t, doc); got["default_run_in"] != sandboxDirect || got["kubernetes"] != nil || got["local"] == nil {
		t.Errorf("a class without boxPods places runs as %v, not on the engine pod alone", got)
	}
}

// TestContractKubernetesCell hands the box pods case's document to the real
// engine, which must take it with no problem and only the advisories every
// agent seat draws: the kubernetes block in its shape, and every run placed
// in the cell. The engine every other contract test runs gains the cell with
// the engine change this one follows; until then this test is the one that
// fails. A seat with a browser, or with its browser off, is taken in the
// cell, with Chromium's sandbox waived or not, and a class's waiver is taken
// while no seat has a browser, or the only one is on a fleet with no member
// and launches no box, since the render leaves it out; the engine refuses a
// browser seat outside box pods and on a provider that denies the web, at the
// seat.
//
// Mutation: write chromium_sandbox whatever the seats, or beside a browser
// seat on a fleet with no member, and a case with no browser seat's box is
// refused.
func TestContractKubernetesCell(t *testing.T) {
	// The engine's own configuration does not depend on where its boxes
	// run, so the data pod's is the one every company contract test uses.
	tierA, err := Bootstrap(bootstrapCases()[0].input(t))
	if err != nil {
		t.Fatal(err)
	}
	run := func(t *testing.T, mutate func(*Input)) (*Document, map[string]string, []string) {
		t.Helper()
		in := companyCase{name: caseBoxPods}.input(t)
		mutate(in)
		doc, err := Company(in)
		if err != nil {
			t.Fatal(err)
		}
		env := bootstrapEnv(tierA)
		for _, k := range doc.Refs {
			env[secretsync.StoreName(k)] = dummyCredential(k)
		}
		return doc, env, []string{
			"-config", write(t, "crewlet.yaml", tierA.YAML), "-company", write(t, "company.yaml", doc.YAML),
		}
	}
	usual := []advisory{advisoryNoHumanSeat, advisoryHealthUnheld(firstRole)}
	accepted := func(t *testing.T, expect []advisory, mutate func(*Input)) *Document {
		t.Helper()
		doc, env, args := run(t, mutate)
		validate(t, env, expect, args...)
		return doc
	}
	unwaived := func(t *testing.T, doc *Document) {
		t.Helper()
		if got, written := kubernetesOf(t, doc)[keyChromiumSandbox]; written {
			t.Errorf("a waiver no browser seat's box reads is written as %v, which the engine refuses", got)
		}
	}

	t.Run("box pods", func(t *testing.T) { accepted(t, usual, func(*Input) {}) })
	t.Run("kept homes", func(t *testing.T) { accepted(t, usual, withKeptHomes("20Gi")) })
	t.Run("a browser seat", func(t *testing.T) { accepted(t, usual, withBrowserSeat) })
	t.Run("a seat with its browser off", func(t *testing.T) {
		accepted(t, usual, func(in *Input) { in.Seats[0].Spec.Sandbox.Browser = new(false) })
	})
	t.Run("a browser seat with Chromium's sandbox waived", func(t *testing.T) {
		doc := accepted(t, usual, func(in *Input) {
			withBrowserSeat(in)
			in.Class.Spec.BoxPods.ChromiumSandbox = v1alpha1.BoxChromiumSandboxWaived
		})
		if got := kubernetesOf(t, doc)[keyChromiumSandbox]; got != chromiumSandboxWaived {
			t.Errorf("the waiver is written as %v", got)
		}
	})
	t.Run("a waiver with no browser seat", func(t *testing.T) {
		unwaived(t, accepted(t, usual, func(in *Input) {
			in.Class.Spec.BoxPods.ChromiumSandbox = v1alpha1.BoxChromiumSandboxWaived
		}))
	})
	t.Run("a waiver beside a browser seat on a fleet with no member", func(t *testing.T) {
		unwaived(t, accepted(t, []advisory{advisoryNoHumanSeat, advisoryHealthUnheld(firstRole), advisoryEmptyFleet(firstRole + ".llm")},
			func(in *Input) {
				withBrowserSeat(in)
				onEmptyFleet(in)
				in.Class.Spec.BoxPods.ChromiumSandbox = v1alpha1.BoxChromiumSandboxWaived
			}))
	})

	for name, c := range map[string]struct {
		mutate func(*Input)
		says   string
	}{
		"a browser seat outside box pods": {
			mutate: func(in *Input) {
				withBrowserSeat(in)
				in.Class.Spec.BoxPods = v1alpha1.BoxPodsSettings{}
			},
			says: "a seat's browser runs only in a container or kubernetes box",
		},
		"a browser seat on a provider that denies the web": {
			mutate: func(in *Input) {
				withBrowserSeat(in)
				for i := range in.LLMProviders {
					in.LLMProviders[i].Spec.WebTools = v1alpha1.HarnessWebToolsDenied
				}
			},
			says: "denies its harness the web",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, env, args := run(t, c.mutate)
			got, stdout, _, _ := verdict(t, env, args...)
			if got.Valid || !strings.Contains(stdout, firstRole+".sandbox.browser") || !strings.Contains(stdout, c.says) {
				t.Errorf("the engine does not refuse the seat's browser saying %q:\n%s", c.says, stdout)
			}
		})
	}
}

// TestDiffContractKubernetesCell is TestDiffContract for the box pods case,
// which companyCases leaves out, with a seat's browser on and Chromium's
// sandbox waived, and with a seat's browser off: the engine's encoding of
// neither may read as drift.
func TestDiffContractKubernetesCell(t *testing.T) {
	for name, mutate := range map[string]func(*Input){
		"box pods":   func(*Input) {},
		"kept homes": withKeptHomes(""),
		"a browser seat with Chromium's sandbox waived": func(in *Input) {
			withBrowserSeat(in)
			in.Class.Spec.BoxPods.ChromiumSandbox = v1alpha1.BoxChromiumSandboxWaived
		},
		"a seat with its browser off": func(in *Input) { in.Seats[0].Spec.Sandbox.Browser = new(false) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			in := companyCase{name: caseBoxPods}.input(t)
			mutate(in)
			roundTrips(t, in)
		})
	}
}

// keyChromiumSandbox is Crewlet's providers.sandbox.kubernetes.chromium_sandbox.
const keyChromiumSandbox = "chromium_sandbox"

// Crewlet's providers.sandbox.kubernetes.storage_class and home_bytes, and the
// homes' StorageClass of the cases.
const (
	keyStorageClass = "storage_class"
	keyHomeBytes    = "home_bytes"
	homesClass      = "encrypted-homes"
)

// withKeptHomes gives the box pods case's class homes of size, the default
// where it is empty, on a StorageClass the operator found fit.
func withKeptHomes(size string) func(*Input) {
	return func(in *Input) {
		homes := v1alpha1.BoxHomes{StorageClassName: homesClass}
		if size != "" {
			homes.Size = new(resource.MustParse(size))
		}
		in.Class.Spec.BoxPods.Homes = homes
		in.KeepsHomes = true
	}
}

// TestKeptHomesAreNamedOnlyOnceTheirClassFits: the document names the homes'
// StorageClass and each claim's size in bytes, 10Gi where the class gives
// none, only while the operator found the class fit, and the box shape names
// them to the policy only then too; a class without homes names neither.
//
// Mutation: name the class before it is found fit, or give the size in
// anything but whole bytes, and this fails.
func TestKeptHomesAreNamedOnlyOnceTheirClassFits(t *testing.T) {
	for _, tc := range []struct {
		name      string
		mutate    func(*Input)
		class     any
		bytes     any
		shapeSize string
	}{
		{name: "homes of the default size", mutate: withKeptHomes(""), class: homesClass, bytes: float64(10 << 30),
			shapeSize: "10737418240"},
		{name: "homes of a size", mutate: withKeptHomes("1536Mi"), class: homesClass, bytes: float64(1536 << 20),
			shapeSize: "1610612736"},
		{name: "homes on a class not found fit", mutate: func(in *Input) {
			withKeptHomes("")(in)
			in.KeepsHomes = false
		}},
		{name: "no homes", mutate: func(in *Input) { in.KeepsHomes = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := companyCase{name: caseBoxPods}.input(t)
			tc.mutate(in)
			doc, err := Company(in)
			if err != nil {
				t.Fatal(err)
			}
			k := kubernetesOf(t, doc)
			if k[keyStorageClass] != tc.class || k[keyHomeBytes] != tc.bytes {
				t.Errorf("the document's homes are %s %v and %s %v, want %v and %v", keyStorageClass, k[keyStorageClass],
					keyHomeBytes, k[keyHomeBytes], tc.class, tc.bytes)
			}
			shape := BoxShape(in.Class, "orbit-engine", in.KeepsHomes)
			wantClass, _ := tc.class.(string)
			if shape[BoxShapeHomeClass] != wantClass || shape[BoxShapeHomeSize] != tc.shapeSize {
				t.Errorf("the box shape's homes are %q of %q, want %q of %q", shape[BoxShapeHomeClass],
					shape[BoxShapeHomeSize], wantClass, tc.shapeSize)
			}
		})
	}
}

// withBrowserSeat gives the box pods case's agent seat a browser.
func withBrowserSeat(in *Input) {
	in.Seats[0].Spec.Sandbox.Browser = new(true)
}

// fleetEmpty is a fleet with no member.
const fleetEmpty = "empty"

// onEmptyFleet puts the box pods case's agent seat on a fleet with no member,
// for which Crewlet starts no box until one joins.
func onEmptyFleet(in *Input) {
	in.Company.Spec.LLM.Fleets = append(in.Company.Spec.LLM.Fleets, v1alpha1.LLMFleet{Name: fleetEmpty})
	in.Seats[0].Spec.LLM.Default = fleetChain(fleetEmpty)
}

// kubernetesOf is the document's providers.sandbox.kubernetes.
func kubernetesOf(t *testing.T, doc *Document) map[string]any {
	t.Helper()
	k, _ := sandboxOf(t, doc)["kubernetes"].(map[string]any)
	return k
}

// TestABrowserSeatIsRenderedAndAWaiverOnlyWhereOneRuns holds a Seat's browser
// to role.sandbox.browser, and a class's Chromium sandbox waiver to the
// kubernetes block of a company with a browser seat that launches a box:
// Crewlet refuses a chromium_sandbox no browser seat's box reads. Required,
// the default, is never written.
//
// Mutation: write the waiver without a browser seat, without a provider or
// beside a seat on a fleet with no member, write Required, or drop the seat's
// browser, and this fails.
func TestABrowserSeatIsRenderedAndAWaiverOnlyWhereOneRuns(t *testing.T) {
	roleBrowser := func(t *testing.T, doc *Document) any {
		t.Helper()
		var tree struct {
			Roles []struct {
				Sandbox map[string]any `json:"sandbox"`
			} `json:"roles"`
		}
		if err := yaml.Unmarshal(doc.YAML, &tree); err != nil {
			t.Fatal(err)
		}
		return tree.Roles[0].Sandbox["browser"]
	}
	for _, c := range []struct {
		name    string
		mutate  func(*Input)
		browser any
		waiver  any
	}{
		{name: "a waiver with no browser seat", mutate: func(in *Input) {
			in.Class.Spec.BoxPods.ChromiumSandbox = v1alpha1.BoxChromiumSandboxWaived
		}},
		{name: "a browser seat", mutate: withBrowserSeat, browser: true},
		{name: "a browser seat with the sandbox required", mutate: func(in *Input) {
			withBrowserSeat(in)
			in.Class.Spec.BoxPods.ChromiumSandbox = v1alpha1.BoxChromiumSandboxRequired
		}, browser: true},
		{name: "a browser seat with the sandbox waived", mutate: func(in *Input) {
			withBrowserSeat(in)
			in.Class.Spec.BoxPods.ChromiumSandbox = v1alpha1.BoxChromiumSandboxWaived
		}, browser: true, waiver: chromiumSandboxWaived},
		{name: "a browser seat with the sandbox waived and no provider", mutate: func(in *Input) {
			withBrowserSeat(in)
			in.Class.Spec.BoxPods.ChromiumSandbox = v1alpha1.BoxChromiumSandboxWaived
			in.LLMProviders = nil
		}, browser: true},
		{name: "a browser seat on a fleet with no member with the sandbox waived", mutate: func(in *Input) {
			withBrowserSeat(in)
			onEmptyFleet(in)
			in.Class.Spec.BoxPods.ChromiumSandbox = v1alpha1.BoxChromiumSandboxWaived
		}, browser: true},
		{name: "a seat with its browser off", mutate: func(in *Input) {
			in.Seats[0].Spec.Sandbox.Browser = new(false)
			in.Class.Spec.BoxPods.ChromiumSandbox = v1alpha1.BoxChromiumSandboxWaived
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := companyCase{name: caseBoxPods}.input(t)
			c.mutate(in)
			doc, err := Company(in)
			if err != nil {
				t.Fatal(err)
			}
			if got := roleBrowser(t, doc); got != c.browser {
				t.Errorf("the seat's role.sandbox.browser is %v, want %v", got, c.browser)
			}
			if got := kubernetesOf(t, doc)[keyChromiumSandbox]; got != c.waiver {
				t.Errorf("kubernetes.chromium_sandbox is %v, want %v", got, c.waiver)
			}
		})
	}
}

// TestABrowserSeatIsFoundInAnyUnit finds a browser seat that launches a box
// among the company's roles and in a unit's roles at any depth, and none
// where no seat has one or where the only one launches none.
//
// Mutation: look at the company's roles alone, or at a unit's own roles
// alone, or count a seat that launches no box, and this fails.
func TestABrowserSeatIsFoundInAnyUnit(t *testing.T) {
	browser := roleDoc{Name: "browses", Sandbox: &roleSandboxDoc{Browser: true}}
	waiting := roleDoc{Name: "waits", Sandbox: &roleSandboxDoc{Browser: true}, LLM: phaseLLMDoc{Default: []string{"waits"}}}
	plain := roleDoc{Name: "browses-not", Sandbox: &roleSandboxDoc{}}
	launches := func(chain []string) bool { return !slices.Equal(chain, waiting.LLM.Default) }
	for _, c := range []struct {
		name  string
		roles []roleDoc
		units []unitDoc
		want  bool
	}{
		{name: "no seat has one", roles: []roleDoc{plain, {Name: "bare"}}, units: []unitDoc{{Roles: []roleDoc{plain}}}},
		{name: "a company's seat", roles: []roleDoc{plain, browser}, want: true},
		{name: "a unit's seat", units: []unitDoc{{Roles: []roleDoc{browser}}}, want: true},
		{name: "a nested unit's seat", units: []unitDoc{{Children: []unitDoc{{Roles: []roleDoc{browser}}}}}, want: true},
		{name: "a seat that launches no box", roles: []roleDoc{waiting}, units: []unitDoc{{Children: []unitDoc{{Roles: []roleDoc{waiting}}}}}},
	} {
		if got := hasBrowserSeat(c.roles, c.units, launches); got != c.want {
			t.Errorf("%s: hasBrowserSeat is %v, want %v", c.name, got, c.want)
		}
	}
}

// TestASeatOnAFleetWithNoMemberLaunchesNoBox holds that Crewlet starts a box
// for a seat on providers, or on a fleet with a member that is a providers.llm
// entry, and none for a seat on a fleet with no such member, which waits for
// one to join.
//
// Mutation: count every chain, or every fleet, as launching, and this fails.
func TestASeatOnAFleetWithNoMemberLaunchesNoBox(t *testing.T) {
	const provider, staffed, stale = "claude", "staffed", "stale"
	p := providersDoc{
		LLM: map[string]llmProviderDoc{provider: {}},
		LLMFleets: map[string]llmFleetDoc{
			fleetEmpty: {}, staffed: {Members: []string{provider}}, stale: {Members: []string{"gone"}},
		},
	}
	for _, c := range []struct {
		name  string
		chain []string
		want  bool
	}{
		{name: "no chain of its own", want: true},
		{name: "a provider", chain: []string{provider}, want: true},
		{name: "a fleet with a member", chain: []string{fleetRefPrefix + staffed}, want: true},
		{name: "a fleet with no member", chain: []string{fleetRefPrefix + fleetEmpty}},
		{name: "a fleet whose members are no providers", chain: []string{fleetRefPrefix + stale}},
		{name: "a fleet the document leaves to Crewlet", chain: []string{fleetRefPrefix + v1alpha1.DefaultLLMFleet}},
	} {
		if got := p.launchesBox(c.chain); got != c.want {
			t.Errorf("%s: launchesBox is %v, want %v", c.name, got, c.want)
		}
	}
}
