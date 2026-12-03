package render

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

// The problems a refused founder seed names, as the render words them.
const (
	notBareAddress = "not a bare email address"
	notUUIDv7      = "UUIDv7"
	notRandomBytes = "32 random bytes"
)

// TestBootstrapSeedsTheFounderByDigest holds api.auth.founder to what the
// engine reads: the address, the seat and the link's id as written, and the
// link secret's SHA-256, never the secret.
func TestBootstrapSeedsTheFounderByDigest(t *testing.T) {
	c := bootstrapCases()[0]
	c.founder = &testFounder
	doc, err := Bootstrap(c.input(t))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(doc.YAML), testFounder.Secret) {
		t.Fatalf("the crewlet.yaml holds the founder link's secret:\n%s", doc.YAML)
	}
	var got struct {
		API struct {
			Auth struct {
				Founder map[string]any `json:"founder"`
			} `json:"auth"`
		} `json:"api"`
	}
	if err := yaml.Unmarshal(doc.YAML, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		founderEmail: testFounder.Email, "seat": testFounder.Seat, founderInvitationID: testFounder.InvitationID,
		"invitation_sha256": digest(testFounder.Secret),
	}
	if !reflect.DeepEqual(got.API.Auth.Founder, want) {
		t.Errorf("api.auth.founder = %v, want %v", got.API.Auth.Founder, want)
	}
}

// TestBootstrapRefusesAFounderSeedTheEngineWouldNotTake: each seed the engine
// refuses to start on, or whose link it would never admit, is refused at
// render with the problem named and no value of the seed in the error.
func TestBootstrapRefusesAFounderSeedTheEngineWouldNotTake(t *testing.T) {
	for _, c := range []struct {
		name   string
		mutate func(*FounderInvitation)
		says   string
	}{
		{"a display name", func(f *FounderInvitation) { f.Email = "Founder <founder@acme.example>" }, notBareAddress},
		{"no domain", func(f *FounderInvitation) { f.Email = "nobody.acme.example" }, notBareAddress},
		{"space around it", func(f *FounderInvitation) { f.Email = " founder@acme.example" }, notBareAddress},
		{"a reference", func(f *FounderInvitation) { f.Email = "${USER}@acme.example" }, "${NAME} reference"},
		{"an uppercase id", func(f *FounderInvitation) { f.InvitationID = strings.ToUpper(f.InvitationID) }, notUUIDv7},
		{"a version 4 id", func(f *FounderInvitation) { f.InvitationID = "0f8fad5b-d9cb-469f-a165-70867728950e" }, notUUIDv7},
		{"an id in braces", func(f *FounderInvitation) { f.InvitationID = "{" + f.InvitationID + "}" }, notUUIDv7},
		{"a short secret", func(f *FounderInvitation) { f.Secret = f.Secret[:42] }, notRandomBytes},
		{"a padded secret", func(f *FounderInvitation) { f.Secret += "=" }, notRandomBytes},
		{"a standard base64 secret", func(f *FounderInvitation) { f.Secret = strings.Repeat("+", 43) }, notRandomBytes},
		{"the operate credential", func(f *FounderInvitation) { f.Secret = testFounderOperate }, "operate credential"},
	} {
		t.Run(c.name, func(t *testing.T) {
			bc := bootstrapCases()[0]
			founder := testFounder
			c.mutate(&founder)
			bc.founder = &founder
			bc.operate = testOperateSources
			in := bc.input(t)
			in.OperateCredential = testFounderOperate
			_, err := Bootstrap(in)
			var invalid *FounderSeedError
			if !errors.Is(err, ErrFounderSeedInvalid) || !errors.As(err, &invalid) {
				t.Fatalf("Bootstrap() = %v, want a *FounderSeedError", err)
			}
			if !strings.Contains(err.Error(), c.says) {
				t.Errorf("Bootstrap() = %v, want it to say %q", err, c.says)
			}
			if strings.Contains(err.Error(), founder.Secret) || strings.Contains(err.Error(), founder.Email) {
				t.Errorf("the refusal quotes a value of the seed: %v", err)
			}
		})
	}
}

// testFounderOperate is the operate credential of the refusal cases, shaped as
// a founder link's secret, so that one seed can be both.
const testFounderOperate = "BBECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"
