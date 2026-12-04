package controller

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"
	networkingv1ac "k8s.io/client-go/applyconfigurations/networking/v1"
	rbacv1ac "k8s.io/client-go/applyconfigurations/rbac/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/boxaccount"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// What wires a class's box service to its companies' engines (ADR-0014): the
// service's rights in each boxes namespace, the certificate it serves and the
// authority the engines trust it by, the engines' egress to it, and its report
// of each company on the Company's status.

// BoxRunnerRole is the ClusterRole that holds what a box service may do in a
// boxes namespace, granting nothing until a RoleBinding there binds it:
// config/sandboxd and the chart install it.
const BoxRunnerRole = "crewlet-box-runner"

// appNameLabel names the application an object is of.
const appNameLabel = "app.kubernetes.io/name"

// boxServiceBindingName is the RoleBinding in each boxes namespace that grants
// the class's box service BoxRunnerRole there.
const boxServiceBindingName = "crewlet-box-service"

// The certificate the operator issues a box service, and its authority: a CA
// of ten years, which the engines' pods read at start, and a serving
// certificate of a year, issued again a month before it lapses, which the
// service reads again when it changes.
const (
	boxServiceCAValidity   = 10 * 365 * 24 * time.Hour
	boxServiceCertValidity = 365 * 24 * time.Hour
	boxServiceCertRenew    = 30 * 24 * time.Hour
)

// The keys of the service's TLS Secret, and of the engine's token Secret
// that holds the authority it trusts the service by.
const (
	tlsCertKey = "tls.crt"
	tlsKeyKey  = "tls.key"
	tlsCAKey   = "ca.crt"
)

// boxServiceCADir is where an engine pod of a class with a box service reads
// the service's authority, and boxServiceCAVolume the volume it is on.
const (
	boxServiceCADir    = "/etc/crewlet/box-service-ca"
	boxServiceCAVolume = "box-service-ca"
	envSSLCertDir      = "SSL_CERT_DIR"
	// systemCertDir is the system's own directory, which SSL_CERT_DIR would
	// otherwise take the place of.
	systemCertDir = "/etc/ssl/certs"
)

// boxServiceReportStale is how old a report may be before the service is
// taken to have stopped serving the company: several of its 30-second sweeps.
const boxServiceReportStale = 3 * time.Minute

// boxServiceRefresh is how soon a Company of a class with a box service is
// reconciled again, so its status follows the service's report.
const boxServiceRefresh = 2 * time.Minute

// boxServiceTLSName is the service's TLS Secret, in its namespace, which its
// Deployment mounts.
func boxServiceTLSName(s *crewletaiv1alpha1.BoxServiceSettings) string { return s.ServiceName + "-tls" }

// boxServiceHost is the name the engines dial the service at.
func boxServiceHost(s *crewletaiv1alpha1.BoxServiceSettings) string {
	return s.ServiceName + "." + s.Namespace + ".svc"
}

