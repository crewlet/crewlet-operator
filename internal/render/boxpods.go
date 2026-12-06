package render

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// A class's spec.boxPods places every executor run of its companies in
// Crewlet's kubernetes cell: a pod the company's engine starts in the
// company's boxes namespace, inside guards the operator owns, and drives
// over the remote box protocol (ADR-0014, docs/reference/box-pods.md).

// BoxPort is the port a box pod's helper serves the remote box protocol on,
// which the engine pods dial and the boxes namespace's policy admits them to.
const BoxPort int32 = 8443

// sandboxKubernetes is Crewlet's kubernetes cell: a box pod the engine starts
// in the cluster it runs in.
const sandboxKubernetes = "kubernetes"

// mebibyte is the unit a box's memory is written in.
const mebibyte = 1 << 20

// BoxShapeName is the ConfigMap the operator writes in a company's boxes
// namespace under box pods: the shape every box pod there must have, which
// the admission policy crewlet-operator-box-pods reads as its parameters.
const BoxShapeName = "crewlet-box-shape"

// The keys of BoxShapeName's data. A list is one item per line, since an
// admission policy's CEL reads strings and decodes no JSON; a toleration is
// key|operator|value|effect, the way the policy spells a pod's.
const (
	BoxShapeImage         = "image"
	BoxShapeRuntimeClass  = "runtimeClassName"
	BoxShapeMaxRunSeconds = "maxRunSeconds"
	BoxShapeNodeSelector  = "nodeSelector"
	BoxShapeTolerations   = "tolerations"
)

// BoxShape is BoxShapeName's data for class: the image, RuntimeClass, hard
// time limit, node selector (key=value) and tolerations every box pod in its
// companies' boxes namespaces must have, as its document gives them to the
// engine.
func BoxShape(class *v1alpha1.EngineClass) map[string]string {
	s := &class.Spec.BoxPods
	selector := make([]string, 0, len(s.NodeSelector))
	for _, key := range slices.Sorted(maps.Keys(s.NodeSelector)) {
		selector = append(selector, key+"="+s.NodeSelector[key])
	}
	tolerations := make([]string, 0, len(s.Tolerations))
	for _, t := range s.Tolerations {
		tolerations = append(tolerations, strings.Join([]string{t.Key, string(t.Operator), t.Value, string(t.Effect)}, "|"))
	}
	return map[string]string{
		BoxShapeImage:         s.Image,
		BoxShapeRuntimeClass:  s.RuntimeClassName,
		BoxShapeMaxRunSeconds: strconv.FormatInt(int64(s.MaxRunSeconds), 10),
		BoxShapeNodeSelector:  strings.Join(selector, "\n"),
		BoxShapeTolerations:   strings.Join(tolerations, "\n"),
	}
}

// UsesBoxPods reports whether class has its companies' engines start their
// boxes as pods: its boxPods names an image, which the API requires of it.
func UsesBoxPods(class *v1alpha1.EngineClass) bool {
	return class != nil && class.Spec.BoxPods.Image != ""
}

// kubernetesSandboxDoc is Crewlet's kubernetes backend: the namespace the
// engine starts its box pods in and the shape of every one.
type kubernetesSandboxDoc struct {
	Namespace     string             `json:"namespace"`
	Image         string             `json:"image"`
	RuntimeClass  string             `json:"runtime_class"`
	NodeSelector  map[string]string  `json:"node_selector,omitempty"`
	Tolerations   []boxTolerationDoc `json:"tolerations,omitempty"`
	DefaultSize   boxSizeDoc         `json:"default_size"`
	Ceiling       boxSizeDoc         `json:"ceiling"`
	MaxRunSeconds int32              `json:"max_run_seconds"`
	// ChromiumSandbox is written only as waived, by waiveChromiumSandbox.
	ChromiumSandbox string `json:"chromium_sandbox,omitempty"`
}

type boxTolerationDoc struct {
	Key      string `json:"key,omitempty"`
	Operator string `json:"operator,omitempty"`
	Value    string `json:"value,omitempty"`
	Effect   string `json:"effect,omitempty"`
}

type boxSizeDoc struct {
	CPUMillicores int64 `json:"cpu_millicores"`
	MemoryMiB     int64 `json:"memory_mib"`
}

