//go:build e2e

package e2e

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/test/utils"
)

// The box service spec's company, class and the service it runs on, which
// config/sandboxd installs.
const (
	boxesRecords   = "e2e-boxes"
	boxesClass     = "e2e-boxes"
	boxesCompany   = "orbit"
	boxesPrefix    = "bx-"
	sandboxdImage  = "example.com/crewlet-sandboxd:v0.0.1"
	sandboxdNS     = "crewlet-sandboxd"
	sandboxdName   = "crewlet-sandboxd"
	sandboxdHost   = sandboxdName + "." + sandboxdNS + ".svc"
	boxesWorkload  = boxesPrefix + boxesCompany
	boxesNamespace = boxesPrefix + boxesCompany + "-box"
)

// commandKey is a command's key in an exec or a job's request.
const commandKey = "command"

// sandboxdManifests are config/sandboxd as kubectl's kustomize renders it,
// with the service's image the suite built in place of the placeholder.
func sandboxdManifests() string {
	GinkgoHelper()
	out, err := utils.Run(exec.Command("kubectl", "kustomize", "config/sandboxd"))
	Expect(err).NotTo(HaveOccurred())
	return strings.ReplaceAll(out, "crewlet-sandboxd:latest", sandboxdImage)
}

// kubectlStdin runs kubectl with args on manifests.
func kubectlStdin(manifests string, args ...string) {
	GinkgoHelper()
	cmd := exec.Command("kubectl", args...)
	cmd.Stdin = strings.NewReader(manifests)
	_, err := utils.Run(cmd)
	Expect(err).NotTo(HaveOccurred())
}