// reconcileBoxServiceBinding grants the class's box service BoxRunnerRole in
// the Company's boxes namespace, and nowhere else, or removes the grant and
// the service's boxes where the class names no service. The service's ServiceAccount is named as its
// Service. A grant the API server refuses (the manager was given no right to
// bind the role) is reported, and holds nothing else back.
func (r *CompanyReconciler) reconcileBoxServiceBinding(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) (string, error) {
	boxes := c.Status.Namespaces.Boxes
	if boxes == "" {
		return "", nil
	}
	if !render.UsesBoxService(class) {
		// The condition is set while a class names a service and cleared once
		// what it left is gone: without it there is nothing to read, which an
		// install without the box service's rights would be refused.
		if meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionBoxServiceReported) == nil {
			return "", nil
		}
		return "", r.withdrawBoxService(ctx, boxes)
	}
	s := &class.Spec.BoxService
	existing := &metav1.PartialObjectMetadata{}
	existing.SetGroupVersionKind(rbacv1.SchemeGroupVersion.WithKind("RoleBinding"))
	err := r.APIReader.Get(ctx, types.NamespacedName{Namespace: boxes, Name: boxServiceBindingName}, existing)
	switch {
	case err == nil && existing.Labels[managedByLabel] != FieldOwner:
		return fmt.Sprintf("RoleBinding %s/%s exists and is not the operator's, so it grants box service %s/%s "+
			"nothing; remove it to have the operator grant the service the Company's boxes namespace.",
			boxes, boxServiceBindingName, s.Namespace, s.ServiceName), nil
	case err != nil && !apierrors.IsNotFound(err) && !apierrors.IsForbidden(err):
		return "", fmt.Errorf("reading RoleBinding %s/%s: %w", boxes, boxServiceBindingName, err)
	}
	binding := rbacv1ac.RoleBinding(boxServiceBindingName, boxes).
		WithLabels(labelsFor(c, componentBoxService)).
		WithRoleRef(rbacv1ac.RoleRef().WithAPIGroup(rbacv1.GroupName).WithKind("ClusterRole").WithName(BoxRunnerRole)).
		WithSubjects(rbacv1ac.Subject().WithKind(rbacv1.ServiceAccountKind).WithName(s.ServiceName).WithNamespace(s.Namespace))
	err = r.Apply(ctx, binding, client.FieldOwner(FieldOwner), client.ForceOwnership)
	if apierrors.IsForbidden(err) || apierrors.IsInvalid(err) {
		return fmt.Sprintf("The operator could not grant box service %s/%s the Company's boxes namespace %s "+
			"(RoleBinding %s to ClusterRole %s), so it makes no box for the Company: %s Install the operator's "+
			"box service rights (the chart's sandboxd.enabled, or config/sandboxd) and the ClusterRole.",
			s.Namespace, s.ServiceName, boxes, boxServiceBindingName, BoxRunnerRole, ended(err.Error())), nil
	}
	return "", err
}

// withdrawBoxService removes what a box service the class no longer names
// left in the Company's boxes namespace: the operator's grant first, so the
// service makes nothing there any more, then every pod and Secret it made,
// which nothing else would remove.
func (r *CompanyReconciler) withdrawBoxService(ctx context.Context, boxes string) error {
	binding := &metav1.PartialObjectMetadata{}
	binding.SetGroupVersionKind(rbacv1.SchemeGroupVersion.WithKind("RoleBinding"))
	err := r.APIReader.Get(ctx, types.NamespacedName{Namespace: boxes, Name: boxServiceBindingName}, binding)
	switch {
	case err == nil && binding.Labels[managedByLabel] == FieldOwner:
		uid := binding.UID
		if err := client.IgnoreNotFound(r.Delete(ctx, binding, client.Preconditions{UID: &uid})); err != nil {
			return fmt.Errorf("deleting RoleBinding %s/%s: %w", boxes, boxServiceBindingName, err)
		}
	case err != nil && !apierrors.IsNotFound(err) && !apierrors.IsForbidden(err):
		return fmt.Errorf("reading RoleBinding %s/%s: %w", boxes, boxServiceBindingName, err)
	}
	for _, kind := range []string{"Pod", "Secret"} {
		list := &metav1.PartialObjectMetadataList{}
		list.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind(kind + "List"))
		if err := r.APIReader.List(ctx, list, client.InNamespace(boxes),
			client.MatchingLabels{managedByLabel: boxaccount.ManagedBy}); err != nil {
			return fmt.Errorf("listing the box service's %ss in %s: %w", kind, boxes, err)
		}
		for i := range list.Items {
			obj := &list.Items[i]
			obj.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind(kind))
			uid := obj.UID
			// A box's processes have the second the service gives them.
			opts := []client.DeleteOption{client.Preconditions{UID: &uid}}
			if kind == "Pod" {
				opts = append(opts, client.GracePeriodSeconds(1))
			}
			if err := client.IgnoreNotFound(r.Delete(ctx, obj, opts...)); err != nil {
				return fmt.Errorf("deleting %s %s/%s of the box service: %w", kind, boxes, obj.Name, err)
			}
		}
	}
	return nil
}

