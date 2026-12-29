package crd_test

import (
	"testing"

	v1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// A credential is named through a Secret, in every position, and never
// written as a value: a user name and password in an address is one written
// as a value. Go's HTTP client sends it as Basic authentication to whatever
// the address names, and the engine builds every link it hands a person, and
// every webhook address it registers with a vendor, on the Company's own two.
// Every address the API takes refuses one, so each case offers one there.

// withUser is an address that holds a user name and password.
const withUser = "https://crewlet:hunter2@"

// msgUserInfo is the start of every rule's message, after the field's name.
const msgUserInfo = " may not hold a user name or password"

// fieldURL is the name the address fields share.
const fieldURL = "url"

func TestAddressesInCompanies(t *testing.T) {
	runCreateCases(t, company, []createCase[*v1.Company]{
		{
			name:   "a user in publicBaseURL is refused",
			mutate: func(c *v1.Company) { c.Spec.Exposure.PublicBaseURL = withUser + "hooks.nimbus.example" },
			want:   "publicBaseURL" + msgUserInfo,
		},
		{
			name:   "a user in dashboardBaseURL is refused",
			mutate: func(c *v1.Company) { c.Spec.Exposure.DashboardBaseURL = withUser + "crewlet.nimbus.example" },
			want:   "dashboardBaseURL" + msgUserInfo,
		},
		{
			// An '@' in a path is no user: the rule reads the authority
			// alone.
			name:   "an '@' in the path is accepted",
			mutate: func(c *v1.Company) { c.Spec.Exposure.DashboardBaseURL = "https://crewlet.nimbus.example/@nimbus" },
		},
	})
}

func TestAddressesInEngineClasses(t *testing.T) {
	runCreateCases(t, engineClass, []createCase[*v1.EngineClass]{
		{
			name: "a user in an S3 endpoint is refused",
			mutate: func(c *v1.EngineClass) {
				c.Spec.Objects = v1.ObjectSettings{
					Backend: v1.ObjectBackendS3,
					S3: v1.S3BucketSettings{
						Region: tenantsRegion, Bucket: tenantsBucket, Prefix: "{{uid}}/", Endpoint: withUser + "minio.storage:9000",
					},
				}
			},
			want: "endpoint" + msgUserInfo,
		},
		{
			name: "a user in the OTLP endpoint is refused",
			mutate: func(c *v1.EngineClass) {
				c.Spec.Telemetry = v1.TelemetrySettings{OTLPEndpoint: withUser + "otel-collector:4318"}
			},
			want: "otlpEndpoint" + msgUserInfo,
		},
		{
			name: "a user in the platform mail relay's address is refused",
			mutate: func(c *v1.EngineClass) {
				c.Spec.PlatformMail = v1.PlatformMailSettings{
					URL: withUser + "mail.example:8587/v1/mail", KeysNamespace: relayNamespace,
					AllowedLinkDomains: []string{exampleDomain},
				}
			},
			want: fieldURL + msgUserInfo,
		},
	})
}

func TestAddressesInMCPServers(t *testing.T) {
	runCreateCases(t, mcpServer, []createCase[*v1.MCPServer]{
		{
			name: "a user in an HTTP server's URL is refused",
			mutate: func(s *v1.MCPServer) {
				httpServer(s)
				s.Spec.URL = withUser + "mcp.example/mcp"
			},
			want: fieldURL + msgUserInfo,
		},
	})
}
