// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package oci

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"strings"
	"unicode"

	"github.com/oracle/oci-go-sdk/v65/common"
	"github.com/oracle/oci-go-sdk/v65/containerengine"
	"github.com/oracle/oci-go-sdk/v65/core"
	"github.com/oracle/oci-go-sdk/v65/identity"
	apiv1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/rand"
	client "k8s.io/client-go/kubernetes"
	corelisters "k8s.io/client-go/listers/core/v1"
	"k8s.io/klog/v2"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/elotl-luna/elotl-luna/pkg/kubernetes"
)

type CloudProviderOci struct {
	OciClient
	availableComputeShapes   map[string]struct{}
	clusterId                string
	compartmentId            string
	nodeTags                 map[string]string
	podNetworkOptions        []containerengine.ClusterPodNetworkOptionDetails
	lunaNodeMgmtKey          string
	lunaNodeSelectKey        string
	lunaNodeBPGroupKey       string
	nodePoolNameKey          string
	kubernetesVersion        string
	binSelectMaxPodsPerNode  uint
	binPackingMaxPodsPerNode uint
	binPackingKeepNodeType   bool
	nodeLister               corelisters.NodeLister
	kubeClient               *client.Clientset
}

func NewCloudProviderOci(
	ctx context.Context,
	ociConfigProvider common.ConfigurationProvider,
	clusterId string,
	nodeTags map[string]string,
	lunaNodeMgmtKey string,
	lunaNodeSelectKey string,
	lunaNodeBPGroupKey string,
	nodePoolNameKey string,
	binPackingKeepNodeType bool,
	nodeLister corelisters.NodeLister,
	kubeClient *client.Clientset,
	options *Options,
) (*CloudProviderOci, error) {
	ociClient := NewOciClient(ociConfigProvider)
	nodePoolOptions, err := ociClient.GetNodePoolOptions(ctx, &clusterId)
	if err != nil {
		klog.Errorf("Unable to get node pool options of the cluster: %s", err)
		return nil, err
	}

	availableComputeShapes := make(map[string]struct{})
	// Not all shapes are available to the cluster.
	for _, shape := range nodePoolOptions.Shapes {
		klog.Infof("Available shape: %s", shape)
		availableComputeShapes[shape] = struct{}{}
	}
	cluster, err := ociClient.GetCluster(ctx, &clusterId)

	if err != nil {
		return nil, err
	}

	return &CloudProviderOci{
		OciClient:              ociClient,
		availableComputeShapes: availableComputeShapes,
		clusterId:              clusterId,
		compartmentId:          *cluster.CompartmentId,
		nodeTags:               nodeTags,
		podNetworkOptions:      cluster.ClusterPodNetworkOptions,
		lunaNodeMgmtKey:        lunaNodeMgmtKey,
		lunaNodeSelectKey:      lunaNodeSelectKey,
		lunaNodeBPGroupKey:     lunaNodeBPGroupKey,
		nodePoolNameKey:        nodePoolNameKey,
		kubernetesVersion:      strings.TrimPrefix(*cluster.KubernetesVersion, "v"),
		binPackingKeepNodeType: binPackingKeepNodeType,
		nodeLister:             nodeLister,
		kubeClient:             kubeClient,
	}, nil
}

func (oci *CloudProviderOci) FindNodeTypesWithSpec(_ context.Context, spec *cloudprovider.NodeTypeSpec, spotRequired bool) []cloudprovider.NodeType {
	// This function is called for bin packing nodes, therefore use binPackingMaxPodsPerNode.
	var maxPods = oci.binPackingMaxPodsPerNode
	return oci.findAvailableNodeTypes(specMatch(spec, spotRequired), spec.Cpu, spec.Memory, maxPods, false)
}

