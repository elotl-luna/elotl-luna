// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"flag"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/spf13/cobra"
	"k8s.io/client-go/kubernetes"
	_ "k8s.io/client-go/plugin/pkg/client/auth" // sideeffect
	"k8s.io/klog/v2"
	metricsclientset "k8s.io/metrics/pkg/client/clientset/versioned"
	"sigs.k8s.io/controller-runtime/pkg/manager/signals"

	k8s "github.com/elotl-luna/elotl-luna/pkg/kubernetes"
	"github.com/elotl-luna/elotl-luna/pkg/luna"
	"github.com/elotl-luna/elotl-luna/pkg/luna/manager"
)

var (
	prometheusListenAddr string
	cloudProvider        luna.CloudProviderFlag
	kubeConfig           string
	clusterId            string
	namespace            string
	podName              string
	leaseName            string
	leaseDuration        time.Duration
	renewDeadline        time.Duration
	retryPeriod          time.Duration
	kubeQPS              float64
	kubeBurst            int

	Root = &cobra.Command{
		Use:     "luna-manager",
		Short:   "Scale node pools up and down",
		RunE:    rootRun,
		Version: Version,
	}
)

const podNamespaceFilename = "/var/run/secrets/kubernetes.io/serviceaccount/namespace"

func rootRun(cmd *cobra.Command, _ []string) error {
	ctx, cancel := context.WithCancel(signals.SetupSignalHandler())
	defer cancel()

	http.Handle("/metrics", promhttp.Handler())
	http.HandleFunc("/live", func(w http.ResponseWriter, r *http.Request) {
		if ctx.Err() == nil {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("OK"))
		} else {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(ctx.Err().Error()))
		}
	})
	var server = &http.Server{
		IdleTimeout:       20 * time.Second,
		ReadHeaderTimeout: 5 * time.Second,
		Addr:              prometheusListenAddr,
	}
	go func() {
		if err := server.ListenAndServe(); err != nil {
			klog.Fatalf("Cannot start a server: %s", err)
		}
	}()

	if namespace == "" {
		ns, err := os.ReadFile(podNamespaceFilename)
		if err != nil {
			klog.Errorf("Unable to read the namespace from %s: %s",
				podNamespaceFilename, err)
			return err
		}
		namespace = string(ns)
	}

	klog.Infof("Environment variables:\n%s\n", strings.Join(os.Environ(), ", "))

	config, err := k8s.CreateKubeCfg(kubeConfig, float32(kubeQPS), kubeBurst)
	if err != nil {
		return err
	}
	kubeClient, err := k8s.NewClientForConfig(config)
	if err != nil {
		return err
	}
	metricsClient, err := k8s.NewMetricsClientForConfig(config)
	if err != nil {
		return err
	}

	if leaseName == "" {
		// Run without leader election
		err = runManager(ctx, kubeClient, metricsClient)
	} else {
		err = manager.RunWithLeaderElection(
			ctx,
			cancel,
			func(ctx context.Context) error {
				return runManager(ctx, kubeClient, metricsClient)
			},
			kubeClient,
			namespace,
			podName,
			leaseName,
			leaseDuration,
			renewDeadline,
			retryPeriod,
		)
	}
	if err != nil {
		cancel()
		return err
	}

	return ctx.Err()
}

func runManager(
	ctx context.Context,
	kubeClient *kubernetes.Clientset,
	metricsClient *metricsclientset.Clientset,
) error {
	lunaFlags, err := luna.GetConf()
	if err != nil {
		return err
	}

	klog.Infof("Starting Luna manager %s running on %s", BuildVersion, cloudProvider)

	return manager.DualModeMain(
		ctx,
		string(cloudProvider),
		clusterId,
		namespace,
		kubeClient,
		metricsClient,
		lunaFlags,
	)
}

func init() {
	// Add the klog flags to the Root command
	var flagSet = flag.NewFlagSet("", flag.PanicOnError)
	flagSet.StringVar(&prometheusListenAddr, "prometheus-address", ":9090", "Prometheus listen address")
	flagSet.StringVar(&clusterId, "cluster-id", "", "Cluster ID")
	flagSet.StringVar(&kubeConfig, "kubeconfig", "", "Path to kubeconfig")
	flagSet.StringVar(&namespace, "namespace", "", "Namespace manager runs in")
	flagSet.Var(&cloudProvider, "cloud-provider", "Cloud provider")
	flagSet.StringVar(&podName, "pod-name", os.Getenv("POD_NAME"), "Name of this pod")
	flagSet.DurationVar(&leaseDuration, "lease-duration", 15*time.Second, "Lease duration")
	flagSet.DurationVar(&renewDeadline, "lease-renew-deadline", 10*time.Second, "Renew deadline")
	flagSet.DurationVar(&retryPeriod, "lease-retry-period", 2*time.Second, "Retry period")
	flagSet.StringVar(&leaseName, "lease-name", "", "Unique name for the lease. If empty disables leader election.")
	flagSet.Float64Var(&kubeQPS, "kube-qps", float64(k8s.DefaultKubeClientQPS),
		"How many calls per second the Kubernetes client may make on average")
	flagSet.IntVar(&kubeBurst, "kube-burst", k8s.DefaultKubeClientBurst,
		"How many calls the Kubernetes client may make at once")

	klog.InitFlags(flagSet)
	Root.Flags().AddGoFlagSet(flagSet)
	Root.Flags().SortFlags = false
}
