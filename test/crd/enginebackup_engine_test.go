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
	copiedTo(backupsBucket, 0, nil),
	copiedTo(backupsBucket, 1, new(int32(0))),
	copiedTo(backupsBucket, 100, new(int32(366))),
	copiedTo(backupsBucket, 101, nil),
	copiedTo(backupsBucket, -1, nil),
	copiedTo(backupsBucket, 0, new(int32(367))),
	copiedTo(backupsBucket, 0, new(int32(-1))),
	copiedTo(v1.S3BucketSettings{}, 4, nil),
	{Enabled: new(false), Offsite: v1.EngineBackupOffsite{S3: backupsBucket}},
}

// backupsBucket is a bucket nothing but backups goes to.
var backupsBucket = v1.S3BucketSettings{Region: tenantsRegion, Bucket: "crewlet-backups"}

// copiedTo is a schedule whose backups are copied to a bucket, last and daily of
// them kept there.
func copiedTo(s3 v1.S3BucketSettings, last int32, daily *int32) v1.EngineBackupSettings {
	return v1.EngineBackupSettings{Offsite: v1.EngineBackupOffsite{S3: s3, KeepLast: last, KeepDaily: daily}}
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
			in := bootstrapInput()
			in.Class = engineClass("", fmt.Sprintf("%s-enginebackup-%02d", prefix, i))
			in.Class.Spec.EngineBackup = shape
			followsTheEngine(t, in, "backup.", shape)
		})
	}
}

// followsTheEngine holds the API servers' verdict on in's class to `crewlet
// validate`'s on the crewlet.yaml the render writes for in, which may be refused
// under at alone; what is the shape a failure names, and env the pod's environment
// beyond the engine's own. It answers with that verdict: whether they take it.
func followsTheEngine(t *testing.T, in *render.BootstrapInput, at string, what any, env ...string) bool {
	t.Helper()
	doc, err := render.Bootstrap(in)
	if err != nil {
		t.Fatal(err)
	}
	problems, out := validate(t, doc.YAML, env...)
	for _, p := range problems {
		if !strings.HasPrefix(p, at) {
			t.Fatalf("crewlet validate refused the Tier A at %s, not only under %s:\n%s", p, at, out)
		}
	}
	engine := len(problems) == 0
	for _, a := range admissions(t, in.Class) {
		if a.admitted != engine {
			t.Errorf("%s admits %+v: %v; crewlet validate takes the crewlet.yaml the render writes for it: %v\n%s",
				a.server, what, a.admitted, engine, out)
		}
	}
	return engine
}

// TestBackupsBesideTheFilesFollowTheEngine holds the API's verdict on where the
// backups go, beside where the files are, to the engine's, both ways: a place where
// a data pod could take the live files for copies of its own is refused however it
// is written, and one beside them is not.
func TestBackupsBesideTheFilesFollowTheEngine(t *testing.T) {
	files := v1.S3BucketSettings{Region: tenantsRegion, Bucket: tenantsBucket, Endpoint: "https://minio.storage.example"}
	prefix := strings.ToLower(namespacePrefix(newNamespace(t)))
	for i, shape := range []struct {
		name string
		// files is the files' prefix, unset the default, and backups what the
		// backups' bucket has of its own beside the files'.
		files   string
		backups func(*v1.S3BucketSettings)
		refused bool
	}{
		{"one place", "", func(*v1.S3BucketSettings) {}, true},
		{"one place in another region", "", func(s *v1.S3BucketSettings) { s.Region = "eu-west-1" }, true},
		{"one place, a slash after its address", "", func(s *v1.S3BucketSettings) { s.Endpoint += "/" }, true},
		{"one place, its bucket spaced", "", func(s *v1.S3BucketSettings) { s.Bucket = " " + s.Bucket + " " }, true},
		{"around the files", "{{namespace}}/{{name}}/data/", func(*v1.S3BucketSettings) {}, true},
		{"in the files' directory", "", func(s *v1.S3BucketSettings) { s.Prefix = "{{namespace}}/{{name}}/files/" }, true},
		{"under the files' prefix", "", func(s *v1.S3BucketSettings) { s.Prefix = "{{namespace}}/{{name}}/backups/" }, false},
		{"beside the files", "", func(s *v1.S3BucketSettings) { s.Prefix = "backups/{{namespace}}/{{name}}/" }, false},
		{"another bucket", "", func(s *v1.S3BucketSettings) { s.Bucket = backupsBucket.Bucket }, false},
		{"another store", "", func(s *v1.S3BucketSettings) { s.Endpoint = "https://minio.backups.example" }, false},
		{"Amazon's", "", func(s *v1.S3BucketSettings) { s.Endpoint = "" }, false},
	} {
		t.Run(shape.name, func(t *testing.T) {
			in := bootstrapInput()
			in.Class = engineClass("", fmt.Sprintf("%s-backups-beside-%02d", prefix, i))
			in.Class.Spec.Objects = v1.ObjectSettings{Backend: v1.ObjectBackendS3, S3: files}
			in.Class.Spec.Objects.S3.Prefix = shape.files
			to := files
			shape.backups(&to)
			in.Class.Spec.EngineBackup = copiedTo(to, 0, nil)
			if taken := followsTheEngine(t, in, "backup.offsite.s3.prefix", to); taken == shape.refused {
				t.Errorf("%+v is taken: %v", to, taken)
			}
		})
	}
}

// TestBackupsPrefixBoundFollowsTheEngine is TestS3PrefixBoundFollowsTheEngine's, of
// the prefix the backups are copied under: at most 512 there, and in bytes, whatever
// variable or character fills most of it.
func TestBackupsPrefixBoundFollowsTheEngine(t *testing.T) {
	prefix := strings.ToLower(namespacePrefix(newNamespace(t)))
	for i, shape := range []struct{ name, head string }{
		{"names", strings.Repeat("{{name}}", 9) + "{{uid}}"},
		{"namespaces", strings.Repeat("{{namespace}}", 7) + "{{uid}}"},
		{"uids", strings.Repeat("{{uid}}", 14)},
		{"past ASCII", "{{uid}}" + strings.Repeat("ü", 230)},
	} {
		for _, n := range []int{512, 513} {
			t.Run(fmt.Sprintf("%s/%d", shape.name, n), func(t *testing.T) {
				in := bootstrapInput()
				in.Company = widestCompany()
				in.Class = engineClass("", fmt.Sprintf("%s-backups-prefix-%d-%d", prefix, i, n))
				to := backupsBucket
				to.Prefix = shape.head + strings.Repeat("a", n-len(render.ExpandTemplate(shape.head, in.Company))-1) + "/"
				in.Class.Spec.EngineBackup = copiedTo(to, 0, nil)
				if taken := followsTheEngine(t, in, "backup.offsite.s3.prefix", to); taken != (n == 512) {
					t.Errorf("a prefix of %d bytes is taken: %v", n, taken)
				}
			})
		}
	}
}
