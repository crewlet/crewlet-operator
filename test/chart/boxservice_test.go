package chart_test

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"
)

// The box service the chart installs, and the role the operator grants it.
const (
	boxRunner    = "crewlet-box-runner"
	boxService   = "crewlet-sandboxd"
	boxBinding   = "crewlet-box-service"
	bindingRules = "the operator binds only ClusterRole crewlet-box-runner"
	subjectRule  = "the operator binds crewlet-box-runner only to the box service's ServiceAccount " +
		boxService + "/" + boxService
)

// boxBindingIn is the RoleBinding the operator writes in a company's boxes
// namespace (ADR-0014); mutate makes it what a subverted manager would
// write instead.
func boxBindingIn(ns string, mutate ...func(*rbacv1.RoleBinding)) *rbacv1.RoleBinding {
	b := &rbacv1.RoleBinding{
		Namespace: ns, Name: boxBinding, Labels: managedBy,
		RoleRef:  rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: boxRunner},
		Subjects: []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: boxService, Namespace: boxService}},
	}
	for _, m := range mutate {
		m(b)
	}
	return b
}

// TestManagerGrantsABoxServiceItsBoxesNamespaceAlone holds the manager's box
// service rights, with the chart's sandboxd on, to the one grant the
// operator makes: crewlet-box-runner, to the chart's box service's
// ServiceAccount alone, in a boxes namespace it created for a company. It
// may bind that role without holding its rights, and binds no other,
// nowhere else, to no one else.
//
// Mutation: hold the subject to its kind alone, and the manager binds the
// role to a company's engine ServiceAccount.
func TestManagerGrantsABoxServiceItsBoxesNamespaceAlone(t *testing.T) {
	m := as(t, managerUser)
	boxes := namespace(t, "bx-"+tenantName+"-box", companyNamespaceLabels("boxes")).Name
	workload := namespace(t, "bx-"+tenantName, companyNamespaceLabels("workload")).Name
	other := namespace(t, "bx-not-a-company", nil).Name
	awaitPolicy(t,
		func() error { return m.Create(ctx, boxBindingIn(other)) },
		func() { _ = admin.Delete(ctx, boxBindingIn(other)) })
	toEngine := func(b *rbacv1.RoleBinding) {
		b.Name = "engine-grant"
		b.Subjects = []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: tenantName + "-engine", Namespace: workload}}
	}
	awaitPolicy(t,
		func() error { return m.Create(ctx, boxBindingIn(boxes, toEngine)) },
		func() { _ = admin.Delete(ctx, boxBindingIn(boxes, toEngine)) })

	t.Run("grants the box service crewlet-box-runner in a boxes namespace", func(t *testing.T) {
		expect(t, m.Create(ctx, boxBindingIn(boxes)), "")
	})
	for name, c := range map[string]struct {
		namespace string
		mutate    func(*rbacv1.RoleBinding)
		want      string
	}{
		"in a workload namespace":   {workload, func(*rbacv1.RoleBinding) {}, bindingRules},
		"in no company's namespace": {other, func(*rbacv1.RoleBinding) {}, bindingRules},
		"of another ClusterRole": {boxes, func(b *rbacv1.RoleBinding) {
			b.Name, b.RoleRef.Name = "admin-grant", "admin"
		}, "forbidden"},
		"to two subjects": {boxes, func(b *rbacv1.RoleBinding) {
			b.Name = "two"
			b.Subjects = append(b.Subjects, b.Subjects[0])
		}, bindingRules},
		"to a company's engine ServiceAccount": {boxes, toEngine, subjectRule},
		"to a ServiceAccount of the service's name in another namespace": {boxes, func(b *rbacv1.RoleBinding) {
			b.Name = "elsewhere"
			b.Subjects[0].Namespace = workload
		}, subjectRule},
		"to another ServiceAccount of the service's namespace": {boxes, func(b *rbacv1.RoleBinding) {
			b.Name = "neighbour"
			b.Subjects[0].Name = defaultSA
		}, subjectRule},
		"to a group": {boxes, func(b *rbacv1.RoleBinding) {
			b.Name = "group"
			b.Subjects = []rbacv1.Subject{{Kind: rbacv1.GroupKind, APIGroup: rbacv1.GroupName, Name: "system:authenticated"}}
		}, bindingRules},
	} {
		t.Run("refuses a binding "+name, func(t *testing.T) {
			expect(t, m.Create(ctx, boxBindingIn(c.namespace, c.mutate)), c.want)
		})
	}
}

