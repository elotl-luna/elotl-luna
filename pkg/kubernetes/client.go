// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"fmt"
	"strings"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	metricsclientset "k8s.io/metrics/pkg/client/clientset/versioned"
)

// DefaultKubeClientQPS and DefaultKubeClientBurst are the client-side rate limits the manager's Kubernetes client
// gets unless it is configured with others. Before the limits were options, only NewClientAndConfig set them; the
// manager set none, and so used client-go's own defaults of 5 and 10, per API group client.
const (
	DefaultKubeClientQPS   float32 = 40
	DefaultKubeClientBurst int     = 60
)

// CreateKubeCfg builds the configuration of the manager's Kubernetes client, with the given client-side rate
// limits: qps is how many calls per second it makes on average, and burst how many it may make at once.
func CreateKubeCfg(kubeConfig string, qps float32, burst int) (cfg *rest.Config, err error) {
	if kubeConfig != "" {
		cfg, err = clientcmd.BuildConfigFromFlags("", kubeConfig)
		if err != nil {
			err = fmt.Errorf("unable to build k8s client from config file %s. Error: %v", kubeConfig, err)
			return
		}
	} else {
		cfg, err = rest.InClusterConfig()
		if err != nil {
			err = fmt.Errorf("unable to get incluster kubeconfig: %s", err)
			return
		}
	}
	cfg.QPS = qps
	cfg.Burst = burst
	return
}

func CreateKubeClient(kubeConfig string) (client *kubernetes.Clientset, err error) {
	cfg, err := CreateKubeCfg(kubeConfig, DefaultKubeClientQPS, DefaultKubeClientBurst)
	if err != nil {
		return
	}
	return kubernetes.NewForConfig(cfg)
}

func NewClientForConfig(c *rest.Config) (*kubernetes.Clientset, error) {
	return kubernetes.NewForConfig(c)
}

func NewMetricsClientForConfig(c *rest.Config) (*metricsclientset.Clientset, error) {
	return metricsclientset.NewForConfig(c)
}

func GetKubernetesServerVersion(client kubernetes.Interface) (string, error) {
	versionInfo, err := client.Discovery().ServerVersion()
	if err != nil {
		return "", err
	}

	kubernetesVersion := ""
	if len(versionInfo.Major) > 0 && len(versionInfo.Minor) > 0 {
		kubernetesVersion = fmt.Sprintf("%s.%s", versionInfo.Major, versionInfo.Minor)
	}
	kubernetesVersion = strings.ReplaceAll(kubernetesVersion, "+", "")
	return kubernetesVersion, nil
}

func NewClientAndConfig(kubeConfig string, qps float32, burst int) (client.Client, *rest.Config, error) {
	config, err := clientcmd.BuildConfigFromFlags("", kubeConfig)
	if err != nil {
		return nil, nil, err
	}

	config.QPS = qps
	config.Burst = burst

	k8sClient, err := client.New(config, client.Options{})
	if err != nil {
		return nil, nil, err
	}

	return k8sClient, config, err
}
