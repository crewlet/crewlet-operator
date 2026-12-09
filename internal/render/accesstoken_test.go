package render

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// TestBootstrapGivesTheAccessTokenOnlyWhereTheClassPublishesOne holds
// api.auth.tokens to the class's spec.accessToken: the operator's token and
// the access token by default and under Publish, and the operator's alone
// under None, whatever access token the operator was handed.
func TestBootstrapGivesTheAccessTokenOnlyWhereTheClassPublishesOne(t *testing.T) {
	for _, c := range []struct {
		policy v1alpha1.AccessTokenPolicy
		want   []string
	}{
		{"", []string{TokenOperator, TokenAccess}},
		{v1alpha1.AccessTokenPublish, []string{TokenOperator, TokenAccess}},
		{v1alpha1.AccessTokenNone, []string{TokenOperator}},
	} {
		t.Run(string(c.policy), func(t *testing.T) {
			in := bootstrapCases()[0].input(t)
			in.Class.Spec.AccessToken = c.policy
			doc, err := Bootstrap(in)
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				API struct {
					Auth struct {
						Tokens []struct {
							ID     string   `json:"id"`
							Grants []string `json:"grants"`
						} `json:"tokens"`
					} `json:"auth"`
				} `json:"api"`
			}
			if err := yaml.Unmarshal(doc.YAML, &got); err != nil {
				t.Fatal(err)
			}
			ids := make([]string, 0, len(got.API.Auth.Tokens))
			for _, token := range got.API.Auth.Tokens {
				ids = append(ids, token.ID)
			}
			if !reflect.DeepEqual(ids, c.want) {
				t.Errorf("api.auth.tokens = %v, want %v", ids, c.want)
			}
		})
	}
}

// TestBootstrapUnderForbiddenAdminTokensNamesNoToken holds a class that
// forbids admin tokens to an api.auth with no token and no company writer,
// even for a Company under Enforce, whatever tokens the operator was handed.
func TestBootstrapUnderForbiddenAdminTokensNamesNoToken(t *testing.T) {
	in := forbiddenInput(t)
	in.Company.Spec.Config.ManagementPolicy = v1alpha1.ManagementPolicyEnforce
	doc, err := Bootstrap(in)
	if err != nil {
		t.Fatal(err)
	}
	leaves := flatten(t, doc.YAML)
	for path := range leaves {
		if strings.HasPrefix(path, "api.auth.tokens") || strings.HasPrefix(path, "api.auth.company_writers") {
			t.Errorf("%s = %v, want no API token and no company writer", path, leaves[path])
		}
	}
	for _, token := range []string{testTokens.Operator, testTokens.Access, digest(testTokens.Operator)} {
		if strings.Contains(string(doc.YAML), token) {
			t.Errorf("crewlet.yaml holds an API token or its digest: %q", token)
		}
	}
	if leaves["api.auth.founder.seat"] != testFounder.Seat {
		t.Errorf("api.auth.founder.seat = %v, want %s", leaves["api.auth.founder.seat"], testFounder.Seat)
	}
}

// TestBootstrapUnderForbiddenAdminTokensNeedsAFounder pins that a class that
// forbids admin tokens renders nothing for a Company with no founder seed,
// which Crewlet would refuse to start.
func TestBootstrapUnderForbiddenAdminTokensNeedsAFounder(t *testing.T) {
	in := forbiddenInput(t)
	in.Founder = nil
	if _, err := Bootstrap(in); !errors.Is(err, ErrFounderSeedRequired) {
		t.Errorf("Bootstrap() = %v, want ErrFounderSeedRequired", err)
	}
}

// forbiddenInput is the input of the bootstrap case whose class forbids admin
// tokens.
func forbiddenInput(t *testing.T) *BootstrapInput {
	t.Helper()
	cases := bootstrapCases()
	for i := range cases {
		if cases[i].name == caseNoAdminTokens {
			return cases[i].input(t)
		}
	}
	t.Fatalf("no bootstrap case %s", caseNoAdminTokens)
	return nil
}
