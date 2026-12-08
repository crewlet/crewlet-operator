// Package vault obtains a company's wrapped keyring from Vault's transit
// engine: it logs in as the operator's own role and asks
// <transit mount>/datakey/wrapped/<key> for one 256-bit data key per keyring
// entry. Vault returns ciphertext only, so the operator never holds a key;
// the engine unwraps them at start (Crewlet's secrets.vault).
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
	"net"
	"net/http"
	"net/url"
	"os"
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
	raw, err := readLimited(t.TokenFile)
	if err != nil {
		return nil, fmt.Errorf("%w: reading the operator's service account token: %w", ErrVault, err)
	}
	jwt := strings.TrimSpace(string(raw))
	if jwt == "" {
		return nil, fmt.Errorf("%w: the operator's service account token file %s is empty", ErrVault, t.TokenFile)
	}
	c, err := newClient(t, jwt)
	if err != nil {
		return nil, err
	}
	var login struct {
		Auth struct {
			ClientToken string `json:"client_token"`
		} `json:"auth"`
	}
	if err := c.post(ctx, "auth/"+t.AuthMount+"/login", "", map[string]any{"role": t.Role, "jwt": jwt}, &login); err != nil {
		return nil, fmt.Errorf("%w: logging in at auth/%s as role %q: %w", ErrVault, t.AuthMount, t.Role, err)
	}
	token := login.Auth.ClientToken
	if token == "" {
		return nil, fmt.Errorf("%w: logging in at auth/%s as role %q: no token in the answer", ErrVault, t.AuthMount, t.Role)
	}
	c.secrets = append(c.secrets, token)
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
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base.JoinPath("v1", path).String(), bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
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
