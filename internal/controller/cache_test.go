package controller

import (
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/event"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// TestCacheKeepsNoSecretValue: a Secret created with kubectl apply carries
// its whole data in an annotation, which the metadata cache would otherwise
// hold for every Secret of the cluster.
func TestCacheKeepsNoSecretValue(t *testing.T) {
	var transform cache.ByObject
	for obj, by := range CacheOptions().ByObject {
		if _, ok := obj.(*corev1.Secret); ok {
			transform = by
		}
	}
	if transform.Transform == nil {
		t.Fatal("Secrets are cached without a transform")
	}
	in := &metav1.PartialObjectMetadata{
		Name: "slack",
		Annotations: map[string]string{
			corev1.LastAppliedConfigAnnotation: `{"data":{"botToken":"eG94Yi0x"}}`,
			"team":                             "growth",
		},
		ManagedFields: []metav1.ManagedFieldsEntry{{Manager: "kubectl"}},
	}
	out, err := transform.Transform(in)
	if err != nil {
		t.Fatal(err)
	}
	got := out.(*metav1.PartialObjectMetadata)
	if _, kept := got.Annotations[corev1.LastAppliedConfigAnnotation]; kept {
		t.Error("the last-applied-configuration annotation, which holds the Secret's data, is cached")
	}
	if got.Annotations["team"] != "growth" {
		t.Errorf("annotations = %v: an annotation of the user's own was dropped", got.Annotations)
	}
	if got.ManagedFields != nil {
		t.Error("managedFields are cached")
	}
}

// TestCacheHoldsTheStatefulSetsTheOperatorManages: the StatefulSet informer
// is restricted by label, so the data StatefulSet must carry it.
func TestCacheHoldsTheStatefulSetsTheOperatorManages(t *testing.T) {
	var selector labels.Selector
	for obj, by := range CacheOptions().ByObject {
		if _, ok := obj.(*appsv1.StatefulSet); ok {
			selector = by.Label
		}
	}
	if selector == nil {
		t.Fatal("StatefulSets are cached without a label selector")
	}
	c := &crewletaiv1alpha1.Company{}
	c.Name = companyName
	if !selector.Matches(labels.Set(labelsFor(c, componentData))) {
		t.Errorf("the cache's selector %s does not match the data StatefulSet's labels", selector)
	}
}

// TestCacheHoldsTheQuotasTheOperatorManages: the ResourceQuota informer is
// restricted by label, so the guard quotas must carry it.
func TestCacheHoldsTheQuotasTheOperatorManages(t *testing.T) {
	var selector labels.Selector
	for obj, by := range CacheOptions().ByObject {
		if _, ok := obj.(*corev1.ResourceQuota); ok {
			selector = by.Label
		}
	}
	if selector == nil {
		t.Fatal("ResourceQuotas are cached without a label selector")
	}
	c := &crewletaiv1alpha1.Company{}
	c.Name = companyName
	for _, component := range []string{crewletaiv1alpha1.NamespaceComponentWorkload, crewletaiv1alpha1.NamespaceComponentBoxes} {
		if !selector.Matches(labels.Set(guardLabels(c, component))) {
			t.Errorf("the cache's selector %s does not match the %s quota's labels", selector, component)
		}
	}
}

// TestAQuotaStatusAloneReconcilesNothing: the quota controller rewrites a
// boxes namespace's quota status at every box pod's start and end.
func TestAQuotaStatusAloneReconcilesNothing(t *testing.T) {
	quota := func(mutate func(*corev1.ResourceQuota)) *corev1.ResourceQuota {
		q := &corev1.ResourceQuota{
			Name: namespaceGuardName, Namespace: "acme-box", ResourceVersion: "7",
			Labels: map[string]string{managedByLabel: FieldOwner},
			Spec:   corev1.ResourceQuotaSpec{Hard: corev1.ResourceList{corev1.ResourcePods: resource.MustParse("10")}},
			Status: corev1.ResourceQuotaStatus{
				Hard: corev1.ResourceList{corev1.ResourcePods: resource.MustParse("10")},
				Used: corev1.ResourceList{corev1.ResourcePods: resource.MustParse("2")},
			},
		}
		if mutate != nil {
			mutate(q)
		}
		return q
	}
	p := quotaChanged()
	old := quota(nil)
	if !p.Create(event.CreateEvent{Object: old}) || !p.Delete(event.DeleteEvent{Object: old}) {
		t.Error("a quota created or deleted does not reconcile its Company")
	}
	for _, tc := range []struct {
		name   string
		mutate func(*corev1.ResourceQuota)
		passes bool
	}{
		{"its status alone", func(q *corev1.ResourceQuota) {
			q.ResourceVersion = "8"
			q.Status.Used = corev1.ResourceList{corev1.ResourcePods: resource.MustParse("3")}
		}, false},
		{"its spec", func(q *corev1.ResourceQuota) {
			q.Spec.Hard = corev1.ResourceList{corev1.ResourcePods: resource.MustParse("100")}
		}, true},
		{"its scopes", func(q *corev1.ResourceQuota) {
			q.Spec.Scopes = []corev1.ResourceQuotaScope{corev1.ResourceQuotaScopeBestEffort}
		}, true},
		{"its labels", func(q *corev1.ResourceQuota) { q.Labels = map[string]string{"example.com/edited": "a"} }, true},
		{"its annotations", func(q *corev1.ResourceQuota) { q.Annotations = map[string]string{"example.com/by": "b"} }, true},
		{"its finalizers", func(q *corev1.ResourceQuota) { q.Finalizers = []string{"example.com/hold"} }, true},
		{"its deletion", func(q *corev1.ResourceQuota) {
			now := metav1.Now()
			q.DeletionTimestamp = &now
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := p.Update(event.UpdateEvent{ObjectOld: old, ObjectNew: quota(tc.mutate)}); got != tc.passes {
				t.Errorf("an update of %s passes = %t, want %t", tc.name, got, tc.passes)
			}
		})
	}
}

func TestLimitsSeeOnlyCreationsAndDeletions(t *testing.T) {
	p := createdOrDeleted()
	seat := &crewletaiv1alpha1.Seat{}
	if !p.Create(event.CreateEvent{Object: seat}) || !p.Delete(event.DeleteEvent{Object: seat}) {
		t.Error("a Seat created or deleted does not reach the limits")
	}
	if p.Update(event.UpdateEvent{ObjectOld: seat, ObjectNew: seat}) {
		t.Error("a Seat's update, which cannot change how many there are, re-runs its Company")
	}
}
