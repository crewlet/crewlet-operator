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

// boxPods gives a class an Isolated network policy that keeps the cluster's
// networks from the boxes, and box pods with the fields the API requires,
// then mutate's changes.
func boxPods(mutate ...func(*v1.EngineClass)) func(*v1.EngineClass) {
	return func(c *v1.EngineClass) {
		c.Spec.NetworkPolicy.Egress.ExceptCIDRs = []string{"10.0.0.0/8"}
		c.Spec.BoxPods = v1.BoxPodsSettings{
			Image:            boxPodsImage,
			RuntimeClassName: boxRuntime,
			APIServer:        v1.BoxPodsAPIServer{CIDRs: []string{"10.96.0.1/32"}},
			Size: v1.BoxPodSize{
				Default: corev1.ResourceList{
					corev1.ResourceCPU: resource.MustParse("125m"), corev1.ResourceMemory: resource.MustParse("1Gi"),
				},
				Ceiling: corev1.ResourceList{
					corev1.ResourceCPU: resource.MustParse("8"), corev1.ResourceMemory: resource.MustParse("16Gi"),
				},
			},
			Quota: corev1.ResourceList{corev1.ResourcePods: resource.MustParse("10")},
		}
		for _, m := range mutate {
			m(c)
		}
	}
}

// TestEngineClassBoxPods holds spec.boxPods to what the engine's kubernetes
// cell accepts and to the guards the operator keeps around the box pods in
// the Company's namespace, each rule refusing what it names and nothing the
// engine takes.
func TestEngineClassBoxPods(t *testing.T) {
	const (
		msgImage     = "image must be pinned by digest"
		msgRuntime   = "runtimeClassName must be a RuntimeClass's name"
		msgEqual     = "a toleration with operator Equal tolerates one taint, named by its key"
		msgExists    = "a toleration with operator Exists tolerates any value, so it takes none"
		msgCIDRs     = "apiServer.cidrs must be canonical CIDRs"
		msgIsolated  = "boxPods needs networkPolicy mode Isolated"
		msgExcept    = "boxPods needs networkPolicy.egress.exceptCIDRs"
		msgDefault   = "size.default gives cpu and memory"
		msgCeiling   = "size.ceiling gives cpu and memory"
		msgDefaultOf = "size.default may name cpu, memory and ephemeral-storage alone"
		msgCeilingOf = "size.ceiling may name cpu, memory and ephemeral-storage alone"
		msgCPU       = "size.default.cpu is above 0"
		msgMemory    = "size.default.memory is at least 512Mi"
		msgBelow     = "size.ceiling is at least size.default for each resource"
		msgDisk      = "size names ephemeral-storage in both default and ceiling, or in neither"
		msgQuota     = "quota may name pods, cpu, memory, requests.cpu, requests.memory, limits.cpu and limits.memory alone"
	)
	box := func(mutate func(*v1.BoxPodsSettings)) func(*v1.EngineClass) {
		return boxPods(func(c *v1.EngineClass) { mutate(&c.Spec.BoxPods) })
	}
	size := func(list func(*v1.BoxPodSize) corev1.ResourceList, name corev1.ResourceName, quantity string,
	) func(*v1.EngineClass) {
		return box(func(b *v1.BoxPodsSettings) { list(&b.Size)[name] = resource.MustParse(quantity) })
	}
	byDefault := func(s *v1.BoxPodSize) corev1.ResourceList { return s.Default }
	ceiling := func(s *v1.BoxPodSize) corev1.ResourceList { return s.Ceiling }
	// disk names ephemeral-storage in the default size and the ceiling, each
	// where its quantity is not empty.
	disk := func(request, limit string) func(*v1.EngineClass) {
		return box(func(b *v1.BoxPodsSettings) {
			if request != "" {
				b.Size.Default[corev1.ResourceEphemeralStorage] = resource.MustParse(request)
			}
			if limit != "" {
				b.Size.Ceiling[corev1.ResourceEphemeralStorage] = resource.MustParse(limit)
			}
		})
	}
	quota := func(name corev1.ResourceName) func(*v1.EngineClass) {
		return box(func(b *v1.BoxPodsSettings) { b.Quota[name] = resource.MustParse("1") })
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
		// Mutation: drop either rule of the class's, and box pods run where
		// no policy keeps them from the cluster's networks.
		{
			name: "box pods without a network policy are refused",
			mutate: boxPods(func(c *v1.EngineClass) {
				c.Spec.NetworkPolicy = v1.NetworkPolicySettings{Mode: v1.NetworkPolicyNone}
			}),
			want: msgIsolated,
		},
		{
			name: "box pods without the cluster's networks excepted are refused",
			mutate: boxPods(func(c *v1.EngineClass) {
				c.Spec.NetworkPolicy.Egress.ExceptCIDRs = nil
			}),
			want: msgExcept,
		},
		{
			name:   "no size is refused",
			mutate: box(func(b *v1.BoxPodsSettings) { b.Size = v1.BoxPodSize{} }),
			want:   "spec.boxPods.size",
		},
		{
			name:   "a default size without memory is refused",
			mutate: box(func(b *v1.BoxPodsSettings) { delete(b.Size.Default, corev1.ResourceMemory) }),
			want:   msgDefault,
		},
		{
			name:   "a ceiling without CPU is refused",
			mutate: box(func(b *v1.BoxPodsSettings) { delete(b.Size.Ceiling, corev1.ResourceCPU) }),
			want:   msgCeiling,
		},
		{name: "a default size of GPUs is refused", mutate: size(byDefault, "nvidia.com/gpu", "1"), want: msgDefaultOf},
		{name: "a ceiling of pods is refused", mutate: size(ceiling, corev1.ResourcePods, "1"), want: msgCeilingOf},
		{name: "a default size of no CPU is refused", mutate: size(byDefault, corev1.ResourceCPU, "0"), want: msgCPU},
		{name: "a default size of 1m CPU is accepted", mutate: size(byDefault, corev1.ResourceCPU, "1m")},
		{
			name: "a default size under 512Mi of memory is refused", mutate: size(byDefault, corev1.ResourceMemory, "511Mi"),
			want: msgMemory,
		},
		{name: "a default size of 512Mi of memory is accepted", mutate: size(byDefault, corev1.ResourceMemory, "512Mi")},
		{
			name: "a ceiling below the default CPU is refused", mutate: size(ceiling, corev1.ResourceCPU, "100m"),
			want: msgBelow,
		},
		{name: "a ceiling at the default memory is accepted", mutate: size(ceiling, corev1.ResourceMemory, "1Gi")},
		// Mutation: drop the disk rule, or let either side name it alone, and
		// a refused case is accepted.
		{name: "a disk in the default size and the ceiling is accepted", mutate: disk("1Gi", "4Gi")},
		{name: "a disk in the default size alone is refused", mutate: disk("1Gi", ""), want: msgDisk},
		{name: "a disk in the ceiling alone is refused", mutate: disk("", "4Gi"), want: msgDisk},
		{name: "a disk ceiling below its default is refused", mutate: disk("4Gi", "1Gi"), want: msgBelow},
		{name: "a quota of CPU and memory is accepted", mutate: quota(corev1.ResourceLimitsMemory)},
		{name: "no quota is refused", mutate: box(func(b *v1.BoxPodsSettings) { b.Quota = nil }),
			want: "spec.boxPods.quota"},
		{name: "a quota of disk is refused", mutate: quota(corev1.ResourceRequestsEphemeralStorage), want: msgQuota},
		{name: "a quota of Services is refused", mutate: quota(corev1.ResourceServices), want: msgQuota},
	})
}