func (oci *CloudProviderOci) FindNodeTypesWithCapacity(_ context.Context, req *cloudprovider.NodeTypeRequirements) []cloudprovider.NodeType {
	// This function is called for bin select nodes, therefore use binSelectMaxPodsPerNode.
	var maxPods = oci.binSelectMaxPodsPerNode
	return oci.findAvailableNodeTypes(requirementsMatch(req), req.Cpu, req.Memory, maxPods, true)
}

type matchFunc func(mcpu int64, mem float64, gpu int64, num uint, spotSupported bool, typeName, familyName, gpuName string) bool

func specMatch(spec *cloudprovider.NodeTypeSpec, spotRequired bool) matchFunc {
	return func(mcpu int64, mem float64, gpu int64, num uint, spotSupported bool, _, _, _ string) bool {
		if spotRequired && !spotSupported {
			return false
		}
		maxGPUs := 0 // 0 -> no maximum set
		return spec.Satisfies(mcpu, mem, gpu, maxGPUs, num)
	}
}

func requirementsMatch(req *cloudprovider.NodeTypeRequirements) matchFunc {
	return func(mcpu int64, mem float64, gpu int64, num uint, spotSupported bool, typeName, familyName, gpuName string) bool {
		OCISysReservedMilliCpu := int64(CalculateSystemReservedCpuMillicores(int(math.Ceil(float64(mcpu) / 1000.0))))
		OCISysReservedMemoryGB := CalculateSystemReservedMemoryInGB(mem)
		return req.Satisfies(
			mcpu-OCISysReservedMilliCpu,
			mem-OCISysReservedMemoryGB,
			gpu, num, typeName, familyName, gpuName, spotSupported)
	}
}

func (oci *CloudProviderOci) findAvailableNodeTypes(
	match matchFunc,
	cpu *resource.Quantity,
	memory *resource.Quantity,
	maxPods uint,
	isBinSelect bool,
) []cloudprovider.NodeType {
	setMaxPodsPerNodeFromVNICs := len(oci.podNetworkOptions) > 0 && isOciVcnNetworking(oci.podNetworkOptions[0])
	allShapes := findInstanceTypes(
		match,
		cpu,
		memory,
		setMaxPodsPerNodeFromVNICs,
		maxPods,
		isBinSelect,
	)
	res := make([]cloudprovider.NodeType, 0)

	for i := range allShapes {
		if _, available := oci.availableComputeShapes[allShapes[i].Shape]; available {
			res = append(res, allShapes[i].NodeType(oci.clusterId))
		}
	}

	return res
}

func (oci *CloudProviderOci) nodeLabelsEqual(
	name string,
	poolLabels []containerengine.KeyValue,
	labels map[string]string,
) bool {
	var n = make(map[string]string)
	for _, kv := range poolLabels {
		var value string
		// oci.nodePoolNameKey is inserted when node pool is created, not expected to match
		if kv.Key == nil || *kv.Key == oci.nodePoolNameKey {
			continue
		}
		if kv.Value != nil {
			value = *kv.Value
		}
		n[*kv.Key] = value
	}
	if !cloudprovider.NodeLabelsMatch(n, labels) {
		klog.V(2).Infof("Node pool %s node labels mismatch", name)
		return false
	}
	return true
}

func nodeShapeMatch(
	nodePool *containerengine.NodePoolSummary, scaleRequest *cloudprovider.ScaleRequest,
) bool {
	if nodePool.NodeShape == nil {
		klog.Warningf("Node pool %s node type mismatch; no existing node shape",
			*nodePool.Name)
		return false
	}

	match := true
	if *nodePool.NodeShape != scaleRequest.NodeType.Name {
		klog.V(2).Infof("Node pool %s node type mismatch; existing %s, new %s",
			*nodePool.Name, *nodePool.NodeShape, scaleRequest.NodeType.Name)
		match = false
	}
	return match
}

