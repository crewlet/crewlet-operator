package controller

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// The workload namespace and another Company's namespace of the spec below.
const (
	placeWorkload = "co-orbit"
	placeOther    = "other-records"
)

// TestTheEngineRunsWhereStatusNamesItsWorkloadNamespace places a Company's
// engine in its workload namespace once status.namespaces names one: its
// address, its objects' owner references and how the operator knows them.
func TestTheEngineRunsWhereStatusNamesItsWorkloadNamespace(t *testing.T) {
	t.Parallel()
	own := &crewletaiv1alpha1.Company{Namespace: recordsNS, Name: "orbit", UID: "u1"}
	if engineNamespace(own) != recordsNS || runsElsewhere(own) || len(ownerReferences(own)) != 1 {
		t.Errorf("a Company without namespaces runs in %q (elsewhere %v), owning with %d references",
			engineNamespace(own), runsElsewhere(own), len(ownerReferences(own)))
	}

	moved := own.DeepCopy()
	moved.Status.Namespaces.Workload = placeWorkload
	if engineNamespace(moved) != placeWorkload || !runsElsewhere(moved) {
		t.Errorf("a Company with a workload namespace runs in %q", engineNamespace(moved))
	}
	if refs := ownerReferences(moved); len(refs) != 0 {
		t.Errorf("an object of the workload namespace gets %d owner references, want none", len(refs))
	}
	if got := apiURL(moved); got != "http://orbit-engine.co-orbit.svc:8080" {
		t.Errorf("the engine's API is at %q", got)
	}
	if _, ok := labelsFor(moved, componentData)[crewletaiv1alpha1.CompanyNamespaceLabel]; !ok {
		t.Error("an object of the workload namespace carries no Company namespace label")
	}
	if _, ok := labelsFor(own, componentData)[crewletaiv1alpha1.CompanyNamespaceLabel]; ok {
		t.Error("an object of the Company's namespace carries a Company namespace label")
	}

	ours := &metav1.ObjectMeta{Namespace: placeWorkload, Labels: labelsFor(moved, componentData)}
	if !controlledBy(ours, moved) {
		t.Error("the operator does not know its own object in the workload namespace")
	}
	for name, obj := range map[string]*metav1.ObjectMeta{
		"of another namespace": {Namespace: "elsewhere", Labels: labelsFor(moved, componentData)},
		"of another Company's namespace": {Namespace: placeWorkload, Labels: labelsFor(&crewletaiv1alpha1.Company{
			Namespace: placeOther, Name: "orbit", Status: moved.Status}, componentData)},
		"unlabelled": {Namespace: placeWorkload},
	} {
		if controlledBy(obj, moved) {
			t.Errorf("an object %s counts as the Company's", name)
		}
	}
	if key := companyOf(&metav1.PartialObjectMetadata{ObjectMeta: *ours}, "orbit"); key.Namespace != recordsNS {
		t.Errorf("an object of the workload namespace maps to the Company in %q", key.Namespace)
	}
}
