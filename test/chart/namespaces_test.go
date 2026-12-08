package chart_test

import (
	"bytes"
	"maps"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// The workload and boxes namespace names of company acme under the prefix
// co-, as the operator gives them.
const (
	workloadNS = "co-" + tenantName
	boxesNS    = workloadNS + "-box"
	// refusedNS is the name of a namespace the manager is refused, named as
	// a company's would be.
	refusedNS     = "co-x-" + tenantName
	uidLabel      = "crewlet.ai/company-uid"
	nsLabel       = "crewlet.ai/company-namespace"
	namespaceUser = "namespace-admin"
	verbCreate    = "create"
	verbList      = "list"
	verbPatch     = "patch"
	verbUpdate    = "update"
	verbDelete    = "delete"
	// objectGroup and objectResource are the kind of a class's objects the
	// suite's chart grants the manager (companyNamespaces.objectRules).
	objectGroup    = "example.com"
	objectResource = "podpolicies"
	// ruleGroup and ruleResource set the first group and resource of the
	// first of companyNamespaces.objectRules.
	ruleGroup    = "companyNamespaces.objectRules[0].apiGroups[0]="
	ruleResource = "companyNamespaces.objectRules[0].resources[0]="
)

// objectVerbs are the verbs the manager applies and prunes a class's objects
// with: an apply is a patch that may create, and pruning lists and deletes.
var objectVerbs = []string{verbGet, verbList, verbCreate, verbPatch, verbDelete}

// companyNamespaceLabels are the labels the operator gives a namespace it
// creates for a company (ADR-0009), Pod Security included.
func companyNamespaceLabels(component string) map[string]string {
	labels := maps.Clone(managedBy)
	labels[companyLabel] = tenantName
	labels[nsLabel] = "records"
	labels[uidLabel] = "6f1c2a4e-0000-4000-8000-000000000001"
	labels["app.kubernetes.io/component"] = component
	for _, mode := range []string{"enforce", "audit", "warn"} {
		labels["pod-security.kubernetes.io/"+mode] = "restricted"
		labels["pod-security.kubernetes.io/"+mode+"-version"] = "latest"
	}
	return labels
}

// TestManagerCompanyNamespaces holds the manager to the namespaces it creates
// for a company and to what it writes over a whole namespace: a quota, limits
// and a policy that selects every pod go only into a namespace it created.
func TestManagerCompanyNamespaces(t *testing.T) {
	m := as(t, managerUser)
	awaitPolicy(t,
		func() error { return m.Create(ctx, &corev1.Namespace{Name: "await-namespaces", Labels: managedBy}) },
		func() { _ = admin.Delete(ctx, &corev1.Namespace{Name: "await-namespaces"}) })

	const msg = "the operator creates only a company's namespaces"
	t.Run("creates a company's namespaces at the restricted level", func(t *testing.T) {
		expect(t, m.Create(ctx, &corev1.Namespace{Name: workloadNS, Labels: companyNamespaceLabels("workload")}), "")
		expect(t, m.Create(ctx, &corev1.Namespace{Name: boxesNS, Labels: companyNamespaceLabels(componentBoxes)}), "")
	})
	for name, c := range map[string]struct {
		name   string
		mutate func(map[string]string)
	}{
		"without its company":       {refusedNS, func(l map[string]string) { delete(l, companyLabel) }},
		"without its namespace":     {refusedNS, func(l map[string]string) { delete(l, nsLabel) }},
		"without its company's UID": {refusedNS, func(l map[string]string) { delete(l, uidLabel) }},
		"of another component":      {refusedNS, func(l map[string]string) { l["app.kubernetes.io/component"] = "data" }},
		"at the baseline level":     {refusedNS, func(l map[string]string) { l[podSecurityEnforce] = "baseline" }},
		"without a level":           {refusedNS, func(l map[string]string) { delete(l, podSecurityEnforce) }},
		"warning at another version": {refusedNS, func(l map[string]string) {
			l["pod-security.kubernetes.io/warn-version"] = "v1.30"
		}},
		"auditing at a lower level": {refusedNS, func(l map[string]string) {
			l["pod-security.kubernetes.io/audit"] = "privileged"
		}},
		"named as no company's":       {"kube-system", func(map[string]string) {}},
		"named for another company":   {"co-other", func(map[string]string) {}},
		"named as boxes, of workload": {refusedNS + "-box", func(map[string]string) {}},
		"with a prefix too long":      {"abcdefghijklm-" + tenantName, func(map[string]string) {}},
		"with no prefix":              {tenantName, func(map[string]string) {}},
	} {
		t.Run("refuses a namespace "+name, func(t *testing.T) {
			labels := companyNamespaceLabels("workload")
			c.mutate(labels)
			expect(t, m.Create(ctx, &corev1.Namespace{Name: c.name, Labels: labels}), msg)
		})
	}

	t.Run("never changes which company a namespace is", func(t *testing.T) {
		// A change of the company or the component is refused by the name
		// form as well.
		for _, key := range []string{nsLabel, uidLabel} {
			ns := &corev1.Namespace{}
			if err := admin.Get(ctx, client.ObjectKey{Name: workloadNS}, ns); err != nil {
				t.Fatal(err)
			}
			base := ns.DeepCopy()
			ns.Labels[key] = "other"
			expect(t, m.Patch(ctx, ns, client.MergeFrom(base)), "the operator never changes a namespace's crewlet.ai/company")
		}
	})

	t.Run("deletes only a namespace it labels", func(t *testing.T) {
		theirs := namespace(t, "someone-elses", nil)
		expect(t, m.Delete(ctx, theirs),
			"the operator changes or deletes only objects labelled app.kubernetes.io/managed-by=crewlet-operator")
		ours := &corev1.Namespace{Name: "co-gone-" + tenantName, Labels: companyNamespaceLabels("workload")}
		expect(t, m.Create(ctx, ours), "")
		expect(t, m.Delete(ctx, ours), "")
	})

	other := namespace(t, "not-a-company", nil).Name
	quota := func(ns string) *corev1.ResourceQuota {
		return &corev1.ResourceQuota{
			Namespace: ns, Name: "crewlet-company", Labels: managedBy,
			Spec: corev1.ResourceQuotaSpec{Hard: corev1.ResourceList{corev1.ResourcePods: resource.MustParse("0")}},
		}
	}
	limits := func(ns string) *corev1.LimitRange {
		return &corev1.LimitRange{
			Namespace: ns, Name: "crewlet-company", Labels: managedBy,
			Spec: corev1.LimitRangeSpec{Limits: []corev1.LimitRangeItem{{
				Type: corev1.LimitTypeContainer,
				Max:  corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("1Mi")},
			}}},
		}
	}
	denyAll := func(ns string) *networkingv1.NetworkPolicy {
		return &networkingv1.NetworkPolicy{
			Namespace: ns, Name: "crewlet-default-deny", Labels: managedBy,
			Spec: networkingv1.NetworkPolicySpec{
				PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress},
			},
		}
	}

	t.Run("writes a quota, limits and a policy over every pod in a company's namespace", func(t *testing.T) {
		expect(t, m.Create(ctx, quota(workloadNS)), "")
		expect(t, m.Create(ctx, limits(workloadNS)), "")
		expect(t, m.Create(ctx, denyAll(workloadNS)), "")
	})

	t.Run("writes none of them in any other namespace", func(t *testing.T) {
		const guards = "the operator writes quotas and limits only in a namespace it created for a company"
		expect(t, m.Create(ctx, quota(other)), guards)
		expect(t, m.Create(ctx, limits(other)), guards)
		expect(t, m.Create(ctx, denyAll(other)),
			"the operator's NetworkPolicies select only a company's engine or backup pods")
	})

	t.Run("keeps a company namespace's default ServiceAccount from mounting a token, and no other", func(t *testing.T) {
		for _, ns := range []string{workloadNS, other} {
			if err := admin.Create(ctx, &corev1.ServiceAccount{Namespace: ns, Name: "default"}); err != nil {
				t.Fatal(err)
			}
		}
		patch := func(ns string) error {
			sa := &corev1.ServiceAccount{}
			if err := admin.Get(ctx, client.ObjectKey{Namespace: ns, Name: "default"}, sa); err != nil {
				t.Fatal(err)
			}
			base := sa.DeepCopy()
			sa.Labels = managedBy
			sa.AutomountServiceAccountToken = new(false)
			return m.Patch(ctx, sa, client.MergeFrom(base))
		}
		expect(t, patch(workloadNS), "")
		expect(t, patch(other),
			"the operator changes or deletes only objects labelled app.kubernetes.io/managed-by=crewlet-operator")
	})
}

