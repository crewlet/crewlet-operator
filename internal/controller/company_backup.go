package controller

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	batchv1ac "k8s.io/client-go/applyconfigurations/batch/v1"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"
	networkingv1ac "k8s.io/client-go/applyconfigurations/networking/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// The scheduled backups' names and bounds (EngineClass spec.backup).
const (
	componentBackup = "backup"
	// backupContainer is the shipper's container in each backup's Job.
	backupContainer = "shipper"
	// backupMountPath is where the shipper finds the engine's backups.
	backupMountPath = "/var/lib/crewlet-backups"
	// backupTakenAtAnnotation is, on a backup's Job, when the engine took the
	// backup it was started for: what a Job that completes reports shipped.
	backupTakenAtAnnotation = "crewlet.ai/backup-taken-at"
	// backupDeadlineSeconds bounds a Job whose class sets no deadline.
	backupDeadlineSeconds = 3600
	// backupBackoffLimit lets a shipper fail once more before its Job does:
	// a backup that could not be shipped is tried again on the schedule.
	backupBackoffLimit = 1
	// backupTTLSeconds lets the cluster collect a finished Job the operator
	// kept, the newest, for a person to read.
	backupTTLSeconds = 7 * 86400
	// backupRetryFloor is the soonest a failed backup is tried again.
	backupRetryFloor = 15 * time.Minute
	// backupCallPoll is how soon a Company is looked at again while its
	// engine takes a backup: its completion is also sent as an event.
	backupCallPoll = time.Minute
	// backupMessageLimit keeps a shipper's words readable in status.
	backupMessageLimit = 1024
)

// The environment the operator gives every shipper.
const (
	backupDirEnv       = "CREWLET_BACKUP_DIR"
	backupCompanyEnv   = "CREWLET_COMPANY"
	backupNamespaceEnv = "CREWLET_NAMESPACE"
)

// backupSubPath is the operate backup directory relative to the data volume,
// the one part of it the shipper's pod mounts: never the store beside it.
var backupSubPath = strings.TrimPrefix(render.OperateBackupDir, render.DataDir+"/")

func backupServiceAccountName(c *crewletaiv1alpha1.Company) string { return c.Name + "-backup" }
func backupPolicyName(c *crewletaiv1alpha1.Company) string         { return c.Name + "-backup" }

// backupJobName is the Job that ships the backup taken at takenAt, within 63
// characters for a Company name of 47: the seconds in base 36.
func backupJobName(c *crewletaiv1alpha1.Company, takenAt time.Time) string {
	return fmt.Sprintf("%s-backup-%s", c.Name, strconv.FormatInt(takenAt.Unix(), 36))
}

// backupCalls are the backups engines are taking for the operator: the call
// waits for the engine to write and verify the whole backup, minutes for a
// large store, so it is made off the reconcile, which reads its outcome once
// it has one. In memory: an operator that restarts loses a call's answer, and
// the shipper of the next backup ships the backup it took along with its own.
type backupCalls struct {
	mu    sync.Mutex
	calls map[types.UID]*backupCall
	// done hears of each call that ended, so its Company is reconciled.
	done chan event.GenericEvent
}

// backupCall is one backup an engine is taking, and how it ended.
type backupCall struct {
	ended bool
	taken engine.BackupTaken
	err   error
}

func newBackupCalls() *backupCalls {
	return &backupCalls{calls: map[types.UID]*backupCall{}, done: make(chan event.GenericEvent, 256)}
}

// start asks op for a backup of c's engine, unless one is being taken.
func (b *backupCalls) start(c *crewletaiv1alpha1.Company, op *engine.Client) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.calls[c.UID]; ok {
		return
	}
	call := &backupCall{}
	b.calls[c.UID] = call
	notify := &crewletaiv1alpha1.Company{}
	notify.SetNamespace(c.Namespace)
	notify.SetName(c.Name)
	go func() {
		taken, err := op.Backup(context.Background())
		b.mu.Lock()
		call.ended, call.taken, call.err = true, taken, err
		b.mu.Unlock()
		select {
		case b.done <- event.GenericEvent{Object: notify}:
		default:
			// The reconcile polls a call that is under way (backupCallPoll).
		}
	}()
}