// reconcileBoxServiceTLS keeps the service's TLS Secret and returns the
// authority its certificate chains to, which every engine of the class is
// given. A Secret of the name the operator did not make is the platform's
// own certificate, used as it is: its ca.crt is what the engines trust.
func (r *CompanyReconciler) reconcileBoxServiceTLS(ctx context.Context, class *crewletaiv1alpha1.EngineClass) ([]byte, error) {
	s := &class.Spec.BoxService
	key := types.NamespacedName{Namespace: s.Namespace, Name: boxServiceTLSName(s)}
	secret := &corev1.Secret{}
	err := r.APIReader.Get(ctx, key, secret)
	switch {
	case apierrors.IsNotFound(err):
		secret = nil
	case err != nil:
		return nil, fmt.Errorf("reading Secret %s: %w", key, err)
	case secret.Labels[managedByLabel] != FieldOwner:
		if len(secret.Data[tlsCAKey]) == 0 {
			return nil, fmt.Errorf("the box service's certificate Secret %s is not the operator's and holds no %s "+
				"to give the engines", key, tlsCAKey)
		}
		return secret.Data[tlsCAKey], nil
	}
	now := time.Now()
	var data map[string][]byte
	if secret != nil {
		data = secret.Data
	}
	issued, changed, err := issueBoxServiceCert(data, boxServiceHost(s), now)
	if err != nil {
		return nil, err
	}
	if !changed {
		return issued[tlsCAKey], nil
	}
	// The service's, which every company of the class names: no company's
	// labels, so no company's deletion takes it.
	labels := map[string]string{managedByLabel: FieldOwner, appNameLabel: "crewlet-sandboxd"}
	if secret == nil {
		err = r.Create(ctx, &corev1.Secret{Namespace: key.Namespace, Name: key.Name, Labels: labels,
			Type: corev1.SecretTypeOpaque, Data: issued}, client.FieldOwner(FieldOwner))
	} else {
		patched := secret.DeepCopy()
		patched.Data = issued
		err = r.Patch(ctx, patched, client.MergeFromWithOptions(secret, client.MergeFromWithOptimisticLock{}),
			client.FieldOwner(FieldOwner))
	}
	if err != nil {
		return nil, fmt.Errorf("writing Secret %s: %w", key, err)
	}
	return issued[tlsCAKey], nil
}

// issueBoxServiceCert returns the service's TLS data for host as of now: the
// data given where its authority holds and its certificate names host and
// lapses no sooner than boxServiceCertRenew, a certificate issued again by
// its authority where it does not, and a new authority where there is none.
func issueBoxServiceCert(data map[string][]byte, host string, now time.Time) (map[string][]byte, bool, error) {
	names := []string{host, host + ".cluster.local"}
	caCert, caKey := parseAuthority(data, names, now)
	if caCert != nil {
		if leaf, err := parseCert(data[tlsCertKey]); err == nil && leaf.CheckSignatureFrom(caCert) == nil &&
			slices.Contains(leaf.DNSNames, host) && now.Add(boxServiceCertRenew).Before(leaf.NotAfter) {
			if _, err := parseKey(data[tlsKeyKey]); err == nil {
				return data, false, nil
			}
		}
	}
	if caCert == nil {
		var err error
		caCert, caKey, err = newAuthority(names, now)
		if err != nil {
			return nil, false, err
		}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, false, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return nil, false, err
	}
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: host},
		DNSNames:     names,
		NotBefore:    now.Add(-time.Hour), NotAfter: now.Add(boxServiceCertValidity),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, caCert, &key.PublicKey, caKey)
	if err != nil {
		return nil, false, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, false, err
	}
	caKeyDER, err := x509.MarshalECPrivateKey(caKey)
	if err != nil {
		return nil, false, err
	}
	return map[string][]byte{
		tlsCertKey:   pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		tlsKeyKey:    pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
		tlsCAKey:     pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caCert.Raw}),
		caPrivateKey: pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: caKeyDER}),
	}, true, nil
}

