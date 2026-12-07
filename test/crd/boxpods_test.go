package crd_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// boxPodsImage is a box image pinned by digest, as boxPods requires.
const boxPodsImage = "registry.example.com/crewlet-box@sha256:" +
	"3f1c9e2a4b5d6c7e8f9a0b1c2d3e4f5a6b7c8d9e0f1a2b3c4d5e6f7a8b9c0d1e"

// The RuntimeClass the box pods run under, and the taint of the box nodes
// and its value.
const (
	boxRuntime  = "gvisor"
	boxTaint    = "example.com/boxes"
	boxTaintSet = "yes"
)

// boxPods gives a class per-company namespaces whose boxes namespace sizes a
// box, and box pods with the fields the API requires, then mutate's changes.
func boxPods(mutate ...func(*v1.EngineClass)) func(*v1.EngineClass) {
	return func(c *v1.EngineClass) {
		perCompany(func(s *v1.PerCompanyNamespaces) {
			s.Boxes.Containers = v1.ContainerLimits{
				DefaultRequest: corev1.ResourceList{
					corev1.ResourceCPU: resource.MustParse("125m"), corev1.ResourceMemory: resource.MustParse("1Gi"),
				},
				Max: corev1.ResourceList{
					corev1.ResourceCPU: resource.MustParse("8"), corev1.ResourceMemory: resource.MustParse("16Gi"),
				},
			}
		})(c)
		c.Spec.BoxPods = v1.BoxPodsSettings{
			Image:            boxPodsImage,
			RuntimeClassName: boxRuntime,
			APIServer:        v1.BoxPodsAPIServer{CIDRs: []string{"10.96.0.1/32"}},
		}
		for _, m := range mutate {
			m(c)
		}
	}
}

