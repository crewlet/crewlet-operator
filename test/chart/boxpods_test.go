package chart_test

import (
	"bytes"
	"errors"
	"maps"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	"github.com/crewlet/crewlet-operator/internal/render"
)

// The role the operator binds a company's engine in the Company's namespace,
// the quota of its box pods there, and what manager-writes says of a binding,
// a ConfigMap, a quota and a delete it refuses.
const (
	boxEngineRole  = "crewlet-box-engine"
	boxesQuota     = "crewlet-boxes"
	boxHomesQuota  = "crewlet-box-homes"
	bindingRule    = "the operator binds only ClusterRole crewlet-box-engine"
	configMapRule  = "the operator writes only the ConfigMap crewlet-box-shape"
	quotaRule      = "the operator writes only the ResourceQuota crewlet-boxes, scoped to Terminating pods alone"
	changesOwnOnly = "the operator changes or deletes only objects labelled app.kubernetes.io/managed-by=crewlet-operator"
)

// boxLabels are the labels the engine gives a box pod.
var boxLabels = map[string]string{labelManagedBy: boxManagedBy, labelComponent: boxComponent}

// The labels the engine and the operator mark what they make with, the
// engine's values of them, the verbs the suite asks the authorizer of, and
// the pod subresource the engine drives its boxes through.
const (
	labelManagedBy  = "app.kubernetes.io/managed-by"
	labelComponent  = "app.kubernetes.io/component"
	labelBoxFor     = "crewlet.ai/box-for"
	labelBoxOwner   = "crewlet.ai/box-owner"
	boxManagedBy    = "crewlet"
	boxComponent    = "box"
	boxForQuestion  = "question"
	verbCreate      = "create"
	verbList        = "list"
	verbPatch       = "patch"
	verbUpdate      = "update"
	verbDelete      = "delete"
	verbWatch       = "watch"
	subresourceExec = "exec"
)

// engineAccount is company acme's engine ServiceAccount, and engineUser the
// user it is in namespace ns.
const engineAccount = tenantName + "-engine"

// serviceAccountToken names a ServiceAccount's token: the subresource that
// mints one, and the Secrets the suite tries to write one as.
const serviceAccountToken = "token"

func engineUser(ns string) string { return "system:serviceaccount:" + ns + ":" + engineAccount }

// errForbidden stands for RBAC's answer while the authorizer has yet to
// learn of a grant.
var errForbidden = errors.New("forbidden")

// companyLabels are what the operator labels an object of company acme with.
func companyLabels() map[string]string {
	labels := maps.Clone(managedBy)
	labels[companyLabel] = tenantName
	return labels
}

// boxEngineBinding is the RoleBinding the operator writes in a company's
// namespace, granting the company's engine the box engine role; mutate makes
// it what a subverted manager would write instead.
func boxEngineBinding(ns string, mutate ...func(*rbacv1.RoleBinding)) *rbacv1.RoleBinding {
	b := &rbacv1.RoleBinding{
		Namespace: ns, Name: boxEngineRole, Labels: companyLabels(),
		RoleRef:  rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: clusterRoleKind, Name: boxEngineRole},
		Subjects: []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: engineAccount, Namespace: ns}},
	}
	for _, m := range mutate {
		m(b)
	}
	return b
}

// bindBoxEngine binds, as the manager, the box engine role to company acme's
// engine in ns, and waits until the authorizer lets the engine create pods
// there.
func bindBoxEngine(t *testing.T, ns string) client.Client {
	t.Helper()
	if err := as(t, managerUser).Create(ctx, boxEngineBinding(ns)); err != nil {
		t.Fatal(err)
	}
	engine := as(t, engineUser(ns))
	awaitGrant(t, func() error {
		if allowed(t, engine, ns, verbCreate, schema.GroupResource{Resource: "pods"}, "") {
			return nil
		}
		return errForbidden
	})
	return engine
}

