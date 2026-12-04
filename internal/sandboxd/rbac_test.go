package sandboxd

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/yaml"

	"github.com/crewlet/crewlet-operator/internal/boxproto"
	"github.com/crewlet/crewlet-operator/test/envtestbin"
)

// The namespaces of the RBAC test: the service's, a company's workload and
// boxes namespaces, and another of the cluster's.
const (
	serviceNS  = "crewlet-sandboxd"
	workloadNS = "co-nimbus"
	boxesNS    = "co-nimbus-box"
	otherNS    = "default"
)

// The verbs and resources the access reviews ask about.
const (
	verbCreate    = "create"
	verbDelete    = "delete"
	verbPatch     = "patch"
	verbGet       = "get"
	verbList      = "list"
	verbUpdate    = "update"
	resPods       = "pods"
	resSecrets    = "secrets"
	resConfigmaps = "configmaps"
	resNamespaces = "namespaces"
)

// serviceUser is the service's identity as the API server knows it.
var serviceUser = "system:serviceaccount:" + serviceNS + ":crewlet-sandboxd"

// startAPIServer starts a kube-apiserver for one test.
func startAPIServer(t *testing.T) *rest.Config {
	t.Helper()
	env := &envtest.Environment{}
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		dir, err := envtestbin.Dir(filepath.Join("..", "..", "bin", "k8s"))
		if err != nil || dir == "" {
			t.Fatalf("no envtest binaries: run make setup-envtest (%v)", err)
		}
		env.BinaryAssetsDirectory = dir
	}
	cfg, err := env.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = env.Stop() })
	return cfg
}

// applyRBAC creates the roles, bindings and account config/sandboxd states,
// in the service's namespace.
func applyRBAC(t *testing.T, ctx context.Context, admin kubernetes.Interface) {
	t.Helper()
	for _, file := range []string{"service_account.yaml", "role.yaml", "box_runner_role.yaml"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "config", "sandboxd", file)) //nolint:gosec // the repository's own manifests
		if err != nil {
			t.Fatal(err)
		}
		docs := utilyaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(data)))
		for {
			doc, err := docs.Read()
			if err != nil {
				break
			}
			var meta metav1.TypeMeta
			if err := yaml.Unmarshal(doc, &meta); err != nil {
				t.Fatal(err)
			}
			if meta.Kind == "" {
				continue
			}
			switch meta.Kind {
			case "ServiceAccount":
				var o corev1.ServiceAccount
				unmarshal(t, doc, &o)
				_, err = admin.CoreV1().ServiceAccounts(serviceNS).Create(ctx, &o, metav1.CreateOptions{})
			case "Role":
				var o rbacv1.Role
				unmarshal(t, doc, &o)
				_, err = admin.RbacV1().Roles(serviceNS).Create(ctx, &o, metav1.CreateOptions{})
			case "RoleBinding":
				var o rbacv1.RoleBinding
				unmarshal(t, doc, &o)
				for i := range o.Subjects {
					o.Subjects[i].Namespace = serviceNS
				}
				_, err = admin.RbacV1().RoleBindings(serviceNS).Create(ctx, &o, metav1.CreateOptions{})
			case "ClusterRole":
				var o rbacv1.ClusterRole
				unmarshal(t, doc, &o)
				_, err = admin.RbacV1().ClusterRoles().Create(ctx, &o, metav1.CreateOptions{})
			default:
				t.Fatalf("%s holds a %s the test does not apply", file, meta.Kind)
			}
			if err != nil {
				t.Fatalf("%s: %v", file, err)
			}
		}
	}
}

func unmarshal(t *testing.T, doc []byte, into any) {
	t.Helper()
	if err := yaml.Unmarshal(doc, into); err != nil {
		t.Fatal(err)
	}
}

