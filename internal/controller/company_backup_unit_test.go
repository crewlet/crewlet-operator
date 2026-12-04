package controller

import (
	"path"
	"strings"
	"testing"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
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

// TestBackupDueFollowsTheLastAttempt: at once when none was made, an interval
// after one that did not fail, and a quarter of it (never under 15 minutes)
// after one that did, until a later backup shipped.
func TestBackupDueFollowsTheLastAttempt(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	attempt := now.Add(-10 * time.Minute)
	for _, c := range []struct {
		name     string
		status   crewletaiv1alpha1.BackupStatus
		interval int32
		want     time.Duration
	}{
		{"never asked", crewletaiv1alpha1.BackupStatus{}, 3600, 0},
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
			if got := backupDue(&c.status, settings, now); got != c.want {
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
			metav1.ConditionFalse, crewletaiv1alpha1.ReasonBackupStale, 0, "3h0m0s ago"},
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
			if got := backupOutcomeRecorded(c.job, c.status); got != c.want {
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
