package crd_test

import (
	"testing"

	v1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// modulePager is the module the cases connect, settingRegion a question of its
// form, moduleBudget an account at its app that the company caps, and moduleLounge
// the connection of an app that people talk on.
const (
	modulePager   = "pager"
	modulePagerUS = "pager_us"
	productRota   = "pager_rota"
	settingRegion = "region"
	moduleBudget  = "teams/platform.nights"
	moduleLounge  = "lounge"
)

// msgOneAnswer refuses a module's setting with no answer or two.
const msgOneAnswer = "exactly one of text, toggle, list, seatRef or secretKeyRef must be set"

// msgModuleBackend refuses a tracker, a knowledge base or a chat that is a module's app and
// names no connection, or that names one and is none.
const msgModuleBackend = "connection is required with backend Module and not allowed otherwise"

// moduleApprover is the approver a module's fullest case names.
const moduleApprover = "omar"

// accountCap is both caps of the account id, in euros.
func accountCap(id string) v1.GrowthSpendCap {
	return v1.GrowthSpendCap{Account: id, Currency: "EUR", PerChange: "50.00", Daily: "200"}
}

func moduleSetting(setting *v1.ModuleSetting) func(*v1.Integration) {
	return func(i *v1.Integration) { i.Spec.Module.Settings = []v1.ModuleSetting{*setting} }
}

// TestModuleIntegrations covers what an Integration says of the module it
// connects.
func TestModuleIntegrations(t *testing.T) {
	runCreateCases(t, moduleIntegration, []createCase[*v1.Integration]{
		{name: "the smallest one is accepted"},
		{
			name: "with an answer of every kind, a connection and an approver",
			mutate: func(i *v1.Integration) {
				i.Spec.Module.Connection = modulePagerUS
				i.Spec.Module.ApproverRefs = []v1.LocalObjectReference{{Name: moduleApprover}}
				i.Spec.Module.Settings = []v1.ModuleSetting{
					{Name: settingRegion, Text: "us"},
					{Name: "wake_at_night", Toggle: new(false)},
					{Name: "teams", List: []string{unitName}},
					{Name: "first_responder", SeatRef: v1.LocalObjectReference{Name: "on-call"}},
					{Name: "api_key", SecretKeyRef: secretKey(modulePager, "apiKey")},
				}
			},
		},
		{
			name:   "one of its products, at the connection of its own name",
			mutate: func(i *v1.Integration) { i.Spec.Module.Product = productRota },
		},
		{
			name: "one of its products, at another connection",
			mutate: func(i *v1.Integration) {
				i.Spec.Module = v1.ModuleIntegration{
					Name: modulePager, Product: productRota, Base: modulePagerUS, Connection: "rota_us",
				}
			},
		},
		{
			name:   "a base for no product is refused",
			mutate: func(i *v1.Integration) { i.Spec.Module.Base = modulePagerUS },
			want:   "set product too, or leave base out",
		},
		{
			name: "caps on accounts as its app writes them, one with neither cap",
			mutate: func(i *v1.Integration) {
				i.Spec.Module.Spend.Accounts = []v1.GrowthSpendCap{
					accountCap(moduleBudget), {Account: "urn:li:sponsoredAccount:518645095"},
				}
			},
		},
		{
			name: "caps on one of its accounts twice are refused",
			mutate: func(i *v1.Integration) {
				i.Spec.Module.Spend.Accounts = []v1.GrowthSpendCap{accountCap(moduleBudget), accountCap(moduleBudget)}
			},
			want: "spec.module.spend.accounts[1]: Duplicate value",
		},
		{
			name: "caps on an account that a variable names are refused",
			mutate: func(i *v1.Integration) {
				i.Spec.Module.Spend.Accounts = []v1.GrowthSpendCap{accountCap("${BUDGET}")}
			},
			want: "spec.module.spend.accounts[0].account: Invalid value",
		},
		{
			name: "a negative cap is refused",
			mutate: func(i *v1.Integration) {
				negative := accountCap(moduleBudget)
				negative.Daily = "-1"
				i.Spec.Module.Spend.Accounts = []v1.GrowthSpendCap{negative}
			},
			want: "spec.module.spend.accounts[0].daily: Invalid value",
		},
		{
			name: "a currency that is no ISO 4217 code is refused",
			mutate: func(i *v1.Integration) {
				lower := accountCap(moduleBudget)
				lower.Currency = "eur"
				i.Spec.Module.Spend.Accounts = []v1.GrowthSpendCap{lower}
			},
			want: "spec.module.spend.accounts[0].currency: Invalid value",
		},
		{
			name: "a cap with more than six decimals is refused",
			mutate: func(i *v1.Integration) {
				precise := accountCap(moduleBudget)
				precise.PerChange = "50.0000001"
				i.Spec.Module.Spend.Accounts = []v1.GrowthSpendCap{precise}
			},
			want: "spec.module.spend.accounts[0].perChange: Invalid value",
		},
		{
			name: "an approver listed twice is refused",
			mutate: func(i *v1.Integration) {
				i.Spec.Module.ApproverRefs = []v1.LocalObjectReference{{Name: moduleApprover}, {Name: moduleApprover}}
			},
			want: "spec.module.approverRefs[1]: Duplicate value",
		},
		{
			name: "a cap without an account is refused",
			mutate: func(i *v1.Integration) {
				i.Spec.Module.Spend.Accounts = []v1.GrowthSpendCap{{Daily: "10"}}
			},
			want: "spec.module.spend.accounts[0].account: Required value",
		},
		{
			name:   "a second answer to one question is refused",
			mutate: moduleSetting(&v1.ModuleSetting{Name: settingRegion, Text: "us", List: []string{"eu"}}),
			want:   msgOneAnswer,
		},
		{
			name:   "a setting with no answer is refused",
			mutate: moduleSetting(&v1.ModuleSetting{Name: settingRegion}),
			want:   msgOneAnswer,
		},
		{
			name:   "a connection with a dash is refused",
			mutate: func(i *v1.Integration) { i.Spec.Module.Connection = "pager-us" },
			want:   "spec.module.connection: Invalid value",
		},
	})
}

// TestTrackerAndKnowledgeBackends: a company's tracker and knowledge base are
// the engine's own or the app of a connected module.
func TestTrackerAndKnowledgeBackends(t *testing.T) {
	runCreateCases(t, company, []createCase[*v1.Company]{
		{name: "the default backends are accepted"},
		{
			name: "the apps of modules are accepted by their connections",
			mutate: func(c *v1.Company) {
				c.Spec.Tracker = v1.TrackerSettings{Backend: v1.TrackerModule, Connection: "board"}
				c.Spec.Knowledge = v1.KnowledgeSettings{Backend: v1.KnowledgeModule, Connection: "shelf"}
				c.Spec.Chat = v1.ChatSettings{Backend: v1.ChatModule, Connection: moduleLounge}
			},
		},
		{
			name:   "a module's wiki without its connection is refused",
			mutate: func(c *v1.Company) { c.Spec.Knowledge.Backend = v1.KnowledgeModule },
			want:   msgModuleBackend,
		},
		{
			name:   "a connection beside the engine's own knowledge base is refused",
			mutate: func(c *v1.Company) { c.Spec.Knowledge.Connection = "shelf" },
			want:   msgModuleBackend,
		},
		{
			name:   "a module's chat without its connection is refused",
			mutate: func(c *v1.Company) { c.Spec.Chat.Backend = v1.ChatModule },
			want:   msgModuleBackend,
		},
		{
			name:   "a connection beside the engine's own chat is refused",
			mutate: func(c *v1.Company) { c.Spec.Chat.Connection = moduleLounge },
			want:   msgModuleBackend,
		},
		{
			name:   "a module's app without its connection is refused",
			mutate: func(c *v1.Company) { c.Spec.Tracker.Backend = v1.TrackerModule },
			want:   msgModuleBackend,
		},
		{
			name:   "a connection beside the engine's own tracker is refused",
			mutate: func(c *v1.Company) { c.Spec.Tracker.Connection = "board" },
			want:   msgModuleBackend,
		},
		{
			name:   "a tracker the engine does not run is refused",
			mutate: func(c *v1.Company) { c.Spec.Tracker.Backend = "Linear" },
			want:   `Unsupported value: "Linear"`,
		},
	})
}

// TestAConnectionsNameIsImmutable: the engine keeps a connection's credentials
// under its name, so a renamed one would be a connection with none.
func TestAConnectionsNameIsImmutable(t *testing.T) {
	const frozen = "is immutable: what the engine keeps for a connection is under it"
	runUpdateCases(t, moduleIntegration, []updateCase[*v1.Integration]{
		{
			name:   "its settings can change",
			mutate: moduleSetting(&v1.ModuleSetting{Name: settingRegion, Text: "us"}),
		},
		{
			name:   "the name it had by default can be written out",
			mutate: func(i *v1.Integration) { i.Spec.Module.Connection = modulePager },
		},
		{
			name:   "a connection cannot be renamed",
			mutate: func(i *v1.Integration) { i.Spec.Module.Connection = modulePagerUS },
			want:   frozen,
		},
		{
			name:   "a connection named after its module cannot take another module",
			mutate: func(i *v1.Integration) { i.Spec.Module.Name = "orders" },
			want:   frozen,
		},
		{
			name:   "nor can it become one of its module's products",
			mutate: func(i *v1.Integration) { i.Spec.Module.Product = productRota },
			want:   frozen,
		},
	})
}

// TestASeatsPartInAModule holds a Seat's entries under
// spec.integrations.modules.
func TestASeatsPartInAModule(t *testing.T) {
	with := func(modules ...v1.ModuleSeatIntegration) func(*v1.Seat) {
		return func(s *v1.Seat) { s.Spec.Integrations.Modules = modules }
	}
	const incidents = "incidents"
	granted := func(permissions ...v1.ModulePermission) func(*v1.Seat) {
		return with(v1.ModuleSeatIntegration{Connection: modulePager, Enabled: new(true), Permissions: permissions})
	}
	runCreateCases(t, seat, []createCase[*v1.Seat]{
		{
			name: "an agent with a level, a scope and a credential of its own is accepted",
			mutate: with(v1.ModuleSeatIntegration{
				Connection: modulePager, Enabled: new(true), Level: "responder", Scope: []string{unitName},
				Settings: []v1.ModuleSetting{{Name: "token", SecretKeyRef: secretKey("ana-pager", "token")}},
			}),
		},
		{
			name: "an agent with permissions one by one is accepted",
			mutate: granted(
				v1.ModulePermission{Name: incidents, Level: v1.ModulePermissionWrite},
				v1.ModulePermission{Name: "schedules", Level: v1.ModulePermissionRead},
			),
		},
		{
			name: "a permission twice is refused",
			mutate: granted(
				v1.ModulePermission{Name: incidents, Level: v1.ModulePermissionWrite},
				v1.ModulePermission{Name: incidents, Level: v1.ModulePermissionRead},
			),
			want: "spec.integrations.modules[0].permissions[1]: Duplicate value",
		},
		{
			name: "a permission at another level than the two is refused",
			mutate: granted(
				v1.ModulePermission{Name: incidents, Level: "Admin"},
			),
			want: "spec.integrations.modules[0].permissions[0].level: Unsupported value",
		},
		{
			name: "an agent on the company's account is accepted",
			mutate: with(v1.ModuleSeatIntegration{
				Connection: modulePager, Enabled: new(true), Identity: v1.ModuleIdentityCompany,
			}),
		},
		{
			name: "an account that is neither its own nor the company's is refused",
			mutate: with(v1.ModuleSeatIntegration{
				Connection: modulePager, Enabled: new(true), Identity: "Shared",
			}),
			want: "spec.integrations.modules[0].identity: Unsupported value",
		},
		{
			name:   "an entry that does not say on or off is refused",
			mutate: with(v1.ModuleSeatIntegration{Connection: modulePager}),
			want:   "spec.integrations.modules[0].enabled: Required value",
		},
		{
			name: "one connection twice is refused",
			mutate: with(
				v1.ModuleSeatIntegration{Connection: modulePager, Enabled: new(true)},
				v1.ModuleSeatIntegration{Connection: modulePager, Enabled: new(false)},
			),
			want: "spec.integrations.modules[1]: Duplicate value",
		},
	})
}
