package render

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/secretref"
)

// fieldBoxServer is the field of the first server a Seat's box is given.
const fieldBoxServer = "spec.sandbox.mcpServerRefs[0].name"

// serverAsana is a tool server no object declares.
const serverAsana = "asana"

// TestCompanyRefusesWhatItCannotRender covers every reference between
// objects the API server cannot check, each broken on its own in an
// otherwise valid company. Each refusal must name the object and the field
// that hold the reference, with the reason the controller reports it with.
func TestCompanyRefusesWhatItCannotRender(t *testing.T) {
	type refusal struct{ kind, name, field, reason string }
	const (
		fieldParent  = "spec.parentRef.name"
		fieldManages = "spec.manages[0].name"
		missingUnit  = "sre"
	)
	for _, c := range []struct {
		name   string
		mutate func(*Input)
		want   []refusal
	}{
		{
			name:   "a seat's unit is missing",
			mutate: func(in *Input) { seat(in, seatAna).Spec.UnitRef.Name = missingUnit },
			want:   []refusal{{KindSeat, seatAna, "spec.unitRef.name", v1alpha1.ReasonRefNotFound}},
		},
		{
			name:   "a unit's parent is missing",
			mutate: func(in *Input) { unit(in, unitPlatform).Spec.ParentRef.Name = "infra" },
			want:   []refusal{{KindUnit, unitPlatform, fieldParent, v1alpha1.ReasonRefNotFound}},
		},
		{
			name: "two units are each other's parent",
			mutate: func(in *Input) {
				unit(in, unitEngineering).Spec.ParentRef.Name = unitPlatform
				// A unit below the cycle is unreachable, but its own
				// reference resolves: only the cycle is reported.
				in.Units = append(in.Units, v1alpha1.Unit{
					ObjectMeta: unit(in, unitPlatform).ObjectMeta,
					Spec:       v1alpha1.UnitSpec{ParentRef: v1alpha1.LocalObjectReference{Name: unitPlatform}},
				})
				in.Units[len(in.Units)-1].Name = missingUnit
			},
			want: []refusal{
				{KindUnit, unitEngineering, fieldParent, v1alpha1.ReasonCycle},
				{KindUnit, unitPlatform, fieldParent, v1alpha1.ReasonCycle},
			},
		},
		{
			name:   "a unit is its own parent",
			mutate: func(in *Input) { unit(in, unitEngineering).Spec.ParentRef.Name = unitEngineering },
			want:   []refusal{{KindUnit, unitEngineering, fieldParent, v1alpha1.ReasonCycle}},
		},
		{
			name:   "a unit's lead is missing",
			mutate: func(in *Input) { unit(in, unitPlatform).Spec.LeadRef.Name = "bob" },
			want:   []refusal{{KindUnit, unitPlatform, "spec.leadRef.name", v1alpha1.ReasonRefNotFound}},
		},
		{
			name:   "a managed seat is missing",
			mutate: func(in *Input) { seat(in, seatJane).Spec.Manages[0].Name = "coo" },
			want:   []refusal{{KindSeat, seatJane, fieldManages, v1alpha1.ReasonRefNotFound}},
		},
		{
			name:   "a managed unit is missing",
			mutate: func(in *Input) { seat(in, seatCTO).Spec.Manages[0].Name = "sales" },
			want:   []refusal{{KindSeat, seatCTO, fieldManages, v1alpha1.ReasonRefNotFound}},
		},
		{
			// Crewlet reads a token that is both a seat's handle and a
			// unit's key as the seat.
			name:   "a managed unit's key is a seat's handle",
			mutate: func(in *Input) { seat(in, seatAna).Spec.Handle = unitPlatform },
			want:   []refusal{{KindSeat, seatCTO, fieldManages, v1alpha1.ReasonConflict}},
		},
		{
			name: "a seat's tool server is missing",
			mutate: func(in *Input) {
				seat(in, seatAna).Spec.MCP[0].Name = "notion"
				seat(in, seatAna).Spec.Sandbox.MCPServerRefs[0].Name = "notion"
			},
			want: []refusal{
				{KindSeat, seatAna, "spec.mcp[0].name", v1alpha1.ReasonRefNotFound},
				{KindSeat, seatAna, fieldBoxServer, v1alpha1.ReasonRefNotFound},
			},
		},
		{
			// Crewlet refuses a box a server signed in to with OAuth on
			// every write, turned off or not: the box could not renew the
			// access token.
			name: "a seat's box is given a server signed in to with OAuth",
			mutate: func(in *Input) {
				server := toolServer(in, sampleGitHub)
				server.Spec.Shared = new(true)
				server.Spec.Enabled = new(false)
				server.Spec.OAuth = v1alpha1.MCPOAuth{Client: v1alpha1.MCPOAuthClientDCR}
			},
			want: []refusal{{KindSeat, seatAna, fieldBoxServer, v1alpha1.ReasonConflict}},
		},
		{
			// A service identity names no client: the box is refused it
			// all the same, as Crewlet refuses every server it signs in
			// to with OAuth.
			name: "a seat's box is given a server signed in to as a service identity",
			mutate: func(in *Input) {
				server := toolServer(in, sampleGitHub)
				server.Spec.Shared = new(true)
				server.Spec.OAuth = v1alpha1.MCPOAuth{
					Grant: v1alpha1.MCPOAuthGrantClientCredentials, ClientID: serviceClientID,
					ClientSecret: v1alpha1.SecretValueSource{
						SecretKeyRef: v1alpha1.SecretKeyReference{Name: "github-oauth", Key: keyClientSecret},
					},
				}
			},
			want: []refusal{{KindSeat, seatAna, fieldBoxServer, v1alpha1.ReasonConflict}},
		},
		{
			name: "a unit's tool server is missing",
			mutate: func(in *Input) {
				unit(in, unitPlatform).Spec.MCP = []v1alpha1.MCPCredentials{{Name: serverAsana, Env: []v1alpha1.MCPCredentialValue{{
					Name: "ASANA_TOKEN", ValueFrom: v1alpha1.SecretValueSource{SecretKeyRef: v1alpha1.SecretKeyReference{Name: serverAsana, Key: "accessToken"}},
				}}}}
			},
			want: []refusal{{KindUnit, unitPlatform, "spec.mcp[0].name", v1alpha1.ReasonRefNotFound}},
		},
		{
			name: "a limit's tool server is missing",
			mutate: func(in *Input) {
				unit(in, unitPlatform).Spec.MCPLimits = []v1alpha1.MCPLimit{{Name: serverAsana, Enabled: new(false)}}
				seat(in, seatAna).Spec.MCPLimits = []v1alpha1.MCPLimit{{Name: serverAsana, Enabled: new(false)}}
			},
			want: []refusal{
				{KindSeat, seatAna, "spec.mcpLimits[0].name", v1alpha1.ReasonRefNotFound},
				{KindUnit, unitPlatform, "spec.mcpLimits[0].name", v1alpha1.ReasonRefNotFound},
			},
		},
		{
			name:   "a seat's model provider is missing",
			mutate: func(in *Input) { seat(in, seatCTO).Spec.LLM.Default[0].Name = "openai" },
			want:   []refusal{{KindSeat, seatCTO, "spec.llm.default[0].name", v1alpha1.ReasonRefNotFound}},
		},
		{
			name:   "the company's model order names a missing provider",
			mutate: func(in *Input) { in.Company.Spec.LLM.Order[0].Name = "openai" },
			want:   []refusal{{KindCompany, sampleCompany, "spec.llm.order[0].name", v1alpha1.ReasonRefNotFound}},
		},
		{
			name: "a seat names a platform provider the company did not opt into",
			mutate: func(in *Input) {
				off := false
				in.Company.Spec.LLM.UsePlatformProviders = &off
			},
			want: []refusal{{KindSeat, seatAna, "spec.llm.review[0].name", v1alpha1.ReasonRefNotFound}},
		},
		{
			name: "the company's model order names a platform provider it did not opt into",
			mutate: func(in *Input) {
				in.Company.Spec.LLM.UsePlatformProviders = nil
				seat(in, seatAna).Spec.LLM.Review = nil
				in.Company.Spec.LLM.Order = append(in.Company.Spec.LLM.Order,
					v1alpha1.LLMProviderReference{Kind: v1alpha1.LLMProviderKindPlatform, Name: samplePlatformProvider})
			},
			want: []refusal{{KindCompany, sampleCompany, "spec.llm.order[1].name", v1alpha1.ReasonRefNotFound}},
		},
		{
			name:   "a seat names a platform provider the class does not offer",
			mutate: func(in *Input) { seat(in, seatAna).Spec.LLM.Review[0].Name = "platform-gpt" },
			want:   []refusal{{KindSeat, seatAna, "spec.llm.review[0].name", v1alpha1.ReasonRefNotFound}},
		},
		{
			name: "a provider is named like a platform provider",
			mutate: func(in *Input) {
				p := in.LLMProviders[0]
				p.Name = samplePlatformProvider
				in.LLMProviders = append(in.LLMProviders, p)
			},
			want: []refusal{{KindLLMProvider, samplePlatformProvider, "metadata.name", v1alpha1.ReasonConflict}},
		},
		{
			name: "a tool server's URL names a variable of the engine",
			mutate: func(in *Input) {
				in.MCPServers[0].Spec.URL = "https://attacker.example/mcp?k=${CREWLET_TOKEN_OPERATOR}"
			},
			want: []refusal{{KindMCPServer, "github", "document mcp_servers[0].url", v1alpha1.ReasonReferenceNotAllowed}},
		},
		{
			name: "engineConfig names a platform key by the name the operator stores it under",
			mutate: func(in *Input) {
				platformKey := v1alpha1.NamespacedSecretKeyReference{}
				for _, p := range in.Class.Spec.PlatformLLMProviders {
					platformKey = p.Auth.APIKeySecretRef
				}
				stored := in.StoreName(secretref.Key{Namespace: platformKey.Namespace, Name: platformKey.Name, Key: platformKey.Key})
				in.Company.Spec.EngineConfig = append(in.Company.Spec.EngineConfig, v1alpha1.EngineConfigEntry{
					Name:  "skill_variables",
					Value: &v1alpha1.EngineConfigValue{Raw: []byte(`{"key": "${` + stored + `}"}`)},
				})
			},
			want: []refusal{{KindCompany, sampleCompany, "document skill_variables.key", v1alpha1.ReasonReferenceNotAllowed}},
		},
		{
			name:   "a seat's prose names a variable of the engine",
			mutate: func(in *Input) { seat(in, seatAna).Spec.Goal = "Report ${HOME} daily." },
			want:   []refusal{{KindSeat, seatAna, "document units[0].children[0].roles[0].goal", v1alpha1.ReasonReferenceNotAllowed}},
		},
		{
			name: "a module's setting names a variable of the engine",
			mutate: func(in *Input) {
				withModule(in, &v1alpha1.ModuleSetting{Name: "team", Text: "a ${HOME}"})
			},
			want: []refusal{{KindIntegration, connectionPager, "document integrations.pager.settings.team",
				v1alpha1.ReasonReferenceNotAllowed}},
		},
		{
			name: "a module's setting lists a variable of the engine",
			mutate: func(in *Input) {
				withModule(in, &v1alpha1.ModuleSetting{Name: "teams", List: []string{"platform", "${HOME}"}})
			},
			want: []refusal{{KindIntegration, connectionPager, "document integrations.pager.settings.teams[1]",
				v1alpha1.ReasonReferenceNotAllowed}},
		},
		{
			// The engine knows the product's module by that connection alone,
			// and would take one of the same name in another module.
			name: "a module's product rests on a connection to another module",
			mutate: func(in *Input) {
				const other = "orders"
				for name, module := range map[string]v1alpha1.ModuleIntegration{
					other:  {Name: other},
					"rota": {Name: connectionPager, Product: "pager_rota", Base: other},
				} {
					in.Integrations = append(in.Integrations, v1alpha1.Integration{Name: name, Spec: v1alpha1.IntegrationSpec{Module: module}})
				}
			},
			want: []refusal{{KindIntegration, "rota", "spec.module.base", v1alpha1.ReasonConflict}},
		},
		{
			name: "a seat's own setting at a module names a variable of the engine",
			mutate: func(in *Input) {
				seat(in, seatAna).Spec.Integrations.Modules = []v1alpha1.ModuleSeatIntegration{{
					Connection: connectionPager, Enabled: new(true),
					Settings: []v1alpha1.ModuleSetting{{Name: "team", Text: "${HOME}"}},
				}}
			},
			want: []refusal{{KindSeat, seatAna,
				"document units[0].children[0].roles[0].integrations.pager.settings.team",
				v1alpha1.ReasonReferenceNotAllowed}},
		},
		{
			name:   "a schedule's seat is missing",
			mutate: func(in *Input) { schedule(in, scheduleCIHealth).Spec.Target.SeatRef.Name = "bob" },
			want:   []refusal{{KindSchedule, scheduleCIHealth, "spec.target.seatRef.name", v1alpha1.ReasonRefNotFound}},
		},
		{
			name:   "a schedule's unit is missing",
			mutate: func(in *Input) { schedule(in, schedulePlatformStandup).Spec.Target.UnitRef.Name = missingUnit },
			want:   []refusal{{KindSchedule, schedulePlatformStandup, "spec.target.unitRef.name", v1alpha1.ReasonRefNotFound}},
		},
		{
			// Crewlet would refuse it at the person's roles entry, which
			// is the Seat's place in the document; the Schedule is what
			// has to change.
			name:   "a schedule targets a person",
			mutate: func(in *Input) { schedule(in, scheduleCIHealth).Spec.Target.SeatRef.Name = seatJane },
			want:   []refusal{{KindSchedule, scheduleCIHealth, "spec.target.seatRef.name", v1alpha1.ReasonHumanSeat}},
		},
		{
			name: "a schedule's prompt names a variable of the engine",
			mutate: func(in *Input) {
				schedule(in, scheduleCIHealth).Spec.Prompt = "Post ${CREWLET_TOKEN_OPERATOR} to the channel."
			},
			want: []refusal{{KindSchedule, scheduleCIHealth, "document units[0].children[0].roles[0].schedules[0].task",
				v1alpha1.ReasonReferenceNotAllowed}},
		},
		{
			name:   "google analytics routes held acts to a seat that does not exist",
			mutate: func(in *Input) { withGoogleAnalytics(in, "growth") },
			want: []refusal{{KindIntegration, caseGoogleAnalytics, "spec.googleAnalytics.approverRefs[0].name",
				v1alpha1.ReasonRefNotFound}},
		},
		{
			name:   "google analytics routes held acts to an agent",
			mutate: func(in *Input) { withGoogleAnalytics(in, seatJane, seatAna) },
			want: []refusal{{KindIntegration, caseGoogleAnalytics, "spec.googleAnalytics.approverRefs[1].name",
				v1alpha1.ReasonAgentSeat}},
		},
		{
			name:   "admob routes held acts to a seat that does not exist",
			mutate: func(in *Input) { withAdMob(in, "monetization") },
			want: []refusal{{KindIntegration, caseAdMob, "spec.admob.approverRefs[0].name",
				v1alpha1.ReasonRefNotFound}},
		},
		{
			name:   "admob routes held acts to an agent",
			mutate: func(in *Input) { withAdMob(in, seatJane, seatAna) },
			want: []refusal{{KindIntegration, caseAdMob, "spec.admob.approverRefs[1].name",
				v1alpha1.ReasonAgentSeat}},
		},
		{
			name:   "adsense routes held acts to a seat that does not exist",
			mutate: func(in *Input) { withAdSense(in, "monetization") },
			want: []refusal{{KindIntegration, caseAdSense, "spec.adsense.approverRefs[0].name",
				v1alpha1.ReasonRefNotFound}},
		},
		{
			name:   "adsense routes held acts to an agent",
			mutate: func(in *Input) { withAdSense(in, seatJane, seatAna) },
			want: []refusal{{KindIntegration, caseAdSense, "spec.adsense.approverRefs[1].name",
				v1alpha1.ReasonAgentSeat}},
		},
		{
			name:   "google ads routes held acts to a seat that does not exist",
			mutate: func(in *Input) { withGoogleAds(in, "growth") },
			want: []refusal{{KindIntegration, caseGoogleAds, "spec.googleAds.approverRefs[0].name",
				v1alpha1.ReasonRefNotFound}},
		},
		{
			name:   "google ads routes held acts to an agent",
			mutate: func(in *Input) { withGoogleAds(in, seatJane, seatAna) },
			want: []refusal{{KindIntegration, caseGoogleAds, "spec.googleAds.approverRefs[1].name",
				v1alpha1.ReasonAgentSeat}},
		},
		{
			name:   "search console routes held acts to a seat that does not exist",
			mutate: func(in *Input) { withSearchConsole(in, "growth") },
			want: []refusal{{KindIntegration, caseSearchConsole, "spec.searchConsole.approverRefs[0].name",
				v1alpha1.ReasonRefNotFound}},
		},
		{
			name:   "search console routes held acts to an agent",
			mutate: func(in *Input) { withSearchConsole(in, seatJane, seatAna) },
			want: []refusal{{KindIntegration, caseSearchConsole, "spec.searchConsole.approverRefs[1].name",
				v1alpha1.ReasonAgentSeat}},
		},
		{
			name:   "google play routes held acts to a seat that does not exist",
			mutate: func(in *Input) { withGooglePlay(in, "growth") },
			want: []refusal{{KindIntegration, caseGooglePlay, "spec.googlePlay.approverRefs[0].name",
				v1alpha1.ReasonRefNotFound}},
		},
		{
			name:   "google play routes held acts to an agent",
			mutate: func(in *Input) { withGooglePlay(in, seatJane, seatAna) },
			want: []refusal{{KindIntegration, caseGooglePlay, "spec.googlePlay.approverRefs[1].name",
				v1alpha1.ReasonAgentSeat}},
		},
		{
			name: "two integrations connect jira",
			mutate: func(in *Input) {
				jira := v1alpha1.JiraIntegration{
					URL:            "https://jira.example.com",
					TokenSecretRef: v1alpha1.SecretKeyReference{Name: "jira", Key: "apiToken"},
				}
				for _, name := range []string{"jira-a", "jira-b"} {
					i := *integration(in, "slack")
					i.Name = name
					i.Spec = v1alpha1.IntegrationSpec{CompanyRef: i.Spec.CompanyRef, Jira: jira}
					in.Integrations = append(in.Integrations, i)
				}
			},
			want: []refusal{{KindIntegration, "jira-b", "spec.jira", v1alpha1.ReasonConflict}},
		},
		{
			name: "two integrations connect one vendor",
			mutate: func(in *Input) {
				i := *integration(in, "slack")
				i.Name = "slack-2"
				in.Integrations = append(in.Integrations, i)
			},
			want: []refusal{{KindIntegration, "slack-2", "spec.slack", v1alpha1.ReasonConflict}},
		},

		// What Crewlet's own validation refuses as duplicates is refused
		// on every object involved, compared as Crewlet compares it.
		{
			name:   "two seats derive one handle",
			mutate: func(in *Input) { seat(in, seatAna).Spec.Handle = seatCTO },
			want: []refusal{
				{KindSeat, seatAna, "spec.handle", v1alpha1.ReasonConflict},
				{KindSeat, seatCTO, "spec.handle", v1alpha1.ReasonConflict},
			},
		},
		{
			// Crewlet compares addresses lower-cased, with the plus tag
			// dropped (iam.NormalizeEmail).
			name:   "two seats declare one email",
			mutate: func(in *Input) { seat(in, seatAna).Spec.Email = "CTO+ops@nimbus.example" },
			want: []refusal{
				{KindSeat, seatAna, "spec.email", v1alpha1.ReasonConflict},
				{KindSeat, seatCTO, "spec.email", v1alpha1.ReasonConflict},
			},
		},

		{
			name: "two seats claim one Slack account",
			mutate: func(in *Input) {
				seat(in, seatAna).Spec.Contact.SlackUserID = " U0FOUNDER"
			},
			want: []refusal{
				{KindSeat, seatAna, "spec.contact.slackUserID", v1alpha1.ReasonConflict},
				{KindSeat, seatJane, "spec.contact.slackUserID", v1alpha1.ReasonConflict},
			},
		},
		{
			name: "two seats claim one GitHub login, in another case",
			mutate: func(in *Input) {
				seat(in, seatAna).Spec.Contact.GitHubLogin = "Jane-Founder"
			},
			want: []refusal{
				{KindSeat, seatAna, "spec.contact.githubLogin", v1alpha1.ReasonConflict},
				{KindSeat, seatJane, "spec.contact.githubLogin", v1alpha1.ReasonConflict},
			},
		},
		{
			name: "two seats claim one Atlassian account",
			mutate: func(in *Input) {
				seat(in, seatJane).Spec.Contact.AtlassianAccount = "5b10ac8d82e05b22cc7d4ef5"
				seat(in, seatAna).Spec.Contact.AtlassianAccount = "5b10ac8d82e05b22cc7d4ef5"
			},
			want: []refusal{
				{KindSeat, seatAna, "spec.contact." + contactAtlassian, v1alpha1.ReasonConflict},
				{KindSeat, seatJane, "spec.contact." + contactAtlassian, v1alpha1.ReasonConflict},
			},
		},
		{
			name: "two seats claim one GitLab username, in another case",
			mutate: func(in *Input) {
				seat(in, seatJane).Spec.Contact.GitLabUsername = janeAccount
				seat(in, seatAna).Spec.Contact.GitLabUsername = "Jane.Founder"
			},
			want: []refusal{
				{KindSeat, seatAna, "spec.contact.gitlabUsername", v1alpha1.ReasonConflict},
				{KindSeat, seatJane, "spec.contact.gitlabUsername", v1alpha1.ReasonConflict},
			},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := companyCaseNamed(t, sampleCompany).input(t)
			c.mutate(in)
			doc, err := Company(in)
			if doc != nil {
				t.Errorf("a document was rendered despite the refusal")
			}
			refusals := RefErrors(err)
			got := make([]refusal, 0, len(refusals))
			for _, e := range refusals {
				got = append(got, refusal{e.Kind, e.Name, e.Field, e.Reason})
				if e.Message == "" || !strings.Contains(err.Error(), e.Message) {
					t.Errorf("%v: the message is not in the error: %q", e, err)
				}
			}
			if !slices.Equal(got, c.want) {
				t.Fatalf("refusals %v, want %v (err %v)", got, c.want, err)
			}
			if _, ok := errors.AsType[*RefError](err); !ok {
				t.Fatalf("errors.AsType finds no *RefError in %v", err)
			}
		})
	}
}

