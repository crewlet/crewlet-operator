package chart_test

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/yaml"
)

// configDir is the kustomize tree the chart is generated from.
var configDir = filepath.Join("..", "..", "config")

// readConfig reads a file of config/, every read confined to it.
func readConfig(t *testing.T, path string) []byte {
	t.Helper()
	root, err := os.OpenRoot(configDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	data, err := root.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// readYAML decodes the one document of a file into out.
func readYAML(t *testing.T, path string, out any) {
	t.Helper()
	data := readConfig(t, path)
	if err := yaml.Unmarshal(data, out); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

// readDocuments hands decode every document of a file with its kind.
func readDocuments(t *testing.T, path string, decode func(kind string, raw []byte)) {
	t.Helper()
	eachDocument(t, path, readConfig(t, path), decode)
}

// eachDocument hands decode every document of data, read from source, with
// its kind.
func eachDocument(t *testing.T, source string, data []byte, decode func(kind string, raw []byte)) {
	t.Helper()
	reader := utilyaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(data)))
	for {
		doc, err := reader.Read()
		if errors.Is(err, io.EOF) {
			return
		}
		if err != nil {
			t.Fatalf("%s: %v", source, err)
		}
		var meta struct {
			Kind string `json:"kind"`
		}
		if err := yaml.Unmarshal(doc, &meta); err != nil {
			t.Fatalf("%s: %v", source, err)
		}
		if meta.Kind != "" {
			decode(meta.Kind, doc)
		}
	}
}

// TestConfigSandboxdNamesTheKustomizeManager holds config/sandboxd, which
// sits outside config/default, to the manager config/default installs: its
// role binding grants that ServiceAccount, and its policy on the manager's
// grant matches the ServiceAccount by its name alone, never its namespace,
// so the policy still applies where an overlay installs the manager under
// another one.
func TestConfigSandboxdNamesTheKustomizeManager(t *testing.T) {
	var defaults struct {
		Namespace  string `json:"namespace"`
		NamePrefix string `json:"namePrefix"`
	}
	readYAML(t, filepath.Join("default", "kustomization.yaml"), &defaults)
	var sa corev1.ServiceAccount
	readYAML(t, filepath.Join("rbac", "service_account.yaml"), &sa)
	account := defaults.NamePrefix + sa.Name

	var conditions []admissionregistrationv1.MatchCondition
	readDocuments(t, filepath.Join("sandboxd", "manager_policy.yaml"), func(kind string, raw []byte) {
		if kind != "ValidatingAdmissionPolicy" {
			return
		}
		var policy admissionregistrationv1.ValidatingAdmissionPolicy
		if err := yaml.Unmarshal(raw, &policy); err != nil {
			t.Fatal(err)
		}
		conditions = append(conditions, policy.Spec.MatchConditions...)
	})
	if len(conditions) != 1 || !strings.Contains(conditions[0].Expression, "endsWith(':"+account+"')") ||
		strings.Contains(conditions[0].Expression, defaults.Namespace) {
		t.Errorf("config/sandboxd's policy matches %q, want the ServiceAccount %s by its name in any namespace",
			conditions, account)
	}

	var subjects []rbacv1.Subject
	readDocuments(t, filepath.Join("sandboxd", "manager_role.yaml"), func(kind string, raw []byte) {
		if kind != "ClusterRoleBinding" {
			return
		}
		var binding rbacv1.ClusterRoleBinding
		if err := yaml.Unmarshal(raw, &binding); err != nil {
			t.Fatal(err)
		}
		subjects = append(subjects, binding.Subjects...)
	})
	want := rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: account, Namespace: defaults.Namespace}
	if len(subjects) != 1 || subjects[0] != want {
		t.Errorf("config/sandboxd's role binding names %v, want only %v", subjects, want)
	}
}

// TestCompanyNamespacesNameTheKustomizeManager holds config/company-namespaces,
// which sits outside config/default and so is not renamed by it, to the
// manager config/default installs: the labels policy exempts that exact user,
// and the role binding grants that ServiceAccount. An overlay that changes
// config/default's namespace, namePrefix or the ServiceAccount's name has to
// change both, as the install guide says; this test fails until it does here.
func TestCompanyNamespacesNameTheKustomizeManager(t *testing.T) {
	var defaults struct {
		Namespace  string `json:"namespace"`
		NamePrefix string `json:"namePrefix"`
	}
	readYAML(t, filepath.Join("default", "kustomization.yaml"), &defaults)
	var sa corev1.ServiceAccount
	readYAML(t, filepath.Join("rbac", "service_account.yaml"), &sa)
	if defaults.Namespace == "" || sa.Name == "" {
		t.Fatalf("config/default names namespace %q and the ServiceAccount %q", defaults.Namespace, sa.Name)
	}
	account := defaults.NamePrefix + sa.Name
	user := "system:serviceaccount:" + defaults.Namespace + ":" + account

	var exempts []string
	readDocuments(t, filepath.Join("company-namespaces", "labels_policy.yaml"), func(kind string, raw []byte) {
		if kind != "ValidatingAdmissionPolicy" {
			return
		}
		var policy admissionregistrationv1.ValidatingAdmissionPolicy
		if err := yaml.Unmarshal(raw, &policy); err != nil {
			t.Fatal(err)
		}
		for _, c := range policy.Spec.MatchConditions {
			if c.Name == "not-the-manager" {
				exempts = append(exempts, c.Expression)
			}
		}
	})
	if len(exempts) != 1 || !strings.Contains(exempts[0], "'"+user+"'") {
		t.Errorf("the labels policy's not-the-manager condition is %q, want it to exempt exactly %s", exempts, user)
	}

	var subjects []rbacv1.Subject
	readDocuments(t, filepath.Join("company-namespaces", "role.yaml"), func(kind string, raw []byte) {
		if kind != "ClusterRoleBinding" {
			return
		}
		var binding rbacv1.ClusterRoleBinding
		if err := yaml.Unmarshal(raw, &binding); err != nil {
			t.Fatal(err)
		}
		subjects = append(subjects, binding.Subjects...)
	})
	want := rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: account, Namespace: defaults.Namespace}
	if len(subjects) != 1 || subjects[0] != want {
		t.Errorf("the company namespaces' role binding names %v, want only %v", subjects, want)
	}
}
