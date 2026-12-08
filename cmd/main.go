/*
Copyright 2024. projectsveltos.io. All rights reserved.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"net/http/pprof"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	// Import all Kubernetes client auth plugins (e.g. Azure, GCP, OIDC, etc.)
	// to ensure that exec-entrypoint and run can make use of them.
	_ "k8s.io/client-go/plugin/pkg/client/auth"

	"github.com/go-logr/logr"
	"github.com/spf13/pflag"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	cliflag "k8s.io/component-base/cli/flag"
	"k8s.io/klog/v2"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/metrics/filters"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	//+kubebuilder:scaffold:imports

	libsveltosv1beta1 "github.com/projectsveltos/libsveltos/api/v1beta1"
	"github.com/projectsveltos/libsveltos/lib/crd"
	logs "github.com/projectsveltos/libsveltos/lib/logsettings"
	"github.com/projectsveltos/ui-backend/internal/controller"
	"github.com/projectsveltos/ui-backend/internal/server"
)

var (
	setupLog               = ctrl.Log.WithName("setup")
	diagnosticsAddress     string
	concurrentReconciles   int
	restConfigQPS          float32
	restConfigBurst        int
	webhookPort            int
	syncPeriod             time.Duration
	healthAddr             string
	profilerAddress        string
	httpPort               string
	oidcProxyHost          string
	oidcProxyCAFile        string
	oidcProxyAPIServerHost string
)

const (
	defaultReconcilers = 10
	mebibytes_bytes    = 1 << 20
	// memoryLimitCoefficient is the fraction of the container memory limit that
	// GOMEMLIMIT is set to. Kept below 1 so Go's GC reacts to memory pressure
	// and frees memory before the kubelet OOM-kills the container.
	memoryLimitCoefficient = 0.75
)

// Add RBAC for the authorized diagnostics endpoint.
//+kubebuilder:rbac:groups=authentication.k8s.io,resources=tokenreviews,verbs=create
//+kubebuilder:rbac:groups=authorization.k8s.io,resources=subjectaccessreviews,verbs=create

// Add RBAC to detect if ClusterAPI is installed
//+kubebuilder:rbac:groups=apiextensions.k8s.io,resources=customresourcedefinitions,verbs=get;list;watch

//+kubebuilder:rbac:groups=lib.projectsveltos.io,resources=debuggingconfigurations,verbs=get;list;watch
//+kubebuilder:rbac:groups=config.projectsveltos.io,resources=clusterconfigurations,verbs=get;list;watch
//+kubebuilder:rbac:groups=config.projectsveltos.io,resources=clusterreports,verbs=get;list;watch
//+kubebuilder:rbac:groups=config.projectsveltos.io,resources=clusterpromotions,verbs=get;list;watch
//+kubebuilder:rbac:groups=config.projectsveltos.io,resources=clusterpromotions/status,verbs=get;list;watch

//+kubebuilder:rbac:groups=lib.projectsveltos.io,resources=eventtriggers,verbs=get;list;watch
//+kubebuilder:rbac:groups=lib.projectsveltos.io,resources=eventtriggers/status,verbs=get;list;watch
//+kubebuilder:rbac:groups=lib.projectsveltos.io,resources=eventsources,verbs=get;list;watch
//+kubebuilder:rbac:groups=lib.projectsveltos.io,resources=eventsources/status,verbs=get;list;watch
//+kubebuilder:rbac:groups=lib.projectsveltos.io,resources=eventreports,verbs=get;list;watch
//+kubebuilder:rbac:groups=lib.projectsveltos.io,resources=eventreports/status,verbs=get;list;watch

//+kubebuilder:rbac:groups=lib.projectsveltos.io,resources=classifiers,verbs=get;list;watch
//+kubebuilder:rbac:groups=lib.projectsveltos.io,resources=classifiers/status,verbs=get;list;watch
//+kubebuilder:rbac:groups=lib.projectsveltos.io,resources=managementclusterclassifiers,verbs=get;list;watch
//+kubebuilder:rbac:groups=lib.projectsveltos.io,resources=managementclusterclassifiers/status,verbs=get;list;watch
//+kubebuilder:rbac:groups=lib.projectsveltos.io,resources=classifierreports,verbs=get;list;watch
//+kubebuilder:rbac:groups=lib.projectsveltos.io,resources=managementclusterclassifierreports,verbs=get;list;watch

func main() {
	scheme, err := controller.InitScheme()
	if err != nil {
		os.Exit(1)
	}

	klog.InitFlags(nil)

	initFlags(pflag.CommandLine)
	pflag.CommandLine.SetNormalizeFunc(cliflag.WordSepNormalizeFunc)
	pflag.CommandLine.AddGoFlagSet(flag.CommandLine)
	pflag.Parse()

	ctrl.SetLogger(klog.Background())

	// The value is sent as a Host header: a scheme or a path would produce a malformed one
	if strings.Contains(oidcProxyAPIServerHost, "/") {
		setupLog.Error(fmt.Errorf("invalid value %q", oidcProxyAPIServerHost),
			"--oidc-proxy-api-server-host must be a hostname or hostname:port, without scheme or path")
		os.Exit(1)
	}

	ctrlOptions := ctrl.Options{
		Scheme:                 scheme,
		Metrics:                getDiagnosticsOptions(),
		HealthProbeBindAddress: healthAddr,
		WebhookServer: webhook.NewServer(
			webhook.Options{
				Port: webhookPort,
			}),
		Cache: cache.Options{
			SyncPeriod: &syncPeriod,
			// ui-backend never reads managedFields; stripping them before they
			// are committed to the cache significantly reduces its memory usage.
			DefaultTransform: cache.TransformStripManagedFields(),
			ByObject: map[client.Object]cache.ByObject{
				// The collected resources of a report are never read and are the one large field.
				&libsveltosv1beta1.HealthCheckReport{}: {Transform: server.TransformHealthCheckReport()},
			},
		},
		PprofBindAddress: profilerAddress,
	}

	restConfig := ctrl.GetConfigOrDie()
	restConfig.QPS = restConfigQPS
	restConfig.Burst = restConfigBurst

	mgr, err := ctrl.NewManager(restConfig, ctrlOptions)
	if err != nil {
		setupLog.Error(err, "unable to start manager")
		os.Exit(1)
	}

	// Setup the context that's going to be used in controllers and for the manager.
	ctx := ctrl.SetupSignalHandler()

	logs.RegisterForLogSettings(ctx,
		libsveltosv1beta1.ComponentUIBackend, ctrl.Log.WithName("log-setter"),
		ctrl.GetConfigOrDie())

	setMemoryLimit(ctrl.Log.WithName("memory-usage"))
	go printMemUsage(ctrl.Log.WithName("memory-usage"))

	server.InitializeManagerInstance(ctx, mgr.GetConfig(), mgr.GetClient(), scheme,
		httpPort, ctrl.Log.WithName("gin"))
	server.SetOIDCProxyConfig(oidcProxyHost, oidcProxyCAFile, oidcProxyAPIServerHost)

	startSveltosClusterController(mgr)
	startClusterSummaryController(mgr)
	startClusterProfileController(mgr)
	startProfileController(mgr)
	startHealthCheckController(mgr)
	startHealthCheckReportController(mgr)
	//+kubebuilder:scaffold:builder

	setupChecks(mgr)

	go startClusterController(ctx, mgr, setupLog)

	setupLog.Info("starting manager")
	if err := mgr.Start(ctx); err != nil {
		setupLog.Error(err, "problem running manager")
		os.Exit(1)
	}
}

func initFlags(fs *pflag.FlagSet) {
	fs.StringVar(&diagnosticsAddress, "diagnostics-address", ":8443",
		"The address the diagnostics endpoint binds to. Per default metrics are served via https and with"+
			"authentication/authorization. To serve via http and without authentication/authorization set --insecure-diagnostics."+
			"If --insecure-diagnostics is not set the diagnostics endpoint also serves pprof endpoints")

	fs.StringVar(&healthAddr, "health-addr", ":9440",
		"The address the health endpoint binds to.")

	fs.StringVar(&profilerAddress, "profiler-address", "",
		"Bind address to expose the pprof profiler (e.g. localhost:6060)")

	fs.StringVar(&httpPort, "http-port", ":8080",
		"The service port (e.g. :8080)")

	fs.IntVar(&concurrentReconciles, "concurrent-reconciles", defaultReconcilers,
		"concurrent reconciles is the maximum number of concurrent Reconciles which can be run. Defaults to 10")

	const defautlRestConfigQPS = 20
	fs.Float32Var(&restConfigQPS, "kube-api-qps", defautlRestConfigQPS,
		fmt.Sprintf("Maximum queries per second from the controller client to the Kubernetes API server. Defaults to %d",
			defautlRestConfigQPS))

	const defaultRestConfigBurst = 30
	fs.IntVar(&restConfigBurst, "kube-api-burst", defaultRestConfigBurst,
		fmt.Sprintf("Maximum number of queries that should be allowed in one burst from the controller client to the Kubernetes API server. Default %d",
			defaultRestConfigBurst))

	const defaultWebhookPort = 9443
	fs.IntVar(&webhookPort, "webhook-port", defaultWebhookPort,
		"Webhook Server port")

	const defaultSyncPeriod = 10
	fs.DurationVar(&syncPeriod, "sync-period", defaultSyncPeriod*time.Minute,
		fmt.Sprintf("The minimum interval at which watched resources are reconciled (e.g. 15m). Default: %d minutes",
			defaultSyncPeriod))

	fs.StringVar(&oidcProxyHost, "oidc-proxy-host", "",
		"Host (scheme://host:port) of an OIDC-aware authenticating proxy (e.g. kube-oidc-proxy) sitting in front of "+
			"the API server. When set, the dashboard user's own bearer token is sent here instead of the API server "+
			"directly. Use this when the API server itself isn't configured for OIDC; leave unset otherwise. "+
			"Every user token goes to the proxy, including a ServiceAccount token pasted into the dashboard: the "+
			"proxy refuses those unless token passthrough is enabled on it.")

	fs.StringVar(&oidcProxyCAFile, "oidc-proxy-ca-file", "",
		"Path to a PEM CA bundle used to verify the TLS certificate presented by --oidc-proxy-host. Ignored if "+
			"--oidc-proxy-host is unset. If left empty while --oidc-proxy-host is set, the system's default trust "+
			"store is used instead of pinning to a specific CA.")

	fs.StringVar(&oidcProxyAPIServerHost, "oidc-proxy-api-server-host", "",
		"Hostname (or hostname:port) of the API server, sent as the Host header on the requests to "+
			"--oidc-proxy-host. The proxy forwards that header to the API server, and a load balancer in front of "+
			"the API server can reject a Host that does not match its TLS server name (HTTP 421 Misdirected "+
			"Request). Only the header changes: the connection to the proxy and its certificate check do not. "+
			"Ignored if --oidc-proxy-host is unset. If left empty, the Host header is the address of the proxy. "+
			"Do not set it when the proxy is reached through an Ingress or a load balancer that routes by host.")
}

func setupChecks(mgr ctrl.Manager) {
	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		setupLog.Error(err, "unable to set up health check")
		os.Exit(1)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		setupLog.Error(err, "unable to set up ready check")
		os.Exit(1)
	}
}

// capiCRDHandler restarts process if a CAPI CRD is updated
func capiCRDHandler(gvk *schema.GroupVersionKind, action crd.ChangeType) {
	if action == crd.Modify {
		return
	}
	if gvk.Group == clusterv1.GroupVersion.Group {
		if killErr := syscall.Kill(syscall.Getpid(), syscall.SIGTERM); killErr != nil {
			panic("kill -TERM failed")
		}
	}
}

// isCAPIInstalled returns true if CAPI is installed, false otherwise
func isCAPIInstalled(ctx context.Context, c client.Client) (bool, error) {
	clusterCRD := &apiextensionsv1.CustomResourceDefinition{}

	err := c.Get(ctx, types.NamespacedName{Name: "clusters.cluster.x-k8s.io"}, clusterCRD)
	if err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}

	return true, nil
}

func startClusterController(ctx context.Context, mgr ctrl.Manager, logger logr.Logger) {
	const maxRetries = 20
	retries := 0
	for {
		capiPresent, err := isCAPIInstalled(ctx, mgr.GetClient())
		if err != nil {
			if retries < maxRetries {
				logger.Info(fmt.Sprintf("failed to verify if CAPI is present: %v", err))
				time.Sleep(time.Second)
			}
			retries++
		} else {
			if !capiPresent {
				setupLog.V(logs.LogInfo).Info("CAPI currently not present. Starting CRD watcher")
				go crd.WatchCustomResourceDefinition(ctx, mgr.GetConfig(), capiCRDHandler, setupLog)
			} else {
				setupLog.V(logs.LogInfo).Info("CAPI present. Start Cluster controller")
				if err = (&controller.ClusterReconciler{
					Client:               mgr.GetClient(),
					Scheme:               mgr.GetScheme(),
					ConcurrentReconciles: concurrentReconciles,
				}).SetupWithManager(mgr); err != nil {
					logger.Error(err, "unable to create controller", "controller", "Cluster")
					continue
				}
			}
			return
		}
	}
}

// getDiagnosticsOptions returns metrics options which can be used to configure a Manager.
func getDiagnosticsOptions() metricsserver.Options {
	// If "--insecure-diagnostics" is not set, serve metrics via https
	// and with authentication/authorization. As the endpoint is protected,
	// we also serve pprof endpoints and an endpoint to change the log level.
	return metricsserver.Options{
		BindAddress:    diagnosticsAddress,
		SecureServing:  true,
		FilterProvider: filters.WithAuthenticationAndAuthorization,
		ExtraHandlers: map[string]http.Handler{
			// Add pprof handler.
			"/debug/pprof/":        http.HandlerFunc(pprof.Index),
			"/debug/pprof/cmdline": http.HandlerFunc(pprof.Cmdline),
			"/debug/pprof/profile": http.HandlerFunc(pprof.Profile),
			"/debug/pprof/symbol":  http.HandlerFunc(pprof.Symbol),
			"/debug/pprof/trace":   http.HandlerFunc(pprof.Trace),
			"/debug/pprof/heap":    pprof.Handler("heap"),
		},
	}
}

// setMemoryLimit configures GOMEMLIMIT from the container's memory limit,
// read via the TOTAL_MEMORY_LIMIT env var (populated by a resourceFieldRef to
// limits.memory in the deployment manifest). No-op if the env var is unset or
// invalid, e.g. when running outside the container manifest.
func setMemoryLimit(logger logr.Logger) {
	limitStr := os.Getenv("TOTAL_MEMORY_LIMIT")
	if limitStr == "" {
		return
	}

	quantity, err := resource.ParseQuantity(limitStr)
	if err != nil {
		logger.Error(err, "failed to parse TOTAL_MEMORY_LIMIT", "value", limitStr)
		return
	}

	limitBytes := quantity.Value()
	if limitBytes <= 0 {
		return
	}

	aggressiveLimit := int64(float64(limitBytes) * memoryLimitCoefficient)
	debug.SetMemoryLimit(aggressiveLimit)

	var goLimitMiB uint64
	if aggressiveLimit > 0 {
		goLimitMiB = bToMb(uint64(aggressiveLimit))
	}

	logger.V(logs.LogDebug).Info("configured GOMEMLIMIT",
		"container_limit_mib", bToMb(uint64(limitBytes)),
		"go_limit_mib", goLimitMiB)
}

// printMemUsage memory stats. Call GC
func printMemUsage(logger logr.Logger) {
	for {
		time.Sleep(time.Minute)
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		// For info on each, see: /pkg/runtime/#MemStats
		l := logger.WithValues("Alloc (MiB)", bToMb(m.Alloc)).
			WithValues("TotalAlloc (MiB)", bToMb(m.TotalAlloc)).
			WithValues("Sys (MiB)", bToMb(m.Sys)).
			WithValues("NumGC", m.NumGC)
		l.V(logs.LogInfo).Info("memory stats")
		runtime.GC()
	}
}

func bToMb(b uint64) uint64 {
	return b / mebibytes_bytes
}

func startSveltosClusterController(mgr manager.Manager) {
	sveltosClusterReconciler := getSveltosClusterReconciler(mgr)
	err := sveltosClusterReconciler.SetupWithManager(mgr)
	if err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "SveltosCluster")
		os.Exit(1)
	}
}

func getSveltosClusterReconciler(mgr manager.Manager) *controller.SveltosClusterReconciler {
	return &controller.SveltosClusterReconciler{
		Client:               mgr.GetClient(),
		Scheme:               mgr.GetScheme(),
		ConcurrentReconciles: concurrentReconciles,
	}
}

func startClusterSummaryController(mgr manager.Manager) {
	clusterSummaryReconciler := getClusterSummaryReconciler(mgr)
	err := clusterSummaryReconciler.SetupWithManager(mgr)
	if err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "ClusterSummary")
		os.Exit(1)
	}
}

func getClusterSummaryReconciler(mgr manager.Manager) *controller.ClusterSummaryReconciler {
	return &controller.ClusterSummaryReconciler{
		Client:               mgr.GetClient(),
		Scheme:               mgr.GetScheme(),
		ConcurrentReconciles: concurrentReconciles,
	}
}

func startHealthCheckController(mgr manager.Manager) {
	healthCheckReconciler := &controller.HealthCheckReconciler{
		Client:               mgr.GetClient(),
		Scheme:               mgr.GetScheme(),
		ConcurrentReconciles: concurrentReconciles,
	}
	if err := healthCheckReconciler.SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "HealthCheck")
		os.Exit(1)
	}
}

func startHealthCheckReportController(mgr manager.Manager) {
	healthCheckReportReconciler := &controller.HealthCheckReportReconciler{
		Client:               mgr.GetClient(),
		Scheme:               mgr.GetScheme(),
		ConcurrentReconciles: concurrentReconciles,
	}
	if err := healthCheckReportReconciler.SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "HealthCheckReport")
		os.Exit(1)
	}
}

func startClusterProfileController(mgr manager.Manager) {
	clusterProfileReconciler := getClusterProfileReconciler(mgr)
	err := clusterProfileReconciler.SetupWithManager(mgr)
	if err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "ClusterProfile")
		os.Exit(1)
	}
}

func getClusterProfileReconciler(mgr manager.Manager) *controller.ClusterProfileReconciler {
	return &controller.ClusterProfileReconciler{
		Client:               mgr.GetClient(),
		Scheme:               mgr.GetScheme(),
		ConcurrentReconciles: concurrentReconciles,
	}
}

func startProfileController(mgr manager.Manager) {
	profileReconciler := getProfileReconciler(mgr)
	err := profileReconciler.SetupWithManager(mgr)
	if err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "Profile")
		os.Exit(1)
	}
}

func getProfileReconciler(mgr manager.Manager) *controller.ProfileReconciler {
	return &controller.ProfileReconciler{
		Client:               mgr.GetClient(),
		Scheme:               mgr.GetScheme(),
		ConcurrentReconciles: concurrentReconciles,
	}
}
