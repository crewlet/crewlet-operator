package chart_test

import (
	"bytes"
	"maps"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	"github.com/crewlet/crewlet-operator/internal/render"
)

// The role the operator binds a company's engine in its boxes namespace, the
// ConfigMap of the company's box limits there, and what manager-writes says
// of a binding, a ConfigMap and a delete it refuses.
const (
	boxEngineRole  = "crewlet-box-engine"
	boxLimits      = "crewlet-box-limits"
	bindingRule    = "the operator binds only ClusterRole crewlet-box-engine"
	configMapRule  = "the operator writes only the ConfigMaps crewlet-box-limits and crewlet-box-shape"
	changesOwnOnly = "the operator changes or deletes only objects labelled app.kubernetes.io/managed-by=crewlet-operator"
)

// boxLabels are the labels the engine gives a box pod and its Secret.
var boxLabels = map[string]string{labelManagedBy: boxManagedBy, labelComponent: boxComponent}

// The labels the engine and the operator mark what they make with, the
// engine's values of them, and the component of a company's boxes namespace.
const (
	labelManagedBy = "app.kubernetes.io/managed-by"
	labelComponent = "app.kubernetes.io/component"
	boxManagedBy   = "crewlet"
	boxComponent   = "box"
	componentBoxes = "boxes"
	verbWatch      = "watch"
)

// boxEngineBinding is the RoleBinding the operator writes in a company's
// boxes namespace, granting the company's engine in workload the box engine
// role; mutate makes it what a subverted manager would write instead.
func boxEngineBinding(boxes, workload string, mutate ...func(*rbacv1.RoleBinding)) *rbacv1.RoleBinding {
	b := &rbacv1.RoleBinding{
		Namespace: boxes, Name: boxEngineRole, Labels: managedBy,
		RoleRef:  rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: clusterRoleKind, Name: boxEngineRole},
		Subjects: []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: tenantName + "-engine", Namespace: workload}},
	}
	for _, m := range mutate {
		m(b)
	}
	return b
}

// companyNamespacePair creates, as the manager would, the workload and boxes
// namespaces of company acme under prefix.
func companyNamespacePair(t *testing.T, prefix string) (workload, boxes string) {
	t.Helper()
	workload = namespace(t, prefix+tenantName, companyNamespaceLabels("workload")).Name
	boxes = namespace(t, prefix+tenantName+"-box", companyNamespaceLabels(componentBoxes)).Name
	return workload, boxes
}