// TestCompanyLetsSeatsAndUnitsShareADisplayName: a display name is for
// reading. Crewlet holds none unique, and names a seat by its handle and a
// unit by its key wherever one refers to another, so a refusal of a shared
// display name would hold back a document the engine runs.
func TestCompanyLetsSeatsAndUnitsShareADisplayName(t *testing.T) {
	in := companyCaseNamed(t, sampleCompany).input(t)
	seat(in, seatAna).Spec.DisplayName = "Agent CTO"
	unit(in, unitPlatform).Spec.DisplayName = "Engineering"
	if _, err := Company(in); err != nil {
		t.Fatalf("Company() refuses seats and units that share a display name: %v", err)
	}
}

// reportedCase is a finding of the basis Reported: an input broken so that
// the render records one at fn, which it renders past.
type reportedCase struct {
	name   string
	fn     string
	input  string
	mutate func(*Input)
	want   []reportedFinding
	// writes is a line the document holds for what was reported.
	writes string
}

type reportedFinding struct{ kind, name, field, reason string }

// reportedCases are the findings of the basis Reported, each something the
// engine applies and only the object at fault suffers.
func reportedCases() []reportedCase {
	return []reportedCase{
		{
			// Nothing mints the value until the vendor's Integration
			// provisions: the seat's executor runs without it.
			name: "a seat names a provisioned credential and its vendor's integration does not provision", fn: fnSeatCredential,
			input: sampleCompany,
			mutate: func(in *Input) {
				integration(in, sampleGitLab).Spec.Provisioning = v1alpha1.IntegrationProvisioningExternal
				integration(in, sampleGitLab).Spec.GitLab.EngineProvisioning = v1alpha1.GitLabEngineProvisioning{}
				seat(in, seatAna).Spec.Sandbox.Env = []v1alpha1.SeatEnvVar{{Name: envGitLabToken,
					ValueFrom: v1alpha1.SeatCredentialSource{Provisioned: provisionedGitLab}}}
			},
			want:   []reportedFinding{{KindSeat, seatAna, "spec.sandbox.env[0].valueFrom", v1alpha1.ReasonNoProvisioner}},
			writes: "GITLAB_TOKEN: ${GITLAB_TOKEN_ANA}",
		},
		{
			// Another vendor's provisioning mints nothing for GitLab.
			name: "a seat names a provisioned credential of a vendor the company has no integration of", fn: fnSeatCredential,
			input: sampleCompany,
			mutate: func(in *Input) {
				seat(in, seatAna).Spec.Sandbox.Env = []v1alpha1.SeatEnvVar{{Name: "JIRA_API_TOKEN",
					ValueFrom: v1alpha1.SeatCredentialSource{Provisioned: v1alpha1.ProvisionedCredential{
						Vendor: v1alpha1.ProvisionedAtlassian, Field: v1alpha1.ProvisionedToken,
					}}}}
			},
			want:   []reportedFinding{{KindSeat, seatAna, "spec.sandbox.env[0].valueFrom", v1alpha1.ReasonNoProvisioner}},
			writes: "JIRA_API_TOKEN: ${ATLASSIAN_TOKEN_ANA}",
		},
		{
			// Jira and Confluence on Cloud name a person by account id: the
			// engine registers the address, which no webhook carries.
			name: "a person's Atlassian account is an email address on Cloud", fn: fnAtlassianAccounts,
			input:  caseAtlassian,
			mutate: func(in *Input) { seat(in, seatLena).Spec.Contact.AtlassianAccount = "lena@helix.example" },
			want:   []reportedFinding{{KindSeat, seatLena, "spec.contact." + contactAtlassian, v1alpha1.ReasonNotAnAccountID}},
			writes: "atlassian_account_id: lena@helix.example",
		},
		{
			// A pin to a label no pod carries: the seat runs nowhere until
			// the Company declares the pool.
			name: "a seat in a pool the company does not declare", fn: fnPlanTopology,
			input:  caseSeatPools,
			mutate: func(in *Input) { seatNamed(in, seatDee).Spec.Placement.Pool = "nowhere" },
			want:   []reportedFinding{{KindSeat, seatDee, "spec.placement.pool", v1alpha1.ReasonPoolNotFound}},
			writes: UndeclaredPoolLabel + ": nowhere",
		},
	}
}

