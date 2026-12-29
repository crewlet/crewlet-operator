package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// JiraIntegration turns Jira on for a company: webhooks from a Jira site wake
// the seats they concern, and the company may run Jira as its tracker (the
// Company's spec.tracker.backend Jira). It maps onto Crewlet's
// integrations.jira. Each seat's Jira identity is its own token, a credential
// of the MCPServer named atlassian (or jira) in its Seat's spec.mcp.
// +kubebuilder:validation:XValidation:rule="!(has(self.url) && has(self.cloudID))",message="url and cloudID are two ways to name one site: give one"
type JiraIntegration struct {
	// url is a Data Center instance's or a Cloud site's base URL. Unset
	// with cloudID unset, the company's Atlassian Integration discovers the
	// site. Crewlet's `url`.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	// +kubebuilder:validation:XValidation:rule="isURL(self) && (self.startsWith('http://') || self.startsWith('https://'))",message="url must be an absolute URL starting with http:// or https://"
	// +kubebuilder:validation:XValidation:rule="!self.matches('^[^:/?#]+://[^/?#]*@')",message="url may not hold a user name or password: a credential is named through a Secret, never written into an address"
	// +kubebuilder:validation:XValidation:rule="!self.matches('[$][{][A-Za-z_][A-Za-z0-9_]*[}]')",message="url may not hold a ${NAME} reference: the operator refuses every one it did not write, since in many fields the engine resolves one from its own secret store and environment, which hold credentials that are not this object's to name"
	URL string `json:"url,omitempty"`

	// cloudID is an Atlassian Cloud site's id; requests go through the API
	// gateway of the Cloud siteURL is on: Atlassian Government Cloud's,
	// api.atlassian-us-gov-mod.com, for a site under
	// atlassian-us-gov-mod.net, and api.atlassian.com otherwise. Crewlet's
	// `cloud_id`.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=64
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9-]+$`
	CloudID string `json:"cloudID,omitempty"`

	// siteURL is the site's address as a browser opens it, for the links
	// the engine hands people; needed with cloudID, whose gateway address
	// opens nothing in a browser, and which is read through the gateway of
	// this site's Cloud. Unset is url. Crewlet's `site_url`.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	// +kubebuilder:validation:XValidation:rule="isURL(self) && (self.startsWith('http://') || self.startsWith('https://'))",message="siteURL must be an absolute URL starting with http:// or https://"
	// +kubebuilder:validation:XValidation:rule="!self.matches('^[^:/?#]+://[^/?#]*@')",message="siteURL may not hold a user name or password: a credential is named through a Secret, never written into an address"
	// +kubebuilder:validation:XValidation:rule="!self.matches('[$][{][A-Za-z_][A-Za-z0-9_]*[}]')",message="siteURL may not hold a ${NAME} reference: the operator refuses every one it did not write, since in many fields the engine resolves one from its own secret store and environment, which hold credentials that are not this object's to name"
	SiteURL string `json:"siteURL,omitempty"`

	// email is the account's address, for Jira Cloud's basic
	// authentication. Unset sends the token as a bearer token, as a service
	// account and a Data Center personal access token want. Crewlet's
	// `email`.
	// +optional
	// +kubebuilder:validation:MinLength=3
	// +kubebuilder:validation:MaxLength=254
	// +kubebuilder:validation:Pattern=`^[^@\s]+@[^@\s]+$`
	Email string `json:"email,omitempty"`

	// tokenSecretRef is the Secret key holding the API token (Cloud) or
	// personal access token (Data Center) of an administrator account. The
	// engine reads an issue's watchers with it, which no webhook carries,
	// and registers the company's webhook. Crewlet's `token`, a credential
	// position.
	// +required
	TokenSecretRef SecretKeyReference `json:"tokenSecretRef,omitzero"`

	// webhookSecretRef is the Secret key holding the secret webhook
	// deliveries are signed with. Required for a Data Center instance, whose
	// route answers none without it; on Cloud, webhooks the engine
	// registers are signed with it, and the Forge relay needs none.
	// Crewlet's `webhook_secret`, a credential position.
	// +optional
	WebhookSecretRef SecretKeyReference `json:"webhookSecretRef,omitzero"`

	// webhookName is the name of the webhook the engine registers, which is
	// how it tells its own from others on the site: two deployments
	// watching one site need two names. Unset is crewlet. Crewlet's
	// `webhook_name`.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=255
	// +kubebuilder:validation:XValidation:rule="!self.matches('[$][{][A-Za-z_][A-Za-z0-9_]*[}]')",message="webhookName may not hold a ${NAME} reference: the operator refuses every one it did not write, since in many fields the engine resolves one from its own secret store and environment, which hold credentials that are not this object's to name"
	WebhookName string `json:"webhookName,omitempty"`
}

// ConfluenceIntegration turns Confluence on for a company: page changes wake
// the seats they concern, and the company may run Confluence as its knowledge
// base (the Company's spec.knowledge.backend Confluence). It maps onto
// Crewlet's integrations.confluence. Each seat's Confluence identity is its
// own token, a credential of the MCPServer named atlassian in its Seat's
// spec.mcp.
// +kubebuilder:validation:XValidation:rule="!(has(self.url) && has(self.cloudID))",message="url and cloudID are two ways to name one site: give one"
type ConfluenceIntegration struct {
	// url is a Data Center instance's or a Cloud site's base URL. Unset
	// with cloudID unset, the company's Atlassian Integration discovers the
	// site. Crewlet's `url`.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	// +kubebuilder:validation:XValidation:rule="isURL(self) && (self.startsWith('http://') || self.startsWith('https://'))",message="url must be an absolute URL starting with http:// or https://"
	// +kubebuilder:validation:XValidation:rule="!self.matches('^[^:/?#]+://[^/?#]*@')",message="url may not hold a user name or password: a credential is named through a Secret, never written into an address"
	// +kubebuilder:validation:XValidation:rule="!self.matches('[$][{][A-Za-z_][A-Za-z0-9_]*[}]')",message="url may not hold a ${NAME} reference: the operator refuses every one it did not write, since in many fields the engine resolves one from its own secret store and environment, which hold credentials that are not this object's to name"
	URL string `json:"url,omitempty"`

	// cloudID is an Atlassian Cloud site's id; requests go through the API
	// gateway of the Cloud siteURL is on: Atlassian Government Cloud's,
	// api.atlassian-us-gov-mod.com, for a site under
	// atlassian-us-gov-mod.net, and api.atlassian.com otherwise. Crewlet's
	// `cloud_id`.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=64
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9-]+$`
	CloudID string `json:"cloudID,omitempty"`

	// siteURL is the site's address as a browser opens it, for the links
	// the engine hands people; needed with cloudID, which is read through
	// the gateway of this site's Cloud. Unset is url. Crewlet's
	// `site_url`.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	// +kubebuilder:validation:XValidation:rule="isURL(self) && (self.startsWith('http://') || self.startsWith('https://'))",message="siteURL must be an absolute URL starting with http:// or https://"
	// +kubebuilder:validation:XValidation:rule="!self.matches('^[^:/?#]+://[^/?#]*@')",message="siteURL may not hold a user name or password: a credential is named through a Secret, never written into an address"
	// +kubebuilder:validation:XValidation:rule="!self.matches('[$][{][A-Za-z_][A-Za-z0-9_]*[}]')",message="siteURL may not hold a ${NAME} reference: the operator refuses every one it did not write, since in many fields the engine resolves one from its own secret store and environment, which hold credentials that are not this object's to name"
	SiteURL string `json:"siteURL,omitempty"`

	// email is the account's address, for Confluence Cloud's basic
	// authentication. Unset sends the token as a bearer token. Crewlet's
	// `email`.
	// +optional
	// +kubebuilder:validation:MinLength=3
	// +kubebuilder:validation:MaxLength=254
	// +kubebuilder:validation:Pattern=`^[^@\s]+@[^@\s]+$`
	Email string `json:"email,omitempty"`

	// tokenSecretRef is the Secret key holding the API token (Cloud) or
	// personal access token (Data Center) of the account a seat without a
	// Confluence credential of its own searches as, which also reads the
	// tool-skill pages. Crewlet's `token`, a credential position.
	// +required
	TokenSecretRef SecretKeyReference `json:"tokenSecretRef,omitzero"`

	// webhookSecretRef is the Secret key holding the secret a Data Center
	// instance signs webhook deliveries with. Required for Data Center.
	// Crewlet's `webhook_secret`, a credential position.
	// +optional
	WebhookSecretRef SecretKeyReference `json:"webhookSecretRef,omitzero"`

	// webhookTokenSecretRef is the Secret key holding the token a Confluence
	// Cloud webhook carries in its delivery URL, Cloud signing nothing: at
	// least 26 characters, random. Crewlet's `webhook_token`, a credential
	// position.
	// +optional
	WebhookTokenSecretRef SecretKeyReference `json:"webhookTokenSecretRef,omitzero"`
}

