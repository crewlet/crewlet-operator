package controller

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	admissionv1 "k8s.io/api/admission/v1"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	rbacv1ac "k8s.io/client-go/applyconfigurations/rbac/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// The cluster network the box pods specs' classes keep boxes from, the API
// server endpoint they admit, and the Company each spec creates.
const (
	clusterCIDR      = "172.16.0.0/12"
	apiServerCIDR    = "10.96.0.1/32"
	boxedCompany     = "orbit"
	boxedCompanyName = "Orbit"
)

var _ = Describe("A Company's box pods", func() {
	var namespace string

	BeforeEach(func() {
		ns := &corev1.Namespace{GenerateName: "boxes-"}
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
		namespace = ns.Name
	})

	// boxPodsClass creates a class with box pods, the default size and
	// ceiling every box is given, a quota of 8 box pods and the API server
	// endpoints of a kind cluster, and deletes it when the spec ends.
	boxedClass := func(mutate ...func(*crewletaiv1alpha1.EngineClass)) *crewletaiv1alpha1.EngineClass {
		GinkgoHelper()
		class := &crewletaiv1alpha1.EngineClass{
			Name: namespace,
			Spec: crewletaiv1alpha1.EngineClassSpec{
				Engine: crewletaiv1alpha1.EngineSettings{Image: engineImageV020},
				Data: crewletaiv1alpha1.DataPodSettings{
					Storage: crewletaiv1alpha1.DataStorage{Size: new(resource.MustParse("16Gi"))},
				},
				NetworkPolicy: crewletaiv1alpha1.NetworkPolicySettings{
					Mode: crewletaiv1alpha1.NetworkPolicyIsolated,
					Egress: crewletaiv1alpha1.NetworkPolicyEgress{
						ExceptCIDRs: []string{clusterCIDR},
						To: []crewletaiv1alpha1.NetworkPolicyPeer{{
							NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{corev1.LabelMetadataName: "models"}},
						}},
					},
				},
				BoxPods: crewletaiv1alpha1.BoxPodsSettings{
					Image:            "registry.example.com/crewlet-box@sha256:" + strings.Repeat("b", 64),
					RuntimeClassName: "gvisor",
					APIServer:        crewletaiv1alpha1.BoxPodsAPIServer{CIDRs: []string{apiServerCIDR}, Port: 6443},
					Size: crewletaiv1alpha1.BoxPodSize{
						Default: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("125m"), corev1.ResourceMemory: resource.MustParse("1Gi")},
						Ceiling: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("8"), corev1.ResourceMemory: resource.MustParse("16Gi")},
					},
					Quota: corev1.ResourceList{corev1.ResourcePods: resource.MustParse("8")},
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
			Namespace: namespace,
			Name:      boxedCompany,
			Spec:      crewletaiv1alpha1.CompanySpec{CompanyName: boxedCompanyName, EngineClassName: class},
		}
		for _, m := range mutate {
			m(c)
		}
		Expect(k8sClient.Create(ctx, c)).To(Succeed())
		return c
	}
	// reconciledBy reconciles the Company with r and returns it as it is now.
	// Where the engine's first grant waits for the box shape to settle
	// (boxGuardsSettle), a reconciler of r's clients whose clock is past it
	// makes the grant, and r reconciles again, so that a spec sees what r
	// makes of a Company whose shape has settled; the spec of the wait
	// reconciles by itself.
	reconciledBy := func(r *CompanyReconciler, c *crewletaiv1alpha1.Company) *crewletaiv1alpha1.Company {
		GinkgoHelper()
		reconcileWith := func(r *CompanyReconciler) *crewletaiv1alpha1.Company {
			_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
			Expect(err).NotTo(HaveOccurred())
			got := &crewletaiv1alpha1.Company{}
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), got)).To(Succeed())
			return got
		}
		got := reconcileWith(r)
		open := meta.FindStatusCondition(got.Status.Conditions, crewletaiv1alpha1.ConditionBoxesOpen)
		if open == nil || open.Reason != crewletaiv1alpha1.ReasonBoxGuardsSettling {
			return got
		}
		shape := &corev1.ConfigMap{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: c.Namespace, Name: boxShapeName}, shape)).To(Succeed())
		settled := newReconciler()
		settled.Client, settled.APIReader = r.Client, r.APIReader
		settled.Clock = func() time.Time { return shape.CreationTimestamp.Add(boxGuardsSettle) }
		reconcileWith(settled)
		return reconcileWith(r)
	}
	reconciled := func(c *crewletaiv1alpha1.Company) *crewletaiv1alpha1.Company {
		GinkgoHelper()
		return reconciledBy(newReconciler(), c)
	}
	// withLimit gives a Company a box limit of pods that expires at expires,
	// with one ceiling for its members.
	withLimit := func(pods int64, expires metav1.Time) func(*crewletaiv1alpha1.Company) {
		return func(c *crewletaiv1alpha1.Company) {
			c.Spec.BoxLimit = crewletaiv1alpha1.BoxLimit{Pods: new(pods), ExpiresAt: &expires,
				Ceilings: []crewletaiv1alpha1.BoxLimitCeiling{{Name: "compute", Limit: "900", Spent: "300"}}}
		}
	}
	// at is a reconciler whose clock is t.
	at := func(t time.Time) *CompanyReconciler {
		r := newReconciler()
		r.Clock = func() time.Time { return t }
		return r
	}
	boxesOpenOf := func(c *crewletaiv1alpha1.Company) *metav1.Condition {
		GinkgoHelper()
		condition := meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionBoxesOpen)
		Expect(condition).NotTo(BeNil(), "the Company has no BoxesOpen condition")
		return condition
	}
	quotaOf := func() *corev1.ResourceQuota {
		GinkgoHelper()
		quota := &corev1.ResourceQuota{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: boxesQuotaName}, quota)).To(Succeed())
		return quota
	}
	quotaPods := func() string {
		GinkgoHelper()
		pods := quotaOf().Spec.Hard[corev1.ResourcePods]
		return pods.String()
	}
	noEngine := func(c *crewletaiv1alpha1.Company) {
		GinkgoHelper()
		err := k8sClient.Get(ctx, client.ObjectKey{Namespace: c.Namespace, Name: dataStatefulSetName(c)}, &appsv1.StatefulSet{})
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "the engine runs although it cannot start its boxes")
	}
	// release deletes the Company and reconciles it until it is gone,
	// standing in for the garbage collector envtest does not run.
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

	// Mutation: grant the engine before the shape is written, scope the
	// quota to every pod, bind another subject, or leave the engine's own
	// policy closed to the boxes, and this fails.
	It("keeps the box pods' guards in the Company's namespace, grants the engine there, and gives its pods the token and addresses to start boxes with", func() {
		class := boxedClass()
		got := reconciled(company(class.Name))
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonNoLimit))

		binding := &rbacv1.RoleBinding{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: BoxEngineRole}, binding)).To(Succeed())
		Expect(binding.RoleRef).To(Equal(rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: BoxEngineRole}))
		Expect(binding.Subjects).To(Equal([]rbacv1.Subject{{
			Kind: rbacv1.ServiceAccountKind, Name: serviceAccountName(got), Namespace: namespace,
		}}))
		Expect(metav1.IsControlledBy(binding, got)).To(BeTrue())
		shape := &corev1.ConfigMap{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: boxShapeName}, shape)).To(Succeed())
		Expect(shape.Data).To(Equal(render.BoxShape(class, serviceAccountName(got), false)))
		Expect(shape.Data).To(HaveKeyWithValue(render.BoxShapeEngine, serviceAccountName(got)))
		Expect(metav1.IsControlledBy(shape, got)).To(BeTrue())
		quota := quotaOf()
		Expect(quota.Spec.Scopes).To(Equal([]corev1.ResourceQuotaScope{corev1.ResourceQuotaScopeTerminating}),
			"the quota counts the engine's own pods")
		Expect(quotaPods()).To(Equal("8"))
		Expect(metav1.IsControlledBy(quota, got)).To(BeTrue())

		set := &appsv1.StatefulSet{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: dataStatefulSetName(got)}, set)).To(Succeed())
		pod := set.Spec.Template.Spec
		Expect(pod.ActiveDeadlineSeconds).To(BeNil(), "the box pods' quota would count the engine")
		Expect(pod.AutomountServiceAccountToken).To(HaveValue(BeFalse()))
		volume := pod.Volumes[slices.IndexFunc(pod.Volumes, func(v corev1.Volume) bool { return v.Name == kubeAPIAccessVolume })]
		Expect(volume.Projected).NotTo(BeNil())
		Expect(volume.Projected.Sources).To(HaveLen(3))
		Expect(volume.Projected.Sources[0].ServiceAccountToken).To(Equal(&corev1.ServiceAccountTokenProjection{
			Path: kubeAPITokenPath, ExpirationSeconds: new(int64(kubeAPITokenSeconds)),
		}))
		Expect(volume.Projected.Sources[1].ConfigMap.Name).To(Equal(kubeRootCAConfigMap))
		Expect(volume.Projected.Sources[2].DownwardAPI.Items[0].FieldRef.FieldPath).To(Equal("metadata.namespace"))
		Expect(pod.Containers[0].VolumeMounts).To(ContainElement(corev1.VolumeMount{
			Name: kubeAPIAccessVolume, MountPath: kubeAPIAccessDir, ReadOnly: true,
		}))
		Expect(pod.Containers[0].Env).To(ContainElement(corev1.EnvVar{Name: envBridgeURL, Value: boxEngineURL(got)}))

		boxes := selectorText(&metav1.LabelSelector{MatchLabels: boxLabels})
		engine := &networkingv1.NetworkPolicy{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: networkPolicyName(got)}, engine)).To(Succeed())
		Expect(egressRules(engine)).To(ContainElements("ports TCP/6443", "to "+apiServerCIDR+" except []"))
		Expect(egressRules(engine)).NotTo(ContainElement("to pods {"+boxes+"} in the policy's namespace"),
			"the engine drives its boxes through the API server, never by connecting to one")
		Expect(ingressRules(engine)).To(ContainElement(
			fmt.Sprintf("TCP/%d from pods {%s} in the policy's namespace", render.PublicPort, boxes)))

		admit := &networkingv1.NetworkPolicy{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: boxesPolicyName}, admit)).To(Succeed())
		Expect(metav1.IsControlledBy(admit, got)).To(BeTrue())
		Expect(admit.Spec.PodSelector).To(Equal(metav1.LabelSelector{MatchLabels: boxLabels,
			MatchExpressions: []metav1.LabelSelectorRequirement{{Key: boxForLabel, Operator: metav1.LabelSelectorOpNotIn,
				Values: []string{boxForQuestion}}}}), "a pod may do what any policy that selects it allows")
		Expect(admit.Spec.PolicyTypes).To(ConsistOf(networkingv1.PolicyTypeEgress, networkingv1.PolicyTypeIngress))
		Expect(ingressRules(admit)).To(BeEmpty(), "nothing connects to a box, its engine included")
		Expect(egressRules(admit)).To(Equal([]string{
			"ports UDP/53 TCP/53",
			"to pods {k8s-app=kube-dns} in namespaces {" + corev1.LabelMetadataName + "=kube-system}",
			fmt.Sprintf("ports TCP/%d", render.PublicPort),
			"to pods {" + selectorText(&metav1.LabelSelector{MatchLabels: selectorFor(got, componentData)}) + "} in the policy's namespace",
			"to 0.0.0.0/0 except [" + metadataIPv4 + " " + clusterCIDR + " " + apiServerCIDR + "]",
		}), "a box reaches another box, the engine's other ports, the API server or the class's egress.to")

		closed := &networkingv1.NetworkPolicy{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: questionPolicyName}, closed)).To(Succeed())
		Expect(metav1.IsControlledBy(closed, got)).To(BeTrue())
		Expect(closed.Spec.PodSelector).To(Equal(metav1.LabelSelector{MatchLabels: map[string]string{
			managedByLabel: boxManagedBy, componentLabel: boxComponent, boxForLabel: boxForQuestion}}))
		Expect(closed.Spec.PolicyTypes).To(ConsistOf(networkingv1.PolicyTypeEgress, networkingv1.PolicyTypeIngress))
		Expect(append(ingressRules(closed), egressRules(closed)...)).To(BeEmpty(), "Ask Crewlet's box reaches nothing")
	})

	// Mutation: bind the engine as soon as the shape is written, or wait
	// again once the engine is bound, and this fails.
	// Mutation: name the homes' class in the shape or the document before it
	// is found fit, count the data claims of the class twice, or keep the
	// homes' quota and condition once the class drops its homes, and this
	// fails.
	It("keeps the homes' quota, and names their class to the engine only while it binds at the first pod and deletes what it releases", func() {
		wait, now := storagev1.VolumeBindingWaitForFirstConsumer, storagev1.VolumeBindingImmediate
		reclaim := corev1.PersistentVolumeReclaimDelete
		fits := &storagev1.StorageClass{Name: namespace + "-homes", Provisioner: testProvisioner,
			VolumeBindingMode: &wait, ReclaimPolicy: &reclaim}
		early := &storagev1.StorageClass{Name: namespace + "-early", Provisioner: testProvisioner,
			VolumeBindingMode: &now, ReclaimPolicy: &reclaim}
		for _, sc := range []*storagev1.StorageClass{fits, early} {
			Expect(k8sClient.Create(ctx, sc)).To(Succeed())
			DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, sc))).To(Succeed()) })
		}
		// The data volume of the homes' class, made before the homes' quota
		// exists: envtest computes no quota's usage, so its admission would
		// refuse a claim made after.
		data := &corev1.PersistentVolumeClaim{Namespace: namespace, Name: dataVolume + "-" + boxedCompany + "-data-0",
			Spec: corev1.PersistentVolumeClaimSpec{StorageClassName: &fits.Name,
				AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
				Resources: corev1.VolumeResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("16Gi")}}}}
		Expect(k8sClient.Create(ctx, data)).To(Succeed())
		class := boxedClass(func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Data.Storage.StorageClassName = fits.Name
			c.Spec.BoxPods.Homes = crewletaiv1alpha1.BoxHomes{StorageClassName: early.Name}
		})
		homesKept := func(c *crewletaiv1alpha1.Company) *metav1.Condition {
			GinkgoHelper()
			condition := meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionBoxHomesKept)
			Expect(condition).NotTo(BeNil(), "the Company has no BoxHomesKept condition")
			return condition
		}
		shapeOf := func() map[string]string {
			GinkgoHelper()
			shape := &corev1.ConfigMap{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: boxShapeName}, shape)).To(Succeed())
			return shape.Data
		}
		homesQuota := func() corev1.ResourceList {
			GinkgoHelper()
			quota := &corev1.ResourceQuota{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: boxHomesQuotaName}, quota)).To(Succeed())
			Expect(quota.Spec.Scopes).To(BeEmpty())
			return quota.Spec.Hard
		}

		got := reconciled(company(class.Name))
		Expect(homesKept(got).Status).To(Equal(metav1.ConditionFalse))
		Expect(homesKept(got).Reason).To(Equal(crewletaiv1alpha1.ReasonStorageClassBindsEarly))
		Expect(shapeOf()).To(HaveKeyWithValue(render.BoxShapeHomeClass, ""))
		Expect(homesQuota()).To(Equal(corev1.ResourceList{
			corev1.ResourceName(early.Name + storageClassClaims): resource.MustParse("8")}))

		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(class), class)).To(Succeed())
		class.Spec.BoxPods.Homes.StorageClassName = fits.Name
		Expect(k8sClient.Update(ctx, class)).To(Succeed())
		got = reconciled(got)
		Expect(homesKept(got).Status).To(Equal(metav1.ConditionTrue))
		Expect(homesKept(got).Reason).To(Equal(crewletaiv1alpha1.ReasonStorageClassFits))
		Expect(shapeOf()).To(HaveKeyWithValue(render.BoxShapeHomeClass, fits.Name))
		Expect(shapeOf()).To(HaveKeyWithValue(render.BoxShapeHomeSize, "10737418240"))
		Expect(homesQuota()).To(Equal(corev1.ResourceList{
			corev1.ResourceName(fits.Name + storageClassClaims): resource.MustParse("9")}),
			"the homes' quota leaves the data volume of the class no room")

		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(class), class)).To(Succeed())
		class.Spec.BoxPods.Homes = crewletaiv1alpha1.BoxHomes{}
		Expect(k8sClient.Update(ctx, class)).To(Succeed())
		got = reconciled(got)
		Expect(meta.FindStatusCondition(got.Status.Conditions, crewletaiv1alpha1.ConditionBoxHomesKept)).To(BeNil())
		Expect(shapeOf()).To(HaveKeyWithValue(render.BoxShapeHomeClass, ""))
		err := k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: boxHomesQuotaName}, &corev1.ResourceQuota{})
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "the homes' quota outlives the class's homes")
	})

	Context("in a class that offers email", func() {
		// balancerAddress is the one the load balancer is given.
		const balancerAddress = "203.0.113.25"
		// offering is a class with box pods and email, whose engine has it.
		offering := func(class *crewletaiv1alpha1.EngineClass) {
			class.Spec.Engine.Image = emailEngine
			class.Spec.Email = &crewletaiv1alpha1.EmailSettings{
				Service: crewletaiv1alpha1.EmailService{
					Annotations:       map[string]crewletaiv1alpha1.EmailAnnotation{"example.com/address": "mail-{{namespace}}-{{name}}"},
					LoadBalancerClass: "example.com/balancer",
				},
			}
		}
		mailService := func(c *crewletaiv1alpha1.Company) (*corev1.Service, error) {
			service := &corev1.Service{}
			err := k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: mailServiceName(c)}, service)
			return service, err
		}
		exposedOf := func(c *crewletaiv1alpha1.Company) *metav1.Condition {
			return meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionEmailExposed)
		}
		// standing is every object that email rests on, by kind and name,
		// with the generation its last change of spec gave it, and the
		// bootstrap Secret's version, which has no generation.
		standing := func(c *crewletaiv1alpha1.Company) map[string]string {
			GinkgoHelper()
			out := map[string]string{}
			for name, obj := range map[string]client.Object{
				dataStatefulSetName(c): &appsv1.StatefulSet{}, mailServiceName(c): &corev1.Service{},
				networkPolicyName(c): &networkingv1.NetworkPolicy{}, boxesPolicyName: &networkingv1.NetworkPolicy{},
				bootstrapSecretName(c): &corev1.Secret{},
			} {
				Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, obj)).To(Succeed())
				out[fmt.Sprintf("%T %s", obj, name)] = fmt.Sprintf("%s/%d/%s", obj.GetUID(), obj.GetGeneration(), obj.GetResourceVersion())
			}
			return out
		}

		// Mutation: let the Service, a rule or the pods read the Company's
		// switch, lead the Service to a port by its number, forget its policy
		// Local, or write the class's annotations as they stand, and this fails.
		It("stands up what email needs before it is on, and changes none of it when it is turned on and off", func() {
			class := boxedClass(offering)
			got := reconciled(company(class.Name))

			service, err := mailService(got)
			Expect(err).NotTo(HaveOccurred())
			Expect(metav1.IsControlledBy(service, got)).To(BeTrue())
			Expect(service.Labels).To(Equal(labelsFor(got, componentMail)))
			Expect(service.Annotations).To(HaveKeyWithValue("example.com/address", "mail-"+namespace+"-"+got.Name),
				"every company of the class would ask for one address")
			Expect(service.Spec.Type).To(Equal(corev1.ServiceTypeLoadBalancer))
			Expect(service.Spec.LoadBalancerClass).To(HaveValue(Equal("example.com/balancer")))
			Expect(service.Spec.ExternalTrafficPolicy).To(Equal(corev1.ServiceExternalTrafficPolicyLocal),
				"the engine would read a node's address for each writer's")
			Expect(service.Spec.Selector).To(Equal(selectorFor(got, componentData)))
			Expect(service.Spec.Ports).To(HaveLen(1))
			Expect(service.Spec.Ports[0].Port).To(BeEquivalentTo(render.SMTPPort))
			Expect(service.Spec.Ports[0].TargetPort.StrVal).To(Equal(mailPortName))

			set := &appsv1.StatefulSet{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: dataStatefulSetName(got)}, set)).To(Succeed())
			Expect(mailPortOf(&set.Spec.Template)).To(HaveValue(HaveField("ContainerPort", BeEquivalentTo(render.MailPort))))
			engine := &networkingv1.NetworkPolicy{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: networkPolicyName(got)}, engine)).To(Succeed())
			Expect(ingressRules(engine)).To(ContainElement(fmt.Sprintf("TCP/%d from anywhere", render.MailPort)))

			Expect(exposedOf(got)).To(HaveValue(And(HaveField("Status", metav1.ConditionFalse),
				HaveField("Reason", crewletaiv1alpha1.ReasonEmailAddressPending))))
			service.Status.LoadBalancer.Ingress = []corev1.LoadBalancerIngress{{IP: balancerAddress}}
			Expect(k8sClient.Status().Update(ctx, service)).To(Succeed())
			got = reconciled(got)
			Expect(got.Status.Email.Addresses).To(Equal([]string{balancerAddress}))
			Expect(exposedOf(got)).To(HaveValue(HaveField("Reason", crewletaiv1alpha1.ReasonEmailAddressAssigned)))

			before := standing(got)
			for _, on := range []bool{true, false} {
				got.Spec.Email = emailOfNimbus(on)
				Expect(k8sClient.Update(ctx, got)).To(Succeed())
				got = reconciled(got)
				Expect(got.Status.ObservedGeneration).To(Equal(got.Generation))
				Expect(standing(got)).To(Equal(before), "email turned on: %t", on)
				Expect(got.Status.Email.Addresses).To(Equal([]string{balancerAddress}))
			}
		})

		// Mutation: return the API server's refusal as an error, or delete the
		// Service to make it again, and this fails.
		It("keeps the address and runs the engine while the API server refuses a change of the Service, and says so", func() {
			class := boxedClass(offering)
			got := reconciled(company(class.Name))
			service, err := mailService(got)
			Expect(err).NotTo(HaveOccurred())
			service.Status.LoadBalancer.Ingress = []corev1.LoadBalancerIngress{{IP: balancerAddress}}
			Expect(k8sClient.Status().Update(ctx, service)).To(Succeed())
			got = reconciled(got)

			class.Spec.Email.Service.LoadBalancerClass = "example.com/another"
			Expect(k8sClient.Update(ctx, class)).To(Succeed())
			got = reconciled(got)
			Expect(exposedOf(got)).To(HaveValue(And(HaveField("Status", metav1.ConditionFalse),
				HaveField("Reason", crewletaiv1alpha1.ReasonEmailServiceRefused),
				HaveField("Message", ContainSubstring("may not change once set")))))
			Expect(got.Status.Email.Addresses).To(Equal([]string{balancerAddress}))
			kept, err := mailService(got)
			Expect(err).NotTo(HaveOccurred())
			Expect(kept.UID).To(Equal(service.UID))
			Expect(meta.FindStatusCondition(got.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady).Reason).
				To(Equal(crewletaiv1alpha1.ReasonPodsNotReady), "the engine waits for its pods alone")
		})

		// The API server answers for a webhook that names no code with 400 and
		// no reason at all.
		//
		// Mutation: go by the reason of a refusal, and this fails.
		It("runs the engine while an admission webhook denies the Service without a code, and says so", func() {
			webhook := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				review := &admissionv1.AdmissionReview{}
				if err := json.NewDecoder(req.Body).Decode(review); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				review.Response = &admissionv1.AdmissionResponse{UID: review.Request.UID}
				_ = json.NewEncoder(w).Encode(review)
			}))
			DeferCleanup(webhook.Close)
			denial := &admissionregistrationv1.ValidatingWebhookConfiguration{
				Name: namespace,
				Webhooks: []admissionregistrationv1.ValidatingWebhook{{
					Name: "balancers.example.com",
					ClientConfig: admissionregistrationv1.WebhookClientConfig{
						URL: new(webhook.URL), CABundle: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: webhook.Certificate().Raw}),
					},
					Rules: []admissionregistrationv1.RuleWithOperations{{
						Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Create, admissionregistrationv1.Update},
						Rule:       admissionregistrationv1.Rule{APIGroups: []string{""}, APIVersions: []string{"v1"}, Resources: []string{"services"}},
					}},
					NamespaceSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{corev1.LabelMetadataName: namespace}},
					ObjectSelector:          &metav1.LabelSelector{MatchLabels: map[string]string{"app.kubernetes.io/component": componentMail}},
					SideEffects:             new(admissionregistrationv1.SideEffectClassNone),
					AdmissionReviewVersions: []string{"v1"},
				}},
			}
			Expect(k8sClient.Create(ctx, denial)).To(Succeed())
			DeferCleanup(func() { Expect(k8sClient.Delete(ctx, denial)).To(Succeed()) })
			Eventually(func() error {
				return k8sClient.Create(ctx, &corev1.Service{
					Namespace: namespace, Name: "probe", Labels: map[string]string{"app.kubernetes.io/component": componentMail},
					Spec: corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 25}}},
				}, client.DryRunAll)
			}).Should(MatchError(ContainSubstring("denied the request")), "the API server has not read the webhook yet")

			got := reconciled(company(boxedClass(offering).Name))
			Expect(exposedOf(got)).To(HaveValue(And(HaveField("Status", metav1.ConditionFalse),
				HaveField("Reason", crewletaiv1alpha1.ReasonEmailServiceRefused),
				HaveField("Message", ContainSubstring("denied the request")))))
			Expect(got.Status.Email).To(BeZero())
			Expect(dataStatefulSetsOf(got)).To(HaveLen(1))
			for _, policy := range []string{networkPolicyName(got), boxesPolicyName} {
				Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: policy}, &networkingv1.NetworkPolicy{})).To(Succeed())
			}
		})

		// Mutation: take the Service over, or stop the reconcile at it, and
		// this fails.
		It("leaves a Service of the name that somebody else made alone, and runs the engine", func() {
			class := boxedClass(offering)
			theirs := &corev1.Service{
				Namespace: namespace, Name: boxedCompany + "-mail",
				Spec: corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 25}}},
			}
			Expect(k8sClient.Create(ctx, theirs)).To(Succeed())
			got := reconciled(company(class.Name))
			Expect(exposedOf(got)).To(HaveValue(HaveField("Reason", crewletaiv1alpha1.ReasonNameConflict)))
			Expect(got.Status.Email).To(BeZero())
			kept, err := mailService(got)
			Expect(err).NotTo(HaveOccurred())
			Expect(kept.ResourceVersion).To(Equal(theirs.ResourceVersion))
			Expect(dataStatefulSetsOf(got)).To(HaveLen(1))
		})

		// judged is the Company once the image of its pods has accepted what they
		// start with next, for which before says what they waited.
		judged := func(c *crewletaiv1alpha1.Company, before string) *crewletaiv1alpha1.Company {
			GinkgoHelper()
			c = reconciled(c)
			ready := meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(ready).To(HaveValue(And(HaveField("Reason", crewletaiv1alpha1.ReasonPreflightRunning),
				HaveField("Message", ContainSubstring(before)))))
			jobs := &batchv1.JobList{}
			Expect(k8sClient.List(ctx, jobs, client.InNamespace(namespace))).To(Succeed())
			Expect(jobs.Items).To(HaveLen(1))
			passPreflight(&jobs.Items[0])
			return reconciled(c)
		}

		// An engine that is named by its digest may be one that stops at the
		// role of a mail server.
		//
		// Mutation: move a running company's pods to the role without a
		// preflight, and this fails.
		It("makes a mail server of a running company's pod once its image has accepted that", func() {
			byDigest := func(class *crewletaiv1alpha1.EngineClass) {
				class.Spec.Engine.Image = "registry.example.com/crewlet@sha256:" + strings.Repeat("c", 64)
			}
			class := boxedClass(byDigest)
			got := reconciled(company(class.Name))
			pods := func() *appsv1.StatefulSet {
				GinkgoHelper()
				set := &appsv1.StatefulSet{}
				Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: dataStatefulSetName(got)}, set)).To(Succeed())
				return set
			}
			Expect(runsMail(pods())).To(BeFalse())
			before := pods().Generation
			offering(class)
			byDigest(class)
			Expect(k8sClient.Update(ctx, class)).To(Succeed())
			got = reconciled(got)
			Expect(pods().Generation).To(Equal(before), "the pods move before their image has judged the role")
			got = judged(got, "what EngineClass "+class.Name+" says of email (spec.email)")
			Expect(runsMail(pods())).To(BeTrue())
			got = reconciled(got)
			Expect(meta.FindStatusCondition(got.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady)).NotTo(
				HaveValue(HaveField("Reason", crewletaiv1alpha1.ReasonPreflightRunning)), "what the engine has accepted is judged again")
		})

		// Mutation: keep the Service, the condition, the address or a rule once
		// the class offers no email, and this fails.
		It("takes all of it away once the class offers no email", func() {
			class := boxedClass(offering)
			got := reconciled(company(class.Name))
			class.Spec.Email = nil
			Expect(k8sClient.Update(ctx, class)).To(Succeed())
			got = judged(got, "says of email (spec.email)")

			_, err := mailService(got)
			Expect(apierrors.IsNotFound(err)).To(BeTrue(), "the Service is left: %v", err)
			Expect(exposedOf(got)).To(BeNil())
			Expect(got.Status.Email).To(BeZero())
			engine, boxes := &networkingv1.NetworkPolicy{}, &networkingv1.NetworkPolicy{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: networkPolicyName(got)}, engine)).To(Succeed())
			Expect(ingressRules(engine)).NotTo(ContainElement(ContainSubstring(fmt.Sprintf("TCP/%d", render.MailPort))))
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: boxesPolicyName}, boxes)).To(Succeed())
			Expect(boxes.Spec.Egress[len(boxes.Spec.Egress)-1].Ports).To(BeEmpty())
			set := &appsv1.StatefulSet{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: dataStatefulSetName(got)}, set)).To(Succeed())
			Expect(mailPortOf(&set.Spec.Template)).To(BeNil())
		})

		// Mutation: give an engine without email the port, and this fails.
		It("makes no mail server of a pod whose engine has no email", func() {
			class := boxedClass(offering, func(class *crewletaiv1alpha1.EngineClass) {
				class.Spec.Engine.Image = engineImageV020
			})
			got := reconciled(company(class.Name))
			set := &appsv1.StatefulSet{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: dataStatefulSetName(got)}, set)).To(Succeed())
			Expect(mailPortOf(&set.Spec.Template)).To(BeNil())
			_, err := mailService(got)
			Expect(err).NotTo(HaveOccurred())
		})
	})

	It("binds the engine only once the box shape has settled, and never waits again once it is bound", func() {
		class := boxedClass()
		c := company(class.Name)
		request := reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)}
		bindingKey := client.ObjectKey{Namespace: namespace, Name: BoxEngineRole}
		look := func(r *CompanyReconciler) (*crewletaiv1alpha1.Company, bool) {
			GinkgoHelper()
			_, err := r.Reconcile(ctx, request)
			Expect(err).NotTo(HaveOccurred())
			got := &crewletaiv1alpha1.Company{}
			Expect(k8sClient.Get(ctx, request.NamespacedName, got)).To(Succeed())
			err = k8sClient.Get(ctx, bindingKey, &rbacv1.RoleBinding{})
			Expect(client.IgnoreNotFound(err)).To(Succeed())
			return got, err == nil
		}

		res, err := newReconciler().Reconcile(ctx, request)
		Expect(err).NotTo(HaveOccurred())
		Expect(res.RequeueAfter).To(BeNumerically(">", 0))
		Expect(res.RequeueAfter).To(BeNumerically("<=", boxGuardsSettle))
		got := &crewletaiv1alpha1.Company{}
		Expect(k8sClient.Get(ctx, request.NamespacedName, got)).To(Succeed())
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonBoxGuardsSettling))
		Expect(boxesOpenOf(got).Message).To(ContainSubstring("once the box shape " + boxShapeName + " has existed for 10s"))
		ready := meta.FindStatusCondition(got.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady)
		Expect(ready).NotTo(BeNil())
		Expect(ready.Reason).To(Equal(crewletaiv1alpha1.ReasonBoxGuardsSettling))
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, bindingKey, &rbacv1.RoleBinding{}))).
			To(BeTrue(), "the engine was bound as the shape was written")
		shape := &corev1.ConfigMap{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: boxShapeName}, shape)).To(Succeed())
		created := shape.CreationTimestamp.Time

		By("a look a second short of the settle")
		got, bound := look(at(created.Add(boxGuardsSettle - time.Second)))
		Expect(bound).To(BeFalse(), "the engine was bound before the shape settled")
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonBoxGuardsSettling))

		By("a look once the shape has existed for the settle")
		got, bound = look(at(created.Add(boxGuardsSettle)))
		Expect(bound).To(BeTrue(), "the engine was not bound once the shape settled")
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonNoLimit))

		By("a look on a clock before the settle, once the engine is bound")
		got, bound = look(at(created))
		Expect(bound).To(BeTrue())
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonNoLimit), "a bound engine waited again")
	})

	It("narrows the class's egress for boxes with their own, in each family named, and their own DNS", func() {
		resolver := crewletaiv1alpha1.NetworkPolicyPeer{
			NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{corev1.LabelMetadataName: "dns"}},
		}
		class := boxedClass(func(class *crewletaiv1alpha1.EngineClass) {
			class.Spec.BoxPods.DNS = []crewletaiv1alpha1.NetworkPolicyPeer{resolver}
			class.Spec.BoxPods.Egress = crewletaiv1alpha1.NetworkPolicyEgress{
				ExceptCIDRs: []string{"192.168.0.0/16", "fd00::/8"},
				To:          []crewletaiv1alpha1.NetworkPolicyPeer{resolver},
			}
		})
		reconciled(company(class.Name))
		admit := &networkingv1.NetworkPolicy{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: boxesPolicyName}, admit)).To(Succeed())
		rules := egressRules(admit)
		Expect(rules[1]).To(Equal("to pods {any} in namespaces {" + corev1.LabelMetadataName + "=dns}"))
		Expect(rules).To(ContainElements(
			"to 0.0.0.0/0 except ["+metadataIPv4+" "+clusterCIDR+" 192.168.0.0/16 "+apiServerCIDR+"]",
			"to ::/0 except ["+metadataIPv6+" fd00::/8]",
		))
		Expect(rules[len(rules)-1]).To(Equal("to pods {any} in namespaces {" + corev1.LabelMetadataName + "=dns}"))
	})

	It("holds the quota to a box limit while it is renewed, and closes it once it lapses", func() {
		class := boxedClass()
		now := time.Now().UTC().Truncate(time.Second)
		expires := metav1.NewTime(now.Add(5 * time.Minute))
		c := company(class.Name, withLimit(3, expires))
		got := reconciledBy(at(now), c)
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonWithinLimit))
		Expect(quotaPods()).To(Equal("3"))

		By("a Company with box pods is looked at again within a minute, so the limit's lapse is seen on time")
		res, err := at(now).Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
		Expect(err).NotTo(HaveOccurred())
		Expect(res.RequeueAfter).To(And(BeNumerically(">", 0), BeNumerically("<=", boxPodsResync)))

		By("a limit of no pods")
		updateLive(c, withLimit(0, expires))
		got = reconciledBy(at(now), c)
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonLimitReached))
		Expect(quotaPods()).To(Equal("0"))

		By("a limit not renewed before it expires")
		updateLive(c, withLimit(3, expires))
		got = reconciledBy(at(expires.Time), c)
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonLimitExpired))
		Expect(quotaPods()).To(Equal("0"), "an expired limit left the quota open")

		By("a limit removed")
		updateLive(c, func(c *crewletaiv1alpha1.Company) { c.Spec.BoxLimit = crewletaiv1alpha1.BoxLimit{} })
		got = reconciledBy(at(expires.Time), c)
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonNoLimit))
		Expect(quotaPods()).To(Equal("8"))

		By("a quota the API server refuses, which is retried")
		refusing := at(now)
		refusing.Client = refusedQuotas{k8sClient}
		_, err = refusing.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
		Expect(err).To(MatchError(ContainSubstring("quota refused")))
	})

	It("keeps closing the quota of a Company its class no longer accepts, whose engine runs on", func() {
		class := boxedClass()
		now := time.Now().UTC().Truncate(time.Second)
		expires := metav1.NewTime(now.Add(5 * time.Minute))
		c := company(class.Name, withLimit(3, expires))
		got := reconciledBy(at(now), c)
		Expect(dataStatefulSetsOf(got)).To(HaveLen(1))
		Expect(quotaPods()).To(Equal("3"))

		updateLive(class, func(class *crewletaiv1alpha1.EngineClass) {
			class.Spec.AllowedNamespaces = &metav1.LabelSelector{MatchLabels: map[string]string{"example.com/admits": "nobody"}}
		})
		got = reconciledBy(at(expires.Time), c)
		Expect(meta.IsStatusConditionFalse(got.Status.Conditions, crewletaiv1alpha1.ConditionAccepted)).To(BeTrue())
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonLimitExpired))
		Expect(quotaPods()).To(Equal("0"))
	})

	It("holds the pods as they are while the API server refuses the engine's grant, and says why", func() {
		class := boxedClass()
		c := company(class.Name)
		// A clock past the shape's settle, so that the binding is tried.
		r := at(time.Now().Add(boxGuardsSettle + time.Second))
		r.Client = refusedBindings{k8sClient}
		got := reconciledBy(r, c)
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonBoxEngineNotBound))
		ready := meta.FindStatusCondition(got.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady)
		Expect(ready).NotTo(BeNil())
		Expect(ready.Reason).To(Equal(crewletaiv1alpha1.ReasonBoxEngineNotBound))
		Expect(ready.Message).To(ContainSubstring("config/box-pods"))
		noEngine(got)
	})

	// Mutation: let a second Company take the guards over, or check only the
	// RoleBinding, and this fails.
	It("lets one Company of a namespace run box pods, and holds the engine of a second until the first lets go", func() {
		class := boxedClass()
		first := company(class.Name)
		reconciled(first)
		second := company(class.Name, func(c *crewletaiv1alpha1.Company) { c.Name = "second" })
		got := reconciled(second)
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonBoxEngineNotBound))
		Expect(boxesOpenOf(got).Message).To(ContainSubstring("is Company " + boxedCompany + "'s"))
		Expect(boxesOpenOf(got).Message).To(ContainSubstring("One Company of a namespace may run box pods"))
		noEngine(got)
		binding := &rbacv1.RoleBinding{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: BoxEngineRole}, binding)).To(Succeed())
		Expect(binding.Subjects[0].Name).To(Equal(serviceAccountName(first)), "the second Company took the grant")

		By("the first Company's class dropping its box pods, which removes the shape last")
		other := boxedClass(func(class *crewletaiv1alpha1.EngineClass) {
			class.Name = namespace + "-plain"
			class.Spec.BoxPods = crewletaiv1alpha1.BoxPodsSettings{}
		})
		updateLive(first, func(c *crewletaiv1alpha1.Company) { c.Spec.EngineClassName = other.Name })
		reconciled(first)
		got = reconciled(second)
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonNoLimit))
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: BoxEngineRole}, binding)).To(Succeed())
		Expect(binding.Subjects[0].Name).To(Equal(serviceAccountName(got)))
	})

	// boxPodIn creates a box pod as the engine makes one, held by
	// finalizers: its CPU and memory requested at the default size and
	// limited at the ceiling, with a deadline, so that the box pods' quota
	// counts it.
	boxPodIn := func(class *crewletaiv1alpha1.EngineClass, finalizers ...string) *corev1.Pod {
		GinkgoHelper()
		size := class.Spec.BoxPods.Size
		pod := &corev1.Pod{
			Namespace: namespace, Name: "box-0123456789ab", Finalizers: finalizers,
			Labels: boxLabels,
			Spec: corev1.PodSpec{
				ActiveDeadlineSeconds: new(int64(600)),
				Containers: []corev1.Container{{
					Name: boxComponent, Image: class.Spec.BoxPods.Image,
					Resources: corev1.ResourceRequirements{Requests: size.Default, Limits: size.Ceiling},
				}},
			},
		}
		Expect(k8sClient.Create(ctx, pod)).To(Succeed())
		return pod
	}

	It("withdraws the engine's grant, what it made and the box pods' guards once the class has no box pods", func() {
		class := boxedClass()
		c := company(class.Name)
		reconciled(c)
		pod := boxPodIn(class)
		// The engine makes no Secret, so one of a box's labels is somebody else's.
		secrets := []*corev1.Secret{{Namespace: namespace, Name: pod.Name, Labels: pod.Labels},
			{Namespace: namespace, Name: "someone-elses"}}
		for _, secret := range secrets {
			Expect(k8sClient.Create(ctx, secret)).To(Succeed())
		}

		updateLive(class, func(class *crewletaiv1alpha1.EngineClass) { class.Spec.BoxPods = crewletaiv1alpha1.BoxPodsSettings{} })
		got := reconciled(c)
		for _, gone := range []struct {
			name string
			obj  client.Object
		}{
			{BoxEngineRole, &rbacv1.RoleBinding{}}, {boxShapeName, &corev1.ConfigMap{}},
			{boxesQuotaName, &corev1.ResourceQuota{}}, {boxesPolicyName, &networkingv1.NetworkPolicy{}},
			{questionPolicyName, &networkingv1.NetworkPolicy{}},
			{pod.Name, &corev1.Pod{}},
		} {
			err := k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: gone.name}, gone.obj)
			Expect(apierrors.IsNotFound(err)).To(BeTrue(), "%T %s is still there", gone.obj, gone.name)
		}
		for _, secret := range secrets {
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(secret), secret)).To(Succeed(), "Secret %s was removed", secret.Name)
		}
		Expect(meta.FindStatusCondition(got.Status.Conditions, crewletaiv1alpha1.ConditionBoxesOpen)).To(BeNil())
	})

	It("keeps a deleted Company whose box pods it may not remove, and says why", func() {
		class := boxedClass()
		c := company(class.Name)
		reconciled(c)
		Expect(k8sClient.Delete(ctx, c)).To(Succeed())

		r := newReconciler()
		askedForBoxes := false
		r.APIReader = forbiddenBoxReads{Reader: k8sClient, asked: &askedForBoxes}
		var result reconcile.Result
		for range 10 {
			var err error
			result, err = r.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
			Expect(err).NotTo(HaveOccurred())
			orphanDataStatefulSets(c)
			if result.RequeueAfter == forbiddenRetry {
				break
			}
		}
		Expect(result.RequeueAfter).To(Equal(forbiddenRetry))
		Expect(askedForBoxes).To(BeTrue())

		got := &crewletaiv1alpha1.Company{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), got)).To(Succeed(), "the Company was released")
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonBoxPodsNotWithdrawn))
		Expect(boxesOpenOf(got).Message).To(ContainSubstring("config/box-pods"))

		By("the rights given back")
		release(c)
	})

	It("keeps a deleted Company until a finalizer releases its last box pod", func() {
		class := boxedClass()
		c := company(class.Name, func(c *crewletaiv1alpha1.Company) {
			c.Spec.DeletionPolicy = crewletaiv1alpha1.DeletionPolicyDelete
		})
		reconciled(c)
		const meterFinalizer = "meter.example.com/usage"
		pod := boxPodIn(class, meterFinalizer)
		Expect(k8sClient.Delete(ctx, c)).To(Succeed())

		r := newReconciler()
		clock := time.Now()
		r.Clock = func() time.Time { return clock }
		var result reconcile.Result
		for range 10 {
			var err error
			result, err = r.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
			Expect(err).NotTo(HaveOccurred())
			orphanDataStatefulSets(c)
		}
		Expect(result.RequeueAfter).To(Equal(boxPodsWithdrawPoll))
		got := &crewletaiv1alpha1.Company{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), got)).To(Succeed(), "the Company was released")
		held := boxesOpenOf(got)
		Expect(held.Reason).To(Equal(crewletaiv1alpha1.ReasonBoxPodsNotWithdrawn))
		Expect(held.Message).To(ContainSubstring("Pod " + pod.Name + " (held by " + meterFinalizer + ")"))
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(pod), pod)).To(Succeed())
		Expect(pod.DeletionTimestamp).NotTo(BeNil(), "the box pod was not deleted")
		Expect(pod.Finalizers).To(Equal([]string{meterFinalizer}), "the operator changed the pod's finalizers")
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: BoxEngineRole}, &rbacv1.RoleBinding{}))).
			To(BeTrue(), "the engine is still granted its box pods")
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: boxShapeName}, &corev1.ConfigMap{})).
			To(Succeed(), "the grant's record went before its box pods")

		By("a hold that outlasts a box pod's stop")
		clock = pod.DeletionTimestamp.Add(time.Minute)
		result, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.RequeueAfter).To(Equal(boxPodsResync))
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), got)).To(Succeed())
		Expect(boxesOpenOf(got).Message).To(ContainSubstring("an administrator removes it"))

		By("the finalizer's owner releasing the pod")
		released := pod.DeepCopy()
		released.Finalizers = nil
		Expect(k8sClient.Patch(ctx, released, client.MergeFrom(pod))).To(Succeed())
		release(c)
	})
})

