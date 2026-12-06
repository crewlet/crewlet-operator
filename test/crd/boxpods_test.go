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

// The RuntimeClass the box pods run under, the taint of the box nodes and
// its value, and what the API server says of a list past eight items.
const (
	boxRuntime  = "gvisor"
	boxTaint    = "example.com/boxes"
	boxTaintSet = "yes"
	atMostEight = "must have at most 8 items"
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
		msgImage      = "image must be pinned by digest"
		msgRuntime    = "runtimeClassName must be a RuntimeClass's name"
		msgFinalizers = "finalizers must be qualified names with a prefix of their own"
		msgEqual      = "a toleration with operator Equal tolerates one taint, named by its key"
		msgExists     = "a toleration with operator Exists tolerates any value, so it takes none"
		msgCIDRs      = "apiServer.cidrs must be canonical CIDRs"
		msgMode       = "boxPods needs namespaces mode PerCompany"
		msgSize       = "boxPods needs namespaces.perCompany.boxes.containers.defaultRequest and max to each give " +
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
	// A DNS subdomain of 255 characters: four labels of 63, past the 253 a
	// finalizer's prefix may have.
	longPrefix := strings.TrimSuffix(strings.Repeat(strings.Repeat("a", 63)+".", 4), ".")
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
				b.Finalizers = []string{"meter.example.com/usage", "audit.example.com/box"}
				b.APIServer = v1.BoxPodsAPIServer{CIDRs: []string{"172.18.0.2/32", "fd00::1/128"}, Port: 6443}
			}),
		},
		{
			name: "a 253-character finalizer prefix is accepted",
			mutate: box(func(b *v1.BoxPodsSettings) {
				b.Finalizers = []string{longPrefix[:252] + "a/usage"}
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
			name:   "a finalizer without a prefix is refused",
			mutate: box(func(b *v1.BoxPodsSettings) { b.Finalizers = []string{"usage"} }),
			want:   msgFinalizers,
		},
		{
			name:   "a finalizer prefix of more than 253 characters is refused",
			mutate: box(func(b *v1.BoxPodsSettings) { b.Finalizers = []string{longPrefix + "/usage"} }),
			want:   msgFinalizers,
		},
		{
			name:   "a finalizer named twice is refused",
			mutate: box(func(b *v1.BoxPodsSettings) { b.Finalizers = []string{"a.example.com/x", "a.example.com/x"} }),
			want:   msgDuplicate,
		},
		{
			name: "five finalizers are refused",
			mutate: box(func(b *v1.BoxPodsSettings) {
				for i := range 5 {
					b.Finalizers = append(b.Finalizers, fmt.Sprintf("f%d.example.com/hold", i))
				}
			}),
			want: "must have at most 4 items",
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

// TestCompanyBoxCeilings holds spec.boxCeilings to ceilings a meter can be
// held to: one per name, at most eight, a limit no total goes under, and a
// window that ends after it starts.
func TestCompanyBoxCeilings(t *testing.T) {
	start := metav1.NewTime(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	end := metav1.NewTime(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	ceiling := func(name string, limit int64) v1.BoxCeiling {
		return v1.BoxCeiling{Name: name, Limit: new(limit), Window: v1.BoxCeilingWindow{Start: &start, End: &end}}
	}
	ceilings := func(mutate func([]v1.BoxCeiling) []v1.BoxCeiling) func(*v1.Company) {
		return func(c *v1.Company) {
			c.Spec.BoxCeilings = mutate([]v1.BoxCeiling{ceiling("compute", 360000), ceiling("box-seconds", 0)})
		}
	}
	runCreateCases(t, company, []createCase[*v1.Company]{
		{name: "no ceilings are accepted"},
		{name: "ceilings are accepted", mutate: ceilings(func(c []v1.BoxCeiling) []v1.BoxCeiling { return c })},
		{
			name: "a window that ends when it starts is refused",
			mutate: ceilings(func(c []v1.BoxCeiling) []v1.BoxCeiling {
				c[0].Window.End = &start
				return c
			}),
			want: "window.end must be after window.start",
		},
		{
			name: "a window that ends before it starts is refused",
			mutate: ceilings(func(c []v1.BoxCeiling) []v1.BoxCeiling {
				c[1].Window = v1.BoxCeilingWindow{Start: &end, End: &start}
				return c
			}),
			want: "window.end must be after window.start",
		},
		{
			name: "a ceiling without a window is refused",
			mutate: ceilings(func(c []v1.BoxCeiling) []v1.BoxCeiling {
				c[0].Window = v1.BoxCeilingWindow{}
				return c
			}),
			want: "spec.boxCeilings[0].window",
		},
		{
			name: "a ceiling without a limit is refused",
			mutate: ceilings(func(c []v1.BoxCeiling) []v1.BoxCeiling {
				c[0].Limit = nil
				return c
			}),
			want: "spec.boxCeilings[0].limit: Required value",
		},
		{
			name: "a negative limit is refused",
			mutate: ceilings(func(c []v1.BoxCeiling) []v1.BoxCeiling {
				c[0].Limit = new(int64(-1))
				return c
			}),
			want: "should be greater than or equal to 0",
		},
		{
			name: "a ceiling named twice is refused",
			mutate: ceilings(func(c []v1.BoxCeiling) []v1.BoxCeiling {
				c[1].Name = c[0].Name
				return c
			}),
			want: msgDuplicate,
		},
		{
			name: "a name in capitals is refused",
			mutate: ceilings(func(c []v1.BoxCeiling) []v1.BoxCeiling {
				c[0].Name = "Compute"
				return c
			}),
			want: "spec.boxCeilings[0].name",
		},
		{
			name: "nine ceilings are refused",
			mutate: ceilings(func([]v1.BoxCeiling) []v1.BoxCeiling {
				out := make([]v1.BoxCeiling, 0, 9)
				for i := range 9 {
					out = append(out, ceiling(fmt.Sprintf("c%d", i), 1))
				}
				return out
			}),
			want: atMostEight,
		},
	})
}

// TestCompanyBoxMeterStatus holds status.meter to what a meter writes: a
// total per name, at most eight, of amounts no lower than zero.
func TestCompanyBoxMeterStatus(t *testing.T) {
	namespace := newNamespace(t)
	windowStart := metav1.NewTime(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	valid := func() v1.BoxMeter {
		return v1.BoxMeter{
			ObservedAt: &windowStart,
			Totals: []v1.BoxMeterTotal{
				{Name: "compute", WindowStart: &windowStart, Spent: new(int64(351000)), Committed: new(int64(9000)),
					Previous: v1.BoxMeterPreviousWindow{WindowStart: &windowStart, Spent: new(int64(1))}},
				{Name: "box-seconds", WindowStart: &windowStart, Spent: new(int64(1 << 40)), Committed: new(int64(0))},
			},
		}
	}
	for i, c := range []struct {
		name   string
		mutate func(*v1.BoxMeter)
		want   string
	}{
		{name: "a meter's totals are stored"},
		{name: "a total with no ceiling is stored", mutate: func(m *v1.BoxMeter) {
			m.Totals = append(m.Totals, v1.BoxMeterTotal{Name: "memory-mib-seconds", WindowStart: &windowStart,
				Spent: new(int64(7)), Committed: new(int64(0))})
		}},
		{name: "a negative spent is refused", mutate: func(m *v1.BoxMeter) { m.Totals[0].Spent = new(int64(-1)) },
			want: "status.meter.totals[0].spent"},
		{name: "a negative committed is refused", mutate: func(m *v1.BoxMeter) { m.Totals[1].Committed = new(int64(-1)) },
			want: "status.meter.totals[1].committed"},
		{name: "a total named twice is refused", mutate: func(m *v1.BoxMeter) { m.Totals[1].Name = "compute" },
			want: msgDuplicate},
		{name: "nine totals are refused", mutate: func(m *v1.BoxMeter) {
			for j := range 7 {
				m.Totals = append(m.Totals, v1.BoxMeterTotal{Name: fmt.Sprintf("total-%d", j), WindowStart: &windowStart,
					Spent: new(int64(0)), Committed: new(int64(0))})
			}
		}, want: atMostEight},
	} {
		t.Run(c.name, func(t *testing.T) {
			obj := company(namespace, fmt.Sprintf("%s-m%02d", strings.ToLower(namespacePrefix(namespace)), i))
			if err := k8sClient.Create(ctx, obj); err != nil {
				t.Fatalf("creating the Company: %v", err)
			}
			obj.Status.Meter = valid()
			if c.mutate != nil {
				c.mutate(&obj.Status.Meter)
			}
			expect(t, k8sClient.Status().Update(ctx, obj), c.want)
		})
	}
}
