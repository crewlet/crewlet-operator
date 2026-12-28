package controller

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// emailEngine is an engine image that has agents' email.
var emailEngine = "ghcr.io/crewlet/crewlet:" + render.ReadSince(render.KeyEmail)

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
			class := meshClass(cmpPolicy(c.policy), c.ownPorts)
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

func cmpPolicy(p crewletaiv1alpha1.SeatPoolPolicy) crewletaiv1alpha1.SeatPoolPolicy {
	if p == "" {
		return crewletaiv1alpha1.SeatPoolsForbidden
	}
	return p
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

	const everything = 0
	ports := func() []string {
		var out []string
		for i := range boxesPolicy(company, class).Spec.Egress {
			rule := &boxesPolicy(company, class).Spec.Egress[i]
			if len(rule.Ports) == 0 {
				out = append(out, fmt.Sprintf("%d peers: %d", len(rule.To), everything))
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
	if got, want := ports(), append(slices.Clone(shared), "2 peers: 0", "1 peers: 0"); !slices.Equal(got, want) {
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
// every one a balancer has, the name a platform gives instead, and that there
// is none yet.
func TestTheStatusSaysWhereTheMailServerIsReached(t *testing.T) {
	t.Parallel()
	service := func(at ...*corev1ac.LoadBalancerIngressApplyConfiguration) *corev1ac.ServiceApplyConfiguration {
		return corev1ac.Service("nimbus-mail", testTenant).WithStatus(
			corev1ac.ServiceStatus().WithLoadBalancer(corev1ac.LoadBalancerStatus().WithIngress(at...)))
	}
	ip := func(ip string) *corev1ac.LoadBalancerIngressApplyConfiguration {
		return corev1ac.LoadBalancerIngress().WithIP(ip)
	}
	for _, c := range []struct {
		name      string
		service   *corev1ac.ServiceApplyConfiguration
		addresses []string
		hostname  string
		status    metav1.ConditionStatus
		reason    string
		says      string
	}{
		{"no status", corev1ac.Service("nimbus-mail", testTenant), nil, "", metav1.ConditionFalse,
			crewletaiv1alpha1.ReasonEmailAddressPending, "kubectl describe service nimbus-mail"},
		{"none yet", service(), nil, "", metav1.ConditionFalse, crewletaiv1alpha1.ReasonEmailAddressPending, "has no address yet"},
		{"two families", service(ip("203.0.113.7"), ip("2001:db8::7")), []string{"203.0.113.7", "2001:db8::7"}, "",
			metav1.ConditionTrue, crewletaiv1alpha1.ReasonEmailAddressAssigned, "port 25 of 203.0.113.7 and 2001:db8::7"},
		{"a name", service(corev1ac.LoadBalancerIngress().WithHostname("lb.example.net")), nil, "lb.example.net",
			metav1.ConditionTrue, crewletaiv1alpha1.ReasonEmailAddressAssigned, "look up the address behind it"},
	} {
		got := mailAddress(c.service)
		if !slices.Equal(got.Addresses, c.addresses) || got.Hostname != c.hostname {
			t.Errorf("%s: the status is %+v, want %v and %q", c.name, got, c.addresses, c.hostname)
		}
		status, reason, message := mailExposed("nimbus-mail", &got)
		if status != c.status || reason != c.reason || !strings.Contains(message, c.says) {
			t.Errorf("%s: EmailExposed is %s %s (%s), want %s %s that says %q", c.name, status, reason, message, c.status, c.reason, c.says)
		}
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
