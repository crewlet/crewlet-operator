package controller

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// emailEngine is an engine image that has agents' email.
var emailEngine = "ghcr.io/crewlet/crewlet:" + render.ReadSince(render.KeyEmail)

// balancerAddress is the one a mail server's load balancer is given.
const balancerAddress = "203.0.113.25"

// emailOfNimbus is a whole spec.email, with its switch as given.
func emailOfNimbus(enabled bool) crewletaiv1alpha1.CompanyEmail {
	return crewletaiv1alpha1.CompanyEmail{
		Enabled: &enabled, Domain: "agents.example.com", ServerName: "mx.agents.example.com",
		OutgoingName: "out.agents.example.com", Contact: "https://example.com/contact",
		Footer:        "Example Ltd., 1 Main Street",
		PostmasterRef: crewletaiv1alpha1.LocalObjectReference{Name: "support"},
		Checks: crewletaiv1alpha1.EmailChecks{
			Model:       crewletaiv1alpha1.LLMProviderReference{Name: "strong"},
			SecondModel: crewletaiv1alpha1.LLMProviderReference{Name: "second"},
		},
	}
}

// TestTurningEmailOnRestartsNoPod: the data pods' template and the file they
// start with are the same with spec.email absent, off and on, so the switch
// never replaces the company's only engine pod. The runtime suite holds the
// Service and the network rules to the same.
//
// Mutation: give dataRoles, the container's port or the mesh's exclusions any
// field of the Company, and this fails.
func TestTurningEmailOnRestartsNoPod(t *testing.T) {
	t.Parallel()
	class := meshClass(crewletaiv1alpha1.SeatPoolsForbidden, nil)
	class.Spec.Email = &crewletaiv1alpha1.EmailSettings{TrustedProxies: []string{"192.0.2.0/24"}}
	pod := func(email crewletaiv1alpha1.CompanyEmail) (file, template []byte) {
		company := &crewletaiv1alpha1.Company{Namespace: testTenant, Name: companyName}
		company.Spec.Email = email
		bootstrap, err := render.Bootstrap(&render.BootstrapInput{
			Company: company, Class: class, Engine: emailEngine,
			Tokens:      render.APITokens{Operator: strings.Repeat("a", 64), Access: strings.Repeat("b", 64)},
			Keyring:     render.Keyring{ActiveKeyID: "k1", Keys: map[string]string{"k1": "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="}},
			VolumeSize:  resource.MustParse("16Gi"),
			ExternalURL: "http://localhost:8080",
			PublicURL:   "http://nimbus-engine.tenant.svc:8081",
		})
		if err != nil {
			t.Fatal(err)
		}
		tpl, err := podTemplate(company, class, &workload{
			image: emailEngine, bootstrap: bootstrap, bootstrapHash: "h", startupSeconds: dataPodBootWindow(class),
		})
		if err != nil {
			t.Fatal(err)
		}
		if template, err = json.Marshal(tpl); err != nil {
			t.Fatal(err)
		}
		return bootstrap.YAML, template
	}
	file, template := pod(crewletaiv1alpha1.CompanyEmail{})
	if !bytes.Contains(file, []byte("- mail\n")) || !bytes.Contains(template, []byte(`"containerPort":2525`)) {
		t.Fatalf("a data pod whose class offers email is no mail server:\n%s\n%s", file, template)
	}
	for _, on := range []bool{false, true} {
		gotFile, gotTemplate := pod(emailOfNimbus(on))
		if !bytes.Equal(gotFile, file) {
			t.Errorf("with email %t the pods start with another crewlet.yaml:\n%s\nwant\n%s", on, gotFile, file)
		}
		if !bytes.Equal(gotTemplate, template) {
			t.Errorf("with email %t the pods are replaced:\n%s\nwant\n%s", on, gotTemplate, template)
		}
	}
}

