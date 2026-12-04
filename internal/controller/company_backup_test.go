package controller

import (
	"context"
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
// the backups it was asked for.
type backupEngine struct {
	mu     sync.Mutex
	asked  int
	status int
	body   string
}

func (b *backupEngine) answer(status int, body string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.status, b.body = status, body
}

func (b *backupEngine) backups() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.asked
}

func (b *backupEngine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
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
				Operate: crewletaiv1alpha1.OperateSettings{AllowedSources: []string{"10.244.0.0/16"}},
				PodTemplate: crewletaiv1alpha1.EnginePodTemplate{Spec: crewletaiv1alpha1.EnginePodSpec{
					RuntimeClassName: "gvisor",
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
	// rollOut and runDataPod stand in for the StatefulSet controller, the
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
		pod := &corev1.Pod{
			Namespace: namespace, Name: firstDataPod, Labels: sts.Spec.Template.Labels,
			Spec: corev1.PodSpec{NodeName: dataNode, Containers: []corev1.Container{{Name: "engine", Image: engineImageV020}}},
		}
		Expect(k8sClient.Create(ctx, pod)).To(Succeed())
	}
	callEnded := func(company *crewletaiv1alpha1.Company) {
		GinkgoHelper()
		Eventually(func() bool {
			call, ok := r.backups().outcome(company)
			return ok && call.ended
		}).Should(BeTrue(), "the engine's answer never reached the operator")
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

		By("asking the engine for one once it runs, and shipping it from the first data pod's node")
		rollOut()
		taken := clock.Add(2 * time.Second).UTC().Truncate(time.Second)
		fake.answer(http.StatusOK, fmt.Sprintf(`{"taken_at":%q,"finished_at":%q,"node_id":"node-0"}`,
			taken.Format(time.RFC3339Nano), taken.Add(5*time.Second).Format(time.RFC3339Nano)))
		company = reconciled(company)
		Expect(company.Status.Backup.LastAttemptTime.Time).To(BeTemporally("==", clock.Truncate(time.Second)))
		callEnded(company)
		company = reconciled(company)
		Expect(fake.backups()).To(Equal(1))
		Expect(company.Status.Backup.LastTakenTime.Time).To(BeTemporally("==", taken))
		jobs := backupJobs()
		Expect(jobs).To(HaveLen(1))
		job := &jobs[0]
		Expect(job.Name).To(Equal(backupJobName(company, taken)))
		Expect(company.Status.Backup.Job).To(Equal(job.Name))
		Expect(job.Annotations).To(HaveKeyWithValue(backupTakenAtAnnotation, taken.Format(time.RFC3339Nano)))
		pod := job.Spec.Template.Spec
		Expect(pod.ServiceAccountName).To(Equal(backupServiceAccountName(company)))
		Expect(*pod.AutomountServiceAccountToken).To(BeFalse())
		Expect(pod.Affinity.PodAntiAffinity).To(BeNil(), "the class's affinity could keep the shipper off the engine's node")
		Expect(pod.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms).To(Equal([]corev1.NodeSelectorTerm{{
			MatchFields: []corev1.NodeSelectorRequirement{{Key: "metadata.name", Operator: corev1.NodeSelectorOpIn, Values: []string{dataNode}}},
		}}))
		Expect(pod.RuntimeClassName).To(HaveValue(Equal("gvisor")))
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
			corev1.EnvVar{Name: "BACKUP_BUCKET", Value: "backups"},
		))
		Expect(*job.Spec.ActiveDeadlineSeconds).To(Equal(int64(backupDeadlineSeconds)))

		By("asking for no other while the shipper runs")
		company = reconciled(company)
		Expect(fake.backups()).To(Equal(1))

		By("reporting the backup current once the shipper shipped it")
		finish(job, true, clock.Add(time.Minute))
		company = reconciled(company)
		Expect(company.Status.Backup.LastSuccessfulTime.Time).To(BeTemporally("==", taken))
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
		Expect(current(company).Status).To(Equal(metav1.ConditionTrue), "the shipped backup is still young enough")

		By("reporting what a failed shipper said, and deleting the Jobs whose outcome status holds but the newest")
		failedAt := clock.Add(2 * time.Minute)
		finish(drain, false, failedAt)
		said := &corev1.Pod{
			Namespace: namespace, Name: drain.Name + "-x", Labels: map[string]string{batchv1.JobNameLabel: drain.Name},
			Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: backupContainer, Image: shipperImage}}},
		}
		Expect(k8sClient.Create(ctx, said)).To(Succeed())
		said.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: backupContainer, Image: shipperImage,
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 1, Message: "upload refused: AccessDenied"}}}}
		Expect(k8sClient.Status().Update(ctx, said)).To(Succeed())
		company = reconciled(company)
		Expect(company.Status.Backup.LastFailure).To(ContainSubstring("upload refused: AccessDenied"))
		Expect(company.Status.Backup.LastFailureTime.Time).To(BeTemporally("==", failedAt.Truncate(time.Second)))
		Expect(current(company).Message).To(ContainSubstring("upload refused: AccessDenied"))
		company = reconciled(company)
		absent(&batchv1.Job{}, job.Name)
		get(&batchv1.Job{}, drain.Name)

		By("turning stale once the newest shipped backup is older than the class allows")
		clock = taken.Add(2*time.Hour + time.Second)
		company = reconciled(company)
		Expect(current(company).Status).To(Equal(metav1.ConditionFalse))
		Expect(current(company).Reason).To(Equal(crewletaiv1alpha1.ReasonBackupStale))

		By("clearing what the backups left once the class takes none")
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(class), class)).To(Succeed())
		class.Spec.Backup = crewletaiv1alpha1.BackupSettings{}
		Expect(k8sClient.Update(ctx, class)).To(Succeed())
		callEnded(company)
		company = reconciled(company)
		Expect(meta.FindStatusCondition(company.Status.Conditions, crewletaiv1alpha1.ConditionBackupCurrent)).To(BeNil())
		absent(&corev1.ServiceAccount{}, backupServiceAccountName(company))
		absent(&networkingv1.NetworkPolicy{}, backupPolicyName(company))
		Expect(backupJobs()).To(BeEmpty())
	})
})