// caPrivateKey is the authority's key in the service's TLS Secret, which the
// operator alone reads, to issue the certificate again: the service mounts
// the certificate and its key alone.
const caPrivateKey = "ca.key"

// parseAuthority is the authority data holds, nil where it holds none for
// names alone that is valid a year from now, past which it is replaced well
// before it lapses.
func parseAuthority(data map[string][]byte, names []string, now time.Time) (*x509.Certificate, *ecdsa.PrivateKey) {
	cert, err := parseCert(data[tlsCAKey])
	if err != nil || !cert.IsCA || now.Add(boxServiceCertValidity).After(cert.NotAfter) ||
		!cert.PermittedDNSDomainsCritical || !slices.Equal(cert.PermittedDNSDomains, names) {
		return nil, nil
	}
	key, err := parseKey(data[caPrivateKey])
	if err != nil {
		return nil, nil
	}
	if pub, ok := cert.PublicKey.(*ecdsa.PublicKey); !ok || !pub.Equal(&key.PublicKey) {
		return nil, nil
	}
	return cert, key
}

func parseCert(data []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("no PEM block")
	}
	return x509.ParseCertificate(block.Bytes)
}

func parseKey(data []byte) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("no PEM block")
	}
	return x509.ParseECPrivateKey(block.Bytes)
}

// newAuthority is a fresh self-signed authority, valid boxServiceCAValidity,
// that vouches for names alone: the engines add it to the authorities they
// trust every server by, so one that could vouch for any name would let
// whoever holds its key stand in for any server an engine dials.
func newAuthority(names []string, now time.Time) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return nil, nil, err
	}
	template := &x509.Certificate{
		SerialNumber:                serial,
		Subject:                     pkix.Name{CommonName: "crewlet box service authority"},
		NotBefore:                   now.Add(-time.Hour),
		NotAfter:                    now.Add(boxServiceCAValidity),
		IsCA:                        true,
		BasicConstraintsValid:       true,
		MaxPathLenZero:              true,
		KeyUsage:                    x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		PermittedDNSDomainsCritical: true,
		PermittedDNSDomains:         names,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	cert, err := x509.ParseCertificate(der)
	return cert, key, err
}

// BoxServiceCAKey is the key, in each engine pod's bootstrap Secret, of the
// authority the engine trusts its class's box service by: there, a new one
// changes the Secret's hash and so rolls the pods, which read it only at
// start.
const BoxServiceCAKey = "box-service-ca.crt"

// withBoxServiceCA gives an engine pod of a class with a box service the
// authority it trusts the service by, the BoxServiceCAKey of its bootstrap
// Secret alone, in a directory of its own that SSL_CERT_DIR adds to the
// system's (engineEnv).
func withBoxServiceCA(
	class *crewletaiv1alpha1.EngineClass, bootstrap string,
	spec *corev1ac.PodSpecApplyConfiguration, container *corev1ac.ContainerApplyConfiguration,
) {
	if !render.UsesBoxService(class) {
		return
	}
	spec.WithVolumes(corev1ac.Volume().WithName(boxServiceCAVolume).WithSecret(corev1ac.SecretVolumeSource().
		WithSecretName(bootstrap).
		WithItems(corev1ac.KeyToPath().WithKey(BoxServiceCAKey).WithPath(tlsCAKey)).
		WithDefaultMode(configFileMode)))
	container.WithVolumeMounts(corev1ac.VolumeMount().WithName(boxServiceCAVolume).
		WithMountPath(boxServiceCADir).WithReadOnly(true))
}

