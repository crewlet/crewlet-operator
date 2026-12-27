package render

import (
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// A Human seat's spec.contact: the accounts it renders to Crewlet's role
// contact, how two seats' claims of one are compared, and what is reported
// of an Atlassian account the company's Jira or Confluence cannot name the
// person by.

// contactAccount is one field of a Seat's spec.contact: the account it
// names, the key of Crewlet's role contact it is written under, and whether
// Crewlet compares it without case.
type contactAccount struct {
	field, key string
	// fold is set where Crewlet lowercases the value before it routes on it
	// or compares it with another seat's: the accounts of a platform that
	// compares them without case. Every other value Crewlet takes exactly
	// as written, trimmed, so two that differ in case are two accounts.
	fold  bool
	value func(*v1alpha1.SeatContact) string
}

// claim is the account as Crewlet compares two seats' claims of it, or ""
// for none.
func (a contactAccount) claim(c *v1alpha1.SeatContact) string {
	v := strings.TrimSpace(a.value(c))
	if a.fold {
		v = strings.ToLower(v)
	}
	return v
}

// contactAtlassian is the field of the Atlassian account, which atlassianAccounts
// reports on.
const contactAtlassian = "atlassianAccount"

// contactModules is the field of the accounts at connected modules, and
// contactModulesKey Crewlet's name for it. Whether an app compares accounts
// without case is its module's to say, so two seats' claims are compared
// exactly here and the engine refuses the rest.
const (
	contactModules    = "accounts"
	contactModulesKey = "accounts"
)

// contactAccounts is every field of SeatContact that holds one account, in the
// order of Crewlet's own table of them. One table writes the contact and finds the seats that
// claim one account, so neither can miss a field the other has.
var contactAccounts = []contactAccount{
	{field: "slackUserID", key: "slack_user_id", value: func(c *v1alpha1.SeatContact) string { return c.SlackUserID }},
	{field: contactAtlassian, key: "atlassian_account_id", value: func(c *v1alpha1.SeatContact) string {
		return c.AtlassianAccount
	}},
	{field: "githubLogin", key: "github_login", fold: true, value: func(c *v1alpha1.SeatContact) string { return c.GitHubLogin }},
	{field: "gitlabUsername", key: "gitlab_username", fold: true, value: func(c *v1alpha1.SeatContact) string {
		return c.GitLabUsername
	}},
}

// contact is Crewlet's role contact for c, keyed as contactAccounts says and
// with the accounts at modules under their connections' names, or nil when c
// names no account.
func contact(c *v1alpha1.SeatContact) map[string]any {
	doc := map[string]any{}
	for _, a := range contactAccounts {
		if v := a.value(c); v != "" {
			doc[a.key] = v
		}
	}
	if len(c.Accounts) > 0 {
		accounts := make(map[string]string, len(c.Accounts))
		for _, a := range c.Accounts {
			accounts[a.Connection] = a.Account
		}
		doc[contactModulesKey] = accounts
	}
	if len(doc) == 0 {
		return nil
	}
	return doc
}

// moduleClaim is the account c claims at connection, or "" for none.
func moduleClaim(c *v1alpha1.SeatContact, connection string) string {
	for _, a := range c.Accounts {
		if a.Connection == connection {
			return a.Account
		}
	}
	return ""
}

// contactConnections are the connections at which any of seats has an account,
// sorted.
func contactConnections(seats []*v1alpha1.Seat) []string {
	names := map[string]bool{}
	for _, s := range seats {
		for _, a := range s.Spec.Contact.Accounts {
			names[a.Connection] = true
		}
	}
	return slices.Sorted(maps.Keys(names))
}

// cloudAccountID is the form of an Atlassian Cloud account id, the
// AccountId of Atlassian's user management API: letters, digits, '_', '|',
// ':' and '-', at most 128 characters. Nothing else names a person on
// Cloud.
var cloudAccountID = regexp.MustCompile(`^[A-Za-z0-9_|:-]{1,128}$`)

// atlassianAccounts reports each Seat whose spec.contact.atlassianAccount
// cannot be an account id while the company reaches Jira or Confluence on
// Atlassian Cloud. Crewlet registers the one value as the person's identity
// on both products, and routes an event by the identity its webhook names
// the actor by: the account id on Cloud, the username on Data Center. An
// email address, the value people reach for, or a Data Center username
// matches nothing on Cloud, so nothing the person does there reaches the
// seat as theirs and an agent's mention of them names nobody.
//
// It is reported, never held: Crewlet applies any value, and only the
// person's seat goes unrecognized (ADR-0005). The API takes any value
// without whitespace, because which deployment the value is for is a fact
// about the company's Integrations rather than the Seat.
func (r *renderer) atlassianAccounts() {
	cloud := r.atlassianCloud()
	if len(cloud) == 0 {
		return
	}
	for _, s := range sortedByName(r.in.Seats) {
		v := strings.TrimSpace(s.Spec.Contact.AtlassianAccount)
		if v == "" || cloudAccountID.MatchString(v) {
			continue
		}
		r.errs.add(Reported, KindSeat, s.Name, "spec.contact."+contactAtlassian, v1alpha1.ReasonNotAnAccountID, fmt.Sprintf(
			"is %q, which is no Atlassian account id, and Company %s reaches %s on Atlassian Cloud, which names a person "+
				"by account id alone: nothing the person does there reaches this seat as theirs, and an agent's mention "+
				"of them names nobody. Give the person's account id, such as 557058:f58131cb-b67d-43c7-b30d-6b58d40bd077, "+
				"the accountId Jira's GET /rest/api/3/myself answers when called as them",
			v, r.in.Company.Name, strings.Join(cloud, " and ")))
	}
}

// atlassianCloud names each product the company reaches on Atlassian Cloud,
// with the Integration that connects it, such as "Jira (Integration jira)".
func (r *renderer) atlassianCloud() []string {
	var out []string
	if in := r.vendorBlock(VendorJira); in != nil && atlassianOnCloud(in.Spec.Jira.URL) {
		out = append(out, "Jira (Integration "+in.Name+")")
	}
	if in := r.vendorBlock(VendorConfluence); in != nil && atlassianOnCloud(in.Spec.Confluence.URL) {
		out = append(out, "Confluence (Integration "+in.Name+")")
	}
	return out
}

// vendorBlock is the Integration that writes vendor's block of the
// document: the one that sorts first by name, as integrations keeps it.
func (r *renderer) vendorBlock(vendor string) *v1alpha1.Integration {
	for _, in := range sortedByName(r.in.Integrations) {
		if Vendor(in) == vendor {
			return in
		}
	}
	return nil
}

// atlassianEnvironment is one of Atlassian's multi-tenant Clouds, as
// Crewlet's atlassianhost.environments lists it: the host of the API gateway
// a cloud_id is read through, and the domains its Jira and Confluence sites
// are served under, each with its leading dot, so that a host is one of
// their subdomains rather than merely ending in the same letters.
type atlassianEnvironment struct {
	gateway string
	sites   []string
}

// atlassianEnvironments are the Clouds Crewlet recognises by their hosts,
// which TestAtlassianDeploymentFollowsTheEngineSource holds to its own
// table: the commercial Cloud and Atlassian Government Cloud. An Atlassian
// Isolated Cloud site is at a base domain of its own, which no list names,
// so Crewlet places it only by the deployment a company declares in
// integrations.atlassian.deployment, and the operator renders none.
var atlassianEnvironments = []atlassianEnvironment{
	{gateway: "api.atlassian.com", sites: []string{".atlassian.net", ".jira.com"}},
	{gateway: "api.atlassian-us-gov-mod.com", sites: []string{".atlassian-us-gov-mod.net"}},
}

// atlassianOnCloud is the deployment Crewlet's jira.DeploymentOf and
// confluence.DeploymentOf derive, by its one rule (atlassianhost.Of), for a
// Jira or Confluence Integration whose url is rawURL: on Cloud when the
// host of the url is a site of one of atlassianEnvironments or its gateway,
// and on Data Center otherwise. Crewlet places any other host by the
// deployment the company declares in integrations.atlassian.deployment, and
// on Data Center when it declares none, which is every company the operator
// renders. The API refuses a ${NAME} in the url, so its host is always
// written, never one only the engine can resolve. The engine's validation,
// which requires the webhook secret of a Data Center instance alone, reads a
// url and a cloudID the same way, which
// TestContractAtlassianDeploymentIsTheEngines holds.
//
// Without a url (the API refuses one beside a cloudID) the address is the
// API gateway a cloud_id is read through, which is on Cloud whichever
// Cloud's gateway it is: the cloudID's, or with neither, the one of the site
// the company's Atlassian Integration discovers and records as a cloud_id,
// which only Cloud has (without one, Crewlet refuses the document).
func atlassianOnCloud(rawURL string) bool {
	if rawURL == "" {
		return true
	}
	h := atlassianHost(rawURL)
	for _, env := range atlassianEnvironments {
		if h == env.gateway {
			return true
		}
		for _, site := range env.sites {
			if strings.HasSuffix(h, site) {
				return true
			}
		}
	}
	return false
}

// atlassianHost is the host of the address raw as Crewlet compares it, the
// way DNS does: without case, and without the trailing dot of an absolute
// name, which names the same host. An address that does not parse has none.
func atlassianHost(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
}
