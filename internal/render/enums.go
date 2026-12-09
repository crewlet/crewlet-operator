package render

import "github.com/crewlet/crewlet-operator/api/v1alpha1"

// The API spells its enums in PascalCase, as Kubernetes APIs do, and Crewlet
// spells them its own way. Each function below maps one enum; it has no
// default branch, so the exhaustive linter fails the build when the API gains
// a value nobody mapped. The empty string, an unset optional field, maps to
// the API's default where the API has one, and otherwise to the empty
// string, which the document omits.

func seatKind(k v1alpha1.SeatKind) string {
	switch k {
	case v1alpha1.SeatKindHuman:
		return "human"
	case v1alpha1.SeatKindAgent, "":
		// An unset kind is the API's default, Agent.
		return "agent"
	}
	return ""
}

func unitType(t v1alpha1.UnitType) string {
	switch t {
	case v1alpha1.UnitTypeDivision:
		return "division"
	case v1alpha1.UnitTypeDepartment:
		return "department"
	case v1alpha1.UnitTypeGroup:
		return "group"
	case v1alpha1.UnitTypeTeam:
		return "team"
	case v1alpha1.UnitTypeSquad:
		return "squad"
	case v1alpha1.UnitTypePod:
		return "pod"
	case v1alpha1.UnitTypeGuild:
		return "guild"
	case v1alpha1.UnitTypeChapter:
		return "chapter"
	case v1alpha1.UnitTypeUnit:
		return "unit"
	}
	return ""
}

// crewletNone is how Crewlet spells the absence of a backend, a Datadog
// route_to that wakes nobody, and an issuer's sign-in that asks nobody for a
// second factor.
const crewletNone = "none"

// How Crewlet spells whom a setting of sign-in through an issuer reaches.
const (
	crewletAdmins   = "admins"
	crewletEveryone = "everyone"
	crewletOff      = "off"
)

func trackerBackend(b v1alpha1.TrackerBackend) string {
	switch b {
	case v1alpha1.TrackerWorklet:
		return "worklet"
	case v1alpha1.TrackerJira:
		return "jira"
	case v1alpha1.TrackerNone:
		return crewletNone
	}
	return ""
}

func knowledgeBackend(b v1alpha1.KnowledgeBackend) string {
	switch b {
	case v1alpha1.KnowledgeDoclet:
		return "doclet"
	case v1alpha1.KnowledgeConfluence:
		return "confluence"
	case v1alpha1.KnowledgeNone:
		return crewletNone
	}
	return ""
}

func chatBackend(b v1alpha1.ChatBackend) string {
	switch b {
	case v1alpha1.ChatChatlet:
		return "chatlet"
	case v1alpha1.ChatVendor:
		return "vendor"
	case v1alpha1.ChatNone:
		return crewletNone
	}
	return ""
}

func embeddingProviderType(t v1alpha1.EmbeddingProviderType) string {
	switch t {
	case v1alpha1.EmbeddingProviderOpenAI, "":
		// An unset type is the API's default, OpenAI.
		return "openai"
	case v1alpha1.EmbeddingProviderOpenAICompatible:
		return "openai-compatible"
	}
	return ""
}

// llmFleetStrategy leaves an unset strategy out, which Crewlet reads as
// balanced, so the document matches what GET /config serves.
func llmFleetStrategy(s v1alpha1.LLMFleetStrategy) string {
	switch s {
	case v1alpha1.LLMFleetBalanced:
		return "balanced"
	case v1alpha1.LLMFleetSequential:
		return "sequential"
	}
	return ""
}

func mcpTransport(t v1alpha1.MCPTransport) string {
	switch t {
	case v1alpha1.MCPTransportStdio, "":
		// An unset transport is the API's default, Stdio.
		return "stdio"
	case v1alpha1.MCPTransportHTTP:
		return schemeHTTP
	}
	return ""
}

func toolLevel(l v1alpha1.MCPToolLevel) string {
	switch l {
	case v1alpha1.MCPToolLevelAllow:
		return "allow"
	case v1alpha1.MCPToolLevelApprove:
		return "approve"
	case v1alpha1.MCPToolLevelBlocked:
		return "blocked"
	}
	return ""
}