// outcome is c's call: whether there is one, and whether it ended, with how.
func (b *backupCalls) outcome(c *crewletaiv1alpha1.Company) (backupCall, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	call, ok := b.calls[c.UID]
	if !ok {
		return backupCall{}, false
	}
	return *call, true
}

// forget drops c's call, once its outcome is acted on or c is gone.
func (b *backupCalls) forget(uid types.UID) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.calls, uid)
}

// now is the reconciler's clock.
func (r *CompanyReconciler) now() time.Time {
	if r.Clock != nil {
		return r.Clock()
	}
	return time.Now()
}

// backupSettings is the class's backup block, or nil where it sets none or
// grants no operate route to take one through.
func backupSettings(class *crewletaiv1alpha1.EngineClass) *crewletaiv1alpha1.BackupSettings {
	if class == nil || class.Spec.Backup.IntervalSeconds == 0 || !render.OperateGranted(class) {
		return nil
	}
	return &class.Spec.Backup
}

// reconcileBackups takes the Company's scheduled backups and hands each to
// its shipper (EngineClass spec.backup), records what came of them in
// status.backup and BackupCurrent, and returns how soon to look again. A
// backup that cannot be taken or shipped is a failure in status, never an
// error of the reconcile; an error is one the API server gave.
func (r *CompanyReconciler) reconcileBackups(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) (time.Duration, error) {
	settings := backupSettings(class)
	if settings == nil {
		meta.RemoveStatusCondition(&c.Status.Conditions, crewletaiv1alpha1.ConditionBackupCurrent)
		r.backups().forget(c.UID)
		return 0, r.clearBackups(ctx, c)
	}
	if err := r.applyBackupIdentity(ctx, c, settings); err != nil {
		return 0, err
	}
	recorded := *c.Status.Backup.DeepCopy()
	running, err := r.collectBackupJobs(ctx, c, recorded)
	if err != nil {
		return 0, err
	}
	now := r.now()
	again, err := r.advanceBackups(ctx, c, class, settings, running, now)
	if err != nil {
		return 0, err
	}
	current, flips := backupCurrent(c, settings, now)
	current.ObservedGeneration = c.Generation
	meta.SetStatusCondition(&c.Status.Conditions, current)
	return soonest(ctrl.Result{RequeueAfter: again}, ctrl.Result{RequeueAfter: flips}).RequeueAfter, nil
}

// advanceBackups acts on an ended call, or starts one when a backup is due
// and nothing else of the Company's backups is under way. It returns how
// soon the next step is due.
func (r *CompanyReconciler) advanceBackups(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
	settings *crewletaiv1alpha1.BackupSettings, running bool, now time.Time,
) (time.Duration, error) {
	if call, ok := r.backups().outcome(c); ok {
		if !call.ended {
			return backupCallPoll, nil
		}
		if err := r.backupTaken(ctx, c, class, settings, &call, now); err != nil {
			return 0, err
		}
		r.backups().forget(c.UID)
		return backupCallPoll, nil
	}
	if running {
		// The Job's end is watched; this bounds a Job nothing reports.
		return time.Duration(backupDeadline(settings)) * time.Second, nil
	}
	if wait := backupDue(&c.Status.Backup, settings, now); wait > 0 {
		return wait, nil
	}
	if suspended(c) || !meta.IsStatusConditionTrue(c.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady) {
		// Taken once the engine runs: RuntimeReady is reconciled again then.
		return 0, nil
	}
	if r.Engines == nil {
		return 0, nil
	}
	op, err := r.Engines.Operate(ctx, c, class)
	attempt := metav1.NewTime(now)
	c.Status.Backup.LastAttemptTime = &attempt
	if err != nil {
		recordBackupFailure(&c.Status.Backup, now, "The engine's operate routes cannot be reached: "+err.Error())
		return backupRetry(settings), nil //nolint:nilerr // a backup that cannot be asked for is a failure in status, tried again
	}
	r.backups().start(c, op)
	logf.FromContext(ctx).V(1).Info("Asked the engine for a backup")
	return backupCallPoll, nil
}