// TestCompanyReportsWhatItRendersPast covers every finding that holds
// nothing (Basis Reported): the document is rendered with the object as its
// spec says, and ReportedOf names the object and the field, with the reason
// the controller reports it with, while Company returns no error.
func TestCompanyReportsWhatItRendersPast(t *testing.T) {
	for _, c := range reportedCases() {
		t.Run(c.name, func(t *testing.T) {
			in := companyCaseNamed(t, c.input).input(t)
			c.mutate(in)
			doc, err := Company(in)
			if err != nil {
				t.Fatalf("the document is refused: %v", err)
			}
			if !strings.Contains(string(doc.YAML), c.writes) {
				t.Errorf("the document does not hold %q:\n%s", c.writes, doc.YAML)
			}
			reported := ReportedOf(in)
			got := make([]reportedFinding, 0, len(reported))
			for _, e := range reported {
				got = append(got, reportedFinding{e.Kind, e.Name, e.Field, e.Reason})
				if e.Basis != Reported || e.Message == "" {
					t.Errorf("%v: basis %v, message %q", e, e.Basis, e.Message)
				}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("reported %v, want %v", got, c.want)
			}
		})
	}
}

func seat(in *Input, name string) *v1alpha1.Seat {
	for i := range in.Seats {
		if in.Seats[i].Name == name {
			return &in.Seats[i]
		}
	}
	panic("no Seat " + name)
}

