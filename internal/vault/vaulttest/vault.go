// Package vaulttest is a recorded fake of the Vault calls the operator makes
// for a keyring: a JWT or Kubernetes login, transit/datakey/wrapped, a read
// of the transit key and transit/rewrap, answered over TLS in the shapes
// Vault answers them.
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
	"strconv"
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
	// Rewrap, set, answers every authorised rewrap in place of the transit
	// engine: a test's refusal or malformed answer.
	Rewrap http.HandlerFunc
	// BeforeRewrap, set, runs before each rewrap is answered, outside the
	// fake's lock: a test rotates the key there, mid-flight.
	BeforeRewrap func()

	jwt      string
	mu       sync.Mutex
	tokens   map[string]bool
	logins   int
	dataKeys int
	rewraps  int
	requests []string
	// latest and floor are the transit key's newest version and its
	// min_decryption_version; issued maps each ciphertext the fake made to
	// the data key it wraps, so a rewrap keeps the key.
	latest, floor int
	issued        map[string]string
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
	v := &Vault{Mount: mount, Role: role, TransitKey: transitKey, jwt: "header.payload." + random(t), tokens: map[string]bool{},
		latest: 1, floor: 1, issued: map[string]string{}}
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

// Rewraps reports how many rewraps were asked for.
func (v *Vault) Rewraps() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.rewraps
}

// Rotate adds a version to the transit key, as transit/keys/<key>/rotate
// does, and returns it.
func (v *Vault) Rotate() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.latest++
	return v.latest
}

// SetMinDecryptionVersion raises the oldest version Vault decrypts and
// rewraps, as a platform does once nothing is wrapped under older ones.
func (v *Vault) SetMinDecryptionVersion(floor int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.floor = floor
}

// Opens reports the data key ciphertext wraps, as the engine's decrypt would
// find it, and whether this fake made it under a version it still decrypts.
func (v *Vault) Opens(ciphertext string) (string, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	key, ok := v.issued[ciphertext]
	return key, ok && versionOf(ciphertext) >= v.floor
}

func (v *Vault) serve(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	if hook := v.BeforeRewrap; hook != nil && r.URL.Path == "/v1/transit/rewrap/"+v.TransitKey {
		hook()
	}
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
		ciphertext := v.seal(ciphertextBody())
		answerData(w, map[string]any{"ciphertext": ciphertext, "key_version": v.latest})
	case r.Method == http.MethodGet && r.URL.Path == "/v1/transit/keys/"+v.TransitKey:
		if !v.tokens[r.Header.Get("X-Vault-Token")] {
			v.refuse(w, http.StatusForbidden, "permission denied", body)
			return
		}
		answerData(w, map[string]any{
			"name": v.TransitKey, "type": "aes256-gcm96", "exportable": false,
			"latest_version": v.latest, "min_decryption_version": v.floor,
		})
	case r.Method == http.MethodPost && r.URL.Path == "/v1/transit/rewrap/"+v.TransitKey:
		v.rewraps++
		if !v.tokens[r.Header.Get("X-Vault-Token")] {
			v.refuse(w, http.StatusForbidden, "permission denied", body)
			return
		}
		if v.Rewrap != nil {
			v.Rewrap(w, r)
			return
		}
		old, _ := body["ciphertext"].(string)
		key, ok := v.issued[old]
		switch {
		case !ok:
			v.refuse(w, http.StatusBadRequest, "invalid ciphertext: unable to decrypt", body)
		case versionOf(old) < v.floor:
			v.refuse(w, http.StatusBadRequest, "ciphertext or signature version is disallowed by policy (too old)", body)
		default:
			answerData(w, map[string]any{"ciphertext": v.seal(key), "key_version": v.latest})
		}
	default:
		v.refuse(w, http.StatusNotFound, "unsupported path", body)
	}
}

// seal is a new ciphertext of key under the newest version; v.mu is held.
func (v *Vault) seal(key string) string {
	ciphertext := "vault:v" + strconv.Itoa(v.latest) + ":" + ciphertextBody()
	v.issued[ciphertext] = key
	return ciphertext
}

// versionOf is the version a ciphertext of this fake names.
func versionOf(ciphertext string) int {
	rest, _ := strings.CutPrefix(ciphertext, "vault:v")
	n, _ := strconv.Atoi(strings.SplitN(rest, ":", 2)[0])
	return n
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

// answerData answers with data as Vault's data object.
func answerData(w http.ResponseWriter, data map[string]any) {
	answer(w, map[string]any{"data": data})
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
