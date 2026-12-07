// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"context"
	"runtime"
	"sync"
	"time"

	"github.com/oracle/oci-go-sdk/v65/common"
	"github.com/oracle/oci-go-sdk/v65/common/auth"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/informers"
	k8s "k8s.io/client-go/kubernetes"
	corelisters "k8s.io/client-go/listers/core/v1"
	"k8s.io/klog/v2"
	metricsclientset "k8s.io/metrics/pkg/client/clientset/versioned"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider/aws"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider/azure"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider/gcp"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider/oci"
	"github.com/elotl-luna/elotl-luna/pkg/kubernetes"
	"github.com/elotl-luna/elotl-luna/pkg/luna"
)

func RemoveImagesFromNode(i interface{}) (interface{}, error) {
	if node, ok := i.(*corev1.Node); ok {
		// We don't need nodes' image list, it can be quite large:
		//   20 to 50% of the node object’s size.
		node.Status.Images = nil
		return node, nil
	}
	return i, nil
}

func createNodeManagers(
	ctx context.Context,
	cloudProvider string,
	clusterId string,
	namespace string,
	options *luna.LunaOptions,
	kubeClient *k8s.Clientset,
	metricsClient *metricsclientset.Clientset,
	factory informers.SharedInformerFactory,
	nodeLister corelisters.NodeLister,
	podLister corelisters.PodLister,
	pdbManager *PodDisruptionBudgetManager,
) (
	binSel *NodeManager,
	binPack *NodeManager,
	err error,
) {
	switch cloudProvider {
	case luna.CloudProviderGoogle:
		binSel, binPack, err =
			getGCPNodeManagers(
				ctx,
				options,
				clusterId,
				namespace,
				kubeClient,
				factory,
				nodeLister,
				podLister,
				pdbManager,
			)
	case luna.CloudProviderAWS:
		binSel, binPack, err =
			getAWSNodeManagers(
				ctx,
				options,
				clusterId,
				namespace,
				kubeClient,
				factory,
				nodeLister,
				podLister,
				pdbManager,
			)
		tryRunningTerminationHandler(ctx, kubeClient, options.AWS.SpotSqsQueueName,
			options.AWS.SpotEventsLoopPeriod, nodeLister)
	case luna.CloudProviderOCI:
		binSel, binPack, err =
			getOCINodeManagers(
				ctx,
				options,
				clusterId,
				namespace,
				kubeClient,
				factory,
				nodeLister,
				podLister,
				pdbManager,
			)
	case luna.CloudProviderAzure:
		binSel, binPack, err =
			getAZURENodeManagers(
				ctx,
				options,
				clusterId,
				namespace,
				kubeClient,
				factory,
				nodeLister,
				podLister,
				pdbManager,
			)
	default:
		panic("dual mode supported only on GCP, AWS, OCI, and Azure")
	}
	return binSel, binPack, err
}