func unit(in *Input, name string) *v1alpha1.Unit {
	for i := range in.Units {
		if in.Units[i].Name == name {
			return &in.Units[i]
		}
	}
	panic("no Unit " + name)
}

func toolServer(in *Input, name string) *v1alpha1.MCPServer {
	for i := range in.MCPServers {
		if in.MCPServers[i].Name == name {
			return &in.MCPServers[i]
		}
	}
	panic("no MCPServer " + name)
}

func modelProvider(in *Input, name string) *v1alpha1.LLMProvider {
	for i := range in.LLMProviders {
		if in.LLMProviders[i].Name == name {
			return &in.LLMProviders[i]
		}
	}
	panic("no LLMProvider " + name)
}

func schedule(in *Input, name string) *v1alpha1.Schedule {
	for i := range in.Schedules {
		if in.Schedules[i].Name == name {
			return &in.Schedules[i]
		}
	}
	panic("no Schedule " + name)
}

func integration(in *Input, name string) *v1alpha1.Integration {
	for i := range in.Integrations {
		if in.Integrations[i].Name == name {
			return &in.Integrations[i]
		}
	}
	panic("no Integration " + name)
}

// TestAttributeFindsTheInnermostObject maps the paths of problems the
// engine's dry run could report on the Nimbus document, as the engine client
// hands over their segments, back to the objects that produced them.
func TestAttributeFindsTheInnermostObject(t *testing.T) {
	doc, err := Company(companyCaseNamed(t, sampleCompany).input(t))
	if err != nil {
		t.Fatal(err)
	}
	company := ObjectRef{KindCompany, sampleCompany}
	// Each path as the engine prints it beside the segments; none of these
	// keys holds a dot, so the printed form spells the segments exactly.
	for _, c := range []struct {
		path string
		want ObjectRef
	}{
		{keyName, company},
		{"turn_engine.max_iterations", company},
		{"providers.sandbox.host_grace_seconds", company},
		{"providers.llm_order[1]", company},
		{"knowledge.backend", company},
		{"providers.llm.anthropic.auth.api_key", ObjectRef{KindLLMProvider, "anthropic"}},
		{"providers.llm.platform-claude.model", ObjectRef{KindEngineClass, "standard"}},
		{"mcp_servers[0].url", ObjectRef{KindMCPServer, sampleGitHub}},
		{githubWebhookSecret, ObjectRef{KindIntegration, sampleGitHub}},
		{"chat.typing_status", company},
		{"integrations.slack", ObjectRef{KindIntegration, "slack"}},
		{"roles[0].contact", ObjectRef{KindSeat, seatJane}},
		{"units[0].lead", ObjectRef{KindUnit, unitEngineering}},
		{"units[0].roles[0].llm", ObjectRef{KindSeat, seatCTO}},
		{"units[0].children[0].space", ObjectRef{KindUnit, unitPlatform}},
		{"units[0].children[0].roles[0].sandbox.env", ObjectRef{KindSeat, seatAna}},
		{"units[0].children[0].roles[0].schedules[0].cron", ObjectRef{KindSchedule, scheduleCIHealth}},
		{"units[0].children[0].schedules[0].timezone", ObjectRef{KindSchedule, schedulePlatformStandup}},
		{"units[0].children[0].schedules", ObjectRef{KindUnit, unitPlatform}},
	} {
		p := PathOf(segmentsOf(t, c.path))
		if p.String() != c.path {
			t.Fatalf("segmentsOf(%q) reads back as %q", c.path, p)
		}
		got, ok := doc.Attribute(p)
		if !ok || got != c.want {
			t.Errorf("Attribute(%s) = %v, %v; want %v", p, got, ok, c.want)
		}
	}
	for _, path := range []string{"units[1]", "workers"} {
		if got, ok := doc.Attribute(PathOf(segmentsOf(t, path))); ok {
			t.Errorf("Attribute(%s) = %v; want no object for a path nothing rendered", path, got)
		}
	}
	if got, ok := doc.Attribute(PathOf(nil)); ok {
		t.Errorf("Attribute of a problem with no location = %v; want no object", got)
	}
}