// TestAMailServersPortsAreLeftOutOfAMeshsCapture: a sidecar in front of the
// mail server's port would hide whose address each writer has, and one on the
// way out would wait for the engine to speak first, where the other side does.
// Both are left out in Istio's and Linkerd's annotations, beside the ports the
// class and the leaf listener leave out, on a pod that is a mail server alone.
func TestAMailServersPortsAreLeftOutOfAMeshsCapture(t *testing.T) {
	t.Parallel()
	company := &crewletaiv1alpha1.Company{Namespace: testTenant, Name: companyName}
	for _, c := range []struct {
		name     string
		image    string
		offered  bool
		policy   crewletaiv1alpha1.SeatPoolPolicy
		in, out  string
		ownPorts map[string]string
	}{
		{name: "no offer", image: emailEngine},
		{name: "an engine without email", image: "ghcr.io/crewlet/crewlet:v1.1.0", offered: true},
		{name: "a mail server", image: emailEngine, offered: true, in: "2525", out: "25"},
		{
			name: "a mail server that seat pods join, in a class with ports of its own", image: emailEngine, offered: true,
			policy: crewletaiv1alpha1.SeatPoolsAllowed, in: "7422,2525", out: "6380,25",
			ownPorts: map[string]string{istioExcludeOutboundPorts: "6380", linkerdSkipOutboundPorts: "6380"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			class := meshClass(cmp.Or(c.policy, crewletaiv1alpha1.SeatPoolsForbidden), c.ownPorts)
			if c.offered {
				class.Spec.Email = &crewletaiv1alpha1.EmailSettings{}
			}
			pod := decodedPod(t)(podTemplate(company, class, &workload{
				image: c.image, bootstrap: &render.BootstrapDocument{}, startupSeconds: dataPodBootWindow(class),
			}))
			for key, want := range map[string]string{
				istioExcludeInboundPorts: c.in, linkerdSkipInboundPorts: c.in,
				istioExcludeOutboundPorts: c.out, linkerdSkipOutboundPorts: c.out,
			} {
				if got := pod.Annotations[key]; got != want {
					t.Errorf("%s is %q, want %q", key, got, want)
				}
			}
		})
	}
}

// TestAMailServersPodIsToldItsNode: a pod can't tell which node it is on, and a
// Linux without the lock for the reader of an email is mended on that node. A
// pod that is no mail server gets no new variable, so it isn't replaced.
func TestAMailServersPodIsToldItsNode(t *testing.T) {
	t.Parallel()
	class := &crewletaiv1alpha1.EngineClass{}
	class.Spec.Email = &crewletaiv1alpha1.EmailSettings{}
	for image, want := range map[string][]corev1.EnvVar{
		"ghcr.io/crewlet/crewlet:v1.1.0": nil,
		emailEngine: {{Name: "CREWLET_KUBERNETES_NODE", ValueFrom: &corev1.EnvVarSource{
			FieldRef: &corev1.ObjectFieldSelector{APIVersion: "v1", FieldPath: "spec.nodeName"},
		}}},
	} {
		pod := decodedPod(t)(podTemplate(&crewletaiv1alpha1.Company{Namespace: testTenant, Name: companyName}, class, &workload{
			image: image, bootstrap: &render.BootstrapDocument{}, startupSeconds: dataPodBootWindow(class),
		}))
		got := slices.DeleteFunc(pod.Spec.Containers[0].Env, func(e corev1.EnvVar) bool { return e.Name != envKubernetesNode })
		if !equality.Semantic.DeepEqual(got, want) {
			t.Errorf("the pod of %s is told its node by %+v, want %+v", image, got, want)
		}
	}
}

