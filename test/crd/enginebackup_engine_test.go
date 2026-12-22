package crd_test

import (
	"fmt"
	"strings"
	"testing"

	v1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// engineBackupShapes are the spec.engineBackup blocks
// TestEngineBackupFollowsTheEngine offers the API servers and the engine: each
// bound of Crewlet's (*Backup).validate and its neighbours, the interval's upper
// one being half of the backup_max_age the operator leaves at its default.
var engineBackupShapes = []v1.EngineBackupSettings{
	{},
	{Enabled: new(false)},
	{Enabled: new(true)},
	{IntervalSeconds: 1800},
	{IntervalSeconds: 1799},
	{IntervalSeconds: 43200},
	{IntervalSeconds: 43201},
	{IntervalSeconds: -1},
	{KeepLast: 1},
	{KeepLast: 100},
	{KeepLast: 101},
	{KeepLast: -1},
	{KeepDaily: new(int32(0))},
	{KeepDaily: new(int32(366))},
	{KeepDaily: new(int32(367))},
	{KeepDaily: new(int32(-1))},
	{Enabled: new(false), IntervalSeconds: 3600, KeepLast: 4, KeepDaily: new(int32(7))},
}

// TestEngineBackupFollowsTheEngine holds the API's verdict on an EngineClass's
// spec.engineBackup to `crewlet validate`'s on the crewlet.yaml the render writes
// for it, both ways: every shape the API admits is one the engine starts on, so
// no data pod of the class crash-loops, and every shape it refuses is one the
// engine refuses.
func TestEngineBackupFollowsTheEngine(t *testing.T) {
	prefix := strings.ToLower(namespacePrefix(newNamespace(t)))
	for i, shape := range engineBackupShapes {
		t.Run(fmt.Sprintf("%02d", i), func(t *testing.T) {
			class := engineClass("", fmt.Sprintf("%s-enginebackup-%02d", prefix, i))
			class.Spec.EngineBackup = shape
			in := bootstrapInput()
			in.Class = class
			doc, err := render.Bootstrap(in)
			if err != nil {
				t.Fatal(err)
			}
			problems, out := validate(t, doc.YAML)
			for _, p := range problems {
				if !strings.HasPrefix(p, "backup.") {
					t.Fatalf("crewlet validate refused the Tier A at %s, not only under backup:\n%s", p, out)
				}
			}
			engine := len(problems) == 0
			for _, a := range admissions(t, class) {
				if a.admitted != engine {
					t.Errorf("%s admits %+v: %v; crewlet validate takes the crewlet.yaml the render writes for it: %v\n%s",
						a.server, shape, a.admitted, engine, out)
				}
			}
		})
	}
}