// TestOnlyTheOperatorLabelsACompanysNamespace keeps everyone but the manager
// and the cluster's administrators from writing the labels by which the
// operator tells a namespace it created, so no one can hand it one.
func TestOnlyTheOperatorLabelsACompanysNamespace(t *testing.T) {
	const user = "system:serviceaccount:platform:" + namespaceUser
	role := &rbacv1.ClusterRole{
		Name: namespaceUser,
		Rules: []rbacv1.PolicyRule{{
			APIGroups: []string{""}, Resources: []string{"namespaces"},
			Verbs: []string{verbCreate, verbUpdate, verbGet, verbDelete},
		}},
	}
	binding := &rbacv1.ClusterRoleBinding{
		Name:    namespaceUser,
		RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: clusterRoleKind, Name: role.Name},
		Subjects: []rbacv1.Subject{
			{Kind: rbacv1.ServiceAccountKind, Name: namespaceUser, Namespace: "platform"},
			// A ServiceAccount of the manager's name in another namespace.
			{Kind: rbacv1.ServiceAccountKind, Name: release + "-controller-manager", Namespace: "platform"},
		},
	}
	for _, obj := range []client.Object{role, binding} {
		if err := admin.Create(ctx, obj); err != nil {
			t.Fatal(err)
		}
	}
	u := as(t, user)
	awaitGrant(t, func() error {
		err := u.Create(ctx, &corev1.Namespace{Name: "await-labels-grant"})
		if err == nil {
			_ = admin.Delete(ctx, &corev1.Namespace{Name: "await-labels-grant"})
		}
		return err
	})
	awaitPolicy(t,
		func() error {
			labels := map[string]string{companyLabel: tenantName}
			return u.Create(ctx, &corev1.Namespace{Name: "await-labels-policy", Labels: labels})
		},
		func() { _ = admin.Delete(ctx, &corev1.Namespace{Name: "await-labels-policy"}) })
	// A company's namespace, as the manager creates one.
	const ours = "co-labels-" + tenantName
	manager := as(t, managerUser)
	if err := manager.Create(ctx, &corev1.Namespace{Name: ours, Labels: companyNamespaceLabels("workload")}); err != nil {
		t.Fatal(err)
	}

	const msg = "only the operator sets, changes or removes a namespace's crewlet.ai/company"
	forged := map[string]map[string]string{
		"the company":             {companyLabel: tenantName},
		"the company's namespace": {nsLabel: "records"},
		"the company's UID":       {uidLabel: "6f1c2a4e-0000-4000-8000-000000000001"},
		"the operator as manager": {"app.kubernetes.io/managed-by": "crewlet-operator"},
	}
	for name, labels := range forged {
		t.Run("refuses a namespace created with "+name, func(t *testing.T) {
			nsName := "forged-" + strings.ToLower(strings.NewReplacer(" ", "-", "'", "").Replace(name))
			expect(t, u.Create(ctx, &corev1.Namespace{Name: nsName, Labels: labels}), msg)
		})
	}

	t.Run("exempts the manager by its exact name, never another of its name", func(t *testing.T) {
		impostor := as(t, "system:serviceaccount:platform:"+release+"-controller-manager")
		labels := companyNamespaceLabels("workload")
		expect(t, impostor.Create(ctx, &corev1.Namespace{Name: "co-impostor-" + tenantName, Labels: labels}), msg)
	})

	t.Run("refuses relabelling a company's namespace, and lets the rest change", func(t *testing.T) {
		for _, key := range []string{companyLabel, uidLabel} {
			ns := &corev1.Namespace{}
			if err := u.Get(ctx, client.ObjectKey{Name: ours}, ns); err != nil {
				t.Fatal(err)
			}
			ns.Labels[key] = "other"
			expect(t, u.Update(ctx, ns), msg)
			delete(ns.Labels, key)
			expect(t, u.Update(ctx, ns), msg)
		}
		ns := &corev1.Namespace{}
		if err := u.Get(ctx, client.ObjectKey{Name: ours}, ns); err != nil {
			t.Fatal(err)
		}
		ns.Labels["example.com/group"] = "blue"
		expect(t, u.Update(ctx, ns), "")
	})

	t.Run("refuses changing which of a company's namespaces it is, and lets another's change", func(t *testing.T) {
		const component = "app.kubernetes.io/component"
		const componentMsg = "only the operator changes or removes the app.kubernetes.io/component"
		ns := &corev1.Namespace{}
		if err := u.Get(ctx, client.ObjectKey{Name: ours}, ns); err != nil {
			t.Fatal(err)
		}
		ns.Labels[component] = "boxes"
		expect(t, u.Update(ctx, ns), componentMsg)
		delete(ns.Labels, component)
		expect(t, u.Update(ctx, ns), componentMsg)

		plain := &corev1.Namespace{Name: "plain-component-" + tenantName, Labels: map[string]string{component: "workload"}}
		expect(t, u.Create(ctx, plain), "")
		plain.Labels[component] = "boxes"
		expect(t, u.Update(ctx, plain), "")
	})

	for _, record := range []struct{ annotation, value, other string }{
		{"crewlet.ai/applied-kinds", "NetworkPolicy.networking.k8s.io", "PodPolicy.example.com"},
		{"crewlet.ai/box-engine-grant", "co-acme/acme-engine", "co-acme/other-engine"},
	} {
		t.Run("refuses writing the record "+record.annotation+" on a company's namespace", func(t *testing.T) {
			recordMsg := "only the operator sets, changes or removes the " + record.annotation
			ns := &corev1.Namespace{}
			if err := u.Get(ctx, client.ObjectKey{Name: ours}, ns); err != nil {
				t.Fatal(err)
			}
			ns.Annotations = map[string]string{record.annotation: record.value}
			expect(t, u.Update(ctx, ns), recordMsg)

			plain := &corev1.Namespace{
				Name: "plain-record-" + strings.ReplaceAll(strings.TrimPrefix(record.annotation, "crewlet.ai/"), "-", "") +
					"-" + tenantName,
				Annotations: map[string]string{record.annotation: record.value},
			}
			expect(t, u.Create(ctx, plain), "")
			plain.Annotations[record.annotation] = record.other
			expect(t, u.Update(ctx, plain), "")
		})
	}

	t.Run("lets a cluster administrator give a kept namespace to a new company", func(t *testing.T) {
		ns := &corev1.Namespace{}
		if err := admin.Get(ctx, client.ObjectKey{Name: ours}, ns); err != nil {
			t.Fatal(err)
		}
		ns.Labels[uidLabel] = "6f1c2a4e-0000-4000-8000-000000000002"
		expect(t, admin.Update(ctx, ns), "")
	})
}