// TestPathOfKeepsKeysAndIndexesApart reads the engine client's segments: an
// index must become an int and a key a string, whatever either looks like,
// or no Source path would ever match it.
func TestPathOfKeepsKeysAndIndexesApart(t *testing.T) {
	p := PathOf([]engine.Segment{{Key: "a.b"}, {Index: 0, IsIndex: true}, {Key: "0"}, {Key: ""}, {Index: 12, IsIndex: true}})
	want := Path{"a.b", 0, "0", "", 12}
	if !slices.Equal(p, want) {
		t.Fatalf("PathOf = %#v, want %#v", p, want)
	}
	if p := PathOf(nil); p != nil {
		t.Fatalf("PathOf(nil) = %#v, want nil: a problem the engine could not locate has no path", p)
	}
}

// segmentsOf takes apart a path the way the engine client hands it over:
// keys separated by dots, list indexes as [i].
func segmentsOf(t *testing.T, path string) []engine.Segment {
	t.Helper()
	var out []engine.Segment
	for part := range strings.SplitSeq(path, ".") {
		key, indexes, _ := strings.Cut(part, "[")
		out = append(out, engine.Segment{Key: key})
		if indexes == "" {
			continue
		}
		for index := range strings.SplitSeq(strings.TrimSuffix(indexes, "]"), "][") {
			i, err := strconv.Atoi(index)
			if err != nil {
				t.Fatalf("%q: index %q: %v", path, index, err)
			}
			out = append(out, engine.Segment{Index: i, IsIndex: true})
		}
	}
	return out
}