func priceTypeMatch(
	nodePool *containerengine.NodePoolSummary, scaleRequest *cloudprovider.ScaleRequest,
) bool {
	match := true
	// When there are multiple nodePool.NodeConfigDetails.PlacementConfigs,
	// they all have the same value for PreemptibleNodeConfig.
	spotNP := (nodePool.NodeConfigDetails != nil) &&
		(len(nodePool.NodeConfigDetails.PlacementConfigs) > 0) &&
		(nodePool.NodeConfigDetails.PlacementConfigs[0].PreemptibleNodeConfig != nil)
	useSpot := scaleRequest.Pricing.Spot() && scaleRequest.NodeType.SpotSupported
	if useSpot != spotNP {
		klog.V(2).Infof("Node pool %s node type useSpot mismatch; existing %v, new %v",
			*nodePool.Name, spotNP, useSpot)
		match = false
	}
	return match
}

// Check if node pool configuration matches request, skipping node shape comparison
func (oci *CloudProviderOci) matchNodePoolConfigSkipNodeShape(
	nodePool *containerengine.NodePoolSummary, scaleRequest *cloudprovider.ScaleRequest,
) bool {
	matchLabels := oci.nodeLabelsEqual(*nodePool.Name, nodePool.InitialNodeLabels, scaleRequest.NodeLabels)
	matchPriceType := priceTypeMatch(nodePool, scaleRequest)
	return matchLabels && matchPriceType
}

func (oci *CloudProviderOci) matchNodePoolConfig(
	nodePool *containerengine.NodePoolSummary, scaleRequest *cloudprovider.ScaleRequest,
) bool {
	matchSkipNodeShape := oci.matchNodePoolConfigSkipNodeShape(nodePool, scaleRequest)
	matchNodeShape := nodeShapeMatch(nodePool, scaleRequest)
	return matchSkipNodeShape && matchNodeShape
}

// Create a node pool name from n that adheres to OCI node pool naming rule of max 32 chars.
// Limit the name to 31 characters, so extra character can be added for bin-pack node pool updates.
func makeNodePoolName(n string) string {
	if len(n) > 31 {
		hasher := fnv.New32()
		_, _ = io.WriteString(hasher, n)
		// This is 8 bytes long
		var h = hex.EncodeToString(hasher.Sum([]byte{}))
		return n[:22] + "-" + h
	} else {
		return n
	}
}

func getLabelsWithoutKey(initialNodeLabels []containerengine.KeyValue, key string) []containerengine.KeyValue {
	newNodeLabels := make([]containerengine.KeyValue, 0)
	for _, nodeLabel := range initialNodeLabels {
		if *nodeLabel.Key != key {
			newNodeLabels = append(newNodeLabels, nodeLabel)
		}
	}
	return newNodeLabels
}

func (oci *CloudProviderOci) DeleteNodeSelectKey(
	ctx context.Context, nodePool containerengine.NodePoolSummary,
) error {
	// Delete lunaNodeSelectKey from the node pool's InitialNodeLabels list.
	newNodeLabels := getLabelsWithoutKey(nodePool.InitialNodeLabels, oci.lunaNodeSelectKey)
	_, err := oci.UpdateNodePoolInitialNodeLabels(ctx, nodePool.Id, newNodeLabels)
	if err != nil {
		return fmt.Errorf("unable to delete node select key from node pool %s: %v",
			*nodePool.Name, err)
	}
	if *nodePool.NodeConfigDetails.Size == 0 {
		return nil
	}

	// Delete lunaNodeSelectKey from each node pool node (not automatic when InitialNodeLabels changed).
	nodeLabelSet := labels.Set(map[string]string{oci.nodePoolNameKey: *nodePool.Name})
	nodeLabelSelector := labels.SelectorFromSet(nodeLabelSet)
	labeledNodes, err := oci.nodeLister.List(nodeLabelSelector)
	if err != nil {
		return fmt.Errorf("unable to get node list for delete node select node pool %s: %v",
			*nodePool.Name, err)
	}
	for _, node := range labeledNodes {
		_, err := kubernetes.RemoveLabelFromNode(ctx, oci.kubeClient, node, oci.lunaNodeSelectKey)
		if err != nil {
			klog.Warningf("Unable to delete node select key from node %s: %v", node.Name, err)
		}
	}
	return nil
}