func limitLevel(l v1alpha1.MCPLimitLevel) string {
	switch l {
	case v1alpha1.MCPLimitLevelApprove:
		return "approve"
	case v1alpha1.MCPLimitLevelBlocked:
		return "blocked"
	}
	return ""
}

// mcpOAuthGrant maps onto Crewlet's mcp_servers[].oauth.grant: "" where the
// MCPServer gives no grant, which Crewlet reads as authorization_code.
func mcpOAuthGrant(g v1alpha1.MCPOAuthGrant) string {
	switch g {
	case v1alpha1.MCPOAuthGrantAuthorizationCode:
		return "authorization_code"
	case v1alpha1.MCPOAuthGrantClientCredentials:
		return "client_credentials"
	}
	return ""
}

// mcpOAuthClient maps onto Crewlet's mcp_servers[].oauth.client: "" where the
// MCPServer gives none, as a service identity does.
func mcpOAuthClient(c v1alpha1.MCPOAuthClient) string {
	switch c {
	case v1alpha1.MCPOAuthClientCIMD:
		return "cimd"
	case v1alpha1.MCPOAuthClientDCR:
		return "dcr"
	case v1alpha1.MCPOAuthClientOwn:
		return "own"
	}
	return ""
}

func workingStatus(s v1alpha1.WorkingStatus) string {
	switch s {
	case v1alpha1.WorkingStatusAlways:
		return "always"
	case v1alpha1.WorkingStatusAddressed:
		return "addressed"
	}
	return ""
}

// containerWebhookMode maps onto Crewlet's org_webhook, whose values are the
// strings "auto", "true" and "false": a YAML boolean there would be refused.
func containerWebhookMode(m v1alpha1.ContainerWebhookMode) string {
	switch m {
	case v1alpha1.ContainerWebhookAuto:
		return "auto"
	case v1alpha1.ContainerWebhookRequire:
		return "true"
	case v1alpha1.ContainerWebhookNever:
		return "false"
	}
	return ""
}

// gitHubPermission maps onto the level GitHub's API takes for an app
// permission.
func gitHubPermission(p v1alpha1.GitHubPermission) string {
	switch p {
	case v1alpha1.GitHubPermissionRead:
		return levelRead
	case v1alpha1.GitHubPermissionWrite:
		return "write"
	}
	return ""
}

func objectBackend(b v1alpha1.ObjectBackend) string {
	switch b {
	case v1alpha1.ObjectBackendNATS, "":
		// An unset backend is the API's default, NATS.
		return "nats"
	case v1alpha1.ObjectBackendS3:
		return "s3"
	}
	return ""
}

func scheduleFanOut(f v1alpha1.ScheduleFanOut) string {
	switch f {
	case v1alpha1.ScheduleFanOutEach:
		return "each"
	case v1alpha1.ScheduleFanOutLead:
		return "lead"
	}
	return ""
}

func harnessName(a v1alpha1.Harness) string {
	switch a {
	case v1alpha1.HarnessClaudeCode:
		return "claude-code"
	case v1alpha1.HarnessCodex:
		return "codex"
	case v1alpha1.HarnessGeminiCLI:
		return "gemini-cli"
	case v1alpha1.HarnessQwenCode:
		return "qwen-code"
	case v1alpha1.HarnessOpenCode:
		return "opencode"
	case v1alpha1.HarnessCopilot:
		return "copilot"
	case v1alpha1.HarnessGrok:
		return "grok"
	case v1alpha1.HarnessMuseCode:
		return "muse-code"
	case v1alpha1.HarnessKimiCode:
		return "kimi-code"
	case v1alpha1.HarnessHermes:
		return "hermes"
	case v1alpha1.HarnessPi:
		return "pi"
	}
	return ""
}

// sandboxDirect is Crewlet's direct cell, the one every executor run the
// operator places runs in: a process tree of the engine pod that holds the
// seat. Crewlet's container cell needs a container runtime no engine pod has.
const sandboxDirect = "direct"

func harnessWebTools(w v1alpha1.HarnessWebTools) string {
	switch w {
	case v1alpha1.HarnessWebToolsAllowed:
		return "allowed"
	case v1alpha1.HarnessWebToolsDenied:
		return "denied"
	}
	return ""
}

