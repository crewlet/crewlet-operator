package render

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// caseSettings is the bootstrap and the seat pod case of a class that gives
// every engine setting it may.
const caseSettings = "settings"

// testSettings are every setting spec.engine.settings may give, each with a
// value the engine takes, in no order of their own.
var testSettings = []v1alpha1.EngineSetting{
	setting("logging.level", `"debug"`),
	setting("api.auth.audit.changes", `"8760h"`),
	setting("api.auth.audit.sessions", `"2160h"`),
	setting("api.auth.limits.issuer_second_factor", `"everyone"`),
	setting("artifacts.limits.artifacts", `1000`),
	setting("artifacts.limits.company_bytes", `2147483648`),
	setting("artifacts.limits.data_bytes", `1073741824`),
	setting("artifacts.limits.data_store_bytes", `67108864`),
	setting("artifacts.limits.pending_bytes", `134217728`),
	setting("artifacts.render.browser_url", `"http://chromium.tools.svc:9222"`),
	setting("store.busy_timeout_seconds", `7.5`),
	setting("store.max_open_conns", `16`),
	setting("store.objects.nats_max_bytes", `4294967296`),
	setting("stream.debug", `true`),
	setting("stream.tracker_retention.snapshot_interval", `"2h"`),
	setting("stream.tracker_retention.rejoin_window", `"1h"`),
	setting("stream.tracker_retention.min_age", `"240h"`),
	setting("stream.tracker_retention.backup_max_age", `"48h"`),
	setting("stream.tracker_retention.backup_floor", `"operator"`),
}

// setting is the engine setting of that name, with a value in JSON.
func setting(name, value string) v1alpha1.EngineSetting {
	return v1alpha1.EngineSetting{
		Name: v1alpha1.EngineSettingName(name), Value: &v1alpha1.EngineConfigValue{Raw: []byte(value)},
	}
}

// settingNames are the names the EngineClass CRD admits in
// spec.engine.settings, sorted.
func settingNames(t *testing.T) []string {
	t.Helper()
	field := crdField(crdSchemas(t), "EngineClass.spec.engine.settings[].name")
	if field == nil || len(field.Enum) == 0 {
		t.Fatal("the EngineClass CRD names no engine setting")
	}
	names := make([]string, len(field.Enum))
	for i, raw := range field.Enum {
		if err := json.Unmarshal(raw.Raw, &names[i]); err != nil {
			t.Fatal(err)
		}
	}
	slices.Sort(names)
	return names
}

// The two kinds of crewlet.yaml everyFile renders, which its keys start with.
const (
	dataPodFile = "a data pod's"
	seatPodFile = "a seat pod's"
)

// everyFile renders the crewlet.yaml of each bootstrap and each seat pod case,
// for a class that gives these engine settings.
func everyFile(t *testing.T, settings []v1alpha1.EngineSetting) map[string]func() (*BootstrapDocument, error) {
	t.Helper()
	files := map[string]func() (*BootstrapDocument, error){}
	companies := bootstrapCases()
	for i := range companies {
		c := &companies[i]
		in := c.input(t)
		in.Class.Spec.Engine.Settings = settings
		files[dataPodFile+" ("+c.name+")"] = func() (*BootstrapDocument, error) { return Bootstrap(in) }
	}
	for _, c := range seatPodCases() {
		in, _ := c.input(t)
		in.Class.Spec.Engine.Settings = settings
		files[seatPodFile+" ("+c.name+")"] = func() (*BootstrapDocument, error) { return SeatPodBootstrap(in) }
	}
	return files
}

// leavesOf are the leaves of the document render makes, by their paths.
func leavesOf(t *testing.T, render func() (*BootstrapDocument, error)) map[string]any {
	t.Helper()
	doc, err := render()
	if err != nil {
		t.Fatal(err)
	}
	return flatten(t, doc.YAML)
}

// TestEverySettingIsTried: the settings cases, which the goldens pin and
// `crewlet validate` judges, give every name the API admits, so a name added to
// it without a value the engine takes fails here.
func TestEverySettingIsTried(t *testing.T) {
	tried := make([]string, 0, len(testSettings))
	for _, s := range testSettings {
		tried = append(tried, string(s.Name))
	}
	slices.Sort(tried)
	if admitted := settingNames(t); !slices.Equal(tried, admitted) {
		t.Errorf("the settings cases give\n%v\nand the API admits\n%v", tried, admitted)
	}
}

// TestSettingsAreNothingTheOperatorRenders: a setting the operator writes for
// some class or Company is one a class could contradict, so no name the API
// admits is a place any crewlet.yaml rendered here holds, or lies above or
// under one.
func TestSettingsAreNothingTheOperatorRenders(t *testing.T) {
	names := settingNames(t)
	for file, render := range everyFile(t, nil) {
		for at := range leavesOf(t, render) {
			for _, name := range names {
				if at == name || strings.HasPrefix(at, name+".") || strings.HasPrefix(at, name+"[") || strings.HasPrefix(name, at+".") {
					t.Errorf("%s crewlet.yaml holds %s, and spec.engine.settings may give %s", file, at, name)
				}
			}
		}
	}
}

