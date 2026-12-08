package controller

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
	"github.com/crewlet/crewlet-operator/internal/vault/vaulttest"
)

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
						EngineRole: "{{namespace}}.{{name}}-engine", OperatorRole: "{{namespace}}.{{name}}-operator",
						TransitKey: "{{namespace}}.{{name}}",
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
		_, company = reconcileWith(reconciler(fake.TokenFile), company)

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
		Expect(pod.AutomountServiceAccountToken).To(HaveValue(BeFalse()))
		var token *corev1.ServiceAccountTokenProjection
		var items []corev1.KeyToPath
		for _, v := range pod.Volumes {
			if v.Name == vaultTokenVolume {
				token = v.Projected.Sources[0].ServiceAccountToken
			}
			if v.Name == configVolumeName {
				items = v.Secret.Items
			}
		}
		Expect(token).NotTo(BeNil(), "the data pod has no token for Vault")
		Expect(token.Audience).To(Equal("vault"))
		Expect(token.ExpirationSeconds).To(HaveValue(Equal(vaultTokenSeconds)))
		Expect(items).To(ContainElements(
			corev1.KeyToPath{Key: "keyring.key-1", Path: "keyring/key-1"},
			corev1.KeyToPath{Key: "vault-ca.crt", Path: "vault-ca.crt"},
		))
		Expect(pod.Containers[0].VolumeMounts).To(ContainElement(corev1.VolumeMount{
			Name: vaultTokenVolume, MountPath: render.VaultTokenDir, ReadOnly: true,
		}))

		// Generated once: a second reconcile asks Vault nothing.
		reconcileWith(reconciler(fake.TokenFile), company)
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
})
