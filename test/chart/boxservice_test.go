package chart_test

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// The box service the chart installs, and the role the operator grants it.
const (
	boxRunner    = "crewlet-box-runner"
	boxService   = "crewlet-sandboxd"
	boxBinding   = "crewlet-box-service"
	bindingRules = "the operator binds only ClusterRole crewlet-box-runner"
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
// operator makes: crewlet-box-runner, to one ServiceAccount, in a boxes
// namespace it created for a company. It may bind that role without holding
// its rights, and binds no other, nowhere else.
func TestManagerGrantsABoxServiceItsBoxesNamespaceAlone(t *testing.T) {
	m := as(t, managerUser)
	boxes := namespace(t, "bx-"+tenantName+"-box", companyNamespaceLabels("boxes")).Name
	workload := namespace(t, "bx-"+tenantName, companyNamespaceLabels("workload")).Name
	other := namespace(t, "bx-not-a-company", nil).Name
	awaitPolicy(t,
		func() error { return m.Create(ctx, boxBindingIn(other)) },
		func() { _ = admin.Delete(ctx, boxBindingIn(other)) })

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
			b.Subjects = append(b.Subjects, rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: "x", Namespace: "x"})
		}, bindingRules},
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
const changesOwnOnly = "the operator changes or deletes only objects labelled app.kubernetes.io/managed-by=crewlet-operator"

// TestManagerRemovesABoxServicesBoxesFromABoxesNamespaceAlone holds the
// manager, beside its own objects, to deleting only a box service's pods and
// Secrets (managed-by crewlet-sandboxd) in a boxes namespace it created for a
// company, which it removes once the class no longer names the service.
func TestManagerRemovesABoxServicesBoxesFromABoxesNamespaceAlone(t *testing.T) {
	m := as(t, managerUser)
	boxes := namespace(t, "rm-"+tenantName+"-box", companyNamespaceLabels("boxes")).Name
	workload := namespace(t, "rm-"+tenantName, companyNamespaceLabels("workload")).Name
	other := namespace(t, "rm-not-a-company", nil).Name
	byService := map[string]string{"app.kubernetes.io/managed-by": boxService}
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
		"another's Secret in a boxes namespace":          secret(boxes, "platform", map[string]string{"app.kubernetes.io/managed-by": "platform"}),
		"an unlabelled pod in a boxes namespace":         pod(boxes, "unlabelled", nil),
	} {
		t.Run("refuses to delete "+name, func(t *testing.T) {
			expect(t, m.Delete(ctx, obj), changesOwnOnly)
		})
	}
}
