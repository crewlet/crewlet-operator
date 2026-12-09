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

// entry and secondEntry are keyring entries' ids.
const (
	entry       = "key-1"
	secondEntry = "key-2"
)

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
	wrapped, err := vault.WrappedKeys(t.Context(), target(v), []string{entry, secondEntry})
	if err != nil {
		t.Fatalf("wrapping: %v", err)
	}
	if len(wrapped) != 2 || !strings.HasPrefix(wrapped[entry], "vault:v1:") || wrapped[entry] == wrapped[secondEntry] {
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

// wrappedPair is two entries wrapped under the key's current version.
func wrappedPair(t *testing.T, v *vaulttest.Vault) map[string]string {
	t.Helper()
	wrapped, err := vault.WrappedKeys(t.Context(), target(v), []string{entry, secondEntry})
	if err != nil {
		t.Fatalf("wrapping: %v", err)
	}
	return wrapped
}

// After a rotation each entry moves to the newest version and still wraps the
// key it wrapped, and the operator asks for nothing that hands it a key.
func TestARotationRewrapsEveryOlderEntryToTheSameKey(t *testing.T) {
	t.Parallel()
	v := vaulttest.New(t, "cell-a", "company-a-operator", "company-a")
	wrapped := wrappedPair(t, v)
	v.Rotate()

	got, err := vault.Rewrap(t.Context(), target(v), wrapped)
	if err != nil {
		t.Fatalf("rewrapping: %v", err)
	}
	if got.Latest != 2 || len(got.Entries) != 2 {
		t.Fatalf("rewrapped %v at newest %d, want both entries at version 2", got.Entries, got.Latest)
	}
	for id, ciphertext := range got.Entries {
		was, _ := v.Opens(wrapped[id])
		now, opens := v.Opens(ciphertext)
		if version, _ := vault.KeyVersion(ciphertext); version != 2 || !opens || now != was {
			t.Errorf("entry %s rewrapped to %q (version %d), want version 2 of the key it wrapped", id, ciphertext, version)
		}
	}
	_, _, requests := v.Calls()
	for _, r := range requests {
		if strings.Contains(r, "decrypt") || strings.Contains(r, "datakey/plaintext") || strings.Contains(r, "/export/") {
			t.Errorf("the operator asked %s, which hands it a key", r)
		}
	}
}

// Entries already under the newest version are left alone: a check after
// no rotation rewraps nothing and writes nothing.
func TestEntriesAtTheNewestVersionAreNotRewrapped(t *testing.T) {
	t.Parallel()
	v := vaulttest.New(t, "cell-a", "company-a-operator", "company-a")
	got, err := vault.Rewrap(t.Context(), target(v), wrappedPair(t, v))
	if err != nil || len(got.Entries) != 0 || got.Latest != 1 {
		t.Fatalf("a check with no rotation answered %+v, %v; want nothing rewrapped", got, err)
	}
	if v.Rewraps() != 0 {
		t.Errorf("Vault saw %d rewraps, want none", v.Rewraps())
	}
}

// A rotation while entries are being rewrapped leaves each entry under some
// version newer than it was; the next check moves what is still behind, and
// the one after finds nothing to do.
func TestARotationMidFlightConvergesOnTheNextCheck(t *testing.T) {
	t.Parallel()
	v := vaulttest.New(t, "cell-a", "company-a-operator", "company-a")
	wrapped := wrappedPair(t, v)
	v.Rotate()
	var calls atomic.Int32
	v.BeforeRewrap = func() {
		if calls.Add(1) == 2 {
			v.Rotate()
		}
	}
	first, err := vault.Rewrap(t.Context(), target(v), wrapped)
	if err != nil {
		t.Fatalf("rewrapping through a rotation: %v", err)
	}
	if v1, _ := vault.KeyVersion(first.Entries[entry]); v1 != 2 {
		t.Errorf("the first entry moved to version %d, want 2", v1)
	}
	if v2, _ := vault.KeyVersion(first.Entries[secondEntry]); v2 != 3 {
		t.Errorf("the entry rewrapped after the rotation moved to version %d, want 3", v2)
	}

	second, err := vault.Rewrap(t.Context(), target(v), first.Entries)
	if err != nil || second.Latest != 3 || len(second.Entries) != 1 {
		t.Fatalf("the next check answered %+v, %v; want the one entry still behind moved to 3", second, err)
	}
	if v1, _ := vault.KeyVersion(second.Entries[entry]); v1 != 3 {
		t.Errorf("the entry left behind moved to version %d, want 3", v1)
	}
	third, err := vault.Rewrap(t.Context(), target(v), map[string]string{entry: second.Entries[entry], secondEntry: first.Entries[secondEntry]})
	if err != nil || len(third.Entries) != 0 {
		t.Errorf("a check with everything at the newest answered %+v, %v; want nothing to do", third, err)
	}
}

// A rewrap Vault refuses, or answers with anything but a ciphertext under a
// newer version, fails the check whole: nothing is returned to write, and the
// failure names the entry and role and carries no token or ciphertext.
func TestAFailedRewrapReturnsNothingToWrite(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		answer http.HandlerFunc
	}{
		{"a refusal", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, `{"errors":["1 error occurred: permission denied"]}`, http.StatusForbidden)
		}},
		{"a plaintext", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":{"ciphertext":"vault:v2:AAAA","plaintext":"c2VjcmV0"}}`))
		}},
		{"the same version", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":{"ciphertext":"vault:v1:AAAA"}}`))
		}},
		{"no ciphertext", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":{}}`))
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			v := vaulttest.New(t, "cell-a", "company-a-operator", "company-a")
			v.Echo = true
			wrapped := wrappedPair(t, v)
			v.Rotate()
			v.Rewrap = c.answer
			got, err := vault.Rewrap(t.Context(), target(v), wrapped)
			if got != nil || !errors.Is(err, vault.ErrVault) || !strings.Contains(err.Error(), `"key-1"`) {
				t.Fatalf("answered %+v, %v; want nothing and ErrVault naming the entry", got, err)
			}
			for _, secret := range []string{v.JWT(), wrapped[entry], wrapped[secondEntry], "c2VjcmV0"} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("the failure carries %q: %v", secret, err)
				}
			}
		})
	}
}

