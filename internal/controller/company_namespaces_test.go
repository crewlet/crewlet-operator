package controller

import (
	"fmt"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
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
)

// The cluster network the specs' classes keep the engine from, and the
// workload namespace of the guards spec.
const (
	clusterCIDR   = "172.16.0.0/12"
	guardWorkload = "guard-orbit"
	guardBoxes    = "guard-orbit-box"
	nsCompany     = "orbit"
)

var _ = Describe("A class's per-company namespaces", func() {
	var records string

	BeforeEach(func() {
		ns := &corev1.Namespace{GenerateName: "records-"}
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
		records = ns.Name
	})

	// perCompanyClass creates a class whose companies each get two
	// namespaces named with prefix, and deletes it when the spec ends.
	perCompanyClass := func(prefix string, mutate ...func(*crewletaiv1alpha1.EngineClass)) *crewletaiv1alpha1.EngineClass {
		GinkgoHelper()
		class := &crewletaiv1alpha1.EngineClass{
			Name: strings.TrimSuffix(prefix, "-") + "-class",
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
						NamePrefix: prefix,
						Labels:     map[string]string{"example.com/group": "blue"},
						Workload: crewletaiv1alpha1.NamespaceGuards{
							Quota: corev1.ResourceList{corev1.ResourceRequestsCPU: resource.MustParse("4")},
							Containers: crewletaiv1alpha1.ContainerLimits{
								DefaultRequest: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m")},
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
			},
		}
		for _, m := range mutate {
			m(class)
		}
		Expect(k8sClient.Create(ctx, class)).To(Succeed())
		DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, class))).To(Succeed()) })
		return class
	}

	company := func(class string, mutate ...func(*crewletaiv1alpha1.Company)) *crewletaiv1alpha1.Company {
		GinkgoHelper()
		c := &crewletaiv1alpha1.Company{
			Namespace: records,
			Name:      nsCompany,
			Spec:      crewletaiv1alpha1.CompanySpec{CompanyName: "Orbit", EngineClassName: class},
		}
		for _, m := range mutate {
			m(c)
		}
		Expect(k8sClient.Create(ctx, c)).To(Succeed())
		return c
	}

	// reconciled reconciles the Company and returns it as it is now.
	reconciled := func(c *crewletaiv1alpha1.Company) *crewletaiv1alpha1.Company {
		GinkgoHelper()
		_, err := newReconciler().Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
		Expect(err).NotTo(HaveOccurred())
		got := &crewletaiv1alpha1.Company{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), got)).To(Succeed())
		return got
	}

	namespacesReady := func(c *crewletaiv1alpha1.Company) *metav1.Condition {
		GinkgoHelper()
		condition := meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionNamespacesReady)
		Expect(condition).NotTo(BeNil(), "the Company has no NamespacesReady condition")
		Expect(condition.ObservedGeneration).To(Equal(c.Generation))
		return condition
	}

	namespaceNamed := func(name string) *corev1.Namespace {
		GinkgoHelper()
		ns := &corev1.Namespace{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Name: name}, ns)).To(Succeed())
		return ns
	}

	// release deletes the Company and reconciles it until it is gone,
	// standing in for the garbage collector envtest does not run.
	release := func(c *crewletaiv1alpha1.Company) {
		GinkgoHelper()
		Expect(k8sClient.Delete(ctx, c)).To(Succeed())
		for range 10 {
			_, err := newReconciler().Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
			Expect(err).NotTo(HaveOccurred())
			sts := &appsv1.StatefulSet{}
			err = k8sClient.Get(ctx, client.ObjectKey{Namespace: c.Namespace, Name: dataStatefulSetName(c)}, sts)
			if err == nil && sts.DeletionTimestamp != nil {
				sts.Finalizers = nil
				Expect(k8sClient.Update(ctx, sts)).To(Succeed())
			}
			if apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), &crewletaiv1alpha1.Company{})) {
				return
			}
		}
		Fail("the Company was never released")
	}

	It("creates both namespaces with their guards and reports them", func() {
		class := perCompanyClass("guard-")
		got := reconciled(company(class.Name))

		Expect(got.Status.Namespaces).To(Equal(crewletaiv1alpha1.CompanyNamespacesStatus{
			Workload: guardWorkload, Boxes: guardBoxes,
		}))
		condition := namespacesReady(got)
		Expect(condition.Status).To(Equal(metav1.ConditionTrue))
		Expect(condition.Reason).To(Equal(crewletaiv1alpha1.ReasonNamespacesGuarded))

		for name, component := range map[string]string{guardWorkload: "workload", guardBoxes: "boxes"} {
			ns := namespaceNamed(name)
			Expect(ns.Labels).To(HaveKeyWithValue("pod-security.kubernetes.io/enforce", "restricted"))
			Expect(ns.Labels).To(HaveKeyWithValue("pod-security.kubernetes.io/enforce-version", "latest"))
			Expect(ns.Labels).To(HaveKeyWithValue("pod-security.kubernetes.io/warn", "restricted"))
			Expect(ns.Labels).To(HaveKeyWithValue("pod-security.kubernetes.io/audit", "restricted"))
			Expect(ns.Labels).To(HaveKeyWithValue("example.com/group", "blue"))
			Expect(ns.Labels).To(HaveKeyWithValue("app.kubernetes.io/component", component))
			Expect(ns.Labels).To(HaveKeyWithValue(crewletaiv1alpha1.CompanyLabel, nsCompany))
			Expect(ns.Labels).To(HaveKeyWithValue(crewletaiv1alpha1.CompanyNamespaceLabel, records))
			Expect(ns.Labels).To(HaveKeyWithValue(managedByLabel, FieldOwner))
		}

		quota := &corev1.ResourceQuota{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: guardWorkload, Name: namespaceGuardName}, quota)).To(Succeed())
		Expect(quota.Spec.Hard).To(HaveKeyWithValue(corev1.ResourceRequestsCPU, resource.MustParse("4")))
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: guardBoxes, Name: namespaceGuardName}, quota)).To(Succeed())
		Expect(quota.Spec.Hard).To(HaveKeyWithValue(corev1.ResourcePods, resource.MustParse("8")))

		limits := &corev1.LimitRange{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: guardWorkload, Name: namespaceGuardName}, limits)).To(Succeed())
		Expect(limits.Spec.Limits).To(HaveLen(1))
		Expect(limits.Spec.Limits[0].Type).To(Equal(corev1.LimitTypeContainer))
		Expect(limits.Spec.Limits[0].DefaultRequest).To(HaveKeyWithValue(corev1.ResourceCPU, resource.MustParse("100m")))
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: guardBoxes, Name: namespaceGuardName}, limits)).To(Succeed())
		Expect(limits.Spec.Limits[0].Max).To(HaveKeyWithValue(corev1.ResourceMemory, resource.MustParse("2Gi")))
	})

	It("denies in the workload namespace whatever the engine's policies do not admit, and admits boxes to its public port", func() {
		class := perCompanyClass("wl-")
		reconciled(company(class.Name))

		deny := &networkingv1.NetworkPolicy{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: "wl-orbit", Name: defaultDenyName}, deny)).To(Succeed())
		Expect(deny.Spec.PodSelector).To(Equal(metav1.LabelSelector{}))
		Expect(deny.Spec.PolicyTypes).To(ConsistOf(networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress))
		Expect(deny.Spec.Ingress).To(BeEmpty())
		Expect(deny.Spec.Egress).To(BeEmpty())

		admit := &networkingv1.NetworkPolicy{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: "wl-orbit", Name: boxesToEngineName}, admit)).To(Succeed())
		Expect(admit.Spec.PodSelector.MatchLabels).To(Equal(selectorFor(&crewletaiv1alpha1.Company{Name: nsCompany}, componentData)))
		Expect(admit.Spec.PolicyTypes).To(ConsistOf(networkingv1.PolicyTypeIngress))
		Expect(ingressRules(admit)).To(Equal([]string{fromNamespaces(int(render.PublicPort), "wl-orbit-box")}))
	})

	It("lets boxes reach DNS, their engine's public port and the egress path alone, and admits nothing to them", func() {
		class := perCompanyClass("bx-")
		reconciled(company(class.Name))

		policy := &networkingv1.NetworkPolicy{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: "bx-orbit-box", Name: boxesPolicyName}, policy)).To(Succeed())
		Expect(policy.Spec.PodSelector).To(Equal(metav1.LabelSelector{}))
		Expect(policy.Spec.PolicyTypes).To(ConsistOf(networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress))
		Expect(policy.Spec.Ingress).To(BeEmpty())
		engine := selectorText(&metav1.LabelSelector{MatchLabels: selectorFor(&crewletaiv1alpha1.Company{Name: nsCompany}, componentData)})
		workload := selectorText(&metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{
			Key: corev1.LabelMetadataName, Operator: metav1.LabelSelectorOpIn, Values: []string{"bx-orbit"},
		}}})
		Expect(egressRules(policy)).To(Equal([]string{
			"ports UDP/53 TCP/53",
			fmt.Sprintf("ports TCP/%d", render.PublicPort),
			fmt.Sprintf("to pods {%s} in namespaces {%s}", engine, workload),
			"to 0.0.0.0/0 except [169.254.169.254/32 " + clusterCIDR + "]",
			"to ::/0 except [fd00:ec2::254/128]",
		}))
	})

	It("holds boxes to their own egress when the class gives one", func() {
		class := perCompanyClass("own-", func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Boxes.Egress = crewletaiv1alpha1.NetworkPolicyEgress{
				ExceptCIDRs: []string{"0.0.0.0/1", "128.0.0.0/1"},
				To: []crewletaiv1alpha1.NetworkPolicyPeer{{
					NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "egress"}},
				}},
			}
		})
		reconciled(company(class.Name))

		policy := &networkingv1.NetworkPolicy{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: "own-orbit-box", Name: boxesPolicyName}, policy)).To(Succeed())
		rules := egressRules(policy)
		Expect(rules).To(ContainElement("to 0.0.0.0/0 except [169.254.169.254/32 0.0.0.0/1 128.0.0.0/1]"))
		Expect(rules).To(ContainElement(fmt.Sprintf("to pods {%s} in namespaces {%s}", selectorText(nil),
			selectorText(&metav1.LabelSelector{MatchLabels: map[string]string{corev1.LabelMetadataName: "egress"}}))))
		Expect(rules).NotTo(ContainElement(ContainSubstring(clusterCIDR)), "the engine's egress applies only when the boxes have none")
	})

	It("never adopts a namespace of the name that it did not create for the Company", func() {
		class := perCompanyClass("taken-")
		Expect(k8sClient.Create(ctx, &corev1.Namespace{Name: "taken-orbit-box"})).To(Succeed())
		got := reconciled(company(class.Name))

		condition := namespacesReady(got)
		Expect(condition.Status).To(Equal(metav1.ConditionFalse))
		Expect(condition.Reason).To(Equal(crewletaiv1alpha1.ReasonNamespaceTaken))
		Expect(condition.Message).To(ContainSubstring("taken-orbit-box"))
		Expect(got.Status.Namespaces).To(BeZero())
		ready := meta.FindStatusCondition(got.Status.Conditions, crewletaiv1alpha1.ConditionReady)
		Expect(ready.Status).To(Equal(metav1.ConditionFalse))
		Expect(ready.Reason).To(Equal(crewletaiv1alpha1.ReasonNamespaceTaken))

		theirs := namespaceNamed("taken-orbit-box")
		Expect(theirs.Labels).NotTo(HaveKey(managedByLabel))
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx,
			client.ObjectKey{Namespace: "taken-orbit-box", Name: namespaceGuardName}, &corev1.ResourceQuota{}))).To(BeTrue())
	})

	It("never adopts another Company's namespace of the same name", func() {
		class := perCompanyClass("shared-")
		reconciled(company(class.Name))
		other := &corev1.Namespace{GenerateName: "records-"}
		Expect(k8sClient.Create(ctx, other)).To(Succeed())
		twin := &crewletaiv1alpha1.Company{
			Namespace: other.Name,
			Name:      nsCompany,
			Spec:      crewletaiv1alpha1.CompanySpec{CompanyName: "Orbit", EngineClassName: class.Name},
		}
		Expect(k8sClient.Create(ctx, twin)).To(Succeed())

		condition := namespacesReady(reconciled(twin))
		Expect(condition.Status).To(Equal(metav1.ConditionFalse))
		Expect(condition.Reason).To(Equal(crewletaiv1alpha1.ReasonNamespaceTaken))
		Expect(namespaceNamed("shared-orbit").Labels).To(HaveKeyWithValue(crewletaiv1alpha1.CompanyNamespaceLabel, records))
	})

	It("waits for a namespace that is still being deleted", func() {
		class := perCompanyClass("term-")
		c := company(class.Name)
		reconciled(c)
		Expect(k8sClient.Delete(ctx, namespaceNamed("term-orbit-box"))).To(Succeed())

		got := reconciled(c)
		condition := namespacesReady(got)
		Expect(condition.Status).To(Equal(metav1.ConditionFalse))
		Expect(condition.Reason).To(Equal(crewletaiv1alpha1.ReasonNamespaceTerminating))
		Expect(got.Status.Namespaces).To(BeZero())
	})

	It("takes back a guard someone changed", func() {
		class := perCompanyClass("heal-")
		c := company(class.Name)
		reconciled(c)
		quota := &corev1.ResourceQuota{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: "heal-orbit", Name: namespaceGuardName}, quota)).To(Succeed())
		quota.Spec.Hard = corev1.ResourceList{corev1.ResourceRequestsCPU: resource.MustParse("400")}
		Expect(k8sClient.Update(ctx, quota)).To(Succeed())
		Expect(k8sClient.Delete(ctx, &networkingv1.NetworkPolicy{Namespace: "heal-orbit-box", Name: boxesPolicyName})).To(Succeed())

		reconciled(c)
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(quota), quota)).To(Succeed())
		Expect(quota.Spec.Hard).To(HaveKeyWithValue(corev1.ResourceRequestsCPU, resource.MustParse("4")))
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: "heal-orbit-box", Name: boxesPolicyName}, &networkingv1.NetworkPolicy{})).To(Succeed())
	})

	It("reports no namespaces under a class that does not create them", func() {
		class := perCompanyClass("off-")
		c := company(class.Name)
		Expect(namespacesReady(reconciled(c)).Status).To(Equal(metav1.ConditionTrue))
		updateLive(class, func(ec *crewletaiv1alpha1.EngineClass) {
			ec.Spec.Namespaces = crewletaiv1alpha1.CompanyNamespaces{Mode: crewletaiv1alpha1.CompanyNamespacesShared}
		})

		got := reconciled(c)
		Expect(meta.FindStatusCondition(got.Status.Conditions, crewletaiv1alpha1.ConditionNamespacesReady)).To(BeNil())
		Expect(got.Status.Namespaces).To(BeZero())
		Expect(namespaceNamed("off-orbit").DeletionTimestamp).To(BeNil(), "the namespaces stay until the Company is deleted")
	})

	It("deletes both namespaces with the Company under deletionPolicy Delete", func() {
		class := perCompanyClass("del-")
		c := company(class.Name, func(c *crewletaiv1alpha1.Company) {
			c.Spec.DeletionPolicy = crewletaiv1alpha1.DeletionPolicyDelete
		})
		reconciled(c)
		release(c)

		Expect(namespaceNamed("del-orbit").DeletionTimestamp).NotTo(BeNil())
		Expect(namespaceNamed("del-orbit-box").DeletionTimestamp).NotTo(BeNil())
	})

	It("keeps the workload namespace under deletionPolicy Retain, for the Company created again", func() {
		class := perCompanyClass("ret-")
		c := company(class.Name, func(c *crewletaiv1alpha1.Company) {
			c.Spec.DeletionPolicy = crewletaiv1alpha1.DeletionPolicyRetain
		})
		reconciled(c)
		release(c)

		Expect(namespaceNamed("ret-orbit").DeletionTimestamp).To(BeNil())
		Expect(namespaceNamed("ret-orbit-box").DeletionTimestamp).NotTo(BeNil())

		again := company(class.Name)
		condition := namespacesReady(reconciled(again))
		Expect(condition.Reason).To(Equal(crewletaiv1alpha1.ReasonNamespaceTerminating), "the boxes namespace is still being deleted")
	})
})
