package render

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine/enginetest"
)

// The names of the Vault keyring the cases render.
const (
	testActiveEntry = "key-2"
	testAuthMount   = "cell-a"
	testTransitKey  = "company-nimbus"
	testTransitPath = "transit"
)

const testCABundle = "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n"

func testVaultKeyring() Keyring {
	return Keyring{
		ActiveKeyID: testActiveEntry,
		Keys:        map[string]string{"key-1": "vault:v1:AAAA", testActiveEntry: "vault:v2:BBBB\n"},
		Vault: &VaultKeyring{
			Address: "https://vault.example.com:8200", CABundle: testCABundle, AuthMount: testAuthMount,
			EngineRole: "company-nimbus-engine", OperatorRole: "company-nimbus-operator",
			TransitMount: testTransitPath, TransitKey: testTransitKey,
		},
	}
}

// A keyring kept in Vault reaches the engine as secrets.vault and the wrapped
// entries beside crewlet.yaml: no key material is in the document, and the
// data and seat pods read the same files.
func TestBootstrapKeepsAVaultKeyringAsCiphertextBesideTheDocument(t *testing.T) {
	in := httpsCase(t).input(t)
	in.Keyring = testVaultKeyring()
	doc, err := Bootstrap(in)
	if err != nil {
		t.Fatal(err)
	}
	var tierA struct {
		Secrets map[string]any `json:"secrets"`
	}
	if err := yaml.Unmarshal(doc.YAML, &tierA); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"active_key_id": testActiveEntry, "vault": map[string]any{
		"address": "https://vault.example.com:8200", "ca_file": ConfigDir + "/vault-ca.crt", "auth_mount": testAuthMount,
		"role": "company-nimbus-engine", "token_file": VaultTokenFile, "transit_mount": testTransitPath,
		"transit_key": testTransitKey, "wrapped_dir": ConfigDir + "/keyring", "handoff_file": VaultHandoffFile,
	}}
	if got, _ := yaml.Marshal(tierA.Secrets); !bytes.Equal(got, mustYAML(t, want)) {
		t.Errorf("secrets renders as\n%s\nwant\n%s", got, mustYAML(t, want))
	}
	wantFiles := []BootstrapFile{
		{Key: "keyring.key-1", Path: "keyring/key-1", Data: []byte("vault:v1:AAAA")},
		{Key: "keyring.key-2", Path: "keyring/key-2", Data: []byte("vault:v2:BBBB")},
		{Key: "vault-ca.crt", Path: "vault-ca.crt", Data: []byte(testCABundle)},
	}
	if !equalFiles(doc.Files, wantFiles) {
		t.Errorf("files %v, want %v", doc.Files, wantFiles)
	}

	seat, _ := seatPodCases()[0].input(t)
	seat.Keyring = testVaultKeyring()
	seatDoc, err := SeatPodBootstrap(seat)
	if err != nil {
		t.Fatal(err)
	}
	if !equalFiles(seatDoc.Files, wantFiles) {
		t.Errorf("a seat pod's files %v, want the data pod's %v", seatDoc.Files, wantFiles)
	}
}

// The pods roll when what they read at start changes: a new wrapped entry
// changes the hash, and a keyring held in a Secret hashes as it always did.
func TestTheBootstrapHashCoversTheWrappedEntries(t *testing.T) {
	in := httpsCase(t).input(t)
	in.Keyring = testVaultKeyring()
	before, err := Bootstrap(in)
	if err != nil {
		t.Fatal(err)
	}
	in.Keyring.Keys["key-3"] = "vault:v2:CCCC"
	after, err := Bootstrap(in)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before.YAML, after.YAML) || before.Hash == after.Hash {
		t.Error("a new wrapped entry leaves the hash, and so the pods, as they were")
	}
	plain, err := Bootstrap(httpsCase(t).input(t))
	if err != nil {
		t.Fatal(err)
	}
	if sum := sha256.Sum256(plain.YAML); plain.Hash != hex.EncodeToString(sum[:]) || len(plain.Files) != 0 {
		t.Error("a keyring held in a Secret no longer hashes as its document alone, which would roll every running company")
	}
}

