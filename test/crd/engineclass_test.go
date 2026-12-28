package crd_test

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

func gatewayExposure() v1.GatewayExposure {
	return v1.GatewayExposure{ParentRefs: []v1.GatewayParentReference{{Namespace: "gateway-system", Name: "public"}}}
}

// ingressClass is the IngressClass of the Ingress exposures.
const ingressClass = "nginx"

// ingressWithTLS is an Ingress exposure whose TLS Secret is named by the
// template given, with the controller namespace the default networkPolicy
// Isolated needs.
func ingressWithTLS(secretTemplate string) *v1.IngressExposure {
	ingress := &v1.IngressExposure{ClassName: ingressClass, ControllerNamespaces: []string{"ingress-nginx"}}
	ingress.TLS.SecretName = secretTemplate
	return ingress
}

func TestEngineClassDefaults(t *testing.T) {
	class := engineClass("", namespacePrefix(newNamespace(t))+"-defaults")
	if err := k8sClient.Create(ctx, class); err != nil {
		t.Fatal(err)
	}
	got := &v1.EngineClass{}
	if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(class), got); err != nil {
		t.Fatal(err)
	}
	s := got.Spec
	for _, c := range []struct {
		field     string
		got, want any
	}{
		{"data.allowedReplicas", s.Data.AllowedReplicas, []int32{1}},
		{"data.terminationGracePeriodSeconds", s.Data.TerminationGracePeriodSeconds, int64(455)},
		{"stream.mode", s.Stream.Mode, v1.StreamModeEmbedded},
		{"objects.backend", s.Objects.Backend, v1.ObjectBackendNATS},
		{"exposure.webhooks.mode", s.Exposure.Webhooks.Mode, v1.WebhookExposureNone},
		{"exposure.api.mode", s.Exposure.API.Mode, v1.APIExposureClusterInternal},
		{"exposure.artifacts.mode", s.Exposure.Artifacts.Mode, v1.ArtifactExposureNone},
		{"networkPolicy.mode", s.NetworkPolicy.Mode, v1.NetworkPolicyIsolated},
		{"seatPools", s.SeatPools, v1.SeatPoolSettings{Policy: v1.SeatPoolsForbidden}},
		{"accessToken", s.AccessToken, v1.AccessTokenPublish},
	} {
		if !equal(c.got, c.want) {
			t.Errorf("%s defaulted to %v, want %v", c.field, c.got, c.want)
		}
	}
}

func TestEngineClassObjects(t *testing.T) {
	s3 := func(prefix string) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) {
			c.Spec.Objects = v1.ObjectSettings{
				Backend: v1.ObjectBackendS3,
				S3:      v1.S3BucketSettings{Region: tenantsRegion, Bucket: tenantsBucket, Prefix: prefix},
			}
		}
	}
	runCreateCases(t, engineClass, []createCase[*v1.EngineClass]{
		{name: "minimal class is accepted"},
		{
			name:   "allowedReplicas of 3 is refused",
			mutate: func(c *v1.EngineClass) { c.Spec.Data.AllowedReplicas = []int32{3} },
			want:   msgThreeReplicas,
		},
		{
			name:   "a storage size of zero is refused",
			mutate: func(c *v1.EngineClass) { c.Spec.Data.Storage.Size = new(resource.MustParse("0")) },
			want:   msgStorageFloor,
		},
		{
			name:   "a storage size just under the floor with files in the stream's bucket is refused",
			mutate: func(c *v1.EngineClass) { c.Spec.Data.Storage.Size = new(resource.MustParse("14335Mi")) },
			want:   msgStorageFloorNATS,
		},
		{
			name:   "a 12Gi volume with files in the stream's bucket, the default, is refused",
			mutate: func(c *v1.EngineClass) { c.Spec.Data.Storage.Size = new(resource.MustParse("12Gi")) },
			want:   msgStorageFloorNATS,
		},
		{
			name: "a 12Gi volume with files in the stream's bucket, named, is refused",
			mutate: func(c *v1.EngineClass) {
				c.Spec.Data.Storage.Size = new(resource.MustParse("12Gi"))
				c.Spec.Objects = v1.ObjectSettings{Backend: v1.ObjectBackendNATS}
			},
			want: msgStorageFloorNATS,
		},
		{
			name:   "a storage size of exactly the floor with files in the stream's bucket is accepted",
			mutate: func(c *v1.EngineClass) { c.Spec.Data.Storage.Size = new(resource.MustParse("14Gi")) },
		},
		{
			name: "a storage size just under the floor with files in S3 is refused",
			mutate: func(c *v1.EngineClass) {
				s3("")(c)
				c.Spec.Data.Storage.Size = new(resource.MustParse("11263Mi"))
			},
			want: msgStorageFloor,
		},
		{
			name: "a storage size of exactly the floor with files in S3 is accepted",
			mutate: func(c *v1.EngineClass) {
				s3("")(c)
				c.Spec.Data.Storage.Size = new(resource.MustParse("11Gi"))
			},
		},
		{
			name:   "a storage size in bytes is accepted",
			mutate: func(c *v1.EngineClass) { c.Spec.Data.Storage.Size = new(resource.MustParse("17179869184")) },
		},
		// A volume of any size past the floor is admitted: the render takes
		// no more of it than Crewlet's ceiling on the stream (64 TiB), and
		// computes what it takes exactly for a size no int64 holds
		// (internal/render's TestContractStreamCeiling).
		{
			name:   "a storage size past what the engine's stream ceiling is three quarters of is accepted",
			mutate: func(c *v1.EngineClass) { c.Spec.Data.Storage.Size = new(resource.MustParse("1Pi")) },
		},
		{
			name:   "a storage size no int64 holds is accepted",
			mutate: func(c *v1.EngineClass) { c.Spec.Data.Storage.Size = new(resource.MustParse("1e30")) },
		},
		{
			name:   "a storage size of 16Ei, which no int64 holds, is accepted",
			mutate: func(c *v1.EngineClass) { c.Spec.Data.Storage.Size = new(resource.MustParse("16Ei")) },
		},
		{
			name:   "a storage size one past the largest int64 is accepted",
			mutate: func(c *v1.EngineClass) { c.Spec.Data.Storage.Size = new(resource.MustParse("9223372036854775808")) },
		},
		{
			name:   "a version override with an image by tag is accepted",
			mutate: func(c *v1.EngineClass) { c.Spec.Engine.AllowVersionOverride = new(true) },
		},
		{
			name: "a version override with an image by digest is refused",
			mutate: func(c *v1.EngineClass) {
				c.Spec.Engine.Image = engineDigestImage
				c.Spec.Engine.AllowVersionOverride = new(true)
			},
			want: "allowVersionOverride needs an image by tag",
		},
		{
			name:   "an image by digest without a version override is accepted",
			mutate: func(c *v1.EngineClass) { c.Spec.Engine.Image = engineDigestImage },
		},
		{name: "S3 with a per-company prefix is accepted", mutate: s3("{{uid}}/")},
		{
			name: "an S3 region of white space alone is refused",
			mutate: func(c *v1.EngineClass) {
				s3("{{uid}}/")(c)
				c.Spec.Objects.S3.Region = " \t"
			},
			want: msgS3RegionBlank,
		},
		{
			name: "an S3 bucket of white space alone is refused",
			mutate: func(c *v1.EngineClass) {
				s3("{{uid}}/")(c)
				c.Spec.Objects.S3.Bucket = "\t \t"
			},
			want: msgS3BucketBlank,
		},
		{
			// Crewlet trims every string of its Tier A before it reads one.
			name: "an S3 region and bucket with white space around them are accepted",
			mutate: func(c *v1.EngineClass) {
				s3("{{uid}}/")(c)
				c.Spec.Objects.S3.Region, c.Spec.Objects.S3.Bucket = " eu-central-1 ", " crewlet-tenants "
			},
		},
		{name: "S3 with the default prefix is accepted", mutate: s3("")},
		{
			name:   "S3 backend without s3 is refused",
			mutate: func(c *v1.EngineClass) { c.Spec.Objects = v1.ObjectSettings{Backend: v1.ObjectBackendS3} },
			want:   msgS3Backend,
		},
		{
			name: "s3 with the NATS backend is refused",
			mutate: func(c *v1.EngineClass) {
				s3("{{uid}}/")(c)
				c.Spec.Objects.Backend = v1.ObjectBackendNATS
			},
			want: msgS3Backend,
		},
		{
			name:   "a prefix with an unknown variable is refused",
			mutate: s3("{{uid}}/{{tenant}}/"),
			want:   "prefix may use only the variables",
		},
		{name: "a prefix every company shares is refused", mutate: s3("crewlet/"), want: msgPrefixUnique},
		{name: "a prefix naming only the namespace is refused", mutate: s3("{{namespace}}/"), want: msgPrefixUnique},
		// Names and namespaces hold '-': team-a/b-web and team-a-b/web would
		// both be team-a-b-web.
		{
			name:   "a prefix joining namespace and name by '-' is refused",
			mutate: s3("{{namespace}}-{{name}}/"),
			want:   msgPrefixUnique,
		},
		{
			name:   "a prefix joining name and namespace by '-' is refused",
			mutate: s3("{{name}}-{{namespace}}/"),
			want:   msgPrefixUnique,
		},
		{name: "a prefix joining namespace and name by '.' is accepted", mutate: s3("tenants/{{namespace}}.{{name}}/")},
		{name: "a prefix joining name and namespace by '/' is accepted", mutate: s3("{{name}}/{{namespace}}/")},
		{name: "a prefix by UID is accepted", mutate: s3("{{uid}}/")},
		// Without the '/', nimbus/web's prefix starts nimbus/web-2's.
		{
			name:   "a prefix that does not end with '/' is refused",
			mutate: s3("{{namespace}}/{{name}}"),
			want:   msgPrefixSlash,
		},
		{name: "a UID prefix that does not end with '/' is refused", mutate: s3("crewlet-{{uid}}"), want: msgPrefixSlash},
		// Crewlet trims every Tier A string, so the keys would start without it.
		{name: "a prefix starting with a space is refused", mutate: s3(" {{uid}}/"), want: msgPrefixTrimmed},
		{name: "a prefix starting with a tab is refused", mutate: s3("\t{{uid}}/"), want: msgPrefixTrimmed},
		{name: "a prefix holding a space after its start is accepted", mutate: s3("{{uid}}/ tenant/")},
		// Crewlet expands a ${NAME} reference in every Tier A string from the
		// pod's environment: to another length, and per pod.
		{name: "a prefix referring to PATH is refused", mutate: s3("{{uid}}/${PATH}/"), want: "prefix" + msgReference},
		{
			name:   "a prefix referring to the pod's node id is refused",
			mutate: s3("{{uid}}/${CREWLET_NODE_ID}/"),
			want:   "prefix" + msgReference,
		},
		{name: "a prefix holding a '$' that is no reference is accepted", mutate: s3("{{uid}}/$PATH/${1}/")},
		// A name or a namespace may be a name a reference takes (acme), and
		// a Company may set a variable of that name in spec.runtime.env.
		{
			name:   "a prefix whose expansion makes a reference of the Company's name is refused",
			mutate: s3("{{uid}}/${{{name}}}/"),
			want:   "prefix" + msgReference,
		},
		{
			name:   "a prefix whose expansion makes a reference ending in the namespace is refused",
			mutate: s3("{{uid}}/${X{{namespace}}}/"),
			want:   "prefix" + msgReference,
		},
		// Every UID holds '-', which no reference does.
		{name: "a prefix wrapping the UID in ${} is accepted", mutate: s3("${{{uid}}}/")},
		{name: "a '$' before a variable is accepted", mutate: s3("${{namespace}}/{{name}}/")},
		// Each variable counts at the most it stands for, and a character
		// is a character however many bytes it takes, as Crewlet counts it.
		{
			name:   "a prefix of names that comes to 1024 characters is accepted",
			mutate: s3(prefixComingTo(namesHead, "a", 1024)),
		},
		{
			name:   "a prefix of names that comes to 1025 characters is refused",
			mutate: s3(prefixComingTo(namesHead, "a", 1025)),
			want:   msgPrefixExpanded,
		},
		{name: "a prefix of 1024 characters past ASCII is accepted", mutate: s3(prefixComingTo(namesHead, "ü", 1024))},
		{
			name:   "a prefix of 1025 characters past ASCII is refused",
			mutate: s3(prefixComingTo(namesHead, "ü", 1025)),
			want:   msgPrefixExpanded,
		},
		{
			name:   "a prefix of namespaces that comes to 1024 characters is accepted",
			mutate: s3(prefixComingTo(namespacesHead, "a", 1024)),
		},
		{
			name:   "a prefix of namespaces that comes to 1025 characters is refused",
			mutate: s3(prefixComingTo(namespacesHead, "a", 1025)),
			want:   msgPrefixExpanded,
		},
		{name: "a prefix of UIDs that comes to 1024 characters is accepted", mutate: s3(prefixComingTo(uidsHead, "a", 1024))},
		{
			name:   "a prefix of UIDs that comes to 1025 characters is refused",
			mutate: s3(prefixComingTo(uidsHead, "a", 1025)),
			want:   msgPrefixExpanded,
		},
		{
			name: "an S3 endpoint that is not a URL is refused",
			mutate: func(c *v1.EngineClass) {
				s3("{{uid}}/")(c)
				c.Spec.Objects.S3.Endpoint = "minio.storage:9000"
			},
			want: "endpoint must be an absolute http or https URL",
		},
		// What Crewlet's S3 client refuses at start, before it sends a
		// request, whatever the bucket; test/crd's
		// TestS3SettingsFollowTheEngine holds each to an engine's start.
		{name: "an S3 region with a space is refused", mutate: s3Set(s3Region("eu central 1")), want: msgS3Region},
		{name: "an S3 region with an underscore is refused", mutate: s3Set(s3Region("eu_central_1")), want: msgS3Region},
		{name: "an S3 region ending in '.' is refused", mutate: s3Set(s3Region("eu-central-1.")), want: msgS3Region},
		{name: "an S3 region starting with '-' is refused", mutate: s3Set(s3Region("-eu")), want: msgS3Region},
		{name: "an S3 region ending in '-' is refused", mutate: s3Set(s3Region("eu-")), want: msgS3Region},
		{
			name:   "an S3 region of a label of 64 is refused",
			mutate: s3Set(s3Region(strings.Repeat("a", 64))),
			want:   msgS3Region,
		},
		{name: "an S3 region outside ASCII is refused", mutate: s3Set(s3Region("eü-central-1")), want: msgS3Region},
		{name: "an S3 region in upper case is accepted", mutate: s3Set(s3Region("EU-CENTRAL-1"))},
		{name: "an S3 region of a label of 63 is accepted", mutate: s3Set(s3Region(strings.Repeat("a", 63)))},
		{name: "R2's S3 region auto is accepted", mutate: s3Set(s3Region("auto"))},
		{
			name:   "an S3 region holding a '.' without path style is refused",
			mutate: s3Set(s3Region("eu.central")),
			want:   msgS3RegionDot,
		},
		{
			name:   "an S3 region holding a '.' with path style is accepted",
			mutate: s3Set(s3Region("eu.central"), func(s *v1.S3BucketSettings) { s.PathStyle = new(true) }),
		},
		{
			name:   "an S3 FIPS region beside an endpoint is refused",
			mutate: s3Set(s3Region("fips-us-east-1"), s3Endpoint("https://minio.storage.example")),
			want:   msgS3RegionFIPSEndpoint,
		},
		{
			name:   "an S3 region holding -fips beside an endpoint is refused",
			mutate: s3Set(s3Region("us-fipsy-1"), s3Endpoint("https://minio.storage.example")),
			want:   msgS3RegionFIPSEndpoint,
		},
		{name: "an S3 FIPS region on Amazon's endpoint is accepted", mutate: s3Set(s3Region("us-east-1-fips"))},
		{name: "an S3 FIPS region of AWS GovCloud is accepted", mutate: s3Set(s3Region("fips-us-gov-west-1"))},
		{
			name:   "an S3 FIPS region in China is refused",
			mutate: s3Set(s3Region("fips-cn-north-1")),
			want:   msgS3RegionFIPSChina,
		},
		{name: "an S3 region in China is accepted", mutate: s3Set(s3Region("cn-north-1"))},
		{name: "an S3 bucket named by an ARN is refused", mutate: s3Set(s3Bucket("arn:aws:s3:::crewlet")), want: msgS3Bucket},
		{name: "an S3 directory bucket is refused", mutate: s3Set(s3Bucket("crewlet--use1-az4--x-s3")), want: msgS3Bucket},
		{
			name:   "an S3 Local Zone directory bucket is refused",
			mutate: s3Set(s3Bucket("crewlet--use1-az4--xa-s3")),
			want:   msgS3Bucket,
		},
		{name: "an S3 Outposts alias is refused", mutate: s3Set(s3Bucket("crewlet--op-s3")), want: msgS3Bucket},
		{name: "an S3 bucket holding '.' is accepted", mutate: s3Set(s3Bucket("crewlet.tenants"))},
		{
			name:   "an S3 endpoint with a query is refused",
			mutate: s3Set(s3Endpoint("https://minio.storage.example/?tenant=nimbus")),
			want:   msgS3EndpointQuery,
		},
		{name: "an S3 endpoint with an empty query is accepted", mutate: s3Set(s3Endpoint("https://minio.storage.example?"))},
		{
			name:   "an S3 endpoint on port 0 is refused",
			mutate: s3Set(s3Endpoint("http://minio.storage:0")),
			want:   msgS3EndpointPort,
		},
		{
			name:   "an S3 endpoint on port 65536 is refused",
			mutate: s3Set(s3Endpoint("http://minio.storage:65536")),
			want:   msgS3EndpointPort,
		},
		{name: "an S3 endpoint on port 9000 is accepted", mutate: s3Set(s3Endpoint("http://minio.storage:9000"))},
		{
			name:   "an S3 endpoint with two ports is refused",
			mutate: s3Set(s3Endpoint("http://minio.storage:9000:9000")),
			want:   msgS3EndpointHost,
		},
		{
			// Crewlet's S3 client decodes the zone and parses the address
			// again, which fails on what the decoding left.
			name:   "an S3 endpoint whose IPv6 zone is percent-encoded is refused",
			mutate: s3Set(s3Endpoint("https://[fe80::1%25e%20th0]:9000")),
			want:   msgS3EndpointHost,
		},
		{name: "an S3 endpoint with an IPv6 zone is accepted", mutate: s3Set(s3Endpoint("https://[fe80::1%25eth0]:9000"))},
		{
			name:   "an S3 endpoint with an upper-case scheme is accepted",
			mutate: s3Set(s3Endpoint("HTTPS://minio.storage.example")),
		},
		// What Crewlet refuses at start as an endpoint no request can reach.
		{
			name:   "an S3 endpoint of a scheme alone is refused",
			mutate: s3Set(s3Endpoint("http://")),
			want:   msgS3EndpointNoHost,
		},
		{
			name:   "an S3 endpoint of https:// alone is refused",
			mutate: s3Set(s3Endpoint("https://")),
			want:   msgS3EndpointNoHost,
		},
		{
			name:   "an S3 endpoint with a path and no host is refused",
			mutate: s3Set(s3Endpoint("http:///crewlet")),
			want:   msgS3EndpointNoHost,
		},
		{
			name:   "an S3 endpoint with a fragment and no host is refused",
			mutate: s3Set(s3Endpoint("http://#files")),
			want:   msgS3EndpointNoHost,
		},
		// What the operator refuses and Crewlet does not: the pod's own
		// address, where nothing listens (TestS3SettingsFollowTheEngine's
		// s3RefusesMore says why).
		{
			name:   "an S3 endpoint before a port with no host is refused",
			mutate: s3Set(s3Endpoint("http://:9000")),
			want:   msgS3EndpointLoopback,
		},
		{
			name:   "an S3 endpoint of a colon alone is refused",
			mutate: s3Set(s3Endpoint("http://:")),
			want:   msgS3EndpointLoopback,
		},
		{
			name:   "an S3 endpoint on localhost is refused",
			mutate: s3Set(s3Endpoint("http://localhost")),
			want:   msgS3EndpointLoopback,
		},
		{
			name:   "an S3 endpoint on localhost in mixed case is refused",
			mutate: s3Set(s3Endpoint("https://LocalHost:9000")),
			want:   msgS3EndpointLoopback,
		},
		{
			name:   "an S3 endpoint on localhost written absolute is refused",
			mutate: s3Set(s3Endpoint("http://localhost.:9000")),
			want:   msgS3EndpointLoopback,
		},
		{
			name:   "an S3 endpoint on 127.0.0.1 is refused",
			mutate: s3Set(s3Endpoint("http://127.0.0.1:9000")),
			want:   msgS3EndpointLoopback,
		},
		{
			name:   "an S3 endpoint elsewhere in 127.0.0.0/8 is refused",
			mutate: s3Set(s3Endpoint("http://127.2.3.4")),
			want:   msgS3EndpointLoopback,
		},
		{
			name:   "an S3 endpoint at the top of 127.0.0.0/8 is refused",
			mutate: s3Set(s3Endpoint("http://127.255.255.255:9000")),
			want:   msgS3EndpointLoopback,
		},
		{
			name:   "an S3 endpoint on ::1 is refused",
			mutate: s3Set(s3Endpoint("http://[::1]:9000")),
			want:   msgS3EndpointLoopback,
		},
		{
			name:   "an S3 endpoint on ::1 written in full is refused",
			mutate: s3Set(s3Endpoint("http://[0:0:0:0:0:0:0:1]")),
			want:   msgS3EndpointLoopback,
		},
		{
			name:   "an S3 endpoint on ::1 with a zone is refused",
			mutate: s3Set(s3Endpoint("http://[::1%25lo]:9000")),
			want:   msgS3EndpointLoopback,
		},
		{
			name:   "an S3 endpoint on 0.0.0.0 is refused",
			mutate: s3Set(s3Endpoint("http://0.0.0.0:9000")),
			want:   msgS3EndpointLoopback,
		},
		{
			name:   "an S3 endpoint on :: is refused",
			mutate: s3Set(s3Endpoint("http://[::]:9000")),
			want:   msgS3EndpointLoopback,
		},
		{
			name:   "an S3 endpoint on :: written in full is refused",
			mutate: s3Set(s3Endpoint("http://[0:0:0:0:0:0:0:0]")),
			want:   msgS3EndpointLoopback,
		},
		{
			name:   "an S3 endpoint on 127.0.0.1 mapped into IPv6 is refused",
			mutate: s3Set(s3Endpoint("http://[::ffff:127.0.0.1]:9000")),
			want:   msgS3EndpointLoopback,
		},
		{
			name:   "an S3 endpoint on 127.0.0.1 mapped into IPv6 in hex is refused",
			mutate: s3Set(s3Endpoint("http://[::FFFF:7f00:1]")),
			want:   msgS3EndpointLoopback,
		},
		{
			name:   "an S3 endpoint on 127.0.0.2 mapped into IPv6 in full is refused",
			mutate: s3Set(s3Endpoint("http://[0:0:0:0:0:ffff:127.0.0.2]")),
			want:   msgS3EndpointLoopback,
		},
		{
			name:   "an S3 endpoint on 0.0.0.0 mapped into IPv6 is refused",
			mutate: s3Set(s3Endpoint("http://[::ffff:0.0.0.0]")),
			want:   msgS3EndpointLoopback,
		},
		{
			name:   "an S3 endpoint on 0.0.0.0 mapped into IPv6 in hex is refused",
			mutate: s3Set(s3Endpoint("http://[::ffff:0:0]:9000")),
			want:   msgS3EndpointLoopback,
		},
		{
			name:   "an S3 endpoint on a name beginning localhost is accepted",
			mutate: s3Set(s3Endpoint("http://localhost.storage.example:9000")),
		},
		{
			name:   "an S3 endpoint on a name ending localhost is accepted",
			mutate: s3Set(s3Endpoint("http://minio-localhost:9000")),
		},
		{name: "an S3 endpoint on a name beginning 127 is accepted", mutate: s3Set(s3Endpoint("http://127.storage.example"))},
		{name: "an S3 endpoint on 128.0.0.1 is accepted", mutate: s3Set(s3Endpoint("http://128.0.0.1:9000"))},
		{name: "an S3 endpoint on 126.255.255.255 is accepted", mutate: s3Set(s3Endpoint("http://126.255.255.255"))},
		{name: "an S3 endpoint on ::2 is accepted", mutate: s3Set(s3Endpoint("http://[::2]:9000"))},
		{
			name:   "an S3 endpoint on a private address mapped into IPv6 is accepted",
			mutate: s3Set(s3Endpoint("http://[::ffff:10.0.0.1]:9000")),
		},
		{
			name:   "an S3 endpoint on an IPv4-compatible address, which is not 127.0.0.1 is accepted",
			mutate: s3Set(s3Endpoint("http://[::127.0.0.1]:9000")),
		},
		{name: "an S3 endpoint on a private address is accepted", mutate: s3Set(s3Endpoint("http://10.0.0.1:9000"))},
	})
}