func isErrNodePoolNotFound(err error) bool {
	return strings.Contains(err.Error(), "Not found: node pool")
}

func isErrNodePoolDeleting(err error) bool {
	return strings.Contains(err.Error(), "cannot update nodepool that is deleted or deleting")
}

//nolint:cyclop
func (oci *CloudProviderOci) getBinPackNodePoolCurrent(
	ctx context.Context, scaleRequest *cloudprovider.ScaleRequest, fullNodePoolName, nodePoolName string,
) (string, *containerengine.NodePoolSummary, error) {
	var nodePool *containerengine.NodePoolSummary
	var err error
	nodePools, err := oci.ListNodePools(ctx, &oci.compartmentId, &oci.clusterId)
	if err != nil {
		return nodePoolName, nodePool, err
	}
	bpNodePoolGroupVal := scaleRequest.NodeLabels[oci.lunaNodeBPGroupKey]
	bpNodePoolNames := make([]string, 0)
	for _, np := range nodePools.Items {
		nodeMgmtKeyVal, found := HasLabelKey(&np, oci.lunaNodeMgmtKey)
		if found && nodeMgmtKeyVal == fullNodePoolName {
			bpNodePoolNames = append(bpNodePoolNames, *np.Name)
			nodeBPGroupKeyVal, _ := HasLabelKey(&np, oci.lunaNodeBPGroupKey)
			nodeSelectKeyVal, found := HasLabelKey(&np, oci.lunaNodeSelectKey)
			if nodeBPGroupKeyVal == bpNodePoolGroupVal &&
				found && nodeSelectKeyVal != "" {
				if nodePool == nil {
					localnp := np
					nodePool = &localnp
				} else {
					klog.Warningf("found >1 bp node pools w/node select key; ignoring %s",
						*np.Name)
				}
			}
		}
	}
	if nodePool != nil {
		npMatchSkipNodeShape := oci.matchNodePoolConfigSkipNodeShape(nodePool, scaleRequest)
		matchNodeShape := nodeShapeMatch(nodePool, scaleRequest)
		if npMatchSkipNodeShape && !matchNodeShape && oci.binPackingKeepNodeType {
			existingNodeType, ok := scaleRequest.CandidateShapes[*nodePool.NodeShape]
			if ok {
				klog.V(2).Infof("using existing bp node pool %s shape %s rather than new shape %s",
					*nodePool.Name, *nodePool.NodeShape, scaleRequest.NodeType.Name)
				matchNodeShape = true
				scaleRequest.NodeType = existingNodeType
			}
		}
		if npMatchSkipNodeShape && matchNodeShape {
			klog.V(3).Infof("existing bp node pool %s config matches new config", *nodePool.Name)
			nodePoolName = *nodePool.Name
			return nodePoolName, nodePool, err
		}
		klog.Warningf("existing bp node pool %s config doesn't match new config; deselecting",
			*nodePool.Name)
		err = oci.DeleteNodeSelectKey(ctx, *nodePool)
		nodePool = nil
		if err == nil {
			nodePoolName, err = cloudprovider.MakeNewBpNodePoolName(nodePoolName, "%s%s",
				bpNodePoolNames)
		}
		return nodePoolName, nodePool, err
	}

	if len(bpNodePoolNames) > 0 {
		nodePoolName, err = cloudprovider.MakeNewBpNodePoolName(nodePoolName, "%s%s", bpNodePoolNames)
	}
	// else no bin packing node pool currently exists; will be created with default name

	return nodePoolName, nodePool, err
}

