package render

import (
	"reflect"
	"slices"
	"testing"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/engine/enginetest"
	"github.com/crewlet/crewlet-operator/internal/secretref"
	"github.com/crewlet/crewlet-operator/internal/secretsync"
)

// caseGoogleSignIn is the company case whose Play Console admin signs in as the
// Google Cloud Integration's signInClient, that Integration's name, and the
// client: its ID, and the Secret and key its secret is in.
const (
	caseGoogleSignIn  = "google-sign-in"
	signInGoogleCloud = "google-cloud"
	signInClientID    = "123456789012-harbor.apps.googleusercontent.com"
	signInOAuthName   = "google-oauth"
	signInClientKey   = "clientSecret"
)

// TestTheSignInClientIsRenderedBesideTheProvisioning holds the Google Cloud
// Integration's signInClient to google_cloud.sign_in_client, its secret
// written as the store name of its Secret key, and a Google Play Integration
// that names no client to a google_play block with no oauth, whose admin signs
// in as it.
func TestTheSignInClientIsRenderedBesideTheProvisioning(t *testing.T) {
	in := companyCaseNamed(t, caseGoogleSignIn).input(t)
	doc, err := Company(in)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(doc.Refs, func(k secretref.Key) bool {
		return k.Name == signInOAuthName && k.Key == signInClientKey
	})
	if i < 0 {
		t.Fatalf("the document's Refs %v do not carry the sign-in client's secret", doc.Refs)
	}
	integrations, _ := renderTree(t, in)[keyIntegrations].(map[string]any)
	cloud, _ := integrations[VendorGoogleCloud].(map[string]any)
	if got, want := cloud["sign_in_client"], map[string]any{
		keyOAuthClientID: signInClientID, keyOAuthClientSecret: "${" + secretsync.StoreName(doc.Refs[i]) + "}",
	}; !reflect.DeepEqual(got, want) {
		t.Errorf("integrations.google_cloud.sign_in_client is %v, want %v", got, want)
	}
	play, ok := integrations[VendorGooglePlay].(map[string]any)
	if !ok {
		t.Fatalf("the render writes no %s block", VendorGooglePlay)
	}
	if oauth, ok := play["oauth"]; ok {
		t.Errorf("integrations.google_play names oauth %v, want none: its admin signs in as the sign-in client", oauth)
	}
}

// TestContractThePlayAdminSignsInAsTheSignInClient has the engine's dry run
// admit a Google Play Integration beside the Google Cloud Integration's
// signInClient alone, one that names a client of its own, and one with
// neither, whose agents a person invites.
func TestContractThePlayAdminSignsInAsTheSignInClient(t *testing.T) {
	client := enginetest.Start(t).Client()
	for _, c := range []struct {
		name   string
		mutate func(*Input)
	}{
		{name: "the sign-in client alone", mutate: func(*Input) {}},
		{
			name: "a client of its own",
			mutate: func(in *Input) {
				integration(in, caseGooglePlay).Spec.GooglePlay.OAuth = v1alpha1.GoogleOAuthClient{
					ClientID:        "123456789012-harborplay.apps.googleusercontent.com",
					ClientSecretRef: v1alpha1.SecretKeyReference{Name: "google-play-oauth", Key: signInClientKey},
				}
			},
		},
		{
			name: "neither",
			mutate: func(in *Input) {
				integration(in, signInGoogleCloud).Spec.GoogleCloud.SignInClient = v1alpha1.GoogleOAuthClient{}
			},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := companyCaseNamed(t, caseGoogleSignIn).input(t)
			c.mutate(in)
			doc, err := Company(in)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := client.ApplyConfig(t.Context(), engine.ApplyRequest{Document: doc.YAML, DryRun: true}); err != nil {
				t.Errorf("the dry run refused the document: %v", err)
			}
		})
	}
}