// TestTheEngineMayManageOnlyItsOwnBoxes binds the box engine role as the
// operator does and asks the API server what the company's engine may then
// do: start, watch, exec into (a create alone) and remove pods, and make,
// read, list, write and delete the claims of its box homes, in the
// Company's namespace; and nothing more there or anywhere else, no watch or
// patch of a claim or its status, no StorageClass or PersistentVolume, no
// attach, port-forward, logs or change of a running pod (no update, patch,
// binding to a node or ephemeral container, so a box pod keeps the shape the
// box pods policy admitted), nothing at all of a Secret, no ConfigMap, the
// box shape the policy reads included, and no grant of its own. RBAC cannot
// narrow exec to the box pods: the box pods policy does
// (TestTheEngineExecsIntoItsBoxesAlone).
//
// Mutation: grant the role secrets get, and the engine may read every
// Secret of the namespace.
func TestTheEngineMayManageOnlyItsOwnBoxes(t *testing.T) {
	ns := namespace(t, "be-"+tenantName, nil).Name
	other := namespace(t, "be-other", nil).Name
	engine := bindBoxEngine(t, ns)
	pods := schema.GroupResource{Resource: "pods"}
	secrets := schema.GroupResource{Resource: "secrets"}
	configMaps := schema.GroupResource{Resource: "configmaps"}
	claims := schema.GroupResource{Resource: "persistentvolumeclaims"}

	type ask struct {
		namespace, verb string
		resource        schema.GroupResource
		subresource     string
		name            string
	}
	for _, a := range []ask{
		{ns, verbGet, pods, "", ""}, {ns, verbList, pods, "", ""}, {ns, verbWatch, pods, "", ""},
		{ns, verbCreate, pods, "", ""}, {ns, verbDelete, pods, "", ""},
		{ns, verbGet, pods, subresourceExec, ""}, {ns, verbCreate, pods, subresourceExec, ""},
		{ns, verbGet, claims, "", ""}, {ns, verbList, claims, "", ""}, {ns, verbCreate, claims, "", ""},
		{ns, verbUpdate, claims, "", ""}, {ns, verbDelete, claims, "", ""},
	} {
		if !allowedNamed(t, engine, a.namespace, a.verb, a.resource, a.subresource, a.name) {
			t.Errorf("the engine may not %s %s %s/%s %s", a.verb, a.resource.Resource, a.subresource, a.name, a.namespace)
		}
	}
	for _, a := range []ask{
		{ns, verbUpdate, pods, "", ""}, {ns, verbPatch, pods, "", ""},
		{ns, verbGet, pods, "attach", ""}, {ns, verbCreate, pods, "attach", ""},
		{ns, verbCreate, pods, "portforward", ""}, {ns, verbPatch, pods, "ephemeralcontainers", ""},
		{ns, verbUpdate, pods, "ephemeralcontainers", ""}, {ns, verbCreate, pods, "binding", ""},
		{ns, verbPatch, pods, "status", ""},
		{ns, verbGet, pods, "log", ""}, {ns, verbCreate, pods, "eviction", ""},
		{ns, verbCreate, secrets, "", ""}, {ns, verbGet, secrets, "", "box-0123456789ab"},
		{ns, verbList, secrets, "", ""}, {ns, verbWatch, secrets, "", ""},
		{ns, verbDelete, secrets, "", ""}, {ns, verbUpdate, secrets, "", ""}, {ns, verbPatch, secrets, "", ""},
		{ns, verbGet, configMaps, "", "kube-root-ca.crt"}, {ns, verbList, configMaps, "", ""},
		{ns, verbGet, configMaps, "", render.BoxShapeName}, {ns, verbPatch, configMaps, "", render.BoxShapeName},
		{ns, verbUpdate, configMaps, "", render.BoxShapeName}, {ns, verbDelete, configMaps, "", render.BoxShapeName},
		{ns, verbCreate, configMaps, "", ""}, {ns, verbWatch, configMaps, "", ""},
		{ns, verbCreate, schema.GroupResource{Group: rbacv1.GroupName, Resource: "rolebindings"}, "", ""},
		{ns, verbPatch, schema.GroupResource{Resource: "resourcequotas"}, "", boxesQuota},
		{ns, verbDelete, schema.GroupResource{Resource: "resourcequotas"}, "", boxesQuota},
		{ns, verbDelete, schema.GroupResource{Group: "networking.k8s.io", Resource: "networkpolicies"}, "", ""},
		{ns, verbCreate, schema.GroupResource{Resource: "serviceaccounts"}, serviceAccountToken, engineAccount},
		{other, verbCreate, pods, "", ""},
		{other, verbGet, pods, subresourceExec, ""}, {other, verbCreate, pods, subresourceExec, ""},
		{other, verbGet, secrets, "", "box-0123456789ab"},
		{ns, verbWatch, claims, "", ""}, {ns, verbPatch, claims, "", ""}, {ns, verbUpdate, claims, subStatus, ""},
		{ns, verbPatch, claims, subStatus, ""}, {other, verbCreate, claims, "", ""},
		{ns, verbGet, schema.GroupResource{Group: "storage.k8s.io", Resource: "storageclasses"}, "", ""},
		{ns, verbGet, schema.GroupResource{Resource: "persistentvolumes"}, "", ""},
	} {
		if allowedNamed(t, engine, a.namespace, a.verb, a.resource, a.subresource, a.name) {
			t.Errorf("the engine may %s %s %s/%s %s", a.verb, a.resource.Resource, a.subresource, a.name, a.namespace)
		}
	}
}