// TestAnAgentsPodReachesNoPort25: where a class offers email, every rule that
// lets a box out names its ports, and none of them is TCP's 25, over IPv4 and
// IPv6 and to the class's own peers alike. No rule names a protocol without
// ports, which is every port of it.
//
// Mutation: leave the ports out of the peers' rule, or let a range start at 25,
// and this fails.
func TestAnAgentsPodReachesNoPort25(t *testing.T) {
	t.Parallel()
	company := &crewletaiv1alpha1.Company{Namespace: testTenant, Name: companyName}
	class := &crewletaiv1alpha1.EngineClass{}
	class.Spec.NetworkPolicy.Egress.ExceptCIDRs = []string{clusterCIDR, "fd00::/8"}
	class.Spec.BoxPods.Egress.To = []crewletaiv1alpha1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{}}}

	ports := func() []string {
		var out []string
		rules := boxesPolicy(company, class).Spec.Egress
		for i := range rules {
			rule := &rules[i]
			if len(rule.Ports) == 0 {
				out = append(out, fmt.Sprintf("%d peers: every port", len(rule.To)))
				continue
			}
			for _, p := range rule.Ports {
				first, last := p.Port.IntVal, p.Port.IntVal
				if p.EndPort != nil {
					last = *p.EndPort
				}
				out = append(out, fmt.Sprintf("%d peers: %s %d-%d", len(rule.To), *p.Protocol, first, last))
			}
		}
		return out
	}
	shared := []string{"1 peers: UDP 53-53", "1 peers: TCP 53-53", "1 peers: TCP 8081-8081"}
	if got, want := ports(), append(slices.Clone(shared), "2 peers: every port", "1 peers: every port"); !slices.Equal(got, want) {
		t.Errorf("without email the boxes reach %q, want %q", got, want)
	}
	class.Spec.Email = &crewletaiv1alpha1.EmailSettings{}
	want := append(slices.Clone(shared),
		"2 peers: TCP 1-24", "2 peers: TCP 26-65535", "2 peers: UDP 1-65535",
		"1 peers: TCP 1-24", "1 peers: TCP 26-65535", "1 peers: UDP 1-65535")
	if got := ports(); !slices.Equal(got, want) {
		t.Errorf("in a class that offers email the boxes reach %q, want %q", got, want)
	}
}

// TestTheStatusSaysWhereTheMailServerIsReached: an address of either family,
// every one a balancer has, once and no more than the status holds, the name a
// platform gives instead, and that there is none yet. An address no other mail
// server reaches is shown, and never called one that they do.
func TestTheStatusSaysWhereTheMailServerIsReached(t *testing.T) {
	t.Parallel()
	at := func(addresses ...string) []corev1.LoadBalancerIngress {
		out := make([]corev1.LoadBalancerIngress, len(addresses))
		for i, address := range addresses {
			out[i].IP = address
		}
		return out
	}
	many := make([]string, maxMailAddresses+1)
	for i := range many {
		many[i] = fmt.Sprintf("203.0.113.%d", i+1)
	}
	const (
		assigned = crewletaiv1alpha1.ReasonEmailAddressAssigned
		private  = crewletaiv1alpha1.ReasonEmailAddressPrivate
		public   = "203.0.113.7"
	)
	for _, c := range []struct {
		name      string
		balancer  []corev1.LoadBalancerIngress
		addresses []string
		hostname  string
		status    metav1.ConditionStatus
		reason    string
		says      string
	}{
		{"none yet", nil, nil, "", metav1.ConditionFalse, crewletaiv1alpha1.ReasonEmailAddressPending,
			"has no address yet. If it gets none, `kubectl describe service nimbus-mail`"},
		{"two families", at(public, "2001:db8::7"), []string{public, "2001:db8::7"}, "",
			metav1.ConditionTrue, assigned, "port 25 of 203.0.113.7 and 2001:db8::7, "},
		{"a name", []corev1.LoadBalancerIngress{{Hostname: "lb.example.net"}}, nil, "lb.example.net",
			metav1.ConditionTrue, assigned, "look up the address behind it"},
		{"one address twice, which a Service's status takes and a Company's refuses", at(public, "2001:db8::7", public),
			[]string{public, "2001:db8::7"}, "", metav1.ConditionTrue, assigned, "port 25 of 203.0.113.7 and 2001:db8::7, "},
		{"more than the status holds", at(many...), many[:maxMailAddresses], "",
			metav1.ConditionTrue, assigned, many[maxMailAddresses-1] + ", which"},
		{"an address inside", at("10.1.2.3"), []string{"10.1.2.3"}, "",
			metav1.ConditionFalse, private, "at 10.1.2.3, a private address that no other mail server reaches"},
		{"an address inside of each family", at("192.168.0.9", "fd00::9"), []string{"192.168.0.9", "fd00::9"}, "",
			metav1.ConditionFalse, private, "at 192.168.0.9 and fd00::9, a private address"},
		{"a shared address", at("100.64.0.9"), []string{"100.64.0.9"}, "", metav1.ConditionFalse, private, "at 100.64.0.9"},
		{"an address of the link", at("169.254.7.7"), []string{"169.254.7.7"}, "", metav1.ConditionFalse, private, "at 169.254.7.7"},
		{"one inside beside a public one", at("fd00::9", public), []string{"fd00::9", public}, "",
			metav1.ConditionTrue, assigned, "port 25 of 203.0.113.7, "},
	} {
		got := mailAddress(c.balancer)
		if !slices.Equal(got.Addresses, c.addresses) || got.Hostname != c.hostname {
			t.Errorf("%s: the status is %+v, want %v and %q", c.name, got, c.addresses, c.hostname)
		}
		status, reason, message := mailExposed("nimbus-mail", &got)
		if status != c.status || reason != c.reason || !strings.Contains(message, c.says) {
			t.Errorf("%s: EmailExposed is %s %s (%s), want %s %s that says %q", c.name, status, reason, message, c.status, c.reason, c.says)
		}
	}
}

