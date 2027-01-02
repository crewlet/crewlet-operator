package v1alpha1

// EmailSettings offers each company of a class email for its agents: an
// address for every agent, at a mail server inside the company's own engine
// (Crewlet's `email`; docs/guides/offering-email.md). The field itself is the
// offer, so `email: {}` offers it, and without it a Company's spec.email is
// refused.
//
// What it takes stands from the moment the class offers it and never follows a
// Company's switch (spec.email.enabled), which opens and closes the mail server's
// port inside the pod and nothing else (ADR-0021): each company's data pod gets the
// role of a mail server and the port 2525, a Service <company>-mail of type
// LoadBalancer leads port 25 of a public address there, and its network rules
// admit it. So each company has an address of its own, which costs what a load
// balancer costs with its email off too, and setting or removing this field
// restarts each company's data pod once.
//
// A mail server needs memory: EngineClassSpec refuses the offer below 10Gi, and
// where a company's own models ask for more than its pod has, the condition
// EmailOn gives the engine's figure (docs/guides/offering-email.md has the ones
// behind the 10Gi).
type EmailSettings struct {
	// service is what is added to the Service <company>-mail, for the load
	// balancer in front of it.
	// +optional
	Service EmailService `json:"service,omitzero"`

	// trustedProxies are the addresses that a load balancer connects from which
	// puts a PROXY line in front of each connection it hands on, to name the
	// address that the connection came from. Set them where the balancer is a
	// proxy, which hides that address otherwise, and switch its PROXY line on in
	// service.annotations: the engine believes the line of these addresses
	// alone, and takes no email from one of them that sends none. Every rule
	// against spam, and the proof of who wrote, rests on the address, so leave
	// it unset where the balancer passes it on itself, and never name the
	// network of the cluster's pods or nodes: the mail server's port is open to
	// them, and whatever runs there could then write as any mail server. Each is
	// a canonical IPv4 or IPv6 CIDR narrower than the whole address space; a
	// single host is a /32 or /128. Crewlet's mail.trusted_proxies.
	// +optional
	// +listType=set
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=16
	// +kubebuilder:validation:items:MaxLength=43
	// +kubebuilder:validation:XValidation:rule="self.all(c, isCIDR(c) && cidr(c).prefixLength() > 0 && string(cidr(c).masked()) == c)",message="trustedProxies must be canonical CIDRs such as 192.0.2.0/28 or 2001:db8::/64, narrower than /0: a /0 believes the address any mail server says it has"
	TrustedProxies []string `json:"trustedProxies,omitempty"`
}

// EmailService is what a class adds to the Service <company>-mail. The rest of
// it is the operator's: type LoadBalancer, port 25 to the pod's 2525, and
// externalTrafficPolicy Local, without which the engine sees an address of the
// cluster in place of the mail server that writes.
// +kubebuilder:validation:MinProperties=1
type EmailService struct {
	// annotations are added to the Service, for the controller that makes its
	// load balancer: whether the address is a public one, what the balancer
	// sends to, and whether it passes on where a connection came from. Which
	// ones a cloud needs is in docs/guides/offering-email.md. A value may use
	// {{namespace}}, {{name}} and {{uid}}, the Company's, for what has to be
	// each company's own, such as the name of an address made beforehand.
	// +optional
	// +kubebuilder:validation:MaxProperties=16
	// +kubebuilder:validation:XValidation:rule="self.all(k, !self[k].replace('{{namespace}}', '').replace('{{name}}', '').replace('{{uid}}', '').contains('{' + '{'))",message="annotations may use only the variables {{namespace}}, {{name}} and {{uid}}"
	Annotations map[string]EmailAnnotation `json:"annotations,omitempty"`

	// loadBalancerClass is the controller that makes the load balancer, where it
	// is not the cluster's own, such as service.k8s.aws/nlb. Choose it before a
	// company runs with the class: Kubernetes takes it only when it makes a
	// Service, so a company whose Service was made under another, or without
	// one, keeps that, and says so in its condition EmailExposed, until somebody
	// deletes the Service and with it the address.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=317
	// +kubebuilder:validation:Pattern=`^([a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*/)?[A-Za-z0-9]([-A-Za-z0-9_.]{0,61}[A-Za-z0-9])?$`
	LoadBalancerClass string `json:"loadBalancerClass,omitempty"`
}

