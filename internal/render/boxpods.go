package render

import (
	"github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// A class's spec.boxPods places every executor run of its companies in
// Crewlet's kubernetes cell: a pod the company's engine starts in the
// company's boxes namespace, inside guards the operator owns, and drives
// over the remote box protocol (ADR-0014, docs/reference/box-pods.md).

// BoxPort is the port a box pod's helper serves the remote box protocol on,
// which the engine pods dial and the boxes namespace's policy admits them to.
const BoxPort int32 = 8443

// UsesBoxPods reports whether class has its companies' engines start their
// boxes as pods: its boxPods names an image, which the API requires of it.
func UsesBoxPods(class *v1alpha1.EngineClass) bool {
	return class != nil && class.Spec.BoxPods.Image != ""
}