// TestEngineClassBoxPods holds spec.boxPods to what the engine's kubernetes
// cell accepts and to the namespaces it needs, each rule refusing what it
// names and nothing the engine takes.
func TestEngineClassBoxPods(t *testing.T) {
	const (
		msgImage   = "image must be pinned by digest"
		msgRuntime = "runtimeClassName must be a RuntimeClass's name"
		msgEqual   = "a toleration with operator Equal tolerates one taint, named by its key"
		msgExists  = "a toleration with operator Exists tolerates any value, so it takes none"
		msgCIDRs   = "apiServer.cidrs must be canonical CIDRs"
		msgMode    = "boxPods needs namespaces mode PerCompany"
		msgSize    = "boxPods needs namespaces.perCompany.boxes.containers.defaultRequest and max to each give " +
			"cpu and memory"
		msgCPU    = "boxPods needs namespaces.perCompany.boxes.containers.defaultRequest.cpu above 0"
		msgMemory = "boxPods needs namespaces.perCompany.boxes.containers.defaultRequest.memory of at least 512Mi"
		msgDisk   = "boxPods needs ephemeral-storage in both namespaces.perCompany.boxes.containers.defaultRequest " +
			"and max, or in none of default, defaultRequest and max"
	)
	box := func(mutate func(*v1.BoxPodsSettings)) func(*v1.EngineClass) {
		return boxPods(func(c *v1.EngineClass) { mutate(&c.Spec.BoxPods) })
	}
	request := func(name corev1.ResourceName, quantity string) func(*v1.EngineClass) {
		return boxPods(func(c *v1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Boxes.Containers.DefaultRequest[name] = resource.MustParse(quantity)
		})
	}
	// disk names ephemeral-storage in the boxes LimitRange's default,
	// defaultRequest and max, each where its quantity is not empty.
	disk := func(byDefault, request, ceiling string) func(*v1.EngineClass) {
		return boxPods(func(c *v1.EngineClass) {
			limits := &c.Spec.Namespaces.PerCompany.Boxes.Containers
			for list, quantity := range map[*corev1.ResourceList]string{
				&limits.Default: byDefault, &limits.DefaultRequest: request, &limits.Max: ceiling,
			} {
				if quantity == "" {
					continue
				}
				if *list == nil {
					*list = corev1.ResourceList{}
				}
				(*list)[corev1.ResourceEphemeralStorage] = resource.MustParse(quantity)
			}
		})
	}
	runCreateCases(t, engineClass, []createCase[*v1.EngineClass]{
		{name: "box pods are accepted", mutate: boxPods()},
		{
			name: "every placement field is accepted",
			mutate: box(func(b *v1.BoxPodsSettings) {
				b.NodeSelector = map[string]string{"example.com/pool": "boxes"}
				b.Tolerations = []v1.BoxPodToleration{
					{
						Key: boxTaint, Operator: v1.BoxPodTolerationEqual, Value: boxTaintSet,
						Effect: v1.BoxPodTaintEffect(corev1.TaintEffectNoSchedule),
					},
					{Operator: v1.BoxPodTolerationExists, Effect: v1.BoxPodTaintEffect(corev1.TaintEffectNoExecute)},
				}
				b.MaxRunSeconds = 600
				b.APIServer = v1.BoxPodsAPIServer{CIDRs: []string{"172.18.0.2/32", "fd00::1/128"}, Port: 6443}
			}),
		},
		{
			name:   "an image by tag is refused",
			mutate: box(func(b *v1.BoxPodsSettings) { b.Image = "registry.example.com/crewlet-box:v1" }),
			want:   msgImage,
		},
		{
			name:   "an image with an upper-case digest is refused",
			mutate: box(func(b *v1.BoxPodsSettings) { b.Image = strings.ToUpper(boxPodsImage) }),
			want:   msgImage,
		},
		{
			name:   "no image is refused",
			mutate: box(func(b *v1.BoxPodsSettings) { b.Image = "" }),
			want:   "spec.boxPods.image: Required value",
		},
		{
			name:   "a RuntimeClass name in capitals is refused",
			mutate: box(func(b *v1.BoxPodsSettings) { b.RuntimeClassName = "gVisor" }),
			want:   msgRuntime,
		},
		{
			name:   "no RuntimeClass is refused",
			mutate: box(func(b *v1.BoxPodsSettings) { b.RuntimeClassName = "" }),
			want:   "spec.boxPods.runtimeClassName: Required value",
		},
		{
			name:   "Chromium's sandbox waived is accepted",
			mutate: box(func(b *v1.BoxPodsSettings) { b.ChromiumSandbox = v1.BoxChromiumSandboxWaived }),
		},
		{
			name:   "a Chromium sandbox setting of another word is refused",
			mutate: box(func(b *v1.BoxPodsSettings) { b.ChromiumSandbox = "Off" }),
			want:   `spec.boxPods.chromiumSandbox: Unsupported value: "Off"`,
		},
		{
			name:   "a time limit under ten minutes is refused",
			mutate: box(func(b *v1.BoxPodsSettings) { b.MaxRunSeconds = 599 }),
			want:   "should be greater than or equal to 600",
		},
		{
			name: "operator Equal without a key is refused",
			mutate: box(func(b *v1.BoxPodsSettings) {
				b.Tolerations = []v1.BoxPodToleration{{Operator: v1.BoxPodTolerationEqual, Value: boxTaintSet}}
			}),
			want: msgEqual,
		},
		{
			name: "a toleration without an operator is refused",
			mutate: box(func(b *v1.BoxPodsSettings) {
				b.Tolerations = []v1.BoxPodToleration{{Key: boxTaint, Value: boxTaintSet}}
			}),
			want: "spec.boxPods.tolerations[0].operator: Required value",
		},
		{
			name: "operator Exists with a value is refused",
			mutate: box(func(b *v1.BoxPodsSettings) {
				b.Tolerations = []v1.BoxPodToleration{{Key: boxTaint, Operator: v1.BoxPodTolerationExists, Value: "x"}}
			}),
			want: msgExists,
		},
		{
			name:   "no API server address is refused",
			mutate: box(func(b *v1.BoxPodsSettings) { b.APIServer = v1.BoxPodsAPIServer{} }),
			want:   "spec.boxPods.apiServer",
		},
		{
			name:   "a CIDR with host bits is refused",
			mutate: box(func(b *v1.BoxPodsSettings) { b.APIServer.CIDRs = []string{"10.96.0.1/24"} }),
			want:   msgCIDRs,
		},
		{
			name:   "the whole address space is refused",
			mutate: box(func(b *v1.BoxPodsSettings) { b.APIServer.CIDRs = []string{"0.0.0.0/0"} }),
			want:   msgCIDRs,
		},
		{
			name:   "an address without a prefix length is refused",
			mutate: box(func(b *v1.BoxPodsSettings) { b.APIServer.CIDRs = []string{"10.96.0.1"} }),
			want:   msgCIDRs,
		},
		{
			name: "box pods without per-company namespaces are refused",
			mutate: func(c *v1.EngineClass) {
				c.Spec.BoxPods = v1.BoxPodsSettings{
					Image: boxPodsImage, RuntimeClassName: boxRuntime,
					APIServer: v1.BoxPodsAPIServer{CIDRs: []string{"10.96.0.1/32"}},
				}
			},
			want: msgMode,
		},
		{
			name: "a boxes namespace without a default request is refused",
			mutate: boxPods(func(c *v1.EngineClass) {
				c.Spec.Namespaces.PerCompany.Boxes.Containers.DefaultRequest = nil
			}),
			want: msgSize,
		},
		{
			name: "a ceiling without memory is refused",
			mutate: boxPods(func(c *v1.EngineClass) {
				delete(c.Spec.Namespaces.PerCompany.Boxes.Containers.Max, corev1.ResourceMemory)
			}),
			want: msgSize,
		},
		{name: "a default request of no CPU is refused", mutate: request(corev1.ResourceCPU, "0"), want: msgCPU},
		{name: "a default request of 1m CPU is accepted", mutate: request(corev1.ResourceCPU, "1m")},
		{
			name: "a default request under 512Mi of memory is refused", mutate: request(corev1.ResourceMemory, "511Mi"),
			want: msgMemory,
		},
		{name: "a default request of 512Mi of memory is accepted", mutate: request(corev1.ResourceMemory, "512Mi")},
		// Mutation: drop the disk rule, or let either side name it alone, and
		// a refused case is accepted.
		{name: "a disk in the default request and the ceiling is accepted", mutate: disk("", "1Gi", "4Gi")},
		{name: "a disk in all three is accepted", mutate: disk("4Gi", "1Gi", "4Gi")},
		{name: "a disk in the default request alone is refused", mutate: disk("", "1Gi", ""), want: msgDisk},
		{name: "a disk in the ceiling alone is refused", mutate: disk("", "", "4Gi"), want: msgDisk},
		{name: "a disk in the default limit alone is refused", mutate: disk("4Gi", "", ""), want: msgDisk},
		{name: "a disk in the default limit and request alone is refused", mutate: disk("4Gi", "1Gi", ""), want: msgDisk},
		{name: "a disk in the default limit and the ceiling alone is refused", mutate: disk("4Gi", "", "4Gi"), want: msgDisk},
	})
}

