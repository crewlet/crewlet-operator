package crd_test

import (
	"bytes"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// platformURLVar is a variable a platform sets on the engine.
const platformURLVar = "PLATFORM_URL"

// secondsPerDay is a day in seconds: the inbox's horizon is whole days,
// stated in seconds.
const secondsPerDay = 24 * 60 * 60

func TestCompanyDefaults(t *testing.T) {
	c := company(newNamespace(t), companyName)
	// A backend is defaulted inside a tracker or knowledge block that is
	// there; an absent block is left to Crewlet, which derives its own. So
	// the knowledge block states one other setting, and the tracker block,
	// which holds nothing but its backend, is sent empty: only an
	// unstructured object can send it, since the typed client drops an empty
	// block.
	c.Spec.Knowledge.Scope = []string{containerKey}
	content, err := runtime.DefaultUnstructuredConverter.ToUnstructured(c)
	if err != nil {
		t.Fatal(err)
	}
	obj := &unstructured.Unstructured{Object: content}
	obj.SetGroupVersionKind(v1.GroupVersion.WithKind("Company"))
	if err := unstructured.SetNestedMap(obj.Object, map[string]any{}, "spec", "tracker"); err != nil {
		t.Fatal(err)
	}
	if err := k8sClient.Create(ctx, obj); err != nil {
		t.Fatal(err)
	}
	got := &v1.Company{}
	if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(c), got); err != nil {
		t.Fatal(err)
	}
	s := got.Spec
	for _, d := range []struct {
		field     string
		got, want any
	}{
		{"config.managementPolicy", s.Config.ManagementPolicy, v1.ManagementPolicyEnforce},
		{"topology.data.replicas", s.Topology.Data.Replicas, int32(1)},
		{"topology.defaultSeatPool", s.Topology.DefaultSeatPool, v1.DataPool},
		{"deletionPolicy", s.DeletionPolicy, v1.DeletionPolicyRetain},
		{"tracker.backend", s.Tracker.Backend, v1.TrackerWorklet},
		{"knowledge.backend", s.Knowledge.Backend, v1.KnowledgeDoclet},
		// No default: unset is a backend the engine derives from the
		// company's Integrations, and a Chatlet written for it would be
		// refused beside a Slack one.
		{"chat.backend", s.Chat.Backend, v1.ChatBackend("")},
	} {
		if !equal(d.got, d.want) {
			t.Errorf("%s defaulted to %v, want %v", d.field, d.got, d.want)
		}
	}
}

// fullCompany sets every field of the Company spec to a valid value.
func fullCompany(c *v1.Company) {
	c.Spec.EngineClassName = "standard"
	c.Spec.Mission = "Ship a reliable cloud storage product."
	c.Spec.TimeZone = "America/Argentina/Buenos_Aires"
	c.Spec.Tracker = v1.TrackerSettings{Backend: v1.TrackerWorklet}
	c.Spec.Knowledge = v1.KnowledgeSettings{
		Backend:         v1.KnowledgeDoclet,
		Scope:           []string{containerKey, "ENG2"},
		SkillsContainer: new(""),
		RootSpace:       "HQ",
		Vectors:         new(true),
	}
	c.Spec.Inbox = v1.InboxSettings{RetentionSeconds: 90 * secondsPerDay}
	c.Spec.Atlas = v1.AtlasSettings{RetentionSeconds: 400 * secondsPerDay, RefreshIntervalSeconds: 1800,
		AgentRecords: new(false), OwnerWakes: new(false)}
	c.Spec.Chat = v1.ChatSettings{
		Backend: v1.ChatChatlet,
		Chatlet: v1.ChatletSettings{
			MessageRetentionDays:  new(int32(90)),
			DefaultChannelPrivate: new(true),
			TypingStatus:          v1.WorkingStatusAddressed,
		},
	}
	c.Spec.TokenBudget = v1.TokenBudget{Day: 2_000_000}
	c.Spec.LLM.Order = []v1.LLMProviderReference{
		{Name: providerName},
		{Kind: v1.LLMProviderKindPlatform, Name: providerName},
	}
	c.Spec.Embeddings = v1.EmbeddingSettings{
		Model:           "text-embedding-3-large",
		APIKeySecretRef: secretKey("openai", apiKeyKey),
	}
	c.Spec.Sandbox = v1.SandboxSettings{
		HostGraceSeconds:       1200,
		DefaultPauseTTLSeconds: new(int32(0)),
		CommitAttribution:      new(false),
	}
	// One object and one scalar: a value may be any JSON value.
	c.Spec.EngineConfig = []v1.EngineConfigEntry{
		{Name: "turn_engine", Value: &v1.EngineConfigValue{Raw: []byte(`{"max_iterations":4}`)}},
		{Name: "notification_rate_limit", Value: &v1.EngineConfigValue{Raw: []byte(`5`)}},
	}
	c.Spec.Exposure.PublicBaseURL = "https://hooks.nimbus.example"
	c.Spec.Runtime = v1.CompanyRuntime{
		Version: "v1.2.4",
		Env:     []v1.EnvVar{{Name: platformURLVar, Value: new("https://platform.example")}},
	}
	c.Spec.Suspend = new(true)
	c.Spec.DeletionPolicy = v1.DeletionPolicyDelete
}

// oidcClient is a Company's client at its class's OpenID Connect issuer.
const oidcClient = "acme-crewlet"

