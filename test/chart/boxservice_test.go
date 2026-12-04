package chart_test

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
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
