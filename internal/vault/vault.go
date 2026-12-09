// Package vault obtains a company's wrapped keyring from Vault's transit
// engine: it logs in as the operator's own role and asks
// <transit mount>/datakey/wrapped/<key> for one 256-bit data key per keyring
// entry. Vault returns ciphertext only, so the operator never holds a key;
// the engine unwraps them at start (Crewlet's secrets.vault).
//
// After the transit key rotates, Rewrap moves each entry to its newest version
// with <transit mount>/rewrap/<key>, which takes and returns ciphertext alone,
// so the key an entry wraps never passes through the operator.
//
// Each call logs in afresh with the token file's current content (the
// kubelet renews a projected token in place) and drops the Vault token on
// return. No error carries the service account token, the Vault token or a
// ciphertext, and a redirect is refused rather than followed, since it would
// carry the token elsewhere.
package vault

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Target is where one company's keyring is wrapped, and who asks.
type Target struct {
	// Address is Vault's base URL, https.
	Address string
	// CABundle is PEM Vault's certificate is verified against; empty trusts
	// the system's roots.
	CABundle string
	// AuthMount is the auth mount's path, without auth/.
	AuthMount string
	// Role is the operator's role for the company.
	Role string
	// TokenFile holds the operator's service account token.
	TokenFile string
	// TransitMount and TransitKey name the company's transit key.
	TransitMount, TransitKey string
}

// ErrVault is every failure to obtain a wrapped keyring.
var ErrVault = errors.New("vault")

// requestTimeout bounds each call, which holds a reconcile worker: Vault answers
// in milliseconds, and a login that makes it fetch the issuer's signing keys
// first in a second or two. A company that waits longer is retried with backoff.
const requestTimeout = 10 * time.Second

// maxErrorText bounds what of Vault's own error text reaches a condition.
const maxErrorText = 512

// maxBytes bounds what is read from a file or an answer.
const maxBytes = 64 << 10

// dataKeyBits is the size of each keyring entry: the engine's keyring takes
// 32-byte AES-256 keys only.
const dataKeyBits = 256

// WrappedKeys returns one new wrapped data key for each id, by id.
func WrappedKeys(ctx context.Context, t *Target, ids []string) (map[string]string, error) {
	c, token, err := login(ctx, t)
	if err != nil {
		return nil, err
	}
	path := t.TransitMount + "/datakey/wrapped/" + t.TransitKey
	wrapped := make(map[string]string, len(ids))
	for _, id := range ids {
		var out struct {
			Data struct {
				Ciphertext string `json:"ciphertext"`
				Plaintext  string `json:"plaintext"`
			} `json:"data"`
		}
		if err := c.post(ctx, path, token, map[string]any{"bits": dataKeyBits}, &out); err != nil {
			return nil, fmt.Errorf("%w: a data key for entry %q from %s as role %q: %w", ErrVault, id, path, t.Role, err)
		}
		// A wrapped data key comes without its plaintext; one with it is
		// refused, so the operator never keeps a key it was handed.
		if out.Data.Plaintext != "" || !strings.HasPrefix(out.Data.Ciphertext, "vault:") {
			return nil, fmt.Errorf("%w: %s answered for entry %q with something other than a wrapped data key", ErrVault, path, id)
		}
		c.secrets = append(c.secrets, out.Data.Ciphertext)
		wrapped[id] = out.Data.Ciphertext
	}
	return wrapped, nil
}

// Encrypt wraps each key (a keyring entry's base64, as transit takes it) with
// <transit mount>/encrypt/<key> as the operator's role, for a keyring held in
// the clear that the operator already holds and moves into Vault.
func Encrypt(ctx context.Context, t *Target, keys map[string]string) (map[string]string, error) {
	c, token, err := login(ctx, t)
	if err != nil {
		return nil, err
	}
	for _, key := range keys {
		c.secrets = append(c.secrets, key)
	}
	path := t.TransitMount + "/encrypt/" + t.TransitKey
	wrapped := make(map[string]string, len(keys))
	for _, id := range slices.Sorted(maps.Keys(keys)) {
		var answer struct {
			Data struct {
				Ciphertext string `json:"ciphertext"`
			} `json:"data"`
		}
		if err := c.post(ctx, path, token, map[string]any{"plaintext": keys[id]}, &answer); err != nil {
			return nil, fmt.Errorf("%w: wrapping entry %q at %s as role %q: %w", ErrVault, id, path, t.Role, err)
		}
		if _, ok := KeyVersion(answer.Data.Ciphertext); !ok {
			return nil, fmt.Errorf("%w: %s answered role %q for entry %q with something other than a transit ciphertext",
				ErrVault, path, t.Role, id)
		}
		c.secrets = append(c.secrets, answer.Data.Ciphertext)
		wrapped[id] = answer.Data.Ciphertext
	}
	return wrapped, nil
}

