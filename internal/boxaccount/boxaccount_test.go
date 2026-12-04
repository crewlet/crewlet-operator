package boxaccount

import (
	"encoding/json"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// account is an account Secret holding settings and the digests of tokens.
func account(t *testing.T, settings *Settings, tokens map[string]string) *corev1.Secret {
	t.Helper()
	raw, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	s := &corev1.Secret{Namespace: "boxes", Name: "tenants.nimbus", Data: map[string][]byte{SettingsKey: raw}}
	for id, token := range tokens {
		s.Data[DigestPrefix+id] = []byte(Digest(token))
	}
	return s
}

// settings are the settings of a company with one box.
func settings() *Settings {
	return &Settings{
		BoxesNamespace: "co-nimbus-box", Image: "registry.example.com/box:v1", RuntimeClassName: "gvisor",
		CPU: resource.MustParse("1"), Memory: resource.MustParse("2Gi"), EphemeralStorage: resource.MustParse("10Gi"),
		MaxBoxes: 1,
	}
}

// TestAnAccountAcceptsTheTokensItHoldsTheDigestsOf holds an account to
// accepting exactly the tokens whose digests it holds, never a digest
// presented as a token, and reading its settings as the operator wrote them.
//
// Mutation: compare the presented token with the stored value itself, and
// the digest is accepted while every token is refused.
func TestAnAccountAcceptsTheTokensItHoldsTheDigestsOf(t *testing.T) {
	a, err := Parse(account(t, settings(), map[string]string{"old": "token-old", "new": "token-new"}))
	if err != nil {
		t.Fatal(err)
	}
	if a.Name != "tenants.nimbus" {
		t.Errorf("the account is named %q, want its Secret's name", a.Name)
	}
	for _, token := range []string{"token-old", "token-new"} {
		if !a.Accepts(token) {
			t.Errorf("the account refuses %q, whose digest it holds", token)
		}
	}
	for _, token := range []string{"", "token-other", Digest("token-old"), "token-old "} {
		if a.Accepts(token) {
			t.Errorf("the account accepts %q, whose digest it does not hold", token)
		}
	}
	want := settings()
	if got := &a.Settings; got.BoxesNamespace != want.BoxesNamespace || got.Image != want.Image ||
		got.RuntimeClassName != want.RuntimeClassName || got.MaxBoxes != want.MaxBoxes ||
		got.CPU.Cmp(want.CPU) != 0 || got.Memory.Cmp(want.Memory) != 0 || got.EphemeralStorage.Cmp(want.EphemeralStorage) != 0 {
		t.Errorf("the settings read back as %+v, want %+v", got, want)
	}
}

// TestAnAccountIgnoresWhatIsNoDigest holds Parse to taking only well-formed
// digests under the digest prefix: a key of another name, an upper-case or
// short value, and an empty id are no token's.
func TestAnAccountIgnoresWhatIsNoDigest(t *testing.T) {
	s := account(t, settings(), nil)
	s.Data["token"] = []byte(Digest("plain"))
	s.Data[DigestPrefix+"upper"] = []byte(strings.ToUpper(Digest("upper")))
	s.Data[DigestPrefix+"short"] = []byte(Digest("short")[:10])
	s.Data[DigestPrefix] = []byte(Digest("noid"))
	a, err := Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Digests) != 0 {
		t.Errorf("the account took %v as digests", a.Digests)
	}
	for _, token := range []string{"plain", "upper", "short", "noid"} {
		if a.Accepts(token) {
			t.Errorf("the account accepts %q", token)
		}
	}
}

// TestAnAccountWithoutWhereToMakeBoxesIsRefused holds Parse to refusing an
// account no box could be made for.
func TestAnAccountWithoutWhereToMakeBoxesIsRefused(t *testing.T) {
	for name, mutate := range map[string]func(*corev1.Secret){
		"no settings":         func(s *corev1.Secret) { delete(s.Data, SettingsKey) },
		"settings not JSON":   func(s *corev1.Secret) { s.Data[SettingsKey] = []byte("{") },
		"no boxes namespace":  func(s *corev1.Secret) { s.Data[SettingsKey] = []byte(`{"image": "i", "maxBoxes": 1}`) },
		"no image":            func(s *corev1.Secret) { s.Data[SettingsKey] = []byte(`{"boxesNamespace": "b", "maxBoxes": 1}`) },
		"no boxes to be made": func(s *corev1.Secret) { s.Data[SettingsKey] = []byte(`{"boxesNamespace": "b", "image": "i"}`) },
	} {
		t.Run(name, func(t *testing.T) {
			s := account(t, settings(), nil)
			mutate(s)
			if _, err := Parse(s); err == nil {
				t.Error("Parse took it")
			}
		})
	}
}

// TestAnAccountIsTheCompanysByItsUID holds an account's UID to the Company's
// the operator labels its Secret with, and to the Secret's own where there is
// no such label, so a Company created again under the same name is a new
// account whose totals start over.
//
// Mutation: take the Secret's UID alone, and an account re-created by the
// operator under the same Company reads as a new one.
func TestAnAccountIsTheCompanysByItsUID(t *testing.T) {
	s := account(t, settings(), nil)
	s.UID = "secret-uid"
	a, err := Parse(s)
	if err != nil || a.UID != "secret-uid" {
		t.Errorf("an account Secret with no Company's UID reads as UID %q (%v), want the Secret's", a.UID, err)
	}
	s.Labels = map[string]string{crewletaiv1alpha1.CompanyUIDLabel: "company-uid"}
	if a, err := Parse(s); err != nil || a.UID != "company-uid" {
		t.Errorf("an account Secret of a Company reads as UID %q (%v), want the Company's", a.UID, err)
	}
}
