package chart_test

import (
	"maps"
	"testing"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

// companyNamespaceLabels are the labels the operator gives a namespace it
// creates for a company (ADR-0009), with the Pod Security level its policy
// requires.
func companyNamespaceLabels() map[string]string {
	labels := maps.Clone(managedBy)
	labels[companyLabel] = "acme"
	labels["crewlet.ai/company-namespace"] = "records"
	labels[podSecurityEnforce] = "restricted"
	return labels
}

// TestManagerCompanyNamespaces holds the manager to the namespaces it creates
// for a company and to what it writes over a whole namespace: a quota, limits
// and a policy that selects every pod go only into a namespace it created.
func TestManagerCompanyNamespaces(t *testing.T) {
	m := as(t, managerUser)
	awaitPolicy(t,
		func() error { return m.Create(ctx, &corev1.Namespace{Name: "await-namespaces", Labels: managedBy}) },
		func() { _ = admin.Delete(ctx, &corev1.Namespace{Name: "await-namespaces"}) })

	const msg = "the operator creates only a company's namespaces"
	t.Run("creates a company's namespace at the restricted level", func(t *testing.T) {
		expect(t, m.Create(ctx, &corev1.Namespace{Name: "acme-guarded", Labels: companyNamespaceLabels()}), "")
	})
	for name, mutate := range map[string]func(map[string]string){
		"unlabelled":            func(l map[string]string) { clear(l) },
		"without its company":   func(l map[string]string) { delete(l, companyLabel) },
		"without its namespace": func(l map[string]string) { delete(l, "crewlet.ai/company-namespace") },
		"at the baseline level": func(l map[string]string) { l[podSecurityEnforce] = "baseline" },
		"without a level":       func(l map[string]string) { delete(l, podSecurityEnforce) },
	} {
		t.Run("refuses a namespace "+name, func(t *testing.T) {
			labels := companyNamespaceLabels()
			mutate(labels)
			want := msg
			if len(labels) == 0 {
				want = "the operator writes only objects labelled app.kubernetes.io/managed-by=crewlet-operator"
			}
			expect(t, m.Create(ctx, &corev1.Namespace{Name: "acme-refused", Labels: labels}), want)
		})
	}

	t.Run("deletes only a namespace it labels", func(t *testing.T) {
		theirs := namespace(t, "someone-elses", nil)
		expect(t, m.Delete(ctx, theirs),
			"the operator changes or deletes only objects labelled app.kubernetes.io/managed-by=crewlet-operator")
		ours := &corev1.Namespace{Name: "acme-deleted", Labels: companyNamespaceLabels()}
		expect(t, m.Create(ctx, ours), "")
		expect(t, m.Delete(ctx, ours), "")
	})

	other := namespace(t, "not-a-company", nil).Name
	quota := func(ns string) *corev1.ResourceQuota {
		return &corev1.ResourceQuota{
			Namespace: ns, Name: "crewlet-company", Labels: managedBy,
			Spec: corev1.ResourceQuotaSpec{Hard: corev1.ResourceList{corev1.ResourcePods: resource.MustParse("0")}},
		}
	}
	limits := func(ns string) *corev1.LimitRange {
		return &corev1.LimitRange{
			Namespace: ns, Name: "crewlet-company", Labels: managedBy,
			Spec: corev1.LimitRangeSpec{Limits: []corev1.LimitRangeItem{{
				Type: corev1.LimitTypeContainer,
				Max:  corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("1Mi")},
			}}},
		}
	}
	denyAll := func(ns string) *networkingv1.NetworkPolicy {
		return &networkingv1.NetworkPolicy{
			Namespace: ns, Name: "crewlet-default-deny", Labels: managedBy,
			Spec: networkingv1.NetworkPolicySpec{
				PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress},
			},
		}
	}

	t.Run("writes a quota, limits and a policy over every pod in a company's namespace", func(t *testing.T) {
		expect(t, m.Create(ctx, quota("acme-guarded")), "")
		expect(t, m.Create(ctx, limits("acme-guarded")), "")
		expect(t, m.Create(ctx, denyAll("acme-guarded")), "")
	})

	t.Run("writes none of them in any other namespace", func(t *testing.T) {
		const guards = "the operator writes quotas and limits only in a namespace it created for a company"
		expect(t, m.Create(ctx, quota(other)), guards)
		expect(t, m.Create(ctx, limits(other)), guards)
		expect(t, m.Create(ctx, denyAll(other)), "the operator's NetworkPolicies select only a company's engine pods")
	})
}