func TestCompanyValidation(t *testing.T) {
	// issuerFactor and passwordSignIn set the issuer's sign-in policy beside a
	// client at the issuer, without which the API refuses either.
	issuerFactor := func(f v1.IssuerSecondFactor) func(*v1.Company) {
		return func(c *v1.Company) {
			c.Spec.SignIn = v1.CompanySignInSettings{OIDCClientID: oidcClient, IssuerSecondFactor: f}
		}
	}
	passwordSignIn := func(p v1.PasswordSignIn) func(*v1.Company) {
		return func(c *v1.Company) {
			c.Spec.SignIn = v1.CompanySignInSettings{OIDCClientID: oidcClient, PasswordSignIn: p}
		}
	}
	env := func(e v1.EnvVar) func(*v1.Company) {
		return func(c *v1.Company) { c.Spec.Runtime.Env = []v1.EnvVar{e} }
	}
	platformURL := fromSecret("platform", "url")
	rename := func(name string) func(*v1.Company) {
		return func(c *v1.Company) { c.Name = name }
	}
	dashboard := func(address string) func(*v1.Company) {
		return func(c *v1.Company) { c.Spec.Exposure.DashboardBaseURL = address }
	}
	public := func(address string) func(*v1.Company) {
		return func(c *v1.Company) { c.Spec.Exposure.PublicBaseURL = address }
	}
	inbox := func(seconds int32) func(*v1.Company) {
		return func(c *v1.Company) { c.Spec.Inbox.RetentionSeconds = seconds }
	}

	runCreateCases(t, company, []createCase[*v1.Company]{
		{name: "minimal company is accepted"},
		{name: "a full company is accepted", mutate: fullCompany},

		// The name is part of the names of the objects the operator creates.
		{name: "a name that starts with a digit is refused", mutate: rename("9nimbus"), want: msgCompanyName},
		{name: "a name with a dot is refused", mutate: rename("nimbus.labs"), want: msgCompanyName},
		{name: "a name of 48 characters is refused", mutate: rename("n" + strings.Repeat("a", 47)), want: msgCompanyName},
		{name: "a name of 47 characters is accepted", mutate: rename("n" + strings.Repeat("a", 46))},

		{
			// v1alpha1 runs one data pod; 3 and 5 are not admitted until the
			// operator can run them.
			name:   "3 data replicas are refused",
			mutate: func(c *v1.Company) { c.Spec.Topology.Data.Replicas = 3 },
			want:   msgThreeReplicas,
		},
		{
			// The horizon ages every notice in a person's inbox, whichever
			// part of the engine wrote it, so it is the company's whatever
			// tracker the company runs, or none.
			name: "an inbox horizon on a company with no tracker is accepted",
			mutate: func(c *v1.Company) {
				c.Spec.Tracker.Backend = v1.TrackerNone
				c.Spec.Inbox.RetentionSeconds = 90 * secondsPerDay
			},
		},
		// Crewlet's bounds: below a month an inbox stops being one, and past
		// ten years it is a second copy of the history it points at.
		{
			// The one switch: where a report goes is the engine's constant, and an
			// empty block says nothing, as an empty inbox block does.
			name: "a company turning issue reports on is accepted",
			mutate: func(c *v1.Company) {
				enabled := true
				c.Spec.Diagnostics.IssueReports.Enabled = &enabled
			},
		},
		{
			name: "an atlas horizon of a quarter and an hourly refresh are accepted",
			mutate: func(c *v1.Company) {
				c.Spec.Atlas = v1.AtlasSettings{RetentionSeconds: 90 * secondsPerDay, RefreshIntervalSeconds: 3600}
			},
		},
		{
			// The one field of the block whose zero is a setting: false
			// alone is a block, and it stops agents recording.
			name:   "an atlas that only turns agents' records off is accepted",
			mutate: func(c *v1.Company) { c.Spec.Atlas = v1.AtlasSettings{AgentRecords: new(false)} },
		},
		{
			// The same holds for the wake of an entry's owning agent.
			name:   "an atlas that only turns owner wakes off is accepted",
			mutate: func(c *v1.Company) { c.Spec.Atlas = v1.AtlasSettings{OwnerWakes: new(false)} },
		},
		{
			name:   "an atlas horizon under a quarter is refused",
			mutate: func(c *v1.Company) { c.Spec.Atlas.RetentionSeconds = 89 * secondsPerDay },
			want:   "spec.atlas.retentionSeconds in body should be greater than or equal to 7776000",
		},
		{
			name:   "an atlas horizon of 400 days and an hour is refused",
			mutate: func(c *v1.Company) { c.Spec.Atlas.RetentionSeconds = 400*secondsPerDay + 60*60 },
			want:   "retentionSeconds must be whole days, a multiple of 86400",
		},
		{
			// Crewlet's floor: a read shares the credential's rate-limit
			// window with the reconcile loop.
			name:   "an atlas refresh under five minutes is refused",
			mutate: func(c *v1.Company) { c.Spec.Atlas.RefreshIntervalSeconds = 299 },
			want:   "spec.atlas.refreshIntervalSeconds in body should be greater than or equal to 300",
		},
		{
			name: "a sign-in policy inside Crewlet's ranges is accepted",
			mutate: func(c *v1.Company) {
				c.Spec.SignIn = v1.CompanySignInSettings{
					RequireSecondFactor: new(false), MinPasswordLength: 14,
					SessionLifetimeSeconds: 3 * secondsPerDay, IdleTimeoutSeconds: 900, StepUpSeconds: 300,
				}
			},
		},
		{
			// Its zero is a setting: false alone is a block.
			name:   "a sign-in policy that only drops the second factor is accepted",
			mutate: func(c *v1.Company) { c.Spec.SignIn = v1.CompanySignInSettings{RequireSecondFactor: new(false)} },
		},
		{
			name:   "a password floor under twelve is refused",
			mutate: func(c *v1.Company) { c.Spec.SignIn.MinPasswordLength = 11 },
			want:   "spec.signIn.minPasswordLength in body should be greater than or equal to 12",
		},
		{
			name:   "a session lifetime past 30 days is refused",
			mutate: func(c *v1.Company) { c.Spec.SignIn.SessionLifetimeSeconds = 30*secondsPerDay + 1 },
			want:   "spec.signIn.sessionLifetimeSeconds in body should be less than or equal to 2592000",
		},
		{
			name:   "an idle limit under 15 minutes is refused",
			mutate: func(c *v1.Company) { c.Spec.SignIn.IdleTimeoutSeconds = 899 },
			want:   "spec.signIn.idleTimeoutSeconds in body should be greater than or equal to 900",
		},
		{
			name:   "a step-up window past a day is refused",
			mutate: func(c *v1.Company) { c.Spec.SignIn.StepUpSeconds = secondsPerDay + 1 },
			want:   "spec.signIn.stepUpSeconds in body should be less than or equal to 86400",
		},
		{
			name:   "a client at the issuer is accepted",
			mutate: func(c *v1.Company) { c.Spec.SignIn.OIDCClientID = oidcClient },
		},
		{
			name: "a client at the issuer with a week's sessions is accepted",
			mutate: func(c *v1.Company) {
				c.Spec.SignIn = v1.CompanySignInSettings{OIDCClientID: oidcClient, SessionLifetimeSeconds: 604800}
			},
		},
		{
			name: "a client at the issuer with sessions past a week is refused",
			mutate: func(c *v1.Company) {
				c.Spec.SignIn = v1.CompanySignInSettings{OIDCClientID: oidcClient, SessionLifetimeSeconds: 604801}
			},
			want: "with oidcClientID, sessionLifetimeSeconds may be at most 604800",
		},
		{
			// RFC 6749's client id is printable ASCII, and no issuer mints one with a space.
			name:   "a client id with a space is refused",
			mutate: func(c *v1.Company) { c.Spec.SignIn.OIDCClientID = "acme crewlet" },
			want:   "spec.signIn.oidcClientID in body should match",
		},
		{
			name:   "a client id past 255 characters is refused",
			mutate: func(c *v1.Company) { c.Spec.SignIn.OIDCClientID = strings.Repeat("c", 256) },
			want:   "spec.signIn.oidcClientID: Too long",
		},
		{name: "issuerSecondFactor None is accepted", mutate: issuerFactor(v1.IssuerSecondFactorNone)},
		{name: "issuerSecondFactor Admins is accepted", mutate: issuerFactor(v1.IssuerSecondFactorAdmins)},
		{name: "issuerSecondFactor Everyone is accepted", mutate: issuerFactor(v1.IssuerSecondFactorEveryone)},
		{
			name:   "a second factor after the issuer in Crewlet's spelling is refused",
			mutate: issuerFactor("admins"),
			want:   `spec.signIn.issuerSecondFactor: Unsupported value: "admins"`,
		},
		{
			// Inert without a client: nobody signs in through the issuer to be asked.
			name: "a second factor after the issuer with no client there is refused",
			mutate: func(c *v1.Company) {
				c.Spec.SignIn = v1.CompanySignInSettings{IssuerSecondFactor: v1.IssuerSecondFactorAdmins}
			},
			want: "issuerSecondFactor needs oidcClientID",
		},
		{name: "passwordSignIn Everyone is accepted", mutate: passwordSignIn(v1.PasswordSignInEveryone)},
		{name: "passwordSignIn Admins is accepted", mutate: passwordSignIn(v1.PasswordSignInAdmins)},
		{name: "passwordSignIn Off, single sign-on only, is accepted", mutate: passwordSignIn(v1.PasswordSignInOff)},
		{
			name:   "password sign-in in Crewlet's spelling is refused",
			mutate: passwordSignIn("off"),
			want:   `spec.signIn.passwordSignIn: Unsupported value: "off"`,
		},
		{
			// Inert without a client: a company with no issuer has no other way in.
			name:   "password sign-in with no client at the issuer is refused",
			mutate: func(c *v1.Company) { c.Spec.SignIn = v1.CompanySignInSettings{PasswordSignIn: v1.PasswordSignInOff} },
			want:   "passwordSignIn needs oidcClientID",
		},
		{name: "an inbox horizon of a month is accepted", mutate: inbox(30 * secondsPerDay)},
		{name: "an inbox horizon of ten years is accepted", mutate: inbox(3650 * secondsPerDay)},
		{
			name:   "an inbox horizon under a month is refused",
			mutate: inbox(29 * secondsPerDay),
			want:   "spec.inbox.retentionSeconds in body should be greater than or equal to 2592000",
		},
		{
			name:   "an inbox horizon over ten years is refused",
			mutate: inbox(3651 * secondsPerDay),
			want:   "spec.inbox.retentionSeconds in body should be less than or equal to 315360000",
		},
		{
			// Within the bounds, but Crewlet counts the horizon in days.
			name:   "an inbox horizon of 90 days and an hour is refused",
			mutate: inbox(90*secondsPerDay + 60*60),
			want:   "retentionSeconds must be whole days, a multiple of 86400",
		},
		{
			name: "a chatlet block on backend Vendor is refused",
			mutate: func(c *v1.Company) {
				c.Spec.Chat = v1.ChatSettings{
					Backend: v1.ChatVendor,
					Chatlet: v1.ChatletSettings{DefaultChannelPrivate: new(true)},
				}
			},
			want: msgChatlet,
		},
		{
			// As Crewlet takes it: with no backend the engine derives one,
			// and a chatlet block applies wherever that is Chatlet.
			name: "a chatlet block with no backend is accepted",
			mutate: func(c *v1.Company) {
				c.Spec.Chat = v1.ChatSettings{Chatlet: v1.ChatletSettings{DefaultChannelPrivate: new(true)}}
			},
		},
		{
			name: "a chatlet block on backend None is refused",
			mutate: func(c *v1.Company) {
				c.Spec.Chat = v1.ChatSettings{
					Backend: v1.ChatNone,
					Chatlet: v1.ChatletSettings{DefaultChannelPrivate: new(true)},
				}
			},
			want: msgChatlet,
		},
		{
			name:   "a company with no chat is accepted",
			mutate: func(c *v1.Company) { c.Spec.Chat = v1.ChatSettings{Backend: v1.ChatNone} },
		},
		{name: "a message horizon of 0, for ever, is accepted", mutate: chatRetention(0)},
		{name: "a message horizon of 29 days is refused", mutate: chatRetention(29), want: msgChatRetention},
		{name: "a message horizon of 30 days is accepted", mutate: chatRetention(30)},
		{name: "a message horizon of 3650 days is accepted", mutate: chatRetention(3650)},
		{
			name:   "a message horizon of 3651 days is refused",
			mutate: chatRetention(3651),
			want:   "should be less than or equal to 3650",
		},
		{
			name:   "a message horizon below 0 is refused",
			mutate: chatRetention(-1),
			want:   msgBelowZero,
		},
		{
			name: "a typing status the engine does not have is refused",
			mutate: func(c *v1.Company) {
				c.Spec.Chat = v1.ChatSettings{
					Backend: v1.ChatChatlet,
					Chatlet: v1.ChatletSettings{TypingStatus: "Sometimes"},
				}
			},
			want: "Unsupported value: \"Sometimes\"",
		},
		{
			name:   "a chat backend the engine does not have is refused",
			mutate: func(c *v1.Company) { c.Spec.Chat = v1.ChatSettings{Backend: "Slack"} },
			want:   "Unsupported value: \"Slack\"",
		},
		{
			// The second reference names the same provider: kind defaults
			// to LLMProvider before the rule runs.
			name: "a provider named twice in the order is refused",
			mutate: func(c *v1.Company) {
				c.Spec.LLM.Order = []v1.LLMProviderReference{
					{Name: providerName},
					{Kind: v1.LLMProviderKindLLMProvider, Name: providerName},
				}
			},
			want: "order must name each provider once",
		},
		{
			name: "a fleet in the order is refused",
			mutate: func(c *v1.Company) {
				c.Spec.LLM.Order = []v1.LLMProviderReference{{Kind: v1.LLMProviderKindFleet, Name: v1.DefaultLLMFleet}}
			},
			want: "order names providers only",
		},
		{
			name: "fleets with members, default-fleet among them, and one with none are accepted",
			mutate: func(c *v1.Company) {
				c.Spec.LLM.Fleets = []v1.LLMFleet{
					{
						Name: fleetOpus, DisplayName: "Claude Opus", Strategy: v1.LLMFleetSequential,
						Members: []v1.LLMProviderReference{{Name: providerName}, {Kind: v1.LLMProviderKindPlatform, Name: providerName}},
					},
					{Name: v1.DefaultLLMFleet, Members: []v1.LLMProviderReference{{Name: providerName}}},
					{Name: "spare", ThresholdPoints: 50},
				}
				c.Spec.Assistant.Model = v1.LLMProviderReference{Kind: v1.LLMProviderKindFleet, Name: fleetOpus}
			},
		},
		{
			name:   "a fleet name that is not a DNS label is refused",
			mutate: fleets(v1.LLMFleet{Name: "Claude_Opus"}),
			want:   "spec.llm.fleets[0].name: Invalid value",
		},
		{
			name:   "a fleet name of 64 characters is refused",
			mutate: fleets(v1.LLMFleet{Name: strings.Repeat("f", 64)}),
			want:   "may not be more than 63 bytes",
		},
		{
			name:   "two fleets of one name are refused",
			mutate: fleets(v1.LLMFleet{Name: fleetName}, v1.LLMFleet{Name: fleetName}),
			want:   msgDuplicate,
		},
		{
			name:   "two fleets whose display names differ only in case are refused",
			mutate: fleets(v1.LLMFleet{Name: fleetName, DisplayName: "Opus"}, v1.LLMFleet{Name: "opus-2", DisplayName: "OPUS"}),
			want:   "each fleet needs its own displayName",
		},
		{
			// A display name unset reads as the name.
			name:   "a display name that is another fleet's name is refused",
			mutate: fleets(v1.LLMFleet{Name: fleetName}, v1.LLMFleet{Name: "opus-2", DisplayName: fleetName}),
			want:   "each fleet needs its own displayName",
		},
		{
			name:   "a display name of 61 characters is refused",
			mutate: fleets(v1.LLMFleet{Name: fleetName, DisplayName: strings.Repeat("o", 61)}),
			want:   "may not be more than 60 bytes",
		},
		{
			name:   "a blank display name is refused",
			mutate: fleets(v1.LLMFleet{Name: fleetName, DisplayName: whiteSpace}),
			want:   "displayName must not be blank",
		},
		{
			name:   "renaming default-fleet is refused",
			mutate: fleets(v1.LLMFleet{Name: v1.DefaultLLMFleet, DisplayName: "Everyone"}),
			want:   "default-fleet cannot be renamed",
		},
		{
			name:   "a strategy the engine does not have is refused",
			mutate: fleets(v1.LLMFleet{Name: fleetName, Strategy: "RoundRobin"}),
			want:   "Unsupported value: \"RoundRobin\"",
		},
		{
			name:   "a threshold of 51 points is refused",
			mutate: fleets(v1.LLMFleet{Name: fleetName, ThresholdPoints: 51}),
			want:   "should be less than or equal to 50",
		},
		{
			name:   "a negative threshold is refused",
			mutate: fleets(v1.LLMFleet{Name: fleetName, ThresholdPoints: -1}),
			want:   msgBelowOne,
		},
		{
			name: "a member listed twice is refused",
			mutate: fleets(v1.LLMFleet{Name: fleetName, Members: []v1.LLMProviderReference{
				{Name: providerName}, {Kind: v1.LLMProviderKindLLMProvider, Name: providerName},
			}}),
			want: "a provider may be a member of a fleet only once",
		},
		{
			name: "a fleet as a member is refused",
			mutate: fleets(v1.LLMFleet{Name: fleetName, Members: []v1.LLMProviderReference{
				{Kind: v1.LLMProviderKindFleet, Name: v1.DefaultLLMFleet},
			}}),
			want: "a fleet cannot be a member of one",
		},
		{
			name: "OpenAICompatible embeddings without a key are accepted",
			mutate: func(c *v1.Company) {
				c.Spec.Embeddings = v1.EmbeddingSettings{
					Type: v1.EmbeddingProviderOpenAICompatible, Model: "nomic-embed-text", BaseURL: "http://ollama:11434/v1",
				}
			},
		},
		{
			// Crewlet trims the embedding model and refuses an empty one,
			// white space as Go's strings.TrimSpace reads it.
			name: "an embeddings model of white space alone is refused",
			mutate: func(c *v1.Company) {
				c.Spec.Embeddings = v1.EmbeddingSettings{Model: whiteSpace, APIKeySecretRef: secretKey("openai", apiKeyKey)}
			},
			want: msgBlankEmbeddingModel,
		},
		{
			name: "an embeddings model of Unicode white space alone is refused",
			mutate: func(c *v1.Company) {
				c.Spec.Embeddings = v1.EmbeddingSettings{
					Type: v1.EmbeddingProviderOpenAICompatible, Model: "\u3000\u00a0", BaseURL: "http://ollama:11434/v1",
				}
			},
			want: msgBlankEmbeddingModel,
		},
		{
			// A format character is not white space to Go, so the engine
			// takes it as a model like any other.
			name: "an embeddings model Go does not count as white space is accepted",
			mutate: func(c *v1.Company) {
				c.Spec.Embeddings = v1.EmbeddingSettings{Model: "\u200b", APIKeySecretRef: secretKey("openai", apiKeyKey)}
			},
		},
		{
			name:   "OpenAI embeddings without a key are refused",
			mutate: func(c *v1.Company) { c.Spec.Embeddings = v1.EmbeddingSettings{Model: "text-embedding-3-small"} },
			want:   "apiKeySecretRef is required for type OpenAI",
		},
		{
			name:   "vectors without embeddings are refused",
			mutate: func(c *v1.Company) { c.Spec.Knowledge.Vectors = new(true) },
			want:   "knowledge.vectors needs spec.embeddings",
		},
		{
			name:   "vectors turned off without embeddings are accepted",
			mutate: func(c *v1.Company) { c.Spec.Knowledge.Vectors = new(false) },
		},
		{
			name:   "a scope that is not a container key is refused",
			mutate: func(c *v1.Company) { c.Spec.Knowledge.Scope = []string{"docs"} },
			want:   msgContainerKey,
		},
		{
			name:   "a container key of 11 characters is refused",
			mutate: func(c *v1.Company) { c.Spec.Knowledge.RootSpace = "ABCDEFGHIJK" },
			want:   "spec.knowledge.rootSpace",
		},
		{
			name:   "a one-letter rootSpace is refused",
			mutate: func(c *v1.Company) { c.Spec.Knowledge.RootSpace = "H" },
			want:   "spec.knowledge.rootSpace",
		},
		{
			name:   "a skillsContainer that is a container key is accepted",
			mutate: func(c *v1.Company) { c.Spec.Knowledge.SkillsContainer = new("TOOLS") },
		},
		{
			name:   "a skillsContainer that is not a container key is refused",
			mutate: func(c *v1.Company) { c.Spec.Knowledge.SkillsContainer = new("tools") },
			want:   "skillsContainer must be empty or a container key",
		},
		{
			name: "OpenAICompatible embeddings without baseURL are refused",
			mutate: func(c *v1.Company) {
				c.Spec.Embeddings = v1.EmbeddingSettings{
					Type: v1.EmbeddingProviderOpenAICompatible, Model: "nomic-embed-text", Dimensions: 768,
				}
			},
			want: msgBaseURLRequired,
		},
		{
			name: "an embeddings baseURL that is not a URL is refused",
			mutate: func(c *v1.Company) {
				c.Spec.Embeddings = v1.EmbeddingSettings{
					Type: v1.EmbeddingProviderOpenAICompatible, Model: "m", BaseURL: "embeddings.local",
				}
			},
			want: msgBaseURLShape,
		},
		{
			name:   "an http publicBaseURL is refused",
			mutate: func(c *v1.Company) { c.Spec.Exposure.PublicBaseURL = "http://hooks.nimbus.example" },
			want:   msgPublicBaseURL,
		},
		{
			name:   "a relative publicBaseURL is refused",
			mutate: func(c *v1.Company) { c.Spec.Exposure.PublicBaseURL = "/webhooks" },
			want:   msgPublicBaseURL,
		},
		{
			// Crewlet reads the scheme as written and refuses HTTPS://, so
			// the API does too, rather than crash-loop the data pod.
			name:   "a publicBaseURL with an upper-case scheme is refused",
			mutate: func(c *v1.Company) { c.Spec.Exposure.PublicBaseURL = "HTTPS://hooks.nimbus.example" },
			want:   msgPublicBaseURL,
		},
		{
			// An internal network's dashboard may be plain HTTP; Crewlet
			// takes either scheme.
			name:   "an http dashboardBaseURL is accepted",
			mutate: func(c *v1.Company) { c.Spec.Exposure.DashboardBaseURL = "http://crewlet.nimbus.internal:8080/" },
		},
		{
			name:   "a dashboardBaseURL without a scheme is refused",
			mutate: func(c *v1.Company) { c.Spec.Exposure.DashboardBaseURL = "crewlet.nimbus.example" },
			want:   msgDashboardBaseURL,
		},
		{
			name:   "a dashboardBaseURL of another scheme is refused",
			mutate: func(c *v1.Company) { c.Spec.Exposure.DashboardBaseURL = "ftp://crewlet.nimbus.example" },
			want:   msgDashboardBaseURL,
		},
		{
			name:   "a dashboardBaseURL with an upper-case scheme is refused",
			mutate: func(c *v1.Company) { c.Spec.Exposure.DashboardBaseURL = "Https://crewlet.nimbus.example" },
			want:   msgDashboardBaseURL,
		},
		{
			// A path is a base a path-routing proxy serves the engine
			// under, which Crewlet takes.
			name:   "a dashboardBaseURL with a path is accepted",
			mutate: func(c *v1.Company) { c.Spec.Exposure.DashboardBaseURL = "https://crewlet.nimbus.example/nimbus/" },
		},
		{
			name: "a dashboardBaseURL with a query is refused",
			mutate: func(c *v1.Company) {
				c.Spec.Exposure.DashboardBaseURL = "https://crewlet.nimbus.example/?tenant=nimbus"
			},
			want: msgDashboardBaseURLQuery,
		},
		{
			name:   "a dashboardBaseURL with a fragment is refused",
			mutate: func(c *v1.Company) { c.Spec.Exposure.DashboardBaseURL = "https://crewlet.nimbus.example/#/worklet" },
			want:   msgDashboardBaseURLQuery,
		},
		// Crewlet refuses to start on a browser's address whose host a
		// browser rewrites before it sends it, and on any port outside 1 to
		// 65535, so the API refuses each; their neighbours it takes.
		{
			name:   "a dashboardBaseURL on port 0 is refused",
			mutate: dashboard("http://crewlet.nimbus.internal:0"),
			want:   msgDashboardBaseURLPort,
		},
		{
			name:   "a dashboardBaseURL on port 65536 is refused",
			mutate: dashboard("http://crewlet.nimbus.internal:65536"),
			want:   msgDashboardBaseURLPort,
		},
		{
			// A port no int holds is refused by the rule's message, not by
			// an evaluation error.
			name:   "a dashboardBaseURL on a port of fifty digits is refused",
			mutate: dashboard("http://crewlet.nimbus.internal:" + strings.Repeat("9", 50)),
			want:   msgDashboardBaseURLPort,
		},
		// One port beyond 65535 for each branch of the rule's pattern, and
		// leading zeros before one and before the largest that is not.
		{
			name:   "a dashboardBaseURL on port 65540 is refused",
			mutate: dashboard("http://crewlet.nimbus.internal:65540"),
			want:   msgDashboardBaseURLPort,
		},
		{
			name:   "a dashboardBaseURL on port 65600 is refused",
			mutate: dashboard("http://crewlet.nimbus.internal:65600"),
			want:   msgDashboardBaseURLPort,
		},
		{
			name:   "a dashboardBaseURL on port 66000 is refused",
			mutate: dashboard("http://crewlet.nimbus.internal:66000"),
			want:   msgDashboardBaseURLPort,
		},
		{
			name:   "a dashboardBaseURL on port 70000 is refused",
			mutate: dashboard("http://crewlet.nimbus.internal:70000"),
			want:   msgDashboardBaseURLPort,
		},
		{
			name:   "a dashboardBaseURL on port 065536 is refused",
			mutate: dashboard("http://crewlet.nimbus.internal:065536"),
			want:   msgDashboardBaseURLPort,
		},
		{name: "a dashboardBaseURL on port 65535 is accepted", mutate: dashboard("http://crewlet.nimbus.internal:65535")},
		{name: "a dashboardBaseURL on port 065535 is accepted", mutate: dashboard("http://crewlet.nimbus.internal:065535")},
		{
			name:   "a dashboardBaseURL on a port with leading zeros is accepted",
			mutate: dashboard("http://crewlet.nimbus.internal:08080"),
		},
		// A second ':' or a bracket outside an IPv6 address: refused by
		// Crewlet's URL parser, and by the API server's only as its Go
		// net/url was built and is run (run with GODEBUG
		// urlstrictcolons=0 it takes a second ':'), so the rule states the
		// host's shape itself.
		{
			name:   "a dashboardBaseURL with two ports is refused",
			mutate: dashboard("http://crewlet.nimbus.internal:80:80"),
			want:   msgDashboardBaseURLHost,
		},
		{
			name:   "a dashboardBaseURL of an IPv6 address without brackets is refused",
			mutate: dashboard("http://::1:8080"),
			want:   msgDashboardBaseURLHost,
		},
		{
			name:   "a dashboardBaseURL whose IPv6 address does not start the host is refused",
			mutate: dashboard("http://x[::1]:8080"),
			want:   msgDashboardBaseURLHost,
		},
		{
			name:   "a dashboardBaseURL of an IPv4 address in brackets is refused",
			mutate: dashboard("http://[1.2.3.4]"),
			want:   msgDashboardBaseURLHost,
		},
		{
			name:   "a dashboardBaseURL of an IPv6 address with a group of five digits is refused",
			mutate: dashboard("http://[12345::1]:8080"),
			want:   msgDashboardBaseURLHost,
		},
		{
			name:   "a dashboardBaseURL of an IPv6 address with two :: is refused",
			mutate: dashboard("http://[1::2::3]"),
			want:   msgDashboardBaseURLHost,
		},
		{
			name:   "a dashboardBaseURL of an IPv4-mapped IPv6 address is accepted",
			mutate: dashboard("http://[::ffff:10.0.0.1]:8080"),
		},
		{
			name:   "a dashboardBaseURL of a full IPv6 address is accepted",
			mutate: dashboard("https://[2001:db8:0:0:0:0:0:1]"),
		},
		{
			name:   "a dashboardBaseURL whose host is outside ASCII is refused",
			mutate: dashboard("https://bücher.example"),
			want:   msgDashboardBaseURLASCII,
		},
		{name: "a dashboardBaseURL whose host is punycode is accepted", mutate: dashboard("https://xn--bcher-kva.example")},
		{
			name:   "a dashboardBaseURL whose host is percent-encoded is refused",
			mutate: dashboard("https://b%C3%BCcher.example"),
			want:   msgDashboardBaseURLPercent,
		},
		{
			name:   "a dashboardBaseURL with an IPv6 zone is refused",
			mutate: dashboard("http://[fe80::1%25eth0]:8080"),
			want:   msgDashboardBaseURLPercent,
		},
		{name: "a dashboardBaseURL of an IPv6 address is accepted", mutate: dashboard("http://[::1]:8080")},
		{name: "a dashboardBaseURL on localhost is accepted", mutate: dashboard("http://localhost:8080")},
		{name: "a dashboardBaseURL of four decimal octets is accepted", mutate: dashboard("http://127.0.0.1:8080")},
		// An octet of each branch of the rule's pattern: one and two
		// digits, 100 to 199, 200 to 249 and 250 to 255.
		{name: "a dashboardBaseURL of octets of one and two digits is accepted", mutate: dashboard("http://10.20.3.40:8080")},
		{name: "a dashboardBaseURL of octets of 100 to 249 is accepted", mutate: dashboard("http://199.200.249.100")},
		{name: "a dashboardBaseURL of octets of 250 to 255 is accepted", mutate: dashboard("http://255.250.255.251")},
		{
			name:   "a dashboardBaseURL of an octet of 256 is refused",
			mutate: dashboard("http://10.0.0.256"),
			want:   msgDashboardBaseURLNumber,
		},
		{
			name:   "a dashboardBaseURL of an IPv4 short form is refused",
			mutate: dashboard("http://127.1:8080"),
			want:   msgDashboardBaseURLNumber,
		},
		{
			name:   "a dashboardBaseURL of an IPv4 address as one number is refused",
			mutate: dashboard("http://2130706433"),
			want:   msgDashboardBaseURLNumber,
		},
		{
			name:   "a dashboardBaseURL of a hexadecimal IPv4 address is refused",
			mutate: dashboard("http://0x7f.0.0.1"),
			want:   msgDashboardBaseURLNumber,
		},
		{
			// A browser reads a leading zero as octal.
			name:   "a dashboardBaseURL of an IPv4 address with a leading zero is refused",
			mutate: dashboard("http://192.168.010.1"),
			want:   msgDashboardBaseURLNumber,
		},
		{
			name:   "a dashboardBaseURL of an IPv4 address with a trailing dot is refused",
			mutate: dashboard("http://1.2.3.4./"),
			want:   msgDashboardBaseURLNumber,
		},
		{
			name:   "a dashboardBaseURL whose host name ends in a number is refused",
			mutate: dashboard("https://crewlet.nimbus.123"),
			want:   msgDashboardBaseURLNumber,
		},
		{
			name:   "a dashboardBaseURL whose host name ends in a hexadecimal number is refused",
			mutate: dashboard("https://crewlet.nimbus.0x1F:8443"),
			want:   msgDashboardBaseURLNumber,
		},
		{
			name:   "a dashboardBaseURL whose last label holds a letter is accepted",
			mutate: dashboard("https://crewlet.nimbus.1x"),
		},
		{
			name:   "a publicBaseURL on port 0 is refused",
			mutate: public("https://hooks.nimbus.example:0"),
			want:   msgPublicBaseURLPort,
		},
		{
			name:   "a publicBaseURL on port 99999 is refused",
			mutate: public("https://hooks.nimbus.example:99999/hooks"),
			want:   msgPublicBaseURLPort,
		},
		{name: "a publicBaseURL on port 8443 is accepted", mutate: public("https://hooks.nimbus.example:8443")},
		{
			name:   "a publicBaseURL with two ports is refused",
			mutate: public("https://hooks.nimbus.example:443:443"),
			want:   msgPublicBaseURLHost,
		},
		{
			name:   "a publicBaseURL of an IPv6 address without brackets is refused",
			mutate: public("https://2001:db8::1:8443"),
			want:   msgPublicBaseURLHost,
		},
		{
			name:   "a publicBaseURL with an empty IPv6 zone is refused",
			mutate: public("https://[fe80::1%25]:8443"),
			want:   msgPublicBaseURLHost,
		},
		// The public address is no browser's, and Crewlet takes each of
		// these as api.public.external_url (TestAddressShapesFollowTheEngine
		// holds the API to it at many more).
		{name: "a publicBaseURL with an IPv6 zone is accepted", mutate: public("https://[fe80::1%25eth0]:8443")},
		{name: "a publicBaseURL whose host name ends in a number is accepted", mutate: public("https://hooks.nimbus.123")},
		{name: "a publicBaseURL of an IPv4 short form is accepted", mutate: public("https://127.1")},
		{name: "a publicBaseURL of an IPv4 address is accepted", mutate: public("https://192.0.2.10:8443")},
		{name: "a publicBaseURL of an IPv6 address is accepted", mutate: public("https://[2001:db8::1]:8443")},
		{name: "a publicBaseURL whose last label holds a letter is accepted", mutate: public("https://hooks.nimbus.1x")},
		{name: "a publicBaseURL with a ']' in its path is accepted", mutate: public("https://hooks.nimbus.example/a]b")},
		{
			name:   "a publicBaseURL with a path is accepted",
			mutate: func(c *v1.Company) { c.Spec.Exposure.PublicBaseURL = "https://relay.nimbus.example/nimbus/" },
		},
		{
			name:   "a publicBaseURL with a query is refused",
			mutate: func(c *v1.Company) { c.Spec.Exposure.PublicBaseURL = "https://relay.nimbus.example/?tenant=nimbus" },
			want:   msgPublicBaseURLQuery,
		},
		{
			name:   "a publicBaseURL with a fragment is refused",
			mutate: func(c *v1.Company) { c.Spec.Exposure.PublicBaseURL = "https://relay.nimbus.example/hooks#nimbus" },
			want:   msgPublicBaseURLQuery,
		},
		{name: "an env var from a Secret is accepted", mutate: env(v1.EnvVar{Name: platformURLVar, ValueFrom: platformURL})},
		{name: "an empty env value is accepted", mutate: env(v1.EnvVar{Name: "EMPTY", Value: new("")})},
		{
			name:   "an env var with both value and valueFrom is refused",
			mutate: env(v1.EnvVar{Name: platformURLVar, Value: new("x"), ValueFrom: platformURL}),
			want:   msgEnvExactlyOne,
		},
		{
			name:   "an env var with neither value nor valueFrom is refused",
			mutate: env(v1.EnvVar{Name: platformURLVar}),
			want:   msgEnvExactlyOne,
		},
		{
			name:   "a CREWLET_ variable is refused",
			mutate: env(v1.EnvVar{Name: "CREWLET_NODE_ID", Value: new("x")}),
			want:   msgEnvReserved,
		},
		{
			name:   "an OTEL_ variable is refused",
			mutate: env(v1.EnvVar{Name: "OTEL_EXPORTER_OTLP_ENDPOINT", Value: new("x")}),
			want:   msgEnvReserved,
		},
		{
			name:   "ANTHROPIC_API_KEY is refused",
			mutate: env(v1.EnvVar{Name: "ANTHROPIC_API_KEY", ValueFrom: platformURL}),
			want:   msgProviderKeyEnv,
		},
		{
			name:   "OPENAI_API_KEY is refused",
			mutate: env(v1.EnvVar{Name: "OPENAI_API_KEY", Value: new("sk-literal")}),
			want:   msgProviderKeyEnv,
		},
	})
}