// Return the node pool (if any) currently associated w/the specified nodePoolName and scaleRequest.
// For a bin-select node pool, this is the node pool fetched directly via its name if it exists.
// For a bin-pack node pool, which can have multiple active instances if the np config has changed &
// has pods in older instances, the node pool labeled with the NodePoolSelectKey is considered if any.
// If its config matches the latest desired configuration, that np is returned.  If its config does
// not, the NodePoolSelectKey is removed from that np (and all of its existing nodes) and a new np
// name to be created is returned.
func (oci *CloudProviderOci) getNodePoolCurrent(
	ctx context.Context, scaleRequest *cloudprovider.ScaleRequest, fullNodePoolName string,
) (string, *containerengine.NodePoolSummary, error) {
	nodePoolName := makeNodePoolName(fullNodePoolName)

	var nodePool *containerengine.NodePoolSummary
	var err error
	if scaleRequest.IsBinSelect {
		nodePool, err = oci.ListNodePool(ctx, &oci.compartmentId, &oci.clusterId, &nodePoolName)
		if err != nil {
			if isErrNodePoolNotFound(err) {
				err = nil // ignore error if node pool doesn't exist (must be created)
			}
			nodePool = nil
		} else if nodePool != nil &&
			(!nodeShapeMatch(nodePool, scaleRequest) || !priceTypeMatch(nodePool, scaleRequest)) {
			klog.V(3).Infof("existing node pool %s node shape or price type mismatch; creating new node pool",
				nodePoolName)
			nodePool = nil
			nodePoolName = makeNodePoolName(fullNodePoolName + rand.String(4))
		}
		klog.V(3).Infof("getNodePoolCurrent: bin select node pool request %s mapped to %s",
			fullNodePoolName, nodePoolName)
		return nodePoolName, nodePool, err
	}

	// bin-pack
	klog.V(3).Infof("getNodePoolCurrent: bin pack node pool request %s", fullNodePoolName)
	return oci.getBinPackNodePoolCurrent(ctx, scaleRequest, fullNodePoolName, nodePoolName)
}

func (oci *CloudProviderOci) getShapeInfo(
	ctx context.Context,
	nodeType *cloudprovider.NodeType,
) (*string, float32, float32, string, error) {
	processorType := processorTypes[nodeType.Name]
	ocpus := float32(vcpuToOcpu(nodeType.Cpu, processorType))
	memoryInGBs := float32(nodeType.Memory)
	shapeName := nodeType.Name

	imageId, err := oci.findImageId(
		ctx,
		processorType,
		nodeType.Gpu > 0,
	)
	return imageId, ocpus, memoryInGBs, shapeName, err
}

