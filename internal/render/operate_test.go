package render

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"reflect"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

// TestBootstrapGrantsTheOperateRoutesByDigest holds the operate block to what
// the engine's operate guide asks of whatever runs it: the credential's
// SHA-256 and never the credential, the class's allowed sources, and an
// absolute backup directory on the data volume. A class that grants nothing
// renders no block, and a seat pod none either way.
func TestBootstrapGrantsTheOperateRoutesByDigest(t *testing.T) {
	var c bootstrapCase
	for _, bc := range bootstrapCases() {
		if bc.name == caseOperate {
			c = bc
		}
	}
	doc, err := Bootstrap(c.input(t))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(doc.YAML), testOperateCredential) {
		t.Fatalf("the crewlet.yaml holds the operate credential:\n%s", doc.YAML)
	}
	var got struct {
		Operate map[string]any `json:"operate"`
	}
	if err := yaml.Unmarshal(doc.YAML, &got); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(testOperateCredential))
	want := map[string]any{
		"credential_sha256": hex.EncodeToString(sum[:]),
		"allowed_sources":   []any{testOperateSources[0], testOperateSources[1]},
		"backup_dir":        "/var/lib/crewlet/operate-backups",
	}
	if !reflect.DeepEqual(got.Operate, want) {
		t.Errorf("operate = %v, want %v", got.Operate, want)
	}

	plain, err := Bootstrap(bootstrapCases()[0].input(t))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plain.YAML), "operate:") {
		t.Errorf("a class that grants no operate route renders an operate block:\n%s", plain.YAML)
	}
}

// TestBootstrapRefusesAGrantWithoutACredential: a class that grants the
// operate routes with no credential to grant them with is the operator's own
// fault, never a block with an empty digest, which the engine would refuse.
func TestBootstrapRefusesAGrantWithoutACredential(t *testing.T) {
	c := bootstrapCases()[0]
	c.operate = testOperateSources
	in := c.input(t)
	in.OperateCredential = ""
	if _, err := Bootstrap(in); !errors.Is(err, ErrNoOperateCredential) {
		t.Fatalf("Bootstrap() = %v, want ErrNoOperateCredential", err)
	}
}

// TestSeatPodServesNoOperateRoute: the operate routes are the data pod's, the
// node the operator reaches a company through, so a seat pod of a class that
// grants them renders no operate block.
func TestSeatPodServesNoOperateRoute(t *testing.T) {
	for _, c := range seatPodCases() {
		t.Run(c.name, func(t *testing.T) {
			in, _ := c.input(t)
			in.Class.Spec.Operate.AllowedSources = testOperateSources
			doc, err := SeatPodBootstrap(in)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(doc.YAML), "operate:") {
				t.Errorf("a seat pod's crewlet.yaml grants the operate routes:\n%s", doc.YAML)
			}
		})
	}
}