// forbiddenBoxReads is an API reader without the box pod rights to read the
// engine's RoleBinding, as once they are taken away, which records whether
// it was asked.
type forbiddenBoxReads struct {
	client.Reader
	asked *bool
}

func (f forbiddenBoxReads) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if gvk := obj.GetObjectKind().GroupVersionKind(); gvk.Group == rbacv1.GroupName && gvk.Kind == "RoleBinding" {
		*f.asked = true
		return apierrors.NewForbidden(schema.GroupResource{Group: rbacv1.GroupName, Resource: "rolebindings"}, key.Name,
			errors.New("no rights"))
	}
	return f.Reader.Get(ctx, key, obj, opts...)
}

// refusedBindings is a client whose server refuses every RoleBinding, as for
// a manager without the right to bind the box engine's role.
type refusedBindings struct{ client.Client }

func (r refusedBindings) Apply(ctx context.Context, obj runtime.ApplyConfiguration, opts ...client.ApplyOption) error {
	if _, ok := obj.(*rbacv1ac.RoleBindingApplyConfiguration); ok {
		return apierrors.NewForbidden(schema.GroupResource{Group: rbacv1.GroupName, Resource: "rolebindings"}, BoxEngineRole,
			errors.New("no right to bind"))
	}
	return r.Client.Apply(ctx, obj, opts...)
}