// TestAManagerInstalledElsewhereIsHeldToItsBoxService holds the policy on the
// manager's grant to the manager's ServiceAccount by its name, in whatever
// namespace it runs, as manager-writes matches it: a manager installed under
// another namespace, given the box service rights, binds crewlet-box-runner
// to the service's ServiceAccount alone too.
//
// Mutation: match the manager by its user name in the release's namespace,
// and the manager installed elsewhere binds the role to a company's engine.
func TestAManagerInstalledElsewhereIsHeldToItsBoxService(t *testing.T) {
	const elsewhere = "operator-elsewhere"
	manager := strings.TrimPrefix(managerUser, "system:serviceaccount:"+releaseNamespace+":")
	grant := &rbacv1.ClusterRoleBinding{
		Name:     "box-service-" + elsewhere,
		RoleRef:  rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: clusterRoleKind, Name: release + "-box-service"},
		Subjects: []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: manager, Namespace: elsewhere}},
	}
	if err := admin.Create(ctx, grant); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Delete(ctx, grant) })
	m := as(t, "system:serviceaccount:"+elsewhere+":"+manager)
	boxes := namespace(t, "bx-elsewhere-box", companyNamespaceLabels("boxes")).Name
	toEngine := func(b *rbacv1.RoleBinding) {
		b.Name = "engine-grant"
		b.Subjects = []rbacv1.Subject{
			{Kind: rbacv1.ServiceAccountKind, Name: tenantName + "-engine", Namespace: "bx-elsewhere"},
		}
	}
	awaitPolicy(t,
		func() error { return m.Create(ctx, boxBindingIn(boxes, toEngine)) },
		func() { _ = admin.Delete(ctx, boxBindingIn(boxes, toEngine)) })
	expect(t, m.Create(ctx, boxBindingIn(boxes, toEngine)), subjectRule)
	expect(t, m.Create(ctx, boxBindingIn(boxes)), "")
}

// TestTheManagerWithoutItsGroupIsHeldToItsBoxService holds the policy on the
// manager's user name alone: RBAC grants a ServiceAccount's rights by that
// name, so a request as the manager without the system:serviceaccounts group
// binds crewlet-box-runner to the service's ServiceAccount alone too.
//
// Mutation: require the system:serviceaccounts group, and the request
// without it binds the role to a company's engine.
func TestTheManagerWithoutItsGroupIsHeldToItsBoxService(t *testing.T) {
	m := impersonate(t, managerUser, "system:authenticated")
	boxes := namespace(t, "bx-ungrouped-box", companyNamespaceLabels("boxes")).Name
	toEngine := func(b *rbacv1.RoleBinding) {
		b.Name = "engine-grant"
		b.Subjects = []rbacv1.Subject{
			{Kind: rbacv1.ServiceAccountKind, Name: tenantName + "-engine", Namespace: "bx-ungrouped"},
		}
	}
	awaitPolicy(t,
		func() error { return m.Create(ctx, boxBindingIn(boxes, toEngine)) },
		func() { _ = admin.Delete(ctx, boxBindingIn(boxes, toEngine)) })
	expect(t, m.Create(ctx, boxBindingIn(boxes, toEngine)), subjectRule)
	expect(t, m.Create(ctx, boxBindingIn(boxes)), "")
}