// A class keeping keyrings in Vault never renders a key held in the clear,
// and the operator never moves one there.
func TestAVaultKeyringRefusesAKeyHeldInTheClear(t *testing.T) {
	for name, edit := range map[string]func(*Keyring){
		"a plaintext key":  func(k *Keyring) { k.Keys["key-1"] = testKeyMaterial },
		"a dot-led key id": func(k *Keyring) { k.Keys[".key"] = "vault:v1:AAAA" },
		"no active key":    func(k *Keyring) { k.ActiveKeyID = "key-9" },
		"no key at all":    func(k *Keyring) { k.Keys = nil },
	} {
		in := httpsCase(t).input(t)
		in.Keyring = testVaultKeyring()
		edit(&in.Keyring)
		if _, err := Bootstrap(in); !errors.Is(err, ErrKeyringInvalid) {
			t.Errorf("%s: rendered (%v), want ErrKeyringInvalid", name, err)
		}
	}
	// A class keeping keyrings in a Secret refuses ciphertext it cannot use.
	in := httpsCase(t).input(t)
	in.Keyring = testVaultKeyring()
	in.Keyring.Vault = nil
	if _, err := Bootstrap(in); !errors.Is(err, ErrKeyringInvalid) {
		t.Errorf("wrapped entries rendered as key material: %v", err)
	}
}

// Each name is the Company's, and only a Vault class has one.
func TestVaultKeyringOfExpandsTheClassNames(t *testing.T) {
	c := &v1alpha1.Company{Namespace: "tenant-a", Name: "nimbus", UID: "5f0c"}
	class := &v1alpha1.EngineClass{}
	if v, err := VaultKeyringOf(c, class); v != nil || err != nil {
		t.Errorf("a class keeping keyrings in a Secret has a Vault keyring: %v, %v", v, err)
	}
	class.Spec.Keyring = v1alpha1.KeyringSettings{Source: v1alpha1.KeyringSourceVault, Vault: v1alpha1.VaultKeyring{
		Address: "https://vault.example.com", AuthMount: testAuthMount,
		EngineRole: "{{namespace}}-{{name}}-engine", OperatorRole: "{{uid}}-operator", TransitKey: "company-{{name}}",
	}}
	got, err := VaultKeyringOf(c, class)
	if err != nil {
		t.Fatal(err)
	}
	if got.EngineRole != "tenant-a-nimbus-engine" || got.OperatorRole != "5f0c-operator" ||
		got.TransitKey != testTransitKey || got.TransitMount != testTransitPath {
		t.Errorf("expanded to %+v", got)
	}
}

// TestContractVaultKeyring hands the engine a data pod's Tier A whose keyring
// is kept in Vault. An engine that declares secrets.vault takes it without
// reaching Vault; one that does not yet refuses it at the block, which is why
// the docs say a class keeping keyrings in Vault needs an engine that reads
// it. The engine's source says which of the two it is.
func TestContractVaultKeyring(t *testing.T) {
	c := httpsCase(t)
	in := c.input(t)
	in.Keyring = testVaultKeyring()
	doc, err := Bootstrap(in)
	if err != nil {
		t.Fatal(err)
	}
	file := write(t, "crewlet.yaml", doc.YAML)
	switch {
	case engineDeclares(t, `yaml:"handoff_file`):
		validate(t, bootstrapEnv(doc), c.advisories, "-tier", "bootstrap", file)
		startWithSpentHandoff(t, doc)
	case engineDeclares(t, `yaml:"wrapped_dir"`):
		// An engine that keeps keyrings in Vault and takes no handed-over
		// token refuses the field the init container's login needs.
		got, stdout, stderr, _ := verdict(t, bootstrapEnv(doc), "-tier", "bootstrap", file)
		if got.Valid || !strings.Contains(stdout+stderr, "handoff_file") {
			t.Errorf("an engine that takes no handed-over token does not refuse handoff_file:\n%s\n%s", stdout, stderr)
		}
	default:
		got, stdout, stderr, _ := verdict(t, bootstrapEnv(doc), "-tier", "bootstrap", file)
		if got.Valid || !strings.Contains(stdout+stderr, "vault") {
			t.Errorf("an engine whose Tier A declares no secrets.vault does not refuse the block:\n%s\n%s", stdout, stderr)
		}
	}
}

