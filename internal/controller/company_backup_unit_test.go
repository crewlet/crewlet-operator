package controller

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"testing"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/event"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/render"
)

func backupTestSettings() *crewletaiv1alpha1.BackupSettings {
	return &crewletaiv1alpha1.BackupSettings{IntervalSeconds: 3600, MaxAgeSeconds: 7200,
		Shipper: crewletaiv1alpha1.BackupShipper{Image: "shipper"}}
}

func at(t time.Time) *metav1.Time {
	m := metav1.NewTime(t)
	return &m
}

// TestBackupSubPathIsTheOperateBackupDirectory holds the shipper's mount to
// the directory the engine's operate grant writes backups into, and to
// nothing above it on the data volume.
func TestBackupSubPathIsTheOperateBackupDirectory(t *testing.T) {
	if got := path.Join(render.DataDir, backupSubPath); got != render.OperateBackupDir {
		t.Errorf("the data volume's %q is %s, want the operate backup directory %s", backupSubPath, got, render.OperateBackupDir)
	}
	if backupSubPath == "" || strings.Contains(backupSubPath, "..") || strings.HasPrefix(backupSubPath, "/") {
		t.Errorf("backupSubPath %q mounts more than the backups", backupSubPath)
	}
}

// TestBackupDueFollowsTheLastAttempt: at the instant recorded for the first
// when none was made, an interval after one that did not fail, and a quarter
// of it (never under 15 minutes) after one that did, until a later backup
// shipped.
func TestBackupDueFollowsTheLastAttempt(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	attempt := now.Add(-10 * time.Minute)
	for _, c := range []struct {
		name     string
		status   crewletaiv1alpha1.BackupStatus
		interval int32
		want     time.Duration
	}{
		{"never asked, its instant ahead", crewletaiv1alpha1.BackupStatus{FirstDueTime: at(now.Add(20 * time.Minute))}, 3600, 20 * time.Minute},
		{"never asked, its instant passed", crewletaiv1alpha1.BackupStatus{FirstDueTime: at(now.Add(-time.Second))}, 3600, 0},
		{"asked, not failed", crewletaiv1alpha1.BackupStatus{LastAttemptTime: at(attempt)}, 3600, 50 * time.Minute},
		{"failed since", crewletaiv1alpha1.BackupStatus{LastAttemptTime: at(attempt), LastFailureTime: at(attempt)}, 3600, 5 * time.Minute},
		{"failed, a quarter above the floor", crewletaiv1alpha1.BackupStatus{LastAttemptTime: at(attempt), LastFailureTime: at(attempt)}, 7200, 20 * time.Minute},
		{"failed before the attempt", crewletaiv1alpha1.BackupStatus{LastAttemptTime: at(attempt), LastFailureTime: at(attempt.Add(-time.Hour))}, 3600, 50 * time.Minute},
		{"shipped after the failure", crewletaiv1alpha1.BackupStatus{LastAttemptTime: at(attempt), LastFailureTime: at(attempt),
			LastSuccessfulTime: at(attempt.Add(time.Minute))}, 3600, 50 * time.Minute},
		{"overdue", crewletaiv1alpha1.BackupStatus{LastAttemptTime: at(now.Add(-2 * time.Hour))}, 3600, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			settings := backupTestSettings()
			settings.IntervalSeconds = c.interval
			company := &crewletaiv1alpha1.Company{}
			company.UID = "uid-a"
			company.Status.Backup = c.status
			if got := backupDue(company, settings, now); got != c.want {
				t.Errorf("backupDue() = %s, want %s", got, c.want)
			}
		})
	}
}