// Rewrapped is what Rewrap found and did.
type Rewrapped struct {
	// Entries are the entries it rewrapped, by id, each now under Latest
	// or a version newer still; an entry already under Latest is not one.
	Entries map[string]string
	// Latest is the transit key's newest version when Rewrap read it.
	Latest int
}

// Rewrap moves every entry under an older version of the transit key to its
// newest, as the operator's role. It returns nothing to write when an entry is
// one Vault cannot open or Vault answers with anything but newer ciphertext.
func Rewrap(ctx context.Context, t *Target, wrapped map[string]string) (*Rewrapped, error) {
	versions := make(map[string]int, len(wrapped))
	for id, ciphertext := range wrapped {
		v, ok := KeyVersion(ciphertext)
		if !ok {
			return nil, fmt.Errorf("%w: entry %q is not a Vault transit ciphertext (vault:v<n>:...)", ErrVault, id)
		}
		versions[id] = v
	}
	c, token, err := login(ctx, t)
	if err != nil {
		return nil, err
	}
	for _, ciphertext := range wrapped {
		c.secrets = append(c.secrets, ciphertext)
	}
	keyPath := t.TransitMount + "/keys/" + t.TransitKey
	var key struct {
		Data struct {
			LatestVersion        int `json:"latest_version"`
			MinDecryptionVersion int `json:"min_decryption_version"`
		} `json:"data"`
	}
	if err := c.call(ctx, http.MethodGet, keyPath, token, nil, &key); err != nil {
		return nil, fmt.Errorf("%w: reading %s as role %q: %w", ErrVault, keyPath, t.Role, err)
	}
	latest, floor := key.Data.LatestVersion, key.Data.MinDecryptionVersion
	if latest < 1 {
		return nil, fmt.Errorf("%w: %s answered with no latest_version", ErrVault, keyPath)
	}
	out := &Rewrapped{Entries: map[string]string{}, Latest: latest}
	path := t.TransitMount + "/rewrap/" + t.TransitKey
	for _, id := range slices.Sorted(maps.Keys(versions)) {
		v := versions[id]
		switch {
		case v > latest:
			return nil, fmt.Errorf("%w: entry %q is wrapped under version %d of %s, whose newest is %d: the key was replaced, "+
				"and no version of it opens the entry", ErrVault, id, v, t.TransitKey, latest)
		case v < floor:
			return nil, fmt.Errorf("%w: entry %q is wrapped under version %d of %s, below its min_decryption_version %d, so "+
				"neither the engine nor a rewrap opens it: lower min_decryption_version to %d", ErrVault, id, v, t.TransitKey, floor, v)
		case v == latest:
			continue
		}
		var answer struct {
			Data struct {
				Ciphertext string `json:"ciphertext"`
				Plaintext  string `json:"plaintext"`
			} `json:"data"`
		}
		if err := c.post(ctx, path, token, map[string]any{"ciphertext": wrapped[id]}, &answer); err != nil {
			return nil, fmt.Errorf("%w: rewrapping entry %q at %s as role %q: %w", ErrVault, id, path, t.Role, err)
		}
		// A rewrap answers ciphertext alone; anything else, or a version
		// no newer than the entry's, is refused and written nowhere.
		moved, ok := KeyVersion(answer.Data.Ciphertext)
		if answer.Data.Plaintext != "" || !ok || moved <= v {
			return nil, fmt.Errorf("%w: %s answered for entry %q with something other than a ciphertext under a newer version",
				ErrVault, path, id)
		}
		c.secrets = append(c.secrets, answer.Data.Ciphertext)
		out.Entries[id] = answer.Data.Ciphertext
	}
	return out, nil
}

// keyVersionPattern is a transit ciphertext's prefix, which names the key
// version it was made under.
var keyVersionPattern = regexp.MustCompile(`^vault:v([1-9][0-9]{0,8}):`)

// KeyVersion is the transit key version a ciphertext was made under, and
// whether it is a transit ciphertext at all.
func KeyVersion(ciphertext string) (int, bool) {
	m := keyVersionPattern.FindStringSubmatch(ciphertext)
	if m == nil {
		return 0, false
	}
	v, err := strconv.Atoi(m[1])
	return v, err == nil
}

