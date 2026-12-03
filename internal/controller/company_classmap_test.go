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
// token the image the data pods would run carries a version tag unless it is
// the class's own image. A version a Company named that is no version is
// refused, whether the class allows the override now or not: one still running
// after the class stopped allowing it is no platform reference either.
func TestUnderNoneACompanyNamesAVersion(t *testing.T) {
	const own = "ghcr.io/crewlet/crewlet:main"
	for name, c := range map[string]struct {
		allow   *bool
		image   string
		refused bool
	}{
		"the class's own main":                           {nil, own, false},
		"a named v1, the override allowed":               {new(true), withTag(own, "v1"), true},
		"a named V1.0.0":                                 {new(true), withTag(own, "V1.0.0"), true},
		"a named v1.0.0_1":                               {new(true), withTag(own, "v1.0.0_1"), true},
		"a named v01.0":                                  {new(true), withTag(own, "v01.0"), true},
		"a named latest":                                 {new(true), withTag(own, "latest"), true},
		"a named v1.2.0":                                 {new(true), withTag(own, "v1.2.0"), false},
		"the override unset: the class's own image":      {nil, own, false},
		"the override off: the class's own image":        {new(false), own, false},
		"the override off: a named latest still running": {new(false), withTag(own, "latest"), true},
		"the override unset: a named v1.0 still running": {nil, withTag(own, "v1.0"), true},
	} {
		class := &crewletaiv1alpha1.EngineClass{Name: "tier-a"}
		class.Spec.AccessToken = crewletaiv1alpha1.AccessTokenNone
		class.Spec.Engine.Image = own
		class.Spec.Engine.AllowVersionOverride = c.allow
		refusal := digestTokensRefusal(class, c.image)
		if got := refusal != nil; got != c.refused {
			t.Errorf("%s: %s answered %+v, want refused %v", name, c.image, refusal, c.refused)
		}
		if refusal != nil && refusal.reason != crewletaiv1alpha1.ReasonAccessTokenModeUnsupported {
			t.Errorf("%s: refused as %s, want AccessTokenModeUnsupported", name, refusal.reason)
		}
	}
}
