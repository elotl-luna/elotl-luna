// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"fmt"
	"slices"
	"sort"
	"time"

	appv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/elotl-luna/elotl-luna/pkg/clusterstate"
	"github.com/elotl-luna/elotl-luna/pkg/configuration"
	"github.com/elotl-luna/elotl-luna/pkg/kubernetes"
	"github.com/elotl-luna/elotl-luna/pkg/luna"
)

const bytesPerGiga = 1024 * 1024 * 1024

func (n *NodeManager) getNodeCountForPacking(
	pods []*corev1.Pod,
	daemonSets []*appv1.DaemonSet,
	nodeType *cloudprovider.NodeType,
) int {
	rds := kubernetes.RequiredResourceForDaemonSets(daemonSets, n.gpuLabel)
	nodeCpuCapacity := (float64(nodeType.AvailableMilliCpu)/1000.0 -
		rds.CpuQuantity().AsApproximateFloat64())
	nodeMemCapacity := (nodeType.AvailableMemoryGB -
		(rds.MemoryQuantity().AsApproximateFloat64() / bytesPerGiga))
	nodeGpuCapacity := nodeType.Gpu - int(rds.GPU)

	var logger = n.logger()
	if nodeCpuCapacity <= 0.0 || nodeMemCapacity <= 0.0 || (nodeType.Gpu > 0.0 && nodeGpuCapacity <= 0.0) {
		// Note: would only happen for bin-packing; bin-selection chooses node on which daemonsets fit
		logger.Warningf("Node has no capacity left after removing daemonsets resources: cpu(cores)=%f mem(GB)=%f gpu(devices)=%d",
			nodeCpuCapacity, nodeMemCapacity, nodeGpuCapacity)
		logger.Warning(
			"Using 1 bp pod/node; can increase bin-pack node size or use Luna daemonSet option to remove any unneeded daemonsets")
		return len(pods)
	}

	logger.V(4).Infof("Pack node capacity remaining w/daemonsets resources removed: cpu(cores)=%f mem(GB)=%f gpu(devices)=%d",
		nodeCpuCapacity, nodeMemCapacity, nodeGpuCapacity)
	nodeCount := 1
	cpuLeft := nodeCpuCapacity
	memLeft := nodeMemCapacity
	gpuLeft := nodeGpuCapacity

	// Because we try to be conservative with how we pack the pods, this
	// may slightly overestimate the number of nodes when we have lots of
	// pods.
	for _, pod := range pods {
		r := kubernetes.RequiredResourceForPod(pod, n.gpuLabel)
		reqCpu := r.CpuQuantity().AsApproximateFloat64()
		reqMem := r.MemoryQuantity().AsApproximateFloat64() / bytesPerGiga
		reqGpu := int(r.GPUQuantity().Value())
		// If there isn't enough space on the current node, we add a new one
		if reqCpu > cpuLeft || reqMem > memLeft || reqGpu > gpuLeft {
			nodeCount += 1
			cpuLeft = nodeCpuCapacity - reqCpu
			memLeft = nodeMemCapacity - reqMem
			gpuLeft = nodeGpuCapacity - reqGpu
		} else {
			cpuLeft -= reqCpu
			memLeft -= reqMem
			gpuLeft -= reqGpu
		}
	}
	return nodeCount
}

