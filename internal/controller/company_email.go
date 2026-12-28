package controller

import (
	"context"
	"errors"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	networkingv1ac "k8s.io/client-go/applyconfigurations/networking/v1"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// What a company's agents need for email stands from the moment its class
// offers email (EngineClass.spec.email), and nothing here or in the pod's
// template asks whether the company's own is on (ADR-0021): the switch goes
// into the company document alone. The Service and the network rules follow
// the offer; what is in the pod follows the engine it runs as well
// (render.RunsMail).
const (
	// componentMail labels the Service in front of a company's mail server.
	componentMail = "mail"
	// mailPortName names render.MailPort on the data pods, and smtpPortName
	// the port of the Service that leads to it.
	mailPortName = "mail"
	smtpPortName = "smtp"
)

func mailServiceName(c *crewletaiv1alpha1.Company) string { return c.Name + "-mail" }

// reconcileMail writes the Service <c>-mail, the load balancer by which other
// mail servers reach the company's, while its class offers email, and deletes
// it otherwise; it records EmailExposed and status.email. The address of each
// writer reaches the engine only through a balancer that sends to the pod's own
// node (externalTrafficPolicy Local), or one that says it in a PROXY line:
// every rule against spam, and the proof of who wrote, rests on it.
//
// A Service the API server refuses holds nothing else back: the company runs
// without email, and EmailExposed says why. It is never deleted to be made
// again, since the address that others write to would go with it.
func (r *CompanyReconciler) reconcileMail(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) error {
	name := mailServiceName(c)
	if !render.OffersEmail(class) {
		meta.RemoveStatusCondition(&c.Status.Conditions, crewletaiv1alpha1.ConditionEmailExposed)
		c.Status.Email = crewletaiv1alpha1.CompanyEmailStatus{}
		return r.deleteControlled(ctx, c, serviceGVK, name)
	}
	settings := &class.Spec.Email.Service
	spec := corev1ac.ServiceSpec().
		WithType(corev1.ServiceTypeLoadBalancer).
		WithExternalTrafficPolicy(corev1.ServiceExternalTrafficPolicyLocal).
		WithSelector(selectorFor(c, componentData)).
		WithPorts(corev1ac.ServicePort().
			WithName(smtpPortName).
			WithProtocol(corev1.ProtocolTCP).
			WithPort(render.SMTPPort).
			// By name, so that no pod whose engine has no email is sent any.
			WithTargetPort(intstr.FromString(mailPortName)))
	if settings.LoadBalancerClass != "" {
		spec.WithLoadBalancerClass(settings.LoadBalancerClass)
	}
	service := corev1ac.Service(name, c.Namespace).
		WithLabels(labelsFor(c, componentMail)).
		WithOwnerReferences(ownerReference(c)).
		WithSpec(spec)
	if len(settings.Annotations) > 0 {
		service.WithAnnotations(settings.Annotations)
	}
	exposed := metav1.Condition{
		Type: crewletaiv1alpha1.ConditionEmailExposed, Status: metav1.ConditionFalse, ObservedGeneration: c.Generation,
	}
	err := r.apply(ctx, c, serviceGVK, name, service)
	conflict, taken := errors.AsType[*nameConflictError](err)
	switch {
	case taken:
		exposed.Reason, exposed.Message = crewletaiv1alpha1.ReasonNameConflict, conflict.message()
		c.Status.Email = crewletaiv1alpha1.CompanyEmailStatus{}
	case apierrors.IsInvalid(err), apierrors.IsForbidden(err):
		exposed.Reason = crewletaiv1alpha1.ReasonEmailServiceRefused
		exposed.Message = ended(fmt.Sprintf("The API server refused Service %s, which is left as it was: %v", name, err))
	case err != nil:
		return err
	default:
		c.Status.Email = mailAddress(service)
		exposed.Status, exposed.Reason, exposed.Message = mailExposed(name, &c.Status.Email)
	}
	exposed.Message = bounded(exposed.Message)
	meta.SetStatusCondition(&c.Status.Conditions, exposed)
	return nil
}

// mailAddress is where the load balancer of the Service, as the API server
// answered it, is reached: its addresses, or the name its platform gives
// instead.
func mailAddress(service *corev1ac.ServiceApplyConfiguration) crewletaiv1alpha1.CompanyEmailStatus {
	var out crewletaiv1alpha1.CompanyEmailStatus
	if service.Status == nil || service.Status.LoadBalancer == nil {
		return out
	}
	for i := range service.Status.LoadBalancer.Ingress {
		at := &service.Status.LoadBalancer.Ingress[i]
		if ip := value(at.IP); ip != "" && len(out.Addresses) < maxMailAddresses {
			out.Addresses = append(out.Addresses, ip)
		}
		if out.Hostname == "" {
			out.Hostname = value(at.Hostname)
		}
	}
	return out
}

// maxMailAddresses is what status.email.addresses holds: a balancer has one
// for each family of the cluster, and some platforms one for each zone.
const maxMailAddresses = 16

// mailExposed is EmailExposed for a Service that stands at address.
func mailExposed(name string, address *crewletaiv1alpha1.CompanyEmailStatus) (metav1.ConditionStatus, string, string) {
	switch {
	case len(address.Addresses) > 0:
		return metav1.ConditionTrue, crewletaiv1alpha1.ReasonEmailAddressAssigned, fmt.Sprintf(
			"Other mail servers reach the company's at port %d of %s, which the A or AAAA entry of its server's name is to give.",
			render.SMTPPort, strings.Join(address.Addresses, " and "))
	case address.Hostname != "":
		return metav1.ConditionTrue, crewletaiv1alpha1.ReasonEmailAddressAssigned, ended(fmt.Sprintf(
			"The platform gives the load balancer of Service %s a name and no address: look up the address behind it, "+
				"which has to stay the same, and give the entry of the server's name that address. The name is %s",
			name, address.Hostname))
	default:
		return metav1.ConditionFalse, crewletaiv1alpha1.ReasonEmailAddressPending, fmt.Sprintf(
			"The load balancer of Service %s has no address yet. If it gets none, `kubectl describe service %s` says why: "+
				"a cluster needs a controller that makes load balancers.", name, name)
	}
}

// mailIngress admits other mail servers to the port of the company's, from
// everywhere: who may write is for the engine to decide, and the checks a load
// balancer makes of the port come from networks no list here could name.
func mailIngress() *networkingv1ac.NetworkPolicyIngressRuleApplyConfiguration {
	return networkingv1ac.NetworkPolicyIngressRule().WithPorts(tcpPort(render.MailPort))
}

// portsButSMTP are the ports of a box's rules to the outside where a class
// offers email: every one of TCP and UDP but TCP's 25, so that an agent cannot
// send an email past the engine, which checks each. The rules name both
// protocols by range, since one with a protocol and no port is every port of
// it, and a network plugin that cannot read endPort takes a range for its first
// port alone: such a cluster closes too much, and never port 25 too little.
func portsButSMTP() []*networkingv1ac.NetworkPolicyPortApplyConfiguration {
	ports := func(protocol corev1.Protocol, first, last int32) *networkingv1ac.NetworkPolicyPortApplyConfiguration {
		return networkingv1ac.NetworkPolicyPort().
			WithProtocol(protocol).WithPort(intstr.FromInt32(first)).WithEndPort(last)
	}
	return []*networkingv1ac.NetworkPolicyPortApplyConfiguration{
		ports(corev1.ProtocolTCP, 1, render.SMTPPort-1),
		ports(corev1.ProtocolTCP, render.SMTPPort+1, maxPort),
		ports(corev1.ProtocolUDP, 1, maxPort),
	}
}

// maxPort is the highest port there is.
const maxPort = 65535