// TestCompanyFounder covers spec.founder: a seat handle as Crewlet takes one,
// and the Secret that holds the invitation, both required.
func TestCompanyFounder(t *testing.T) {
	founder := func(seat, secret string) func(*v1.Company) {
		return func(c *v1.Company) {
			c.Spec.Founder = v1.FounderSeed{Seat: seat, InvitationSecretRef: v1.SecretReference{Name: secret}}
		}
	}
	runCreateCases(t, company, []createCase[*v1.Company]{
		{name: "a seat and its invitation's Secret are accepted", mutate: founder("founder", "acme-founder")},
		{
			name:   "a seat handle with capitals is refused",
			mutate: founder("Founder", "acme-founder"),
			want:   "spec.founder.seat in body should match",
		},
		{
			name:   "a seat handle longer than 63 characters is refused",
			mutate: founder(strings.Repeat("a", 64), "acme-founder"),
			want:   "spec.founder.seat: Too long",
		},
		{
			name:   "a seed without a seat is refused",
			mutate: founder("", "acme-founder"),
			want:   "spec.founder.seat: Required value",
		},
		{
			name:   "a seed without its invitation's Secret is refused",
			mutate: founder("founder", ""),
			want:   "spec.founder.invitationSecretRef: Required value",
		},
	})
}