func DualModeMain(
	ctx context.Context,
	cloudProvider string,
	clusterId string,
	namespace string,
	kubeClient *k8s.Clientset,
	metricsClient *metricsclientset.Clientset,
	options *luna.LunaOptions,
) error {
	var (
		factory = informers.NewSharedInformerFactoryWithOptions(
			kubeClient,
			options.LoopPeriod,
			informers.WithTransform(RemoveImagesFromNode),
		)
		nodeLister = factory.Core().V1().Nodes().Lister()
		podLister  = factory.Core().V1().Pods().Lister()
	)
	factory.Start(ctx.Done())

	listerRegistryStopChannel := make(chan struct{})
	listerRegistry := kubernetes.NewListerRegistryWithDefaultListers(kubeClient, listerRegistryStopChannel)
	pdbRefreshPeriod := options.ScaleDownOptions.PdbRefreshPeriod
	if pdbRefreshPeriod <= 0 {
		pdbRefreshPeriod = 10 * time.Second
	}
	pdbManager := NewPodDisruptionBudgetManager(
		listerRegistry.PodDisruptionBudgetLister(),
		pdbRefreshPeriod,
	)

	var binSel, binPack, err = createNodeManagers(
		ctx,
		cloudProvider, clusterId,
		namespace,
		options,
		kubeClient,
		metricsClient,
		factory,
		nodeLister,
		podLister,
		pdbManager,
	)
	if err != nil {
		klog.Errorf("Cannot configure nodemanagers: %s", err)
		return err
	}

	podGC := NewPodGC(kubeClient, nodeLister, podLister)

	nodeUtilizationManager := NewNodeUtilizationManager(
		options,
		kubeClient,
		metricsClient,
		nodeLister,
		podLister,
		pdbManager,
	)
	if nodeUtilizationManager != nil {
		RunNodeUtilizationManager(ctx, nodeUtilizationManager)
	}

	for {
		select {
		case <-time.After(options.LoopPeriod):
			wg := &sync.WaitGroup{}
			wg.Add(1)
			go func() {
				defer wg.Done()
				err := binPack.RunOnce(time.Now())
				if err != nil {
					klog.Errorf("Bin packing failed: %s", err)
				}
			}()
			wg.Add(1)
			go func() {
				defer wg.Done()
				err := binSel.RunOnce(time.Now())
				if err != nil {
					klog.Errorf("Bin selection failed: %s", err)
				}
			}()
			wg.Add(1)
			go func() {
				defer wg.Done()
				err := podGC.RunOnce(ctx, time.Now())
				if err != nil {
					klog.Errorf("Pod garbage collection failed: %s", err)
				}
			}()
			wg.Wait()
			runtime.GC()
		case <-ctx.Done():
			return nil
		}
	}
}

func getAZURENodeManagers(
	ctx context.Context,
	options *luna.LunaOptions,
	clusterId string,
	namespace string,
	client *k8s.Clientset,
	factory informers.SharedInformerFactory,
	nodeLister corelisters.NodeLister,
	podLister corelisters.PodLister,
	pdbManager *PodDisruptionBudgetManager,
) (binSel, binPack *NodeManager, err error) {
	metrics := NewMetrics()
	binPack, err = NewAzureNodeManager(
		ctx,
		client,
		options,
		clusterId,
		namespace,
		luna.BinPackingMode,
		luna.BinPackingAppName(options.AppName),
		metrics,
		factory,
		nodeLister,
		podLister,
		pdbManager,
	)
	if err != nil {
		return nil, nil, err
	}
	binSel, err = NewAzureNodeManager(
		ctx,
		client,
		options,
		clusterId,
		namespace,
		luna.BinSelectionMode,
		luna.BinSelectionAppName(options.AppName),
		metrics,
		factory,
		nodeLister,
		podLister,
		pdbManager,
	)
	if err != nil {
		return nil, nil, err
	}

	nodePoolGC, err := azure.NewNodePoolGC(
		options.AZURE.Location,
		options.AZURE.SubscriptionId,
		options.AZURE.ResourceGroupName,
		clusterId,
		luna.NodeManagedByKey,
		luna.NodeSelectorKey,
		luna.NodePoolBPGroupKey,
	)
	if err != nil {
		return nil, nil, err
	} else {
		azure.RunNodePoolGC(ctx, nodePoolGC)
	}
	return
}

func getOCINodeManagers(
	ctx context.Context,
	options *luna.LunaOptions,
	clusterId string,
	namespace string,
	client *k8s.Clientset,
	factory informers.SharedInformerFactory,
	nodeLister corelisters.NodeLister,
	podLister corelisters.PodLister,
	pdbManager *PodDisruptionBudgetManager,
) (binSel, binPack *NodeManager, err error) {
	metrics := NewMetrics()

	var configProvider common.ConfigurationProvider
	if options.OCI.UseInstancePrincipal {
		klog.Info("Using instance principal configuration provider")
		configProvider, err = auth.InstancePrincipalConfigurationProvider()
		if err != nil {
			return nil, nil, err
		}
	} else {
		klog.Info("Using default configuration provider")
		configProvider = common.DefaultConfigProvider()
	}

	binPack, err = NewOciNodeManager(
		ctx,
		configProvider,
		client,
		options,
		clusterId,
		namespace,
		luna.BinPackingMode,
		luna.BinPackingAppName(options.AppName),
		metrics,
		factory,
		nodeLister,
		podLister,
		pdbManager,
	)
	if err != nil {
		return nil, nil, err
	}
	binSel, err = NewOciNodeManager(
		ctx,
		configProvider,
		client,
		options,
		clusterId,
		namespace,
		luna.BinSelectionMode,
		luna.BinSelectionAppName(options.AppName),
		metrics,
		factory,
		nodeLister,
		podLister,
		pdbManager,
	)
	if err != nil {
		return nil, nil, err
	}

	nodePoolGC, err := oci.NewNodePoolGC(
		ctx,
		configProvider,
		clusterId,
		luna.NodePoolNameKey,
	)
	if err != nil {
		return nil, nil, err
	} else {
		oci.RunNodePoolGC(ctx, nodePoolGC)
	}
	return
}