// s3Set is an EngineClass mutation to S3, of region eu-west-1 and bucket
// crewlet-files, with each of set applied to its settings.
func s3Set(set ...func(*v1.S3BucketSettings)) func(*v1.EngineClass) {
	return func(c *v1.EngineClass) {
		s3 := v1.S3BucketSettings{Region: "eu-west-1", Bucket: "crewlet-files"}
		for _, f := range set {
			f(&s3)
		}
		c.Spec.Objects = v1.ObjectSettings{Backend: v1.ObjectBackendS3, S3: s3}
	}
}

// s3Region, s3Bucket and s3Endpoint set one of an S3BucketSettings' fields.
func s3Region(r string) func(*v1.S3BucketSettings) {
	return func(s *v1.S3BucketSettings) { s.Region = r }
}
func s3Bucket(b string) func(*v1.S3BucketSettings) {
	return func(s *v1.S3BucketSettings) { s.Bucket = b }
}
func s3Endpoint(e string) func(*v1.S3BucketSettings) {
	return func(s *v1.S3BucketSettings) { s.Endpoint = e }
}

// engineDigestImage is the engine image pinned by digest.
const engineDigestImage = "ghcr.io/crewlet/crewlet@sha256:" +
	"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestEngineClassExposure(t *testing.T) {
	webhooks := func(w v1.WebhookExposure) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) { c.Spec.Exposure.Webhooks = w }
	}
	gatewayHost := func(hostname string) func(*v1.EngineClass) {
		return webhooks(v1.WebhookExposure{Mode: v1.WebhookExposureGateway, Gateway: gatewayExposure(), Hostname: hostname})
	}
	api := func(a v1.APIExposure) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) { c.Spec.Exposure.API = a }
	}
	apiGatewayHost := func(hostname string) func(*v1.EngineClass) {
		return api(v1.APIExposure{Mode: v1.APIExposureGateway, Gateway: gatewayExposure(), Hostname: hostname})
	}
	proxies := func(blocks ...string) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) { c.Spec.Exposure.TrustedProxies = blocks }
	}
	artifacts := func(a v1.ArtifactExposure) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) { c.Spec.Exposure.Artifacts = a }
	}
	artifactsGatewayHost := func(hostname string) func(*v1.EngineClass) {
		return artifacts(v1.ArtifactExposure{
			Mode: v1.ArtifactExposureGateway, Gateway: gatewayExposure(), Hostname: hostname,
		})
	}
	const (
		apiHost              = "{{uid}}.api.internal.example.com"
		artifactsHost        = "{{uid}}.usercontent.example"
		msgAPIHostNeedsRoute = "webhooks.mode APIHost needs api.mode Gateway or Ingress"
		msgTrustedProxies    = "trustedProxies must be canonical CIDRs"
		msgArtifactsHost     = "artifacts.hostname must differ from api.hostname and webhooks.hostname, " +
			"and neither may be under it"
	)

	runCreateCases(t, engineClass, []createCase[*v1.EngineClass]{
		{name: "Gateway webhooks are accepted", mutate: gatewayHost(webhookHost)},
		{
			name:   "a hostname from namespace and name is accepted",
			mutate: gatewayHost("{{name}}.{{namespace}}.hooks.example.com"),
		},
		{
			name: "Ingress webhooks with TLS are accepted",
			mutate: webhooks(v1.WebhookExposure{
				Mode:     v1.WebhookExposureIngress,
				Ingress:  ingressWithTLS("{{name}}-webhooks-tls"),
				Hostname: webhookHost,
			}),
		},
		{
			name: "External webhooks without forwarders and no network policy are accepted",
			mutate: func(c *v1.EngineClass) {
				c.Spec.NetworkPolicy = v1.NetworkPolicySettings{Mode: v1.NetworkPolicyNone}
				c.Spec.Exposure.Webhooks = v1.WebhookExposure{Mode: v1.WebhookExposureExternal}
			},
		},
		{
			// Under Isolated the public port admits only where webhooks
			// arrive from; with no forwarder named it admits nobody.
			name:   "Isolated External webhooks without forwarders are refused",
			mutate: webhooks(v1.WebhookExposure{Mode: v1.WebhookExposureExternal}),
			want:   "networkPolicy Isolated with External webhooks needs webhooks.external.forwarders",
		},
		{
			name: "forwarders with no network policy are refused",
			mutate: func(c *v1.EngineClass) {
				c.Spec.NetworkPolicy = v1.NetworkPolicySettings{Mode: v1.NetworkPolicyNone}
				c.Spec.Exposure.Webhooks = v1.WebhookExposure{Mode: v1.WebhookExposureExternal, External: v1.ExternalExposure{
					Forwarders: []v1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{}}},
				}}
			},
			want: "webhooks.external.forwarders apply to networkPolicy mode Isolated only",
		},
		{
			name: "External webhooks with their forwarders are accepted",
			mutate: webhooks(v1.WebhookExposure{Mode: v1.WebhookExposureExternal, External: v1.ExternalExposure{
				Forwarders: []v1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"kubernetes.io/metadata.name": "tunnel"},
				}}},
			}}),
		},
		{
			name: "external with mode Gateway is refused",
			mutate: webhooks(v1.WebhookExposure{
				Mode: v1.WebhookExposureGateway, Gateway: gatewayExposure(), Hostname: webhookHost,
				External: v1.ExternalExposure{Forwarders: []v1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{}}}},
			}),
			want: "external is allowed with mode External only",
		},
		{
			name:   "Gateway without gateway is refused",
			mutate: webhooks(v1.WebhookExposure{Mode: v1.WebhookExposureGateway, Hostname: webhookHost}),
			want:   msgGatewayMode,
		},
		{
			name:   "gateway with mode External is refused",
			mutate: webhooks(v1.WebhookExposure{Mode: v1.WebhookExposureExternal, Gateway: gatewayExposure()}),
			want:   msgGatewayMode,
		},
		{
			name:   "Ingress without ingress is refused",
			mutate: webhooks(v1.WebhookExposure{Mode: v1.WebhookExposureIngress, Hostname: webhookHost}),
			want:   msgIngressMode,
		},
		{
			name:   "Gateway without a hostname is refused",
			mutate: webhooks(v1.WebhookExposure{Mode: v1.WebhookExposureGateway, Gateway: gatewayExposure()}),
			want:   msgHostnameMode,
		},
		{
			name:   "a hostname with mode None is refused",
			mutate: webhooks(v1.WebhookExposure{Mode: v1.WebhookExposureNone, Hostname: webhookHost}),
			want:   msgHostnameMode,
		},
		{
			name:   "a hostname with an unknown variable is refused",
			mutate: gatewayHost("{{tenant}}.hooks.example.com"),
			want:   msgHostnameVars,
		},
		{
			name:   "a hostname every company shares is refused",
			mutate: gatewayHost("hooks.example.com"),
			want:   msgHostnameUnique,
		},
		{
			name:   "a hostname joining namespace and name by '-' is refused",
			mutate: gatewayHost("{{namespace}}-{{name}}.hooks.example.com"),
			want:   msgHostnameUnique,
		},
		{
			name:   "a hostname joining name and namespace by '-' is refused",
			mutate: gatewayHost("{{name}}-{{namespace}}.hooks.example.com"),
			want:   msgHostnameUnique,
		},
		{
			name:   "a hostname joining name and namespace by '.' is accepted",
			mutate: gatewayHost("{{name}}.{{namespace}}.hooks.example.com"),
		},
		{
			name:   "a hostname joining namespace and name by '.' is accepted",
			mutate: gatewayHost("{{namespace}}.{{name}}.hooks.example.com"),
		},
		{
			name:   "a hostname that is no DNS name is refused",
			mutate: gatewayHost("{{uid}}.Hooks_Example.com"),
			want:   msgHostnameDNS,
		},
		{
			name: "a TLS Secret name with an unknown variable is refused",
			mutate: webhooks(v1.WebhookExposure{
				Mode:     v1.WebhookExposureIngress,
				Ingress:  ingressWithTLS("{{tenant}}-tls"),
				Hostname: webhookHost,
			}),
			want: "secretName may use only the variables",
		},

		// The API's exposure follows the same rules as the webhooks'.
		{name: "a Gateway API route is accepted", mutate: apiGatewayHost(apiHost)},
		{
			name: "annotations for the engine Service are accepted",
			mutate: func(c *v1.EngineClass) {
				c.Spec.Service.Annotations = map[string]string{
					"cloud.google.com/backend-config": `{"ports": {"public": "crewlet-public"}}`,
				}
			},
		},
		{
			name: "a Gateway API route beside the webhooks' on another host is accepted",
			mutate: func(c *v1.EngineClass) {
				gatewayHost(webhookHost)(c)
				apiGatewayHost(apiHost)(c)
			},
		},
		{
			// Both routes take every path of their host: on one host,
			// which listener answers would be the Gateway's choice.
			name: "a Gateway API route on the webhooks' host is refused",
			mutate: func(c *v1.EngineClass) {
				gatewayHost(webhookHost)(c)
				apiGatewayHost(webhookHost)(c)
			},
			want: "webhooks.hostname and api.hostname must differ",
		},
		// Webhooks on the API's host: the one host takes both, so the
		// webhooks name no host or route of their own.
		{
			name: "webhooks on the host of an API Gateway route are accepted",
			mutate: func(c *v1.EngineClass) {
				webhooks(v1.WebhookExposure{Mode: v1.WebhookExposureAPIHost})(c)
				apiGatewayHost(apiHost)(c)
			},
		},
		{
			name: "webhooks on the host of an API Ingress are accepted",
			mutate: func(c *v1.EngineClass) {
				webhooks(v1.WebhookExposure{Mode: v1.WebhookExposureAPIHost})(c)
				api(v1.APIExposure{Mode: v1.APIExposureIngress, Ingress: ingressWithTLS("{{name}}-api-tls"), Hostname: apiHost})(c)
			},
		},
		{
			name:   "webhooks on the API's host with no API route are refused",
			mutate: webhooks(v1.WebhookExposure{Mode: v1.WebhookExposureAPIHost}),
			want:   msgAPIHostNeedsRoute,
		},
		{
			name: "webhooks on the API's host under an explicit ClusterInternal API are refused",
			mutate: func(c *v1.EngineClass) {
				webhooks(v1.WebhookExposure{Mode: v1.WebhookExposureAPIHost})(c)
				api(v1.APIExposure{Mode: v1.APIExposureClusterInternal})(c)
			},
			want: msgAPIHostNeedsRoute,
		},
		{
			name: "webhooks on the API's host with a hostname of their own are refused",
			mutate: func(c *v1.EngineClass) {
				webhooks(v1.WebhookExposure{Mode: v1.WebhookExposureAPIHost, Hostname: webhookHost})(c)
				apiGatewayHost(apiHost)(c)
			},
			want: msgHostnameMode,
		},
		{
			name: "webhooks on the API's host with Gateways of their own are refused",
			mutate: func(c *v1.EngineClass) {
				webhooks(v1.WebhookExposure{Mode: v1.WebhookExposureAPIHost, Gateway: gatewayExposure()})(c)
				apiGatewayHost(apiHost)(c)
			},
			want: msgGatewayMode,
		},
		{
			name: "webhooks on the API's host with an Ingress of their own are refused",
			mutate: func(c *v1.EngineClass) {
				webhooks(v1.WebhookExposure{Mode: v1.WebhookExposureAPIHost, Ingress: ingressWithTLS("{{name}}-tls")})(c)
				apiGatewayHost(apiHost)(c)
			},
			want: msgIngressMode,
		},
		{
			name:   "an API Gateway without gateway is refused",
			mutate: api(v1.APIExposure{Mode: v1.APIExposureGateway, Hostname: apiHost}),
			want:   msgGatewayMode,
		},
		{
			name:   "an API Ingress without ingress is refused",
			mutate: api(v1.APIExposure{Mode: v1.APIExposureIngress, Hostname: apiHost}),
			want:   msgIngressMode,
		},
		{
			name:   "a ClusterInternal API with a hostname is refused",
			mutate: api(v1.APIExposure{Mode: v1.APIExposureClusterInternal, Hostname: apiHost}),
			want:   msgHostnameMode,
		},
		{
			name:   "an API hostname every company shares is refused",
			mutate: apiGatewayHost("api.example.com"),
			want:   msgHostnameUnique,
		},
		{
			name:   "an API hostname joining namespace and name by '-' is refused",
			mutate: apiGatewayHost("{{namespace}}-{{name}}.api.example.com"),
			want:   msgHostnameUnique,
		},
		{
			name:   "an API hostname with an unknown variable is refused",
			mutate: apiGatewayHost("{{x}}.{{uid}}.example.com"),
			want:   msgHostnameVars,
		},
		{
			name:   "an API hostname that is no DNS name is refused",
			mutate: apiGatewayHost("{{uid}}..example.com"),
			want:   msgHostnameDNS,
		},
		// The API's host is a browser's address, which Crewlet refuses to
		// start on when its last label is a number.
		{
			name:   "an API hostname ending in a number is refused",
			mutate: apiGatewayHost("{{uid}}.123"),
			want:   msgHostnameNumber,
		},
		{
			name:   "an API hostname ending in a hexadecimal number is refused",
			mutate: apiGatewayHost("{{uid}}.0x1f"),
			want:   msgHostnameNumber,
		},
		{name: "an API hostname ending in 0x is refused", mutate: apiGatewayHost("{{uid}}.0x"), want: msgHostnameNumber},
		{
			name:   "an API hostname ending in an IPv4 address is refused",
			mutate: apiGatewayHost("{{uid}}.10.0.0.1"),
			want:   msgHostnameNumber,
		},
		{name: "an API hostname ending in a label with a letter is accepted", mutate: apiGatewayHost("{{uid}}.123x")},
		{name: "an API hostname ending in a hexadecimal word is accepted", mutate: apiGatewayHost("{{uid}}.0xg")},
		{
			// Whether {{namespace}} is a number is the Company's to say,
			// so the operator decides it per Company (AddressRefused).
			name:   "an API hostname ending in a variable is accepted",
			mutate: apiGatewayHost("{{uid}}.{{name}}.{{namespace}}"),
		},
		// The webhooks' host is no browser's address, and Crewlet takes a
		// host whose last label is a number as api.public.external_url.
		{name: "a webhooks hostname ending in a number is accepted", mutate: gatewayHost("{{uid}}.hooks.123")},
		{name: "a webhooks hostname ending in a hexadecimal number is accepted", mutate: gatewayHost("{{uid}}.hooks.0x1f")},

		// Under networkPolicy Isolated the operator has to know where an
		// Ingress controller runs, or its policy would refuse everything the
		// Ingress forwards.
		{
			name: "Isolated Ingress webhooks without controllerNamespaces are refused",
			mutate: webhooks(v1.WebhookExposure{
				Mode:     v1.WebhookExposureIngress,
				Ingress:  &v1.IngressExposure{ClassName: ingressClass},
				Hostname: webhookHost,
			}),
			want: msgIngressControllerNamespaces,
		},
		{
			name: "an Isolated Ingress API without controllerNamespaces is refused",
			mutate: api(v1.APIExposure{
				Mode:     v1.APIExposureIngress,
				Ingress:  &v1.IngressExposure{ClassName: "internal"},
				Hostname: apiHost,
			}),
			want: msgIngressControllerNamespaces,
		},
		{
			name: "Ingress webhooks without controllerNamespaces and no network policy are accepted",
			mutate: func(c *v1.EngineClass) {
				c.Spec.NetworkPolicy = v1.NetworkPolicySettings{Mode: v1.NetworkPolicyNone}
				c.Spec.Exposure.Webhooks = v1.WebhookExposure{
					Mode:     v1.WebhookExposureIngress,
					Ingress:  &v1.IngressExposure{ClassName: ingressClass},
					Hostname: webhookHost,
				}
			},
		},
		{
			name: "Gateway proxy namespaces are accepted",
			mutate: func(c *v1.EngineClass) {
				gatewayHost(webhookHost)(c)
				c.Spec.Exposure.Webhooks.Gateway.ProxyNamespaces = []string{"envoy-gateway-system"}
			},
		},
		{
			name: "a proxy namespace that is no namespace name is refused",
			mutate: func(c *v1.EngineClass) {
				gatewayHost(webhookHost)(c)
				c.Spec.Exposure.Webhooks.Gateway.ProxyNamespaces = []string{"Envoy_Gateway"}
			},
			want: "spec.exposure.webhooks.gateway.proxyNamespaces[0]",
		},
		// The artifacts' route, which serves https alone.
		{name: "a Gateway artifacts route is accepted", mutate: artifactsGatewayHost(artifactsHost)},
		{
			name: "an artifacts route of one shared host is accepted",
			mutate: func(c *v1.EngineClass) {
				artifactsGatewayHost(artifactsHost)(c)
				c.Spec.Exposure.Artifacts.Origins = v1.ArtifactOriginsShared
			},
		},
		{
			name: "an Ingress artifacts route with TLS is accepted",
			mutate: artifacts(v1.ArtifactExposure{
				Mode: v1.ArtifactExposureIngress, Ingress: ingressWithTLS("{{name}}-artifacts-tls"), Hostname: artifactsHost,
			}),
		},
		{
			// Crewlet refuses an artifact origin over plain http on a
			// routable host.
			name: "an Ingress artifacts route without TLS is refused",
			mutate: artifacts(v1.ArtifactExposure{
				Mode: v1.ArtifactExposureIngress, Hostname: artifactsHost,
				Ingress: &v1.IngressExposure{ClassName: ingressClass, ControllerNamespaces: []string{"ingress-nginx"}},
			}),
			want: "an Ingress for artifacts needs ingress.tls",
		},
		{
			name: "an Isolated Ingress artifacts route without controllerNamespaces is refused",
			mutate: func(c *v1.EngineClass) {
				ingress := ingressWithTLS("{{name}}-artifacts-tls")
				ingress.ControllerNamespaces = nil
				c.Spec.Exposure.Artifacts = v1.ArtifactExposure{
					Mode: v1.ArtifactExposureIngress, Ingress: ingress, Hostname: artifactsHost,
				}
			},
			want: msgIngressControllerNamespaces,
		},
		{
			name:   "an artifacts Gateway without gateway is refused",
			mutate: artifacts(v1.ArtifactExposure{Mode: v1.ArtifactExposureGateway, Hostname: artifactsHost}),
			want:   msgGatewayMode,
		},
		{
			name:   "an artifacts hostname with mode None is refused",
			mutate: artifacts(v1.ArtifactExposure{Mode: v1.ArtifactExposureNone, Hostname: artifactsHost}),
			want:   msgHostnameMode,
		},
		{
			name:   "artifacts origins with mode None are refused",
			mutate: artifacts(v1.ArtifactExposure{Mode: v1.ArtifactExposureNone, Origins: v1.ArtifactOriginsShared}),
			want:   "origins is allowed with modes Gateway and Ingress only",
		},
		{
			name: "External artifacts without forwarders and no network policy are accepted",
			mutate: func(c *v1.EngineClass) {
				c.Spec.NetworkPolicy = v1.NetworkPolicySettings{Mode: v1.NetworkPolicyNone}
				c.Spec.Exposure.Artifacts = v1.ArtifactExposure{Mode: v1.ArtifactExposureExternal}
			},
		},
		{
			// Under Isolated the artifact port admits only where artifacts
			// arrive from; with no forwarder named it admits nobody.
			name:   "Isolated External artifacts without forwarders are refused",
			mutate: artifacts(v1.ArtifactExposure{Mode: v1.ArtifactExposureExternal}),
			want:   "networkPolicy Isolated with External artifacts needs artifacts.external.forwarders",
		},
		{
			name: "artifact forwarders with no network policy are refused",
			mutate: func(c *v1.EngineClass) {
				c.Spec.NetworkPolicy = v1.NetworkPolicySettings{Mode: v1.NetworkPolicyNone}
				c.Spec.Exposure.Artifacts = v1.ArtifactExposure{Mode: v1.ArtifactExposureExternal, External: v1.ExternalExposure{
					Forwarders: []v1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{}}},
				}}
			},
			want: "artifacts.external.forwarders apply to networkPolicy mode Isolated only",
		},
		{
			name: "External artifacts with their forwarders are accepted",
			mutate: artifacts(v1.ArtifactExposure{Mode: v1.ArtifactExposureExternal, External: v1.ExternalExposure{
				Forwarders: []v1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{corev1.LabelMetadataName: "edge"},
				}}},
			}}),
		},
		{
			name: "artifacts external with mode Gateway is refused",
			mutate: artifacts(v1.ArtifactExposure{
				Mode: v1.ArtifactExposureGateway, Gateway: gatewayExposure(), Hostname: artifactsHost,
				External: v1.ExternalExposure{Forwarders: []v1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{}}}},
			}),
			want: "external is allowed with mode External only",
		},
		{
			name:   "an artifacts hostname with mode External is refused",
			mutate: artifacts(v1.ArtifactExposure{Mode: v1.ArtifactExposureExternal, Hostname: artifactsHost}),
			want:   msgHostnameMode,
		},
		{
			name:   "an artifacts hostname ending in a number is refused",
			mutate: artifactsGatewayHost("{{uid}}.123"),
			want:   "hostname may not end in a label that is a number",
		},
		{
			name:   "an artifacts hostname shared by two companies is refused",
			mutate: artifactsGatewayHost("{{name}}-{{namespace}}.usercontent.example"),
			want:   "hostname must contain {{uid}}",
		},
		{
			name: "an artifacts route on the API's host is refused",
			mutate: func(c *v1.EngineClass) {
				apiGatewayHost(apiHost)(c)
				artifactsGatewayHost(apiHost)(c)
			},
			want: msgArtifactsHost,
		},
		{
			// A cookie scoped to the artifacts' host would reach the API.
			name: "an API host under the artifacts' host is refused",
			mutate: func(c *v1.EngineClass) {
				apiGatewayHost("api." + artifactsHost)(c)
				artifactsGatewayHost(artifactsHost)(c)
			},
			want: msgArtifactsHost,
		},
		{
			name: "a webhooks host under the artifacts' host is refused",
			mutate: func(c *v1.EngineClass) {
				gatewayHost("hooks." + artifactsHost)(c)
				artifactsGatewayHost(artifactsHost)(c)
			},
			want: msgArtifactsHost,
		},
		{
			name: "artifacts on a domain of their own beside the API and the webhooks are accepted",
			mutate: func(c *v1.EngineClass) {
				gatewayHost(webhookHost)(c)
				apiGatewayHost(apiHost)(c)
				artifactsGatewayHost(artifactsHost)(c)
			},
		},
		{name: "trusted proxies are accepted", mutate: proxies("10.244.0.0/16", "192.0.2.7/32", "fd00:10:244::/56")},
		{
			// Crewlet reads a bare address as a host or as a typo for a
			// block, and guesses neither.
			name:   "a trusted proxy that is an address, not a block, is refused",
			mutate: proxies("10.0.0.7"),
			want:   msgTrustedProxies,
		},
		{name: "a trusted proxy of the whole address space is refused", mutate: proxies("::/0"), want: msgTrustedProxies},
		{name: "a trusted proxy with host bits set is refused", mutate: proxies("10.0.0.7/8"), want: msgTrustedProxies},
	})
}