func (oci *CloudProviderOci) ScaleUpNodePool(
	ctx context.Context,
	scaleRequest *cloudprovider.ScaleRequest,
	nodePoolName string,
) (*string, error) {
	nodePoolName, nodePool, err := oci.getNodePoolCurrent(ctx, scaleRequest, nodePoolName)
	scaleRequest.NodeType.PoolName = nodePoolName // passed on scaling error call to ScaleDownNodePool

	if err != nil {
		return nil, err
	}

	if nodePool == nil {
		klog.Infof("Node pool %s does not exist, creating a new one", nodePoolName)
		cluster, err := oci.GetCluster(ctx, &oci.clusterId)
		if err != nil {
			return nil, err
		}

		subnets, err := oci.ListSubnets(ctx, &oci.compartmentId, cluster.VcnId)
		if err != nil {
			return nil, err
		}

		ads, err := oci.ListAvailabilityDomains(ctx, &oci.compartmentId)

		if err != nil {
			return nil, err
		}

		useSpot := scaleRequest.Pricing.Spot() && scaleRequest.NodeType.SpotSupported
		placementConfigs := buildPlacementConfigs(subnets, ads, useSpot)
		regionalPrivateSubnetIds := getRegionalPrivateSubnets(subnets)

		imageId, ocpus, memoryInGBs, shapeName, err := oci.getShapeInfo(
			ctx, &scaleRequest.NodeType,
		)
		if err != nil {
			return nil, err
		}

		labels := []containerengine.KeyValue{
			{Key: common.String(oci.nodePoolNameKey), Value: &nodePoolName},
		}
		for k, v := range scaleRequest.NodeLabels {
			labels = append(labels, containerengine.KeyValue{
				Key:   common.String(k),
				Value: common.String(v),
			})
		}

		return oci.CreateNodePool(
			ctx,
			cluster,
			&nodePoolName,
			&shapeName,
			imageId,
			scaleRequest.NumNodes,
			&ocpus,
			&memoryInGBs,
			labels,
			placementConfigs,
			oci.nodeTags,
			regionalPrivateSubnetIds,
			scaleRequest.MaxPods,
			useSpot,
		)
	}

	// Similar to GCP, nodeLabels can be set only once, on nodepool creation, so we need to modify scaleRequest here,
	// because setting scaleRequest.InternalId won't be added to the node when we resize an existing nodepool.
	// We reuse the value from the node.elotl.co/scale-request-id label on the existing node pool.
	if val, found := HasLabelKey(nodePool, cloudprovider.ScaleRequestNodeLabelKey); found {
		scaleRequest.InternalId = val
		klog.V(3).Infof("Setting scaleRequest.InternalId to %s from existing nodepool %s", val, nodePoolName)
	}

	targetSize := scaleRequest.NumNodes + *nodePool.NodeConfigDetails.Size
	klog.Infof("Node pool %s already exists, scaling up. Old size: %d. New size: %d.",
		nodePoolName, *nodePool.NodeConfigDetails.Size, targetSize)
	return oci.UpdateNodePoolTargetSize(ctx, nodePool.Id, &targetSize)
}

// Called when scale up fails, to allow cloudprovider-specific code to reset the node pool node count
// back down to match the actual node count.
func (oci *CloudProviderOci) ScaleDownNodePool(
	ctx context.Context,
	nodePoolName string,
	scaleUpError *cloudprovider.ScaleUpError,
) error {
	nodePool, err := oci.ListNodePool(ctx, &oci.compartmentId, &oci.clusterId, &nodePoolName)

	if err != nil {
		return err
	}

	if nodePool != nil {
		targetSize := *nodePool.NodeConfigDetails.Size - scaleUpError.NumFailedNodes
		klog.Infof("Scaling down nodepool %s. Old size: %d. New size: %d.", nodePoolName, *nodePool.NodeConfigDetails.Size, targetSize)
		_, err = oci.UpdateNodePoolTargetSize(ctx, nodePool.Id, &targetSize)
		return err
	}
	return fmt.Errorf("unable to find nodepool %s", nodePoolName)
}

func (oci *CloudProviderOci) GetScaleUpRequestStatus(ctx context.Context, requestId *string) (cloudprovider.RequestStatus, *cloudprovider.ScaleUpError, error) {
	if workRequest, err := oci.GetWorkRequest(ctx, requestId); err != nil {
		klog.Error(err)
		return cloudprovider.RequestStatusUnknown, nil, err
	} else {
		switch workRequest.Status {
		case containerengine.WorkRequestStatusInProgress, containerengine.WorkRequestStatusAccepted, containerengine.WorkRequestStatusCanceling:
			return cloudprovider.RequestStatusInProgress, nil, nil
		case containerengine.WorkRequestStatusCanceled:
			return cloudprovider.RequestStatusCanceled, nil, nil
		case containerengine.WorkRequestStatusSucceeded:
			return cloudprovider.RequestStatusSucceeded, nil, nil
		case containerengine.WorkRequestStatusFailed:
			logs, err := oci.ListWorkRequestLogs(ctx, workRequest.CompartmentId, requestId)
			if err != nil {
				return cloudprovider.RequestStatusFailed, nil, nil
			}
			return cloudprovider.RequestStatusFailed, oci.parseScaleUpError(logs), nil
		default:
			return cloudprovider.RequestStatusUnknown, nil, fmt.Errorf("unrecognized status %s", workRequest.Status)
		}
	}
}

