package controller

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
	"github.com/crewlet/crewlet-operator/internal/vault"
	"github.com/crewlet/crewlet-operator/internal/vault/vaulttest"
)

// The Vault names a test class gives each company: one role and transit key
// per company, as the API requires.
const (
	engineRoleTemplate   = "{{namespace}}.{{name}}-engine"
	operatorRoleTemplate = "{{namespace}}.{{name}}-operator"
	transitKeyTemplate   = "{{namespace}}.{{name}}"
)

// expectVaultLogin holds an engine pod of a Vault class to its login: an init
// container alone mounts the token and hands the engine a Vault token, and the
// engine restarts the whole pod when it finds the handed-over one spent.
func expectVaultLogin(pod *corev1.PodSpec) {
	GinkgoHelper()
	Expect(pod.AutomountServiceAccountToken).To(HaveValue(BeFalse()))
	var token *corev1.ServiceAccountTokenProjection
	var handoff *corev1.EmptyDirVolumeSource
	for i := range pod.Volumes {
		switch v := &pod.Volumes[i]; v.Name {
		case vaultTokenVolume:
			token = v.Projected.Sources[0].ServiceAccountToken
		case vaultHandoffVolume:
			handoff = v.EmptyDir
		}
	}
	Expect(token).NotTo(BeNil(), "the pod has no token for Vault")
	Expect(token.Audience).To(Equal("vault"))
	Expect(token.ExpirationSeconds).To(HaveValue(Equal(vaultTokenSeconds)))
	Expect(handoff).NotTo(BeNil(), "the pod has no volume to hand the token over in")
	Expect(handoff.Medium).To(Equal(corev1.StorageMediumMemory))

	engine := pod.Containers[0]
	handoffMount := corev1.VolumeMount{Name: vaultHandoffVolume, MountPath: render.VaultHandoffDir}
	Expect(pod.InitContainers).To(HaveLen(1))
	login := pod.InitContainers[0]
	Expect(login.Name).To(Equal(vaultLoginContainer))
	Expect(login.Image).To(Equal(engine.Image))
	Expect(login.Args).To(Equal([]string{secretsCommand, "vault-login", configFlag, configDir + "/" + configFile}))
	Expect(login.VolumeMounts).To(ConsistOf(
		corev1.VolumeMount{Name: configVolumeName, MountPath: configDir, ReadOnly: true},
		corev1.VolumeMount{Name: vaultTokenVolume, MountPath: render.VaultTokenDir, ReadOnly: true},
		handoffMount,
	))
	Expect(login.SecurityContext.ReadOnlyRootFilesystem).To(HaveValue(BeTrue()))
	Expect(login.Resources).To(Equal(engine.Resources))

	Expect(engine.VolumeMounts).To(ContainElement(handoffMount))
	for _, m := range engine.VolumeMounts {
		Expect(m.Name).NotTo(Equal(vaultTokenVolume), "the engine container can log in to Vault for the pod's life")
	}
	Expect(engine.RestartPolicy).To(HaveValue(Equal(corev1.ContainerRestartPolicyAlways)))
	Expect(engine.RestartPolicyRules).To(Equal([]corev1.ContainerRestartRule{{
		Action: corev1.ContainerRestartRuleActionRestartAllContainers,
		ExitCodes: &corev1.ContainerRestartRuleOnExitCodes{
			Operator: corev1.ContainerRestartRuleOnExitCodesOpIn, Values: []int32{render.VaultHandoffSpent},
		},
	}}))
}

