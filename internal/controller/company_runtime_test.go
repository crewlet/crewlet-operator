package controller

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
	"sigs.k8s.io/yaml"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// supplierKind is the kind of the object that stands for a platform's own
// controller of a Secret it supplies: any object can be a Secret's
// controller, and a ConfigMap is the simplest.
const supplierKind = "ConfigMap"

// operatorNamespace stands for the namespace the operator runs in.
const operatorNamespace = "crewlet-system"

// operatorPodLabels stand for the labels of the operator's pods.
var operatorPodLabels = map[string]string{"app.kubernetes.io/name": "crewlet-operator"}

// The Company every runtime spec creates, the names of what the operator
// creates for it, and of what the specs create around it.
const (
	companyName        = "nimbus"
	companyDisplayName = "Nimbus"
	engineImageV020    = "ghcr.io/crewlet/crewlet:v0.2.0"
	engineImageV110    = "ghcr.io/crewlet/crewlet:v1.1.0"
	missingSeed        = "nimbus-missing-seed"
	currentRevision    = "nimbus-data-current"
	firstDataPod       = "nimbus-data-0"
	keyringName        = "nimbus-keyring"
	tokensName         = "nimbus-api-tokens"
	accessName         = "nimbus-api-access"
	operateName        = "nimbus-operate"
	engineName         = "nimbus-engine"
	webhooksRoute      = "nimbus-webhooks"
	gatewayNamespace   = "gateways"
	publicGateway      = "public"
	internalGateway    = "internal"
	otlpSecret         = "otlp"
	platformTokenVar   = "PLATFORM_TOKEN"
	webhooksHostname   = "{{uid}}.hooks.example.com"
	dataName           = "nimbus-data"
	dataClaimName      = "data-nimbus-data-0"
	bootstrapName      = "nimbus-bootstrap"
	objectsSecret      = "nimbus-objects"
	backupsSecret      = "nimbus-backups"
)

// newReconciler is the Company reconciler as the manager builds it, on a
// cluster that serves the Gateway API. The suite's client reads from the API
// server directly, so it stands for both the cached client and the
// APIReader.
func newReconciler() *CompanyReconciler {
	return &CompanyReconciler{
		Client:            k8sClient,
		APIReader:         k8sClient,
		GatewayAPI:        true,
		OperatorNamespace: operatorNamespace,
		OperatorPodLabels: operatorPodLabels,
		Recorder:          &eventLog{},
	}
}

// egressRules describes a NetworkPolicy's egress rules, a line for each
// rule's ports and for each peer it admits, so that a test can state them.
func egressRules(policy *networkingv1.NetworkPolicy) []string {
	var out []string
	for _, rule := range policy.Spec.Egress {
		if len(rule.Ports) > 0 {
			ports := make([]string, 0, len(rule.Ports))
			for _, p := range rule.Ports {
				ports = append(ports, fmt.Sprintf("%s/%s", *p.Protocol, p.Port))
			}
			out = append(out, "ports "+strings.Join(ports, " "))
		}
		for _, peer := range rule.To {
			switch {
			case peer.IPBlock != nil:
				out = append(out, fmt.Sprintf("to %s except %v", peer.IPBlock.CIDR, peer.IPBlock.Except))
			case peer.NamespaceSelector == nil:
				out = append(out, fmt.Sprintf("to pods {%s} in the policy's namespace", selectorText(peer.PodSelector)))
			default:
				out = append(out, fmt.Sprintf("to pods {%s} in namespaces {%s}",
					selectorText(peer.PodSelector), selectorText(peer.NamespaceSelector)))
			}
		}
	}
	return out
}

// relayURL is the public address a Company states when something outside the
// operator forwards its webhooks.
const relayURL = "https://relay.example.com/nimbus"

// ingressRules is a NetworkPolicy's ingress as one line per port and peer,
// such as "TCP/8081 from pods {any} in namespaces {...}", and "TCP/8080 from
// anywhere" for a rule that names no peer.
func ingressRules(policy *networkingv1.NetworkPolicy) []string {
	var out []string
	for _, rule := range policy.Spec.Ingress {
		for _, p := range rule.Ports {
			port := fmt.Sprintf("%s/%s", *p.Protocol, p.Port)
			if len(rule.From) == 0 {
				out = append(out, port+" from anywhere")
			}
			for _, peer := range rule.From {
				if peer.NamespaceSelector == nil {
					out = append(out, fmt.Sprintf("%s from pods {%s} in the policy's namespace", port, selectorText(peer.PodSelector)))
					continue
				}
				out = append(out, fmt.Sprintf("%s from pods {%s} in namespaces {%s}",
					port, selectorText(peer.PodSelector), selectorText(peer.NamespaceSelector)))
			}
		}
	}
	return out
}

// fromNamespaces is how ingressRules writes a peer of every pod in the
// namespaces named.
func fromNamespaces(port int, names ...string) string {
	return fmt.Sprintf("TCP/%d from pods {any} in namespaces {%s}", port, selectorText(&metav1.LabelSelector{
		MatchExpressions: []metav1.LabelSelectorRequirement{{Key: corev1.LabelMetadataName, Operator: metav1.LabelSelectorOpIn, Values: names}},
	}))
}

// toNamespaces is how egressRules writes a peer of every pod in the
// namespaces named.
func toNamespaces(names ...string) string {
	return fmt.Sprintf("to pods {any} in namespaces {%s}", selectorText(&metav1.LabelSelector{
		MatchExpressions: []metav1.LabelSelectorRequirement{{Key: corev1.LabelMetadataName, Operator: metav1.LabelSelectorOpIn, Values: names}},
	}))
}

// selectorText is a peer's selector as text; "any" for one that is unset or
// empty, which a NetworkPolicy peer reads as selecting everything.
func selectorText(s *metav1.LabelSelector) string {
	if s == nil || (len(s.MatchLabels) == 0 && len(s.MatchExpressions) == 0) {
		return "any"
	}
	return metav1.FormatLabelSelector(s)
}

// passPreflight stands in for the Job controller and the kubelet: a preflight
// whose image accepted what it was given.
func passPreflight(job *batchv1.Job) {
	GinkgoHelper()
	now := metav1.Now()
	job.Status = batchv1.JobStatus{StartTime: &now, CompletionTime: &now, Succeeded: 1, Conditions: []batchv1.JobCondition{
		{Type: batchv1.JobSuccessCriteriaMet, Status: corev1.ConditionTrue, LastTransitionTime: now},
		{Type: batchv1.JobComplete, Status: corev1.ConditionTrue, LastTransitionTime: now},
	}}
	Expect(k8sClient.Status().Update(ctx, job)).To(Succeed())
}