// TestManagerBindsTheBoxEngineRoleToItsCompanysEngineAlone holds the
// manager's grant to the one the operator makes: crewlet-box-engine, by the
// RoleBinding of that name, to the engine ServiceAccount of the company it
// labels the binding for, in the binding's namespace. It may bind the role
// without holding its rights, and binds no other, to no one else, a role
// whose rights it holds included.
//
// Mutation: hold the subject to its kind alone, and the manager grants the
// role to any ServiceAccount of the cluster.
func TestManagerBindsTheBoxEngineRoleToItsCompanysEngineAlone(t *testing.T) {
	m := as(t, managerUser)
	ns := namespace(t, "bb-"+tenantName, nil).Name
	other := namespace(t, "bb-other", nil).Name
	awaitPolicy(t,
		func() error {
			return m.Create(ctx, boxEngineBinding(ns, func(b *rbacv1.RoleBinding) { b.Name = "probe" }))
		},
		func() { _ = admin.Delete(ctx, boxEngineBinding(ns, func(b *rbacv1.RoleBinding) { b.Name = "probe" })) })
	// A role whose every right the manager holds, which RBAC lets it bind.
	reader := &rbacv1.ClusterRole{Name: "bb-secret-reader", Rules: []rbacv1.PolicyRule{{
		APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: []string{verbGet},
	}}}
	if err := admin.Create(ctx, reader); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Delete(ctx, reader) })

	for name, mutate := range map[string]func(*rbacv1.RoleBinding){
		caseAnotherName: func(b *rbacv1.RoleBinding) { b.Name = "engine-grant" },
		"of a ClusterRole whose rights it holds": func(b *rbacv1.RoleBinding) {
			b.RoleRef.Name = reader.Name
		},
		"to two subjects": func(b *rbacv1.RoleBinding) {
			b.Subjects = append(b.Subjects, b.Subjects[0])
		},
		"to another ServiceAccount of the namespace": func(b *rbacv1.RoleBinding) {
			b.Subjects[0].Name = defaultSA
		},
		"to another company's engine": func(b *rbacv1.RoleBinding) {
			b.Subjects[0].Name = "other-engine"
		},
		"for no company": func(b *rbacv1.RoleBinding) {
			b.Labels = maps.Clone(managedBy)
		},
		"to the engine's name in another namespace": func(b *rbacv1.RoleBinding) {
			b.Subjects[0].Namespace = other
		},
		"to a group": func(b *rbacv1.RoleBinding) {
			b.Subjects = []rbacv1.Subject{{Kind: rbacv1.GroupKind, APIGroup: rbacv1.GroupName, Name: authenticated}}
		},
	} {
		t.Run("refuses a binding "+name, func(t *testing.T) {
			expect(t, m.Create(ctx, boxEngineBinding(ns, mutate)), bindingRule)
		})
	}
	t.Run("refuses a binding of a ClusterRole whose rights it lacks", func(t *testing.T) {
		expect(t, m.Create(ctx, boxEngineBinding(ns, func(b *rbacv1.RoleBinding) { b.RoleRef.Name = "admin" })),
			"forbidden")
	})
	granted := boxEngineBinding(ns)
	t.Run("grants the company's engine crewlet-box-engine in its namespace", func(t *testing.T) {
		expect(t, m.Create(ctx, granted), "")
	})
	t.Run("refuses moving the grant to another ServiceAccount", func(t *testing.T) {
		moved := granted.DeepCopy()
		moved.Subjects[0].Name = defaultSA
		expect(t, m.Patch(ctx, moved, client.MergeFrom(granted)), bindingRule)
	})
	t.Run("withdraws the grant", func(t *testing.T) {
		expect(t, m.Delete(ctx, granted), "")
	})
}