// backupTaken acts on a call that ended: a backup taken is handed to its
// shipper; one the directory had no room for has a shipper drain it, since
// only shipping makes room; any other refusal is a failure, tried again.
func (r *CompanyReconciler) backupTaken(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
	settings *crewletaiv1alpha1.BackupSettings, call *backupCall, now time.Time,
) error {
	var apiErr *engine.APIError
	switch {
	case call.err == nil:
		taken := metav1.NewTime(call.taken.TakenAt)
		c.Status.Backup.LastTakenTime = &taken
		return r.startShipper(ctx, c, class, settings, call.taken.TakenAt, now)
	case errors.As(call.err, &apiErr) && apiErr.Code == engine.CodeBackupLimit:
		recordBackupFailure(&c.Status.Backup, now, "The engine took no backup: its backup directory holds as many "+
			"backups not yet shipped as it keeps, so a shipper runs to ship them first.")
		return r.startShipper(ctx, c, class, settings, time.Time{}, now)
	default:
		recordBackupFailure(&c.Status.Backup, now, "The engine took no backup: "+call.err.Error())
		return nil
	}
}

// startShipper runs the Job that ships the backups in the data volume's
// backup directory, on the node of the data pod that holds the volume: the
// one the operator asked (dataPodURL). takenAt is the backup it was started
// for, zero for a Job that only drains the directory.
func (r *CompanyReconciler) startShipper(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
	settings *crewletaiv1alpha1.BackupSettings, takenAt, now time.Time,
) error {
	node, err := r.firstDataPodNode(ctx, c)
	if err != nil {
		return err
	}
	if node == "" {
		recordBackupFailure(&c.Status.Backup, now, fmt.Sprintf("No shipper ran: the data pod %s-0, whose volume holds "+
			"the backup, is not on a node.", dataStatefulSetName(c)))
		return nil
	}
	name := backupJobName(c, cmp.Or(takenAt, now))
	job, err := backupJob(c, class, settings, name, node, takenAt)
	if err != nil {
		return err
	}
	if err := r.apply(ctx, c, jobGVK, name, job); err != nil {
		return err
	}
	c.Status.Backup.Job = name
	return nil
}

// firstDataPodNode is the node the Company's first data pod runs on, or ""
// where it is not on one.
func (r *CompanyReconciler) firstDataPodNode(ctx context.Context, c *crewletaiv1alpha1.Company) (string, error) {
	pods := &corev1.PodList{}
	name := dataStatefulSetName(c) + "-0"
	if err := r.APIReader.List(ctx, pods, client.InNamespace(engineNamespace(c)),
		client.MatchingLabels(selectorFor(c, componentData))); err != nil {
		return "", fmt.Errorf("listing the data pods of Company %s/%s: %w", c.Namespace, c.Name, err)
	}
	for i := range pods.Items {
		if p := &pods.Items[i]; p.Name == name && p.DeletionTimestamp.IsZero() {
			return p.Spec.NodeName, nil
		}
	}
	return "", nil
}