func TestEngineClassNetworkPolicy(t *testing.T) {
	platform := &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "platform-system"}}
	policy := func(p v1.NetworkPolicySettings) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) { c.Spec.NetworkPolicy = p }
	}
	except := func(cidrs ...string) func(*v1.EngineClass) {
		return policy(v1.NetworkPolicySettings{Egress: v1.NetworkPolicyEgress{ExceptCIDRs: cidrs}})
	}
	const msgCIDR = "exceptCIDRs must be canonical CIDRs"
	runCreateCases(t, engineClass, []createCase[*v1.EngineClass]{
		{
			name: "API consumers and egress peers are accepted",
			mutate: policy(v1.NetworkPolicySettings{
				APIConsumers: []v1.NetworkPolicyPeer{{
					NamespaceSelector: platform,
					PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"app": "control-plane"}},
				}},
				Egress: v1.NetworkPolicyEgress{To: []v1.NetworkPolicyPeer{{NamespaceSelector: platform}}},
			}),
		},
		{
			name:   "an API consumer without a namespace selector is refused",
			mutate: policy(v1.NetworkPolicySettings{APIConsumers: []v1.NetworkPolicyPeer{{PodSelector: platform}}}),
			want:   "spec.networkPolicy.apiConsumers[0].namespaceSelector: Required value",
		},
		{
			name: "API consumers with mode None are refused",
			mutate: policy(v1.NetworkPolicySettings{
				Mode:         v1.NetworkPolicyNone,
				APIConsumers: []v1.NetworkPolicyPeer{{NamespaceSelector: platform}},
			}),
			want: "apiConsumers and egress apply to mode Isolated only",
		},
		{
			name: "egress with mode None is refused",
			mutate: policy(v1.NetworkPolicySettings{
				Mode:   v1.NetworkPolicyNone,
				Egress: v1.NetworkPolicyEgress{ExceptCIDRs: []string{"10.0.0.0/8"}},
			}),
			want: "apiConsumers and egress apply to mode Isolated only",
		},
		{name: "IPv4 and IPv6 blocks are accepted", mutate: except("10.0.0.0/8", "fd00:10::/48", "192.168.1.7/32")},
		{name: "an address that is no CIDR is refused", mutate: except("10.0.0.1"), want: msgCIDR},
		{name: "a CIDR with host bits set is refused", mutate: except("10.0.0.1/8"), want: msgCIDR},
		// The whole address space as an exception would leave the engine
		// nothing, and the API server refuses an ipBlock whose except is its
		// cidr.
		{name: "the whole IPv4 space is refused", mutate: except("0.0.0.0/0"), want: msgCIDR},
		{name: "the whole IPv6 space is refused", mutate: except("::/0"), want: msgCIDR},
	})
}

