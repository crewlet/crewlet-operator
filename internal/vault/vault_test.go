package vault_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/crewlet/crewlet-operator/internal/vault"
	"github.com/crewlet/crewlet-operator/internal/vault/vaulttest"
)

// entry is a keyring entry's id.
const entry = "key-1"

func target(v *vaulttest.Vault) *vault.Target {
	return &vault.Target{
		Address: v.URL, CABundle: v.CABundle, AuthMount: v.Mount, Role: v.Role,
		TokenFile: v.TokenFile, TransitMount: "transit", TransitKey: v.TransitKey,
	}
}

// The operator logs in once and asks only for wrapped data keys of 256 bits,
// one per entry: it never asks Vault to decrypt or for a plaintext key.
func TestAKeyringIsWrappedWithoutTheOperatorSeeingAKey(t *testing.T) {
	t.Parallel()
	v := vaulttest.New(t, "cell-a", "company-a-operator", "company-a")
	wrapped, err := vault.WrappedKeys(t.Context(), target(v), []string{entry, "key-2"})
	if err != nil {
		t.Fatalf("wrapping: %v", err)
	}
	if len(wrapped) != 2 || !strings.HasPrefix(wrapped[entry], "vault:v1:") || wrapped[entry] == wrapped["key-2"] {
		t.Errorf("wrapped %v, want two distinct transit ciphertexts", wrapped)
	}
	logins, dataKeys, requests := v.Calls()
	if logins != 1 || dataKeys != 2 {
		t.Errorf("Vault saw %d logins and %d data keys, want one login and one data key per entry", logins, dataKeys)
	}
	for _, r := range requests {
		if strings.Contains(r, "decrypt") || strings.Contains(r, "datakey/plaintext") {
			t.Errorf("the operator asked %s, which hands it a key", r)
		}
	}
}

// A refusal names the role and never carries the service account token, even
// when the server repeats what it was sent.
func TestARefusedLoginNamesTheRoleAndNotTheToken(t *testing.T) {
	t.Parallel()
	v := vaulttest.New(t, "cell-a", "company-a-operator", "company-a")
	v.Echo = true
	tg := target(v)
	tg.Role = "company-b-operator"
	_, err := vault.WrappedKeys(t.Context(), tg, []string{entry})
	if !errors.Is(err, vault.ErrVault) {
		t.Fatalf("a refused login answered %v", err)
	}
	if !strings.Contains(err.Error(), "company-b-operator") || strings.Contains(err.Error(), v.JWT()) {
		t.Errorf("the refusal must name the role and never the token: %v", err)
	}
}

// A redirect would carry the Vault token elsewhere, so it is not followed;
// and the address must be https.
func TestTheTokenGoesNowhereButVault(t *testing.T) {
	t.Parallel()
	var reached atomic.Int32
	elsewhere := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached.Add(1) }))
	t.Cleanup(elsewhere.Close)
	redirecting := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		//nolint:gosec // G710: the redirect under test, to a server of the test's own.
		http.Redirect(w, r, elsewhere.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(redirecting.Close)
	v := vaulttest.New(t, "cell-a", "company-a-operator", "company-a")
	tg := target(v)
	tg.Address = redirecting.URL
	if _, err := vault.WrappedKeys(t.Context(), tg, []string{entry}); err == nil {
		t.Error("a redirected login wrapped a keyring")
	}
	if reached.Load() != 0 {
		t.Error("the login followed a redirect")
	}
	tg.Address = strings.Replace(v.URL, "https://", "http://", 1)
	if _, err := vault.WrappedKeys(t.Context(), tg, []string{entry}); err == nil {
		t.Error("a plain http address was dialled")
	}
	if logins, _, _ := v.Calls(); logins != 0 {
		t.Errorf("Vault saw %d logins over plain http", logins)
	}
}

// A data key answered with its plaintext, or with something that is not a
// transit ciphertext, is refused: the operator keeps no key it was handed,
// and the refusal repeats neither.
func TestADataKeyThatIsNotWrappedIsRefused(t *testing.T) {
	t.Parallel()
	const plaintext = "c2VjcmV0LWtleS1tYXRlcmlhbC1vZi0zMi1ieXRlcyE="
	for name, body := range map[string]string{
		"with its plaintext":        `{"data":{"ciphertext":"vault:v1:AAAA","plaintext":"` + plaintext + `"}}`,
		"without the vault: prefix": `{"data":{"ciphertext":"` + plaintext + `"}}`,
	} {
		v := vaulttest.New(t, "cell-a", "company-a-operator", "company-a")
		v.DataKey = func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }
		wrapped, err := vault.WrappedKeys(t.Context(), target(v), []string{entry})
		if !errors.Is(err, vault.ErrVault) || wrapped != nil {
			t.Errorf("%s: answered %v, %v; want ErrVault and nothing", name, wrapped, err)
			continue
		}
		if strings.Contains(err.Error(), plaintext) {
			t.Errorf("%s: the refusal repeats the key: %v", name, err)
		}
	}
}

// Vault's own error text reaches a condition cut to a bound, whatever it says.
func TestVaultsErrorTextIsBounded(t *testing.T) {
	t.Parallel()
	v := vaulttest.New(t, "cell-a", "company-a-operator", "company-a")
	v.DataKey = func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"errors":["` + strings.Repeat("e", 4096) + `"]}`))
	}
	_, err := vault.WrappedKeys(t.Context(), target(v), []string{entry})
	if err == nil || len(err.Error()) > 1024 || !strings.Contains(err.Error(), "...") {
		t.Errorf("a 4 KiB error answered %d characters: %v", len(err.Error()), err)
	}
}