// TestTheEngineMayManageOnlyItsOwnBoxes binds the box engine role as the
// operator does and asks the API server what the company's engine may then
// do: start, watch and remove pods, create and read Secrets, and read its box
// limits, in its boxes namespace; and nothing more there or anywhere else,
// no exec, attach, port-forward, logs or change of a running pod (no update,
// patch, binding to a node or ephemeral container, so a box pod keeps the
// shape the box pods policy admitted), no list or delete of a Secret, no
// other ConfigMap, the box shape the policy reads included, and no grant of
// its own.
//
// Mutation: grant the role secrets list, or bind it in the workload
// namespace, and the engine may read every Secret of a namespace.
func TestTheEngineMayManageOnlyItsOwnBoxes(t *testing.T) {
	workload, boxes := companyNamespacePair(t, "be-")
	if err := as(t, managerUser).Create(ctx, boxEngineBinding(boxes, workload)); err != nil {
		t.Fatal(err)
	}
	engine := as(t, "system:serviceaccount:"+workload+":"+tenantName+"-engine")
	pods := schema.GroupResource{Resource: "pods"}
	secrets := schema.GroupResource{Resource: "secrets"}
	configMaps := schema.GroupResource{Resource: "configmaps"}
	// The authorizer learns of the binding from a watch.
	deadline := time.Now().Add(30 * time.Second)
	for !allowed(t, engine, boxes, verbCreate, pods, "") {
		if time.Now().After(deadline) {
			t.Fatal("the engine may not create pods in its boxes namespace once bound")
		}
		time.Sleep(200 * time.Millisecond)
	}

	type ask struct {
		namespace, verb string
		resource        schema.GroupResource
		subresource     string
		name            string
	}
	for _, a := range []ask{
		{boxes, verbGet, pods, "", ""}, {boxes, verbList, pods, "", ""}, {boxes, verbWatch, pods, "", ""},
		{boxes, verbCreate, pods, "", ""}, {boxes, verbDelete, pods, "", ""},
		{boxes, verbGet, secrets, "", "box-0123456789ab"}, {boxes, verbCreate, secrets, "", ""},
		{boxes, verbGet, configMaps, "", boxLimits},
	} {
		if !allowedNamed(t, engine, a.namespace, a.verb, a.resource, a.subresource, a.name) {
			t.Errorf("the engine may not %s %s %s/%s %s", a.verb, a.resource.Resource, a.subresource, a.name, a.namespace)
		}
	}
	for _, a := range []ask{
		{boxes, verbUpdate, pods, "", ""}, {boxes, verbPatch, pods, "", ""},
		{boxes, verbCreate, pods, "exec", ""}, {boxes, verbCreate, pods, "attach", ""},
		{boxes, verbCreate, pods, "portforward", ""}, {boxes, verbPatch, pods, "ephemeralcontainers", ""},
		{boxes, verbUpdate, pods, "ephemeralcontainers", ""}, {boxes, verbCreate, pods, "binding", ""},
		{boxes, verbPatch, pods, "status", ""},
		{boxes, verbGet, pods, "log", ""}, {boxes, verbCreate, pods, "eviction", ""},
		{boxes, verbList, secrets, "", ""}, {boxes, verbWatch, secrets, "", ""},
		{boxes, verbDelete, secrets, "", ""}, {boxes, verbUpdate, secrets, "", ""},
		{boxes, verbGet, configMaps, "", "kube-root-ca.crt"}, {boxes, verbList, configMaps, "", ""},
		{boxes, verbPatch, configMaps, "", boxLimits},
		{boxes, verbGet, configMaps, "", render.BoxShapeName}, {boxes, verbPatch, configMaps, "", render.BoxShapeName},
		{boxes, verbUpdate, configMaps, "", render.BoxShapeName}, {boxes, verbDelete, configMaps, "", render.BoxShapeName},
		{boxes, verbCreate, configMaps, "", ""}, {boxes, verbWatch, configMaps, "", ""},
		{boxes, verbCreate, schema.GroupResource{Group: rbacv1.GroupName, Resource: "rolebindings"}, "", ""},
		{boxes, verbPatch, schema.GroupResource{Resource: "resourcequotas"}, "", ""},
		{boxes, verbDelete, schema.GroupResource{Group: "networking.k8s.io", Resource: "networkpolicies"}, "", ""},
		{workload, verbCreate, pods, "", ""}, {workload, verbGet, secrets, "", "box-0123456789ab"},
		{defaultSA, verbCreate, pods, "", ""},
	} {
		if allowedNamed(t, engine, a.namespace, a.verb, a.resource, a.subresource, a.name) {
			t.Errorf("the engine may %s %s %s/%s %s", a.verb, a.resource.Resource, a.subresource, a.name, a.namespace)
		}
	}
}

