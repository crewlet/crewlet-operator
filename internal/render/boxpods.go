package render

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// A class's spec.boxPods places every executor run of its companies in
// Crewlet's kubernetes cell: a pod the company's engine starts in the
// Company's own namespace, inside guards the operator owns, and drives over
// the API server's pods/exec (ADR-0014, ADR-0016, docs/reference/box-pods.md).

// sandboxKubernetes is Crewlet's kubernetes cell: a box pod the engine starts
// in the cluster it runs in.
const sandboxKubernetes = "kubernetes"

// mebibyte is the unit a box's memory is written in.
const mebibyte = 1 << 20

// BoxShapeName is the ConfigMap the operator writes in the Company's
// namespace under box pods: the shape every box pod there must have and the
// engine account whose every pod must be one, which the admission policies
// crewlet-operator-box-pods and crewlet-operator-box-disk read as their
// parameters. One Company of a namespace may run box pods, so one name.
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
	// BoxShapeCPU and BoxShapeMemory are the ceiling every container of a
	// box pod is limited at, at most.
	BoxShapeCPU    = "cpu"
	BoxShapeMemory = "memory"
	// BoxShapeDiskRequest and BoxShapeDiskLimit are the ephemeral-storage
	// every container of a box pod is given as it is admitted, since the
	// engine states none.
	BoxShapeDiskRequest = "diskRequest"
	BoxShapeDiskLimit   = "diskLimit"
	// BoxShapeEngine is the engine's ServiceAccount, whose every pod and
	// Secret in the namespace must be a box's.
	BoxShapeEngine = "engineServiceAccount"
	// BoxShapeHomeClass and BoxShapeHomeSize are the StorageClass of every
	// home claim the engine creates and the most storage, in bytes, it may
	// ask for: empty while the company keeps no home, so the policy admits
	// none.
	BoxShapeHomeClass = "homeClass"
	BoxShapeHomeSize  = "homeSize"
)

// The disk every box pod is given where its class names none: the scheduler
// reserves boxDiskRequest on the box's node, room for a clone, a build and a
// browser's shared memory, which Chromium keeps in /tmp
// (--disable-dev-shm-usage); the kubelet evicts a box whose home, /tmp and
// state write more than boxDiskLimit, so one box cannot fill its node's
// disk.
var (
	boxDiskRequest = resource.MustParse("2Gi")
	boxDiskLimit   = resource.MustParse("10Gi")
)

// BoxDisk is the ephemeral-storage request and limit of every box pod of
// class: its size's, or 2Gi and 10Gi where it names none. The engine sets a
// box's CPU and memory alone, so the operator's admission gives each box its
// disk (docs/reference/box-pods.md).
func BoxDisk(class *v1alpha1.EngineClass) (request, limit resource.Quantity) {
	size := &class.Spec.BoxPods.Size
	request, named := size.Default[corev1.ResourceEphemeralStorage]
	if !named {
		return boxDiskRequest.DeepCopy(), boxDiskLimit.DeepCopy()
	}
	return request.DeepCopy(), size.Ceiling[corev1.ResourceEphemeralStorage].DeepCopy()
}

// BoxShape is BoxShapeName's data for class and the engine ServiceAccount
// engine: the image, RuntimeClass, hard time limit, node selector
// (key=value), tolerations, ceiling and disk every box pod must have, as its
// document gives them to the engine, and the account; and, where keepsHomes
// (Input.KeepsHomes), the class and size of every home claim.
func BoxShape(class *v1alpha1.EngineClass, engine string, keepsHomes bool) map[string]string {
	s := &class.Spec.BoxPods
	selector := make([]string, 0, len(s.NodeSelector))
	for _, key := range slices.Sorted(maps.Keys(s.NodeSelector)) {
		selector = append(selector, key+"="+s.NodeSelector[key])
	}
	tolerations := make([]string, 0, len(s.Tolerations))
	for _, t := range s.Tolerations {
		tolerations = append(tolerations, strings.Join([]string{t.Key, string(t.Operator), t.Value, string(t.Effect)}, "|"))
	}
	disk, diskLimit := BoxDisk(class)
	ceiling := boxSize(s.Size.Ceiling)
	homeClass, homeSize := "", ""
	if keepsHomes && KeepsHomes(s) {
		size := HomeSize(s.Homes)
		homeClass, homeSize = s.Homes.StorageClassName, strconv.FormatInt(size.Value(), 10)
	}
	return map[string]string{
		BoxShapeImage:         s.Image,
		BoxShapeRuntimeClass:  s.RuntimeClassName,
		BoxShapeMaxRunSeconds: strconv.FormatInt(int64(s.MaxRunSeconds), 10),
		BoxShapeNodeSelector:  strings.Join(selector, "\n"),
		BoxShapeTolerations:   strings.Join(tolerations, "\n"),
		// As the engine is told them, so the policy admits what it asks.
		BoxShapeCPU:         strconv.FormatInt(ceiling.CPUMillicores, 10) + "m",
		BoxShapeMemory:      strconv.FormatInt(ceiling.MemoryMiB, 10) + "Mi",
		BoxShapeDiskRequest: disk.String(),
		BoxShapeDiskLimit:   diskLimit.String(),
		BoxShapeEngine:      engine,
		BoxShapeHomeClass:   homeClass,
		BoxShapeHomeSize:    homeSize,
	}
}