// EmailAnnotation is the value of one annotation on the Service <company>-mail:
// at most a sixteenth of the 256 KiB that Kubernetes lets all annotations of an
// object hold, since a class may name sixteen.
// +kubebuilder:validation:MaxLength=16384
type EmailAnnotation string

// CompanyEmail is the company's agents' email: Crewlet's `email`, each field
// onto the field it names. Its switch is enabled, and everything else can be
// written first. Crewlet holds what is written to its rules whether or not email
// is on, in the dry run before every apply, and a refusal is reported on the
// Company.
// +kubebuilder:validation:MinProperties=1
// +kubebuilder:validation:XValidation:rule="!has(self.enabled) || !self.enabled || (has(self.domain) && has(self.serverName) && has(self.contact) && has(self.postmasterRef) && has(self.checks) && has(self.checks.model) && has(self.checks.secondModel))",message="email can't be on without domain, serverName, contact, postmasterRef, checks.model and checks.secondModel"
// +kubebuilder:validation:XValidation:rule="!has(self.domain) || !has(self.serverName) || self.domain != self.serverName",message="serverName is the domain itself: give the mail server a name of its own, such as mx.agents.example.com"
// +kubebuilder:validation:XValidation:rule="!has(self.outgoingName) || ((!has(self.serverName) || self.outgoingName != self.serverName) && (!has(self.domain) || self.outgoingName != self.domain))",message="outgoingName is serverName or the domain: leave it out where the mail server sends from the address it takes email at, and give another address a name of its own, such as out.agents.example.com"
type CompanyEmail struct {
	// enabled is the one switch of agents' email. Unset or false, no agent has an
	// address, and nothing takes or sends an email. Turning it on or off restarts
	// no pod and keeps the address that others write to. Turned on, the engine
	// tests its mail server and opens its port once that may take email, which
	// the condition EmailOn reports.
	// +optional
	Enabled *bool `json:"enabled,omitempty"`

	// domain is what stands behind the @ of every agent's address: a domain of
	// the company's own, best a subdomain that carries no other mail, such as
	// agents.example.com. An agent's address is its handle at this domain. At
	// most 189 characters, which leaves room for the longest handle.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=189
	// +kubebuilder:validation:Pattern=`^([a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?\.)+[a-z]([-a-z0-9]{0,61}[a-z0-9])?$`
	Domain string `json:"domain,omitempty"`

	// serverName is the mail server's own name, such as mx.agents.example.com:
	// the one the domain's MX entry names, which leads to status.email's
	// address, that the server greets others with, and that its certificate is
	// for. Not the domain itself. Crewlet's `server_name`.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^([a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?\.)+[a-z]([-a-z0-9]{0,61}[a-z0-9])?$`
	ServerName string `json:"serverName,omitempty"`

	// outgoingName is the name the mail server says and is known by when it
	// sends, such as out.agents.example.com, where that is another address than
	// the one mail comes in at. In a cluster it usually is: a pod's connections
	// leave from its node's address or a gateway's, not from the load
	// balancer's. That address's reverse name is this one, so it is neither
	// serverName nor the domain. With a relay it is set too, and needs no
	// entry then. Unset, serverName. Crewlet's `outgoing_name`.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^([a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?\.)+[a-z]([-a-z0-9]{0,61}[a-z0-9])?$`
	OutgoingName string `json:"outgoingName,omitempty"`

	// contact is where somebody who wrote to an agent can turn when that went
	// wrong: an https address, such as https://example.com/contact, or an email
	// address outside domain. A refusal names it, but for an email over 25 MB or
	// one that no mail server could read.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=254
	// +kubebuilder:validation:XValidation:rule="self.matches('^[!-~]+$') && (self.matches('^(?i)https://([a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?[.])+[a-z]([-a-z0-9]{0,61}[a-z0-9])?(:(0*([1-9][0-9]{0,3}|[1-5][0-9]{4}|6[0-4][0-9]{3}|65[0-4][0-9]{2}|655[0-2][0-9]|6553[0-5]))?)?(/([^%?#]|%[0-9a-f]{2})*)?([?][^#]*)?(#([^%]|%[0-9a-f]{2})*)?$') || self.matches('^(?i)([^\\\\x22().,:;<>@\\\\x5b-\\\\x5d]+[.])*[^\\\\x22().,:;<>@\\\\x5b-\\\\x5d]+@([a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?[.])+[a-z]([-a-z0-9]{0,61}[a-z0-9])?$'))",message="contact must be an https address anybody can open, such as https://example.com/contact, or an email address, such as help@example.com"
	Contact string `json:"contact,omitempty"`

	// footer is the company's details, which stand below every email an agent
	// sends, over as many lines as you write: what the law asks of a business
	// letter where you are, and a link to your privacy notice.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=1000
	// +kubebuilder:validation:XValidation:rule="self.trim() != '' && self.startsWith(self.trim())",message="footer may not start with white space: the copy that Crewlet gives back of the text loses it, so the operator could not tell whether the engine runs what is written here"
	// +kubebuilder:validation:XValidation:rule="!self.matches('[$][{][A-Za-z_][A-Za-z0-9_]*[}]')",message="footer may not hold a ${NAME} reference: nothing looks one up here, so everybody an agent writes to would read it as it stands"
	Footer string `json:"footer,omitempty"`

	// postmasterRef names the Agent Seat, in this namespace, that reads what is
	// written to postmaster and to abuse at the domain. Crewlet's `postmaster`,
	// which names a seat by its handle.
	// +optional
	PostmasterRef LocalObjectReference `json:"postmasterRef,omitzero"`

	// checks are the models that check emails, in and out, before they go any
	// further.
	// +optional
	Checks EmailChecks `json:"checks,omitzero"`

	// budget is how many emails the whole company may receive and send. Without
	// a figure it receives 200 and sends 1,000 a day.
	// +optional
	Budget EmailBudget `json:"budget,omitzero"`

	// seatBudget is how many emails each agent may receive and send, unless its
	// Seat's spec.emailBudget says otherwise. The company's budget holds as well.
	// Without a figure each sends 100 a day, and what one receives has no limit
	// of its own. Crewlet's `seat_budget`.
	// +optional
	SeatBudget EmailBudget `json:"seatBudget,omitzero"`

	// systems are the services whose automatic emails start a job for an agent,
	// such as bills or alerts. Each gets a private address, which the engine
	// shows an administrator to enter at the service.
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=100
	Systems []EmailSystem `json:"systems,omitempty"`

	// signUps are the sites an agent may sign up at with an address of its own,
	// which takes mail from that site alone, each by its domain, such as
	// tool.example.com. Crewlet's `signups`.
	// +optional
	// +listType=set
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=100
	// +kubebuilder:validation:items:MaxLength=253
	// +kubebuilder:validation:items:Pattern=`^([a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?\.)+[a-z]([-a-z0-9]{0,61}[a-z0-9])?$`
	SignUps []string `json:"signUps,omitempty"`

	// relay is a mail server of somebody else's that takes what agents write and
	// hands it on, where the platform's port 25 stays shut on the way out. Unset,
	// the engine takes each email to the receiver's mail server itself.
	// +optional
	Relay EmailRelay `json:"relay,omitzero"`
}