func harnessAuthMode(m v1alpha1.HarnessAuthMode) string {
	switch m {
	case v1alpha1.HarnessAuthSubscription:
		return "subscription"
	case v1alpha1.HarnessAuthAPIKey:
		return "api-key"
	case v1alpha1.HarnessAuthEnv:
		return "env"
	}
	return ""
}

// gitLabAccessLevel maps a GitLab role onto the integer GitLab's Members API
// takes for it, which is what Crewlet stores. Zero is an unset role.
func gitLabAccessLevel(l v1alpha1.GitLabAccessLevel) int32 {
	switch l {
	case v1alpha1.GitLabGuest:
		return 10
	case v1alpha1.GitLabPlanner:
		return 15
	case v1alpha1.GitLabReporter:
		return 20
	case v1alpha1.GitLabDeveloper:
		return 30
	case v1alpha1.GitLabMaintainer:
		return 40
	case v1alpha1.GitLabOwner:
		return 50
	}
	return 0
}

// mattermostRole maps onto the identifier Mattermost's API takes for a role.
func mattermostRole(r v1alpha1.MattermostRole) string {
	switch r {
	case v1alpha1.MattermostSystemUser:
		return "system_user"
	case v1alpha1.MattermostSystemPostAllPublic:
		return "system_post_all_public"
	case v1alpha1.MattermostSystemPostAll:
		return "system_post_all"
	case v1alpha1.MattermostSystemAdmin:
		return "system_admin"
	}
	return ""
}

func gitLabAccountOwner(o v1alpha1.GitLabAccountOwner) string {
	switch o {
	case v1alpha1.GitLabAccountOwnerGroup:
		return "group"
	case v1alpha1.GitLabAccountOwnerInstance:
		return "instance"
	}
	return ""
}

// datadogSite maps a region onto the host name Crewlet names it by.
func datadogSite(s v1alpha1.DatadogSite) string {
	switch s {
	case v1alpha1.DatadogSiteUS1:
		return "datadoghq.com"
	case v1alpha1.DatadogSiteUS3:
		return "us3.datadoghq.com"
	case v1alpha1.DatadogSiteUS5:
		return "us5.datadoghq.com"
	case v1alpha1.DatadogSiteEU1:
		return "datadoghq.eu"
	case v1alpha1.DatadogSiteAP1:
		return "ap1.datadoghq.com"
	case v1alpha1.DatadogSiteAP2:
		return "ap2.datadoghq.com"
	case v1alpha1.DatadogSiteUS1FED:
		return "ddog-gov.com"
	}
	return ""
}

// secondFactor maps onto Crewlet's api.auth.limits.second_factor. Required and
// unset map to nothing, Crewlet's own reading of an absent limit (apiAuthDoc).
func secondFactor(f v1alpha1.SecondFactor) string {
	switch f {
	case v1alpha1.SecondFactorOptional:
		return "optional"
	case v1alpha1.SecondFactorRequired, "":
		return ""
	}
	return ""
}

// issuerSecondFactor maps onto Crewlet's sign_in.issuer_second_factor and
// api.auth.limits.issuer_second_factor. The API defaults neither, so only an
// unset value is left out, and a class or company that says nothing renders
// what it rendered before the field existed.
func issuerSecondFactor(f v1alpha1.IssuerSecondFactor) string {
	switch f {
	case v1alpha1.IssuerSecondFactorNone:
		return crewletNone
	case v1alpha1.IssuerSecondFactorAdmins:
		return crewletAdmins
	case v1alpha1.IssuerSecondFactorEveryone:
		return crewletEveryone
	}
	return ""
}

// passwordSignIn maps onto Crewlet's sign_in.password_sign_in and
// api.auth.limits.password_sign_in; unset is left out, as for
// issuerSecondFactor.
func passwordSignIn(p v1alpha1.PasswordSignIn) string {
	switch p {
	case v1alpha1.PasswordSignInEveryone:
		return crewletEveryone
	case v1alpha1.PasswordSignInAdmins:
		return crewletAdmins
	case v1alpha1.PasswordSignInOff:
		return crewletOff
	}
	return ""
}