func TestEngineClassPods(t *testing.T) {
	labels := func(l map[string]string) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) { c.Spec.PodTemplate.Metadata.Labels = l }
	}
	annotations := func(a map[string]string) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) { c.Spec.PodTemplate.Metadata.Annotations = a }
	}
	runCreateCases(t, engineClass, []createCase[*v1.EngineClass]{
		{name: "extra pod labels are accepted", mutate: labels(map[string]string{"team": "platform"})},
		{
			name:   "a pod label under crewlet.ai/ is refused",
			mutate: labels(map[string]string{"crewlet.ai/pool": "x"}),
			want:   msgReservedLabels,
		},
		{
			name:   "a pod label under app.kubernetes.io/ is refused",
			mutate: labels(map[string]string{"app.kubernetes.io/name": "x"}),
			want:   msgReservedLabels,
		},
		{
			name: "extra pod annotations, a mesh's port exclusions among them, are accepted",
			mutate: annotations(map[string]string{
				"example.com/team": "payments",
				"traffic.sidecar.istio.io/excludeOutboundPorts": "5432",
				"app.kubernetes.io/note":                        "x",
			}),
		},
		{
			// The operator reads crewlet.ai/leaf-listener back off the data
			// pods to keep the broker's policy, so a class that set it would
			// keep the policy for pods that open no listener.
			name:   "a pod annotation under crewlet.ai/ is refused",
			mutate: annotations(map[string]string{"crewlet.ai/leaf-listener": "open"}),
			want:   msgReservedAnnotations,
		},
		{
			name:   "an OTLP endpoint that is not a URL is refused",
			mutate: func(c *v1.EngineClass) { c.Spec.Telemetry = v1.TelemetrySettings{OTLPEndpoint: "otel-collector:4318"} },
			want:   "otlpEndpoint must be an absolute http or https URL",
		},
		{
			name: "service account annotations are accepted",
			mutate: func(c *v1.EngineClass) {
				c.Spec.ServiceAccount.Annotations = map[string]string{
					"eks.amazonaws.com/role-arn": "arn:aws:iam::111122223333:role/crewlet-engine",
				}
			},
		},
		{
			name: "env from a literal and from a platform Secret is accepted",
			mutate: classEnv(
				v1.ClassEnvVar{Name: "PLATFORM_URL", Value: new("https://platform.example")},
				v1.ClassEnvVar{Name: platformKeyVar, ValueFrom: platformKey},
			),
		},
		{
			name:   "an env var with both value and valueFrom is refused",
			mutate: classEnv(v1.ClassEnvVar{Name: platformKeyVar, Value: new("x"), ValueFrom: platformKey}),
			want:   msgEnvExactlyOne,
		},
		{
			name:   "an env var with neither value nor valueFrom is refused",
			mutate: classEnv(v1.ClassEnvVar{Name: platformKeyVar}),
			want:   msgEnvExactlyOne,
		},
		{
			name:   "a CREWLET_ variable is refused",
			mutate: classEnv(v1.ClassEnvVar{Name: "CREWLET_NODE_ID", Value: new("x")}),
			want:   msgEnvReserved,
		},
		{
			name:   "OPENAI_API_KEY is refused",
			mutate: classEnv(v1.ClassEnvVar{Name: "OPENAI_API_KEY", ValueFrom: platformKey}),
			want:   msgProviderKeyEnv,
		},
	})
}

func TestEngineClassSeatPools(t *testing.T) {
	pools := func(p v1.SeatPoolSettings) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) { c.Spec.SeatPools = p }
	}
	scratch := func(size string) func(*v1.EngineClass) {
		return pools(v1.SeatPoolSettings{
			Policy: v1.SeatPoolsAllowed, MaxPods: 6,
			Defaults: v1.SeatPoolDefaults{ScratchSizeLimit: new(resource.MustParse(size))},
		})
	}
	runCreateCases(t, engineClass, []createCase[*v1.EngineClass]{
		{
			name: "every setting under Allowed is accepted",
			mutate: pools(v1.SeatPoolSettings{
				Policy:       v1.SeatPoolsAllowed,
				AllowPerSeat: new(true),
				MaxPods:      6,
				Defaults: v1.SeatPoolDefaults{
					MaxConcurrentTurns: 4,
					Resources: &corev1.ResourceRequirements{
						Requests: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("1Gi")},
					},
					TerminationGracePeriodSeconds: 600,
					ScratchSizeLimit:              new(resource.MustParse("4Gi")),
					SandboxSizeLimit:              new(resource.MustParse("40Gi")),
				},
			}),
		},
		{name: "Forbidden alone is accepted", mutate: pools(v1.SeatPoolSettings{Policy: v1.SeatPoolsForbidden})},
		{
			name:   "allowPerSeat under Forbidden is refused",
			mutate: pools(v1.SeatPoolSettings{Policy: v1.SeatPoolsForbidden, AllowPerSeat: new(true)}),
			want:   msgPoolsAllowedOnly,
		},
		{
			name:   "maxPods under Forbidden is refused",
			mutate: pools(v1.SeatPoolSettings{Policy: v1.SeatPoolsForbidden, MaxPods: 6}),
			want:   msgPoolsAllowedOnly,
		},
		{
			// The policy defaults to Forbidden, so a class that sets only
			// a limit has pools it does not allow.
			name:   "defaults with no policy are refused",
			mutate: pools(v1.SeatPoolSettings{Defaults: v1.SeatPoolDefaults{MaxConcurrentTurns: 4}}),
			want:   msgPoolsAllowedOnly,
		},
		{
			name: "a seat RuntimeClass is accepted",
			mutate: pools(v1.SeatPoolSettings{
				Policy: v1.SeatPoolsAllowed, MaxPods: 6, RuntimeClassName: "gvisor",
			}),
		},
		{
			name:   "a seat RuntimeClass that is no name is refused",
			mutate: pools(v1.SeatPoolSettings{Policy: v1.SeatPoolsAllowed, MaxPods: 6, RuntimeClassName: "gVisor"}),
			want:   "runtimeClassName must be a RuntimeClass's name",
		},
		{
			name:   "a seat RuntimeClass under Forbidden is refused",
			mutate: pools(v1.SeatPoolSettings{Policy: v1.SeatPoolsForbidden, RuntimeClassName: "gvisor"}),
			want:   "runtimeClassName applies to policy Allowed only",
		},
		{
			name:   "a negative maxPods is refused",
			mutate: pools(v1.SeatPoolSettings{Policy: v1.SeatPoolsAllowed, MaxPods: -1}),
			want:   msgBelowOne,
		},
		{
			name:   "Allowed without maxPods is refused",
			mutate: pools(v1.SeatPoolSettings{Policy: v1.SeatPoolsAllowed, AllowPerSeat: new(true)}),
			want:   msgPoolsCapped,
		},
		{name: "a scratch limit of 1425Mi is accepted", mutate: scratch("1425Mi")},
		{name: "a scratch limit under 1425Mi is refused", mutate: scratch("1424Mi"), want: msgScratchFloor},
		{
			name: "a grace period under 30 seconds is refused",
			mutate: pools(v1.SeatPoolSettings{
				Policy: v1.SeatPoolsAllowed, MaxPods: 6,
				Defaults: v1.SeatPoolDefaults{TerminationGracePeriodSeconds: 10},
			}),
			want: "should be greater than or equal to 30",
		},
	})
}

// TestEngineClassSandboxes holds both limits on the volume an engine pod
// keeps its boxes in, a data pod's and a seat pod's, to the 1Gi a box needs
// at the least, in binary and decimal units alike.
func TestEngineClassSandboxes(t *testing.T) {
	data := func(size string) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) { c.Spec.Data.SandboxSizeLimit = new(resource.MustParse(size)) }
	}
	pools := func(size string) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) {
			c.Spec.SeatPools = v1.SeatPoolSettings{
				Policy: v1.SeatPoolsAllowed, MaxPods: 6,
				Defaults: v1.SeatPoolDefaults{SandboxSizeLimit: new(resource.MustParse(size))},
			}
		}
	}
	runCreateCases(t, engineClass, []createCase[*v1.EngineClass]{
		{name: "a data pod's limit of 1Gi is accepted", mutate: data("1Gi")},
		{name: "a data pod's limit of 1Gi in bytes is accepted", mutate: data("1073741824")},
		{name: "a data pod's limit of 500Gi is accepted", mutate: data("500Gi")},
		{name: "a data pod's limit under 1Gi is refused", mutate: data("1023Mi"), want: msgSandboxFloor},
		{name: "a data pod's limit of 1G, under 1Gi, is refused", mutate: data("1G"), want: msgSandboxFloor},
		{name: "a data pod's limit of zero is refused", mutate: data("0"), want: msgSandboxFloor},
		{name: "a seat pod's limit of 1Gi is accepted", mutate: pools("1Gi")},
		{name: "a seat pod's limit under 1Gi is refused", mutate: pools("1023Mi"), want: msgSandboxFloor},
		{name: "a seat pod's limit of 1G, under 1Gi, is refused", mutate: pools("1G"), want: msgSandboxFloor},
	})
}

// TestEngineClassDataScratch holds the limit on a data pod's scratch volume,
// its /tmp and HOME, to the 1425Mi the engine's session rooms and the
// processes it runs there need at the least, in binary and decimal units
// alike, with the data pods' own message rather than a seat pod's.
func TestEngineClassDataScratch(t *testing.T) {
	data := func(size string) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) { c.Spec.Data.ScratchSizeLimit = new(resource.MustParse(size)) }
	}
	runCreateCases(t, engineClass, []createCase[*v1.EngineClass]{
		{name: "a data pod's limit of 1425Mi is accepted", mutate: data("1425Mi")},
		{name: "a data pod's limit of 1425Mi in bytes is accepted", mutate: data("1494220800")},
		{name: "a data pod's limit of 100Gi is accepted", mutate: data("100Gi")},
		{name: "a data pod's limit under 1425Mi is refused", mutate: data("1424Mi"), want: msgDataScratchFloor},
		{name: "a data pod's limit of 1425M, under 1425Mi, is refused", mutate: data("1425M"), want: msgDataScratchFloor},
		{name: "a data pod's limit of zero is refused", mutate: data("0"), want: msgDataScratchFloor},
	})
}

// platformKeyVar is a variable a platform sets on every engine of a class,
// from platformKey, a Secret in the platform's namespace.
const platformKeyVar = "PLATFORM_KEY"