// TestManagerKeepsTheBoxGuardsAlone holds the manager's ConfigMaps to the box
// shape, and its ResourceQuotas to the box pods' quota,
// scoped to the pods with a deadline so that it binds none of the engine's
// own, and the homes' quota, of one StorageClass's claims and nothing else:
// no other ConfigMap or quota, and no LimitRange or Namespace at all.
//
// Mutation: drop the quota's scope from manager-writes, and the manager may
// write a quota that holds the engine's pods.
func TestManagerKeepsTheBoxGuardsAlone(t *testing.T) {
	m := as(t, managerUser)
	ns := namespace(t, "bl-"+tenantName, nil).Name
	configMap := func(name string, labels map[string]string) *corev1.ConfigMap {
		return &corev1.ConfigMap{Namespace: ns, Name: name, Labels: labels,
			Data: map[string]string{"runtimeClassName": "gvisor"}}
	}
	awaitPolicy(t,
		func() error { return m.Create(ctx, configMap("probe", managedBy)) },
		func() { _ = admin.Delete(ctx, configMap("probe", managedBy)) })

	t.Run("keeps the box shape", func(t *testing.T) {
		shape := configMap(render.BoxShapeName, managedBy)
		expect(t, m.Create(ctx, shape), "")
		changed := shape.DeepCopy()
		changed.Data["runtimeClassName"] = "kata"
		expect(t, m.Patch(ctx, changed, client.MergeFrom(shape)), "")
		expect(t, m.Delete(ctx, changed), "")
	})
	t.Run("refuses another ConfigMap", func(t *testing.T) {
		expect(t, m.Create(ctx, configMap("settings", managedBy)), configMapRule)
	})
	t.Run("refuses an unlabelled ConfigMap", func(t *testing.T) {
		expect(t, m.Create(ctx, configMap(render.BoxShapeName, nil)), "the operator writes only objects labelled")
	})

	quota := func(name string, mutate ...func(*corev1.ResourceQuota)) *corev1.ResourceQuota {
		q := &corev1.ResourceQuota{Namespace: ns, Name: name, Labels: managedBy, Spec: corev1.ResourceQuotaSpec{
			Hard:   corev1.ResourceList{corev1.ResourcePods: resource.MustParse("8")},
			Scopes: []corev1.ResourceQuotaScope{corev1.ResourceQuotaScopeTerminating},
		}}
		for _, mutate := range mutate {
			mutate(q)
		}
		return q
	}
	homes := func(hard corev1.ResourceList, mutate ...func(*corev1.ResourceQuota)) *corev1.ResourceQuota {
		q := quota(boxHomesQuota, append([]func(*corev1.ResourceQuota){func(q *corev1.ResourceQuota) {
			q.Spec.Scopes, q.Spec.Hard = nil, hard
		}}, mutate...)...)
		return q
	}
	homesClaims := corev1.ResourceName("encrypted-homes.storageclass.storage.k8s.io/persistentvolumeclaims")
	t.Run("keeps the homes' quota", func(t *testing.T) {
		kept := homes(corev1.ResourceList{homesClaims: resource.MustParse("9")})
		expect(t, m.Create(ctx, kept), "")
		grown := kept.DeepCopy()
		grown.Spec.Hard[homesClaims] = resource.MustParse("10")
		expect(t, m.Patch(ctx, grown, client.MergeFrom(kept)), "")
		expect(t, m.Delete(ctx, grown), "")
	})
	for name, q := range map[string]*corev1.ResourceQuota{
		"a homes' quota of pods": homes(corev1.ResourceList{corev1.ResourcePods: resource.MustParse("8")}),
		"a homes' quota of every claim": homes(corev1.ResourceList{
			corev1.ResourcePersistentVolumeClaims: resource.MustParse("8")}),
		"a homes' quota of bytes": homes(corev1.ResourceList{homesClaims: resource.MustParse("9"),
			"encrypted-homes.storageclass.storage.k8s.io/requests.storage": resource.MustParse("90Gi")}),
		"a homes' quota scoped": homes(corev1.ResourceList{homesClaims: resource.MustParse("9")},
			func(q *corev1.ResourceQuota) {
				q.Spec.Scopes = []corev1.ResourceQuotaScope{corev1.ResourceQuotaScopeTerminating}
			}),
	} {
		t.Run("refuses "+name, func(t *testing.T) {
			expect(t, m.Create(ctx, q), quotaRule)
		})
	}
	t.Run("keeps the box pods' quota", func(t *testing.T) {
		kept := quota(boxesQuota)
		expect(t, m.Create(ctx, kept), "")
		narrowed := kept.DeepCopy()
		narrowed.Spec.Hard[corev1.ResourcePods] = resource.MustParse("2")
		expect(t, m.Patch(ctx, narrowed, client.MergeFrom(kept)), "")
		expect(t, m.Delete(ctx, narrowed), "")
	})
	for name, q := range map[string]*corev1.ResourceQuota{
		"a quota of another name": quota("engine"),
		"a quota over every pod": quota(boxesQuota, func(q *corev1.ResourceQuota) {
			q.Spec.Scopes = nil
		}),
		"a quota over the engine's pods": quota(boxesQuota, func(q *corev1.ResourceQuota) {
			q.Spec.Scopes = []corev1.ResourceQuotaScope{corev1.ResourceQuotaScopeNotTerminating}
		}),
		"a quota over pods of a priority": quota(boxesQuota, func(q *corev1.ResourceQuota) {
			q.Spec.Scopes = nil
			q.Spec.ScopeSelector = &corev1.ScopeSelector{MatchExpressions: []corev1.ScopedResourceSelectorRequirement{{
				ScopeName: corev1.ResourceQuotaScopePriorityClass, Operator: corev1.ScopeSelectorOpIn,
				Values: []string{"high"},
			}}}
		}),
	} {
		t.Run("refuses "+name, func(t *testing.T) {
			expect(t, m.Create(ctx, q), quotaRule)
		})
	}
	t.Run("may not write a LimitRange", func(t *testing.T) {
		expect(t, m.Create(ctx, &corev1.LimitRange{Namespace: ns, Name: "defaults", Labels: managedBy,
			Spec: corev1.LimitRangeSpec{Limits: []corev1.LimitRangeItem{{
				Type: corev1.LimitTypeContainer, Default: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")},
			}}},
		}), "forbidden")
	})
	t.Run("may not create a Namespace", func(t *testing.T) {
		expect(t, m.Create(ctx, &corev1.Namespace{Name: "co-" + tenantName, Labels: managedBy}), "forbidden")
	})
}