// TestCompanySeatPoolDefaults: a pool that says nothing else is a Shared
// pool of one pod.
func TestCompanySeatPoolDefaults(t *testing.T) {
	c := company(newNamespace(t), companyName)
	c.Spec.Topology.SeatPools = []v1.SeatPool{{Name: poolName}}
	if err := k8sClient.Create(ctx, c); err != nil {
		t.Fatal(err)
	}
	got := &v1.Company{}
	if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(c), got); err != nil {
		t.Fatal(err)
	}
	pool := got.Spec.Topology.SeatPools[0]
	if pool.Mode != v1.SeatPoolShared || pool.Replicas == nil || *pool.Replicas != 1 {
		t.Errorf("a pool that sets nothing defaulted to mode %q, replicas %v; want Shared and 1", pool.Mode, pool.Replicas)
	}
}

func TestCompanyTopology(t *testing.T) {
	pool := func(name string, mode v1.SeatPoolMode, replicas int32) v1.SeatPool {
		return v1.SeatPool{Name: name, Mode: mode, Replicas: new(replicas)}
	}
	topology := func(defaultPool string, pools ...v1.SeatPool) func(*v1.Company) {
		return func(c *v1.Company) {
			c.Spec.Topology.DefaultSeatPool = defaultPool
			c.Spec.Topology.SeatPools = pools
		}
	}
	runCreateCases(t, company, []createCase[*v1.Company]{
		{
			name: "every kind of pool, with a Shared default, is accepted",
			mutate: func(c *v1.Company) {
				c.Spec.Topology.DefaultSeatPool = poolName
				c.Spec.Topology.SeatPools = []v1.SeatPool{
					{
						Name: poolName, Mode: v1.SeatPoolShared, Replicas: new(int32(3)), MaxConcurrentTurns: 4,
						TerminationGracePeriodSeconds: 600,
					},
					pool("isolated", v1.SeatPoolPerSeat, 2),
					pool("parked", v1.SeatPoolShared, 0),
				}
			},
		},
		{name: "the data pool as the default with no pools is accepted", mutate: topology(v1.DataPool)},
		{
			name:   "a pool named data is refused",
			mutate: topology(v1.DataPool, pool(v1.DataPool, v1.SeatPoolShared, 1)),
			want:   msgDataPoolName,
		},
		{
			name:   "a pool name that is not a DNS label is refused",
			mutate: topology(v1.DataPool, pool("General", v1.SeatPoolShared, 1)),
			want:   msgPoolName,
		},
		{
			name:   "a pool name of 21 characters is refused",
			mutate: topology(v1.DataPool, pool(strings.Repeat("p", 21), v1.SeatPoolShared, 1)),
			want:   "may not be more than 20 bytes",
		},
		{
			name:   "two pools of one name are refused",
			mutate: topology(v1.DataPool, pool(poolName, v1.SeatPoolShared, 1), pool(poolName, v1.SeatPoolPerSeat, 1)),
			want:   msgDuplicate,
		},
		{
			name: "nine pools are refused",
			mutate: func(c *v1.Company) {
				for i := range 9 {
					c.Spec.Topology.SeatPools = append(c.Spec.Topology.SeatPools, pool(fmt.Sprintf("p%d", i), v1.SeatPoolShared, 1))
				}
			},
			want: "Too many: 9: must have at most 8 items",
		},
		{
			name:   "a Shared pool of 101 pods is refused",
			mutate: topology(v1.DataPool, pool(poolName, v1.SeatPoolShared, 101)),
			want:   "should be less than or equal to 100",
		},
		{
			name:   "a PerSeat pool of 3 pods per seat is refused",
			mutate: topology(v1.DataPool, pool("isolated", v1.SeatPoolPerSeat, 3)),
			want:   msgPerSeatReplicas,
		},
		{
			name:   "a PerSeat pool of no pods per seat is refused",
			mutate: topology(v1.DataPool, pool("isolated", v1.SeatPoolPerSeat, 0)),
			want:   msgPerSeatReplicas,
		},
		{
			name:   "a default naming no pool is refused",
			mutate: topology(poolName, pool("other", v1.SeatPoolShared, 1)),
			want:   msgDefaultSeatPool,
		},
		{
			name:   "a default naming a pool with no pools at all is refused",
			mutate: topology(poolName),
			want:   msgDefaultSeatPool,
		},
		{
			name:   "a default naming a PerSeat pool is refused",
			mutate: topology("isolated", pool("isolated", v1.SeatPoolPerSeat, 1)),
			want:   msgDefaultSeatPool,
		},
	})
}

