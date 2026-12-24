package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
)

// operateAt resolves every Company's operate routes to one engine double.
type operateAt struct{ url string }

func (o *operateAt) Engine(context.Context, *crewletaiv1alpha1.Company, *crewletaiv1alpha1.EngineClass) (*engine.Client, error) {
	return nil, fmt.Errorf("the backup specs reach no admin route")
}

func (o *operateAt) Operate(context.Context, *crewletaiv1alpha1.Company, *crewletaiv1alpha1.EngineClass) (*engine.Client, error) {
	return engine.New(o.url, "operate-credential"), nil
}

// backupEngine answers POST /operate/v1/backup as it is told to, and counts
// the backups it was asked for; its capabilities announce operate.backup
// unless noBackup.
type backupEngine struct {
	mu       sync.Mutex
	asked    int
	status   int
	body     string
	noBackup bool
}

func (b *backupEngine) answer(status int, body string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.status, b.body = status, body
}

// withoutBackups has the engine's capabilities announce no operate.backup.
func (b *backupEngine) withoutBackups() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.noBackup = true
}

func (b *backupEngine) backups() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.asked
}

func (b *backupEngine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if r.Method == http.MethodGet && r.URL.Path == "/operate/capabilities" {
		features := []string{engine.FeatureUsageTotals}
		if !b.noBackup {
			features = append(features, engine.FeatureBackup)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"schema": 1, "version": "v0.9.0", "operate": []string{"v1"}, "features": features})
		return
	}
	if r.Method != http.MethodPost || r.URL.Path != "/operate/v1/backup" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	b.asked++
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(b.status)
	_, _ = io.WriteString(w, b.body)
}