// GoogleCloudIntegration connects a company's Google Cloud, in which the engine
// makes one service account for each agent Seat whose
// spec.integrations.googleCloud is enabled, in the identity project, and grants
// it that seat's level on the projects the Seat names. The engine acts as the
// provisioner through Workload Identity Federation, signing with a key of its
// own whose public half the provider holds, so no service account key is ever
// made, and it issues each agent's access token at use, for an hour, sealing
// none. It maps onto Crewlet's integrations.google_cloud. Google Cloud delivers
// nothing to the engine: the Integration has no webhook.
type GoogleCloudIntegration struct {
	// identityProject is the ID of the project kept for Crewlet's own service
	// accounts: the provisioner, crewlet-provisioner@<identityProject>.iam.gserviceaccount.com,
	// and every agent's account are made there. Crewlet's
	// `provisioning.identity_project`.
	// +required
	// +kubebuilder:validation:MinLength=6
	// +kubebuilder:validation:MaxLength=30
	// +kubebuilder:validation:Pattern=`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`
	IdentityProject string `json:"identityProject,omitempty"`

	// provider is the full resource name of the Workload Identity Federation
	// provider holding the public half of the federation key,
	// projects/<number>/locations/global/workloadIdentityPools/<pool>/providers/<provider>.
	// It is also the audience of every token the engine signs. Unset until
	// the provider exists: the engine then makes no agent's account and
	// reports the step that creates it. Crewlet's `provisioning.provider`.
	// +optional
	// +kubebuilder:validation:MinLength=69
	// +kubebuilder:validation:MaxLength=144
	// +kubebuilder:validation:Pattern=`^projects/[0-9]{1,20}/locations/global/workloadIdentityPools/[a-z0-9-]{4,32}/providers/[a-z0-9-]{4,32}$`
	Provider string `json:"provider,omitempty"`

	// atlasRead lets the atlas search what each project the provisioner
	// reads runs (instances, databases, Cloud Run services, functions,
	// buckets and topics), by name and type, as the service account
	// crewlet-atlas in the identity project, which holds one permission.
	// Unset is false. Turning it on changes the Cloud Shell block the
	// engine's card shows: run it again. No agent depends on it. Crewlet's
	// `provisioning.atlas_read`.
	// +optional
	AtlasRead *bool `json:"atlasRead,omitempty"`

	// federationKeySecretRef is the Secret key holding the engine's
	// federation key: an ES256 private key, one PKCS#8 PEM block holding a
	// P-256 key, whose public half the provider holds. It signs nothing but
	// a ten-minute token for the provider, and through it the engine acts as
	// the provisioner, which can make service accounts in the identity
	// project and grant the agents' levels. Crewlet's
	// `provisioning.federation_key`, a credential position.
	// +required
	FederationKeySecretRef SecretKeyReference `json:"federationKeySecretRef,omitzero"`
}