// An entry Vault can no longer open is named before anything is rewrapped,
// with what to change: one below min_decryption_version, and one newer than
// the key's newest version, which only a replaced key leaves.
func TestAnEntryVaultCannotOpenIsNamedBeforeAnyRewrap(t *testing.T) {
	t.Parallel()
	v := vaulttest.New(t, "cell-a", "company-a-operator", "company-a")
	wrapped := wrappedPair(t, v)
	v.Rotate()
	v.Rotate()
	v.SetMinDecryptionVersion(2)
	_, err := vault.Rewrap(t.Context(), target(v), wrapped)
	if !errors.Is(err, vault.ErrVault) || !strings.Contains(err.Error(), "min_decryption_version") {
		t.Fatalf("entries below min_decryption_version answered %v, want a failure naming it", err)
	}
	_, err = vault.Rewrap(t.Context(), target(v), map[string]string{entry: "vault:v9:AAAA"})
	if !errors.Is(err, vault.ErrVault) || !strings.Contains(err.Error(), "replaced") {
		t.Fatalf("an entry newer than the key answered %v, want a failure saying the key was replaced", err)
	}
	if v.Rewraps() != 0 {
		t.Errorf("Vault saw %d rewraps of entries it cannot open", v.Rewraps())
	}
}

// A keyring held in the clear is wrapped entry by entry, as the operator's
// role, into ciphertext that opens to the same keys.
func TestAKeyringInTheClearIsWrappedToTheSameKeys(t *testing.T) {
	t.Parallel()
	v := vaulttest.New(t, "cell-a", "company-a-operator", "company-a")
	keys := map[string]string{entry: "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=", secondEntry: "AgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgI="}
	wrapped, err := vault.Encrypt(t.Context(), target(v), keys)
	if err != nil {
		t.Fatalf("wrapping: %v", err)
	}
	for id, key := range keys {
		opened, ok := v.Opens(wrapped[id])
		if !ok || opened != key || strings.Contains(wrapped[id], key) {
			t.Errorf("entry %s wrapped to %q, which does not open to its key", id, wrapped[id])
		}
	}
	if v.Encrypts() != 2 {
		t.Errorf("Vault saw %d encrypts, want one per entry", v.Encrypts())
	}
}

// A refused or malformed encrypt wraps nothing, and its failure names the
// entry and role and carries no key or token.
func TestAFailedEncryptCarriesNoKey(t *testing.T) {
	t.Parallel()
	const key = "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="
	for _, c := range []struct {
		name   string
		answer http.HandlerFunc
	}{
		{"a refusal", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, `{"errors":["permission denied"]}`, http.StatusForbidden)
		}},
		{"no ciphertext", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":{"ciphertext":"` + key + `"}}`))
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			v := vaulttest.New(t, "cell-a", "company-a-operator", "company-a")
			v.Echo = true
			v.Encrypt = c.answer
			wrapped, err := vault.Encrypt(t.Context(), target(v), map[string]string{entry: key})
			if wrapped != nil || !errors.Is(err, vault.ErrVault) || !strings.Contains(err.Error(), `"key-1"`) ||
				!strings.Contains(err.Error(), "company-a-operator") {
				t.Fatalf("answered %v, %v; want nothing and ErrVault naming the entry and role", wrapped, err)
			}
			if strings.Contains(err.Error(), key) || strings.Contains(err.Error(), v.JWT()) {
				t.Errorf("the failure carries the key or the token: %v", err)
			}
		})
	}
}