// backupJob is the Job that runs the shipper for a Company's backups.
//
// It runs where the engine's data volume is attached, which a volume that
// one node at a time may mount (ReadWriteOnce) requires, and pinned there by
// the node's name rather than its labels, so no other node can match. Only
// the backup directory of the volume is mounted, writable because the
// shipper removes each backup it shipped; the store beside it stays out of
// the pod. It runs as the engine's user, which owns what the engine wrote,
// under the class's runtime, priority, node selector and tolerations, but
// not its affinity or spread, which may keep pods off the engine's node.
func backupJob(
	c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, settings *crewletaiv1alpha1.BackupSettings,
	name, node string, takenAt time.Time,
) (*batchv1ac.JobApplyConfiguration, error) {
	shipper := settings.Shipper
	env := make([]*corev1ac.EnvVarApplyConfiguration, 0, 3+len(shipper.Env))
	env = append(env,
		corev1ac.EnvVar().WithName(backupDirEnv).WithValue(backupMountPath),
		corev1ac.EnvVar().WithName(backupCompanyEnv).WithValue(c.Name),
		corev1ac.EnvVar().WithName(backupNamespaceEnv).WithValueFrom(corev1ac.EnvVarSource().
			WithFieldRef(corev1ac.ObjectFieldSelector().WithFieldPath("metadata.namespace"))))
	for _, e := range shipper.Env {
		env = append(env, corev1ac.EnvVar().WithName(e.Name).WithValue(e.Value))
	}
	container := corev1ac.Container().
		WithName(backupContainer).
		WithImage(shipper.Image).
		WithEnv(env...).
		WithVolumeMounts(corev1ac.VolumeMount().WithName(dataVolume).WithMountPath(backupMountPath).WithSubPath(backupSubPath)).
		WithSecurityContext(corev1ac.SecurityContext().
			WithAllowPrivilegeEscalation(false).
			WithReadOnlyRootFilesystem(true).
			WithRunAsNonRoot(true).
			WithCapabilities(corev1ac.Capabilities().WithDrop(corev1.Capability("ALL")))).
		// What the shipper prints on a failure is status.backup's lastFailure.
		WithTerminationMessagePolicy(corev1.TerminationMessageFallbackToLogsOnError)
	if shipper.Resources != nil {
		resources, err := applyConfigOf[corev1ac.ResourceRequirementsApplyConfiguration](shipper.Resources)
		if err != nil {
			return nil, err
		}
		container.WithResources(resources)
	}

	spec := corev1ac.PodSpec().
		WithServiceAccountName(backupServiceAccountName(c)).
		WithAutomountServiceAccountToken(false).
		WithEnableServiceLinks(false).
		WithRestartPolicy(corev1.RestartPolicyNever).
		WithSecurityContext(corev1ac.PodSecurityContext().
			WithRunAsNonRoot(true).
			WithRunAsUser(engineUID).
			WithRunAsGroup(engineUID).
			// The engine's own, so the kubelet never walks the volume to
			// give it another group.
			WithFSGroup(engineUID).
			WithFSGroupChangePolicy(corev1.FSGroupChangeOnRootMismatch).
			WithSeccompProfile(corev1ac.SeccompProfile().WithType(corev1.SeccompProfileTypeRuntimeDefault))).
		WithAffinity(corev1ac.Affinity().WithNodeAffinity(corev1ac.NodeAffinity().
			WithRequiredDuringSchedulingIgnoredDuringExecution(corev1ac.NodeSelector().WithNodeSelectorTerms(
				corev1ac.NodeSelectorTerm().WithMatchFields(corev1ac.NodeSelectorRequirement().
					WithKey("metadata.name").
					WithOperator(corev1.NodeSelectorOpIn).
					WithValues(node)))))).
		WithVolumes(corev1ac.Volume().WithName(dataVolume).WithPersistentVolumeClaim(
			corev1ac.PersistentVolumeClaimVolumeSource().WithClaimName(dataVolume + "-" + dataStatefulSetName(c) + "-0"))).
		WithContainers(container)
	ps := class.Spec.PodTemplate.Spec
	if len(ps.NodeSelector) > 0 {
		spec.WithNodeSelector(ps.NodeSelector)
	}
	if ps.RuntimeClassName != "" {
		spec.WithRuntimeClassName(ps.RuntimeClassName)
	}
	if ps.PriorityClassName != "" {
		spec.WithPriorityClassName(ps.PriorityClassName)
	}
	for i := range ps.Tolerations {
		toleration, err := applyConfigOf[corev1ac.TolerationApplyConfiguration](&ps.Tolerations[i])
		if err != nil {
			return nil, err
		}
		spec.WithTolerations(toleration)
	}

	job := batchv1ac.Job(name, engineNamespace(c)).
		WithLabels(labelsFor(c, componentBackup)).
		WithOwnerReferences(ownerReferences(c)...).
		WithSpec(batchv1ac.JobSpec().
			WithBackoffLimit(backupBackoffLimit).
			WithActiveDeadlineSeconds(int64(backupDeadline(settings))).
			WithTTLSecondsAfterFinished(backupTTLSeconds).
			// A pod the cluster took away is not the shipper's failure.
			WithPodFailurePolicy(batchv1ac.PodFailurePolicy().WithRules(
				batchv1ac.PodFailurePolicyRule().
					WithAction(batchv1.PodFailurePolicyActionIgnore).
					WithOnPodConditions(batchv1ac.PodFailurePolicyOnPodConditionsPattern().
						WithType(corev1.DisruptionTarget).WithStatus(corev1.ConditionTrue)))).
			WithTemplate(corev1ac.PodTemplateSpec().
				WithLabels(labelsFor(c, componentBackup)).
				WithSpec(spec)))
	if !takenAt.IsZero() {
		job.WithAnnotations(map[string]string{backupTakenAtAnnotation: takenAt.UTC().Format(time.RFC3339Nano)})
	}
	return job, nil
}