var _ = Describe("Company runtime", func() {
	var namespace string

	BeforeEach(func() {
		ns := &corev1.Namespace{GenerateName: "runtime-"}
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
		namespace = ns.Name
	})

	// newClass creates an EngineClass named after the spec's namespace (classes
	// are cluster-scoped) and deletes it when the spec ends.
	newClass := func(mutate ...func(*crewletaiv1alpha1.EngineClass)) *crewletaiv1alpha1.EngineClass {
		GinkgoHelper()
		class := &crewletaiv1alpha1.EngineClass{
			Name: namespace,
			Spec: crewletaiv1alpha1.EngineClassSpec{
				Engine: crewletaiv1alpha1.EngineSettings{Image: engineImageV020},
				Data: crewletaiv1alpha1.DataPodSettings{
					Storage: crewletaiv1alpha1.DataStorage{Size: new(resource.MustParse("16Gi"))},
				},
				Retention: crewletaiv1alpha1.RetentionSettings{BackupOwner: "platform-oncall"},
			},
		}
		for _, m := range mutate {
			m(class)
		}
		Expect(k8sClient.Create(ctx, class)).To(Succeed())
		DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, class))).To(Succeed()) })
		return class
	}
	updateClass := func(class *crewletaiv1alpha1.EngineClass, mutate func(*crewletaiv1alpha1.EngineClass)) {
		GinkgoHelper()
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(class), class)).To(Succeed())
		mutate(class)
		Expect(k8sClient.Update(ctx, class)).To(Succeed())
	}

	newCompany := func(class string, mutate ...func(*crewletaiv1alpha1.Company)) *crewletaiv1alpha1.Company {
		GinkgoHelper()
		company := &crewletaiv1alpha1.Company{
			Namespace: namespace,
			Name:      companyName,
			Spec:      crewletaiv1alpha1.CompanySpec{CompanyName: companyDisplayName, EngineClassName: class},
		}
		for _, m := range mutate {
			m(company)
		}
		Expect(k8sClient.Create(ctx, company)).To(Succeed())
		return company
	}
	updateCompany := func(company *crewletaiv1alpha1.Company, mutate func(*crewletaiv1alpha1.Company)) {
		GinkgoHelper()
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(company), company)).To(Succeed())
		mutate(company)
		Expect(k8sClient.Update(ctx, company)).To(Succeed())
	}

	reconcileWith := func(r *CompanyReconciler, company *crewletaiv1alpha1.Company) ctrl.Result {
		GinkgoHelper()
		result, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(company)})
		Expect(err).NotTo(HaveOccurred())
		return result
	}
	// reconciled reconciles the Company and returns it as it is afterwards.
	reconciled := func(company *crewletaiv1alpha1.Company) *crewletaiv1alpha1.Company {
		GinkgoHelper()
		reconcileWith(newReconciler(), company)
		got := &crewletaiv1alpha1.Company{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(company), got)).To(Succeed())
		return got
	}
	condition := func(company *crewletaiv1alpha1.Company, t string) metav1.Condition {
		GinkgoHelper()
		c := meta.FindStatusCondition(company.Status.Conditions, t)
		Expect(c).NotTo(BeNil(), "the Company has no %s condition", t)
		Expect(c.ObservedGeneration).To(Equal(company.Generation), "%s describes an older generation", t)
		return *c
	}
	get := func(obj client.Object, name string) {
		GinkgoHelper()
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, obj)).To(Succeed())
	}
	absent := func(obj client.Object, name string) {
		GinkgoHelper()
		err := k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, obj)
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "%T %s exists (err=%v)", obj, name, err)
	}
	statefulSet := func() *appsv1.StatefulSet {
		GinkgoHelper()
		sts := &appsv1.StatefulSet{}
		get(sts, dataName)
		return sts
	}
	engine := func(sts *appsv1.StatefulSet) corev1.Container {
		GinkgoHelper()
		Expect(sts.Spec.Template.Spec.Containers).To(HaveLen(1))
		return sts.Spec.Template.Spec.Containers[0]
	}
	// rollOut stands in for the StatefulSet controller and the kubelet, which
	// envtest does not run: it reports every replica of the current template
	// ready.
	rollOut := func() {
		GinkgoHelper()
		sts := statefulSet()
		n := *sts.Spec.Replicas
		sts.Status = appsv1.StatefulSetStatus{
			ObservedGeneration: sts.Generation,
			Replicas:           n,
			ReadyReplicas:      n,
			AvailableReplicas:  n,
			UpdatedReplicas:    n,
			CurrentReplicas:    n,
			CurrentRevision:    fmt.Sprintf("nimbus-data-%d", sts.Generation),
			UpdateRevision:     fmt.Sprintf("nimbus-data-%d", sts.Generation),
		}
		Expect(k8sClient.Status().Update(ctx, sts)).To(Succeed())
	}
	preflightJobs := func() []batchv1.Job {
		GinkgoHelper()
		jobs := &batchv1.JobList{}
		Expect(k8sClient.List(ctx, jobs, client.InNamespace(namespace))).To(Succeed())
		return jobs.Items
	}
	// preflightJob is the namespace's one preflight Job, which runs image.
	preflightJob := func(image string) *batchv1.Job {
		GinkgoHelper()
		jobs := preflightJobs()
		Expect(jobs).To(HaveLen(1))
		Expect(jobs[0].Spec.Template.Spec.Containers).To(HaveLen(1))
		Expect(jobs[0].Spec.Template.Spec.Containers[0].Image).To(Equal(image))
		return &jobs[0]
	}
	// failPreflight and refusePreflight stand in for the Job controller and the
	// kubelet, as passPreflight does: a preflight that ended for a reason, and
	// one whose image refused the configuration and said why.
	failPreflight := func(job *batchv1.Job, reason string) {
		GinkgoHelper()
		now := metav1.Now()
		job.Status = batchv1.JobStatus{StartTime: &now, Failed: 1, Conditions: []batchv1.JobCondition{
			{Type: batchv1.JobFailureTarget, Status: corev1.ConditionTrue, Reason: reason, LastTransitionTime: now},
			{Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Reason: reason, LastTransitionTime: now},
		}}
		Expect(k8sClient.Status().Update(ctx, job)).To(Succeed())
	}
	refusePreflight := func(job *batchv1.Job, said string) {
		GinkgoHelper()
		failPreflight(job, batchv1.JobReasonPodFailurePolicy)
		image := job.Spec.Template.Spec.Containers[0].Image
		pod := &corev1.Pod{
			Namespace: namespace, Name: job.Name + "-x",
			Labels: map[string]string{batchv1.JobNameLabel: job.Name},
			Spec:   corev1.PodSpec{Containers: []corev1.Container{{Name: "preflight", Image: image}}},
		}
		Expect(k8sClient.Create(ctx, pod)).To(Succeed())
		pod.Status.ContainerStatuses = []corev1.ContainerStatus{{
			Name: "preflight", Image: image,
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 1, Message: said}},
		}}
		Expect(k8sClient.Status().Update(ctx, pod)).To(Succeed())
	}
	// expectedBootstrap is what render.Bootstrap makes of the Company and its
	// class, with the keyring and tokens the Company's Secrets hold.
	expectedBootstrap := func(company *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass) *render.BootstrapDocument {
		GinkgoHelper()
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(class), class)).To(Succeed())
		keyring, tokens := &corev1.Secret{}, &corev1.Secret{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: company.Namespace, Name: keyringName}, keyring)).To(Succeed())
		tokensKey := client.ObjectKey{Namespace: company.Namespace, Name: tokensName}
		if !render.PublishesAccessToken(class) {
			tokensKey = operatorSecretKey(company, operatorNamespace, tokensName)
		}
		Expect(k8sClient.Get(ctx, tokensKey, tokens)).To(Succeed())
		var operate *corev1.Secret
		if render.OperateGranted(class) {
			operate = &corev1.Secret{}
			operateKey := client.ObjectKey{Namespace: company.Namespace, Name: operateName}
			if !render.PublishesAccessToken(class) {
				operateKey = operatorSecretKey(company, operatorNamespace, operateName)
			}
			Expect(k8sClient.Get(ctx, operateKey, operate)).To(Succeed())
		}
		var founder *render.FounderInvitation
		if ref := company.Spec.Founder.InvitationSecretRef; ref.Name != "" {
			seed := &corev1.Secret{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: company.Namespace, Name: ref.Name}, seed)).To(Succeed())
			founder = &render.FounderInvitation{
				Seat:         company.Spec.Founder.Seat,
				Email:        string(seed.Data[crewletaiv1alpha1.FounderEmailKey]),
				InvitationID: string(seed.Data[crewletaiv1alpha1.FounderInvitationIDKey]),
				Secret:       string(seed.Data[crewletaiv1alpha1.FounderSecretKey]),
			}
		}
		doc, err := render.Bootstrap(&render.BootstrapInput{
			Founder:           founder,
			Company:           company,
			Class:             class,
			Engine:            engine(statefulSet()).Image,
			Keyring:           keyringOf(keyring, nil),
			Tokens:            tokensOf(tokens),
			OperateCredential: operateCredentialOf(operate),
			// Every data StatefulSet here is created from newClass's
			// volume, and keeps it when the class changes later.
			VolumeSize: resource.MustParse("16Gi"),
			// newClass routes nothing: a browser reaches the engine
			// through a port-forward, and its public listener at its
			// address inside the cluster.
			ExternalURL: portForwarded,
			PublicURL:   "http://nimbus-engine." + company.Namespace + ".svc:8081",
		})
		Expect(err).NotTo(HaveOccurred())
		return doc
	}
	ownedByCompany := func(obj client.Object, company *crewletaiv1alpha1.Company) {
		GinkgoHelper()
		owner := metav1.GetControllerOf(obj)
		Expect(owner).NotTo(BeNil(), "%T %s has no controller", obj, obj.GetName())
		Expect(owner.UID).To(Equal(company.UID))
		Expect(owner.Kind).To(Equal("Company"))
		Expect(obj.GetLabels()).To(HaveKeyWithValue(crewletaiv1alpha1.CompanyLabel, company.Name))
		Expect(obj.GetLabels()).To(HaveKeyWithValue("app.kubernetes.io/managed-by", FieldOwner))
	}

	It("creates every object of an accepted Company's engine", func() {
		class := newClass()
		company := reconciled(newCompany(class.Name))
		Expect(company.Finalizers).To(ContainElement(crewletaiv1alpha1.CompanyFinalizer))

		By("generating the keyring in the form Crewlet's keygen prints")
		keyring := &corev1.Secret{}
		get(keyring, keyringName)
		ownedByCompany(keyring, company)
		Expect(keyring.Annotations).To(HaveKeyWithValue(KeyringActiveKeyAnnotation, "key-1"))
		Expect(keyring.Data).To(HaveLen(1))
		material, err := base64.StdEncoding.DecodeString(string(keyring.Data["key-1"]))
		Expect(err).NotTo(HaveOccurred())
		Expect(material).To(HaveLen(32))

		By("generating two different API tokens")
		tokens := &corev1.Secret{}
		get(tokens, tokensName)
		ownedByCompany(tokens, company)
		Expect(slices.Sorted(maps.Keys(tokens.Data))).To(Equal([]string{render.TokenAccess, render.TokenOperator}))
		Expect(len(tokens.Data[render.TokenOperator])).To(BeNumerically(">=", 43))
		Expect(tokens.Data[render.TokenOperator]).NotTo(Equal(tokens.Data[render.TokenAccess]))

		By("publishing the access token and the API's address, and not the operator's token")
		access := &corev1.Secret{}
		get(access, accessName)
		ownedByCompany(access, company)
		Expect(access.Data).To(Equal(map[string][]byte{
			crewletaiv1alpha1.APIAccessTokenKey: tokens.Data[render.TokenAccess],
			crewletaiv1alpha1.APIAccessURLKey:   []byte("http://nimbus-engine." + namespace + ".svc:8080"),
		}))
		Expect(company.Status.APIAccessSecretRef.Name).To(Equal(accessName))
		Expect(company.Status.Endpoints.API).To(Equal("http://nimbus-engine." + namespace + ".svc:8080"))

		By("minting no operate credential for a class that grants no operate route")
		absent(&corev1.Secret{}, operateName)

		By("rendering the bootstrap document, credentials included, into a Secret")
		want := expectedBootstrap(company, class)
		bootstrap := &corev1.Secret{}
		get(bootstrap, bootstrapName)
		ownedByCompany(bootstrap, company)
		Expect(bootstrap.Data).To(Equal(map[string][]byte{configFile: want.YAML}))
		Expect(string(want.YAML)).To(ContainSubstring(string(tokens.Data[render.TokenOperator])))
		Expect(string(want.YAML)).To(ContainSubstring(string(keyring.Data["key-1"])))

		By("creating a ServiceAccount whose token is never mounted")
		sa := &corev1.ServiceAccount{}
		get(sa, engineName)
		ownedByCompany(sa, company)
		Expect(*sa.AutomountServiceAccountToken).To(BeFalse())

		By("creating the engine Service and the headless data Service")
		dataSelector := map[string]string{
			"app.kubernetes.io/name":       "crewlet",
			"app.kubernetes.io/instance":   companyName,
			"app.kubernetes.io/component":  "data",
			crewletaiv1alpha1.CompanyLabel: companyName,
		}
		engineSvc := &corev1.Service{}
		get(engineSvc, engineName)
		ownedByCompany(engineSvc, company)
		Expect(engineSvc.Spec.Type).To(Equal(corev1.ServiceTypeClusterIP))
		Expect(engineSvc.Spec.Selector).To(Equal(dataSelector))
		Expect(engineSvc.Spec.Ports).To(HaveLen(3))
		Expect(engineSvc.Spec.Ports[0].Name).To(Equal("http"))
		Expect(engineSvc.Spec.Ports[0].Port).To(Equal(int32(8080)))
		Expect(engineSvc.Spec.Ports[0].TargetPort).To(Equal(intstr.FromString("http")))
		Expect(engineSvc.Spec.Ports[1].Name).To(Equal(publicPortName))
		Expect(engineSvc.Spec.Ports[1].Port).To(Equal(int32(8081)))
		Expect(engineSvc.Spec.Ports[1].TargetPort).To(Equal(intstr.FromString(publicPortName)))
		Expect(engineSvc.Spec.Ports[2].Name).To(Equal(artifactsPortName))
		Expect(engineSvc.Spec.Ports[2].Port).To(Equal(int32(8082)))
		Expect(engineSvc.Spec.Ports[2].TargetPort).To(Equal(intstr.FromString(artifactsPortName)))
		dataSvc := &corev1.Service{}
		get(dataSvc, dataName)
		Expect(dataSvc.Spec.ClusterIP).To(Equal(corev1.ClusterIPNone))
		Expect(dataSvc.Spec.PublishNotReadyAddresses).To(BeTrue())
		Expect(dataSvc.Spec.Selector).To(Equal(dataSelector))

		By("creating the data StatefulSet")
		sts := statefulSet()
		ownedByCompany(sts, company)
		Expect(*sts.Spec.Replicas).To(Equal(int32(1)))
		Expect(sts.Spec.ServiceName).To(Equal(dataName))
		Expect(sts.Spec.Selector.MatchLabels).To(Equal(dataSelector))
		Expect(sts.Spec.PodManagementPolicy).To(Equal(appsv1.ParallelPodManagement))
		Expect(sts.Spec.UpdateStrategy.Type).To(Equal(appsv1.RollingUpdateStatefulSetStrategyType))
		Expect(sts.Spec.PersistentVolumeClaimRetentionPolicy).To(Equal(&appsv1.StatefulSetPersistentVolumeClaimRetentionPolicy{
			WhenDeleted: appsv1.RetainPersistentVolumeClaimRetentionPolicyType,
			WhenScaled:  appsv1.RetainPersistentVolumeClaimRetentionPolicyType,
		}))
		Expect(sts.Spec.VolumeClaimTemplates).To(HaveLen(1))
		claim := sts.Spec.VolumeClaimTemplates[0]
		Expect(claim.Name).To(Equal("data"))
		Expect(claim.Spec.Resources.Requests.Storage().String()).To(Equal("16Gi"))
		Expect(claim.Labels).To(HaveKeyWithValue(crewletaiv1alpha1.CompanyLabel, companyName))

		pod := sts.Spec.Template
		Expect(pod.Labels).To(HaveKeyWithValue(crewletaiv1alpha1.CompanyLabel, companyName))
		Expect(pod.Annotations).To(HaveKeyWithValue(BootstrapHashAnnotation, hashOf(bootstrap.Data)))
		Expect(pod.Spec.ServiceAccountName).To(Equal(engineName))
		Expect(*pod.Spec.AutomountServiceAccountToken).To(BeFalse())
		Expect(*pod.Spec.EnableServiceLinks).To(BeFalse())
		Expect(*pod.Spec.TerminationGracePeriodSeconds).To(Equal(int64(300+150+preStopSleepSeconds)),
			"the class's default grace covers a five-minute segment, the 150 s Crewlet asks for beside a pod's "+
				"longest one on a pod that runs seats, and the preStop sleep, which Kubernetes counts inside the grace")
		Expect(*pod.Spec.SecurityContext.RunAsNonRoot).To(BeTrue())
		Expect(*pod.Spec.SecurityContext.RunAsUser).To(Equal(int64(10001)))
		Expect(pod.Spec.SecurityContext.SeccompProfile.Type).To(Equal(corev1.SeccompProfileTypeRuntimeDefault))

		container := engine(sts)
		Expect(container.Image).To(Equal(engineImageV020))
		Expect(container.Args).To(Equal([]string{"engine", "-config", "/etc/crewlet/crewlet.yaml"}))
		Expect(*container.SecurityContext.AllowPrivilegeEscalation).To(BeFalse())
		Expect(*container.SecurityContext.ReadOnlyRootFilesystem).To(BeTrue())
		Expect(container.SecurityContext.Capabilities.Drop).To(Equal([]corev1.Capability{"ALL"}))
		Expect(container.LivenessProbe.HTTPGet.Path).To(Equal("/health"))
		Expect(container.LivenessProbe.PeriodSeconds*container.LivenessProbe.FailureThreshold).To(BeNumerically(">", 45),
			"liveness restarts the engine before its watchdog's 45 seconds")
		Expect(container.StartupProbe.HTTPGet.Path).To(Equal("/health"))
		Expect(container.StartupProbe.PeriodSeconds).To(Equal(int32(probePeriodSeconds)))
		Expect((container.StartupProbe.FailureThreshold-1)*container.StartupProbe.PeriodSeconds).
			To(BeNumerically(">=", dataPodBootSeconds+dataPodNATSObjectsSeconds+16*6),
				"the startup probe gives the boot every bound the engine puts on it and six seconds for every GiB of the "+
					"class's 16Gi volume, counted from a first probe that may land at once")
		Expect(container.StartupProbe.TimeoutSeconds).To(Equal(int32(5)),
			"/health reads the coordination plane under a budget of about two seconds, longer than Kubernetes' default of one")
		Expect(container.ReadinessProbe.HTTPGet.Path).To(Equal("/ready"))
		Expect(container.ReadinessProbe.HTTPGet.Port).To(Equal(intstr.FromString("http")), "the readiness probe asks a port other than http, such as the public one, which serves no probe")
		Expect(container.Ports).To(ConsistOf(
			corev1.ContainerPort{Name: portName, ContainerPort: 8080, Protocol: corev1.ProtocolTCP},
			corev1.ContainerPort{Name: publicPortName, ContainerPort: 8081, Protocol: corev1.ProtocolTCP},
		), "a Company with no artifact origin opens no artifact listener")
		Expect(container.Lifecycle.PreStop.Sleep.Seconds).To(BeNumerically(">", 0))
		// The environment starts with exactly what the bootstrap document
		// references, wired as render says.
		Expect(container.Env[:len(want.Env)]).To(Equal(want.Env))
		Expect(container.Env).To(ContainElement(corev1.EnvVar{Name: "TURSO_GO_CACHE_DIR", Value: "/var/lib/crewlet/cache"}))
		for _, env := range container.Env {
			Expect(env.Name).NotTo(HavePrefix("OTEL_"), "no telemetry without a class's telemetry")
			if strings.HasPrefix(env.Name, "CREWLET_") {
				Expect(want.Env).To(ContainElement(HaveField("Name", env.Name)),
					"the engine is given %s, which its crewlet.yaml does not reference: no variable hands its boxes an "+
						"address of it, as every box dials its own pod's listener", env.Name)
			}
			Expect(env.Name).NotTo(Equal("TMPDIR"), "the engine's temporary directory is /tmp, the volume below")
			// The engine expands ${NAME} in its company document from
			// its environment: no credential may be there.
			Expect(env.ValueFrom == nil || env.ValueFrom.SecretKeyRef == nil).To(BeTrue(),
				"%s reads Secret %v into the engine's environment", env.Name, env.ValueFrom)
		}
		Expect(container.VolumeMounts).To(ContainElements(
			corev1.VolumeMount{Name: "data", MountPath: "/var/lib/crewlet"},
			corev1.VolumeMount{Name: configVolumeName, MountPath: "/etc/crewlet", ReadOnly: true},
		))
		// On a read-only root, /tmp has to be on a volume: the engine makes
		// the directory of the sockets every harness it runs on the pod reaches
		// its seat's tools through under it, and a seat on the data pods
		// would have no tools but its executor's without it. It and HOME
		// share the scratch volume, under one limit, which a class that sets
		// none leaves at render's default.
		Expect(container.VolumeMounts).To(ContainElements(
			corev1.VolumeMount{Name: scratchVolume, MountPath: "/tmp", SubPath: tmpSubPath},
			corev1.VolumeMount{Name: scratchVolume, MountPath: "/home/crewlet", SubPath: homeSubPath},
		))
		Expect(pod.Spec.Volumes).To(ContainElement(corev1.Volume{Name: scratchVolume, EmptyDir: &corev1.EmptyDirVolumeSource{
			SizeLimit: new(resource.MustParse(render.DefaultScratchSizeLimit)),
		}}))
		// The boxes Crewlet makes on the pod, off the data volume and under
		// a limit of their own, which a class that sets none leaves at
		// render's default.
		Expect(container.VolumeMounts).To(ContainElement(corev1.VolumeMount{Name: sandboxesVolume, MountPath: "/var/lib/crewlet-sandboxes"}))
		Expect(pod.Spec.Volumes).To(ContainElement(corev1.Volume{Name: sandboxesVolume, EmptyDir: &corev1.EmptyDirVolumeSource{
			SizeLimit: new(resource.MustParse(render.DefaultSandboxSizeLimit)),
		}}))
		Expect(pod.Spec.Volumes).To(ContainElement(corev1.Volume{Name: configVolumeName,
			Secret: &corev1.SecretVolumeSource{
				SecretName:  bootstrapName,
				Items:       []corev1.KeyToPath{{Key: configFile, Path: configFile}},
				DefaultMode: new(int32(0o440)),
			},
		}))

		By("isolating the data pods")
		policy := &networkingv1.NetworkPolicy{}
		get(policy, engineName)
		ownedByCompany(policy, company)
		Expect(policy.Spec.PodSelector.MatchLabels).To(Equal(dataSelector))
		Expect(policy.Spec.PolicyTypes).To(Equal([]networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress}))
		// The operator's pods, and not the rest of its namespace, to the
		// API port alone; nothing to the public port, which nothing routes.
		Expect(ingressRules(policy)).To(ConsistOf(fmt.Sprintf("TCP/8080 from pods {%s} in namespaces {%s}",
			selectorText(&metav1.LabelSelector{MatchLabels: operatorPodLabels}),
			selectorText(&metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{
				Key: corev1.LabelMetadataName, Operator: metav1.LabelSelectorOpIn, Values: []string{operatorNamespace},
			}}}))))
		By("letting the engine reach DNS, its own namespace and outside the cluster, but no metadata endpoint")
		Expect(egressRules(policy)).To(ConsistOf(
			"ports UDP/53 TCP/53",
			"to pods {any} in the policy's namespace",
			"to "+anyIPv4+" except [169.254.169.254/32]",
			"to "+anyIPv6+" except [fd00:ec2::254/128]",
		))

		By("routing nothing from outside the cluster")
		absent(&networkingv1.Ingress{}, webhooksRoute)
		absent(&gatewayv1.HTTPRoute{}, webhooksRoute)

		By("reporting the pods as not ready yet")
		Expect(company.Status.ObservedGeneration).To(Equal(company.Generation))
		Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonPodsNotReady))
		exposed := condition(company, crewletaiv1alpha1.ConditionExposed)
		Expect(exposed.Status).To(Equal(metav1.ConditionTrue))
		Expect(exposed.Reason).To(Equal(crewletaiv1alpha1.ReasonNoRoutes))
		ready := condition(company, crewletaiv1alpha1.ConditionReady)
		Expect(ready.Status).To(Equal(metav1.ConditionFalse))
		Expect(ready.Reason).To(Equal(crewletaiv1alpha1.ReasonPodsNotReady))
		Expect(company.Status.Endpoints.PublicBaseURL).To(BeEmpty(), "a vendor is given no address")
		Expect(company.Status.Endpoints.DashboardBaseURL).To(Equal(portForwarded),
			"a browser reaches an engine nothing routes to through kubectl port-forward")
		Expect(exposed.Message).To(ContainSubstring("the address kubectl port-forward serves it at"))
	})

	It("admits the class's API consumers and narrows the engine's egress as the class says", func() {
		platform := metav1.LabelSelector{MatchLabels: map[string]string{corev1.LabelMetadataName: "platform"}}
		class := newClass(func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.NetworkPolicy = crewletaiv1alpha1.NetworkPolicySettings{
				Mode: crewletaiv1alpha1.NetworkPolicyIsolated,
				APIConsumers: []crewletaiv1alpha1.NetworkPolicyPeer{{
					NamespaceSelector: &platform,
					PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"app": "control-plane"}},
				}},
				Egress: crewletaiv1alpha1.NetworkPolicyEgress{
					ExceptCIDRs: []string{"10.0.0.0/8", "fd00:10::/48", "192.168.0.0/16"},
					To:          []crewletaiv1alpha1.NetworkPolicyPeer{{NamespaceSelector: &platform}},
				},
			}
		})
		reconciled(newCompany(class.Name))

		policy := &networkingv1.NetworkPolicy{}
		get(policy, engineName)
		Expect(ingressRules(policy)).To(ConsistOf(
			HavePrefix("TCP/8080 from pods {"+selectorText(&metav1.LabelSelector{MatchLabels: operatorPodLabels})),
			"TCP/8080 from pods {app=control-plane} in namespaces {kubernetes.io/metadata.name=platform}",
		), "admits more than the operator and the class's consumer to the API port, or a consumer to the public port")
		Expect(egressRules(policy)).To(ConsistOf(
			"ports UDP/53 TCP/53",
			"to pods {any} in the policy's namespace",
			"to "+anyIPv4+" except [169.254.169.254/32 10.0.0.0/8 192.168.0.0/16]",
			"to "+anyIPv6+" except [fd00:ec2::254/128 fd00:10::/48]",
			"to pods {any} in namespaces {kubernetes.io/metadata.name=platform}",
		))
	})

	It("moves the data pods to another image only once that image has validated their configuration", func() {
		const engineImageV030 = "ghcr.io/crewlet/crewlet:v0.3.0"
		class := newClass(func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Engine.Preflight = crewletaiv1alpha1.PreflightRequired
		})
		company := reconciled(newCompany(class.Name))
		Expect(engine(statefulSet()).Image).To(Equal(engineImageV020), "a first start has no image to keep, and is not held")
		rollOut()
		before := statefulSet().Spec.Template
		bootstrapBefore := &corev1.Secret{}
		get(bootstrapBefore, bootstrapName)

		By("holding the pods, their template and their crewlet.yaml alike, while the new image validates")
		updateClass(class, func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Engine.Image = engineImageV030
			// Written into crewlet.yaml, so the bootstrap Secret and the
			// pods' template hash would move with it.
			c.Spec.Retention.BackupOwner = "platform-oncall-2"
		})
		company = reconciled(company)
		runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
		Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonPreflightRunning))
		Expect(statefulSet().Spec.Template).To(Equal(before), "the pods roll onto nothing while the new image validates")
		bootstrapAfter := &corev1.Secret{}
		get(bootstrapAfter, bootstrapName)
		Expect(bootstrapAfter.Data).To(Equal(bootstrapBefore.Data), "the old pods would restart onto the new crewlet.yaml")

		job := preflightJob(engineImageV030)
		ownedByCompany(job, company)
		pod := job.Spec.Template.Spec
		Expect(pod.ServiceAccountName).To(Equal(engineName), "the Job runs as the engine, which holds no Kubernetes token")
		Expect(*pod.AutomountServiceAccountToken).To(BeFalse())
		Expect(pod.Containers[0].Args).To(Equal([]string{"validate", "-offline", configFlag, preflightDir + "/" + configFile}))
		Expect(pod.Containers[0].Env).To(BeEmpty(), "validate reads no environment, so the Job is given none")
		Expect(job.Spec.PodFailurePolicy).NotTo(BeNil(), "only validate's own exit may fail the preflight for good")
		Expect(job.Spec.TTLSecondsAfterFinished).NotTo(BeNil())

		By("validating the crewlet.yaml the moved pods will read, in a Secret of the preflight's own")
		preflightSecret := &corev1.Secret{}
		get(preflightSecret, preflightSecretName(company))
		ownedByCompany(preflightSecret, company)
		Expect(preflightSecret.Type).To(Equal(corev1.SecretTypeOpaque))
		Expect(preflightSecret.Data).To(HaveLen(1), "no engine answers here, so there is no document beside crewlet.yaml")
		Expect(string(preflightSecret.Data[configFile])).To(Equal(string(expectedBootstrap(company, class).YAML)))
		Expect(string(preflightSecret.Data[configFile])).NotTo(Equal(string(bootstrapBefore.Data[configFile])),
			"the preflight validates the crewlet.yaml the pods run now")

		By("cutting the preflight pods off the network")
		policy := &networkingv1.NetworkPolicy{}
		get(policy, preflightPolicyName(company))
		Expect(policy.Spec.PodSelector.MatchLabels).To(HaveKeyWithValue("app.kubernetes.io/component", "preflight"))
		Expect(policy.Spec.PolicyTypes).To(ConsistOf(networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress))
		Expect(policy.Spec.Ingress).To(BeEmpty())
		Expect(policy.Spec.Egress).To(BeEmpty())

		By("running a preflight that ended without a verdict again")
		firstUID := job.UID
		failPreflight(job, batchv1.JobReasonDeadlineExceeded)
		company = reconciled(company)
		runtimeReady = condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
		Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonPreflightRunning), "running out of time is no refusal")
		Expect(runtimeReady.Message).To(ContainSubstring("runs again"))
		company = reconciled(company)
		job = preflightJob(engineImageV030)
		Expect(job.UID).NotTo(Equal(firstUID), "the preflight was not started again")

		By("holding the pods when the new image refuses the configuration")
		refusePreflight(job, "store.max_open_files: out of range")
		company = reconciled(company)
		runtimeReady = condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
		Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonPreflightFailed))
		Expect(runtimeReady.Message).To(ContainSubstring("store.max_open_files: out of range"))
		Expect(statefulSet().Spec.Template).To(Equal(before))

		By("moving the pods once a preflight passes, and clearing what it left")
		updateClass(class, func(c *crewletaiv1alpha1.EngineClass) { c.Spec.Engine.Image = engineImageV030 + "-fixed" })
		company = reconciled(company)
		Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonPreflightRunning))
		Expect(preflightJobs()).To(HaveLen(1), "the refused image's Job is deleted once another image is asked for")
		passPreflight(preflightJob(engineImageV030 + "-fixed"))
		company = reconciled(company)
		Expect(engine(statefulSet()).Image).To(Equal(engineImageV030 + "-fixed"))
		reconciled(company)
		Expect(preflightJobs()).To(BeEmpty(), "a passed preflight's Job is left behind")
		absent(&corev1.Secret{}, preflightSecretName(company))
		absent(&networkingv1.NetworkPolicy{}, preflightPolicyName(company))
	})

	It("moves the data pods to another image at once without a preflight", func() {
		class := newClass()
		company := reconciled(newCompany(class.Name))
		rollOut()
		updateClass(class, func(c *crewletaiv1alpha1.EngineClass) { c.Spec.Engine.Image = "ghcr.io/crewlet/crewlet:v0.3.0" })
		reconciled(company)
		Expect(engine(statefulSet()).Image).To(Equal("ghcr.io/crewlet/crewlet:v0.3.0"))
		Expect(preflightJobs()).To(BeEmpty())
	})

	Context("the class's engine settings", func() {
		// giving is a class that gives the engine these settings, each value
		// in JSON, in this order.
		giving := func(nameThenValue ...string) func(*crewletaiv1alpha1.EngineClass) {
			return func(c *crewletaiv1alpha1.EngineClass) {
				c.Spec.Engine.Settings = nil
				for i := 0; i < len(nameThenValue); i += 2 {
					c.Spec.Engine.Settings = append(c.Spec.Engine.Settings, crewletaiv1alpha1.EngineSetting{
						Name:  crewletaiv1alpha1.EngineSettingName(nameThenValue[i]),
						Value: &crewletaiv1alpha1.EngineConfigValue{Raw: []byte(nameThenValue[i+1])},
					})
				}
			}
		}
		const level, busy = "logging.level", "store.busy_timeout_seconds"
		// starting is the pods' template and the crewlet.yaml they start with.
		starting := func() (corev1.PodTemplateSpec, string) {
			GinkgoHelper()
			bootstrap := &corev1.Secret{}
			get(bootstrap, bootstrapName)
			return statefulSet().Spec.Template, string(bootstrap.Data[configFile])
		}

		It("starts no pod of a running company with others before its engine has accepted them", func() {
			class := newClass(giving(level, `"debug"`))
			company := reconciled(newCompany(class.Name))
			template, file := starting()
			Expect(file).To(ContainSubstring("level: debug"))
			Expect(preflightJobs()).To(BeEmpty(), "a first start has no pods to keep, and is not held")
			rollOut()

			By("keeping the pods and their crewlet.yaml while the image they run judges the new one")
			updateClass(class, giving(level, `"loud"`))
			company = reconciled(company)
			runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonPreflightRunning), "engine.preflight is Disabled")
			Expect(runtimeReady.Message).To(ContainSubstring("the engine settings of EngineClass " + class.Name))
			job := preflightJob(engineImageV020)
			judged := &corev1.Secret{}
			get(judged, preflightSecretName(company))
			Expect(string(judged.Data[configFile])).To(Equal(string(expectedBootstrap(company, class).YAML)))
			Expect(string(judged.Data[configFile])).To(ContainSubstring("level: loud"))
			held, heldFile := starting()
			Expect(held).To(Equal(template), "the pods roll before the engine has judged the settings")
			Expect(heldFile).To(Equal(file), "a pod that restarts would start with settings nothing has judged")

			By("keeping them where the engine refuses a value, and saying what clears it")
			refusePreflight(job, `logging.level: "loud" is no level`)
			company = reconciled(company)
			runtimeReady = condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonPreflightFailed))
			Expect(runtimeReady.Message).To(ContainSubstring(`"loud" is no level`))
			Expect(runtimeReady.Message).To(ContainSubstring("Correct the class's spec.engine.settings"))
			held, heldFile = starting()
			Expect(held).To(Equal(template))
			Expect(heldFile).To(Equal(file))

			By("starting them once it accepts")
			updateClass(class, giving(level, `"info"`, busy, `7`))
			company = reconciled(company)
			passPreflight(preflightJob(engineImageV020))
			company = reconciled(company)
			template, file = starting()
			Expect(file).To(And(ContainSubstring("level: info"), ContainSubstring("busy_timeout_seconds: 7")))
			Expect(template.Annotations).To(HaveKeyWithValue(EngineSettingsAnnotation, engineSettingsHash(class)))
			rollOut()
			company = reconciled(company)
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonPodsReady))
			Expect(preflightJobs()).To(BeEmpty(), "settings the engine has accepted are judged again")

			By("judging nothing where the class lists the same settings in another order")
			updateClass(class, giving(busy, `7`, level, `"info"`))
			company = reconciled(company)
			Expect(preflightJobs()).To(BeEmpty())
			reordered, _ := starting()
			Expect(reordered).To(Equal(template), "the order of a list restarts the engine")

			By("judging nothing for a change of what the operator writes itself")
			updateClass(class, func(c *crewletaiv1alpha1.EngineClass) { c.Spec.Retention.BackupOwner = "platform-oncall-2" })
			company = reconciled(company)
			Expect(preflightJobs()).To(BeEmpty())
			_, file = starting()
			Expect(file).To(ContainSubstring("platform-oncall-2"))
			rollOut()

			By("judging the file without them where the class takes them away")
			updateClass(class, giving())
			company = reconciled(company)
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonPreflightRunning))
			passPreflight(preflightJob(engineImageV020))
			reconciled(company)
			template, file = starting()
			Expect(file).NotTo(ContainSubstring("busy_timeout_seconds"))
			Expect(template.Annotations).NotTo(HaveKey(EngineSettingsAnnotation))
		})

		It("has a new image judge new settings with it, and the one the pods keep where the new one is refused", func() {
			const engineImageV030 = "ghcr.io/crewlet/crewlet:v0.3.0"
			class := newClass()
			company := reconciled(newCompany(class.Name))
			rollOut()
			company = reconciled(company)

			By("moving to another image with other settings")
			updateClass(class, func(c *crewletaiv1alpha1.EngineClass) {
				c.Spec.Engine.Image = engineImageV030
				giving(level, `"warn"`)(c)
			})
			company = reconciled(company)
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonPreflightRunning))
			passPreflight(preflightJob(engineImageV030))
			company = reconciled(company)
			Expect(engine(statefulSet()).Image).To(Equal(engineImageV030))
			rollOut()
			company = reconciled(company)
			Expect(company.Status.Engine.Version).To(Equal("v0.3.0"))

			By("asking for an older image, which is refused, with other settings")
			updateClass(class, func(c *crewletaiv1alpha1.EngineClass) {
				c.Spec.Engine.Image = engineImageV020
				giving(level, `"error"`)(c)
			})
			company = reconciled(company)
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonPreflightRunning))
			passPreflight(preflightJob(engineImageV030))
			company = reconciled(company)
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonDowngradeRefused))
			_, file := starting()
			Expect(file).To(ContainSubstring("level: error"))
			Expect(engine(statefulSet()).Image).To(Equal(engineImageV030))
		})

		It("holds the pods while one holds a reference, and says which", func() {
			class := newClass(giving(level, `"${LEVEL}"`))
			company := reconciled(newCompany(class.Name))
			runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonReferenceNotAllowed))
			Expect(runtimeReady.Message).To(And(ContainSubstring(class.Name), ContainSubstring(level)))
			absent(&appsv1.StatefulSet{}, dataName)

			updateClass(class, giving(level, `"debug"`))
			company = reconciled(company)
			template, file := starting()
			rollOut()

			updateClass(class, giving(level, `"debug"`, busy, `"${BUSY}"`))
			company = reconciled(company)
			runtimeReady = condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonReferenceNotAllowed))
			Expect(runtimeReady.Message).To(And(ContainSubstring(busy), Not(ContainSubstring(level))))
			held, heldFile := starting()
			Expect(held).To(Equal(template))
			Expect(heldFile).To(Equal(file))
		})
	})

	It("changes nothing on a second reconcile", func() {
		class := newClass(func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Exposure.Webhooks = crewletaiv1alpha1.WebhookExposure{
				Mode:     crewletaiv1alpha1.WebhookExposureGateway,
				Gateway:  crewletaiv1alpha1.GatewayExposure{ParentRefs: []crewletaiv1alpha1.GatewayParentReference{{Namespace: gatewayNamespace, Name: publicGateway}}},
				Hostname: webhooksHostname,
			}
			c.Spec.Telemetry = crewletaiv1alpha1.TelemetrySettings{OTLPEndpoint: "http://collector.observability:4318"}
		})
		company := newCompany(class.Name, func(c *crewletaiv1alpha1.Company) {
			c.Spec.Runtime.Env = []crewletaiv1alpha1.EnvVar{{Name: "TEAM", Value: new("platform")}}
		})
		reconciled(company)

		objects := []struct {
			name string
			obj  client.Object
		}{
			{keyringName, &corev1.Secret{}},
			{tokensName, &corev1.Secret{}},
			{accessName, &corev1.Secret{}},
			{bootstrapName, &corev1.Secret{}},
			{engineName, &corev1.Service{}},
			{dataName, &corev1.Service{}},
			{webhooksRoute, &gatewayv1.HTTPRoute{}},
			{engineName, &networkingv1.NetworkPolicy{}},
		}
		versions := func() map[string]string {
			GinkgoHelper()
			out := map[string]string{}
			for _, o := range objects {
				get(o.obj, o.name)
				out[fmt.Sprintf("%T/%s", o.obj, o.name)] = o.obj.GetResourceVersion()
			}
			out["StatefulSet"] = statefulSet().ResourceVersion
			sa := &corev1.ServiceAccount{}
			get(sa, engineName)
			out["ServiceAccount"] = sa.ResourceVersion
			c := &crewletaiv1alpha1.Company{}
			get(c, companyName)
			out["Company"] = c.ResourceVersion
			return out
		}
		before := versions()
		reconciled(company)
		Expect(versions()).To(Equal(before))
	})

	It("never regenerates the keyring or the API tokens", func() {
		class := newClass()
		company := reconciled(newCompany(class.Name))
		keyring, tokens := &corev1.Secret{}, &corev1.Secret{}
		get(keyring, keyringName)
		get(tokens, tokensName)

		updateClass(class, func(c *crewletaiv1alpha1.EngineClass) { c.Spec.Retention.BackupOwner = "storage-team" })
		updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.Mission = "Ship it." })
		reconciled(company)

		keyringAfter, tokensAfter := &corev1.Secret{}, &corev1.Secret{}
		get(keyringAfter, keyringName)
		get(tokensAfter, tokensName)
		Expect(keyringAfter.Data).To(Equal(keyring.Data))
		Expect(keyringAfter.ResourceVersion).To(Equal(keyring.ResourceVersion))
		Expect(tokensAfter.Data).To(Equal(tokens.Data))
		Expect(tokensAfter.ResourceVersion).To(Equal(tokens.ResourceVersion))
	})

	Context("the operate grant", func() {
		grantOperate := func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Operate.AllowedSources = []string{testOperateSource}
		}

		It("mints a credential per company, writes only its digest, and never regenerates it", func() {
			class := newClass(grantOperate)
			company := reconciled(newCompany(class.Name))

			operate := &corev1.Secret{}
			get(operate, operateName)
			ownedByCompany(operate, company)
			Expect(operate.Data).To(HaveLen(1))
			credential := operate.Data[crewletaiv1alpha1.OperateCredentialKey]
			Expect(len(credential)).To(BeNumerically(">=", 43))
			tokens := &corev1.Secret{}
			get(tokens, tokensName)
			Expect(credential).NotTo(BeElementOf(tokens.Data[render.TokenOperator], tokens.Data[render.TokenAccess]))

			bootstrap := &corev1.Secret{}
			get(bootstrap, bootstrapName)
			Expect(bootstrap.Data[configFile]).To(Equal(expectedBootstrap(company, class).YAML))
			sum := sha256.Sum256(credential)
			Expect(string(bootstrap.Data[configFile])).To(ContainSubstring("credential_sha256: " + hex.EncodeToString(sum[:])))
			Expect(string(bootstrap.Data[configFile])).NotTo(ContainSubstring(string(credential)))

			updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.Mission = "Ship it." })
			reconciled(company)
			after := &corev1.Secret{}
			get(after, operateName)
			Expect(after.Data).To(Equal(operate.Data))
			Expect(after.ResourceVersion).To(Equal(operate.ResourceVersion))
		})

		It("restarts the data pods onto the grant when the class adds it", func() {
			class := newClass()
			company := reconciled(newCompany(class.Name))
			before := statefulSet().Spec.Template.Annotations[BootstrapHashAnnotation]

			updateClass(class, grantOperate)
			company = reconciled(company)
			get(&corev1.Secret{}, operateName)
			bootstrap := &corev1.Secret{}
			get(bootstrap, bootstrapName)
			Expect(bootstrap.Data[configFile]).To(Equal(expectedBootstrap(company, class).YAML))
			Expect(statefulSet().Spec.Template.Annotations[BootstrapHashAnnotation]).NotTo(Equal(before))
		})

		It("rolls the data pods onto a new credential when the Secret is deleted or edited, and off the grant when it goes", func() {
			class := newClass(grantOperate)
			company := reconciled(newCompany(class.Name))
			minted := &corev1.Secret{}
			get(minted, operateName)
			hashOf := func() string {
				GinkgoHelper()
				return statefulSet().Spec.Template.Annotations[BootstrapHashAnnotation]
			}
			first := hashOf()

			By("minting a new credential, and rolling onto it, when the Secret is deleted")
			Expect(k8sClient.Delete(ctx, minted)).To(Succeed())
			company = reconciled(company)
			reminted := &corev1.Secret{}
			get(reminted, operateName)
			Expect(reminted.Data[crewletaiv1alpha1.OperateCredentialKey]).NotTo(Equal(minted.Data[crewletaiv1alpha1.OperateCredentialKey]))
			bootstrap := &corev1.Secret{}
			get(bootstrap, bootstrapName)
			Expect(bootstrap.Data[configFile]).To(Equal(expectedBootstrap(company, class).YAML))
			second := hashOf()
			Expect(second).NotTo(Equal(first))

			By("rolling onto a credential written into the Secret by hand")
			edited := strings.Repeat("0123456789abcdef", 4)
			reminted.Data[crewletaiv1alpha1.OperateCredentialKey] = []byte(edited)
			Expect(k8sClient.Update(ctx, reminted)).To(Succeed())
			company = reconciled(company)
			get(bootstrap, bootstrapName)
			sum := sha256.Sum256([]byte(edited))
			Expect(string(bootstrap.Data[configFile])).To(ContainSubstring("credential_sha256: " + hex.EncodeToString(sum[:])))
			third := hashOf()
			Expect(third).NotTo(Equal(second))

			By("dropping the block, and the Secret the operator minted, when the class drops the grant")
			updateClass(class, func(c *crewletaiv1alpha1.EngineClass) { c.Spec.Operate = crewletaiv1alpha1.OperateSettings{} })
			company = reconciled(company)
			absent(&corev1.Secret{}, operateName)
			get(bootstrap, bootstrapName)
			Expect(bootstrap.Data[configFile]).To(Equal(expectedBootstrap(company, class).YAML))
			Expect(string(bootstrap.Data[configFile])).NotTo(ContainSubstring("operate:"))
			Expect(hashOf()).NotTo(Equal(third))
		})

		It("uses a credential another controller supplies as it is, and holds the pods back while it is unusable", func() {
			class := newClass(grantOperate)
			supplier := &corev1.ConfigMap{Namespace: namespace, Name: "operate-supplier"}
			Expect(k8sClient.Create(ctx, supplier)).To(Succeed())
			supplied := &corev1.Secret{
				Namespace: namespace,
				Name:      operateName,
				OwnerReferences: []metav1.OwnerReference{{
					APIVersion: "v1", Kind: supplierKind, Name: supplier.Name, UID: supplier.UID, Controller: new(true),
				}},
				Data: map[string][]byte{crewletaiv1alpha1.OperateCredentialKey: []byte("supplied-operate-credential")},
			}
			Expect(k8sClient.Create(ctx, supplied)).To(Succeed())

			company := reconciled(newCompany(class.Name))
			runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonOperateCredentialInvalid))
			Expect(runtimeReady.Message).To(ContainSubstring("its credential is 27 characters long"))
			absent(&appsv1.StatefulSet{}, dataName)

			By("supplying one of the engine's API tokens")
			tokens := &corev1.Secret{}
			get(tokens, tokensName)
			operate := &corev1.Secret{}
			get(operate, operateName)
			Expect(metav1.GetControllerOf(operate).UID).To(Equal(supplier.UID), "adopted a Secret another controller owns")
			operate.Data[crewletaiv1alpha1.OperateCredentialKey] = tokens.Data[render.TokenAccess]
			Expect(k8sClient.Update(ctx, operate)).To(Succeed())
			company = reconciled(company)
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Message).
				To(ContainSubstring("its credential is the engine's access API token"))
			absent(&appsv1.StatefulSet{}, dataName)

			By("supplying a usable one")
			usable := strings.Repeat("0123456789abcdef", 4)
			operate.Data[crewletaiv1alpha1.OperateCredentialKey] = []byte(usable)
			Expect(k8sClient.Update(ctx, operate)).To(Succeed())
			company = reconciled(company)
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonPodsNotReady))
			bootstrap := &corev1.Secret{}
			get(bootstrap, bootstrapName)
			sum := sha256.Sum256([]byte(usable))
			Expect(string(bootstrap.Data[configFile])).To(ContainSubstring("credential_sha256: " + hex.EncodeToString(sum[:])))

			By("keeping the supplied Secret when the class drops the grant")
			updateClass(class, func(c *crewletaiv1alpha1.EngineClass) { c.Spec.Operate = crewletaiv1alpha1.OperateSettings{} })
			reconciled(company)
			get(&corev1.Secret{}, operateName)
		})
	})

	Context("a class that publishes no access token", func() {
		// None needs the operate grant, through which the operator reads
		// the engine's status.
		// It needs an engine that admits a token by its SHA-256 too.
		none := func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.AccessToken = crewletaiv1alpha1.AccessTokenNone
			c.Spec.Operate.AllowedSources = []string{operatorPods}
			c.Spec.Engine.Image = engineImageV110
		}
		// granted is a class that publishes its token and grants the operate
		// routes, which a switch to None keeps.
		granted := func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Operate.AllowedSources = []string{operatorPods}
		}
		// withdrawnAndStopped checks that the engine is stopped for the
		// token its class withdrew, naming what kept the operator from
		// writing a crewlet.yaml without it, and that nothing of the
		// operator's or published is left beside the engine.
		withdrawnAndStopped := func(company *crewletaiv1alpha1.Company, why string) {
			GinkgoHelper()
			runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonAccessTokenWithdrawn))
			Expect(runtimeReady.Message).To(ContainSubstring(why))
			Expect(runtimeReady.Message).To(ContainSubstring(render.TokenAccess))
			Expect(*statefulSet().Spec.Replicas).To(Equal(int32(0)), "the template's crewlet.yaml still admits the token")
			absent(&corev1.Secret{}, accessName)
			absent(&corev1.Secret{}, tokensName)
			absent(&corev1.Secret{}, operateName)
			Expect(company.Status.APIAccessSecretRef.Name).To(BeEmpty())
		}

		// operatorTokens is the tokens Secret the operator keeps in its own
		// namespace for the Company.
		operatorTokens := func(company *crewletaiv1alpha1.Company) *corev1.Secret {
			GinkgoHelper()
			secret := &corev1.Secret{}
			Expect(k8sClient.Get(ctx, operatorSecretKey(company, operatorNamespace, tokensName), secret)).To(Succeed())
			return secret
		}
		// holdsNone checks that no Secret in the Company's namespace, which
		// a tenant may read, holds any of the values given.
		holdsNone := func(values ...[]byte) {
			GinkgoHelper()
			secrets := &corev1.SecretList{}
			Expect(k8sClient.List(ctx, secrets, client.InNamespace(namespace))).To(Succeed())
			for _, secret := range secrets.Items {
				for key, data := range secret.Data {
					for _, value := range values {
						Expect(bytes.Contains(data, value)).To(BeFalse(), "Secret %s holds it under %s", secret.Name, key)
					}
				}
			}
		}
		BeforeEach(func() {
			Expect(client.IgnoreAlreadyExists(k8sClient.Create(ctx, &corev1.Namespace{Name: operatorNamespace}))).To(Succeed())
		})

		It("mints the operator's token alone, in its own namespace, gives the engine its digest and publishes none", func() {
			class := newClass(none)
			company := reconciled(newCompany(class.Name))
			tokens := operatorTokens(company)
			Expect(slices.Sorted(maps.Keys(tokens.Data))).To(Equal([]string{render.TokenOperator}))
			Expect(tokens.OwnerReferences).To(BeEmpty())
			absent(&corev1.Secret{}, tokensName)
			absent(&corev1.Secret{}, accessName)
			Expect(company.Status.APIAccessSecretRef.Name).To(BeEmpty())
			bootstrap := &corev1.Secret{}
			get(bootstrap, bootstrapName)
			Expect(bootstrap.Data[configFile]).To(Equal(expectedBootstrap(company, class).YAML))
			Expect(string(bootstrap.Data[configFile])).NotTo(ContainSubstring("id: " + render.TokenAccess))
			sum := sha256.Sum256(tokens.Data[render.TokenOperator])
			Expect(string(bootstrap.Data[configFile])).To(ContainSubstring("token_sha256: " + hex.EncodeToString(sum[:])))
			operate := &corev1.Secret{}
			Expect(k8sClient.Get(ctx, operatorSecretKey(company, operatorNamespace, operateName), operate)).To(Succeed())
			absent(&corev1.Secret{}, operateName)
			holdsNone(tokens.Data[render.TokenOperator], operate.Data[crewletaiv1alpha1.OperateCredentialKey])

			By("deleting them with the Company")
			Expect(k8sClient.Delete(ctx, company)).To(Succeed())
			reconcileWith(newReconciler(), company)
			// Standing in for the garbage collector, which deletes the
			// StatefulSet the finalizer waits on.
			sts := statefulSet()
			sts.Finalizers = nil
			Expect(k8sClient.Update(ctx, sts)).To(Succeed())
			Eventually(func() bool {
				reconcileWith(newReconciler(), company)
				return apierrors.IsNotFound(k8sClient.Get(ctx, operatorSecretKey(company, operatorNamespace, tokensName), &corev1.Secret{})) &&
					apierrors.IsNotFound(k8sClient.Get(ctx, operatorSecretKey(company, operatorNamespace, operateName), &corev1.Secret{}))
			}).Should(BeTrue(), "the operator's own Secrets outlive the Company")
		})

		It("moves the tokens into its own namespace when the class stops publishing one, and back when it starts again", func() {
			class := newClass()
			company := reconciled(newCompany(class.Name))
			before := &corev1.Secret{}
			get(before, tokensName)
			get(&corev1.Secret{}, accessName)

			By("minting a new operator token where no tenant reads it, since the old one was readable")
			updateClass(class, none)
			company = reconciled(company)
			tokens := operatorTokens(company)
			Expect(slices.Sorted(maps.Keys(tokens.Data))).To(Equal([]string{render.TokenOperator}))
			Expect(tokens.Data[render.TokenOperator]).NotTo(Equal(before.Data[render.TokenOperator]))
			absent(&corev1.Secret{}, tokensName)
			absent(&corev1.Secret{}, accessName)
			Expect(company.Status.APIAccessSecretRef.Name).To(BeEmpty())
			holdsNone(tokens.Data[render.TokenOperator])
			bootstrap := &corev1.Secret{}
			get(bootstrap, bootstrapName)
			Expect(string(bootstrap.Data[configFile])).NotTo(ContainSubstring(string(before.Data[render.TokenAccess])))

			By("minting both beside the engine again once it publishes one")
			updateClass(class, func(c *crewletaiv1alpha1.EngineClass) { c.Spec.AccessToken = crewletaiv1alpha1.AccessTokenPublish })
			company = reconciled(company)
			err := k8sClient.Get(ctx, operatorSecretKey(company, operatorNamespace, tokensName), &corev1.Secret{})
			Expect(apierrors.IsNotFound(err)).To(BeTrue(), "the operator's own tokens Secret is kept (err=%v)", err)
			published := &corev1.Secret{}
			get(published, tokensName)
			Expect(len(published.Data[render.TokenAccess])).To(BeNumerically(">=", 43))
			Expect(published.Data[render.TokenAccess]).NotTo(Equal(before.Data[render.TokenAccess]))
			access := &corev1.Secret{}
			get(access, accessName)
			Expect(access.Data[crewletaiv1alpha1.APIAccessTokenKey]).To(Equal(published.Data[render.TokenAccess]))
			Expect(company.Status.APIAccessSecretRef.Name).To(Equal(accessName))
		})

		It("stops the engine when something holds back a crewlet.yaml without the withdrawn token", func() {
			class := newClass(func(c *crewletaiv1alpha1.EngineClass) {
				c.Spec.Operate.AllowedSources = []string{operatorPods}
			})
			company := reconciled(newCompany(class.Name))
			Expect(*statefulSet().Spec.Replicas).To(Equal(int32(1)))

			By("withdrawing the token while a founder seed's Secret is missing")
			updateClass(class, none)
			updateCompany(company, func(c *crewletaiv1alpha1.Company) {
				c.Spec.Founder = crewletaiv1alpha1.FounderSeed{
					Seat: seatFounder, InvitationSecretRef: crewletaiv1alpha1.SecretReference{Name: missingSeed},
				}
			})
			company = reconciled(company)
			runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonAccessTokenWithdrawn))
			Expect(runtimeReady.Message).To(ContainSubstring(crewletaiv1alpha1.ReasonSecretNotFound))
			Expect(*statefulSet().Spec.Replicas).To(Equal(int32(0)), "the old crewlet.yaml still admits the token")
			absent(&corev1.Secret{}, accessName)
			Expect(company.Status.APIAccessSecretRef.Name).To(BeEmpty())

			By("running again on a crewlet.yaml without it once nothing holds it back")
			updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.Founder = crewletaiv1alpha1.FounderSeed{} })
			reconciled(company)
			Expect(*statefulSet().Spec.Replicas).To(Equal(int32(1)))
			bootstrap := &corev1.Secret{}
			get(bootstrap, bootstrapName)
			tokens, err := render.TokenDigestsOf(bootstrap.Data[configFile])
			Expect(err).NotTo(HaveOccurred())
			Expect(tokens).To(HaveLen(1))
			Expect(tokens[0].ID).To(Equal(render.TokenOperator))
		})

		// WHATEVER KEEPS THE OPERATOR FROM WRITING A CREWLET.YAML WITHOUT THE
		// TOKEN, a tenant may be able to bring it about: the guarantee holds
		// on every path, and is decided from status.apiTokens, never from the
		// bootstrap Secret a tenant can write beside the engine.
		DescribeTable("stops the engine whatever keeps the withdrawn token in its crewlet.yaml",
			func(limits bool, setUp func(*crewletaiv1alpha1.Company), why string) {
				class := newClass(granted, func(c *crewletaiv1alpha1.EngineClass) {
					if limits {
						c.Spec.Limits.MaxSeats = new(int32(1))
					}
				})
				company := reconciled(newCompany(class.Name))
				rollOut()
				Expect(*statefulSet().Spec.Replicas).To(Equal(int32(1)))
				get(&corev1.Secret{}, accessName)

				updateClass(class, none)
				setUp(company)
				company = reconciled(company)
				withdrawnAndStopped(company, why)
			},
			Entry("a bootstrap Secret the Company does not own", false, func(*crewletaiv1alpha1.Company) {
				Expect(k8sClient.Delete(ctx, &corev1.Secret{Namespace: namespace, Name: bootstrapName})).To(Succeed())
				Expect(k8sClient.Create(ctx, &corev1.Secret{
					Namespace: namespace, Name: bootstrapName, StringData: map[string]string{configFile: "api: {}\n"},
				})).To(Succeed())
			}, crewletaiv1alpha1.ReasonNameConflict),
			Entry("a Company that is not accepted", true, func(*crewletaiv1alpha1.Company) {
				for _, name := range []string{seatAna, "bob"} {
					Expect(k8sClient.Create(ctx, &crewletaiv1alpha1.Seat{
						Namespace: namespace, Name: name,
						Spec: crewletaiv1alpha1.SeatSpec{CompanyRef: crewletaiv1alpha1.CompanyReference{Name: companyName}},
					})).To(Succeed())
				}
			}, crewletaiv1alpha1.ReasonLimitExceeded),
			Entry("a hold, with the bootstrap Secret edited to list no access token", false, func(company *crewletaiv1alpha1.Company) {
				updateCompany(company, func(c *crewletaiv1alpha1.Company) {
					c.Spec.Founder = crewletaiv1alpha1.FounderSeed{
						Seat: seatFounder, InvitationSecretRef: crewletaiv1alpha1.SecretReference{Name: missingSeed},
					}
				})
				bootstrap := &corev1.Secret{}
				get(bootstrap, bootstrapName)
				bootstrap.Data[configFile] = []byte("api:\n  auth:\n    tokens: []\n")
				Expect(k8sClient.Update(ctx, bootstrap)).To(Succeed())
			}, crewletaiv1alpha1.ReasonSecretNotFound),
			Entry("a hold, with the bootstrap Secret deleted", false, func(company *crewletaiv1alpha1.Company) {
				updateCompany(company, func(c *crewletaiv1alpha1.Company) {
					c.Spec.Founder = crewletaiv1alpha1.FounderSeed{
						Seat: seatFounder, InvitationSecretRef: crewletaiv1alpha1.SecretReference{Name: missingSeed},
					}
				})
				Expect(k8sClient.Delete(ctx, &corev1.Secret{Namespace: namespace, Name: bootstrapName})).To(Succeed())
			}, crewletaiv1alpha1.ReasonSecretNotFound),
		)

		It("records the tokens of the template, and deletes a data pod still on one that admits the withdrawn token", func() {
			class := newClass(granted)
			company := reconciled(newCompany(class.Name))
			rollOut()
			company = reconciled(company)
			before := company.Status.APITokens
			Expect(before.Template).To(HaveLen(2))
			Expect(before.Previous).To(BeEmpty())
			earlier := statefulSet().Status.UpdateRevision
			pod := &corev1.Pod{
				Namespace: namespace, Name: "nimbus-data-1",
				Labels: map[string]string{appsv1.ControllerRevisionHashLabelKey: earlier},
				Spec:   corev1.PodSpec{Containers: []corev1.Container{{Name: engineContainer, Image: engineImageV020}}},
			}
			maps.Copy(pod.Labels, selectorFor(&crewletaiv1alpha1.Company{Name: companyName}, componentData))
			Expect(k8sClient.Create(ctx, pod)).To(Succeed())

			By("writing a template without it, and keeping its tokens while a pod may run the earlier one")
			updateClass(class, none)
			company = reconciled(company)
			Expect(*statefulSet().Spec.Replicas).To(Equal(int32(1)), "the template no longer admits it")
			Expect(company.Status.APITokens.Template).To(HaveLen(1))
			Expect(company.Status.APITokens.Previous).To(ConsistOf(before.Template))

			By("deleting the pod still on the earlier template once the controller has seen the current one")
			sts := statefulSet()
			sts.Status = appsv1.StatefulSetStatus{
				ObservedGeneration: sts.Generation, Replicas: 1, CurrentRevision: earlier,
				UpdateRevision: fmt.Sprintf("nimbus-data-%d", sts.Generation),
			}
			Expect(k8sClient.Status().Update(ctx, sts)).To(Succeed())
			reconciled(company)
			Eventually(func() bool {
				return apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(pod), &corev1.Pod{}))
			}).Should(BeTrue(), "a data pod on the earlier template still admits the withdrawn token")

			By("keeping only the template's once every pod runs it")
			rollOut()
			company = reconciled(company)
			Expect(company.Status.APITokens.Previous).To(BeEmpty())
		})

		It("stops, rather than publish a token for, an engine too old for a token held as its digest", func() {
			old := func(c *crewletaiv1alpha1.EngineClass) { c.Spec.Engine.Image = "ghcr.io/crewlet/crewlet:v1.0.0" }
			class := newClass(granted, old)
			company := reconciled(newCompany(class.Name))
			rollOut()
			updateClass(class, func(c *crewletaiv1alpha1.EngineClass) {
				none(c)
				old(c)
			})
			company = reconciled(company)
			runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonAccessTokenModeUnsupported))
			Expect(runtimeReady.Message).To(ContainSubstring("v1.0.0"))
			Expect(*statefulSet().Spec.Replicas).To(Equal(int32(0)), "an engine that cannot run the class's mode is not run")
			absent(&corev1.Secret{}, accessName)
			Expect(company.Status.APIAccessSecretRef.Name).To(BeEmpty())

			By("running it once the image can")
			updateClass(class, func(c *crewletaiv1alpha1.EngineClass) { c.Spec.Engine.Image = engineImageV110 })
			company = reconciled(company)
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonPodsNotReady))
			Expect(*statefulSet().Spec.Replicas).To(Equal(int32(1)))
			absent(&corev1.Secret{}, accessName)
		})

		DescribeTable("starts no engine whose tag is older than the first that admits a token by its digest",
			func(tag string) {
				class := newClass(none, func(c *crewletaiv1alpha1.EngineClass) { c.Spec.Engine.Image = "ghcr.io/crewlet/crewlet:" + tag })
				company := reconciled(newCompany(class.Name))
				Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(
					Equal(crewletaiv1alpha1.ReasonAccessTokenModeUnsupported))
				absent(&appsv1.StatefulSet{}, dataName)
			},
			Entry("a patch release", "v1.0.3"),
			Entry("two parts, read as v1.0.0", "v1.0"),
			Entry("two parts without a v", "1.0"),
			Entry("a pre-release of the first, which orders before it", "v1.1.0-rc.1"),
		)

		It("takes an image tag that is no version", func() {
			class := newClass(none, func(c *crewletaiv1alpha1.EngineClass) { c.Spec.Engine.Image = "ghcr.io/crewlet/crewlet:main" })
			company := reconciled(newCompany(class.Name))
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonPodsNotReady))
		})

		It("judges the image the data pods will run, not the version the Company asks for", func() {
			v120 := func(c *crewletaiv1alpha1.EngineClass) {
				c.Spec.Engine.Image = "ghcr.io/crewlet/crewlet:v1.2.0"
				c.Spec.Engine.AllowVersionOverride = new(true)
			}
			class := newClass(granted, v120)
			company := reconciled(newCompany(class.Name))
			rollOut()
			company = reconciled(company)
			Expect(company.Status.Engine.Version).To(Equal("v1.2.0"))

			By("asking for v1.0.0, which the data's v1.2.0 floor refuses, as the class stops publishing")
			updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.Runtime.Version = "v1.0.0" })
			updateClass(class, func(c *crewletaiv1alpha1.EngineClass) {
				none(c)
				v120(c)
			})
			company = reconciled(company)
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonDowngradeRefused))
			Expect(runningImage(statefulSet())).To(Equal("ghcr.io/crewlet/crewlet:v1.2.0"))
			absent(&corev1.Secret{}, accessName)
			Expect(company.Status.APIAccessSecretRef.Name).To(BeEmpty())
			bootstrap := &corev1.Secret{}
			get(bootstrap, bootstrapName)
			Expect(string(bootstrap.Data[configFile])).To(ContainSubstring("token_sha256"))
			Expect(string(bootstrap.Data[configFile])).NotTo(ContainSubstring("id: " + render.TokenAccess))
		})

		// A TENANT CAN NAME ANOTHER CLASS, and be refused for it, but the class its template was
		// written under still governs: its switch to None must not wait for the Company to be accepted.
		DescribeTable("withdraws the token by the class the template was written under, whatever the Company names",
			func(other func(*crewletaiv1alpha1.EngineClass) string) {
				class := newClass(granted)
				company := reconciled(newCompany(class.Name))
				rollOut()
				company = reconciled(company)
				Expect(company.Status.APITokens.ClassName).To(Equal(class.Name))

				By("naming another class, which refuses the Company")
				name := other(class)
				updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.EngineClassName = name })
				company = reconciled(company)
				Expect(condition(company, crewletaiv1alpha1.ConditionAccepted).Status).To(Equal(metav1.ConditionFalse))
				Expect(*statefulSet().Spec.Replicas).To(Equal(int32(1)))

				By("switching the class it ran under to None")
				updateClass(class, none)
				company = reconciled(company)
				withdrawnAndStopped(company, crewletaiv1alpha1.ConditionAccepted)
			},
			Entry("a class that does not exist", func(*crewletaiv1alpha1.EngineClass) string { return "no-such-class" }),
			Entry("a class that publishes a token and does not admit the namespace", func(class *crewletaiv1alpha1.EngineClass) string {
				excluding := &crewletaiv1alpha1.EngineClass{Name: class.Name + "-excluding", Spec: *class.Spec.DeepCopy()}
				excluding.Spec.AllowedNamespaces = &metav1.LabelSelector{MatchLabels: map[string]string{"tier": "excluded"}}
				Expect(k8sClient.Create(ctx, excluding)).To(Succeed())
				DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, excluding))).To(Succeed()) })
				return excluding.Name
			}),
		)

		It("withdraws the token when the reconcile fails with an error, too", func() {
			class := newClass(granted)
			company := reconciled(newCompany(class.Name))
			rollOut()
			reconciled(company)
			updateClass(class, none)

			watching, err := client.NewWithWatch(cfg, client.Options{Scheme: k8sClient.Scheme()})
			Expect(err).NotTo(HaveOccurred())
			failing := newReconciler()
			failing.Client = interceptor.NewClient(watching, interceptor.Funcs{
				Apply: func(ctx context.Context, c client.WithWatch, obj runtime.ApplyConfiguration, opts ...client.ApplyOption) error {
					if _, ok := obj.(*corev1ac.ServiceAccountApplyConfiguration); ok {
						return errors.New("the API server is unavailable")
					}
					return c.Apply(ctx, obj, opts...)
				},
			})
			_, err = failing.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(company)})
			Expect(err).To(MatchError(ContainSubstring("the API server is unavailable")))
			Expect(*statefulSet().Spec.Replicas).To(Equal(int32(0)), "the template still admits the withdrawn token")
			absent(&corev1.Secret{}, accessName)
			By("keeping what the guarantee changed in the status, though the reconcile failed")
			stored := &crewletaiv1alpha1.Company{}
			get(stored, companyName)
			Expect(stored.Status.APIAccessSecretRef.Name).To(BeEmpty())
			Expect(condition(stored, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonAccessTokenWithdrawn))
		})

		It("withdraws the token when the reconcile panics, by the class the Company moved to", func() {
			class := newClass(granted)
			company := reconciled(newCompany(class.Name))
			rollOut()
			company = reconciled(company)
			Expect(company.Status.APITokens.ClassName).To(Equal(class.Name))
			moved := &crewletaiv1alpha1.EngineClass{Name: class.Name + "-tokenless", Spec: *class.Spec.DeepCopy()}
			none(moved)
			Expect(k8sClient.Create(ctx, moved)).To(Succeed())
			DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, moved))).To(Succeed()) })
			updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.EngineClassName = moved.Name })

			watching, err := client.NewWithWatch(cfg, client.Options{Scheme: k8sClient.Scheme()})
			Expect(err).NotTo(HaveOccurred())
			panicking := newReconciler()
			panicking.Client = interceptor.NewClient(watching, interceptor.Funcs{
				Apply: func(ctx context.Context, c client.WithWatch, obj runtime.ApplyConfiguration, opts ...client.ApplyOption) error {
					if _, ok := obj.(*corev1ac.ServiceAccountApplyConfiguration); ok {
						panic("a bug in the reconcile")
					}
					return c.Apply(ctx, obj, opts...)
				},
			})
			Expect(func() {
				_, _ = panicking.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(company)})
			}).To(PanicWith("a bug in the reconcile"))
			Expect(*statefulSet().Spec.Replicas).To(Equal(int32(0)), "the template still admits the token the moved-to class withdrew")
			absent(&corev1.Secret{}, accessName)
			stored := &crewletaiv1alpha1.Company{}
			get(stored, companyName)
			Expect(stored.Status.APIAccessSecretRef.Name).To(BeEmpty())
		})

		It("governs an unrecorded, held Company by the class it was accepted under, whatever it names later", func() {
			class := newClass(granted)
			company := reconciled(newCompany(class.Name))
			rollOut()
			company = reconciled(company)
			// As after an upgrade: nothing recorded.
			company.Status.APITokens = crewletaiv1alpha1.APITokensStatus{}
			Expect(k8sClient.Status().Update(ctx, company)).To(Succeed())

			By("holding it, so its template is not written again, and recording the class it is accepted under")
			updateCompany(company, func(c *crewletaiv1alpha1.Company) {
				c.Spec.Founder = crewletaiv1alpha1.FounderSeed{
					Seat: seatFounder, InvitationSecretRef: crewletaiv1alpha1.SecretReference{Name: missingSeed},
				}
			})
			company = reconciled(company)
			Expect(company.Status.APITokens.ClassName).To(Equal(class.Name))
			Expect(company.Status.APITokens.Template).To(BeEmpty())

			By("naming a class that publishes a token and does not admit the namespace")
			excluding := &crewletaiv1alpha1.EngineClass{Name: class.Name + "-excluding", Spec: *class.Spec.DeepCopy()}
			excluding.Spec.AllowedNamespaces = &metav1.LabelSelector{MatchLabels: map[string]string{"tier": "excluded"}}
			Expect(k8sClient.Create(ctx, excluding)).To(Succeed())
			DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, excluding))).To(Succeed()) })
			updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.EngineClassName = excluding.Name })
			company = reconciled(company)
			Expect(condition(company, crewletaiv1alpha1.ConditionAccepted).Status).To(Equal(metav1.ConditionFalse))
			Expect(*statefulSet().Spec.Replicas).To(Equal(int32(1)))

			By("switching the class it ran under to None")
			updateClass(class, none)
			company = reconciled(company)
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonAccessTokenWithdrawn))
			Expect(*statefulSet().Spec.Replicas).To(Equal(int32(0)), "the pre-upgrade template still admits its tokens")
			absent(&corev1.Secret{}, accessName)
		})

		It("stops the engine first, though the cleanups after it keep failing", func() {
			class := newClass(granted)
			company := reconciled(newCompany(class.Name))
			rollOut()
			reconciled(company)
			updateClass(class, none)

			watching, err := client.NewWithWatch(cfg, client.Options{Scheme: k8sClient.Scheme()})
			Expect(err).NotTo(HaveOccurred())
			failing := newReconciler()
			failing.APIReader = interceptor.NewClient(watching, interceptor.Funcs{
				Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
					_, secret := obj.(*corev1.Secret)
					if m, ok := obj.(*metav1.PartialObjectMetadata); ok && m.GroupVersionKind().Kind == "Secret" {
						secret = true
					}
					if secret {
						return errors.New("the API server is unavailable")
					}
					return c.Get(ctx, key, obj, opts...)
				},
			})
			_, err = failing.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(company)})
			Expect(err).To(MatchError(ContainSubstring("the API server is unavailable")))
			Expect(*statefulSet().Spec.Replicas).To(Equal(int32(0)), "the template still admits the withdrawn token")
		})

		It("deletes a data pod on an earlier revision while the engine is stopped for another reason", func() {
			class := newClass(granted)
			company := reconciled(newCompany(class.Name))
			rollOut()
			company = reconciled(company)
			sts := statefulSet()
			sts.Status.UpdateRevision = currentRevision
			Expect(k8sClient.Status().Update(ctx, sts)).To(Succeed())
			pod := &corev1.Pod{
				Namespace: namespace, Name: firstDataPod,
				Labels: map[string]string{appsv1.ControllerRevisionHashLabelKey: "nimbus-data-earlier"},
				Spec:   corev1.PodSpec{Containers: []corev1.Container{{Name: engineContainer, Image: engineImageV020}}},
			}
			maps.Copy(pod.Labels, selectorFor(&crewletaiv1alpha1.Company{Name: companyName}, componentData))
			Expect(k8sClient.Create(ctx, pod)).To(Succeed())
			updateClass(class, none)
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(class), class)).To(Succeed())
			// The pod's template admitted the withdrawn tokens; this pass stops the engine for an image
			// it cannot run, which stopAsDecided acts on.
			company.Status.APITokens.Previous = company.Status.APITokens.Template
			company.Status.APITokens.Template = nil
			refused := runtimeCondition(metav1.ConditionFalse, crewletaiv1alpha1.ReasonAccessTokenModeUnsupported, "too old")
			refused.ObservedGeneration = company.Generation
			meta.SetStatusCondition(&company.Status.Conditions, refused)
			_, err := newReconciler().keepWithdrawn(ctx, company, class, true)
			Expect(err).NotTo(HaveOccurred())
			Eventually(func() bool {
				return apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(pod), &corev1.Pod{}))
			}).Should(BeTrue(), "a data pod on an earlier revision still admits the withdrawn token")
		})

		It("says a suspended engine is stopped for this generation, not an earlier one", func() {
			class := newClass(granted)
			company := reconciled(newCompany(class.Name))
			rollOut()
			reconciled(company)
			updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.Suspend = new(true) })
			updateClass(class, none)
			get(company, companyName)
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(class), class)).To(Succeed())
			stale := suspendedCondition("")
			stale.ObservedGeneration = company.Generation - 1
			meta.SetStatusCondition(&company.Status.Conditions, stale)
			_, err := newReconciler().keepWithdrawn(ctx, company, class, true)
			Expect(err).NotTo(HaveOccurred())
			Expect(*statefulSet().Spec.Replicas).To(Equal(int32(0)))
			got := meta.FindStatusCondition(company.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(got).NotTo(BeNil())
			Expect(got.Reason).To(Equal(crewletaiv1alpha1.ReasonSuspended))
			Expect(got.ObservedGeneration).To(Equal(company.Generation), "Suspended is said for an earlier generation")
		})

		It("leaves a running engine alone when its operator token cannot be read", func() {
			class := newClass(none)
			company := reconciled(newCompany(class.Name))
			rollOut()
			company = reconciled(company)
			Expect(company.Status.APITokens.Template).To(ConsistOf(HaveField("ID", render.TokenOperator)))
			// A data pod still on an earlier revision, whose template held only the operator's token.
			company.Status.APITokens.Previous = []crewletaiv1alpha1.TokenDigest{{ID: render.TokenOperator, SHA256: fmt.Sprintf("%064x", 7)}}
			Expect(k8sClient.Status().Update(ctx, company)).To(Succeed())
			sts := statefulSet()
			sts.Status.UpdateRevision = currentRevision
			Expect(k8sClient.Status().Update(ctx, sts)).To(Succeed())
			pod := &corev1.Pod{
				Namespace: namespace, Name: firstDataPod,
				Labels: map[string]string{appsv1.ControllerRevisionHashLabelKey: "nimbus-data-earlier"},
				Spec:   corev1.PodSpec{Containers: []corev1.Container{{Name: engineContainer, Image: engineImageV110}}},
			}
			maps.Copy(pod.Labels, selectorFor(&crewletaiv1alpha1.Company{Name: companyName}, componentData))
			Expect(k8sClient.Create(ctx, pod)).To(Succeed())

			watching, err := client.NewWithWatch(cfg, client.Options{Scheme: k8sClient.Scheme()})
			Expect(err).NotTo(HaveOccurred())
			failing := newReconciler()
			failing.APIReader = interceptor.NewClient(watching, interceptor.Funcs{
				Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
					if _, ok := obj.(*corev1.Secret); ok {
						return errors.New("the API server is unavailable")
					}
					return c.Get(ctx, key, obj, opts...)
				},
			})
			_, err = failing.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(company)})
			Expect(err).To(MatchError(ContainSubstring("the API server is unavailable")))
			Expect(*statefulSet().Spec.Replicas).To(Equal(int32(1)), "a read error stopped an engine that admits only the operator's token")
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(pod), &corev1.Pod{})).To(Succeed(),
				"a read error deleted a data pod whose template admits only the operator's token")
		})

		It("stops a suspended engine whose runtime is blocked, whatever an earlier pass stored", func() {
			class := newClass(granted)
			company := reconciled(newCompany(class.Name))
			rollOut()
			company = reconciled(company)
			updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.Suspend = new(true) })
			// An earlier pass left Suspending for this generation, with the data pods still running.
			get(company, companyName)
			stored := suspendingCondition()
			stored.ObservedGeneration = company.Generation
			meta.SetStatusCondition(&company.Status.Conditions, stored)
			Expect(k8sClient.Status().Update(ctx, company)).To(Succeed())
			updateClass(class, none)

			watching, err := client.NewWithWatch(cfg, client.Options{Scheme: k8sClient.Scheme()})
			Expect(err).NotTo(HaveOccurred())
			blocked := newReconciler()
			blocked.Client = interceptor.NewClient(watching, interceptor.Funcs{
				Apply: func(ctx context.Context, c client.WithWatch, obj runtime.ApplyConfiguration, opts ...client.ApplyOption) error {
					if _, ok := obj.(*corev1ac.ServiceAccountApplyConfiguration); ok {
						return errors.New("the API server is unavailable")
					}
					return c.Apply(ctx, obj, opts...)
				},
			})
			_, err = blocked.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(company)})
			Expect(err).To(MatchError(ContainSubstring("the API server is unavailable")))
			Expect(*statefulSet().Spec.Replicas).To(Equal(int32(0)), "the suspended engine still runs the withdrawn token")
			absent(&corev1.Secret{}, accessName)
		})

		// A CLASS THAT CANNOT BE READ PROVES NOTHING MISSING: only a definite refusal or a missing
		// class is judged as one that publishes no token, never an error.
		DescribeTable("acts on nothing when the class cannot be read",
			func(funcs interceptor.Funcs) {
				class := newClass(granted, func(c *crewletaiv1alpha1.EngineClass) { c.Spec.Limits.MaxSeats = new(int32(5)) })
				company := reconciled(newCompany(class.Name))
				rollOut()
				company = reconciled(company)
				// As after an upgrade: no class recorded yet.
				company.Status.APITokens.ClassName = ""
				Expect(k8sClient.Status().Update(ctx, company)).To(Succeed())

				watching, err := client.NewWithWatch(cfg, client.Options{Scheme: k8sClient.Scheme()})
				Expect(err).NotTo(HaveOccurred())
				failing := newReconciler()
				failing.Client = interceptor.NewClient(watching, funcs)
				_, err = failing.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(company)})
				Expect(err).To(MatchError(ContainSubstring("the cache is not synced")))
				Expect(*statefulSet().Spec.Replicas).To(Equal(int32(1)))
				for _, name := range []string{tokensName, operateName, accessName} {
					get(&corev1.Secret{}, name)
				}
			},
			Entry("the Seats cannot be counted against the class's limits", interceptor.Funcs{
				List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
					if _, ok := list.(*crewletaiv1alpha1.SeatList); ok {
						return errors.New("the cache is not synced")
					}
					return c.List(ctx, list, opts...)
				},
			}),
			Entry("the class cannot be read", interceptor.Funcs{
				Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
					if _, ok := obj.(*crewletaiv1alpha1.EngineClass); ok {
						return errors.New("the cache is not synced")
					}
					return c.Get(ctx, key, obj, opts...)
				},
			}),
		)

		// NO CLASS RESOLVES: neither the one the Company names nor the one its template was written
		// under. That is judged as a class that publishes no access token, never skipped.
		DescribeTable("withdraws the token when no class governs the Company",
			func(forget func(*crewletaiv1alpha1.Company, *crewletaiv1alpha1.EngineClass)) {
				class := newClass(granted)
				company := reconciled(newCompany(class.Name))
				rollOut()
				company = reconciled(company)
				updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.EngineClassName = "no-such-class" })
				company = reconciled(company)
				Expect(*statefulSet().Spec.Replicas).To(Equal(int32(1)))
				get(&corev1.Secret{}, accessName)

				forget(company, class)
				company = reconciled(company)
				withdrawnAndStopped(company, crewletaiv1alpha1.ConditionAccepted)
			},
			Entry("the class the template was written under is deleted", func(_ *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass) {
				Expect(k8sClient.Delete(ctx, class)).To(Succeed())
			}),
			Entry("no class is recorded, as after an upgrade", func(company *crewletaiv1alpha1.Company, _ *crewletaiv1alpha1.EngineClass) {
				company.Status.APITokens.ClassName = ""
				Expect(k8sClient.Status().Update(ctx, company)).To(Succeed())
			}),
		)

		It("writes nothing for a suspended Company whose engine cannot run its class's mode", func() {
			old := func(c *crewletaiv1alpha1.EngineClass) { c.Spec.Engine.Image = "ghcr.io/crewlet/crewlet:v1.0.0" }
			class := newClass(granted, old)
			company := reconciled(newCompany(class.Name))
			rollOut()
			reconciled(company)
			// Mid-drain: a seat pod is left, so the data pods keep running while it stops.
			Expect(k8sClient.Create(ctx, &corev1.Pod{
				Namespace: namespace, Name: "nimbus-seats-0",
				Labels: selectorFor(&crewletaiv1alpha1.Company{Name: companyName}, componentSeats),
				Spec:   corev1.PodSpec{Containers: []corev1.Container{{Name: engineContainer, Image: engineImageV020}}},
			})).To(Succeed())
			updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.Suspend = new(true) })
			updateClass(class, func(c *crewletaiv1alpha1.EngineClass) {
				none(c)
				old(c)
			})
			reconciled(company)
			Expect(*statefulSet().Spec.Replicas).To(Equal(int32(1)), "the data pods stop after the seat pods")
			bootstrap := &corev1.Secret{}
			get(bootstrap, bootstrapName)
			Expect(string(bootstrap.Data[configFile])).NotTo(ContainSubstring("token_sha256"),
				"the data pods were given a crewlet.yaml their image refuses")
		})

		It("keeps saying the token is withdrawn once the held engine's pods are gone", func() {
			class := newClass(granted)
			company := reconciled(newCompany(class.Name))
			rollOut()
			reconciled(company)
			updateClass(class, none)
			updateCompany(company, func(c *crewletaiv1alpha1.Company) {
				c.Spec.Founder = crewletaiv1alpha1.FounderSeed{
					Seat: seatFounder, InvitationSecretRef: crewletaiv1alpha1.SecretReference{Name: missingSeed},
				}
			})
			company = reconciled(company)
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonAccessTokenWithdrawn))

			sts := statefulSet()
			sts.Status = appsv1.StatefulSetStatus{ObservedGeneration: sts.Generation}
			Expect(k8sClient.Status().Update(ctx, sts)).To(Succeed())
			company = reconciled(company)
			runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonAccessTokenWithdrawn))
			Expect(runtimeReady.Message).To(ContainSubstring(crewletaiv1alpha1.ReasonSecretNotFound))
		})

		It("looks again while seat pods drain before an engine with a full token record stops", func() {
			class := newClass()
			company := reconciled(newCompany(class.Name))
			rollOut()
			company = reconciled(company)
			full := make([]crewletaiv1alpha1.TokenDigest, 0, maxEarlierTokens)
			for i := range maxEarlierTokens {
				full = append(full, crewletaiv1alpha1.TokenDigest{ID: "superseded", SHA256: fmt.Sprintf("%064x", i+1)})
			}
			company.Status.APITokens.Previous = full
			Expect(k8sClient.Status().Update(ctx, company)).To(Succeed())
			seatPod := &corev1.Pod{
				Namespace: namespace, Name: "nimbus-seats-0",
				Labels: selectorFor(&crewletaiv1alpha1.Company{Name: companyName}, componentSeats),
				Spec:   corev1.PodSpec{Containers: []corev1.Container{{Name: engineContainer, Image: engineImageV020}}},
			}
			Expect(k8sClient.Create(ctx, seatPod)).To(Succeed())

			Expect(k8sClient.Delete(ctx, &corev1.Secret{Namespace: namespace, Name: tokensName})).To(Succeed())
			result := reconcileWith(newReconciler(), company)
			Expect(result.RequeueAfter).To(BeNumerically(">", time.Duration(0)), "nothing would look again once the seat pods are gone")
			Expect(*statefulSet().Spec.Replicas).To(Equal(int32(1)), "the data pods stop after the seat pods")
		})

		It("stops a suspended engine that still runs a withdrawn token, saying it is suspended", func() {
			class := newClass(granted)
			company := reconciled(newCompany(class.Name))
			rollOut()
			company = reconciled(company)
			updateClass(class, none)
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(class), class)).To(Succeed())
			// Accepted with its namespaces not ready, a suspended Company's runtime is
			// neither reconciled nor stopped: the withdrawal must not take suspension
			// for a stopped engine.
			company.Spec.Suspend = new(true)
			_, err := newReconciler().keepWithdrawn(ctx, company, class, true)
			Expect(err).NotTo(HaveOccurred())
			Expect(*statefulSet().Spec.Replicas).To(Equal(int32(0)))
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(
				Equal(crewletaiv1alpha1.ReasonSuspended))
		})

		It("stops the engine rather than drop a token an unfinished rollout may still admit", func() {
			class := newClass()
			company := reconciled(newCompany(class.Name))
			rollOut()
			company = reconciled(company)
			full := make([]crewletaiv1alpha1.TokenDigest, 0, maxEarlierTokens)
			for i := range maxEarlierTokens {
				full = append(full, crewletaiv1alpha1.TokenDigest{ID: "superseded", SHA256: fmt.Sprintf("%064x", i+1)})
			}
			company.Status.APITokens.Previous = full
			Expect(k8sClient.Status().Update(ctx, company)).To(Succeed())

			By("minting new tokens while the record of earlier ones is full")
			Expect(k8sClient.Delete(ctx, &corev1.Secret{Namespace: namespace, Name: tokensName})).To(Succeed())
			company = reconciled(company)
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonTokenRecordFull))
			Expect(*statefulSet().Spec.Replicas).To(Equal(int32(0)))
			Expect(company.Status.APITokens.Previous).To(Equal(full), "no token a data pod may admit is dropped")

			By("running the current crewlet.yaml once no data pod is left on an earlier one")
			sts := statefulSet()
			sts.Status = appsv1.StatefulSetStatus{ObservedGeneration: sts.Generation}
			Expect(k8sClient.Status().Update(ctx, sts)).To(Succeed())
			company = reconciled(company)
			Expect(*statefulSet().Spec.Replicas).To(Equal(int32(1)))
			Expect(company.Status.APITokens.Previous).NotTo(ContainElement(full[0]))
		})

		It("reads the StatefulSet live before it deletes a data pod on an earlier revision", func() {
			class := newClass(granted)
			company := reconciled(newCompany(class.Name))
			rollOut()
			stale := statefulSet()
			sts := statefulSet()
			sts.Status.UpdateRevision = currentRevision
			Expect(k8sClient.Status().Update(ctx, sts)).To(Succeed())
			pod := &corev1.Pod{
				Namespace: namespace, Name: firstDataPod,
				Labels: map[string]string{appsv1.ControllerRevisionHashLabelKey: currentRevision},
				Spec:   corev1.PodSpec{Containers: []corev1.Container{{Name: engineContainer, Image: engineImageV020}}},
			}
			maps.Copy(pod.Labels, selectorFor(&crewletaiv1alpha1.Company{Name: companyName}, componentData))
			Expect(k8sClient.Create(ctx, pod)).To(Succeed())
			Expect(newReconciler().deleteEarlierDataPods(ctx, company, stale)).To(Succeed())
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(pod), &corev1.Pod{})).To(Succeed(),
				"a pod already on the current revision was deleted for a stale one")
		})

		It("reports a Secret it did not make where the class no longer keeps its credentials, and neither reads nor deletes it", func() {
			class := newClass(granted)
			company := newCompany(class.Name)
			key := operatorSecretKey(company, operatorNamespace, tokensName)
			Expect(k8sClient.Create(ctx, &corev1.Secret{
				Namespace: key.Namespace, Name: key.Name,
				Data: map[string][]byte{render.TokenOperator: []byte(strings.Repeat("0123456789abcdef", 4))},
			})).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &corev1.Secret{Namespace: key.Namespace, Name: key.Name}))).To(Succeed())
			})
			company = reconciled(company)
			placed := condition(company, crewletaiv1alpha1.ConditionCredentialsPlaced)
			Expect(placed.Status).To(Equal(metav1.ConditionFalse))
			Expect(placed.Reason).To(Equal(crewletaiv1alpha1.ReasonCredentialsLeftBehind))
			Expect(placed.Message).To(ContainSubstring(key.String()))
			Expect(k8sClient.Get(ctx, key, &corev1.Secret{})).To(Succeed())

			By("dropping the condition once it is gone")
			Expect(k8sClient.Delete(ctx, &corev1.Secret{Namespace: key.Namespace, Name: key.Name})).To(Succeed())
			company = reconciled(company)
			Expect(meta.FindStatusCondition(company.Status.Conditions, crewletaiv1alpha1.ConditionCredentialsPlaced)).To(BeNil())
		})

		It("does not take over the credentials an earlier Company of the name left in its namespace", func() {
			class := newClass(none)
			company := newCompany(class.Name)
			key := operatorSecretKey(company, operatorNamespace, tokensName)
			left := []byte(strings.Repeat("0123456789abcdef", 4))
			labels := operatorSecretLabels(company, componentAPI)
			labels[crewletaiv1alpha1.CompanyUIDLabel] = "an-earlier-company"
			Expect(k8sClient.Create(ctx, &corev1.Secret{
				Namespace: key.Namespace, Name: key.Name, Labels: labels,
				Data: map[string][]byte{render.TokenOperator: left},
			})).To(Succeed())
			company = reconciled(company)
			tokens := operatorTokens(company)
			Expect(tokens.Data[render.TokenOperator]).NotTo(Equal(left))
			Expect(tokens.Labels[crewletaiv1alpha1.CompanyUIDLabel]).To(Equal(string(company.UID)))
		})

		It("runs on a tokens Secret supplied in its own namespace, and leaves one supplied beside the engine alone", func() {
			class := newClass(none)
			supplier := &corev1.ConfigMap{Namespace: namespace, Name: "token-supplier"}
			Expect(k8sClient.Create(ctx, supplier)).To(Succeed())
			beside := []byte(strings.Repeat("fedcba9876543210", 4))
			Expect(k8sClient.Create(ctx, &corev1.Secret{
				Namespace: namespace,
				Name:      tokensName,
				OwnerReferences: []metav1.OwnerReference{{
					APIVersion: "v1", Kind: supplierKind, Name: supplier.Name, UID: supplier.UID, Controller: new(true),
				}},
				Data: map[string][]byte{render.TokenOperator: beside},
			})).To(Succeed())
			own := []byte(strings.Repeat("0123456789abcdef", 4))
			company := newCompany(class.Name)
			key := operatorSecretKey(company, operatorNamespace, tokensName)
			Expect(k8sClient.Create(ctx, &corev1.Secret{
				Namespace: key.Namespace, Name: key.Name,
				Data: map[string][]byte{render.TokenOperator: own},
			})).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &corev1.Secret{Namespace: key.Namespace, Name: key.Name}))).To(Succeed())
			})
			company = reconciled(company)
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonPodsNotReady))
			absent(&corev1.Secret{}, accessName)
			get(&corev1.Secret{}, tokensName)
			Expect(condition(company, crewletaiv1alpha1.ConditionCredentialsPlaced).Message).To(ContainSubstring(tokensName))
			bootstrap := &corev1.Secret{}
			get(bootstrap, bootstrapName)
			sum := sha256.Sum256(own)
			Expect(string(bootstrap.Data[configFile])).To(ContainSubstring("token_sha256: " + hex.EncodeToString(sum[:])))
		})
	})

	Context("the founder seed", func() {
		const (
			founderSecret = "nimbus-founder"
			linkID        = "01937b6a-2f4c-7d8e-9a1b-2c3d4e5f6a7b"
			// A fixed test link of no company, whose secret is bytes 0 to 31.
			linkSecret = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8" //nolint:gosec // G101: see above.
		)
		seeded := func(c *crewletaiv1alpha1.Company) {
			c.Spec.Founder = crewletaiv1alpha1.FounderSeed{
				Seat: "founder", InvitationSecretRef: crewletaiv1alpha1.SecretReference{Name: founderSecret},
			}
		}

		It("waits for the seed's Secret, then writes the link's digest and never its secret", func() {
			class := newClass()
			company := reconciled(newCompany(class.Name, seeded))
			runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonSecretNotFound))
			Expect(runtimeReady.Message).To(ContainSubstring("Secret " + namespace + "/" + founderSecret +
				" (spec.founder.invitationSecretRef) does not exist"))
			absent(&appsv1.StatefulSet{}, dataName)

			Expect(k8sClient.Create(ctx, &corev1.Secret{Namespace: namespace, Name: founderSecret, StringData: map[string]string{
				crewletaiv1alpha1.FounderEmailKey: "founder@nimbus.example", crewletaiv1alpha1.FounderInvitationIDKey: linkID,
				crewletaiv1alpha1.FounderSecretKey: linkSecret,
			}})).To(Succeed())
			company = reconciled(company)
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonPodsNotReady))
			bootstrap := &corev1.Secret{}
			get(bootstrap, bootstrapName)
			Expect(bootstrap.Data[configFile]).To(Equal(expectedBootstrap(company, class).YAML))
			sum := sha256.Sum256([]byte(linkSecret))
			Expect(string(bootstrap.Data[configFile])).To(ContainSubstring("invitation_sha256: " + hex.EncodeToString(sum[:])))
			Expect(string(bootstrap.Data[configFile])).NotTo(ContainSubstring(linkSecret))
		})

		It("waits for an empty key, and drops api.auth.founder when the seed is removed", func() {
			class := newClass()
			seed := &corev1.Secret{Namespace: namespace, Name: founderSecret, StringData: map[string]string{
				crewletaiv1alpha1.FounderEmailKey: "founder@nimbus.example", crewletaiv1alpha1.FounderInvitationIDKey: linkID,
				crewletaiv1alpha1.FounderSecretKey: "",
			}}
			Expect(k8sClient.Create(ctx, seed)).To(Succeed())
			company := reconciled(newCompany(class.Name, seeded))
			runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonSecretNotFound))
			Expect(runtimeReady.Message).To(ContainSubstring("(spec.founder.invitationSecretRef) has no key " +
				crewletaiv1alpha1.FounderSecretKey))
			absent(&appsv1.StatefulSet{}, dataName)

			seed.StringData = map[string]string{crewletaiv1alpha1.FounderSecretKey: linkSecret}
			Expect(k8sClient.Update(ctx, seed)).To(Succeed())
			company = reconciled(company)
			bootstrap := &corev1.Secret{}
			get(bootstrap, bootstrapName)
			Expect(string(bootstrap.Data[configFile])).To(ContainSubstring("invitation_id: " + linkID))
			seededHash := statefulSet().Spec.Template.Annotations[BootstrapHashAnnotation]

			By("removing the seed")
			updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.Founder = crewletaiv1alpha1.FounderSeed{} })
			company = reconciled(company)
			get(bootstrap, bootstrapName)
			Expect(bootstrap.Data[configFile]).To(Equal(expectedBootstrap(company, class).YAML))
			Expect(string(bootstrap.Data[configFile])).NotTo(ContainSubstring("founder:"))
			Expect(statefulSet().Spec.Template.Annotations[BootstrapHashAnnotation]).NotTo(Equal(seededHash))
		})

		It("holds the pods back on a seed the engine would refuse, naming the problem and no value", func() {
			class := newClass()
			Expect(k8sClient.Create(ctx, &corev1.Secret{Namespace: namespace, Name: founderSecret, StringData: map[string]string{
				crewletaiv1alpha1.FounderEmailKey: "Founder <founder@nimbus.example>", crewletaiv1alpha1.FounderInvitationIDKey: linkID,
				crewletaiv1alpha1.FounderSecretKey: "too-short",
			}})).To(Succeed())
			company := reconciled(newCompany(class.Name, seeded))
			runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonFounderSeedInvalid))
			Expect(runtimeReady.Message).To(ContainSubstring("its email is not a bare email address"))
			Expect(runtimeReady.Message).To(ContainSubstring("its secret is not 32 random bytes"))
			Expect(runtimeReady.Message).NotTo(ContainSubstring("too-short"))
			Expect(runtimeReady.Message).NotTo(ContainSubstring("founder@nimbus.example"))
			absent(&appsv1.StatefulSet{}, dataName)
		})
	})

	It("adopts a keyring kept from an earlier Company without changing it", func() {
		class := newClass()
		material := base64.StdEncoding.EncodeToString(make([]byte, 32))
		kept := &corev1.Secret{
			Namespace:   namespace,
			Name:        keyringName,
			Annotations: map[string]string{KeyringActiveKeyAnnotation: "k7"},
			Data:        map[string][]byte{"k6": []byte(material), "k7": []byte(material)},
		}
		Expect(k8sClient.Create(ctx, kept)).To(Succeed())

		company := reconciled(newCompany(class.Name))
		keyring := &corev1.Secret{}
		get(keyring, keyringName)
		ownedByCompany(keyring, company)
		Expect(keyring.Data).To(Equal(kept.Data))
		Expect(keyring.Annotations).To(HaveKeyWithValue(KeyringActiveKeyAnnotation, "k7"))

		bootstrap := &corev1.Secret{}
		get(bootstrap, bootstrapName)
		Expect(bootstrap.Data[configFile]).To(Equal(expectedBootstrap(company, class).YAML))
		Expect(string(bootstrap.Data[configFile])).To(ContainSubstring("active_key_id: k7"))
	})

	It("uses API tokens another controller supplies as they are, and holds the pods back while one is unusable", func() {
		// 32 random bytes in base64 and in hex: the forms a platform's
		// secret store would generate.
		suppliedOperator := "q83vEjRWeJq83vEjRWeJq83vEjRWeJq83vEjRWeJq80="
		suppliedAccess := strings.Repeat("0123456789abcdef", 4)
		class := newClass()
		// Any object can be a Secret's controller; a ConfigMap stands for
		// the ExternalSecret a platform would use.
		supplier := &corev1.ConfigMap{Namespace: namespace, Name: "token-supplier"}
		Expect(k8sClient.Create(ctx, supplier)).To(Succeed())
		supplied := &corev1.Secret{
			Namespace: namespace,
			Name:      tokensName,
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: "v1", Kind: supplierKind, Name: supplier.Name, UID: supplier.UID, Controller: new(true),
			}},
			Data: map[string][]byte{render.TokenOperator: []byte(suppliedOperator)},
		}
		Expect(k8sClient.Create(ctx, supplied)).To(Succeed())

		company := reconciled(newCompany(class.Name))
		runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
		Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonAPITokensInvalid))
		Expect(runtimeReady.Message).To(ContainSubstring("it has no key " + render.TokenAccess))
		absent(&appsv1.StatefulSet{}, dataName)
		absent(&corev1.Secret{}, accessName)

		tokens := &corev1.Secret{}
		get(tokens, tokensName)
		Expect(metav1.GetControllerOf(tokens).UID).To(Equal(supplier.UID), "adopted a Secret another controller owns")
		By("supplying an access token too short to guard the engine")
		tokens.Data[render.TokenAccess] = []byte("supplied-access-token")
		Expect(k8sClient.Update(ctx, tokens)).To(Succeed())
		company = reconciled(company)
		runtimeReady = condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
		Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonAPITokensInvalid))
		Expect(runtimeReady.Message).To(ContainSubstring("its access token is 21 characters long"))
		absent(&appsv1.StatefulSet{}, dataName)
		absent(&corev1.Secret{}, accessName)

		By("supplying one with a ${NAME} the engine would expand")
		tokens.Data[render.TokenAccess] = []byte(strings.Repeat("a", 40) + "${PATH}")
		Expect(k8sClient.Update(ctx, tokens)).To(Succeed())
		company = reconciled(company)
		Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Message).
			To(ContainSubstring("its access token holds characters outside base64 and base64url"))
		absent(&appsv1.StatefulSet{}, dataName)

		By("supplying a usable one")
		tokens.Data[render.TokenAccess] = []byte(suppliedAccess)
		Expect(k8sClient.Update(ctx, tokens)).To(Succeed())
		company = reconciled(company)
		Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonPodsNotReady))
		access := &corev1.Secret{}
		get(access, accessName)
		Expect(string(access.Data[crewletaiv1alpha1.APIAccessTokenKey])).To(Equal(suppliedAccess))
		get(tokens, tokensName)
		Expect(string(tokens.Data[render.TokenOperator])).To(Equal(suppliedOperator))
	})

	It("holds the pods back on a keyring it cannot read, and never rewrites it", func() {
		class := newClass()
		broken := &corev1.Secret{
			Namespace: namespace,
			Name:      keyringName,
			Data:      map[string][]byte{"key-1": []byte("material")},
		}
		Expect(k8sClient.Create(ctx, broken)).To(Succeed())

		company := reconciled(newCompany(class.Name))
		runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
		Expect(runtimeReady.Status).To(Equal(metav1.ConditionFalse))
		Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonKeyringInvalid))
		Expect(runtimeReady.Message).To(ContainSubstring(KeyringActiveKeyAnnotation))
		absent(&appsv1.StatefulSet{}, dataName)
		keyring := &corev1.Secret{}
		get(keyring, keyringName)
		Expect(keyring.Data).To(Equal(broken.Data))
		Expect(keyring.Annotations).NotTo(HaveKey(KeyringActiveKeyAnnotation))
	})

	It("never generates a keyring while the company's data exists", func() {
		class := newClass()
		company := reconciled(newCompany(class.Name))
		rollOut()
		before := statefulSet().Spec.Template.Annotations
		claim := &corev1.PersistentVolumeClaim{
			Namespace: namespace,
			Name:      dataClaimName,
			Labels:    selectorFor(company, componentData),
			Spec: corev1.PersistentVolumeClaimSpec{
				AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
				Resources: corev1.VolumeResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("16Gi")},
				},
			},
		}
		Expect(k8sClient.Create(ctx, claim)).To(Succeed())

		By("holding the pods back while the StatefulSet and its claim exist")
		keyring := &corev1.Secret{}
		get(keyring, keyringName)
		Expect(k8sClient.Delete(ctx, keyring)).To(Succeed())
		company = reconciled(company)
		absent(&corev1.Secret{}, keyringName)
		runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
		Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonKeyringMissing))
		Expect(runtimeReady.Message).To(ContainSubstring("StatefulSet nimbus-data"))
		Expect(runtimeReady.Message).To(ContainSubstring("PersistentVolumeClaim data-nimbus-data-0"))
		Expect(statefulSet().Spec.Template.Annotations).To(Equal(before), "the pods rolled onto another keyring")

		By("holding them back on the claim alone")
		Expect(k8sClient.Delete(ctx, statefulSet())).To(Succeed())
		company = reconciled(company)
		absent(&corev1.Secret{}, keyringName)
		absent(&appsv1.StatefulSet{}, dataName)
		Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonKeyringMissing))

		By("generating one once the claim is being deleted, with the data it holds")
		Expect(k8sClient.Delete(ctx, claim)).To(Succeed())
		company = reconciled(company)
		get(&corev1.Secret{}, keyringName)
		Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonPodsNotReady))
	})

	It("lets companies allow sign-in with a password alone where the engine allows it, and holds the pods back where it does not", func() {
		const offLoopback = "https://crewlet.example.com/nimbus"
		class := newClass(func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.SignIn = crewletaiv1alpha1.SignInSettings{SecondFactor: crewletaiv1alpha1.SecondFactorOptional}
		})
		tierA := func() string {
			GinkgoHelper()
			bootstrap := &corev1.Secret{}
			get(bootstrap, bootstrapName)
			Expect(statefulSet().Spec.Template.Annotations[BootstrapHashAnnotation]).To(Equal(hashOf(bootstrap.Data)))
			return string(bootstrap.Data[configFile])
		}
		heldBack := func(company *crewletaiv1alpha1.Company) {
			GinkgoHelper()
			runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Status).To(Equal(metav1.ConditionFalse))
			Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonInsecureSignInNotAcknowledged))
			Expect(runtimeReady.Message).To(ContainSubstring("EngineClass " + class.Name))
			Expect(runtimeReady.Message).To(ContainSubstring(offLoopback))
			Expect(runtimeReady.Message).To(ContainSubstring("spec.signIn.acceptInsecure"))
		}

		By("never starting the engine of a company people reach off loopback, which would refuse to boot")
		company := reconciled(newCompany(class.Name, func(c *crewletaiv1alpha1.Company) {
			c.Spec.Exposure.DashboardBaseURL = offLoopback
		}))
		heldBack(company)
		absent(&appsv1.StatefulSet{}, dataName)
		absent(&corev1.Secret{}, bootstrapName)

		By("running it through a port-forward, on loopback, where no acknowledgement is needed")
		updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.Exposure.DashboardBaseURL = "" })
		company = reconciled(company)
		Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonPodsNotReady))
		Expect([]byte(tierA())).To(Equal(expectedBootstrap(company, class).YAML))
		Expect(tierA()).To(ContainSubstring("second_factor: optional\n"))
		Expect(tierA()).NotTo(ContainSubstring("accept_insecure"))
		rollOut()
		running := statefulSet()

		By("holding the running pods as they are once people reach it off loopback again")
		updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.Exposure.DashboardBaseURL = offLoopback })
		company = reconciled(company)
		heldBack(company)
		Expect(statefulSet().Spec.Template).To(Equal(running.Spec.Template), "the pods rolled onto a crewlet.yaml the engine refuses")
		Expect(tierA()).To(ContainSubstring("external_url: "+portForwarded+"\n"), "the bootstrap Secret was rewritten")

		By("running it there once the class acknowledges it")
		updateClass(class, func(c *crewletaiv1alpha1.EngineClass) { c.Spec.SignIn.AcceptInsecure = new(true) })
		company = reconciled(company)
		Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonPodsNotReady))
		Expect(tierA()).To(ContainSubstring("external_url: " + offLoopback + "\n"))
		Expect(tierA()).To(ContainSubstring("second_factor: optional\n"))
		Expect(tierA()).To(ContainSubstring("accept_insecure: true\n"))
		Expect(statefulSet().Spec.Template.Annotations[BootstrapHashAnnotation]).
			NotTo(Equal(running.Spec.Template.Annotations[BootstrapHashAnnotation]))
	})

	It("signs a company's people in through its class's issuer over https, and holds the pods back where the engine would refuse", func() {
		class := newClass()
		heldBack := func(company *crewletaiv1alpha1.Company, says string) {
			GinkgoHelper()
			runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Status).To(Equal(metav1.ConditionFalse))
			Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonIssuerSignInRefused))
			Expect(runtimeReady.Message).To(ContainSubstring(says))
		}

		By("never starting the engine of a company naming a client at an issuer its class does not name")
		company := reconciled(newCompany(class.Name, func(c *crewletaiv1alpha1.Company) {
			c.Spec.SignIn.OIDCClientID = "acme-crewlet"
			c.Spec.Exposure.DashboardBaseURL = "https://crewlet.example.com/nimbus"
		}))
		heldBack(company, "names no issuer")
		absent(&appsv1.StatefulSet{}, dataName)

		By("nor one people reach over plain http")
		updateClass(class, func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.SignIn = crewletaiv1alpha1.SignInSettings{OIDCIssuer: "https://id.example.com"}
		})
		updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.Exposure.DashboardBaseURL = "" })
		heldBack(reconciled(company), "not https")
		absent(&appsv1.StatefulSet{}, dataName)

		By("rendering the issuer and the company's client once people reach it over https")
		updateCompany(company, func(c *crewletaiv1alpha1.Company) {
			c.Spec.Exposure.DashboardBaseURL = "https://crewlet.example.com/nimbus"
		})
		company = reconciled(company)
		Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonPodsNotReady))
		bootstrap := &corev1.Secret{}
		get(bootstrap, bootstrapName)
		Expect(string(bootstrap.Data[configFile])).To(ContainSubstring("issuer: https://id.example.com\n"))
		Expect(string(bootstrap.Data[configFile])).To(ContainSubstring("client_id: acme-crewlet\n"))
	})

	It("holds the pods back on an address its class's route makes that the engine refuses, and runs them on one it takes", func() {
		// A namespace named as a number: the class's template ends in it,
		// so the API route's host ends in a label a browser reads as an
		// IPv4 address, which Crewlet refuses to start on.
		numeric := &corev1.Namespace{Name: "4711"}
		Expect(k8sClient.Create(ctx, numeric)).To(Succeed())
		DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, numeric))).To(Succeed()) })
		namespace = numeric.Name
		const refused = "http://" + companyName + ".4711"
		class := newClass(func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Exposure.API = crewletaiv1alpha1.APIExposure{
				Mode:     crewletaiv1alpha1.APIExposureGateway,
				Gateway:  crewletaiv1alpha1.GatewayExposure{ParentRefs: []crewletaiv1alpha1.GatewayParentReference{{Namespace: gatewayNamespace, Name: internalGateway}}},
				Hostname: routeOfNamespace,
			}
		})
		heldBack := func(company *crewletaiv1alpha1.Company, field string) {
			GinkgoHelper()
			runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Status).To(Equal(metav1.ConditionFalse))
			Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonAddressRefused))
			Expect(runtimeReady.Message).To(ContainSubstring(field + " set to " + refused))
			Expect(runtimeReady.Message).To(ContainSubstring("IPv4"))
			Expect(runtimeReady.Message).To(ContainSubstring("EngineClass " + class.Name))
			Expect(runtimeReady.Message).To(ContainSubstring(`spec.exposure.api.hostname "` + routeOfNamespace + `"`))
		}

		By("never starting the engine where it is told people reach it there")
		company := reconciled(newCompany(class.Name))
		Expect(company.Status.Endpoints.DashboardBaseURL).To(Equal(refused))
		heldBack(company, "api.external_url")
		absent(&appsv1.StatefulSet{}, dataName)
		absent(&corev1.Secret{}, bootstrapName)

		By("nor where the route stays an origin it is reached on")
		updateCompany(company, func(c *crewletaiv1alpha1.Company) {
			c.Spec.Exposure.DashboardBaseURL = statedDashboard
		})
		company = reconciled(company)
		heldBack(company, "api.auth.allowed_origins")
		absent(&appsv1.StatefulSet{}, dataName)

		By("running it once the class's template ends in a domain of its own")
		updateClass(class, func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Exposure.API.Hostname = "{{name}}.{{namespace}}.crewlet.example.com"
		})
		company = reconciled(company)
		Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonPodsNotReady))
		bootstrap := &corev1.Secret{}
		get(bootstrap, bootstrapName)
		Expect(string(bootstrap.Data[configFile])).To(ContainSubstring("- " + refused + ".crewlet.example.com\n"))
	})

	It("waits for the Secrets of an earlier Company of the same name to be collected", func() {
		class := newClass()
		// What a deletionPolicy Delete of an earlier nimbus leaves until the
		// garbage collector, which envtest does not run, deletes it.
		stale := &corev1.Secret{
			Namespace: namespace,
			Name:      keyringName,
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: crewletaiv1alpha1.GroupVersion.String(), Kind: "Company", Name: companyName,
				UID: "0e4d7c1a-5b8e-4a3e-9d8f-1c2b3a4d5e6f", Controller: new(true),
			}},
			Annotations: map[string]string{KeyringActiveKeyAnnotation: keyringKeyID},
			Data:        map[string][]byte{keyringKeyID: []byte(base64.StdEncoding.EncodeToString(make([]byte, 32)))},
		}
		Expect(k8sClient.Create(ctx, stale)).To(Succeed())

		company := reconciled(newCompany(class.Name))
		runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
		Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonPreviousCompanyObjects))
		Expect(runtimeReady.Message).To(ContainSubstring(keyringName))
		absent(&appsv1.StatefulSet{}, dataName)
		kept := &corev1.Secret{}
		get(kept, keyringName)
		Expect(kept.OwnerReferences).To(Equal(stale.OwnerReferences), "took over a Secret that is about to be collected")

		Expect(k8sClient.Delete(ctx, kept)).To(Succeed())
		company = reconciled(company)
		keyring := &corev1.Secret{}
		get(keyring, keyringName)
		ownedByCompany(keyring, company)
		Expect(keyring.Data).NotTo(Equal(stale.Data))
		Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonPodsNotReady))
	})

	It("reports the engine ready once its pods are, and the Company once its document is applied", func() {
		class := newClass()
		company := reconciled(newCompany(class.Name))
		rollOut()
		company = reconciled(company)

		runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
		Expect(runtimeReady.Status).To(Equal(metav1.ConditionTrue))
		Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonPodsReady))
		Expect(company.Status.Engine).To(Equal(crewletaiv1alpha1.EngineStatus{Image: engineImageV020, Version: "v0.2.0"}))
		Expect(company.Status.Topology.Data).To(Equal(crewletaiv1alpha1.DataTopologyStatus{
			Replicas: new(int32(1)), ReadyReplicas: new(int32(1)), UpdatedReplicas: new(int32(1)),
		}))
		ready := condition(company, crewletaiv1alpha1.ConditionReady)
		Expect(ready.Status).To(Equal(metav1.ConditionFalse))
		Expect(ready.Reason).To(Equal(crewletaiv1alpha1.ReasonConfigPending))

		By("reading ConfigApplied as the config reconciler writes it")
		base := company.DeepCopy()
		meta.SetStatusCondition(&company.Status.Conditions, metav1.Condition{
			Type: crewletaiv1alpha1.ConditionConfigApplied, Status: metav1.ConditionTrue,
			Reason: crewletaiv1alpha1.ReasonApplied, Message: "Revision r1 is active.", ObservedGeneration: company.Generation,
		})
		Expect(k8sClient.Status().Patch(ctx, company, client.MergeFrom(base))).To(Succeed())
		company = reconciled(company)
		ready = condition(company, crewletaiv1alpha1.ConditionReady)
		Expect(ready.Status).To(Equal(metav1.ConditionTrue))
		Expect(ready.Reason).To(Equal(crewletaiv1alpha1.ReasonAvailable))
		// The runtime reconciler wrote its status without dropping the
		// config reconciler's condition.
		Expect(condition(company, crewletaiv1alpha1.ConditionConfigApplied).Reason).To(Equal(crewletaiv1alpha1.ReasonApplied))
	})

	It("scales a suspended Company to zero and keeps its volumes", func() {
		class := newClass()
		company := reconciled(newCompany(class.Name))
		rollOut()
		updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.Suspend = new(true) })
		company = reconciled(company)

		sts := statefulSet()
		Expect(*sts.Spec.Replicas).To(BeZero())
		Expect(sts.Spec.PersistentVolumeClaimRetentionPolicy.WhenScaled).To(Equal(appsv1.RetainPersistentVolumeClaimRetentionPolicyType))
		Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonSuspended))
		ready := condition(company, crewletaiv1alpha1.ConditionReady)
		Expect(ready.Status).To(Equal(metav1.ConditionFalse))
		Expect(ready.Reason).To(Equal(crewletaiv1alpha1.ReasonSuspended))

		updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.Suspend = new(false) })
		reconciled(company)
		Expect(*statefulSet().Spec.Replicas).To(Equal(int32(1)))
	})

	Context("suspending a Company that is not accepted", func() {
		// expectStopped checks the invariant: a suspended Company's data
		// StatefulSet has no replicas whatever Accepted says, and Ready says
		// the engine is stopped only once it is.
		expectStopped := func(company *crewletaiv1alpha1.Company, reason string) {
			GinkgoHelper()
			Expect(condition(company, crewletaiv1alpha1.ConditionAccepted).Reason).To(Equal(reason))
			Expect(*statefulSet().Spec.Replicas).To(BeZero())
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonSuspended))
			ready := condition(company, crewletaiv1alpha1.ConditionReady)
			Expect(ready.Reason).To(Equal(crewletaiv1alpha1.ReasonSuspended))
			Expect(ready.Message).To(ContainSubstring("its engine is stopped"))
		}

		It("stops the engine of a Company over its class's limits", func() {
			class := newClass(func(c *crewletaiv1alpha1.EngineClass) { c.Spec.Limits.MaxSeats = new(int32(1)) })
			company := reconciled(newCompany(class.Name))
			rollOut()
			for _, name := range []string{"ana", "bob"} {
				Expect(k8sClient.Create(ctx, &crewletaiv1alpha1.Seat{
					Namespace: namespace, Name: name,
					Spec: crewletaiv1alpha1.SeatSpec{CompanyRef: crewletaiv1alpha1.CompanyReference{Name: companyName}},
				})).To(Succeed())
			}
			updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.Suspend = new(true) })
			expectStopped(reconciled(company), crewletaiv1alpha1.ReasonLimitExceeded)
		})

		It("stops the engine of a Company whose class is gone", func() {
			class := newClass()
			company := reconciled(newCompany(class.Name))
			rollOut()
			Expect(k8sClient.Delete(ctx, class)).To(Succeed())
			updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.Suspend = new(true) })
			expectStopped(reconciled(company), crewletaiv1alpha1.ReasonEngineClassNotFound)
		})
	})

	It("does not say a suspended Company's engine is stopped before it is", func() {
		company := &crewletaiv1alpha1.Company{Spec: crewletaiv1alpha1.CompanySpec{Suspend: new(true)}}
		company.Generation = 2
		company.Status.Conditions = []metav1.Condition{{
			Type: crewletaiv1alpha1.ConditionRuntimeReady, Status: metav1.ConditionTrue,
			Reason: crewletaiv1alpha1.ReasonPodsReady, ObservedGeneration: 1,
		}}
		ready := summarize(company)
		Expect(ready.Reason).To(Equal(crewletaiv1alpha1.ReasonSuspended))
		Expect(ready.Message).NotTo(ContainSubstring("is stopped"))
	})

	It("rolls the pod template when the class changes, and keeps the volumes the StatefulSet was created with", func() {
		class := newClass()
		company := reconciled(newCompany(class.Name))
		before := statefulSet()

		updateClass(class, func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Engine.Image = "ghcr.io/crewlet/crewlet:v0.3.0"
			c.Spec.Data.Resources = &corev1.ResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("1Gi")},
			}
			c.Spec.Retention.BackupOwner = "storage-team"
			c.Spec.Data.Storage.Size = new(resource.MustParse("50Gi"))
			c.Spec.PodTemplate.Spec.Tolerations = []corev1.Toleration{{Key: "crewlet.ai/tenant", Operator: corev1.TolerationOpExists}}
		})
		company = reconciled(company)

		after := statefulSet()
		Expect(after.Generation).To(BeNumerically(">", before.Generation))
		Expect(engine(after).Image).To(Equal("ghcr.io/crewlet/crewlet:v0.3.0"))
		Expect(engine(after).Resources.Requests).To(HaveKeyWithValue(corev1.ResourceMemory, resource.MustParse("1Gi")))
		Expect(after.Spec.Template.Spec.Tolerations).To(ConsistOf(corev1.Toleration{Key: "crewlet.ai/tenant", Operator: corev1.TolerationOpExists}))
		bootstrap := &corev1.Secret{}
		get(bootstrap, bootstrapName)
		Expect(bootstrap.Data[configFile]).To(Equal(expectedBootstrap(company, class).YAML))
		Expect(after.Spec.Template.Annotations[BootstrapHashAnnotation]).To(Equal(hashOf(bootstrap.Data)))
		Expect(after.Spec.Template.Annotations[BootstrapHashAnnotation]).NotTo(Equal(before.Spec.Template.Annotations[BootstrapHashAnnotation]))
		Expect(after.Spec.VolumeClaimTemplates[0].Spec.Resources.Requests.Storage().String()).To(Equal("16Gi"))
		Expect(string(bootstrap.Data[configFile])).To(ContainSubstring("store_max_bytes: 12884901888"),
			"the event stream is three quarters of the 16Gi volume the pod keeps, not of the class's new 50Gi")
	})

	It("grows the event stream with a data volume claim its owner expanded, once the expansion lands", func() {
		class := newClass()
		company := reconciled(newCompany(class.Name))
		// The API server lets a claim grow only on a class that allows it,
		// which is what a company's volume needs to be grown at all.
		expandable := &storagev1.StorageClass{
			Name:                 "expandable-" + namespace,
			Provisioner:          "example.com/expandable",
			AllowVolumeExpansion: new(true),
		}
		Expect(k8sClient.Create(ctx, expandable)).To(Succeed())
		DeferCleanup(func() { Expect(k8sClient.Delete(ctx, expandable)).To(Succeed()) })
		claim := &corev1.PersistentVolumeClaim{
			Namespace: namespace,
			Name:      dataClaimName,
			Labels:    labelsFor(company, componentData),
			Spec: corev1.PersistentVolumeClaimSpec{
				StorageClassName: &expandable.Name,
				AccessModes:      []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
				Resources: corev1.VolumeResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("16Gi")},
				},
			},
		}
		Expect(k8sClient.Create(ctx, claim)).To(Succeed())
		grant := func(size string) {
			GinkgoHelper()
			claim.Status.Phase = corev1.ClaimBound
			claim.Status.Capacity = corev1.ResourceList{corev1.ResourceStorage: resource.MustParse(size)}
			Expect(k8sClient.Status().Update(ctx, claim)).To(Succeed())
		}
		streamOf := func() string {
			GinkgoHelper()
			bootstrap := &corev1.Secret{}
			get(bootstrap, bootstrapName)
			return string(bootstrap.Data[configFile])
		}
		grant("16Gi")
		company = reconciled(company)
		before := statefulSet()
		Expect(streamOf()).To(ContainSubstring("store_max_bytes: 12884901888"))

		By("keeping the stream while the expansion has not landed")
		claim.Spec.Resources.Requests[corev1.ResourceStorage] = resource.MustParse("32Gi")
		Expect(k8sClient.Update(ctx, claim)).To(Succeed())
		company = reconciled(company)
		Expect(streamOf()).To(ContainSubstring("store_max_bytes: 12884901888"),
			"the stream grew before the volume did")
		Expect(statefulSet().Spec.Template.Annotations).To(Equal(before.Spec.Template.Annotations))

		By("growing it, and rolling the pod onto it, once it has")
		grant("32Gi")
		reconciled(company)
		after := statefulSet()
		Expect(streamOf()).To(ContainSubstring("store_max_bytes: 25769803776"),
			"the event stream is three quarters of the 32Gi the claim now has")
		Expect(after.Spec.Template.Annotations[BootstrapHashAnnotation]).
			NotTo(Equal(before.Spec.Template.Annotations[BootstrapHashAnnotation]))
		Expect(after.Spec.VolumeClaimTemplates[0].Spec.Resources.Requests.Storage().String()).To(Equal("16Gi"),
			"the template stays as it was made")
		Expect(engine(after).StartupProbe.FailureThreshold).To(Equal(startupFailureThreshold(dataPodBootSeconds+dataPodNATSObjectsSeconds+32*6)),
			"the startup window covers the recovery of the volume the pod has")
	})

	It("holds the pods back on a data volume under what a fresh node reserves, and runs them once its claim grows", func() {
		class := newClass()
		company := reconciled(newCompany(class.Name))
		// A company claimed under an older floor: its StatefulSet as the
		// operator made it then, with a 12Gi claim template. A template
		// cannot change, so the StatefulSet is made again around one, as
		// the operator would have made it. (envtest runs no garbage
		// collector, so deleting it leaves nothing else to go with it.)
		made := statefulSet()
		old := made.DeepCopy()
		old.ObjectMeta = metav1.ObjectMeta{
			Namespace: made.Namespace, Name: made.Name, Labels: made.Labels, Annotations: made.Annotations,
			OwnerReferences: made.OwnerReferences,
		}
		old.Status = appsv1.StatefulSetStatus{}
		old.Spec.VolumeClaimTemplates[0].Spec.Resources.Requests[corev1.ResourceStorage] = resource.MustParse("12Gi")
		Expect(k8sClient.Delete(ctx, made)).To(Succeed())
		Eventually(func() bool {
			return apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(made), &appsv1.StatefulSet{}))
		}).Should(BeTrue())
		Expect(k8sClient.Create(ctx, old)).To(Succeed())
		running := statefulSet()
		bootstrap := &corev1.Secret{}
		get(bootstrap, bootstrapName)
		tierA := bootstrap.Data[configFile]

		By("holding the pods as they are, naming the volume and what clears it")
		company = reconciled(company)
		runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
		Expect(runtimeReady.Status).To(Equal(metav1.ConditionFalse))
		Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonDataVolumeTooSmall))
		Expect(runtimeReady.Message).To(ContainSubstring("The data volume is 12Gi"))
		Expect(runtimeReady.Message).To(ContainSubstring("is 9663676416 bytes"))
		Expect(runtimeReady.Message).To(ContainSubstring("reserves 11274289151 bytes"))
		Expect(runtimeReady.Message).To(ContainSubstring("Grow the claim " + dataClaimName + " to at least 14Gi"))
		Expect(statefulSet().Spec.Template).To(Equal(running.Spec.Template), "the pods rolled onto a crewlet.yaml the engine refuses")
		get(bootstrap, bootstrapName)
		Expect(bootstrap.Data[configFile]).To(Equal(tierA), "the bootstrap Secret was rewritten")

		By("running them on the stream of the claim its owner grew, once the expansion lands")
		expandable := &storagev1.StorageClass{
			Name:                 "expandable-" + namespace,
			Provisioner:          "example.com/expandable",
			AllowVolumeExpansion: new(true),
		}
		Expect(k8sClient.Create(ctx, expandable)).To(Succeed())
		DeferCleanup(func() { Expect(k8sClient.Delete(ctx, expandable)).To(Succeed()) })
		claim := &corev1.PersistentVolumeClaim{
			Namespace: namespace,
			Name:      dataClaimName,
			Labels:    labelsFor(company, componentData),
			Spec: corev1.PersistentVolumeClaimSpec{
				StorageClassName: &expandable.Name,
				AccessModes:      []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
				Resources: corev1.VolumeResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("16Gi")},
				},
			},
		}
		Expect(k8sClient.Create(ctx, claim)).To(Succeed())
		claim.Status.Phase = corev1.ClaimBound
		claim.Status.Capacity = corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("16Gi")}
		Expect(k8sClient.Status().Update(ctx, claim)).To(Succeed())
		company = reconciled(company)
		Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonPodsNotReady))
		get(bootstrap, bootstrapName)
		Expect(string(bootstrap.Data[configFile])).To(ContainSubstring("store_max_bytes: 12884901888"),
			"the event stream is three quarters of the 16Gi the claim now has")
		Expect(statefulSet().Spec.VolumeClaimTemplates[0].Spec.Resources.Requests.Storage().String()).To(Equal("12Gi"),
			"the template stays as it was made")
	})

	It("rolls the pods when a value they read at start changes, and only then", func() {
		class := newClass()
		reconciled(newCompany(class.Name))
		hash := func() string { return statefulSet().Spec.Template.Annotations[BootstrapHashAnnotation] }
		before := hash()
		company := &crewletaiv1alpha1.Company{}
		get(company, companyName)

		By("labelling the keyring, which changes nothing the pods read")
		keyring := &corev1.Secret{}
		get(keyring, keyringName)
		keyring.Labels["backup.example.com/schedule"] = "daily"
		Expect(k8sClient.Update(ctx, keyring)).To(Succeed())
		reconciled(company)
		Expect(hash()).To(Equal(before), "a label rolled the pods")

		By("replacing the access token")
		replaced := "revoked-and-replaced-by-hand-" + strings.Repeat("r", 20)
		tokens := &corev1.Secret{}
		get(tokens, tokensName)
		tokens.Data[render.TokenAccess] = []byte(replaced)
		Expect(k8sClient.Update(ctx, tokens)).To(Succeed())
		reconciled(company)

		Expect(hash()).NotTo(Equal(before))
		access := &corev1.Secret{}
		get(access, accessName)
		Expect(string(access.Data[crewletaiv1alpha1.APIAccessTokenKey])).To(Equal(replaced))
	})

	It("names the operator the document's only writer under Enforce, and rolls the pods when that changes", func() {
		class := newClass()
		company := reconciled(newCompany(class.Name))
		Expect(company.Spec.Config.ManagementPolicy).To(Equal(crewletaiv1alpha1.ManagementPolicyEnforce), "the API's default")
		hash := func() string { return statefulSet().Spec.Template.Annotations[BootstrapHashAnnotation] }
		// writers is api.auth.company_writers in the crewlet.yaml the
		// pods start from, and the hash the pod template carries is of
		// that Secret.
		writers := func() []string {
			GinkgoHelper()
			bootstrap := &corev1.Secret{}
			get(bootstrap, bootstrapName)
			Expect(bootstrap.Data[configFile]).To(Equal(expectedBootstrap(company, class).YAML))
			Expect(hash()).To(Equal(hashOf(bootstrap.Data)))
			var tierA struct {
				API struct {
					Auth struct {
						CompanyWriters []string `json:"company_writers"`
					} `json:"auth"`
				} `json:"api"`
			}
			Expect(yaml.Unmarshal(bootstrap.Data[configFile], &tierA)).To(Succeed())
			return tierA.API.Auth.CompanyWriters
		}
		Expect(writers()).To(Equal([]string{render.TokenOperator}))
		enforced := hash()

		By("observing, which lets the engine's own users write and restarts the engine to say so")
		updateCompany(company, func(c *crewletaiv1alpha1.Company) {
			c.Spec.Config.ManagementPolicy = crewletaiv1alpha1.ManagementPolicyObserve
		})
		company = reconciled(company)
		Expect(writers()).To(BeEmpty())
		observed := hash()
		Expect(observed).NotTo(Equal(enforced))

		By("seeding, whose crewlet.yaml is Observe's, so the pods are left running")
		updateCompany(company, func(c *crewletaiv1alpha1.Company) {
			c.Spec.Config.ManagementPolicy = crewletaiv1alpha1.ManagementPolicySeed
		})
		company = reconciled(company)
		Expect(writers()).To(BeEmpty())
		Expect(hash()).To(Equal(observed))

		By("enforcing again")
		updateCompany(company, func(c *crewletaiv1alpha1.Company) {
			c.Spec.Config.ManagementPolicy = crewletaiv1alpha1.ManagementPolicyEnforce
		})
		company = reconciled(company)
		Expect(writers()).To(Equal([]string{render.TokenOperator}))
		Expect(hash()).To(Equal(enforced))
	})

	Context("the engine version", func() {
		overridable := func(c *crewletaiv1alpha1.EngineClass) { c.Spec.Engine.AllowVersionOverride = new(true) }
		version := func(v string) func(*crewletaiv1alpha1.Company) {
			return func(c *crewletaiv1alpha1.Company) { c.Spec.Runtime.Version = v }
		}

		It("refuses a downgrade below what the pods last ran ready, and keeps running that", func() {
			class := newClass(overridable)
			company := reconciled(newCompany(class.Name, version("v0.3.0")))
			Expect(engine(statefulSet()).Image).To(Equal("ghcr.io/crewlet/crewlet:v0.3.0"))
			rollOut()
			company = reconciled(company)
			Expect(company.Status.Engine.Version).To(Equal("v0.3.0"))

			updateCompany(company, version("v0.2.9"))
			company = reconciled(company)
			runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Status).To(Equal(metav1.ConditionFalse))
			Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonDowngradeRefused))
			Expect(runtimeReady.Message).To(ContainSubstring("v0.3.0"))
			Expect(engine(statefulSet()).Image).To(Equal("ghcr.io/crewlet/crewlet:v0.3.0"))

			updateCompany(company, version("v0.4.0"))
			company = reconciled(company)
			Expect(engine(statefulSet()).Image).To(Equal("ghcr.io/crewlet/crewlet:v0.4.0"))
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonPodsNotReady))
		})

		It("keeps the floor on the data volume claims when the status is lost", func() {
			class := newClass(overridable)
			company := reconciled(newCompany(class.Name, version("v0.3.0")))
			claim := &corev1.PersistentVolumeClaim{
				Namespace: namespace,
				Name:      dataClaimName,
				Labels:    labelsFor(company, componentData),
				Spec: corev1.PersistentVolumeClaimSpec{
					AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
					Resources: corev1.VolumeResourceRequirements{
						Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("16Gi")},
					},
				},
			}
			Expect(k8sClient.Create(ctx, claim)).To(Succeed())
			rollOut()
			company = reconciled(company)
			Expect(company.Status.Engine.Version).To(Equal("v0.3.0"))
			get(claim, claim.Name)
			Expect(claim.Annotations).To(HaveKeyWithValue(EngineVersionAnnotation, "v0.3.0"))

			By("losing the status, as a restore from a backup does")
			base := company.DeepCopy()
			company.Status.Engine = crewletaiv1alpha1.EngineStatus{}
			Expect(k8sClient.Status().Patch(ctx, company, client.MergeFrom(base))).To(Succeed())
			updateCompany(company, version("v0.2.9"))
			company = reconciled(company)
			runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonDowngradeRefused))
			Expect(runtimeReady.Message).To(ContainSubstring("v0.3.0"))
			Expect(engine(statefulSet()).Image).To(Equal("ghcr.io/crewlet/crewlet:v0.3.0"))
		})

		It("renders the data pods' crewlet.yaml for the image they run, a refused one aside", func() {
			const previousMinor = "ghcr.io/crewlet/crewlet:v1.0.4"
			class := newClass(overridable, func(c *crewletaiv1alpha1.EngineClass) { c.Spec.Engine.Image = previousMinor })
			company := reconciled(newCompany(class.Name))
			tokens := &corev1.Secret{}
			get(tokens, tokensName)
			operator := string(tokens.Data[render.TokenOperator])
			sum := sha256.Sum256([]byte(operator))
			bootstrap := &corev1.Secret{}
			get(bootstrap, bootstrapName)
			Expect(string(bootstrap.Data[configFile])).To(ContainSubstring("token: "+operator),
				"an engine before %s reads a token alone", render.ReadSince(render.KeyTokenSHA256))
			Expect(string(bootstrap.Data[configFile])).NotTo(ContainSubstring("token_sha256"))
			Expect(string(bootstrap.Data[configFile])).To(ContainSubstring("format: json"))

			By("moving the class to the next minor")
			updateClass(class, func(c *crewletaiv1alpha1.EngineClass) { c.Spec.Engine.Image = engineImageV110 })
			company = reconciled(company)
			rollOut()
			company = reconciled(company)
			Expect(company.Status.Engine.Version).To(Equal("v1.1.0"))
			get(bootstrap, bootstrapName)
			Expect(string(bootstrap.Data[configFile])).To(ContainSubstring("token_sha256: " + hex.EncodeToString(sum[:])))
			Expect(string(bootstrap.Data[configFile])).NotTo(ContainSubstring(operator))
			Expect(string(bootstrap.Data[configFile])).To(ContainSubstring("format: json"))

			By("asking for the earlier minor, which the data has moved past")
			updateCompany(company, version("v1.0.4"))
			company = reconciled(company)
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonDowngradeRefused))
			Expect(engine(statefulSet()).Image).To(Equal(engineImageV110))
			get(bootstrap, bootstrapName)
			Expect(string(bootstrap.Data[configFile])).NotTo(ContainSubstring(operator),
				"the pods keep running v1.1.0 and were given a crewlet.yaml for v1.0.4")
		})

		It("lets a version that never became ready be taken back", func() {
			class := newClass(overridable)
			company := reconciled(newCompany(class.Name, version("v0.3.0")))
			rollOut()
			reconciled(company)
			updateCompany(company, version("v0.9.0"))
			reconciled(company)
			updateCompany(company, version("v0.3.0"))
			company = reconciled(company)
			Expect(engine(statefulSet()).Image).To(Equal("ghcr.io/crewlet/crewlet:v0.3.0"))
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).NotTo(Equal(crewletaiv1alpha1.ReasonDowngradeRefused))
		})

		It("refuses a version the class does not let the Company choose", func() {
			class := newClass()
			company := reconciled(newCompany(class.Name, version("v0.3.0")))
			runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonVersionOverrideNotAllowed))
			absent(&appsv1.StatefulSet{}, dataName)
		})
	})

	Context("the platform's Secrets", func() {
		var platform string
		BeforeEach(func() {
			ns := &corev1.Namespace{GenerateName: "platform-"}
			Expect(k8sClient.Create(ctx, ns)).To(Succeed())
			platform = ns.Name
		})
		// ownObjectKeys gives the Company keys of its own for its class's
		// bucket, and ownBackupKeys for the one its backups are copied to.
		ownObjectKeys := func(c *crewletaiv1alpha1.Company) {
			c.Spec.Objects.CredentialsSecretRef = crewletaiv1alpha1.SecretReference{Name: objectsSecret}
		}
		ownBackupKeys := func(c *crewletaiv1alpha1.Company) {
			c.Spec.EngineBackup.CredentialsSecretRef = crewletaiv1alpha1.SecretReference{Name: backupsSecret}
		}
		copiesBackups := func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.EngineBackup.Offsite.S3 = crewletaiv1alpha1.S3BucketSettings{Region: "eu-west-1", Bucket: "tenants-backups"}
		}
		s3Class := func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Objects = crewletaiv1alpha1.ObjectSettings{
				Backend: crewletaiv1alpha1.ObjectBackendS3,
				S3: crewletaiv1alpha1.S3BucketSettings{
					Region: "eu-central-1", Bucket: "tenants",
				},
			}
			c.Spec.Telemetry = crewletaiv1alpha1.TelemetrySettings{
				OTLPEndpoint:     "https://otlp.example.com",
				HeadersSecretRef: crewletaiv1alpha1.NamespacedSecretKeyReference{Namespace: platform, Name: otlpSecret, Key: "headers"},
			}
			c.Spec.PodTemplate.Spec.Env = []crewletaiv1alpha1.ClassEnvVar{
				{Name: "PLATFORM_URL", Value: new("https://platform.example.com")},
				{Name: platformTokenVar, ValueFrom: crewletaiv1alpha1.NamespacedSecretValueSource{
					SecretKeyRef: crewletaiv1alpha1.NamespacedSecretKeyReference{Namespace: platform, Name: otlpSecret, Key: "token"},
				}},
			}
		}

		// Crewlet replaces every ${NAME} of its crewlet.yaml with a value of
		// the pod's environment, where a bucket's keys are written as they
		// are, so a key holding one would reach the bucket changed.
		DescribeTable("holds the pods back on a bucket's key holding a ${NAME} reference, naming the key", func(
			bucket func(*crewletaiv1alpha1.EngineClass), own func(*crewletaiv1alpha1.Company), secret, field, reason string,
		) {
			class := newClass(bucket)
			const referring = "s3${HOSTNAME}cr3t"
			keys := &corev1.Secret{Namespace: namespace, Name: secret, Data: map[string][]byte{
				crewletaiv1alpha1.S3AccessKeyIDKey: []byte("AKIA"), crewletaiv1alpha1.S3SecretAccessKeyKey: []byte(referring),
			}}
			Expect(k8sClient.Create(ctx, keys)).To(Succeed())
			company := reconciled(newCompany(class.Name, own))
			runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Reason).To(Equal(reason))
			Expect(runtimeReady.Message).To(ContainSubstring(namespace + "/" + secret + " (" + field + ")"))
			Expect(runtimeReady.Message).To(ContainSubstring(crewletaiv1alpha1.S3SecretAccessKeyKey))
			Expect(runtimeReady.Message).NotTo(ContainSubstring(crewletaiv1alpha1.S3AccessKeyIDKey))
			Expect(runtimeReady.Message).NotTo(ContainSubstring(referring), "the message carries the key's value")
			absent(&appsv1.StatefulSet{}, dataName)
			absent(&corev1.Secret{}, bootstrapName)

			By("starting the pods once the key holds none, and a '$' that is no reference is written as it is")
			keys.Data[crewletaiv1alpha1.S3SecretAccessKeyKey] = []byte("s3$HOSTNAME{cr3t}")
			Expect(k8sClient.Update(ctx, keys)).To(Succeed())
			company = reconciled(company)
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonPodsNotReady))
			bootstrap := &corev1.Secret{}
			get(bootstrap, bootstrapName)
			Expect(string(bootstrap.Data[configFile])).To(ContainSubstring("s3$HOSTNAME{cr3t}"))
		},
			Entry("of the files' bucket", func(c *crewletaiv1alpha1.EngineClass) {
				c.Spec.Objects = crewletaiv1alpha1.ObjectSettings{
					Backend: crewletaiv1alpha1.ObjectBackendS3,
					S3:      crewletaiv1alpha1.S3BucketSettings{Region: "eu-central-1", Bucket: "tenants"},
				}
			}, ownObjectKeys, objectsSecret, "spec.objects.credentialsSecretRef", crewletaiv1alpha1.ReasonObjectCredentialsInvalid),
			Entry("of the backups' bucket", copiesBackups, ownBackupKeys, backupsSecret,
				"spec.engineBackup.credentialsSecretRef", crewletaiv1alpha1.ReasonBackupCredentialsInvalid),
		)

		// A bucket the class sets none of reads no Secret, so a Company that
		// names one ahead of it is held back by nothing.
		It("reads no Secret for a bucket its class does not set", func() {
			company := reconciled(newCompany(newClass().Name, ownObjectKeys, ownBackupKeys))
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonPodsNotReady))
		})

		It("holds the pods back until the Secrets they read exist, then gives the pods their values", func() {
			class := newClass(s3Class, copiesBackups)
			company := reconciled(newCompany(class.Name, ownObjectKeys, ownBackupKeys))
			runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonSecretNotFound))
			Expect(runtimeReady.Message).To(ContainSubstring(platform + "/" + otlpSecret))
			Expect(runtimeReady.Message).To(ContainSubstring(namespace + "/" + objectsSecret))
			Expect(runtimeReady.Message).To(ContainSubstring(namespace + "/" + backupsSecret))
			absent(&appsv1.StatefulSet{}, dataName)
			absent(&corev1.Secret{}, bootstrapName)

			Expect(k8sClient.Create(ctx, &corev1.Secret{Namespace: namespace, Name: objectsSecret, Data: map[string][]byte{
				crewletaiv1alpha1.S3AccessKeyIDKey: []byte("AKIA"), crewletaiv1alpha1.S3SecretAccessKeyKey: []byte("s3cr3t"),
			}})).To(Succeed())
			Expect(k8sClient.Create(ctx, &corev1.Secret{Namespace: namespace, Name: backupsSecret, Data: map[string][]byte{
				crewletaiv1alpha1.S3AccessKeyIDKey: []byte("AKIB"), crewletaiv1alpha1.S3SecretAccessKeyKey: []byte("b4ckups"),
			}})).To(Succeed())
			Expect(k8sClient.Create(ctx, &corev1.Secret{Namespace: platform, Name: otlpSecret, Data: map[string][]byte{
				"headers": []byte("authorization=Bearer x"), "token": []byte("platform-token"),
			}})).To(Succeed())
			company = reconciled(company)

			By("writing each bucket's keys into crewlet.yaml, and the environment's values beside it")
			bootstrap := &corev1.Secret{}
			get(bootstrap, bootstrapName)
			ownedByCompany(bootstrap, company)
			Expect(bootstrap.Data).To(HaveLen(3))
			Expect(bootstrap.Data).To(HaveKeyWithValue("otlpHeaders", []byte("authorization=Bearer x")))
			Expect(bootstrap.Data).To(HaveKeyWithValue("env."+platformTokenVar, []byte("platform-token")))
			Expect(string(bootstrap.Data[configFile])).To(ContainSubstring("access_key_id: AKIA"))
			Expect(string(bootstrap.Data[configFile])).To(ContainSubstring("secret_access_key: s3cr3t"))
			Expect(string(bootstrap.Data[configFile])).To(ContainSubstring("access_key_id: AKIB"))
			Expect(string(bootstrap.Data[configFile])).To(ContainSubstring("secret_access_key: b4ckups"))

			fromBootstrap := func(key string) *corev1.EnvVarSource {
				return &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{Name: bootstrapName, Key: key}}
			}
			sts := statefulSet()
			Expect(engine(sts).Env).To(ContainElements(
				corev1.EnvVar{Name: "OTEL_EXPORTER_OTLP_ENDPOINT", Value: "https://otlp.example.com"},
				corev1.EnvVar{Name: "OTEL_EXPORTER_OTLP_HEADERS", ValueFrom: fromBootstrap("otlpHeaders")},
				corev1.EnvVar{Name: "PLATFORM_URL", Value: "https://platform.example.com"},
				corev1.EnvVar{Name: platformTokenVar, ValueFrom: fromBootstrap("env." + platformTokenVar)},
			))
			for _, e := range engine(sts).Env {
				Expect(e.Name).NotTo(HavePrefix("CREWLET_S3_"), "the object store's keys are in the engine's environment")
			}
			Expect(sts.Spec.Template.Annotations[BootstrapHashAnnotation]).To(Equal(hashOf(bootstrap.Data)))
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonPodsNotReady))

			By("rolling the pods when a platform value changes")
			before := sts.Spec.Template.Annotations[BootstrapHashAnnotation]
			headers := &corev1.Secret{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: platform, Name: otlpSecret}, headers)).To(Succeed())
			headers.Data["headers"] = []byte("authorization=Bearer y")
			Expect(k8sClient.Update(ctx, headers)).To(Succeed())
			reconciled(company)
			Expect(statefulSet().Spec.Template.Annotations[BootstrapHashAnnotation]).NotTo(Equal(before))

			By("handing the engine's sandboxes no address of it once the company has a public one")
			unexposed := engine(statefulSet()).Env
			updateClass(class, func(c *crewletaiv1alpha1.EngineClass) {
				c.Spec.Exposure.Webhooks = externalWebhooks()
			})
			updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.Exposure.PublicBaseURL = relayURL })
			reconciled(company)
			Expect(engine(statefulSet()).Env).To(Equal(unexposed),
				"a box exports its traces to its own pod's listener, which reads no public address")

			By("letting the Company's own variable replace the class's")
			updateCompany(company, func(c *crewletaiv1alpha1.Company) {
				c.Spec.Runtime.Env = []crewletaiv1alpha1.EnvVar{{Name: platformTokenVar, Value: new("mine")}}
			})
			reconciled(company)
			get(bootstrap, bootstrapName)
			Expect(bootstrap.Data).NotTo(HaveKey("env." + platformTokenVar))
			env := engine(statefulSet()).Env
			Expect(env).To(ContainElement(corev1.EnvVar{Name: platformTokenVar, Value: "mine"}))
			Expect(slices.ContainsFunc(env, func(e corev1.EnvVar) bool { return e.Name == platformTokenVar && e.ValueFrom != nil })).To(BeFalse())

			By("dropping the values when the class stops giving them")
			updateClass(class, func(c *crewletaiv1alpha1.EngineClass) {
				c.Spec.Objects = crewletaiv1alpha1.ObjectSettings{Backend: crewletaiv1alpha1.ObjectBackendNATS}
				c.Spec.Telemetry = crewletaiv1alpha1.TelemetrySettings{}
				c.Spec.PodTemplate.Spec.Env = nil
			})
			reconciled(company)
			get(bootstrap, bootstrapName)
			Expect(bootstrap.Data).To(HaveLen(1))
			Expect(string(bootstrap.Data[configFile])).NotTo(ContainSubstring("AKIA"))
		})

		It("maps a Secret to the Companies whose class or own buckets' keys read it, or whose keyring or tokens it is", func() {
			class := newClass(s3Class)
			newCompany(class.Name, ownObjectKeys, ownBackupKeys)
			companiesOf := func(secretNamespace, name string) []reconcile.Request {
				var got []reconcile.Request
				for _, req := range newReconciler().companiesOfSecret(ctx, &corev1.Secret{Namespace: secretNamespace, Name: name}) {
					if req.Namespace == namespace {
						got = append(got, req)
					}
				}
				return got
			}
			nimbus := reconcile.Request{Namespace: namespace, Name: companyName}
			Expect(companiesOf(platform, otlpSecret)).To(ConsistOf(nimbus))
			Expect(companiesOf(namespace, otlpSecret)).To(BeEmpty())
			Expect(companiesOf(namespace, tokensName)).To(ConsistOf(nimbus))
			Expect(companiesOf(namespace, keyringName)).To(ConsistOf(nimbus))
			Expect(companiesOf(namespace, operateName)).To(ConsistOf(nimbus))
			Expect(companiesOf(namespace, "nimbus-seed")).To(BeEmpty())
			updateCompany(&crewletaiv1alpha1.Company{Namespace: namespace, Name: companyName}, func(c *crewletaiv1alpha1.Company) {
				c.Spec.Founder = crewletaiv1alpha1.FounderSeed{
					Seat: "founder", InvitationSecretRef: crewletaiv1alpha1.SecretReference{Name: "nimbus-seed"},
				}
			})
			Eventually(func() []reconcile.Request { return companiesOf(namespace, "nimbus-seed") }).Should(ConsistOf(nimbus))
			Expect(companiesOf(namespace, objectsSecret)).To(ConsistOf(nimbus))
			Expect(companiesOf(namespace, backupsSecret)).To(ConsistOf(nimbus))
		})
	})

	Context("exposure", func() {
		gatewayWebhooks := func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Exposure.Webhooks = crewletaiv1alpha1.WebhookExposure{
				Mode: crewletaiv1alpha1.WebhookExposureGateway,
				Gateway: crewletaiv1alpha1.GatewayExposure{ParentRefs: []crewletaiv1alpha1.GatewayParentReference{
					{Namespace: gatewayNamespace, Name: publicGateway},
				}},
				Hostname: webhooksHostname,
			}
		}
		// accept stands in for the Gateway's controller.
		accept := func(name, gatewayNamespace, gateway string) {
			GinkgoHelper()
			route := &gatewayv1.HTTPRoute{}
			get(route, name)
			route.Status.Parents = []gatewayv1.RouteParentStatus{{
				ParentRef:      gatewayv1.ParentReference{Namespace: new(gatewayv1.Namespace(gatewayNamespace)), Name: gatewayv1.ObjectName(gateway)},
				ControllerName: "example.com/gateway-controller",
				Conditions: []metav1.Condition{{
					Type: string(gatewayv1.RouteConditionAccepted), Status: metav1.ConditionTrue, Reason: "Accepted",
					Message: "Accepted.", LastTransitionTime: metav1.Now(), ObservedGeneration: route.Generation,
				}},
			}}
			Expect(k8sClient.Status().Update(ctx, route)).To(Succeed())
		}

		It("routes the class's Gateways to the engine's public listener alone", func() {
			class := newClass(gatewayWebhooks)
			company := reconciled(newCompany(class.Name))
			host := string(company.UID) + ".hooks.example.com"

			route := &gatewayv1.HTTPRoute{}
			get(route, webhooksRoute)
			ownedByCompany(route, company)
			Expect(route.Spec.Hostnames).To(Equal([]gatewayv1.Hostname{gatewayv1.Hostname(host)}))
			Expect(route.Spec.ParentRefs).To(HaveLen(1))
			Expect(string(*route.Spec.ParentRefs[0].Namespace)).To(Equal(gatewayNamespace))
			Expect(string(route.Spec.ParentRefs[0].Name)).To(Equal(publicGateway))
			Expect(route.Spec.Rules).To(HaveLen(1))
			Expect(route.Spec.Rules[0].Matches).To(HaveLen(1))
			Expect(*route.Spec.Rules[0].Matches[0].Path.Type).To(Equal(gatewayv1.PathMatchPathPrefix))
			Expect(*route.Spec.Rules[0].Matches[0].Path.Value).To(Equal("/"),
				"the public listener draws the line between public routes and the rest")
			Expect(route.Spec.Rules[0].BackendRefs).To(HaveLen(1))
			Expect(string(route.Spec.Rules[0].BackendRefs[0].Name)).To(Equal(engineName))
			Expect(*route.Spec.Rules[0].BackendRefs[0].Port).To(Equal(gatewayv1.PortNumber(8081)),
				"the webhooks' route reaches the admin API's port")

			Expect(company.Status.Endpoints.PublicBaseURL).To(Equal("https://" + host))
			exposed := condition(company, crewletaiv1alpha1.ConditionExposed)
			Expect(exposed.Status).To(Equal(metav1.ConditionFalse))
			Expect(exposed.Reason).To(Equal(crewletaiv1alpha1.ReasonRouteNotAccepted))

			By("admitting the Gateway's namespace to the public port, and not to the API's")
			policy := &networkingv1.NetworkPolicy{}
			get(policy, engineName)
			Expect(ingressRules(policy)).To(ContainElement(fromNamespaces(8081, gatewayNamespace)))
			Expect(ingressRules(policy)).NotTo(ContainElement(fromNamespaces(8080, gatewayNamespace)))
			Expect(ingressRules(policy)).To(HaveLen(2), "the operator to the API port, the Gateway to the public port")

			accept(webhooksRoute, gatewayNamespace, publicGateway)
			company = reconciled(company)
			exposed = condition(company, crewletaiv1alpha1.ConditionExposed)
			Expect(exposed.Status).To(Equal(metav1.ConditionTrue))
			Expect(exposed.Reason).To(Equal(crewletaiv1alpha1.ReasonRouteAccepted))
			Expect(company.Status.Endpoints.ExposedAPI).To(BeEmpty())
		})

		It("moves the route to an Ingress when the class does", func() {
			class := newClass(gatewayWebhooks)
			company := reconciled(newCompany(class.Name, func(c *crewletaiv1alpha1.Company) {
				c.Spec.Exposure.PublicBaseURL = "https://hooks.nimbus.example.com"
			}))
			Expect(company.Status.Endpoints.PublicBaseURL).To(Equal("https://hooks.nimbus.example.com"))

			updateClass(class, func(c *crewletaiv1alpha1.EngineClass) {
				ingress := &crewletaiv1alpha1.IngressExposure{
					ClassName:            "nginx",
					Annotations:          map[string]string{"cert-manager.io/cluster-issuer": "public"},
					ControllerNamespaces: []string{"ingress-nginx"},
				}
				ingress.TLS.SecretName = "{{name}}-webhooks-tls"
				c.Spec.Exposure.Webhooks = crewletaiv1alpha1.WebhookExposure{
					Mode: crewletaiv1alpha1.WebhookExposureIngress, Ingress: ingress, Hostname: "{{name}}.{{namespace}}.hooks.example.com",
				}
			})
			company = reconciled(company)
			absent(&gatewayv1.HTTPRoute{}, webhooksRoute)

			host := "nimbus." + namespace + ".hooks.example.com"
			ingress := &networkingv1.Ingress{}
			get(ingress, webhooksRoute)
			ownedByCompany(ingress, company)
			Expect(ingress.Annotations).To(HaveKeyWithValue("cert-manager.io/cluster-issuer", "public"))
			Expect(*ingress.Spec.IngressClassName).To(Equal("nginx"))
			Expect(ingress.Spec.TLS).To(Equal([]networkingv1.IngressTLS{{Hosts: []string{host}, SecretName: "nimbus-webhooks-tls"}}))
			prefix := networkingv1.PathTypePrefix
			Expect(ingress.Spec.Rules).To(Equal([]networkingv1.IngressRule{{
				Host: host,
				HTTP: &networkingv1.HTTPIngressRuleValue{
					Paths: []networkingv1.HTTPIngressPath{{
						Path: "/", PathType: &prefix,
						Backend: networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{
							Name: engineName, Port: networkingv1.ServiceBackendPort{Number: 8081},
						}},
					}},
				},
			}}))
			// The Company's own address still wins over the class's host name.
			Expect(company.Status.Endpoints.PublicBaseURL).To(Equal("https://hooks.nimbus.example.com"))
			Expect(condition(company, crewletaiv1alpha1.ConditionExposed).Reason).To(Equal(crewletaiv1alpha1.ReasonRouteNotAccepted))

			policy := &networkingv1.NetworkPolicy{}
			get(policy, engineName)
			Expect(ingressRules(policy)).To(ContainElement(fromNamespaces(8081, "ingress-nginx")))
			Expect(ingressRules(policy)).NotTo(ContainElement(fromNamespaces(8081, gatewayNamespace)), "the Gateway's namespace outlived its route")
			Expect(ingressRules(policy)).NotTo(ContainElement(fromNamespaces(8080, "ingress-nginx")))

			// The Ingress controller publishes the address it serves on.
			ingress.Status.LoadBalancer.Ingress = []networkingv1.IngressLoadBalancerIngress{{IP: "203.0.113.10"}}
			Expect(k8sClient.Status().Update(ctx, ingress)).To(Succeed())
			company = reconciled(company)
			Expect(condition(company, crewletaiv1alpha1.ConditionExposed).Reason).To(Equal(crewletaiv1alpha1.ReasonRouteAccepted))
		})

		It("needs the Company's address when webhooks are forwarded from outside", func() {
			class := newClass(func(c *crewletaiv1alpha1.EngineClass) {
				c.Spec.Exposure.Webhooks = externalWebhooks()
			})
			company := reconciled(newCompany(class.Name))
			exposed := condition(company, crewletaiv1alpha1.ConditionExposed)
			Expect(exposed.Status).To(Equal(metav1.ConditionFalse))
			Expect(exposed.Reason).To(Equal(crewletaiv1alpha1.ReasonPublicBaseURLMissing))
			Expect(condition(company, crewletaiv1alpha1.ConditionReady).Reason).NotTo(Equal(crewletaiv1alpha1.ReasonAvailable))

			By("taking the address once stated, without a trailing '/', as the engine drops it from the base of its own addresses")
			updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.Exposure.PublicBaseURL = relayURL + "//" })
			company = reconciled(company)
			exposed = condition(company, crewletaiv1alpha1.ConditionExposed)
			Expect(exposed.Status).To(Equal(metav1.ConditionTrue))
			Expect(exposed.Reason).To(Equal(crewletaiv1alpha1.ReasonNoRoutes))
			Expect(company.Status.Endpoints.PublicBaseURL).To(Equal(relayURL))
			absent(&gatewayv1.HTTPRoute{}, webhooksRoute)
			absent(&networkingv1.Ingress{}, webhooksRoute)

			By("admitting the class's forwarders to the public port, and to nothing else")
			policy := &networkingv1.NetworkPolicy{}
			get(policy, engineName)
			Expect(ingressRules(policy)).To(ContainElement(
				"TCP/8081 from pods {app=cloudflared} in namespaces {kubernetes.io/metadata.name=tunnel}"))
			Expect(ingressRules(policy)).NotTo(ContainElement(
				"TCP/8080 from pods {app=cloudflared} in namespaces {kubernetes.io/metadata.name=tunnel}"), "a forwarder reaches the admin API")
			for _, rule := range ingressRules(policy) {
				if strings.HasPrefix(rule, "TCP/8081 ") {
					Expect(rule).To(Equal("TCP/8081 from pods {app=cloudflared} in namespaces {kubernetes.io/metadata.name=tunnel}"),
						"the public port admits more than the forwarders")
				}
			}
		})

		It("routes the whole API through an internal Gateway and reports its HTTPS address", func() {
			Expect(k8sClient.Create(ctx, &gatewayv1.Gateway{
				Namespace: namespace,
				Name:      internalGateway,
				Spec: gatewayv1.GatewaySpec{
					GatewayClassName: internalGateway,
					Listeners: []gatewayv1.Listener{{
						Name: "https", Port: 443, Protocol: gatewayv1.HTTPSProtocolType,
						TLS: &gatewayv1.ListenerTLSConfig{CertificateRefs: []gatewayv1.SecretObjectReference{{Name: "internal-tls"}}},
					}},
				},
			})).To(Succeed())
			class := newClass(func(c *crewletaiv1alpha1.EngineClass) {
				c.Spec.Exposure.API = crewletaiv1alpha1.APIExposure{
					Mode:     crewletaiv1alpha1.APIExposureGateway,
					Gateway:  crewletaiv1alpha1.GatewayExposure{ParentRefs: []crewletaiv1alpha1.GatewayParentReference{{Name: internalGateway}}},
					Hostname: "{{uid}}.api.internal.example.com",
				}
			})
			company := reconciled(newCompany(class.Name))
			route := &gatewayv1.HTTPRoute{}
			get(route, "nimbus-api")
			Expect(*route.Spec.Rules[0].Matches[0].Path.Value).To(Equal("/"))
			Expect(*route.Spec.Rules[0].BackendRefs[0].Port).To(Equal(gatewayv1.PortNumber(8080)))
			By("answering the engine's operate routes at the Gateway, never forwarding them")
			Expect(route.Spec.Rules).To(HaveLen(2))
			Expect(*route.Spec.Rules[1].Matches[0].Path.Type).To(Equal(gatewayv1.PathMatchPathPrefix))
			Expect(*route.Spec.Rules[1].Matches[0].Path.Value).To(Equal("/operate/"))
			Expect(route.Spec.Rules[1].BackendRefs).To(BeEmpty())
			apiURL := "https://" + string(company.UID) + ".api.internal.example.com"
			Expect(company.Status.Endpoints.ExposedAPI).To(BeEmpty(), "set before the route was accepted")
			Expect(company.Status.Endpoints.DashboardBaseURL).To(Equal(apiURL),
				"the dashboard's address is the class's and the Gateway's, and does not wait for the route to be accepted")

			By("admitting the internal Gateway's namespace to the API port, and not to the public port")
			policy := &networkingv1.NetworkPolicy{}
			get(policy, engineName)
			Expect(ingressRules(policy)).To(ContainElement(fromNamespaces(8080, namespace)))
			Expect(ingressRules(policy)).NotTo(ContainElement(fromNamespaces(8081, namespace)))

			accept("nimbus-api", namespace, internalGateway)
			company = reconciled(company)
			Expect(company.Status.Endpoints.ExposedAPI).To(Equal(apiURL))
			Expect(company.Status.Endpoints.DashboardBaseURL).To(Equal(apiURL), "people reach the dashboard where the API is routed")
			exposed := condition(company, crewletaiv1alpha1.ConditionExposed)
			Expect(exposed.Reason).To(Equal(crewletaiv1alpha1.ReasonRouteAccepted))
			Expect(exposed.Message).NotTo(ContainSubstring("no link"))

			By("keeping the dashboard's address while the Gateway withdraws its acceptance")
			route = &gatewayv1.HTTPRoute{}
			get(route, "nimbus-api")
			route.Status.Parents[0].Conditions[0].Status = metav1.ConditionFalse
			route.Status.Parents[0].Conditions[0].Reason = "Pending"
			Expect(k8sClient.Status().Update(ctx, route)).To(Succeed())
			company = reconciled(company)
			Expect(company.Status.Endpoints.ExposedAPI).To(BeEmpty(), "a route no longer accepted still reads as exposed")
			Expect(company.Status.Endpoints.DashboardBaseURL).To(Equal(apiURL),
				"a flip of the route's acceptance changed the address rendered into the company document")

			By("telling the engine the route's address, which it reads at start")
			tierA := func() string {
				GinkgoHelper()
				bootstrap := &corev1.Secret{}
				get(bootstrap, bootstrapName)
				return string(bootstrap.Data[configFile])
			}
			hash := func() string { return statefulSet().Spec.Template.Annotations[BootstrapHashAnnotation] }
			Expect(tierA()).To(ContainSubstring("external_url: " + apiURL + "\n"))
			Expect(tierA()).NotTo(ContainSubstring("allowed_origins"))
			before := hash()

			By("taking the Company's own dashboard address over the route's, without its trailing '/'")
			updateCompany(company, func(c *crewletaiv1alpha1.Company) {
				c.Spec.Exposure.DashboardBaseURL = "https://crewlet.sso.example.com/nimbus/"
			})
			company = reconciled(company)
			Expect(company.Status.Endpoints.DashboardBaseURL).To(Equal("https://crewlet.sso.example.com/nimbus"))

			By("restarting the engine on it, with the route still an origin people reach it on")
			Expect(tierA()).To(ContainSubstring("external_url: https://crewlet.sso.example.com/nimbus\n"))
			Expect(tierA()).To(ContainSubstring("allowed_origins:\n    - " + apiURL + "\n"))
			Expect(hash()).NotTo(Equal(before), "a new address the engine reads only at start rolled no pod")
		})

		Context("webhooks on the API's host", func() {
			const (
				apiRoute = "nimbus-api"
				// apiCertificate is the API Ingress's TLS Secret apiIngress names.
				apiCertificate = "nimbus-api-tls"
				otherGateway   = "second"
				// namedHost is a host name template without {{uid}}, which a
				// kept host can meet once a template changes.
				namedHost = "{{name}}.{{namespace}}.example.com"
				// renamedHost is the template a class moves the API's host to.
				renamedHost = "{{uid}}.renamed.example.com"
			)
			// apiIngress routes the API through an Ingress with TLS.
			apiIngress := func() *crewletaiv1alpha1.IngressExposure {
				ingress := &crewletaiv1alpha1.IngressExposure{ClassName: "nginx", ControllerNamespaces: []string{"ingress-nginx"}}
				ingress.TLS.SecretName = "{{name}}-api-tls"
				return ingress
			}
			// httpsGateway creates an HTTPS Gateway of the name in the spec's
			// namespace.
			httpsGateway := func(name string) {
				GinkgoHelper()
				Expect(k8sClient.Create(ctx, &gatewayv1.Gateway{
					Namespace: namespace,
					Name:      name,
					Spec: gatewayv1.GatewaySpec{
						GatewayClassName: internalGateway,
						Listeners: []gatewayv1.Listener{{
							Name: "public", Port: 443, Protocol: gatewayv1.HTTPSProtocolType,
							TLS: &gatewayv1.ListenerTLSConfig{CertificateRefs: []gatewayv1.SecretObjectReference{{Name: "public-tls"}}},
						}},
					},
				})).To(Succeed())
			}
			// apiHostClassOn creates a class, named after the spec's namespace
			// and the suffix, that routes the API through the Gateway on the
			// host name template and takes the webhooks on its host.
			apiHostClassOn := func(suffix, gateway, hostname string) *crewletaiv1alpha1.EngineClass {
				GinkgoHelper()
				return newClass(func(c *crewletaiv1alpha1.EngineClass) {
					c.Name += suffix
					c.Spec.Exposure.API = crewletaiv1alpha1.APIExposure{
						Mode:     crewletaiv1alpha1.APIExposureGateway,
						Gateway:  crewletaiv1alpha1.GatewayExposure{ParentRefs: []crewletaiv1alpha1.GatewayParentReference{{Name: gateway}}},
						Hostname: hostname,
					}
					c.Spec.Exposure.Webhooks = crewletaiv1alpha1.WebhookExposure{Mode: crewletaiv1alpha1.WebhookExposureAPIHost}
				})
			}
			// apiHostClass routes the API through an HTTPS Gateway in the
			// spec's namespace on {{uid}}.example.com.
			apiHostClass := func() *crewletaiv1alpha1.EngineClass {
				GinkgoHelper()
				httpsGateway(internalGateway)
				return apiHostClassOn("", internalGateway, "{{uid}}.example.com")
			}
			// companyNamed creates a Company of the name that runs with the
			// class.
			companyNamed := func(name, class string) *crewletaiv1alpha1.Company {
				GinkgoHelper()
				company := &crewletaiv1alpha1.Company{
					Namespace: namespace,
					Name:      name,
					Spec:      crewletaiv1alpha1.CompanySpec{CompanyName: name, EngineClassName: class},
				}
				Expect(k8sClient.Create(ctx, company)).To(Succeed())
				return company
			}
			// webhookRoutesOn names the HTTPRoutes that send /webhooks/ of the
			// host anywhere.
			webhookRoutesOn := func(host string) []string {
				GinkgoHelper()
				routes := &gatewayv1.HTTPRouteList{}
				Expect(k8sClient.List(ctx, routes, client.InNamespace(namespace))).To(Succeed())
				var names []string
				for i := range routes.Items {
					route := &routes.Items[i]
					if !slices.Contains(route.Spec.Hostnames, gatewayv1.Hostname(host)) {
						continue
					}
					for _, rule := range route.Spec.Rules {
						for _, match := range rule.Matches {
							if match.Path != nil && match.Path.Value != nil && *match.Path.Value == render.WebhookPrefix {
								names = append(names, route.Name)
							}
						}
					}
				}
				return names
			}
			// exposed reconciles a Company under a class that takes the webhooks
			// on the API's host until its status is written: the reconcile that
			// records its host writes the record on its own first, so its status
			// write conflicts, and the next one writes it.
			exposed := func(company *crewletaiv1alpha1.Company) *crewletaiv1alpha1.Company {
				GinkgoHelper()
				reconciled(company)
				return reconciled(company)
			}
			// inUse expects the Company held back from the host its webhooks
			// would be routed on, without the holder named to it.
			inUse := func(company *crewletaiv1alpha1.Company) {
				GinkgoHelper()
				exposed := condition(company, crewletaiv1alpha1.ConditionExposed)
				Expect(exposed.Status).To(Equal(metav1.ConditionFalse))
				Expect(exposed.Reason).To(Equal(crewletaiv1alpha1.ReasonWebhooksHostInUse))
				Expect(exposed.Message).NotTo(ContainSubstring(companyName), "the holder is named to a Company that may be another tenant's")
				Expect(company.Status.Endpoints.WebhooksHost).To(BeEmpty())
				Expect(company.Status.Endpoints.PublicBaseURL).To(BeEmpty())
				absent(&gatewayv1.HTTPRoute{}, company.Name+"-webhooks")
			}
			// publicURL is api.public.external_url in the data pod's
			// crewlet.yaml.
			publicURL := func() string {
				GinkgoHelper()
				bootstrap := &corev1.Secret{}
				get(bootstrap, bootstrapName)
				var tierA struct {
					API struct {
						Public struct {
							ExternalURL string `json:"external_url"`
						} `json:"public"`
					} `json:"api"`
				}
				Expect(yaml.Unmarshal(bootstrap.Data[configFile], &tierA)).To(Succeed())
				return tierA.API.Public.ExternalURL
			}
			hostnames := func(name string) []gatewayv1.Hostname {
				GinkgoHelper()
				route := &gatewayv1.HTTPRoute{}
				get(route, name)
				return route.Spec.Hostnames
			}
			prefix := networkingv1.PathTypePrefix
			ingressPath := func(path string, port int32) networkingv1.HTTPIngressPath {
				return networkingv1.HTTPIngressPath{
					Path: path, PathType: &prefix,
					Backend: networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{
						Name: engineName, Port: networkingv1.ServiceBackendPort{Number: port},
					}},
				}
			}

			It("routes /webhooks/ of the API's host to the public listener, and keeps that host when the API's moves", func() {
				class := apiHostClass()
				company := exposed(newCompany(class.Name))
				host := string(company.UID) + ".example.com"

				By("sending /webhooks/ alone to the public listener, on a route of its own beside the API's")
				route := &gatewayv1.HTTPRoute{}
				get(route, webhooksRoute)
				ownedByCompany(route, company)
				Expect(route.Spec.Hostnames).To(Equal([]gatewayv1.Hostname{gatewayv1.Hostname(host)}))
				Expect(route.Spec.ParentRefs).To(HaveLen(1))
				Expect(string(route.Spec.ParentRefs[0].Name)).To(Equal(internalGateway), "the webhooks left the API's Gateway")
				Expect(route.Spec.Rules).To(HaveLen(1))
				Expect(*route.Spec.Rules[0].Matches[0].Path.Type).To(Equal(gatewayv1.PathMatchPathPrefix))
				Expect(*route.Spec.Rules[0].Matches[0].Path.Value).To(Equal("/webhooks/"),
					"a box's routes on the public listener were routed beside the webhooks")
				Expect(*route.Spec.Rules[0].BackendRefs[0].Port).To(Equal(gatewayv1.PortNumber(8081)))
				api := &gatewayv1.HTTPRoute{}
				get(api, apiRoute)
				Expect(api.Spec.Hostnames).To(Equal([]gatewayv1.Hostname{gatewayv1.Hostname(host)}))
				Expect(*api.Spec.Rules[0].Matches[0].Path.Value).To(Equal("/"))
				Expect(*api.Spec.Rules[0].BackendRefs[0].Port).To(Equal(gatewayv1.PortNumber(8080)))
				Expect(company.Status.Endpoints.WebhooksHost).To(Equal(host))
				Expect(company.Status.Endpoints.PublicBaseURL).To(Equal("https://" + host))
				Expect(publicURL()).To(Equal("https://" + host))

				By("admitting the API Gateway's namespace to the public port as well as the API's")
				policy := &networkingv1.NetworkPolicy{}
				get(policy, engineName)
				Expect(ingressRules(policy)).To(ContainElements(fromNamespaces(8080, namespace), fromNamespaces(8081, namespace)))

				accept(webhooksRoute, namespace, internalGateway)
				accept(apiRoute, namespace, internalGateway)
				company = reconciled(company)
				Expect(condition(company, crewletaiv1alpha1.ConditionExposed).Reason).To(Equal(crewletaiv1alpha1.ReasonRouteAccepted))

				By("keeping the first host's webhooks and the public address when the class moves the API's host")
				moved := string(company.UID) + ".renamed.example.com"
				updateClass(class, func(c *crewletaiv1alpha1.EngineClass) { c.Spec.Exposure.API.Hostname = renamedHost })
				company = reconciled(company)
				Expect(hostnames(apiRoute)).To(Equal([]gatewayv1.Hostname{gatewayv1.Hostname(moved)}))
				Expect(hostnames(webhooksRoute)).To(Equal([]gatewayv1.Hostname{gatewayv1.Hostname(host)}),
					"the address vendors were given lost its route")
				Expect(company.Status.Endpoints.DashboardBaseURL).To(Equal("https://" + moved))
				Expect(company.Status.Endpoints.WebhooksHost).To(Equal(host))
				Expect(company.Status.Endpoints.PublicBaseURL).To(Equal("https://" + host))
				Expect(publicURL()).To(Equal("https://"+host), "the engine was told a public address vendors were never given")

				By("routing the first host again after its route is deleted")
				Expect(k8sClient.Delete(ctx, route)).To(Succeed())
				reconciled(company)
				Expect(hostnames(webhooksRoute)).To(Equal([]gatewayv1.Hostname{gatewayv1.Hostname(host)}))

				By("keeping the first host in the API's Ingress, with a certificate of its own, when the class moves to an Ingress")
				updateClass(class, func(c *crewletaiv1alpha1.EngineClass) {
					c.Spec.Exposure.API = crewletaiv1alpha1.APIExposure{
						Mode: crewletaiv1alpha1.APIExposureIngress, Ingress: apiIngress(), Hostname: renamedHost,
					}
				})
				company = reconciled(company)
				absent(&gatewayv1.HTTPRoute{}, webhooksRoute)
				absent(&gatewayv1.HTTPRoute{}, apiRoute)
				absent(&networkingv1.Ingress{}, webhooksRoute)
				ingress := &networkingv1.Ingress{}
				get(ingress, apiRoute)
				Expect(ingress.Spec.Rules).To(Equal([]networkingv1.IngressRule{
					{Host: moved, HTTP: &networkingv1.HTTPIngressRuleValue{Paths: []networkingv1.HTTPIngressPath{ingressPath("/", 8080)}}},
					{Host: host, HTTP: &networkingv1.HTTPIngressRuleValue{Paths: []networkingv1.HTTPIngressPath{ingressPath("/webhooks/", 8081)}}},
				}))
				Expect(ingress.Spec.TLS).To(Equal([]networkingv1.IngressTLS{
					{Hosts: []string{moved}, SecretName: apiCertificate},
					{Hosts: []string{host}, SecretName: apiCertificate + "-webhooks"},
				}))
				Expect(company.Status.Endpoints.PublicBaseURL).To(Equal("https://" + host))
				get(policy, engineName)
				Expect(ingressRules(policy)).To(ContainElement(fromNamespaces(8081, "ingress-nginx")))
				Expect(ingressRules(policy)).NotTo(ContainElement(fromNamespaces(8081, namespace)), "the Gateway's namespace outlived its route")

				By("keeping the record, unrouted, when the class stops taking webhooks on the API's host")
				updateClass(class, func(c *crewletaiv1alpha1.EngineClass) {
					c.Spec.Exposure.Webhooks = crewletaiv1alpha1.WebhookExposure{Mode: crewletaiv1alpha1.WebhookExposureNone}
				})
				company = reconciled(company)
				Expect(company.Status.Endpoints.WebhooksHost).To(Equal(host))
				Expect(company.Status.Endpoints.PublicBaseURL).To(BeEmpty())
				get(ingress, apiRoute)
				Expect(ingress.Spec.Rules).To(Equal([]networkingv1.IngressRule{
					{Host: moved, HTTP: &networkingv1.HTTPIngressRuleValue{Paths: []networkingv1.HTTPIngressPath{ingressPath("/", 8080)}}},
				}))
				Expect(ingress.Spec.TLS).To(Equal([]networkingv1.IngressTLS{{Hosts: []string{moved}, SecretName: apiCertificate}}))

				By("routing the same host when the class takes the webhooks on the API's host again")
				updateClass(class, func(c *crewletaiv1alpha1.EngineClass) {
					c.Spec.Exposure.Webhooks = crewletaiv1alpha1.WebhookExposure{Mode: crewletaiv1alpha1.WebhookExposureAPIHost}
				})
				company = reconciled(company)
				Expect(company.Status.Endpoints.WebhooksHost).To(Equal(host))
				Expect(company.Status.Endpoints.PublicBaseURL).To(Equal("https://" + host))
				get(ingress, apiRoute)
				Expect(ingress.Spec.Rules).To(Equal([]networkingv1.IngressRule{
					{Host: moved, HTTP: &networkingv1.HTTPIngressRuleValue{Paths: []networkingv1.HTTPIngressPath{ingressPath("/", 8080)}}},
					{Host: host, HTTP: &networkingv1.HTTPIngressRuleValue{Paths: []networkingv1.HTTPIngressPath{ingressPath("/webhooks/", 8081)}}},
				}))
			})

			It("keeps the record through a status write that conflicts, and through a stale read", func() {
				class := apiHostClass()
				company := newCompany(class.Name)

				By("recording the host on a write of its own, which a status write that conflicts leaves")
				watching, err := client.NewWithWatch(cfg, client.Options{Scheme: k8sClient.Scheme()})
				Expect(err).NotTo(HaveOccurred())
				conflicting := newReconciler()
				conflicting.Client = interceptor.NewClient(watching, interceptor.Funcs{
					SubResourcePatch: func(ctx context.Context, c client.Client, sub string, obj client.Object, patch client.Patch, opts ...client.SubResourcePatchOption) error {
						if _, ok := obj.(*crewletaiv1alpha1.Company); ok && patch.Type() == types.MergePatchType {
							return apierrors.NewConflict(crewletaiv1alpha1.GroupVersion.WithResource("companies").GroupResource(), obj.GetName(), errors.New("the object has been modified"))
						}
						return c.SubResource(sub).Patch(ctx, obj, patch, opts...)
					},
				})
				reconcileWith(conflicting, company)
				got := &crewletaiv1alpha1.Company{}
				get(got, companyName)
				host := string(got.UID) + ".example.com"
				Expect(got.Status.Endpoints.WebhooksHost).To(Equal(host))
				Expect(got.Status.Endpoints.PublicBaseURL).To(BeEmpty(), "the status write was not refused")

				By("keeping it when the Company is read without it after the API's host moved")
				stale := got.DeepCopy()
				stale.Status.Endpoints.WebhooksHost = ""
				updateClass(class, func(c *crewletaiv1alpha1.EngineClass) {
					c.Spec.Exposure.API.Hostname = renamedHost
				})
				fed := newReconciler()
				fed.Client = interceptor.NewClient(watching, interceptor.Funcs{
					Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
						if into, ok := obj.(*crewletaiv1alpha1.Company); ok && key == client.ObjectKeyFromObject(stale) {
							stale.DeepCopyInto(into)
							return nil
						}
						return c.Get(ctx, key, obj, opts...)
					},
				})
				reconcileWith(fed, company)
				get(got, companyName)
				Expect(got.Status.Endpoints.WebhooksHost).To(Equal(host))
				Expect(hostnames(webhooksRoute)).To(Equal([]gatewayv1.Hostname{gatewayv1.Hostname(host)}))
				Expect(publicURL()).To(Equal("https://" + host))
			})

			It("sends /webhooks/ of an API Ingress's own host to the public listener", func() {
				class := newClass(func(c *crewletaiv1alpha1.EngineClass) {
					c.Spec.Exposure.API = crewletaiv1alpha1.APIExposure{
						Mode: crewletaiv1alpha1.APIExposureIngress, Ingress: apiIngress(), Hostname: "{{uid}}.example.com",
					}
					c.Spec.Exposure.Webhooks = crewletaiv1alpha1.WebhookExposure{Mode: crewletaiv1alpha1.WebhookExposureAPIHost}
				})
				company := exposed(newCompany(class.Name))
				host := string(company.UID) + ".example.com"
				ingress := &networkingv1.Ingress{}
				get(ingress, apiRoute)
				Expect(ingress.Spec.Rules).To(Equal([]networkingv1.IngressRule{{
					Host: host,
					HTTP: &networkingv1.HTTPIngressRuleValue{Paths: []networkingv1.HTTPIngressPath{
						ingressPath("/webhooks/", 8081), ingressPath("/", 8080),
					}},
				}}))
				Expect(ingress.Spec.TLS).To(Equal([]networkingv1.IngressTLS{{Hosts: []string{host}, SecretName: apiCertificate}}))
				absent(&networkingv1.Ingress{}, webhooksRoute)
				absent(&gatewayv1.HTTPRoute{}, webhooksRoute)
				Expect(company.Status.Endpoints.PublicBaseURL).To(Equal("https://" + host))
			})

			It("keeps the first host when the Company moves to another class that takes webhooks on the API's host", func() {
				class := apiHostClass()
				company := exposed(newCompany(class.Name))
				host := string(company.UID) + ".example.com"

				By("routing it on the other class's Gateways")
				httpsGateway(otherGateway)
				second := apiHostClassOn("-b", otherGateway, "{{uid}}.second.example.com")
				updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.EngineClassName = second.Name })
				company = reconciled(company)
				route := &gatewayv1.HTTPRoute{}
				get(route, webhooksRoute)
				Expect(route.Spec.Hostnames).To(Equal([]gatewayv1.Hostname{gatewayv1.Hostname(host)}))
				Expect(route.Spec.ParentRefs).To(ConsistOf(HaveField("Name", gatewayv1.ObjectName(otherGateway))))
				Expect(hostnames(apiRoute)).To(Equal([]gatewayv1.Hostname{gatewayv1.Hostname(string(company.UID) + ".second.example.com")}))
				Expect(company.Status.Endpoints.WebhooksHost).To(Equal(host))
				Expect(publicURL()).To(Equal("https://" + host))

				By("routing it in the API's Ingress of the next class")
				third := newClass(func(c *crewletaiv1alpha1.EngineClass) {
					c.Name += "-c"
					c.Spec.Exposure.API = crewletaiv1alpha1.APIExposure{
						Mode: crewletaiv1alpha1.APIExposureIngress, Ingress: apiIngress(), Hostname: "{{uid}}.third.example.com",
					}
					c.Spec.Exposure.Webhooks = crewletaiv1alpha1.WebhookExposure{Mode: crewletaiv1alpha1.WebhookExposureAPIHost}
				})
				updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.EngineClassName = third.Name })
				company = reconciled(company)
				absent(&gatewayv1.HTTPRoute{}, webhooksRoute)
				absent(&gatewayv1.HTTPRoute{}, apiRoute)
				moved := string(company.UID) + ".third.example.com"
				ingress := &networkingv1.Ingress{}
				get(ingress, apiRoute)
				Expect(ingress.Spec.Rules).To(Equal([]networkingv1.IngressRule{
					{Host: moved, HTTP: &networkingv1.HTTPIngressRuleValue{Paths: []networkingv1.HTTPIngressPath{ingressPath("/", 8080)}}},
					{Host: host, HTTP: &networkingv1.HTTPIngressRuleValue{Paths: []networkingv1.HTTPIngressPath{ingressPath("/webhooks/", 8081)}}},
				}))
				Expect(ingress.Spec.TLS).To(Equal([]networkingv1.IngressTLS{
					{Hosts: []string{moved}, SecretName: apiCertificate},
					{Hosts: []string{host}, SecretName: apiCertificate + "-webhooks"},
				}))
				Expect(company.Status.Endpoints.WebhooksHost).To(Equal(host))
				Expect(publicURL()).To(Equal("https://" + host))
			})

			It("routes no webhooks on a host another Company recorded first, once the class's template changes", func() {
				httpsGateway(internalGateway)
				class := apiHostClassOn("", internalGateway, "x"+namedHost)
				company := exposed(newCompany(class.Name))
				host := "x" + companyName + "." + namespace + ".example.com"
				Expect(company.Status.Endpoints.WebhooksHost).To(Equal(host))

				By("holding the host back from a Company the edited template gives it")
				updateClass(class, func(c *crewletaiv1alpha1.EngineClass) { c.Spec.Exposure.API.Hostname = namedHost })
				company = reconciled(company)
				Expect(company.Status.Endpoints.WebhooksHost).To(Equal(host))
				newcomer := reconciled(companyNamed("x"+companyName, class.Name))
				Expect(hostnames(newcomer.Name + "-api")).To(Equal([]gatewayv1.Hostname{gatewayv1.Hostname(host)}))
				inUse(newcomer)
				Expect(webhookRoutesOn(host)).To(Equal([]string{webhooksRoute}))

				By("still holding it back while the holder runs under a class of another mode")
				plain := newClass(func(c *crewletaiv1alpha1.EngineClass) { c.Name += "-plain" })
				updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.EngineClassName = plain.Name })
				company = reconciled(company)
				Expect(company.Status.Endpoints.WebhooksHost).To(Equal(host))
				Expect(webhookRoutesOn(host)).To(BeEmpty())
				inUse(reconciled(newcomer))

				By("giving it the host once an administrator clears the holder's record")
				Expect(k8sClient.Status().Patch(ctx, company, client.RawPatch(types.JSONPatchType,
					[]byte(`[{"op":"remove","path":"/status/endpoints/webhooksHost"}]`)))).To(Succeed())
				newcomer = exposed(newcomer)
				Expect(newcomer.Status.Endpoints.WebhooksHost).To(Equal(host))
				Expect(newcomer.Status.Endpoints.PublicBaseURL).To(Equal("https://" + host))
				Expect(webhookRoutesOn(host)).To(Equal([]string{newcomer.Name + "-webhooks"}))
			})

			It("routes a kept host on another class's Gateways only for the Company that recorded it first", func() {
				httpsGateway(internalGateway)
				httpsGateway(otherGateway)
				class := apiHostClassOn("", internalGateway, "x"+namedHost)
				second := apiHostClassOn("-b", otherGateway, namedHost)
				company := exposed(newCompany(class.Name))
				host := "x" + companyName + "." + namespace + ".example.com"

				By("holding the host back from a Company of another class whose API is on it")
				other := reconciled(companyNamed("x"+companyName, second.Name))
				inUse(other)

				By("keeping it for the Company that recorded it when that Company moves to the other class")
				updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.EngineClassName = second.Name })
				company = reconciled(company)
				Expect(company.Status.Endpoints.WebhooksHost).To(Equal(host))
				route := &gatewayv1.HTTPRoute{}
				get(route, webhooksRoute)
				Expect(route.Spec.ParentRefs).To(ConsistOf(HaveField("Name", gatewayv1.ObjectName(otherGateway))))
				inUse(reconciled(other))
				Expect(webhookRoutesOn(host)).To(Equal([]string{webhooksRoute}))
			})

			It("routes no host a Company states, and reports an address under a path of its routed host", func() {
				class := apiHostClass()
				company := exposed(newCompany(class.Name))
				host := string(company.UID) + ".example.com"

				By("giving a Company that states another company's host no route for it")
				rival := &crewletaiv1alpha1.Company{
					Namespace: namespace,
					Name:      "rival",
					Spec: crewletaiv1alpha1.CompanySpec{
						CompanyName: "Rival", EngineClassName: class.Name,
						Exposure: crewletaiv1alpha1.CompanyExposure{PublicBaseURL: "https://" + host},
					},
				}
				Expect(k8sClient.Create(ctx, rival)).To(Succeed())
				rival = exposed(rival)
				own := gatewayv1.Hostname(string(rival.UID) + ".example.com")
				Expect(hostnames("rival-webhooks")).To(Equal([]gatewayv1.Hostname{own}))
				Expect(hostnames("rival-api")).To(Equal([]gatewayv1.Hostname{own}))
				routes := &gatewayv1.HTTPRouteList{}
				Expect(k8sClient.List(ctx, routes, client.InNamespace(namespace))).To(Succeed())
				for i := range routes.Items {
					if slices.Contains(routes.Items[i].Spec.Hostnames, gatewayv1.Hostname(host)) {
						ownedByCompany(&routes.Items[i], company)
					}
				}
				Expect(rival.Status.Endpoints.WebhooksHost).To(Equal(string(own)))
				Expect(rival.Status.Endpoints.PublicBaseURL).To(Equal("https://"+host),
					"an address on another host is one something in front of the routes forwards")

				By("reporting a stated address on the routed host under a path, which the route never reaches")
				updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.Exposure.PublicBaseURL = "https://" + host + "/hooks" })
				company = reconciled(company)
				notRouted := condition(company, crewletaiv1alpha1.ConditionExposed)
				Expect(notRouted.Status).To(Equal(metav1.ConditionFalse))
				Expect(notRouted.Reason).To(Equal(crewletaiv1alpha1.ReasonPublicBaseURLNotRouted))
				Expect(notRouted.Message).To(ContainSubstring("https://" + host + "/hooks"))
			})
		})

		It("routes artifacts through an HTTPS Gateway to the artifact listener alone, a host per artifact", func() {
			const artifactsRoute = "nimbus-artifacts"
			gateway := &gatewayv1.Gateway{
				Namespace: namespace,
				Name:      internalGateway,
				Spec: gatewayv1.GatewaySpec{
					GatewayClassName: internalGateway,
					Listeners: []gatewayv1.Listener{{
						Name: "http", Port: 80, Protocol: gatewayv1.HTTPProtocolType,
					}},
				},
			}
			Expect(k8sClient.Create(ctx, gateway)).To(Succeed())
			class := newClass(func(c *crewletaiv1alpha1.EngineClass) {
				c.Spec.Exposure.Artifacts = crewletaiv1alpha1.ArtifactExposure{
					Mode:     crewletaiv1alpha1.ArtifactExposureGateway,
					Gateway:  crewletaiv1alpha1.GatewayExposure{ParentRefs: []crewletaiv1alpha1.GatewayParentReference{{Name: internalGateway}}},
					Hostname: artifactsOfUID,
				}
			})
			company := reconciled(newCompany(class.Name))
			host := string(company.UID) + ".usercontent.example"
			tierA := func() string {
				GinkgoHelper()
				bootstrap := &corev1.Secret{}
				get(bootstrap, bootstrapName)
				return string(bootstrap.Data[configFile])
			}

			route := &gatewayv1.HTTPRoute{}
			get(route, artifactsRoute)
			ownedByCompany(route, company)
			Expect(route.Spec.Hostnames).To(Equal([]gatewayv1.Hostname{gatewayv1.Hostname("*." + host)}),
				"every artifact's host, one label under the class's host name")
			Expect(*route.Spec.Rules[0].BackendRefs[0].Port).To(Equal(gatewayv1.PortNumber(8082)))

			By("opening no artifact origin while no listener the route attaches to is HTTPS")
			Expect(company.Status.Endpoints.ArtifactsBaseURL).To(BeEmpty())
			Expect(tierA()).NotTo(ContainSubstring("artifacts:"))
			exposed := condition(company, crewletaiv1alpha1.ConditionExposed)
			Expect(exposed.Status).To(Equal(metav1.ConditionFalse))
			Expect(exposed.Reason).To(Equal(crewletaiv1alpha1.ReasonRouteNotAccepted), "the route waits on acceptance first")
			accept(artifactsRoute, namespace, internalGateway)
			company = reconciled(company)
			exposed = condition(company, crewletaiv1alpha1.ConditionExposed)
			Expect(exposed.Reason).To(Equal(crewletaiv1alpha1.ReasonRouteNotHTTPS))
			Expect(exposed.Message).To(ContainSubstring("*." + host))
			Expect(engine(statefulSet()).Ports).NotTo(ContainElement(HaveField("Name", artifactsPortName)))

			By("admitting the Gateway's namespace to the artifact port alone")
			policy := &networkingv1.NetworkPolicy{}
			get(policy, engineName)
			Expect(ingressRules(policy)).To(ContainElement(fromNamespaces(8082, namespace)))
			Expect(ingressRules(policy)).NotTo(ContainElement(fromNamespaces(8080, namespace)))
			Expect(ingressRules(policy)).NotTo(ContainElement(fromNamespaces(8081, namespace)))

			By("telling the engine the template once the listener is HTTPS, and opening the listener")
			get(gateway, internalGateway)
			gateway.Spec.Listeners = []gatewayv1.Listener{{
				Name: "https", Port: 443, Protocol: gatewayv1.HTTPSProtocolType,
				TLS: &gatewayv1.ListenerTLSConfig{CertificateRefs: []gatewayv1.SecretObjectReference{{Name: "usercontent-tls"}}},
			}}
			Expect(k8sClient.Update(ctx, gateway)).To(Succeed())
			hash := statefulSet().Spec.Template.Annotations[BootstrapHashAnnotation]
			company = reconciled(company)
			want := "https://{artifact}." + host
			Expect(company.Status.Endpoints.ArtifactsBaseURL).To(Equal(want))
			Expect(tierA()).To(ContainSubstring("artifacts:\n    external_url: " + want + "\n    port: 8082\n"))
			Expect(statefulSet().Spec.Template.Annotations[BootstrapHashAnnotation]).NotTo(Equal(hash),
				"an artifact origin the engine reads only at start rolled no pod")
			Expect(engine(statefulSet()).Ports).To(ContainElement(
				corev1.ContainerPort{Name: artifactsPortName, ContainerPort: 8082, Protocol: corev1.ProtocolTCP}))
			exposed = condition(company, crewletaiv1alpha1.ConditionExposed)
			Expect(exposed.Status).To(Equal(metav1.ConditionTrue))
			Expect(exposed.Reason).To(Equal(crewletaiv1alpha1.ReasonRouteAccepted))

			By("serving every artifact from one host under origins Shared")
			updateClass(class, func(c *crewletaiv1alpha1.EngineClass) {
				c.Spec.Exposure.Artifacts.Origins = crewletaiv1alpha1.ArtifactOriginsShared
			})
			company = reconciled(company)
			get(route, artifactsRoute)
			Expect(route.Spec.Hostnames).To(Equal([]gatewayv1.Hostname{gatewayv1.Hostname(host)}))
			Expect(company.Status.Endpoints.ArtifactsBaseURL).To(Equal("https://" + host))

			By("taking the Company's own artifact origin over the route's, without its trailing '/'")
			updateCompany(company, func(c *crewletaiv1alpha1.Company) {
				c.Spec.Exposure.ArtifactsBaseURL = "https://{artifact}.tunnel.usercontent.example/"
			})
			company = reconciled(company)
			Expect(company.Status.Endpoints.ArtifactsBaseURL).To(Equal("https://{artifact}.tunnel.usercontent.example"))
		})

		It("needs the Company's address when artifacts are forwarded from outside", func() {
			const stated = "https://{artifact}.edge.example"
			forwarder := "TCP/8082 from pods {component=router} in namespaces {kubernetes.io/metadata.name=edge}"
			class := newClass(func(c *crewletaiv1alpha1.EngineClass) {
				c.Spec.Exposure.Artifacts = crewletaiv1alpha1.ArtifactExposure{
					Mode: crewletaiv1alpha1.ArtifactExposureExternal,
					External: crewletaiv1alpha1.ExternalExposure{Forwarders: []crewletaiv1alpha1.NetworkPolicyPeer{{
						NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{corev1.LabelMetadataName: "edge"}},
						PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"component": "router"}},
					}}},
				}
			})
			company := reconciled(newCompany(class.Name))
			exposed := condition(company, crewletaiv1alpha1.ConditionExposed)
			Expect(exposed.Status).To(Equal(metav1.ConditionFalse))
			Expect(exposed.Reason).To(Equal(crewletaiv1alpha1.ReasonArtifactsBaseURLMissing))
			Expect(company.Status.Endpoints.ArtifactsBaseURL).To(BeEmpty())
			Expect(engine(statefulSet()).Ports).NotTo(ContainElement(HaveField("Name", artifactsPortName)))

			By("opening the artifact listener on the address once stated, with no route of its own")
			updateCompany(company, func(c *crewletaiv1alpha1.Company) { c.Spec.Exposure.ArtifactsBaseURL = stated })
			company = reconciled(company)
			exposed = condition(company, crewletaiv1alpha1.ConditionExposed)
			Expect(exposed.Status).To(Equal(metav1.ConditionTrue))
			Expect(exposed.Reason).To(Equal(crewletaiv1alpha1.ReasonNoRoutes))
			Expect(company.Status.Endpoints.ArtifactsBaseURL).To(Equal(stated))
			Expect(engine(statefulSet()).Ports).To(ContainElement(
				corev1.ContainerPort{Name: artifactsPortName, ContainerPort: 8082, Protocol: corev1.ProtocolTCP}))
			absent(&gatewayv1.HTTPRoute{}, "nimbus-artifacts")
			absent(&networkingv1.Ingress{}, "nimbus-artifacts")

			By("admitting the class's forwarders to the artifact port, and to nothing else")
			policy := &networkingv1.NetworkPolicy{}
			get(policy, engineName)
			Expect(ingressRules(policy)).To(ContainElement(forwarder))
			for _, rule := range ingressRules(policy) {
				if strings.HasPrefix(rule, "TCP/8082 ") {
					Expect(rule).To(Equal(forwarder), "the artifact port admits more than the forwarders")
				} else {
					Expect(rule).NotTo(ContainSubstring("component=router"), "a forwarder reaches another port")
				}
			}
		})

		It("holds the pods back on an artifact origin that is the dashboard's", func() {
			class := newClass()
			company := reconciled(newCompany(class.Name))
			Expect(company.Status.Endpoints.ArtifactsBaseURL).To(BeEmpty())
			exposed := condition(company, crewletaiv1alpha1.ConditionExposed)
			Expect(exposed.Message).To(ContainSubstring("opens no HTML page or design"))
			updateCompany(company, func(c *crewletaiv1alpha1.Company) {
				c.Spec.Exposure.DashboardBaseURL = "https://crewlet.nimbus.example"
				c.Spec.Exposure.ArtifactsBaseURL = "https://crewlet.nimbus.example"
			})
			company = reconciled(company)
			runtime := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtime.Status).To(Equal(metav1.ConditionFalse))
			Expect(runtime.Reason).To(Equal(crewletaiv1alpha1.ReasonAddressRefused))
			Expect(runtime.Message).To(ContainSubstring("api.artifacts.external_url"))
			Expect(runtime.Message).To(ContainSubstring("spec.exposure.artifactsBaseURL: correct it"))
		})

		It("takes the dashboard's address from an API Ingress whose controller publishes none", func() {
			class := newClass(func(c *crewletaiv1alpha1.EngineClass) {
				c.Spec.Exposure.API = crewletaiv1alpha1.APIExposure{
					Mode:     crewletaiv1alpha1.APIExposureIngress,
					Ingress:  &crewletaiv1alpha1.IngressExposure{ClassName: "internal", ControllerNamespaces: []string{"ingress-internal"}},
					Hostname: "{{name}}.{{namespace}}.api.internal.example.com",
				}
			})
			company := reconciled(newCompany(class.Name))
			get(&networkingv1.Ingress{}, "nimbus-api")
			Expect(company.Status.Endpoints.ExposedAPI).To(BeEmpty(), "an Ingress with no published address reads as exposed")
			Expect(company.Status.Endpoints.DashboardBaseURL).To(Equal("http://nimbus."+namespace+".api.internal.example.com"),
				"an Ingress that terminates no TLS serves the dashboard over http, whether or not its controller publishes an address")
		})

		It("reports a Gateway route as not exposed on a cluster without the Gateway API", func() {
			class := newClass(gatewayWebhooks)
			company := newCompany(class.Name)
			r := newReconciler()
			r.GatewayAPI = false
			reconcileWith(r, company)
			get(company, companyName)
			exposed := condition(company, crewletaiv1alpha1.ConditionExposed)
			Expect(exposed.Status).To(Equal(metav1.ConditionFalse))
			Expect(exposed.Reason).To(Equal(crewletaiv1alpha1.ReasonGatewayAPINotInstalled))
			absent(&gatewayv1.HTTPRoute{}, webhooksRoute)
		})

		It("finds the Gateway API on a cluster that serves it", func() {
			installed, err := GatewayAPIInstalled(k8sClient.RESTMapper())
			Expect(err).NotTo(HaveOccurred())
			Expect(installed).To(BeTrue())
		})
	})

	Context("objects of its names that it does not own", func() {
		// unchanged checks that the operator neither wrote obj nor made it
		// the Company's, so the garbage collector will not take it either.
		unchanged := func(obj client.Object) {
			GinkgoHelper()
			before := obj.GetResourceVersion()
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(obj), obj)).To(Succeed())
			Expect(obj.GetResourceVersion()).To(Equal(before), "%T %s was written", obj, obj.GetName())
			Expect(obj.GetOwnerReferences()).To(BeEmpty())
		}

		It("leaves a namespace's own NetworkPolicy of the policy's name alone, and says so", func() {
			class := newClass()
			denyAll := &networkingv1.NetworkPolicy{
				Namespace: namespace, Name: engineName,
				Spec: networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}},
			}
			Expect(k8sClient.Create(ctx, denyAll)).To(Succeed())
			company := reconciled(newCompany(class.Name))
			unchanged(denyAll)
			runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonNameConflict))
			Expect(runtimeReady.Message).To(ContainSubstring("NetworkPolicy " + namespace + "/" + engineName))
			absent(&appsv1.StatefulSet{}, dataName)
		})

		It("leaves a user's Service and Secret of the derived names alone", func() {
			class := newClass()
			service := &corev1.Service{
				Namespace: namespace, Name: engineName,
				Spec: corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 443}}},
			}
			Expect(k8sClient.Create(ctx, service)).To(Succeed())
			access := &corev1.Secret{Namespace: namespace, Name: accessName, Data: map[string][]byte{crewletaiv1alpha1.APIAccessTokenKey: []byte("mine")}}
			Expect(k8sClient.Create(ctx, access)).To(Succeed())

			company := reconciled(newCompany(class.Name))
			unchanged(access)
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonNameConflict))
			Expect(k8sClient.Delete(ctx, access)).To(Succeed())
			company = reconciled(company)
			unchanged(service)
			runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonNameConflict))
			Expect(runtimeReady.Message).To(ContainSubstring("Service " + namespace + "/" + engineName))
		})

		It("reports a route of another owner as not exposed, and runs the engine", func() {
			class := newClass(func(c *crewletaiv1alpha1.EngineClass) {
				c.Spec.Exposure.Webhooks = crewletaiv1alpha1.WebhookExposure{
					Mode:     crewletaiv1alpha1.WebhookExposureGateway,
					Gateway:  crewletaiv1alpha1.GatewayExposure{ParentRefs: []crewletaiv1alpha1.GatewayParentReference{{Namespace: gatewayNamespace, Name: publicGateway}}},
					Hostname: webhooksHostname,
				}
			})
			route := &gatewayv1.HTTPRoute{Namespace: namespace, Name: webhooksRoute}
			Expect(k8sClient.Create(ctx, route)).To(Succeed())
			company := reconciled(newCompany(class.Name))
			unchanged(route)
			exposed := condition(company, crewletaiv1alpha1.ConditionExposed)
			Expect(exposed.Status).To(Equal(metav1.ConditionFalse))
			Expect(exposed.Reason).To(Equal(crewletaiv1alpha1.ReasonNameConflict))
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonPodsNotReady))
		})

		It("takes over what an earlier Company of the same name left", func() {
			class := newClass()
			// Written as the operator wrote it for that Company: with
			// server-side apply, under the operator's field manager.
			left := corev1ac.Service(engineName, namespace).
				WithOwnerReferences(metav1ac.OwnerReference().
					WithAPIVersion(crewletaiv1alpha1.GroupVersion.String()).WithKind("Company").WithName(companyName).
					WithUID("0e4d7c1a-5b8e-4a3e-9d8f-1c2b3a4d5e6f").WithController(true)).
				WithSpec(corev1ac.ServiceSpec().WithPorts(corev1ac.ServicePort().WithName("https").WithPort(443)))
			Expect(k8sClient.Apply(ctx, left, client.FieldOwner(FieldOwner))).To(Succeed())
			company := reconciled(newCompany(class.Name))
			service := &corev1.Service{}
			get(service, engineName)
			ownedByCompany(service, company)
			Expect(service.OwnerReferences).To(HaveLen(1), "the earlier Company would still own it")
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).To(Equal(crewletaiv1alpha1.ReasonPodsNotReady))
		})
	})

	It("puts the class's service annotations on the engine Service, and takes them off again", func() {
		const backendConfig = "cloud.google.com/backend-config"
		class := newClass(func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.Service.Annotations = map[string]string{backendConfig: `{"ports": {"public": "crewlet-public"}}`}
		})
		company := reconciled(newCompany(class.Name))
		service := &corev1.Service{}
		get(service, engineName)
		Expect(service.Annotations).To(HaveKeyWithValue(backendConfig, `{"ports": {"public": "crewlet-public"}}`))
		get(service, dataName)
		Expect(service.Annotations).NotTo(HaveKey(backendConfig), "the headless Service is no route's backend")

		updateClass(class, func(c *crewletaiv1alpha1.EngineClass) { c.Spec.Service = crewletaiv1alpha1.EngineService{} })
		reconciled(company)
		service = &corev1.Service{}
		get(service, engineName)
		Expect(service.Annotations).NotTo(HaveKey(backendConfig), "an annotation the class dropped stays")
	})

	It("removes the network policy when the class stops isolating the engine", func() {
		class := newClass()
		company := reconciled(newCompany(class.Name))
		get(&networkingv1.NetworkPolicy{}, engineName)
		updateClass(class, func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.NetworkPolicy = crewletaiv1alpha1.NetworkPolicySettings{Mode: crewletaiv1alpha1.NetworkPolicyNone}
		})
		reconciled(company)
		absent(&networkingv1.NetworkPolicy{}, engineName)
	})

	Context("platform mail", func() {
		const relayURL = "http://mail-relay.mail.svc:8587/v1/mail"
		var relay string
		BeforeEach(func() {
			ns := &corev1.Namespace{GenerateName: "relay-"}
			Expect(k8sClient.Create(ctx, ns)).To(Succeed())
			relay = ns.Name
		})
		relayed := func(c *crewletaiv1alpha1.EngineClass) {
			c.Spec.PlatformMail = crewletaiv1alpha1.PlatformMailSettings{
				URL: relayURL, AllowedLinkDomains: []string{linkDomain}, KeysNamespace: relay, KeyRotationSeconds: 86400,
			}
		}
		// The links a mail carries are built on where people reach the
		// company, which must be https.
		const dashboard = "https://nimbus.example.com"
		reachable := func(c *crewletaiv1alpha1.Company) { c.Spec.Exposure.DashboardBaseURL = dashboard }
		keysName := func() string { return namespace + "." + companyName }
		keys := func() *corev1.Secret {
			GinkgoHelper()
			secret := &corev1.Secret{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: relay, Name: keysName()}, secret)).To(Succeed())
			return secret
		}
		noKeys := func() {
			GinkgoHelper()
			err := k8sClient.Get(ctx, client.ObjectKey{Namespace: relay, Name: keysName()}, &corev1.Secret{})
			Expect(apierrors.IsNotFound(err)).To(BeTrue(), "the relay still holds the Company's keys (err=%v)", err)
		}
		// engineMail is the platform_mail block of the data pods' crewlet.yaml.
		engineMail := func() map[string]any {
			GinkgoHelper()
			bootstrap := &corev1.Secret{}
			get(bootstrap, bootstrapName)
			var doc map[string]any
			Expect(yaml.Unmarshal(bootstrap.Data[configFile], &doc)).To(Succeed())
			mail, _ := doc["platform_mail"].(map[string]any)
			return mail
		}
		backdate := func(annotation string, by time.Duration) {
			GinkgoHelper()
			secret := keys()
			secret.Annotations[annotation] = time.Now().UTC().Add(-by).Format(time.RFC3339)
			Expect(k8sClient.Update(ctx, secret)).To(Succeed())
		}

		It("publishes a key to the relay, labelled for it, and gives the engine that key alone", func() {
			class := newClass(relayed)
			company := reconciled(newCompany(class.Name, reachable))

			secret := keys()
			Expect(secret.Labels).To(HaveKeyWithValue(NotificationKeysLabel, "true"))
			Expect(secret.Labels).To(HaveKeyWithValue(managedByLabel, FieldOwner))
			Expect(secret.Type).To(Equal(corev1.SecretTypeOpaque))
			Expect(company.Status.Endpoints.DashboardBaseURL).To(Equal(dashboard))
			Expect(secret.Annotations).To(HaveKeyWithValue(crewletaiv1alpha1.CompanyUIDLabel, string(company.UID)))
			Expect(secret.Annotations).To(HaveKeyWithValue(crewletaiv1alpha1.CompanyLabel, companyName))
			Expect(secret.Annotations).To(HaveKeyWithValue(crewletaiv1alpha1.CompanyNamespaceLabel, namespace))
			Expect(secret.Annotations).To(HaveKeyWithValue(LinkHostsAnnotation, "nimbus.example.com"))
			ids := slices.Collect(maps.Keys(secret.Data))
			Expect(ids).To(HaveLen(1))
			id := ids[0]
			Expect(id).To(MatchRegexp(`^[0-9a-f]{32}$`))
			Expect(secret.Data[id]).To(HaveLen(32))

			Expect(engineMail()).To(Equal(map[string]any{
				"url": relayURL, "key_id": id, "key": base64.StdEncoding.EncodeToString(secret.Data[id]),
			}))
			template, err := json.Marshal(statefulSet().Spec.Template)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(template)).NotTo(ContainSubstring(base64.StdEncoding.EncodeToString(secret.Data[id])),
				"the key is in the pod template")
		})

		It("rotates a key through the relay first, and drops the old one an hour after the pods run the new one", func() {
			class := newClass(relayed)
			company := reconciled(newCompany(class.Name, reachable))
			rollOut()
			first := engineMail()["key_id"]

			By("adding the new key to the relay alone once the old one is due")
			backdate(platformMailSinceAnnotation, 25*time.Hour)
			result := reconcileWith(newReconciler(), company)
			Expect(result.RequeueAfter).To(BeNumerically("~", platformMailPropagation, time.Minute))
			next := keys().Annotations[platformMailNextAnnotation]
			Expect(next).NotTo(BeEmpty())
			Expect(keys().Data).To(HaveKey(next))
			Expect(keys().Data).To(HaveKey(first))
			Expect(engineMail()["key_id"]).To(Equal(first), "the engine was given a key the relay may not know yet")

			By("giving the engine the new key once the relay has had time to load it")
			backdate(platformMailNextSinceAnno, platformMailPropagation+time.Minute)
			reconciled(company)
			Expect(engineMail()["key_id"]).To(Equal(next))
			Expect(keys().Data).To(HaveLen(2), "the old key left while the pods may still sign with it")
			Expect(keys().Annotations).NotTo(HaveKey(platformMailRunningAnnotation))

			By("keeping the old key while the pods have not rolled")
			reconciled(company)
			Expect(keys().Data).To(HaveLen(2))
			Expect(keys().Annotations).NotTo(HaveKey(platformMailRunningAnnotation))

			By("timing the old key's removal from when every pod runs the new one")
			rollOut()
			result = reconcileWith(newReconciler(), company)
			Expect(keys().Annotations).To(HaveKey(platformMailRunningAnnotation))
			Expect(result.RequeueAfter).To(BeNumerically("~", platformMailOverlap, time.Minute))
			Expect(keys().Data).To(HaveLen(2))

			By("dropping the old key after the overlap")
			backdate(platformMailRunningAnnotation, platformMailOverlap+time.Minute)
			reconciled(company)
			Expect(keys().Data).To(HaveLen(1))
			Expect(keys().Data).To(HaveKey(next))
			Expect(engineMail()["key_id"]).To(Equal(next))
		})

		It("gives the engine a new key when its key leaves the relay", func() {
			class := newClass(relayed)
			company := reconciled(newCompany(class.Name, reachable))
			first := engineMail()["key_id"].(string)

			secret := keys()
			delete(secret.Data, first)
			Expect(k8sClient.Update(ctx, secret)).To(Succeed())
			reconciled(company)
			second := engineMail()["key_id"].(string)
			Expect(second).NotTo(Equal(first))
			Expect(keys().Data).To(HaveKey(second))

			Expect(k8sClient.Delete(ctx, keys())).To(Succeed())
			reconciled(company)
			Expect(engineMail()["key_id"]).NotTo(Equal(second))
			Expect(keys().Data).To(HaveKey(engineMail()["key_id"]))
		})

		It("moves the keys with keysNamespace, removes them when the class stops relaying, and with the Company", func() {
			class := newClass(relayed)
			company := reconciled(newCompany(class.Name, reachable, func(c *crewletaiv1alpha1.Company) {
				// The garbage collector, which envtest does not run, would
				// release an orphaned StatefulSet; Delete needs none.
				c.Spec.DeletionPolicy = crewletaiv1alpha1.DeletionPolicyDelete
			}))
			keys()

			moved := &corev1.Namespace{GenerateName: "relay-"}
			Expect(k8sClient.Create(ctx, moved)).To(Succeed())
			updateClass(class, func(c *crewletaiv1alpha1.EngineClass) { c.Spec.PlatformMail.KeysNamespace = moved.Name })
			reconciled(company)
			noKeys()
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: moved.Name, Name: keysName()}, &corev1.Secret{})).To(Succeed())

			updateClass(class, func(c *crewletaiv1alpha1.EngineClass) {
				c.Spec.PlatformMail = crewletaiv1alpha1.PlatformMailSettings{}
			})
			reconciled(company)
			err := k8sClient.Get(ctx, client.ObjectKey{Namespace: moved.Name, Name: keysName()}, &corev1.Secret{})
			Expect(apierrors.IsNotFound(err)).To(BeTrue(), "the keys outlived the class's relay (err=%v)", err)
			Expect(engineMail()).To(BeNil())

			updateClass(class, relayed)
			reconciled(company)
			keys()
			Expect(k8sClient.Delete(ctx, company)).To(Succeed())
			reconcileWith(newReconciler(), company)
			keys()
			released := func() bool {
				return apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(company), &crewletaiv1alpha1.Company{}))
			}
			for range 10 {
				if released() {
					break
				}
				reconcileWith(newReconciler(), company)
			}
			Expect(released()).To(BeTrue(), "the Company was not released")
			noKeys()
		})

		It("publishes no key for a host outside the class's domains, and follows the dashboard's host", func() {
			class := newClass(relayed)
			company := reconciled(newCompany(class.Name))
			runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonPlatformMailLinkHostRefused))
			Expect(runtimeReady.Message).To(ContainSubstring(`"localhost"`))
			noKeys()
			absent(&appsv1.StatefulSet{}, dataName)

			By("publishing the host once the company is reached under an allowed domain")
			updateCompany(company, reachable)
			reconciled(company)
			Expect(keys().Annotations).To(HaveKeyWithValue(LinkHostsAnnotation, nimbusHost))
			first := engineMail()["key_id"]

			rollOut()
			reconciled(company)
			Expect(keys().Annotations).To(HaveKeyWithValue(LinkHostsAnnotation, nimbusHost))

			By("following a change of the dashboard's address, with the same key, keeping the earlier host for the " +
				"overlap after every data pod runs with the new one")
			updateCompany(company, func(c *crewletaiv1alpha1.Company) {
				c.Spec.Exposure.DashboardBaseURL = "https://" + acmeHost
			})
			reconciled(company)
			Expect(keys().Annotations).To(HaveKeyWithValue(LinkHostsAnnotation, acmeHost+","+nimbusHost))
			Expect(engineMail()["key_id"]).To(Equal(first))
			reconciled(company)
			Expect(keys().Annotations).To(HaveKeyWithValue(LinkHostsAnnotation, acmeHost+","+nimbusHost),
				"the earlier host left before the data pods rolled")
			rollOut()
			result := reconcileWith(newReconciler(), company)
			Expect(keys().Annotations).To(HaveKeyWithValue(LinkHostsAnnotation, acmeHost+","+nimbusHost),
				"the earlier host left as the data pods rolled, while mail queued before may still link to it")
			Expect(keys().Annotations).To(HaveKey(platformMailHostRunningAnno))
			Expect(result.RequeueAfter).To(BeNumerically("~", platformMailOverlap, time.Minute))
			reconciled(company)
			Expect(keys().Annotations).To(HaveKeyWithValue(LinkHostsAnnotation, acmeHost+","+nimbusHost))
			backdate(platformMailHostRunningAnno, platformMailOverlap+time.Minute)
			reconciled(company)
			Expect(keys().Annotations).To(HaveKeyWithValue(LinkHostsAnnotation, acmeHost))
			Expect(keys().Annotations).NotTo(HaveKey(platformMailHostRunningAnno))

			By("never keeping an earlier host the class no longer allows")
			updateClass(class, func(c *crewletaiv1alpha1.EngineClass) {
				c.Spec.PlatformMail.AllowedLinkDomains = []string{acmeHost, "example.net"}
			})
			updateCompany(company, func(c *crewletaiv1alpha1.Company) {
				c.Spec.Exposure.DashboardBaseURL = "https://mail.example.net"
			})
			reconciled(company)
			Expect(keys().Annotations).To(HaveKeyWithValue(LinkHostsAnnotation, "mail.example.net,"+acmeHost))
			updateClass(class, func(c *crewletaiv1alpha1.EngineClass) {
				c.Spec.PlatformMail.AllowedLinkDomains = []string{"example.net"}
			})
			reconciled(company)
			Expect(keys().Annotations).To(HaveKeyWithValue(LinkHostsAnnotation, "mail.example.net"))

			By("publishing nothing for a host the class does not allow, and holding the pods")
			before := keys()
			updateCompany(company, func(c *crewletaiv1alpha1.Company) {
				c.Spec.Exposure.DashboardBaseURL = "https://nimbus.example.org"
			})
			company = reconciled(company)
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).
				To(Equal(crewletaiv1alpha1.ReasonPlatformMailLinkHostRefused))
			Expect(keys().Annotations).To(HaveKeyWithValue(LinkHostsAnnotation, "mail.example.net"))
			Expect(keys().ResourceVersion).To(Equal(before.ResourceVersion), "the keys Secret was written for a refused host")
			Expect(engineMail()["key_id"]).To(Equal(first))
		})

		It("publishes no key for a dashboard address with a final dot, which no link host the relay takes matches", func() {
			class := newClass(relayed)
			company := reconciled(newCompany(class.Name, func(c *crewletaiv1alpha1.Company) {
				c.Spec.Exposure.DashboardBaseURL = dottedDashboard
			}))
			runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonPlatformMailLinkHostRefused))
			Expect(runtimeReady.Message).To(ContainSubstring("final dot"))
			noKeys()
			absent(&appsv1.StatefulSet{}, dataName)

			updateCompany(company, reachable)
			reconciled(company)
			Expect(keys().Annotations).To(HaveKeyWithValue(LinkHostsAnnotation, nimbusHost))
		})

		It("holds the pods back while the company is not reached over https", func() {
			class := newClass(relayed)
			company := reconciled(newCompany(class.Name, func(c *crewletaiv1alpha1.Company) {
				c.Spec.Exposure.DashboardBaseURL = "http://nimbus.example.com"
			}))
			runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Status).To(Equal(metav1.ConditionFalse))
			Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonPlatformMailLinksNotHTTPS))
			Expect(runtimeReady.Message).To(ContainSubstring(company.Status.Endpoints.DashboardBaseURL))
			absent(&appsv1.StatefulSet{}, dataName)
			keys()

			updateCompany(company, reachable)
			company = reconciled(company)
			Expect(condition(company, crewletaiv1alpha1.ConditionRuntimeReady).Reason).
				NotTo(Equal(crewletaiv1alpha1.ReasonPlatformMailLinksNotHTTPS))
			Expect(engineMail()["key_id"]).NotTo(BeEmpty())
		})

		It("holds the pods back while it cannot publish the keys, and never writes over a Secret it did not make", func() {
			class := newClass(func(c *crewletaiv1alpha1.EngineClass) {
				relayed(c)
				c.Spec.PlatformMail.KeysNamespace = "no-relay-here"
			})
			company := reconciled(newCompany(class.Name, reachable))
			runtimeReady := condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Status).To(Equal(metav1.ConditionFalse))
			Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonPlatformMailKeysNotPublished))
			Expect(runtimeReady.Message).To(ContainSubstring("no-relay-here"))
			absent(&appsv1.StatefulSet{}, dataName)

			foreign := &corev1.Secret{
				Namespace: relay, Name: keysName(),
				Data: map[string][]byte{"someoneelseskey0": []byte(strings.Repeat("k", 32))},
			}
			Expect(k8sClient.Create(ctx, foreign)).To(Succeed())
			updateClass(class, relayed)
			company = reconciled(company)
			runtimeReady = condition(company, crewletaiv1alpha1.ConditionRuntimeReady)
			Expect(runtimeReady.Reason).To(Equal(crewletaiv1alpha1.ReasonNameConflict))
			Expect(runtimeReady.Message).To(ContainSubstring(keysName()))
			Expect(keys().Data).To(Equal(foreign.Data), "the operator wrote over a Secret it did not make")
			Expect(keys().Labels).NotTo(HaveKey(NotificationKeysLabel))
			absent(&appsv1.StatefulSet{}, dataName)
		})
	})

	Context("deletion", func() {
		// A data pod and its volume claim as the StatefulSet controller would
		// have made them; envtest runs neither it nor the garbage collector,
		// so the spec makes them and deletes the pod itself.
		dataPod := func() *corev1.Pod {
			GinkgoHelper()
			pod := &corev1.Pod{
				Namespace: namespace,
				Name:      firstDataPod,
				Labels:    selectorFor(&crewletaiv1alpha1.Company{Name: companyName}, componentData),
				Spec: corev1.PodSpec{
					ServiceAccountName:           engineName,
					AutomountServiceAccountToken: new(false),
					Containers:                   []corev1.Container{{Name: engineContainer, Image: engineImageV020}},
				},
			}
			Expect(k8sClient.Create(ctx, pod)).To(Succeed())
			return pod
		}
		dataClaim := func() *corev1.PersistentVolumeClaim {
			GinkgoHelper()
			claim := &corev1.PersistentVolumeClaim{
				Namespace: namespace,
				Name:      dataClaimName,
				Labels:    selectorFor(&crewletaiv1alpha1.Company{Name: companyName}, componentData),
				Spec: corev1.PersistentVolumeClaimSpec{
					AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
					Resources: corev1.VolumeResourceRequirements{
						Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("16Gi")},
					},
				},
			}
			Expect(k8sClient.Create(ctx, claim)).To(Succeed())
			return claim
		}
		// deleteAndDrain deletes the Company and checks that it is held
		// until its data StatefulSet and data pod are gone.
		deleteAndDrain := func(company *crewletaiv1alpha1.Company) {
			GinkgoHelper()
			retain := company.Spec.DeletionPolicy != crewletaiv1alpha1.DeletionPolicyDelete
			pod := dataPod()
			Expect(k8sClient.Delete(ctx, company)).To(Succeed())
			result := reconcileWith(newReconciler(), company)
			Expect(result.RequeueAfter).To(BeNumerically(">", time.Duration(0)), "released before the data pod stopped")
			get(company, companyName)
			Expect(company.Finalizers).To(ContainElement(crewletaiv1alpha1.CompanyFinalizer))

			if retain {
				By("orphaning the StatefulSet's claims, standing in for the garbage collector")
				// The Orphan policy has the garbage collector take the
				// StatefulSet's owner references off its pods and claims
				// before it deletes it, so that no claim the StatefulSet
				// controller marked under Delete goes with it.
				sts := statefulSet()
				Expect(sts.DeletionTimestamp).NotTo(BeNil())
				Expect(sts.Finalizers).To(ContainElement(metav1.FinalizerOrphanDependents))
				sts.Finalizers = nil
				Expect(k8sClient.Update(ctx, sts)).To(Succeed())
			}
			absent(&appsv1.StatefulSet{}, dataName)
			result = reconcileWith(newReconciler(), company)
			Expect(result.RequeueAfter).To(BeNumerically(">", time.Duration(0)), "released before the data pod stopped")
			if !retain {
				// The garbage collector deletes the pods with the StatefulSet.
				Expect(k8sClient.Delete(ctx, pod)).To(Succeed())
			}
			Eventually(func() bool {
				return apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(pod), &corev1.Pod{}))
			}).Should(BeTrue(), "the orphaned data pod was not deleted")
			Expect(reconcileWith(newReconciler(), company)).To(Equal(ctrl.Result{}))
			absent(&crewletaiv1alpha1.Company{}, companyName)
		}

		It("keeps the volumes and the keyring with deletionPolicy Retain", func() {
			class := newClass()
			company := reconciled(newCompany(class.Name))
			claim := dataClaim()
			deleteAndDrain(company)

			kept := &corev1.PersistentVolumeClaim{}
			get(kept, claim.Name)
			Expect(kept.DeletionTimestamp).To(BeNil())
			keyring := &corev1.Secret{}
			get(keyring, keyringName)
			Expect(keyring.OwnerReferences).To(BeEmpty(), "the garbage collector would delete the keyring with the Company")
		})

		It("deletes the volumes with deletionPolicy Delete", func() {
			class := newClass()
			company := reconciled(newCompany(class.Name, func(c *crewletaiv1alpha1.Company) {
				c.Spec.DeletionPolicy = crewletaiv1alpha1.DeletionPolicyDelete
			}))
			Expect(statefulSet().Spec.PersistentVolumeClaimRetentionPolicy.WhenDeleted).
				To(Equal(appsv1.DeletePersistentVolumeClaimRetentionPolicyType))
			claim := dataClaim()
			deleteAndDrain(company)

			// The claim's protection finalizer holds it while no controller
			// runs to release it; the deletion has been asked for either way.
			gone := &corev1.PersistentVolumeClaim{}
			err := k8sClient.Get(ctx, client.ObjectKeyFromObject(claim), gone)
			if !apierrors.IsNotFound(err) {
				Expect(err).NotTo(HaveOccurred())
				Expect(gone.DeletionTimestamp).NotTo(BeNil())
			}
			keyring := &corev1.Secret{}
			get(keyring, keyringName)
			ownedByCompany(keyring, company)
		})
	})
})

