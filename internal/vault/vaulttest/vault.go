// Package vaulttest is a recorded fake of the Vault calls the operator makes
// for a keyring: a JWT or Kubernetes login and transit/datakey/wrapped,
// answered over TLS in the shapes Vault answers them.
package vaulttest

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Vault is one fake server: Role logs in at Mount with the token in
// TokenFile, and may ask for data keys wrapped under TransitKey.
type Vault struct {
	URL, CABundle, TokenFile string
	Mount, Role, TransitKey  string
	// Echo makes every refusal repeat the request body.
	Echo bool
	// DataKey, set, answers every authorised datakey/wrapped request in place
	// of the transit engine: a test's malformed answer.
	DataKey http.HandlerFunc

	jwt      string
	mu       sync.Mutex
	tokens   map[string]bool
	logins   int
	dataKeys int
	requests []string
}

// T is what the fake needs of a test: testing.T's, and Ginkgo's GinkgoT().
type T interface {
	Helper()
	Fatal(args ...any)
	TempDir() string
	Cleanup(func())
}

// New starts a fake Vault for t.
func New(t T, mount, role, transitKey string) *Vault {
	t.Helper()
	v := &Vault{Mount: mount, Role: role, TransitKey: transitKey, jwt: "header.payload." + random(t), tokens: map[string]bool{}}
	srv := httptest.NewTLSServer(http.HandlerFunc(v.serve))
	t.Cleanup(srv.Close)
	v.URL = srv.URL
	v.CABundle = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	v.TokenFile = filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(v.TokenFile, []byte(v.jwt+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return v
}

// JWT is the service account token the role logs in with.
func (v *Vault) JWT() string { return v.jwt }

// Calls reports how many logins and data keys were answered, and every
// request in order, as "METHOD path".
func (v *Vault) Calls() (logins, dataKeys int, requests []string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.logins, v.dataKeys, append([]string(nil), v.requests...)
}

func (v *Vault) serve(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	v.mu.Lock()
	defer v.mu.Unlock()
	v.requests = append(v.requests, r.Method+" "+r.URL.Path)
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v1/auth/"+v.Mount+"/login":
		v.logins++
		if body["role"] != v.Role || body["jwt"] != v.jwt {
			v.refuse(w, http.StatusForbidden, "permission denied", body)
			return
		}
		token := "hvb." + strings.TrimRight(base64.URLEncoding.EncodeToString([]byte(r.RemoteAddr+"/token")), "=")
		v.tokens[token] = true
		answer(w, map[string]any{"auth": map[string]any{"client_token": token, "lease_duration": 300, "renewable": false}})
	case r.Method == http.MethodPost && r.URL.Path == "/v1/transit/datakey/wrapped/"+v.TransitKey:
		v.dataKeys++
		if !v.tokens[r.Header.Get("X-Vault-Token")] {
			v.refuse(w, http.StatusForbidden, "permission denied", body)
			return
		}
		if bits, _ := body["bits"].(float64); bits != 256 {
			v.refuse(w, http.StatusBadRequest, "invalid bits", body)
			return
		}
		if v.DataKey != nil {
			v.DataKey(w, r)
			return
		}
		answer(w, map[string]any{"data": map[string]any{"ciphertext": "vault:v1:" + ciphertextBody(), "key_version": 1}})
	default:
		v.refuse(w, http.StatusNotFound, "unsupported path", body)
	}
}

func (v *Vault) refuse(w http.ResponseWriter, status int, said string, body map[string]any) {
	errs := []string{said}
	if v.Echo {
		encoded, _ := json.Marshal(body)
		errs = append(errs, string(encoded))
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"errors": errs})
}

func answer(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}

func random(t T) string {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b)
}

// ciphertextBody is a fresh ciphertext's body; crypto/rand does not fail on
// the platforms the suite runs on.
func ciphertextBody() string {
	b := make([]byte, 60)
	_, _ = rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}
