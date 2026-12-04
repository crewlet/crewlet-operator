package controller

import (
	"encoding/json"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/boxaccount"
	"github.com/crewlet/crewlet-operator/internal/render"
)

var _ = Describe("A class's box service", func() {
	const (
		boxCompany = "atlas"
		boxImage   = "registry.example.com/crewlet-box:v1"
	)
	var records, service string

	BeforeEach(func() {
		for _, name := range []*string{&records, &service} {
			ns := &corev1.Namespace{GenerateName: "box-service-"}
			Expect(k8sClient.Create(ctx, ns)).To(Succeed())
			*name = ns.Name
		}
	})

	// boxServiceClass creates a class with per-company namespaces whose
	// boxes run on a service in the service namespace, and deletes it when
	// the spec ends. Its prefix is the spec's own: envtest runs no namespace
	// controller, so a namespace an earlier spec's Company left is never gone.
	boxServiceClass := func() *crewletaiv1alpha1.EngineClass {
		GinkgoHelper()
		suffix := strings.TrimPrefix(service, "box-service-")
		class := &crewletaiv1alpha1.EngineClass{
			Name: "box-service-class-" + suffix,
			Spec: crewletaiv1alpha1.EngineClassSpec{
				Engine: crewletaiv1alpha1.EngineSettings{Image: engineImageV020},
				Data: crewletaiv1alpha1.DataPodSettings{
					Storage: crewletaiv1alpha1.DataStorage{Size: new(resource.MustParse("16Gi"))},
				},
				NetworkPolicy: crewletaiv1alpha1.NetworkPolicySettings{
					Mode:   crewletaiv1alpha1.NetworkPolicyIsolated,
					Egress: crewletaiv1alpha1.NetworkPolicyEgress{ExceptCIDRs: []string{clusterCIDR}},
				},
				Namespaces: crewletaiv1alpha1.CompanyNamespaces{
					Mode: crewletaiv1alpha1.CompanyNamespacesPerCompany,
					PerCompany: crewletaiv1alpha1.PerCompanyNamespaces{
						NamePrefix: "bx" + suffix + "-",
						Workload: crewletaiv1alpha1.NamespaceGuards{
							Quota: corev1.ResourceList{corev1.ResourcePods: resource.MustParse("8")},
							Containers: crewletaiv1alpha1.ContainerLimits{
								Max: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("8Gi")},
							},
						},
						Boxes: crewletaiv1alpha1.BoxNamespaceGuards{
							Quota: corev1.ResourceList{corev1.ResourcePods: resource.MustParse("8")},
							Containers: crewletaiv1alpha1.ContainerLimits{
								Max: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("2Gi")},
							},
						},
					},
				},
				BoxService: crewletaiv1alpha1.BoxServiceSettings{
					Namespace: service, ServiceName: "sandboxd", Image: boxImage, RuntimeClassName: "gvisor",
					MaxBoxesPerCompany: 3,
				},
			},
		}
		Expect(k8sClient.Create(ctx, class)).To(Succeed())
		DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, class))).To(Succeed()) })
		return class
	}
	reconciled := func(c *crewletaiv1alpha1.Company) *crewletaiv1alpha1.Company {
		GinkgoHelper()
		_, err := newReconciler().Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
		Expect(err).NotTo(HaveOccurred())
		got := &crewletaiv1alpha1.Company{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), got)).To(Succeed())
		return got
	}
	newBoxCompany := func(class string) *crewletaiv1alpha1.Company {
		GinkgoHelper()
		c := &crewletaiv1alpha1.Company{
			Namespace: records, Name: boxCompany,
			Spec: crewletaiv1alpha1.CompanySpec{CompanyName: "Atlas", EngineClassName: class},
		}
		Expect(k8sClient.Create(ctx, c)).To(Succeed())
		return c
	}
	accountKey := func() client.ObjectKey { return client.ObjectKey{Namespace: service, Name: records + "." + boxCompany} }
	account := func() *corev1.Secret {
		GinkgoHelper()
		secret := &corev1.Secret{}
		Expect(k8sClient.Get(ctx, accountKey(), secret)).To(Succeed())
		return secret
	}
	noAccount := func() {
		GinkgoHelper()
		err := k8sClient.Get(ctx, accountKey(), &corev1.Secret{})
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "the service still holds the Company's account (err=%v)", err)
	}
	token := func(c *crewletaiv1alpha1.Company) *corev1.Secret {
		GinkgoHelper()
		secret := &corev1.Secret{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: c.Status.Namespaces.Workload,
			Name: render.BoxServiceTokenSecretName(c)}, secret)).To(Succeed())
		return secret
	}
	release := func(c *crewletaiv1alpha1.Company) {
		GinkgoHelper()
		Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, c))).To(Succeed())
		for range 10 {
			_, err := newReconciler().Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
			Expect(err).NotTo(HaveOccurred())
			orphanDataStatefulSets(c)
			if apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), &crewletaiv1alpha1.Company{})) {
				return
			}
		}
		Fail("the Company was never released")
	}

	It("publishes the company's account with its token's digest alone, gives the engine the token, and an address for its boxes", func() {
		class := boxServiceClass()
		c := reconciled(newBoxCompany(class.Name))
		DeferCleanup(func() { release(c) })
		Expect(c.Status.Namespaces.Boxes).NotTo(BeEmpty())

		secret := account()
		Expect(secret.Type).To(Equal(corev1.SecretTypeOpaque))
		Expect(secret.Labels).To(HaveKeyWithValue(boxaccount.Label, boxaccount.LabelValue))
		Expect(secret.Labels).To(HaveKeyWithValue(managedByLabel, FieldOwner))
		Expect(secret.Annotations).To(HaveKeyWithValue(crewletaiv1alpha1.CompanyUIDLabel, string(c.UID)))
		Expect(secret.Annotations).To(HaveKeyWithValue(crewletaiv1alpha1.CompanyLabel, boxCompany))
		Expect(secret.Annotations).To(HaveKeyWithValue(crewletaiv1alpha1.CompanyNamespaceLabel, records))
		parsed, err := boxaccount.Parse(secret)
		Expect(err).NotTo(HaveOccurred())
		Expect(parsed.Settings.BoxesNamespace).To(Equal(c.Status.Namespaces.Boxes))
		Expect(parsed.Settings.Image).To(Equal(boxImage))
		Expect(parsed.Settings.RuntimeClassName).To(Equal("gvisor"))
		Expect(parsed.Settings.MaxBoxes).To(BeEquivalentTo(3))
		Expect(parsed.Settings.CPU.String()).To(Equal("1"))
		Expect(parsed.Settings.Memory.String()).To(Equal("2Gi"))
		Expect(parsed.Digests).To(HaveLen(1))

		engine := token(c)
		value := string(engine.Data[render.BoxServiceTokenKey])
		Expect(value).To(MatchRegexp(`^[A-Za-z0-9_-]{43}$`))
		id := engine.Annotations[boxServiceTokenIDAnno]
		Expect(parsed.Digests).To(HaveKeyWithValue(id, boxaccount.Digest(value)))
		Expect(parsed.Accepts(value)).To(BeTrue())
		for _, data := range secret.Data {
			Expect(string(data)).NotTo(ContainSubstring(value), "the account holds the token itself")
		}

		set := &appsv1.StatefulSet{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: c.Status.Namespaces.Workload, Name: dataStatefulSetName(c)}, set)).
			To(Succeed())
		Expect(set.Spec.Template.Spec.Containers[0].Env).To(ContainElement(corev1.EnvVar{
			Name: envBridgeURL, Value: "http://" + engineServiceName(c) + "." + c.Status.Namespaces.Workload + ".svc:8081",
		}))
		template, err := json.Marshal(set.Spec.Template)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(template)).NotTo(ContainSubstring(value), "the token is in the pod template")
	})

	It("replaces the engine's token at once when its digest leaves the account", func() {
		class := boxServiceClass()
		c := reconciled(newBoxCompany(class.Name))
		DeferCleanup(func() { release(c) })
		first := token(c).Annotations[boxServiceTokenIDAnno]

		secret := account()
		delete(secret.Data, boxaccount.DigestPrefix+first)
		Expect(k8sClient.Update(ctx, secret)).To(Succeed())
		reconciled(c)
		second := token(c).Annotations[boxServiceTokenIDAnno]
		Expect(second).NotTo(Equal(first))
		Expect(account().Data).To(HaveKey(boxaccount.DigestPrefix + second))

		Expect(k8sClient.Delete(ctx, account())).To(Succeed())
		reconciled(c)
		third := token(c)
		Expect(third.Annotations[boxServiceTokenIDAnno]).NotTo(Equal(second))
		parsed, err := boxaccount.Parse(account())
		Expect(err).NotTo(HaveOccurred())
		Expect(parsed.Accepts(string(third.Data[render.BoxServiceTokenKey]))).To(BeTrue())
	})

	It("never writes over an account of the name it did not make", func() {
		class := boxServiceClass()
		foreign := &corev1.Secret{
			Namespace: service, Name: records + "." + boxCompany, StringData: map[string]string{"foreign": "kept"},
		}
		Expect(k8sClient.Create(ctx, foreign)).To(Succeed())
		c := reconciled(newBoxCompany(class.Name))
		DeferCleanup(func() { release(c) })

		ready := meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady)
		Expect(ready).NotTo(BeNil())
		Expect(ready.Reason).To(Equal(crewletaiv1alpha1.ReasonNameConflict))
		Expect(account().Data).To(HaveKeyWithValue("foreign", []byte("kept")))
		Expect(account().Data).NotTo(HaveKey(boxaccount.SettingsKey))
	})

	It("removes the account and the token when the class stops naming a box service, and the account with the Company", func() {
		class := boxServiceClass()
		c := reconciled(newBoxCompany(class.Name))
		account()

		latest := &crewletaiv1alpha1.EngineClass{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(class), latest)).To(Succeed())
		latest.Spec.BoxService = crewletaiv1alpha1.BoxServiceSettings{}
		Expect(k8sClient.Update(ctx, latest)).To(Succeed())
		c = reconciled(c)
		noAccount()
		err := k8sClient.Get(ctx, client.ObjectKey{Namespace: c.Status.Namespaces.Workload,
			Name: render.BoxServiceTokenSecretName(c)}, &corev1.Secret{})
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "the engine's token is kept without a box service (err=%v)", err)

		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(class), latest)).To(Succeed())
		latest.Spec.BoxService = class.Spec.BoxService
		Expect(k8sClient.Update(ctx, latest)).To(Succeed())
		c = reconciled(c)
		account()
		release(c)
		noAccount()
	})
})