// TestCompanyAssistantValidation covers the Ask Crewlet block: a model on an
// LLMProvider or a platform provider is accepted, beside each person's token
// ceilings or without them, and a model naming no provider is refused. Whether
// the provider may serve Ask Crewlet turns on its own spec, which the engine
// judges in the dry run. The company's instructions take the engine's lengths
// and formats alone, and a text of at most 1000 characters, counted as
// characters rather than bytes, as the engine counts them.
func TestCompanyAssistantValidation(t *testing.T) {
	assistant := func(edit func(*v1.CompanyAssistant)) func(*v1.Company) {
		return func(c *v1.Company) {
			a := v1.CompanyAssistant{Model: v1.LLMProviderReference{Name: providerName}}
			if edit != nil {
				edit(&a)
			}
			c.Spec.Assistant = a
		}
	}
	runCreateCases(t, company, []createCase[*v1.Company]{
		{name: "a model is accepted", mutate: assistant(nil)},
		{
			name: "a model on a platform provider is accepted",
			mutate: assistant(func(a *v1.CompanyAssistant) {
				a.Model.Kind = v1.LLMProviderKindPlatform
			}),
		},
		{
			name: "each person's token ceilings beside the model are accepted",
			mutate: assistant(func(a *v1.CompanyAssistant) {
				a.TokenBudget = v1.TokenBudget{Day: 200000}
			}),
		},
		{
			name: "token ceilings with no model, Ask Crewlet off, are accepted",
			mutate: assistant(func(a *v1.CompanyAssistant) {
				a.Model = v1.LLMProviderReference{}
				a.TokenBudget = v1.TokenBudget{Day: 200000}
			}),
		},
		{
			name: "a model naming no provider is refused",
			mutate: assistant(func(a *v1.CompanyAssistant) {
				a.Model = v1.LLMProviderReference{Kind: v1.LLMProviderKindLLMProvider}
			}),
			want: "spec.assistant.model.name",
		},
		{
			name: "the company's instructions are accepted",
			mutate: assistant(func(a *v1.CompanyAssistant) {
				a.Instructions = v1.AssistantInstructions{Length: v1.AnswerLengthBrief, Format: v1.AnswerFormatTLDR,
					Text: "Use British spelling."}
			}),
		},
		{
			name: "instructions with no model, Ask Crewlet off, are accepted",
			mutate: assistant(func(a *v1.CompanyAssistant) {
				a.Model = v1.LLMProviderReference{}
				a.Instructions = v1.AssistantInstructions{Length: v1.AnswerLengthDetailed}
			}),
		},
		{
			name: "the other lengths and formats are accepted",
			mutate: assistant(func(a *v1.CompanyAssistant) {
				a.Instructions = v1.AssistantInstructions{Length: v1.AnswerLengthBalanced, Format: v1.AnswerFormatLead}
			}),
		},
		{
			name: "a lists format is accepted",
			mutate: assistant(func(a *v1.CompanyAssistant) {
				a.Instructions = v1.AssistantInstructions{Format: v1.AnswerFormatLists}
			}),
		},
		{
			name: "a length the engine does not offer is refused",
			mutate: assistant(func(a *v1.CompanyAssistant) {
				a.Instructions = v1.AssistantInstructions{Length: "Terse"}
			}),
			want: `spec.assistant.instructions.length: Unsupported value: "Terse"`,
		},
		{
			name: "a format in the engine's own spelling is refused",
			mutate: assistant(func(a *v1.CompanyAssistant) {
				a.Instructions = v1.AssistantInstructions{Format: "tldr"}
			}),
			want: `spec.assistant.instructions.format: Unsupported value: "tldr"`,
		},
		{
			name: "a text of 1000 two-byte characters is accepted",
			mutate: assistant(func(a *v1.CompanyAssistant) {
				a.Instructions = v1.AssistantInstructions{Text: strings.Repeat("é", 1000)}
			}),
		},
		{
			name: "a text of 1001 characters is refused",
			mutate: assistant(func(a *v1.CompanyAssistant) {
				a.Instructions = v1.AssistantInstructions{Text: strings.Repeat("é", 1001)}
			}),
			want: "spec.assistant.instructions.text: Too long",
		},
	})

	// AN INSTRUCTIONS BLOCK SETTING NOTHING is refused rather than read as
	// none. A typed client never sends one, so it is written as a manifest
	// would write it.
	empty := &unstructured.Unstructured{Object: map[string]any{
		"spec": map[string]any{"companyName": "Helm", "assistant": map[string]any{"instructions": map[string]any{}}},
	}}
	empty.SetAPIVersion(v1.GroupVersion.String())
	empty.SetKind(kindCompany)
	empty.SetNamespace(newNamespace(t))
	empty.SetName("empty-instructions")
	expect(t, k8sClient.Create(ctx, empty), "spec.assistant.instructions")
}

// TestCompanyMCPRegistryValidation holds spec.mcpRegistry.url to what Crewlet
// admits as mcp_registry.url: an absolute https address, a private host
// included, with nothing in it but a path.
func TestCompanyMCPRegistryValidation(t *testing.T) {
	registry := func(url string) func(*v1.Company) {
		return func(c *v1.Company) { c.Spec.MCPRegistry = v1.CompanyMCPRegistry{URL: url} }
	}
	runCreateCases(t, company, []createCase[*v1.Company]{
		{name: "the official registry is accepted", mutate: registry("https://registry.modelcontextprotocol.io")},
		{name: "a mirror under a path on a private host is accepted",
			mutate: registry("https://10.0.0.7:8443/mcp/registry/")},
		{name: "plain http is refused", mutate: registry("http://registry.example.com"),
			want: "url must be an absolute https URL"},
		{name: "an address with no scheme is refused", mutate: registry("registry.example.com"),
			want: "url must be an absolute https URL"},
		{name: "a user name and password are refused", mutate: registry("https://reader:secret@registry.example.com"),
			want: "url may not hold a user name or password"},
		{name: "a query is refused", mutate: registry("https://registry.example.com/?token=secret"),
			want: "url may not hold a query or a fragment"},
		{name: "a fragment is refused", mutate: registry("https://registry.example.com/#v0.1"),
			want: "url may not hold a query or a fragment"},
		{name: "a reference is refused", mutate: registry("https://${REGISTRY_HOST}/"),
			want: "url may not hold a ${NAME} reference"},
	})

	// A BLOCK NAMING NO REGISTRY is refused rather than read as none. A
	// typed client never sends one (the empty struct is omitted), so it is
	// written as a manifest would write it.
	empty := &unstructured.Unstructured{Object: map[string]any{
		"spec": map[string]any{"companyName": "Nimbus", "mcpRegistry": map[string]any{}},
	}}
	empty.SetAPIVersion(v1.GroupVersion.String())
	empty.SetKind(kindCompany)
	empty.SetNamespace(newNamespace(t))
	empty.SetName("empty-registry")
	expect(t, k8sClient.Create(ctx, empty), "spec.mcpRegistry")
}

// TestCompanyEngineConfigReservedKeys checks that engineConfig cannot set a
// block another field or object owns. Those blocks are the only ones that hold
// credentials, so the API server refusing them is what keeps a literal
// credential from ever being stored in a Company.
func TestCompanyEngineConfigReservedKeys(t *testing.T) {
	reserved := []string{
		"name", "mission", "vision", "policies", "timezone", "tracker", "knowledge", "inbox", "diagnostics", "chat",
		"token_budget", "assistant", "providers", "integrations", "mcp_registry", "mcp_servers", "roles",
		"units",
	}
	const (
		msgReservedKey = "engineConfig may not set name, mission"
		msgGitlet      = "engineConfig may not set code: Gitlet, the engine's own git host, is not offered in v1alpha1"
	)
	cases := make([]createCase[*v1.Company], 0, len(reserved)+6)
	cases = append(cases, createCase[*v1.Company]{
		name: "an unreserved key is accepted", mutate: engineConfig("scheduling", `{"enabled":false}`),
	})
	for _, key := range reserved {
		cases = append(cases, createCase[*v1.Company]{
			name:   "the key " + key + " is refused",
			mutate: engineConfig(key, `{"llm":{"a":{"auth":{"api_key":"sk-literal"}}}}`),
			want:   msgReservedKey,
		})
	}
	twice := append(engineConfigOf("scheduling"), engineConfigOf("scheduling")...)
	cases = append(cases,
		createCase[*v1.Company]{
			name:   "a scalar under a reserved key is refused too",
			mutate: engineConfig("name", `"Nimbus"`),
			want:   msgReservedKey,
		},
		createCase[*v1.Company]{
			name:   "a key twice is refused",
			mutate: func(c *v1.Company) { c.Spec.EngineConfig = twice },
			want:   msgDuplicate,
		},
		createCase[*v1.Company]{
			name:   "a key Crewlet cannot spell is refused",
			mutate: engineConfig("Turn-Engine", `{}`),
			want:   "spec.engineConfig[0].name",
		},
		// No pod the operator runs serves git, so Gitlet is held off
		// until the API offers it, whatever the block holds.
		createCase[*v1.Company]{
			name:   "Gitlet is refused",
			mutate: engineConfig("code", `{"backend":"gitlet","repos":[{"name":"web","owner":{"unit":"engineering"}}]}`),
			want:   msgGitlet,
		},
		createCase[*v1.Company]{
			name: "Gitlet is refused beside a key that is accepted",
			mutate: func(c *v1.Company) {
				c.Spec.EngineConfig = append(engineConfigOf("scheduling"), engineConfigOf("code")...)
			},
			want: msgGitlet,
		},
	)
	runCreateCases(t, company, cases)
}

