package crd_test

import (
	"fmt"

	"k8s.io/apimachinery/pkg/api/resource"

	v1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// Names the fixtures share. The Secrets they name never exist: the API server
// validates a reference's shape, and whether the Secret is there is the
// operator's question, reported in an object's status.
const (
	companyName   = "nimbus"
	claudeModel   = "claude-sonnet-5"
	providerName  = "anthropic"
	unitName      = "platform"
	seatHandle    = "ana"
	apiKeyKey     = "apiKey"
	webhookHost   = "{{uid}}.hooks.example.com"
	engineImage   = "ghcr.io/crewlet/crewlet:v0.1.0"
	tenantsBucket = "crewlet-tenants"
	tenantsRegion = "eu-central-1"
	githubKeys    = "nimbus-github"
	githubServer  = "https://api.githubcopilot.com/mcp/"
	platformKeyNS = "crewlet-system"
	containerKey  = "PLAT"
	poolName      = "general"
	// The API server's refusals of a number or list past its bound.
	msgBelowZero   = "should be greater than or equal to 0"
	msgBelowOne    = "should be greater than or equal to 1"
	msgPastSixteen = "must have at most 16 items"
	// whiteSpace is a value of white space alone, which every rule that
	// trims refuses as empty.
	whiteSpace = " \t "
)

// Models the OpenCode cases name, which OpenCode reads as <provider>/<model>:
// Anthropic's model on Anthropic's key, and the same model through
// OpenRouter.
const (
	modelViaAnthropic  = "anthropic/claude-sonnet-5"
	modelViaOpenRouter = "openrouter/anthropic/claude-sonnet-5"
)

// modelCopilot is the model the Copilot cases name, in Copilot's own grammar.
const modelCopilot = "claude-sonnet-4.5"

// modelAntigravity is the model the AntigravityCLI cases name, as agy's --model
// takes it.
const modelAntigravity = "gemini-3.6-flash"

// Environment variables the provider cases name: a model provider's key
// some harness's profile reads, a proxy, which is no credential, and the address
// of a gateway Claude Code reads from its environment, which is none either.
const (
	envAnthropicKey = "ANTHROPIC_API_KEY"
	envOpenAIKey    = "OPENAI_API_KEY"
	envProxy        = "HTTPS_PROXY"
	envBaseURL      = "ANTHROPIC_BASE_URL"
)

// kimiModel is a model Kimi Code serves on a metered key.
const kimiModel = "kimi-k2-turbo-preview"

// codexModel is the model the Codex cases name.
const codexModel = "gpt-5"

// grokModel is a model Grok Build serves on an xAI key.
const grokModel = "grok-4.6"

// harnessVariable is the variable of the headless token and of the key Crewlet's
// profile for a harness names (token_env, api_key_env), empty where it names none.
type harnessVariable struct{ headless, key string }

// harnessVariables are the variables of every harness whose profile names one in the
// engine every suite runs, the ones the LLMProvider API's own-variable rule lists.
// TestHarnessSignInFollowsTheEngine reads them from the engine and fails
// while this copy, which the rule's cases are built from, differs.
var harnessVariables = map[v1.Harness]harnessVariable{
	v1.HarnessClaudeCode:     {headless: "CLAUDE_CODE_OAUTH_TOKEN", key: envAnthropicKey},
	v1.HarnessCodex:          {key: "CODEX_API_KEY"},
	v1.HarnessQwenCode:       {key: envOpenAIKey},
	v1.HarnessCopilot:        {key: "COPILOT_GITHUB_TOKEN"},
	v1.HarnessGrok:           {key: "XAI_API_KEY"},
	v1.HarnessMuseCode:       {key: "META_API_KEY"},
	v1.HarnessKimiCode:       {key: "KIMI_MODEL_API_KEY"},
	v1.HarnessAntigravityCLI: {key: "GEMINI_API_KEY"},
}

// modelEnv are the variables each harness's profile reads its model from beside
// its key (api_key_model_env), in the engine every suite runs: Crewlet sets it
// from the provider's model under auth mode APIKey, and the LLMProvider API
// refuses it in env under every mode, as the engine does.
// TestHarnessModelEnvFollowsTheEngine reads them from the engine's profiles and
// fails while this copy, which the rule's cases are built from, differs.
var modelEnv = map[v1.Harness]string{
	v1.HarnessKimiCode: "KIMI_MODEL_NAME",
}

// envSignIn are the harnesses Crewlet's profiles mark env_sign_in in the engine
// every suite runs: a credential-named variable in env signs them in.
// TestHarnessSignInFollowsTheEngine holds it to the engine too.
var envSignIn = []v1.Harness{v1.HarnessHermes, v1.HarnessPi, v1.HarnessOpenCode}

// homeIsolation are the variables Crewlet sets on every call of every harness to
// keep it inside its seat's own home (harnessprofile.HomeIsolation), and
// harnessIsolation those each harness's profile adds for its own configuration
// directory or switch (config_env, work_config_env, isolation_env), in the
// engine every suite runs: the variables the LLMProvider API's isolation rule
// refuses in env. TestHarnessIsolationFollowsTheEngine reads them from the
// engine's refusals and fails while this copy, which the rule's cases are
// built from, differs.
var (
	homeIsolation    = []string{"HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME", "TMPDIR"}
	harnessIsolation = map[v1.Harness][]string{
		v1.HarnessClaudeCode: {"CLAUDE_CONFIG_DIR", "CLAUDE_CODE_DISABLE_CLAUDE_MDS", "CLAUDE_CODE_DISABLE_AUTO_MEMORY"},
		v1.HarnessCodex:      {"CODEX_HOME", "CODEX_SQLITE_HOME"},
		v1.HarnessOpenCode:   {"OPENCODE_CONFIG_DIR", "OPENCODE_CONFIG_PROJECT_DISABLE"},
		v1.HarnessKimiCode:   {"KIMI_CODE_HOME"},
		v1.HarnessHermes:     {"HERMES_HOME"},
		v1.HarnessPi:         {"PI_CODING_AGENT_DIR"},
	}
)

// subscriptionEnv are the variables each harness's profile sets under auth.mode
// subscription alone, after env, to point it at the login its seat's home
// holds (subscription_env), in the engine every suite runs: the variables the
// LLMProvider API's subscription rule refuses in env under Subscription.
// TestHarnessSubscriptionEnvFollowsTheEngine reads them from the engine's
// profiles and fails while this copy, which the rule's cases are built from,
// differs.
var subscriptionEnv = map[v1.Harness][]string{
	v1.HarnessAntigravityCLI: {"AGY_ADC_AUTH"},
}

// signInEnv are the variables each harness's profile lists as signing it in from
// a provider's env (sign_in_env), in the engine every suite runs: what auth
// mode Env requires one of, and what the LLMProvider API refuses in env under
// every other mode. TestHarnessSignInEnvFollowsTheEngine reads them from the
// engine's profiles and fails while this copy, which the rules' cases are
// built from, differs.
var signInEnv = map[v1.Harness][]string{
	v1.HarnessClaudeCode: {
		"ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY",
		"CLAUDE_CODE_USE_ANTHROPIC_AWS", "CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD",
		"CLAUDE_CODE_USE_MANTLE", "CLAUDE_CODE_USE_GATEWAY",
	},
	v1.HarnessCopilot: {"GH_TOKEN", "GITHUB_TOKEN"},
}

// startupFloor is the least data.startupSeconds the API admits, every bound
// Crewlet puts on a data pod's boot, and startupFloorS3 the least with files in
// S3, whose bucket every boot probes (internal/controller's dataPodBootWindow).
const (
	startupFloor   = 1973
	startupFloorS3 = 2113
)

// msgStartupFloorS3 is the API's refusal of a window under startupFloorS3.
var msgStartupFloorS3 = fmt.Sprintf("data.startupSeconds must be at least %d with objects.backend S3", startupFloorS3)

// The kinds the tests that apply manifests treat specially.
const (
	kindEngineClass = "EngineClass"
	kindCompany     = "Company"
)

// The messages of the rules more than one case checks. Each is the message
// declared on the rule, or the start of it.
const (
	msgGatewayMode                 = "gateway is required with mode Gateway and not allowed otherwise"
	msgIngressMode                 = "ingress is required with mode Ingress and not allowed otherwise"
	msgIngressControllerNamespaces = "networkPolicy Isolated with an Ingress needs ingress.controllerNamespaces"
	msgHostnameMode                = "hostname is required with modes Gateway and Ingress and not allowed otherwise"
	msgHostnameVars                = "hostname may use only the variables"
	msgHostnameUnique              = "hostname must contain {{uid}}, or {{name}} and {{namespace}} joined by a '.'"
	msgHostnameDNS                 = "hostname must be a lowercase DNS name once its variables are replaced"
	msgPrefixUnique                = "prefix must contain {{uid}}, or {{namespace}} and {{name}} joined by a '/' or '.'"
	msgPrefixSlash                 = "prefix must end with '/'"
	msgPrefixExpanded              = "prefix may come to at most 1024 characters once expanded"
	msgBackupsPrefixExpanded       = "s3.prefix may come to at most 512 bytes once expanded"
	msgBackupsAroundFiles          = "engineBackup.offsite.s3's prefix may not start the names objects.s3 gives"
	msgPrefixTrimmed               = "prefix may not start with white space"
	msgS3Backend                   = "s3 is required with backend S3 and not allowed otherwise"
	msgReservedLabels              = "labels under crewlet.ai/ and app.kubernetes.io/ are the operator's own"
	msgReservedAnnotations         = "annotations under crewlet.ai/ are the operator's own"
	msgBaseURLRequired             = "baseURL is required for type OpenAICompatible"
	msgBaseURLShape                = "baseURL must be an absolute http or https URL"
	msgCompanyName                 = "a Company's name must be a DNS label of at most 47 characters"
	msgMissionLength               = "mission can be at most 1024 characters"
	msgMissionLine                 = "mission is one line"
	msgDescriptionLine             = "description is one line"
	msgVisionLength                = "vision can be at most 2048 characters"
	msgPolicyCount                 = "a company can keep at most 25 policies"
	msgPolicyBlank                 = "a policy cannot be blank"
	msgPolicyLength                = "a policy can be at most 1024 characters"
	msgPolicyLine                  = "a policy is one line"
	msgPolicyRepeat                = "policies must not repeat one another"
	msgEnvExactlyOne               = "exactly one of value and valueFrom must be set"
	msgLiteralCredential           = "value may not be given to a name that says it holds a credential"
	msgLiteralReference            = "value may not hold a ${NAME} reference"
	msgEnvReserved                 = "variables starting with CREWLET_ or OTEL_ are set by the operator"
	msgPublicBaseURL               = "publicBaseURL must be an absolute URL starting with https://"
	msgDashboardBaseURL            = "dashboardBaseURL must be an absolute URL starting with http:// or https://"
	msgPublicBaseURLQuery          = "publicBaseURL may not have a query or a fragment"
	msgDashboardBaseURLQuery       = "dashboardBaseURL may not have a query or a fragment"
	msgDashboardBaseURLPort        = "dashboardBaseURL's port must be 1 to 65535"
	msgPublicBaseURLPort           = "publicBaseURL's port must be 1 to 65535"
	msgDashboardBaseURLASCII       = "dashboardBaseURL's host must be ASCII"
	msgDashboardBaseURLPercent     = "dashboardBaseURL's host may not hold a '%'"
	msgDashboardBaseURLNumber      = "dashboardBaseURL's host ends in a number"
	msgDashboardBaseURLHost        = "dashboardBaseURL's host must be a name, an IPv4 address or an IPv6 address"
	msgPublicBaseURLHost           = "publicBaseURL's host must be a name, an IPv4 address or an IPv6 address"
	msgHostnameNumber              = "hostname may not end in a label that is a number"
	msgS3RegionBlank               = "region may not be white space alone"
	msgS3BucketBlank               = "bucket may not be white space alone"
	msgS3Region                    = "region must be letters, digits and '-', in labels of at most 63"
	msgS3RegionDot                 = "region may not hold a '.' unless pathStyle is true"
	msgS3RegionFIPSEndpoint        = "region names a FIPS endpoint (fips- or -fips in it)"
	msgS3RegionFIPSChina           = "region names a FIPS endpoint in Amazon's China regions"
	msgS3Bucket                    = "bucket must name a general purpose bucket"
	msgS3EndpointQuery             = "endpoint may not have a query"
	msgS3EndpointHost              = "endpoint's host must be a name, an IPv4 address or an IPv6 address in brackets"
	msgS3EndpointPort              = "endpoint's port must be 1 to 65535"
	msgS3EndpointNoHost            = "endpoint names no host, so no request reaches a bucket"
	msgS3EndpointLoopback          = "endpoint's host may not be the pod's own"
	msgUnitID                      = "a Unit's name is its Crewlet unit id"
	msgChatlet                     = "chatlet applies to backend Chatlet only, or to no backend"
	msgChatRetention               = "messageRetentionDays must be 0, which keeps messages for ever, or 30 to 3650"
	msgDuplicate                   = "Duplicate value"
	msgAccessSeatCredentials       = "access does not apply to a server with seatCredentials"
	msgAccessSeatBoth              = "a Seat is both granted in seatRefs and left out in exceptSeatRefs"
	msgThreeReplicas               = "Unsupported value: 3"
	msgStorageFloor                = "size must be at least 12Gi"
	msgStorageFloorNATS            = "data.storage.size must be at least 16Gi with objects.backend NATS"
	msgSetupFileTilde              = "path may not start with ~ followed by anything but a /"
	msgSetupFileBlank              = "path may not be white space alone"
	msgSetupFileAbsolute           = "path may not be absolute"
	msgSetupStepName               = "name may not be white space alone"
	msgSetupStepEmpty              = "a setup step must give files, commands, env or a brief"
	msgHeaderCase                  = "names must differ in more than case: HTTP header names are case-insensitive"
	msgContainerKey                = `should match '^[A-Z][A-Z0-9]{1,9}$'`
	msgProviderKeyEnv              = "ANTHROPIC_API_KEY and OPENAI_API_KEY are model provider keys"
	msgBlankModel                  = "model may not be white space alone"
	msgBlankEmbeddingModel         = "refuses an embeddings provider that names no model"
	msgSeatName                    = "without spec.handle the Seat's name is its handle"
	msgHandleImmutable             = "the seat's handle is immutable"
	msgAgentContact                = "contact and availability apply to Human seats only"
	msgSeatTitle                   = "spec.title" // its MinLength, MaxLength and Pattern each refuse a title
	msgHumanForbidden              = "a Human seat is never run by the engine"
	msgLimitHoldsNothing           = "a limit holds something back"
	msgLimitTurnsOn                = "a limit cannot turn a server on"
	msgSlackUserID                 = "spec.contact.slackUserID in body should match"
	msgGitHubLogin                 = "spec.contact.githubLogin in body should match"
	msgAtlassianAccount            = "spec.contact.atlassianAccount in body should match"
	msgAtlassianReference          = "atlassianAccount may not hold ${"
	msgGitLabUsername              = "spec.contact.gitlabUsername in body should match"
	msgStdioCommand                = "command is required with transport Stdio and not allowed with HTTP"
	msgStdioOnly                   = "args and env apply to transport Stdio only"
	msgHTTPURL                     = "url is required with transport HTTP and not allowed with Stdio"
	msgOneVendor                   = "exactly one vendor (slack, github, gitlab, jira, " +
		"confluence, datadog, cloudflare, expo, digitalocean, scaleway, aws, googleCloud, googleAnalytics, " +
		"googleAds, searchConsole, googlePlay, admob, adsense, appStoreConnect, appleAds, metaAds or atlassian) " +
		"must be set"
	msgCompanyRefFrozen = "companyRef is immutable"
	msgVendorFrozen     = "an Integration's vendor cannot change"
	msgPauseDetails     = "pauseReason and stopRunning describe a pause: they apply only while paused is true"
	msgPoolName         = `should match '^[a-z0-9]([-a-z0-9]*[a-z0-9])?$'`
	msgPoolsAllowedOnly = "allowPerSeat, maxPods and defaults apply to policy Allowed only"
	msgPoolsCapped      = "a class that allows seat pools caps them: set maxPods, the most seat pods one company may run"
	// msgScratchFloor is a seat pod's floor, and msgDataScratchFloor the data
	// pods' own, said of what they keep there rather than of a seat pod's
	// native library. Both name the room every executor session Crewlet keeps
	// or saves waits in for its upload.
	msgScratchFloor = "scratchSizeLimit must be at least 1361Mi: the engine extracts its native library " +
		"of about 20 MB there at every start, and the executor sessions it keeps and saves wait there for " +
		"their upload, and the session stores they keep are rebuilt there, in rooms of 1281 MiB, beside its " +
		"scratch store and the files of the processes it runs"
	msgDataScratchFloor = "scratchSizeLimit must be at least 1361Mi: the executor sessions the engine keeps " +
		"and saves wait there for their upload, and the session stores they keep are rebuilt there, in rooms " +
		"of 1281 MiB, beside the files of the processes it runs on the pod, its stdio tool servers among them"
	msgSandboxFloor    = "sandboxSizeLimit must be at least 1Gi"
	msgDataPoolName    = "data is the pool of the data pods"
	msgPerSeatReplicas = "a PerSeat pool runs 1 or 2 replicas for each seat"
	msgDefaultSeatPool = "defaultSeatPool must be data or the name of a Shared pool of seatPools"
)

func companyRef() v1.CompanyReference { return v1.CompanyReference{Name: companyName} }

func secretKey(name, key string) v1.SecretKeyReference {
	return v1.SecretKeyReference{Name: name, Key: key}
}

func fromSecret(name, key string) v1.SecretValueSource {
	return v1.SecretValueSource{SecretKeyRef: secretKey(name, key)}
}

// seatFromSecret is a seat's sandbox credential read from a Secret key.
func seatFromSecret(name, key string) v1.SeatCredentialSource {
	return v1.SeatCredentialSource{SecretKeyRef: secretKey(name, key)}
}

// engineClass is the smallest valid EngineClass. It is cluster-scoped, so the
// namespace argument is unused; the name carries the test's prefix instead.
func engineClass(_, name string) *v1.EngineClass {
	return &v1.EngineClass{
		Name: name,
		Spec: v1.EngineClassSpec{
			Engine: v1.EngineSettings{Image: engineImage},
			Data: v1.DataPodSettings{
				Storage: v1.DataStorage{Size: new(resource.MustParse("16Gi"))},
			},
		},
	}
}

// company is the smallest valid Company.
func company(namespace, name string) *v1.Company {
	return &v1.Company{
		Namespace: namespace,
		Name:      name,
		Spec:      v1.CompanySpec{CompanyName: "Nimbus"},
	}
}

// llmProvider is the smallest valid LLMProvider: Claude Code on a metered
// key.
func llmProvider(namespace, name string) *v1.LLMProvider {
	return &v1.LLMProvider{
		Namespace: namespace,
		Name:      name,
		Spec: v1.LLMProviderSpec{
			CompanyRef:          companyRef(),
			LLMProviderSettings: v1.LLMProviderSettings{Harness: v1.HarnessClaudeCode, Model: claudeModel},
			Auth: v1.HarnessAuth{
				Mode: v1.HarnessAuthAPIKey, APIKeySecretRef: secretKey(providerName, apiKeyKey),
			},
		},
	}
}

// unit is the smallest valid Unit.
func unit(namespace, name string) *v1.Unit {
	return &v1.Unit{
		Namespace: namespace,
		Name:      name,
		Spec:      v1.UnitSpec{CompanyRef: companyRef()},
	}
}

// seat is the smallest valid Seat: an agent.
func seat(namespace, name string) *v1.Seat {
	return &v1.Seat{
		Namespace: namespace,
		Name:      name,
		Spec:      v1.SeatSpec{CompanyRef: companyRef()},
	}
}

// mcpServer is the smallest valid MCPServer: a Stdio server.
func mcpServer(namespace, name string) *v1.MCPServer {
	return &v1.MCPServer{
		Namespace: namespace,
		Name:      name,
		Spec:      v1.MCPServerSpec{CompanyRef: companyRef(), Command: "uvx"},
	}
}

// slackIntegration is the smallest valid Integration: Slack with defaults.
func slackIntegration(namespace, name string) *v1.Integration {
	return &v1.Integration{
		Namespace: namespace,
		Name:      name,
		Spec:      v1.IntegrationSpec{CompanyRef: companyRef(), Slack: &v1.SlackIntegration{}},
	}
}

// unitSchedule is the smallest valid Schedule: a unit's, which each of its
// agent seats runs.
func unitSchedule(namespace, name string) *v1.Schedule {
	return &v1.Schedule{
		Namespace: namespace,
		Name:      name,
		Spec: v1.ScheduleSpec{
			CompanyRef: companyRef(),
			Target:     v1.ScheduleTarget{UnitRef: v1.LocalObjectReference{Name: unitName}},
			Schedule:   "30 9 * * 1-5",
			Prompt:     "Post your standup.",
		},
	}
}

func githubMember() v1.GitHubIntegration {
	return v1.GitHubIntegration{WebhookSecretRef: secretKey(githubKeys, "webhookSecret")}
}

// The tool server the Slack cases name, and the variables slack-mcp-server
// reads: the one it takes its bot's token from, and the file it keeps the
// channels the bot can see in, which each seat names for itself.
const (
	slackServer      = "slack"
	envSlackBot      = "SLACK_MCP_XOXB_TOKEN"
	envSlackChannels = "SLACK_MCP_CHANNELS_CACHE"
)

// Tool servers of integrations the engine manages no account on, which a
// seat and a unit give credentials of their own.
const (
	linearServer = "linear"
	sentryServer = "sentry"
)

// Settings of tool servers the cases write out as literal values: an address
// mcp-atlassian reads, and a header GitHub's remote server reads its toolsets
// from.
const (
	envJiraURL     = "JIRA_URL"
	headerToolsets = "X-MCP-Toolsets"
)

// slackChannelsCache is a seat's own channel cache for slack-mcp-server, in
// the engine's home.
func slackChannelsCache(handle string) v1.MCPCredentialValue {
	path := "/home/crewlet/.cache/slack-mcp-server/" + handle + "-channels.json"
	return v1.MCPCredentialValue{Name: envSlackChannels, Value: &path}
}

// mcpCredentials gives a seat or a unit its own Authorization header for a
// server.
func mcpCredentials(server string) v1.MCPCredentials {
	return v1.MCPCredentials{
		Name: server,
		Env: []v1.MCPCredentialValue{{
			Name:      headerAuthorization,
			ValueFrom: fromSecret(seatHandle+"-"+server, "authorization"),
		}},
	}
}

func providers(names ...string) []v1.LLMProviderReference {
	refs := make([]v1.LLMProviderReference, 0, len(names))
	for _, name := range names {
		refs = append(refs, v1.LLMProviderReference{Name: name})
	}
	return refs
}