// TestManagerBindsTheBoxEngineRoleToItsCompanysEngineAlone holds the
// manager's grant to the one the operator makes: crewlet-box-engine, by the
// RoleBinding of that name in a boxes namespace it created for a company, to
// that company's engine ServiceAccount in its workload namespace. It may bind
// the role without holding its rights, and binds no other, nowhere else, to
// no one else, a role whose rights it holds included.
//
// Mutation: hold the subject to its kind alone, and the manager grants the
// role to any ServiceAccount of the cluster.
func TestManagerBindsTheBoxEngineRoleToItsCompanysEngineAlone(t *testing.T) {
	m := as(t, managerUser)
	workload, boxes := companyNamespacePair(t, "bb-")
	other := namespace(t, "bb-not-a-company", nil).Name
	awaitPolicy(t,
		func() error { return m.Create(ctx, boxEngineBinding(other, workload)) },
		func() { _ = admin.Delete(ctx, boxEngineBinding(other, workload)) })
	// A role whose every right the manager holds, which RBAC lets it bind.
	reader := &rbacv1.ClusterRole{Name: "bb-secret-reader", Rules: []rbacv1.PolicyRule{{
		APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: []string{verbGet},
	}}}
	if err := admin.Create(ctx, reader); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Delete(ctx, reader) })

	for name, c := range map[string]struct {
		namespace string
		mutate    func(*rbacv1.RoleBinding)
		want      string
	}{
		"in a workload namespace":   {workload, func(*rbacv1.RoleBinding) {}, bindingRule},
		"in no company's namespace": {other, func(*rbacv1.RoleBinding) {}, bindingRule},
		"of another name":           {boxes, func(b *rbacv1.RoleBinding) { b.Name = "engine-grant" }, bindingRule},
		"of a ClusterRole whose rights it lacks": {boxes, func(b *rbacv1.RoleBinding) {
			b.RoleRef.Name = "admin"
		}, "forbidden"},
		"of a ClusterRole whose rights it holds": {boxes, func(b *rbacv1.RoleBinding) {
			b.RoleRef.Name = reader.Name
		}, bindingRule},
		"to two subjects": {boxes, func(b *rbacv1.RoleBinding) {
			b.Subjects = append(b.Subjects, b.Subjects[0])
		}, bindingRule},
		"to another ServiceAccount of the workload namespace": {boxes, func(b *rbacv1.RoleBinding) {
			b.Subjects[0].Name = defaultSA
		}, bindingRule},
		"to another company's engine": {boxes, func(b *rbacv1.RoleBinding) {
			b.Subjects[0].Name = "other-engine"
		}, bindingRule},
		"to the engine's name in another namespace": {boxes, func(b *rbacv1.RoleBinding) {
			b.Subjects[0].Namespace = other
		}, bindingRule},
		"to a group": {boxes, func(b *rbacv1.RoleBinding) {
			b.Subjects = []rbacv1.Subject{{Kind: rbacv1.GroupKind, APIGroup: rbacv1.GroupName, Name: "system:authenticated"}}
		}, bindingRule},
	} {
		t.Run("refuses a binding "+name, func(t *testing.T) {
			expect(t, m.Create(ctx, boxEngineBinding(c.namespace, workload, c.mutate)), c.want)
		})
	}
	granted := boxEngineBinding(boxes, workload)
	t.Run("grants the company's engine crewlet-box-engine in its boxes namespace", func(t *testing.T) {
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

// TestManagerKeepsTheBoxLimitsInABoxesNamespaceAlone holds the manager's
// ConfigMaps to the box limits and the box shape it keeps in a boxes
// namespace it created for a company and to a class's objects in a company's
// namespaces: no other ConfigMap, and none in any other namespace.
func TestManagerKeepsTheBoxLimitsInABoxesNamespaceAlone(t *testing.T) {
	m := as(t, managerUser)
	workload, boxes := companyNamespacePair(t, "bl-")
	other := namespace(t, "bl-not-a-company", nil).Name
	configMap := func(ns, name string, labels map[string]string) *corev1.ConfigMap {
		return &corev1.ConfigMap{Namespace: ns, Name: name, Labels: labels,
			Data: map[string]string{"limits.json": `{"closed":false,"ceilings":[]}`}}
	}
	awaitPolicy(t,
		func() error { return m.Create(ctx, configMap(other, boxLimits, managedBy)) },
		func() { _ = admin.Delete(ctx, configMap(other, boxLimits, managedBy)) })
	classObject := maps.Clone(managedBy)
	classObject["crewlet.ai/role"] = "object"

	t.Run("keeps the box limits in a boxes namespace", func(t *testing.T) {
		limits := configMap(boxes, boxLimits, managedBy)
		expect(t, m.Create(ctx, limits), "")
		closed := limits.DeepCopy()
		closed.Data["limits.json"] = `{"closed":true,"ceilings":[]}`
		expect(t, m.Patch(ctx, closed, client.MergeFrom(limits)), "")
		expect(t, m.Delete(ctx, closed), "")
	})
	t.Run("keeps the box shape in a boxes namespace", func(t *testing.T) {
		shape := configMap(boxes, render.BoxShapeName, managedBy)
		expect(t, m.Create(ctx, shape), "")
		expect(t, m.Delete(ctx, shape), "")
	})
	t.Run("writes a class's ConfigMap in a company's namespace", func(t *testing.T) {
		expect(t, m.Create(ctx, configMap(workload, "settings", classObject)), "")
	})
	for name, c := range map[string]struct {
		configMap *corev1.ConfigMap
		want      string
	}{
		"the box limits in no company's namespace": {configMap(other, boxLimits, managedBy), configMapRule},
		"the box limits in a workload namespace":   {configMap(workload, boxLimits, managedBy), configMapRule},
		"the box shape in a workload namespace":    {configMap(workload, render.BoxShapeName, managedBy), configMapRule},
		"the box shape in no company's namespace":  {configMap(other, render.BoxShapeName, managedBy), configMapRule},
		"another ConfigMap in a boxes namespace":   {configMap(boxes, "settings", managedBy), configMapRule},
		"a class's ConfigMap in no company's namespace": {
			configMap(other, "settings", classObject), configMapRule,
		},
		"an unlabelled ConfigMap": {
			configMap(boxes, boxLimits, nil), "the operator writes only objects labelled",
		},
	} {
		t.Run("refuses "+name, func(t *testing.T) {
			expect(t, m.Create(ctx, c.configMap), c.want)
		})
	}
}

// TestManagerSweepsTheEnginesBoxesFromABoxesNamespaceAlone holds the manager,
// beside its own objects, to deleting only the engine's box pods and Secrets
// (managed-by crewlet, component box) in a boxes namespace it created for a
// company, which it sweeps once they are done and removes when the class
// drops boxPods.
func TestManagerSweepsTheEnginesBoxesFromABoxesNamespaceAlone(t *testing.T) {
	m := as(t, managerUser)
	workload, boxes := companyNamespacePair(t, "bs-")
	other := namespace(t, "bs-not-a-company", nil).Name
	secret := func(ns, name string, labels map[string]string) *corev1.Secret {
		t.Helper()
		s := &corev1.Secret{Namespace: ns, Name: name, Labels: labels}
		if err := admin.Create(ctx, s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	// The engine's box pods, of a class that names no finalizer, which the
	// box pods policy admits in the boxes namespace.
	runtimeClass(t, "bs-gvisor")
	class := boxClass("bs-gvisor")
	boxShapeIn(t, admin, boxes, class)
	pod := func(ns, name string, labels map[string]string) *corev1.Pod {
		t.Helper()
		p := enginePod(ns, name, class)
		if ns != boxes {
			p.Labels = labels
		}
		deadline := time.Now().Add(30 * time.Second)
		for {
			err := admin.Create(ctx, p)
			if err == nil {
				break
			}
			if !strings.Contains(err.Error(), noShape) || time.Now().After(deadline) {
				t.Fatal(err)
			}
			time.Sleep(200 * time.Millisecond)
		}
		if !maps.Equal(p.Labels, labels) {
			// Only a pod's creation is the policy's: an administrator may
			// relabel one afterwards.
			relabelled := p.DeepCopy()
			relabelled.Labels = labels
			if err := admin.Update(ctx, relabelled); err != nil {
				t.Fatal(err)
			}
			p = relabelled
		}
		return p
	}
	probe := secret(other, "probe", boxLabels)
	awaitPolicy(t, func() error { return m.Delete(ctx, probe) }, func() { probe = secret(other, "probe", boxLabels) })

	t.Run("deletes the engine's box pod and Secret in a boxes namespace", func(t *testing.T) {
		expect(t, m.Delete(ctx, pod(boxes, "box-0123456789ab", boxLabels)), "")
		expect(t, m.Delete(ctx, secret(boxes, "box-0123456789ab", boxLabels)), "")
	})
	notABox := map[string]string{labelManagedBy: boxManagedBy, labelComponent: "data"}
	for name, obj := range map[string]client.Object{
		"a box Secret in a workload namespace":           secret(workload, "box-0123456789ac", boxLabels),
		"a box pod in a workload namespace":              pod(workload, "box-0123456789ac", boxLabels),
		"a box Secret in no company's namespace":         secret(other, "box-0123456789ad", boxLabels),
		"the engine's other Secret in a boxes namespace": secret(boxes, "engine-data", notABox),
		"an unlabelled pod in a boxes namespace":         pod(boxes, "unlabelled", nil),
	} {
		t.Run("refuses to delete "+name, func(t *testing.T) {
			expect(t, m.Delete(ctx, obj), changesOwnOnly)
		})
	}
}

// TestConfigCompanyNamespacesGrantWhatTheChartDoes holds
// config/company-namespaces to the chart's company namespace rights: the same
// crewlet-box-engine and the same rights of the manager's, so that a
// kustomize install grants the engine and the manager no more and no less.
//
// Mutation: add secrets list to config/company-namespaces/box_engine_role.yaml,
// and the kustomize install grants the engine more than the chart.
func TestConfigCompanyNamespacesGrantWhatTheChartDoes(t *testing.T) {
	cmd := exec.CommandContext(ctx, helmBinary(), "template", release, filepath.Join("..", "..", "dist", "chart"),
		"--namespace", releaseNamespace, "--set", "companyNamespaces.enabled=true",
		"--show-only", "templates/company-namespaces/rbac.yaml")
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
		path := filepath.Join("company-namespaces", file)
		maps.Copy(config, roles(path, readConfig(t, path)))
	}
	for _, name := range []string{boxEngineRole, "manager"} {
		if chart[name] == nil || !reflect.DeepEqual(config[name], chart[name]) {
			t.Errorf("config/company-namespaces grants %s %+v, the chart %+v", name, config[name], chart[name])
		}
	}
}