// EmailChecks are the two models that check every email. Crewlet's
// `email.checks`.
// +kubebuilder:validation:MinProperties=1
type EmailChecks struct {
	// model is the model that reads every email that an agent is to read or has
	// written: an LLMProvider, a platform provider or a fleet, named as a Seat's
	// chain names one. It drives ClaudeCode, OpenCode or Pi, which the engine can run
	// with no tool of its own; Crewlet refuses any other in the dry run before every
	// apply.
	// It alone reads what leaves, so name the more careful of your two models here.
	// +optional
	Model LLMProviderReference `json:"model,omitzero"`

	// secondModel is the model that has to agree before an email that comes in is
	// refused, held to the same rule. It is asked only where the first objects, and
	// lets in what it finds nothing wrong with. It shares no provider with model, and
	// is best another maker's: the two refuse a good email only where both are wrong
	// about it, and models from one maker often make the same mistake. Crewlet's
	// `second_model`.
	// +optional
	SecondModel LLMProviderReference `json:"secondModel,omitzero"`

	// tokenBudget caps the tokens the two checks together may spend per window,
	// on top of the Company's spec.tokenBudget. Crewlet's `token_budget`.
	// +optional
	TokenBudget TokenBudget `json:"tokenBudget,omitzero"`

	// neverSend is what must never leave the company in an email, in your own
	// words, such as prices you have not published: the check of each email that
	// goes to somebody outside the company reads it. Crewlet's `never_send`.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=4000
	// +kubebuilder:validation:XValidation:rule="self.trim() != '' && self.startsWith(self.trim())",message="neverSend may not start with white space: the copy that Crewlet gives back of the text loses it, so the operator could not tell whether the engine runs what is written here"
	// +kubebuilder:validation:XValidation:rule="!self.matches('[$][{][A-Za-z_][A-Za-z0-9_]*[}]')",message="neverSend may not hold a ${NAME} reference: the operator refuses every one it did not write, and the text reaches a model with every email that goes to somebody outside"
	NeverSend string `json:"neverSend,omitempty"`
}

