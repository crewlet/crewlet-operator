package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	rbacv1ac "k8s.io/client-go/applyconfigurations/rbac/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/yaml"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// The cluster network the specs' classes keep boxes from, and the name and
// display name of the Company each spec creates.
const (
	clusterCIDR   = "172.16.0.0/12"
	nsCompany     = "orbit"
	nsCompanyName = "Orbit"
	recordsNS     = "records"
	recordsPrefix = recordsNS + "-"
	appTokenKey   = "app-token"
	// defaultClassValue marks the default EngineClass.
	defaultClassValue = "true"
	// The class labels the specs give namespaces, and one somebody else sets.
	groupLabel = "example.com/group"
	tierLabel  = "example.com/tier"
	teamLabel  = "example.com/team"
	tierValue  = "gold"
	teamValue  = "search"
	// The security group and a ConfigMap's name the specs put in a class's
	// objects.
	securityGroup = "sg-tenant"
	settingsName  = "tenant-settings"
	// The API server endpoint the box pods specs' classes admit.
	apiServerCIDR = "10.96.0.1/32"
)

// TestCompanyNamespaceNames names a Company's namespaces <prefix><name> and
// <prefix><name>-box, within a DNS label at the longest prefix and name.
func TestCompanyNamespaceNames(t *testing.T) {
	t.Parallel()
	workload, boxes := companyNamespaceNames(&crewletaiv1alpha1.Company{Namespace: recordsNS, Name: nsCompany}, "co-")
	if workload != "co-"+nsCompany || boxes != "co-"+nsCompany+"-box" {
		t.Errorf("names %q and %q, want co-%s and co-%s-box", workload, boxes, nsCompany, nsCompany)
	}
	_, boxes = companyNamespaceNames(&crewletaiv1alpha1.Company{Name: strings.Repeat("a", 47)}, "abcdefghijk-")
	if len(boxes) > 63 {
		t.Errorf("the boxes namespace %q of the longest prefix and name is no DNS label", boxes)
	}
}

// TestACompanyKeepsTheNamesOfTheNamespacesItOwns names a Company's
// namespaces after the ones it owns, whichever class's prefix they carry, and
// after its class's prefix only while it owns none.
func TestACompanyKeepsTheNamesOfTheNamespacesItOwns(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name                  string
		owned                 crewletaiv1alpha1.CompanyNamespacesStatus
		wantWorkload, wantBox string
	}{
		{"none", crewletaiv1alpha1.CompanyNamespacesStatus{}, "new-" + nsCompany, "new-" + nsCompany + "-box"},
		{"both", crewletaiv1alpha1.CompanyNamespacesStatus{Workload: "old-" + nsCompany, Boxes: "old-" + nsCompany + "-box"},
			"old-" + nsCompany, "old-" + nsCompany + "-box"},
		{"the workload one", crewletaiv1alpha1.CompanyNamespacesStatus{Workload: "old-" + nsCompany},
			"old-" + nsCompany, "old-" + nsCompany + "-box"},
		{"the boxes one", crewletaiv1alpha1.CompanyNamespacesStatus{Boxes: "old-" + nsCompany + "-box"},
			"old-" + nsCompany, "old-" + nsCompany + "-box"},
	} {
		company := &crewletaiv1alpha1.Company{Namespace: recordsNS, Name: nsCompany}
		company.Status.Namespaces = c.owned
		workload, boxes := keptNamespaceNames(company, "new-")
		if workload != c.wantWorkload || boxes != c.wantBox {
			t.Errorf("owning %s: names %q and %q, want %q and %q", c.name, workload, boxes, c.wantWorkload, c.wantBox)
		}
	}
}

// TestStaleLabelsAreTheClassLabelsTheOperatorWroteAlone takes off a label the
// operator wrote at creation and no longer gives, and none it applied, none
// somebody else set too, and none the operator or Kubernetes reserves.
func TestStaleLabelsAreTheClassLabelsTheOperatorWroteAlone(t *testing.T) {
	t.Parallel()
	fields := func(manager string, operation metav1.ManagedFieldsOperationType, labels ...string) metav1.ManagedFieldsEntry {
		set := map[string]any{}
		for _, l := range labels {
			set["f:"+l] = map[string]any{}
		}
		raw, err := json.Marshal(map[string]any{"f:metadata": map[string]any{"f:labels": set}})
		if err != nil {
			t.Fatal(err)
		}
		return metav1.ManagedFieldsEntry{Manager: manager, Operation: operation, FieldsV1: metav1.NewFieldsV1(string(raw))}
	}
	ns := &corev1.Namespace{
		Name: "co-" + nsCompany,
		Labels: map[string]string{
			groupLabel: "blue", teamLabel: teamValue, tierLabel: tierValue,
			corev1.LabelMetadataName: "co-" + nsCompany, crewletaiv1alpha1.CompanyLabel: nsCompany,
		},
		ManagedFields: []metav1.ManagedFieldsEntry{
			fields(FieldOwner, metav1.ManagedFieldsOperationUpdate,
				groupLabel, teamLabel, corev1.LabelMetadataName, crewletaiv1alpha1.CompanyLabel),
			fields(FieldOwner, metav1.ManagedFieldsOperationApply, tierLabel),
			fields("kubectl-edit", metav1.ManagedFieldsOperationUpdate, teamLabel),
		},
	}
	stale, err := staleLabels(ns, map[string]string{crewletaiv1alpha1.CompanyLabel: nsCompany})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{groupLabel}; !slices.Equal(stale, want) {
		t.Errorf("stale labels %v, want %v", stale, want)
	}
}

// TestCompanyOfLabelsMapsWhatTheOperatorLabelled maps a namespace or guard
// the operator labelled back to its Company, and nothing else.
func TestCompanyOfLabelsMapsWhatTheOperatorLabelled(t *testing.T) {
	t.Parallel()
	c := &crewletaiv1alpha1.Company{Namespace: recordsNS, Name: nsCompany}
	quota := &corev1.ResourceQuota{Namespace: "x", Name: namespaceGuardName, Labels: namespacedLabels(c, "boxes")}
	got := companyOfLabels(context.Background(), quota)
	if len(got) != 1 || got[0].Namespace != recordsNS || got[0].Name != nsCompany {
		t.Errorf("a guard maps to %v, want %s/%s", got, recordsNS, nsCompany)
	}
	theirs := &corev1.ResourceQuota{Namespace: "x", Name: "q", Labels: map[string]string{
		crewletaiv1alpha1.CompanyLabel: nsCompany, crewletaiv1alpha1.CompanyNamespaceLabel: recordsNS,
	}}
	if got := companyOfLabels(context.Background(), theirs); len(got) != 0 {
		t.Errorf("an object the operator did not label maps to %v", got)
	}
}

// staleNamespaces is a cached client that has seen no namespace yet: the
// reconciler must decide whose a namespace is from the API server.
type staleNamespaces struct{ client.Client }

func (s staleNamespaces) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if isNamespace(obj) {
		return apierrors.NewNotFound(schema.GroupResource{Resource: "namespaces"}, key.Name)
	}
	return s.Client.Get(ctx, key, obj, opts...)
}

func (s staleNamespaces) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	if _, ok := list.(*corev1.NamespaceList); ok {
		return nil
	}
	return s.Client.List(ctx, list, opts...)
}

func isNamespace(obj client.Object) bool {
	if _, ok := obj.(*corev1.Namespace); ok {
		return true
	}
	m, ok := obj.(*metav1.PartialObjectMetadata)
	return ok && m.Kind == "Namespace"
}

// forbiddenNamespaceDeletes is a client whose server forbids deleting a
// namespace, as for a manager whose company namespace rights were removed.
type forbiddenNamespaceDeletes struct{ client.Client }

func (f forbiddenNamespaceDeletes) Delete(ctx context.Context, obj client.Object, opts ...client.DeleteOption) error {
	if isNamespace(obj) {
		return apierrors.NewForbidden(schema.GroupResource{Resource: "namespaces"}, obj.GetName(), errors.New("no rights"))
	}
	return f.Client.Delete(ctx, obj, opts...)
}

// forbiddenBoxReads is an API reader without the company namespace rights to
// read a boxes namespace's RoleBinding, as once they are taken away, which
// records whether it was asked.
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

// failingNamespaceLists is an API reader that cannot list namespaces, as
// when the API server does not answer.
type failingNamespaceLists struct{ client.Reader }

func (f failingNamespaceLists) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	if _, ok := list.(*corev1.NamespaceList); ok {
		return errors.New("the API server did not answer")
	}
	return f.Reader.List(ctx, list, opts...)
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

