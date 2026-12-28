package crd_test

import (
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	v1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// The names of the example company's email.
const (
	mailDomain = "agents.example.com"
	mailServer = "mx.agents.example.com"
	mailHelp   = "https://example.com/contact"
)

// offersEmail gives a class box pods and email for its companies' agents, then
// mutate's changes.
func offersEmail(mutate ...func(*v1.EngineClass)) func(*v1.EngineClass) {
	return boxPods(append([]func(*v1.EngineClass){func(c *v1.EngineClass) {
		c.Spec.Email = &v1.EmailSettings{}
	}}, mutate...)...)
}

// TestEngineClassEmail holds spec.email, the platform's offer of email for a
// company's agents, to what the engine needs under it: agents in pods of their
// own, and a pod with the memory for a mail server.
func TestEngineClassEmail(t *testing.T) {
	const (
		msgBoxes   = "email needs boxPods"
		msgMemory  = "email needs data.resources.limits.memory of at least 9Gi"
		msgProxies = "trustedProxies must be canonical CIDRs"
	)
	memory := func(limit string) func(*v1.EngineClass) {
		return offersEmail(func(c *v1.EngineClass) {
			c.Spec.Data.Resources = &corev1.ResourceRequirements{
				Limits: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse(limit)},
			}
		})
	}
	email := func(mutate func(*v1.EmailSettings)) func(*v1.EngineClass) {
		return offersEmail(func(c *v1.EngineClass) { mutate(c.Spec.Email) })
	}
	runCreateCases(t, engineClass, []createCase[*v1.EngineClass]{
		{name: "an offer without any setting is accepted", mutate: offersEmail()},
		{
			name: "an offer with every setting is accepted",
			mutate: email(func(e *v1.EmailSettings) {
				e.Service = v1.EmailService{
					Annotations:       map[string]string{"service.beta.kubernetes.io/aws-load-balancer-scheme": "internet-facing"},
					LoadBalancerClass: "service.k8s.aws/nlb",
				}
				e.TrustedProxies = []string{"192.0.2.0/24", "2001:db8::/32"}
			}),
		},
		{
			name:   "an offer without box pods is refused: a command beside the engine reaches port 25",
			mutate: func(c *v1.EngineClass) { c.Spec.Email = &v1.EmailSettings{} },
			want:   msgBoxes,
		},
		{name: "9Gi of memory is enough for an offer", mutate: memory("9Gi")},
		{name: "less memory than a mail server needs is refused", mutate: memory("8Gi"), want: msgMemory},
		{
			name: "a limit that names no memory is accepted: the engine reads its node's",
			mutate: offersEmail(func(c *v1.EngineClass) {
				c.Spec.Data.Resources = &corev1.ResourceRequirements{
					Limits: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("4")},
				}
			}),
		},
		{
			name: "little memory without the offer is accepted, as before",
			mutate: boxPods(func(c *v1.EngineClass) {
				c.Spec.Data.Resources = &corev1.ResourceRequirements{
					Limits: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("2Gi")},
				}
			}),
		},
		{
			name:   "a proxy of every address is refused: anybody could name the address they write from",
			mutate: email(func(e *v1.EmailSettings) { e.TrustedProxies = []string{"0.0.0.0/0"} }),
			want:   msgProxies,
		},
		{
			name:   "a proxy's block with bits of a host in it is refused",
			mutate: email(func(e *v1.EmailSettings) { e.TrustedProxies = []string{"10.0.0.7/8"} }),
			want:   msgProxies,
		},
		{
			name:   "a load balancer class that is no name is refused",
			mutate: email(func(e *v1.EmailSettings) { e.Service.LoadBalancerClass = "not a class" }),
			want:   "spec.email.service.loadBalancerClass",
		},
	})
}

// companyEmail gives a Company its agents' email, complete and turned on, then
// mutate's changes.
func companyEmail(mutate ...func(*v1.CompanyEmail)) func(*v1.Company) {
	return func(c *v1.Company) {
		c.Spec.Email = v1.CompanyEmail{
			Enabled: new(true), Domain: mailDomain, ServerName: mailServer, Contact: mailHelp,
			PostmasterRef: v1.LocalObjectReference{Name: "maya"},
			Checks: v1.EmailChecks{
				Model:       v1.LLMProviderReference{Kind: v1.LLMProviderKindFleet, Name: "strong"},
				SecondModel: v1.LLMProviderReference{Name: "second"},
			},
		}
		for _, m := range mutate {
			m(&c.Spec.Email)
		}
	}
}