// EmailBudget is how many emails may pass in each direction. A direction
// without a figure keeps its default, and one with a figure replaces its
// default whole. Crewlet's `email.budget`, `email.seat_budget` and a role's
// `email_budget`.
// +kubebuilder:validation:MinProperties=1
type EmailBudget struct {
	// received counts the emails that come in, from when they have passed the
	// rules against spam.
	// +optional
	Received EmailLimits `json:"received,omitzero"`

	// sent counts the emails that go out, each once however often its delivery
	// is tried.
	// +optional
	Sent EmailLimits `json:"sent,omitzero"`
}

// EmailLimits is the most emails of one direction per calendar window on the
// company's clock (spec.timeZone of the Company). Every window is optional; one
// that is absent beside another has no limit.
// +kubebuilder:validation:MinProperties=1
type EmailLimits struct {
	// day is the most emails of one local day, midnight to midnight.
	// +optional
	// +kubebuilder:validation:Minimum=1
	Day int64 `json:"day,omitempty"`

	// week is the most emails of one ISO week, starting on Monday.
	// +optional
	// +kubebuilder:validation:Minimum=1
	Week int64 `json:"week,omitempty"`

	// month is the most emails of one calendar month.
	// +optional
	// +kubebuilder:validation:Minimum=1
	Month int64 `json:"month,omitempty"`
}

// EmailSystem is one service whose automatic emails start a job. One entry of
// Crewlet's `email.systems`.
type EmailSystem struct {
	// name is what the company calls the service, such as Bills, in one line.
	// Its private address is made of it, so another name is another address.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=64
	// +kubebuilder:validation:XValidation:rule="self == self.trim() && !self.matches('[\\\\p{Cc}\\\\p{Zl}\\\\p{Zp}]')",message="a system's name is one line without white space at either end"
	// +kubebuilder:validation:XValidation:rule="!self.matches('[$][{][A-Za-z_][A-Za-z0-9_]*[}]')",message="a system's name may not hold a ${NAME} reference: the operator refuses every one it did not write"
	Name string `json:"name,omitempty"`

	// from is the domain the service writes from, such as billing.example.net.
	// Its emails must prove that domain or a name below it.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^([a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?\.)+[a-z]([-a-z0-9]{0,61}[a-z0-9])?$`
	From string `json:"from,omitempty"`

	// seatRef names the Agent Seat, in this namespace, that does the job.
	// Crewlet's `agent`, which names a seat by its handle.
	// +required
	SeatRef LocalObjectReference `json:"seatRef,omitzero"`

	// task is the job, in your own words, that each of its emails starts, such
	// as "File this bill and tell Jane."
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=4000
	// +kubebuilder:validation:XValidation:rule="self.trim() != '' && self.startsWith(self.trim())",message="a system's task may not start with white space: the copy that Crewlet gives back of the text loses it, so the operator could not tell whether the engine runs what is written here"
	// +kubebuilder:validation:XValidation:rule="!self.matches('[$][{][A-Za-z_][A-Za-z0-9_]*[}]')",message="a system's task may not hold a ${NAME} reference: the operator refuses every one it did not write"
	Task string `json:"task,omitempty"`
}

// EmailRelay is an account at a mail service that hands on what agents write.
// Crewlet's `email.relay`.
type EmailRelay struct {
	// host is the relay's name, such as smtp.example.net, which its certificate
	// has to be for.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^([a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?\.)+[a-z]([-a-z0-9]{0,61}[a-z0-9])?$`
	Host string `json:"host,omitempty"`

	// port is where the relay takes email from its customers. Unset, 587. At 465
	// the connection is encrypted from its first byte, and at every other port
	// once the relay has said hello. Where the platform keeps 465 and 587 shut on
	// the way out too, name another that the relay takes, such as 2525.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	Port int32 `json:"port,omitempty"`

	// username is the user name of the company's account at the relay.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=320
	// +kubebuilder:validation:XValidation:rule="!self.matches('[$][{][A-Za-z_][A-Za-z0-9_]*[}]') && !self.matches('[\\\\x00-\\\\x1f\\\\x7f]')",message="username is one line without a ${NAME} reference: the operator refuses every reference it did not write"
	Username string `json:"username,omitempty"`

	// passwordSecretRef selects the password of that account, which some relays
	// call an SMTP password, an app password or an API key. The operator puts it
	// in the engine's secret store, as every other credential. Crewlet's
	// `password`.
	// +required
	PasswordSecretRef SecretKeyReference `json:"passwordSecretRef,omitzero"`
}

