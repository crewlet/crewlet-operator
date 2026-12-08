package render

import (
	"reflect"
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