// TestSettingsStandWhereTheirNamesSay: each setting is in every engine pod's
// crewlet.yaml at the path its name is, with the value as it was given, but for
// the API's, which only the data pods serve; and nothing else there changes.
func TestSettingsStandWhereTheirNamesSay(t *testing.T) {
	without := everyFile(t, nil)
	for file, render := range everyFile(t, testSettings) {
		want := leavesOf(t, without[file])
		for _, s := range testSettings {
			if strings.HasPrefix(file, seatPodFile) && strings.HasPrefix(string(s.Name), "api.") {
				continue
			}
			var value any
			if err := json.Unmarshal(s.Value.Raw, &value); err != nil {
				t.Fatal(err)
			}
			want[string(s.Name)] = value
		}
		got := leavesOf(t, render)
		for at, value := range want {
			if got[at] != value {
				t.Errorf("%s: %s = %v (%T), want %v (%T)", file, at, got[at], got[at], value, value)
			}
		}
		for at, value := range got {
			if _, ok := want[at]; !ok {
				t.Errorf("%s holds %s = %v, which nothing gave", file, at, value)
			}
		}
	}
}

// TestSettingsInAnotherOrderAreTheSame: the engine restarts when its
// crewlet.yaml changes, so the order a class lists its settings in is not in it.
func TestSettingsInAnotherOrderAreTheSame(t *testing.T) {
	turned := slices.Clone(testSettings)
	slices.Reverse(turned)
	other := everyFile(t, turned)
	for file, render := range everyFile(t, testSettings) {
		first, err := render()
		if err != nil {
			t.Fatal(err)
		}
		second, err := other[file]()
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(first.YAML, second.YAML) || first.Hash != second.Hash {
			t.Errorf("%s: the same settings in another order render another crewlet.yaml", file)
		}
	}
}

// TestSettingsRefuseAReference: the engine would expand a ${NAME} in its
// crewlet.yaml from the pod's environment at every start, and `crewlet
// validate`, which judges the settings, can't see that. What Crewlet passes on
// as written is let through.
func TestSettingsRefuseAReference(t *testing.T) {
	for _, value := range []string{`"${LEVEL}"`, `"a ${LEVEL} b"`, `"\u0024{LEVEL}"`, `["${LEVEL}"]`, `{"a": {"${LEVEL}": 1}}`} {
		given := []v1alpha1.EngineSetting{
			setting("logging.level", value), setting("stream.debug", `true`), setting("artifacts.render.browser_url", value),
		}
		for file, render := range everyFile(t, given) {
			_, err := render()
			refused, ok := errors.AsType[*SettingReferenceError](err)
			if !ok || !slices.Equal(refused.Names, []string{"artifacts.render.browser_url", "logging.level"}) {
				t.Errorf("%s, %s: err = %v, want a SettingReferenceError naming the two settings", file, value, err)
			}
		}
	}
	for _, value := range []string{`"$LEVEL"`, `"${1:-x}"`, `"{LEVEL}"`} {
		for file, render := range everyFile(t, []v1alpha1.EngineSetting{setting("logging.level", value)}) {
			if _, err := render(); err != nil {
				t.Errorf("%s, %s: %v", file, value, err)
			}
		}
	}
}

// TestASettingNeverTakesARenderedPlace: a name that reached the render where
// the operator writes a value itself is an error, never one value over the
// other. The API admits no such name; this is what holds if one is added.
func TestASettingNeverTakesARenderedPlace(t *testing.T) {
	for name, want := range map[string]string{
		"logging.format":      "logging.format is one the operator writes itself",
		"node.id":             "node.id is one the operator writes itself",
		"logging.format.kind": "logging.format.kind lies under format, which holds a value",
	} {
		for file, render := range everyFile(t, []v1alpha1.EngineSetting{setting(name, `"text"`)}) {
			if _, err := render(); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s, %s: err = %v, want it to say %q", file, name, err, want)
			}
		}
	}
}