var platformKey = v1.NamespacedSecretValueSource{
	SecretKeyRef: v1.NamespacedSecretKeyReference{Namespace: platformKeyNS, Name: "platform-wiring", Key: "machineKey"},
}

func classEnv(env ...v1.ClassEnvVar) func(*v1.EngineClass) {
	return func(c *v1.EngineClass) { c.Spec.PodTemplate.Spec.Env = env }
}

// atPlatformEnv is how the API server reports a platform provider's rule that
// names its env as the field to change.
const atPlatformEnv = "spec.platformLLMProviders[0].env: Invalid value"

// msgPlatformSignIn is the start of the platform provider's rule over how its
// harness signs in, which takes a key alone.
const msgPlatformSignIn = "a platform provider signs its harness in with a key the class gives each tenant"

// TestPlatformLLMProviders checks the copy of the LLMProvider rules that
// PlatformLLMProvider declares for itself, and its own rule that a platform
// provider signs in with a key and never with a subscription's login.
func TestPlatformLLMProviders(t *testing.T) {
	key := v1.NamespacedSecretKeyReference{Namespace: platformKeyNS, Name: "platform-llm", Key: apiKeyKey}
	envFrom := func(name string) v1.NamespacedSecretEnvVar {
		return v1.NamespacedSecretEnvVar{Name: name, ValueFrom: v1.NamespacedSecretValueSource{SecretKeyRef: key}}
	}
	// platform gives the class one platform provider: Claude Code on a key,
	// changed by change.
	platform := func(change func(*v1.PlatformLLMProvider)) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) {
			p := v1.PlatformLLMProvider{
				Name: "platform", Harness: v1.HarnessClaudeCode, Model: claudeModel,
				Auth: v1.PlatformLLMProviderAuth{Mode: v1.HarnessAuthAPIKey, APIKeySecretRef: key},
			}
			if change != nil {
				change(&p)
			}
			c.Spec.PlatformLLMProviders = []v1.PlatformLLMProvider{p}
		}
	}
	// keyInEnv signs harness in with its model provider's key in env, as
	// Hermes, Pi and OpenCode sign in.
	keyInEnv := func(harness v1.Harness, name string) func(*v1.PlatformLLMProvider) {
		return func(p *v1.PlatformLLMProvider) {
			p.Harness = harness
			p.Model = modelViaOpenRouter
			p.Auth = v1.PlatformLLMProviderAuth{Mode: v1.HarnessAuthSubscription}
			p.Env = []v1.NamespacedSecretEnvVar{envFrom(name)}
		}
	}

	runCreateCases(t, engineClass, []createCase[*v1.EngineClass]{
		{name: "a platform provider is accepted", mutate: platform(nil)},
		{
			// A gateway Claude Code reads from its environment, on the
			// tenant's virtual key.
			name: "a platform provider through a gateway is accepted",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				p.Env = []v1.NamespacedSecretEnvVar{envFrom(envBaseURL)}
				p.TimeoutSeconds = 120
				p.MaxConcurrent = 8
			}),
		},
		{
			name:   "a platform OpenCode provider on its model provider's key in env is accepted",
			mutate: platform(keyInEnv(v1.HarnessOpenCode, "OPENROUTER_API_KEY")),
		},
		{
			name:   "a platform Codex provider on a key is accepted",
			mutate: platform(func(p *v1.PlatformLLMProvider) { p.Harness = v1.HarnessCodex; p.Model = codexModel }),
		},
		{
			// Codex takes levels past max that no other harness does.
			name: "a platform Codex provider at effort ultra is accepted",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				p.Harness, p.Model, p.Effort = v1.HarnessCodex, codexModel, "ultra"
			}),
		},
		{
			name: "a platform Codex provider at effort persistent is accepted",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				p.Harness, p.Model, p.Effort = v1.HarnessCodex, codexModel, "persistent"
			}),
		},
		{
			name: "a platform OpenCode provider at effort ultra is refused",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				keyInEnv(v1.HarnessOpenCode, "OPENROUTER_API_KEY")(p)
				p.Effort = "ultra"
			}),
			want: msgEffort,
		},
		{
			name: "a platform OpenCode provider at effort persistent is refused",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				keyInEnv(v1.HarnessOpenCode, "OPENROUTER_API_KEY")(p)
				p.Effort = "persistent"
			}),
			want: msgEffort,
		},
		{
			name:   "a platform provider with web denied is accepted",
			mutate: platform(func(p *v1.PlatformLLMProvider) { p.WebTools = v1.HarnessWebToolsDenied }),
		},
		{
			name: "a platform provider with web denied on a harness with no web denial is refused",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				p.Harness = v1.HarnessGrok
				p.WebTools = v1.HarnessWebToolsDenied
			}),
			want: msgWebTools,
		},
		{
			name:   "a platform provider with workflows on is accepted",
			mutate: platform(func(p *v1.PlatformLLMProvider) { p.Workflows = new(true) }),
		},
		{
			name: "a platform provider with workflows on Copilot is accepted",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				p.Harness = v1.HarnessCopilot
				p.Model = modelCopilot
				p.Workflows = new(true)
			}),
		},
		{
			name: "a platform provider with workflows on a harness Crewlet turns none on for is refused",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				p.Harness = v1.HarnessGrok
				p.Workflows = new(true)
			}),
			want: msgWorkflows,
		},
		{
			name:   "a platform provider in auto mode is accepted",
			mutate: platform(func(p *v1.PlatformLLMProvider) { p.AutoMode = new(true) }),
		},
		{
			name: "a platform provider in the auto mode of a harness Crewlet turns none on for is refused",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				p.Harness = v1.HarnessGrok
				p.AutoMode = new(true)
			}),
			want: msgAutoMode,
		},
		{
			name:   "a platform provider named default is refused",
			mutate: platform(func(p *v1.PlatformLLMProvider) { p.Name = "default" }),
			want:   "a platform provider may not be named default",
		},
		{
			name:   "a platform provider with a model of white space alone is refused",
			mutate: platform(func(p *v1.PlatformLLMProvider) { p.Model = "\u2028 " }),
			want:   msgBlankModel,
		},
		{
			name:   "a platform provider with no auth is refused",
			mutate: platform(func(p *v1.PlatformLLMProvider) { p.Auth = v1.PlatformLLMProviderAuth{} }),
			want:   "spec.platformLLMProviders[0].auth: Required value",
		},
		{
			// A subscription is one account's, which every tenant of the
			// class would share.
			name: "a platform provider on a subscription is refused",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				p.Auth = v1.PlatformLLMProviderAuth{Mode: v1.HarnessAuthSubscription}
			}),
			want: msgPlatformSignIn,
		},
		{
			name: "a platform provider on a subscription is reported at auth",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				p.Auth = v1.PlatformLLMProviderAuth{Mode: v1.HarnessAuthSubscription}
			}),
			want: "spec.platformLLMProviders[0].auth: Invalid value",
		},
		{
			// A proxy is configuration, and signs the harness in to nothing.
			name:   "a platform Hermes provider on a proxy alone in env is refused",
			mutate: platform(keyInEnv(v1.HarnessHermes, envProxy)),
			want:   msgPlatformSignIn,
		},
		{
			// Codex reads its key from its own variable, which auth owns.
			name:   "a platform Codex provider on a key in env is refused",
			mutate: platform(keyInEnv(v1.HarnessCodex, "OPENROUTER_API_KEY")),
			want:   msgPlatformSignIn,
		},
		{
			name: "auth mode APIKey for a platform Hermes provider is refused",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				keyInEnv(v1.HarnessHermes, "OPENROUTER_API_KEY")(p)
				p.Auth = v1.PlatformLLMProviderAuth{Mode: v1.HarnessAuthAPIKey, APIKeySecretRef: key}
			}),
			want: msgKeyHarness,
		},
		{
			name: "auth mode APIKey without a key is refused",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				p.Auth = v1.PlatformLLMProviderAuth{Mode: v1.HarnessAuthAPIKey}
			}),
			want: msgHarnessKey,
		},
		{
			name: "a key outside auth mode APIKey is refused",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				keyInEnv(v1.HarnessOpenCode, "OPENROUTER_API_KEY")(p)
				p.Auth.APIKeySecretRef = key
			}),
			want: msgHarnessKey,
		},
		{
			name: "a platform provider with its harness's own key variable in env is refused",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				p.Env = []v1.NamespacedSecretEnvVar{envFrom(envAnthropicKey)}
			}),
			want: msgHarnessOwnVariable,
		},
		{
			name: "a platform KimiCode provider on a key is accepted",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				p.Harness = v1.HarnessKimiCode
				p.Model = kimiModel
			}),
		},
		{
			// Crewlet sets it from model under APIKey; in env it would
			// swap the model and its provider.
			name: "a platform KimiCode provider with KIMI_MODEL_NAME in env is refused",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				p.Harness = v1.HarnessKimiCode
				p.Model = kimiModel
				p.Env = []v1.NamespacedSecretEnvVar{envFrom("KIMI_MODEL_NAME")}
			}),
			want: msgHarnessModelEnv,
		},
		{
			name: "a platform provider's own variable in env is reported at env",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				p.Env = []v1.NamespacedSecretEnvVar{envFrom(envAnthropicKey)}
			}),
			want: atPlatformEnv,
		},
		{
			name: "a platform provider with an isolation variable in env is refused",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				p.Env = []v1.NamespacedSecretEnvVar{envFrom("CLAUDE_CONFIG_DIR")}
			}),
			want: msgHarnessIsolation,
		},
		{
			name: "a platform provider with TZ in env is refused",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				p.Env = []v1.NamespacedSecretEnvVar{envFrom("TZ")}
			}),
			want: msgHarnessZone,
		},
		{
			name: "a platform OpenCode model with no provider is refused",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				keyInEnv(v1.HarnessOpenCode, "OPENROUTER_API_KEY")(p)
				p.Model = claudeModel
			}),
			want: msgOpenCodeModel,
		},
		{
			name: "a platform OpenCode model with no provider is reported at model",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				keyInEnv(v1.HarnessOpenCode, "OPENROUTER_API_KEY")(p)
				p.Model = "anthropic/ "
			}),
			want: "spec.platformLLMProviders[0].model: Invalid value",
		},
		{
			// The platform's gateway, on the token it issued the tenant.
			name: "a platform Claude Code provider on its gateway's token under auth mode Env is accepted",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				p.Auth = v1.PlatformLLMProviderAuth{Mode: v1.HarnessAuthEnv}
				p.Env = []v1.NamespacedSecretEnvVar{envFrom(envBaseURL), envFrom("ANTHROPIC_AUTH_TOKEN")}
			}),
		},
		{
			name: "a platform OpenCode provider on its model provider's key under auth mode Env is accepted",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				keyInEnv(v1.HarnessOpenCode, "OPENROUTER_API_KEY")(p)
				p.Auth = v1.PlatformLLMProviderAuth{Mode: v1.HarnessAuthEnv}
			}),
		},
		{
			// Copilot's profile names GH_TOKEN and GITHUB_TOKEN as its
			// sign_in_env. Mutation: drop 'Copilot' from the platform
			// provider's auth mode Env rules, and this is refused.
			name: "a platform Copilot provider on a GitHub token under auth mode Env is accepted",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				p.Harness = v1.HarnessCopilot
				p.Model = modelCopilot
				p.Auth = v1.PlatformLLMProviderAuth{Mode: v1.HarnessAuthEnv}
				p.Env = []v1.NamespacedSecretEnvVar{envFrom(envGitHubToken)}
			}),
		},
		{
			// Under APIKey the key, COPILOT_GITHUB_TOKEN, outranks it.
			name: "a platform Copilot provider with GH_TOKEN under APIKey is refused",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				p.Harness = v1.HarnessCopilot
				p.Model = modelCopilot
				p.Env = []v1.NamespacedSecretEnvVar{envFrom("GH_TOKEN")}
			}),
			want: msgHarnessEnvOnly,
		},
		{
			name: "a platform Codex provider under auth mode Env is refused",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				keyInEnv(v1.HarnessCodex, "OPENROUTER_API_KEY")(p)
				p.Auth = v1.PlatformLLMProviderAuth{Mode: v1.HarnessAuthEnv}
			}),
			want: msgEnvHarness,
		},
		{
			name: "a platform Claude Code provider on its gateway's address alone under auth mode Env is refused",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				p.Auth = v1.PlatformLLMProviderAuth{Mode: v1.HarnessAuthEnv}
				p.Env = []v1.NamespacedSecretEnvVar{envFrom(envBaseURL)}
			}),
			want: msgHarnessEnvUnset,
		},
		{
			name: "a platform provider's env that signs nothing in under auth mode Env is reported at env",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				p.Auth = v1.PlatformLLMProviderAuth{Mode: v1.HarnessAuthEnv}
			}),
			want: atPlatformEnv,
		},
		{
			name: "a key under auth mode Env is refused",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				p.Auth = v1.PlatformLLMProviderAuth{Mode: v1.HarnessAuthEnv, APIKeySecretRef: key}
				p.Env = []v1.NamespacedSecretEnvVar{envFrom("ANTHROPIC_AUTH_TOKEN")}
			}),
			want: msgHarnessKey,
		},
		{
			// Under APIKey the key competes with the gateway's token.
			name: "a platform Claude Code provider with its gateway's token under APIKey is refused",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				p.Env = []v1.NamespacedSecretEnvVar{envFrom(envBaseURL), envFrom("ANTHROPIC_AUTH_TOKEN")}
			}),
			want: msgHarnessEnvOnly,
		},
		{
			name: "a platform provider's sign-in in env outside auth mode Env is reported at env",
			mutate: platform(func(p *v1.PlatformLLMProvider) {
				p.Env = []v1.NamespacedSecretEnvVar{envFrom("CLAUDE_CODE_USE_BEDROCK")}
			}),
			want: atPlatformEnv,
		},
	})
}

// TestEngineClassStartupWindow: a class may name its data pods' startup window,
// from every bound Crewlet puts on a data pod's boot laid end to end, which
// is longer when the class keeps files in S3, whose bucket every boot probes,
// up to a day, past which a recovery is a disk to look at.
func TestEngineClassStartupWindow(t *testing.T) {
	window := func(seconds int32) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) { c.Spec.Data.StartupSeconds = seconds }
	}
	inS3 := func(seconds int32) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) {
			c.Spec.Objects = v1.ObjectSettings{
				Backend: v1.ObjectBackendS3,
				S3:      v1.S3BucketSettings{Region: tenantsRegion, Bucket: tenantsBucket},
			}
			c.Spec.Data.StartupSeconds = seconds
		}
	}
	runCreateCases(t, engineClass, []createCase[*v1.EngineClass]{
		{name: "the boot's own bounds are accepted", mutate: window(startupFloor)},
		{name: "a day is accepted", mutate: window(86400)},
		{
			name: "under the boot's own bounds is refused", mutate: window(startupFloor - 1),
			want: fmt.Sprintf("should be greater than or equal to %d", startupFloor),
		},
		{name: "over a day is refused", mutate: window(86401), want: "should be less than or equal to 86400"},
		{name: "the boot's own bounds with objects in S3 are accepted", mutate: inS3(startupFloorS3)},
		{name: "under them with objects in S3 is refused", mutate: inS3(startupFloorS3 - 1), want: msgStartupFloorS3},
		{name: "objects in S3 and no window is accepted", mutate: inS3(0)},
	})
}