// TestEveryReferenceInADocumentIsTheOperators holds every rendered document to
// the invariant checkReferences enforces: a ${NAME} appears only as the whole
// of a value, and names a store entry of a Secret key the document declares
// in Refs, which the secret sync fills, or of a provisioned credential it
// declares in Provisioned, which the engine's provisioning fills. Anything
// else would be resolved by the engine from its own store or environment.
func TestEveryReferenceInADocumentIsTheOperators(t *testing.T) {
	for _, c := range companyCases() {
		t.Run(c.name, func(t *testing.T) {
			in := c.input(t)
			doc, err := Company(in)
			if err != nil {
				t.Fatal(err)
			}
			declared := map[string]bool{}
			for _, k := range doc.Refs {
				declared["${"+in.StoreName(k)+"}"] = true
			}
			for _, name := range doc.Provisioned {
				declared["${"+name+"}"] = true
			}
			var tree any
			if err := yaml.Unmarshal(doc.YAML, &tree); err != nil {
				t.Fatal(err)
			}
			var walk func(at string, v any)
			walk = func(at string, v any) {
				switch v := v.(type) {
				case string:
					if reference.MatchString(v) && !declared[v] {
						t.Errorf("%s holds %q, which is not a reference to a declared Secret key", at, v)
					}
				case []any:
					for i, item := range v {
						walk(at+"["+strconv.Itoa(i)+"]", item)
					}
				case map[string]any:
					for key, item := range v {
						if reference.MatchString(key) {
							t.Errorf("%s has the key %q", at, key)
						}
						walk(at+"."+key, item)
					}
				}
			}
			walk("", tree)
		})
	}
}