// chatRetention sets Chatlet's message horizon to days.
// fleetOpus and fleetName are fleet names the cases list and refer to.
const (
	fleetOpus = "claude-opus"
	fleetName = "opus"
)

// fleets sets the Company's fleets to list.
func fleets(list ...v1.LLMFleet) func(*v1.Company) {
	return func(c *v1.Company) { c.Spec.LLM.Fleets = list }
}

func chatRetention(days int32) func(*v1.Company) {
	return func(c *v1.Company) {
		c.Spec.Chat = v1.ChatSettings{Backend: v1.ChatChatlet, Chatlet: v1.ChatletSettings{MessageRetentionDays: &days}}
	}
}

func engineConfigOf(key string) []v1.EngineConfigEntry {
	return []v1.EngineConfigEntry{{Name: key, Value: &v1.EngineConfigValue{Raw: []byte(`{}`)}}}
}

// engineConfig sets engineConfig to the one key given, with the JSON value
// given.
func engineConfig(key, value string) func(*v1.Company) {
	return func(c *v1.Company) {
		c.Spec.EngineConfig = []v1.EngineConfigEntry{{Name: key, Value: &v1.EngineConfigValue{Raw: []byte(value)}}}
	}
}

// TestCompanyEngineConfigRoundTrips checks that a value comes back as it was
// written, whatever its JSON type.
func TestCompanyEngineConfigRoundTrips(t *testing.T) {
	c := company(newNamespace(t), companyName)
	c.Spec.EngineConfig = []v1.EngineConfigEntry{
		{Name: "turn_engine", Value: &v1.EngineConfigValue{Raw: []byte(`{"max_iterations":4}`)}},
		{Name: "notification_rate_limit", Value: &v1.EngineConfigValue{Raw: []byte(`5`)}},
		{Name: "skill_variables", Value: &v1.EngineConfigValue{Raw: []byte(`{"region":"eu"}`)}},
		{Name: "a_list", Value: &v1.EngineConfigValue{Raw: []byte(`["a","b"]`)}},
		{Name: "a_string", Value: &v1.EngineConfigValue{Raw: []byte(`"hourly"`)}},
		{Name: "a_bool", Value: &v1.EngineConfigValue{Raw: []byte(`false`)}},
	}
	if err := k8sClient.Create(ctx, c); err != nil {
		t.Fatal(err)
	}
	got := &v1.Company{}
	if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(c), got); err != nil {
		t.Fatal(err)
	}
	if len(got.Spec.EngineConfig) != len(c.Spec.EngineConfig) {
		t.Fatalf("engineConfig came back with %d entries, want %d: %v",
			len(got.Spec.EngineConfig), len(c.Spec.EngineConfig), got.Spec.EngineConfig)
	}
	for i, want := range c.Spec.EngineConfig {
		e := got.Spec.EngineConfig[i]
		if e.Name != want.Name || !bytes.Equal(e.Value.Raw, want.Value.Raw) {
			t.Errorf("engineConfig[%d] came back as %s: %s, want %s: %s", i, e.Name, e.Value.Raw, want.Name, want.Value.Raw)
		}
	}
}

func TestCompanyImmutability(t *testing.T) {
	const (
		hooksURL                  = "https://hooks.nimbus.example"
		dashboardURL              = "https://nimbus.example"
		msgPublicBaseURLImmutable = "publicBaseURL is immutable once set"
		msgPublicBaseURLKept      = "exposure.publicBaseURL cannot be removed once set"
	)
	runUpdateCases(t, company, []updateCase[*v1.Company]{
		{
			name: "the company's other fields can change",
			mutate: func(c *v1.Company) {
				c.Spec.Mission = "A new mission."
				c.Spec.EngineClassName = "pro"
			},
		},
		{
			name:   "companyName cannot change",
			mutate: func(c *v1.Company) { c.Spec.CompanyName = "Nimbus Labs" },
			want:   "companyName is immutable",
		},
		{
			name:   "topology.data.replicas cannot become 3",
			mutate: func(c *v1.Company) { c.Spec.Topology.Data.Replicas = 3 },
			want:   msgThreeReplicas,
		},

		// Vendors keep every webhook address built on the public address.
		{
			name:   "publicBaseURL can be set where it was unset",
			mutate: func(c *v1.Company) { c.Spec.Exposure.PublicBaseURL = hooksURL },
		},
		{
			name:   "publicBaseURL cannot change",
			before: func(c *v1.Company) { c.Spec.Exposure.PublicBaseURL = hooksURL },
			mutate: func(c *v1.Company) { c.Spec.Exposure.PublicBaseURL = "https://hooks.nimbus-labs.example" },
			want:   msgPublicBaseURLImmutable,
		},
		{
			name:   "publicBaseURL cannot gain a trailing '/'",
			before: func(c *v1.Company) { c.Spec.Exposure.PublicBaseURL = hooksURL },
			mutate: func(c *v1.Company) { c.Spec.Exposure.PublicBaseURL = hooksURL + "/" },
			want:   msgPublicBaseURLImmutable,
		},
		{
			name: "publicBaseURL cannot be removed",
			before: func(c *v1.Company) {
				c.Spec.Exposure.PublicBaseURL = hooksURL
				c.Spec.Exposure.DashboardBaseURL = dashboardURL
			},
			mutate: func(c *v1.Company) { c.Spec.Exposure.PublicBaseURL = "" },
			want:   msgPublicBaseURLKept,
		},
		{
			name:   "exposure cannot be dropped while it holds publicBaseURL",
			before: func(c *v1.Company) { c.Spec.Exposure.PublicBaseURL = hooksURL },
			mutate: func(c *v1.Company) { c.Spec.Exposure = v1.CompanyExposure{} },
			want:   msgPublicBaseURLKept,
		},
		{
			name:   "exposure's other addresses can change beside publicBaseURL",
			before: func(c *v1.Company) { c.Spec.Exposure.PublicBaseURL = hooksURL },
			mutate: func(c *v1.Company) { c.Spec.Exposure.DashboardBaseURL = dashboardURL },
		},
		{
			name:   "exposure without publicBaseURL can still be dropped",
			before: func(c *v1.Company) { c.Spec.Exposure.DashboardBaseURL = dashboardURL },
			mutate: func(c *v1.Company) { c.Spec.Exposure = v1.CompanyExposure{} },
		},
	})
}

// TestSandboxSettingsValidation covers a Company's spec.sandbox, which only
// tunes the boxes its agent seats' executors run in: a block that tunes a box
// is taken, and an empty one, which says nothing, is refused rather than read
// as Crewlet's defaults.
func TestSandboxSettingsValidation(t *testing.T) {
	sandbox := func(sb v1.SandboxSettings) func(*v1.Company) {
		return func(c *v1.Company) { c.Spec.Sandbox = sb }
	}
	runCreateCases(t, company, []createCase[*v1.Company]{
		{name: "no spec.sandbox is accepted", mutate: sandbox(v1.SandboxSettings{})},
		{name: "a host grace is accepted", mutate: sandbox(v1.SandboxSettings{HostGraceSeconds: 900})},
		{
			name:   "a negative host grace is refused",
			mutate: sandbox(v1.SandboxSettings{HostGraceSeconds: -1}),
			want:   "spec.sandbox.hostGraceSeconds in body should be greater than or equal to 1",
		},
		{
			name:   "a pause TTL of 0, which never pauses, is accepted",
			mutate: sandbox(v1.SandboxSettings{DefaultPauseTTLSeconds: new(int32(0))}),
		},
		{
			name:   "a default round cap of any size is accepted",
			mutate: sandbox(v1.SandboxSettings{DefaultMaxTurns: new(int32(math.MaxInt32))}),
		},
		{
			name:   "a negative default round cap is refused",
			mutate: sandbox(v1.SandboxSettings{DefaultMaxTurns: new(int32(-1))}),
			want:   "spec.sandbox.defaultMaxTurns in body should be greater than or equal to 0",
		},
	})

	// A typed client never sends an empty block (the empty struct is
	// omitted), so it is written as a manifest would write it.
	content, err := runtime.DefaultUnstructuredConverter.ToUnstructured(company(newNamespace(t), "empty-sandbox"))
	if err != nil {
		t.Fatal(err)
	}
	empty := &unstructured.Unstructured{Object: content}
	empty.SetGroupVersionKind(v1.GroupVersion.WithKind("Company"))
	if err := unstructured.SetNestedMap(empty.Object, map[string]any{}, "spec", "sandbox"); err != nil {
		t.Fatal(err)
	}
	expect(t, k8sClient.Create(ctx, empty), "spec.sandbox in body should have at least 1 properties")
}

