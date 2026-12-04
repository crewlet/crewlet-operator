package crd_test

import (
	"testing"

	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"

	v1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// boxService gives a class per-company namespaces and a box service with the
// fields the API requires, then mutate's changes.
func boxService(mutate ...func(*v1.BoxServiceSettings)) func(*v1.EngineClass) {
	return func(c *v1.EngineClass) {
		perCompany()(c)
		c.Spec.BoxService = v1.BoxServiceSettings{
			Namespace: "crewlet-sandboxd", ServiceName: "crewlet-sandboxd", Image: "registry.example.com/box:v1",
		}
		for _, m := range mutate {
			m(&c.Spec.BoxService)
		}
	}
}

// TestEngineClassBoxService holds every rule on a class's spec.boxService:
// it needs per-company namespaces, names a namespace, a Service and an image,
// and sizes a box, if at all, no smaller than a harness runs in.
func TestEngineClassBoxService(t *testing.T) {
	quantity := func(s string) *resource.Quantity { q := resource.MustParse(s); return &q }
	size := func(box v1.BoxSize) func(*v1.BoxServiceSettings) {
		return func(s *v1.BoxServiceSettings) { s.Box = box }
	}
	runCreateCases(t, engineClass, []createCase[*v1.EngineClass]{
		{name: "a box service with its required fields is accepted", mutate: boxService()},
		{
			name: "every field at its bound is accepted",
			mutate: boxService(func(s *v1.BoxServiceSettings) {
				s.Port, s.RuntimeClassName, s.MaxBoxesPerCompany, s.TokenRotationSeconds = 65535, "runsc", 64, 86400
				s.Box = v1.BoxSize{CPU: quantity("100m"), Memory: quantity("512Mi"), EphemeralStorage: quantity("1Gi")}
			}),
		},
		{
			name: "a box service without per-company namespaces is refused",
			mutate: func(c *v1.EngineClass) {
				boxService()(c)
				c.Spec.Namespaces = v1.CompanyNamespaces{Mode: v1.CompanyNamespacesShared}
				c.Spec.NetworkPolicy.Egress.ExceptCIDRs = nil
			},
			want: "boxService needs namespaces mode PerCompany",
		},
		{
			name:   "a box service without a namespace is refused",
			mutate: boxService(func(s *v1.BoxServiceSettings) { s.Namespace = "" }),
			want:   "spec.boxService.namespace: Required value",
		},
		{
			name:   "a namespace that is no DNS label is refused",
			mutate: boxService(func(s *v1.BoxServiceSettings) { s.Namespace = "Boxes" }),
			want:   "spec.boxService.namespace in body should match",
		},
		{
			name:   "a box service without a Service is refused",
			mutate: boxService(func(s *v1.BoxServiceSettings) { s.ServiceName = "" }),
			want:   "spec.boxService.serviceName: Required value",
		},
		{
			name:   "a Service name that starts with a digit is refused",
			mutate: boxService(func(s *v1.BoxServiceSettings) { s.ServiceName = "1boxes" }),
			want:   "spec.boxService.serviceName in body should match",
		},
		{
			name:   "a box service without an image is refused",
			mutate: boxService(func(s *v1.BoxServiceSettings) { s.Image = "" }),
			want:   "spec.boxService.image: Required value",
		},
		{
			name:   "port 0 is refused",
			mutate: boxService(func(s *v1.BoxServiceSettings) { s.Port = -1 }),
			want:   "spec.boxService.port in body should be greater than or equal to 1",
		},
		{
			name:   "a port past 65535 is refused",
			mutate: boxService(func(s *v1.BoxServiceSettings) { s.Port = 65536 }),
			want:   "should be less than or equal to 65535",
		},
		{
			name:   "a RuntimeClass name with capitals is refused",
			mutate: boxService(func(s *v1.BoxServiceSettings) { s.RuntimeClassName = "gVisor" }),
			want:   "runtimeClassName must be a RuntimeClass's name",
		},
		{
			name:   "a box below 100m of CPU is refused",
			mutate: boxService(size(v1.BoxSize{CPU: quantity("99m")})),
			want:   "box.cpu must be at least 100m",
		},
		{
			name:   "a box below 512Mi of memory is refused",
			mutate: boxService(size(v1.BoxSize{Memory: quantity("511Mi")})),
			want:   "box.memory must be at least 512Mi",
		},
		{
			name:   "a box below 1Gi of disk is refused",
			mutate: boxService(size(v1.BoxSize{EphemeralStorage: quantity("1023Mi")})),
			want:   "box.ephemeralStorage must be at least 1Gi",
		},
		{
			name:   "no boxes for a company is refused",
			mutate: boxService(func(s *v1.BoxServiceSettings) { s.MaxBoxesPerCompany = -1 }),
			want:   "spec.boxService.maxBoxesPerCompany in body should be greater than or equal to 1",
		},
		{
			name:   "more than 64 boxes for a company is refused",
			mutate: boxService(func(s *v1.BoxServiceSettings) { s.MaxBoxesPerCompany = 65 }),
			want:   "should be less than or equal to 64",
		},
		{
			name:   "a rotation shorter than a day is refused",
			mutate: boxService(func(s *v1.BoxServiceSettings) { s.TokenRotationSeconds = 86399 }),
			want:   "should be greater than or equal to 86400",
		},
	})

	// A typed client never sends an empty box (the empty struct is omitted),
	// so it is written as a manifest would write it.
	class := engineClass("", "empty-box")
	boxService()(class)
	content, err := runtime.DefaultUnstructuredConverter.ToUnstructured(class)
	if err != nil {
		t.Fatal(err)
	}
	empty := &unstructured.Unstructured{Object: content}
	empty.SetGroupVersionKind(v1.GroupVersion.WithKind("EngineClass"))
	if err := unstructured.SetNestedMap(empty.Object, map[string]any{}, "spec", "boxService", "box"); err != nil {
		t.Fatal(err)
	}
	expect(t, k8sClient.Create(ctx, empty), "spec.boxService.box in body should have at least 1 properties")
}