// provisionedVendor maps onto the vendor's name in the engine's own name for a
// credential it mints, which is also the key of its integrations block.
func provisionedVendor(v v1alpha1.ProvisionedVendor) string {
	switch v {
	case v1alpha1.ProvisionedGitLab:
		return VendorGitLab
	case v1alpha1.ProvisionedMattermost:
		return VendorMattermost
	case v1alpha1.ProvisionedDatadog:
		return VendorDatadog
	case v1alpha1.ProvisionedCloudflare:
		return VendorCloudflare
	case v1alpha1.ProvisionedExpo:
		return VendorExpo
	case v1alpha1.ProvisionedDigitalOcean:
		return VendorDigitalOcean
	case v1alpha1.ProvisionedScaleway:
		return VendorScaleway
	case v1alpha1.ProvisionedAtlassian:
		return VendorAtlassian
	}
	return ""
}

// The fields of the engine's own names for the credentials it mints.
const (
	sealedToken    = "TOKEN"
	sealedEmail    = "EMAIL"
	sealedAppKey   = "APP_KEY"
	sealedBotToken = "BOT_TOKEN"
	sealedAPIToken = "API_TOKEN"
	// sealedSecretKey and sealedAccessKey are a Scaleway API key's two
	// values, its secret and the access key that names it.
	sealedSecretKey = "SECRET_KEY"
	sealedAccessKey = "ACCESS_KEY"
)

// provisionedField maps onto the field in the engine's own name for a
// credential it mints.
func provisionedField(f v1alpha1.ProvisionedField) string {
	switch f {
	case v1alpha1.ProvisionedToken:
		return sealedToken
	case v1alpha1.ProvisionedEmail:
		return sealedEmail
	case v1alpha1.ProvisionedAppKey:
		return sealedAppKey
	case v1alpha1.ProvisionedBotToken:
		return sealedBotToken
	case v1alpha1.ProvisionedAPIToken:
		return sealedAPIToken
	case v1alpha1.ProvisionedSecretKey:
		return sealedSecretKey
	case v1alpha1.ProvisionedAccessKey:
		return sealedAccessKey
	}
	return ""
}

// seatCredentialKind maps onto the integration's name in Crewlet's
// seat_credentials.
func seatCredentialKind(k v1alpha1.SeatCredentialKind) string {
	switch k {
	case v1alpha1.SeatCredentialAtlassian:
		return VendorAtlassian
	case v1alpha1.SeatCredentialCloudflare:
		return VendorCloudflare
	case v1alpha1.SeatCredentialDatadog:
		return VendorDatadog
	case v1alpha1.SeatCredentialDigitalOcean:
		return VendorDigitalOcean
	case v1alpha1.SeatCredentialExpo:
		return VendorExpo
	case v1alpha1.SeatCredentialGitHub:
		return VendorGitHub
	case v1alpha1.SeatCredentialGitLab:
		return VendorGitLab
	case v1alpha1.SeatCredentialGoogleCloud:
		return VendorGoogleCloud
	case v1alpha1.SeatCredentialMattermost:
		return VendorMattermost
	case v1alpha1.SeatCredentialScaleway:
		return VendorScaleway
	case v1alpha1.SeatCredentialSlack:
		return VendorSlack
	}
	return ""
}

// The level names Cloudflare's, DigitalOcean's, Scaleway's, AWS's, Google
// Analytics', Google Ads', Search Console's, Google Play's, AdMob's, AdSense's,
// App Store Connect's, Apple Ads' and Meta Ads' seats share in Crewlet, and read
// is also how GitHub's API spells an app permission's level.
const (
	levelRead       = "read"
	levelOperate    = "operate"
	levelAdminister = "administer"
)

// The identities a Meta Ads seat may name in Crewlet: whose identity at Meta
// the engine's calls for the seat go as.
const (
	identityOwn     = "own"
	identityCompany = "company"
)

// cloudflareLevel maps onto a seat's Cloudflare level. Unset maps to nothing,
// which Crewlet reads as read.
func cloudflareLevel(l v1alpha1.CloudflareLevel) string {
	switch l {
	case v1alpha1.CloudflareLevelRead:
		return levelRead
	case v1alpha1.CloudflareLevelOperate:
		return levelOperate
	case v1alpha1.CloudflareLevelConfigure:
		return "configure"
	case v1alpha1.CloudflareLevelSecure:
		return "secure"
	}
	return ""
}

// accessViewer is the least level as the engine spells an Expo seat's and a
// Google Cloud seat's.
const accessViewer = "viewer"