// CompanyEmailStatus is where a company's mail server is reached, while its
// class offers email: what the DNS entries of its serverName lead to, whether
// its email is on or off.
// +kubebuilder:validation:MinProperties=1
type CompanyEmailStatus struct {
	// addresses are the addresses the load balancer of the Service
	// <company>-mail was given, for the A and AAAA entries of serverName. A
	// balancer that is known by a name has none here (hostname).
	// +optional
	// +listType=set
	// +kubebuilder:validation:MaxItems=16
	// +kubebuilder:validation:items:MaxLength=45
	Addresses []string `json:"addresses,omitempty"`

	// hostname is the load balancer's name, where its platform gives a name in
	// place of an address. A mail server's name needs an address of its own (an
	// MX entry may not lead to a CNAME), so look up the addresses behind it and
	// ask the platform whether they stay.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Hostname string `json:"hostname,omitempty"`
}

// ConditionEmailExposed reports whether other mail servers can reach the
// company's: whether the load balancer of the Service <company>-mail has an
// address, which status.email names. A Company reports it only while its class
// offers email (EngineClass.spec.email), whether the company's own is on or
// off, since the address stands before the DNS entries can. It does not count
// towards Ready: the engine runs the company without it.
const ConditionEmailExposed = "EmailExposed"

// ConditionEmailOn reports whether the company's agents have email: True while
// a mail server of the engine takes it, as the engine's own GET /email/status
// says. A Company reports it only while it sets spec.email, its class offers
// email and the engine it runs has it. It does not count towards Ready: an
// engine that takes no email still runs the company, and other mail servers
// come again.
const ConditionEmailOn = "EmailOn"

// The reasons of EmailExposed and EmailOn.
const (
	// ReasonEmailAddressAssigned is EmailExposed=True: the load balancer has an
	// address, or the name its platform gives in place of one.
	ReasonEmailAddressAssigned = "EmailAddressAssigned"

	// ReasonEmailAddressPending is EmailExposed=False while the Service has no
	// address: its load balancer is being made, or nothing in the cluster makes
	// one (kubectl describe service says which).
	ReasonEmailAddressPending = "EmailAddressPending"

	// ReasonEmailAddressPrivate is EmailExposed=False while every address of the
	// load balancer is one of a private network, which no other mail server
	// reaches: a cloud gives such a one where the class's annotations ask for no
	// public one.
	ReasonEmailAddressPrivate = "EmailAddressPrivate"

	// ReasonEmailServiceRefused is EmailExposed=False when the API server refused
	// the Service, or a change of it: a quota on load balancers, an annotation it
	// doesn't take, or another load balancer class, which Kubernetes takes only
	// when it makes a Service. The operator deletes no Service over it, since the
	// address would go with it.
	ReasonEmailServiceRefused = "EmailServiceRefused"

	// ReasonEmailTaken is EmailOn=True: a mail server of the engine takes email.
	ReasonEmailTaken = "EmailTaken"

	// ReasonEmailSwitchedOff is EmailOn=False while spec.email.enabled is not true
	// in the settings the engine runs.
	ReasonEmailSwitchedOff = "EmailSwitchedOff"

	// ReasonEmailStopped is EmailOn=False while an administrator has stopped the
	// company's email in the engine, which wins over spec.email.enabled until an
	// administrator lets it go on.
	ReasonEmailStopped = "EmailStopped"

	// ReasonEmailOff is EmailOn=False when the engine keeps email off for a reason
	// of its own, which the message gives in its words.
	ReasonEmailOff = "EmailOff"

	// ReasonEmailNotReady is EmailOn=False while email is on and no mail server of
	// the engine takes any yet, since not every test of it says yes. The message
	// names those that don't, in the engine's words.
	ReasonEmailNotReady = "EmailNotReady"

	// ReasonEmailNotReported is EmailOn=Unknown when the operator could not read
	// from the engine whether email is on.
	ReasonEmailNotReported = "EmailNotReported"
)