// TestCompanyNamespaceRightsAreOptIn renders the chart with its defaults:
// without companyNamespaces.enabled the manager may not create namespaces,
// no namespace's labels need guarding, since it creates none, and no engine
// is given a role for boxes, nor are box pods held to a shape.
func TestCompanyNamespaceRightsAreOptIn(t *testing.T) {
	cmd := exec.CommandContext(ctx, helmBinary(), "template", release, filepath.Join("..", "..", "dist", "chart"),
		"--namespace", releaseNamespace)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm template: %v\n%s", err, stderr.String())
	}
	if strings.Contains(stdout.String(), release+"-company-namespaces") {
		t.Error("the chart's defaults grant the manager the company namespaces' rights")
	}
	if strings.Contains(stdout.String(), release+"-company-namespace-labels") {
		t.Error("the chart's defaults install the company namespace labels policy without the rights it guards")
	}
	if strings.Contains(stdout.String(), "name: "+boxEngineRole) {
		t.Error("the chart's defaults install the box engine role without the rights to bind it")
	}
	if strings.Contains(stdout.String(), boxPodsPolicy) {
		t.Error("the chart's defaults install the box pods policy, which would refuse every pod of a namespace " +
			"labelled as a company's boxes")
	}
}

// TestCompanyNamespaceObjectRules grants the manager each kind the chart's
// companyNamespaces.objectRules names, with the verbs that apply and prune a
// class's objects (ADR-0011), and no other kind; the defaults grant none, and
// a wildcard is refused before anything is rendered.
func TestCompanyNamespaceObjectRules(t *testing.T) {
	manager := as(t, managerUser)
	policies := schema.GroupResource{Group: objectGroup, Resource: objectResource}
	for _, verb := range objectVerbs {
		if !allowed(t, manager, workloadNS, verb, policies, "") {
			t.Errorf("the manager may not %s the %s it is granted", verb, objectResource)
		}
	}
	if allowed(t, manager, workloadNS, verbCreate, schema.GroupResource{Group: objectGroup, Resource: "others"}, "") {
		t.Errorf("the manager may create a kind of %s that objectRules do not name", objectGroup)
	}

	// render renders the chart with the company namespaces' rights and each
	// of values set.
	render := func(values ...string) (string, error) {
		values = append([]string{"companyNamespaces.enabled=true"}, values...)
		args := make([]string, 0, 5+2*len(values))
		args = append(args, "template", release, filepath.Join("..", "..", "dist", "chart"), "--namespace", releaseNamespace)
		for _, value := range values {
			args = append(args, "--set", value)
		}
		cmd := exec.CommandContext(ctx, helmBinary(), args...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		return stdout.String() + stderr.String(), err
	}
	out, err := render()
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	if strings.Contains(out, objectResource) {
		t.Error("the chart's defaults grant the manager a kind of a class's objects")
	}
	if strings.Contains(out, release+"-company-namespace-objects") {
		t.Error("the chart's defaults install the class objects' policy without a kind for it to hold")
	}
	if out, err := render(ruleGroup+objectGroup, ruleResource+objectResource); err != nil ||
		!strings.Contains(out, release+"-company-namespace-objects") {
		t.Errorf("objectRules render no policy holding the manager's writes of their kinds: %v\n%s", err, out)
	}
	for name, values := range map[string][]string{
		"a wildcard group":         {ruleGroup + "*", ruleResource + objectResource},
		"a wildcard resource":      {ruleGroup + objectGroup, ruleResource + "*"},
		"a rule without resources": {ruleGroup + objectGroup},
		"a group that runs pods":   {ruleGroup + "apps", ruleResource + "deployments"},
		"the operator's own group": {ruleGroup + "crewlet.ai", ruleResource + "companies"},
		"admission policies": {
			ruleGroup + "admissionregistration.k8s.io", ruleResource + "validatingadmissionpolicies",
		},
		"Secrets":          {ruleGroup, ruleResource + "secrets"},
		"network policies": {ruleGroup + "networking.k8s.io", ruleResource + "networkpolicies"},
		"routes":           {ruleGroup + "gateway.networking.k8s.io", ruleResource + "httproutes"},
		"Endpoints":        {ruleGroup, ruleResource + "endpoints"},
		"EndpointSlices":   {ruleGroup + "discovery.k8s.io", ruleResource + "endpointslices"},
		"autoscalers":      {ruleGroup + "autoscaling", ruleResource + "horizontalpodautoscalers"},
	} {
		if out, err := render(values...); err == nil || !strings.Contains(out, "objectRules") {
			t.Errorf("the chart renders %s in objectRules: %v\n%s", name, err, out)
		}
	}
}

// TestCompanyNamespaceObjectsPolicy holds the manager's writes of the kinds
// objectRules grant to a class's objects: only in a namespace it created for a
// company, and only objects it labels as a class's, which it alone changes or
// deletes (ADR-0011).
func TestCompanyNamespaceObjectsPolicy(t *testing.T) {
	m := as(t, managerUser)
	const ours = "co-objects-" + tenantName
	if err := m.Create(ctx, &corev1.Namespace{Name: ours, Labels: companyNamespaceLabels("workload")}); err != nil {
		t.Fatal(err)
	}
	plain := namespace(t, "plain-objects-"+tenantName, nil).Name
	policy := func(namespace, name string, labels map[string]string) *unstructured.Unstructured {
		obj := &unstructured.Unstructured{}
		obj.SetGroupVersionKind(schema.GroupVersionKind{Group: objectGroup, Version: "v1", Kind: "PodPolicy"})
		obj.SetNamespace(namespace)
		obj.SetName(name)
		obj.SetLabels(labels)
		return obj
	}
	classObject := maps.Clone(managedBy)
	classObject["crewlet.ai/role"] = "object"
	awaitPolicy(t,
		func() error { return m.Create(ctx, policy(plain, "await-objects", classObject)) },
		func() { _ = admin.Delete(ctx, policy(plain, "await-objects", nil)) })

	t.Run("writes a class's object it labels in a company's namespace", func(t *testing.T) {
		obj := policy(ours, "tenant-egress", classObject)
		expect(t, m.Create(ctx, obj), "")
		changed := obj.DeepCopy()
		changed.SetAnnotations(map[string]string{"example.com/revision": "2"})
		expect(t, m.Patch(ctx, changed, client.MergeFrom(obj)), "")
		expect(t, m.Delete(ctx, changed), "")
	})
	t.Run("refuses one outside a company's namespace", func(t *testing.T) {
		expect(t, m.Create(ctx, policy(plain, "tenant-egress", classObject)),
			"the operator writes a class's objects only in a namespace it created for a company")
	})
	t.Run("refuses one not labelled as a class's", func(t *testing.T) {
		guard := maps.Clone(managedBy)
		guard["crewlet.ai/role"] = "guard"
		for _, labels := range []map[string]string{nil, managedBy, guard} {
			expect(t, m.Create(ctx, policy(ours, "unlabelled", labels)), "the operator writes only a class's objects")
		}
	})
	t.Run("changes or deletes no object of the kind it did not apply", func(t *testing.T) {
		theirs := policy(ours, "theirs", nil)
		if err := admin.Create(ctx, theirs); err != nil {
			t.Fatal(err)
		}
		adopted := theirs.DeepCopy()
		adopted.SetLabels(classObject)
		const applied = "the operator changes or deletes only a class's objects it applied"
		expect(t, m.Patch(ctx, adopted, client.MergeFrom(theirs)), applied)
		expect(t, m.Delete(ctx, theirs), applied)
	})
}