// dataStatefulSetsOf are the data StatefulSets of a Company wherever they
// run: in its own namespace, or in a workload namespace its labels name.
func dataStatefulSetsOf(c *crewletaiv1alpha1.Company) []appsv1.StatefulSet {
	GinkgoHelper()
	list := &appsv1.StatefulSetList{}
	Expect(k8sClient.List(ctx, list, client.MatchingLabels(selectorFor(c, componentData)))).To(Succeed())
	var out []appsv1.StatefulSet
	for i := range list.Items {
		if sts := &list.Items[i]; sts.Namespace == c.Namespace || sts.Labels[crewletaiv1alpha1.CompanyNamespaceLabel] == c.Namespace {
			out = append(out, *sts)
		}
	}
	return out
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

var _ = Describe("A class's per-company namespaces", func() {
	var records string

	BeforeEach(func() {
		ns := &corev1.Namespace{GenerateName: recordsPrefix}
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
					Mode: crewletaiv1alpha1.NetworkPolicyIsolated,
					Egress: crewletaiv1alpha1.NetworkPolicyEgress{
						ExceptCIDRs: []string{clusterCIDR},
						To: []crewletaiv1alpha1.NetworkPolicyPeer{{
							NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{corev1.LabelMetadataName: "models"}},
						}},
					},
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

	companyIn := func(namespace, class string, mutate ...func(*crewletaiv1alpha1.Company)) *crewletaiv1alpha1.Company {
		GinkgoHelper()
		c := &crewletaiv1alpha1.Company{
			Namespace: namespace,
			Name:      nsCompany,
			Spec:      crewletaiv1alpha1.CompanySpec{CompanyName: nsCompanyName, EngineClassName: class},
		}
		for _, m := range mutate {
			m(c)
		}
		Expect(k8sClient.Create(ctx, c)).To(Succeed())
		return c
	}
	company := func(class string, mutate ...func(*crewletaiv1alpha1.Company)) *crewletaiv1alpha1.Company {
		GinkgoHelper()
		return companyIn(records, class, mutate...)
	}

	// reconciledBy reconciles the Company with r and returns it as it is now.
	reconciledBy := func(r *CompanyReconciler, c *crewletaiv1alpha1.Company) *crewletaiv1alpha1.Company {
		GinkgoHelper()
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
		Expect(err).NotTo(HaveOccurred())
		got := &crewletaiv1alpha1.Company{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), got)).To(Succeed())
		return got
	}
	reconciled := func(c *crewletaiv1alpha1.Company) *crewletaiv1alpha1.Company {
		GinkgoHelper()
		return reconciledBy(newReconciler(), c)
	}

	namesOf := func(c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass) (string, string) {
		return companyNamespaceNames(c, class.Spec.Namespaces.PerCompany.NamePrefix)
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
	absentNamespace := func(name string) {
		GinkgoHelper()
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Name: name}, &corev1.Namespace{}))).
			To(BeTrue(), "namespace %s exists", name)
	}
	noEngine := func(c *crewletaiv1alpha1.Company) {
		GinkgoHelper()
		Expect(dataStatefulSetsOf(c)).To(BeEmpty(), "the engine runs although its namespaces are not ready")
	}

	// nextSecond waits until the API server would stamp an object created now
	// later than obj, whose creation it stamped to the second.
	nextSecond := func(obj metav1.Object) {
		created := obj.GetCreationTimestamp()
		time.Sleep(time.Until(created.Add(time.Second)))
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

	It("creates both namespaces with their guards, reports them, and only then runs the engine", func() {
		class := perCompanyClass("guard-")
		c := company(class.Name)
		got := reconciled(c)
		workload, boxes := namesOf(got, class)

		Expect(got.Status.Namespaces).To(Equal(crewletaiv1alpha1.CompanyNamespacesStatus{Workload: workload, Boxes: boxes}))
		condition := namespacesReady(got)
		Expect(condition.Status).To(Equal(metav1.ConditionTrue))
		Expect(condition.Reason).To(Equal(crewletaiv1alpha1.ReasonNamespacesGuarded))
		Expect(condition.Message).To(ContainSubstring("The engine runs in " + workload))
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: workload, Name: dataStatefulSetName(c)}, &appsv1.StatefulSet{})).
			To(Succeed(), "the engine runs in its workload namespace")
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx,
			client.ObjectKey{Namespace: records, Name: dataStatefulSetName(c)}, &appsv1.StatefulSet{}))).
			To(BeTrue(), "the engine runs in the Company's namespace as well")

		for name, component := range map[string]string{workload: "workload", boxes: "boxes"} {
			ns := namespaceNamed(name)
			Expect(ns.Labels).To(HaveKeyWithValue("example.com/group", "blue"))
			Expect(ns.Labels).To(HaveKeyWithValue("app.kubernetes.io/component", component))
			Expect(ns.Labels).To(HaveKeyWithValue(crewletaiv1alpha1.CompanyLabel, nsCompany))
			Expect(ns.Labels).To(HaveKeyWithValue(crewletaiv1alpha1.CompanyNamespaceLabel, records))
			Expect(ns.Labels).To(HaveKeyWithValue(crewletaiv1alpha1.CompanyUIDLabel, string(got.UID)))
			Expect(ns.Labels).To(HaveKeyWithValue(managedByLabel, FieldOwner))
			for k, v := range podSecurityLabels {
				Expect(ns.Labels).To(HaveKeyWithValue(k, v))
			}

			sa := &corev1.ServiceAccount{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: name, Name: defaultSAName}, sa)).To(Succeed())
			Expect(sa.AutomountServiceAccountToken).To(HaveValue(BeFalse()))

			deny := &networkingv1.NetworkPolicy{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: name, Name: defaultDenyName}, deny)).To(Succeed())
			Expect(deny.Spec.PodSelector).To(Equal(metav1.LabelSelector{}))
			Expect(deny.Spec.PolicyTypes).To(ConsistOf(networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress))
			Expect(deny.Spec.Ingress).To(BeEmpty())
			Expect(deny.Spec.Egress).To(BeEmpty())
		}

		quota := &corev1.ResourceQuota{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: workload, Name: namespaceGuardName}, quota)).To(Succeed())
		Expect(quota.Spec.Hard).To(HaveKeyWithValue(corev1.ResourceRequestsCPU, resource.MustParse("4")))
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: boxes, Name: namespaceGuardName}, quota)).To(Succeed())
		Expect(quota.Spec.Hard).To(HaveKeyWithValue(corev1.ResourcePods, resource.MustParse("8")))

		limits := &corev1.LimitRange{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: workload, Name: namespaceGuardName}, limits)).To(Succeed())
		Expect(limits.Spec.Limits).To(HaveLen(1))
		Expect(limits.Spec.Limits[0].Type).To(Equal(corev1.LimitTypeContainer))
		Expect(limits.Spec.Limits[0].DefaultRequest).To(HaveKeyWithValue(corev1.ResourceCPU, resource.MustParse("100m")))
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: boxes, Name: namespaceGuardName}, limits)).To(Succeed())
		Expect(limits.Spec.Limits[0].Max).To(HaveKeyWithValue(corev1.ResourceMemory, resource.MustParse("2Gi")))

		admit := &networkingv1.NetworkPolicy{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: workload, Name: boxesToEngineName}, admit)).To(Succeed())
		Expect(admit.Spec.PodSelector.MatchLabels).To(Equal(selectorFor(got, componentData)))
		Expect(admit.Spec.PolicyTypes).To(ConsistOf(networkingv1.PolicyTypeIngress))
		Expect(ingressRules(admit)).To(Equal([]string{fromNamespaces(int(render.PublicPort), boxes)}))
	})

	It("lets boxes reach the cluster's DNS, their engine's public port and outside the cluster alone", func() {
		class := perCompanyClass("bx-")
		got := reconciled(company(class.Name))
		workload, boxes := namesOf(got, class)

		policy := &networkingv1.NetworkPolicy{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: boxes, Name: boxesPolicyName}, policy)).To(Succeed())
		Expect(policy.Spec.PodSelector).To(Equal(metav1.LabelSelector{}))
		Expect(policy.Spec.PolicyTypes).To(ConsistOf(networkingv1.PolicyTypeEgress))
		engine := selectorText(&metav1.LabelSelector{MatchLabels: selectorFor(got, componentData)})
		workloadNS := selectorText(&metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{
			Key: corev1.LabelMetadataName, Operator: metav1.LabelSelectorOpIn, Values: []string{workload},
		}}})
		Expect(egressRules(policy)).To(Equal([]string{
			"ports UDP/53 TCP/53",
			fmt.Sprintf("to pods {%s} in namespaces {%s}", selectorText(defaultDNSPeer.PodSelector), selectorText(defaultDNSPeer.NamespaceSelector)),
			fmt.Sprintf("ports TCP/%d", render.PublicPort),
			fmt.Sprintf("to pods {%s} in namespaces {%s}", engine, workloadNS),
			// The class names IPv4 blocks alone, so IPv6 stays closed, and
			// the engine's egress.to is not the boxes'.
			"to 0.0.0.0/0 except [169.254.169.254/32 " + clusterCIDR + "]",
		}))
	})

	It("narrows the class's egress for boxes with their own, in each family named, and their own DNS", func() {
		resolver := crewletaiv1alpha1.NetworkPolicyPeer{
			NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{corev1.LabelMetadataName: "dns"}},
		}
		egress := crewletaiv1alpha1.NetworkPolicyPeer{
			NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{corev1.LabelMetadataName: "egress"}},
		}
		class := perCompanyClass("own-", func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Boxes.Egress = crewletaiv1alpha1.NetworkPolicyEgress{
				ExceptCIDRs: []string{"192.0.2.0/24", "fd00:10::/48"},
				To:          []crewletaiv1alpha1.NetworkPolicyPeer{egress},
			}
			c.Spec.Namespaces.PerCompany.Boxes.DNS = []crewletaiv1alpha1.NetworkPolicyPeer{resolver}
		})
		got := reconciled(company(class.Name))
		_, boxes := namesOf(got, class)

		policy := &networkingv1.NetworkPolicy{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: boxes, Name: boxesPolicyName}, policy)).To(Succeed())
		rules := egressRules(policy)
		Expect(rules).To(ContainElement(fmt.Sprintf("to pods {any} in namespaces {%s}", selectorText(resolver.NamespaceSelector))))
		Expect(rules).To(ContainElement("to 0.0.0.0/0 except [169.254.169.254/32 " + clusterCIDR + " 192.0.2.0/24]"))
		Expect(rules).To(ContainElement("to ::/0 except [fd00:ec2::254/128 fd00:10::/48]"))
		Expect(rules).To(ContainElement(fmt.Sprintf("to pods {any} in namespaces {%s}", selectorText(egress.NamespaceSelector))))
		Expect(rules).NotTo(ContainElement(ContainSubstring("models")), "the engine's egress.to is not the boxes'")
		Expect(rules).NotTo(ContainElement(ContainSubstring("kube-dns")), "a class's dns replaces the default")
	})

	It("refuses a Company whose name ends in -box, which every boxes namespace's does", func() {
		class := perCompanyClass("rsv-")
		c := companyIn(records, class.Name, func(c *crewletaiv1alpha1.Company) { c.Name = "orbit-box" })
		got := reconciled(c)
		condition := namespacesReady(got)
		Expect(condition.Status).To(Equal(metav1.ConditionFalse))
		Expect(condition.Reason).To(Equal(crewletaiv1alpha1.ReasonNameReserved))
		absentNamespace("rsv-orbit-box")
		absentNamespace("rsv-orbit-box-box")
		noEngine(got)
	})

	It("gives one name in two namespaces of a class to the older Company, whichever is reconciled first", func() {
		class := perCompanyClass("twin-", func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Labels = nil
		})
		older := company(class.Name, func(c *crewletaiv1alpha1.Company) {
			c.Spec.DeletionPolicy = crewletaiv1alpha1.DeletionPolicyDelete
		})
		other := &corev1.Namespace{GenerateName: recordsPrefix}
		Expect(k8sClient.Create(ctx, other)).To(Succeed())
		nextSecond(older)
		younger := companyIn(other.Name, class.Name)
		workload, boxes := namesOf(older, class)

		got := reconciled(younger)
		condition := namespacesReady(got)
		Expect(condition.Reason).To(Equal(crewletaiv1alpha1.ReasonNamespaceTaken))
		Expect(condition.Message).NotTo(ContainSubstring(records), "the refusal names the other Company's namespace")
		Expect(condition.Message).NotTo(ContainSubstring(workload))
		absentNamespace(workload)
		absentNamespace(boxes)
		noEngine(got)

		Expect(namespacesReady(reconciled(older)).Status).To(Equal(metav1.ConditionTrue))
		Expect(namespacesReady(reconciled(younger)).Reason).To(Equal(crewletaiv1alpha1.ReasonNamespaceTaken))

		By("deleting the refused Company, which leaves the older one's namespaces alone")
		release(younger)
		for _, name := range []string{workload, boxes} {
			ns := namespaceNamed(name)
			Expect(ns.DeletionTimestamp).To(BeNil(), "deleting the refused twin deleted %s", name)
			Expect(ns.Labels).To(HaveKeyWithValue(crewletaiv1alpha1.CompanyNamespaceLabel, records))
		}
	})

	It("does not let an older Company the class refuses claim the name", func() {
		class := perCompanyClass("adm-", func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.AllowedNamespaces = &metav1.LabelSelector{MatchLabels: map[string]string{"example.com/records": "yes"}}
		})
		refused := company(class.Name)
		Expect(meta.FindStatusCondition(reconciled(refused).Status.Conditions, crewletaiv1alpha1.ConditionAccepted).Reason).
			To(Equal(crewletaiv1alpha1.ReasonClassNotAllowed))
		admittedNS := &corev1.Namespace{GenerateName: recordsPrefix, Labels: map[string]string{"example.com/records": "yes"}}
		Expect(k8sClient.Create(ctx, admittedNS)).To(Succeed())
		nextSecond(refused)
		admitted := companyIn(admittedNS.Name, class.Name)

		Expect(namespacesReady(reconciled(admitted)).Status).To(Equal(metav1.ConditionTrue))
	})

	It("keeps the names with the Company that holds them when an older one of the name joins the class", func() {
		shared := perCompanyClass("shr-", func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces = crewletaiv1alpha1.CompanyNamespaces{Mode: crewletaiv1alpha1.CompanyNamespacesShared}
		})
		class := perCompanyClass("hold-")
		older := company(shared.Name)
		other := &corev1.Namespace{GenerateName: recordsPrefix}
		Expect(k8sClient.Create(ctx, other)).To(Succeed())
		nextSecond(older)
		holder := companyIn(other.Name, class.Name)
		Expect(namespacesReady(reconciled(holder)).Status).To(Equal(metav1.ConditionTrue))

		updateLive(older, func(c *crewletaiv1alpha1.Company) { c.Spec.EngineClassName = class.Name })
		got := reconciled(holder)
		Expect(namespacesReady(got).Status).To(Equal(metav1.ConditionTrue), "the holder lost its names to an older Company")
		Expect(got.Status.Namespaces.Workload).NotTo(BeEmpty())

		condition := namespacesReady(reconciled(older))
		Expect(condition.Reason).To(Equal(crewletaiv1alpha1.ReasonNamespaceTaken))
		Expect(condition.Message).NotTo(ContainSubstring(other.Name))
	})

	It("keeps a deleted Company whose namespaces it may not delete, and says why", func() {
		class := perCompanyClass("frb-")
		c := company(class.Name, func(c *crewletaiv1alpha1.Company) {
			c.Spec.DeletionPolicy = crewletaiv1alpha1.DeletionPolicyDelete
		})
		workload := reconciled(c).Status.Namespaces.Workload
		Expect(k8sClient.Delete(ctx, c)).To(Succeed())

		r := newReconciler()
		r.Client = forbiddenNamespaceDeletes{k8sClient}
		askedForBoxes := false
		r.APIReader = forbiddenBoxReads{Reader: k8sClient, asked: &askedForBoxes}
		log := &eventLog{}
		r.Recorder = log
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

		got := &crewletaiv1alpha1.Company{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), got)).To(Succeed(), "the Company was released")
		condition := meta.FindStatusCondition(got.Status.Conditions, crewletaiv1alpha1.ConditionNamespacesReady)
		Expect(condition.Reason).To(Equal(crewletaiv1alpha1.ReasonNamespacesNotDeleted))
		Expect(condition.Message).To(ContainSubstring("companyNamespaces.enabled"))
		Expect(log.of(c.Name)).To(ContainElement(ContainSubstring("Warning " + crewletaiv1alpha1.ReasonNamespacesNotDeleted)))
		Expect(namespaceNamed(workload).DeletionTimestamp).To(BeNil())
		Expect(askedForBoxes).To(BeFalse(), "the deletion read a boxes namespace no engine was granted")

		By("the rights given back")
		release(c)
		Expect(namespaceNamed(workload).DeletionTimestamp).NotTo(BeNil())
	})

	It("creates no namespaces for a class whose prefix conflicts with an older class's", func() {
		older := perCompanyClass("pc-")
		nextSecond(older)
		for _, prefix := range []string{"pc-x-", "p"} {
			newer := perCompanyClass(prefix, func(c *crewletaiv1alpha1.EngineClass) { c.Name = "newer-" + strings.TrimSuffix(prefix, "-") })
			c := company(newer.Name)
			got := reconciled(c)
			condition := namespacesReady(got)
			Expect(condition.Reason).To(Equal(crewletaiv1alpha1.ReasonPrefixConflict))
			Expect(condition.Message).NotTo(ContainSubstring(older.Name))
			workload, _ := namesOf(c, newer)
			absentNamespace(workload)
			noEngine(got)

			classes := &EngineClassReconciler{Client: k8sClient, APIReader: k8sClient}
			for name, want := range map[string]metav1.ConditionStatus{newer.Name: metav1.ConditionFalse, older.Name: metav1.ConditionTrue} {
				_, err := classes.Reconcile(ctx, reconcile.Request{Name: name})
				Expect(err).NotTo(HaveOccurred())
				class := &crewletaiv1alpha1.EngineClass{}
				Expect(k8sClient.Get(ctx, client.ObjectKey{Name: name}, class)).To(Succeed())
				accepted := meta.FindStatusCondition(class.Status.Conditions, crewletaiv1alpha1.ConditionAccepted)
				Expect(accepted.Status).To(Equal(want), "class %s", name)
				if want == metav1.ConditionFalse {
					Expect(accepted.Reason).To(Equal(crewletaiv1alpha1.ReasonPrefixConflict))
				}
			}
			release(c)
		}
	})

	DescribeTable("never adopts a namespace it did not create for the Company, and creates neither then",
		func(prefix, taken string, labels func(c *crewletaiv1alpha1.Company) map[string]string, reason string) {
			class := perCompanyClass(prefix)
			c := company(class.Name)
			workload, boxes := namesOf(c, class)
			name, other := workload, boxes
			if taken == "boxes" {
				name, other = boxes, workload
			}
			Expect(k8sClient.Create(ctx, &corev1.Namespace{Name: name, Labels: labels(c)})).To(Succeed())

			got := reconciled(c)
			condition := namespacesReady(got)
			Expect(condition.Status).To(Equal(metav1.ConditionFalse))
			Expect(condition.Reason).To(Equal(reason))
			Expect(got.Status.Namespaces).To(BeZero())
			ready := meta.FindStatusCondition(got.Status.Conditions, crewletaiv1alpha1.ConditionReady)
			Expect(ready.Status).To(Equal(metav1.ConditionFalse))
			Expect(ready.Reason).To(Equal(reason))
			absentNamespace(other)
			noEngine(got)
			Expect(apierrors.IsNotFound(k8sClient.Get(ctx,
				client.ObjectKey{Namespace: name, Name: namespaceGuardName}, &corev1.ResourceQuota{}))).To(BeTrue())
			if reason == crewletaiv1alpha1.ReasonNamespaceTaken {
				Expect(condition.Message).NotTo(ContainSubstring(name), "the refusal names a namespace that is not the Company's")
			}
		},
		Entry("an unlabelled workload namespace", "tk-a-", "workload",
			func(*crewletaiv1alpha1.Company) map[string]string { return nil }, crewletaiv1alpha1.ReasonNamespaceTaken),
		Entry("an unlabelled boxes namespace", "tk-b-", "boxes",
			func(*crewletaiv1alpha1.Company) map[string]string { return nil }, crewletaiv1alpha1.ReasonNamespaceTaken),
		Entry("another company's labels", "tk-c-", "workload", func(c *crewletaiv1alpha1.Company) map[string]string {
			labels := namespaceLabels(c, crewletaiv1alpha1.NamespaceComponentWorkload, nil)
			labels[crewletaiv1alpha1.CompanyLabel] = "someone-else"
			return labels
		}, crewletaiv1alpha1.ReasonNamespaceTaken),
		Entry("the Company's labels with another UID", "tk-d-", "workload", func(c *crewletaiv1alpha1.Company) map[string]string {
			labels := namespaceLabels(c, crewletaiv1alpha1.NamespaceComponentWorkload, nil)
			labels[crewletaiv1alpha1.CompanyUIDLabel] = "00000000-0000-0000-0000-000000000000"
			return labels
		}, crewletaiv1alpha1.ReasonNamespaceRetained),
	)

	It("decides whose a namespace is from the API server, not a stale cache", func() {
		class := perCompanyClass("stale-")
		c := company(class.Name)
		workload, _ := namesOf(c, class)
		Expect(k8sClient.Create(ctx, &corev1.Namespace{Name: workload})).To(Succeed())

		r := newReconciler()
		r.Client = staleNamespaces{k8sClient}
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
		Expect(err).NotTo(HaveOccurred())
		got := &crewletaiv1alpha1.Company{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), got)).To(Succeed())
		Expect(namespacesReady(got).Reason).To(Equal(crewletaiv1alpha1.ReasonNamespaceTaken))
		Expect(namespaceNamed(workload).Labels).NotTo(HaveKey(managedByLabel))
	})

	It("reports a guard the API server refuses on the status, and retries", func() {
		class := perCompanyClass("fail-")
		c := company(class.Name)
		r := newReconciler()
		r.Client = refusedQuotas{k8sClient}
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
		Expect(err).To(MatchError(ContainSubstring("quota refused")))

		got := &crewletaiv1alpha1.Company{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), got)).To(Succeed())
		condition := namespacesReady(got)
		Expect(condition.Status).To(Equal(metav1.ConditionFalse))
		Expect(condition.Reason).To(Equal(crewletaiv1alpha1.ReasonGuardsNotApplied))
		Expect(condition.Message).To(ContainSubstring("quota refused"))
		Expect(got.Status.Namespaces).To(BeZero())
		noEngine(got)

		Expect(namespacesReady(reconciled(c)).Status).To(Equal(metav1.ConditionTrue))
	})

	It("waits for a namespace that is still being deleted, and says since when", func() {
		class := perCompanyClass("term-")
		c := company(class.Name)
		got := reconciled(c)
		Expect(k8sClient.Delete(ctx, namespaceNamed(got.Status.Namespaces.Boxes))).To(Succeed())

		got = reconciled(c)
		condition := namespacesReady(got)
		Expect(condition.Status).To(Equal(metav1.ConditionFalse))
		Expect(condition.Reason).To(Equal(crewletaiv1alpha1.ReasonNamespaceTerminating))
		Expect(condition.Message).To(ContainSubstring("is being deleted, since"))
		Expect(got.Status.Namespaces.Workload).NotTo(BeEmpty(), "the engine's namespace was forgotten while another is deleted")
	})

	It("takes back every guard someone changed", func() {
		class := perCompanyClass("heal-")
		c := company(class.Name)
		workload, boxes := namesOf(reconciled(c), class)

		ns := namespaceNamed(workload)
		delete(ns.Labels, "pod-security.kubernetes.io/enforce")
		ns.Labels["pod-security.kubernetes.io/warn"] = "privileged"
		Expect(k8sClient.Update(ctx, ns)).To(Succeed())
		quota := &corev1.ResourceQuota{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: workload, Name: namespaceGuardName}, quota)).To(Succeed())
		quota.Spec.Hard = corev1.ResourceList{corev1.ResourceRequestsCPU: resource.MustParse("400")}
		Expect(k8sClient.Update(ctx, quota)).To(Succeed())
		limits := &corev1.LimitRange{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: boxes, Name: namespaceGuardName}, limits)).To(Succeed())
		limits.Spec.Limits[0].Max = corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("64Gi")}
		Expect(k8sClient.Update(ctx, limits)).To(Succeed())
		Expect(k8sClient.Delete(ctx, &networkingv1.NetworkPolicy{Namespace: workload, Name: defaultDenyName})).To(Succeed())
		Expect(k8sClient.Delete(ctx, &networkingv1.NetworkPolicy{Namespace: boxes, Name: boxesPolicyName})).To(Succeed())

		// Each change reaches the Company through its watch.
		Expect(companyOfLabels(ctx, ns)).To(ConsistOf(reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)}))
		Expect(companyOfLabels(ctx, quota)).To(ConsistOf(reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)}))
		Expect(companyOfLabels(ctx, limits)).To(ConsistOf(reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)}))

		reconciled(c)
		for k, v := range podSecurityLabels {
			Expect(namespaceNamed(workload).Labels).To(HaveKeyWithValue(k, v))
		}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(quota), quota)).To(Succeed())
		Expect(quota.Spec.Hard).To(Equal(corev1.ResourceList{corev1.ResourceRequestsCPU: resource.MustParse("4")}))
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(limits), limits)).To(Succeed())
		Expect(limits.Spec.Limits[0].Max).To(HaveKeyWithValue(corev1.ResourceMemory, resource.MustParse("2Gi")))
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: workload, Name: defaultDenyName}, &networkingv1.NetworkPolicy{})).To(Succeed())
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: boxes, Name: boxesPolicyName}, &networkingv1.NetworkPolicy{})).To(Succeed())
	})

	It("drops a label its class no longer sets, and keeps one somebody else set", func() {
		class := perCompanyClass("lbl-")
		c := company(class.Name)
		workload, boxes := namesOf(reconciled(c), class)
		ns := namespaceNamed(workload)
		ns.Labels[teamLabel] = teamValue
		Expect(k8sClient.Update(ctx, ns)).To(Succeed())

		updateLive(class, func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Labels = map[string]string{tierLabel: tierValue}
		})
		reconciled(c)
		for _, name := range []string{workload, boxes} {
			labels := namespaceNamed(name).Labels
			Expect(labels).To(HaveKeyWithValue(tierLabel, tierValue))
			Expect(labels).NotTo(HaveKey(groupLabel), "namespace %s kept a label its class dropped", name)
		}
		Expect(namespaceNamed(workload).Labels).To(HaveKeyWithValue(teamLabel, teamValue))
	})

	It("reports no namespaces under a class that creates none", func() {
		class := perCompanyClass("off-", func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces = crewletaiv1alpha1.CompanyNamespaces{Mode: crewletaiv1alpha1.CompanyNamespacesShared}
		})
		got := reconciled(company(class.Name))
		Expect(meta.FindStatusCondition(got.Status.Conditions, crewletaiv1alpha1.ConditionNamespacesReady)).To(BeNil())
		Expect(got.Status.Namespaces).To(BeZero())
	})

	It("deletes both namespaces with the Company under deletionPolicy Delete", func() {
		class := perCompanyClass("del-")
		c := company(class.Name, func(c *crewletaiv1alpha1.Company) {
			c.Spec.DeletionPolicy = crewletaiv1alpha1.DeletionPolicyDelete
		})
		got := reconciled(c)
		release(c)

		Expect(namespaceNamed(got.Status.Namespaces.Workload).DeletionTimestamp).NotTo(BeNil())
		Expect(namespaceNamed(got.Status.Namespaces.Boxes).DeletionTimestamp).NotTo(BeNil())
	})

	It("keeps the workload namespace under deletionPolicy Retain, and gives it to a new Company only when an administrator does", func() {
		class := perCompanyClass("ret-")
		c := company(class.Name, func(c *crewletaiv1alpha1.Company) {
			c.Spec.DeletionPolicy = crewletaiv1alpha1.DeletionPolicyRetain
		})
		first := reconciled(c)
		workload, boxes := first.Status.Namespaces.Workload, first.Status.Namespaces.Boxes
		release(c)

		Expect(dataStatefulSetsOf(first)).To(BeEmpty(), "the engine was not stopped")
		kept := namespaceNamed(workload)
		Expect(kept.DeletionTimestamp).To(BeNil())
		Expect(kept.Labels).To(HaveKeyWithValue(crewletaiv1alpha1.CompanyUIDLabel, string(first.UID)))
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: workload, Name: namespaceGuardName}, &corev1.ResourceQuota{})).To(Succeed())
		Expect(namespaceNamed(boxes).DeletionTimestamp).NotTo(BeNil())

		// The boxes namespace never finishes deleting in envtest, which
		// runs no namespace controller; the workload one is checked first.
		again := company(class.Name)
		condition := namespacesReady(reconciled(again))
		Expect(condition.Reason).To(Equal(crewletaiv1alpha1.ReasonNamespaceRetained))
		Expect(condition.Message).To(ContainSubstring(crewletaiv1alpha1.CompanyUIDLabel + "=" + string(again.UID)))
		Expect(namespaceNamed(workload).Labels).To(HaveKeyWithValue(crewletaiv1alpha1.CompanyUIDLabel, string(first.UID)))

		By("an administrator labelling it with the new Company's UID")
		kept = namespaceNamed(workload)
		kept.Labels[crewletaiv1alpha1.CompanyUIDLabel] = string(again.UID)
		Expect(k8sClient.Update(ctx, kept)).To(Succeed())
		Expect(namespacesReady(reconciled(again)).Reason).To(Equal(crewletaiv1alpha1.ReasonNamespaceTerminating),
			"the workload namespace is the new Company's, and the old boxes namespace is still going")
	})
	It("runs the engine and everything the operator makes for it in the workload namespace, owned by labels", func() {
		Expect(k8sClient.Create(ctx, &corev1.Secret{
			Namespace: records, Name: "app-secrets", Data: map[string][]byte{appTokenKey: []byte("s3cret")},
		})).To(Succeed())
		class := perCompanyClass("eng-")
		c := company(class.Name, func(c *crewletaiv1alpha1.Company) {
			c.Spec.Runtime.Env = []crewletaiv1alpha1.EnvVar{{
				Name:      "APP_TOKEN",
				ValueFrom: crewletaiv1alpha1.SecretValueSource{SecretKeyRef: crewletaiv1alpha1.SecretKeyReference{Name: "app-secrets", Key: appTokenKey}},
			}}
		})
		got := reconciled(c)
		workload := got.Status.Namespaces.Workload
		Expect(workload).NotTo(BeEmpty())

		for _, obj := range []client.Object{
			&appsv1.StatefulSet{Name: dataStatefulSetName(c)},
			&corev1.Service{Name: engineServiceName(c)},
			&corev1.Service{Name: dataServiceName(c)},
			&corev1.ServiceAccount{Name: serviceAccountName(c)},
			&corev1.Secret{Name: keyringSecretName(c)},
			&corev1.Secret{Name: apiTokensSecretName(c)},
			&corev1.Secret{Name: bootstrapSecretName(c)},
			&networkingv1.NetworkPolicy{Name: networkPolicyName(c)},
		} {
			name := obj.GetName()
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: workload, Name: name}, obj)).To(Succeed(), "%T %s", obj, name)
			Expect(obj.GetOwnerReferences()).To(BeEmpty(), "%T %s has an owner the garbage collector cannot find", obj, name)
			Expect(obj.GetLabels()).To(HaveKeyWithValue(crewletaiv1alpha1.CompanyNamespaceLabel, records))
			Expect(companyOfLabels(ctx, obj)).To(ConsistOf(reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)}))
			Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Namespace: records, Name: name}, obj))).
				To(BeTrue(), "%T %s is in the Company's namespace too", obj, name)
		}

		Expect(got.Status.Endpoints.API).To(ContainSubstring("." + workload + ".svc"))
		Expect(got.Status.APIAccessSecretRef.Name).To(Equal(apiAccessSecretName(c)))
		access := &corev1.Secret{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: records, Name: apiAccessSecretName(c)}, access)).
			To(Succeed(), "the API access Secret is where the Company's consumers read it")
		Expect(metav1.IsControlledBy(access, got)).To(BeTrue())
		Expect(string(access.Data[crewletaiv1alpha1.APIAccessURLKey])).To(ContainSubstring("." + workload + ".svc"))

		bootstrap := &corev1.Secret{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: workload, Name: bootstrapSecretName(c)}, bootstrap)).To(Succeed())
		Expect(string(bootstrap.Data[companyKeyEnvPrefix+"APP_TOKEN"])).To(Equal("s3cret"))
		sts := &appsv1.StatefulSet{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: workload, Name: dataStatefulSetName(c)}, sts)).To(Succeed())
		var token *corev1.EnvVar
		for i, e := range sts.Spec.Template.Spec.Containers[0].Env {
			if e.Name == "APP_TOKEN" {
				token = &sts.Spec.Template.Spec.Containers[0].Env[i]
			}
		}
		Expect(token).NotTo(BeNil())
		Expect(token.ValueFrom.SecretKeyRef.Name).To(Equal(bootstrapSecretName(c)), "the pod reads a Secret of another namespace")
		Expect(token.ValueFrom.SecretKeyRef.Key).To(Equal(companyKeyEnvPrefix + "APP_TOKEN"))
	})

	It("refuses a Company that moves from a class without namespaces to one with them", func() {
		shared := perCompanyClass("from-", func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces = crewletaiv1alpha1.CompanyNamespaces{Mode: crewletaiv1alpha1.CompanyNamespacesShared}
		})
		class := perCompanyClass("to-")
		c := company(shared.Name)
		reconciled(c)
		Expect(dataStatefulSetsOf(c)).To(HaveLen(1))

		updateLive(c, func(c *crewletaiv1alpha1.Company) { c.Spec.EngineClassName = class.Name })
		got := reconciled(c)
		accepted := meta.FindStatusCondition(got.Status.Conditions, crewletaiv1alpha1.ConditionAccepted)
		Expect(accepted.Status).To(Equal(metav1.ConditionFalse))
		Expect(accepted.Reason).To(Equal(crewletaiv1alpha1.ReasonNamespacesModeChanged))
		workload, _ := namesOf(c, class)
		absentNamespace(workload)
		Expect(dataStatefulSetsOf(c)).To(HaveLen(1), "a second engine was started")
	})

	It("refuses a Company that moves from a class with namespaces to one without them", func() {
		class := perCompanyClass("back-")
		shared := perCompanyClass("plain-", func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces = crewletaiv1alpha1.CompanyNamespaces{Mode: crewletaiv1alpha1.CompanyNamespacesShared}
		})
		c := company(class.Name)
		workload := reconciled(c).Status.Namespaces.Workload

		updateLive(c, func(c *crewletaiv1alpha1.Company) { c.Spec.EngineClassName = shared.Name })
		got := reconciled(c)
		accepted := meta.FindStatusCondition(got.Status.Conditions, crewletaiv1alpha1.ConditionAccepted)
		Expect(accepted.Reason).To(Equal(crewletaiv1alpha1.ReasonNamespacesModeChanged))
		Expect(got.Status.Namespaces.Workload).To(Equal(workload), "the engine's namespace was forgotten")
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx,
			client.ObjectKey{Namespace: records, Name: dataStatefulSetName(c)}, &appsv1.StatefulSet{}))).
			To(BeTrue(), "a second engine was started in the Company's namespace")
	})

	It("stops the engine where it runs after a guard failure, whatever the status says", func() {
		class := perCompanyClass("lost-")
		c := company(class.Name, func(c *crewletaiv1alpha1.Company) {
			c.Spec.DeletionPolicy = crewletaiv1alpha1.DeletionPolicyRetain
		})
		workload := reconciled(c).Status.Namespaces.Workload
		Expect(dataStatefulSetsOf(c)).To(HaveLen(1))

		r := newReconciler()
		r.Client = refusedQuotas{k8sClient}
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
		Expect(err).To(HaveOccurred())
		got := &crewletaiv1alpha1.Company{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), got)).To(Succeed())
		Expect(namespacesReady(got).Reason).To(Equal(crewletaiv1alpha1.ReasonGuardsNotApplied))
		Expect(got.Status.Namespaces.Workload).To(Equal(workload), "a guard failure lost where the engine runs")

		By("a status that names no namespace")
		updateStatusLive(got, func(c *crewletaiv1alpha1.Company) { c.Status.Namespaces = crewletaiv1alpha1.CompanyNamespacesStatus{} })
		release(c)
		Expect(dataStatefulSetsOf(c)).To(BeEmpty(), "the Company was released while its engine ran")
	})

	It("keeps a deleted Company while it cannot find where its engine runs", func() {
		class := perCompanyClass("blind-")
		c := company(class.Name)
		reconciled(c)
		Expect(k8sClient.Delete(ctx, c)).To(Succeed())

		r := newReconciler()
		r.APIReader = failingNamespaceLists{k8sClient}
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
		Expect(err).To(MatchError(ContainSubstring("did not answer")))
		got := &crewletaiv1alpha1.Company{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), got)).To(Succeed())
		Expect(got.Finalizers).To(ContainElement(crewletaiv1alpha1.CompanyFinalizer))
		Expect(dataStatefulSetsOf(c)).To(HaveLen(1))
		release(c)
	})

	// oldPeer is where the boxes of a company of fromClass may connect, which
	// a class it moves to does not name.
	oldPeer := crewletaiv1alpha1.NetworkPolicyPeer{
		NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{corev1.LabelMetadataName: "old-peer"}},
	}
	// fromClass is perCompanyClass's class with a quota key and a boxes
	// egress peer that movedClass's lacks, which a move takes off.
	fromClass := func(prefix string, mutate ...func(*crewletaiv1alpha1.EngineClass)) *crewletaiv1alpha1.EngineClass {
		GinkgoHelper()
		return perCompanyClass(prefix, append([]func(*crewletaiv1alpha1.EngineClass){func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Workload.Quota[corev1.ResourcePods] = resource.MustParse("20")
			c.Spec.Namespaces.PerCompany.Boxes.Egress.To = []crewletaiv1alpha1.NetworkPolicyPeer{oldPeer}
		}}, mutate...)...)
	}

	// movedClass is a class with namespaces like perCompanyClass's, whose
	// labels, guards and data pods all differ from them.
	movedClass := func(prefix string, mutate ...func(*crewletaiv1alpha1.EngineClass)) *crewletaiv1alpha1.EngineClass {
		GinkgoHelper()
		return perCompanyClass(prefix, append([]func(*crewletaiv1alpha1.EngineClass){func(c *crewletaiv1alpha1.EngineClass) {
			settings := &c.Spec.Namespaces.PerCompany
			settings.Labels = map[string]string{tierLabel: tierValue}
			settings.Workload.Quota = corev1.ResourceList{corev1.ResourceRequestsCPU: resource.MustParse("8")}
			settings.Workload.Containers = crewletaiv1alpha1.ContainerLimits{
				DefaultRequest: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("200m")},
			}
			settings.Boxes.Quota = corev1.ResourceList{corev1.ResourcePods: resource.MustParse("4")}
			settings.Boxes.Egress = crewletaiv1alpha1.NetworkPolicyEgress{ExceptCIDRs: []string{"192.0.2.0/24"}}
			c.Spec.Data.Resources = &corev1.ResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("3Gi")},
			}
		}}, mutate...)...)
	}

	// keptUnder checks that a Company which moved to class runs where it ran,
	// in the namespaces it had, under class's guards and data pods alone.
	keptUnder := func(got *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, had crewletaiv1alpha1.CompanyNamespacesStatus) {
		GinkgoHelper()
		accepted := meta.FindStatusCondition(got.Status.Conditions, crewletaiv1alpha1.ConditionAccepted)
		Expect(accepted.Status).To(Equal(metav1.ConditionTrue), "the class change was refused: %s", accepted.Message)
		Expect(namespacesReady(got).Status).To(Equal(metav1.ConditionTrue))
		Expect(got.Status.Namespaces).To(Equal(had), "the Company's namespaces moved")
		moved, movedBoxes := namesOf(got, class)
		absentNamespace(moved)
		absentNamespace(movedBoxes)

		for _, name := range []string{had.Workload, had.Boxes} {
			ns := namespaceNamed(name)
			Expect(ns.DeletionTimestamp).To(BeNil())
			Expect(ns.Labels).To(HaveKeyWithValue(crewletaiv1alpha1.CompanyUIDLabel, string(got.UID)))
			Expect(ns.Labels).To(HaveKeyWithValue(tierLabel, tierValue))
			Expect(ns.Labels).NotTo(HaveKey(groupLabel), "namespace %s kept the old class's labels", name)
		}
		quota := &corev1.ResourceQuota{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: had.Workload, Name: namespaceGuardName}, quota)).To(Succeed())
		Expect(quota.Spec.Hard).To(Equal(corev1.ResourceList{corev1.ResourceRequestsCPU: resource.MustParse("8")}))
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: had.Boxes, Name: namespaceGuardName}, quota)).To(Succeed())
		Expect(quota.Spec.Hard).To(Equal(corev1.ResourceList{corev1.ResourcePods: resource.MustParse("4")}))
		limits := &corev1.LimitRange{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: had.Workload, Name: namespaceGuardName}, limits)).To(Succeed())
		Expect(limits.Spec.Limits[0].DefaultRequest).To(HaveKeyWithValue(corev1.ResourceCPU, resource.MustParse("200m")))
		policy := &networkingv1.NetworkPolicy{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: had.Boxes, Name: boxesPolicyName}, policy)).To(Succeed())
		Expect(egressRules(policy)).To(ContainElement("to 0.0.0.0/0 except [169.254.169.254/32 " + clusterCIDR + " 192.0.2.0/24]"))
		Expect(egressRules(policy)).NotTo(ContainElement(ContainSubstring("old-peer")), "the old class's boxes peer stayed")

		sets := dataStatefulSetsOf(got)
		Expect(sets).To(HaveLen(1), "a second engine was started")
		Expect(sets[0].Namespace).To(Equal(had.Workload))
		Expect(sets[0].Spec.Template.Spec.Containers[0].Resources.Requests).
			To(HaveKeyWithValue(corev1.ResourceMemory, resource.MustParse("3Gi")), "the engine did not take the new class's data pods")
	}

	It("keeps the namespaces of a Company that names another class with namespaces, under that class's guards", func() {
		first := fromClass("one-")
		second := movedClass("two-")
		c := company(first.Name)
		had := reconciled(c).Status.Namespaces
		Expect(had.Workload).NotTo(BeEmpty())

		updateLive(c, func(c *crewletaiv1alpha1.Company) { c.Spec.EngineClassName = second.Name })
		keptUnder(reconciled(c), second, had)

		By("naming the first class again")
		updateLive(c, func(c *crewletaiv1alpha1.Company) { c.Spec.EngineClassName = first.Name })
		got := reconciled(c)
		Expect(got.Status.Namespaces).To(Equal(had))
		for _, name := range []string{had.Workload, had.Boxes} {
			Expect(namespaceNamed(name).Labels).To(HaveKeyWithValue(groupLabel, "blue"))
			Expect(namespaceNamed(name).Labels).NotTo(HaveKey(tierLabel))
		}
		quota := &corev1.ResourceQuota{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: had.Workload, Name: namespaceGuardName}, quota)).To(Succeed())
		Expect(quota.Spec.Hard).To(Equal(corev1.ResourceList{
			corev1.ResourceRequestsCPU: resource.MustParse("4"), corev1.ResourcePods: resource.MustParse("20"),
		}))
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: had.Boxes, Name: namespaceGuardName}, quota)).To(Succeed())
		Expect(quota.Spec.Hard).To(Equal(corev1.ResourceList{corev1.ResourcePods: resource.MustParse("8")}))
		limits := &corev1.LimitRange{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: had.Workload, Name: namespaceGuardName}, limits)).To(Succeed())
		Expect(limits.Spec.Limits[0].DefaultRequest).To(Equal(corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m")}))
		policy := &networkingv1.NetworkPolicy{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: had.Boxes, Name: boxesPolicyName}, policy)).To(Succeed())
		rules := egressRules(policy)
		Expect(rules).To(ContainElement("to 0.0.0.0/0 except [169.254.169.254/32 " + clusterCIDR + "]"))
		Expect(rules).To(ContainElement(fmt.Sprintf("to pods {any} in namespaces {%s}", selectorText(oldPeer.NamespaceSelector))))
		sets := dataStatefulSetsOf(got)
		Expect(sets).To(HaveLen(1))
		Expect(sets[0].Namespace).To(Equal(had.Workload))
		Expect(sets[0].Spec.Template.Spec.Containers[0].Resources.Requests).NotTo(HaveKey(corev1.ResourceMemory))
	})

	It("finishes a move whose guards the API server refused right after the class changed", func() {
		first := fromClass("int1-")
		second := movedClass("int2-")
		c := company(first.Name)
		had := reconciled(c).Status.Namespaces
		before := dataStatefulSetsOf(c)[0]

		updateLive(c, func(c *crewletaiv1alpha1.Company) { c.Spec.EngineClassName = second.Name })
		r := newReconciler()
		r.Client = refusedQuotas{k8sClient}
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
		Expect(err).To(MatchError(ContainSubstring("quota refused")))
		got := &crewletaiv1alpha1.Company{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), got)).To(Succeed())
		Expect(namespacesReady(got).Reason).To(Equal(crewletaiv1alpha1.ReasonGuardsNotApplied))
		Expect(got.Status.Namespaces).To(Equal(had), "a guard failure lost where the engine runs")
		sets := dataStatefulSetsOf(got)
		Expect(sets).To(HaveLen(1))
		Expect(sets[0].Namespace).To(Equal(had.Workload))
		Expect(sets[0].Generation).To(Equal(before.Generation), "the engine rolled onto the new class before its guards held")

		keptUnder(reconciled(c), second, had)
	})

	It("keeps the namespaces of a Company whose default class moves to another class with namespaces", func() {
		was := fromClass("dfa-", func(c *crewletaiv1alpha1.EngineClass) {
			c.Annotations = map[string]string{crewletaiv1alpha1.DefaultEngineClassAnnotation: defaultClassValue}
		})
		now := movedClass("dfb-")
		c := company("")
		had := reconciled(c).Status.Namespaces
		Expect(had.Workload).NotTo(BeEmpty())

		updateLive(was, func(c *crewletaiv1alpha1.EngineClass) { c.Annotations = nil })
		updateLive(now, func(c *crewletaiv1alpha1.EngineClass) {
			c.Annotations = map[string]string{crewletaiv1alpha1.DefaultEngineClassAnnotation: defaultClassValue}
		})
		keptUnder(reconciled(c), now, had)
	})

	It("gives a Company of a moved one's name the names of the class it joins", func() {
		first := perCompanyClass("mva-")
		second := perCompanyClass("mvb-")
		moved := company(first.Name)
		had := reconciled(moved).Status.Namespaces
		updateLive(moved, func(c *crewletaiv1alpha1.Company) { c.Spec.EngineClassName = second.Name })
		Expect(reconciled(moved).Status.Namespaces).To(Equal(had))

		other := &corev1.Namespace{GenerateName: recordsPrefix}
		Expect(k8sClient.Create(ctx, other)).To(Succeed())
		nextSecond(moved)
		younger := companyIn(other.Name, second.Name)
		got := reconciled(younger)
		Expect(namespacesReady(got).Status).To(Equal(metav1.ConditionTrue),
			"the older Company of the name, which keeps namespaces of other names, holds the class's names")
		workload, boxes := namesOf(younger, second)
		Expect(got.Status.Namespaces).To(Equal(crewletaiv1alpha1.CompanyNamespacesStatus{Workload: workload, Boxes: boxes}))
		Expect(namespacesReady(reconciled(moved)).Status).To(Equal(metav1.ConditionTrue))
		Expect(namespaceNamed(had.Workload).Labels).To(HaveKeyWithValue(crewletaiv1alpha1.CompanyUIDLabel, string(moved.UID)))
	})

	It("refuses a Company the namespaces a moved one keeps would go to, under a new class of the old prefix", func() {
		first := perCompanyClass("tkn-", func(c *crewletaiv1alpha1.EngineClass) { c.Name = "tkn-first" })
		second := perCompanyClass("tko-")
		moved := company(first.Name)
		had := reconciled(moved).Status.Namespaces
		updateLive(moved, func(c *crewletaiv1alpha1.Company) { c.Spec.EngineClassName = second.Name })
		Expect(reconciled(moved).Status.Namespaces).To(Equal(had))
		Expect(k8sClient.Delete(ctx, first)).To(Succeed())

		again := perCompanyClass("tkn-", func(c *crewletaiv1alpha1.EngineClass) { c.Name = "tkn-again" })
		other := &corev1.Namespace{GenerateName: recordsPrefix}
		Expect(k8sClient.Create(ctx, other)).To(Succeed())
		newcomer := companyIn(other.Name, again.Name)
		got := reconciled(newcomer)
		condition := namespacesReady(got)
		Expect(condition.Reason).To(Equal(crewletaiv1alpha1.ReasonNamespaceTaken))
		Expect(condition.Message).NotTo(ContainSubstring(had.Workload))
		noEngine(got)
		Expect(namespaceNamed(had.Workload).Labels).To(HaveKeyWithValue(crewletaiv1alpha1.CompanyUIDLabel, string(moved.UID)))
		Expect(namespacesReady(reconciled(moved)).Status).To(Equal(metav1.ConditionTrue))
	})

	It("finds the workload namespace a moved Company kept under Retain when it is created again under its new class", func() {
		first := perCompanyClass("rk1-")
		second := perCompanyClass("rk2-")
		c := company(first.Name, func(c *crewletaiv1alpha1.Company) {
			c.Spec.DeletionPolicy = crewletaiv1alpha1.DeletionPolicyRetain
		})
		had := reconciled(c).Status.Namespaces
		updateLive(c, func(c *crewletaiv1alpha1.Company) { c.Spec.EngineClassName = second.Name })
		Expect(reconciled(c).Status.Namespaces).To(Equal(had))
		release(c)
		Expect(namespaceNamed(had.Workload).DeletionTimestamp).To(BeNil())

		again := company(second.Name)
		got := reconciled(again)
		condition := namespacesReady(got)
		Expect(condition.Reason).To(Equal(crewletaiv1alpha1.ReasonNamespaceRetained))
		Expect(condition.Message).To(ContainSubstring("Namespace " + had.Workload + " "))
		Expect(condition.Message).To(ContainSubstring(crewletaiv1alpha1.CompanyUIDLabel + "=" + string(again.UID)))
		Expect(got.Status.Namespaces).To(BeZero())
		workload, boxes := namesOf(again, second)
		absentNamespace(workload)
		absentNamespace(boxes)
		noEngine(got)
		// Its deletion or relabelling wakes the Company it holds back.
		Expect(newReconciler().companiesInNamespace(ctx, namespaceNamed(had.Workload))).
			To(ContainElement(reconcile.Request{NamespacedName: client.ObjectKeyFromObject(again)}))

		By("an administrator labelling it with the new Company's UID")
		kept := namespaceNamed(had.Workload)
		kept.Labels[crewletaiv1alpha1.CompanyUIDLabel] = string(again.UID)
		Expect(k8sClient.Update(ctx, kept)).To(Succeed())
		got = reconciled(again)
		Expect(got.Status.Namespaces.Workload).To(Equal(had.Workload))
		Expect(namespacesReady(got).Reason).To(Equal(crewletaiv1alpha1.ReasonNamespaceTerminating),
			"the kept workload namespace is the new Company's, and the old boxes namespace is still going")
		absentNamespace(workload)
	})

	It("refuses a Company whose namespaces name no one place, and leaves its engine as it is", func() {
		class := perCompanyClass("amb-")
		c := company(class.Name)
		got := reconciled(c)
		had := got.Status.Namespaces
		refusedWith := func(want string) {
			GinkgoHelper()
			got := reconciled(c)
			accepted := meta.FindStatusCondition(got.Status.Conditions, crewletaiv1alpha1.ConditionAccepted)
			Expect(accepted.Status).To(Equal(metav1.ConditionFalse))
			Expect(accepted.Reason).To(Equal(crewletaiv1alpha1.ReasonNamespacesAmbiguous))
			Expect(accepted.Message).To(ContainSubstring(want))
			sets := dataStatefulSetsOf(got)
			Expect(sets).To(HaveLen(1), "a second engine was started")
			Expect(sets[0].Namespace).To(Equal(had.Workload))
		}

		By("a second namespace labelled as its workload namespace")
		extra := &corev1.Namespace{Name: "amb-orbit-extra", Labels: namespaceLabels(got, crewletaiv1alpha1.NamespaceComponentWorkload, nil)}
		Expect(k8sClient.Create(ctx, extra)).To(Succeed())
		refusedWith("namespaces " + had.Workload + ", " + extra.Name + " all carry its UID as its workload namespace")
		delete(extra.Labels, crewletaiv1alpha1.CompanyUIDLabel)
		Expect(k8sClient.Update(ctx, extra)).To(Succeed())
		Expect(meta.IsStatusConditionTrue(reconciled(c).Status.Conditions, crewletaiv1alpha1.ConditionAccepted)).To(BeTrue())

		By("a boxes namespace not named after the workload one")
		boxes := &corev1.Namespace{Name: "amb-other-box", Labels: namespaceLabels(got, crewletaiv1alpha1.NamespaceComponentBoxes, nil)}
		Expect(k8sClient.Create(ctx, boxes)).To(Succeed())
		own := namespaceNamed(had.Boxes)
		delete(own.Labels, crewletaiv1alpha1.CompanyUIDLabel)
		Expect(k8sClient.Update(ctx, own)).To(Succeed())
		refusedWith("its boxes namespace " + boxes.Name + " is not named after its workload namespace " + had.Workload)
	})

	It("keeps only the volumes and the keyring under deletionPolicy Retain", func() {
		class := perCompanyClass("keep-")
		c := company(class.Name, func(c *crewletaiv1alpha1.Company) {
			c.Spec.DeletionPolicy = crewletaiv1alpha1.DeletionPolicyRetain
		})
		workload := reconciled(c).Status.Namespaces.Workload
		release(c)

		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: workload, Name: keyringSecretName(c)}, &corev1.Secret{})).
			To(Succeed(), "the keyring that opens the kept volumes is gone")
		for _, obj := range []client.Object{
			&corev1.Secret{Name: apiTokensSecretName(c)},
			&corev1.Secret{Name: bootstrapSecretName(c)},
			&corev1.Service{Name: engineServiceName(c)},
			&corev1.Service{Name: dataServiceName(c)},
			&networkingv1.NetworkPolicy{Name: networkPolicyName(c)},
		} {
			err := k8sClient.Get(ctx, client.ObjectKey{Namespace: workload, Name: obj.GetName()}, obj)
			Expect(apierrors.IsNotFound(err)).To(BeTrue(), "%T %s outlived the Company", obj, obj.GetName())
		}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: workload, Name: defaultDenyName}, &networkingv1.NetworkPolicy{})).
			To(Succeed(), "the kept namespace lost its guards")
	})

	It("refuses a Company whose objects would be named as a guard", func() {
		class := perCompanyClass("grd-")
		c := companyIn(records, class.Name, func(c *crewletaiv1alpha1.Company) { c.Name = "crewlet-boxes-to" })
		got := reconciled(c)
		Expect(namespacesReady(got).Reason).To(Equal(crewletaiv1alpha1.ReasonNameReserved))
		noEngine(got)
	})

	// podPolicy is an object of the suite's own namespaced kind with a label
	// and a spec of its own, as a class lists it, changed by each of mutate.
	podPolicy := func(name string, mutate ...func(*unstructured.Unstructured)) crewletaiv1alpha1.NamespaceObject {
		return objectOf(podPolicyGVK, name, append([]func(*unstructured.Unstructured){func(obj *unstructured.Unstructured) {
			obj.SetLabels(map[string]string{tierLabel: tierValue})
			Expect(unstructured.SetNestedStringSlice(obj.Object, []string{securityGroup}, "spec", "securityGroups")).To(Succeed())
		}}, mutate...)...)
	}
	objectIn := func(gvk schema.GroupVersionKind, namespace, name string) *unstructured.Unstructured {
		GinkgoHelper()
		obj := &unstructured.Unstructured{}
		obj.SetGroupVersionKind(gvk)
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, obj)).To(Succeed(),
			"%s %s/%s is missing", gvk.Kind, namespace, name)
		return obj
	}
	absentObject := func(gvk schema.GroupVersionKind, namespace, name string) {
		GinkgoHelper()
		obj := &unstructured.Unstructured{}
		obj.SetGroupVersionKind(gvk)
		err := k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, obj)
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "%s %s/%s is still there (%v)", gvk.Kind, namespace, name, err)
	}

	It("applies a class's objects in each namespace with the Company's labels, and prunes what it no longer lists", func() {
		configMap := objectOf(configMapGVK, settingsName)
		class := perCompanyClass("obj-", func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Workload.Objects = []crewletaiv1alpha1.NamespaceObject{podPolicy(policyName), configMap}
			c.Spec.Namespaces.PerCompany.Boxes.Objects = []crewletaiv1alpha1.NamespaceObject{podPolicy(boxesObjectName)}
		})
		c := company(class.Name)
		got := reconciled(c)
		Expect(namespacesReady(got).Status).To(Equal(metav1.ConditionTrue))
		workload, boxes := namesOf(got, class)

		for namespace, name := range map[string]string{workload: policyName, boxes: boxesObjectName} {
			component := namespaceNamed(namespace).Labels[componentLabel]
			policy := objectIn(podPolicyGVK, namespace, name)
			Expect(policy.GetLabels()).To(HaveKeyWithValue(tierLabel, tierValue), "the object's own label is gone")
			for k, v := range objectLabels(got, component) {
				Expect(policy.GetLabels()).To(HaveKeyWithValue(k, v))
			}
			Expect(policy.GetOwnerReferences()).To(BeEmpty())
			groups, _, err := unstructured.NestedStringSlice(policy.Object, "spec", "securityGroups")
			Expect(err).NotTo(HaveOccurred())
			Expect(groups).To(Equal([]string{securityGroup}))
		}
		objectIn(configMapGVK, workload, settingsName)
		absentObject(configMapGVK, boxes, settingsName)
		Expect(namespaceNamed(workload).Annotations).To(HaveKeyWithValue(appliedKindsAnnotation, "ConfigMap,PodPolicy.example.com"))
		Expect(namespaceNamed(boxes).Annotations).To(HaveKeyWithValue(appliedKindsAnnotation, "PodPolicy.example.com"))

		By("an object of the kind that the operator did not apply, which it leaves alone")
		theirs := &unstructured.Unstructured{}
		theirs.SetGroupVersionKind(podPolicyGVK)
		theirs.SetNamespace(workload)
		theirs.SetName("theirs")
		Expect(k8sClient.Create(ctx, theirs)).To(Succeed())

		By("a class that renames one object and lists no ConfigMap any more")
		updateLive(class, func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Workload.Objects = []crewletaiv1alpha1.NamespaceObject{podPolicy(policyName + "-v2")}
		})
		Expect(namespacesReady(reconciled(c)).Status).To(Equal(metav1.ConditionTrue))
		objectIn(podPolicyGVK, workload, policyName+"-v2")
		absentObject(podPolicyGVK, workload, policyName)
		absentObject(configMapGVK, workload, settingsName)
		objectIn(podPolicyGVK, workload, "theirs")
		objectIn(podPolicyGVK, boxes, boxesObjectName)
		Expect(namespaceNamed(workload).Annotations).To(HaveKeyWithValue(appliedKindsAnnotation, "PodPolicy.example.com"))

		By("a class that lists none")
		updateLive(class, func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Workload.Objects = nil
			c.Spec.Namespaces.PerCompany.Boxes.Objects = nil
		})
		Expect(namespacesReady(reconciled(c)).Status).To(Equal(metav1.ConditionTrue))
		absentObject(podPolicyGVK, workload, policyName+"-v2")
		absentObject(podPolicyGVK, boxes, boxesObjectName)
		objectIn(podPolicyGVK, workload, "theirs")
		Expect(namespaceNamed(workload).Annotations).To(HaveKeyWithValue(appliedKindsAnnotation, ""))
	})

	It("keeps a class's objects with the guards of a workload namespace kept under deletionPolicy Retain", func() {
		class := perCompanyClass("objkeep-", func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Workload.Objects = []crewletaiv1alpha1.NamespaceObject{podPolicy(policyName)}
		})
		c := company(class.Name, func(c *crewletaiv1alpha1.Company) {
			c.Spec.DeletionPolicy = crewletaiv1alpha1.DeletionPolicyRetain
		})
		workload := reconciled(c).Status.Namespaces.Workload
		release(c)
		objectIn(podPolicyGVK, workload, policyName)
	})

	It("refuses a class's object that names a namespace, repeats another, or whose kind is cluster-scoped or not served", func() {
		class := perCompanyClass("objno-", func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Workload.Objects = []crewletaiv1alpha1.NamespaceObject{
				podPolicy(policyName, inOtherNamespace),
			}
		})
		c := company(class.Name)
		workload, boxes := namesOf(c, class)
		for _, step := range []struct {
			objects []crewletaiv1alpha1.NamespaceObject
			says    string
		}{
			{nil, "names namespace " + otherNamespace},
			{[]crewletaiv1alpha1.NamespaceObject{podPolicy(policyName), podPolicy(policyName)}, "has the kind and name of objects[0]"},
			{[]crewletaiv1alpha1.NamespaceObject{objectOf(priorityClassGVK, policyName)}, "is of a cluster-scoped kind"},
			{[]crewletaiv1alpha1.NamespaceObject{objectOf(unservedGVK, policyName)}, "is of a kind the cluster does not serve"},
		} {
			if step.objects != nil {
				updateLive(class, func(c *crewletaiv1alpha1.EngineClass) {
					c.Spec.Namespaces.PerCompany.Workload.Objects = step.objects
				})
			}
			got := reconciled(c)
			condition := namespacesReady(got)
			Expect(condition.Status).To(Equal(metav1.ConditionFalse))
			Expect(condition.Reason).To(Equal(crewletaiv1alpha1.ReasonObjectRefused))
			// The Company names the class; the class's own condition says which
			// object and why (step.says), which a tenant has no need of.
			Expect(condition.Message).To(ContainSubstring("EngineClass " + class.Name))
			Expect(condition.Message).To(ContainSubstring("Accepted condition"))
			Expect(condition.Message).NotTo(ContainSubstring(step.says))
			absentNamespace(workload)
			absentNamespace(boxes)
			noEngine(got)
		}

		By("a class corrected")
		updateLive(class, func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Workload.Objects = []crewletaiv1alpha1.NamespaceObject{podPolicy(policyName)}
		})
		Expect(namespacesReady(reconciled(c)).Status).To(Equal(metav1.ConditionTrue))
		objectIn(podPolicyGVK, workload, policyName)
	})

	It("reports an object the API server refuses to apply, as for a manager without the rights to its kind", func() {
		class := perCompanyClass("objrbac-", func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Boxes.Objects = []crewletaiv1alpha1.NamespaceObject{podPolicy(boxesObjectName)}
		})
		c := company(class.Name)
		r := newReconciler()
		r.Client = refusedObjects{k8sClient}
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
		Expect(err).To(HaveOccurred())
		got := &crewletaiv1alpha1.Company{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), got)).To(Succeed())
		condition := namespacesReady(got)
		Expect(condition.Reason).To(Equal(crewletaiv1alpha1.ReasonGuardsNotApplied))
		Expect(condition.Message).To(ContainSubstring("PodPolicy.example.com"))
		Expect(condition.Message).To(ContainSubstring("forbidden"))
		noEngine(got)
	})

	It("prunes nothing of the operator's own, whatever the record of kinds names", func() {
		class := perCompanyClass("objrec-", func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Workload.Objects = []crewletaiv1alpha1.NamespaceObject{podPolicy(policyName)}
		})
		c := company(class.Name)
		got := reconciled(c)
		workload, _ := namesOf(got, class)

		By("a guard-labelled object of a class's kind, and a record naming the operator's own kinds")
		guarded := &unstructured.Unstructured{}
		guarded.SetGroupVersionKind(podPolicyGVK)
		guarded.SetNamespace(workload)
		guarded.SetName("guarded")
		guarded.SetLabels(guardLabels(got, crewletaiv1alpha1.NamespaceComponentWorkload))
		Expect(k8sClient.Create(ctx, guarded)).To(Succeed())
		updateLive(namespaceNamed(workload), func(ns *corev1.Namespace) {
			ns.Annotations[appliedKindsAnnotation] = "NetworkPolicy.networking.k8s.io,PodPolicy.example.com,ServiceAccount"
		})
		Expect(namespacesReady(reconciled(c)).Status).To(Equal(metav1.ConditionTrue))
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: workload, Name: defaultDenyName}, &networkingv1.NetworkPolicy{})).
			To(Succeed(), "a forged record pruned the default-deny policy")
		sa := &corev1.ServiceAccount{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: workload, Name: defaultSAName}, sa)).To(Succeed())
		Expect(sa.AutomountServiceAccountToken).To(Equal(new(false)))
		Expect(sa.UID).NotTo(BeEmpty())
		objectIn(podPolicyGVK, workload, "guarded")
		objectIn(podPolicyGVK, workload, policyName)
		Expect(namespaceNamed(workload).Annotations).To(HaveKeyWithValue(appliedKindsAnnotation, "PodPolicy.example.com"))

		By("a record naming a cluster-scoped kind, and a namespace labelled as a class's object")
		bystander := &corev1.Namespace{GenerateName: "objrec-bystander-", Labels: objectLabels(got, crewletaiv1alpha1.NamespaceComponentWorkload)}
		Expect(k8sClient.Create(ctx, bystander)).To(Succeed())
		updateLive(namespaceNamed(workload), func(ns *corev1.Namespace) {
			ns.Annotations[appliedKindsAnnotation] = "Namespace,PodPolicy.example.com"
		})
		Expect(namespacesReady(reconciled(c)).Status).To(Equal(metav1.ConditionTrue))
		Expect(namespaceNamed(bystander.Name).DeletionTimestamp).To(BeNil(), "a forged record pruned across the cluster")
		Expect(namespaceNamed(workload).DeletionTimestamp).To(BeNil())
		Expect(namespaceNamed(workload).Annotations).To(HaveKeyWithValue(appliedKindsAnnotation, "PodPolicy.example.com"))
	})

	It("reports, without holding anything up, a recorded kind it may no longer list", func() {
		class := perCompanyClass("objlist-", func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Workload.Objects = []crewletaiv1alpha1.NamespaceObject{
				podPolicy(policyName), objectOf(configMapGVK, settingsName),
			}
		})
		c := company(class.Name)
		workload, _ := namesOf(reconciled(c), class)
		updateLive(class, func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Workload.Objects = []crewletaiv1alpha1.NamespaceObject{podPolicy(policyName)}
		})

		r := newReconciler()
		log := &eventLog{}
		r.Recorder = log
		r.APIReader = forbiddenLists{Reader: k8sClient, kind: configMapGVK.Kind}
		got := reconciledBy(r, c)
		Expect(namespacesReady(got).Status).To(Equal(metav1.ConditionTrue))
		Expect(dataStatefulSetsOf(got)).To(HaveLen(1))
		Expect(log.of(c.Name)).To(ContainElement(And(ContainSubstring(objectsNotPruned), ContainSubstring("ConfigMap"))))
		Expect(namespaceNamed(workload).Annotations).To(HaveKeyWithValue(appliedKindsAnnotation, "ConfigMap,PodPolicy.example.com"))
		objectIn(configMapGVK, workload, settingsName)

		By("pruning it once the manager may list it again")
		Expect(namespacesReady(reconciled(c)).Status).To(Equal(metav1.ConditionTrue))
		absentObject(configMapGVK, workload, settingsName)
		Expect(namespaceNamed(workload).Annotations).To(HaveKeyWithValue(appliedKindsAnnotation, "PodPolicy.example.com"))
	})

	It("keeps guarding the namespaces of a refused class, prunes nothing, and runs the engine on", func() {
		class := perCompanyClass("objheld-", func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Workload.Objects = []crewletaiv1alpha1.NamespaceObject{podPolicy(policyName)}
		})
		c := company(class.Name)
		got := reconciled(c)
		workload, _ := namesOf(got, class)
		Expect(dataStatefulSetsOf(got)).To(HaveLen(1))

		By("a class that drops one object and lists one it refuses")
		updateLive(class, func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Workload.Objects = []crewletaiv1alpha1.NamespaceObject{
				podPolicy(policyName + "-v2"), podPolicy(boxesObjectName, inOtherNamespace),
			}
			c.Spec.Data.Resources = &corev1.ResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("750m")}}
		})
		Expect(k8sClient.Delete(ctx, &networkingv1.NetworkPolicy{Namespace: workload, Name: defaultDenyName})).To(Succeed())
		got = reconciled(c)
		condition := namespacesReady(got)
		Expect(condition.Reason).To(Equal(crewletaiv1alpha1.ReasonObjectRefused))
		Expect(condition.Message).To(ContainSubstring("its engine runs on"))
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: workload, Name: defaultDenyName}, &networkingv1.NetworkPolicy{})).
			To(Succeed(), "the default-deny policy was not restored")
		objectIn(podPolicyGVK, workload, policyName+"-v2")
		objectIn(podPolicyGVK, workload, policyName)
		sets := dataStatefulSetsOf(got)
		Expect(sets).To(HaveLen(1))
		Expect(sets[0].Spec.Template.Spec.Containers[0].Resources.Requests.Cpu().String()).To(Equal("750m"),
			"the class's change was not rolled out")

		By("a suspension, which goes through")
		updateLive(c, func(c *crewletaiv1alpha1.Company) { c.Spec.Suspend = new(true) })
		got = reconciled(c)
		Expect(*dataStatefulSetsOf(got)[0].Spec.Replicas).To(BeZero())
	})

	It("never adopts an object of a class's object's name that it did not apply", func() {
		class := perCompanyClass("objtaken-", func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Workload.Objects = []crewletaiv1alpha1.NamespaceObject{podPolicy(policyName)}
		})
		c := company(class.Name)
		got := reconciled(c)
		workload, _ := namesOf(got, class)
		objectIn(podPolicyGVK, workload, policyName)

		updateLive(class, func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Workload.Objects = []crewletaiv1alpha1.NamespaceObject{
				podPolicy("theirs"), podPolicy(policyName), podPolicy(policyName + "-v2"),
			}
			c.Spec.Namespaces.PerCompany.Boxes.Objects = []crewletaiv1alpha1.NamespaceObject{podPolicy(policyName)}
		})
		theirs := &unstructured.Unstructured{}
		theirs.SetGroupVersionKind(podPolicyGVK)
		theirs.SetNamespace(workload)
		theirs.SetName("theirs")
		Expect(k8sClient.Create(ctx, theirs)).To(Succeed())
		got = reconciled(c)
		condition := namespacesReady(got)
		Expect(condition.Reason).To(Equal(crewletaiv1alpha1.ReasonObjectNameTaken))
		Expect(condition.Message).To(ContainSubstring(workload + "/theirs"))
		Expect(objectIn(podPolicyGVK, workload, "theirs").GetLabels()).NotTo(HaveKey(managedByLabel))
		Expect(dataStatefulSetsOf(got)).To(HaveLen(1), "the engine stopped for an object it could not apply")
		_, boxes := namesOf(got, class)
		objectIn(podPolicyGVK, workload, policyName+"-v2")
		objectIn(podPolicyGVK, boxes, policyName)

		Expect(k8sClient.Delete(ctx, theirs)).To(Succeed())
		Expect(namespacesReady(reconciled(c)).Status).To(Equal(metav1.ConditionTrue))
		objectIn(podPolicyGVK, workload, "theirs")
	})

	It("starts no engine for a new Company while an object of its class's names is taken", func() {
		class := perCompanyClass("objfresh-", func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Workload.Objects = []crewletaiv1alpha1.NamespaceObject{
				podPolicy("theirs"), podPolicy(policyName),
			}
			c.Spec.Namespaces.PerCompany.Boxes.Objects = []crewletaiv1alpha1.NamespaceObject{podPolicy(policyName)}
		})
		c := company(class.Name)

		By("a first reconcile that creates the namespaces and stops before the objects")
		r := newReconciler()
		r.Client = refusedQuotas{k8sClient}
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
		Expect(err).To(HaveOccurred())
		got := &crewletaiv1alpha1.Company{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), got)).To(Succeed())
		noEngine(got)
		workload, boxes := namesOf(got, class)
		namespaceNamed(workload)

		theirs := &unstructured.Unstructured{}
		theirs.SetGroupVersionKind(podPolicyGVK)
		theirs.SetNamespace(workload)
		theirs.SetName("theirs")
		Expect(k8sClient.Create(ctx, theirs)).To(Succeed())

		got = reconciled(c)
		Expect(namespacesReady(got).Reason).To(Equal(crewletaiv1alpha1.ReasonObjectNameTaken))
		Expect(got.Status.Namespaces.Workload).To(Equal(workload))
		noEngine(got)
		objectIn(podPolicyGVK, workload, policyName)
		objectIn(podPolicyGVK, boxes, policyName)

		Expect(k8sClient.Delete(ctx, theirs)).To(Succeed())
		got = reconciled(c)
		Expect(namespacesReady(got).Status).To(Equal(metav1.ConditionTrue))
		Expect(dataStatefulSetsOf(got)).To(HaveLen(1))
	})

	It("starts no engine while its class's object is refused, though its namespaces exist", func() {
		class := perCompanyClass("objrefnew-", func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Workload.Objects = []crewletaiv1alpha1.NamespaceObject{podPolicy(policyName)}
		})
		c := company(class.Name)

		By("a first reconcile that creates the namespaces and stops before the engine")
		r := newReconciler()
		r.Client = refusedQuotas{k8sClient}
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
		Expect(err).To(HaveOccurred())
		got := &crewletaiv1alpha1.Company{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), got)).To(Succeed())
		noEngine(got)
		workload, _ := namesOf(got, class)
		namespaceNamed(workload)

		By("an object the class lists that names a namespace")
		updateLive(class, func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Workload.Objects = []crewletaiv1alpha1.NamespaceObject{
				podPolicy(policyName), podPolicy("placed", func(obj *unstructured.Unstructured) { obj.SetNamespace("elsewhere") }),
			}
		})
		got = reconciled(c)
		Expect(namespacesReady(got).Reason).To(Equal(crewletaiv1alpha1.ReasonObjectRefused))
		Expect(got.Status.Namespaces.Workload).To(Equal(workload))
		noEngine(got)
		objectIn(podPolicyGVK, workload, policyName)

		updateLive(class, func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Workload.Objects = []crewletaiv1alpha1.NamespaceObject{podPolicy(policyName)}
		})
		got = reconciled(c)
		Expect(namespacesReady(got).Status).To(Equal(metav1.ConditionTrue))
		Expect(dataStatefulSetsOf(got)).To(HaveLen(1))
	})

	It("looks at a Company again every few minutes while its class lists objects", func() {
		class := perCompanyClass("objresync-", func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Workload.Objects = []crewletaiv1alpha1.NamespaceObject{podPolicy(policyName)}
		})
		c := company(class.Name)
		result, err := newReconciler().Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.RequeueAfter).To(BeNumerically(">", 0))
		Expect(result.RequeueAfter).To(BeNumerically("<=", objectsResync))

		updateLive(class, func(c *crewletaiv1alpha1.EngineClass) { c.Spec.Namespaces.PerCompany.Workload.Objects = nil })
		result, err = newReconciler().Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.RequeueAfter).NotTo(Equal(objectsResync))
	})

	It("moves a Company's objects with its class, in the namespaces it keeps", func() {
		first := perCompanyClass("objmva-", func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Workload.Objects = []crewletaiv1alpha1.NamespaceObject{podPolicy(policyName)}
		})
		second := perCompanyClass("objmvb-", func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Workload.Objects = []crewletaiv1alpha1.NamespaceObject{objectOf(configMapGVK, settingsName)}
		})
		c := company(first.Name)
		workload := reconciled(c).Status.Namespaces.Workload
		objectIn(podPolicyGVK, workload, policyName)

		updateLive(c, func(c *crewletaiv1alpha1.Company) { c.Spec.EngineClassName = second.Name })
		got := reconciled(c)
		Expect(namespacesReady(got).Status).To(Equal(metav1.ConditionTrue))
		Expect(got.Status.Namespaces.Workload).To(Equal(workload))
		objectIn(configMapGVK, workload, settingsName)
		absentObject(podPolicyGVK, workload, policyName)
		Expect(namespaceNamed(workload).Annotations).To(HaveKeyWithValue(appliedKindsAnnotation, "ConfigMap"))
	})

	It("recovers a Company once the kind its class lists is served, with no edit of the class", func() {
		gadget := schema.GroupVersionKind{Group: "gadgets.example.org", Version: "v1", Kind: "Gadget"}
		class := perCompanyClass("objcrd-", func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Namespaces.PerCompany.Workload.Objects = []crewletaiv1alpha1.NamespaceObject{objectOf(gadget, policyName)}
		})
		c := company(class.Name)
		got := reconciled(c)
		Expect(namespacesReady(got).Reason).To(Equal(crewletaiv1alpha1.ReasonObjectRefused))
		noEngine(got)

		raw, err := os.ReadFile(filepath.Join("testdata", "served-later", "gadgets.example.org.yaml"))
		Expect(err).NotTo(HaveOccurred())
		crd := &unstructured.Unstructured{}
		Expect(yaml.Unmarshal(raw, &crd.Object)).To(Succeed())
		Expect(k8sClient.Create(ctx, crd)).To(Succeed())
		DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, crd))).To(Succeed()) })
		Eventually(func() string {
			return namespacesReady(reconciled(c)).Reason
		}).WithTimeout(30 * time.Second).WithPolling(time.Second).Should(Equal(crewletaiv1alpha1.ReasonNamespacesGuarded))
		got = reconciled(c)
		objectIn(gadget, got.Status.Namespaces.Workload, policyName)
	})

	// withBoxPods gives a class box pods, with the default size and ceiling
	// every box is given and the API server endpoints of a kind cluster.
	withBoxPods := func(class *crewletaiv1alpha1.EngineClass) {
		class.Spec.BoxPods = crewletaiv1alpha1.BoxPodsSettings{
			Image:            "registry.example.com/crewlet-box@sha256:" + strings.Repeat("b", 64),
			RuntimeClassName: "gvisor",
			APIServer:        crewletaiv1alpha1.BoxPodsAPIServer{CIDRs: []string{apiServerCIDR}, Port: 6443},
		}
		class.Spec.Namespaces.PerCompany.Boxes.Containers = crewletaiv1alpha1.ContainerLimits{
			DefaultRequest: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("125m"), corev1.ResourceMemory: resource.MustParse("1Gi")},
			Max:            corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("8"), corev1.ResourceMemory: resource.MustParse("16Gi")},
		}
	}
	// withBudget gives a Company a box budget of limit at one per box second.
	withBudget := func(limit int64) func(*crewletaiv1alpha1.Company) {
		return func(c *crewletaiv1alpha1.Company) {
			c.Spec.BoxBudget = crewletaiv1alpha1.BoxBudget{Limit: new(limit), Rates: []crewletaiv1alpha1.BoxBudgetRate{
				{Meter: meterBoxSeconds, Amount: new(int64(1)), Per: 1},
			}}
		}
	}
	// report writes the engine's totals onto the Company as the config
	// reconciler copies them: boxSeconds box seconds, read now, to the
	// second. It returns when.
	report := func(c *crewletaiv1alpha1.Company, boxSeconds int64) time.Time {
		GinkgoHelper()
		read := time.Now().UTC().Truncate(time.Second)
		live := &crewletaiv1alpha1.Company{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), live)).To(Succeed())
		live.Status.UsageTotals = crewletaiv1alpha1.UsageTotalsStatus{
			Source: "s1", Epoch: "e1", ObservedAt: &metav1.MicroTime{Time: read},
			Meters: []crewletaiv1alpha1.UsageMeter{{Name: meterBoxSeconds, Total: new(boxSeconds)}},
		}
		Expect(k8sClient.Status().Update(ctx, live)).To(Succeed())
		return read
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
	quotaPods := func(boxes string) string {
		GinkgoHelper()
		quota := &corev1.ResourceQuota{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: boxes, Name: namespaceGuardName}, quota)).To(Succeed())
		pods := quota.Spec.Hard[corev1.ResourcePods]
		return pods.String()
	}
	limitsOf := func(boxes string) string {
		GinkgoHelper()
		cm := &corev1.ConfigMap{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: boxes, Name: boxLimitsName}, cm)).To(Succeed())
		return cm.Data[boxLimitsKey]
	}

	It("grants the engine its boxes namespace alone, and gives its pods the token and addresses to start boxes with", func() {
		class := perCompanyClass("bp-", withBoxPods)
		got := reconciled(company(class.Name))
		workload, boxes := namesOf(got, class)
		Expect(namespacesReady(got).Message).To(ContainSubstring("it starts its boxes as pods in " + boxes))
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonNoBudget))

		binding := &rbacv1.RoleBinding{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: boxes, Name: BoxEngineRole}, binding)).To(Succeed())
		Expect(binding.RoleRef).To(Equal(rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: BoxEngineRole}))
		Expect(binding.Subjects).To(Equal([]rbacv1.Subject{{
			Kind: rbacv1.ServiceAccountKind, Name: serviceAccountName(got), Namespace: workload,
		}}))
		Expect(namespaceNamed(boxes).Annotations).To(HaveKeyWithValue(boxEngineGrantAnnotation, workload+"/"+serviceAccountName(got)))
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Namespace: workload, Name: BoxEngineRole}, &rbacv1.RoleBinding{}))).
			To(BeTrue(), "the engine is granted its workload namespace")
		Expect(limitsOf(boxes)).To(Equal(`{"closed":false,"ceilings":[]}`))
		shape := &corev1.ConfigMap{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: boxes, Name: boxShapeName}, shape)).To(Succeed())
		Expect(shape.Data).To(Equal(render.BoxShape(class)))
		Expect(shape.Labels).To(HaveKeyWithValue(managedByLabel, FieldOwner))

		set := &appsv1.StatefulSet{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: workload, Name: dataStatefulSetName(got)}, set)).To(Succeed())
		pod := set.Spec.Template.Spec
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

		engine := &networkingv1.NetworkPolicy{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: workload, Name: networkPolicyName(got)}, engine)).To(Succeed())
		Expect(egressRules(engine)).To(ContainElements(
			fmt.Sprintf("ports TCP/%d", render.BoxPort), toNamespaces(boxes),
			"ports TCP/6443", "to "+apiServerCIDR+" except []",
		))
		admit := &networkingv1.NetworkPolicy{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: boxes, Name: boxesPolicyName}, admit)).To(Succeed())
		Expect(admit.Spec.PolicyTypes).To(ConsistOf(networkingv1.PolicyTypeEgress, networkingv1.PolicyTypeIngress))
		workloadNS := selectorText(&metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{
			Key: corev1.LabelMetadataName, Operator: metav1.LabelSelectorOpIn, Values: []string{workload},
		}}})
		Expect(ingressRules(admit)).To(Equal([]string{
			fmt.Sprintf("TCP/%d from pods {%s} in namespaces {%s}", render.BoxPort,
				selectorText(&metav1.LabelSelector{MatchLabels: selectorFor(got, componentData)}), workloadNS),
			fmt.Sprintf("TCP/%d from pods {%s} in namespaces {%s}", render.BoxPort,
				selectorText(&metav1.LabelSelector{MatchLabels: selectorFor(got, componentSeats)}), workloadNS),
		}))
	})

	It("judges a box budget from the engine's totals, sizes the quota to the boxes it can pay for, and opens it when the budget moves", func() {
		// One box runs at most 600 s and its 30 s grace: it commits 630.
		short := func(class *crewletaiv1alpha1.EngineClass) { class.Spec.BoxPods.MaxRunSeconds = 600 }
		class := perCompanyClass("bm-", withBoxPods, short)
		c := company(class.Name, withBudget(5000))
		got := reconciled(c)
		_, boxes := namesOf(got, class)
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonBudgetUnjudged))
		Expect(quotaPods(boxes)).To(Equal("0"), "a budget without totals left the quota open")
		Expect(limitsOf(boxes)).To(Equal(`{"closed":true,"ceilings":[]}`))

		By("the engine's totals, read just now: 100 charged, the quota's 8 pods for the meters' lag unread, and 7 boxes paid for")
		read := report(c, 100)
		got = reconciledBy(at(read), c)
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonWithinBudget))
		Expect(quotaPods(boxes)).To(Equal("7"))
		Expect(got.Status.BoxBudget.Charged).To(HaveValue(Equal(int64(100))))
		Expect(got.Status.BoxBudget.Unread).To(HaveValue(Equal(int64(8 * 60))))
		Expect(got.Status.BoxBudget.Available).To(HaveValue(Equal(int64(5000 - 100 - 8*60))))
		Expect(limitsOf(boxes)).To(Equal(`{"closed":false,"ceilings":[{"name":"budget","limit":"5000","spent":"100",` +
			`"committed":"480","reached":false}],"observed_at":"` + read.Format(time.RFC3339) + `"}`))

		By("a Company with box pods is looked at again within a minute, so the budget is judged on time")
		res, resErr := at(read).Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
		Expect(resErr).NotTo(HaveOccurred())
		Expect(res.RequeueAfter).To(And(BeNumerically(">", 0), BeNumerically("<=", boxPodsResync)))

		By("box pods that cannot be listed")
		watching, err := client.NewWithWatch(cfg, client.Options{Scheme: k8sClient.Scheme()})
		Expect(err).NotTo(HaveOccurred())
		failing := at(read)
		failing.APIReader = interceptor.NewClient(watching, interceptor.Funcs{
			List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
				if _, pods := list.(*corev1.PodList); pods {
					return errors.New("the API server is unavailable")
				}
				return c.List(ctx, list, opts...)
			},
		})
		_, err = failing.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
		Expect(err).To(MatchError(ContainSubstring("the API server is unavailable")))
		Expect(quotaPods(boxes)).To(Equal("0"), "a failed list left the quota open")
		live := &crewletaiv1alpha1.Company{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), live)).To(Succeed())
		Expect(boxesOpenOf(live).Reason).To(Equal(crewletaiv1alpha1.ReasonBudgetUnjudged))

		By("totals that leave less than one box")
		read = report(c, 4000)
		got = reconciledBy(at(read), c)
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonBudgetSpent))
		Expect(boxesOpenOf(got).Message).To(ContainSubstring("less than the 630 one box commits"))
		Expect(quotaPods(boxes)).To(Equal("0"))

		By("totals not read again for an hour")
		late := report(c, 100)
		got = reconciledBy(at(late.Add(time.Hour)), c)
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonBudgetSpent))
		Expect(quotaPods(boxes)).To(Equal("0"), "totals an hour old left the quota open")

		By("totals read more than an hour ago")
		got = reconciledBy(at(late.Add(2*time.Hour)), c)
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonBudgetUnjudged))
		Expect(quotaPods(boxes)).To(Equal("0"))

		By("a budget that moves")
		updateLive(c, func(c *crewletaiv1alpha1.Company) { withBudget(50000)(c) })
		got = reconciledBy(at(late), c)
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonWithinBudget))
		Expect(quotaPods(boxes)).To(Equal("8"))

		By("a quota the API server refuses, which stops nothing after it")
		refusing := at(late)
		refusing.Client = refusedQuotas{k8sClient}
		_, err = refusing.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
		Expect(err).To(MatchError(ContainSubstring("quota refused")))
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), live)).To(Succeed())
		Expect(namespacesReady(live).Reason).To(Equal(crewletaiv1alpha1.ReasonGuardsNotApplied))

		By("a boxes namespace being deleted")
		Expect(k8sClient.Delete(ctx, namespaceNamed(boxes))).To(Succeed())
		got = reconciledBy(at(late), c)
		Expect(namespacesReady(got).Reason).To(Equal(crewletaiv1alpha1.ReasonNamespaceTerminating))
	})

	It("holds the quota to a box limit while it is renewed, passes its ceilings to the engine, and closes it once it lapses", func() {
		class := perCompanyClass("bl-", withBoxPods)
		now := time.Now().UTC().Truncate(time.Second)
		expires := metav1.NewTime(now.Add(5 * time.Minute))
		withLimit := func(pods int64) func(*crewletaiv1alpha1.Company) {
			return func(c *crewletaiv1alpha1.Company) {
				c.Spec.BoxLimit = crewletaiv1alpha1.BoxLimit{Pods: new(pods), ExpiresAt: &expires,
					Ceilings: []crewletaiv1alpha1.BoxLimitCeiling{{Name: "compute", Limit: "900", Spent: "300"}}}
			}
		}
		c := company(class.Name, withLimit(3))
		got := reconciledBy(at(now), c)
		_, boxes := namesOf(got, class)
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonWithinLimit))
		Expect(quotaPods(boxes)).To(Equal("3"))
		Expect(limitsOf(boxes)).To(Equal(`{"closed":false,"ceilings":[{"name":"compute","limit":"900","spent":"300",` +
			`"reached":false}]}`))

		By("a limit of no pods")
		updateLive(c, withLimit(0))
		got = reconciledBy(at(now), c)
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonLimitReached))
		Expect(quotaPods(boxes)).To(Equal("0"))

		By("a limit not renewed before it expires")
		updateLive(c, withLimit(3))
		got = reconciledBy(at(expires.Time), c)
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonLimitExpired))
		Expect(quotaPods(boxes)).To(Equal("0"), "an expired limit left the quota open")
		Expect(limitsOf(boxes)).To(HavePrefix(`{"closed":true,`))

		By("a limit removed")
		updateLive(c, func(c *crewletaiv1alpha1.Company) { c.Spec.BoxLimit = crewletaiv1alpha1.BoxLimit{} })
		got = reconciledBy(at(expires.Time), c)
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonNoBudget))
		Expect(quotaPods(boxes)).To(Equal("8"))
	})

	It("keeps closing the quota of a Company its class no longer accepts, whose engine runs on", func() {
		class := perCompanyClass("bk-", withBoxPods)
		c := company(class.Name, withBudget(100))
		got := reconciled(c)
		_, boxes := namesOf(got, class)
		Expect(dataStatefulSetsOf(got)).To(HaveLen(1))

		updateLive(class, func(class *crewletaiv1alpha1.EngineClass) {
			class.Spec.AllowedNamespaces = &metav1.LabelSelector{MatchLabels: map[string]string{"example.com/admits": "nobody"}}
		})
		read := report(c, 90)
		got = reconciledBy(at(read), c)
		Expect(meta.IsStatusConditionFalse(got.Status.Conditions, crewletaiv1alpha1.ConditionAccepted)).To(BeTrue())
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonBudgetSpent))
		Expect(quotaPods(boxes)).To(Equal("0"))
	})

	It("holds the pods as they are while the API server refuses the engine's grant, and says why", func() {
		class := perCompanyClass("bn-", withBoxPods)
		c := company(class.Name)
		r := newReconciler()
		r.Client = refusedBindings{k8sClient}
		got := reconciledBy(r, c)
		Expect(boxesOpenOf(got).Reason).To(Equal(crewletaiv1alpha1.ReasonBoxEngineNotBound))
		ready := meta.FindStatusCondition(got.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady)
		Expect(ready).NotTo(BeNil())
		Expect(ready.Reason).To(Equal(crewletaiv1alpha1.ReasonBoxEngineNotBound))
		Expect(ready.Message).To(ContainSubstring("config/company-namespaces"))
		noEngine(got)
	})

	// boxPodIn creates, in boxes, a box pod as the engine makes one, held by
	// finalizers, which the boxes namespace's restricted Pod Security admits:
	// its CPU and memory requested at the default size and limited at the
	// ceiling, and nothing else of its resources.
	boxPodIn := func(boxes string, class *crewletaiv1alpha1.EngineClass, finalizers ...string) *corev1.Pod {
		GinkgoHelper()
		size := class.Spec.Namespaces.PerCompany.Boxes.Containers
		engineSets := func(list corev1.ResourceList) corev1.ResourceList {
			return corev1.ResourceList{corev1.ResourceCPU: list[corev1.ResourceCPU], corev1.ResourceMemory: list[corev1.ResourceMemory]}
		}
		pod := &corev1.Pod{
			Namespace: boxes, Name: "box-0123456789ab", Finalizers: finalizers,
			Labels: map[string]string{managedByLabel: boxManagedBy, componentLabel: boxComponent},
			Spec: corev1.PodSpec{
				SecurityContext: &corev1.PodSecurityContext{
					RunAsNonRoot:   new(true),
					SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
				},
				Containers: []corev1.Container{{
					Name: boxComponent, Image: class.Spec.BoxPods.Image,
					Resources: corev1.ResourceRequirements{
						Requests: engineSets(size.DefaultRequest), Limits: engineSets(size.Max),
					},
					SecurityContext: &corev1.SecurityContext{
						AllowPrivilegeEscalation: new(false),
						Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
					},
				}},
			},
		}
		Expect(k8sClient.Create(ctx, pod)).To(Succeed())
		return pod
	}

	// Mutation: drop the boxes disk from boxesLimits, or apply the class's
	// LimitRange as it is, and this fails.
	It("gives every box pod the engine makes a disk request and limit where the class names none", func() {
		class := perCompanyClass("bs-", withBoxPods)
		got := reconciled(company(class.Name))
		_, boxes := namesOf(got, class)
		pod := boxPodIn(boxes, class)
		DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, pod))).To(Succeed()) })

		stored := &corev1.Pod{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(pod), stored)).To(Succeed())
		resources := stored.Spec.Containers[0].Resources
		Expect(resources.Requests.StorageEphemeral().String()).To(Equal("2Gi"))
		Expect(resources.Limits.StorageEphemeral().String()).To(Equal("10Gi"))
		Expect(resources.Requests.Memory().String()).To(Equal("1Gi"), "the engine's own request is kept")
		Expect(resources.Limits.Memory().String()).To(Equal("16Gi"), "the engine's own limit is kept")
	})

	It("withdraws the engine's grant and what it made once the class has no box pods", func() {
		class := perCompanyClass("bw-", withBoxPods)
		c := company(class.Name)
		got := reconciled(c)
		_, boxes := namesOf(got, class)
		pod := boxPodIn(boxes, class)
		Expect(k8sClient.Create(ctx, &corev1.Secret{Namespace: boxes, Name: pod.Name, Labels: pod.Labels})).To(Succeed())
		unlabelled := &corev1.Secret{Namespace: boxes, Name: "someone-elses"}
		Expect(k8sClient.Create(ctx, unlabelled)).To(Succeed())

		updateLive(class, func(class *crewletaiv1alpha1.EngineClass) { class.Spec.BoxPods = crewletaiv1alpha1.BoxPodsSettings{} })
		got = reconciled(c)
		for _, gone := range []struct {
			name string
			obj  client.Object
		}{
			{BoxEngineRole, &rbacv1.RoleBinding{}}, {boxLimitsName, &corev1.ConfigMap{}}, {boxShapeName, &corev1.ConfigMap{}},
			{pod.Name, &corev1.Pod{}}, {pod.Name, &corev1.Secret{}},
		} {
			err := k8sClient.Get(ctx, client.ObjectKey{Namespace: boxes, Name: gone.name}, gone.obj)
			Expect(apierrors.IsNotFound(err)).To(BeTrue(), "%T %s is still there", gone.obj, gone.name)
		}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(unlabelled), unlabelled)).To(Succeed(), "a Secret the engine did not make was removed")
		Expect(namespaceNamed(boxes).Annotations).NotTo(HaveKey(boxEngineGrantAnnotation))
		Expect(meta.FindStatusCondition(got.Status.Conditions, crewletaiv1alpha1.ConditionBoxesOpen)).To(BeNil())
		Expect(quotaPods(boxes)).To(Equal("8"))
	})

	It("keeps a deleted Company whose box pods it may not remove as one whose namespaces it may not delete", func() {
		class := perCompanyClass("bf-", withBoxPods)
		c := company(class.Name)
		_, boxes := namesOf(reconciled(c), class)
		Expect(k8sClient.Delete(ctx, c)).To(Succeed())

		r := newReconciler()
		askedForBoxes := false
		r.APIReader = forbiddenBoxReads{Reader: k8sClient, asked: &askedForBoxes}
		log := &eventLog{}
		r.Recorder = log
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
		Expect(namespacesReady(got).Reason).To(Equal(crewletaiv1alpha1.ReasonNamespacesNotDeleted))
		Expect(namespacesReady(got).Message).To(ContainSubstring("the box pods in its boxes namespace"))
		Expect(log.of(c.Name)).To(ContainElement(ContainSubstring("Warning " + crewletaiv1alpha1.ReasonNamespacesNotDeleted)))
		Expect(namespaceNamed(boxes).DeletionTimestamp).To(BeNil(), "the boxes namespace is deleted without its boxes")

		By("the rights given back")
		release(c)
		Expect(namespaceNamed(boxes).DeletionTimestamp).NotTo(BeNil())
	})

	It("keeps a deleted Company and its boxes namespace until a finalizer releases its last box pod", func() {
		class := perCompanyClass("bd-", withBoxPods)
		c := company(class.Name, func(c *crewletaiv1alpha1.Company) {
			c.Spec.DeletionPolicy = crewletaiv1alpha1.DeletionPolicyDelete
		})
		got := reconciled(c)
		workload, boxes := namesOf(got, class)
		const meterFinalizer = "meter.example.com/usage"
		pod := boxPodIn(boxes, class, meterFinalizer)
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
		got = &crewletaiv1alpha1.Company{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), got)).To(Succeed(), "the Company was released")
		held := boxesOpenOf(got)
		Expect(held.Reason).To(Equal(crewletaiv1alpha1.ReasonBoxPodsNotWithdrawn))
		Expect(held.Message).To(ContainSubstring("Pod " + pod.Name + " (held by " + meterFinalizer + ")"))
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(pod), pod)).To(Succeed())
		Expect(pod.DeletionTimestamp).NotTo(BeNil(), "the box pod was not deleted")
		Expect(pod.Finalizers).To(Equal([]string{meterFinalizer}), "the operator changed the pod's finalizers")
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Namespace: boxes, Name: BoxEngineRole}, &rbacv1.RoleBinding{}))).
			To(BeTrue(), "the engine is still granted the boxes namespace")
		Expect(namespaceNamed(boxes).DeletionTimestamp).To(BeNil(), "the boxes namespace is deleted under a held box pod")
		Expect(namespaceNamed(workload).DeletionTimestamp).To(BeNil())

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
		Expect(namespaceNamed(boxes).DeletionTimestamp).NotTo(BeNil())
		Expect(namespaceNamed(workload).DeletionTimestamp).NotTo(BeNil())
	})
})