// backupDeadline is how long one shipper Job may run, in seconds.
func backupDeadline(settings *crewletaiv1alpha1.BackupSettings) int32 {
	return cmp.Or(settings.Shipper.ActiveDeadlineSeconds, backupDeadlineSeconds)
}

// applyBackupIdentity writes the ServiceAccount the shipper runs as and the
// NetworkPolicy that admits nothing to its pods and lets them out only where
// the class says.
func (r *CompanyReconciler) applyBackupIdentity(
	ctx context.Context, c *crewletaiv1alpha1.Company, settings *crewletaiv1alpha1.BackupSettings,
) error {
	account := corev1ac.ServiceAccount(backupServiceAccountName(c), engineNamespace(c)).
		WithLabels(labelsFor(c, componentBackup)).
		WithOwnerReferences(ownerReferences(c)...).
		WithAutomountServiceAccountToken(false)
	if annotations := settings.Shipper.ServiceAccountAnnotations; len(annotations) > 0 {
		account.WithAnnotations(annotations)
	}
	if err := r.apply(ctx, c, serviceAccountGVK, backupServiceAccountName(c), account); err != nil {
		return err
	}
	policy := networkingv1ac.NetworkPolicySpec().
		WithPodSelector(metav1ac.LabelSelector().WithMatchLabels(selectorFor(c, componentBackup))).
		WithPolicyTypes(networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress)
	for i := range settings.Shipper.Egress {
		rule, err := applyConfigOf[networkingv1ac.NetworkPolicyEgressRuleApplyConfiguration](&settings.Shipper.Egress[i])
		if err != nil {
			return err
		}
		policy.WithEgress(rule)
	}
	return r.apply(ctx, c, networkPolicyGVK, backupPolicyName(c),
		networkingv1ac.NetworkPolicy(backupPolicyName(c), engineNamespace(c)).
			WithLabels(labelsFor(c, componentBackup)).
			WithOwnerReferences(ownerReferences(c)...).
			WithSpec(policy))
}

// collectBackupJobs records what the Company's finished shipper Jobs say in
// status.backup, deletes those whose outcome the status read at the start of
// the reconcile (recorded) already holds but the newest, and reports whether
// one still runs. A Job is deleted only once its outcome is written, so a
// status write that fails loses nothing.
func (r *CompanyReconciler) collectBackupJobs(
	ctx context.Context, c *crewletaiv1alpha1.Company, recorded crewletaiv1alpha1.BackupStatus,
) (bool, error) {
	jobs := &batchv1.JobList{}
	if err := r.List(ctx, jobs, client.InNamespace(engineNamespace(c)), client.MatchingLabels(selectorFor(c, componentBackup))); err != nil {
		return false, fmt.Errorf("listing the backup Jobs of Company %s/%s: %w", c.Namespace, c.Name, err)
	}
	finished := make([]*batchv1.Job, 0, len(jobs.Items))
	running := false
	for i := range jobs.Items {
		job := &jobs.Items[i]
		if !controlledBy(job, c) || !job.DeletionTimestamp.IsZero() {
			continue
		}
		complete, failed := jobCondition(job, batchv1.JobComplete), jobCondition(job, batchv1.JobFailed)
		switch {
		case complete != nil:
			if t, ok := backupTakenAt(job); ok {
				recordBackupShipped(&c.Status.Backup, t)
			}
		case failed != nil:
			said, err := r.jobSaid(ctx, c, job.Name)
			if err != nil {
				return false, err
			}
			recordBackupFailure(&c.Status.Backup, failed.LastTransitionTime.Time,
				fmt.Sprintf("The shipper Job %s failed (%s): %s", job.Name, failed.Reason, said))
		default:
			running = true
			continue
		}
		finished = append(finished, job)
	}
	// Newest first; a Job's name ends in when its backup was taken, which
	// breaks a tie of creation times kept to the second.
	slices.SortFunc(finished, func(a, b *batchv1.Job) int {
		return cmp.Or(b.CreationTimestamp.Compare(a.CreationTimestamp.Time), strings.Compare(b.Name, a.Name))
	})
	for i, job := range finished {
		if i == 0 || !backupOutcomeRecorded(job, recorded) {
			continue
		}
		if err := r.deleteIfControlled(ctx, c, job, client.PropagationPolicy(metav1.DeletePropagationBackground)); err != nil {
			return false, err
		}
	}
	return running, nil
}

