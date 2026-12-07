// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/oracle/oci-go-sdk/v65/common"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/informers"
	client "k8s.io/client-go/kubernetes"
	corelisters "k8s.io/client-go/listers/core/v1"
	"k8s.io/klog/v2"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider/aws"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider/azure"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider/gcp"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider/oci"
	"github.com/elotl-luna/elotl-luna/pkg/kubernetes"
	"github.com/elotl-luna/elotl-luna/pkg/luna"
)

func NewOciNodeManager(
	ctx context.Context,
	ociConfigProvider common.ConfigurationProvider,
	kubeClient *client.Clientset,
	options *luna.LunaOptions,
	clusterId string,
	namespace string,
	packingMode luna.PackingMode,
	appName string,
	metrics *Metrics,
	factory informers.SharedInformerFactory,
	nodeLister corelisters.NodeLister,
	podLister corelisters.PodLister,
	pdbManager *PodDisruptionBudgetManager,
) (nodemanager *NodeManager, err error) {
	klog.Info("Initializing OCI node manager")

	cp, err := oci.NewCloudProviderOci(
		ctx,
		ociConfigProvider,
		clusterId,
		options.NodeTags,
		luna.NodeManagedByKey,
		luna.NodeSelectorKey,
		luna.NodePoolBPGroupKey,
		luna.NodePoolNameKey,
		options.BinPackingKeepNodeType,
		nodeLister,
		kubeClient,
		&options.OCI,
	)
	if err != nil {
		return
	}
	return setupNodeManager(
		ctx,
		cp,
		kubeClient,
		options,
		namespace,
		packingMode,
		appName,
		metrics,
		factory,
		nodeLister,
		podLister,
		pdbManager,
	)
}

func NewAzureNodeManager(
	ctx context.Context,
	kubeClient *client.Clientset,
	options *luna.LunaOptions,
	clusterId string,
	namespace string,
	packingMode luna.PackingMode,
	appName string,
	metrics *Metrics,
	factory informers.SharedInformerFactory,
	nodeLister corelisters.NodeLister,
	podLister corelisters.PodLister,
	pdbManager *PodDisruptionBudgetManager,
) (*NodeManager, error) {
	klog.Infof(
		"Initializing Azure node manager: location=%s, resourceGroupName=%s, subscriptionId=%s",
		options.AZURE.Location,
		options.AZURE.ResourceGroupName,
		options.AZURE.SubscriptionId,
	)

	cp, err := azure.NewCloudProviderAzure(
		ctx,
		clusterId,
		luna.NodeManagedByKey,
		luna.NodeSelectorKey,
		luna.NodePoolBPGroupKey,
		options.ReuseBinSelectNodes,
		options.BinPackingKeepNodeType,
		&options.AZURE,
		options.NodeTags,
	)
	if err != nil {
		return nil, err
	}

	return setupNodeManager(
		ctx,
		cp,
		kubeClient,
		options,
		namespace,
		packingMode,
		appName,
		metrics,
		factory,
		nodeLister,
		podLister,
		pdbManager,
	)
}

func NewAWSNodeManager(
	ctx context.Context,
	kubeClient *client.Clientset,
	options *luna.LunaOptions,
	clusterId string,
	namespace string,
	packingMode luna.PackingMode,
	appName string,
	metrics *Metrics,
	factory informers.SharedInformerFactory,
	nodeLister corelisters.NodeLister,
	podLister corelisters.PodLister,
	pdbManager *PodDisruptionBudgetManager,
) (*NodeManager, error) {
	klog.Info("Initializing AWS node manager")

	cp, err := aws.New(
		ctx,
		clusterId,
		options.NodeTags,
		&options.AWS,
		luna.PodManagedByKey,
		luna.NodeManagedByKey,
		luna.NodeSelectorKey,
		luna.AppSuffixBinPacking,
		luna.LunaNodeKeyPrefix,
		kubeClient,
		&nodeLister,
		&podLister,
		options.GpuLabel.String(),
	)
	if err != nil {
		return nil, err
	}

	return setupNodeManager(
		ctx,
		cp,
		kubeClient,
		options,
		namespace,
		packingMode,
		appName,
		metrics,
		factory,
		nodeLister,
		podLister,
		pdbManager,
	)
}

