package controller

import (
	"context"
	"errors"
	"fmt"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/config"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
)

// slowEngines holds every Company's reconcile where it looks for its engine, and
// says on looked for which Company it does.
type slowEngines struct {
	noEngine
	looked chan string
}

func (s slowEngines) Engine(ctx context.Context, c *crewletaiv1alpha1.Company, _ *crewletaiv1alpha1.EngineClass) (*engine.Client, error) {
	select {
	case s.looked <- c.Name:
	case <-ctx.Done():
	}
	<-ctx.Done()
	return nil, errors.New("no address")
}

// A Company chooses the name servers its engine waits for when it is asked about
// email, so an engine may be as slow as a company likes.
var _ = Describe("The config controller", func() {
	// Mutation: give it one worker, and this fails.
	It("looks at other Companies while the engine of one is slow", func() {
		ns := &corev1.Namespace{GenerateName: "workers-"}
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
		class := &crewletaiv1alpha1.EngineClass{Name: ns.Name, Spec: crewletaiv1alpha1.EngineClassSpec{
			Engine: crewletaiv1alpha1.EngineSettings{Image: engineImageV020},
			Data: crewletaiv1alpha1.DataPodSettings{
				Storage: crewletaiv1alpha1.DataStorage{Size: new(resource.MustParse("16Gi"))},
			},
		}}
		Expect(k8sClient.Create(ctx, class)).To(Succeed())
		DeferCleanup(func() { Expect(k8sClient.Delete(ctx, class)).To(Succeed()) })
		want := make([]any, 0, companyWorkers)
		for i := range companyWorkers {
			c := &crewletaiv1alpha1.Company{
				Namespace: ns.Name, Name: fmt.Sprintf("slow-%d", i),
				Spec: crewletaiv1alpha1.CompanySpec{CompanyName: companyDisplayName, EngineClassName: class.Name},
			}
			Expect(k8sClient.Create(ctx, c)).To(Succeed())
			// As the Company controller would leave it: accepted, with its pods up.
			now := metav1.Now()
			c.Status.Conditions = []metav1.Condition{
				{Type: crewletaiv1alpha1.ConditionAccepted, Status: metav1.ConditionTrue, Reason: crewletaiv1alpha1.ReasonValid, LastTransitionTime: now},
				{Type: crewletaiv1alpha1.ConditionRuntimeReady, Status: metav1.ConditionTrue, Reason: crewletaiv1alpha1.ReasonPodsReady, LastTransitionTime: now},
			}
			Expect(k8sClient.Status().Update(ctx, c)).To(Succeed())
			want = append(want, c.Name)
		}

		mgr, err := ctrl.NewManager(cfg, ctrl.Options{
			Scheme: scheme.Scheme, Metrics: metricsserver.Options{BindAddress: "0"}, HealthProbeBindAddress: "0", Cache: cacheIn(ns.Name),
			// Another spec runs a controller of this name in this process.
			Controller: config.Controller{SkipNameValidation: new(true)},
		})
		Expect(err).NotTo(HaveOccurred())
		looked := make(chan string, companyWorkers)
		Expect((&CompanyConfigReconciler{
			Client: mgr.GetClient(), APIReader: mgr.GetAPIReader(), Engines: slowEngines{looked: looked}, Recorder: &eventLog{},
		}).SetupWithManager(mgr)).To(Succeed())
		managerCtx, stop := context.WithCancel(ctx)
		done := make(chan error)
		go func() {
			defer GinkgoRecover()
			done <- mgr.Start(managerCtx)
		}()
		DeferCleanup(func() {
			stop()
			Expect(<-done).To(Succeed())
		})

		at := make([]any, 0, companyWorkers)
		for range companyWorkers {
			var name string
			Eventually(looked).WithTimeout(30*time.Second).Should(Receive(&name), "only %v are looked at", at)
			at = append(at, name)
		}
		Expect(at).To(ConsistOf(want...))
	})
})