// backupTakenAt is when the backup a Job was started for was taken, where it
// was started for one.
func backupTakenAt(job *batchv1.Job) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, job.Annotations[backupTakenAtAnnotation])
	return t, err == nil
}

// backupOutcomeRecorded reports whether status (as read) already holds what a
// finished Job says.
func backupOutcomeRecorded(job *batchv1.Job, status crewletaiv1alpha1.BackupStatus) bool {
	if failed := jobCondition(job, batchv1.JobFailed); failed != nil {
		return status.LastFailureTime != nil && !status.LastFailureTime.Before(&failed.LastTransitionTime)
	}
	t, ok := backupTakenAt(job)
	return !ok || (status.LastSuccessfulTime != nil && !status.LastSuccessfulTime.Time.Before(t))
}

// recordBackupShipped moves lastSuccessfulTime to takenAt, never back.
func recordBackupShipped(status *crewletaiv1alpha1.BackupStatus, takenAt time.Time) {
	if status.LastSuccessfulTime == nil || status.LastSuccessfulTime.Time.Before(takenAt) {
		t := metav1.NewTime(takenAt)
		status.LastSuccessfulTime = &t
	}
}

// recordBackupFailure records a failure at the time given, unless status holds
// a later one.
func recordBackupFailure(status *crewletaiv1alpha1.BackupStatus, at time.Time, message string) {
	if status.LastFailureTime != nil && status.LastFailureTime.After(at) {
		return
	}
	t := metav1.NewTime(at)
	status.LastFailureTime = &t
	if len(message) > backupMessageLimit {
		message = message[:backupMessageLimit-3] + "..."
	}
	status.LastFailure = message
}

// backupDue is how long until the next backup is due: an interval after the
// last attempt, or backupRetry after it where it failed.
func backupDue(status *crewletaiv1alpha1.BackupStatus, settings *crewletaiv1alpha1.BackupSettings, now time.Time) time.Duration {
	if status.LastAttemptTime == nil {
		return 0
	}
	wait := time.Duration(settings.IntervalSeconds) * time.Second
	if status.LastFailureTime != nil && !status.LastFailureTime.Before(status.LastAttemptTime) &&
		(status.LastSuccessfulTime == nil || status.LastSuccessfulTime.Before(status.LastFailureTime)) {
		wait = backupRetry(settings)
	}
	return max(status.LastAttemptTime.Add(wait).Sub(now), 0)
}

// backupRetry is how soon a failed backup is tried again: a quarter of the
// interval, and never sooner than backupRetryFloor.
func backupRetry(settings *crewletaiv1alpha1.BackupSettings) time.Duration {
	return max(time.Duration(settings.IntervalSeconds)*time.Second/4, backupRetryFloor)
}