// TestCompanyBoxLimit holds spec.boxLimit to a number of pods, a lease and
// ceilings the engine can read.
func TestCompanyBoxLimit(t *testing.T) {
	expires := metav1.NewTime(time.Date(2026, 12, 1, 0, 5, 0, 0, time.UTC))
	limit := func(mutate func(*v1.BoxLimit)) func(*v1.Company) {
		return func(c *v1.Company) {
			c.Spec.BoxLimit = v1.BoxLimit{Pods: new(int64(3)), ExpiresAt: &expires,
				Ceilings: []v1.BoxLimitCeiling{{Name: "compute", Limit: "40000", Spent: "-28000", Committed: "0",
					Reached: new(true)}}}
			if mutate != nil {
				mutate(&c.Spec.BoxLimit)
			}
		}
	}
	runCreateCases(t, company, []createCase[*v1.Company]{
		{name: "a limit is accepted", mutate: limit(nil)},
		{name: "a limit of no pods is accepted", mutate: limit(func(l *v1.BoxLimit) { l.Pods = new(int64(0)) })},
		{name: "a lease alone is accepted", mutate: limit(func(l *v1.BoxLimit) { l.Pods, l.Ceilings = nil, nil })},
		{name: "a limit without expiresAt is refused", mutate: limit(func(l *v1.BoxLimit) { l.ExpiresAt = nil }),
			want: "spec.boxLimit.expiresAt: Required value"},
		{name: "negative pods are refused", mutate: limit(func(l *v1.BoxLimit) { l.Pods = new(int64(-1)) }),
			want: msgBelowZero},
		{name: "a ceiling named twice is refused", mutate: limit(func(l *v1.BoxLimit) {
			l.Ceilings = append(l.Ceilings, l.Ceilings[0])
		}), want: msgDuplicate},
		{name: "a ceiling without a limit is refused", mutate: limit(func(l *v1.BoxLimit) { l.Ceilings[0].Limit = "" }),
			want: "spec.boxLimit.ceilings[0].limit"},
		{name: "a ceiling of a fraction is refused", mutate: limit(func(l *v1.BoxLimit) { l.Ceilings[0].Spent = "1.5" }),
			want: "spec.boxLimit.ceilings[0].spent"},
		{name: "a ceiling named in capitals is refused", mutate: limit(func(l *v1.BoxLimit) {
			l.Ceilings[0].Name = "Compute"
		}), want: "spec.boxLimit.ceilings[0].name"},
		{name: "nine ceilings are refused", mutate: limit(func(l *v1.BoxLimit) {
			l.Ceilings = nil
			for i := range 9 {
				l.Ceilings = append(l.Ceilings, v1.BoxLimitCeiling{Name: fmt.Sprintf("c%d", i), Limit: "1"})
			}
		}), want: "spec.boxLimit.ceilings: Too many"},
	})
}