// startWithSpentHandoff starts the engine on doc, its paths moved into the
// test's directory, with no token handed over: it must exit VaultHandoffSpent,
// the status the engine container's restart rule restarts the pod on.
func startWithSpentHandoff(t *testing.T, doc *BootstrapDocument) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "keyring"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range doc.Files {
		if err := os.WriteFile(filepath.Join(dir, f.Path), f.Data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var tierA map[string]any
	if err := yaml.Unmarshal(doc.YAML, &tierA); err != nil {
		t.Fatal(err)
	}
	v := tierA["secrets"].(map[string]any)["vault"].(map[string]any)
	v["wrapped_dir"], v["ca_file"] = filepath.Join(dir, "keyring"), filepath.Join(dir, "vault-ca.crt")
	v["handoff_file"], v["token_file"] = filepath.Join(dir, "handoff", "token"), filepath.Join(dir, "absent")
	moved, err := yaml.Marshal(tierA)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	//nolint:gosec // G204: the binary is the engine under test, chosen by whoever runs the tests.
	cmd := exec.CommandContext(ctx, enginetest.Binary(t), "run", "-config", write(t, "crewlet.yaml", moved))
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir}
	for name, value := range bootstrapEnv(doc) {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != int(VaultHandoffSpent) || !strings.Contains(string(out), "vault-login") {
		t.Errorf("an engine with no handed-over token ended with %v, want status %d naming vault-login:\n%s",
			err, VaultHandoffSpent, out)
	}
}

// engineDeclares reports whether the engine's secrets.vault declares a field
// with this tag, read from the module source the suites run.
func engineDeclares(t *testing.T, tag string) bool {
	t.Helper()
	return engineSourceHas(t, "internal/config/secretsvault.go", tag)
}

// engineSourceHas reports whether a file of the engine's module source the
// suites run holds text.
func engineSourceHas(t *testing.T, file, text string) bool {
	t.Helper()
	source := openSource(t, enginetest.Source(t))
	src, err := source.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Contains(src, []byte(text))
}

func mustYAML(t *testing.T, v any) []byte {
	t.Helper()
	out, err := yaml.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func equalFiles(a, b []BootstrapFile) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Key != b[i].Key || a[i].Path != b[i].Path || !bytes.Equal(a[i].Data, b[i].Data) {
			return false
		}
	}
	return true
}

// A name the engine would refuse at start is refused here, for the Company
// whose names come to it, naming the field.
func TestVaultKeyringOfRefusesANameCrewletWouldNot(t *testing.T) {
	c := &v1alpha1.Company{Namespace: "tenant-a", Name: "nimbus", UID: "0193b7a2-5e1f-7c3d-8a9b-123456789abc"}
	class := &v1alpha1.EngineClass{}
	class.Spec.Keyring = v1alpha1.KeyringSettings{Source: v1alpha1.KeyringSourceVault, Vault: v1alpha1.VaultKeyring{
		Address: "https://vault.example.com", AuthMount: "cell-a",
		EngineRole: "{{uid}}", OperatorRole: "{{uid}}-operator", TransitKey: strings.Repeat("{{uid}}", 8),
	}}
	if _, err := VaultKeyringOf(c, class); !errors.Is(err, ErrVaultNamesRefused) || !strings.Contains(err.Error(), "transitKey") {
		t.Errorf("a transit key of %d characters answered %v, want ErrVaultNamesRefused naming transitKey", 8*36, err)
	}
	class.Spec.Keyring.Vault.TransitKey = strings.Repeat("{{uid}}", 7)
	if _, err := VaultKeyringOf(c, class); err != nil {
		t.Errorf("a transit key of %d characters, within Crewlet's %d, answered %v", 7*36, MaxVaultNameBytes, err)
	}
}
