package controller

import (
	"fmt"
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
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
	"github.com/crewlet/crewlet-operator/internal/vault/vaulttest"
)

var _ = Describe("Company keyring moved into Vault", func() {
	var (
		namespace string
		fake      *vaulttest.Vault
		class     *crewletaiv1alpha1.EngineClass
		company   *crewletaiv1alpha1.Company
	)
	get := func(obj client.Object, name string) {
		GinkgoHelper()
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, obj)).To(Succeed())
	}
	absent := func(obj client.Object, name string) {
		GinkgoHelper()
		err := k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, obj)
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "%T %s is still there", obj, name)
	}
	// reconciled runs a reconciler of its own, as an operator started again
	// would: the move rests on what the cluster holds, not on its memory.
	reconciled := func() (reconcile.Result, *crewletaiv1alpha1.Company) {
		GinkgoHelper()
		r := newReconciler()
		r.VaultTokenFile = fake.TokenFile
		result, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(company)})
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(company), company)).To(Succeed())
		return result, company
	}
	condition := func(t string) *metav1.Condition {
		GinkgoHelper()
		cond := meta.FindStatusCondition(company.Status.Conditions, t)
		Expect(cond).NotTo(BeNil(), "no %s condition", t)
		return cond
	}
	keyring := func() *corev1.Secret {
		GinkgoHelper()
		s := &corev1.Secret{}
		get(s, keyringName)
		return s
	}
	bootstrap := func() *corev1.Secret {
		GinkgoHelper()
		s := &corev1.Secret{}
		get(s, bootstrapName)
		return s
	}
	statefulSet := func() *appsv1.StatefulSet {
		GinkgoHelper()
		sts := &appsv1.StatefulSet{}
		get(sts, dataName)
		return sts
	}
	// rollOut stands in for the StatefulSet controller and the kubelet:
	// every replica of the current template ready.
	rollOut := func() {
		GinkgoHelper()
		sts := statefulSet()
		n := *sts.Spec.Replicas
		revision := fmt.Sprintf("nimbus-data-%d", sts.Generation)
		sts.Status = appsv1.StatefulSetStatus{
			ObservedGeneration: sts.Generation, Replicas: n, ReadyReplicas: n, AvailableReplicas: n,
			UpdatedReplicas: n, CurrentReplicas: n, CurrentRevision: revision, UpdateRevision: revision,
		}
		Expect(k8sClient.Status().Update(ctx, sts)).To(Succeed())
	}
	checkJob := func() *batchv1.Job {
		GinkgoHelper()
		jobs := &batchv1.JobList{}
		Expect(k8sClient.List(ctx, jobs, client.InNamespace(namespace),
			client.MatchingLabels(selectorFor(company, componentKeyringCheck)))).To(Succeed())
		Expect(jobs.Items).To(HaveLen(1), "want one keyring check Job")
		return &jobs.Items[0]
	}
	finish := func(job *batchv1.Job, status batchv1.JobStatus) {
		GinkgoHelper()
		job.Status = status
		Expect(k8sClient.Status().Update(ctx, job)).To(Succeed())
	}
	passed := func(job *batchv1.Job) {
		GinkgoHelper()
		now := metav1.Now()
		finish(job, batchv1.JobStatus{StartTime: &now, CompletionTime: &now, Succeeded: 1, Conditions: []batchv1.JobCondition{
			{Type: batchv1.JobSuccessCriteriaMet, Status: corev1.ConditionTrue, LastTransitionTime: now},
			{Type: batchv1.JobComplete, Status: corev1.ConditionTrue, LastTransitionTime: now},
		}})
	}
	// failed ends job's pod with exit code, saying said, and fails the Job
	// for reason, as the Job controller would.
	failed := func(job *batchv1.Job, code int32, said, reason string) {
		GinkgoHelper()
		pod := &corev1.Pod{
			Namespace: namespace, Name: job.Name + "-pod", Labels: map[string]string{batchv1.JobNameLabel: job.Name},
			Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: keyringCheckContainer, Image: engineImageV020}}},
		}
		Expect(k8sClient.Create(ctx, pod)).To(Succeed())
		pod.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: keyringCheckContainer, Image: engineImageV020,
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: code, Message: said}}}}
		Expect(k8sClient.Status().Update(ctx, pod)).To(Succeed())
		now := metav1.Now()
		finish(job, batchv1.JobStatus{StartTime: &now, Failed: 1, Conditions: []batchv1.JobCondition{
			{Type: batchv1.JobFailureTarget, Status: corev1.ConditionTrue, Reason: reason, LastTransitionTime: now},
			{Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Reason: reason, LastTransitionTime: now},
		}})
	}
	noDecrypt := func() {
		GinkgoHelper()
		_, _, requests := fake.Calls()
		for _, req := range requests {
			Expect(req).NotTo(ContainSubstring("decrypt"), "the operator asked Vault to decrypt")
		}
	}

	// A company running on a keyring in the clear, whose class then keeps
	// keyrings in Vault and moves those in the clear.
	BeforeEach(func() {
		ns := &corev1.Namespace{GenerateName: "keyring-move-"}
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
		namespace = ns.Name
		fake = vaulttest.New(GinkgoT(), "cell-a", namespace+"."+companyName+"-operator", namespace+"."+companyName)
		class = &crewletaiv1alpha1.EngineClass{
			Name: namespace,
			Spec: crewletaiv1alpha1.EngineClassSpec{
				Engine:    crewletaiv1alpha1.EngineSettings{Image: engineImageV020},
				Data:      crewletaiv1alpha1.DataPodSettings{Storage: crewletaiv1alpha1.DataStorage{Size: new(resource.MustParse("16Gi"))}},
				Retention: crewletaiv1alpha1.RetentionSettings{BackupOwner: "platform-team"},
			},
		}
		Expect(k8sClient.Create(ctx, class)).To(Succeed())
		DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, class))).To(Succeed()) })
		company = &crewletaiv1alpha1.Company{
			Namespace: namespace, Name: companyName,
			Spec: crewletaiv1alpha1.CompanySpec{CompanyName: companyDisplayName, EngineClassName: class.Name},
		}
		Expect(k8sClient.Create(ctx, company)).To(Succeed())
		reconciled()
		rollOut()
		Expect(heldInTheClear(keyring())).To(BeTrue())

		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(class), class)).To(Succeed())
		class.Spec.Keyring = crewletaiv1alpha1.KeyringSettings{
			Source: crewletaiv1alpha1.KeyringSourceVault,
			Vault: crewletaiv1alpha1.VaultKeyring{
				Address: fake.URL, CABundle: fake.CABundle, AuthMount: fake.Mount,
				EngineRole: engineRoleTemplate, OperatorRole: operatorRoleTemplate,
				TransitKey: transitKeyTemplate, PlaintextKeyrings: crewletaiv1alpha1.PlaintextKeyringsMigrate,
			},
		}
		Expect(k8sClient.Update(ctx, class)).To(Succeed())
	})

	It("moves the keyring one step at a time, resuming after each, and drops the keys only once the pods run on the wrapped copy", func() {
		clear := keyring()
		plainBootstrap := bootstrap()
		hash := statefulSet().Spec.Template.Annotations[BootstrapHashAnnotation]

		By("wrapping each key into the copy, and holding the pods while a Job proves it")
		_, company = reconciled()
		staged := &corev1.Secret{}
		get(staged, stagedKeyringName(company))
		Expect(staged.Annotations).To(HaveKeyWithValue(KeyringActiveKeyAnnotation, keyringKeyID))
		Expect(staged.Data).To(HaveLen(len(clear.Data)))
		for id, key := range clear.Data {
			opened, opens := fake.Opens(string(staged.Data[id]))
			Expect(opens).To(BeTrue())
			Expect(opened).To(Equal(string(key)), "entry %s wraps another key", id)
		}
		Expect(condition(crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonKeyringMigrating))
		Expect(condition(crewletaiv1alpha1.ConditionKeyringCurrent).Status).To(Equal(metav1.ConditionFalse))
		job := checkJob()
		pod := job.Spec.Template.Spec
		Expect(pod.ServiceAccountName).To(Equal(companyName + "-engine"))
		Expect(pod.Containers[0].Image).To(Equal(engineImageV020))
		Expect(pod.Containers[0].Args).To(Equal([]string{secretsCommand, "vault-check", configFlag,
			configDir + "/" + render.KeyringCheckNext, "-against", configDir + "/" + render.KeyringCheckCurrent}))
		Expect(job.Spec.PodFailurePolicy.Rules[1].OnExitCodes.Values).To(Equal([]int32{render.VaultCheckDiffers}))
		documents := &corev1.Secret{}
		get(documents, keyringCheckName(company))
		Expect(string(documents.Data[render.KeyringCheckNext])).To(ContainSubstring("role: " + namespace + ".nimbus-engine"))
		Expect(string(documents.Data[render.KeyringCheckNext])).NotTo(ContainSubstring("material:"))
		Expect(string(documents.Data[render.KeyringCheckCurrent])).To(ContainSubstring(string(clear.Data[keyringKeyID])))
		Expect(documents.Data).NotTo(HaveKey(configFile), "the check is handed the engine's whole crewlet.yaml")
		get(&networkingv1.NetworkPolicy{}, keyringCheckName(company))
		Expect(keyring().Data).To(Equal(clear.Data))
		Expect(bootstrap().Data).To(Equal(plainBootstrap.Data), "the pods moved before the copy was proved")

		By("taking the move up where it stood after a restart, wrapping nothing again")
		_, company = reconciled()
		again := &corev1.Secret{}
		get(again, stagedKeyringName(company))
		Expect(again.ResourceVersion).To(Equal(staged.ResourceVersion))
		Expect(fake.Encrypts()).To(Equal(len(clear.Data)))
		Expect(checkJob().UID).To(Equal(job.UID))

		By("recording the proof, then moving the pods to the wrapped copy")
		passed(job)
		result, _ := reconciled()
		Expect(result.RequeueAfter).To(BeNumerically(">", 0))
		get(staged, stagedKeyringName(company))
		Expect(staged.Annotations).To(HaveKey(keyringProvenAnnotation))
		absent(&batchv1.Job{}, job.Name)
		absent(&corev1.Secret{}, keyringCheckName(company))
		_, company = reconciled()
		moved := bootstrap()
		tierA := string(moved.Data[configFile])
		Expect(tierA).To(ContainSubstring("transit_key: " + namespace + ".nimbus"))
		Expect(tierA).NotTo(ContainSubstring("material:"))
		Expect(string(moved.Data[render.WrappedEntryKey(keyringKeyID)])).To(Equal(string(staged.Data[keyringKeyID])))
		Expect(statefulSet().Spec.Template.Annotations[BootstrapHashAnnotation]).NotTo(Equal(hash))
		Expect(condition(crewletaiv1alpha1.ConditionRuntimeReady).Reason).NotTo(BeElementOf(
			crewletaiv1alpha1.ReasonKeyringMigrating, crewletaiv1alpha1.ReasonKeyringInvalid))
		Expect(condition(crewletaiv1alpha1.ConditionKeyringCurrent).Reason).To(Equal(crewletaiv1alpha1.ReasonKeyringMigrating))

		By("keeping the keys in the clear while the pods have not started from the copy")
		_, company = reconciled()
		Expect(keyring().Data).To(Equal(clear.Data))

		By("replacing the keys with the wrapped entries once every data pod runs on the copy")
		rollOut()
		movedHash := statefulSet().Spec.Template.Annotations[BootstrapHashAnnotation]
		_, company = reconciled()
		final := keyring()
		Expect(final.Data).To(Equal(staged.Data))
		Expect(final.Annotations).To(HaveKeyWithValue(KeyringActiveKeyAnnotation, keyringKeyID))
		Expect(heldInTheClear(final)).To(BeFalse())
		absent(&corev1.Secret{}, stagedKeyringName(company))
		absent(&networkingv1.NetworkPolicy{}, keyringCheckName(company))
		Expect(statefulSet().Spec.Template.Annotations[BootstrapHashAnnotation]).To(Equal(movedHash),
			"finishing the move rolled the pods again")
		Expect(condition(crewletaiv1alpha1.ConditionKeyringCurrent).Status).To(Equal(metav1.ConditionTrue))

		By("running on as any Vault keyring")
		reconciled()
		Expect(keyring().ResourceVersion).To(Equal(final.ResourceVersion))
		Expect(fake.Encrypts()).To(Equal(len(clear.Data)))
		noDecrypt()
	})

	It("holds the pods on the keys in the clear when the check finds the copy holds other keys", func() {
		clear := keyring()
		plainBootstrap := bootstrap()
		reconciled()
		job := checkJob()
		failed(job, render.VaultCheckDiffers, `entry "key-1" unwraps to another key than the one it replaces`,
			batchv1.JobReasonPodFailurePolicy)

		_, company = reconciled()
		ready := condition(crewletaiv1alpha1.ConditionRuntimeReady)
		Expect(ready.Reason).To(Equal(crewletaiv1alpha1.ReasonKeyringMigrationRefused))
		Expect(ready.Message).To(ContainSubstring("unwraps to another key"))
		Expect(condition(crewletaiv1alpha1.ConditionKeyringCurrent).Reason).To(Equal(crewletaiv1alpha1.ReasonKeyringMigrationRefused))
		Expect(keyring().Data).To(Equal(clear.Data))
		Expect(bootstrap().Data).To(Equal(plainBootstrap.Data))

		// The verdict stands: nothing is wrapped or checked again.
		reconciled()
		Expect(checkJob().UID).To(Equal(job.UID))
		Expect(fake.Encrypts()).To(Equal(len(clear.Data)))
		Expect(condition(crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonKeyringMigrationRefused))
	})

	It("runs a check that ended without a verdict again after a backoff", func() {
		reconciled()
		job := checkJob()
		failed(job, 1, "logging in at auth/cell-a: status 503: Vault is sealed", batchv1.JobReasonBackoffLimitExceeded)

		result, _ := reconciled()
		ready := condition(crewletaiv1alpha1.ConditionRuntimeReady)
		Expect(ready.Reason).To(Equal(crewletaiv1alpha1.ReasonKeyringMigrating))
		Expect(ready.Message).To(ContainSubstring("Vault is sealed"))
		Expect(result.RequeueAfter).To(BeNumerically(">=", vaultRetryFirst))
		Eventually(func() bool {
			err := k8sClient.Get(ctx, client.ObjectKeyFromObject(job), &batchv1.Job{})
			return apierrors.IsNotFound(err)
		}).WithTimeout(10*time.Second).Should(BeTrue(), "the check that ended without a verdict is kept")
		reconciled()
		Expect(checkJob().UID).NotTo(Equal(job.UID))
	})

	It("wraps the keyring again when it changes during the move", func() {
		reconciled()
		first := checkJob()
		clear := keyring()
		base := clear.DeepCopy()
		clear.Data["key-2"] = []byte("AgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgI=")
		Expect(k8sClient.Patch(ctx, clear, client.MergeFrom(base))).To(Succeed())

		reconciled()
		staged := &corev1.Secret{}
		get(staged, stagedKeyringName(company))
		Expect(staged.Data).To(HaveKey("key-2"))
		opened, _ := fake.Opens(string(staged.Data["key-2"]))
		Expect(opened).To(Equal(string(clear.Data["key-2"])))
		Eventually(func() bool {
			err := k8sClient.Get(ctx, client.ObjectKeyFromObject(first), &batchv1.Job{})
			return apierrors.IsNotFound(err) || err == nil && checkJob().UID != first.UID
		}).WithTimeout(10*time.Second).Should(BeTrue(), "the check of the earlier keyring is kept")
	})

	It("takes up a move stopped between writing the keyring and clearing the copy", func() {
		reconciled()
		passed(checkJob())
		reconciled()
		reconciled()
		rollOut()
		staged := &corev1.Secret{}
		get(staged, stagedKeyringName(company))
		// The keyring took the wrapped entries; the copy was not cleared.
		clear := keyring()
		base := clear.DeepCopy()
		clear.Data = staged.Data
		Expect(k8sClient.Patch(ctx, clear, client.MergeFrom(base))).To(Succeed())

		reconciled()
		absent(&corev1.Secret{}, stagedKeyringName(company))
		Expect(keyring().Data).To(Equal(staged.Data))
	})
})