// refusedQuotas is a client whose server refuses every ResourceQuota.
type refusedQuotas struct{ client.Client }

func (r refusedQuotas) Apply(ctx context.Context, obj runtime.ApplyConfiguration, opts ...client.ApplyOption) error {
	if _, ok := obj.(*corev1ac.ResourceQuotaApplyConfiguration); ok {
		return errors.New("quota refused")
	}
	return r.Client.Apply(ctx, obj, opts...)
}

// dataStatefulSetsOf are the data StatefulSets of a Company.
func dataStatefulSetsOf(c *crewletaiv1alpha1.Company) []appsv1.StatefulSet {
	GinkgoHelper()
	list := &appsv1.StatefulSetList{}
	Expect(k8sClient.List(ctx, list, client.InNamespace(c.Namespace), client.MatchingLabels(selectorFor(c, componentData)))).To(Succeed())
	return list.Items
}

// orphanDataStatefulSets stands for the garbage collector, which envtest
// does not run: it takes the orphan finalizer off a Company's data
// StatefulSets being deleted with the Orphan propagation policy.
func orphanDataStatefulSets(c *crewletaiv1alpha1.Company) {
	GinkgoHelper()
	sets := dataStatefulSetsOf(c)
	for i := range sets {
		if sts := &sets[i]; sts.DeletionTimestamp != nil {
			sts.Finalizers = nil
			Expect(k8sClient.Update(ctx, sts)).To(Succeed())
		}
	}
}