// answered is the API server's no to a request, by the code and the reason it
// gives. An admission webhook that names no code comes as 400 without a reason.
func answered(code int32, reason metav1.StatusReason) error {
	return &apierrors.StatusError{ErrStatus: metav1.Status{Status: metav1.StatusFailure, Code: code, Reason: reason, Message: "no"}}
}

// TestARefusedMailServiceHoldsNothingBack: a Service the API server refuses for
// good, by a quota, a rule of its own or an admission webhook, which says 400
// and no reason unless it was given a code, is EmailServiceRefused, and the
// reconcile goes on; the address is the one the Service as it stands has, or
// none where there is no Service. A server that is busy or slow, or a write that
// came between, is asked again instead.
//
// Mutation: go by the reason of the refusal (apierrors.IsForbidden and
// IsInvalid), take a conflict for a refusal, or leave the status as it was, and
// this fails.
func TestARefusedMailServiceHoldsNothingBack(t *testing.T) {
	t.Parallel()
	company := &crewletaiv1alpha1.Company{Namespace: testTenant, Name: companyName, UID: types.UID(testCompanyUID)}
	class := &crewletaiv1alpha1.EngineClass{Name: "offering"}
	class.Spec.Email = &crewletaiv1alpha1.EmailSettings{}
	owned := []metav1.OwnerReference{{
		APIVersion: crewletaiv1alpha1.GroupVersion.String(), Kind: render.KindCompany, Name: companyName, UID: company.UID, Controller: new(true),
	}}
	standing := &corev1.Service{Namespace: testTenant, Name: mailServiceName(company), OwnerReferences: owned,
		Status: corev1.ServiceStatus{LoadBalancer: corev1.LoadBalancerStatus{Ingress: []corev1.LoadBalancerIngress{{IP: balancerAddress}}}}}
	services := corev1.Resource("services")
	for _, c := range []struct {
		name    string
		err     error
		refused bool
	}{
		{"a webhook that names no code", answered(http.StatusBadRequest, ""), true},
		{"a quota on load balancers", apierrors.NewForbidden(services, standing.Name, errors.New("exceeded quota")), true},
		{"another load balancer class", apierrors.NewInvalid(serviceGVK.GroupKind(), standing.Name, nil), true},
		{"a webhook's code of its own", answered(http.StatusTeapot, ""), true},
		{"the operator's own token", apierrors.NewUnauthorized("expired"), false},
		{"a write that came between", apierrors.NewConflict(services, standing.Name, errors.New("changed")), false},
		{"too many requests", apierrors.NewTooManyRequests("busy", 1), false},
		{"a request that took too long", answered(http.StatusRequestTimeout, metav1.StatusReasonTimeout), false},
		{"a webhook that does not answer", apierrors.NewInternalError(errors.New("failed calling webhook")), false},
		{"a server that is out of reach", context.DeadlineExceeded, false},
	} {
		for _, stands := range []bool{true, false} {
			objects := []client.Object{}
			if stands {
				objects = append(objects, standing.DeepCopy())
			}
			cluster := interceptor.NewClient(fakeClient().WithObjects(objects...).Build(), interceptor.Funcs{
				Apply: func(context.Context, client.WithWatch, runtime.ApplyConfiguration, ...client.ApplyOption) error {
					return c.err
				},
			})
			r := &CompanyReconciler{Client: cluster, APIReader: cluster}
			got := company.DeepCopy()
			got.Status.Email.Addresses = []string{"192.0.2.99"}
			err := r.reconcileMail(t.Context(), got, class)
			exposed := meta.FindStatusCondition(got.Status.Conditions, crewletaiv1alpha1.ConditionEmailExposed)
			if !c.refused {
				if !errors.Is(err, c.err) || exposed != nil {
					t.Errorf("%s: the reconcile ends with %v and EmailExposed is %+v, want it to try again", c.name, err, exposed)
				}
				continue
			}
			if err != nil || exposed == nil || exposed.Status != metav1.ConditionFalse ||
				exposed.Reason != crewletaiv1alpha1.ReasonEmailServiceRefused {
				t.Errorf("%s: the reconcile ends with %v and EmailExposed is %+v, want EmailServiceRefused and no error", c.name, err, exposed)
			}
			var want []string
			if stands {
				want = []string{balancerAddress}
			}
			if !slices.Equal(got.Status.Email.Addresses, want) {
				t.Errorf("%s: the status gives %v while the Service stands: %t; want %v", c.name, got.Status.Email.Addresses, stands, want)
			}
		}
	}
}

