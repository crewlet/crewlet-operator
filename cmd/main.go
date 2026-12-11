// Command manager runs the Crewlet Operator: the controllers that turn
// crewlet.ai resources into running Crewlet engines.
package main

import (
	"crypto/tls"
	"flag"
	"os"

	// Import all Kubernetes client auth plugins (e.g. Azure, GCP, OIDC, etc.)
	// to ensure that exec-entrypoint and run can make use of them.
	_ "k8s.io/client-go/plugin/pkg/client/auth"

	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/metrics/filters"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/controller"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/render"
	// +kubebuilder:scaffold:imports
)

var (
	scheme   = runtime.NewScheme()
	setupLog = ctrl.Log.WithName("setup")
)

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))

	utilruntime.Must(crewletaiv1alpha1.AddToScheme(scheme))
	// The Gateway API's types are registered whether or not the cluster
	// serves them; the controller uses them only where it does.
	utilruntime.Must(gatewayv1.Install(scheme))
	// +kubebuilder:scaffold:scheme
}

func main() {
	var metricsAddr string
	var metricsCertPath, metricsCertName, metricsCertKey string
	var enableLeaderElection bool
	var probeAddr string
	var secureMetrics bool
	var enableHTTP2 bool
	var tlsOpts []func(*tls.Config)
	var vaultTokenFile string
	flag.StringVar(&metricsAddr, "metrics-bind-address", "0", "The address the metrics endpoint binds to. "+
		"Use :8443 for HTTPS or :8080 for HTTP, or leave as 0 to disable the metrics service.")
	flag.StringVar(&probeAddr, "health-probe-bind-address", ":8081", "The address the probe endpoint binds to.")
	flag.StringVar(&vaultTokenFile, "vault-token-file", render.VaultTokenFile,
		"The operator's own service account token for Vault (audience vault), read at each login for a class "+
			"that keeps its companies' keyrings in Vault.")
	// On by default, so that no deployment runs two active managers by
	// leaving the flag out: two would write engine revisions and the secret
	// store at once. Only a manager run outside the cluster (make run),
	// which has no namespace to hold the lease in, turns it off.
	flag.BoolVar(&enableLeaderElection, "leader-elect", true,
		"Elect a leader among the manager's replicas, so that only one reconciles. "+
			"Turn it off only for a single manager run outside the cluster.")
	// The labels both the kustomize manifests and the chart put on the
	// manager's pods.
	operatorPodLabels := "app.kubernetes.io/name=crewlet-operator,control-plane=controller-manager"
	flag.StringVar(&operatorPodLabels, "operator-pod-labels", operatorPodLabels,
		"Labels, as key=value pairs separated by commas, that select the operator's own pods in its namespace: "+
			"the engines' network policies admit those pods, and no others of the namespace. "+
			"Set it when the chart's nameOverride or a fork changes the pods' labels.")
	flag.BoolVar(&secureMetrics, "metrics-secure", true,
		"If set, the metrics endpoint is served securely via HTTPS. Use --metrics-secure=false to use HTTP instead.")
	flag.StringVar(&metricsCertPath, "metrics-cert-path", "",
		"The directory that contains the metrics server certificate.")
	flag.StringVar(&metricsCertName, "metrics-cert-name", "tls.crt", "The name of the metrics server certificate file.")
	flag.StringVar(&metricsCertKey, "metrics-cert-key", "tls.key", "The name of the metrics server key file.")
	flag.BoolVar(&enableHTTP2, "enable-http2", false,
		"If set, HTTP/2 will be enabled for the metrics server")
	// Production logging (JSON, info level) unless --zap-devel asks for the
	// human-readable development encoder.
	opts := zap.Options{
		Development: false,
	}
	opts.BindFlags(flag.CommandLine)
	flag.Parse()

	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))

	// if the enable-http2 flag is false (the default), http/2 should be disabled
	// due to its vulnerabilities. More specifically, disabling http/2 will
	// prevent from being vulnerable to the HTTP/2 Stream Cancellation and
	// Rapid Reset CVEs. For more information see:
	// - https://github.com/advisories/GHSA-qppj-fm5r-hxr3
	// - https://github.com/advisories/GHSA-4374-p667-p6c8
	disableHTTP2 := func(c *tls.Config) {
		setupLog.Info("Disabling HTTP/2")
		c.NextProtos = []string{"http/1.1"}
	}

	if !enableHTTP2 {
		tlsOpts = append(tlsOpts, disableHTTP2)
	}

	// Metrics endpoint is enabled in 'config/default/kustomization.yaml'. The Metrics options configure the server.
	// More info:
	// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.25.2/pkg/metrics/server
	// - https://book.kubebuilder.io/reference/metrics.html
	metricsServerOptions := metricsserver.Options{
		BindAddress:   metricsAddr,
		SecureServing: secureMetrics,
		TLSOpts:       tlsOpts,
	}

	if secureMetrics {
		// FilterProvider is used to protect the metrics endpoint with authn/authz.
		// These configurations ensure that only authorized users and service accounts
		// can access the metrics endpoint. The RBAC are configured in 'config/rbac/kustomization.yaml'. More info:
		// https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.25.2/pkg/metrics/filters#WithAuthenticationAndAuthorization
		metricsServerOptions.FilterProvider = filters.WithAuthenticationAndAuthorization
	}

	// Without --metrics-cert-path, controller-runtime serves metrics with a
	// self-signed certificate it generates at start. A scraper that verifies
	// the certificate needs a real one: mount a Secret holding it (issued by
	// whatever the cluster issues certificates with) and pass its directory.
	if len(metricsCertPath) > 0 {
		setupLog.Info("Initializing metrics certificate watcher using provided certificates",
			"metrics-cert-path", metricsCertPath, "metrics-cert-name", metricsCertName, "metrics-cert-key", metricsCertKey)

		metricsServerOptions.CertDir = metricsCertPath
		metricsServerOptions.CertName = metricsCertName
		metricsServerOptions.KeyName = metricsCertKey
	}

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme:                 scheme,
		Metrics:                metricsServerOptions,
		HealthProbeBindAddress: probeAddr,
		Cache:                  controller.CacheOptions(),
		LeaderElection:         enableLeaderElection,
		LeaderElectionID:       "839a0df8.crewlet.ai",
		// Release the lease as soon as the manager stops, so a rolling update
		// hands leadership over at once instead of after a full LeaseDuration.
		// This is safe only because main returns right after mgr.Start does:
		// nothing runs once the lease is given up.
		LeaderElectionReleaseOnCancel: true,
	})
	if err != nil {
		setupLog.Error(err, "Failed to start manager")
		os.Exit(1)
	}

	gatewayAPI, err := controller.GatewayAPIInstalled(mgr.GetRESTMapper())
	if err != nil {
		setupLog.Error(err, "Failed to find out whether the cluster serves the Gateway API")
		os.Exit(1)
	}
	if !gatewayAPI {
		setupLog.Info("The cluster has no Gateway API HTTPRoute kind; EngineClasses that route through " +
			"Gateways are reported as not exposed until the operator restarts with it")
	}
	// The Deployment sets POD_NAMESPACE from the downward API. It is unset
	// when the manager runs outside the cluster (make run), where there is
	// no namespace for the engines' network policies to admit.
	operatorNamespace := os.Getenv("POD_NAMESPACE")
	if operatorNamespace == "" {
		setupLog.Info("POD_NAMESPACE is unset; the engines' network policies will not admit the operator's namespace")
	}
	podLabels, err := labels.ConvertSelectorToLabelsMap(operatorPodLabels)
	if err != nil || len(podLabels) == 0 {
		setupLog.Error(err, "--operator-pod-labels must be key=value pairs separated by commas", "value", operatorPodLabels)
		os.Exit(1)
	}
	engines := &controller.InClusterEngines{
		Reader:            mgr.GetAPIReader(),
		HTTPClient:        engine.NewHTTPClient(),
		OperatorNamespace: operatorNamespace,
	}
	if err := (&controller.CompanyReconciler{
		Client:            mgr.GetClient(),
		APIReader:         mgr.GetAPIReader(),
		GatewayAPI:        gatewayAPI,
		OperatorNamespace: operatorNamespace,
		OperatorPodLabels: podLabels,
		Engines:           engines,
		Recorder:          mgr.GetEventRecorder("crewlet-operator"),
		VaultTokenFile:    vaultTokenFile,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "company")
		os.Exit(1)
	}
	if err := (&controller.CompanyConfigReconciler{
		Client:            mgr.GetClient(),
		APIReader:         mgr.GetAPIReader(),
		Engines:           engines,
		OperatorNamespace: operatorNamespace,
		Recorder:          mgr.GetEventRecorder("crewlet-operator"),
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "companyconfig")
		os.Exit(1)
	}
	if err := (&controller.CompanyGaugesReconciler{
		Client:    mgr.GetClient(),
		APIReader: mgr.GetAPIReader(),
		Engines:   engines,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "companygauges")
		os.Exit(1)
	}
	if err := (&controller.EngineClassReconciler{
		Client:     mgr.GetClient(),
		APIReader:  mgr.GetAPIReader(),
		GatewayAPI: gatewayAPI,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "engineclass")
		os.Exit(1)
	}
	// +kubebuilder:scaffold:builder

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		setupLog.Error(err, "Failed to set up health check")
		os.Exit(1)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		setupLog.Error(err, "Failed to set up ready check")
		os.Exit(1)
	}

	setupLog.Info("Starting manager")
	if err := mgr.Start(ctrl.SetupSignalHandler()); err != nil {
		setupLog.Error(err, "Failed to run manager")
		os.Exit(1)
	}
}