// TestSandboxSetupFileValidation covers the API's rules on a setup file's
// path, on a Company's steps and a Seat's: another account's home, a
// backslash after a leading ~, an absolute path and white space alone are
// refused, the box's own home under
// ~/ is taken, and so is ~ alone, which names the home and which Crewlet
// refuses instead (TestSetupFilePathsFollowTheEngine holds the rules to the
// engine).
func TestSandboxSetupFileValidation(t *testing.T) {
	writing := func(path string) []v1.SandboxSetupStep {
		return []v1.SandboxSetupStep{setupStepWritingFile("registry", path)}
	}
	onCompany := func(path string) func(*v1.Company) {
		return func(c *v1.Company) { c.Spec.Sandbox = v1.SandboxSettings{Setup: writing(path)} }
	}
	runCreateCases(t, company, []createCase[*v1.Company]{
		{name: "a file under another account's home is refused", mutate: onCompany("~root/.npmrc"), want: msgSetupFileTilde},
		{name: "a file under a second ~ is refused", mutate: onCompany("~~/.npmrc"), want: msgSetupFileTilde},
		{name: "a file under ~/ is accepted", mutate: onCompany("~/.npmrc")},
		{name: "a file after ~ and a backslash is refused", mutate: onCompany(`~\.npmrc`), want: msgSetupFileTilde},
		{name: "~ alone is accepted", mutate: onCompany("~")},
		{name: "a relative file is accepted", mutate: onCompany(".npmrc")},
		{name: "an absolute file is refused", mutate: onCompany("/home/user/.npmrc"), want: msgSetupFileAbsolute},
		{name: "the root is refused", mutate: onCompany("/"), want: msgSetupFileAbsolute},
		{name: "a path of white space alone is refused", mutate: onCompany(" \t "), want: msgSetupFileBlank},
		{name: "a path of wide white space alone is refused", mutate: onCompany("\u3000"), want: msgSetupFileBlank},
		{name: "a zero-width space, which is no white space, is accepted", mutate: onCompany("\u200b")},
	})
	runCreateCases(t, seat, []createCase[*v1.Seat]{
		{
			name:   "a seat's file under another account's home is refused",
			mutate: func(s *v1.Seat) { s.Spec.Sandbox = v1.SeatSandbox{Setup: writing("~root/.npmrc")} },
			want:   msgSetupFileTilde,
		},
		{
			name:   "a seat's file of white space alone is refused",
			mutate: func(s *v1.Seat) { s.Spec.Sandbox = v1.SeatSandbox{Setup: writing(" ")} },
			want:   msgSetupFileBlank,
		},
		{
			name:   "a seat's absolute file is refused",
			mutate: func(s *v1.Seat) { s.Spec.Sandbox = v1.SeatSandbox{Setup: writing("/tmp/.npmrc")} },
			want:   msgSetupFileAbsolute,
		},
		{
			name:   "a seat's file under ~/ is accepted",
			mutate: func(s *v1.Seat) { s.Spec.Sandbox = v1.SeatSandbox{Setup: writing("~/.npmrc")} },
		},
	})
}

// TestSandboxSetupStepValidation covers the API's rules on a setup step
// itself, on a Company's steps and a Seat's: a name of white space alone and
// a step that does nothing are refused (TestSetupStepShapesFollowTheEngine
// holds the rules to the engine).
func TestSandboxSetupStepValidation(t *testing.T) {
	onCompany := func(step v1.SandboxSetupStep) func(*v1.Company) {
		return func(c *v1.Company) { c.Spec.Sandbox = v1.SandboxSettings{Setup: []v1.SandboxSetupStep{step}} }
	}
	runCreateCases(t, company, []createCase[*v1.Company]{
		{
			name:   "a step named with white space alone is refused",
			mutate: onCompany(v1.SandboxSetupStep{Name: " \t", Brief: "b"}),
			want:   msgSetupStepName,
		},
		{
			name:   "a step that does nothing is refused",
			mutate: onCompany(v1.SandboxSetupStep{Name: "x"}),
			want:   msgSetupStepEmpty,
		},
		{
			name:   "a step whose lists are empty does nothing and is refused",
			mutate: onCompany(v1.SandboxSetupStep{Name: "x", Commands: []string{}, Files: []v1.SandboxFile{}}),
			want:   msgSetupStepEmpty,
		},
		{name: "a step with only a brief is accepted", mutate: onCompany(v1.SandboxSetupStep{Name: "x", Brief: "b"})},
	})
	runCreateCases(t, seat, []createCase[*v1.Seat]{
		{
			name: "a seat's step named with white space alone is refused",
			mutate: func(s *v1.Seat) {
				s.Spec.Sandbox = v1.SeatSandbox{Setup: []v1.SandboxSetupStep{{Name: " ", Brief: "b"}}}
			},
			want: msgSetupStepName,
		},
		{
			name:   "a seat's step that does nothing is refused",
			mutate: func(s *v1.Seat) { s.Spec.Sandbox = v1.SeatSandbox{Setup: []v1.SandboxSetupStep{{Name: "x"}}} },
			want:   msgSetupStepEmpty,
		},
	})
}

// TestCompanyUsageTotalsStatus holds status.usageTotals to the engine's
// contract for GET /operate/v1/usage/totals, which the operator copies there:
// a whole answer is stored, and one a reader could not key or trust is
// refused.
func TestCompanyUsageTotalsStatus(t *testing.T) {
	namespace := newNamespace(t)
	observed := metav1.NewMicroTime(time.Date(2026, 12, 1, 8, 30, 0, 123456000, time.UTC))
	valid := func() v1.UsageTotalsStatus {
		return v1.UsageTotalsStatus{Source: "0f8e2c4a-6a52", Epoch: "019a3f5e-7c41.b_c", ObservedAt: &observed,
			Meters: []v1.UsageMeter{{Name: "agent_runs", Total: new(int64(0))},
				{Name: "llm_input_tokens", Total: new(int64(42))}}}
	}
	for i, c := range []struct {
		name   string
		mutate func(*v1.UsageTotalsStatus)
		want   string
	}{
		{name: "a whole answer is stored"},
		{name: "an epoch with a space is refused", mutate: func(u *v1.UsageTotalsStatus) { u.Epoch = "e 1" },
			want: "status.usageTotals.epoch"},
		{name: "an epoch of 64 characters is refused",
			mutate: func(u *v1.UsageTotalsStatus) { u.Epoch = strings.Repeat("e", 64) }, want: "status.usageTotals.epoch"},
		{name: "no source is refused", mutate: func(u *v1.UsageTotalsStatus) { u.Source = "" },
			want: "status.usageTotals.source"},
		{name: "a meter name in capitals is refused",
			mutate: func(u *v1.UsageTotalsStatus) { u.Meters[0].Name = "AgentRuns" }, want: "status.usageTotals.meters[0].name"},
		{name: "a negative total is refused", mutate: func(u *v1.UsageTotalsStatus) { u.Meters[1].Total = new(int64(-1)) },
			want: "status.usageTotals.meters[1].total"},
		{name: "a meter listed twice is refused", mutate: func(u *v1.UsageTotalsStatus) { u.Meters[1].Name = "agent_runs" },
			want: "Duplicate value"},
		{name: "agents and an elision are stored", mutate: func(u *v1.UsageTotalsStatus) {
			u.Agents = []v1.UsageAgent{{AgentID: "3f1c9a52-7d0e-5b8a-8f47-2a6d1e9b7c40", BusySeconds: new(int64(0))}}
			u.AgentsElided = 3
		}},
		{name: "an agent id of 37 characters is refused", mutate: func(u *v1.UsageTotalsStatus) {
			u.Agents = []v1.UsageAgent{{AgentID: strings.Repeat("a", 37), BusySeconds: new(int64(1))}}
		}, want: "status.usageTotals.agents[0].agentID"},
		{name: "an agent without busy seconds is refused", mutate: func(u *v1.UsageTotalsStatus) {
			u.Agents = []v1.UsageAgent{{AgentID: "a"}}
		}, want: "status.usageTotals.agents[0].busySeconds"},
		{name: "an agent's negative busy seconds are refused", mutate: func(u *v1.UsageTotalsStatus) {
			u.Agents = []v1.UsageAgent{{AgentID: "a", BusySeconds: new(int64(-1))}}
		}, want: "status.usageTotals.agents[0].busySeconds"},
		{name: "a negative elision is refused", mutate: func(u *v1.UsageTotalsStatus) { u.AgentsElided = -1 },
			want: "status.usageTotals.agentsElided"},
		{name: "4,097 agents are refused", mutate: func(u *v1.UsageTotalsStatus) {
			u.Agents = widestAgents(maxUsageAgents + 1)
		}, want: "status.usageTotals.agents"},
	} {
		t.Run(c.name, func(t *testing.T) {
			obj := company(namespace, fmt.Sprintf("%s-s%02d", strings.ToLower(namespacePrefix(namespace)), i))
			if err := k8sClient.Create(ctx, obj); err != nil {
				t.Fatalf("creating the Company: %v", err)
			}
			obj.Status.UsageTotals = valid()
			if c.mutate != nil {
				c.mutate(&obj.Status.UsageTotals)
			}
			expect(t, k8sClient.Status().Update(ctx, obj), c.want)
		})
	}
}

// maxUsageAgents is the most agents the engine lists, and status.usageTotals
// holds.
const maxUsageAgents = 4096

// widestAgents is n agents at their widest: 36-character ids and the largest
// total an int64 holds.
func widestAgents(n int) []v1.UsageAgent {
	agents := make([]v1.UsageAgent, 0, n)
	for i := range n {
		agents = append(agents, v1.UsageAgent{AgentID: fmt.Sprintf("00000000-0000-5000-8000-%012d", i),
			BusySeconds: new(int64(math.MaxInt64))})
	}
	return agents
}

// TestACompanyAtTheAgentBoundStaysSmall writes status.usageTotals with the
// most agents it holds, each at its widest, and the gauges, and holds the
// Company as stored, managed fields included, to a third of the 1.5 MiB an
// etcd write takes by default: the list is atomic, so the API server keeps
// one managed field for it rather than one per agent.
// Mutation: make the list a map keyed by agentID.
func TestACompanyAtTheAgentBoundStaysSmall(t *testing.T) {
	namespace := newNamespace(t)
	obj := company(namespace, strings.ToLower(namespacePrefix(namespace))+"-wide")
	if err := k8sClient.Create(ctx, obj); err != nil {
		t.Fatalf("creating the Company: %v", err)
	}
	observed := metav1.NewMicroTime(time.Date(2026, 12, 1, 8, 30, 0, 123456000, time.UTC))
	obj.Status.UsageTotals = v1.UsageTotalsStatus{Source: strings.Repeat("s", 253), Epoch: strings.Repeat("e", 63),
		ObservedAt: &observed, Agents: widestAgents(maxUsageAgents), AgentsElided: math.MaxInt64}
	for i := range 32 {
		obj.Status.UsageTotals.Meters = append(obj.Status.UsageTotals.Meters,
			v1.UsageMeter{Name: fmt.Sprintf("m%062d", i), Total: new(int64(math.MaxInt64))})
	}
	obj.Status.Gauges = v1.GaugesStatus{ObservedAt: &observed, RunningTurns: new(int64(math.MaxInt64)),
		AgentSeats: new(int64(math.MaxInt64)), People: new(int64(math.MaxInt64))}
	if err := k8sClient.Status().Update(ctx, obj); err != nil {
		t.Fatalf("writing the widest status: %v", err)
	}
	stored := &unstructured.Unstructured{}
	stored.SetGroupVersionKind(v1.GroupVersion.WithKind("Company"))
	if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(obj), stored); err != nil {
		t.Fatal(err)
	}
	encoded, err := stored.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	const budget = 512 << 10
	if len(encoded) > budget {
		t.Errorf("the Company at the agent bound is %d bytes as stored, want at most %d", len(encoded), budget)
	}
	t.Logf("the Company at the agent bound is %d bytes as stored", len(encoded))
}

