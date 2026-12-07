// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"flag"
	"fmt"
	"os"

	k8s "k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"
	controllerruntime "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/config"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/manager/signals"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	"github.com/elotl-luna/elotl-luna/pkg/kubernetes"
	"github.com/elotl-luna/elotl-luna/pkg/luna"
	lunaWebhook "github.com/elotl-luna/elotl-luna/pkg/luna/webhook"
)

var (
	BuildVersion = "N/A"
	BuildTime    = "N/A"
	BuildCommit  = "N/A"
)

func main() {
	var (
		version              bool
		webhookPort          int
		prometheusListenAddr string
		certDir              string
		cloudProvider        luna.CloudProviderFlag
		flagSet              = flag.NewFlagSet("", flag.PanicOnError)
	)

	klog.InitFlags(flagSet)
	flagSet.IntVar(&webhookPort, "port", 8443, "Webhook port")
	flagSet.StringVar(&prometheusListenAddr, "prometheus-address", ":9090", "Prometheus listen address")
	flagSet.StringVar(&certDir, "cert-dir", "/certs/", "Webhook certificate folder")
	flagSet.Var(&cloudProvider, "cloud-provider", "Cloud provider")
	flagSet.BoolVar(&version, "version", false, "show version and exit")
	controllerruntime.SetLogger(klog.Background())

	if err := flagSet.Parse(os.Args[1:]); err != nil {
		klog.Fatal(err)
	}
	if version {
		fmt.Println(Version)
		os.Exit(0)
	}

	lunaConf, err := luna.GetConf()
	if err != nil {
		klog.Exitf("%s", err)
	}

	// Setup a Manager
	klog.Info("setting up manager")
	mgr, err := manager.New(config.GetConfigOrDie(), manager.Options{
		HealthProbeBindAddress: prometheusListenAddr,
		WebhookServer: webhook.NewServer(webhook.Options{
			Port:    webhookPort,
			CertDir: certDir,
		}),
	})
	if err != nil {
		klog.Exitf("unable to set up overall controller manager %s", err)
	}
	if err := mgr.AddReadyzCheck("webhook-ready", healthz.Ping); err != nil {
		klog.Exitf("unable to set up readiness check: %s", err)
	}
	ctx := signals.SetupSignalHandler()

	// Setup webhooks
	klog.Info("setting up webhook server")
	hookServer := mgr.GetWebhookServer()

	// Setup PVC Lister
	clientSet := k8s.NewForConfigOrDie(mgr.GetConfig())
	listerStopChannel := make(chan struct{})
	pvcLister := kubernetes.NewPVCLister(clientSet, listerStopChannel)
	pvLister := kubernetes.NewPVLister(clientSet, listerStopChannel)
	scLister := kubernetes.NewSCLister(clientSet, listerStopChannel)

	// Ensure that a designation for Luna-managed pods has been defined.
	if len(lunaConf.Labels) == 0 && len(lunaConf.PodAnnotations) == 0 {
		klog.Exit("no luna-managed pod designation has been defined")
	}

	eventRecorder := luna.CreateEventRecorder(clientSet, lunaConf.AppName)

	handler, err := lunaWebhook.NewMutatingHandler(
		lunaConf,
		pvcLister,
		pvLister,
		scLister,
		string(cloudProvider),
		eventRecorder,
	)
	if err != nil {
		klog.Exitf("%s", err)
	}

	hookServer.Register("/mutate", &webhook.Admission{Handler: handler})

	klog.Info("starting manager")
	if err := mgr.Start(ctx); err != nil {
		klog.Exitf("unable to run manager %s", err)
	}
}