// BoxSizes are class's default box size and ceiling, CPU in millicores and
// memory in MiB, as its companies' engines are told them.
func BoxSizes(class *v1alpha1.EngineClass) (defaultCPU, defaultMiB, ceilingCPU, ceilingMiB int64) {
	containers := &class.Spec.Namespaces.PerCompany.Boxes.Containers
	d, c := boxSize(containers.DefaultRequest), boxSize(containers.Max)
	return d.CPUMillicores, d.MemoryMiB, c.CPUMillicores, c.MemoryMiB
}

// boxSize is the box size limits give: CPU in millicores and memory in whole
// MiB, rounded down so that a box never asks for more than the boxes
// namespace's LimitRange allows.
func boxSize(limits corev1.ResourceList) boxSizeDoc {
	return boxSizeDoc{
		CPUMillicores: limits.Cpu().MilliValue(),
		MemoryMiB:     limits.Memory().Value() / mebibyte,
	}
}

// placeInBoxPods makes doc place every run in the kubernetes cell alone: no
// local block is written, so no run can be placed on the engine pod, and
// Crewlet refuses an entry that names another cell. The boxes namespace's
// containers limits size every box: a box requests defaultRequest and is
// limited at max, the values the namespace's LimitRange holds it to.
func (r *renderer) placeInBoxPods(doc *sandboxDoc) {
	s := &r.in.Class.Spec.BoxPods
	containers := &r.in.Class.Spec.Namespaces.PerCompany.Boxes.Containers
	k := &kubernetesSandboxDoc{
		Namespace:     r.in.Company.Status.Namespaces.Boxes,
		Image:         s.Image,
		RuntimeClass:  s.RuntimeClassName,
		NodeSelector:  s.NodeSelector,
		DefaultSize:   boxSize(containers.DefaultRequest),
		Ceiling:       boxSize(containers.Max),
		MaxRunSeconds: s.MaxRunSeconds,
	}
	for _, t := range s.Tolerations {
		k.Tolerations = append(k.Tolerations, boxTolerationDoc{
			Key: t.Key, Operator: string(t.Operator), Value: t.Value, Effect: string(t.Effect),
		})
	}
	doc.DefaultRunIn = sandboxKubernetes
	doc.Local = nil
	doc.Kubernetes = k
}

// chromiumSandboxWaived is Crewlet's chromium_sandbox that runs Chromium with
// --no-sandbox.
const chromiumSandboxWaived = "waived"

// waiveChromiumSandbox writes the class's waived Chromium sandbox into doc's
// kubernetes block while one of its seats has a browser and launches a box:
// Crewlet refuses a chromium_sandbox no browser seat's box reads. Required,
// the default, is never written.
func (r *renderer) waiveChromiumSandbox(doc *companyDoc) {
	sandbox := doc.Providers.Sandbox
	if sandbox == nil || sandbox.Kubernetes == nil || len(doc.Providers.LLM) == 0 ||
		r.in.Class.Spec.BoxPods.ChromiumSandbox != v1alpha1.BoxChromiumSandboxWaived ||
		!hasBrowserSeat(doc.Roles, doc.Units, doc.Providers.launchesBox) {
		return
	}
	sandbox.Kubernetes.ChromiumSandbox = chromiumSandboxWaived
}

// hasBrowserSeat reports whether a role of roles or of units, at any depth,
// gives its executor a browser and launches a box on its executor chain.
func hasBrowserSeat(roles []roleDoc, units []unitDoc, launches func(chain []string) bool) bool {
	for i := range roles {
		if roles[i].Sandbox != nil && roles[i].Sandbox.Browser && launches(roles[i].LLM.Default) {
			return true
		}
	}
	for i := range units {
		if hasBrowserSeat(units[i].Roles, units[i].Children, launches) {
			return true
		}
	}
	return false
}

// launchesBox reports whether Crewlet starts a box for a seat whose executor
// chain is chain. A chain naming a fleet alone starts none while no member of
// the fleet is a providers.llm entry: the seat waits for one to join.
func (p *providersDoc) launchesBox(chain []string) bool {
	if len(chain) != 1 {
		return true
	}
	name, fleet := strings.CutPrefix(chain[0], fleetRefPrefix)
	if !fleet {
		return true
	}
	return slices.ContainsFunc(p.LLMFleets[name].Members, func(member string) bool {
		_, ok := p.LLM[member]
		return ok
	})
}