// TestEngineClassStartupWindowFollowsTheObjects covers the floor on a class's
// startup window across a change of where it keeps files: a class at the
// stream's floor may not move its files to S3, whose floor is higher.
func TestEngineClassStartupWindowFollowsTheObjects(t *testing.T) {
	runUpdateCases(t, engineClass, []updateCase[*v1.EngineClass]{
		{
			name:   "a class at the stream's floor moving its files to S3 is refused",
			before: func(c *v1.EngineClass) { c.Spec.Data.StartupSeconds = startupFloor },
			mutate: func(c *v1.EngineClass) {
				c.Spec.Objects = v1.ObjectSettings{
					Backend: v1.ObjectBackendS3,
					S3:      v1.S3BucketSettings{Region: tenantsRegion, Bucket: tenantsBucket},
				}
			},
			want: msgStartupFloorS3,
		},
	})
}

// TestEngineClassSignIn: a class may let its companies allow sign-in with a
// password alone, and acknowledge it, and bounds the rest of their policy
// within Crewlet's ranges; but the acknowledgement applies to an optional second
// factor only: it lifts nothing else, and set alone it has the engine warn of
// an insecure posture at every start about nothing. secondFactor takes the
// API's PascalCase values, never Crewlet's own spelling.
func TestEngineClassSignIn(t *testing.T) {
	signIn := func(s v1.SignInSettings) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) { c.Spec.SignIn = s }
	}
	const msgAcceptInsecure = "acceptInsecure applies to secondFactor Optional only"
	const msgIssuer = "oidcIssuer must be an https URL with a host and no query, fragment or user information"
	runCreateCases(t, engineClass, []createCase[*v1.EngineClass]{
		{name: "a class that says nothing about sign-in is accepted"},
		{name: "Required is accepted", mutate: signIn(v1.SignInSettings{SecondFactor: v1.SecondFactorRequired})},
		{name: "Optional is accepted", mutate: signIn(v1.SignInSettings{SecondFactor: v1.SecondFactorOptional})},
		{
			name:   "Optional acknowledged is accepted",
			mutate: signIn(v1.SignInSettings{SecondFactor: v1.SecondFactorOptional, AcceptInsecure: new(true)}),
		},
		{
			name:   "Optional with the acknowledgement false is accepted",
			mutate: signIn(v1.SignInSettings{SecondFactor: v1.SecondFactorOptional, AcceptInsecure: new(false)}),
		},
		{
			name:   "Required with the acknowledgement false is accepted",
			mutate: signIn(v1.SignInSettings{SecondFactor: v1.SecondFactorRequired, AcceptInsecure: new(false)}),
		},
		{
			name:   "Required acknowledged is refused",
			mutate: signIn(v1.SignInSettings{SecondFactor: v1.SecondFactorRequired, AcceptInsecure: new(true)}),
			want:   msgAcceptInsecure,
		},
		{
			// secondFactor defaults to Required, which the rule then reads.
			name:   "the acknowledgement alone is refused",
			mutate: signIn(v1.SignInSettings{AcceptInsecure: new(true)}),
			want:   msgAcceptInsecure,
		},
		{
			name: "limits inside Crewlet's ranges are accepted",
			mutate: signIn(v1.SignInSettings{
				MinPasswordLength: 16, MaxSessionLifetimeSeconds: 604800,
				MaxIdleTimeoutSeconds: 3600, MaxStepUpSeconds: 900, MaxIssuerGraceSeconds: new(int32(0)),
			}),
		},
		{
			name:   "a password floor past 256 is refused",
			mutate: signIn(v1.SignInSettings{MinPasswordLength: 257}),
			want:   "spec.signIn.minPasswordLength in body should be less than or equal to 256",
		},
		{
			name:   "a longest session under an hour is refused",
			mutate: signIn(v1.SignInSettings{MaxSessionLifetimeSeconds: 3599}),
			want:   "spec.signIn.maxSessionLifetimeSeconds in body should be greater than or equal to 3600",
		},
		{
			name:   "a longest idle past 30 days is refused",
			mutate: signIn(v1.SignInSettings{MaxIdleTimeoutSeconds: 2592001}),
			want:   "spec.signIn.maxIdleTimeoutSeconds in body should be less than or equal to 2592000",
		},
		{
			name:   "a longest step-up under five minutes is refused",
			mutate: signIn(v1.SignInSettings{MaxStepUpSeconds: 299}),
			want:   "spec.signIn.maxStepUpSeconds in body should be greater than or equal to 300",
		},
		{
			name:   "a longest grace past a day is refused",
			mutate: signIn(v1.SignInSettings{MaxIssuerGraceSeconds: new(int32(86401))}),
			want:   "spec.signIn.maxIssuerGraceSeconds in body should be less than or equal to 86400",
		},
		{
			name:   "Crewlet's own spelling is refused",
			mutate: signIn(v1.SignInSettings{SecondFactor: "optional"}),
			want:   `spec.signIn.secondFactor: Unsupported value: "optional"`,
		},
		{
			name:   "an https issuer is accepted",
			mutate: signIn(v1.SignInSettings{OIDCIssuer: "https://id.example.com/tenant/"}),
		},
		{
			name:   "an issuer with a week's sessions is accepted",
			mutate: signIn(v1.SignInSettings{OIDCIssuer: "https://id.example.com", MaxSessionLifetimeSeconds: 604800}),
		},
		{
			name:   "a plain http issuer is refused",
			mutate: signIn(v1.SignInSettings{OIDCIssuer: "http://id.example.com"}),
			want:   msgIssuer,
		},
		{
			name:   "an issuer with a query is refused",
			mutate: signIn(v1.SignInSettings{OIDCIssuer: "https://id.example.com/?tenant=acme"}),
			want:   msgIssuer,
		},
		{
			name:   "an issuer with user information is refused",
			mutate: signIn(v1.SignInSettings{OIDCIssuer: "https://ops@id.example.com"}),
			want:   msgIssuer,
		},
		{
			name:   "an internationalized issuer not in its ASCII form is refused",
			mutate: signIn(v1.SignInSettings{OIDCIssuer: "https://émetteur.example.com"}),
			want:   "spec.signIn.oidcIssuer in body should match",
		},
		{
			name:   "an issuer with a space is refused",
			mutate: signIn(v1.SignInSettings{OIDCIssuer: "https://id.example.com/a b"}),
			want:   "spec.signIn.oidcIssuer in body should match",
		},
		{
			name:   "an issuer with sessions past a week is refused",
			mutate: signIn(v1.SignInSettings{OIDCIssuer: "https://id.example.com", MaxSessionLifetimeSeconds: 604801}),
			want:   "with oidcIssuer, maxSessionLifetimeSeconds may be at most 604800",
		},
	})
}

// TestEngineClassSignInDefaults: a signIn that names no secondFactor requires
// one, and says so, so a reader of the class sees what its companies require.
func TestEngineClassSignInDefaults(t *testing.T) {
	class := engineClass("", namespacePrefix(newNamespace(t))+"-sign-in")
	class.Spec.SignIn = v1.SignInSettings{AcceptInsecure: new(false)}
	if err := k8sClient.Create(ctx, class); err != nil {
		t.Fatal(err)
	}
	got := &v1.EngineClass{}
	if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(class), got); err != nil {
		t.Fatal(err)
	}
	if got.Spec.SignIn.SecondFactor != v1.SecondFactorRequired {
		t.Errorf("signIn.secondFactor defaulted to %q, want %q", got.Spec.SignIn.SecondFactor, v1.SecondFactorRequired)
	}
}

// msgDictationIdle is the start of the rule holding a dictation's idle cut
// within its length, each read at Crewlet's default when unset.
const msgDictationIdle = "idleSeconds (15 unset) may be no longer than sessionSeconds (300 unset)"

// msgRecognizerDirBytes is the start of the rule holding recognizerDir to the
// 4096 bytes Crewlet counts it in, once trimmed.
const msgRecognizerDirBytes = "recognizerDir may be at most 4096 bytes once trimmed"

// msgNumericLinkDomain is the rule that keeps an address out of a class's
// allowedLinkDomains.
const msgNumericLinkDomain = "allowedLinkDomains may not end in a numeric label"

// exampleDomain is a link domain a class allows, and msgLinkDomainShape the
// start of the refusal of one that is no domain of two labels or more.
const (
	exampleDomain      = "example.com"
	msgLinkDomainShape = "spec.platformMail.allowedLinkDomains[0] in body should match"
)

// relayNamespace is where the platform mail relay of the cases runs.
const relayNamespace = "mail"

// TestEngineClassPlatformMail holds spec.platformMail to an address the engine
// can post to and a relay's namespace, and a rotation no shorter than a day,
// since each one restarts the class's data pods.
func TestEngineClassPlatformMail(t *testing.T) {
	const (
		relay         = "http://mail-relay.mail.svc:8587/v1/mail"
		msgRelayURL   = "url must be an absolute http or https URL"
		msgRelayQuery = "url may not carry a query or a fragment"
	)
	linkDomains := []string{exampleDomain}
	mail := func(m v1.PlatformMailSettings) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) { c.Spec.PlatformMail = m }
	}
	runCreateCases(t, engineClass, []createCase[*v1.EngineClass]{
		{
			name: "a relay with a daily rotation is accepted",
			mutate: mail(v1.PlatformMailSettings{
				URL: relay, KeysNamespace: relayNamespace, AllowedLinkDomains: linkDomains, KeyRotationSeconds: 86400,
			}),
		},
		{
			name: "a relay over https is accepted",
			mutate: mail(v1.PlatformMailSettings{
				URL: "https://mail.example/v1/mail", KeysNamespace: relayNamespace, AllowedLinkDomains: linkDomains,
			}),
		},
		{
			name: "an address that is no URL is refused",
			mutate: mail(v1.PlatformMailSettings{
				URL: "mail-relay.mail.svc", KeysNamespace: relayNamespace, AllowedLinkDomains: linkDomains,
			}),
			want: msgRelayURL,
		},
		{
			name: "an address of another scheme is refused",
			mutate: mail(v1.PlatformMailSettings{
				URL: "smtp://mail.example", KeysNamespace: relayNamespace, AllowedLinkDomains: linkDomains,
			}),
			want: msgRelayURL,
		},
		{
			name:   "no relay namespace is refused",
			mutate: mail(v1.PlatformMailSettings{URL: relay, AllowedLinkDomains: linkDomains}),
			want:   "spec.platformMail.keysNamespace: Required value",
		},
		{
			name:   "a relay namespace that is no namespace's name is refused",
			mutate: mail(v1.PlatformMailSettings{URL: relay, KeysNamespace: "Mail"}),
			want:   "spec.platformMail.keysNamespace in body should match",
		},
		{
			name:   "no address is refused",
			mutate: mail(v1.PlatformMailSettings{KeysNamespace: relayNamespace, AllowedLinkDomains: linkDomains}),
			want:   "spec.platformMail.url: Required value",
		},
		{
			name: "an address with a query is refused",
			mutate: mail(v1.PlatformMailSettings{
				URL: relay + "?company=acme", KeysNamespace: relayNamespace, AllowedLinkDomains: linkDomains,
			}),
			want: msgRelayQuery,
		},
		{
			name: "an address with a fragment is refused",
			mutate: mail(v1.PlatformMailSettings{
				URL: relay + "#mail", KeysNamespace: relayNamespace, AllowedLinkDomains: linkDomains,
			}),
			want: msgRelayQuery,
		},
		{
			name:   "no allowed link domain is refused",
			mutate: mail(v1.PlatformMailSettings{URL: relay, KeysNamespace: relayNamespace}),
			want:   "spec.platformMail.allowedLinkDomains: Required value",
		},
		{
			name: "a link domain that is no domain is refused",
			mutate: mail(v1.PlatformMailSettings{
				URL: relay, KeysNamespace: relayNamespace, AllowedLinkDomains: []string{"*.example.com"},
			}),
			want: msgLinkDomainShape,
		},
		{
			name: "a link domain in capitals is refused",
			mutate: mail(v1.PlatformMailSettings{
				URL: relay, KeysNamespace: relayNamespace, AllowedLinkDomains: []string{"Example.com"},
			}),
			want: msgLinkDomainShape,
		},
		{
			name: "a single-label link domain is refused",
			mutate: mail(v1.PlatformMailSettings{
				URL: relay, KeysNamespace: relayNamespace, AllowedLinkDomains: []string{"com"},
			}),
			want: msgLinkDomainShape,
		},
		{
			name: "an address as a link domain is refused",
			mutate: mail(v1.PlatformMailSettings{
				URL: relay, KeysNamespace: relayNamespace, AllowedLinkDomains: []string{"10.0.0.1"},
			}),
			want: msgNumericLinkDomain,
		},
		{
			name: "a link domain ending in a numeric label is refused",
			mutate: mail(v1.PlatformMailSettings{
				URL: relay, KeysNamespace: relayNamespace, AllowedLinkDomains: []string{exampleDomain, "123.456"},
			}),
			want: msgNumericLinkDomain,
		},
		{
			name: "link domains of several labels, with digits before the last, are accepted",
			mutate: mail(v1.PlatformMailSettings{
				URL: relay, KeysNamespace: relayNamespace,
				AllowedLinkDomains: []string{exampleDomain, "a.b.example.org", "1password.com"},
			}),
		},
		{
			name: "a rotation shorter than a day is refused",
			mutate: mail(v1.PlatformMailSettings{
				URL: relay, KeysNamespace: relayNamespace, AllowedLinkDomains: linkDomains, KeyRotationSeconds: 86399,
			}),
			want: "spec.platformMail.keyRotationSeconds in body should be greater than or equal to 86400",
		},
	})
}