// expoLevel maps onto a seat's Expo level. Unset maps to nothing, which
// Crewlet reads as viewer.
func expoLevel(l v1alpha1.ExpoLevel) string {
	switch l {
	case v1alpha1.ExpoLevelViewer:
		return accessViewer
	case v1alpha1.ExpoLevelRunner:
		return "runner"
	case v1alpha1.ExpoLevelDeveloper:
		return "developer"
	case v1alpha1.ExpoLevelReleaseManager:
		return "release_manager"
	}
	return ""
}

// digitaloceanLevel maps onto a seat's DigitalOcean level. Unset maps to
// nothing, which Crewlet reads as read.
func digitaloceanLevel(l v1alpha1.DigitalOceanLevel) string {
	switch l {
	case v1alpha1.DigitalOceanLevelRead:
		return levelRead
	case v1alpha1.DigitalOceanLevelOperate:
		return levelOperate
	case v1alpha1.DigitalOceanLevelAdminister:
		return levelAdminister
	}
	return ""
}

// awsLevel maps onto a seat's AWS level. Unset maps to nothing, which Crewlet
// reads as read.
func awsLevel(l v1alpha1.AWSLevel) string {
	switch l {
	case v1alpha1.AWSLevelRead:
		return levelRead
	case v1alpha1.AWSLevelOperate:
		return levelOperate
	case v1alpha1.AWSLevelAdminister:
		return levelAdminister
	}
	return ""
}

// googleCloudLevel maps onto a seat's Google Cloud level. Unset maps to
// nothing, which Crewlet reads as viewer.
func googleCloudLevel(l v1alpha1.GoogleCloudLevel) string {
	switch l {
	case v1alpha1.GoogleCloudLevelViewer:
		return accessViewer
	case v1alpha1.GoogleCloudLevelOperator:
		return "operator"
	case v1alpha1.GoogleCloudLevelAdminister:
		return levelAdminister
	}
	return ""
}

// googleAnalyticsLevel maps onto a seat's Google Analytics level. Unset maps
// to nothing, which Crewlet reads as read.
func googleAnalyticsLevel(l v1alpha1.GoogleAnalyticsLevel) string {
	switch l {
	case v1alpha1.GoogleAnalyticsLevelRead:
		return levelRead
	case v1alpha1.GoogleAnalyticsLevelOperate:
		return levelOperate
	case v1alpha1.GoogleAnalyticsLevelAdminister:
		return levelAdminister
	}
	return ""
}

// googleAnalyticsRole maps onto a seat's Google Analytics role. Unset maps to
// nothing, which Crewlet reads as Operate's own, Editor's.
func googleAnalyticsRole(r v1alpha1.GoogleAnalyticsRole) string {
	if r == v1alpha1.GoogleAnalyticsRoleMarketer {
		return "marketer"
	}
	return ""
}

// adMobLevel maps onto a seat's AdMob level. Unset maps to nothing, which
// Crewlet reads as read.
func adMobLevel(l v1alpha1.AdMobLevel) string {
	switch l {
	case v1alpha1.AdMobLevelRead:
		return levelRead
	case v1alpha1.AdMobLevelOperate:
		return levelOperate
	case v1alpha1.AdMobLevelAdminister:
		return levelAdminister
	}
	return ""
}

// adSenseLevel maps onto a seat's AdSense level. Unset maps to nothing, which
// Crewlet reads as read.
func adSenseLevel(l v1alpha1.AdSenseLevel) string {
	switch l {
	case v1alpha1.AdSenseLevelRead:
		return levelRead
	case v1alpha1.AdSenseLevelOperate:
		return levelOperate
	case v1alpha1.AdSenseLevelAdminister:
		return levelAdminister
	}
	return ""
}

// appStoreConnectLevel maps onto a seat's App Store Connect level. Unset maps
// to nothing, which Crewlet reads as read.
func appStoreConnectLevel(l v1alpha1.AppStoreConnectLevel) string {
	switch l {
	case v1alpha1.AppStoreConnectLevelRead:
		return levelRead
	case v1alpha1.AppStoreConnectLevelOperate:
		return levelOperate
	case v1alpha1.AppStoreConnectLevelAdminister:
		return levelAdminister
	}
	return ""
}

