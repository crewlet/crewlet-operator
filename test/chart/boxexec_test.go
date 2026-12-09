package chart_test

import (
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/kubernetes"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
)

// ruleExec is what the box pods policy says of an exec it refuses the
// engine.
const ruleExec = "a company's engine execs into its box pods alone"

// noHost is how the API server answers an exec admission let by into a pod no
// node runs: it looks for the pod's node only after admission, and envtest
// runs no node.
const noHost = "does not have a host assigned"

// execAs asks the API server to run a command in pod's box container as user,
// or as the cluster's administrator where user is "", the way the engine's
// SPDY fallback does (a POST of pods/exec), and returns its answer.
func execAs(t *testing.T, user, ns, pod string) error {
	t.Helper()
	config := rest.CopyConfig(cfg)
	if user != "" {
		config = impersonating(user)
	}
	clients, err := kubernetes.NewForConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	return clients.CoreV1().RESTClient().Post().Namespace(ns).Resource("pods").Name(pod).SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{Container: "box", Command: []string{"true"}, Stdout: true},
			clientgoscheme.ParameterCodec).
		Do(ctx).Error()
}

// expectExecAdmitted checks that RBAC and admission let an exec by: the one
// answer left is the API server's search for the pod's node.
func expectExecAdmitted(t *testing.T, err error) {
	t.Helper()
	if !apierrors.IsBadRequest(err) || !strings.Contains(err.Error(), noHost) {
		t.Fatalf("the exec was not let by to the pod's node: %v", err)
	}
}

// awaitExecRule retries the engine's exec into pod until the box pods policy
// refuses it: the API server learns of the namespace's shape, the policy's
// parameters, in the background, and lets every exec by until it has them.
func awaitExecRule(t *testing.T, user, ns, pod string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		err := execAs(t, user, ns, pod)
		if err != nil && strings.Contains(err.Error(), ruleExec) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the box pods policy never refused the exec with %q; last answer: %v", ruleExec, err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// TestTheEngineExecsIntoItsBoxesAlone holds the engine's exec, which RBAC
// grants into every pod of the namespace, to the box pods: an exec reaches
// admission as a CONNECT that names the pod and carries none of it, so the
// box pods policy judges it by the box's name, and holds every pod that
// takes such a name to the box shape. Anyone else's exec is not the
// policy's.
//
// Mutation: drop the policy's exec rule, and the engine runs a command in
// its own data pod; drop the box's name from what makes a pod a box pod, and
// a pod that is no box takes a name the engine may exec into.
func TestTheEngineExecsIntoItsBoxesAlone(t *testing.T) {
	ns := namespace(t, "bc-"+tenantName, nil).Name
	runtimeClass(t, "bc-gvisor")
	class := boxClass("bc-gvisor")
	boxShapeIn(t, as(t, managerUser), ns, class)
	engine := bindBoxEngine(t, ns)
	box := awaitDisk(t, engine, enginePod(ns, boxName, class))
	data := enginePod(ns, "acme-data-0", class, func(p *corev1.Pod) {
		p.Labels = nil
		p.Spec.Volumes[0].Secret.SecretName = keyringSecret
	})
	if err := admin.Create(ctx, data); err != nil {
		t.Fatal(err)
	}

	awaitExecRule(t, engineUser(ns), ns, data.Name)
	t.Run("refuses the engine an exec into its data pod", func(t *testing.T) {
		expect(t, execAs(t, engineUser(ns), ns, data.Name), ruleExec)
	})
	t.Run("lets the engine exec into its box pod", func(t *testing.T) {
		expectExecAdmitted(t, execAs(t, engineUser(ns), ns, box.Name))
	})
	t.Run("lets the cluster's administrator exec into a pod that is no box", func(t *testing.T) {
		expectExecAdmitted(t, execAs(t, "", ns, data.Name))
	})
	t.Run("lets another ServiceAccount granted exec into a pod that is no box", func(t *testing.T) {
		const ops = "acme-ops"
		role := &rbacv1.Role{Namespace: ns, Name: ops, Rules: []rbacv1.PolicyRule{{
			APIGroups: []string{""}, Resources: []string{"pods/exec"}, Verbs: []string{verbCreate},
		}}}
		binding := &rbacv1.RoleBinding{
			Namespace: ns, Name: ops,
			RoleRef:  rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: ops},
			Subjects: []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: ops, Namespace: ns}},
		}
		if err := admin.Create(ctx, role); err != nil {
			t.Fatal(err)
		}
		if err := admin.Create(ctx, binding); err != nil {
			t.Fatal(err)
		}
		user := "system:serviceaccount:" + ns + ":" + ops
		awaitGrant(t, func() error {
			err := execAs(t, user, ns, data.Name)
			if apierrors.IsBadRequest(err) {
				return nil
			}
			return err
		})
		expectExecAdmitted(t, execAs(t, user, ns, data.Name))
	})
	t.Run("refuses a pod that is no box a box's name, whoever creates it", func(t *testing.T) {
		expect(t, admin.Create(ctx, enginePod(ns, otherBoxName, class, func(p *corev1.Pod) { p.Labels = nil })),
			ruleBoxLabels)
	})
}