// TestEngineClassDictation covers each rule of spec.dictation at its bounds:
// the ranges, the idle cut within the length (each unset read at Crewlet's
// default), the directory's length in bytes once trimmed, and an empty block.
// TestDictationFollowsTheEngine holds the same shapes to the engine.
func TestEngineClassDictation(t *testing.T) {
	dictation := func(d v1.DictationSettings) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) { c.Spec.Dictation = d }
	}
	runCreateCases(t, engineClass, []createCase[*v1.EngineClass]{
		{name: "dictation switched off is accepted", mutate: dictation(v1.DictationSettings{Enabled: new(false)})},
		{name: "dictation switched on is accepted", mutate: dictation(v1.DictationSettings{Enabled: new(true)})},
		{
			name: "limits inside Crewlet's ranges are accepted",
			mutate: dictation(v1.DictationSettings{
				RecognizerDir: preparedDir, MaxConcurrent: 8, SessionSeconds: 600, IdleSeconds: 30,
			}),
		},
		{name: "a cap of 1024 is accepted", mutate: dictation(v1.DictationSettings{MaxConcurrent: 1024})},
		{
			name:   "a cap past 1024 is refused",
			mutate: dictation(v1.DictationSettings{MaxConcurrent: 1025}),
			want:   "spec.dictation.maxConcurrent in body should be less than or equal to 1024",
		},
		{
			name:   "a negative cap is refused",
			mutate: dictation(v1.DictationSettings{MaxConcurrent: -1}),
			want:   "spec.dictation.maxConcurrent in body should be greater than or equal to 1",
		},
		{name: "an hour's length is accepted", mutate: dictation(v1.DictationSettings{SessionSeconds: 3600})},
		{
			name:   "a length past an hour is refused",
			mutate: dictation(v1.DictationSettings{SessionSeconds: 3601}),
			want:   "spec.dictation.sessionSeconds in body should be less than or equal to 3600",
		},
		{
			name:   "a negative length is refused",
			mutate: dictation(v1.DictationSettings{SessionSeconds: -1}),
			want:   "spec.dictation.sessionSeconds in body should be greater than or equal to 1",
		},
		{
			name:   "an idle cut of 300 under the default length is accepted",
			mutate: dictation(v1.DictationSettings{IdleSeconds: 300}),
		},
		{
			name:   "an idle cut past 300 is refused",
			mutate: dictation(v1.DictationSettings{SessionSeconds: 3600, IdleSeconds: 301}),
			want:   "spec.dictation.idleSeconds in body should be less than or equal to 300",
		},
		{
			name:   "a negative idle cut is refused",
			mutate: dictation(v1.DictationSettings{IdleSeconds: -1}),
			want:   "spec.dictation.idleSeconds in body should be greater than or equal to 1",
		},
		{
			name:   "an idle cut as long as the length is accepted",
			mutate: dictation(v1.DictationSettings{SessionSeconds: 10, IdleSeconds: 10}),
		},
		{
			name:   "an idle cut longer than the length is refused",
			mutate: dictation(v1.DictationSettings{SessionSeconds: 10, IdleSeconds: 20}),
			want:   msgDictationIdle,
		},
		{
			name:   "a length under the default idle cut is refused",
			mutate: dictation(v1.DictationSettings{SessionSeconds: 14}),
			want:   msgDictationIdle,
		},
		{name: "a length of the default idle cut is accepted", mutate: dictation(v1.DictationSettings{SessionSeconds: 15})},
		{
			name:   "an idle cut past a length under the default is refused",
			mutate: dictation(v1.DictationSettings{SessionSeconds: 299, IdleSeconds: 300}),
			want:   msgDictationIdle,
		},
		{
			name:   "an absolute directory is accepted",
			mutate: dictation(v1.DictationSettings{RecognizerDir: "/srv/crewlet-speech"}),
		},
		{
			name:   "a directory with space around it is accepted",
			mutate: dictation(v1.DictationSettings{RecognizerDir: " /srv/crewlet-speech "}),
		},
		{
			name:   "a directory of 4096 bytes is accepted",
			mutate: dictation(v1.DictationSettings{RecognizerDir: "/" + strings.Repeat("a", 4095)}),
		},
		{
			name:   "a directory of 4097 characters is refused",
			mutate: dictation(v1.DictationSettings{RecognizerDir: "/" + strings.Repeat("a", 4096)}),
			want:   "spec.dictation.recognizerDir: Too long",
		},
		// Crewlet counts the directory in bytes, not characters.
		{
			name:   "a directory of 4096 bytes past ASCII is accepted",
			mutate: dictation(v1.DictationSettings{RecognizerDir: "//" + strings.Repeat("ü", 2047)}),
		},
		{
			name:   "a directory of 2049 characters and 4097 bytes is refused",
			mutate: dictation(v1.DictationSettings{RecognizerDir: "/" + strings.Repeat("ü", 2048)}),
			want:   msgRecognizerDirBytes,
		},
	})

	// A typed client never sends an empty block (the empty struct is
	// omitted), so it is written as a manifest would write it.
	content, err := runtime.DefaultUnstructuredConverter.ToUnstructured(
		engineClass("", namespacePrefix(newNamespace(t))+"-empty-dictation"))
	if err != nil {
		t.Fatal(err)
	}
	empty := &unstructured.Unstructured{Object: content}
	empty.SetGroupVersionKind(v1.GroupVersion.WithKind("EngineClass"))
	if err := unstructured.SetNestedMap(empty.Object, map[string]any{}, "spec", "dictation"); err != nil {
		t.Fatal(err)
	}
	expect(t, k8sClient.Create(ctx, empty), "spec.dictation in body should have at least 1 properties")
}

// TestEngineClassOperate covers spec.operate: the blocks the operator's pods
// call from, each a canonical CIDR narrower than /0, as Crewlet takes
// operate.allowed_sources (TestContractOperateAllowedSources); and an empty
// block, which would grant the routes to nobody, is refused.
func TestEngineClassOperate(t *testing.T) {
	const msgSources = "allowedSources must be canonical CIDRs"
	operate := func(sources ...string) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) { c.Spec.Operate = v1.OperateSettings{AllowedSources: sources} }
	}
	const (
		apiHost   = "{{uid}}.api.internal.example.com"
		msgRouted = "operate with an API route (exposure.api mode Gateway or Ingress) needs exposure.trustedProxies"
	)
	gatewayAPI := v1.APIExposure{Mode: v1.APIExposureGateway, Gateway: gatewayExposure(), Hostname: apiHost}
	ingressAPI := v1.APIExposure{
		Mode: v1.APIExposureIngress, Ingress: ingressWithTLS("{{name}}-api-tls"), Hostname: apiHost,
	}
	proxies := []string{"10.244.12.0/24"}
	// routed grants the operate routes to the operator's node pool beside an
	// API route, with the trusted proxies given.
	routed := func(api v1.APIExposure, trusted []string) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) {
			c.Spec.Operate = v1.OperateSettings{AllowedSources: []string{"10.244.20.0/24"}}
			c.Spec.Exposure.API = api
			c.Spec.Exposure.TrustedProxies = trusted
		}
	}
	runCreateCases(t, engineClass, []createCase[*v1.EngineClass]{
		{name: "IPv4 and IPv6 pod networks are accepted", mutate: operate("10.244.0.0/16", "fd00:10:244::/56")},
		{name: "an address without a prefix is refused", mutate: operate("10.0.0.7"), want: msgSources},
		{name: "a block with host bits set is refused", mutate: operate("10.0.0.7/8"), want: msgSources},
		{name: "every IPv4 address is refused", mutate: operate("0.0.0.0/0"), want: msgSources},
		{name: "every IPv6 address is refused", mutate: operate("::/0"), want: msgSources},
		{name: "a repeated block is refused", mutate: operate("10.244.0.0/16", "10.244.0.0/16"), want: msgDuplicate},
		{
			name:   "a grant beside a Gateway API route without trusted proxies is refused",
			mutate: routed(gatewayAPI, nil),
			want:   msgRouted,
		},
		{
			name:   "a grant beside an Ingress API route without trusted proxies is refused",
			mutate: routed(ingressAPI, nil),
			want:   msgRouted,
		},
		{name: "a grant beside a Gateway API route with trusted proxies is accepted", mutate: routed(gatewayAPI, proxies)},
		{name: "a grant beside an Ingress API route with trusted proxies is accepted", mutate: routed(ingressAPI, proxies)},
	})

	content, err := runtime.DefaultUnstructuredConverter.ToUnstructured(
		engineClass("", namespacePrefix(newNamespace(t))+"-empty-operate"))
	if err != nil {
		t.Fatal(err)
	}
	empty := &unstructured.Unstructured{Object: content}
	empty.SetGroupVersionKind(v1.GroupVersion.WithKind("EngineClass"))
	if err := unstructured.SetNestedMap(empty.Object, map[string]any{}, "spec", "operate"); err != nil {
		t.Fatal(err)
	}
	expect(t, k8sClient.Create(ctx, empty), "spec.operate.allowedSources: Required value")
}

// TestEngineClassAccessToken covers spec.accessToken: Publish and None, and
// nothing else.
func TestEngineClassAccessToken(t *testing.T) {
	policy := func(p v1.AccessTokenPolicy) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) { c.Spec.AccessToken = p }
	}
	runCreateCases(t, engineClass, []createCase[*v1.EngineClass]{
		{name: "Publish is accepted", mutate: policy(v1.AccessTokenPublish)},
		{
			name: "None with the operate grant is accepted",
			mutate: func(c *v1.EngineClass) {
				policy(v1.AccessTokenNone)(c)
				c.Spec.Operate = v1.OperateSettings{AllowedSources: []string{"10.244.20.0/24"}}
			},
		},
		{
			name:   "None without the operate grant is refused",
			mutate: policy(v1.AccessTokenNone),
			want:   "accessToken None needs operate",
		},
		{name: "another value is refused", mutate: policy("Hidden"), want: "spec.accessToken: Unsupported value"},
	})
}

// TestEngineClassFloorFollowsTheObjects covers the floor on a class's data
// volume across a change of where it keeps files: a class at the S3 floor
// may not move its files into the stream's bucket, whose floor is higher,
// and one at that floor may move them to S3.
func TestEngineClassFloorFollowsTheObjects(t *testing.T) {
	inS3 := func(c *v1.EngineClass) {
		c.Spec.Objects = v1.ObjectSettings{
			Backend: v1.ObjectBackendS3,
			S3:      v1.S3BucketSettings{Region: tenantsRegion, Bucket: tenantsBucket},
		}
	}
	runUpdateCases(t, engineClass, []updateCase[*v1.EngineClass]{
		{
			name: "an 11Gi class moving its files from S3 into the stream's bucket is refused",
			before: func(c *v1.EngineClass) {
				inS3(c)
				c.Spec.Data.Storage.Size = new(resource.MustParse("11Gi"))
			},
			mutate: func(c *v1.EngineClass) { c.Spec.Objects = v1.ObjectSettings{Backend: v1.ObjectBackendNATS} },
			want:   msgStorageFloorNATS,
		},
		{
			name:   "a 14Gi class moving its files from the stream's bucket to S3 is accepted",
			before: func(c *v1.EngineClass) { c.Spec.Data.Storage.Size = new(resource.MustParse("14Gi")) },
			mutate: inS3,
		},
	})
}

// TestEngineClassStoredBelowTheFloor is what the API server does with a class
// stored below the floor on its data volume, as one written under an older,
// lower floor is: it keeps the class as it is, and holds a change to it to
// the rules as they are now, sparing what the change leaves as it was (the
// API server's validation ratcheting). With the files in the stream's bucket
// the floor is a rule on the whole spec, so any change to the spec is refused
// until the size reaches the floor, and one to the metadata alone is not; in
// S3 it is a rule on the size alone, so only a change of the size that leaves
// it below the floor is refused. DataStorage.size's doc and the installing
// and troubleshooting guides, which tell a platform to raise such a class,
// say so from this test.
func TestEngineClassStoredBelowTheFloor(t *testing.T) {
	s3Floor, natsFloor := installedVolumeFloors(t)
	under := func(floor resource.Quantity, by string) *resource.Quantity {
		q := floor.DeepCopy()
		q.Sub(resource.MustParse(by))
		return &q
	}
	prefix := strings.ToLower(namespacePrefix(newNamespace(t)))
	nats := engineClass("", prefix+"-stored-nats")
	nats.Spec.Data.Storage.Size = under(natsFloor, "1Gi")
	inS3 := engineClass("", prefix+"-stored-s3")
	inS3.Spec.Objects = v1.ObjectSettings{
		Backend: v1.ObjectBackendS3,
		S3:      v1.S3BucketSettings{Region: tenantsRegion, Bucket: tenantsBucket},
	}
	inS3.Spec.Data.Storage.Size = under(s3Floor, "1Gi")
	storeUnderLowerFloors(t, nats, inS3)

	window := func(c *v1.EngineClass) { c.Spec.Data.StartupSeconds = 3600 }
	sized := func(size *resource.Quantity) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) { c.Spec.Data.Storage.Size = size }
	}
	for _, c := range []struct {
		name   string
		class  *v1.EngineClass
		mutate func(*v1.EngineClass)
		want   string
	}{
		{
			name: "in the stream's bucket, a change to the spec is refused", class: nats,
			mutate: window, want: msgStorageFloorNATS,
		},
		{
			name: "in the stream's bucket, a change to the labels alone is accepted", class: nats,
			mutate: func(c *v1.EngineClass) { c.Labels = map[string]string{"example.com/tier": "team"} },
		},
		{name: "in the stream's bucket, the size raised to the floor is accepted", class: nats, mutate: sized(&natsFloor)},
		{name: "in S3, a change to the rest of the spec is accepted", class: inS3, mutate: window},
		{
			name: "in S3, a size still below the floor is refused", class: inS3,
			mutate: sized(under(s3Floor, "512Mi")), want: msgStorageFloor,
		},
		{name: "in S3, the size raised to the floor is accepted", class: inS3, mutate: sized(&s3Floor)},
	} {
		t.Run(c.name, func(t *testing.T) {
			stored := &v1.EngineClass{}
			if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(c.class), stored); err != nil {
				t.Fatal(err)
			}
			c.mutate(stored)
			// A dry run, so every case meets the class as it was stored.
			expect(t, k8sClient.Update(ctx, stored, client.DryRunAll), c.want)
		})
	}
}

// The EngineClass rules that floor the data volume, as controller-gen writes
// them into the CRD (internal/render's TestContractStreamFloor reads them the
// same way): the size's own rule, and the class's rule for a class whose
// objects are in the stream's bucket.
var (
	sizeFloorRule = regexp.MustCompile(`^!quantity\(string\(self\)\)\.isLessThan\(quantity\('(\d+Gi)'\)\)$`)
	natsFloorRule = regexp.MustCompile(`^\(has\(self\.objects\) && has\(self\.objects\.backend\) && ` +
		`self\.objects\.backend == 'S3'\) \|\| !has\(self\.data\.storage\.size\) \|\| ` +
		`!quantity\(string\(self\.data\.storage\.size\)\)\.isLessThan\(quantity\('(\d+Gi)'\)\)$`)
)

// engineClassCRD is the name of the EngineClass CRD.
const engineClassCRD = "engineclasses.crewlet.ai"

// volumeFloorRules are the two rules of an EngineClass CRD's schema that
// floor the data volume: the size's own, and the class's for the files in the
// stream's bucket, each with the floor it names. It fails the test unless
// each is there exactly once, in the shape the patterns read.
func volumeFloorRules(
	t *testing.T, schema *apiextensionsv1.JSONSchemaProps,
) (size, nats *apiextensionsv1.ValidationRule, s3Floor, natsFloor string) {
	t.Helper()
	spec := schema.Properties["spec"]
	sizeProps := spec.Properties["data"].Properties["storage"].Properties["size"]
	find := func(
		rules apiextensionsv1.ValidationRules, pattern *regexp.Regexp, where string,
	) (*apiextensionsv1.ValidationRule, string) {
		var found *apiextensionsv1.ValidationRule
		var floor string
		for i := range rules {
			if m := pattern.FindStringSubmatch(rules[i].Rule); m != nil {
				if found != nil {
					t.Fatalf("%s: two rules of the shape %s at %s", engineClassCRD, pattern, where)
				}
				found, floor = &rules[i], m[1]
			}
		}
		if found == nil {
			t.Fatalf("%s: no rule of the shape %s at %s", engineClassCRD, pattern, where)
		}
		return found, floor
	}
	size, s3Floor = find(sizeProps.XValidations, sizeFloorRule, "spec.data.storage.size")
	nats, natsFloor = find(spec.XValidations, natsFloorRule, "spec")
	return size, nats, s3Floor, natsFloor
}

// installedVolumeFloors are the floors on an EngineClass's data volume as the
// CRD envtest installed holds them: the size's own, which a class whose files
// are in S3 is held to, and the one for the files in the stream's bucket.
func installedVolumeFloors(t *testing.T) (s3, nats resource.Quantity) {
	t.Helper()
	for _, crd := range installedCRDs {
		if crd.Name == engineClassCRD {
			_, _, s3Floor, natsFloor := volumeFloorRules(t, crd.Spec.Versions[0].Schema.OpenAPIV3Schema)
			return resource.MustParse(s3Floor), resource.MustParse(natsFloor)
		}
	}
	t.Fatalf("no CRD %s was installed", engineClassCRD)
	return resource.Quantity{}, resource.Quantity{}
}

