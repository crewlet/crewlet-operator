package controller

import (
	"context"
	"slices"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// TestAClassChangeQueuesTheCompaniesItGoverns: an EngineClass change queues
// the Companies that name it or none, and those whose template was written
// under it whatever they name now, since its switch to None withdraws their
// token (governingClass); a Company it never ran is not queued.
func TestAClassChangeQueuesTheCompaniesItGoverns(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := crewletaiv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	company := func(name, names, writtenUnder string) *crewletaiv1alpha1.Company {
		c := &crewletaiv1alpha1.Company{Namespace: "tenant", Name: name}
		c.Spec.EngineClassName = names
		c.Status.APITokens.ClassName = writtenUnder
		return c
	}
	const changed = "tier-a"
	reader := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		company("names-it", changed, changed),
		company("names-none", "", ""),
		company("moved-away", "no-such-class", changed),
		company("elsewhere", "tier-b", "tier-b"),
	).Build()
	r := &CompanyReconciler{Client: reader}
	requests := r.companiesOfClass(context.Background(), &crewletaiv1alpha1.EngineClass{Name: changed})
	got := make([]string, 0, len(requests))
	for _, request := range requests {
		got = append(got, request.Name)
	}
	slices.Sort(got)
	if want := []string{"moved-away", "names-it", "names-none"}; !slices.Equal(got, want) {
		t.Errorf("a change of EngineClass %s queues %v, want %v", changed, got, want)
	}
}

// TestOneParserReadsEveryVersion: the downgrade floor and the token-digest
// gate read versions with semver alone, which takes two parts as X.Y.0 and
// refuses what is no version.
func TestOneParserReadsEveryVersion(t *testing.T) {
	for tag, want := range map[string]string{
		"v1.2.3": "1.2.3", "2.0.1": "2.0.1", "v1.0": "1.0.0", "1.0": "1.0.0", "v1.1.0-rc.1": "1.1.0-rc.1",
		"v1": "", "V1.0.0": "", "v1.0.0_1": "", "v01.0": "", "main": "", "": "",
	} {
		got := semver(tag)
		switch {
		case want == "" && got != nil:
			t.Errorf("semver(%q) = %s, want no version", tag, got)
		case want != "" && (got == nil || got.String() != want):
			t.Errorf("semver(%q) = %v, want %s", tag, got, want)
		}
	}
	if !semver("v1.1.0-rc.1").LessThan(minDigestTokenVersion) {
		t.Error("v1.1.0-rc.1 does not order before v1.1.0")
	}
	class := &crewletaiv1alpha1.EngineClass{Name: "tier-a"}
	class.Spec.Engine.Image = "ghcr.io/crewlet/crewlet:v1.0"
	if _, refusal := engineImage(&crewletaiv1alpha1.Company{}, class, "v1.2.0"); refusal == nil ||
		refusal.reason != crewletaiv1alpha1.ReasonDowngradeRefused {
		t.Errorf("v1.0 under a v1.2.0 floor answered %+v, want DowngradeRefused", refusal)
	}
}

// TestUnderNoneACompanyNamesAVersion: under a class that publishes no access
// token a version a Company names must be one (fail closed); only the class's
// own reference may be a tag that is no version.
func TestUnderNoneACompanyNamesAVersion(t *testing.T) {
	class := &crewletaiv1alpha1.EngineClass{Name: "tier-a"}
	class.Spec.AccessToken = crewletaiv1alpha1.AccessTokenNone
	class.Spec.Engine.AllowVersionOverride = new(true)
	for _, named := range []string{"v1", "V1.0.0", "v1.0.0_1", "v01.0", "main"} {
		c := &crewletaiv1alpha1.Company{}
		c.Spec.Runtime.Version = named
		if refusal := digestTokensRefusal(c, class, withTag("ghcr.io/crewlet/crewlet", named)); refusal == nil ||
			refusal.reason != crewletaiv1alpha1.ReasonAccessTokenModeUnsupported {
			t.Errorf("spec.runtime.version %q answered %+v, want AccessTokenModeUnsupported", named, refusal)
		}
	}
	if refusal := digestTokensRefusal(&crewletaiv1alpha1.Company{}, class, "ghcr.io/crewlet/crewlet:main"); refusal != nil {
		t.Errorf("the class's own main tag was refused: %+v", refusal)
	}
}