// TestBackupCurrentAgesTheNewestShippedBackup states BackupCurrent at each
// age, and when it changes by itself.
func TestBackupCurrentAgesTheNewestShippedBackup(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	settings := backupTestSettings()
	for _, c := range []struct {
		name    string
		created time.Time
		status  crewletaiv1alpha1.BackupStatus
		want    metav1.ConditionStatus
		reason  string
		flips   time.Duration
		says    string
	}{
		{"shipped an hour ago", now.Add(-48 * time.Hour), crewletaiv1alpha1.BackupStatus{LastSuccessfulTime: at(now.Add(-time.Hour))},
			metav1.ConditionTrue, crewletaiv1alpha1.ReasonBackupCurrent, time.Hour + time.Second, "within backup.maxAgeSeconds (2h0m0s)"},
		{"shipped three hours ago", now.Add(-48 * time.Hour), crewletaiv1alpha1.BackupStatus{LastSuccessfulTime: at(now.Add(-3 * time.Hour))},
			metav1.ConditionFalse, crewletaiv1alpha1.ReasonBackupStale, 0, "longer ago than backup.maxAgeSeconds (2h0m0s) allows"},
		{"an engine that takes none", now.Add(-3 * time.Hour), crewletaiv1alpha1.BackupStatus{LastAttemptTime: at(now.Add(-time.Minute)),
			LastFailureTime: at(now.Add(-time.Minute)), LastFailure: backupUnsupportedMessage},
			metav1.ConditionFalse, crewletaiv1alpha1.ReasonBackupUnsupported, 0, "announces no operate.backup operate feature"},
		{"an engine that takes none, after one shipped", now.Add(-48 * time.Hour), crewletaiv1alpha1.BackupStatus{
			LastSuccessfulTime: at(now.Add(-3 * time.Hour)), LastAttemptTime: at(now.Add(-time.Minute)),
			LastFailureTime: at(now.Add(-time.Minute)), LastFailure: backupUnsupportedMessage},
			metav1.ConditionFalse, crewletaiv1alpha1.ReasonBackupUnsupported, 0, "The newest backup shipped was taken at 2026-12-04T09:00:00Z."},
		{"an engine that takes none, its last backup still current", now.Add(-48 * time.Hour), crewletaiv1alpha1.BackupStatus{
			LastSuccessfulTime: at(now.Add(-time.Hour)), LastAttemptTime: at(now.Add(-time.Minute)),
			LastFailureTime: at(now.Add(-time.Minute)), LastFailure: backupUnsupportedMessage},
			metav1.ConditionTrue, crewletaiv1alpha1.ReasonBackupCurrent, time.Hour + time.Second, backupUnsupportedMessage},
		{"a failure a later attempt replaced", now.Add(-48 * time.Hour), crewletaiv1alpha1.BackupStatus{LastSuccessfulTime: at(now.Add(-3 * time.Hour)),
			LastAttemptTime: at(now.Add(-time.Minute)), LastFailureTime: at(now.Add(-time.Hour)), LastFailure: backupUnsupportedMessage},
			metav1.ConditionFalse, crewletaiv1alpha1.ReasonBackupStale, 0, "allows."},
		{"failing since it shipped", now.Add(-48 * time.Hour), crewletaiv1alpha1.BackupStatus{LastSuccessfulTime: at(now.Add(-3 * time.Hour)),
			LastFailureTime: at(now.Add(-time.Minute)), LastFailure: "upload refused"},
			metav1.ConditionFalse, crewletaiv1alpha1.ReasonBackupStale, 0, "The last backup failed at 2026-12-04T11:59:00Z: upload refused"},
		{"none yet, young", now.Add(-time.Hour), crewletaiv1alpha1.BackupStatus{},
			metav1.ConditionUnknown, crewletaiv1alpha1.ReasonBackupNotYetShipped, time.Hour + time.Second, "No backup has been shipped yet"},
		{"none, old", now.Add(-3 * time.Hour), crewletaiv1alpha1.BackupStatus{},
			metav1.ConditionFalse, crewletaiv1alpha1.ReasonBackupNeverShipped, 0, "older than"},
	} {
		t.Run(c.name, func(t *testing.T) {
			company := &crewletaiv1alpha1.Company{}
			company.CreationTimestamp = metav1.NewTime(c.created)
			company.Status.Backup = c.status
			got, flips := backupCurrent(company, settings, now)
			if got.Status != c.want || got.Reason != c.reason || flips != c.flips || !strings.Contains(got.Message, c.says) {
				t.Errorf("backupCurrent() = %s %s %q, flips in %s; want %s %s saying %q, flips in %s",
					got.Status, got.Reason, got.Message, flips, c.want, c.reason, c.says, c.flips)
			}
		})
	}
}