// TestAMailServiceOfSomebodyElseHasNoAddressOfTheCompanys: once a Service of
// the name is not the company's, no address it had is given for its DNS entry.
//
// Mutation: keep status.email at a name conflict, and this fails.
func TestAMailServiceOfSomebodyElseHasNoAddressOfTheCompanys(t *testing.T) {
	t.Parallel()
	company := &crewletaiv1alpha1.Company{Namespace: testTenant, Name: companyName, UID: types.UID(testCompanyUID)}
	company.Status.Email.Addresses = []string{balancerAddress}
	class := &crewletaiv1alpha1.EngineClass{Name: "offering"}
	class.Spec.Email = &crewletaiv1alpha1.EmailSettings{}
	cluster := fakeClient().WithObjects(&corev1.Service{Namespace: testTenant, Name: mailServiceName(company)}).Build()
	r := &CompanyReconciler{Client: cluster, APIReader: cluster}
	if err := r.reconcileMail(t.Context(), company, class); err != nil {
		t.Fatal(err)
	}
	exposed := meta.FindStatusCondition(company.Status.Conditions, crewletaiv1alpha1.ConditionEmailExposed)
	if exposed == nil || exposed.Reason != crewletaiv1alpha1.ReasonNameConflict || len(company.Status.Email.Addresses) > 0 {
		t.Errorf("EmailExposed is %+v with the addresses %v, want NameConflict and none", exposed, company.Status.Email.Addresses)
	}
}

// mailPortOf is the port of a pod's engine container by which email comes in,
// nil where it has none.
func mailPortOf(pod *corev1.PodTemplateSpec) *corev1.ContainerPort {
	for i := range pod.Spec.Containers[0].Ports {
		if p := &pod.Spec.Containers[0].Ports[i]; p.Name == mailPortName {
			return p
		}
	}
	return nil
}