// login logs in as t.Role with the token file's current content and returns
// the conversation and the Vault token.
func login(ctx context.Context, t *Target) (*client, string, error) {
	raw, err := readLimited(t.TokenFile)
	if err != nil {
		return nil, "", fmt.Errorf("%w: reading the operator's service account token: %w", ErrVault, err)
	}
	jwt := strings.TrimSpace(string(raw))
	if jwt == "" {
		return nil, "", fmt.Errorf("%w: the operator's service account token file %s is empty", ErrVault, t.TokenFile)
	}
	c, err := newClient(t, jwt)
	if err != nil {
		return nil, "", err
	}
	var answer struct {
		Auth struct {
			ClientToken string `json:"client_token"`
		} `json:"auth"`
	}
	if err := c.post(ctx, "auth/"+t.AuthMount+"/login", "", map[string]any{"role": t.Role, "jwt": jwt}, &answer); err != nil {
		return nil, "", fmt.Errorf("%w: logging in at auth/%s as role %q: %w", ErrVault, t.AuthMount, t.Role, err)
	}
	token := answer.Auth.ClientToken
	if token == "" {
		return nil, "", fmt.Errorf("%w: logging in at auth/%s as role %q: no token in the answer", ErrVault, t.AuthMount, t.Role)
	}
	c.secrets = append(c.secrets, token)
	return c, token, nil
}

type client struct {
	base    *url.URL
	http    *http.Client
	secrets []string
}

func newClient(t *Target, jwt string) (*client, error) {
	base, err := url.Parse(strings.TrimRight(t.Address, "/"))
	if err != nil || base.Scheme != "https" || base.Host == "" {
		return nil, fmt.Errorf("%w: the address %q is not an https URL", ErrVault, t.Address)
	}
	var pool *x509.CertPool
	if t.CABundle != "" {
		pool = x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(t.CABundle)) {
			return nil, fmt.Errorf("%w: the CA bundle holds no PEM certificate", ErrVault)
		}
	}
	dialer := &net.Dialer{Timeout: requestTimeout, KeepAlive: requestTimeout}
	// A transport of its own: no proxy from the environment sees a token or a
	// wrapped key, and no other client's settings apply.
	transport := &http.Transport{
		Proxy:               nil,
		DialContext:         dialer.DialContext,
		TLSClientConfig:     &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout: requestTimeout,
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        1,
	}
	return &client{base: base, secrets: []string{jwt}, http: &http.Client{
		Transport: transport,
		Timeout:   requestTimeout,
		// Vault's standbys forward rather than redirect, and a redirect
		// would carry the token wherever it points.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func (c *client) post(ctx context.Context, path, token string, body, out any) error {
	return c.call(ctx, http.MethodPost, path, token, body, out)
}

// call sends method to path under /v1, with body as JSON unless it is nil,
// and decodes a 2xx answer into out.
func (c *client) call(ctx context.Context, method, path, token string, body, out any) error {
	var payload io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base.JoinPath("v1", path).String(), payload)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("X-Vault-Token", token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return errors.New(c.scrub(err.Error()))
	}
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
	if err != nil {
		return fmt.Errorf("reading the answer: %w", err)
	}
	if resp.StatusCode/100 != 2 {
		var failure struct {
			Errors []string `json:"errors"`
		}
		_ = json.Unmarshal(answer, &failure)
		said := strings.Join(failure.Errors, "; ")
		if said == "" {
			said = http.StatusText(resp.StatusCode)
		}
		said = c.scrub(said)
		if len(said) > maxErrorText {
			said = strings.ToValidUTF8(said[:maxErrorText], "") + "..."
		}
		return fmt.Errorf("status %d: %s", resp.StatusCode, said)
	}
	if err := json.Unmarshal(answer, out); err != nil {
		return fmt.Errorf("the answer is not JSON: %w", err)
	}
	return nil
}

// scrub removes every secret of this call from text the server or the
// network wrote.
func (c *client) scrub(text string) string {
	for _, s := range c.secrets {
		if s != "" {
			text = strings.ReplaceAll(text, s, "[redacted]")
		}
	}
	return text
}

func readLimited(path string) ([]byte, error) {
	f, err := os.Open(path) //nolint:gosec // G304: the manager's own token file, which its flag names.
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	content, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(content) > maxBytes {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, maxBytes)
	}
	return content, nil
}