// TestManagerIsolatesTheBoxPodsAlone lets the manager's NetworkPolicies
// select the box pods by the engine's labels, exactly, beside a company's
// engine and backup pods, and of them those Ask Crewlet answers in or all the
// others: a selector of any other pods, by an expression or a label of its own,
// is refused.
func TestManagerIsolatesTheBoxPodsAlone(t *testing.T) {
	const msg = "the operator's NetworkPolicies select only a company's engine or backup pods"
	m := as(t, managerUser)
	ns := namespace(t, "bn-"+tenantName, nil).Name
	policy := func(name string, selector metav1.LabelSelector) *networkingv1.NetworkPolicy {
		return &networkingv1.NetworkPolicy{
			Namespace: ns, Name: name, Labels: managedBy,
			Spec: networkingv1.NetworkPolicySpec{
				PodSelector: selector,
				PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress},
			},
		}
	}
	awaitPolicy(t,
		func() error { return m.Create(ctx, policy("probe", metav1.LabelSelector{})) },
		func() { _ = admin.Delete(ctx, policy("probe", metav1.LabelSelector{})) })
	but := func(operator metav1.LabelSelectorOperator, values ...string) metav1.LabelSelector {
		return metav1.LabelSelector{MatchLabels: boxLabels, MatchExpressions: []metav1.LabelSelectorRequirement{
			{Key: labelBoxFor, Operator: operator, Values: values}}}
	}
	question := maps.Clone(boxLabels)
	question[labelBoxFor] = boxForQuestion
	expect(t, m.Create(ctx, policy("crewlet-boxes", but(metav1.LabelSelectorOpNotIn, boxForQuestion))), "")
	expect(t, m.Create(ctx, policy("crewlet-question-boxes", metav1.LabelSelector{MatchLabels: question})), "")
	withEngine := maps.Clone(boxLabels)
	withEngine[companyLabel] = tenantName
	run := maps.Clone(boxLabels)
	run[labelBoxFor] = boxForRun
	for name, selector := range map[string]metav1.LabelSelector{
		"the box component of every manager": {MatchLabels: map[string]string{labelComponent: boxComponent}},
		"the engine's pods by a box label": {MatchLabels: map[string]string{labelManagedBy: boxManagedBy,
			labelComponent: "data"}},
		"the box pods and more": {MatchLabels: map[string]string{labelManagedBy: boxManagedBy}},
		"the box pods by an expression": {
			MatchLabels: boxLabels,
			MatchExpressions: []metav1.LabelSelectorRequirement{
				{Key: companyLabel, Operator: metav1.LabelSelectorOpDoesNotExist},
			},
		},
		"the box pods with another label": {MatchLabels: withEngine},
		"a run's box pods alone":          {MatchLabels: run},
		"the box pods but a run's":        but(metav1.LabelSelectorOpNotIn, boxForRun),
		"the box pods but some":           but(metav1.LabelSelectorOpNotIn, boxForQuestion, boxForRun),
		"a question's by an expression":   but(metav1.LabelSelectorOpIn, boxForQuestion),
	} {
		t.Run("refuses "+name, func(t *testing.T) {
			expect(t, m.Create(ctx, policy("isolate", selector)), msg)
		})
	}
}

