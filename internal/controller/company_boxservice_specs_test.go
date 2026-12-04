package controller

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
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
		Expect(client.IgnoreAlreadyExists(k8sClient.Create(ctx, &corev1.Namespace{Name: operatorNamespace}))).To(Succeed())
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
	// served writes the report the service writes once it holds every token
	// of the Company's account, and reconciles the Company.
	served := func(c *crewletaiv1alpha1.Company) *crewletaiv1alpha1.Company {
		GinkgoHelper()
		parsed, err := boxaccount.Parse(account())
		Expect(err).NotTo(HaveOccurred())
		data, err := json.Marshal(boxaccount.Report{UID: string(c.UID), ReportedAt: time.Now(), MaxBoxes: 3,
			Tokens: slices.Sorted(maps.Keys(parsed.Digests))})
		Expect(err).NotTo(HaveOccurred())
		cm := &corev1.ConfigMap{Namespace: service, Name: accountKey().Name,
			Labels: map[string]string{boxaccount.ReportLabel: boxaccount.LabelValue},
			Data:   map[string]string{boxaccount.ReportKey: string(data)}}
		if err := k8sClient.Create(ctx, cm); apierrors.IsAlreadyExists(err) {
			Expect(k8sClient.Update(ctx, cm)).To(Succeed())
		} else {
			Expect(err).NotTo(HaveOccurred())
		}
		return reconciled(c)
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
		Expect(token(c).Data).NotTo(HaveKey(render.BoxServiceTokenKey),
			"the engine is given a token before the service holds it")

		c = served(c)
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

	It("grants the service the boxes namespace, issues its certificate, and gives the engines its authority and a way to it", func() {
		class := boxServiceClass()
		c := reconciled(newBoxCompany(class.Name))
		DeferCleanup(func() { release(c) })

		binding := &rbacv1.RoleBinding{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: c.Status.Namespaces.Boxes, Name: boxServiceBindingName}, binding)).
			To(Succeed())
		Expect(binding.RoleRef).To(Equal(rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: BoxRunnerRole}))
		Expect(binding.Subjects).To(Equal([]rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: "sandboxd", Namespace: service}}))
		others := &rbacv1.RoleBindingList{}
		Expect(k8sClient.List(ctx, others, client.InNamespace(c.Status.Namespaces.Workload))).To(Succeed())
		Expect(others.Items).To(BeEmpty(), "the service is granted the workload namespace")

		tls := &corev1.Secret{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: service, Name: "sandboxd-tls"}, tls)).To(Succeed())
		ca, err := parseCert(tls.Data[tlsCAKey])
		Expect(err).NotTo(HaveOccurred())
		leaf, err := parseCert(tls.Data[tlsCertKey])
		Expect(err).NotTo(HaveOccurred())
		roots := x509.NewCertPool()
		roots.AddCert(ca)
		_, err = leaf.Verify(x509.VerifyOptions{DNSName: "sandboxd." + service + ".svc", Roots: roots})
		Expect(err).NotTo(HaveOccurred(), "the service's certificate does not verify for the name the engines dial")

		authorities := &corev1.Secret{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: operatorNamespace,
			Name: boxServiceCAName(&class.Spec.BoxService)}, authorities)).To(Succeed())
		Expect(authorities.Data[caCertKey]).To(Equal(tls.Data[tlsCAKey]))
		caKey, err := parseKey(authorities.Data[caKeyKey])
		Expect(err).NotTo(HaveOccurred())
		Expect(leaf.CheckSignatureFrom(ca)).To(Succeed())
		Expect(caKey.PublicKey.Equal(ca.PublicKey)).To(BeTrue())
		inService := &corev1.SecretList{}
		Expect(k8sClient.List(ctx, inService, client.InNamespace(service))).To(Succeed())
		for _, secret := range inService.Items {
			for name, value := range secret.Data {
				Expect(string(value)).NotTo(ContainSubstring(string(authorities.Data[caKeyKey])),
					"Secret %s holds the authority's key under %s, where the service may read it", secret.Name, name)
			}
		}

		bootstrap := &corev1.Secret{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: c.Status.Namespaces.Workload, Name: bootstrapSecretName(c)}, bootstrap)).
			To(Succeed())
		Expect(bootstrap.Data[BoxServiceCAKey]).To(Equal(tls.Data[tlsCAKey]))
		set := &appsv1.StatefulSet{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: c.Status.Namespaces.Workload, Name: dataStatefulSetName(c)}, set)).
			To(Succeed())
		pod := set.Spec.Template.Spec
		Expect(pod.Volumes).To(ContainElement(HaveField("Name", boxServiceCAVolume)))
		for _, v := range pod.Volumes {
			if v.Name == boxServiceCAVolume {
				Expect(v.Secret.SecretName).To(Equal(bootstrapSecretName(c)))
				Expect(v.Secret.Items).To(Equal([]corev1.KeyToPath{{Key: BoxServiceCAKey, Path: tlsCAKey}}),
					"the pod reads more of its bootstrap Secret than the authority")
			}
		}
		Expect(pod.Containers[0].VolumeMounts).To(ContainElement(HaveField("MountPath", boxServiceCADir)))
		Expect(pod.Containers[0].Env).To(ContainElement(corev1.EnvVar{Name: envSSLCertDir, Value: systemCertDir + ":" + boxServiceCADir}))

		policy := &networkingv1.NetworkPolicy{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: c.Status.Namespaces.Workload, Name: networkPolicyName(c)}, policy)).
			To(Succeed())
		Expect(policy.Spec.Egress).To(ContainElement(SatisfyAll(
			HaveField("Ports", ContainElement(HaveField("Port", HaveValue(Equal(intstr.FromInt32(8443)))))),
			HaveField("To", ContainElement(HaveField("NamespaceSelector", HaveValue(HaveField("MatchLabels",
				HaveKeyWithValue(corev1.LabelMetadataName, service)))))),
		)), "the engine pods may not reach the service")
	})

	byService := map[string]string{managedByLabel: boxaccount.ManagedBy}
	// boxPod is a pod of the service's in the boxes namespace, as the
	// namespace's restricted Pod Security level admits it.
	boxPod := func(boxes, name string) *corev1.Pod {
		return &corev1.Pod{Namespace: boxes, Name: name, Labels: byService, Spec: corev1.PodSpec{
			SecurityContext: &corev1.PodSecurityContext{RunAsNonRoot: new(true),
				SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault}},
			Containers: []corev1.Container{{Name: "box", Image: boxImage,
				SecurityContext: &corev1.SecurityContext{AllowPrivilegeEscalation: new(false),
					Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}}},
		}}
	}
	// stopNamingTheService has the class name no box service.
	stopNamingTheService := func(class *crewletaiv1alpha1.EngineClass) {
		GinkgoHelper()
		latest := &crewletaiv1alpha1.EngineClass{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(class), latest)).To(Succeed())
		latest.Spec.BoxService = crewletaiv1alpha1.BoxServiceSettings{}
		Expect(k8sClient.Update(ctx, latest)).To(Succeed())
	}
	// grantRecord is the boxes namespace's record of a box service's grant.
	grantRecord := func(boxes string) string {
		GinkgoHelper()
		ns := &corev1.Namespace{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Name: boxes}, ns)).To(Succeed())
		return ns.Annotations[boxServiceGrantAnnotation]
	}

	It("removes the service's boxes from the boxes namespace once the class stops naming it", func() {
		class := boxServiceClass()
		c := reconciled(newBoxCompany(class.Name))
		DeferCleanup(func() { release(c) })
		boxes := c.Status.Namespaces.Boxes
		box := boxPod(boxes, "box-1")
		env := &corev1.Secret{Namespace: boxes, Name: "box-1-env", Labels: byService}
		kept := &corev1.Secret{Namespace: boxes, Name: "kept-by-another",
			Labels: map[string]string{managedByLabel: "another-controller"}}
		for _, obj := range []client.Object{box, env, kept} {
			Expect(k8sClient.Create(ctx, obj)).To(Succeed())
		}

		latest := &crewletaiv1alpha1.EngineClass{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(class), latest)).To(Succeed())
		latest.Spec.BoxService = crewletaiv1alpha1.BoxServiceSettings{}
		Expect(k8sClient.Update(ctx, latest)).To(Succeed())
		c = reconciled(c)
		for _, obj := range []client.Object{box, env, &rbacv1.RoleBinding{Namespace: boxes, Name: boxServiceBindingName}} {
			err := k8sClient.Get(ctx, client.ObjectKeyFromObject(obj), obj)
			Expect(apierrors.IsNotFound(err)).To(BeTrue(), "%s is left in the boxes namespace (err=%v)", obj.GetName(), err)
		}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(kept), kept)).To(Succeed(), "a Secret of another's is gone")
		Expect(meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionBoxServiceReported)).To(BeNil())
	})

	It("withdraws a grant whose reconciles never got past it once the class stops naming the service", func() {
		class := boxServiceClass()
		// A Secret of the authorities' name the operator did not make holds
		// every reconcile at the certificate, after the grant.
		foreign := &corev1.Secret{Namespace: operatorNamespace, Name: boxServiceCAName(&class.Spec.BoxService)}
		Expect(k8sClient.Create(ctx, foreign)).To(Succeed())
		DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, foreign))).To(Succeed()) })
		c := reconciled(newBoxCompany(class.Name))
		DeferCleanup(func() { release(c) })
		boxes := c.Status.Namespaces.Boxes
		Expect(boxes).NotTo(BeEmpty())
		Expect(meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionBoxServiceReported)).To(BeNil(),
			"the reconcile got as far as the report")
		binding := &rbacv1.RoleBinding{Namespace: boxes, Name: boxServiceBindingName}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(binding), binding)).To(Succeed())
		ns := &corev1.Namespace{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Name: boxes}, ns)).To(Succeed())
		Expect(ns.Annotations).To(HaveKeyWithValue(boxServiceGrantAnnotation, service+"/"+class.Spec.BoxService.ServiceName))

		latest := &crewletaiv1alpha1.EngineClass{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(class), latest)).To(Succeed())
		latest.Spec.BoxService = crewletaiv1alpha1.BoxServiceSettings{}
		Expect(k8sClient.Update(ctx, latest)).To(Succeed())
		c = reconciled(c)
		err := k8sClient.Get(ctx, client.ObjectKeyFromObject(binding), binding)
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "the service keeps its grant without the class naming it (err=%v)", err)
		Expect(k8sClient.Get(ctx, client.ObjectKey{Name: boxes}, ns)).To(Succeed())
		Expect(ns.Annotations).NotTo(HaveKey(boxServiceGrantAnnotation), "the withdrawn grant is still recorded")
	})

	It("keeps the grant's record and says so until everything the service was granted and made is gone", func() {
		class := boxServiceClass()
		c := reconciled(newBoxCompany(class.Name))
		DeferCleanup(func() { release(c) })
		boxes := c.Status.Namespaces.Boxes
		// A finalizer holds the pod, as a node holds one while its box stops.
		held := boxPod(boxes, "box-held")
		held.Finalizers = []string{"example.com/hold"}
		Expect(k8sClient.Create(ctx, held)).To(Succeed())
		letGo := func() {
			GinkgoHelper()
			if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(held), held); apierrors.IsNotFound(err) {
				return
			}
			held.Finalizers = nil
			Expect(client.IgnoreNotFound(k8sClient.Update(ctx, held))).To(Succeed())
		}
		DeferCleanup(letGo)

		stopNamingTheService(class)
		result, err := newReconciler().Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.RequeueAfter).To(And(BeNumerically(">", 0), BeNumerically("<=", boxServiceWithdrawPoll)),
			"a withdrawal still under way is not looked at again soon")
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), c)).To(Succeed())
		err = k8sClient.Get(ctx, client.ObjectKey{Namespace: boxes, Name: boxServiceBindingName}, &rbacv1.RoleBinding{})
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "the grant is kept while the pod stops (err=%v)", err)
		Expect(grantRecord(boxes)).To(Equal(service+"/"+class.Spec.BoxService.ServiceName),
			"the grant's record is gone while a pod the service made is still there")
		reported := meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionBoxServiceReported)
		Expect(reported).NotTo(BeNil(), "the Company does not say its withdrawal is under way")
		Expect(reported.Status).To(Equal(metav1.ConditionFalse))
		Expect(reported.Reason).To(Equal(crewletaiv1alpha1.ReasonBoxServiceNotWithdrawn))
		Expect(reported.Message).To(ContainSubstring("still there: Pod box-held."))

		letGo()
		c = reconciled(c)
		Expect(grantRecord(boxes)).To(BeEmpty(), "the grant's record outlives everything it granted")
		Expect(meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionBoxServiceReported)).To(BeNil())
	})

	It("keeps the grant and its record, and says so, while it may not remove the grant", func() {
		class := boxServiceClass()
		c := reconciled(newBoxCompany(class.Name))
		DeferCleanup(func() { release(c) })
		boxes := c.Status.Namespaces.Boxes
		stopNamingTheService(class)

		watching, err := client.NewWithWatch(cfg, client.Options{Scheme: k8sClient.Scheme()})
		Expect(err).NotTo(HaveOccurred())
		forbidden := newReconciler()
		forbidden.APIReader = interceptor.NewClient(watching, interceptor.Funcs{
			Get: func(ctx context.Context, cl client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if m, ok := obj.(*metav1.PartialObjectMetadata); ok && m.GroupVersionKind().Kind == "RoleBinding" {
					return apierrors.NewForbidden(rbacv1.Resource("rolebindings"), key.Name,
						errors.New("the manager has no box service rights"))
				}
				return cl.Get(ctx, key, obj, opts...)
			},
		})
		result, err := forbidden.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.RequeueAfter).To(And(BeNumerically(">", 0), BeNumerically("<=", forbiddenRetry)),
			"a withdrawal the operator may not make is not tried again")
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), c)).To(Succeed())
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: boxes, Name: boxServiceBindingName}, &rbacv1.RoleBinding{})).
			To(Succeed(), "the grant is gone though its read was forbidden")
		Expect(grantRecord(boxes)).NotTo(BeEmpty(), "the record of a grant the operator may not remove is gone")
		reported := meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionBoxServiceReported)
		Expect(reported).NotTo(BeNil(), "the Company does not say its grant could not be withdrawn")
		Expect(reported.Status).To(Equal(metav1.ConditionFalse))
		Expect(reported.Reason).To(Equal(crewletaiv1alpha1.ReasonBoxServiceNotWithdrawn))
		Expect(reported.Message).To(ContainSubstring("may not remove"))

		By("finishing once the operator may")
		c = reconciled(c)
		err = k8sClient.Get(ctx, client.ObjectKey{Namespace: boxes, Name: boxServiceBindingName}, &rbacv1.RoleBinding{})
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "the service keeps its grant without the class naming it (err=%v)", err)
		Expect(grantRecord(boxes)).To(BeEmpty())
		Expect(meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionBoxServiceReported)).To(BeNil())
	})

	It("reads no grant for a company whose class never named a service", func() {
		class := boxServiceClass()
		latest := &crewletaiv1alpha1.EngineClass{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(class), latest)).To(Succeed())
		latest.Spec.BoxService = crewletaiv1alpha1.BoxServiceSettings{}
		Expect(k8sClient.Update(ctx, latest)).To(Succeed())
		c := newBoxCompany(class.Name)
		DeferCleanup(func() { release(c) })

		watching, err := client.NewWithWatch(cfg, client.Options{Scheme: k8sClient.Scheme()})
		Expect(err).NotTo(HaveOccurred())
		// Once the boxes namespace exists, the cache answers whether it holds
		// a grant: the API server is asked nothing of it on every reconcile.
		var boxes string
		refusing := newReconciler()
		refusing.APIReader = interceptor.NewClient(watching, interceptor.Funcs{
			Get: func(ctx context.Context, cl client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				_, binding := obj.(*rbacv1.RoleBinding)
				m, partial := obj.(*metav1.PartialObjectMetadata)
				switch {
				case binding || partial && m.GroupVersionKind().Kind == "RoleBinding":
					return errors.New("a RoleBinding was read")
				case partial && m.GroupVersionKind().Kind == "Namespace" && boxes != "" && key.Name == boxes:
					return errors.New("the boxes namespace's grant record was read from the API server")
				}
				return cl.Get(ctx, key, obj, opts...)
			},
		})
		for range 3 {
			_, err := refusing.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
			Expect(err).NotTo(HaveOccurred())
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), c)).To(Succeed())
			boxes = c.Status.Namespaces.Boxes
		}
		Expect(boxes).NotTo(BeEmpty(), "the company has no boxes namespace to read a grant in")
	})

	It("copies the service's report of the company onto its status, and says when it stops", func() {
		class := boxServiceClass()
		c := reconciled(newBoxCompany(class.Name))
		DeferCleanup(func() { release(c) })
		reported := func(c *crewletaiv1alpha1.Company) *metav1.Condition {
			GinkgoHelper()
			cond := meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionBoxServiceReported)
			Expect(cond).NotTo(BeNil())
			return cond
		}
		Expect(reported(c).Reason).To(Equal(crewletaiv1alpha1.ReasonBoxServiceNotReporting))

		write := func(at time.Time, uid types.UID) {
			GinkgoHelper()
			data, err := json.Marshal(boxaccount.Report{UID: string(uid), ReportedAt: at, Boxes: 2,
				Paused: 1, MaxBoxes: 3, BoxesMade: 7, AtCapacity: 1, BoxSeconds: 4200})
			Expect(err).NotTo(HaveOccurred())
			cm := &corev1.ConfigMap{Namespace: service, Name: records + "." + boxCompany,
				Labels: map[string]string{boxaccount.ReportLabel: boxaccount.LabelValue},
				Data:   map[string]string{boxaccount.ReportKey: string(data)}}
			if err := k8sClient.Create(ctx, cm); apierrors.IsAlreadyExists(err) {
				Expect(k8sClient.Update(ctx, cm)).To(Succeed())
			} else {
				Expect(err).NotTo(HaveOccurred())
			}
		}
		write(time.Now(), "uid-of-an-earlier-company")
		c = reconciled(c)
		Expect(reported(c).Reason).To(Equal(crewletaiv1alpha1.ReasonBoxServiceNotReporting),
			"a report of an earlier Company of the name is copied")
		Expect(c.Status.BoxService.BoxesMade).To(BeNil())

		write(time.Now(), c.UID)
		c = reconciled(c)
		Expect(reported(c).Status).To(Equal(metav1.ConditionTrue))
		Expect(c.Status.BoxService.Boxes).To(HaveValue(BeEquivalentTo(2)))
		Expect(c.Status.BoxService.BoxesMade).To(HaveValue(BeEquivalentTo(7)))
		Expect(c.Status.BoxService.BoxSeconds).To(HaveValue(BeEquivalentTo(4200)))

		write(time.Now().Add(-10*time.Minute), c.UID)
		c = reconciled(c)
		Expect(reported(c).Status).To(Equal(metav1.ConditionFalse))
		Expect(reported(c).Reason).To(Equal(crewletaiv1alpha1.ReasonBoxServiceNotReporting))
		Expect(c.Status.BoxService.BoxesMade).To(HaveValue(BeEquivalentTo(7)), "the last report is dropped")

		latest := &crewletaiv1alpha1.EngineClass{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(class), latest)).To(Succeed())
		latest.Spec.BoxService = crewletaiv1alpha1.BoxServiceSettings{}
		Expect(k8sClient.Update(ctx, latest)).To(Succeed())
		c = reconciled(c)
		Expect(meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionBoxServiceReported)).To(BeNil())
		Expect(c.Status.BoxService).To(Equal(crewletaiv1alpha1.BoxServiceStatus{}))
		err := k8sClient.Get(ctx, client.ObjectKey{Namespace: c.Status.Namespaces.Boxes, Name: boxServiceBindingName}, &rbacv1.RoleBinding{})
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "the service keeps its grant without the class naming it (err=%v)", err)
	})

	It("replaces the engine's token once the service holds another, when its digest leaves the account", func() {
		class := boxServiceClass()
		c := served(reconciled(newBoxCompany(class.Name)))
		DeferCleanup(func() { release(c) })
		first := token(c).Annotations[boxServiceTokenIDAnno]
		Expect(first).NotTo(BeEmpty())

		secret := account()
		delete(secret.Data, boxaccount.DigestPrefix+first)
		Expect(k8sClient.Update(ctx, secret)).To(Succeed())
		c = reconciled(c)
		Expect(token(c).Annotations[boxServiceTokenIDAnno]).To(Equal(first),
			"the engine is given a new token before the service holds it")
		c = served(c)
		second := token(c).Annotations[boxServiceTokenIDAnno]
		Expect(second).NotTo(Equal(first))
		Expect(account().Data).To(HaveKey(boxaccount.DigestPrefix + second))

		Expect(k8sClient.Delete(ctx, account())).To(Succeed())
		c = served(reconciled(c))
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