var _ = Describe("Company runtime event filters", func() {
	It("re-runs a Company when its ConfigApplied condition changes, and not for other status writes", func() {
		withConfigApplied := func(status metav1.ConditionStatus) *crewletaiv1alpha1.Company {
			c := &crewletaiv1alpha1.Company{}
			if status != "" {
				c.Status.Conditions = []metav1.Condition{{Type: crewletaiv1alpha1.ConditionConfigApplied, Status: status, Reason: "R"}}
			}
			return c
		}
		changed := configReported()
		update := func(old, updated *crewletaiv1alpha1.Company) bool {
			return changed.Update(event.UpdateEvent{ObjectOld: old, ObjectNew: updated})
		}
		Expect(update(withConfigApplied(""), withConfigApplied(metav1.ConditionTrue))).To(BeTrue())
		Expect(update(withConfigApplied(metav1.ConditionFalse), withConfigApplied(metav1.ConditionTrue))).To(BeTrue())
		Expect(update(withConfigApplied(metav1.ConditionTrue), withConfigApplied(metav1.ConditionTrue))).To(BeFalse())
		Expect(update(withConfigApplied(""), withConfigApplied(""))).To(BeFalse())
	})
})

var _ = Describe("Company status writes", func() {
	var namespace string
	BeforeEach(func() {
		ns := &corev1.Namespace{GenerateName: "status-"}
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
		namespace = ns.Name
	})

	It("stamps the config reconciler's conditions with the generation it rendered, after a spec change", func() {
		company := &crewletaiv1alpha1.Company{
			Namespace: namespace, Name: companyName,
			Spec: crewletaiv1alpha1.CompanySpec{CompanyName: companyDisplayName},
		}
		Expect(k8sClient.Create(ctx, company)).To(Succeed())
		read := company.DeepCopy()

		// The spec changes while the reconcile that read generation 1 runs.
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(company), company)).To(Succeed())
		company.Spec.Mission = "Answer every customer within a day."
		Expect(k8sClient.Update(ctx, company)).To(Succeed())
		Expect(company.Generation).To(Equal(read.Generation + 1))

		run := &configRun{
			CompanyConfigReconciler: &CompanyConfigReconciler{Client: k8sClient, APIReader: k8sClient},
			company:                 read,
			configApplied: &metav1.Condition{
				Type: crewletaiv1alpha1.ConditionConfigApplied, Status: metav1.ConditionTrue,
				Reason: crewletaiv1alpha1.ReasonApplied, Message: "Applied revision r1.",
			},
		}
		Expect(run.patchCompanyStatus(ctx)).To(Succeed())
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(company), company)).To(Succeed())
		applied := meta.FindStatusCondition(company.Status.Conditions, crewletaiv1alpha1.ConditionConfigApplied)
		Expect(applied).NotTo(BeNil())
		Expect(applied.ObservedGeneration).To(Equal(read.Generation), "claims a generation that was never rendered")
	})

	It("reconciles a Company again, without an error, when its status write conflicts", func() {
		class := &crewletaiv1alpha1.EngineClass{
			Name: namespace,
			Spec: crewletaiv1alpha1.EngineClassSpec{
				Engine: crewletaiv1alpha1.EngineSettings{Image: engineImageV020},
				Data: crewletaiv1alpha1.DataPodSettings{
					Storage: crewletaiv1alpha1.DataStorage{Size: new(resource.MustParse("16Gi"))},
				},
			},
		}
		Expect(k8sClient.Create(ctx, class)).To(Succeed())
		DeferCleanup(func() { Expect(k8sClient.Delete(ctx, class)).To(Succeed()) })
		company := &crewletaiv1alpha1.Company{
			Namespace: namespace, Name: companyName,
			Spec: crewletaiv1alpha1.CompanySpec{CompanyName: companyDisplayName, EngineClassName: class.Name},
		}
		Expect(k8sClient.Create(ctx, company)).To(Succeed())

		// The other reconciler's write lands between this one's read and
		// its write.
		conflicting, err := client.NewWithWatch(cfg, client.Options{Scheme: k8sClient.Scheme()})
		Expect(err).NotTo(HaveOccurred())
		r := newReconciler()
		r.Client = interceptor.NewClient(conflicting, interceptor.Funcs{
			SubResourcePatch: func(_ context.Context, _ client.Client, _ string, obj client.Object, _ client.Patch, _ ...client.SubResourcePatchOption) error {
				return apierrors.NewConflict(crewletaiv1alpha1.GroupVersion.WithResource("companies").GroupResource(), obj.GetName(), errors.New("the object has been modified"))
			},
		})
		result, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(company)})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.RequeueAfter).To(BeNumerically(">", 0))
	})
})

// externalWebhooks is webhooks forwarded from outside the operator, by a
// tunnel's pods, which networkPolicy Isolated admits by name.
func externalWebhooks() crewletaiv1alpha1.WebhookExposure {
	return crewletaiv1alpha1.WebhookExposure{
		Mode: crewletaiv1alpha1.WebhookExposureExternal,
		External: crewletaiv1alpha1.ExternalExposure{Forwarders: []crewletaiv1alpha1.NetworkPolicyPeer{{
			NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{corev1.LabelMetadataName: "tunnel"}},
			PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"app": "cloudflared"}},
		}}},
	}
}