// TestBackupRecordsNeverGoBack: a shipped backup older than the one status
// holds, or a failure older than the last, changes nothing.
func TestBackupRecordsNeverGoBack(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	status := &crewletaiv1alpha1.BackupStatus{}
	recordBackupShipped(status, now)
	recordBackupShipped(status, now.Add(-time.Hour))
	if !status.LastSuccessfulTime.Time.Equal(now) {
		t.Errorf("lastSuccessfulTime = %s, want %s", status.LastSuccessfulTime, now)
	}
	recordBackupFailure(status, now, "newer")
	recordBackupFailure(status, now.Add(-time.Hour), "older")
	if status.LastFailure != "newer" {
		t.Errorf("lastFailure = %q, want the newer failure", status.LastFailure)
	}
	recordBackupFailure(status, now.Add(time.Minute), strings.Repeat("x", 4*backupMessageLimit))
	if len(status.LastFailure) != backupMessageLimit {
		t.Errorf("lastFailure holds %d bytes, want at most %d", len(status.LastFailure), backupMessageLimit)
	}
}

// TestBackupOutcomeRecorded: a finished Job may go once the status as read
// holds its outcome, a drain's success at once.
func TestBackupOutcomeRecorded(t *testing.T) {
	taken := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	shipped := &batchv1.Job{}
	shipped.Annotations = map[string]string{backupTakenAtAnnotation: taken.Format(time.RFC3339Nano)}
	shipped.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}}
	failed := &batchv1.Job{}
	failed.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue,
		LastTransitionTime: metav1.NewTime(taken)}}
	drained := &batchv1.Job{}
	drained.Status.Conditions = shipped.Status.Conditions
	for _, c := range []struct {
		name   string
		job    *batchv1.Job
		status crewletaiv1alpha1.BackupStatus
		want   bool
	}{
		{"shipped, not recorded", shipped, crewletaiv1alpha1.BackupStatus{}, false},
		{"shipped, an older one recorded", shipped, crewletaiv1alpha1.BackupStatus{LastSuccessfulTime: at(taken.Add(-time.Hour))}, false},
		{"shipped, recorded", shipped, crewletaiv1alpha1.BackupStatus{LastSuccessfulTime: at(taken)}, true},
		{"failed, not recorded", failed, crewletaiv1alpha1.BackupStatus{LastFailureTime: at(taken.Add(-time.Second))}, false},
		{"failed, recorded", failed, crewletaiv1alpha1.BackupStatus{LastFailureTime: at(taken)}, true},
		{"drained", drained, crewletaiv1alpha1.BackupStatus{}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := backupOutcomeRecorded(c.job, &c.status); got != c.want {
				t.Errorf("backupOutcomeRecorded() = %v, want %v", got, c.want)
			}
		})
	}
}

// TestBackupJobNameFitsALabel: the longest Company name a backup's Job is
// named after stays within the 63 characters of its pods' job-name label.
func TestBackupJobNameFitsALabel(t *testing.T) {
	c := &crewletaiv1alpha1.Company{}
	c.Name = strings.Repeat("a", 47)
	for _, taken := range []time.Time{time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC), time.Date(2099, 12, 31, 23, 59, 59, 0, time.UTC)} {
		if name := backupJobName(c, taken); len(name) > 63 {
			t.Errorf("backupJobName() = %q, %d characters", name, len(name))
		}
	}
}

// TestBackupJobDeadline: the class's, or an hour.
func TestBackupJobDeadline(t *testing.T) {
	settings := backupTestSettings()
	if got := backupDeadline(settings); got != backupDeadlineSeconds {
		t.Errorf("backupDeadline() = %d, want %d", got, backupDeadlineSeconds)
	}
	settings.Shipper.ActiveDeadlineSeconds = 600
	if got := backupDeadline(settings); got != 600 {
		t.Errorf("backupDeadline() = %d, want the class's 600", got)
	}
}