func NewGoogleNodeManager(
	ctx context.Context,
	kubeClient *client.Clientset,
	options *luna.LunaOptions,
	clusterId string,
	namespace string,
	packingMode luna.PackingMode,
	appName string,
	metrics *Metrics,
	factory informers.SharedInformerFactory,
	nodeLister corelisters.NodeLister,
	podLister corelisters.PodLister,
	pdbManager *PodDisruptionBudgetManager,
) (*NodeManager, error) {
	klog.Info("Initializing GCP node manager")

	// Used to check nodes/pods for zone spread support
	listerRegistryStopChannel := make(chan struct{})
	listerRegistry := kubernetes.NewListerRegistryWithDefaultListers(kubeClient, listerRegistryStopChannel)

	cp, err := gcp.New(
		ctx,
		options.GCP.Location,
		clusterId,
		luna.NodeManagedByKey,
		options.AppName,
		luna.NodeSelectorKey,
		luna.NodePoolBPGroupKey,
		options.ReuseBinSelectNodes,
		options.BinPackingKeepNodeType,
		&options.GCP,
		luna.PodManagedByKey,
		&listerRegistry,
		options.BinPackingNodeTypeRegexp,
	)
	if err != nil {
		return nil, err
	}
	return setupNodeManager(
		ctx,
		cp,
		kubeClient,
		options,
		namespace,
		packingMode,
		appName,
		metrics,
		factory,
		nodeLister,
		podLister,
		pdbManager,
	)
}

var ErrEmptyAppName = errors.New("empty appName")

func getBinpackingQuantity(name, value, binselectName, binselectValue string) (resource.Quantity, error) {
	x, err := resource.ParseQuantity(value)
	if err != nil {
		return x, fmt.Errorf("unable to parse %s: %s", name, value)
	}
	y, err := resource.ParseQuantity(binselectValue)
	if err != nil {
		return y, fmt.Errorf("unable to parse %s: %s", binselectName, binselectValue)
	}
	if x.Cmp(y) < 0 {
		klog.Warningf(
			"%s (%s) is less than %s (%s), setting %s to %s to cover all pod configurations",
			name, value, binselectName, binselectValue, name, binselectValue,
		)
		return y, nil
	}
	return x, nil
}

func getBinpackingGPUQuantity(name, value, binselectName, binselectValue string) (resource.Quantity, error) {
	x, err := resource.ParseQuantity(value)
	if err != nil {
		return x, fmt.Errorf("unable to parse %s: %s", name, value)
	}
	if x.MilliValue()%int64(1000) != int64(0) {
		return x, fmt.Errorf("quantity %s is not integer value: %s", name, value)
	}
	y, err := resource.ParseQuantity(binselectValue)
	if err != nil {
		return y, fmt.Errorf("unable to parse %s: %s", binselectName, binselectValue)
	}
	if y.MilliValue()%int64(1000) != int64(0) {
		return y, fmt.Errorf("quantity %s is not integer value: %s", binselectName, binselectValue)
	}
	if x.Cmp(y) < 0 {
		y.Sub(resource.MustParse("1"))
		if x.Cmp(y) < 0 {
			klog.Warningf(
				"%s (%s) is less than %s (%s), setting %s to %d to cover all pod configurations",
				name, value, binselectName, binselectValue, name, int(y.Value()),
			)
		}
		return y, nil
	}
	return x, nil
}

func binPackingFromOptions(options *luna.LunaOptions, appName string) (*binPacking, error) {
	var err error

	bp := new(binPacking)
	bp.PodCount = options.BinPackingNodeMinPodCount
	bp.MinimumNodeCount = options.BinPackingMinimumNodeCount
	bp.VCPU, err = getBinpackingQuantity(
		"BinPackingNodeCpu",
		options.BinPackingNodeCpu,
		"BinSelectPodCpuThreshold",
		options.BinSelectPodCpuThreshold,
	)
	if err != nil {
		return nil, err
	}
	bp.Memory, err = getBinpackingQuantity(
		"BinPackingNodeMemory",
		options.BinPackingNodeMemory,
		"BinSelectPodMemoryThreshold",
		options.BinSelectPodMemoryThreshold,
	)
	if err != nil {
		return nil, err
	}
	bp.GPU, err = getBinpackingGPUQuantity(
		"BinPackingNodeGPU",
		options.BinPackingNodeGPU,
		"BinSelectPodGPUThreshold",
		options.BinSelectPodGPUThreshold,
	)
	if err != nil {
		return nil, err
	}
	bp.NodeSelector = appName
	bp.AKSPodSubnet = options.AZURE.BinPackingNodePodSubnet

	return bp, nil
}

func compilePendingPodReason(pendingPodReasonRegexp string) (*regexp.Regexp, error) {
	if pendingPodReasonRegexp == "" {
		return nil, nil // match anything
	}
	pendingPodReason, err := regexp.Compile(pendingPodReasonRegexp)
	if err != nil {
		klog.Errorf("Invalid pendingPodReasonRegexp %v: %s", pendingPodReasonRegexp, err)
	}
	return pendingPodReason, err
}