// defaultHomeSize is a home claim's size where boxPods.homes.size is unset:
// Crewlet's DefaultKubeHomeBytes, 10 GiB.
var defaultHomeSize = resource.MustParse("10Gi")

// KeepsHomes reports whether s sets homes: their StorageClass, which the API
// requires of homes that are set, names one.
func KeepsHomes(s *v1alpha1.BoxPodsSettings) bool { return s.Homes.StorageClassName != "" }

// HomeSize is each home claim's size under homes: its size, or 10Gi.
func HomeSize(homes v1alpha1.BoxHomes) resource.Quantity {
	if homes.Size == nil {
		return defaultHomeSize.DeepCopy()
	}
	return homes.Size.DeepCopy()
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
	// StorageClass and HomeBytes keep each conversation's box home on a
	// claim, written only while the class's homes fit (Input.KeepsHomes).
	StorageClass string `json:"storage_class,omitempty"`
	HomeBytes    *int64 `json:"home_bytes,omitempty"`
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
	size := &class.Spec.BoxPods.Size
	d, c := boxSize(size.Default), boxSize(size.Ceiling)
	return d.CPUMillicores, d.MemoryMiB, c.CPUMillicores, c.MemoryMiB
}

// boxSize is the box size limits give: CPU in millicores and memory in whole
// MiB, rounded down so that a box never asks for more than the class's
// ceiling, which the box pods policy holds it to.
func boxSize(limits corev1.ResourceList) boxSizeDoc {
	return boxSizeDoc{
		CPUMillicores: limits.Cpu().MilliValue(),
		MemoryMiB:     limits.Memory().Value() / mebibyte,
	}
}

// placeInBoxPods makes doc place every run in the kubernetes cell alone: no
// local block is written, so no run can be placed on the engine pod, and
// Crewlet refuses an entry that names another cell. The engine starts its
// box pods in the Company's own namespace, where it runs, and sizes each from
// the class: a box requests at least the default size and is limited at the
// ceiling, which the box pods policy holds it to. The class's homes are
// named only once the operator found their StorageClass fit
// (Input.KeepsHomes): the engine keeps homes on whatever class it is told,
// unchecked where it may not read it.
func (r *renderer) placeInBoxPods(doc *sandboxDoc) {
	s := &r.in.Class.Spec.BoxPods
	k := &kubernetesSandboxDoc{
		Namespace:     r.in.Company.Namespace,
		Image:         s.Image,
		RuntimeClass:  s.RuntimeClassName,
		NodeSelector:  s.NodeSelector,
		DefaultSize:   boxSize(s.Size.Default),
		Ceiling:       boxSize(s.Size.Ceiling),
		MaxRunSeconds: s.MaxRunSeconds,
	}
	for _, t := range s.Tolerations {
		k.Tolerations = append(k.Tolerations, boxTolerationDoc{
			Key: t.Key, Operator: string(t.Operator), Value: t.Value, Effect: string(t.Effect),
		})
	}
	if KeepsHomes(s) && r.in.KeepsHomes {
		size := HomeSize(s.Homes)
		k.StorageClass, k.HomeBytes = s.Homes.StorageClassName, new(size.Value())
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