// TestTheBoxServicePolicyAloneRefusesEveryOtherSubject holds the policy on
// the manager's grant, apart from manager-writes, to the service's
// ServiceAccount as the grant's only subject: a copy of it that applies to a
// user manager-writes does not match refuses a group, a user and another
// ServiceAccount itself.
//
// Mutation: pass every subject that is not a ServiceAccount, as
// manager-writes refuses those, and the copy binds the role to a group.
func TestTheBoxServicePolicyAloneRefusesEveryOtherSubject(t *testing.T) {
	const probeUser = "box-service-binding-probe"
	installed := &admissionregistrationv1.ValidatingAdmissionPolicy{}
	if err := admin.Get(ctx, client.ObjectKey{Name: release + "-box-service-binding"}, installed); err != nil {
		t.Fatal(err)
	}
	probe := &admissionregistrationv1.ValidatingAdmissionPolicy{Name: probeUser, Spec: *installed.Spec.DeepCopy()}
	probe.Spec.MatchConditions = []admissionregistrationv1.MatchCondition{
		{Name: "probe", Expression: "request.userInfo.username == '" + probeUser + "'"},
	}
	bound := &admissionregistrationv1.ValidatingAdmissionPolicyBinding{Name: probeUser,
		Spec: admissionregistrationv1.ValidatingAdmissionPolicyBindingSpec{PolicyName: probeUser,
			ValidationActions: []admissionregistrationv1.ValidationAction{admissionregistrationv1.Deny}}}
	grant := &rbacv1.ClusterRoleBinding{
		Name:     probeUser,
		RoleRef:  rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: clusterRoleKind, Name: release + "-box-service"},
		Subjects: []rbacv1.Subject{{Kind: rbacv1.UserKind, APIGroup: rbacv1.GroupName, Name: probeUser}},
	}
	for _, obj := range []client.Object{probe, bound, grant} {
		if err := admin.Create(ctx, obj); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = admin.Delete(ctx, obj) })
	}
	p := as(t, probeUser)
	boxes := namespace(t, "bx-probe-box", nil).Name
	toGroup := func(b *rbacv1.RoleBinding) {
		b.Name = "group"
		b.Subjects = []rbacv1.Subject{{Kind: rbacv1.GroupKind, APIGroup: rbacv1.GroupName, Name: everyone}}
	}
	awaitPolicy(t,
		func() error { return p.Create(ctx, boxBindingIn(boxes, toGroup)) },
		func() { _ = admin.Delete(ctx, boxBindingIn(boxes, toGroup)) })
	for name, mutate := range map[string]func(*rbacv1.RoleBinding){
		"a group": toGroup,
		"a user": func(b *rbacv1.RoleBinding) {
			b.Name = "user"
			b.Subjects = []rbacv1.Subject{{Kind: rbacv1.UserKind, APIGroup: rbacv1.GroupName, Name: "someone"}}
		},
		"another ServiceAccount": func(b *rbacv1.RoleBinding) {
			b.Name = "neighbour"
			b.Subjects[0].Name = defaultSA
		},
		"the service's ServiceAccount beside a group": func(b *rbacv1.RoleBinding) {
			b.Name = "beside"
			b.Subjects = append(b.Subjects, rbacv1.Subject{Kind: rbacv1.GroupKind, APIGroup: rbacv1.GroupName,
				Name: everyone})
		},
	} {
		t.Run("refuses a binding to "+name, func(t *testing.T) {
			expect(t, p.Create(ctx, boxBindingIn(boxes, mutate)), subjectRule)
		})
	}
	t.Run("grants the service's ServiceAccount", func(t *testing.T) {
		expect(t, p.Create(ctx, boxBindingIn(boxes)), "")
	})
}

// TestBoxServiceRightsAreOptIn renders the chart with its defaults: without
// sandboxd.enabled it installs no box service, no crewlet-box-runner and no
// right of the manager's to grant one.
func TestBoxServiceRightsAreOptIn(t *testing.T) {
	cmd := exec.CommandContext(ctx, helmBinary(), "template", release, filepath.Join("..", "..", "dist", "chart"),
		"--namespace", releaseNamespace)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm template: %v\n%s", err, stderr.String())
	}
	for _, name := range []string{release + "-box-service", "name: " + boxRunner, "name: " + boxService} {
		if strings.Contains(stdout.String(), name) {
			t.Errorf("the chart's defaults render %s", name)
		}
	}
}

// changesOwnOnly is the refusal of a change to an object the operator did
// not make.
const changesOwnOnly = "the operator changes or deletes only objects labelled " +
	managedByKey + "=crewlet-operator"