// GrowthSpendCap is one account's two spending caps, each a decimal amount
// in the account's own currency. It maps onto one entry of Crewlet's
// spend.accounts. An account without both caps refuses every spend call;
// reads, operate calls and pausing still work. Crewlet refuses a perChange
// above daily, which the engine's dry run reports as Invalid on the
// Integration.
type GrowthSpendCap struct {
	// account names the account by its ID, as the vendor writes it. Crewlet's
	// `account`.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	// +kubebuilder:validation:Pattern=`^[0-9A-Za-z][0-9A-Za-z_.:/-]*$`
	Account string `json:"account,omitempty"`

	// currency is the account's currency as an ISO 4217 code, such as EUR.
	// It must equal the account's own currency, which the engine reads
	// live, or every spend call on the account is refused. Crewlet's
	// `currency`.
	// +optional
	// +kubebuilder:validation:MinLength=3
	// +kubebuilder:validation:MaxLength=3
	// +kubebuilder:validation:Pattern=`^[A-Z]{3}$`
	Currency string `json:"currency,omitempty"`

	// perChange is the most one approved change may add to the account's
	// daily capacity, such as 50.00. Crewlet's `per_change`.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=19
	// +kubebuilder:validation:Pattern=`^[0-9]{1,12}(\.[0-9]{1,6})?$`
	PerChange string `json:"perChange,omitempty"`

	// daily is the ceiling on the account's daily capacity after any
	// approved change, such as 200.00. It limits the budgets agents may
	// set, not what the vendor delivers on one day. Crewlet's `daily`.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=19
	// +kubebuilder:validation:Pattern=`^[0-9]{1,12}(\.[0-9]{1,6})?$`
	Daily string `json:"daily,omitempty"`
}