// TestCompanyGaugesStatus holds status.gauges to the engine's gauges: whole
// numbers of at least 0 and the instant, each required.
func TestCompanyGaugesStatus(t *testing.T) {
	namespace := newNamespace(t)
	observed := metav1.NewMicroTime(time.Date(2026, 12, 1, 8, 30, 0, 123456000, time.UTC))
	for i, c := range []struct {
		name   string
		mutate func(*v1.GaugesStatus)
		want   string
	}{
		{name: "an answer is stored"},
		{name: "no instant is refused", mutate: func(g *v1.GaugesStatus) { g.ObservedAt = nil },
			want: "status.gauges.observedAt"},
		{name: "no running turns are refused", mutate: func(g *v1.GaugesStatus) { g.RunningTurns = nil },
			want: "status.gauges.runningTurns"},
		{name: "negative agent seats are refused", mutate: func(g *v1.GaugesStatus) { g.AgentSeats = new(int64(-1)) },
			want: "status.gauges.agentSeats"},
		{name: "no people are refused", mutate: func(g *v1.GaugesStatus) { g.People = nil },
			want: "status.gauges.people"},
	} {
		t.Run(c.name, func(t *testing.T) {
			obj := company(namespace, fmt.Sprintf("%s-g%02d", strings.ToLower(namespacePrefix(namespace)), i))
			if err := k8sClient.Create(ctx, obj); err != nil {
				t.Fatalf("creating the Company: %v", err)
			}
			obj.Status.Gauges = v1.GaugesStatus{ObservedAt: &observed, RunningTurns: new(int64(0)),
				AgentSeats: new(int64(9)), People: new(int64(4))}
			if c.mutate != nil {
				c.mutate(&obj.Status.Gauges)
			}
			expect(t, k8sClient.Status().Update(ctx, obj), c.want)
		})
	}
}

// TestCompanyHold holds spec.hold to one of the four reasons and to a
// message the engine's notice can carry, however it is escaped.
func TestCompanyHold(t *testing.T) {
	hold := func(reason v1.CompanyHoldReason, message string) func(*v1.Company) {
		return func(c *v1.Company) { c.Spec.Hold = v1.CompanyHold{Reason: reason, Message: message} }
	}
	runCreateCases(t, company, []createCase[*v1.Company]{
		{name: "a hold is accepted", mutate: hold(v1.HoldBilling, "A payment was declined.")},
		{name: "a hold without a message is accepted", mutate: hold(v1.HoldMaintenance, "")},
		{name: "a message of 160 characters is accepted", mutate: hold(v1.HoldGeneral, strings.Repeat("<", 160))},
		{name: "a message alone is refused", mutate: hold("", "Held."), want: "spec.hold.reason: Required value"},
		{name: "an unknown reason is refused", mutate: hold("Outage", ""), want: "spec.hold.reason: Unsupported value"},
		{name: "a reason in the engine's spelling is refused", mutate: hold("billing", ""),
			want: "spec.hold.reason: Unsupported value"},
		{name: "a blank message is refused", mutate: hold(v1.HoldLimit, "   "),
			want: "message must say something"},
		{name: "a message past 160 characters is refused", mutate: hold(v1.HoldLimit, strings.Repeat("é", 161)),
			want: "spec.hold.message: Too long"},
	})
}

// TestCompanyHoldEmptyMessage: an empty message, which only an unstructured
// object can send, is refused rather than read as the notice's own words.
func TestCompanyHoldEmptyMessage(t *testing.T) {
	c := company(newNamespace(t), companyName)
	content, err := runtime.DefaultUnstructuredConverter.ToUnstructured(c)
	if err != nil {
		t.Fatal(err)
	}
	obj := &unstructured.Unstructured{Object: content}
	obj.SetGroupVersionKind(v1.GroupVersion.WithKind("Company"))
	if err := unstructured.SetNestedMap(obj.Object, map[string]any{"reason": string(v1.HoldBilling), "message": ""},
		"spec", "hold"); err != nil {
		t.Fatal(err)
	}
	expect(t, k8sClient.Create(ctx, obj), "spec.hold.message")
}

// TestCompanyHoldStatus holds status.hold to a reason this API can spell and
// a since, as the operator writes them from the engine's answer.
func TestCompanyHoldStatus(t *testing.T) {
	namespace := newNamespace(t)
	since := metav1.NewTime(time.Date(2026, 12, 1, 8, 30, 0, 0, time.UTC))
	for i, c := range []struct {
		name string
		hold v1.CompanyHoldStatus
		want string
	}{
		{name: "a hold is stored", hold: v1.CompanyHoldStatus{Reason: string(v1.HoldBilling), Since: &since}},
		{name: "a later engine's reason is stored", hold: v1.CompanyHoldStatus{Reason: "Quota_2", Since: &since}},
		{name: "a reason in the engine's spelling is refused", hold: v1.CompanyHoldStatus{Reason: "billing", Since: &since},
			want: "status.hold.reason"},
		{name: "a reason of 64 characters is refused",
			hold: v1.CompanyHoldStatus{Reason: "B" + strings.Repeat("a", 63), Since: &since}, want: "status.hold.reason"},
		{name: "a hold without since is refused", hold: v1.CompanyHoldStatus{Reason: string(v1.HoldBilling)},
			want: "status.hold.since: Required value"},
	} {
		t.Run(c.name, func(t *testing.T) {
			obj := company(namespace, fmt.Sprintf("%s-h%02d", strings.ToLower(namespacePrefix(namespace)), i))
			if err := k8sClient.Create(ctx, obj); err != nil {
				t.Fatalf("creating the Company: %v", err)
			}
			obj.Status.Hold = c.hold
			expect(t, k8sClient.Status().Update(ctx, obj), c.want)
		})
	}
}

// planPageStoring is an https plan page that takes exactly n bytes as the
// engine stores it, each '&' of its query six (TestEngineLimitsWithholdFeatures
// holds the engine to the same bound).
func planPageStoring(n int) string {
	page := "https://console.example.com/plan?c=1"
	stored := func() int { return len(page) + 5*strings.Count(page, "&") }
	for stored()+7 <= n {
		page += "&a"
	}
	for stored() < n {
		page += "a"
	}
	return page
}

// TestCompanyWithheld holds spec.withheld to the engine's four features,
// each once, and spec.planPage to an https address the engine takes: no user
// information, fragment or want of its own, within 1024 bytes as stored.
func TestCompanyWithheld(t *testing.T) {
	const msgPlanPageURL = "planPage must be an absolute https URL with a host"
	withheld := func(page string, features ...v1.WithheldFeature) func(*v1.Company) {
		return func(c *v1.Company) { c.Spec.Withheld, c.Spec.PlanPage = features, page }
	}
	const page = "https://console.example.com/companies/c1/plan"
	runCreateCases(t, company, []createCase[*v1.Company]{
		{name: "every feature with a plan page is accepted", mutate: withheld(page, v1.WithheldApprovals,
			v1.WithheldTeamBudgets, v1.WithheldAuditLog, v1.WithheldAuditExport)},
		{name: "a feature without a plan page is accepted", mutate: withheld("", v1.WithheldAuditExport)},
		{name: "a plan page alone is accepted", mutate: withheld(page + "?tab=plans&from=dashboard")},
		{name: "a plan page of 1024 bytes stored is accepted", mutate: withheld(planPageStoring(1024))},
		{name: "a plan page with a port, a path and brackets is accepted",
			mutate: withheld("https://console.example.com:8443/plan/%7Bc1%7D?ids[]=1;x=@y")},
		{name: "an unknown feature is refused", mutate: withheld("", "Billing"),
			want: "spec.withheld[0]: Unsupported value"},
		{name: "a feature in the engine's spelling is refused", mutate: withheld("", "audit_log"),
			want: "spec.withheld[0]: Unsupported value"},
		{name: "a feature named twice is refused", mutate: withheld("", v1.WithheldAuditLog, v1.WithheldAuditLog),
			want: msgDuplicate},
		{name: "a plan page over http is refused", mutate: withheld("http://console.example.com/plan"),
			want: msgPlanPageURL},
		{name: "a plan page without a host is refused", mutate: withheld("https:///plan"),
			want: msgPlanPageURL},
		{name: "a relative plan page is refused", mutate: withheld("/plan"),
			want: msgPlanPageURL},
		{name: "a plan page with a space is refused", mutate: withheld("https://console.example.com/my plan"),
			want: "planPage may hold only the characters a URI may"},
		{name: "a plan page outside ASCII is refused", mutate: withheld("https://console.example.com/plän"),
			want: "planPage may hold only the characters a URI may"},
		{name: "a plan page with user information is refused", mutate: withheld("https://ops@console.example.com/plan"),
			want: "planPage may not carry user information"},
		{name: "a plan page with a fragment is refused", mutate: withheld(page + "#plans"),
			want: "planPage may not carry a fragment"},
		{name: "a plan page naming want is refused", mutate: withheld(page + "?c=1&want=approvals"),
			want: "planPage may not name want in its query"},
		{name: "a plan page naming want escaped is refused", mutate: withheld(page + "?w%61nt="),
			want: "planPage may not name want in its query"},
		{name: "a plan page of 1025 bytes stored is refused", mutate: withheld(planPageStoring(1025)),
			want: "planPage may take at most 1024 bytes as the engine stores it"},
		{name: "a plan page of 1025 characters is refused",
			mutate: withheld("https://console.example.com/" + strings.Repeat("p", 1025-28)),
			want:   "spec.planPage: Too long"},
	})

	// A typed client never sends an empty list (it is omitted), so it is
	// written as a manifest would write it.
	content, err := runtime.DefaultUnstructuredConverter.ToUnstructured(company(newNamespace(t), "empty-withheld"))
	if err != nil {
		t.Fatal(err)
	}
	empty := &unstructured.Unstructured{Object: content}
	empty.SetGroupVersionKind(v1.GroupVersion.WithKind("Company"))
	if err := unstructured.SetNestedSlice(empty.Object, []any{}, "spec", "withheld"); err != nil {
		t.Fatal(err)
	}
	expect(t, k8sClient.Create(ctx, empty), "spec.withheld in body should have at least 1 items")
}

// TestCompanyWithheldStatus holds status.withheld to the API's spelling of a
// feature, each once, and status.planPage to the engine's bound.
func TestCompanyWithheldStatus(t *testing.T) {
	namespace := newNamespace(t)
	for i, c := range []struct {
		name     string
		withheld []string
		page     string
		want     string
	}{
		{name: "the engine's report is stored", withheld: []string{"Approvals", "AuditExport", "LaterFeature"},
			page: "https://console.example.com/plan"},
		{name: "a feature in the engine's spelling is refused", withheld: []string{"audit_log"},
			want: "status.withheld[0]"},
		{name: "a feature listed twice is refused", withheld: []string{"AuditLog", "AuditLog"},
			want: msgDuplicate},
		{name: "a plan page past 1024 characters is refused", page: strings.Repeat("p", 1025),
			want: "status.planPage: Too long"},
		{name: "a feature of 64 characters is refused", withheld: []string{"A" + strings.Repeat("b", 63)},
			want: "status.withheld[0]"},
		{name: "a seventeenth feature is refused", withheld: func() []string {
			out := make([]string, 0, 17)
			for i := range 17 {
				out = append(out, "Feature"+strings.Repeat("a", i+1))
			}
			return out
		}(),
			want: "status.withheld: Too many"},
	} {
		t.Run(c.name, func(t *testing.T) {
			obj := company(namespace, fmt.Sprintf("%s-w%02d", strings.ToLower(namespacePrefix(namespace)), i))
			if err := k8sClient.Create(ctx, obj); err != nil {
				t.Fatalf("creating the Company: %v", err)
			}
			obj.Status.Withheld, obj.Status.PlanPage = c.withheld, c.page
			expect(t, k8sClient.Status().Update(ctx, obj), c.want)
		})
	}
}