// managedByKey is the label naming who manages an object.
const managedByKey = "app.kubernetes.io/managed-by"

// TestManagerRemovesABoxServicesBoxesFromABoxesNamespaceAlone holds the
// manager, beside its own objects, to deleting only a box service's pods and
// Secrets (managed-by crewlet-sandboxd) in a boxes namespace it created for a
// company, which it removes once the class no longer names the service.
func TestManagerRemovesABoxServicesBoxesFromABoxesNamespaceAlone(t *testing.T) {
	m := as(t, managerUser)
	boxes := namespace(t, "rm-"+tenantName+"-box", companyNamespaceLabels("boxes")).Name
	workload := namespace(t, "rm-"+tenantName, companyNamespaceLabels("workload")).Name
	other := namespace(t, "rm-not-a-company", nil).Name
	byService := map[string]string{managedByKey: boxService}
	secret := func(ns, name string, labels map[string]string) *corev1.Secret {
		t.Helper()
		s := &corev1.Secret{Namespace: ns, Name: name, Labels: labels}
		if err := admin.Create(ctx, s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	pod := func(ns, name string, labels map[string]string) *corev1.Pod {
		t.Helper()
		p := &corev1.Pod{Namespace: ns, Name: name, Labels: labels, Spec: corev1.PodSpec{
			SecurityContext: &corev1.PodSecurityContext{RunAsNonRoot: new(true),
				SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault}},
			Containers: []corev1.Container{{Name: "box", Image: "registry.example.com/box:v1",
				SecurityContext: &corev1.SecurityContext{AllowPrivilegeEscalation: new(false),
					Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}}},
		}}
		if err := admin.Create(ctx, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	probe := secret(other, "probe", byService)
	awaitPolicy(t, func() error { return m.Delete(ctx, probe) }, func() { probe = secret(other, "probe", byService) })

	t.Run("deletes the service's pod and Secret in a boxes namespace", func(t *testing.T) {
		expect(t, m.Delete(ctx, pod(boxes, "box-1", byService)), "")
		expect(t, m.Delete(ctx, secret(boxes, "box-1-env", byService)), "")
	})
	for name, obj := range map[string]client.Object{
		"the service's Secret in a workload namespace":   secret(workload, "box-2-env", byService),
		"the service's pod in a workload namespace":      pod(workload, "box-2", byService),
		"the service's Secret in no company's namespace": secret(other, "box-3-env", byService),
		"another's Secret in a boxes namespace": secret(boxes, "kept-by-another",
			map[string]string{managedByKey: "another-controller"}),
		"an unlabelled pod in a boxes namespace": pod(boxes, "unlabelled", nil),
	} {
		t.Run("refuses to delete "+name, func(t *testing.T) {
			expect(t, m.Delete(ctx, obj), changesOwnOnly)
		})
	}
}

// nameLabel names the application an object is of.
const nameLabel = "app.kubernetes.io/name"

// sandboxdObjects are the policy, the Role and the Deployment of the box
// service in data, a source of manifests.
type sandboxdObjects struct {
	policy     *networkingv1.NetworkPolicy
	role       *rbacv1.Role
	deployment *appsv1.Deployment
	// binding is the admission policy holding the manager's grant to the
	// service's ServiceAccount.
	binding *admissionregistrationv1.ValidatingAdmissionPolicy
}

func sandboxdObjectsOf(t *testing.T, source string, data []byte, into *sandboxdObjects) {
	t.Helper()
	eachDocument(t, source, data, func(kind string, raw []byte) {
		var out any
		switch kind {
		case "NetworkPolicy":
			into.policy = &networkingv1.NetworkPolicy{}
			out = into.policy
		case "Role":
			into.role = &rbacv1.Role{}
			out = into.role
		case "Deployment":
			into.deployment = &appsv1.Deployment{}
			out = into.deployment
		case policyKind:
			into.binding = &admissionregistrationv1.ValidatingAdmissionPolicy{}
			out = into.binding
		default:
			return
		}
		if err := yaml.Unmarshal(raw, out); err != nil {
			t.Fatalf("%s: %v", source, err)
		}
	})
}

// TestConfigSandboxdInstallsWhatTheChartDoes holds config/sandboxd to the
// chart's crewlet-sandboxd: the same policy admitting the companies' engines
// alone, the same rights in its namespace, the same flags, the certificate
// and its key alone mounted, and the same hold on the manager's grant to the
// service's ServiceAccount, matching the manager the same way.
//
// Mutation: drop config/sandboxd's NetworkPolicy, and the service takes
// connections from any pod of the cluster.
func TestConfigSandboxdInstallsWhatTheChartDoes(t *testing.T) {
	cmd := exec.CommandContext(ctx, helmBinary(), "template", release, filepath.Join("..", "..", "dist", "chart"),
		"--namespace", releaseNamespace, "--set", "sandboxd.enabled=true",
		"--show-only", "templates/sandboxd/service.yaml", "--show-only", "templates/sandboxd/rbac.yaml")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm template: %v\n%s", err, stderr.String())
	}
	var chart, config sandboxdObjects
	sandboxdObjectsOf(t, "the chart", stdout.Bytes(), &chart)
	var kustomization struct {
		Resources []string `json:"resources"`
	}
	readYAML(t, filepath.Join("sandboxd", "kustomization.yaml"), &kustomization)
	for _, file := range kustomization.Resources {
		path := filepath.Join("sandboxd", file)
		sandboxdObjectsOf(t, path, readConfig(t, path), &config)
	}
	if chart.policy == nil || chart.role == nil || chart.deployment == nil {
		t.Fatalf("the chart renders no policy, Role or Deployment of the service: %+v", chart)
	}
	if config.policy == nil {
		t.Fatal("config/sandboxd installs no NetworkPolicy: any pod of the cluster reaches the service")
	}
	if !reflect.DeepEqual(config.policy.Spec.Ingress, chart.policy.Spec.Ingress) ||
		!reflect.DeepEqual(config.policy.Spec.PolicyTypes, chart.policy.Spec.PolicyTypes) ||
		config.policy.Spec.PodSelector.MatchLabels[nameLabel] != chart.policy.Spec.PodSelector.MatchLabels[nameLabel] {
		t.Errorf("config/sandboxd's policy is %+v, the chart's %+v", config.policy.Spec, chart.policy.Spec)
	}
	if chart.binding == nil || config.binding == nil ||
		!reflect.DeepEqual(config.binding.Spec.Validations, chart.binding.Spec.Validations) ||
		!reflect.DeepEqual(config.binding.Spec.MatchConstraints, chart.binding.Spec.MatchConstraints) ||
		!reflect.DeepEqual(config.binding.Spec.MatchConditions, chart.binding.Spec.MatchConditions) {
		t.Errorf("config/sandboxd holds the manager's grant by %+v, the chart by %+v", config.binding, chart.binding)
	}
	if config.role == nil || !reflect.DeepEqual(config.role.Rules, chart.role.Rules) {
		t.Errorf("config/sandboxd's Role grants %+v, the chart's %+v", config.role, chart.role.Rules)
	}
	flags := func(d *appsv1.Deployment) []string {
		out := make([]string, 0, len(d.Spec.Template.Spec.Containers[0].Args))
		for _, arg := range d.Spec.Template.Spec.Containers[0].Args {
			name, _, _ := strings.Cut(arg, "=")
			out = append(out, name)
		}
		slices.Sort(out)
		return out
	}
	if config.deployment == nil || !slices.Equal(flags(config.deployment), flags(chart.deployment)) {
		t.Errorf("config/sandboxd's service runs with %v, the chart's with %v",
			flags(config.deployment), flags(chart.deployment))
	}
	volumes := func(d *appsv1.Deployment) []corev1.Volume { return d.Spec.Template.Spec.Volumes }
	if !reflect.DeepEqual(volumes(config.deployment), volumes(chart.deployment)) {
		t.Errorf("config/sandboxd mounts %+v, the chart %+v", volumes(config.deployment), volumes(chart.deployment))
	}
}