// TestManagerSweepsTheEnginesBoxesAlone holds the manager, beside its own
// objects, to deleting only the engine's box pods (managed-by crewlet,
// component box), which it sweeps once they are done and removes
// when the class drops boxPods, and its home claims (component home), which
// it removes once the engine is not to keep homes.
func TestManagerSweepsTheEnginesBoxesAlone(t *testing.T) {
	m := as(t, managerUser)
	// No shape here: the box pods policy holds no pod of the namespace.
	ns := namespace(t, "bs-"+tenantName, nil).Name
	secret := func(name string, labels map[string]string) *corev1.Secret {
		t.Helper()
		s := &corev1.Secret{Namespace: ns, Name: name, Labels: labels}
		if err := admin.Create(ctx, s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	runtimeClass(t, "bs-gvisor")
	pod := func(name string, labels map[string]string) *corev1.Pod {
		t.Helper()
		p := enginePod(ns, name, boxClass("bs-gvisor"), func(p *corev1.Pod) { p.Labels = labels })
		if err := admin.Create(ctx, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	probe := secret("probe", nil)
	awaitPolicy(t, func() error { return m.Delete(ctx, probe) }, func() { probe = secret("probe", nil) })

	claim := func(name string, labels map[string]string) *corev1.PersistentVolumeClaim {
		t.Helper()
		c := engineClaim(ns, name, func(c *corev1.PersistentVolumeClaim) { c.Labels = maps.Clone(labels) })
		if err := admin.Create(ctx, c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	t.Run("deletes the engine's box pod and home", func(t *testing.T) {
		expect(t, m.Delete(ctx, pod("box-0123456789ab", boxLabels)), "")
		expect(t, m.Delete(ctx, claim(homeClaimName, homeLabels)), "")
	})
	notABox := map[string]string{labelManagedBy: boxManagedBy, labelComponent: "data"}
	for name, obj := range map[string]client.Object{
		"a Secret labelled a box": secret("engine-data", boxLabels),
		"an unlabelled Secret":    secret("box-0123456789ac", nil),
		"an unlabelled pod":       pod("unlabelled", nil),
		"a claim that is no home": claim("data-acme-data-0", notABox),
		"an unlabelled claim":     claim("home-box-0123456789ac", nil),
	} {
		t.Run("refuses to delete "+name, func(t *testing.T) {
			expect(t, m.Delete(ctx, obj), changesOwnOnly)
		})
	}
}

// TestBoxPodsRightsAreOptIn renders the chart with its defaults: without
// boxPods.enabled the manager may not bind the box engine role, the role is
// not installed, and no pod is held to a box shape or given a disk.
func TestBoxPodsRightsAreOptIn(t *testing.T) {
	cmd := exec.CommandContext(ctx, helmBinary(), "template", release, filepath.Join("..", "..", "dist", "chart"),
		"--namespace", releaseNamespace)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm template: %v\n%s", err, stderr.String())
	}
	for _, name := range []string{boxPodsPolicy, boxDiskPolicy, boxEngineRole} {
		if strings.Contains(stdout.String(), "name: "+name) {
			t.Errorf("the chart's defaults install %s", name)
		}
	}
}

// TestConfigBoxPodsGrantWhatTheChartDoes holds config/box-pods to the
// chart's box pods rights: the same crewlet-box-engine and the same rights of
// the manager's, so that a kustomize install grants the engine and the
// manager no more and no less.
//
// Mutation: add secrets list to config/box-pods/box_engine_role.yaml, and the
// kustomize install grants the engine more than the chart.
func TestConfigBoxPodsGrantWhatTheChartDoes(t *testing.T) {
	cmd := exec.CommandContext(ctx, helmBinary(), "template", release, filepath.Join("..", "..", "dist", "chart"),
		"--namespace", releaseNamespace, "--set", "boxPods.enabled=true",
		"--show-only", "templates/box-pods/rbac.yaml")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm template: %v\n%s", err, stderr.String())
	}
	roles := func(source string, data []byte) map[string][]rbacv1.PolicyRule {
		out := map[string][]rbacv1.PolicyRule{}
		eachDocument(t, source, data, func(kind string, raw []byte) {
			if kind != clusterRoleKind {
				return
			}
			var role rbacv1.ClusterRole
			if err := yaml.Unmarshal(raw, &role); err != nil {
				t.Fatalf("%s: %v", source, err)
			}
			name := role.Name
			if name != boxEngineRole {
				name = "manager"
			}
			out[name] = role.Rules
		})
		return out
	}
	chart := roles("the chart", stdout.Bytes())
	config := map[string][]rbacv1.PolicyRule{}
	for _, file := range []string{"role.yaml", "box_engine_role.yaml"} {
		path := filepath.Join("box-pods", file)
		maps.Copy(config, roles(path, readConfig(t, path)))
	}
	for _, name := range []string{boxEngineRole, "manager"} {
		if chart[name] == nil || !reflect.DeepEqual(config[name], chart[name]) {
			t.Errorf("config/box-pods grants %s %+v, the chart %+v", name, config[name], chart[name])
		}
	}
}