// TestEngineClassBoxHomes holds spec.boxPods.homes to what the engine's
// kubernetes cell accepts as a home: a StorageClass's name, a size from 1Gi
// to 1Ti, and a quota of box pods, against which the homes are counted.
//
// Mutation: drop any one of the three rules, or close the size's range at
// either end, and its case changes side.
func TestEngineClassBoxHomes(t *testing.T) {
	const (
		msgClass = "homes.storageClassName must be a StorageClass's name"
		msgSize  = "homes.size must be from 1Gi to 1Ti"
		msgPods  = "homes needs quota.pods"
	)
	homes := func(class, size string, mutate ...func(*v1.BoxPodsSettings)) func(*v1.EngineClass) {
		return boxPods(func(c *v1.EngineClass) {
			c.Spec.BoxPods.Homes = v1.BoxHomes{StorageClassName: class}
			if size != "" {
				c.Spec.BoxPods.Homes.Size = new(resource.MustParse(size))
			}
			for _, m := range mutate {
				m(&c.Spec.BoxPods)
			}
		})
	}
	runCreateCases(t, engineClass, []createCase[*v1.EngineClass]{
		{name: "homes of the default size are accepted", mutate: homes("encrypted-homes", "")},
		{name: "homes of a dotted class are accepted", mutate: homes("ssd.example.com", "")},
		{name: "homes of 1Gi are accepted", mutate: homes("encrypted-homes", "1Gi")},
		{name: "homes of 1Ti are accepted", mutate: homes("encrypted-homes", "1Ti")},
		{name: "homes of a number of bytes are accepted", mutate: homes("encrypted-homes", "21474836480")},
		{name: "homes below 1Gi are refused", mutate: homes("encrypted-homes", "1023Mi"), want: msgSize},
		{name: "homes above 1Ti are refused", mutate: homes("encrypted-homes", "1025Gi"), want: msgSize},
		{name: "homes of a size and no class are refused", mutate: homes("", "20Gi"),
			want: "spec.boxPods.homes.storageClassName"},
		{name: "homes of a class in capitals are refused", mutate: homes("Encrypted", ""), want: msgClass},
		{name: "homes of a class with a slash are refused", mutate: homes("encrypted/homes", ""), want: msgClass},
		{name: "homes without a quota of pods are refused", mutate: homes("encrypted-homes", "",
			func(b *v1.BoxPodsSettings) {
				b.Quota = corev1.ResourceList{corev1.ResourceLimitsMemory: resource.MustParse("64Gi")}
			}), want: msgPods},
		{name: "a quota of CPU alone is accepted without homes", mutate: boxPods(func(c *v1.EngineClass) {
			c.Spec.BoxPods.Quota = corev1.ResourceList{corev1.ResourceLimitsCPU: resource.MustParse("16")}
		})},
	})
}

// TestCompanyBoxLimit holds spec.boxLimit to a number of pods, a lease and
// ceilings the members' notice can name.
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