// Return nodeType or error, which is either errNoMatchingNodeType or errNoMatchingNodeTypeAvailable
func (n *NodeManager) findNodeTypeBinPacking(
	numPods uint,
	purpose string,
	pricing cloudprovider.Pricing,
	samplePodNodeArch string,
) (*cloudprovider.NodeType, float64, cloudprovider.Pricing, map[string]cloudprovider.NodeType, error) {
	var (
		bp        = n.binPacking
		cpu       = bp.VCPU
		memory    = bp.Memory
		gpu       = bp.GPU
		gpuSlices = n.NvidiaGPUTimeSlices
	)
	if bp.PodCount > numPods {
		numPods = bp.PodCount
	}

	n.logger().V(3).Infof("looking for bin-pack node types for: cpu=%v, mem=%v, gpu=%v, gpuSlices=%v, numpods=%d",
		cpu, memory, gpu, gpuSlices, numPods)

	// We do not support Pod level configuration for bin packing; we do support similar
	// config at the Luna level.  We support bin packing instance offerings config via
	// binPackingNodePricing and bin packing instance families config via
	// binPackingNodeTypeRegexp (ref TypeMatch() w/in findLowestPriceShape call below).
	nodeTypes := n.FindNodeTypesWithSpec(n.ctx, &cloudprovider.NodeTypeSpec{
		Cpu:       &cpu,
		Memory:    &memory,
		GPU:       &gpu,
		GPUSlices: gpuSlices,
		NumPods:   numPods,
	}, pricing.SpotRequired())
	if len(nodeTypes) == 0 {
		return nil, 0.0, pricing, make(map[string]cloudprovider.NodeType), errNoMatchingNodeType
	}

	var filter = NewBinPackNodeTypeFilter(
		samplePodNodeArch,
		n.archFilter,
		n.nodeTypeMatch.Get(n.mode),
		n.nodeTypeFamilyInclusions.Get(n.mode).AsSlice(),
		n.nodeTypeFamilyExclusions.Get(n.mode).AsSlice(),
		n.IsFamily,
		n.logger(),
	)

	nodeType, nodePrice, nodePriceCategory, nodeTypesMap := n.findLowestPriceShape(
		nodeTypes,
		pricing.Spot(),
		pricing.SpotRequired(),
		0.0, /* maxCost, no maximum set */
		filter,
		purpose,
	)
	if nodeType == nil {
		return nil, 0.0, nodePriceCategory, nodeTypesMap, errNoMatchingNodeTypeAvailable
	}
	return nodeType, nodePrice, nodePriceCategory, nodeTypesMap, nil
}

// If hostSpread is set, all the pending pods have matching hostSpread parameters
// and hence must be placed on separate nodes that need to be allocated.
func (n *NodeManager) getNodeCount(
	hostSpread bool,
	podsToConsiderInThisRun []*corev1.Pod,
	daemonSets []*appv1.DaemonSet,
	nodeType *cloudprovider.NodeType,
) int {
	nodeCount := len(podsToConsiderInThisRun) // max count, will override if !hostSpread
	if !hostSpread {
		nodeCount = n.getNodeCountForPacking(podsToConsiderInThisRun, daemonSets, nodeType)
	}
	return nodeCount
}