// storeUnderLowerFloors stores classes, each below a floor on the data
// volume, as an API server whose CRD had lower floors did: it installs the
// EngineClass CRD with both floors at 1Gi, creates the classes once the API
// server holds them to that, and installs the CRD's own rules again,
// returning once the API server holds them to those. No other test runs
// meanwhile, since none of this package runs in parallel with another.
func storeUnderLowerFloors(t *testing.T, classes ...*v1.EngineClass) {
	t.Helper()
	key := client.ObjectKey{Name: engineClassCRD}
	installed := &apiextensionsv1.CustomResourceDefinition{}
	if err := k8sClient.Get(ctx, key, installed); err != nil {
		t.Fatal(err)
	}
	own := installed.Spec.DeepCopy()
	lowered := installed.Spec.DeepCopy()
	size, nats, s3Floor, natsFloor := volumeFloorRules(t, lowered.Versions[0].Schema.OpenAPIV3Schema)
	size.Rule = strings.Replace(size.Rule, "quantity('"+s3Floor+"')", "quantity('1Gi')", 1)
	nats.Rule = strings.Replace(nats.Rule, "quantity('"+natsFloor+"')", "quantity('1Gi')", 1)
	install := func(spec *apiextensionsv1.CustomResourceDefinitionSpec) error {
		return retry.RetryOnConflict(retry.DefaultRetry, func() error {
			crd := &apiextensionsv1.CustomResourceDefinition{}
			if err := k8sClient.Get(ctx, key, crd); err != nil {
				return err
			}
			crd.Spec = *spec.DeepCopy()
			return k8sClient.Update(ctx, crd)
		})
	}
	restored := false
	t.Cleanup(func() {
		if !restored {
			if err := install(own); err != nil {
				t.Errorf("installing the EngineClass CRD's own rules again: %v", err)
			}
		}
	})
	if err := install(lowered); err != nil {
		t.Fatalf("installing the EngineClass CRD with lower floors: %v", err)
	}
	// Asked of a name no class has, so that its create is judged by the
	// rules alone, never refused as one that exists.
	probe := classes[0].DeepCopy()
	probe.Name += "-probe"
	awaitAdmission(t, probe, true)
	for _, c := range classes {
		if err := k8sClient.Create(ctx, c); err != nil {
			t.Fatalf("storing EngineClass %s under the lower floors: %v", c.Name, err)
		}
	}
	if err := install(own); err != nil {
		t.Fatalf("installing the EngineClass CRD's own rules again: %v", err)
	}
	restored = true
	awaitAdmission(t, probe, false)
}

// awaitAdmission waits, for up to half a minute, until the API server's
// verdict on creating class is admitted, asking with dry runs: a CRD whose
// rules changed is held to them once the API server has rebuilt its
// validation, not when the update returns.
func awaitAdmission(t *testing.T, class *v1.EngineClass, admitted bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		err := k8sClient.Create(ctx, class.DeepCopy(), client.DryRunAll)
		if err != nil && !apierrors.IsInvalid(err) {
			t.Fatalf("a dry run of EngineClass %s: %v", class.Name, err)
		}
		if (err == nil) == admitted {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the API server's verdict on EngineClass %s is still %v after the CRD changed, want admitted %v",
				class.Name, err, admitted)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// TestEngineClassBackup covers spec.backup: it needs the operate grant, a
// maximum age longer than the interval, both within their bounds, a shipper
// image, and no shipper variable the operator sets.
func TestEngineClassBackup(t *testing.T) {
	backup := func(mutate ...func(*v1.BackupSettings)) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) {
			c.Spec.Operate = v1.OperateSettings{AllowedSources: []string{"10.244.30.0/24"}}
			c.Spec.Backup = v1.BackupSettings{IntervalSeconds: 86400, MaxAgeSeconds: 129600,
				Shipper: v1.BackupShipper{Image: "registry.example.com/shipper:v1",
					Env: []v1.BackupShipperEnvVar{{Name: "BACKUP_BUCKET", Value: "backups"}}}}
			for _, m := range mutate {
				m(&c.Spec.Backup)
			}
		}
	}
	runCreateCases(t, engineClass, []createCase[*v1.EngineClass]{
		{name: "a daily backup through the operate grant is accepted", mutate: backup()},
		{
			name:   "a backup without the operate grant is refused",
			mutate: func(c *v1.EngineClass) { backup()(c); c.Spec.Operate = v1.OperateSettings{} },
			want:   "backup needs operate",
		},
		{
			name:   "a maximum age no longer than the interval is refused",
			mutate: backup(func(b *v1.BackupSettings) { b.MaxAgeSeconds = b.IntervalSeconds }),
			want:   "maxAgeSeconds must be longer than intervalSeconds",
		},
		{
			name:   "an interval under 15 minutes is refused",
			mutate: backup(func(b *v1.BackupSettings) { b.IntervalSeconds = 60 }),
			want:   "spec.backup.intervalSeconds: Invalid value",
		},
		{
			name:   "a maximum age over 30 days is refused",
			mutate: backup(func(b *v1.BackupSettings) { b.MaxAgeSeconds = 31 * 86400 }),
			want:   "spec.backup.maxAgeSeconds: Invalid value",
		},
		{
			name:   "a shipper without an image is refused",
			mutate: backup(func(b *v1.BackupSettings) { b.Shipper.Image = "" }),
			want:   "spec.backup.shipper.image",
		},
		{
			name: "a shipper variable the operator sets is refused",
			mutate: backup(func(b *v1.BackupSettings) {
				b.Shipper.Env = append(b.Shipper.Env, v1.BackupShipperEnvVar{Name: "CREWLET_BACKUP_DIR", Value: "/"})
			}),
			want: "a shipper's env may not name a variable starting CREWLET_",
		},
		{
			name: "a shipper variable that is no name is refused",
			mutate: backup(func(b *v1.BackupSettings) {
				b.Shipper.Env = append(b.Shipper.Env, v1.BackupShipperEnvVar{Name: "1BAD", Value: "x"})
			}),
			want: "spec.backup.shipper.env[1].name",
		},
		{
			name:   "a deadline under five minutes is refused",
			mutate: backup(func(b *v1.BackupSettings) { b.Shipper.ActiveDeadlineSeconds = 60 }),
			want:   "spec.backup.shipper.activeDeadlineSeconds: Invalid value",
		},
	})
}

// TestEngineClassEngineBackup covers spec.engineBackup at its bounds: a copy
// every half hour to twelve hours, 1 to 100 of the newest, the last of up to 366
// days, and an empty block. TestEngineBackupFollowsTheEngine holds the same
// shapes to the engine.
func TestEngineClassEngineBackup(t *testing.T) {
	own := func(b v1.EngineBackupSettings) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) { c.Spec.EngineBackup = b }
	}
	runCreateCases(t, engineClass, []createCase[*v1.EngineClass]{
		{name: "the engine's backups switched off are accepted", mutate: own(v1.EngineBackupSettings{Enabled: new(false)})},
		{name: "the engine's backups switched on are accepted", mutate: own(v1.EngineBackupSettings{Enabled: new(true)})},
		{
			name:   "an hour's interval and a week of copies are accepted",
			mutate: own(v1.EngineBackupSettings{IntervalSeconds: 3600, KeepLast: 4, KeepDaily: new(int32(7))}),
		},
		{name: "no daily copy is accepted", mutate: own(v1.EngineBackupSettings{KeepDaily: new(int32(0))})},
		{
			name:   "an interval under half an hour is refused",
			mutate: own(v1.EngineBackupSettings{IntervalSeconds: 1799}),
			want:   "spec.engineBackup.intervalSeconds in body should be greater than or equal to 1800",
		},
		{
			name:   "an interval past twelve hours is refused",
			mutate: own(v1.EngineBackupSettings{IntervalSeconds: 43201}),
			want:   "spec.engineBackup.intervalSeconds in body should be less than or equal to 43200",
		},
		{
			name:   "a negative keepLast is refused",
			mutate: own(v1.EngineBackupSettings{KeepLast: -1}),
			want:   "spec.engineBackup.keepLast in body should be greater than or equal to 1",
		},
		{
			name:   "a keepLast past 100 is refused",
			mutate: own(v1.EngineBackupSettings{KeepLast: 101}),
			want:   "spec.engineBackup.keepLast in body should be less than or equal to 100",
		},
		{
			name:   "a negative keepDaily is refused",
			mutate: own(v1.EngineBackupSettings{KeepDaily: new(int32(-1))}),
			want:   "spec.engineBackup.keepDaily in body should be greater than or equal to 0",
		},
		{
			name:   "a keepDaily past 366 is refused",
			mutate: own(v1.EngineBackupSettings{KeepDaily: new(int32(367))}),
			want:   "spec.engineBackup.keepDaily in body should be less than or equal to 366",
		},
		{name: "a bucket for the copies is accepted", mutate: own(copiedTo(backupsBucket, 8, new(int32(0))))},
		{
			name:   "a count of copies with no bucket is refused",
			mutate: own(copiedTo(v1.S3BucketSettings{}, 8, nil)),
			want:   "spec.engineBackup.offsite.s3: Required value",
		},
		{
			name:   "a keepLast past 100 in the bucket is refused",
			mutate: own(copiedTo(backupsBucket, 101, nil)),
			want:   "spec.engineBackup.offsite.keepLast in body should be less than or equal to 100",
		},
		{
			name:   "a keepDaily past 366 in the bucket is refused",
			mutate: own(copiedTo(backupsBucket, 0, new(int32(367)))),
			want:   "spec.engineBackup.offsite.keepDaily in body should be less than or equal to 366",
		},
		{
			name: "a prefix the backups' own names leave no room after is refused",
			mutate: own(copiedTo(v1.S3BucketSettings{Region: tenantsRegion, Bucket: tenantsBucket,
				Prefix: prefixComingTo(strings.Repeat("{{uid}}", 14), "a", 513)}, 0, nil)),
			want: msgBackupsPrefixExpanded,
		},
		{
			name: "the backups where the files are is refused",
			mutate: func(c *v1.EngineClass) {
				at := v1.S3BucketSettings{Region: tenantsRegion, Bucket: tenantsBucket}
				c.Spec.Objects = v1.ObjectSettings{Backend: v1.ObjectBackendS3, S3: at}
				c.Spec.EngineBackup = copiedTo(at, 0, nil)
			},
			want: msgBackupsAroundFiles,
		},
	})
}

// TestEngineClassKeyring holds spec.keyring to a source and, for Vault, an
// https address and names that each say which company they are for.
func TestEngineClassKeyring(t *testing.T) {
	const (
		msgUnion      = "vault is set exactly when source is Vault"
		msgAddress    = "address must be an absolute https URL"
		msgAddressRaw = "address may not hold a user name, a password, a query or a fragment"
		msgTransitKey = "transitKey must contain {{uid}}, or {{name}} and {{namespace}} joined by a '.'"
		msgEngineRole = "engineRole must contain {{uid}}, or {{name}} and {{namespace}} joined by a '.'"
		msgCABundle   = "caBundle must hold PEM certificates"
	)
	valid := func() v1.VaultKeyring {
		return v1.VaultKeyring{
			Address: "https://vault.example.com:8200", AuthMount: "cell-a",
			EngineRole: "{{namespace}}.{{name}}-engine", OperatorRole: "company-{{name}}-operator",
			TransitKey: "company-{{namespace}}.{{name}}",
		}
	}
	keyring := func(source v1.KeyringSource, edit func(*v1.VaultKeyring)) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) {
			c.Spec.Keyring.Source = source
			if edit != nil {
				v := valid()
				edit(&v)
				c.Spec.Keyring.Vault = v
			}
		}
	}
	same := func(*v1.VaultKeyring) {}
	runCreateCases(t, engineClass, []createCase[*v1.EngineClass]{
		{name: "a keyring in a Secret is accepted", mutate: keyring(v1.KeyringSourceSecret, nil)},
		{name: "a keyring in Vault is accepted", mutate: keyring(v1.KeyringSourceVault, same)},
		{
			name: "a keyring in Vault with its own CA and transit mount is accepted",
			mutate: keyring(v1.KeyringSourceVault, func(v *v1.VaultKeyring) {
				v.CABundle, v.TransitMount = "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n", "keyrings/transit"
				v.TransitKey = "{{namespace}}-{{uid}}"
			}),
		},
		{name: "Vault without its settings is refused", mutate: keyring(v1.KeyringSourceVault, nil), want: msgUnion},
		{
			name:   "Vault settings under a Secret source are refused",
			mutate: keyring(v1.KeyringSourceSecret, same), want: msgUnion,
		},
		{
			name:   "plain http is refused",
			mutate: keyring(v1.KeyringSourceVault, func(v *v1.VaultKeyring) { v.Address = "http://vault.example.com" }),
			want:   msgAddress,
		},
		{
			name:   "credentials in the address are refused",
			mutate: keyring(v1.KeyringSourceVault, func(v *v1.VaultKeyring) { v.Address = "https://u:p@vault.example.com" }),
			want:   msgAddressRaw,
		},
		{
			name:   "a CA bundle that is no PEM is refused",
			mutate: keyring(v1.KeyringSourceVault, func(v *v1.VaultKeyring) { v.CABundle = "not a certificate" }),
			want:   msgCABundle,
		},
		{
			name:   "one transit key for every company is refused",
			mutate: keyring(v1.KeyringSourceVault, func(v *v1.VaultKeyring) { v.TransitKey = "crewlet" }),
			want:   msgTransitKey,
		},
		{
			name:   "a transit key named by the Company's name alone is refused",
			mutate: keyring(v1.KeyringSourceVault, func(v *v1.VaultKeyring) { v.TransitKey = "company-{{name}}" }),
			want:   msgTransitKey,
		},
		{
			name: "a transit key joining namespace and name with '-' is refused",
			mutate: keyring(v1.KeyringSourceVault, func(v *v1.VaultKeyring) {
				v.TransitKey = "{{namespace}}-{{name}}"
			}),
			want: msgTransitKey,
		},
		{
			name:   "an engine role named by the Company's name alone is refused",
			mutate: keyring(v1.KeyringSourceVault, func(v *v1.VaultKeyring) { v.EngineRole = "company-{{name}}-engine" }),
			want:   msgEngineRole,
		},
		{
			name:   "an engine role named by the Company's UID is accepted",
			mutate: keyring(v1.KeyringSourceVault, func(v *v1.VaultKeyring) { v.EngineRole = "{{uid}}-engine" }),
		},
		{
			name:   "a variable the operator does not replace is refused",
			mutate: keyring(v1.KeyringSourceVault, func(v *v1.VaultKeyring) { v.EngineRole = "{{company}}-engine" }),
			want:   "spec.keyring.vault.engineRole in body should match",
		},
		{
			name:   "an auth mount starting with a dot is refused",
			mutate: keyring(v1.KeyringSourceVault, func(v *v1.VaultKeyring) { v.AuthMount = "../sys" }),
			want:   "spec.keyring.vault.authMount in body should match",
		},
		{
			name:   "no operator role is refused",
			mutate: keyring(v1.KeyringSourceVault, func(v *v1.VaultKeyring) { v.OperatorRole = "" }),
			want:   "spec.keyring.vault.operatorRole: Required value",
		},
	})
}
