// Package boxaccount is the contract between the operator and a box service
// in the cluster: the Secret the operator keeps in the service's namespace
// for each company whose class names the service (EngineClass
// spec.boxService, ADR-0014), which the service reads to know the company's
// engine and where and how large to make its boxes.
//
// The Secret holds the SHA-256 digest of every token the service is to
// accept from the company's engine, never a token: the service checks a
// presented token against them, and a reader of the Secret learns nothing it
// could present. A rotation keeps two or three digests for a while, so
// running boxes stay reachable while the engine moves to the new token. The
// account's name is the Secret's, <company namespace>.<company name>, and a
// box belongs to the account whose token made it.
package boxaccount

import (
	"cmp"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// Label marks a company's account Secret, set to LabelValue: a box service
// lists and watches only those in its namespace.
const (
	Label      = "crewlet.ai/box-service-account"
	LabelValue = "true"
)

// SettingsKey is the Secret's key holding the account's [Settings], as JSON.
const SettingsKey = "account.json"

// DigestPrefix opens the key of each accepted token's digest: the prefix and
// the token's id, whose value is the hex SHA-256 of the token.
const DigestPrefix = "sha256."

// Settings are where a company's boxes go and how large they are: the
// class's spec.boxService, its defaults filled in.
type Settings struct {
	// BoxesNamespace is the company's boxes namespace, the only one its
	// boxes are made in.
	BoxesNamespace string `json:"boxesNamespace"`
	// Image is the image every box runs.
	Image string `json:"image"`
	// RuntimeClassName is the RuntimeClass every box runs under, "" for the
	// nodes' default.
	RuntimeClassName string `json:"runtimeClassName,omitempty"`
	// CPU, Memory and EphemeralStorage are what each box requests and is
	// limited to.
	CPU              resource.Quantity `json:"cpu"`
	Memory           resource.Quantity `json:"memory"`
	EphemeralStorage resource.Quantity `json:"ephemeralStorage"`
	// MaxBoxes is how many boxes the company may have at once.
	MaxBoxes int32 `json:"maxBoxes"`
}

// Digest is the hex SHA-256 of token, as the account holds it.
func Digest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Account is one company's account as its Secret states it.
type Account struct {
	// Name is the account's name, its Secret's.
	Name string
	// UID tells this account from an earlier one of its name: the UID of the
	// Company the operator labels its Secret with, else the Secret's own. A
	// Company created again under the same name is a new account.
	UID string
	// Settings are its boxes' namespace and limits.
	Settings Settings
	// Digests are the digests of the tokens it accepts, by token id.
	Digests map[string]string
}

// Accepts reports whether token is one of the account's, comparing its
// digest with each held in constant time.
func (a *Account) Accepts(token string) bool {
	got := []byte(Digest(token))
	accepted := 0
	for _, digest := range a.Digests {
		accepted |= subtle.ConstantTimeCompare(got, []byte(digest))
	}
	return accepted == 1
}

// Parse reads an account from its Secret. It refuses a Secret without
// settings, or with settings that name no boxes namespace, image or box
// count, since no box could be made for it.
func Parse(s *corev1.Secret) (*Account, error) {
	raw, ok := s.Data[SettingsKey]
	if !ok {
		return nil, fmt.Errorf("account Secret %s/%s holds no %s", s.Namespace, s.Name, SettingsKey)
	}
	a := &Account{Name: s.Name, UID: cmp.Or(s.Labels[crewletaiv1alpha1.CompanyUIDLabel], string(s.UID)), Digests: map[string]string{}}
	if err := json.Unmarshal(raw, &a.Settings); err != nil {
		return nil, fmt.Errorf("account Secret %s/%s: %s does not decode: %w", s.Namespace, s.Name, SettingsKey, err)
	}
	if a.Settings.BoxesNamespace == "" || a.Settings.Image == "" || a.Settings.MaxBoxes < 1 {
		return nil, fmt.Errorf("account Secret %s/%s: %s names no boxes namespace, image or box count",
			s.Namespace, s.Name, SettingsKey)
	}
	for key, value := range s.Data {
		if id, ok := strings.CutPrefix(key, DigestPrefix); ok && id != "" && validDigest(string(value)) {
			a.Digests[id] = string(value)
		}
	}
	return a, nil
}

// validDigest reports whether v is a hex SHA-256 as [Digest] writes it.
func validDigest(v string) bool {
	if len(v) != hex.EncodedLen(sha256.Size) {
		return false
	}
	_, err := hex.DecodeString(v)
	return err == nil && strings.ToLower(v) == v
}