func (oci *CloudProviderOci) findImageId(
	ctx context.Context,
	processorType ProcessorType,
	findGpuImage bool,
) (*string, error) {
	nodePoolOptions, err := oci.GetNodePoolOptions(ctx, &oci.clusterId)
	if err != nil {
		return nil, err
	}

	for _, source := range nodePoolOptions.Sources {
		sourceViaImageOption, _ := source.(containerengine.NodeSourceViaImageOption)

		if !strings.HasPrefix(*sourceViaImageOption.SourceName, "Oracle-Linux") {
			continue
		}
		releaseString := fmt.Sprintf("-OKE-%s-", oci.kubernetesVersion)
		if !strings.Contains(*sourceViaImageOption.SourceName, releaseString) {
			klog.V(4).Infof("findImageId eliminating %s because it does not contain %s",
				*sourceViaImageOption.SourceName, releaseString)
			continue
		}

		isGpuImage := strings.Contains(*sourceViaImageOption.SourceName, "-GPU-")
		isArmImage := strings.Contains(*sourceViaImageOption.SourceName, "-aarch64-")

		if findGpuImage {
			if isGpuImage {
				// TODO: right now all GPU shapes' CPU processor are Intel. In the future we might need to choose different images for Intel & AMD
				klog.Infof("findImageId chose %v", sourceViaImageOption)
				return sourceViaImageOption.ImageId, nil
			} else {
				continue
			}
		} else if !isGpuImage {
			if isArmImage {
				if isARMProcessor(processorType) {
					klog.Infof("findImageId chose %v", sourceViaImageOption)
					return sourceViaImageOption.ImageId, nil
				} else {
					continue
				}
			} else {
				klog.Infof("findImageId chose %v", sourceViaImageOption)
				return sourceViaImageOption.ImageId, nil
			}
		}
	}

	return nil, errors.New("cannot find appropriate image id")
}

func (oci *CloudProviderOci) parseScaleUpError(logs []containerengine.WorkRequestLogEntry) *cloudprovider.ScaleUpError {
	var numFailedNodes = 0
	var failureReason cloudprovider.ErrorCode
	subnet := ""
	for _, log := range logs {
		msg := *log.Message
		if strings.HasPrefix(msg, "Node creation failure") ||
			strings.HasPrefix(msg, "Node launch failure") ||
			strings.HasPrefix(msg, "Expected node") {
			numFailedNodes += 1
			switch {
			case strings.Contains(msg, "(500, InternalError, false) Out of host capacity"):
				failureReason = cloudprovider.NodeCreationErrorOutOfCapacity
			case strings.Contains(msg, "(400, LimitExceeded, false)"):
				failureReason = cloudprovider.NodeCreationErrorLimitExceeded
			case strings.Contains(msg, "to be ACTIVE but TERMINATING"):
				failureReason = cloudprovider.NodeCreationErrorInsufficientFreeAddresses
				subnet = oci.clusterId // TODO: track free address issue wrt specific subnet
			default:
				klog.Errorf("Unrecognized parseScaleUpError node log message: %s", msg)
			}
		} else {
			klog.Warningf("Unrecognized parseScaleUpError log message: %s", msg)
		}
	}

	return &cloudprovider.ScaleUpError{
		Code:           failureReason,
		NumFailedNodes: numFailedNodes,
		Subnet:         subnet,
	}
}

func getRegionalPrivateSubnets(subnets []core.Subnet) []string {
	subnetIds := make([]string, 0)
	for _, subnet := range subnets {
		if *subnet.ProhibitPublicIpOnVnic && subnet.AvailabilityDomain == nil && subnet.Id != nil {
			subnetIds = append(subnetIds, *subnet.Id)
		}
	}
	return subnetIds
}