func validateGPUTimeSlices(nvidiaGPUTimeSlices int) int {
	if nvidiaGPUTimeSlices <= 0 {
		klog.Warningf("Luna option nvidiaGPUTimeSlices set <= 0 (%d), resetting to 1", nvidiaGPUTimeSlices)
		nvidiaGPUTimeSlices = 1
	} else if nvidiaGPUTimeSlices > 1 {
		klog.Infof("Will scale GPUs needed by Luna option nvidiaGPUTimeSlices (%d)", nvidiaGPUTimeSlices)
	}
	return nvidiaGPUTimeSlices
}

func regexpFromString(name string, regExp string) (*regexp.Regexp, error) {
	if regExp == "" {
		return nil, nil
	}
	var r, err = regexp.Compile(regExp)
	if err != nil {
		klog.Errorf("Invalid regexp for %s: %s", name, err)
	}
	return r, err
}

func nodeTypeMatcher(
	options *luna.LunaOptions,
) (option GenericOption[*regexp.Regexp], err error) {
	var (
		global     *regexp.Regexp
		binSelect  *regexp.Regexp
		binPacking *regexp.Regexp
	)

	global, err = regexpFromString("nodeTypeRegexp", options.NodeTypeRegexp)
	if err != nil {
		return
	}
	binSelect, err = regexpFromString(
		"binSelectNodeTypeRegexp", options.BinSelectNodeTypeRegexp,
	)
	if err != nil {
		return
	}
	binPacking, err = regexpFromString(
		"binPackingNodeTypeRegexp", options.BinPackingNodeTypeRegexp,
	)
	if err != nil {
		return
	}
	option = NewGenericOption[*regexp.Regexp](global, binSelect, binPacking)
	return
}