// TestTheServiceMakesBoxesOnlyInABoxesNamespace holds the service's rights,
// as config/sandboxd states them and bound in one company's boxes namespace
// as the operator binds them, to that namespace alone: it may make a box
// there, its environment's Secret, and exec into it, and a box it makes is
// admitted under the restricted Pod Security level; it may make no pod and
// read no Secret in the company's workload namespace, its own or any other,
// and list no pod across the cluster; in its own namespace it reads the
// accounts and keeps the reports.
//
// Mutation: grant crewlet-box-runner in a ClusterRoleBinding, and the service
// makes a pod in the workload namespace.
func TestTheServiceMakesBoxesOnlyInABoxesNamespace(t *testing.T) {
	ctx := context.Background()
	cfg := startAPIServer(t)
	admin := kubernetes.NewForConfigOrDie(cfg)
	for _, ns := range []string{serviceNS, workloadNS, boxesNS} {
		labels := map[string]string{}
		if ns == boxesNS {
			labels["pod-security.kubernetes.io/enforce"] = "restricted"
			labels["pod-security.kubernetes.io/enforce-version"] = "latest"
		}
		if _, err := admin.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{Name: ns, Labels: labels},
			metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	applyRBAC(t, ctx, admin)
	if _, err := admin.RbacV1().RoleBindings(boxesNS).Create(ctx, &rbacv1.RoleBinding{
		Name:     "crewlet-box-service",
		RoleRef:  rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "crewlet-box-runner"},
		Subjects: []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: "crewlet-sandboxd", Namespace: serviceNS}},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	review := func(namespace, resource, subresource, verb string) bool {
		t.Helper()
		review, err := admin.AuthorizationV1().SubjectAccessReviews().Create(ctx, &authorizationv1.SubjectAccessReview{
			Spec: authorizationv1.SubjectAccessReviewSpec{
				User:   serviceUser,
				Groups: []string{"system:serviceaccounts", "system:serviceaccounts:" + serviceNS, "system:authenticated"},
				ResourceAttributes: &authorizationv1.ResourceAttributes{
					Namespace: namespace, Resource: resource, Subresource: subresource, Verb: verb,
				},
			},
		}, metav1.CreateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return review.Status.Allowed
	}
	// The API server's authorizer reads role bindings from a cache of its
	// own, which takes a moment to see the one just made.
	deadline := time.Now().Add(30 * time.Second)
	for !review(boxesNS, resPods, "", verbCreate) {
		if time.Now().After(deadline) {
			t.Fatal("the role binding never granted the service its boxes namespace")
		}
		time.Sleep(100 * time.Millisecond)
	}
	for _, c := range []struct {
		namespace, resource, subresource, verb string
		allowed                                bool
	}{
		{boxesNS, resPods, "", verbCreate, true},
		{boxesNS, resPods, "exec", verbCreate, true},
		{boxesNS, resPods, "", verbDelete, true},
		{boxesNS, resPods, "", verbPatch, true},
		{boxesNS, resSecrets, "", verbCreate, true},
		{boxesNS, resSecrets, "", verbGet, false},
		{workloadNS, resPods, "", verbCreate, false},
		{workloadNS, resPods, "exec", verbCreate, false},
		{workloadNS, resSecrets, "", verbGet, false},
		{workloadNS, resSecrets, "", verbList, false},
		{serviceNS, resPods, "", verbCreate, false},
		{serviceNS, resSecrets, "", verbList, true},
		{serviceNS, resSecrets, "", verbCreate, false},
		{serviceNS, resConfigmaps, "", verbUpdate, true},
		{serviceNS, resConfigmaps, "", verbDelete, true},
		{otherNS, resConfigmaps, "", verbDelete, false},
		{otherNS, resPods, "", verbCreate, false},
		{otherNS, resSecrets, "", verbGet, false},
		{"", resPods, "", verbList, false},
		{"", resNamespaces, "", verbList, false},
	} {
		if allowed := review(c.namespace, c.resource, c.subresource, c.verb); allowed != c.allowed {
			t.Errorf("the service may %s %s/%s in %q: %v, want %v", c.verb, c.resource, c.subresource, c.namespace,
				allowed, c.allowed)
		}
	}
	impersonated := rest.CopyConfig(cfg)
	impersonated.Impersonate = rest.ImpersonationConfig{
		UserName: serviceUser, Groups: []string{"system:serviceaccounts", "system:serviceaccounts:" + serviceNS},
	}
	service := kubernetes.NewForConfigOrDie(impersonated)
	account := testAccount("nimbus", 2)
	account.Settings.BoxesNamespace = boxesNS
	req := &boxproto.CreateBox{Owner: ownerA, Turn: "t", LeaseSeconds: 60, PausedLeaseSeconds: 60}
	pod := boxPod(account, "box-admitted", req, "registry.example.com/crewlet-sandboxd:v1")
	if _, err := service.CoreV1().Pods(boxesNS).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Errorf("the service could not make a box in the boxes namespace, under the restricted level: %v", err)
	}
	secret, err := envSecret(boxesNS, "box-admitted", map[string]string{"KEY": "value"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.CoreV1().Secrets(boxesNS).Create(ctx, secret, metav1.CreateOptions{}); err != nil {
		t.Errorf("the service could not make a box's environment: %v", err)
	}
	// The level is enforced here, so the box above passed it: a pod without
	// the restricted settings is refused.
	plain := &corev1.Pod{Name: "plain", Spec: corev1.PodSpec{
		Containers: []corev1.Container{{Name: "c", Image: "registry.example.com/plain:v1"}},
	}}
	if _, err := admin.CoreV1().Pods(boxesNS).Create(ctx, plain, metav1.CreateOptions{}); !apierrors.IsForbidden(err) {
		t.Errorf("a pod outside the restricted level was admitted to the boxes namespace: %v", err)
	}
	elsewhere := pod.DeepCopy()
	elsewhere.Namespace = workloadNS
	if _, err := service.CoreV1().Pods(workloadNS).Create(ctx, elsewhere, metav1.CreateOptions{}); !apierrors.IsForbidden(err) {
		t.Errorf("the service made a pod in the workload namespace: %v", fmt.Sprint(err))
	}
}