func buildPlacementConfigs(
	subnets []core.Subnet, ads []identity.AvailabilityDomain, useSpot bool,
) []containerengine.NodePoolPlacementConfigDetails {
	var placementConfigs []containerengine.NodePoolPlacementConfigDetails

	var preemptionConfig *containerengine.PreemptibleNodeConfigDetails
	if useSpot {
		// Non-null preemptionConfig -> spot instance
		preemptionConfig = &containerengine.PreemptibleNodeConfigDetails{
			PreemptionAction: containerengine.TerminatePreemptionAction{IsPreserveBootVolume: common.Bool(false)},
		}
	}

	for _, subnet := range subnets {
		for _, ad := range ads {
			if subnetUsable(subnet, ad) {
				placementConfigs = append(placementConfigs, containerengine.NodePoolPlacementConfigDetails{
					AvailabilityDomain:    ad.Name,
					SubnetId:              subnet.Id,
					PreemptibleNodeConfig: preemptionConfig,
				})
			}
		}

	}
	return placementConfigs
}

// subnet is usable on an availability domain when both the following two conditions are met
// 1. it's a private subnet
// 2. it's a regional subnet or it's the subnet of the passing availability domain
func subnetUsable(subnet core.Subnet, ad identity.AvailabilityDomain) bool {
	return *subnet.ProhibitPublicIpOnVnic && (subnet.AvailabilityDomain == nil || (ad.Name != nil && *ad.Name == *subnet.AvailabilityDomain))
}

func (oci *CloudProviderOci) TerminateNode(ctx context.Context, node *apiv1.Node) error {
	nodePoolName := node.GetLabels()[oci.nodePoolNameKey]
	nodePool, err := oci.ListNodePool(ctx, &oci.compartmentId, &oci.clusterId, &nodePoolName)
	if err != nil {
		return err
	}
	if nodePool == nil {
		return fmt.Errorf("unable to find nodepool %s", nodePoolName)
	}
	err = oci.DeleteNode(ctx, &node.Spec.ProviderID, nodePool.Id)
	if err != nil && isErrNodePoolDeleting(err) {
		return nil
	}
	return err
}

// K8s node has non-zero DeletionTimestamp & luna finalizer; check if cloud instance is terminated
func (oci *CloudProviderOci) IsCloudInstanceTerminated(ctx context.Context, node *apiv1.Node) bool {
	instResponse, err := oci.GetInstance(ctx, &node.Spec.ProviderID)
	if err != nil {
		if apierrors.IsNotFound(err) {
			return true
		}
		klog.Errorf("Error getting instance for node %s to check if cloud instance is terminated: %s", node.Name, err)
	} else {
		klog.V(3).Infof("IsCloudInstanceTerminated: node %s is currently in state %s", node.Name, instResponse.LifecycleState)
		if instResponse.LifecycleState == core.InstanceLifecycleStateTerminating ||
			instResponse.LifecycleState == core.InstanceLifecycleStateTerminated {
			return true
		}
	}
	return false
}

func (c *CloudProviderOci) IsNodeNeededForZoneSpread(
	ctx context.Context, node *apiv1.Node, unneededNodes []*apiv1.Node, minNodeCountPerZone uint,
) bool {
	return false // zone spread not supported by Luna on OCI
}

// Zone spread not supported by Luna on OCI
func (c *CloudProviderOci) MaintainMinNodesForZoneSpread(
	ctx context.Context,
	scaleRequests map[string]*cloudprovider.ScaleRequest,
	minNodeCountPerZone uint,
	appName string,
	nodeTaints []apiv1.Taint,
	maxPods uint,
) {
}

// https://docs.oracle.com/en-us/iaas/Content/Compute/References/computeshapes.htm
func shapeFamily(name string) string {
	var s = strings.TrimPrefix(name, "VM.")
	if strings.HasSuffix(s, ".Flex") {
		return s
	}
	// Remove the ".1234" suffix to get the family
	return strings.TrimRight(strings.TrimRightFunc(s, unicode.IsNumber), ".")
}

func (o *CloudProviderOci) IsFamily(name string, family string) bool {
	return shapeFamily(name) == family
}