// backupCurrent is BackupCurrent at now, and how long until it changes by
// itself (zero for never): the newest shipped backup's age against the
// class's maxAgeSeconds, or, with none shipped, the Company's own age.
func backupCurrent(
	c *crewletaiv1alpha1.Company, settings *crewletaiv1alpha1.BackupSettings, now time.Time,
) (metav1.Condition, time.Duration) {
	maxAge := time.Duration(settings.MaxAgeSeconds) * time.Second
	status := &c.Status.Backup
	cond := metav1.Condition{Type: crewletaiv1alpha1.ConditionBackupCurrent}
	failure := ""
	if status.LastFailureTime != nil && (status.LastSuccessfulTime == nil || status.LastSuccessfulTime.Before(status.LastFailureTime)) {
		failure = fmt.Sprintf(" The last backup failed at %s: %s", status.LastFailureTime.UTC().Format(time.RFC3339), status.LastFailure)
	}
	limit := fmt.Sprintf("backup.maxAgeSeconds (%s)", maxAge)
	if last := status.LastSuccessfulTime; last != nil {
		age := now.Sub(last.Time)
		taken := last.UTC().Format(time.RFC3339)
		if age <= maxAge {
			cond.Status, cond.Reason = metav1.ConditionTrue, crewletaiv1alpha1.ReasonBackupCurrent
			cond.Message = fmt.Sprintf("The newest backup shipped was taken at %s, within %s.%s", taken, limit, failure)
			return cond, maxAge - age + time.Second
		}
		cond.Status, cond.Reason = metav1.ConditionFalse, crewletaiv1alpha1.ReasonBackupStale
		cond.Message = fmt.Sprintf("The newest backup shipped was taken at %s, %s ago, longer ago than %s allows.%s",
			taken, age.Round(time.Second), limit, failure)
		return cond, 0
	}
	if age := now.Sub(c.CreationTimestamp.Time); age <= maxAge {
		cond.Status, cond.Reason = metav1.ConditionUnknown, crewletaiv1alpha1.ReasonBackupNotYetShipped
		cond.Message = fmt.Sprintf("No backup has been shipped yet, and the Company is younger than %s.%s", limit, failure)
		return cond, maxAge - age + time.Second
	}
	cond.Status, cond.Reason = metav1.ConditionFalse, crewletaiv1alpha1.ReasonBackupNeverShipped
	cond.Message = fmt.Sprintf("No backup has been shipped, and the Company is older than %s.%s", limit, failure)
	return cond, 0
}

// clearBackups deletes what the Company's backups left once its class takes
// none: the shipper Jobs, the ServiceAccount and the NetworkPolicy.
func (r *CompanyReconciler) clearBackups(ctx context.Context, c *crewletaiv1alpha1.Company) error {
	if err := r.deleteBackupJobs(ctx, c); err != nil {
		return err
	}
	if err := r.deleteControlled(ctx, c, serviceAccountGVK, backupServiceAccountName(c)); err != nil {
		return err
	}
	return r.deleteControlled(ctx, c, networkPolicyGVK, backupPolicyName(c))
}

// deleteBackupJobs deletes the Company's shipper Jobs, with their pods, so
// none holds the data volume.
func (r *CompanyReconciler) deleteBackupJobs(ctx context.Context, c *crewletaiv1alpha1.Company) error {
	jobs := &metav1.PartialObjectMetadataList{}
	jobs.SetGroupVersionKind(batchv1.SchemeGroupVersion.WithKind("JobList"))
	if err := r.List(ctx, jobs, client.InNamespace(engineNamespace(c)), client.MatchingLabels(selectorFor(c, componentBackup))); err != nil {
		return fmt.Errorf("listing the backup Jobs of Company %s/%s: %w", c.Namespace, c.Name, err)
	}
	for i := range jobs.Items {
		if err := r.deleteIfControlled(ctx, c, &jobs.Items[i], client.PropagationPolicy(metav1.DeletePropagationBackground)); err != nil {
			return err
		}
	}
	return nil
}

// backups is the reconciler's record of the backups engines are taking.
func (r *CompanyReconciler) backups() *backupCalls {
	r.backupsOnce.Do(func() {
		if r.backupCalls == nil {
			r.backupCalls = newBackupCalls()
		}
	})
	return r.backupCalls
}
