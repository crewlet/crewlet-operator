package crd_test

import (
	"math"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"

	v1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

func TestUnitValidation(t *testing.T) {
	rename := func(name string) func(*v1.Unit) {
		return func(u *v1.Unit) { u.Name = name }
	}
	runCreateCases(t, unit, []createCase[*v1.Unit]{
		{name: "minimal unit is accepted"},
		{
			name: "a unit with every field is accepted",
			mutate: func(u *v1.Unit) {
				u.Spec.DisplayName = "Platform Engineering"
				u.Spec.Type = v1.UnitTypeSquad
				u.Spec.ParentRef = v1.LocalObjectReference{Name: "engineering"}
				u.Spec.LeadRef = v1.LocalObjectReference{Name: seatHandle}
				u.Spec.Goals = []string{"p99 under 200ms"}
				u.Spec.Channel = unitName
				u.Spec.Project = containerKey
				u.Spec.Space = containerKey
				u.Spec.MCP = []v1.MCPCredentials{mcpCredentials(linearServer), mcpCredentials(sentryServer)}
				u.Spec.MCPLimits = []v1.MCPLimit{
					{Name: sentryServer, Enabled: new(false)},
					{Name: linearServer, Tools: []v1.MCPToolLimit{
						{Tool: "create_issue", Level: v1.MCPLimitLevelApprove},
						{Tool: "delete_issue", Level: v1.MCPLimitLevelBlocked},
					}},
				}
			},
		},
		{
			name:   "a limit holding nothing back is refused",
			mutate: func(u *v1.Unit) { u.Spec.MCPLimits = []v1.MCPLimit{{Name: linearServer}} },
			want:   msgLimitHoldsNothing,
		},
		{
			name:   "a limit that turns a server on is refused",
			mutate: func(u *v1.Unit) { u.Spec.MCPLimits = []v1.MCPLimit{{Name: linearServer, Enabled: new(true)}} },
			want:   msgLimitTurnsOn,
		},
		{
			name: "a limit at Allow is refused",
			mutate: func(u *v1.Unit) {
				u.Spec.MCPLimits = []v1.MCPLimit{{Name: linearServer, Tools: []v1.MCPToolLimit{
					{Tool: "create_issue", Level: "Allow"},
				}}}
			},
			want: "spec.mcpLimits[0].tools[0].level: Unsupported value",
		},
		{
			name: "a limited tool named with a space is refused",
			mutate: func(u *v1.Unit) {
				u.Spec.MCPLimits = []v1.MCPLimit{{Name: linearServer, Tools: []v1.MCPToolLimit{
					{Tool: "create issue", Level: v1.MCPLimitLevelBlocked},
				}}}
			},
			want: "spec.mcpLimits[0].tools[0].tool in body should match",
		},
		{
			name: "one tool limited twice is refused",
			mutate: func(u *v1.Unit) {
				u.Spec.MCPLimits = []v1.MCPLimit{{Name: linearServer, Tools: []v1.MCPToolLimit{
					{Tool: "archive_issue", Level: v1.MCPLimitLevelBlocked},
					{Tool: "archive_issue", Level: v1.MCPLimitLevelApprove},
				}}}
			},
			want: "spec.mcpLimits[0].tools[1]: Duplicate value",
		},
		{
			name: "limits on one server twice are refused",
			mutate: func(u *v1.Unit) {
				off := v1.MCPLimit{Name: linearServer, Enabled: new(false)}
				u.Spec.MCPLimits = []v1.MCPLimit{off, off}
			},
			want: msgDuplicate,
		},
		// The name is the Crewlet unit id, less the '_' no Kubernetes name
		// can hold: ^[a-z][a-z0-9-]{0,63}$.
		{name: "a name that starts with a digit is refused", mutate: rename("1platform"), want: msgUnitID},
		{name: "a name with a dot is refused", mutate: rename("platform.eu"), want: msgUnitID},
		{name: "a name of 65 characters is refused", mutate: rename("p" + strings.Repeat("a", 64)), want: msgUnitID},
		{name: "a name of 64 characters is accepted", mutate: rename("p" + strings.Repeat("a", 63))},
		{name: "a name with an underscore is refused", mutate: rename("platform_eu"), want: msgUnitID},
		{
			name: "credentials for one server twice are refused",
			mutate: func(u *v1.Unit) {
				u.Spec.MCP = []v1.MCPCredentials{mcpCredentials(linearServer), mcpCredentials(linearServer)}
			},
			want: msgDuplicate,
		},
		{
			name:   "a project that is not a container key is refused",
			mutate: func(u *v1.Unit) { u.Spec.Project = "platform-engineering" },
			want:   "spec.project",
		},
		{
			name:   "a space that is not a container key is refused",
			mutate: func(u *v1.Unit) { u.Spec.Space = "Plat" },
			want:   msgContainerKey,
		},
		{
			name: "two credentials differing only in case are refused",
			mutate: func(u *v1.Unit) {
				c := mcpCredentials(linearServer)
				c.Env = append(c.Env, v1.MCPCredentialValue{
					Name: headerLower, ValueFrom: fromSecret("platform-linear", headerLower),
				})
				u.Spec.MCP = []v1.MCPCredentials{c}
			},
			want: msgHeaderCase,
		},
		{
			name:   "an unknown unit type is refused",
			mutate: func(u *v1.Unit) { u.Spec.Type = "Tribe" },
			want:   `Unsupported value: "Tribe"`,
		},
		{
			name: "a setting as a literal value beside a credential is accepted",
			mutate: func(u *v1.Unit) {
				c := mcpCredentials(sentryServer)
				c.Env = append(c.Env, v1.MCPCredentialValue{Name: "SENTRY_HOST", Value: new("sentry.example.com")})
				u.Spec.MCP = []v1.MCPCredentials{c}
			},
		},
		{
			name: "a literal value under a credential's name is refused",
			mutate: func(u *v1.Unit) {
				u.Spec.MCP = []v1.MCPCredentials{{Name: sentryServer, Env: []v1.MCPCredentialValue{
					{Name: "SENTRY_AUTH_TOKEN", Value: new("sntrys-literal")},
				}}}
			},
			want: msgLiteralCredential,
		},
	})
}

// fullAgent sets every field an agent seat may have to a valid value.
func fullAgent(s *v1.Seat) {
	s.Spec.Handle = seatHandle
	s.Spec.DisplayName = "Ana"
	s.Spec.Title = "Platform Engineer"
	s.Spec.Email = "ana@nimbus.example"
	s.Spec.UnitRef = v1.LocalObjectReference{Name: unitName}
	s.Spec.Goal = "Keep CI green."
	s.Spec.Manages = []v1.ManagedReference{{Name: "bob"}, {Kind: v1.ManagedKindUnit, Name: "bob"}}
	s.Spec.TokenBudget = v1.TokenBudget{Day: 300_000, Week: 1_000_000}
	s.Spec.LLM = v1.SeatLLM{
		Default: append(providers(providerName),
			v1.LLMProviderReference{Kind: v1.LLMProviderKindPlatform, Name: providerName}),
		Review: providers(providerName),
	}
	s.Spec.MCP = []v1.MCPCredentials{mcpCredentials(linearServer)}
	s.Spec.MCPLimits = []v1.MCPLimit{{Name: linearServer, Tools: []v1.MCPToolLimit{
		{Tool: "delete_issue", Level: v1.MCPLimitLevelBlocked},
	}}}
	s.Spec.Sandbox = v1.SeatSandbox{
		MaxTurns:          new(int32(0)),
		HoldCheckSeconds:  3600,
		MaxConcurrentRuns: 4,
		Concurrency:       v1.RunConcurrencyAuto,
		MCPServerRefs:     []v1.LocalObjectReference{{Name: "github"}},
	}
	s.Spec.Placement = v1.SeatPlacement{Pool: poolName}
	s.Spec.Paused = new(true)
	s.Spec.PauseReason = "Deploy freeze until the incident review"
	s.Spec.StopRunning = new(true)
	s.Spec.Integrations = v1.SeatIntegrations{
		Slack: v1.SlackSeatIntegration{Enabled: new(true), CredentialsSecretRef: v1.SecretReference{Name: "ana-slack"}},
		GitHub: v1.GitHubSeatIntegration{
			Enabled: new(true),
			Permissions: v1.GitHubPermissions{
				Contents:     v1.GitHubPermissionRead,
				Issues:       v1.GitHubPermissionWrite,
				PullRequests: v1.GitHubPermissionWrite,
			},
			Repos: []string{"nimbus-hq/nimbuscore"},
			App: v1.GitHubApp{
				ID:                   1234567,
				Slug:                 "nimbus-ana",
				InstallationID:       89012345,
				CredentialsSecretRef: v1.SecretReference{Name: "ana-github-app"},
			},
		},
	}
}

// contactOnly makes c the seat's whole contact.
func contactOnly(c *v1.SeatContact) func(*v1.Seat) {
	return func(s *v1.Seat) { s.Spec.Contact = *c }
}

func TestSeatValidation(t *testing.T) {
	rename := func(name string) func(*v1.Seat) {
		return func(s *v1.Seat) { s.Name = name }
	}
	// asHuman makes the seat a valid human seat, then applies change.
	asHuman := func(change func(*v1.Seat)) func(*v1.Seat) {
		return func(s *v1.Seat) {
			s.Spec.Kind = v1.SeatKindHuman
			s.Spec.Contact = v1.SeatContact{GitHubLogin: "jane"}
			change(s)
		}
	}
	nothing := func(*v1.Seat) {}

	runCreateCases(t, seat, []createCase[*v1.Seat]{
		{name: "minimal agent seat is accepted"},
		{name: "an agent seat with every field is accepted", mutate: fullAgent},

		// Without spec.handle the name is the handle.
		{name: "a name with a dot and no handle is refused", mutate: rename("ana.b"), want: msgSeatName},
		{
			name:   "a name of 64 characters and no handle is refused",
			mutate: rename("a" + strings.Repeat("n", 63)),
			want:   msgSeatName,
		},
		{
			name: "a name that is no handle is accepted with a handle",
			mutate: func(s *v1.Seat) {
				s.Name = "ana.b"
				s.Spec.Handle = "ana-b"
			},
		},
		{
			name:   "a handle outside the grammar is refused",
			mutate: func(s *v1.Seat) { s.Spec.Handle = "-ana" },
			want:   "spec.handle",
		},

		// Kinds.
		{name: "a human seat with contact is accepted", mutate: asHuman(nothing)},
		{
			// A person who works only through the dashboard has no chat
			// account to name; on Slack Crewlet advises
			// rather than refuses, and on Chatlet says nothing.
			name:   "a human seat without contact is accepted",
			mutate: func(s *v1.Seat) { s.Spec.Kind = v1.SeatKindHuman },
		},
		{
			name:   "contact on an agent seat is refused",
			mutate: func(s *v1.Seat) { s.Spec.Contact = v1.SeatContact{SlackUserID: "U0ANA"} },
			want:   msgAgentContact,
		},
		// A title is one line that is not blank, as Crewlet holds it.
		{
			name:   "a title on a human seat is accepted",
			mutate: asHuman(func(s *v1.Seat) { s.Spec.Title = "Founder" }),
		},
		{
			name:   "a title of 100 characters is accepted",
			mutate: func(s *v1.Seat) { s.Spec.Title = strings.Repeat("é", 100) },
		},
		{
			name:   "a title of 101 characters is refused",
			mutate: func(s *v1.Seat) { s.Spec.Title = strings.Repeat("é", 101) },
			want:   msgSeatTitle,
		},
		{
			name:   "a blank title is refused",
			mutate: func(s *v1.Seat) { s.Spec.Title = " \u00a0 " },
			want:   msgSeatTitle,
		},
		{
			name:   "a title of two lines is refused",
			mutate: func(s *v1.Seat) { s.Spec.Title = "Engineer\nand on call" },
			want:   msgSeatTitle,
		},
		{
			name:   "a title broken by a line separator is refused",
			mutate: func(s *v1.Seat) { s.Spec.Title = "Engineer\u2028and on call" },
			want:   msgSeatTitle,
		},
		{
			name:   "availability on an agent seat is refused",
			mutate: func(s *v1.Seat) { s.Spec.Availability = "CET business hours" },
			want:   msgAgentContact,
		},

		// Contact accounts, each in its platform's own form.
		{
			name: "a human seat with every contact account is accepted",
			mutate: asHuman(func(s *v1.Seat) {
				s.Spec.Contact = v1.SeatContact{
					SlackUserID:      "U0FOUNDER",
					AtlassianAccount: "557058:f58131cb-b67d-43c7-b30d-6b58d40bd077",
					GitHubLogin:      "Jane-Founder",
					GitLabUsername:   "Jane.Doe_2-x",
				}
			}),
		},
		{
			name: "accounts at two connected modules are accepted",
			mutate: asHuman(contactOnly(&v1.SeatContact{Accounts: []v1.SeatModuleAccount{
				{Connection: modulePager, Account: "Jane Doe"}, {Connection: modulePagerUS, Account: "P-1042"},
			}})),
		},
		{
			name: "two accounts at one connected module are refused",
			mutate: asHuman(contactOnly(&v1.SeatContact{Accounts: []v1.SeatModuleAccount{
				{Connection: modulePager, Account: "P-1"}, {Connection: modulePager, Account: "P-2"},
			}})),
			want: msgDuplicate,
		},
		{
			name: "an account at a module written as a reference is refused",
			mutate: asHuman(contactOnly(&v1.SeatContact{Accounts: []v1.SeatModuleAccount{
				{Connection: modulePager, Account: "${JANE_PAGER}"},
			}})),
			want: "account may not hold ${",
		},
		{
			name:   "a Slack member id in lowercase is refused",
			mutate: asHuman(contactOnly(&v1.SeatContact{SlackUserID: "u0founder"})),
			want:   msgSlackUserID,
		},
		{
			name:   "a GitHub login with an underscore is refused",
			mutate: asHuman(contactOnly(&v1.SeatContact{GitHubLogin: "jane_founder"})),
			want:   msgGitHubLogin,
		},
		{
			name:   "a GitHub login of 40 characters is refused",
			mutate: asHuman(contactOnly(&v1.SeatContact{GitHubLogin: strings.Repeat("j", 40)})),
			want:   "spec.contact.githubLogin: Too long",
		},
		{
			name:   "an Atlassian Cloud account id of 24 hexadecimal digits is accepted",
			mutate: asHuman(contactOnly(&v1.SeatContact{AtlassianAccount: "5b10ac8d82e05b22cc7d4ef5"})),
		},
		{
			// A Data Center username: the render, not the API, knows
			// whether the company's Jira and Confluence are on Cloud.
			name:   "an Atlassian Data Center username with a dot is accepted",
			mutate: asHuman(contactOnly(&v1.SeatContact{AtlassianAccount: "jane.doe"})),
		},
		{
			name:   "an Atlassian Data Center username that is an address is accepted",
			mutate: asHuman(contactOnly(&v1.SeatContact{AtlassianAccount: "jane.doe@acme.example"})),
		},
		{
			name:   "an Atlassian account with a space is refused",
			mutate: asHuman(contactOnly(&v1.SeatContact{AtlassianAccount: "jane doe"})),
			want:   msgAtlassianAccount,
		},
		{
			name:   "an Atlassian account written as a reference is refused",
			mutate: asHuman(contactOnly(&v1.SeatContact{AtlassianAccount: "${JANE_ATLASSIAN}"})),
			want:   msgAtlassianReference,
		},
		{
			name:   "an Atlassian account holding a reference is refused",
			mutate: asHuman(contactOnly(&v1.SeatContact{AtlassianAccount: "jane-${SUFFIX}"})),
			want:   msgAtlassianReference,
		},
		{
			name:   "an Atlassian account with a dollar sign alone is accepted",
			mutate: asHuman(contactOnly(&v1.SeatContact{AtlassianAccount: "svc$jira"})),
		},
		{
			name:   "an Atlassian account of 255 characters is accepted",
			mutate: asHuman(contactOnly(&v1.SeatContact{AtlassianAccount: strings.Repeat("a", 255)})),
		},
		{
			name:   "an Atlassian account of 256 characters is refused",
			mutate: asHuman(contactOnly(&v1.SeatContact{AtlassianAccount: strings.Repeat("a", 256)})),
			want:   "spec.contact.atlassianAccount: Too long",
		},
		{
			name:   "a GitLab username of one character is accepted",
			mutate: asHuman(contactOnly(&v1.SeatContact{GitLabUsername: "j"})),
		},
		{
			name:   "a GitLab username starting with a dot is accepted",
			mutate: asHuman(contactOnly(&v1.SeatContact{GitLabUsername: ".jane"})),
		},
		{
			name:   "a GitLab username starting with a hyphen is refused",
			mutate: asHuman(contactOnly(&v1.SeatContact{GitLabUsername: "-jane"})),
			want:   msgGitLabUsername,
		},
		{
			name:   "a GitLab username ending with a dot is refused",
			mutate: asHuman(contactOnly(&v1.SeatContact{GitLabUsername: "jane."})),
			want:   msgGitLabUsername,
		},
		{
			name:   "a GitLab username written as a mention is refused",
			mutate: asHuman(contactOnly(&v1.SeatContact{GitLabUsername: "@jane"})),
			want:   msgGitLabUsername,
		},
		{
			name:   "a GitLab username of 255 characters is accepted",
			mutate: asHuman(contactOnly(&v1.SeatContact{GitLabUsername: strings.Repeat("j", 255)})),
		},
		{
			name:   "a GitLab username of 256 characters is refused",
			mutate: asHuman(contactOnly(&v1.SeatContact{GitLabUsername: strings.Repeat("j", 256)})),
			want:   "spec.contact.gitlabUsername: Too long",
		},
		{
			name:   "llm on a human seat is refused",
			mutate: asHuman(func(s *v1.Seat) { s.Spec.LLM = v1.SeatLLM{Default: providers(providerName)} }),
			want:   msgHumanForbidden,
		},
		{
			name:   "a token budget on a human seat is refused",
			mutate: asHuman(func(s *v1.Seat) { s.Spec.TokenBudget = v1.TokenBudget{Day: 1} }),
			want:   msgHumanForbidden,
		},
		{
			name:   "mcp on a human seat is refused",
			mutate: asHuman(func(s *v1.Seat) { s.Spec.MCP = []v1.MCPCredentials{mcpCredentials(linearServer)} }),
			want:   msgHumanForbidden,
		},
		{
			name:   "mcpLimits on a human seat are refused",
			mutate: asHuman(func(s *v1.Seat) { s.Spec.MCPLimits = []v1.MCPLimit{{Name: linearServer, Enabled: new(false)}} }),
			want:   msgHumanForbidden,
		},
		{
			name:   "a sandbox on a human seat is refused",
			mutate: asHuman(func(s *v1.Seat) { s.Spec.Sandbox = v1.SeatSandbox{MaxTurns: new(int32(48))} }),
			want:   msgHumanForbidden,
		},
		{
			name:   "a round cap of any size is accepted",
			mutate: func(s *v1.Seat) { s.Spec.Sandbox = v1.SeatSandbox{MaxTurns: new(int32(math.MaxInt32))} },
		},
		{
			name:   "a negative round cap is refused",
			mutate: func(s *v1.Seat) { s.Spec.Sandbox = v1.SeatSandbox{MaxTurns: new(int32(-1))} },
			want:   "spec.sandbox.maxTurns in body should be greater than or equal to 0",
		},
		{
			name:   "a seat's hold check under a minute is refused",
			mutate: func(s *v1.Seat) { s.Spec.Sandbox = v1.SeatSandbox{HoldCheckSeconds: 59} },
			want:   "spec.sandbox.holdCheckSeconds in body should be greater than or equal to 60",
		},
		{
			name:   "a run concurrency outside the set is refused",
			mutate: func(s *v1.Seat) { s.Spec.Sandbox = v1.SeatSandbox{Concurrency: "Adaptive"} },
			want:   `spec.sandbox.concurrency: Unsupported value: "Adaptive"`,
		},
		{
			name:   "a seat's hold check past a day is refused",
			mutate: func(s *v1.Seat) { s.Spec.Sandbox = v1.SeatSandbox{HoldCheckSeconds: 86401} },
			want:   "spec.sandbox.holdCheckSeconds in body should be less than or equal to 86400",
		},
		{
			name:   "a sandbox with a browser is accepted",
			mutate: func(s *v1.Seat) { s.Spec.Sandbox = v1.SeatSandbox{Browser: new(true)} },
		},
		{
			name:   "a browser on a human seat is refused",
			mutate: asHuman(func(s *v1.Seat) { s.Spec.Sandbox = v1.SeatSandbox{Browser: new(true)} }),
			want:   msgHumanForbidden,
		},
		{
			name:   "a sandbox holding fewer than one run at once is refused",
			mutate: func(s *v1.Seat) { s.Spec.Sandbox = v1.SeatSandbox{MaxConcurrentRuns: -1} },
			want:   "spec.sandbox.maxConcurrentRuns in body should be greater than or equal to 1",
		},
		{
			name: "integrations on a human seat are refused",
			mutate: asHuman(func(s *v1.Seat) {
				s.Spec.Integrations.Slack = v1.SlackSeatIntegration{
					Enabled: new(true), CredentialsSecretRef: v1.SecretReference{Name: "jane-slack"},
				}
			}),
			want: msgHumanForbidden,
		},
		{
			// A person signs in to Google Analytics as themselves: the engine
			// gives a Human seat no growth identity.
			name: "Google Analytics access on a human seat is refused",
			mutate: asHuman(func(s *v1.Seat) {
				s.Spec.Integrations.GoogleAnalytics = v1.GoogleAnalyticsSeatIntegration{
					Enabled: new(true), Properties: []string{"123456789"},
				}
			}),
			want: msgHumanForbidden,
		},
		{
			// The engine holds an agent's AdMob access alone: a person signs
			// in to AdMob as themselves.
			name: "AdMob access on a human seat is refused",
			mutate: asHuman(func(s *v1.Seat) {
				s.Spec.Integrations.AdMob = v1.AdMobSeatIntegration{
					Enabled: new(true), Accounts: []string{"pub-1234567890123456"},
				}
			}),
			want: msgHumanForbidden,
		},
		{
			// The engine holds an agent's AdSense access alone: a person signs
			// in to AdSense as themselves.
			name: "AdSense access on a human seat is refused",
			mutate: asHuman(func(s *v1.Seat) {
				s.Spec.Integrations.AdSense = v1.AdSenseSeatIntegration{
					Enabled: new(true), Accounts: []string{"pub-1234567890123456"},
				}
			}),
			want: msgHumanForbidden,
		},
		{
			// A person signs in to Google Ads as themselves: the engine gives
			// a Human seat no growth identity.
			name: "Google Ads access on a human seat is refused",
			mutate: asHuman(func(s *v1.Seat) {
				s.Spec.Integrations.GoogleAds = v1.GoogleAdsSeatIntegration{
					Enabled: new(true), Customers: []string{"1234567890"},
				}
			}),
			want: msgHumanForbidden,
		},
		{
			// A person signs in to Play Console as themselves: the engine
			// gives a Human seat no growth identity.
			name: "Google Play access on a human seat is refused",
			mutate: asHuman(func(s *v1.Seat) {
				s.Spec.Integrations.GooglePlay = v1.GooglePlaySeatIntegration{
					Enabled: new(true), Apps: []string{playApp},
				}
			}),
			want: msgHumanForbidden,
		},
		{
			// A person signs in to Search Console as themselves: the engine
			// gives a Human seat no growth identity.
			name: "Search Console access on a human seat is refused",
			mutate: asHuman(func(s *v1.Seat) {
				s.Spec.Integrations.SearchConsole = v1.SearchConsoleSeatIntegration{
					Enabled: new(true), Sites: []string{"sc-domain:example.com"},
				}
			}),
			want: msgHumanForbidden,
		},
		{
			name:   "behavioral guidelines on a human seat are refused",
			mutate: asHuman(func(s *v1.Seat) { s.Spec.BehavioralGuidelines = []string{"Be kind."} }),
			want:   msgHumanForbidden,
		},
		{
			name:   "a project on a human seat is refused",
			mutate: asHuman(func(s *v1.Seat) { s.Spec.Project = "LEAD" }),
			want:   msgHumanForbidden,
		},
		{
			name:   "a space on a human seat is refused",
			mutate: asHuman(func(s *v1.Seat) { s.Spec.Space = "LEAD" }),
			want:   msgHumanForbidden,
		},
		{
			name:   "placement on a human seat is refused",
			mutate: asHuman(func(s *v1.Seat) { s.Spec.Placement = v1.SeatPlacement{Pool: v1.DataPool} }),
			want:   msgHumanForbidden,
		},
		{
			name:   "paused on a human seat is refused",
			mutate: asHuman(func(s *v1.Seat) { s.Spec.Paused = new(false) }),
			want:   msgHumanForbidden,
		},

		// Pauses.
		{name: "a seat asked to run is accepted", mutate: func(s *v1.Seat) { s.Spec.Paused = new(false) }},
		{
			name:   "a pause reason without a pause is refused",
			mutate: func(s *v1.Seat) { s.Spec.PauseReason = "Deploy freeze" },
			want:   msgPauseDetails,
		},
		{
			name: "a pause reason on a seat asked to run is refused",
			mutate: func(s *v1.Seat) {
				s.Spec.Paused = new(false)
				s.Spec.PauseReason = "Deploy freeze"
			},
			want: msgPauseDetails,
		},
		{
			name:   "stopRunning without a pause is refused",
			mutate: func(s *v1.Seat) { s.Spec.StopRunning = new(false) },
			want:   msgPauseDetails,
		},
		{
			name: "a pause reason of the engine's bound in characters is accepted",
			mutate: func(s *v1.Seat) {
				s.Spec.Paused = new(true)
				s.Spec.PauseReason = strings.Repeat("é", 500)
			},
		},
		{
			name: "a pause reason past the engine's bound is refused",
			mutate: func(s *v1.Seat) {
				s.Spec.Paused = new(true)
				s.Spec.PauseReason = strings.Repeat("é", 501)
			},
			want: "spec.pauseReason: Too long",
		},

		// Placement, models, credentials.
		{
			// Whether the Company declares the pool is the render's to
			// say; the API server sees one object at a time.
			name:   "the data pool is accepted",
			mutate: func(s *v1.Seat) { s.Spec.Placement = v1.SeatPlacement{Pool: v1.DataPool} },
		},
		{
			name:   "a pool that is not a DNS label is refused",
			mutate: func(s *v1.Seat) { s.Spec.Placement = v1.SeatPlacement{Pool: "General_Pool"} },
			want:   msgPoolName,
		},
		{
			name:   "a pool name of 21 characters is refused",
			mutate: func(s *v1.Seat) { s.Spec.Placement = v1.SeatPlacement{Pool: strings.Repeat("p", 21)} },
			want:   "may not be more than 20 bytes",
		},
		{
			name:   "a provider twice in one chain is refused",
			mutate: func(s *v1.Seat) { s.Spec.LLM = v1.SeatLLM{Review: providers("haiku", "haiku")} },
			want:   "a provider may appear only once in a chain",
		},
		{
			name:   "a provider twice in the intake chain is refused",
			mutate: func(s *v1.Seat) { s.Spec.LLM = v1.SeatLLM{Intake: providers("haiku", "haiku")} },
			want:   "a provider may appear only once in a chain",
		},
		{
			name: "a fleet alone in a chain is accepted",
			mutate: func(s *v1.Seat) {
				s.Spec.LLM = v1.SeatLLM{
					Default: []v1.LLMProviderReference{{Kind: v1.LLMProviderKindFleet, Name: fleetOpus}},
					Review:  []v1.LLMProviderReference{{Kind: v1.LLMProviderKindFleet, Name: v1.DefaultLLMFleet}},
				}
			},
		},
		{
			name: "a fleet beside a provider in a chain is refused",
			mutate: func(s *v1.Seat) {
				s.Spec.LLM = v1.SeatLLM{Review: append(providers("haiku"),
					v1.LLMProviderReference{Kind: v1.LLMProviderKindFleet, Name: fleetOpus})}
			},
			want: "a fleet stands alone",
		},
		{
			name: "credentials for one server twice are refused",
			mutate: func(s *v1.Seat) {
				s.Spec.MCP = []v1.MCPCredentials{mcpCredentials(linearServer), mcpCredentials(linearServer)}
			},
			want: msgDuplicate,
		},
		{
			name:   "a project that is not a container key is refused",
			mutate: func(s *v1.Seat) { s.Spec.Project = "lead" },
			want:   msgContainerKey,
		},
		{
			name:   "a space of 11 characters is refused",
			mutate: func(s *v1.Seat) { s.Spec.Space = "LEADERSHIP1" },
			want:   "spec.space",
		},
		{
			name: "an MCP credential that is no header or variable name is refused",
			mutate: func(s *v1.Seat) {
				c := mcpCredentials(linearServer)
				c.Env[0].Name = "Bad Header"
				s.Spec.MCP = []v1.MCPCredentials{c}
			},
			want: "spec.mcp[0].env[0].name",
		},
		{
			name: "a seat's own setting as a literal value is accepted",
			mutate: func(s *v1.Seat) {
				s.Spec.MCP = []v1.MCPCredentials{{Name: slackServer, Env: []v1.MCPCredentialValue{
					slackChannelsCache(seatHandle),
				}}}
			},
		},
		{
			name: "a literal value under a credential's name is refused",
			mutate: func(s *v1.Seat) {
				s.Spec.MCP = []v1.MCPCredentials{{Name: slackServer, Env: []v1.MCPCredentialValue{
					{Name: envSlackBot, Value: new("xoxb-literal")},
				}}}
			},
			want: msgLiteralCredential,
		},
		{
			name: "a literal Authorization header is refused",
			mutate: func(s *v1.Seat) {
				c := mcpCredentials(linearServer)
				c.Env[0] = v1.MCPCredentialValue{Name: headerAuthorization, Value: new("Bearer literal")}
				s.Spec.MCP = []v1.MCPCredentials{c}
			},
			want: msgLiteralCredential,
		},
		{
			name: "a value and a valueFrom together are refused",
			mutate: func(s *v1.Seat) {
				cache := slackChannelsCache(seatHandle)
				cache.ValueFrom = fromSecret("ana-slack", "cache")
				s.Spec.MCP = []v1.MCPCredentials{{Name: slackServer, Env: []v1.MCPCredentialValue{cache}}}
			},
			want: msgEnvExactlyOne,
		},
		{
			name:   "a repository that is not owner/name is refused",
			mutate: func(s *v1.Seat) { s.Spec.Integrations.GitHub.Repos = []string{"nimbuscore"} },
			want:   "spec.integrations.github.repos[0]",
		},
		{
			name: "workflows beside contents Write is accepted",
			mutate: func(s *v1.Seat) {
				p := onGitHub(s)
				p.Contents, p.Workflows = v1.GitHubPermissionWrite, v1.GitHubPermissionWrite
			},
		},
		{
			name:   "workflows without contents is accepted, as GitHub allows",
			mutate: func(s *v1.Seat) { onGitHub(s).Workflows = v1.GitHubPermissionWrite },
		},
		{
			name: "workflows Read is refused",
			mutate: func(s *v1.Seat) {
				p := onGitHub(s)
				p.Contents, p.Workflows = v1.GitHubPermissionWrite, v1.GitHubPermissionRead
			},
			want: "workflows is offered by GitHub as Write alone",
		},
		{
			name:   "a permission level GitHub does not define is refused",
			mutate: func(s *v1.Seat) { onGitHub(s).Checks = "Admin" },
			want:   `spec.integrations.github.permissions.checks: Unsupported value: "Admin"`,
		},
		{
			name: "a GitHub block without enabled is refused",
			mutate: func(s *v1.Seat) {
				s.Spec.Integrations.GitHub.Permissions.Contents = v1.GitHubPermissionRead
			},
			want: "spec.integrations.github.enabled: Required value",
		},
		{
			name: "a GitHub block turned off keeps its access",
			mutate: func(s *v1.Seat) {
				onGitHub(s).Contents = v1.GitHubPermissionWrite
				s.Spec.Integrations.GitHub.Enabled = new(false)
			},
		},
	})
}

// TestSeatEmptyScopesAreNoScope proves an empty list reads as no list at all,
// as Crewlet reads it: a seat on Jira with `projects: []` and no project role
// holds product access only, and a Confluence spaceRole beside
// `operations: []` is one grant, not two. Only an unstructured object can
// send an empty list, since the typed client omits one.
func TestSeatEmptyScopesAreNoScope(t *testing.T) {
	namespace := newNamespace(t)
	content, err := runtime.DefaultUnstructuredConverter.ToUnstructured(seat(namespace, "scoped"))
	if err != nil {
		t.Fatal(err)
	}
	obj := &unstructured.Unstructured{Object: content}
	obj.SetGroupVersionKind(v1.GroupVersion.WithKind("Seat"))
	integrations := map[string]any{
		"jira": map[string]any{"enabled": true, "projects": []any{}},
		"confluence": map[string]any{
			"enabled": true, "spaceRole": spaceRoleID, "operations": []any{}, "spaces": []any{spaceENG},
		},
	}
	if err := unstructured.SetNestedMap(obj.Object, integrations, "spec", "integrations"); err != nil {
		t.Fatal(err)
	}
	expect(t, k8sClient.Create(ctx, obj), "")
}

// TestSeatEmptySandboxIsRefused proves a Seat's spec.sandbox written as {}
// is refused: every agent seat's executor runs in a box whether or not the
// seat says anything of it, so an empty block would read as a switch that
// switches nothing. Only an unstructured object can send one, since the
// typed client omits a sandbox that sets nothing.
func TestSeatEmptySandboxIsRefused(t *testing.T) {
	namespace := newNamespace(t)
	content, err := runtime.DefaultUnstructuredConverter.ToUnstructured(seat(namespace, "coder"))
	if err != nil {
		t.Fatal(err)
	}
	obj := &unstructured.Unstructured{Object: content}
	obj.SetGroupVersionKind(v1.GroupVersion.WithKind("Seat"))
	if err := unstructured.SetNestedMap(obj.Object, map[string]any{}, "spec", "sandbox"); err != nil {
		t.Fatal(err)
	}
	expect(t, k8sClient.Create(ctx, obj), "spec.sandbox: Invalid value")
	if err := unstructured.SetNestedField(obj.Object, int64(48), "spec", "sandbox", "maxTurns"); err != nil {
		t.Fatal(err)
	}
	expect(t, k8sClient.Create(ctx, obj), "")
}

// onGitHub turns the seat on at GitHub and returns its permissions to set.
func onGitHub(s *v1.Seat) *v1.GitHubPermissions {
	s.Spec.Integrations.GitHub.Enabled = new(true)
	return &s.Spec.Integrations.GitHub.Permissions
}

func TestSeatHandleIsImmutable(t *testing.T) {
	withHandle := func(s *v1.Seat) { s.Spec.Handle = seatHandle }
	runUpdateCases(t, seat, []updateCase[*v1.Seat]{
		{
			name: "the seat's other fields can change",
			mutate: func(s *v1.Seat) {
				s.Spec.Goal = "A new goal."
				s.Spec.UnitRef = v1.LocalObjectReference{Name: unitName}
			},
		},
		{
			name:   "a handle equal to the name can be written down",
			mutate: func(s *v1.Seat) { s.Spec.Handle = s.Name },
		},
		{
			name:   "a handle other than the name cannot be added",
			mutate: func(s *v1.Seat) { s.Spec.Handle = "someone-else" },
			want:   msgHandleImmutable,
		},
		{
			name:   "a handle cannot change",
			before: withHandle,
			mutate: func(s *v1.Seat) { s.Spec.Handle = "ana2" },
			want:   msgHandleImmutable,
		},
		{
			name:   "a handle other than the name cannot be removed",
			before: withHandle,
			mutate: func(s *v1.Seat) { s.Spec.Handle = "" },
			want:   msgHandleImmutable,
		},
	})
}
