package sandboxd

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/cache"

	"github.com/crewlet/crewlet-operator/internal/boxaccount"
)

// Options are how crewlet-sandboxd runs.
type Options struct {
	// Namespace is the service's own, where it reads each account and keeps
	// each account's report.
	Namespace string
	// Listen is the address the protocol is served on, over TLS with the
	// certificate and key in CertFile and KeyFile, read again when they
	// change.
	Listen, CertFile, KeyFile string
	// ProbeListen is the address /healthz and /readyz are served on, plain.
	ProbeListen string
	// MaxBoxes bounds the boxes the service runs across every account.
	MaxBoxes int
	// MaxLease bounds the leases a box may be made with.
	MaxLease time.Duration
	// MaxStreams bounds the operations each account runs in its boxes at once.
	MaxStreams int
	// MaxHolding and MaxHoldingPerCompany bound the bytes of the answers
	// being read at once, across every account and of each.
	MaxHolding, MaxHoldingPerCompany int
	// OperationTimeout bounds one operation, and StreamTimeout a stalled
	// exec stream.
	OperationTimeout, StreamTimeout time.Duration
	// MaxExecTimeout bounds how long an exec runs.
	MaxExecTimeout time.Duration
	// AgentImage is the service's own image.
	AgentImage string
	// ReadyWithin bounds how long a box may take to start.
	ReadyWithin time.Duration
	// SweepEvery is how often leases are read and accounts reported.
	SweepEvery time.Duration
}

// Run serves the protocol until ctx ends.
func Run(ctx context.Context, config *rest.Config, opts *Options, log *slog.Logger) error {
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return err
	}
	accounts := &AccountStore{Log: log}
	factory := informers.NewSharedInformerFactoryWithOptions(client, 10*time.Minute,
		informers.WithNamespace(opts.Namespace),
		informers.WithTweakListOptions(func(o *metav1.ListOptions) { o.LabelSelector = boxaccount.Label + "=" + boxaccount.LabelValue }))
	secrets := factory.Core().V1().Secrets().Informer()
	if _, err := secrets.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    func(obj any) { setAccount(accounts, obj) },
		UpdateFunc: func(_, obj any) { setAccount(accounts, obj) },
		DeleteFunc: func(obj any) {
			if tomb, ok := obj.(cache.DeletedFinalStateUnknown); ok {
				obj = tomb.Obj
			}
			if s, ok := obj.(*corev1.Secret); ok {
				accounts.Delete(s.Name)
			}
		},
	}); err != nil {
		return err
	}
	factory.Start(ctx.Done())

	server := &Server{
		Cluster:    &Kube{Client: client, Config: config, AgentImage: opts.AgentImage, ReadyWithin: opts.ReadyWithin},
		Accounts:   accounts,
		MaxBoxes:   opts.MaxBoxes,
		MaxLease:   opts.MaxLease,
		MaxStreams: opts.MaxStreams,
		MaxHolding: opts.MaxHolding, MaxHoldingPerAccount: opts.MaxHoldingPerCompany,
		OperationTimeout: opts.OperationTimeout, StreamTimeout: opts.StreamTimeout,
		MaxExecTimeout: opts.MaxExecTimeout,
		AgentImage:     opts.AgentImage,
		Log:            log,
	}
	reporter := &ConfigMapReporter{Client: client, Namespace: opts.Namespace}
	var ready atomic.Bool
	probes := &http.Server{Addr: opts.ProbeListen, ReadHeaderTimeout: 10 * time.Second, Handler: probeHandler(&ready)}
	certs := &certFiles{cert: opts.CertFile, key: opts.KeyFile}
	if _, err := certs.get(nil); err != nil {
		return fmt.Errorf("the service's certificate: %w", err)
	}
	protocol := protocolServer(opts, server, certs, log)

	errs := make(chan error, 2)
	go func() { errs <- serveUntil(ctx, probes, func(l net.Listener) error { return probes.Serve(l) }) }()
	if !cache.WaitForCacheSync(ctx.Done(), secrets.HasSynced) {
		return errors.New("the accounts were never read")
	}
	if err := server.Load(ctx, reporter); err != nil {
		return fmt.Errorf("reading the accounts' reports: %w", err)
	}
	go server.Sweeps(ctx, opts.SweepEvery, reporter)
	go func() {
		errs <- serveUntil(ctx, protocol, func(l net.Listener) error { return protocol.ServeTLS(l, "", "") })
	}()
	ready.Store(true)
	log.Info("serving boxes", "listen", opts.Listen, "namespace", opts.Namespace, "maxBoxes", opts.MaxBoxes,
		"maxLease", opts.MaxLease.String(), "maxStreamsPerCompany", opts.MaxStreams,
		"maxAnswerBytes", server.maxHolding(), "maxAnswerBytesPerCompany", server.maxHoldingPerAccount(),
		"operationTimeout", server.operationTimeout().String(), "streamTimeout", server.streamTimeout().String(),
		"maxExecTimeout", server.maxExecTimeout().String())
	select {
	case <-ctx.Done():
		return nil
	case err := <-errs:
		return err
	}
}

// protocolServer serves the protocol. No request is read or answered for
// longer than an operation may run and its answer take, so a connection
// that stops reading or writing is closed.
func protocolServer(opts *Options, server *Server, certs *certFiles, log *slog.Logger) *http.Server {
	most := server.operationTimeout() + server.streamTimeout()
	return &http.Server{
		Addr: opts.Listen, Handler: server.Handler(),
		ReadHeaderTimeout: 30 * time.Second, ReadTimeout: most, WriteTimeout: most, IdleTimeout: 2 * time.Minute,
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: certs.get},
		ErrorLog:  slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
}

func setAccount(accounts *AccountStore, obj any) {
	if s, ok := obj.(*corev1.Secret); ok {
		accounts.Set(s)
	}
}

// serveUntil serves s on its address until ctx ends, then shuts it down.
func serveUntil(ctx context.Context, s *http.Server, serve func(net.Listener) error) error {
	l, err := net.Listen("tcp", s.Addr)
	if err != nil {
		return err
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_ = s.Shutdown(shutdown)
	}()
	if err := serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// probeHandler answers /healthz while the process lives and /readyz once
// the accounts are read and the protocol served.
func probeHandler(ready *atomic.Bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if !ready.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	return mux
}

// certFiles is a certificate and key on disk, read again whenever either
// changes, so a renewed certificate is served without a restart.
type certFiles struct {
	cert, key string

	mu      sync.Mutex
	loaded  *tls.Certificate
	changed time.Time
}

func (c *certFiles) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	latest := time.Time{}
	for _, f := range []string{c.cert, c.key} {
		info, err := os.Stat(f)
		if err != nil {
			return nil, err
		}
		if info.ModTime().After(latest) {
			latest = info.ModTime()
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.loaded != nil && !latest.After(c.changed) {
		return c.loaded, nil
	}
	pair, err := tls.LoadX509KeyPair(c.cert, c.key)
	if err != nil {
		if c.loaded != nil {
			return c.loaded, nil
		}
		return nil, err
	}
	c.loaded, c.changed = &pair, latest
	return c.loaded, nil
}