// appleAdsLevel maps onto a seat's Apple Ads level. Unset maps to nothing,
// which Crewlet reads as read.
func appleAdsLevel(l v1alpha1.AppleAdsLevel) string {
	switch l {
	case v1alpha1.AppleAdsLevelRead:
		return levelRead
	case v1alpha1.AppleAdsLevelOperate:
		return levelOperate
	case v1alpha1.AppleAdsLevelAdminister:
		return levelAdminister
	}
	return ""
}

// metaAdsLevel maps onto a seat's Meta Ads level. Unset maps to nothing,
// which Crewlet reads as read.
func metaAdsLevel(l v1alpha1.MetaAdsLevel) string {
	switch l {
	case v1alpha1.MetaAdsLevelRead:
		return levelRead
	case v1alpha1.MetaAdsLevelOperate:
		return levelOperate
	case v1alpha1.MetaAdsLevelAdminister:
		return levelAdminister
	}
	return ""
}

// metaAdsIdentity maps onto a seat's Meta Ads identity. Unset maps to
// nothing, which Crewlet reads as company.
func metaAdsIdentity(i v1alpha1.MetaAdsIdentity) string {
	switch i {
	case v1alpha1.MetaAdsIdentityOwn:
		return identityOwn
	case v1alpha1.MetaAdsIdentityCompany:
		return identityCompany
	}
	return ""
}

// googleAdsLevel maps onto a seat's Google Ads level. Unset maps to nothing,
// which Crewlet reads as read.
func googleAdsLevel(l v1alpha1.GoogleAdsLevel) string {
	switch l {
	case v1alpha1.GoogleAdsLevelRead:
		return levelRead
	case v1alpha1.GoogleAdsLevelOperate:
		return levelOperate
	case v1alpha1.GoogleAdsLevelAdminister:
		return levelAdminister
	}
	return ""
}

// searchConsoleLevel maps onto a seat's Search Console level. Unset maps to
// nothing, which Crewlet reads as read.
func searchConsoleLevel(l v1alpha1.SearchConsoleLevel) string {
	switch l {
	case v1alpha1.SearchConsoleLevelRead:
		return levelRead
	case v1alpha1.SearchConsoleLevelOperate:
		return levelOperate
	case v1alpha1.SearchConsoleLevelAdminister:
		return levelAdminister
	}
	return ""
}

// googlePlayLevel maps onto a seat's Google Play level. Unset maps to nothing,
// which Crewlet reads as read.
func googlePlayLevel(l v1alpha1.GooglePlayLevel) string {
	switch l {
	case v1alpha1.GooglePlayLevelRead:
		return levelRead
	case v1alpha1.GooglePlayLevelOperate:
		return levelOperate
	case v1alpha1.GooglePlayLevelAdminister:
		return levelAdminister
	}
	return ""
}

// seatCredentialField maps onto the field of Crewlet's seat_credentials,
// which is the field of the engine's own name for the credential.
func seatCredentialField(f v1alpha1.SeatCredentialField) string {
	switch f {
	case v1alpha1.SeatCredentialToken:
		return sealedToken
	case v1alpha1.SeatCredentialEmail:
		return sealedEmail
	case v1alpha1.SeatCredentialSecretKey:
		return sealedSecretKey
	case v1alpha1.SeatCredentialAccessKey:
		return sealedAccessKey
	}
	return ""
}

// scalewayLevel maps onto a seat's Scaleway level. Unset maps to nothing,
// which Crewlet reads as read.
func scalewayLevel(l v1alpha1.ScalewayLevel) string {
	switch l {
	case v1alpha1.ScalewayLevelRead:
		return levelRead
	case v1alpha1.ScalewayLevelOperate:
		return levelOperate
	case v1alpha1.ScalewayLevelAdminister:
		return levelAdminister
	}
	return ""
}

func answerLength(l v1alpha1.AnswerLength) string {
	switch l {
	case v1alpha1.AnswerLengthBrief:
		return "brief"
	case v1alpha1.AnswerLengthBalanced:
		return "balanced"
	case v1alpha1.AnswerLengthDetailed:
		return "detailed"
	}
	return ""
}

func answerFormat(f v1alpha1.AnswerFormat) string {
	switch f {
	case v1alpha1.AnswerFormatLead:
		return "lead"
	case v1alpha1.AnswerFormatLists:
		return "lists"
	case v1alpha1.AnswerFormatTLDR:
		return "tldr"
	}
	return ""
}
