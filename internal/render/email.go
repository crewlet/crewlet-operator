package render

import (
	"fmt"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// MailPort is the port of a data pod at which its engine takes email from
// other mail servers: mail.port of its crewlet.yaml. They come to port 25 of
// the load balancer, which leads here, since a process needs rights the pod
// doesn't have to open a port below 1024. The number is the customary one for
// a mail server without them, and none of the ports an engine pod binds
// otherwise (APIPort, PublicPort, ArtifactsPort, LeafPort).
const MailPort = 2525

// SMTPPort is the port at which mail servers reach one another (RFC 5321,
// section 4.5.4.2).
const SMTPPort = 25

// mailDoc is the mail block of a data pod's crewlet.yaml.
type mailDoc struct {
	Port           int32    `json:"port"`
	TrustedProxies []string `json:"trusted_proxies,omitempty"`
}

// OffersEmail reports whether a class offers its companies email for their
// agents: its spec.email is there, whatever it holds.
func OffersEmail(class *v1alpha1.EngineClass) bool {
	return class.Spec.Email != nil
}

// RunsMail reports whether the data pods of a class's companies are mail
// servers when they run the engine image: the class offers email and the engine
// has it, since an older one stops at a role it doesn't know. NOTHING OF THE
// COMPANY IS ASKED (ADR-0021): what follows a company's switch would restart
// its only engine pod at each change, and could move the address that others
// write to.
func RunsMail(class *v1alpha1.EngineClass, engine string) bool {
	return OffersEmail(class) && EngineReads(engine, KeyEmail)
}

// roleSeats is the role of an engine pod that runs seats, the one a seat pod
// has too.
const roleSeats = "seats"

// dataRoles are the roles of a data pod: every one its engine can have without
// a cache for Gitlet, and mail where its class offers email.
func dataRoles(class *v1alpha1.EngineClass, engine string) []string {
	if RunsMail(class, engine) {
		return []string{"data", "ingress", "mail", roleSeats, "workers"}
	}
	return []string{"data", "ingress", roleSeats, "workers"}
}

// mailOf is the mail block of a data pod that is a mail server, nil for one that
// is none.
func mailOf(class *v1alpha1.EngineClass, engine string) *mailDoc {
	if !RunsMail(class, engine) {
		return nil
	}
	return &mailDoc{Port: MailPort, TrustedProxies: class.Spec.Email.TrustedProxies}
}

// emailDoc is the company document's email block. Every setting that is unset is
// left out, so Crewlet's default stands.
type emailDoc struct {
	Enabled      bool             `json:"enabled,omitempty"`
	Domain       string           `json:"domain,omitempty"`
	ServerName   string           `json:"server_name,omitempty"`
	OutgoingName string           `json:"outgoing_name,omitempty"`
	Contact      string           `json:"contact,omitempty"`
	Footer       string           `json:"footer,omitempty"`
	Postmaster   string           `json:"postmaster,omitempty"`
	Checks       emailChecksDoc   `json:"checks,omitzero"`
	Budget       emailBudgetDoc   `json:"budget,omitzero"`
	SeatBudget   emailBudgetDoc   `json:"seat_budget,omitzero"`
	Systems      []emailSystemDoc `json:"systems,omitempty"`
	SignUps      []string         `json:"signups,omitempty"`
	Relay        *emailRelayDoc   `json:"relay,omitempty"`
}

type emailChecksDoc struct {
	Model       string         `json:"model,omitempty"`
	SecondModel string         `json:"second_model,omitempty"`
	TokenBudget tokenBudgetDoc `json:"token_budget,omitzero"`
	NeverSend   string         `json:"never_send,omitempty"`
}

// emailBudgetDoc is a budget of emails, whose windows are a token budget's.
type emailBudgetDoc struct {
	Received tokenBudgetDoc `json:"received,omitzero"`
	Sent     tokenBudgetDoc `json:"sent,omitzero"`
}

type emailSystemDoc struct {
	Name  string `json:"name"`
	From  string `json:"from"`
	Agent string `json:"agent"`
	Task  string `json:"task"`
}

type emailRelayDoc struct {
	Host     string `json:"host"`
	Port     int32  `json:"port,omitempty"`
	Username string `json:"username"`
	Password string `json:"password"`
}

// SetsEmail reports whether a Company sets spec.email at all, on or off.
func SetsEmail(c *v1alpha1.Company) bool {
	e := &c.Spec.Email
	return e.Enabled != nil || e.Domain != "" || e.ServerName != "" || e.OutgoingName != "" || e.Contact != "" ||
		e.Footer != "" || e.PostmasterRef.Name != "" || e.Checks != (v1alpha1.EmailChecks{}) ||
		e.Budget != (v1alpha1.EmailBudget{}) || e.SeatBudget != (v1alpha1.EmailBudget{}) ||
		len(e.Systems) > 0 || len(e.SignUps) > 0 || e.Relay != (v1alpha1.EmailRelay{})
}

// email renders the Company's spec.email. What the pods have no way to carry is
// refused here in words, off as well as on, so that nobody learns it from a
// mail server that never opens: a class that offers no email gives them no
// port, no address and no closed port 25 for the agents, and an engine before
// ReadSince(KeyEmail) refuses the block itself.
func (r *renderer) email() emailDoc {
	c, class := r.in.Company, r.in.Class
	if !SetsEmail(c) {
		return emailDoc{}
	}
	switch {
	case !OffersEmail(class):
		r.errs.add(ClassPolicy, KindCompany, c.Name, "spec.email", v1alpha1.ReasonEmailNotOffered, fmt.Sprintf(
			"EngineClass %s offers no email for agents (its spec.email is unset), so no mail server could reach the "+
				"company's: ask the platform for a class that offers it, or remove spec.email", class.Name))
		return emailDoc{}
	case !EngineReads(r.in.Engine, KeyEmail):
		r.errs.add(ClassPolicy, KindCompany, c.Name, "spec.email", v1alpha1.ReasonEmailUnsupported, fmt.Sprintf(
			"the engine %s is older than %s, the first release whose agents have email: run that release or a later "+
				"one, or remove spec.email", r.in.Engine, ReadSince(KeyEmail)))
		return emailDoc{}
	}
	e := &c.Spec.Email
	doc := emailDoc{
		Enabled:      e.Enabled != nil && *e.Enabled,
		Domain:       e.Domain,
		ServerName:   e.ServerName,
		OutgoingName: e.OutgoingName,
		Contact:      e.Contact,
		Footer:       e.Footer,
		Postmaster:   r.emailAgent("spec.email.postmasterRef.name", e.PostmasterRef),
		Checks: emailChecksDoc{
			Model:       r.emailCheck("spec.email.checks.model", e.Checks.Model),
			SecondModel: r.emailCheck("spec.email.checks.secondModel", e.Checks.SecondModel),
			TokenBudget: tokenBudget(e.Checks.TokenBudget),
			NeverSend:   e.Checks.NeverSend,
		},
		Budget:     emailBudget(e.Budget),
		SeatBudget: emailBudget(e.SeatBudget),
		SignUps:    sortedSet(e.SignUps),
	}
	for i := range e.Systems {
		s := &e.Systems[i]
		doc.Systems = append(doc.Systems, emailSystemDoc{
			Name: s.Name, From: s.From, Task: s.Task,
			Agent: r.emailAgent(fmt.Sprintf("spec.email.systems[%d].seatRef.name", i), s.SeatRef),
		})
	}
	if relay := &e.Relay; relay.Host != "" {
		doc.Relay = &emailRelayDoc{
			Host: relay.Host, Port: relay.Port, Username: relay.Username, Password: r.secretRef(relay.PasswordSecretRef),
		}
	}
	return doc
}

// emailCheck is the model that ref names for a check of emails, "" where none is
// named. One the document doesn't hold is refused as the engine refuses it.
func (r *renderer) emailCheck(field string, ref v1alpha1.LLMProviderReference) string {
	if ref.Name == "" {
		return ""
	}
	key, _ := r.provider(KindCompany, r.in.Company.Name, field, ref, absentRefused)
	return key
}

// emailAgent is the handle of the Agent seat that ref names, "" where none is
// named. Crewlet refuses a postmaster or a system's agent that is none of the
// company's agents, and a person has no address there.
func (r *renderer) emailAgent(field string, ref v1alpha1.LocalObjectReference) string {
	if ref.Name == "" {
		return ""
	}
	switch s := r.seats[ref.Name]; {
	case s == nil:
		r.errs.notFound(EngineRefuses, KindCompany, r.in.Company.Name, field, r.noSeat(ref.Name))
		return ""
	case s.Spec.Kind == v1alpha1.SeatKindHuman:
		r.errs.add(EngineRefuses, KindCompany, r.in.Company.Name, field, v1alpha1.ReasonHumanSeat, fmt.Sprintf(
			"names Seat %s, a Human seat, and only agents have email here: name an Agent seat", ref.Name))
		return ""
	default:
		return SeatHandle(s)
	}
}

func emailBudget(b v1alpha1.EmailBudget) emailBudgetDoc {
	return emailBudgetDoc{Received: emailLimits(b.Received), Sent: emailLimits(b.Sent)}
}

func emailLimits(l v1alpha1.EmailLimits) tokenBudgetDoc {
	return tokenBudgetDoc{Day: l.Day, Week: l.Week, Month: l.Month}
}

// seatEmailBudget is an agent's own budget of emails, left out for an engine
// that has no email: it refuses the key, and there is nothing to bound.
func (r *renderer) seatEmailBudget(s *v1alpha1.Seat) emailBudgetDoc {
	if !EngineReads(r.in.Engine, KeyEmail) {
		return emailBudgetDoc{}
	}
	return emailBudget(s.Spec.EmailBudget)
}