var _ = Describe("Box service", Ordered, func() {
	SetDefaultEventuallyTimeout(3 * time.Minute)
	SetDefaultEventuallyPollingInterval(2 * time.Second)

	BeforeAll(func() {
		By("building and loading crewlet-sandboxd's image")
		_, err := utils.Run(exec.Command("make", "docker-build-sandboxd", "SANDBOXD_IMG="+sandboxdImage))
		Expect(err).NotTo(HaveOccurred())
		Expect(utils.LoadImageToKindClusterWithName(sandboxdImage)).To(Succeed())

		By("granting the manager the company namespaces' rights, and installing the service and the manager's rights")
		_, err = utils.Run(exec.Command("kubectl", "apply", "-k", "config/company-namespaces"))
		Expect(err).NotTo(HaveOccurred())
		kubectlStdin(sandboxdManifests(), "apply", "-f", "-")

		By("creating a class whose boxes run on the service, and a company of it")
		apply(restrictedNamespace(boxesRecords))
		guards := v1.NamespaceGuards{
			Quota: corev1.ResourceList{corev1.ResourcePods: resource.MustParse("8")},
			Containers: v1.ContainerLimits{
				Max: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("2Gi")},
			},
		}
		apply(&v1.EngineClass{
			Name: boxesClass,
			Spec: v1.EngineClassSpec{
				Engine: v1.EngineSettings{Image: crewletImage, ImagePullPolicy: corev1.PullNever},
				Data: v1.DataPodSettings{
					Resources: &corev1.ResourceRequirements{Requests: corev1.ResourceList{
						corev1.ResourceCPU:    resource.MustParse("50m"),
						corev1.ResourceMemory: resource.MustParse("128Mi"),
					}},
					Storage: v1.DataStorage{Size: new(resource.MustParse("16Gi"))},
				},
				Exposure: v1.ExposureSettings{Webhooks: v1.WebhookExposure{Mode: v1.WebhookExposureNone}},
				NetworkPolicy: v1.NetworkPolicySettings{
					Mode: v1.NetworkPolicyIsolated,
					// kind's pod and Service networks.
					Egress: v1.NetworkPolicyEgress{ExceptCIDRs: []string{"10.244.0.0/16", "10.96.0.0/12"}},
				},
				Namespaces: v1.CompanyNamespaces{
					Mode: v1.CompanyNamespacesPerCompany,
					PerCompany: v1.PerCompanyNamespaces{
						NamePrefix: boxesPrefix,
						Workload:   guards,
						Boxes:      v1.BoxNamespaceGuards{Quota: guards.Quota, Containers: guards.Containers},
					},
				},
				BoxService: v1.BoxServiceSettings{
					Namespace: sandboxdNS, ServiceName: sandboxdName,
					// The engine image holds sh, which is all a box needs here.
					Image: crewletImage,
					Box: v1.BoxSize{
						CPU: new(resource.MustParse("100m")), Memory: new(resource.MustParse("512Mi")),
						EphemeralStorage: new(resource.MustParse("1Gi")),
					},
					MaxBoxesPerCompany: 1,
				},
			},
		})
		apply(&v1.Company{
			Namespace: boxesRecords, Name: boxesCompany,
			Spec: v1.CompanySpec{CompanyName: "Orbit", EngineClassName: boxesClass},
		})
	})

	AfterAll(func() {
		if CurrentSpecReport().Failed() {
			dumpNamespace(sandboxdNS)
			dumpNamespace(boxesNamespace)
		}
		_ = k8sClient.Delete(ctx, &v1.Company{Namespace: boxesRecords, Name: boxesCompany})
		Eventually(func(g Gomega) {
			err := k8sClient.Get(ctx, types.NamespacedName{Namespace: boxesRecords, Name: boxesCompany}, &v1.Company{})
			g.Expect(apierrors.IsNotFound(err)).To(BeTrue())
		}).WithTimeout(engineReady).Should(Succeed())
		_ = k8sClient.Delete(ctx, &v1.EngineClass{Name: boxesClass})
		_ = k8sClient.Delete(ctx, &corev1.Namespace{Name: boxesRecords})
		cmd := exec.Command("kubectl", "delete", "--ignore-not-found", "-f", "-")
		cmd.Stdin = strings.NewReader(sandboxdManifests())
		_, _ = utils.Run(cmd)
		_, _ = utils.Run(exec.Command("kubectl", "delete", "--ignore-not-found", "-k", "config/company-namespaces"))
	})

	It("grants the service the company's boxes namespace alone, and issues the certificate it serves with", func() {
		Eventually(func(g Gomega) {
			binding := &rbacv1.RoleBinding{}
			g.Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: boxesNamespace, Name: "crewlet-box-service"}, binding)).
				To(Succeed())
			g.Expect(binding.RoleRef.Name).To(Equal("crewlet-box-runner"))
			g.Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: sandboxdNS, Name: sandboxdName + "-tls"},
				&corev1.Secret{})).To(Succeed())
			g.Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: sandboxdNS, Name: boxesRecords + "." + boxesCompany},
				&corev1.Secret{})).To(Succeed())
			deployment := &appsv1.Deployment{}
			g.Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: sandboxdNS, Name: sandboxdName}, deployment)).
				To(Succeed())
			g.Expect(deployment.Status.ReadyReplicas).To(BeEquivalentTo(1), "the service is not ready")
		}).Should(Succeed())
		bindings := &rbacv1.RoleBindingList{}
		Expect(k8sClient.List(ctx, bindings, client.InNamespace(boxesWorkload))).To(Succeed())
		Expect(bindings.Items).To(BeEmpty(), "the service is granted the company's workload namespace")
	})

	It("makes, drives and removes a box with the company's own token, and holds the company to its count", func() {
		// The engine is given its token once the service reports holding it.
		token := &corev1.Secret{}
		tokenKey := types.NamespacedName{Namespace: boxesWorkload, Name: boxesCompany + "-box-service"}
		Eventually(func(g Gomega) {
			g.Expect(k8sClient.Get(ctx, tokenKey, token)).To(Succeed())
			g.Expect(token.Data).To(HaveKey("token"))
		}).Should(Succeed())
		certs := &corev1.Secret{}
		certsKey := types.NamespacedName{Namespace: sandboxdNS, Name: sandboxdName + "-tls"}
		Expect(k8sClient.Get(ctx, certsKey, certs)).To(Succeed())
		roots := x509.NewCertPool()
		Expect(roots.AppendCertsFromPEM(certs.Data["ca.crt"])).To(BeTrue())

		local := freePort()
		forward := exec.CommandContext(ctx, "kubectl", "port-forward", "-n", sandboxdNS,
			"svc/"+sandboxdName, fmt.Sprintf("%d:8443", local))
		Expect(forward.Start()).To(Succeed())
		DeferCleanup(func() {
			_ = forward.Process.Kill()
			_ = forward.Wait()
		})
		httpc := &http.Client{Timeout: 90 * time.Second, Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: sandboxdHost, MinVersion: tls.VersionTLS12},
		}}
		call := func(g Gomega, method, path string, body any) (int, http.Header, []byte) {
			var reader io.Reader
			switch b := body.(type) {
			case nil:
			case string:
				reader = strings.NewReader(b)
			default:
				data, err := json.Marshal(b)
				g.Expect(err).NotTo(HaveOccurred())
				reader = bytes.NewReader(data)
			}
			req, err := http.NewRequestWithContext(ctx, method, fmt.Sprintf("https://127.0.0.1:%d%s", local, path), reader)
			g.Expect(err).NotTo(HaveOccurred())
			req.Header.Set("Authorization", "Bearer "+string(token.Data["token"]))
			resp, err := httpc.Do(req)
			g.Expect(err).NotTo(HaveOccurred())
			defer func() { _ = resp.Body.Close() }()
			data, err := io.ReadAll(resp.Body)
			g.Expect(err).NotTo(HaveOccurred())
			return resp.StatusCode, resp.Header, data
		}

		By("asking the service which versions it speaks, over TLS the operator's authority vouches for")
		Eventually(func(g Gomega) {
			status, _, body := call(g, http.MethodGet, "/v1/service", nil)
			g.Expect(status).To(Equal(http.StatusOK))
			g.Expect(string(body)).To(ContainSubstring(`"v1"`))
		}).Should(Succeed())

		By("making a box, which starts as a pod in the company's boxes namespace")
		create := map[string]any{"owner": "e2e/node-0", "turn": "turn-1", "harness": "claude-code",
			"env": map[string]string{"RUN_KEY": "sk-e2e"}, "lease_seconds": 900, "paused_lease_seconds": 1800}
		var box struct{ ID, State, Home string }
		Eventually(func(g Gomega) {
			status, _, body := call(g, http.MethodPost, "/v1/boxes", create)
			g.Expect(status).To(Equal(http.StatusCreated), "%s", body)
			g.Expect(json.Unmarshal(body, &box)).To(Succeed())
		}).Should(Succeed())
		Expect(box.State).To(Equal("running"))
		Expect(box.Home).To(Equal("/home/user"))
		pod := &corev1.Pod{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: boxesNamespace, Name: box.ID}, pod)).To(Succeed())

		By("refusing a second box past the company's count")
		Eventually(func(g Gomega) {
			status, _, body := call(g, http.MethodPost, "/v1/boxes", create)
			g.Expect(status).To(Equal(http.StatusTooManyRequests), "%s", body)
		}).Should(Succeed())

		By("running a command in it, as the box's user, with the run's environment")
		run := func(command string) map[string]any {
			var res map[string]any
			Eventually(func(g Gomega) {
				status, _, body := call(g, http.MethodPost, "/v1/boxes/"+box.ID+"/exec",
					map[string]any{commandKey: command, "timeout_seconds": 30})
				g.Expect(status).To(Equal(http.StatusOK), "%s", body)
				g.Expect(json.Unmarshal(body, &res)).To(Succeed())
			}).Should(Succeed())
			return res
		}
		got := run(`printf '%s %s %s' "$(id -u)" "$HOME" "$RUN_KEY"`)
		Expect(got["stdout"]).To(Equal("10001 /home/user sk-e2e"))

		By("writing a file and reading it back with its size")
		Eventually(func(g Gomega) {
			status, _, body := call(g, http.MethodPut, "/v1/boxes/"+box.ID+"/files?path=/home/user/notes.txt", "hello box")
			g.Expect(status).To(Equal(http.StatusNoContent), "%s", body)
			status, header, body := call(g, http.MethodGet, "/v1/boxes/"+box.ID+"/files?path=/home/user/notes.txt&tail=3", nil)
			g.Expect(status).To(Equal(http.StatusOK))
			g.Expect(header.Get("Box-File-Size")).To(Equal("9"))
			g.Expect(string(body)).To(Equal("box"))
		}).Should(Succeed())

		By("running a job, which outlives its request, and killing it")
		var job struct{ ID, State string }
		Eventually(func(g Gomega) {
			status, _, body := call(g, http.MethodPost, "/v1/boxes/"+box.ID+"/jobs", map[string]any{commandKey: "sleep 300"})
			g.Expect(status).To(Equal(http.StatusCreated), "%s", body)
			g.Expect(json.Unmarshal(body, &job)).To(Succeed())
		}).Should(Succeed())
		Eventually(func(g Gomega) {
			status, _, body := call(g, http.MethodGet, "/v1/boxes/"+box.ID+"/jobs/"+job.ID, nil)
			g.Expect(status).To(Equal(http.StatusOK))
			g.Expect(string(body)).To(ContainSubstring(`"running"`))
		}).Should(Succeed())
		Eventually(func(g Gomega) {
			status, _, _ := call(g, http.MethodPost, "/v1/boxes/"+box.ID+"/jobs/"+job.ID+"/kill", nil)
			g.Expect(status).To(Equal(http.StatusNoContent))
			_, _, body := call(g, http.MethodGet, "/v1/boxes/"+box.ID+"/jobs/"+job.ID, nil)
			g.Expect(string(body)).To(ContainSubstring(`"ended"`))
		}).Should(Succeed())

		By("pausing it, which refuses a command until it resumes")
		Eventually(func(g Gomega) {
			status, _, _ := call(g, http.MethodPost, "/v1/boxes/"+box.ID+"/pause", nil)
			g.Expect(status).To(Equal(http.StatusNoContent))
			status, _, body := call(g, http.MethodPost, "/v1/boxes/"+box.ID+"/exec", map[string]any{commandKey: "true"})
			g.Expect(status).To(Equal(http.StatusConflict), "%s", body)
			status, _, _ = call(g, http.MethodPost, "/v1/boxes/"+box.ID+"/resume", nil)
			g.Expect(status).To(Equal(http.StatusOK))
		}).Should(Succeed())
		Expect(run("echo again")["stdout"]).To(Equal("again\n"))

		By("removing it")
		Eventually(func(g Gomega) {
			status, _, _ := call(g, http.MethodDelete, "/v1/boxes/"+box.ID, nil)
			g.Expect(status).To(Equal(http.StatusNoContent))
			status, _, _ = call(g, http.MethodGet, "/v1/boxes/"+box.ID, nil)
			g.Expect(status).To(Equal(http.StatusNotFound))
		}).Should(Succeed())
	})

	It("reports the company's box service on its status", func() {
		Eventually(func(g Gomega) {
			c := &v1.Company{}
			g.Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: boxesRecords, Name: boxesCompany}, c)).To(Succeed())
			cond := meta.FindStatusCondition(c.Status.Conditions, v1.ConditionBoxServiceReported)
			g.Expect(cond).NotTo(BeNil())
			g.Expect(cond.Reason).To(Equal(v1.ReasonBoxServiceReporting), cond.Message)
			g.Expect(c.Status.BoxService.BoxesMade).To(HaveValue(BeNumerically(">=", 1)))
			g.Expect(c.Status.BoxService.AtCapacity).To(HaveValue(BeNumerically(">=", 1)))
		}).WithTimeout(5 * time.Minute).Should(Succeed())
	})
})