// GrowthSpend is the caps of a module whose agents may spend, per account. It
// maps onto Crewlet's spend block of the connection.
// +kubebuilder:validation:MinProperties=1
type GrowthSpend struct {
	// accounts are the caps of each account agents may ask to spend on.
	// Crewlet's `accounts`.
	// +optional
	// +listType=map
	// +listMapKey=account
	// +kubebuilder:validation:MaxItems=200
	Accounts []GrowthSpendCap `json:"accounts,omitempty"`
}

// AtlassianIntegration connects a company's Atlassian Cloud organization, in
// which the engine creates a service account for each agent seat, grants it the
// company's Jira and Confluence sites, and mints its API token. It maps onto
// Crewlet's integrations.atlassian. Each seat names the minted token and the
// account's address as provisioned values of its MCPServer named atlassian. A
// Data Center deployment has no organization; its accounts are made by hand and
// each seat's token comes from a Secret.
type AtlassianIntegration struct {
	// orgID is the organization's id, from admin.atlassian.com. Crewlet's
	// `org_id`.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=64
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9-]+$`
	OrgID string `json:"orgID,omitempty"`

	// apiKeySecretRef is the Secret key holding an organization API key
	// created without scopes: Atlassian refuses a scoped key the call that
	// creates an account. Crewlet's `api_key`, a credential position.
	// +required
	APIKeySecretRef SecretKeyReference `json:"apiKeySecretRef,omitzero"`
}

// IntegrationSpec connects a company to one vendor. Exactly one vendor member
// is set; the Integration's kind of vendor cannot change, and a company has at
// most one Integration per vendor (a second is reported as a conflict).
//
// The vendor says who creates the seats' accounts there. At Google Cloud and in
// an Atlassian organization the engine does, with the credential the vendor
// member references; a seat names what is minted for it at Atlassian as
// provisioned values, and is issued its token at use at Google Cloud. At
// Jira and Confluence someone else does, and each seat's credentials come
// from Secrets its Seat references. A module says it of its own app.
// +kubebuilder:validation:XValidation:rule="[has(self.jira), has(self.confluence), has(self.googleCloud), has(self.atlassian), has(self.module)].filter(x, x).size() == 1",message="exactly one member (jira, confluence, googleCloud, atlassian or module) must be set"
// +kubebuilder:validation:XValidation:rule="has(self.jira) == has(oldSelf.jira) && has(self.confluence) == has(oldSelf.confluence) && has(self.googleCloud) == has(oldSelf.googleCloud) && has(self.atlassian) == has(oldSelf.atlassian) && has(self.module) == has(oldSelf.module)",message="an Integration's vendor cannot change; create another Integration"
type IntegrationSpec struct {
	// companyRef names the Company this integration belongs to. Immutable.
	// +required
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="companyRef is immutable"
	CompanyRef CompanyReference `json:"companyRef,omitzero"`

	// jira connects Jira.
	// +optional
	Jira JiraIntegration `json:"jira,omitzero"`

	// confluence connects Confluence.
	// +optional
	Confluence ConfluenceIntegration `json:"confluence,omitzero"`

	// googleCloud connects a company's Google Cloud.
	// +optional
	GoogleCloud GoogleCloudIntegration `json:"googleCloud,omitzero"`

	// atlassian connects an Atlassian Cloud organization.
	// +optional
	Atlassian AtlassianIntegration `json:"atlassian,omitzero"`

	// module connects an integration the company installed, one its
	// Company's spec.modules lists.
	// +optional
	Module ModuleIntegration `json:"module,omitzero"`
}

// IntegrationStatus is what the operator observed about an Integration.
// +kubebuilder:validation:MinProperties=1
type IntegrationStatus struct {
	// conditions are Accepted (the Company exists and has no other
	// Integration for the vendor), ResolvedRefs (every Secret key exists),
	// Applied (the integration is in the revision the engine runs) and
	// Healthy (the engine's own check of the vendor passes).
	// +optional
	// +listType=map
	// +listMapKey=type
	// +kubebuilder:validation:MaxItems=8
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// observedGeneration is the metadata.generation this status describes.
	// +optional
	// +kubebuilder:validation:Minimum=1
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// webhookURL is the company-wide URL the vendor delivers webhooks to,
	// when the company is exposed and the vendor has one:
	// <publicBaseURL>/webhooks/<vendor> for Jira and Confluence (a Data Center instance's; Confluence Cloud delivers to
	// <webhookURL>/<event>, a hook the engine registers per event).
	// Google Cloud and Atlassian have none.
	// For a module it is <publicBaseURL>/webhooks/<connection>, where the app
	// delivers if the module takes events at all; one that gives each agent an
	// address of its own takes them at <webhookURL>/<handle>.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	WebhookURL string `json:"webhookURL,omitempty"`
}

// Integration connects a company to a vendor (Jira, Confluence, Google Cloud or
// an Atlassian organization) or to a module it installed: the company-wide
// settings, the credentials that verify the vendor's webhooks, and, where the
// engine creates the seats' accounts, the credential it does so with.
// Credentials that belong to one seat are on the Seat.
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=intg,categories=crewlet
// +kubebuilder:printcolumn:name="Company",type=string,JSONPath=`.spec.companyRef.name`
// +kubebuilder:printcolumn:name="Applied",type=string,JSONPath=`.status.conditions[?(@.type=="Applied")].status`
// +kubebuilder:printcolumn:name="Healthy",type=string,JSONPath=`.status.conditions[?(@.type=="Healthy")].status`
// +kubebuilder:printcolumn:name="Webhook",type=string,JSONPath=`.status.webhookURL`,priority=1
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type Integration struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is the standard object metadata.
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec is the integration's desired state.
	// +required
	Spec IntegrationSpec `json:"spec,omitzero"`

	// status is the integration's observed state.
	// +optional
	Status IntegrationStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// IntegrationList contains a list of Integration.
type IntegrationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Integration `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &Integration{}, &IntegrationList{})
		return nil
	})
}
