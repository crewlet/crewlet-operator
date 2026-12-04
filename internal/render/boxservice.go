package render

import (
	"cmp"
	"fmt"
	"strconv"

	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/secretref"
)

// A class's spec.boxService places every executor run of its companies in
// Crewlet's remote cell: a box the class's box service makes in the
// company's boxes namespace, which the engine drives over the remote box
// protocol with a token of the company's own (ADR-0014). The document names
// the service and the token's store entry; the operator mints the token and
// keeps its digest in the company's account on the service
// (internal/controller, company_boxservice.go).

// sandboxRemote is Crewlet's remote cell: a box on a box service, driven
// over the remote box protocol.
const sandboxRemote = "remote"

// The box service's defaults, for what a class leaves unset. A box is sized
// for one harness and one checkout; two boxes a company is one seat running
// while another's run is parked on a person's question.
const (
	DefaultBoxServicePort     int32 = 8443
	DefaultMaxBoxesPerCompany int32 = 2
)

// The default box size: one vCPU and 2Gi fit a harness's runtime with a
// build beside it on the smallest general purpose node, and 10Gi holds a
// checkout and a harness's home with room for a build's output.
var (
	DefaultBoxCPU              = resource.MustParse("1")
	DefaultBoxMemory           = resource.MustParse("2Gi")
	DefaultBoxEphemeralStorage = resource.MustParse("10Gi")
)

// BoxServiceTokenKey is the key of the Secret holding a Company's box
// service token, in the namespace its engine runs in: the document refers to
// it as ${StoreName(key)}, and the secret sync pushes its value into the
// engine's store, so a rotation reaches the running engine without a
// restart.
const BoxServiceTokenKey = "token"

// BoxServiceTokenSecretName is the Secret, in the namespace a Company's
// engine runs in, that holds the token its engine presents to the class's
// box service.
func BoxServiceTokenSecretName(c *v1alpha1.Company) string { return c.Name + "-box-service" }

// BoxServiceTokenRef is the reference the document makes to c's box service
// token: in the workload namespace the class's namespaces mode PerCompany,
// which spec.boxService requires, created for it.
func BoxServiceTokenRef(c *v1alpha1.Company) secretref.Key {
	return secretref.Key{
		Namespace: cmp.Or(c.Status.Namespaces.Workload, c.Namespace),
		Name:      BoxServiceTokenSecretName(c),
		Key:       BoxServiceTokenKey,
	}
}

// UsesBoxService reports whether class runs its companies' boxes on a box
// service.
func UsesBoxService(class *v1alpha1.EngineClass) bool {
	return class != nil && class.Spec.BoxService.ServiceName != ""
}

// BoxServiceURL is where every engine of the class dials its box service:
// the Service's name in its namespace, over https, which Crewlet requires of
// a service off its host since every request carries the token.
func BoxServiceURL(s *v1alpha1.BoxServiceSettings) string {
	return fmt.Sprintf("https://%s.%s.svc:%s", s.ServiceName, s.Namespace,
		strconv.Itoa(int(cmp.Or(s.Port, DefaultBoxServicePort))))
}

// BoxLimits are a class's box sizes and count with its defaults filled in:
// what the company's account on the box service holds.
type BoxLimits struct {
	CPU, Memory, EphemeralStorage resource.Quantity
	MaxBoxes                      int32
}

// BoxLimitsOf is s's limits, defaults filled in.
func BoxLimitsOf(s *v1alpha1.BoxServiceSettings) BoxLimits {
	or := func(q *resource.Quantity, def resource.Quantity) resource.Quantity {
		if q == nil {
			return def.DeepCopy()
		}
		return q.DeepCopy()
	}
	return BoxLimits{
		CPU:              or(s.Box.CPU, DefaultBoxCPU),
		Memory:           or(s.Box.Memory, DefaultBoxMemory),
		EphemeralStorage: or(s.Box.EphemeralStorage, DefaultBoxEphemeralStorage),
		MaxBoxes:         cmp.Or(s.MaxBoxesPerCompany, DefaultMaxBoxesPerCompany),
	}
}

// remoteSandboxDoc is Crewlet's remote backend: the box service and the
// token it knows the engine by, a ${NAME} reference to the store.
type remoteSandboxDoc struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

// placeOnBoxService makes doc place every run in the class's box service,
// the remote cell alone: no local backend is written, so no run can be
// placed on the engine pod, and Crewlet refuses an entry that names another
// cell.
func (r *renderer) placeOnBoxService(doc *sandboxDoc) {
	s := &r.in.Class.Spec.BoxService
	doc.DefaultRunIn = sandboxRemote
	doc.Local = nil
	doc.Remote = &remoteSandboxDoc{URL: BoxServiceURL(s), Token: r.secretKey(BoxServiceTokenRef(r.in.Company))}
}