// boxServiceEgress admits an engine pod to its class's box service, in the
// service's namespace on its port, under networkPolicy Isolated; nothing for
// a class with none.
func boxServiceEgress(class *crewletaiv1alpha1.EngineClass) []*networkingv1ac.NetworkPolicyEgressRuleApplyConfiguration {
	if !render.UsesBoxService(class) {
		return nil
	}
	s := &class.Spec.BoxService
	port := s.Port
	if port == 0 {
		port = render.DefaultBoxServicePort
	}
	return []*networkingv1ac.NetworkPolicyEgressRuleApplyConfiguration{
		networkingv1ac.NetworkPolicyEgressRule().
			WithPorts(networkingv1ac.NetworkPolicyPort().WithProtocol(corev1.ProtocolTCP).WithPort(intstr.FromInt32(port))).
			WithTo(networkingv1ac.NetworkPolicyPeer().WithNamespaceSelector(metav1ac.LabelSelector().
				WithMatchLabels(map[string]string{corev1.LabelMetadataName: s.Namespace}))),
	}
}

// reportBoxService copies the service's report of the Company onto its
// status, and says on BoxServiceReported whether it is fresh, or why there
// is none: a grant the operator could not make (notBound), or a service
// that wrote none lately. Neither holds anything back. A report of another
// UID is of an earlier Company of the name, and none of this one's.
func (r *CompanyReconciler) reportBoxService(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, account types.NamespacedName,
	notBound string,
) error {
	cm := &corev1.ConfigMap{}
	err := r.APIReader.Get(ctx, account, cm)
	if err != nil && !apierrors.IsNotFound(err) && !apierrors.IsForbidden(err) {
		return fmt.Errorf("reading the box service's report %s: %w", account, err)
	}
	var report boxaccount.Report
	read := err == nil && cm.Labels[boxaccount.ReportLabel] == boxaccount.LabelValue &&
		json.Unmarshal([]byte(cm.Data[boxaccount.ReportKey]), &report) == nil && !report.ReportedAt.IsZero() &&
		report.UID == string(c.UID)
	if read {
		c.Status.BoxService = crewletaiv1alpha1.BoxServiceStatus{
			ReportedAt: &metav1.Time{Time: report.ReportedAt},
			Boxes:      new(int32(report.Boxes)), Paused: new(int32(report.Paused)), //nolint:gosec // counts of boxes
			MaxBoxes: new(report.MaxBoxes), BoxesMade: new(report.BoxesMade),
			AtCapacity: new(report.AtCapacity), BoxSeconds: new(report.BoxSeconds),
		}
	}
	s := &class.Spec.BoxService
	condition := metav1.Condition{
		Type: crewletaiv1alpha1.ConditionBoxServiceReported, Status: metav1.ConditionFalse,
		Reason: crewletaiv1alpha1.ReasonBoxServiceNotReporting, ObservedGeneration: c.Generation,
	}
	switch {
	case notBound != "":
		condition.Reason, condition.Message = crewletaiv1alpha1.ReasonBoxServiceNotBound, notBound
	case !read:
		condition.Message = fmt.Sprintf("Box service %s/%s has written no report of the Company (ConfigMap %s): it is "+
			"not running, or does not serve the Company's account yet.", s.Namespace, s.ServiceName, account)
	case time.Since(report.ReportedAt) > boxServiceReportStale:
		condition.Message = fmt.Sprintf("Box service %s/%s last reported the Company at %s, and reports every account "+
			"every 30 seconds while it runs.", s.Namespace, s.ServiceName, report.ReportedAt.UTC().Format(time.RFC3339))
	default:
		condition.Status = metav1.ConditionTrue
		condition.Reason = crewletaiv1alpha1.ReasonBoxServiceReporting
		condition.Message = fmt.Sprintf("Box service %s/%s serves the Company: %d of its %d boxes now.",
			s.Namespace, s.ServiceName, report.Boxes, report.MaxBoxes)
	}
	meta.SetStatusCondition(&c.Status.Conditions, condition)
	return nil
}

// clearBoxServiceStatus removes what a class's box service reported, where
// the class names none.
func clearBoxServiceStatus(c *crewletaiv1alpha1.Company) {
	c.Status.BoxService = crewletaiv1alpha1.BoxServiceStatus{}
	meta.RemoveStatusCondition(&c.Status.Conditions, crewletaiv1alpha1.ConditionBoxServiceReported)
}
