// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	appv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/informers"
	kube_client "k8s.io/client-go/kubernetes"
	corelisters "k8s.io/client-go/listers/core/v1"
	"k8s.io/client-go/tools/record"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/elotl-luna/elotl-luna/pkg/clusterstate"
	"github.com/elotl-luna/elotl-luna/pkg/configuration"
	"github.com/elotl-luna/elotl-luna/pkg/kubernetes"
	"github.com/elotl-luna/elotl-luna/pkg/luna"
	"github.com/elotl-luna/elotl-luna/pkg/luna/logger"
)

type ScaleUpOptions struct {
	NewPodScaleUpDelay  time.Duration
	ScaleUpTimeout      time.Duration
	ClusterGPULimit     uint
	PlaceBoundPVC       bool
	ReuseBinSelectNodes bool
	NvidiaGPUTimeSlices int
}

// struct to hold the result of parsing BinPackingOptions
type binPacking struct {
	VCPU             resource.Quantity
	Memory           resource.Quantity
	GPU              resource.Quantity
	PodCount         uint
	MinimumNodeCount uint
	AKSPodSubnet     string
	NodeSelector     string
}

const (
	BinPackRequestPrefix   = "binpacking"
	BinSelectRequestPrefix = "binselect"
	ScaleDownRequestPrefix = "down"
	ShapeProvisioningMsg   = "Attempting to provision"
	ShapePricingMsg        = "Getting price estimate for"
	NodeCostEstSchedGate   = "nodecostestimate"
	NodeCostEstEventName   = "NodeCostEstimate"
	NodeAddRqstEventName   = "NodeAddRequest"
	NodeNoAddRqstEventName = "NodeAddRequestWarning"

	InvalidInstanceTypeRegexpEventName = "InvalidInstanceTypeRegexp"
)

type NodeManager struct {
	cloudprovider.CloudProvider
	kubernetes.ListerRegistry
	ScaleUpOptions
	scaleActions                            prometheus.CounterVec
	scaleErrors                             prometheus.CounterVec
	startedNodeTypes                        prometheus.CounterVec
	nodeStartupDuration                     prometheus.HistogramVec
	unschedulablePods                       prometheus.GaugeVec
	clusterGPULimitExceeded                 prometheus.CounterVec
	podsSkipped                             prometheus.GaugeVec
	nodesScaleUpRequestExpired              prometheus.CounterVec
	insufficientFreeAddressesInSubnetThrown prometheus.CounterVec
	backoffActive                           prometheus.GaugeVec

	appName           string
	extraNodeLabels   map[string]string
	BackoffDurations  luna.BackoffDurations
	nodeTaints        []corev1.Taint
	store             *Store
	sd                ScaleDown
	kubeClient        kube_client.Interface
	ctx               context.Context
	daemonsetSelector labels.Selector
	daemonsetExclSet  sets.Set[string]
	daemonsetExclDes0 bool
	mode              luna.PackingMode
	podSelectors      labels.Selector
	pendingPodReason  *regexp.Regexp
	// Maximum number of pods to be set in the ScaleRequest
	maxPods                  GenericOption[*uint]
	nodeTypeMatch            GenericOption[*regexp.Regexp]
	nodeTypeFamilyExclusions GenericOption[NodeTypeFamilies]
	nodeTypeFamilyInclusions GenericOption[NodeTypeFamilies]
	pricing                  GenericOption[cloudprovider.Pricing]
	archFilter               luna.ArchFilter
	// set by setupNodeManager
	binPacking *binPacking

	// Pricing
	spotPriceRatioEstimate       float64
	onDemandPriceDiscountPercent luna.DiscountPercent
	spotPriceDiscountPercent     luna.DiscountPercent

	// Informer factory
	factory    informers.SharedInformerFactory
	nodeLister corelisters.NodeLister
	podLister  corelisters.PodLister
	podRetry   *PodRetry

	eventRecorder record.EventRecorder

	gpuLabel string
}

func (n *NodeManager) logger() *logger.LoggerWithPrefix {
	return logger.NewLoggerForPackingMode(n.mode)
}

