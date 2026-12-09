package render

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/crewlet/crewlet-operator/internal/engine/enginetest"
	"github.com/crewlet/crewlet-operator/internal/vault"
	"github.com/crewlet/crewlet-operator/internal/vault/vaulttest"
)

const (
	checkKey   = "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="
	otherKey   = "AgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgI="
	checkEntry = "key-1"
)

// The check's documents hold a keyring and the stream directory a Tier A
// names, and nothing else a node reaches: no token, no store's keys.
func TestAKeyringCheckHoldsTheKeyringAlone(t *testing.T) {
	next := testVaultKeyring()
	current := Keyring{ActiveKeyID: next.ActiveKeyID, Keys: map[string]string{checkEntry: checkKey, testActiveEntry: otherKey}}
	check, err := KeyringCheckOf(current, next)
	if err != nil {
		t.Fatal(err)
	}
	for name, doc := range map[string][]byte{KeyringCheckNext: check.Next, KeyringCheckCurrent: check.Current} {
		var tierA map[string]any
		if err := yaml.Unmarshal(doc, &tierA); err != nil {
			t.Fatal(err)
		}
		if len(tierA) != 2 || tierA["stream"] == nil || tierA["secrets"] == nil {
			t.Errorf("%s holds %v, want the stream directory and the keyring alone", name, tierA)
		}
	}
	if !strings.Contains(string(check.Current), checkKey) || strings.Contains(string(check.Next), "material") {
		t.Errorf("the keys in the clear are not where they belong:\n%s\n%s", check.Current, check.Next)
	}
	doc, err := Bootstrap(func() *BootstrapInput { in := httpsCase(t).input(t); in.Keyring = next; return in }())
	if err != nil {
		t.Fatal(err)
	}
	if !equalFiles(check.Files, doc.Files) {
		t.Errorf("the check reads %v beside its document, and the data pods %v", check.Files, doc.Files)
	}

	if _, err := KeyringCheckOf(current, current); !errors.Is(err, ErrNotWrapped) {
		t.Errorf("a check towards a keyring in the clear answered %v, want ErrNotWrapped", err)
	}
	short := Keyring{ActiveKeyID: checkEntry, Keys: map[string]string{checkEntry: "AAAA"}}
	if _, err := KeyringCheckOf(short, next); !errors.Is(err, ErrKeyringInvalid) {
		t.Errorf("a check against a key the engine cannot use answered %v, want ErrKeyringInvalid", err)
	}
}

// TestContractKeyringCheck runs the engine's check on the documents against a
// Vault that decrypts: a copy of the same key passes, one of another key is the
// verdict the Job fails on, and an engine with no check refuses it.
func TestContractKeyringCheck(t *testing.T) {
	fake := vaulttest.New(t, "cell-a", "company-nimbus-engine", "company-nimbus")
	wrapped, err := vault.Encrypt(t.Context(), &vault.Target{
		Address: fake.URL, CABundle: fake.CABundle, AuthMount: fake.Mount, Role: fake.Role,
		TokenFile: fake.TokenFile, TransitMount: "transit", TransitKey: fake.TransitKey,
	}, map[string]string{checkEntry: checkKey})
	if err != nil {
		t.Fatal(err)
	}
	next := Keyring{ActiveKeyID: checkEntry, Keys: wrapped, Vault: &VaultKeyring{
		Address: fake.URL, CABundle: fake.CABundle, AuthMount: fake.Mount, EngineRole: fake.Role,
		TransitMount: "transit", TransitKey: fake.TransitKey,
	}}
	run := func(key string) (int, string) {
		t.Helper()
		check, err := KeyringCheckOf(Keyring{ActiveKeyID: checkEntry, Keys: map[string]string{checkEntry: key}}, next)
		if err != nil {
			t.Fatal(err)
		}
		return runKeyringCheck(t, fake, check)
	}
	if !engineSourceHas(t, "cmd/crewlet/secrets.go", `"vault-check"`) {
		if code, out := run(checkKey); code == 0 || !strings.Contains(out, "vault-check") {
			t.Errorf("an engine with no keyring check ran it (status %d):\n%s", code, out)
		}
		return
	}
	if code, out := run(checkKey); code != 0 || !strings.Contains(out, "the engine can start from it") {
		t.Errorf("the check of the same key ended with status %d:\n%s", code, out)
	}
	if code, out := run(otherKey); code != int(VaultCheckDiffers) || !strings.Contains(out, `"key-1"`) {
		t.Errorf("the check of another key ended with status %d, want %d naming the entry:\n%s", code, VaultCheckDiffers, out)
	}
}

// runKeyringCheck runs crewlet secrets vault-check on check as the Job's pod
// would, its paths in the test's own directory, and returns its status and
// what it printed.
func runKeyringCheck(t *testing.T, fake *vaulttest.Vault, check *KeyringCheck) (int, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "keyring"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range check.Files {
		if err := os.WriteFile(filepath.Join(dir, f.Path), f.Data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var tierA map[string]any
	if err := yaml.Unmarshal(check.Next, &tierA); err != nil {
		t.Fatal(err)
	}
	v := tierA["secrets"].(map[string]any)["vault"].(map[string]any)
	v["wrapped_dir"], v["ca_file"] = filepath.Join(dir, "keyring"), filepath.Join(dir, "vault-ca.crt")
	v["token_file"] = fake.TokenFile
	if _, ok := v["handoff_file"]; ok {
		v["handoff_file"] = filepath.Join(dir, "handoff", "token")
	}
	next, err := yaml.Marshal(tierA)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	//nolint:gosec // G204: the binary is the engine under test, chosen by whoever runs the tests.
	cmd := exec.CommandContext(ctx, enginetest.Binary(t), "secrets", "vault-check",
		"-config", write(t, KeyringCheckNext, next), "-against", write(t, KeyringCheckCurrent, check.Current))
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir}
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatalf("running crewlet secrets vault-check: %v", err)
	}
	return cmd.ProcessState.ExitCode(), string(out)
}
