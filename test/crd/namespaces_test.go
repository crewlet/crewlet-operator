package crd_test

import (
	"fmt"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"

	v1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// perCompany gives a class namespaces mode PerCompany with the smallest
// guards the API accepts and the cluster network its boxes are kept from,
// then mutate's changes.
func perCompany(mutate ...func(*v1.PerCompanyNamespaces)) func(*v1.EngineClass) {
	return func(c *v1.EngineClass) {
		guards := v1.NamespaceGuards{
			Quota:      corev1.ResourceList{corev1.ResourcePods: resource.MustParse("10")},
			Containers: v1.ContainerLimits{Max: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("4Gi")}},
		}
		settings := v1.PerCompanyNamespaces{
			NamePrefix: "co-",
			Workload:   guards,
			Boxes:      v1.BoxNamespaceGuards{Quota: guards.Quota, Containers: guards.Containers},
		}
		for _, m := range mutate {
			m(&settings)
		}
		c.Spec.NetworkPolicy.Egress.ExceptCIDRs = []string{"10.0.0.0/8"}
		c.Spec.Namespaces = v1.CompanyNamespaces{Mode: v1.CompanyNamespacesPerCompany, PerCompany: settings}
	}
}

func TestEngineClassNamespaces(t *testing.T) {
	prefix := func(p string) func(*v1.PerCompanyNamespaces) {
		return func(s *v1.PerCompanyNamespaces) { s.NamePrefix = p }
	}
	label := func(key string) func(*v1.PerCompanyNamespaces) {
		return func(s *v1.PerCompanyNamespaces) { s.Labels = map[string]string{key: "x"} }
	}
	const (
		msgLabels = "labels may not use the crewlet.ai/, pod-security.kubernetes.io/ or app.kubernetes.io/ prefixes"
		msgKube   = "namePrefix may not start with kube-, or be a start of it"
	)
	runCreateCases(t, engineClass, []createCase[*v1.EngineClass]{
		{name: "per-company namespaces are accepted", mutate: perCompany()},
		{name: "a platform's own label is accepted", mutate: perCompany(label("example.com/group"))},
		{name: "a twelve-character prefix is accepted", mutate: perCompany(prefix("abcdefghijk-"))},
		{name: "a prefix that only starts like kube is accepted", mutate: perCompany(prefix("kubi-"))},
		{
			name: "boxes' own egress and DNS are accepted",
			mutate: perCompany(func(s *v1.PerCompanyNamespaces) {
				s.Boxes.Egress = v1.NetworkPolicyEgress{ExceptCIDRs: []string{"fd00:10::/48"}}
				s.Boxes.DNS = []v1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{}}}
			}),
		},
		{
			name:   "mode PerCompany without its settings is refused",
			mutate: func(c *v1.EngineClass) { c.Spec.Namespaces.Mode = v1.CompanyNamespacesPerCompany },
			want:   "perCompany is required with mode PerCompany, and applies to it only",
		},
		{
			name: "settings under mode Shared are refused",
			mutate: func(c *v1.EngineClass) {
				perCompany()(c)
				c.Spec.Namespaces.Mode = v1.CompanyNamespacesShared
			},
			want: "perCompany is required with mode PerCompany, and applies to it only",
		},
		{
			name: "networkPolicy mode None is refused",
			mutate: func(c *v1.EngineClass) {
				perCompany()(c)
				c.Spec.NetworkPolicy = v1.NetworkPolicySettings{Mode: v1.NetworkPolicyNone}
			},
			want: "namespaces mode PerCompany needs networkPolicy mode Isolated",
		},
		{
			name: "a class without the cluster's networks in exceptCIDRs is refused",
			mutate: func(c *v1.EngineClass) {
				perCompany()(c)
				c.Spec.NetworkPolicy.Egress = v1.NetworkPolicyEgress{}
			},
			want: "namespaces mode PerCompany needs networkPolicy.egress.exceptCIDRs",
		},
		{
			name: "no prefix is refused", mutate: perCompany(prefix("")),
			want: "spec.namespaces.perCompany.namePrefix: Required value",
		},
		{
			name: "a thirteen-character prefix is refused", mutate: perCompany(prefix("abcdefghijkl-")),
			want: "may not be more than 12",
		},
		{name: "a prefix that is no DNS label start is refused", mutate: perCompany(prefix("Co-")), want: "should match"},
		{name: "a kube- prefix is refused", mutate: perCompany(prefix("kube-")), want: msgKube},
		{name: "a longer kube- prefix is refused", mutate: perCompany(prefix("kube-co-")), want: msgKube},
		{name: "kube alone is refused", mutate: perCompany(prefix("kube")), want: msgKube},
		{name: "k alone is refused", mutate: perCompany(prefix("k")), want: msgKube},
		{name: "a crewlet.ai label is refused", mutate: perCompany(label("crewlet.ai/company")), want: msgLabels},
		{
			name: "a Pod Security label is refused", mutate: perCompany(label("pod-security.kubernetes.io/enforce")),
			want: msgLabels,
		},
		{
			name: "an app.kubernetes.io label is refused", mutate: perCompany(label("app.kubernetes.io/managed-by")),
			want: msgLabels,
		},
		{name: "a kubernetes.io label is refused", mutate: perCompany(label("kubernetes.io/metadata.name")), want: msgLabels},
		{
			name: "a subdomain of kubernetes.io is refused", mutate: perCompany(label("node-role.kubernetes.io/x")),
			want: msgLabels,
		},
		{name: "a k8s.io label is refused", mutate: perCompany(label("x.k8s.io/y")), want: msgLabels},
		{
			name: "seventeen labels are refused",
			mutate: perCompany(func(s *v1.PerCompanyNamespaces) {
				s.Labels = map[string]string{}
				for i := range 17 {
					s.Labels[fmt.Sprintf("example.com/l%d", i)] = "x"
				}
			}),
			want: "must have at most 16 items",
		},
		{
			name:   "a workload namespace without a quota is refused",
			mutate: perCompany(func(s *v1.PerCompanyNamespaces) { s.Workload.Quota = nil }),
			want:   "spec.namespaces.perCompany.workload.quota: Required value",
		},
		{
			name:   "a boxes namespace without container limits is refused",
			mutate: perCompany(func(s *v1.PerCompanyNamespaces) { s.Boxes.Containers = v1.ContainerLimits{} }),
			want:   "spec.namespaces.perCompany.boxes.containers: Required value",
		},
		{
			name: "a boxes egress of no CIDR is refused",
			mutate: perCompany(func(s *v1.PerCompanyNamespaces) {
				s.Boxes.Egress = v1.NetworkPolicyEgress{ExceptCIDRs: []string{"10.0.0.1"}}
			}),
			want: "exceptCIDRs must be canonical CIDRs",
		},
		{
			name: "image pull Secrets are refused, since nobody can put one into the operator's namespaces",
			mutate: func(c *v1.EngineClass) {
				perCompany()(c)
				c.Spec.Engine.ImagePullSecrets = []v1.LocalObjectReference{{Name: "registry"}}
			},
			want: "engine.imagePullSecrets cannot be used with namespaces mode PerCompany",
		},
		{
			name: "a DNS peer without a namespace selector is refused",
			mutate: perCompany(func(s *v1.PerCompanyNamespaces) {
				s.Boxes.DNS = []v1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{}}}
			}),
			want: "spec.namespaces.perCompany.boxes.dns[0].namespaceSelector: Required value",
		},
	})

	t.Run("an empty quota is refused", func(t *testing.T) {
		class := engineClass("", namespacePrefix(newNamespace(t))+"-empty-quota")
		perCompany()(class)
		content, err := runtime.DefaultUnstructuredConverter.ToUnstructured(class)
		if err != nil {
			t.Fatal(err)
		}
		obj := &unstructured.Unstructured{Object: content}
		obj.SetGroupVersionKind(v1.GroupVersion.WithKind("EngineClass"))
		quota := strings.Fields("spec namespaces perCompany boxes quota")
		if err := unstructured.SetNestedMap(obj.Object, map[string]any{}, quota...); err != nil {
			t.Fatal(err)
		}
		expect(t, k8sClient.Create(ctx, obj), "quota must name at least one resource")
	})

	runUpdateCases(t, engineClass, []updateCase[*v1.EngineClass]{
		{
			name:   "the mode cannot be turned on",
			mutate: perCompany(),
			want:   "namespaces.mode is immutable",
		},
		{
			name:   "the mode cannot be turned off",
			before: perCompany(),
			mutate: func(c *v1.EngineClass) {
				c.Spec.Namespaces = v1.CompanyNamespaces{Mode: v1.CompanyNamespacesShared}
			},
			want: "namespaces.mode is immutable",
		},
		{
			name:   "the prefix cannot change",
			before: perCompany(),
			mutate: func(c *v1.EngineClass) { c.Spec.Namespaces.PerCompany.NamePrefix = "other-" },
			want:   "namePrefix is immutable",
		},
		{
			name:   "the guards can change",
			before: perCompany(),
			mutate: func(c *v1.EngineClass) {
				c.Spec.Namespaces.PerCompany.Workload.Quota = corev1.ResourceList{corev1.ResourcePods: resource.MustParse("20")}
			},
		},
	})
}