// TestCompanyEmail holds spec.email to what the API server can tell without the
// engine: that a block that is on is complete, that each name is one, and that
// no text carries a reference to a credential.
func TestCompanyEmail(t *testing.T) {
	const (
		atDomain      = "spec.email.domain"
		msgIncomplete = "email can't be on without domain, serverName, contact, postmasterRef, " +
			"checks.model and checks.secondModel"
		msgSameName   = "serverName is the domain itself"
		msgContact    = "contact must be an https address anybody can open"
		msgFooter     = "footer may not hold a ${NAME} reference"
		msgNeverSend  = "neverSend may not hold a ${NAME} reference"
		msgSystemName = "a system's name may not hold a ${NAME} reference"
		msgTask       = "a system's task may not hold a ${NAME} reference"
		msgUsername   = "username is one line without a ${NAME} reference"
		reference     = "${GITHUB_TOKEN}"
	)
	bills := v1.EmailSystem{
		Name: "Bills", From: "billing.example.net", SeatRef: v1.LocalObjectReference{Name: "maya"},
		Task: "File this bill and tell Jane.",
	}
	relay := v1.EmailRelay{
		Host: "smtp.example.net", Port: 587, Username: "nimbus",
		PasswordSecretRef: v1.SecretKeyReference{Name: "relay", Key: "password"},
	}
	cases := []createCase[*v1.Company]{
		{name: "email that is on and complete is accepted", mutate: companyEmail()},
		{
			name: "every field is accepted",
			mutate: companyEmail(func(e *v1.CompanyEmail) {
				e.OutgoingName = "out.agents.example.com"
				e.Footer = "Example Ltd., 1 Main Street\nhttps://example.com/privacy"
				e.Checks.TokenBudget = v1.TokenBudget{Day: 10_000_000}
				e.Checks.NeverSend = "Prices we have not published."
				e.Budget = v1.EmailBudget{
					Received: v1.EmailLimits{Day: 200, Month: 4000}, Sent: v1.EmailLimits{Week: 5000},
				}
				e.SeatBudget = v1.EmailBudget{Sent: v1.EmailLimits{Day: 100}}
				e.Systems = []v1.EmailSystem{bills}
				e.SignUps = []string{"tool.example.com"}
				e.Relay = relay
			}),
		},
		{
			name:   "a block that is off may be half written",
			mutate: func(c *v1.Company) { c.Spec.Email = v1.CompanyEmail{Domain: mailDomain} },
		},
		{
			name:   "an email address is a contact",
			mutate: companyEmail(func(e *v1.CompanyEmail) { e.Contact = "help@example.com" }),
		},
		{
			name:   "a server named as the domain is refused",
			mutate: companyEmail(func(e *v1.CompanyEmail) { e.ServerName = mailDomain }),
			want:   msgSameName,
		},
		{
			name:   "a domain that is an address of the network is refused",
			mutate: companyEmail(func(e *v1.CompanyEmail) { e.Domain = "192.0.2.10" }),
			want:   atDomain,
		},
		{
			name:   "a domain without a dot is refused",
			mutate: companyEmail(func(e *v1.CompanyEmail) { e.Domain = "agents" }),
			want:   atDomain,
		},
		{
			name: "a domain that leaves no room for the longest handle is refused",
			mutate: companyEmail(func(e *v1.CompanyEmail) {
				e.Domain = strings.Repeat("a.", 90) + "example.com"
			}),
			want: atDomain,
		},
		{
			name:   "a contact over plain http is refused",
			mutate: companyEmail(func(e *v1.CompanyEmail) { e.Contact = "http://example.com/contact" }),
			want:   msgContact,
		},
		{
			name:   "a contact of two lines is refused: it goes into one line of the server's answer",
			mutate: companyEmail(func(e *v1.CompanyEmail) { e.Contact = "https://example.com/\r\ncontact" }),
			want:   msgContact,
		},
		{
			name:   "a footer with a reference to a credential is refused",
			mutate: companyEmail(func(e *v1.CompanyEmail) { e.Footer = "Example Ltd. " + reference }),
			want:   msgFooter,
		},
		{
			name:   "a list of what is never sent with a reference to a credential is refused",
			mutate: companyEmail(func(e *v1.CompanyEmail) { e.Checks.NeverSend = "Our key is " + reference }),
			want:   msgNeverSend,
		},
		{
			name: "a system's job with a reference to a credential is refused",
			mutate: companyEmail(func(e *v1.CompanyEmail) {
				bad := bills
				bad.Task = "Use " + reference
				e.Systems = []v1.EmailSystem{bad}
			}),
			want: msgTask,
		},
		{
			name: "a system's name with a reference to a credential is refused",
			mutate: companyEmail(func(e *v1.CompanyEmail) {
				bad := bills
				bad.Name = reference
				e.Systems = []v1.EmailSystem{bad}
			}),
			want: msgSystemName,
		},
		{
			name: "two systems of one name are refused",
			mutate: companyEmail(func(e *v1.CompanyEmail) {
				e.Systems = []v1.EmailSystem{bills, bills}
			}),
			want: msgDuplicate,
		},
		{
			name: "a relay's user name with a reference to a credential is refused",
			mutate: companyEmail(func(e *v1.CompanyEmail) {
				e.Relay = relay
				e.Relay.Username = reference
			}),
			want: msgUsername,
		},
		{
			name: "a relay without its password is refused",
			mutate: companyEmail(func(e *v1.CompanyEmail) {
				e.Relay = relay
				e.Relay.PasswordSecretRef = v1.SecretKeyReference{}
			}),
			want: "spec.email.relay.passwordSecretRef: Required value",
		},
		{
			name:   "a budget under none is refused",
			mutate: companyEmail(func(e *v1.CompanyEmail) { e.Budget.Sent.Day = -1 }),
			want:   "spec.email.budget.sent.day",
		},
	}
	missing := []struct {
		field string
		clear func(*v1.CompanyEmail)
	}{
		{"domain", func(e *v1.CompanyEmail) { e.Domain = "" }},
		{"serverName", func(e *v1.CompanyEmail) { e.ServerName = "" }},
		{"contact", func(e *v1.CompanyEmail) { e.Contact = "" }},
		{"postmasterRef", func(e *v1.CompanyEmail) { e.PostmasterRef = v1.LocalObjectReference{} }},
		{"checks", func(e *v1.CompanyEmail) { e.Checks = v1.EmailChecks{} }},
		{"checks.model", func(e *v1.CompanyEmail) { e.Checks.Model = v1.LLMProviderReference{} }},
		{"checks.secondModel", func(e *v1.CompanyEmail) { e.Checks.SecondModel = v1.LLMProviderReference{} }},
	}
	incomplete := make([]createCase[*v1.Company], 0, len(missing))
	for _, m := range missing {
		incomplete = append(incomplete, createCase[*v1.Company]{
			name:   "email that is on without " + m.field + " is refused",
			mutate: companyEmail(m.clear),
			want:   msgIncomplete,
		})
	}
	runCreateCases(t, company, slices.Concat(cases, incomplete))
}

// TestSeatEmailBudget: an agent may have a budget of emails of its own, and a
// person, who has no address here, may not.
func TestSeatEmailBudget(t *testing.T) {
	budget := v1.EmailBudget{Received: v1.EmailLimits{Day: 80}, Sent: v1.EmailLimits{Day: 150, Month: 2000}}
	runCreateCases(t, seat, []createCase[*v1.Seat]{
		{name: "an agent's budget is accepted", mutate: func(s *v1.Seat) { s.Spec.EmailBudget = budget }},
		{
			name: "a person's budget is refused",
			mutate: func(s *v1.Seat) {
				s.Spec.Kind = v1.SeatKindHuman
				s.Spec.EmailBudget = budget
			},
			want: "emailBudget apply to Agent seats only",
		},
	})
}
