package render

import (
	"reflect"
	"testing"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/secretref"
	"github.com/crewlet/crewlet-operator/internal/secretsync"
)

// TestGooglePlayRendersItsAdminClientWhereNamed holds the Google Play
// Integration's optional OAuth client, which an admin signs in as to add
// agents' identities, to its oauth block: absent where unset, whatever the
// Google Cloud Integration's signInClient is, and where set the client ID and
// its secret as the store variable of its Secret key.
func TestGooglePlayRendersItsAdminClientWhereNamed(t *testing.T) {
	in := companyCaseNamed(t, sampleCompany).input(t)
	withGooglePlay(in)
	integration(in, sampleGoogleCloud).Spec.GoogleCloud.SignInClient = v1alpha1.GoogleOAuthClient{
		ClientID:        "123456789012-harborshared.apps.googleusercontent.com",
		ClientSecretRef: v1alpha1.SecretKeyReference{Name: "google-shared-oauth", Key: signInClientKey},
	}
	integrations, _ := renderTree(t, in)[keyIntegrations].(map[string]any)
	if _, named := integrations[VendorGooglePlay].(map[string]any)["oauth"]; named {
		t.Error("google_play names an OAuth client the Integration does not")
	}

	integration(in, caseGooglePlay).Spec.GooglePlay.OAuth = v1alpha1.GoogleOAuthClient{ClientID: signInClientID,
		ClientSecretRef: v1alpha1.SecretKeyReference{Name: signInOAuthName, Key: signInClientKey}}
	doc, err := Company(in)
	if err != nil {
		t.Fatal(err)
	}
	var refs []secretref.Key
	for _, k := range doc.Refs {
		if k.Name == signInOAuthName && k.Key == signInClientKey {
			refs = append(refs, k)
		}
	}
	if len(refs) != 1 {
		t.Fatalf("the client's secret is %d of the document's Refs, want one: %v", len(refs), doc.Refs)
	}
	want := map[string]any{keyOAuthClientID: signInClientID,
		keyOAuthClientSecret: "${" + secretsync.StoreName(refs[0]) + "}"}
	integrations, _ = renderTree(t, in)[keyIntegrations].(map[string]any)
	if got := integrations[VendorGooglePlay].(map[string]any)["oauth"]; !reflect.DeepEqual(got, want) {
		t.Errorf("google_play's oauth is %v, want %v", got, want)
	}
}