func shapeFamiliesToString(f map[string]struct{}) string {
	var keys = make([]string, 0, len(f))
	for k := range f {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return strings.Join(keys, ", ")
}

func warningNoNodeFound(
	p *configuration.PodPlacementConfiguration,
	pricing cloudprovider.Pricing,
	logger *logger.LoggerWithPrefix,
) {
	logger.Warning(
		"Unable to find a node type supporting the bin-select pod's requirements " +
			"or configuration.",
	)
	if len(p.GPUSkus) > 0 {
		logger.Warning("Consider changing the GPU skus.")
	}
	if pricing.SpotRequired() {
		logger.Warning("Consider on-demand instance offering.")
	}
}

// These are the 2 possible errors returned by findNodeTypeBinSelect and findNodeTypeBinPacking
// when no node type is returned.
var errNoMatchingNodeType = errors.New("no matching node type exists")
var errNoMatchingNodeTypeAvailable = errors.New("no matching node type is currently available")

// Return nodeType or error, which is either errNoMatchingNodeType or errNoMatchingNodeTypeAvailable
func (n *NodeManager) findNodeTypeBinSelect(
	samplePod *corev1.Pod,
	daemonSets []*appv1.DaemonSet,
	pricing cloudprovider.Pricing,
	podConfig *configuration.PodPlacementConfiguration,
	purpose string,
) (
	*cloudprovider.NodeType,
	float64,
	cloudprovider.Pricing,
	error,
) {
	req := kubernetes.RequiredResourceForPod(samplePod, n.gpuLabel)
	req.Add(kubernetes.RequiredResourceForDaemonSets(daemonSets, n.gpuLabel))

	requirements := cloudprovider.InstanceShapeRequirements{
		RequiredCpu:    req.CpuQuantity(),
		RequiredMemory: req.MemoryQuantity(),
		RequiredGPU:    req.GPUQuantity(),
		NumPods:        uint(len(daemonSets) + 1),
	}
	gpuSlices := n.NvidiaGPUTimeSlices
	n.logger().V(3).Infof(
		"looking for bin-select node types for: cpu=%v, mem=%v, gpu=%v, gpuSlices=%v, numpods=%v",
		requirements.RequiredCpu, requirements.RequiredMemory, requirements.RequiredGPU, gpuSlices, requirements.NumPods)
	nodeTypes := n.FindNodeTypesWithCapacity(
		n.ctx,
		&cloudprovider.NodeTypeRequirements{
			NodeTypeSpec: cloudprovider.NodeTypeSpec{
				Cpu:       requirements.RequiredCpu,
				Memory:    requirements.RequiredMemory,
				GPU:       requirements.RequiredGPU,
				GPUSlices: gpuSlices,
				NumPods:   requirements.NumPods,
			},
			Pricing:          pricing,
			PodConfiguration: podConfig,
		})

	if len(nodeTypes) == 0 {
		warningNoNodeFound(podConfig, pricing, n.logger())
		return nil, 0.0, pricing, errNoMatchingNodeType
	}

	filter, filterErr := NewBinSelectPodNodeTypeFilter(
		samplePod,
		n.archFilter,
		n.nodeTypeMatch.Get(n.mode),
		n.nodeTypeFamilyInclusions.Get(luna.BinSelectionMode).AsSlice(),
		n.nodeTypeFamilyExclusions.Get(luna.BinSelectionMode).AsSlice(),
		n.IsFamily,
		n.logger(),
	)
	if filterErr != nil {
		n.invalidInstanceTypeRegexpEvent(samplePod, filterErr, filter.regexp)
	}

	nodeType, nodePrice, nodePriceCategory, _ := n.findLowestPriceShape(
		nodeTypes,
		pricing.Spot(),
		pricing.SpotRequired(),
		podConfig.MaxCost,
		filter,
		purpose,
	)
	if nodeType == nil {
		return nil, 0.0, nodePriceCategory, errNoMatchingNodeTypeAvailable
	}
	return nodeType, nodePrice, nodePriceCategory, nil
}

func (n *NodeManager) logLowestPrice(
	shape cloudprovider.NodeType,
	spot bool,
	price float64,
	logger *logger.LoggerWithPrefix,
	purpose string,
) {
	var priceType = "on-demand"
	if spot {
		priceType = "spot"
	}
	logger.V(1).Infof(
		"%s %s (%v CPUs, %v GB memory, %v '%s' GPUs); node type has lowest %s price: $%.04f",
		purpose,
		shape.Name,
		shape.Cpu,
		shape.Memory,
		shape.Gpu,
		shape.GpuType,
		priceType,
		price,
	)
}

func (n *NodeManager) onDemandPrice(
	nodeType cloudprovider.NodeType,
	logger *logger.LoggerWithPrefix,
) float64 {
	var price = nodeType.OnDemandPrice
	if n.onDemandPriceDiscountPercent > 0 {
		var discountedPrice = n.onDemandPriceDiscountPercent.CalculatePrice(price)
		logger.V(4).Infof(
			"%s: on-demand price is %f with %s discount (from %f)",
			nodeType.Name,
			discountedPrice,
			n.onDemandPriceDiscountPercent,
			price,
		)
		price = discountedPrice
	}
	return price
}

func (n *NodeManager) getSpotPrice(
	shape cloudprovider.NodeType,
	logger *logger.LoggerWithPrefix,
) float64 {
	spotPrice := shape.SpotPrice
	if spotPrice == 0.0 {
		// We don't have the spot price, only the OnDemand price
		spotPrice = shape.OnDemandPrice * n.spotPriceRatioEstimate
		logger.V(4).Infof(
			"%s: estimated spot price is %f (from on-demand price=%f)",
			shape.Name, spotPrice, shape.OnDemandPrice,
		)
	}
	// Apply discount when relevent
	if n.spotPriceDiscountPercent > 0 {
		var discountedPrice = n.spotPriceDiscountPercent.CalculatePrice(spotPrice)
		logger.V(4).Infof(
			"%s: spot price is %f with %s discount (from %f)",
			shape.Name,
			discountedPrice,
			n.spotPriceDiscountPercent,
			spotPrice,
		)
		spotPrice = discountedPrice
	}
	return spotPrice
}

func (n *NodeManager) findLowestPriceShape(
	nodeTypes []cloudprovider.NodeType,
	spotConsidered bool,
	spotRequired bool,
	maxCost float64,
	filter *NodeTypeFilter,
	purpose string,
) (*cloudprovider.NodeType, float64, cloudprovider.Pricing, map[string]cloudprovider.NodeType) {
	var (
		logger = n.logger()
		// nodeTypes is sorted from the lowest on-demand price to the highest on-demand price
		lowestPriceShape       *cloudprovider.NodeType
		lowestPriceShapeSpot   = false
		lowestPrice            = math.MaxFloat64
		allCandidateShapeNames = make(map[string]cloudprovider.NodeType)
	)
	for i, shape := range nodeTypes {
		if i < 10 {
			logger.V(4).Infof("Candidate: %s with %v '%s' GPUs (on-demand price $%.04f/hr)",
				shape.Name, shape.Gpu, shape.GpuType, shape.OnDemandPrice)
		} else if i == 10 {
			logger.V(4).Infof("%d more candidate shapes not logged here.", len(nodeTypes)-10)
		}

		var skip, spot, cost = n.considerNodeType(
			&shape,
			spotConsidered,
			spotRequired,
			maxCost,
			filter,
		)

		if skip {
			continue
		}

		// Node types are sorted by on-demand prices. So the first match will
		// be the cheapest on-demand node type.
		// If we already have the cheapest on-demand node type: The other node type
		// returned here will be cheaper only if they have a lower spot price.
		if lowestPriceShape == nil || cost < lowestPrice {
			lowestPriceShape = &shape
			lowestPrice = cost
			lowestPriceShapeSpot = spot
		}
		allCandidateShapeNames[shape.Name] = shape
	}

	if lowestPriceShape == nil {
		logger.Infof("No available shape found in list of %d", len(nodeTypes))
	} else {
		n.logLowestPrice(
			*lowestPriceShape,
			lowestPriceShapeSpot,
			lowestPrice,
			logger,
			purpose,
		)
	}
	var lowestPriceCategory cloudprovider.Pricing
	if lowestPriceShapeSpot {
		lowestPriceCategory = cloudprovider.PricingSpot
	} else {
		lowestPriceCategory = cloudprovider.PricingOnDemand
	}
	return lowestPriceShape, lowestPrice, lowestPriceCategory, allCandidateShapeNames
}

func (n *NodeManager) backoffActiveForNodeType(
	key string,
	code cloudprovider.ErrorCode,
) {
	n.backoffActive.With(prometheus.Labels{
		NodeTypeLabelKey: key,
		ReasonLabelKey:   string(code),
	}).Set(1)
}

// Returns true if unavailable resource backoff is set; in this case, Luna retries w/another node type or price offering immedidately.
// Else, i.e., if false is returned, Luna checks scale-up status after podRetryPeriod and retries if needed.
func (n *NodeManager) handleScaleUpError(
	e *cloudprovider.ScaleUpError,
	nodeType cloudprovider.NodeType,
	poolName string,
) bool {
	n.scaleErrors.With(
		prometheus.Labels{
			ActionLabelKey:          ActionLabelValueUp,
			NodePackingModeLabelKey: string(n.mode),
			NodeTypeLabelKey:        nodeType.Name,
			ReasonLabelKey:          string(e.Code),
			SpotLabelKey:            fmt.Sprintf("%t", e.Spot),
			SubnetLabelKey:          e.Subnet,
		},
	).Add(float64(e.NumFailedNodes))
	switch e.Code {
	case cloudprovider.NodeCreationErrorOutOfCapacity:
		outOfCapMsg := fmt.Sprintf("Unable to provision %s; node type w/spot=%v out of capacity", nodeType.Name, e.Spot)
		if n.BackoffDurations.CapacityOutBackoff == 0 {
			n.logger().Warningf("%s, backoff is disabled", outOfCapMsg)
			return false
		}
		key := getShapeStorageKey(nodeType, e.Spot)
		n.logger().Warningf("%s (key=%s), marking unavailable for %v; will retry with next cheapest type", outOfCapMsg, key, n.BackoffDurations.CapacityOutBackoff)
		n.store.MarkNodeTypeAsUnavailableUntil(
			key,
			string(e.Code),
			n.BackoffDurations.CapacityOutBackoff,
		)
		n.backoffActiveForNodeType(key, e.Code)
	case cloudprovider.NodeCreationErrorLimitExceeded:
		outOfQuotaMsg := fmt.Sprintf("Unable to provision %s; node type w/spot=%v has exceeded creation limit", nodeType.Name, e.Spot)
		if n.BackoffDurations.QuotaOutBackoff == 0 {
			n.logger().Warningf("%s, backoff is disabled", outOfQuotaMsg)
			return false
		}
		key := getShapeStorageKey(nodeType, e.Spot)
		n.logger().Warningf("%s (key=%s), marking unavailable for %v; will retry with next cheapest type", outOfQuotaMsg, key, n.BackoffDurations.QuotaOutBackoff)
		n.store.MarkNodeTypeAsUnavailableUntil(
			key,
			string(e.Code),
			n.BackoffDurations.QuotaOutBackoff,
		)
		n.backoffActiveForNodeType(key, e.Code)
	case cloudprovider.NodeCreationErrorScaleUpTimeoutExceeded:
		longScaleUpMsg := fmt.Sprintf("Unable to provision %s; node type w/spot=%v has exceeded scaleUpTimeout", nodeType.Name, e.Spot)
		if n.BackoffDurations.ScaleUpTimeoutBackoff == 0 {
			n.logger().Warningf("%s, backoff is disabled", longScaleUpMsg)
			return false
		}
		key := getShapeStorageKey(nodeType, e.Spot)
		n.logger().Warningf("%s (key=%s), marking unavailable for %v; will retry with next cheapest type", longScaleUpMsg, key, n.BackoffDurations.ScaleUpTimeoutBackoff)
		n.store.MarkNodeTypeAsUnavailableUntil(
			key,
			string(e.Code),
			n.BackoffDurations.ScaleUpTimeoutBackoff,
		)
		n.backoffActiveForNodeType(key, e.Code)
	case cloudprovider.NodeCreationErrorIncompatibleOperation:
		incompatOpMsg := fmt.Sprintf("Unable to provision %s; nodepool %s encountered incompatible operation", nodeType.Name, poolName)
		if n.BackoffDurations.NodepoolIncompatOpBackoff == 0 {
			n.logger().Warningf("%s, backoff is disabled", incompatOpMsg)
			return false
		}
		n.logger().Warningf("%s, marking nodepool unavailable for %v; will retry after backoff period", incompatOpMsg, n.BackoffDurations.NodepoolIncompatOpBackoff)
		n.store.MarkNodepoolAsUnavailableUntil(
			poolName,
			n.BackoffDurations.NodepoolIncompatOpBackoff,
		)
	case cloudprovider.NodeCreationErrorTooManyConcurrentOps:
		tooManyOpsMsg := fmt.Sprintf("Unable to provision %s in node pool %s; cluster has too many concurrent cloud API operations", nodeType.Name, poolName)
		if n.BackoffDurations.TooManyOpsBackoff == 0 {
			n.logger().Warningf("%s, backoff is disabled", tooManyOpsMsg)
			return false
		}
		n.logger().Warningf("%s, marking cluster unavailable for %v; will retry after backoff period", tooManyOpsMsg, n.BackoffDurations.TooManyOpsBackoff)
		n.store.MarkClusterAsUnavailableUntil(n.BackoffDurations.TooManyOpsBackoff)
	case cloudprovider.NodeCreationErrorInsufficientFreeAddresses:
		n.insufficientFreeAddressesInSubnetThrown.With(prometheus.Labels{NodePackingModeLabelKey: string(n.mode)}).Inc()
		insuffFreeAddrMsg := fmt.Sprintf("Unable to provision %s; InsufficientFreeAddresses returned for subnet %s", nodeType.Name, e.Subnet)
		if n.BackoffDurations.FreeAddressesOutBackoff == 0 {
			n.logger().Warningf("%s, backoff is disabled", insuffFreeAddrMsg)
			return false
		}
		n.logger().Warningf("%s; marking subnet unavailable for %v; please free up network addresses in your cluster", insuffFreeAddrMsg, n.BackoffDurations.FreeAddressesOutBackoff)
		n.store.MarkSubnetAsUnavailableUntil(
			e.Subnet,
			n.BackoffDurations.FreeAddressesOutBackoff,
		)
	}
	return true
}

// Returns true if unavailable resource backoff is set; in this case, Luna retries w/another node type or price offering immedidately.
// Else, i.e., if false is returned, Luna checks scale-up status after podRetryPeriod and retries if needed.
func (n *NodeManager) handleRequestScaleUpError(
	request cloudprovider.ScaleRequest, scaleUpError *cloudprovider.ScaleUpError, poolName string,
) bool {
	shape := request.NodeType
	if scaleUpError == nil {
		// If scaleUpRequest has expired and was marked as failed by checkNodeInRequestJoinedAndPodsAreRunning, scaleUpError is nil.
		n.nodesScaleUpRequestExpired.With(prometheus.Labels{NodePackingModeLabelKey: string(n.mode)}).Inc()
		n.logger().Warningf("Unable to provision %s; nodes which passed status checks cannot connect to cluster (likely configuration issues)", shape.Name)
		return false
	}
	if shape.SpotSupported && request.Pricing.Spot() {
		scaleUpError.Spot = true
	}
	immediateRetry := n.handleScaleUpError(scaleUpError, shape, poolName)
	if scaleUpError.NumFailedNodes > 0 {
		n.logger().V(4).Infof("ScaleUpError with failed nodes: %v", scaleUpError)
		err := n.ScaleDownNodePool(n.ctx, shape.PoolName, scaleUpError)
		if err != nil {
			n.logger().Warning("Failed to clean up node provision errors. If nodes are eventually provisioned, they will be cleaned up during scaling-down ", err)
		}
	} else {
		n.logger().V(4).Infof("ScaleUpError with no failed nodes: %v", scaleUpError)
	}
	return immediateRetry
}

func podReference(pod *corev1.Pod) cloudprovider.PodReference {
	return cloudprovider.PodReference{
		Namespace: pod.GetNamespace(),
		Name:      pod.GetName(),
		Uid:       pod.UID,
	}
}

func makePodReferences(input []*corev1.Pod) []cloudprovider.PodReference {
	output := make([]cloudprovider.PodReference, len(input))
	for i, pod := range input {
		output[i] = podReference(pod)
	}
	return output
}

func (n *NodeManager) getMaxPodsPerNode(mode luna.PackingMode) uint {
	var maxPods = n.maxPods.Get(mode)
	if maxPods == nil {
		return 0 // Use default
	}
	if *maxPods > 0 {
		n.logger().V(3).Infof("Max pods per node: %d", *maxPods)
	}
	return *maxPods
}

// Luna webhook filters pods with both ZoneSpread and ZoneAffinity set in pod spec, so ZoneAffinity
// is from bound PVC. Set ZoneSpread to false if ZoneSpread was applied when pod was placed and
// then bound to a zonal PVC. Only ZoneAffinity now impacts node allocation.
func (n *NodeManager) zoneSpreadActive(nodePoolName string, zoneSpread bool, zoneAffinity []string) bool {
	if zoneSpread && len(zoneAffinity) > 0 {
		n.logger().Infof(
			"Nodepool %s ignores ZoneSpread; ZoneAffinity %v is from bound PVC",
			nodePoolName,
			zoneAffinity,
		)
		return false
	}
	return zoneSpread
}

// Try to scale up the nodepool.
// If successful update the Prometheus metrics, and add an event to the pods
// covered by the request. If unsuccessful the request is deleted to be
// retried when appropriate.
func (n *NodeManager) scaleUpNodePool(
	scaleRequests map[string]*cloudprovider.ScaleRequest,
	request *cloudprovider.ScaleRequest,
	nodePoolName string,
) (string, error) {
	requestId := ""
	requestIdPtr, err := n.ScaleUpNodePool(n.ctx, request, nodePoolName)
	if requestIdPtr != nil {
		requestId = *requestIdPtr
	} else if err == nil {
		err = fmt.Errorf("unexpected nil requestId returned for nodePoolName %s", nodePoolName)
	}
	if err != nil {
		var scaleUpError *cloudprovider.ScaleUpError
		immediateRetry := false
		if errors.As(err, &scaleUpError) {
			immediateRetry = n.handleScaleUpError(scaleUpError, request.NodeType, nodePoolName)
			// If immediateRetry, skip podRetry.Completed to allow pod placement retry to start w/o
			// delay, since node provisioning failed and associated availability back-off time was set.
		}
		if !immediateRetry {
			n.podRetry.Completed(request.Pods)
		}
		delete(scaleRequests, nodePoolName)
		n.logger().Error(err)
		return requestId, err
	}
	var labels = map[string]string{
		NodeTypeLabelKey:        request.NodeType.Name,
		NodePackingModeLabelKey: string(n.mode),
	}
	n.startedNodeTypes.With(labels).Add(float64(request.NumNodes))
	n.nodeAddRequestEvent(request)
	return requestId, err
}

func (n *NodeManager) reconcile(t time.Time, mode luna.PackingMode) error {
	var nodes, podsToSchedule, podsToPrice, err = n.initializeReconcile(t)
	if err != nil {
		return err
	}
	switch mode {
	case luna.BinPackingMode:
		return n.runBinPackingMode(t, nodes, podsToSchedule, podsToPrice)
	case luna.BinSelectionMode:
		return n.runBinSelectionMode(t, nodes, podsToSchedule, podsToPrice)
	default:
		panic("unknown mode")
	}
}

func (n *NodeManager) RunOnce(currentTime time.Time) error {
	n.logger().V(3).Info("Starting main loop")
	err := n.reconcile(currentTime, n.mode)
	if err != nil {
		n.logger().Errorf("reconciling errored due to %s", err)
		return err
	}
	if err := n.store.Save(); err != nil {
		n.logger().Errorf("Error saving state to config maps: %s", err)
		return err
	}
	n.logger().V(3).Info("Ending main loop")
	return err
}

func (n *NodeManager) nodeAddRequestEvent(request *cloudprovider.ScaleRequest) {
	if n.eventRecorder != nil {
		for _, pod := range request.Pods {
			luna.RecordPodEvent(
				n.eventRecorder, pod.Name, pod.Namespace, corev1.EventTypeNormal, NodeAddRqstEventName,
				fmt.Sprintf("Adding node of type %s for mode %s", request.NodeType.Name, string(n.mode)),
				pod.Uid,
			)
		}
	}
}

func (n *NodeManager) nodeNoAddRequestEvent(
	matchingPodSet []*corev1.Pod,
	podReferences []cloudprovider.PodReference,
	noAddReasonMsg string,
) {
	if n.eventRecorder != nil {
		nodeNoAddEventMsg := fmt.Sprintf(
			"No node add request created for mode %s: %s for pod set %v",
			string(n.mode), noAddReasonMsg, podReferences)
		for _, pod := range matchingPodSet {
			events, err := n.getSpecifiedPodEvents(pod, NodeNoAddRqstEventName)
			if err != nil {
				n.logger().Warningf("Cannot get events for reason %s for pod %s:%s: %s",
					NodeNoAddRqstEventName, pod.Namespace, pod.Name, err)
				continue
			}
			if len(events.Items) != 0 {
				n.logger().V(4).Infof("pod %s:%s (uid %s) already has some no add request events: %v",
					pod.Namespace, pod.Name, pod.UID, events.Items)
				continue
			}
			luna.RecordPodEvent(
				n.eventRecorder, pod.Name, pod.Namespace, corev1.EventTypeWarning,
				NodeNoAddRqstEventName, nodeNoAddEventMsg, pod.UID,
			)
		}
	}
}

func (n *NodeManager) invalidInstanceTypeRegexpEvent(
	pod *corev1.Pod,
	err error,
	clusterRegexp *regexp.Regexp,
) {
	if n.eventRecorder == nil {
		return
	}
	events, listErr := n.getSpecifiedPodEvents(pod, InvalidInstanceTypeRegexpEventName)
	if listErr != nil {
		n.logger().Warningf("Cannot get events for reason %s for pod %s:%s: %s",
			InvalidInstanceTypeRegexpEventName, pod.Namespace, pod.Name, listErr)
		return
	}
	if len(events.Items) != 0 {
		n.logger().V(4).Infof(
			"pod %s:%s (uid %s) already has an invalid instance type regexp event",
			pod.Namespace, pod.Name, pod.UID,
		)
		return
	}
	var fallback string
	if clusterRegexp == nil {
		fallback = "no cluster-level instance type regexp is configured, so no instance type regexp restriction applies"
	} else {
		fallback = fmt.Sprintf(
			"falling back to the cluster-level instance type regexp %q",
			clusterRegexp.String(),
		)
	}
	luna.RecordPodEvent(
		n.eventRecorder, pod.Name, pod.Namespace, corev1.EventTypeWarning,
		InvalidInstanceTypeRegexpEventName,
		fmt.Sprintf("Ignoring %s; %s", err, fallback),
		pod.UID,
	)
}

func (n *NodeManager) nodeCostEstimateEvent(
	matchingPodSet []*corev1.Pod,
	nodeShape *cloudprovider.NodeType,
	nodePrice float64,
	nodePriceCategory cloudprovider.Pricing,
	nodeCount int,
	podReferences []cloudprovider.PodReference,
	err error,
) {
	if n.eventRecorder != nil {
		var nodeCostEstEventMsg string
		if err == nil && nodeShape != nil {
			nodeCostEstEventMsg = fmt.Sprintf(
				"Estimated cost $%f/hr for node type %s (%s) for mode %s; estimated node count %d for pod set %v",
				nodePrice, nodeShape.Name, string(nodePriceCategory), string(n.mode), nodeCount, podReferences)
		} else {
			nodeCostEstEventMsg = fmt.Sprintf(
				"No node type found for mode %s; error %s for pod set %v",
				string(n.mode), err, podReferences)
		}
		for _, pod := range matchingPodSet {
			luna.RecordPodEvent(
				n.eventRecorder, pod.Name, pod.Namespace, corev1.EventTypeNormal,
				NodeCostEstEventName, nodeCostEstEventMsg, pod.UID,
			)
		}
	}
}

func getPodNodeSelectorKeyValue(samplePod *corev1.Pod, key string) string {
	for k, v := range samplePod.Spec.NodeSelector {
		if k == key {
			return v
		}
	}
	return ""
}

func (n *NodeManager) addNodeLabels(
	labels map[string]string,
	mode luna.PackingMode,
	nodeType cloudprovider.NodeType,
) {
	for k, v := range n.extraNodeLabels {
		labels[k] = v
	}
	labels[luna.NodeManagedByKey] = n.appName
	labels[luna.NodeCreatedByKey] = luna.NodeCreatedByValue
	labels[luna.NodeModeKey] = string(mode)
	if mode == luna.BinPackingMode {
		labels[luna.NodeSelectorKey] = n.appName
		// Add NodePoolBPGroupKey label unless Luna set to use only amd64 (default) or only arm64.
		if (n.archFilter != luna.ArchFilterAmd64Only) && (n.archFilter != luna.ArchFilterArm64Only) {
			labels[luna.NodePoolBPGroupKey] = string(nodeType.Architecture)
		}
	}
}

func (n *NodeManager) outstandingReuseScaleRequest(
	scaleRequests map[string]*cloudprovider.ScaleRequest, nodeDestinationId string,
) bool {
	if n.ReuseBinSelectNodes && len(nodeDestinationId) > 0 {
		for _, request := range scaleRequests {
			if request.NodeDestinationId == nodeDestinationId {
				return true
			}
		}
	}
	return false
}

func (n *NodeManager) listDaemonSets() (
	daemonSets []*appv1.DaemonSet, err error,
) {
	daemonSets, err = n.DaemonSetLister().List(n.daemonsetSelector)
	if err != nil {
		return
	}
	daemonSets = filterOutExcludedDaemonSets(
		daemonSets, n.daemonsetExclSet, n.daemonsetExclDes0)
	return
}

// Get node pricing from the pod annotation. If there's no pricing request
// from the pod, use the one configured for bin-selection or globally.
func (n *NodeManager) nodePricing(pod *corev1.Pod) cloudprovider.Pricing {
	var annotation = pod.GetAnnotations()[configuration.InstanceOfferings]
	if annotation != "" {
		var pricing, err = cloudprovider.NewPricing(annotation)
		if err != nil {
			n.logger().Warningf("Ignoring pod invalid instance offering: %s")
		} else {
			return pricing
		}
	}
	return n.pricing.Get(luna.BinSelectionMode)
}

func logRequestsCoveringPods(
	logger *logger.LoggerWithPrefix,
	scaleRequests map[string]*cloudprovider.ScaleRequest,
) {
	for nodePoolName, request := range scaleRequests {
		if len(request.Pods) > 0 {
			logger.V(3).Infof(
				"Nodepool %s covering pods: %v", nodePoolName, request.Pods)
		}
	}
}

func (n *NodeManager) priceBinSelection(matchingPodSet []*corev1.Pod) error {
	var podReferences = makePodReferences(matchingPodSet)
	var logger = n.logger()
	logger.V(2).Infof("Bin select pod set to be priced in this round: %v", podReferences)

	samplePod := matchingPodSet[0]

	zoneAffinity := configuration.GetPodOrBoundPVCZoneAffinity(
		samplePod, n.PVCLister(), n.PVLister(), n.SCLister())
	podConfig := configuration.NewPodPlacementConfiguration(samplePod, zoneAffinity)

	var pricing = n.nodePricing(samplePod)

	daemonSets, err := n.listDaemonSets()
	if err != nil {
		return err
	}

	nodeShape, nodePrice, nodePriceCategory, err := n.findNodeTypeBinSelect(
		samplePod, daemonSets, pricing, podConfig, ShapePricingMsg)
	if err != nil {
		n.nodeCostEstimateEvent(matchingPodSet, nodeShape, nodePrice, nodePriceCategory, 0, podReferences, err)
		return err
	}

	logger.V(2).Infof("For sample bin-select pod %s to be priced, got nodeShape %s with nodePrice $%f/hr",
		samplePod.Name, nodeShape.Name, nodePrice)

	nodeCount := n.getNodeCount(configuration.GetPodHostSpread(samplePod), matchingPodSet, daemonSets, nodeShape)
	logger.V(2).Infof("For set of bin-packing pods %s to be priced, got nodeCount %d",
		podReferences, nodeCount)

	n.nodeCostEstimateEvent(matchingPodSet, nodeShape, nodePrice, nodePriceCategory, nodeCount, podReferences, nil)
	return nil
}

func (n *NodeManager) scaleUpBinSelection(matchingPodSet []*corev1.Pod) error {
	var podReferences = makePodReferences(matchingPodSet)
	var logger = n.logger()
	logger.V(2).Infof("Bin select pod set to be considered in this round: %v", podReferences)

	samplePod := matchingPodSet[0]

	nodePoolName, ok := samplePod.Annotations[luna.NodePoolNameKey]
	if !ok {
		logger.Errorf("Pod %s should have %s annotation set by luna-webhook", samplePod.Name, luna.NodePoolNameKey)
		nodePoolName = samplePod.Name
	}

	var scaleRequests = n.store.GetScaleRequests()
	defer n.store.SetScaleRequests(scaleRequests)

	// create new scale request if one doesn't already exist for this node pool
	nodeDestinationId := getPodNodeSelectorKeyValue(samplePod, luna.NodeSelectorKey)

	if _, ok = scaleRequests[nodePoolName]; !ok && !n.outstandingReuseScaleRequest(scaleRequests, nodeDestinationId) {
		err := n.createBinSelectScaleRequest(scaleRequests, matchingPodSet, nodeDestinationId, nodePoolName)
		if err != nil {
			return fmt.Errorf("error creating scale request for matchingPodSet for nodepool: %s, err: %s",
				nodePoolName, err.Error())
		}

	} else {
		logger.V(1).Infof("Nodepool %s (destinationId %s) has a workrequest in progress. Will scale up (if needed) when the workrequest is done.",
			nodePoolName, nodeDestinationId)
	}

	// actual scale up action
	for nodePoolName, request := range scaleRequests {
		logger.V(4).Infof("Checking scaleRequest for nodepool %s: %v", nodePoolName, request)
		// Only act on planned status. NodePool in OKE can only have one ongoing workrequest at a time.
		if request.Status == cloudprovider.RequestStatusPlanned {
			currentTime := time.Now().UTC()
			if !n.store.IsClusterAvailable(currentTime) {
				logger.V(3).Infof("Postponing scaling on nodepool %s for too many operations backoff, resetting request create time", nodePoolName)
				request.CreatedAt = currentTime
				continue
			}
			if !n.store.IsNodepoolAvailable(nodePoolName, currentTime) {
				logger.V(3).Infof("Postponing scaling on nodepool %s for incompatible operation backoff, resetting request create time", nodePoolName)
				request.CreatedAt = currentTime
				continue
			}
			filteredSubnetIds := cloudprovider.GetAvailableSubnetLocations(n.store.IsSubnetAvailable, request)
			if len(filteredSubnetIds) == 0 { // all subnets were filtered for free addresses out backoff
				logger.V(3).Infof("Postponing scaling on nodepool %s for free addresses out backoff, resetting request create time", nodePoolName)
				request.CreatedAt = currentTime
				continue
			}
			request.NodeType.SubnetLocations = filteredSubnetIds

			logger.V(1).Infof("Adding %d more instances to nodepool %s (request internal id: %s)",
				request.NumNodes, nodePoolName, request.InternalId)
			n.addNodeLabels(request.NodeLabels, n.mode, request.NodeType)

			requestId, err := n.scaleUpNodePool(
				scaleRequests,
				request,
				nodePoolName,
			)
			if err != nil {
				return err
			}

			if _, ok := scaleRequests[nodePoolName]; !ok {
				return fmt.Errorf("unexpected no scaleRequests entry for nodePoolName %s", nodePoolName)
			} else {
				scaleRequests[nodePoolName].ProviderRequestId = requestId
				request.Status = cloudprovider.RequestStatusInProgress
			}
		}
	}

	logRequestsCoveringPods(logger, scaleRequests)
	return nil
}

func (n *NodeManager) createBinSelectScaleRequest(
	scaleRequests map[string]*cloudprovider.ScaleRequest,
	matchingPodSet []*corev1.Pod,
	nodeDestinationId string,
	nodePoolName string,
) error {

	samplePod := matchingPodSet[0]
	var podReferences = makePodReferences(matchingPodSet)
	var logger = n.logger()

	zoneAffinity := configuration.GetPodOrBoundPVCZoneAffinity(
		samplePod, n.PVCLister(), n.PVLister(), n.SCLister())
	podConfig := configuration.NewPodPlacementConfiguration(samplePod, zoneAffinity)

	var pricing = n.nodePricing(samplePod)

	daemonSets, err := n.listDaemonSets()
	if err != nil {
		return err
	}

	nodeType, _, _, err := n.findNodeTypeBinSelect(
		samplePod, daemonSets, pricing, podConfig, ShapeProvisioningMsg)
	if err != nil {
		n.nodeNoAddRequestEvent(matchingPodSet, podReferences, err.Error())
		return err
	}

	nodeCount := n.getNodeCount(configuration.GetPodHostSpread(samplePod), matchingPodSet, daemonSets, nodeType)

	logger.V(1).Infof("Selecting NodeType %s for bin select sample pod %s, nodeCount: %d",
		nodeType.Name, samplePod.Name, nodeCount)

	// check if total GPU limit is not violated
	checker := n.newGPULimitChecker()
	gpuLimit := checker.check(nodeType.Gpu, nodeCount, scaleRequests)
	if gpuLimit.exceeded {
		gpuLimitMsg := checker.message(gpuLimit)
		n.nodeNoAddRequestEvent(matchingPodSet, podReferences, gpuLimitMsg)
		logger.Warningf(gpuLimitMsg)
		return nil
	}
	nodeCount = gpuLimit.count

	scaleRequest := cloudprovider.NewScaleRequest(
		nodeCount,
		cloudprovider.RequestStatusPlanned,
		n.getMaxPodsPerNode(luna.BinSelectionMode),
		samplePod.GetAnnotations(),
	)
	if nodeDestinationId != "" {
		scaleRequest.NodeLabels[luna.NodeSelectorKey] = nodeDestinationId
	}
	scaleRequest.NodeType = *nodeType
	scaleRequest.Pods = podReferences
	scaleRequest.NodeTaints = n.nodeTaints
	scaleRequest.Pricing = pricing
	scaleRequest.ZoneAffinity = podConfig.ZoneAffinity
	scaleRequest.ZoneSpread = n.zoneSpreadActive(nodePoolName, podConfig.ZoneSpread, podConfig.ZoneAffinity)
	scaleRequest.NodeDestinationId = nodeDestinationId
	scaleRequest.AKSPodSubnet = podConfig.AKSPodSubnet
	scaleRequest.IsBinSelect = true
	scaleRequest.GPUTimeSlices = n.NvidiaGPUTimeSlices

	scaleRequests[nodePoolName] = scaleRequest

	return nil
}

func (n *NodeManager) getReadyNodes() ([]*corev1.Node, error) {
	nodes, err := n.nodeLister.List(labels.Everything())
	if err != nil {
		return nil, err
	}
	readyNodes := make([]*corev1.Node, 0)
	for _, n := range nodes {
		for _, cond := range n.Status.Conditions {
			if cond.Type == corev1.NodeReady && cond.Status == corev1.ConditionTrue {
				readyNodes = append(readyNodes, n)
				break
			}
		}
	}
	return readyNodes, nil
}

func (n *NodeManager) getMatchingBinSelectPodSet(podsToConsiderInThisRun []*corev1.Pod) ([]*corev1.Pod, []*corev1.Pod) {
	var matchingPodSet []*corev1.Pod
	matchingPodSet = append(matchingPodSet, podsToConsiderInThisRun[0])

	if !n.ReuseBinSelectNodes || len(podsToConsiderInThisRun) == 1 {
		return matchingPodSet, podsToConsiderInThisRun[1:]
	}

	var remainderPodSet []*corev1.Pod
	basePodNodeDestId := getPodNodeSelectorKeyValue(matchingPodSet[0], luna.NodeSelectorKey)
	for _, podToCompare := range podsToConsiderInThisRun[1:] {
		podToCompareNodeDestId := getPodNodeSelectorKeyValue(podToCompare, luna.NodeSelectorKey)
		if basePodNodeDestId == podToCompareNodeDestId {
			matchingPodSet = append(matchingPodSet, podToCompare)
		} else {
			remainderPodSet = append(remainderPodSet, podToCompare)
		}
	}
	return matchingPodSet, remainderPodSet
}

func (n *NodeManager) initializeReconcile(
	currentTime time.Time,
) (
	readyNodes []*corev1.Node,
	podsToSchedule []*corev1.Pod,
	podsToPrice []*corev1.Pod,
	err error,
) {
	readyNodes, podsToSchedule, err = n.getReadyNodesAndPodsToSchedule(currentTime)
	podsToPrice = n.getPodsToPrice()
	return
}

func (n *NodeManager) getReadyNodesAndPodsToSchedule(
	currentTime time.Time,
) (
	readyNodes []*corev1.Node,
	podsToSchedule []*corev1.Pod,
	err error,
) {
	var logger = n.logger()

	readyNodes, err = n.getReadyNodes()
	if err != nil {
		logger.Errorf("Cannot list ready nodes: %s", err)
		return
	}

	var allUnschedulablePods []*corev1.Pod
	allUnschedulablePods, err = n.UnschedulablePodLister().List(n.podSelectors)
	if err != nil {
		logger.Errorf("Cannot list pods: %s", err)
		return
	}
	logger.V(2).Infof(
		"Total number of unschedulable pods: %d", len(allUnschedulablePods),
	)

	filteredUnschedulablePods := n.filterForPendingPodReason(allUnschedulablePods)

	previouslyCoveredPods := n.updateScalingDecisionStatuses(
		readyNodes, filteredUnschedulablePods,
	)
	podsToSchedule = podsToConsider(
		filteredUnschedulablePods,
		currentTime,
		n.NewPodScaleUpDelay,
		previouslyCoveredPods,
	)

	podsToSchedule, err = n.filterOutPodsWithBoundPVC(podsToSchedule)
	if err != nil {
		return
	}

	// Filter pod placement group for matching zone affinity, zone spread, and host spread.
	podsToSchedule, _ = filterOutMismatchedZoneAffinityPods(
		podsToSchedule,
		n.PVCLister(),
		n.PVLister(),
		n.SCLister(),
	)

	logger.V(2).Infof("Number of pods considered for scheduling: %d", len(podsToSchedule))

	n.unschedulablePods.With(
		prometheus.Labels{NodePackingModeLabelKey: string(n.mode)}).Set(
		float64(len(podsToSchedule)),
	)

	return
}

func (n *NodeManager) getPodsToPrice() (podsToPrice []*corev1.Pod) {
	var logger = n.logger()

	// Check for any scheduling gated pods with a NodeCostEstSchedGate ScheduleGate
	allSchedulingGatedPods, err := n.SchedulingGatedPodLister().List(n.podSelectors)
	if err != nil {
		logger.Warningf("Cannot list scheduling gated pods: %s", err)
		return
	}
	logger.V(4).Infof("Total number of scheduling gated pods: %d", len(allSchedulingGatedPods))
	if len(allSchedulingGatedPods) == 0 {
		return
	}

	var podsRequestingPrices []*corev1.Pod
	for _, pod := range allSchedulingGatedPods {
		for _, schedulingGate := range pod.Spec.SchedulingGates {
			if schedulingGate.Name == NodeCostEstSchedGate {
				podsRequestingPrices = append(podsRequestingPrices, pod)
			}
		}
	}
	logger.V(4).Infof("Total number of pods requesting prices: %d", len(podsRequestingPrices))
	if len(podsRequestingPrices) == 0 {
		return
	}

	// Filter pods that already have a pricing info event; whenever old events are removed, new pricing event is generated.
	for _, pod := range podsRequestingPrices {
		events, err := n.getSpecifiedPodEvents(pod, NodeCostEstEventName)
		if err != nil {
			logger.Warningf("Cannot get events for reason %s for scheduling gated pod %s:%s: %s",
				NodeCostEstEventName, pod.Namespace, pod.Name, err)
			continue
		}

		if len(events.Items) == 0 {
			podsToPrice = append(podsToPrice, pod)
		} else {
			logger.V(4).Infof("pod %s:%s (uid %s) already has pricing events: %v",
				pod.Namespace, pod.Name, pod.UID, events.Items)
		}
	}

	logger.V(3).Infof("Total number of pods to price: %d", len(podsToPrice))
	return
}

func (n *NodeManager) getSpecifiedPodEvents(pod *corev1.Pod, eventName string) (*corev1.EventList, error) {
	namespace := pod.Namespace
	podName := pod.Name
	podUid := pod.UID

	fieldSelector := fmt.Sprintf("involvedObject.name=%s,involvedObject.uid=%s,involvedObject.kind=Pod,reason=%s",
		podName, podUid, eventName)
	return n.kubeClient.CoreV1().Events(namespace).List(n.ctx, metav1.ListOptions{FieldSelector: fieldSelector})
}

// If pendingPodReason regular expression set, filters out unschedulable pods whose messages do not match it.
func (n *NodeManager) filterForPendingPodReason(allUnschedulablePods []*corev1.Pod) []*corev1.Pod {
	if n.pendingPodReason == nil {
		return allUnschedulablePods
	}

	var podsWithPendingReasonMismatch = 0
	res := make([]*corev1.Pod, 0)
	for _, pod := range allUnschedulablePods {
		_, condition := kubernetes.GetPodCondition(&pod.Status, corev1.PodScheduled)
		if condition != nil && condition.Status == corev1.ConditionFalse &&
			condition.Reason == corev1.PodReasonUnschedulable && n.pendingPodReason.MatchString(condition.Message) {
			res = append(res, pod)
		} else {
			conditionMessage := "<NOT SET>"
			if condition != nil {
				conditionMessage = condition.Message
			}
			n.logger().V(2).Infof("Filtering pod %s with unschedulable pod reason message %s", pod.Name, conditionMessage)
			podsWithPendingReasonMismatch += 1
		}
	}
	n.podsSkipped.With(
		prometheus.Labels{
			ReasonLabelKey:          ReasonLabelValuePendingMismatch,
			NodePackingModeLabelKey: string(n.mode),
		},
	).Set(float64(podsWithPendingReasonMismatch))
	return res
}

func (n *NodeManager) recordMetricsForScaleAction(err error) {
	if err == nil {
		n.scaleActions.With(
			prometheus.Labels{
				ActionLabelKey:          ActionLabelValueUp,
				NodePackingModeLabelKey: string(n.mode),
			},
		).Inc()
	}
}

func (n *NodeManager) runBinSelectionMode(
	currentTime time.Time,
	readyNodes []*corev1.Node,
	podsToSchedule []*corev1.Pod,
	podsToPrice []*corev1.Pod,
) error {
	var matchingPodSet []*corev1.Pod
	for len(podsToSchedule) > 0 {
		matchingPodSet, podsToSchedule = n.getMatchingBinSelectPodSet(podsToSchedule)
		err := n.scaleUpBinSelection(matchingPodSet)
		if err != nil {
			n.logger().Errorf("Error in scaling up node for pod set matching %s: %s",
				matchingPodSet[0].Name, err,
			)
		}
		n.recordMetricsForScaleAction(err)
	}
	scaleRequests := n.store.GetScaleRequests()
	n.MaintainMinNodesForZoneSpread(
		n.ctx,
		scaleRequests,
		n.sd.MinNodeCountPerZone,
		n.sd.appName,
		n.nodeTaints,
		n.getMaxPodsPerNode(luna.BinSelectionMode),
	)
	n.store.SetScaleRequests(scaleRequests)

	for len(podsToPrice) > 0 {
		matchingPodSet, podsToPrice = n.getMatchingBinSelectPodSet(podsToPrice)
		err := n.priceBinSelection(matchingPodSet)
		if err != nil {
			n.logger().Errorf("Error in getting price for pod set matching %s: %s",
				matchingPodSet[0].Name, err,
			)
		}
	}

	return n.scaleDown(currentTime)
}

func (n *NodeManager) recordNodesDeadlines(
	currentTime time.Time,
	nodeUsageMap map[string]*clusterstate.NodeUsage,
	nodesRemoveInstanceTerminated,
	nodesRemoveNowEvict,
	unneededNodes []string,
	nodeTerminationReason map[string]TerminationCause,
) {
	nodesDeadlines := make(map[string]time.Time)
	for _, node := range unneededNodes {
		nodesDeadlines[node] = currentTime.Add(n.sd.NodeUnneededDuration)
	}
	for _, node := range nodesRemoveInstanceTerminated {
		nodesDeadlines[node] = currentTime
	}
	for _, node := range nodesRemoveNowEvict {
		nodesDeadlines[node] = currentTime
	}
	notReportedIdleNow := n.store.SetIdleNodesDeadline(nodesDeadlines, nodeTerminationReason)
	for _, notReportedIdleNodeName := range notReportedIdleNow {
		if notReportedIdle, found := nodeUsageMap[notReportedIdleNodeName]; found && notReportedIdle != nil {
			if !n.sd.k8s.HasToBeDeletedTaint(*notReportedIdle.Node) &&
				!n.sd.GracefulScaleDownRunning(notReportedIdle.Node) {
				n.logger().Infof("Node %s was idle and is needed now", notReportedIdleNodeName)
			}
		}
	}
}

func (n *NodeManager) scaleDown(currentTime time.Time) error {
	n.logger().V(4).Info("Running scale down")

	nodeUsageMap, err := clusterstate.BuildNodeUsageMapForCluster(n.ListerRegistry, n.gpuLabel)
	if err != nil {
		n.logger().Warning(err)
		return err
	}

	idleNodes := n.store.GetIdleNodes(currentTime)
	nodeTerminationReason, err := n.sd.FindUnneededNodes(n.ctx, n.mode, currentTime, nodeUsageMap, idleNodes)
	if err != nil {
		return err
	}
	var (
		nodesRemoveInstanceTerminated = getTerminatedNodes(nodeTerminationReason)
		nodesRemoveNowEvict           = getImmediateDeletionNodes(nodeTerminationReason)
		nodesRemoveGraceful           = getGracefulDeletionNodes(nodeTerminationReason)
		unneededNodes                 = getUnderutilizedNodes(nodeTerminationReason)
	)

	n.logger().V(3).Infof("FindUnneededNodes returned nodesRemoveInstanceTerminated=%v, nodesRemoveNowEvict=%v, nodesRemoveGraceful=%v, unneededNodes=%v",
		nodesRemoveInstanceTerminated, nodesRemoveNowEvict, nodesRemoveGraceful, unneededNodes)

	unneededNodes = n.preserveMinimumBinPackingNodeCount(nodeUsageMap, unneededNodes)

	n.recordNodesDeadlines(currentTime, nodeUsageMap, nodesRemoveInstanceTerminated, nodesRemoveNowEvict, unneededNodes, nodeTerminationReason)

	if len(nodesRemoveGraceful) > 0 {
		n.sd.StartGracefulScaleDown(n.ctx, n.mode, nodeUsageMap, nodesRemoveGraceful)
	}

	expiredNodes := n.store.GetExpiredNodes(currentTime)
	if len(expiredNodes) > 0 {
		n.logger().Infof("Found %d expired nodes (%s), attempting to terminate them", len(expiredNodes), expiredNodes)
		// TODO: check scaledown results
		// scale down request results are ignored here and not persisted
		_, err = n.sd.TryScaleDown(
			n.ctx,
			n.mode,
			nodeUsageMap,
			expiredNodes,
			nodesRemoveInstanceTerminated,
			currentTime,
		)
		return err
	}
	return nil
}

func (n *NodeManager) getScaleUpStatus(
	request *cloudprovider.ScaleRequest, readyNodes []*corev1.Node, pendingPods []*corev1.Pod,
) (cloudprovider.RequestStatus, *cloudprovider.ScaleUpError) {
	status, scaleUpError, err := n.GetScaleUpRequestStatus(n.ctx, &request.ProviderRequestId)
	if err != nil {
		n.logger().Errorf("Error getting scale up request status for %s, err: %s, status: %v (should be unknown)",
			request.ProviderRequestId, err, status)
	} else {
		n.logger().V(3).Infof("Cloud provider scale up request status for %s is %v",
			request.ProviderRequestId, status)
	}

	// verify scale requests status with k8s apiserver
	// by checking if nodes from succeeded requests joined the cluster
	status, scaleUpError = n.checkNodeInRequestJoinedAndPodsAreRunning(
		request, status, scaleUpError, readyNodes, pendingPods, n.requestTimedOut,
	)
	return status, scaleUpError
}

// Return a mapping where the keys are the pods’ name and the values are:
//
// 1. Request ID
// 2. WaitingForNode
// 3. Ignored
//
//nolint:cyclop
func (n *NodeManager) updateScalingDecisionStatuses(readyNodes []*corev1.Node, pendingPods []*corev1.Pod) map[string]string {
	previouslyCoveredPods := make(map[string]string)
	scaleRequests := n.store.GetScaleRequests()

	defer n.store.SetScaleRequests(scaleRequests)

	// Do we only care about scale up requests here?
	for poolName, request := range scaleRequests {
		if request.Status == cloudprovider.RequestStatusPlanned {
			if n.requestTimedOut(request) {
				n.logger().Infof("Planned request for pool %s timed out; removing", poolName)
				delete(scaleRequests, poolName)
				continue
			}
			n.logger().Infof("Request for pool %s has planned status; will be skipped in current loop", poolName)
			continue
		}

		status, scaleUpError := n.getScaleUpStatus(request, readyNodes, pendingPods)
		request.Status = status
		switch status {
		case cloudprovider.RequestStatusUnknown:
			// If there's an unknown status then do not continually attempt to scale up the node pool
			n.logger().Warningf("Request %s (pool %s) has unknown status; will be skipped in current loop", request.ProviderRequestId, poolName)
			fallthrough
		case cloudprovider.RequestStatusInProgress:
			for _, pod := range request.Pods {
				previouslyCoveredPods[pod.Name] = request.ProviderRequestId
			}
		case cloudprovider.RequestStatusCanceled:
			n.logger().Warningf("Unable to provision %s; request cancelled", request.NodeType.Name)
			n.podRetry.Completed(request.Pods)
			delete(scaleRequests, poolName)
		case cloudprovider.RequestStatusSucceeded:
			// If a workrequest has succeeded, the corresponding pods might still be pending because the scheduler needs some time to schedule it.
			// Thus we don't consider these pods in this round. If the pods are still pending in the next round, they will be considered
			for _, pod := range request.Pods {
				previouslyCoveredPods[pod.Name] = request.ProviderRequestId
			}
			n.nodeStartupDuration.With(prometheus.Labels{NodePackingModeLabelKey: string(n.mode)}).Observe(time.Since(request.CreatedAt).Seconds())
			n.podRetry.Completed(request.Pods)
			delete(scaleRequests, poolName)
		case cloudprovider.RequestStatusFailed:
			immediateRetry := n.handleRequestScaleUpError(*request, scaleUpError, poolName)
			// If scaleUpError != nil && immediateRetry, skip podRetry.Completed to allow placement retry to start
			// w/o delay, since node provisioning failed and associated availability back-off time has been set.
			if scaleUpError == nil || !immediateRetry {
				n.podRetry.Completed(request.Pods)
			}
			delete(scaleRequests, poolName)
		}
	}
	// Ignore pods with the pod.elotl.co/ignore: true annotation
	for _, p := range pendingPods {
		if p.GetAnnotations()[luna.PodIgnoreKey] == "true" {
			n.logger().V(3).Infof(
				"%s/%s has the annotation '%s: true'",
				p.Namespace,
				p.Name,
				luna.PodIgnoreKey,
			)
			previouslyCoveredPods[p.Name] = Ignored
		}
	}
	// Add the pods from completed requested that may not have been processed by
	// the scheduler yet.
	for _, podRef := range n.podRetry.Pods() {
		n.logger().V(3).Infof(
			"%s/%s request completed, waiting for node to be placed. Not considering it.",
			podRef.Namespace,
			podRef.Name,
		)
		previouslyCoveredPods[podRef.Name] = WaitingForNode
	}
	return previouslyCoveredPods
}

func (n *NodeManager) filterOutPodsWithBoundPVC(podList []*corev1.Pod) ([]*corev1.Pod, error) {
	boundPVCs := make(map[string]struct{})
	if !n.PlaceBoundPVC {
		pvcs, err := n.PVCLister().List(labels.Everything())
		if err != nil {
			n.logger().Errorf("Cannot list PVCs %s", err)
			return nil, err
		}
		for _, pvc := range pvcs {
			if pvc.Status.Phase == corev1.ClaimBound {
				boundPVCs[pvc.Name] = struct{}{}
			}
		}
	}
	var podsWithBoundPVC = 0
	res := make([]*corev1.Pod, 0)
	for _, pod := range podList {
		if !n.isPodWithBoundPVC(pod, boundPVCs) {
			res = append(res, pod)
		} else {
			podsWithBoundPVC += 1
		}
	}
	n.podsSkipped.With(
		prometheus.Labels{
			ReasonLabelKey:          ReasonLabelValuePvcBound,
			NodePackingModeLabelKey: string(n.mode),
		},
	).Set(float64(podsWithBoundPVC))

	return res, nil
}

func (n *NodeManager) isPodWithBoundPVC(pod *corev1.Pod, boundPVCs map[string]struct{}) bool {
	for _, v := range pod.Spec.Volumes {
		if v.PersistentVolumeClaim == nil {
			continue
		}
		_, hasBoundedPVC := boundPVCs[v.PersistentVolumeClaim.ClaimName]
		if hasBoundedPVC {
			n.logger().V(2).Infof("Pod %s has bounded PVC", pod.Name)
			return true
		}
	}
	return false
}

// checkNodeInRequestJoined is a final validation for ScaleRequest status.
func (n *NodeManager) checkNodeInRequestJoinedAndPodsAreRunning(
	request *cloudprovider.ScaleRequest,
	cloudStatus cloudprovider.RequestStatus,
	cloudScaleUpError *cloudprovider.ScaleUpError,
	readyNodes []*corev1.Node,
	pendingPods []*corev1.Pod,
	requestExpired func(request *cloudprovider.ScaleRequest) bool,
) (cloudprovider.RequestStatus, *cloudprovider.ScaleUpError) {
	var nodeReadyCount = 0
	for _, node := range readyNodes {
		if node.Labels[cloudprovider.ScaleRequestNodeLabelKey] == request.InternalId &&
			!node.CreationTimestamp.Time.Before(request.CreatedAt) {
			readyIncr := 1
			if request.NodeType.Gpu > 0 {
				nodeCapacity := kubernetes.CalculateNodeCapacity(node, n.gpuLabel)
				if nodeCapacity.GPU == 0 {
					n.logger().V(3).Infof(
						"Request %s: node ready, but its GPU is not initialized yet; skipping",
						request.InternalId)
					readyIncr = 0
				}
			}
			nodeReadyCount += readyIncr
		}
	}

	// We may provision more nodes that requested to honor zone spread requirements.
	if nodeReadyCount >= request.NumNodes {
		// If node is ready in the cluster, we can ignore instance state
		n.logger().V(1).Infof("Request %s succeeded: %d node(s) are ready.", request.InternalId, nodeReadyCount)
		return cloudprovider.RequestStatusSucceeded, cloudScaleUpError
	}

	if requestExpired(request) {
		// if request is expired, we mark request as failed
		n.logger().V(1).Infof("Request %s (cloudStatus=%s) expired; marking request as failed",
			request.InternalId, cloudStatus)

		// if cloudStatus indicates in-progress request w/o a cloudScaleUpError, set cloudScaleUpError
		// to ScaleUpTimeoutExceeded to backoff from unproductively making the same request.
		if cloudStatus == cloudprovider.RequestStatusInProgress && cloudScaleUpError == nil {
			cloudScaleUpError = &cloudprovider.ScaleUpError{
				Code:           cloudprovider.NodeCreationErrorScaleUpTimeoutExceeded,
				NumFailedNodes: request.NumNodes - nodeReadyCount}
		}

		return cloudprovider.RequestStatusFailed, cloudScaleUpError
	} else if cloudStatus == cloudprovider.RequestStatusSucceeded {
		// If cloudStatus is succeeded, but some nodes aren't ready, the request is
		// not expired, mark it as in progress and wait for the next iteration.
		n.logger().V(2).Infof(
			"Request %s succeeded, %d node(s) out of %d are ready; marking request as in progress",
			request.InternalId,
			nodeReadyCount,
			request.NumNodes,
		)
		return cloudprovider.RequestStatusInProgress, cloudScaleUpError
	}

	return cloudStatus, cloudScaleUpError
}

func (n *NodeManager) requestTimedOut(request *cloudprovider.ScaleRequest) bool {
	return time.Since(request.CreatedAt) > n.ScaleUpTimeout
}

func getShapeStorageKey(nodeType cloudprovider.NodeType, podSpotSupported bool) string {
	pricing := "ondemand"
	if podSpotSupported {
		pricing = "spot"
	}
	key := fmt.Sprintf(`{"type":"%s","cpu":"%v","mem":"%v","gpu":"%v","gpuType":"%s","pricing":"%s"}`,
		nodeType.Name, nodeType.Cpu, nodeType.Memory, nodeType.Gpu, nodeType.GpuType, pricing)
	return key
}
