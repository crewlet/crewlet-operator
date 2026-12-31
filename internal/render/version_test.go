package render

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/crewlet/crewlet-operator/test/docs"
)

// TestEachEngineMinorGetsTheKeysItReads renders one data pod for engines of
// several minors, and for one whose tag is no version: the tokens' digest,
// which the oldest does not read, reaches only the newer engines and the
// unversioned one, and every engine is told to log JSON. The role and the block
// of a mail server are TestADataPodIsAMailServerOnlyWhereItsClassOffersEmail's.
func TestEachEngineMinorGetsTheKeysItReads(t *testing.T) {
	c := bootstrapCase{name: caseNATS, keyring: Keyring{ActiveKeyID: "k1", Keys: map[string]string{"k1": testKeyMaterial}}}
	for engine, byDigest := range map[string]bool{
		previousMinorEngine: false,
		"ghcr.io/crewlet/crewlet-operator/engine:v1.1.0": true,
		"ghcr.io/crewlet/crewlet:v1.1":                   true,
		"ghcr.io/crewlet/crewlet:main":                   true,
		"ghcr.io/crewlet/crewlet@sha256:" + digest("x"):  true,
		"": true,
	} {
		in := c.input(t)
		in.Engine = engine
		doc, err := Bootstrap(in)
		if err != nil {
			t.Fatalf("%q: %v", engine, err)
		}
		var got struct {
			API struct {
				Auth struct {
					Tokens []apiTokenDoc `json:"tokens"`
				} `json:"auth"`
			} `json:"api"`
			Logging map[string]any `json:"logging"`
		}
		if err := yaml.Unmarshal(doc.YAML, &got); err != nil {
			t.Fatal(err)
		}
		want := map[string]string{TokenOperator: in.Tokens.Operator, TokenAccess: in.Tokens.Access}
		for _, token := range got.API.Auth.Tokens {
			switch {
			case byDigest && (token.Token != "" || token.TokenSHA256 != digest(want[token.ID])):
				t.Errorf("%q: token %s is %+v, want its digest alone", engine, token.ID, token)
			case !byDigest && (token.TokenSHA256 != "" || token.Token != want[token.ID]):
				t.Errorf("%q: token %s is %+v, want the token itself, which an engine before %s reads alone",
					engine, token.ID, token, ReadSince(KeyTokenSHA256))
			}
		}
		if ids := slices.Sorted(slices.Values(idsOf(got.API.Auth.Tokens))); !slices.Equal(ids, slices.Sorted(maps.Keys(want))) {
			t.Errorf("%q: tokens %v, want %v", engine, ids, slices.Sorted(maps.Keys(want)))
		}
		if got.Logging["format"] != "json" || len(got.Logging) != 1 {
			t.Errorf("%q: logging is %v, want format json alone", engine, got.Logging)
		}
	}
}

func idsOf(tokens []apiTokenDoc) []string {
	ids := make([]string, len(tokens))
	for i, token := range tokens {
		ids[i] = token.ID
	}
	return ids
}

// TestEveryKeyOfTheVersionTableNamesARelease: a row's release must parse, or
// EngineReads would panic on the first engine that carries a version.
func TestEveryKeyOfTheVersionTableNamesARelease(t *testing.T) {
	for key, since := range engineKeys {
		if v := ParseVersion(since); v == nil || "v"+v.String() != since {
			t.Errorf("%s: release %q is not a version written vX.Y.Z", key, since)
		}
	}
}

// TestThePageNamesTheReleaseOfEveryKey: the docs' table of the keys that not
// every engine reads has each key of the version table with its release, and no
// other, so that neither names a release the other doesn't.
func TestThePageNamesTheReleaseOfEveryKey(t *testing.T) {
	page := filepath.Join("..", "..", "docs", "concepts", "company-document.md")
	rows, err := docs.Table(page, "Key not every engine reads")
	if err != nil {
		t.Fatal(err)
	}
	said := map[EngineKey]string{}
	for _, row := range rows {
		key, _, _ := strings.Cut(strings.TrimPrefix(row[0], "`"), "`")
		said[EngineKey(key)] = row[1]
	}
	if !maps.Equal(said, engineKeys) {
		t.Errorf("%s names the releases %v, want %v", page, said, engineKeys)
	}
}

// TestOneParserReadsEveryVersion: a two-part tag reads as its .0 release, a
// pre-release orders before its release, and what is no version is nil.
func TestOneParserReadsEveryVersion(t *testing.T) {
	for tag, want := range map[string]string{
		"v1.2.3": "1.2.3", "2.0.1": "2.0.1", "v1.0": "1.0.0", "1.0": "1.0.0", "v1.1.0-rc.1": "1.1.0-rc.1",
		"v1": "", "V1.0.0": "", "v1.0.0_1": "", "v01.0": "", "": "",
	} {
		got := ParseVersion(tag)
		switch {
		case want == "" && got != nil:
			t.Errorf("ParseVersion(%q) = %s, want no version", tag, got)
		case want != "" && (got == nil || got.String() != want):
			t.Errorf("ParseVersion(%q) = %v, want %s", tag, got, want)
		}
	}
	if EngineReads("ghcr.io/crewlet/crewlet:v1.1.0-rc.1", KeyTokenSHA256) {
		t.Error("v1.1.0-rc.1 reads a key v1.1.0 is the first to read")
	}
	for image, tag := range map[string]string{
		"ghcr.io/crewlet/crewlet:v1.2.0": "v1.2.0", "localhost:5000/crewlet": "", "localhost:5000/crewlet:v1": "v1",
		"ghcr.io/crewlet/crewlet:v1.2.0@sha256:" + digest("x"): "v1.2.0", "ghcr.io/crewlet/crewlet@sha256:" + digest("x"): "",
	} {
		if got := ImageTag(image); got != tag {
			t.Errorf("ImageTag(%q) = %q, want %q", image, got, tag)
		}
	}
}