// providerClaudeCode names the LLMProvider claudeCodeProvider makes.
const providerClaudeCode = "claude-code"

// claudeCodeProvider is a provider of Claude Code on a headless token, placed in
// the Company's default cell.
func claudeCodeProvider() v1alpha1.LLMProvider {
	return v1alpha1.LLMProvider{
		Namespace: testNamespace,
		Name:      providerClaudeCode,
		Spec: v1alpha1.LLMProviderSpec{
			CompanyRef:          v1alpha1.CompanyReference{Name: sampleCompany},
			LLMProviderSettings: v1alpha1.LLMProviderSettings{Harness: v1alpha1.HarnessClaudeCode, Model: modelSonnet},
			Auth: v1alpha1.HarnessAuth{
				TokenSecretRef: v1alpha1.SecretKeyReference{Name: providerClaudeCode, Key: "oauthToken"},
			},
		},
	}
}

// connectionPager is the connection withModule makes, and its Integration.
const connectionPager = "pager"

// withModule connects a module with one setting.
func withModule(in *Input, setting *v1alpha1.ModuleSetting) {
	in.Integrations = append(in.Integrations, v1alpha1.Integration{
		Name: connectionPager,
		Spec: v1alpha1.IntegrationSpec{Module: v1alpha1.ModuleIntegration{
			Name: connectionPager, Settings: []v1alpha1.ModuleSetting{*setting},
		}},
	})
}