func (n *NodeManager) scaleUpBinPacking(
	scaleRequests map[string]*cloudprovider.ScaleRequest,
	nodesNeeded int,
	podsToConsiderInThisRun []*corev1.Pod,
	daemonSets []*appv1.DaemonSet,
) error {
	var podReferences = makePodReferences(podsToConsiderInThisRun)
	var logger = n.logger()
	logger.V(1).Infof("Pods to be considered in this round: %v", podReferences)

	nodePoolName := n.sd.appName
	if scaleRequests[nodePoolName] == nil {
		err := n.createBinPackingScaleRequest(scaleRequests, nodesNeeded, podsToConsiderInThisRun, daemonSets)
		if err != nil {
			return fmt.Errorf("error creating scale request for bin-packing nodepool: %s, err: %s",
				nodePoolName, err.Error())
		}
	} else {
		logger.Infof("Nodepool %s has a workrequest in progress. Will scale up (if needed) when the workrequest is done.", nodePoolName)
	}

	// actual scale up action
	for nodePoolName, request := range scaleRequests {
		// Only act on planned status. NodePool in OKE & GKE can only have one ongoing workrequest at a time.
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

			logger.Infof("Adding %d more instances to nodepool %s (request internal id: %s)",
				request.NumNodes, nodePoolName, request.InternalId)
			n.addNodeLabels(request.NodeLabels, n.mode, request.NodeType)

			// isScaleUpRequest is false as at the moment we do not support Pod level configuration for bin packing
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

	// log for debugging purpose
	for nodePoolName, request := range scaleRequests {
		logger.V(2).Infof("Nodepool %s covering %d pods: %v", nodePoolName, len(request.Pods), request.Pods)
	}

	return nil
}

func isBinPackingNode(node *corev1.Node, nodeSelector string) bool {
	return node.GetLabels()[luna.NodeSelectorKey] == nodeSelector
}

func getBinPackingNodeCount(
	scaleRequests map[string]*cloudprovider.ScaleRequest,
	readyNodes []*corev1.Node,
	nodeSelector string,
) int {
	var count = 0
	for _, req := range scaleRequests {
		if req.NodeLabels[luna.NodeSelectorKey] == nodeSelector {
			count += req.NumNodes
		}
	}
	for _, node := range readyNodes {
		if isBinPackingNode(node, nodeSelector) {
			count += 1
		}
	}
	return count
}

func removeStrings(strings []string, toRemove []string) []string {
	result := make([]string, 0)
	for _, s := range strings {
		if !slices.Contains(toRemove, s) {
			result = append(result, s)
		}
	}
	return result
}

func (n *NodeManager) preserveMinimumBinPackingNodeCount(
	nodeUsage map[string]*clusterstate.NodeUsage,
	nodes []string,
) []string {
	if n.mode == luna.BinPackingMode && int(n.binPacking.MinimumNodeCount) > 0 {
		// Don’t remove bin packed nodes if it would put us below the minimum number of nodes required.
		// Only enforce minimum wrt nodes w/nodeSelector label set; other unneeded nodes can be removed.
		var nodeCount = 0
		unneededNodesSelected := make([]string, 0)
		for _, nodeUsage := range nodeUsage {
			if isBinPackingNode(nodeUsage.Node, n.binPacking.NodeSelector) {
				nodeCount += 1
				if slices.Contains(nodes, nodeUsage.Node.Name) {
					unneededNodesSelected = append(unneededNodesSelected, nodeUsage.Node.Name)
				}
			}
		}
		var maxNodeCountToRemove = nodeCount - int(n.binPacking.MinimumNodeCount)
		if maxNodeCountToRemove < 0 {
			maxNodeCountToRemove = 0
		}
		if maxNodeCountToRemove < len(unneededNodesSelected) {
			n.logger().V(1).Infof(
				"%d idle selected nodes, a minimum of %d nodes is required: removing %d nodes",
				len(unneededNodesSelected), n.binPacking.MinimumNodeCount, maxNodeCountToRemove,
			)
			// Sort the nodes to make sure they don't get shuffled by around and the
			// node(s) marked for removal doesn’t get swapped with another node.
			// Otherwise the removal timer may get constantly reset.
			sort.SliceStable(unneededNodesSelected, func(i, j int) bool {
				return unneededNodesSelected[i] < unneededNodesSelected[j]
			})
			unneededNodesSelectedKeep := unneededNodesSelected[maxNodeCountToRemove:]
			nodes = removeStrings(nodes, unneededNodesSelectedKeep)
		}
	}
	return nodes
}

func (n *NodeManager) runBinPackingMode(
	currentTime time.Time,
	readyNodes []*corev1.Node,
	podsToSchedule []*corev1.Pod,
	podsToPrice []*corev1.Pod,
) error {
	var scaleRequests = n.store.GetScaleRequests()
	var nodesNeeded = (int(n.binPacking.MinimumNodeCount) -
		getBinPackingNodeCount(scaleRequests, readyNodes, n.binPacking.NodeSelector))
	if nodesNeeded > 0 {
		n.logger().Infof("%d bin packed nodes needed to meet minimum required", nodesNeeded)
	}

	if len(podsToSchedule) > 0 || nodesNeeded > 0 {
		daemonSetsFiltered, err := n.listDaemonSets()
		if err != nil {
			return err
		}
		err = n.scaleUpBinPacking(
			scaleRequests,
			nodesNeeded,
			podsToSchedule,
			daemonSetsFiltered,
		)
		n.recordMetricsForScaleAction(err)
		n.store.SetScaleRequests(scaleRequests)
	}
	n.MaintainMinNodesForZoneSpread(
		n.ctx,
		scaleRequests,
		n.sd.MinNodeCountPerZone,
		n.sd.appName,
		n.nodeTaints,
		n.getMaxPodsPerNode(luna.BinPackingMode),
	)
	n.store.SetScaleRequests(scaleRequests)

	var matchingPodSet []*corev1.Pod
	for len(podsToPrice) > 0 {
		matchingPodSet, podsToPrice = filterOutMismatchedZoneAffinityPods(
			podsToPrice, n.PVCLister(), n.PVLister(), n.SCLister())
		err := n.priceBinPacking(matchingPodSet)
		if err != nil {
			n.logger().Errorf("Error in getting price for pod set matching %s: %s",
				matchingPodSet[0].Name, err,
			)
		}
	}

	return n.scaleDown(currentTime)
}

func (n *NodeManager) priceBinPacking(matchingPodSet []*corev1.Pod) error {
	daemonSetsFiltered, err := n.listDaemonSets()
	if err != nil {
		return err
	}

	var podReferences = makePodReferences(matchingPodSet)
	var logger = n.logger()
	logger.V(1).Infof("Bin packing pod set to be priced in this round: %v", podReferences)

	samplePod := matchingPodSet[0]
	samplePodNodeArch := samplePod.Spec.NodeSelector[corev1.LabelArchStable]

	var pricing = n.pricing.Get(luna.BinPackingMode)
	nodeShape, nodePrice, nodePriceCategory, _, err := n.findNodeTypeBinPacking(
		uint(len(daemonSetsFiltered)+1), ShapePricingMsg, pricing, samplePodNodeArch)
	if err != nil {
		n.nodeCostEstimateEvent(matchingPodSet, nodeShape, nodePrice, nodePriceCategory, 0, podReferences, err)
		return err
	}

	logger.V(2).Infof("For sample bin-packing pod %s to be priced, got nodeShape %s with nodePrice $%f/hr",
		samplePod.Name, nodeShape.Name, nodePrice)

	nodeCount := n.getNodeCount(configuration.GetPodHostSpread(samplePod), matchingPodSet, daemonSetsFiltered, nodeShape)
	logger.V(2).Infof("For set of bin-packing pods %s to be priced, got nodeCount %d",
		podReferences, nodeCount)

	n.nodeCostEstimateEvent(matchingPodSet, nodeShape, nodePrice, nodePriceCategory, nodeCount, podReferences, nil)
	return nil
}

func (n *NodeManager) createBinPackingScaleRequest(
	scaleRequests map[string]*cloudprovider.ScaleRequest,
	nodesNeeded int,
	podsToConsiderInThisRun []*corev1.Pod,
	daemonSets []*appv1.DaemonSet,
) error {
	podReferences := makePodReferences(podsToConsiderInThisRun)
	var (
		zoneAffinity []string
		zoneSpread   = false
		hostSpread   = false
		logger       = n.logger()
	)
	samplePodNodeArch := ""
	var samplePodAnnotations map[string]string
	if len(podsToConsiderInThisRun) > 0 {
		samplePod := podsToConsiderInThisRun[0]
		// All pods in the podsToConsiderInThisRun array were filtered to ensure they
		// have matching values for zone affinity, zone spread, & host spread, so
		// checking the first element of the array is sufficient.
		zoneAffinity = configuration.GetPodOrBoundPVCZoneAffinity(
			samplePod, n.PVCLister(), n.PVLister(), n.SCLister())
		zoneSpread = configuration.GetPodZoneSpread(samplePod)
		hostSpread = configuration.GetPodHostSpread(samplePod)
		samplePodNodeArch = samplePod.Spec.NodeSelector[corev1.LabelArchStable]
		samplePodAnnotations = samplePod.GetAnnotations()
	}

	var pricing = n.pricing.Get(luna.BinPackingMode)
	nodeType, _, _, candidateShapes, err := n.findNodeTypeBinPacking(
		uint(len(daemonSets)+1), ShapeProvisioningMsg, pricing, samplePodNodeArch)
	if err != nil {
		n.nodeNoAddRequestEvent(podsToConsiderInThisRun, podReferences, err.Error())
		return fmt.Errorf("cannot find a binpacked shape for all the unschedulable pods; err = %s", err)
	}

	nodeCount := n.getNodeCount(hostSpread, podsToConsiderInThisRun, daemonSets, nodeType)
	if nodeCount < nodesNeeded {
		nodeCount = nodesNeeded
	}

	// check if total GPU limit is not violated
	checker := n.newGPULimitChecker()
	gpuLimit := checker.check(nodeType.Gpu, nodeCount, scaleRequests)
	if gpuLimit.exceeded {
		gpuLimitMsg := checker.message(gpuLimit)
		n.nodeNoAddRequestEvent(podsToConsiderInThisRun, podReferences, gpuLimitMsg)
		logger.Warningf(gpuLimitMsg)
		return nil
	}
	nodeCount = gpuLimit.count

	nodePoolName := n.sd.appName
	nodeType.PoolName = nodePoolName
	scaleRequest := cloudprovider.NewScaleRequest(
		nodeCount,
		cloudprovider.RequestStatusPlanned,
		n.getMaxPodsPerNode(luna.BinPackingMode),
		samplePodAnnotations,
	)
	scaleRequest.NodeType = *nodeType
	scaleRequest.CandidateShapes = candidateShapes
	scaleRequest.Pods = podReferences
	scaleRequest.NodeTaints = n.nodeTaints
	scaleRequest.Pricing = n.pricing.Get(luna.BinPackingMode)
	scaleRequest.ZoneAffinity = zoneAffinity
	scaleRequest.ZoneSpread = n.zoneSpreadActive(nodePoolName, zoneSpread, zoneAffinity)
	scaleRequest.NodeDestinationId = ""
	scaleRequest.AKSPodSubnet = n.binPacking.AKSPodSubnet
	scaleRequest.IsBinSelect = false
	scaleRequest.GPUTimeSlices = n.NvidiaGPUTimeSlices
	scaleRequests[nodePoolName] = scaleRequest

	return nil
}
