package controller

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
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
		annotations := make(map[string]string, len(settings.Annotations))
		for key, template := range settings.Annotations {
			annotations[key] = render.ExpandTemplate(string(template), c)
		}
		service.WithAnnotations(annotations)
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
	case refusedForGood(err):
		exposed.Reason = crewletaiv1alpha1.ReasonEmailServiceRefused
		exposed.Message = ended(fmt.Sprintf("The API server refused Service %s, which is left as it was: %v", name, err))
		if c.Status.Email, err = r.standingMailAddress(ctx, c, name); err != nil {
			return err
		}
	case err != nil:
		return err
	default:
		c.Status.Email = mailAddress(balancerOf(service))
		exposed.Status, exposed.Reason, exposed.Message = mailExposed(name, &c.Status.Email)
	}
	exposed.Message = bounded(exposed.Message)
	meta.SetStatusCondition(&c.Status.Conditions, exposed)
	return nil
}

// balancerOf is what the API server's answer to the apply says of the
// Service's load balancer.
func balancerOf(service *corev1ac.ServiceApplyConfiguration) []corev1.LoadBalancerIngress {
	if service.Status == nil || service.Status.LoadBalancer == nil {
		return nil
	}
	at := service.Status.LoadBalancer.Ingress
	out := make([]corev1.LoadBalancerIngress, len(at))
	for i := range at {
		out[i] = corev1.LoadBalancerIngress{IP: value(at[i].IP), Hostname: value(at[i].Hostname)}
	}
	return out
}

// standingMailAddress is where the company's Service is reached that a refused
// change left as it was, whose address may have come since; nowhere, where none
// was ever made.
func (r *CompanyReconciler) standingMailAddress(
	ctx context.Context, c *crewletaiv1alpha1.Company, name string,
) (crewletaiv1alpha1.CompanyEmailStatus, error) {
	service := &corev1.Service{}
	err := r.APIReader.Get(ctx, types.NamespacedName{Namespace: c.Namespace, Name: name}, service)
	switch {
	case apierrors.IsNotFound(err):
		return crewletaiv1alpha1.CompanyEmailStatus{}, nil
	case err != nil:
		return crewletaiv1alpha1.CompanyEmailStatus{}, fmt.Errorf("reading Service %s/%s: %w", c.Namespace, name, err)
	case !metav1.IsControlledBy(service, c):
		return crewletaiv1alpha1.CompanyEmailStatus{}, nil
	default:
		return mailAddress(service.Status.LoadBalancer.Ingress), nil
	}
}

// mailAddress is where a load balancer is reached: its addresses, each once,
// since the API server takes one twice in a Service's status and refuses it in
// a Company's, or the name its platform gives instead.
func mailAddress(balancer []corev1.LoadBalancerIngress) crewletaiv1alpha1.CompanyEmailStatus {
	var out crewletaiv1alpha1.CompanyEmailStatus
	for i := range balancer {
		at := &balancer[i]
		if at.IP != "" && len(out.Addresses) < maxMailAddresses && !slices.Contains(out.Addresses, at.IP) {
			out.Addresses = append(out.Addresses, at.IP)
		}
		if out.Hostname == "" {
			out.Hostname = at.Hostname
		}
	}
	return out
}

// maxMailAddresses is what status.email.addresses holds: a balancer has one
// for each family of the cluster, and some platforms one for each zone.
const maxMailAddresses = 16

// mailExposed is EmailExposed for a Service that stands at address.
func mailExposed(name string, address *crewletaiv1alpha1.CompanyEmailStatus) (metav1.ConditionStatus, string, string) {
	reached := slices.DeleteFunc(slices.Clone(address.Addresses), private)
	switch {
	case len(reached) > 0:
		return metav1.ConditionTrue, crewletaiv1alpha1.ReasonEmailAddressAssigned, fmt.Sprintf(
			"Other mail servers reach the company's at port %d of %s, which the A or AAAA entry of its server's name is to give.",
			render.SMTPPort, strings.Join(reached, " and "))
	case len(address.Addresses) > 0:
		return metav1.ConditionFalse, crewletaiv1alpha1.ReasonEmailAddressPrivate, fmt.Sprintf(
			"The load balancer of Service %s stands at %s, a private address that no other mail server reaches. Ask for a "+
				"public one in the class's spec.email.service, or have the public address in front of it lead port %d there "+
				"and give the entry of the server's name that one.", name, strings.Join(address.Addresses, " and "), render.SMTPPort)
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

// sharedAddresses are what a provider's customers share behind its own
// address (RFC 6598), which netip counts as public.
var sharedAddresses = netip.MustParsePrefix("100.64.0.0/10")

// private reports whether an address is one that nobody outside reaches.
func private(address string) bool {
	ip, err := netip.ParseAddr(address)
	return err == nil && (ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLoopback() || sharedAddresses.Contains(ip))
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
