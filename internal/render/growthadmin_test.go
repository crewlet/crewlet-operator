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
// agents' identities, to its oauth block: absent where unset, and where set
// the client ID and its secret as one store variable it and an AdMob
// Integration of the same client share, the Secret key pushed once.
func TestGooglePlayRendersItsAdminClientWhereNamed(t *testing.T) {
	in := companyCaseNamed(t, sampleCompany).input(t)
	withGooglePlay(in)
	withAdMob(in)
	integrations, _ := renderTree(t, in)[keyIntegrations].(map[string]any)
	if _, named := integrations[VendorGooglePlay].(map[string]any)["oauth"]; named {
		t.Error("google_play names an OAuth client the Integration does not")
	}

	integration(in, caseGooglePlay).Spec.GooglePlay.OAuth = v1alpha1.GoogleOAuthClient{ClientID: adMobClientID,
		ClientSecretRef: v1alpha1.SecretKeyReference{Name: adMobOAuthName, Key: adMobOAuthKey}}
	doc, err := Company(in)
	if err != nil {
		t.Fatal(err)
	}
	var refs []secretref.Key
	for _, k := range doc.Refs {
		if k.Name == adMobOAuthName && k.Key == adMobOAuthKey {
			refs = append(refs, k)
		}
	}
	if len(refs) != 1 {
		t.Fatalf("the client's secret is %d of the document's Refs, want one: %v", len(refs), doc.Refs)
	}
	want := map[string]any{keyOAuthClientID: adMobClientID,
		keyOAuthClientSecret: "${" + secretsync.StoreName(refs[0]) + "}"}
	integrations, _ = renderTree(t, in)[keyIntegrations].(map[string]any)
	for _, vendor := range []string{VendorGooglePlay, VendorAdMob} {
		if got := integrations[vendor].(map[string]any)["oauth"]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s's oauth is %v, want %v", vendor, got, want)
		}
	}
}