func setupNodeManager(
	ctx context.Context,
	cloudProvider cloudprovider.CloudProvider,
	kubeClient *client.Clientset,
	options *luna.LunaOptions,
	namespace string,
	packingMode luna.PackingMode,
	appName string,
	metrics *Metrics,
	factory informers.SharedInformerFactory,
	nodeLister corelisters.NodeLister,
	podLister corelisters.PodLister,
	pdbManager *PodDisruptionBudgetManager,
) (*NodeManager, error) {
	if appName == "" {
		return nil, ErrEmptyAppName
	}

	selector, err := labels.Parse(options.DaemonSetSelector)
	if err != nil {
		return nil, err
	}

	var bp *binPacking
	if bp, err = binPackingFromOptions(options, appName); err != nil {
		return nil, err
	}

	var taints = []v1.Taint{}
	for _, s := range options.NodeTaints {
		taint, err := parseTaint(s)
		if err != nil {
			return nil, err
		}
		taints = append(taints, taint)
	}

	listerRegistryStopChannel := make(chan struct{})
	listerRegistry := kubernetes.NewListerRegistryWithDefaultListers(kubeClient, listerRegistryStopChannel)

	if options.ScaleDownOptions.NodeTTL > 0 && options.ScaleDownOptions.NodeTTL < options.ScaleUpTimeout {
		klog.Warningf("Increasing non-zero scaleDown.NodeTTL value %v to minimum value of %v",
			options.ScaleDownOptions.NodeTTL, options.ScaleUpTimeout)
		options.ScaleDownOptions.NodeTTL = options.ScaleUpTimeout
	}

	var (
		podRetry = NewPodRetry(
			ctx,
			options.MaxPodRetries,
			options.PodRetryPeriod,
			podLister,
			kubeClient.CoreV1(),
		)
		eventRecorder = luna.CreateEventRecorder(kubeClient, options.AppName)
		scaleDown     = NewScaleDown(
			options.ScaleDownOptions,
			listerRegistry,
			cloudProvider,
			kubeClient,
			metrics.PodsEvicted,
			metrics.NodesDrained,
			metrics.NodesRemoved,
			metrics.ScaleActions,
			metrics.ScaleErrors,
			appName,
			pdbManager,
		)
		maxPods = NewGenericOption[*uint](
			options.MaxPodsPerNode,
			options.BinSelectMaxPodsPerNode,
			options.BinPackingMaxPodsPerNode,
		)
		pricing = NewGenericOption[cloudprovider.Pricing](
			options.NodePricing,
			options.BinSelectNodePricing,
			options.BinPackingNodePricing,
		)
		archFilter               = options.NodeArchitecture
		nodeTypeFamilyInclusions = NewGenericOption[NodeTypeFamilies](
			NewNodeTypeFamilies(options.NodeTypeFamilyInclusions),
			NewNodeTypeFamilies(options.BinSelectNodeTypeFamilyInclusions),
			NewNodeTypeFamilies(options.BinPackingNodeTypeFamilyInclusions),
		)
		nodeTypeFamilyExclusions = NewGenericOption[NodeTypeFamilies](
			NewNodeTypeFamilies(options.NodeTypeFamilyExclusions),
			NewNodeTypeFamilies(options.BinSelectNodeTypeFamilyExclusions),
			NewNodeTypeFamilies(options.BinPackingNodeTypeFamilyExclusions),
		)
		daemonSetExclude = sets.New[string](strings.Split(options.DaemonSetExclude, ",")...)
	)
	nodeTypeMatch, err := nodeTypeMatcher(options)
	if err != nil {
		return nil, err
	}

	if options.IncludeArmInstance {
		klog.Warningf("includeArmInstance is deprecated, use nodeArchitecture instead")
		klog.Warningf(
			"includeArmInstance=true: setting nodeArchitecture from %s to %s",
			archFilter,
			luna.ArchFilterAny,
		)
		archFilter = luna.ArchFilterAny
	}

	nvidiaGPUTimeSlices := validateGPUTimeSlices(options.NvidiaGPUTimeSlices)

	store, err := NewStore(
		ctx,
		namespace,
		appName+"-state",
		kubeClient.CoreV1(),
	)
	if err != nil {
		return nil, err
	}

	pendingPodReason, err := compilePendingPodReason(options.PendingPodReasonRegexp)
	if err != nil {
		return nil, err
	}

	nm := &NodeManager{
		ctx:            ctx,
		CloudProvider:  cloudProvider,
		ListerRegistry: listerRegistry,
		factory:        factory,
		nodeLister:     nodeLister,
		podLister:      podLister,
		podRetry:       podRetry,

		daemonsetSelector: selector,
		daemonsetExclSet:  daemonSetExclude,
		daemonsetExclDes0: options.DaemonSetExcludeDesired0,
		kubeClient:        kubeClient,
		ScaleUpOptions: ScaleUpOptions{
			NewPodScaleUpDelay:  options.NewPodScaleUpDelay,
			ScaleUpTimeout:      options.ScaleUpTimeout,
			ClusterGPULimit:     options.ClusterGPULimit,
			PlaceBoundPVC:       options.PlaceBoundPVC,
			ReuseBinSelectNodes: options.ReuseBinSelectNodes,
			NvidiaGPUTimeSlices: nvidiaGPUTimeSlices,
		},
		BackoffDurations:                        options.BackoffDurations,
		nodeTaints:                              taints,
		spotPriceRatioEstimate:                  options.SpotPriceRatioEstimate,
		onDemandPriceDiscountPercent:            options.OnDemandPriceDiscountPercent,
		spotPriceDiscountPercent:                options.SpotPriceDiscountPercent,
		pendingPodReason:                        pendingPodReason,
		maxPods:                                 maxPods,
		nodeTypeMatch:                           nodeTypeMatch,
		nodeTypeFamilyInclusions:                nodeTypeFamilyInclusions,
		nodeTypeFamilyExclusions:                nodeTypeFamilyExclusions,
		pricing:                                 pricing,
		sd:                                      *scaleDown,
		scaleActions:                            *metrics.ScaleActions,
		scaleErrors:                             *metrics.ScaleErrors,
		startedNodeTypes:                        *metrics.StartedNodeTypes,
		nodeStartupDuration:                     *metrics.NodeStartupDuration,
		unschedulablePods:                       *metrics.UnschedulablePods,
		clusterGPULimitExceeded:                 *metrics.ClusterGPUExceeded,
		podsSkipped:                             *metrics.PodsSkipped,
		nodesScaleUpRequestExpired:              *metrics.NodesScaleUpRequestExpired,
		insufficientFreeAddressesInSubnetThrown: *metrics.InsufficientFreeAddressesInSubnetThrown,
		backoffActive:                           *metrics.BackoffActive,
		eventRecorder:                           eventRecorder,
		mode:                                    packingMode,
		store:                                   store,
		podSelectors: labels.SelectorFromSet(map[string]string{
			luna.PodManagedByKey: appName,
		}),
		archFilter:      archFilter,
		binPacking:      bp,
		appName:         appName,
		extraNodeLabels: options.NodeLabels,
		gpuLabel:        options.GpuLabel.String(),
	}

	return nm, nil
}