var _ = Describe("Company scheduled backups", func() {
	const (
		shipperImage = "registry.example.com/shipper@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		dataNode     = "node-a"
	)
	var (
		namespace string
		fake      *backupEngine
		r         *CompanyReconciler
		clock     time.Time
	)

	BeforeEach(func() {
		ns := &corev1.Namespace{GenerateName: "backups-"}
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
		namespace = ns.Name
		fake = &backupEngine{status: http.StatusInternalServerError, body: `{"error":"backup_failed"}`}
		server := httptest.NewServer(fake)
		DeferCleanup(server.Close)
		r = newReconciler()
		r.Engines = &operateAt{url: server.URL}
		r.Clock = func() time.Time { return clock }
	})

	newClass := func(mutate ...func(*crewletaiv1alpha1.EngineClass)) *crewletaiv1alpha1.EngineClass {
		GinkgoHelper()
		class := &crewletaiv1alpha1.EngineClass{
			Name: namespace,
			Spec: crewletaiv1alpha1.EngineClassSpec{
				Engine: crewletaiv1alpha1.EngineSettings{Image: engineImageV020},
				Data: crewletaiv1alpha1.DataPodSettings{
					Storage: crewletaiv1alpha1.DataStorage{Size: new(resource.MustParse("16Gi"))},
				},
				Operate: crewletaiv1alpha1.OperateSettings{AllowedSources: []string{testOperateSource}},
				PodTemplate: crewletaiv1alpha1.EnginePodTemplate{Spec: crewletaiv1alpha1.EnginePodSpec{
					RuntimeClassName: "sandboxed",
					Tolerations:      []corev1.Toleration{{Key: "example.com/pool", Value: "engines", Effect: corev1.TaintEffectNoSchedule}},
					// Kept off the engine's node, the shipper could never mount its volume.
					Affinity: &corev1.Affinity{PodAntiAffinity: &corev1.PodAntiAffinity{
						RequiredDuringSchedulingIgnoredDuringExecution: []corev1.PodAffinityTerm{{
							TopologyKey:   corev1.LabelHostname,
							LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"example.com/spread": "engines"}},
						}},
					}},
				}},
				Backup: crewletaiv1alpha1.BackupSettings{
					IntervalSeconds: 3600,
					MaxAgeSeconds:   7200,
					Shipper: crewletaiv1alpha1.BackupShipper{
						Image:                     shipperImage,
						Env:                       []crewletaiv1alpha1.BackupShipperEnvVar{{Name: "BACKUP_BUCKET", Value: "backups"}},
						ServiceAccountAnnotations: map[string]string{"example.com/role": "shipper"},
						Egress: []networkingv1.NetworkPolicyEgressRule{{
							Ports: []networkingv1.NetworkPolicyPort{{Protocol: new(corev1.ProtocolTCP), Port: new(intstr.FromInt32(443))}},
						}},
					},
				},
			},
		}
		for _, m := range mutate {
			m(class)
		}
		Expect(k8sClient.Create(ctx, class)).To(Succeed())
		DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, class))).To(Succeed()) })
		return class
	}
	reconciled := func(company *crewletaiv1alpha1.Company) *crewletaiv1alpha1.Company {
		GinkgoHelper()
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(company)})
		Expect(err).NotTo(HaveOccurred())
		got := &crewletaiv1alpha1.Company{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(company), got)).To(Succeed())
		return got
	}
	current := func(company *crewletaiv1alpha1.Company) metav1.Condition {
		GinkgoHelper()
		c := meta.FindStatusCondition(company.Status.Conditions, crewletaiv1alpha1.ConditionBackupCurrent)
		Expect(c).NotTo(BeNil(), "the Company has no BackupCurrent condition")
		Expect(c.ObservedGeneration).To(Equal(company.Generation))
		return *c
	}
	get := func(obj client.Object, name string) {
		GinkgoHelper()
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, obj)).To(Succeed())
	}
	absent := func(obj client.Object, name string) {
		GinkgoHelper()
		err := k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, obj)
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "%T %s exists (err=%v)", obj, name, err)
	}
	backupJobs := func() []batchv1.Job {
		GinkgoHelper()
		jobs := &batchv1.JobList{}
		Expect(k8sClient.List(ctx, jobs, client.InNamespace(namespace),
			client.MatchingLabels{componentLabel: componentBackup})).To(Succeed())
		return jobs.Items
	}
	// dataPodOn stands in for the scheduler and the kubelet: the first data
	// pod, (re)made on node in phase.
	dataPodOn := func(node string, phase corev1.PodPhase) {
		GinkgoHelper()
		old := &corev1.Pod{}
		if err := k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: firstDataPod}, old); err == nil {
			Expect(k8sClient.Delete(ctx, old, client.GracePeriodSeconds(0))).To(Succeed())
			Eventually(func() bool {
				return apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(old), &corev1.Pod{}))
			}).Should(BeTrue())
		}
		sts := &appsv1.StatefulSet{}
		get(sts, dataName)
		pod := &corev1.Pod{
			Namespace: namespace, Name: firstDataPod, Labels: sts.Spec.Template.Labels,
			Spec: corev1.PodSpec{NodeName: node, Containers: []corev1.Container{{Name: engineContainer, Image: engineImageV020}}},
		}
		Expect(k8sClient.Create(ctx, pod)).To(Succeed())
		pod.Status.Phase = phase
		Expect(k8sClient.Status().Update(ctx, pod)).To(Succeed())
	}
	// rollOut and dataPodOn stand in for the StatefulSet controller, the
	// scheduler and the kubelet: every replica ready, the first on dataNode.
	rollOut := func() {
		GinkgoHelper()
		sts := &appsv1.StatefulSet{}
		get(sts, dataName)
		n := *sts.Spec.Replicas
		sts.Status = appsv1.StatefulSetStatus{
			ObservedGeneration: sts.Generation, Replicas: n, ReadyReplicas: n, AvailableReplicas: n,
			UpdatedReplicas: n, CurrentReplicas: n,
			CurrentRevision: fmt.Sprintf("nimbus-data-%d", sts.Generation), UpdateRevision: fmt.Sprintf("nimbus-data-%d", sts.Generation),
		}
		Expect(k8sClient.Status().Update(ctx, sts)).To(Succeed())
		dataPodOn(dataNode, corev1.PodRunning)
	}
	callEnded := func(company *crewletaiv1alpha1.Company) {
		GinkgoHelper()
		Eventually(func() bool {
			call, ok := r.backups().outcome(company)
			return ok && call.ended
		}).Should(BeTrue(), "the engine's answer never reached the operator")
	}
	// exited stands in for the kubelet: a pod of job whose shipper exited with code.
	exited := func(job *batchv1.Job, code int32, message string) {
		GinkgoHelper()
		pod := &corev1.Pod{
			Namespace: namespace, Name: job.Name + "-x", Labels: map[string]string{batchv1.JobNameLabel: job.Name},
			Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: backupContainer, Image: shipperImage}}},
		}
		Expect(k8sClient.Create(ctx, pod)).To(Succeed())
		pod.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: backupContainer, Image: shipperImage,
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: code, Message: message}}}}
		Expect(k8sClient.Status().Update(ctx, pod)).To(Succeed())
	}
	// dueFirst moves the clock past the Company's first instant
	// (backupFirstDue), as a requeue lands: a moment after it.
	dueFirst := func(company *crewletaiv1alpha1.Company) {
		clock = clock.Add(backupFirstDue(company.UID, time.Hour, clock) + 1500*time.Millisecond)
	}
	// shipped has the engine answer the next backup as taken at taken, and
	// returns that taken_at as the engine wrote it: to the nanosecond, with a
	// trailing zero a reformatted time would drop.
	shipped := func(taken time.Time) string {
		text := taken.UTC().Truncate(time.Second).Add(123_456_700).Format("2006-01-02T15:04:05.000000000Z07:00")
		fake.answer(http.StatusOK, fmt.Sprintf(`{"taken_at":%q,"finished_at":%q,"node_id":"node-0"}`,
			text, taken.Add(5*time.Second).Format(time.RFC3339Nano)))
		return text
	}
	// second is a taken_at as status keeps it, to the second.
	second := func(takenAt string) time.Time {
		GinkgoHelper()
		t, err := time.Parse(time.RFC3339Nano, takenAt)
		Expect(err).NotTo(HaveOccurred())
		return t.Truncate(time.Second)
	}
	newCompany := func(class *crewletaiv1alpha1.EngineClass) *crewletaiv1alpha1.Company {
		GinkgoHelper()
		company := &crewletaiv1alpha1.Company{
			Namespace: namespace, Name: companyName,
			Spec: crewletaiv1alpha1.CompanySpec{CompanyName: companyDisplayName, EngineClassName: class.Name},
		}
		Expect(k8sClient.Create(ctx, company)).To(Succeed())
		clock = company.CreationTimestamp.Add(time.Minute)
		return reconciled(company)
	}
	// takenAndHandedOn has the engine take a backup at the Company's first
	// instant and returns its taken_at and shipper Job.
	takenAndHandedOn := func(company *crewletaiv1alpha1.Company) (*crewletaiv1alpha1.Company, string, batchv1.Job) {
		GinkgoHelper()
		rollOut()
		dueFirst(company)
		taken := shipped(clock.Add(2 * time.Second))
		company = reconciled(company)
		callEnded(company)
		company = reconciled(company)
		jobs := backupJobs()
		Expect(jobs).To(HaveLen(1))
		return company, taken, jobs[0]
	}
	finish := func(job *batchv1.Job, ok bool, at time.Time) {
		GinkgoHelper()
		t := metav1.NewTime(at)
		if ok {
			job.Status = batchv1.JobStatus{StartTime: &t, CompletionTime: &t, Succeeded: 1, Conditions: []batchv1.JobCondition{
				{Type: batchv1.JobSuccessCriteriaMet, Status: corev1.ConditionTrue, LastTransitionTime: t},
				{Type: batchv1.JobComplete, Status: corev1.ConditionTrue, LastTransitionTime: t},
			}}
		} else {
			job.Status = batchv1.JobStatus{StartTime: &t, Failed: 2, Conditions: []batchv1.JobCondition{
				{Type: batchv1.JobFailureTarget, Status: corev1.ConditionTrue, Reason: batchv1.JobReasonBackoffLimitExceeded, LastTransitionTime: t},
				{Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Reason: batchv1.JobReasonBackoffLimitExceeded, LastTransitionTime: t},
			}}
		}
		Expect(k8sClient.Status().Update(ctx, job)).To(Succeed())
	}

	It("takes a backup on schedule, ships it from the engine's node, and reports its age", func() {
		class := newClass()
		company := &crewletaiv1alpha1.Company{
			Namespace: namespace, Name: companyName,
			Spec: crewletaiv1alpha1.CompanySpec{CompanyName: companyDisplayName, EngineClassName: class.Name},
		}
		Expect(k8sClient.Create(ctx, company)).To(Succeed())
		clock = company.CreationTimestamp.Add(time.Minute)
		company = reconciled(company)

		By("giving the shipper an identity and a network of its own before any backup")
		account := &corev1.ServiceAccount{}
		get(account, backupServiceAccountName(company))
		Expect(account.Annotations).To(HaveKeyWithValue("example.com/role", "shipper"))
		Expect(*account.AutomountServiceAccountToken).To(BeFalse())
		policy := &networkingv1.NetworkPolicy{}
		get(policy, backupPolicyName(company))
		Expect(policy.Spec.PodSelector.MatchLabels).To(Equal(selectorFor(company, componentBackup)))
		Expect(policy.Spec.PolicyTypes).To(ConsistOf(networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress))
		Expect(policy.Spec.Ingress).To(BeEmpty())
		Expect(egressRules(policy)).To(Equal([]string{"ports TCP/443"}))

		By("asking for no backup until the engine runs")
		Expect(fake.backups()).To(BeZero())
		Expect(current(company).Status).To(Equal(metav1.ConditionUnknown))
		Expect(current(company).Reason).To(Equal(crewletaiv1alpha1.ReasonBackupNotYetShipped))

		By("asking for none before the Company's own instant of the interval, which it records once")
		wait := backupFirstDue(company.UID, time.Hour, clock)
		Expect(company.Status.Backup.FirstDueTime).NotTo(BeNil())
		Expect(company.Status.Backup.FirstDueTime.Time).To(BeTemporally("==", clock.Add(wait).Truncate(time.Second)))
		rollOut()
		if wait > time.Second {
			company = reconciled(company)
			Expect(fake.backups()).To(BeZero())
			Expect(company.Status.Backup.LastAttemptTime).To(BeNil())
		}

		By("asking the engine for one on the first look past that instant, and shipping it from the first data pod's node")
		dueFirst(company)
		taken := shipped(clock.Add(2 * time.Second))
		company = reconciled(company)
		Expect(company.Status.Backup.LastAttemptTime).NotTo(BeNil(), "a look past the first instant asked for no backup")
		Expect(company.Status.Backup.LastAttemptTime.Time).To(BeTemporally("==", clock.Truncate(time.Second)))
		callEnded(company)
		company = reconciled(company)
		Expect(fake.backups()).To(Equal(1))
		Expect(company.Status.Backup.LastTakenAt).To(Equal(taken))
		jobs := backupJobs()
		Expect(jobs).To(HaveLen(1))
		job := &jobs[0]
		Expect(job.Name).To(Equal(backupJobName(company, clock)))
		Expect(backupJobNode(job)).To(Equal(dataNode))
		Expect(job.Spec.PodFailurePolicy.Rules).To(ContainElement(batchv1.PodFailurePolicyRule{
			Action: batchv1.PodFailurePolicyActionFailJob,
			OnExitCodes: &batchv1.PodFailurePolicyOnExitCodesRequirement{
				ContainerName: new(backupContainer), Operator: batchv1.PodFailurePolicyOnExitCodesOpIn, Values: []int32{backupExitAbsent},
			},
		}), "a backup that is not on the volume is not there for a second pod either")
		Expect(company.Status.Backup.Job).To(Equal(job.Name))
		Expect(job.Annotations).To(HaveKeyWithValue(backupTakenAtAnnotation, taken))
		pod := job.Spec.Template.Spec
		Expect(pod.ServiceAccountName).To(Equal(backupServiceAccountName(company)))
		Expect(*pod.AutomountServiceAccountToken).To(BeFalse())
		Expect(pod.Affinity.PodAntiAffinity).To(BeNil(), "the class's affinity could keep the shipper off the engine's node")
		Expect(pod.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms).To(Equal([]corev1.NodeSelectorTerm{{
			MatchFields: []corev1.NodeSelectorRequirement{{Key: "metadata.name", Operator: corev1.NodeSelectorOpIn, Values: []string{dataNode}}},
		}}))
		Expect(pod.RuntimeClassName).To(HaveValue(Equal(class.Spec.PodTemplate.Spec.RuntimeClassName)))
		Expect(pod.Tolerations).To(Equal(class.Spec.PodTemplate.Spec.Tolerations))
		Expect(*pod.SecurityContext.RunAsUser).To(Equal(engineUID), "the engine's user owns what the engine wrote")
		Expect(*pod.SecurityContext.FSGroup).To(Equal(engineUID))
		Expect(pod.Volumes).To(HaveLen(1))
		Expect(pod.Volumes[0].PersistentVolumeClaim.ClaimName).To(Equal(dataClaimName))
		Expect(pod.Containers).To(HaveLen(1))
		shipper := pod.Containers[0]
		Expect(shipper.Image).To(Equal(shipperImage))
		Expect(shipper.VolumeMounts).To(Equal([]corev1.VolumeMount{{
			Name: dataVolume, MountPath: backupMountPath, SubPath: "operate-backups",
		}}), "the shipper sees the backups and nothing else of the data volume")
		Expect(*shipper.SecurityContext.ReadOnlyRootFilesystem).To(BeTrue())
		Expect(shipper.SecurityContext.Capabilities.Drop).To(ConsistOf(corev1.Capability("ALL")))
		Expect(shipper.Env).To(ConsistOf(
			corev1.EnvVar{Name: backupDirEnv, Value: backupMountPath},
			corev1.EnvVar{Name: backupCompanyEnv, Value: companyName},
			corev1.EnvVar{Name: backupNamespaceEnv, ValueFrom: &corev1.EnvVarSource{
				FieldRef: &corev1.ObjectFieldSelector{APIVersion: "v1", FieldPath: "metadata.namespace"}}},
			corev1.EnvVar{Name: backupTakenAtEnv, Value: taken},
			corev1.EnvVar{Name: "BACKUP_BUCKET", Value: "backups"},
		))
		Expect(*job.Spec.ActiveDeadlineSeconds).To(Equal(int64(backupDeadlineSeconds)))

		By("asking for no other while the shipper runs")
		company = reconciled(company)
		Expect(fake.backups()).To(Equal(1))

		By("reporting the backup current once the shipper shipped it")
		finish(job, true, clock.Add(time.Minute))
		company = reconciled(company)
		Expect(company.Status.Backup.LastSuccessfulTime.Time).To(BeTemporally("==", second(taken)))
		Expect(current(company).Status).To(Equal(metav1.ConditionTrue))
		Expect(current(company).Reason).To(Equal(crewletaiv1alpha1.ReasonBackupCurrent))

		By("draining a full backup directory when the engine has no room for the next")
		clock = clock.Add(time.Hour + time.Minute)
		fake.answer(http.StatusConflict, `{"error":"backup_limit","hint":"move a backup out of operate.backup_dir"}`)
		company = reconciled(company)
		callEnded(company)
		company = reconciled(company)
		Expect(fake.backups()).To(Equal(2))
		Expect(company.Status.Backup.LastFailure).To(ContainSubstring("holds as many backups not yet shipped"))
		jobs = backupJobs()
		Expect(jobs).To(HaveLen(2))
		drain := &jobs[0]
		if drain.Name == job.Name {
			drain = &jobs[1]
		}
		Expect(drain.Annotations).NotTo(HaveKey(backupTakenAtAnnotation), "a drain was started for no backup of its own")
		Expect(drain.Spec.Template.Spec.Containers[0].Env).NotTo(ContainElement(HaveField("Name", backupTakenAtEnv)))
		Expect(current(company).Status).To(Equal(metav1.ConditionTrue), "the shipped backup is still young enough")

		By("reporting what a failed shipper said, and deleting the Jobs whose outcome status holds but the newest")
		failedAt := clock.Add(2 * time.Minute)
		finish(drain, false, failedAt)
		exited(drain, 1, "upload refused: AccessDenied")
		company = reconciled(company)
		Expect(company.Status.Backup.LastFailure).To(ContainSubstring("upload refused: AccessDenied"))
		Expect(company.Status.Backup.LastFailureTime.Time).To(BeTemporally("==", failedAt.Truncate(time.Second)))
		Expect(current(company).Message).To(ContainSubstring("upload refused: AccessDenied"))
		company = reconciled(company)
		absent(&batchv1.Job{}, job.Name)
		get(&batchv1.Job{}, drain.Name)

		By("turning stale once the newest shipped backup is older than the class allows")
		clock = second(taken).Add(2*time.Hour + 2*time.Second)
		company = reconciled(company)
		Expect(current(company).Status).To(Equal(metav1.ConditionFalse))
		Expect(current(company).Reason).To(Equal(crewletaiv1alpha1.ReasonBackupStale))

		By("clearing what the backups left once the class takes none")
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(class), class)).To(Succeed())
		settings := class.Spec.Backup
		class.Spec.Backup = crewletaiv1alpha1.BackupSettings{}
		Expect(k8sClient.Update(ctx, class)).To(Succeed())
		callEnded(company)
		company = reconciled(company)
		Expect(meta.FindStatusCondition(company.Status.Conditions, crewletaiv1alpha1.ConditionBackupCurrent)).To(BeNil())
		Expect(company.Status.Backup.FirstDueTime).To(BeNil(), "a class that takes backups again would find every Company due at once")
		Expect(company.Status.Backup.LastAttemptTime).To(BeNil(), "a class that takes backups again would find every Company due at once")
		absent(&corev1.ServiceAccount{}, backupServiceAccountName(company))
		absent(&networkingv1.NetworkPolicy{}, backupPolicyName(company))
		Expect(backupJobs()).To(BeEmpty())

		By("spreading the Companies over the interval again once the class takes backups again")
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(class), class)).To(Succeed())
		class.Spec.Backup = settings
		Expect(k8sClient.Update(ctx, class)).To(Succeed())
		company = reconciled(company)
		wait = backupFirstDue(company.UID, time.Hour, clock)
		Expect(company.Status.Backup.FirstDueTime).NotTo(BeNil(), "the Company is due at once rather than at its instant")
		Expect(company.Status.Backup.FirstDueTime.Time).To(BeTemporally("==", clock.Add(wait).Truncate(time.Second)))
	})

	It("ships a backup again after its shipper failed, and asks for a new one only once it is shipped", func() {
		company, taken, first := takenAndHandedOn(newCompany(newClass()))
		Expect(fake.backups()).To(Equal(1))

		By("recording the failed shipper")
		finish(&first, false, clock.Add(time.Minute))
		exited(&first, 1, "upload refused: SlowDown")
		company = reconciled(company)
		Expect(company.Status.Backup.LastFailure).To(ContainSubstring("SlowDown"))

		By("running a new shipper for the same backup when the retry is due, without asking the engine for another")
		clock = clock.Add(backupRetryFloor)
		company = reconciled(company)
		Expect(fake.backups()).To(Equal(1), "a failed shipment took a new full backup")
		Expect(company.Status.Backup.LastAttemptTime.Time).To(BeTemporally("==", clock.Truncate(time.Second)))
		var again batchv1.Job
		for _, j := range backupJobs() {
			if j.Name != first.Name {
				again = j
			}
		}
		Expect(again.Name).To(Equal(backupJobName(company, clock)))
		Expect(again.Annotations).To(HaveKeyWithValue(backupTakenAtAnnotation, taken),
			"the new shipper names the backup otherwise than the engine did, so it matches no manifest")
		Expect(again.Spec.Template.Spec.Containers[0].Env).To(ContainElement(corev1.EnvVar{Name: backupTakenAtEnv, Value: taken}))

		By("recording that backup shipped once the new shipper ships it, and the failure as past")
		finish(&again, true, clock.Add(time.Minute))
		company = reconciled(company)
		Expect(company.Status.Backup.LastSuccessfulTime.Time).To(BeTemporally("==", second(taken)))
		Expect(current(company).Status).To(Equal(metav1.ConditionTrue))
		Expect(current(company).Message).NotTo(ContainSubstring("failed"))

		By("asking the engine for a new backup an interval later")
		clock = clock.Add(time.Hour)
		shipped(clock.Add(time.Second))
		company = reconciled(company)
		Expect(company.Status.Backup.LastAttemptTime.Time).To(BeTemporally("==", clock.Truncate(time.Second)))
		callEnded(company)
		Expect(fake.backups()).To(Equal(2))
	})

	It("asks the engine for a new backup once a shipper finds the last one gone from the volume", func() {
		company, taken, first := takenAndHandedOn(newCompany(newClass()))
		finish(&first, false, clock.Add(time.Minute))
		exited(&first, 1, "upload refused")
		company = reconciled(company)

		By("shipping it again, and hearing that it is not on the volume")
		clock = clock.Add(backupRetryFloor)
		company = reconciled(company)
		Expect(fake.backups()).To(Equal(1))
		var again batchv1.Job
		for _, j := range backupJobs() {
			if j.Name != first.Name {
				again = j
			}
		}
		Expect(again.Name).NotTo(BeEmpty())
		finish(&again, false, clock.Add(time.Minute))
		exited(&again, backupExitAbsent, "")
		company = reconciled(company)
		Expect(company.Status.Backup.LastFailure).To(ContainSubstring(
			fmt.Sprintf("found no backup taken at %s on the data volume", taken)))

		By("asking for a new one when the retry is due")
		clock = clock.Add(backupRetryFloor)
		shipped(clock.Add(time.Second))
		company = reconciled(company)
		callEnded(company)
		Expect(fake.backups()).To(Equal(2))
	})

	It("stops a shipper that keeps a moved or pending data pod from its volume", func() {
		company, _, job := takenAndHandedOn(newCompany(newClass()))

		By("leaving it be while the data pod runs beside it")
		company = reconciled(company)
		get(&batchv1.Job{}, job.Name)

		By("stopping it once the data pod is made again on another node")
		dataPodOn("node-b", corev1.PodPending)
		company = reconciled(company)
		stopped := &batchv1.Job{}
		err := k8sClient.Get(ctx, client.ObjectKeyFromObject(&job), stopped)
		Expect(apierrors.IsNotFound(err) || !stopped.DeletionTimestamp.IsZero()).To(BeTrue(), "the shipper still holds the volume (err=%v)", err)
		Expect(company.Status.Backup.LastFailure).To(ContainSubstring(fmt.Sprintf("The shipper Job %s was stopped: the data pod %s is pending", job.Name, firstDataPod)))
		Expect(company.Status.Backup.LastFailureTime.Time).To(BeTemporally("==", clock.Truncate(time.Second)))
	})

	It("reports an engine that takes no backup through its operate routes, and asks it for none", func() {
		fake.withoutBackups()
		company := newCompany(newClass())
		rollOut()
		dueFirst(company)
		company = reconciled(company)
		Expect(fake.backups()).To(BeZero())
		Expect(company.Status.Backup.LastFailure).To(Equal(backupUnsupportedMessage))
		Expect(current(company).Status).To(Equal(metav1.ConditionFalse))
		Expect(current(company).Reason).To(Equal(crewletaiv1alpha1.ReasonBackupUnsupported))
		Expect(backupJobs()).To(BeEmpty())
	})
})