func getGCPNodeManagers(
	ctx context.Context,
	options *luna.LunaOptions,
	clusterId string,
	namespace string,
	kubeClient *k8s.Clientset,
	factory informers.SharedInformerFactory,
	nodeLister corelisters.NodeLister,
	podLister corelisters.PodLister,
	pdbManager *PodDisruptionBudgetManager,
) (binSel, binPack *NodeManager, err error) {
	metrics := NewMetrics()
	binPack, err = NewGoogleNodeManager(
		ctx,
		kubeClient,
		options,
		clusterId,
		namespace,
		luna.BinPackingMode,
		luna.BinPackingAppName(options.AppName),
		metrics,
		factory,
		nodeLister,
		podLister,
		pdbManager,
	)
	if err != nil {
		return nil, nil, err
	}

	binSel, err = NewGoogleNodeManager(
		ctx,
		kubeClient,
		options,
		clusterId,
		namespace,
		luna.BinSelectionMode,
		luna.BinSelectionAppName(options.AppName),
		metrics,
		factory,
		nodeLister,
		podLister,
		pdbManager,
	)
	if err != nil {
		return nil, nil, err
	}

	nodePoolGC, err := gcp.NewNodePoolGC(
		ctx,
		clusterId,
		options.GCP.Location,
		options.GCP.ProjectId,
		luna.NodeManagedByKey,
		options.AppName,
		luna.NodeSelectorKey,
		luna.NodePoolBPGroupKey,
	)
	if err != nil {
		return nil, nil, err
	} else {
		gcp.RunNodePoolGC(ctx, nodePoolGC)
	}
	return
}

func getAWSNodeManagers(
	ctx context.Context,
	options *luna.LunaOptions,
	clusterId string,
	namespace string,
	kubeClient *k8s.Clientset,
	factory informers.SharedInformerFactory,
	nodeLister corelisters.NodeLister,
	podLister corelisters.PodLister,
	pdbManager *PodDisruptionBudgetManager,
) (binSel, binPack *NodeManager, err error) {
	metrics := NewMetrics()
	binPack, err = NewAWSNodeManager(
		ctx,
		kubeClient,
		options,
		clusterId,
		namespace,
		luna.BinPackingMode,
		luna.BinPackingAppName(options.AppName),
		metrics,
		factory,
		nodeLister,
		podLister,
		pdbManager,
	)
	if err != nil {
		return nil, nil, err
	}

	binSel, err = NewAWSNodeManager(
		ctx,
		kubeClient,
		options,
		clusterId,
		namespace,
		luna.BinSelectionMode,
		luna.BinSelectionAppName(options.AppName),
		metrics,
		factory,
		nodeLister,
		podLister,
		pdbManager,
	)
	if err != nil {
		return nil, nil, err
	}
	return
}

func tryRunningTerminationHandler(
	ctx context.Context,
	kubeClient k8s.Interface,
	awsSpotSqsQueueName string,
	awsSpotEventsLoopPeriod time.Duration,
	nodeLister corelisters.NodeLister,
) {
	if len(awsSpotSqsQueueName) == 0 {
		return
	}
	th, err := aws.NewSpotTerminationHandler(ctx, awsSpotSqsQueueName, nodeLister, kubeClient)
	if err != nil {
		klog.Warningf("Skipping spot termination handler, problem starting: %s", err.Error())
		return
	}
	klog.Info("Running termination handler")
	go func() {
		for {
			select {
			case <-time.After(awsSpotEventsLoopPeriod):
				th.RunOnce()
			case <-ctx.Done():
				return
			}
		}
	}()
}
