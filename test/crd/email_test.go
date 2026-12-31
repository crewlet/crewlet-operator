package crd_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"

	v1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// The names of the example company's email.
const (
	mailDomain = "agents.example.com"
	mailServer = "mx.agents.example.com"
	mailHelp   = "https://example.com/contact"
	mailSite   = "tool.example.com"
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
		msgBoxes     = "email needs boxPods"
		msgMemory    = "email needs data.resources.limits.memory of at least 10Gi"
		msgProxies   = "trustedProxies must be canonical CIDRs"
		msgVariables = "annotations may use only the variables {{namespace}}, {{name}} and {{uid}}"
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
					Annotations: map[string]v1.EmailAnnotation{
						"service.beta.kubernetes.io/aws-load-balancer-scheme": "internet-facing",
						"service.beta.kubernetes.io/azure-pip-name":           "{{namespace}}-{{name}}-{{uid}}",
					},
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
		{name: "10Gi of memory is enough for an offer", mutate: memory("10Gi")},
		{name: "less memory than a mail server needs is refused", mutate: memory("9Gi"), want: msgMemory},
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
			name: "an annotation with a variable the operator doesn't have is refused",
			mutate: email(func(e *v1.EmailSettings) {
				e.Service.Annotations = map[string]v1.EmailAnnotation{"example.com/address": "mail-{{company}}"}
			}),
			want: msgVariables,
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
		msgIncomplete = "email can't be on without domain, serverName, contact, postmasterRef, " +
			"checks.model and checks.secondModel"
		msgSameName   = "serverName is the domain itself"
		msgOutgoing   = "outgoingName is serverName or the domain"
		msgContact    = "contact must be an https address anybody can open"
		msgFooter     = "footer may not hold a ${NAME} reference"
		msgNeverSend  = "neverSend may not hold a ${NAME} reference"
		msgSystemName = "a system's name may not hold a ${NAME} reference"
		msgOneLine    = "a system's name is one line without white space at either end"
		msgTask       = "a system's task may not hold a ${NAME} reference"
		msgUsername   = "username is one line without a ${NAME} reference"
		msgStart      = " may not start with white space"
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
	system := func(change func(*v1.EmailSystem)) func(*v1.Company) {
		return companyEmail(func(e *v1.CompanyEmail) {
			changed := bills
			change(&changed)
			e.Systems = []v1.EmailSystem{changed}
		})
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
				e.SignUps = []string{mailSite}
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
			name:   "a server that sends by the name others write to is refused",
			mutate: companyEmail(func(e *v1.CompanyEmail) { e.OutgoingName = mailServer }),
			want:   msgOutgoing,
		},
		{
			name:   "a server that sends by the domain's name is refused",
			mutate: companyEmail(func(e *v1.CompanyEmail) { e.OutgoingName = mailDomain }),
			want:   msgOutgoing,
		},
		{
			name: "a name to send by stands before the other two",
			mutate: func(c *v1.Company) {
				c.Spec.Email = v1.CompanyEmail{OutgoingName: "out.agents.example.com"}
			},
		},
		{
			name: "a domain that leaves no room for the longest handle is refused",
			mutate: companyEmail(func(e *v1.CompanyEmail) {
				e.Domain = strings.Repeat("a.", 90) + "example.com"
			}),
			want: "spec.email.domain",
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
			name:   "a system's job with a reference to a credential is refused",
			mutate: system(func(s *v1.EmailSystem) { s.Task = "Use " + reference }),
			want:   msgTask,
		},
		{
			name:   "a system's name with a reference to a credential is refused",
			mutate: system(func(s *v1.EmailSystem) { s.Name = reference }),
			want:   msgSystemName,
		},
		{name: "a system's name of 64 characters is accepted", mutate: system(func(s *v1.EmailSystem) {
			s.Name = strings.Repeat("é", 64)
		})},
		{
			name:   "a system's name longer than Crewlet takes is refused",
			mutate: system(func(s *v1.EmailSystem) { s.Name = strings.Repeat("a", 65) }),
			want:   "spec.email.systems[0].name",
		},
		{
			name:   "a system's name of two lines is refused",
			mutate: system(func(s *v1.EmailSystem) { s.Name = "Bills\nof May" }),
			want:   msgOneLine,
		},
		{
			name:   "a system's name with a space at its end is refused",
			mutate: system(func(s *v1.EmailSystem) { s.Name = "Bills " }),
			want:   msgOneLine,
		},
		{
			name: "two systems of one name are refused",
			mutate: companyEmail(func(e *v1.CompanyEmail) {
				e.Systems = []v1.EmailSystem{bills, bills}
			}),
			want: msgDuplicate,
		},
		{
			name: "a site that is listed twice is refused",
			mutate: companyEmail(func(e *v1.CompanyEmail) {
				e.SignUps = []string{mailSite, mailSite}
			}),
			want: msgDuplicate,
		},
		{name: "as many systems and sites as Crewlet takes are accepted", mutate: companyEmail(listed(bills, 100))},
		{
			name:   "more systems and sites than Crewlet takes are refused",
			mutate: companyEmail(listed(bills, 101)),
			want:   "spec.email.signUps: Too many: 101: must have at most 100 items",
		},
		{
			name:   "more systems than Crewlet takes are refused",
			mutate: companyEmail(listed(bills, 101)),
			want:   "spec.email.systems: Too many: 101: must have at most 100 items",
		},
		{
			name: "a relay's user name of two lines is refused",
			mutate: companyEmail(func(e *v1.CompanyEmail) {
				e.Relay = relay
				e.Relay.Username = "nimbus\nother"
			}),
			want: msgUsername,
		},
		{
			name: "a relay's port above the last one is refused",
			mutate: companyEmail(func(e *v1.CompanyEmail) {
				e.Relay = relay
				e.Relay.Port = 70000
			}),
			want: "spec.email.relay.port",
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
	}
	windows := []struct {
		window string
		under  v1.EmailLimits
	}{{"day", v1.EmailLimits{Day: -1}}, {"week", v1.EmailLimits{Week: -1}}, {"month", v1.EmailLimits{Month: -1}}}
	budgets := make([]createCase[*v1.Company], 0, 2*len(windows))
	for _, limits := range windows {
		budgets = append(budgets, createCase[*v1.Company]{
			name:   "a budget under none to receive in a " + limits.window + " is refused",
			mutate: companyEmail(func(e *v1.CompanyEmail) { e.Budget.Received = limits.under }),
			want:   "spec.email.budget.received." + limits.window,
		}, createCase[*v1.Company]{
			name:   "a budget under none to send in a " + limits.window + " is refused",
			mutate: companyEmail(func(e *v1.CompanyEmail) { e.SeatBudget.Sent = limits.under }),
			want:   "spec.email.seatBudget.sent." + limits.window,
		})
	}
	// Every name is one that the public DNS has.
	fields := []struct {
		field string
		set   func(e *v1.CompanyEmail, name string)
	}{
		{"domain", func(e *v1.CompanyEmail, name string) { e.Domain = name }},
		{"serverName", func(e *v1.CompanyEmail, name string) { e.ServerName = name }},
		{"outgoingName", func(e *v1.CompanyEmail, name string) { e.OutgoingName = name }},
		{"systems[0].from", func(e *v1.CompanyEmail, name string) {
			e.Systems = []v1.EmailSystem{bills}
			e.Systems[0].From = name
		}},
		{"signUps[0]", func(e *v1.CompanyEmail, name string) { e.SignUps = []string{name} }},
		{"relay.host", func(e *v1.CompanyEmail, name string) {
			e.Relay = relay
			e.Relay.Host = name
		}},
	}
	nameless := map[string]string{
		"an address of the network": "192.0.2.10",
		"a name without a dot":      "agents",
		"a name with a port":        "mx.example.com:25",
	}
	names := make([]createCase[*v1.Company], 0, len(fields)*len(nameless))
	for _, name := range fields {
		for what, value := range nameless {
			names = append(names, createCase[*v1.Company]{
				name:   name.field + " that is " + what + " is refused",
				mutate: companyEmail(func(e *v1.CompanyEmail) { name.set(e, value) }),
				want:   "spec.email." + name.field,
			})
		}
	}
	// The texts of several lines, which Crewlet writes back as YAML: it loses the
	// white space such a text starts with, or answers with a document nobody can
	// read.
	texts := []struct {
		field string
		set   func(e *v1.CompanyEmail, text string)
	}{
		{"footer", func(e *v1.CompanyEmail, text string) { e.Footer = text }},
		{"neverSend", func(e *v1.CompanyEmail, text string) { e.Checks.NeverSend = text }},
		{"a system's task", func(e *v1.CompanyEmail, text string) {
			e.Systems = []v1.EmailSystem{bills}
			e.Systems[0].Task = text
		}},
	}
	starts := map[string]string{
		"a blank line":     "\nOne",
		"a tab":            "\tOne\ntwo",
		"a space":          " One",
		"a line separator": "\u2028One",
		"nothing else":     " \n",
	}
	written := make([]createCase[*v1.Company], 0, len(texts)*(1+len(starts)))
	for _, text := range texts {
		written = append(written, createCase[*v1.Company]{
			name:   text.field + " of several lines is accepted",
			mutate: companyEmail(func(e *v1.CompanyEmail) { text.set(e, "One\n\n  \ttwo\nthree\n") }),
		})
		for what, start := range starts {
			written = append(written, createCase[*v1.Company]{
				name:   text.field + " that starts with " + what + " is refused",
				mutate: companyEmail(func(e *v1.CompanyEmail) { text.set(e, start) }),
				want:   text.field + msgStart,
			})
		}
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
	runCreateCases(t, company, slices.Concat(cases, budgets, names, written, incomplete))
}

// listed gives an email n systems, each a copy of like under a name of its own,
// and n sites.
func listed(like v1.EmailSystem, n int) func(*v1.CompanyEmail) {
	return func(e *v1.CompanyEmail) {
		for i := range n {
			s := like
			s.Name = fmt.Sprintf("%s %d", like.Name, i)
			e.Systems = append(e.Systems, s)
			e.SignUps = append(e.SignUps, fmt.Sprintf("tool%d.example.com", i))
		}
	}
}

// TestEmailRelayPortZeroIsRefused: Crewlet reads a relay's port 0 as 587, and
// the operator renders none, so a Company that writes it would be told nothing.
// The typed client leaves a zero out, so the object is written as it stands.
func TestEmailRelayPortZeroIsRefused(t *testing.T) {
	c := company(newNamespace(t), "relayed")
	companyEmail(func(e *v1.CompanyEmail) {
		e.Relay = v1.EmailRelay{
			Host: "smtp.example.net", Username: "nimbus",
			PasswordSecretRef: v1.SecretKeyReference{Name: "relay", Key: "password"},
		}
	})(c)
	object, err := runtime.DefaultUnstructuredConverter.ToUnstructured(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := unstructured.SetNestedField(object, int64(0), "spec", "email", "relay", "port"); err != nil {
		t.Fatal(err)
	}
	raw := &unstructured.Unstructured{Object: object}
	raw.SetGroupVersionKind(v1.GroupVersion.WithKind(kindCompany))
	expect(t, k8sClient.Create(ctx, raw), "spec.email.relay.port")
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