// TestSettingsLeaveTheRestAsItWas: the settings go into a document that is
// encoded already, and nothing else in it changes on the way, a number that no
// float64 holds among it.
func TestSettingsLeaveTheRestAsItWas(t *testing.T) {
	const rest = `{"node":{"id":"${CREWLET_NODE_ID}"},"stream":{"store_max_bytes":9007199254740993}}`
	got, err := withSettings([]byte(rest), []v1alpha1.EngineSetting{setting("stream.debug", `true`)})
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"node":{"id":"${CREWLET_NODE_ID}"},"stream":{"debug":true,"store_max_bytes":9007199254740993}}`
	if string(got) != want {
		t.Errorf("the document became\n%s\nwant\n%s", got, want)
	}
}

// settingsDoc is the page that says where each setting of the engine's
// crewlet.yaml is given on Kubernetes, and settingsSection its table's section.
var settingsDoc = filepath.Join("..", "..", "docs", "reference", "engine-settings.md")

const settingsSection = "## Where each setting is given"

// answerByName starts the answer of a setting that spec.engine.settings gives.
const answerByName = "By name"

var (
	codeSpan = regexp.MustCompile("`([^`]+)`")
	apiField = regexp.MustCompile("`((?:EngineClass|Company)\\.spec\\.[A-Za-z0-9.\\[\\]]+)`")
)

// settingsRow is a row of that table: the settings it answers for, several of
// them as one with a `*`, and where they are given.
type settingsRow struct {
	settings []string
	answer   string
}

func settingsRows(t *testing.T) []settingsRow {
	t.Helper()
	data, err := os.ReadFile(filepath.Clean(settingsDoc))
	if err != nil {
		t.Fatal(err)
	}
	_, section, found := strings.Cut(string(data), "\n"+settingsSection+"\n")
	if !found {
		t.Fatalf("%s has no section %q", settingsDoc, settingsSection)
	}
	section, _, _ = strings.Cut(section, "\n## ")
	var rows []settingsRow
	for line := range strings.SplitSeq(section, "\n") {
		cells := strings.Split(strings.Trim(line, "| "), " | ")
		if !strings.HasPrefix(line, "| `") || len(cells) != 2 {
			continue
		}
		row := settingsRow{answer: strings.TrimSpace(cells[1])}
		for _, m := range codeSpan.FindAllStringSubmatch(cells[0], -1) {
			row.settings = append(row.settings, m[1])
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		t.Fatalf("%s has no table under %q", settingsDoc, settingsSection)
	}
	return rows
}

// engineLeaves are the settings of the engine's crewlet.yaml, by their paths: a
// list or a map is one setting, as Crewlet's own list of them has it.
func engineLeaves(t *testing.T) []string {
	t.Helper()
	schema := engineSchema(t, tierBootstrap)
	definitions, _ := schema["$defs"].(map[string]any)
	var leaves []string
	var walk func(at string, node map[string]any)
	walk = func(at string, node map[string]any) {
		if ref, ok := node["$ref"].(string); ok {
			target, ok := definitions[strings.TrimPrefix(ref, "#/$defs/")].(map[string]any)
			if !ok {
				t.Fatalf("crewlet schema bootstrap refers to %s, which it does not define", ref)
			}
			node = target
		}
		properties, ok := node["properties"].(map[string]any)
		if !ok {
			leaves = append(leaves, at)
			return
		}
		for key, child := range properties {
			walk(strings.TrimPrefix(at+"."+key, "."), child.(map[string]any))
		}
	}
	walk("", schema)
	slices.Sort(leaves)
	return leaves
}

// answersFor reports whether what the page's table names, a setting or several
// of them with a `*` (stream.leaf.*, stream.*_log_max_bytes), is the leaf.
func answersFor(named, leaf string) bool {
	before, after, several := strings.Cut(named, "*")
	return named == leaf || several && strings.HasPrefix(leaf, before) && strings.HasSuffix(leaf, after)
}

// TestEngineSettingsPageAnswersForEverySetting holds
// docs/reference/engine-settings.md to the engine and to the API: every setting
// of crewlet.yaml has one answer, a setting Crewlet no longer reads has none,
// the ones given by name are the ones the API admits, and each field an answer
// names exists. A setting Crewlet adds fails here until somebody decides where
// a platform gives it.
func TestEngineSettingsPageAnswersForEverySetting(t *testing.T) {
	rows, leaves := settingsRows(t), engineLeaves(t)
	schemas := crdSchemas(t)
	var named []string
	for _, row := range rows {
		for _, s := range row.settings {
			if !slices.ContainsFunc(leaves, func(leaf string) bool { return answersFor(s, leaf) }) {
				t.Errorf("the page answers for %s, and the engine's crewlet.yaml has no such setting", s)
			}
		}
		for _, m := range apiField.FindAllStringSubmatch(row.answer, -1) {
			if crdField(schemas, m[1]) == nil {
				t.Errorf("the page gives %v by %s, and the API has no such field", row.settings, m[1])
			}
		}
	}
	for _, leaf := range leaves {
		var answers []string
		for _, row := range rows {
			for _, s := range row.settings {
				if answersFor(s, leaf) {
					answers = append(answers, row.answer)
				}
			}
		}
		if len(answers) != 1 {
			t.Errorf("the page has %d answers for %s, want one%s", len(answers), leaf, quoted(answers))
			continue
		}
		if strings.HasPrefix(answers[0], answerByName) {
			named = append(named, leaf)
		}
	}
	if admitted := settingNames(t); !slices.Equal(named, admitted) {
		t.Errorf("the page gives by name\n%v\nand the API admits\n%v", named, admitted)
	}
}

// quoted lists answers for a failure's message.
func quoted(answers []string) string {
	if len(answers) == 0 {
		return ""
	}
	return fmt.Sprintf(": %q", answers)
}