var _ = Describe("Company keyring kept in Vault", func() {
	var (
		namespace string
		fake      *vaulttest.Vault
	)

	BeforeEach(func() {
		ns := &corev1.Namespace{GenerateName: "vault-keyring-"}
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
		namespace = ns.Name
		fake = vaulttest.New(GinkgoT(), "cell-a", namespace+"."+companyName+"-operator", namespace+"."+companyName)
	})

	newVaultClass := func(mutate ...func(*crewletaiv1alpha1.VaultKeyring)) *crewletaiv1alpha1.EngineClass {
		GinkgoHelper()
		class := &crewletaiv1alpha1.EngineClass{
			Name: namespace,
			Spec: crewletaiv1alpha1.EngineClassSpec{
				Engine: crewletaiv1alpha1.EngineSettings{Image: engineImageV020},
				Data: crewletaiv1alpha1.DataPodSettings{
					Storage: crewletaiv1alpha1.DataStorage{Size: new(resource.MustParse("16Gi"))},
				},
				Retention: crewletaiv1alpha1.RetentionSettings{BackupOwner: "platform-team"},
				Keyring: crewletaiv1alpha1.KeyringSettings{
					Source: crewletaiv1alpha1.KeyringSourceVault,
					Vault: crewletaiv1alpha1.VaultKeyring{
						Address: fake.URL, CABundle: fake.CABundle, AuthMount: "cell-a",
						EngineRole: engineRoleTemplate, OperatorRole: operatorRoleTemplate,
						TransitKey: transitKeyTemplate,
					},
				},
			},
		}
		for _, m := range mutate {
			m(&class.Spec.Keyring.Vault)
		}
		Expect(k8sClient.Create(ctx, class)).To(Succeed())
		DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, class))).To(Succeed()) })
		return class
	}
	newCompany := func(class string) *crewletaiv1alpha1.Company {
		GinkgoHelper()
		company := &crewletaiv1alpha1.Company{
			Namespace: namespace,
			Name:      companyName,
			Spec:      crewletaiv1alpha1.CompanySpec{CompanyName: companyDisplayName, EngineClassName: class},
		}
		Expect(k8sClient.Create(ctx, company)).To(Succeed())
		return company
	}
	reconciler := func(tokenFile string) *CompanyReconciler {
		r := newReconciler()
		r.VaultTokenFile = tokenFile
		return r
	}
	reconcileWith := func(r *CompanyReconciler, company *crewletaiv1alpha1.Company) (ctrl.Result, *crewletaiv1alpha1.Company) {
		GinkgoHelper()
		result, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(company)})
		Expect(err).NotTo(HaveOccurred())
		got := &crewletaiv1alpha1.Company{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(company), got)).To(Succeed())
		return result, got
	}
	get := func(obj client.Object, name string) {
		GinkgoHelper()
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, obj)).To(Succeed())
	}

	It("wraps a new company's keyring in Vault and hands the engine ciphertext alone", func() {
		class := newVaultClass()
		company := newCompany(class.Name)
		r := reconciler(fake.TokenFile)
		_, company = reconcileWith(r, company)

		keyring := &corev1.Secret{}
		get(keyring, keyringName)
		Expect(keyring.Annotations).To(HaveKeyWithValue(KeyringActiveKeyAnnotation, keyringKeyID))
		Expect(keyring.Data).To(HaveLen(1))
		wrapped := string(keyring.Data[keyringKeyID])
		Expect(wrapped).To(HavePrefix("vault:v1:"))

		bootstrap := &corev1.Secret{}
		get(bootstrap, bootstrapName)
		tierA := string(bootstrap.Data[configFile])
		for _, want := range []string{
			"address: " + fake.URL, "auth_mount: cell-a", "role: " + namespace + ".nimbus-engine",
			"transit_key: " + namespace + ".nimbus", "token_file: " + render.VaultTokenFile,
			"handoff_file: " + render.VaultHandoffFile,
			"wrapped_dir: " + render.ConfigDir + "/keyring", "ca_file: " + render.ConfigDir + "/vault-ca.crt",
		} {
			Expect(tierA).To(ContainSubstring(want))
		}
		Expect(tierA).NotTo(ContainSubstring("material:"), "crewlet.yaml holds key material")
		Expect(string(bootstrap.Data["keyring.key-1"])).To(Equal(wrapped))
		Expect(string(bootstrap.Data["vault-ca.crt"])).To(Equal(fake.CABundle))

		sts := &appsv1.StatefulSet{}
		get(sts, dataName)
		pod := sts.Spec.Template.Spec
		expectVaultLogin(&pod)
		var items []corev1.KeyToPath
		for _, v := range pod.Volumes {
			if v.Name == configVolumeName {
				items = v.Secret.Items
			}
		}
		Expect(items).To(ContainElements(
			corev1.KeyToPath{Key: "keyring.key-1", Path: "keyring/key-1"},
			corev1.KeyToPath{Key: "vault-ca.crt", Path: "vault-ca.crt"},
		))

		current := meta.FindStatusCondition(company.Status.Conditions, crewletaiv1alpha1.ConditionKeyringCurrent)
		Expect(current).NotTo(BeNil())
		Expect(current.Status).To(Equal(metav1.ConditionTrue))
		Expect(current.Message).To(ContainSubstring("version 1"))

		// Generated once: a second reconcile asks Vault nothing, its keyring
		// already under the newest version.
		reconcileWith(r, company)
		logins, dataKeys, requests := fake.Calls()
		Expect(logins).To(Equal(1))
		Expect(dataKeys).To(Equal(1))
		for _, r := range requests {
			Expect(r).NotTo(ContainSubstring("decrypt"), "the operator asked Vault to decrypt")
		}
	})

	It("holds the pods and retries while Vault refuses, naming the role and never the token", func() {
		class := newVaultClass()
		company := newCompany(class.Name)
		refused := filepath.Join(GinkgoT().TempDir(), "token")
		Expect(os.WriteFile(refused, []byte("another.service.account"), 0o600)).To(Succeed())
		result, company := reconcileWith(reconciler(refused), company)

		ready := meta.FindStatusCondition(company.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady)
		Expect(ready).NotTo(BeNil())
		Expect(ready.Reason).To(Equal(crewletaiv1alpha1.ReasonKeyringUnavailable))
		Expect(ready.Message).To(ContainSubstring(namespace + ".nimbus-operator"))
		Expect(ready.Message).NotTo(ContainSubstring(fake.JWT()))
		// Each company backs off on its own, twice as late each time.
		r := reconciler(refused)
		first, _ := reconcileWith(r, company)
		second, _ := reconcileWith(r, company)
		Expect(first.RequeueAfter).To(Equal(vaultRetryFirst))
		Expect(second.RequeueAfter).To(Equal(2 * vaultRetryFirst))
		Expect(result.RequeueAfter).To(Equal(vaultRetryFirst))
		err := k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: keyringName}, &corev1.Secret{})
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "a keyring was written without Vault")
		err = k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: dataName}, &appsv1.StatefulSet{})
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "the data pods started without a keyring")

		// Once Vault admits the operator, the company starts.
		_, company = reconcileWith(reconciler(fake.TokenFile), company)
		get(&corev1.Secret{}, keyringName)
		Expect(meta.FindStatusCondition(company.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady).Reason).
			NotTo(Equal(crewletaiv1alpha1.ReasonKeyringUnavailable))
	})

	It("never moves a keyring held in the clear into Vault", func() {
		class := newVaultClass()
		Expect(k8sClient.Create(ctx, &corev1.Secret{
			Namespace: namespace, Name: keyringName,
			Annotations: map[string]string{KeyringActiveKeyAnnotation: keyringKeyID},
			Data:        map[string][]byte{keyringKeyID: []byte(strings.Repeat("A", 43) + "=")},
		})).To(Succeed())
		company := newCompany(class.Name)
		_, company = reconcileWith(reconciler(fake.TokenFile), company)

		ready := meta.FindStatusCondition(company.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady)
		Expect(ready).NotTo(BeNil())
		Expect(ready.Reason).To(Equal(crewletaiv1alpha1.ReasonKeyringInvalid))
		Expect(ready.Message).To(ContainSubstring("Vault"))
		logins, _, _ := fake.Calls()
		Expect(logins).To(BeZero(), "the operator reached Vault for a keyring it does not wrap")
	})

	const unwrappedKey = "c2VjcmV0LWtleS1tYXRlcmlhbC1vZi0zMi1ieXRlcyE="
	for answer, body := range map[string]string{
		"with its plaintext":        `{"data":{"ciphertext":"vault:v1:AAAA","plaintext":"` + unwrappedKey + `"}}`,
		"without the vault: prefix": `{"data":{"ciphertext":"` + unwrappedKey + `"}}`,
	} {
		It("refuses a data key Vault answers "+answer+", writing nothing and naming no key", func() {
			fake.DataKey = func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }
			class := newVaultClass()
			company := newCompany(class.Name)
			_, company = reconcileWith(reconciler(fake.TokenFile), company)

			ready := meta.FindStatusCondition(company.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(ready).NotTo(BeNil())
			Expect(ready.Reason).To(Equal(crewletaiv1alpha1.ReasonKeyringUnavailable))
			Expect(ready.Message).NotTo(ContainSubstring(unwrappedKey))
			err := k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: keyringName}, &corev1.Secret{})
			Expect(apierrors.IsNotFound(err)).To(BeTrue(), "a keyring was written from an unwrapped data key")
		})
	}

	It("holds a Company whose expanded Vault names are longer than Crewlet takes, asking Vault nothing", func() {
		class := newVaultClass(func(v *crewletaiv1alpha1.VaultKeyring) {
			v.TransitKey = strings.Repeat("{{uid}}", 8)
		})
		company := newCompany(class.Name)
		_, company = reconcileWith(reconciler(fake.TokenFile), company)

		ready := meta.FindStatusCondition(company.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady)
		Expect(ready).NotTo(BeNil())
		Expect(ready.Reason).To(Equal(crewletaiv1alpha1.ReasonKeyringNamesRefused))
		Expect(ready.Message).To(ContainSubstring("transitKey"))
		logins, _, _ := fake.Calls()
		Expect(logins).To(BeZero())
		err := k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: dataName}, &appsv1.StatefulSet{})
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "the data pods started on names the engine refuses")
	})

	// rewrapping is a reconciler whose clock a test moves past the next
	// rewrap check, and the company it made with a keyring under version 1.
	rewrapping := func() (*CompanyReconciler, *crewletaiv1alpha1.Company, *time.Time) {
		GinkgoHelper()
		class := newVaultClass()
		company := newCompany(class.Name)
		now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
		r := reconciler(fake.TokenFile)
		r.Clock = func() time.Time { return now }
		_, company = reconcileWith(r, company)
		return r, company, &now
	}
	keyringCurrent := func(c *crewletaiv1alpha1.Company) *metav1.Condition {
		GinkgoHelper()
		cond := meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionKeyringCurrent)
		Expect(cond).NotTo(BeNil(), "no KeyringCurrent condition")
		return cond
	}
	bootstrapHash := func() string {
		GinkgoHelper()
		sts := &appsv1.StatefulSet{}
		get(sts, dataName)
		return sts.Spec.Template.Annotations[BootstrapHashAnnotation]
	}

	It("moves the keyring to the transit key's newest version after a rotation, rolling the pods and never decrypting", func() {
		r, company, now := rewrapping()
		before := &corev1.Secret{}
		get(before, keyringName)
		key, opens := fake.Opens(string(before.Data[keyringKeyID]))
		Expect(opens).To(BeTrue())
		hash := bootstrapHash()

		// Not due yet: the rotation waits for the hourly check.
		fake.Rotate()
		reconcileWith(r, company)
		Expect(fake.Rewraps()).To(BeZero())

		*now = now.Add(vaultRewrapInterval)
		result, company := reconcileWith(r, company)
		after := &corev1.Secret{}
		get(after, keyringName)
		rewrapped := string(after.Data[keyringKeyID])
		Expect(rewrapped).To(HavePrefix("vault:v2:"))
		opened, opens := fake.Opens(rewrapped)
		Expect(opens).To(BeTrue())
		Expect(opened).To(Equal(key), "the rewrapped entry wraps another key")
		Expect(after.Annotations).To(HaveKeyWithValue(KeyringActiveKeyAnnotation, keyringKeyID))
		bootstrap := &corev1.Secret{}
		get(bootstrap, bootstrapName)
		Expect(string(bootstrap.Data["keyring.key-1"])).To(Equal(rewrapped))
		Expect(bootstrapHash()).NotTo(Equal(hash), "the pods keep the ciphertext they started from")
		current := keyringCurrent(company)
		Expect(current.Status).To(Equal(metav1.ConditionTrue))
		Expect(current.Reason).To(Equal(crewletaiv1alpha1.ReasonKeyringAtNewestVersion))
		Expect(current.Message).To(ContainSubstring("version 2"))
		Expect(result.RequeueAfter).To(BeNumerically("<=", vaultRewrapInterval))
		_, _, requests := fake.Calls()
		for _, req := range requests {
			Expect(req).NotTo(ContainSubstring("decrypt"), "the operator asked Vault to decrypt")
		}

		// The next check finds the keyring at the newest version and writes
		// nothing.
		*now = now.Add(vaultRewrapInterval)
		reconcileWith(r, company)
		again := &corev1.Secret{}
		get(again, keyringName)
		Expect(again.ResourceVersion).To(Equal(after.ResourceVersion))
		Expect(fake.Rewraps()).To(Equal(1))
	})

	It("keeps the keyring and the pods as they are when a rewrap fails, and tries again", func() {
		r, company, now := rewrapping()
		before := &corev1.Secret{}
		get(before, keyringName)
		hash := bootstrapHash()
		fake.Rotate()
		fake.Echo = true
		fake.Rewrap = func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, `{"errors":["1 error occurred: permission denied"]}`, http.StatusForbidden)
		}
		*now = now.Add(vaultRewrapInterval)
		result, company := reconcileWith(r, company)

		after := &corev1.Secret{}
		get(after, keyringName)
		Expect(after.Data).To(Equal(before.Data), "a failed rewrap wrote the keyring")
		_, opens := fake.Opens(string(after.Data[keyringKeyID]))
		Expect(opens).To(BeTrue(), "the engine could not start from the keyring left in place")
		Expect(bootstrapHash()).To(Equal(hash), "a failed rewrap rolled the pods")
		current := keyringCurrent(company)
		Expect(current.Status).To(Equal(metav1.ConditionFalse))
		Expect(current.Reason).To(Equal(crewletaiv1alpha1.ReasonKeyringRewrapFailed))
		Expect(current.Message).To(ContainSubstring(namespace + ".nimbus-operator"))
		Expect(current.Message).To(ContainSubstring("keeps starting"))
		Expect(current.Message).NotTo(ContainSubstring(fake.JWT()))
		Expect(current.Message).NotTo(ContainSubstring(string(before.Data[keyringKeyID])))
		ready := meta.FindStatusCondition(company.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady)
		Expect(ready.Reason).NotTo(BeElementOf(crewletaiv1alpha1.ReasonKeyringUnavailable, crewletaiv1alpha1.ReasonKeyringInvalid),
			"a failed rewrap held the pods")
		Expect(result.RequeueAfter).To(Equal(vaultRetryMost))

		// Once Vault rewraps again, the next attempt moves the keyring.
		fake.Rewrap = nil
		*now = now.Add(vaultRetryMost)
		_, company = reconcileWith(r, company)
		get(after, keyringName)
		Expect(string(after.Data[keyringKeyID])).To(HavePrefix("vault:v2:"))
		Expect(keyringCurrent(company).Status).To(Equal(metav1.ConditionTrue))
	})

	It("rewraps through a rotation mid-flight, and the next check moves what is still behind", func() {
		r, company, now := rewrapping()
		// A second entry, as a keyring rotation adds one.
		second, err := vault.WrappedKeys(ctx, &vault.Target{
			Address: fake.URL, CABundle: fake.CABundle, AuthMount: fake.Mount, Role: fake.Role,
			TokenFile: fake.TokenFile, TransitMount: "transit", TransitKey: fake.TransitKey,
		}, []string{"key-2"})
		Expect(err).NotTo(HaveOccurred())
		keyring := &corev1.Secret{}
		get(keyring, keyringName)
		base := keyring.DeepCopy()
		keyring.Data["key-2"] = []byte(second["key-2"])
		Expect(k8sClient.Patch(ctx, keyring, client.MergeFrom(base))).To(Succeed())

		fake.Rotate()
		var rewraps atomic.Int32
		fake.BeforeRewrap = func() {
			if rewraps.Add(1) == 2 {
				fake.Rotate()
			}
		}
		*now = now.Add(vaultRewrapInterval)
		_, company = reconcileWith(r, company)
		get(keyring, keyringName)
		Expect(string(keyring.Data[keyringKeyID])).To(HavePrefix("vault:v2:"))
		Expect(string(keyring.Data["key-2"])).To(HavePrefix("vault:v3:"))
		for id := range keyring.Data {
			_, opens := fake.Opens(string(keyring.Data[id]))
			Expect(opens).To(BeTrue(), "entry %s does not open", id)
		}
		Expect(keyringCurrent(company).Message).To(ContainSubstring("version 2"))

		*now = now.Add(vaultRewrapInterval)
		_, company = reconcileWith(r, company)
		get(keyring, keyringName)
		Expect(string(keyring.Data[keyringKeyID])).To(HavePrefix("vault:v3:"))
		Expect(string(keyring.Data["key-2"])).To(HavePrefix("vault:v3:"))
		Expect(keyringCurrent(company).Message).To(ContainSubstring("version 3"))
	})
})
