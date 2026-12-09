package render

import (
	"regexp"
	"strings"

	utilversion "k8s.io/apimachinery/pkg/util/version"
)

// EngineKey is a key of an engine's crewlet.yaml or company document that not
// every engine release the operator runs reads.
type EngineKey string

// The keys of engineKeys.
const (
	// KeyTokenSHA256 is api.auth.tokens[].token_sha256: a token given to the
	// engine as its SHA-256 alone, in place of the token.
	//
	//nolint:gosec // G101: the path of a key in crewlet.yaml, not a credential.
	KeyTokenSHA256 EngineKey = "api.auth.tokens[].token_sha256"
	// KeyOIDC is api.auth.oidc: the issuer a data pod signs people in
	// through, and the Company's client there.
	KeyOIDC EngineKey = "api.auth.oidc"
	// KeyIssuerFactorLimit and KeyPasswordSignInLimit are the class's limits
	// on sign-in through the issuer, under api.auth.limits.
	KeyIssuerFactorLimit EngineKey = "api.auth.limits.issuer_second_factor"
	//nolint:gosec // G101: the path of a key in crewlet.yaml, not a credential.
	KeyPasswordSignInLimit EngineKey = "api.auth.limits.password_sign_in"
)

// releaseV110 is engine release v1.1.0, which every row below names.
const releaseV110 = "v1.1.0"

// engineKeys is the version table: for each key the operator renders that not
// every engine it runs reads, the first engine release that reads it. Crewlet
// decodes crewlet.yaml with unknown fields refused, so a key an engine does
// not know stops it at start: every such key is rendered only for an engine
// that reads it. A key every engine the operator runs reads has no row, and a
// row whose release is older than every engine the operator runs goes.
var engineKeys = map[EngineKey]string{
	KeyTokenSHA256:         releaseV110,
	KeyOIDC:                releaseV110,
	KeyIssuerFactorLimit:   releaseV110,
	KeyPasswordSignInLimit: releaseV110,
}

// ReadSince is the first engine release that reads key.
func ReadSince(key EngineKey) string {
	return engineKeys[key]
}

// EngineReads reports whether the engine of the image given reads key. An
// image whose tag is no version (main, a commit, an image by digest alone) is
// the newest engine, which reads every key: the operator is built and tested
// against Crewlet's main (ADR-0002).
func EngineReads(image string, key EngineKey) bool {
	version := ParseVersion(ImageTag(image))
	if version == nil {
		return true
	}
	return !version.LessThan(utilversion.MustParseSemantic(engineKeys[key]))
}

// twoPartVersion is a tag of two numeric parts, such as v1.0 or 1.0.
var twoPartVersion = regexp.MustCompile(`^v?(\d+)\.(\d+)$`)

// ParseVersion parses a version: a semantic version, with or without its v,
// or two numeric parts read as X.Y.0; nil for anything else (main, V1.0.0, v1,
// v01.0, v1.0.0_1). The one version parser: the version table, the downgrade
// floor and the token-digest gate all read versions with it.
func ParseVersion(s string) *utilversion.Version {
	if v, err := utilversion.ParseSemantic(s); err == nil {
		return v
	}
	if m := twoPartVersion.FindStringSubmatch(s); m != nil {
		if v, err := utilversion.ParseSemantic(m[1] + "." + m[2] + ".0"); err == nil {
			return v
		}
	}
	return nil
}

// ImageTag is the tag of an image reference, or "" for an image by digest
// only.
func ImageTag(image string) string {
	if at := strings.Index(image, "@"); at >= 0 {
		image = image[:at]
	}
	slash := strings.LastIndex(image, "/")
	if colon := strings.LastIndex(image, ":"); colon > slash {
		return image[colon+1:]
	}
	return ""
}