// TestNoBackupWithoutTheOperateGrant: a class whose backups the operator
// could not take through the operate routes takes none.
func TestNoBackupWithoutTheOperateGrant(t *testing.T) {
	class := &crewletaiv1alpha1.EngineClass{}
	class.Spec.Backup = *backupTestSettings()
	if backupSettings(class) != nil {
		t.Error("backups are taken without an operate grant")
	}
	class.Spec.Operate.AllowedSources = []string{"198.51.100.0/24"}
	if backupSettings(class) == nil {
		t.Error("no backup is taken under an operate grant")
	}
	if backupSettings(nil) != nil {
		t.Error("a Company without a class takes backups")
	}
}

// TestABackupCallUnderWayIsNotPolled: while an engine takes a backup the
// reconcile asks to be brought back by nothing of its own, and the call's end
// is sent as an event even when nobody is reading the channel at that moment:
// that event is the one thing that brings the Company back for it.
func TestABackupCallUnderWayIsNotPolled(t *testing.T) {
	engineAt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"taken_at":"2026-12-04T12:00:00Z","node_id":"node-0"}`))
	}))
	t.Cleanup(engineAt.Close)
	// Unbuffered, and read only once the call has ended: an event offered
	// and dropped while nobody read would never arrive.
	calls := &backupCalls{calls: map[types.UID]*backupCall{}, done: make(chan event.GenericEvent)}
	r := &CompanyReconciler{backupCalls: calls}
	company := &crewletaiv1alpha1.Company{Namespace: "ns", Name: fleetCompany, UID: "uid-1"}
	calls.calls[company.UID] = &backupCall{}

	again, err := r.advanceBackups(context.Background(), company, nil, backupTestSettings(), backupJobs{}, time.Now())
	if err != nil || again != 0 {
		t.Fatalf("advanceBackups() with a call under way = %s, %v; want no requeue of its own", again, err)
	}

	delete(calls.calls, company.UID)
	calls.start(company, engine.New(engineAt.URL, "operate-credential"))
	deadline := time.Now().Add(10 * time.Second)
	for call, _ := calls.outcome(company); !call.ended; call, _ = calls.outcome(company) {
		if time.Now().After(deadline) {
			t.Fatal("the engine's answer never reached the operator")
		}
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case e := <-calls.done:
		if e.Object.GetName() != company.Name || e.Object.GetNamespace() != company.Namespace {
			t.Errorf("the event names %s/%s, want the Company", e.Object.GetNamespace(), e.Object.GetName())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the end of the call was never sent")
	}
}

// TestBackupFirstDueSpreadsCompanies: a Company's first backup is due at an
// instant of the interval its UID names, the same on every look, and the
// instants of many Companies fill the interval.
func TestBackupFirstDueSpreadsCompanies(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	interval := time.Hour
	quarters := [4]int{}
	for i := range 1000 {
		uid := types.UID(fmt.Sprintf("8f6c2a1e-%04d-4b8e-9c1d-0123456789ab", i))
		wait := backupFirstDue(uid, interval, now)
		if wait < 0 || wait >= interval {
			t.Fatalf("backupFirstDue(%s) = %s, outside [0, %s)", uid, wait, interval)
		}
		if later := backupFirstDue(uid, interval, now.Add(interval)); later != wait {
			t.Fatalf("%s is due in %s, and an interval later in %s", uid, wait, later)
		}
		quarters[wait*4/interval]++
	}
	for q, n := range quarters {
		if n < 200 {
			t.Errorf("quarter %d of the interval holds %d of 1000 first backups: %v", q, n, quarters)
		}
	}
	if backupFirstDue("uid", 0, now) != 0 {
		t.Error("no interval, yet a wait")
	}
}

// TestFirstBackupIsTakenOnceItsInstantPassed: a look that comes after the
// Company's first instant, as every requeue does, finds the backup due, and
// the instant is recorded once.
func TestFirstBackupIsTakenOnceItsInstantPassed(t *testing.T) {
	settings := backupTestSettings()
	interval := time.Duration(settings.IntervalSeconds) * time.Second
	start := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	for i := range 200 {
		company := &crewletaiv1alpha1.Company{}
		company.UID = types.UID(fmt.Sprintf("2c1e8b9a-%04d-4b8e-9c1d-0123456789ab", i))
		scheduleFirstBackup(company, settings, start)
		recorded := company.Status.Backup.FirstDueTime
		wait := backupDue(company, settings, start)
		if recorded == nil || wait < 0 || wait >= interval {
			t.Fatalf("%s: first backup recorded at %v, due in %s; want an instant within %s", company.UID, recorded, wait, interval)
		}
		for _, late := range []time.Duration{time.Millisecond, 1500 * time.Millisecond, interval / 2, 3 * interval} {
			now := start.Add(wait + late)
			scheduleFirstBackup(company, settings, now)
			if !company.Status.Backup.FirstDueTime.Equal(recorded) {
				t.Fatalf("%s: the first instant moved from %s to %s", company.UID, recorded, company.Status.Backup.FirstDueTime)
			}
			if again := backupDue(company, settings, now); again != 0 {
				t.Fatalf("%s: a look %s past its first instant finds the backup due in %s", company.UID, late, again)
			}
		}
	}
}

// TestFirstBackupFollowsAShorterInterval: an instant recorded under a longer
// interval than the class now sets is recorded again within the new one.
func TestFirstBackupFollowsAShorterInterval(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	settings := backupTestSettings()
	company := &crewletaiv1alpha1.Company{}
	company.UID = "uid-a"
	company.Status.Backup.FirstDueTime = at(now.Add(6 * 24 * time.Hour))
	scheduleFirstBackup(company, settings, now)
	if wait := backupDue(company, settings, now); wait > time.Hour {
		t.Errorf("first backup due in %s under an interval of an hour", wait)
	}
	company.Status.Backup = crewletaiv1alpha1.BackupStatus{LastAttemptTime: at(now)}
	scheduleFirstBackup(company, settings, now)
	if company.Status.Backup.FirstDueTime != nil {
		t.Error("a first instant was recorded after an attempt")
	}
}

// takenAtText is a taken_at as an engine writes one: to the nanosecond, with
// the trailing zero a reformatted time would drop.
const takenAtText = "2026-12-04T12:00:00.123456700Z"

// TestBackupUnshippedIsShippedAgain: the newest backup taken is shipped again,
// by the engine's taken_at verbatim, until one shipped it or its shipper found
// it gone.
func TestBackupUnshippedIsShippedAgain(t *testing.T) {
	taken, err := time.Parse(time.RFC3339Nano, takenAtText)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name   string
		status crewletaiv1alpha1.BackupStatus
		gone   string
		want   bool
	}{
		{"none taken", crewletaiv1alpha1.BackupStatus{}, "", false},
		{"taken, not shipped", crewletaiv1alpha1.BackupStatus{LastTakenAt: takenAtText}, "", true},
		{"taken, an older one shipped", crewletaiv1alpha1.BackupStatus{LastTakenAt: takenAtText, LastSuccessfulTime: at(taken.Add(-time.Second))}, "", true},
		{"taken and shipped", crewletaiv1alpha1.BackupStatus{LastTakenAt: takenAtText, LastSuccessfulTime: at(taken)}, "", false},
		{"taken and shipped, kept to the second", crewletaiv1alpha1.BackupStatus{LastTakenAt: takenAtText, LastSuccessfulTime: at(taken.Truncate(time.Second))}, "", false},
		{"gone from the volume", crewletaiv1alpha1.BackupStatus{LastTakenAt: takenAtText}, takenAtText, false},
		{"an older one gone", crewletaiv1alpha1.BackupStatus{LastTakenAt: takenAtText}, "2026-12-04T11:00:00.5Z", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, ok := backupUnshipped(&c.status, c.gone)
			if ok != c.want || (ok && got != takenAtText) {
				t.Errorf("backupUnshipped() = %q, %v; want %q, %v", got, ok, takenAtText, c.want)
			}
		})
	}
}

// TestBackupJobRecordedToTheSecond: a Job that shipped a backup taken within a
// second is recorded once status holds that second, which is all a
// metav1.Time keeps, so it is deleted and not recorded again.
func TestBackupJobRecordedToTheSecond(t *testing.T) {
	taken, err := time.Parse(time.RFC3339Nano, takenAtText)
	if err != nil {
		t.Fatal(err)
	}
	job := &batchv1.Job{}
	job.Annotations = map[string]string{backupTakenAtAnnotation: takenAtText}
	read := crewletaiv1alpha1.BackupStatus{LastSuccessfulTime: at(taken.Truncate(time.Second))}
	if !backupOutcomeRecorded(job, &read) {
		t.Error("a shipped Job is not recorded by the status that holds its backup to the second")
	}
	before := *read.LastSuccessfulTime
	recordBackupShipped(&read, taken)
	if !read.LastSuccessfulTime.Equal(&before) {
		t.Errorf("recording the same backup again moved lastSuccessfulTime from %s to %s", before, read.LastSuccessfulTime)
	}
	if backupOutcomeRecorded(job, &crewletaiv1alpha1.BackupStatus{LastSuccessfulTime: at(taken.Add(-time.Second))}) {
		t.Error("a shipped Job is recorded by a status that holds an older backup")
	}
}

// TestBackupJobCarriesTheEngineTakenAtVerbatim: the Job names its backup by
// the engine's own text of taken_at, which a shipper matches.
func TestBackupJobCarriesTheEngineTakenAtVerbatim(t *testing.T) {
	c := &crewletaiv1alpha1.Company{}
	c.Name, c.Namespace = companyName, "tenant-"+companyName
	job, err := backupJob(c, &crewletaiv1alpha1.EngineClass{}, backupTestSettings(), "nimbus-backup-x", "node-a", takenAtText)
	if err != nil {
		t.Fatal(err)
	}
	if got := job.Annotations[backupTakenAtAnnotation]; got != takenAtText {
		t.Errorf("annotation %s = %q, want %q", backupTakenAtAnnotation, got, takenAtText)
	}
	var env string
	for _, e := range job.Spec.Template.Spec.Containers[0].Env {
		if *e.Name == backupTakenAtEnv {
			env = *e.Value
		}
	}
	if env != takenAtText {
		t.Errorf("%s = %q, want %q", backupTakenAtEnv, env, takenAtText)
	}
}

// TestShipperInTheWayOfAMovedDataPod: a running shipper stops for a data pod
// that is pending or on another node than the one the shipper is pinned to.
func TestShipperInTheWayOfAMovedDataPod(t *testing.T) {
	pinned := &batchv1.Job{}
	pinned.Spec.Template.Spec.Affinity = &corev1.Affinity{NodeAffinity: &corev1.NodeAffinity{
		RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{{
			MatchFields: []corev1.NodeSelectorRequirement{{Key: "metadata.name", Operator: corev1.NodeSelectorOpIn,
				Values: []string{"node-a"}}},
		}}},
	}}
	pod := func(node string, phase corev1.PodPhase) *corev1.Pod {
		p := &corev1.Pod{}
		p.Name, p.Spec.NodeName, p.Status.Phase = "nimbus-data-0", node, phase
		return p
	}
	for _, c := range []struct {
		name string
		pod  *corev1.Pod
		says string
	}{
		{"running beside it", pod("node-a", corev1.PodRunning), ""},
		{"no data pod", nil, ""},
		{"on another node", pod("node-b", corev1.PodRunning), `on node "node-b", not on node "node-a"`},
		{"pending, unscheduled", pod("", corev1.PodPending), "is pending"},
		{"pending beside it", pod("node-a", corev1.PodPending), "is pending"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := shipperInTheWay(pinned, c.pod)
			if (c.says == "") != (got == "") || !strings.Contains(got, c.says) {
				t.Errorf("shipperInTheWay() = %q, want %q", got, c.says)
			}
		})
	}
}

// TestBackupCurrentMessagesHoldBetweenFlips: a stale condition says the same
// at every look, so a reconcile rewrites no status.
func TestBackupCurrentMessagesHoldBetweenFlips(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	company := &crewletaiv1alpha1.Company{}
	company.CreationTimestamp = metav1.NewTime(now.Add(-48 * time.Hour))
	company.Status.Backup = crewletaiv1alpha1.BackupStatus{LastSuccessfulTime: at(now.Add(-3 * time.Hour))}
	first, _ := backupCurrent(company, backupTestSettings(), now)
	later, _ := backupCurrent(company, backupTestSettings(), now.Add(37*time.Minute+3*time.Second))
	if first != later {
		t.Errorf("BackupCurrent moved by itself: %+v, then %+v", first, later)
	}
}
