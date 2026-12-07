// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"
	"encoding/hex"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"regexp"
	"strings"
	"unicode"

	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/containerservice/armcontainerservice/v9"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	apiv1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/rand"
	"k8s.io/klog/v2"
)

const (
	defaultMaxPodsPerNodeKubenet = 110
	defaultMaxPodsPerNodeCNI     = 250
)

type CloudProviderAzure struct {
	shapesProvider                     ShapesProvider
	azureClient                        AzureClient
	reuseBinSelectNodes                bool
	binPackingKeepNodeType             bool
	enableNodePublicIP                 bool
	networkPlugin                      armcontainerservice.NetworkPlugin
	nodeTags                           map[string]string
	opportunisticEphemeralOSDiskSizeGB int32
	enableUltraSSD                     *bool
	KubeletDiskType                    *armcontainerservice.KubeletDiskType
	osDiskSizeGB                       *int32
	osDiskType                         *armcontainerservice.OSDiskType
	enableArtifactStreaming            *bool
}

func NewCloudProviderAzure(
	ctx context.Context,
	clusterName,
	lunaNodeMgmtKey,
	lunaNodeSelectKey,
	lunaNodeBPGroupKey string,
	reuseBinSelectNodes bool,
	binPackingKeepNodeType bool,
	options *Options,
	nodeTags map[string]string,
) (*CloudProviderAzure, error) {

	pricingList, err := GetPricelist(options.Location)
	if err != nil {
		return nil, err
	}

	azureClient, err := NewAzureClient(
		options.SubscriptionId,
		options.ResourceGroupName,
		clusterName,
		lunaNodeMgmtKey,
		lunaNodeSelectKey,
		lunaNodeBPGroupKey,
	)
	if err != nil {
		return nil, err
	}

	err = azureClient.GetSystemNetworkSubnets(ctx)
	if err != nil {
		return nil, err
	}
	clusterInfo, err := azureClient.GetCluster(ctx)
	if err != nil {
		return nil, err
	}
	networkPlugin := armcontainerservice.NetworkPluginKubenet // default
	if clusterInfo.Properties != nil &&
		clusterInfo.Properties.NetworkProfile != nil &&
		clusterInfo.Properties.NetworkProfile.NetworkPlugin != nil {
		networkPlugin = *clusterInfo.Properties.NetworkProfile.NetworkPlugin
	}

	allShapes, err := azureClient.GetVirtualMachinesResourceSkus(ctx, options.Location)
	if err != nil {
		return nil, err
	}

	var (
		kubeletDiskType *armcontainerservice.KubeletDiskType
		osDiskType      *armcontainerservice.OSDiskType
	)
	k := armcontainerservice.KubeletDiskType("OS") // default value
	if !options.KubeletDiskType.Empty() {
		k = armcontainerservice.KubeletDiskType(options.KubeletDiskType)
	}
	kubeletDiskType = &k
	if !options.OSDiskType.Empty() {
		var o = armcontainerservice.OSDiskType(options.OSDiskType)
		osDiskType = &o
	}
	const osDiskSizeGBDeprecated = 30
	if options.OpportunisticEphemeralOSDiskSizeGB == 0 &&
		options.UseEphemeralOsDisk {
		klog.Warningf(
			"useEphemeralOsDisk is enabled. Setting opportunisticEphemeralOSDiskSizeGB to %d",
			osDiskSizeGBDeprecated,
		)
		options.OpportunisticEphemeralOSDiskSizeGB = osDiskSizeGBDeprecated
	}

	shapesProvider := NewShapesProvider(allShapes, pricingList)

	return &CloudProviderAzure{
		shapesProvider:                     *shapesProvider,
		azureClient:                        *azureClient,
		reuseBinSelectNodes:                reuseBinSelectNodes,
		binPackingKeepNodeType:             binPackingKeepNodeType,
		enableNodePublicIP:                 options.EnableNodePublicIP,
		networkPlugin:                      networkPlugin,
		nodeTags:                           nodeTags,
		enableUltraSSD:                     options.EnableUltraSSD,
		KubeletDiskType:                    kubeletDiskType,
		osDiskSizeGB:                       options.OSDiskSizeGB,
		osDiskType:                         osDiskType,
		opportunisticEphemeralOSDiskSizeGB: options.OpportunisticEphemeralOSDiskSizeGB,
		enableArtifactStreaming:            options.EnableArtifactStreaming,
	}, nil
}

func (az *CloudProviderAzure) getShapesAsNodeTypes(allShapes []ComputeShapeAzure) []cloudprovider.NodeType {
	res := make([]cloudprovider.NodeType, len(allShapes))
	for i := range allShapes {
		shape := &allShapes[i]
		res[i] = shape.NodeType(az.azureClient.ResourceName)
	}
	return res
}

func (az *CloudProviderAzure) findInstanceTypesSpec(ctx context.Context, requirements cloudprovider.NodeTypeSpec, spotRequired bool) []cloudprovider.NodeType {
	allShapes := az.shapesProvider.FindInstanceTypes(
		int(requirements.Cpu.MilliValue()),
		int(math.Ceil(float64(requirements.Memory.Value())/cloudprovider.BytesPerGiga)),
		int(requirements.GPU.Value()),
		requirements.GPUSlices,
		requirements.NumPods,
		spotRequired,
	)
	return az.getShapesAsNodeTypes(allShapes)
}

func (az *CloudProviderAzure) findInstanceTypesCapacity(ctx context.Context, req *cloudprovider.NodeTypeRequirements) []cloudprovider.NodeType {
	allShapes := az.shapesProvider.FindInstanceTypesCapacity(req)
	return az.getShapesAsNodeTypes(allShapes)
}

// Called when scale up fails, to allow cloudprovider-specific code to reset the node pool node count
// back down to match the actual node count.  This is a no-op on Azure, which automatically resets a node
// pool's node count on allocation failure.
func (az *CloudProviderAzure) ScaleDownNodePool(
	ctx context.Context,
	nodePoolName string,
	scaleUpError *cloudprovider.ScaleUpError,
) error {
	return nil
}

func (az *CloudProviderAzure) FindNodeTypesWithCapacity(ctx context.Context, req *cloudprovider.NodeTypeRequirements) []cloudprovider.NodeType {
	klog.V(4).Infof("In Azure FindNodeTypesWithCapacity: %v", req)
	return az.findInstanceTypesCapacity(ctx, req)
}

func (az *CloudProviderAzure) FindNodeTypesWithSpec(ctx context.Context, spec *cloudprovider.NodeTypeSpec, spotRequired bool) []cloudprovider.NodeType {
	klog.V(4).Infof("In Azure FindNodeTypesWithSpec: %v", spec)
	return az.findInstanceTypesSpec(ctx, *spec, spotRequired)
}

func (az *CloudProviderAzure) isErrNodePoolNotFound(err error) bool {
	return strings.Contains(err.Error(), "Could not find the agentpool")
}

func (az *CloudProviderAzure) isErrVMNotFound(err error) bool {
	return strings.Contains(err.Error(), "was not found") ||
		strings.Contains(err.Error(), "could not be found")
}

func (az *CloudProviderAzure) GetScaleUpRequestStatus(ctx context.Context, requestId *string) (cloudprovider.RequestStatus, *cloudprovider.ScaleUpError, error) {
	klog.V(4).Infof("In Azure GetScaleUpRequestStatus: %v", *requestId)
	// Note: not making these ScaleUpError variables global, since caller may update spot field for a particular request status.
	quotaScaleUpError := cloudprovider.ScaleUpError{Code: cloudprovider.NodeCreationErrorLimitExceeded, NumFailedNodes: 1}
	capacityScaleUpError := cloudprovider.ScaleUpError{Code: cloudprovider.NodeCreationErrorOutOfCapacity, NumFailedNodes: 1}
	if *requestId == AzureErrorInsufficientQuotaToSatisfyRequest {
		return cloudprovider.RequestStatusFailed, &quotaScaleUpError, nil
	}
	if *requestId == AzureErrorInsufficientCapacityToSatisfyRequest {
		return cloudprovider.RequestStatusFailed, &capacityScaleUpError, nil
	}
	poller := az.azureClient.RequestMap[*requestId]
	if poller == nil {
		klog.Errorf("unable to look up poller (not persistent across Luna restarts) for request id: %s", *requestId)
		return cloudprovider.RequestStatusFailed, nil, nil
	}
	_, err := poller.Poll(ctx)
	if err != nil {
		klog.Errorf("error %s returned when using poller to check request id: %s", err, *requestId)
		return cloudprovider.RequestStatusFailed, nil, nil
	}
	if !poller.Done() {
		return cloudprovider.RequestStatusInProgress, nil, nil
	}
	nodePool, err := poller.Result(ctx)
	if err != nil {
		if IsQuotaExceededError(err.Error()) {
			return cloudprovider.RequestStatusFailed, &quotaScaleUpError, nil
		}
		if IsCapacityExceededError(err.Error()) {
			return cloudprovider.RequestStatusFailed, &capacityScaleUpError, nil
		}
		klog.Errorf("poller returned error result %s for request id: %s", err, *requestId)
		return cloudprovider.RequestStatusFailed, nil, nil
	}
	if nodePool.Properties.ProvisioningState != nil && *nodePool.Properties.ProvisioningState == "Failed" {
		return cloudprovider.RequestStatusFailed, &quotaScaleUpError, nil
	}
	return cloudprovider.RequestStatusSucceeded, nil, nil
}

// Create a node pool name from nodePoolName that adheres to AZURE node pool naming rules.
// Can only contain lower-case alphanumeric chars with max length of 12
// https://learn.microsoft.com/en-us/azure/aks/use-multiple-node-pools
// This code limits the length to 11 characters to allow room for suffix "#"
// for bin-pack node pool versioning.
func makeNodePoolName(nodePoolName string) string {
	if len(nodePoolName) > 11 {
		hasher := fnv.New32()
		_, _ = io.WriteString(hasher, nodePoolName)
		// This is 8 bytes long
		var h = hex.EncodeToString(hasher.Sum([]byte{}))
		nodePoolName = nodePoolName[:3] + h
	}
	r := strings.NewReplacer("-", "x", "_", "y")
	nodePoolName = strings.ToLower(r.Replace(nodePoolName))
	return nodePoolName
}

func (az *CloudProviderAzure) getMaxPods(m uint) *int32 {
	var x = int32(m)
	if m == 0 {
		if az.networkPlugin == armcontainerservice.NetworkPluginKubenet {
			x = int32(defaultMaxPodsPerNodeKubenet)
		} else {
			x = int32(defaultMaxPodsPerNodeCNI)
		}
	}
	return &x
}

func (az *CloudProviderAzure) getBpNodeGroupKeyVal(np armcontainerservice.AgentPool) string {
	bpNodeGroupKeyVal, foundBPG := np.Properties.NodeLabels[az.azureClient.LunaNodeBPGroupKey]
	if !foundBPG {
		return ""
	}
	return *bpNodeGroupKeyVal
}

// Return the node pool (if any) currently associated w/the specified nodePoolName and scaleRequest.
// For a bin-select node pool, this is the node pool fetched directly via its name if it exists.
// For a bin-pack node pool, which can have multiple active instances if the np config has changed &
// has pods in older instances, the node pool labeled with the NodePoolSelectKey is considered if any.
// If its config matches the latest desired configuration, that np is returned.  If its config does
// not, the NodePoolSelectKey is removed from that np and a new np name to be created is returned.
//
//nolint:cyclop
func (az *CloudProviderAzure) getNodePoolCurrent(
	ctx context.Context,
	scaleRequest *cloudprovider.ScaleRequest,
	fullNodePoolName string,
	useSpot bool,
) (string, *armcontainerservice.AgentPool, error) {
	nodePoolName := makeNodePoolName(fullNodePoolName)

	var nodePool *armcontainerservice.AgentPool
	var err error
	if scaleRequest.IsBinSelect {
		nodePool, err = az.azureClient.GetNodePool(ctx, nodePoolName)
		if err != nil {
			if az.isErrNodePoolNotFound(err) {
				err = nil // ignore error if node pool doesn't exist (must be created)
			}
			nodePool = nil
		} else if nodePool != nil &&
			(!nodeTypeMatch(nodePool, scaleRequest.NodeType.Name) ||
				!priceTypeMatch(nodePool, scaleRequest.NodeType.Name, useSpot)) {
			klog.V(3).Infof("existing node pool %s node type or price type mismatch; creating new node pool",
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
	nodePools, err := az.azureClient.GetNodePools(ctx)
	if err != nil {
		return nodePoolName, nodePool, err
	}
	bpNodePoolGroupVal := scaleRequest.NodeLabels[az.azureClient.LunaNodeBPGroupKey]
	bpNodePoolNames := make([]string, 0)
	for _, np := range nodePools {
		nodeMgmtKeyVal, found := np.Properties.NodeLabels[az.azureClient.LunaNodeMgmtKey]
		if found && *nodeMgmtKeyVal == fullNodePoolName {
			bpNodePoolNames = append(bpNodePoolNames, *np.Name)
			bpNodeGroupKeyVal := az.getBpNodeGroupKeyVal(np)
			nodeSelectKeyVal, foundNS := np.Properties.NodeLabels[az.azureClient.LunaNodeSelectKey]
			if (bpNodeGroupKeyVal == bpNodePoolGroupVal) && (foundNS && *nodeSelectKeyVal != "") {
				localnp := np
				nodePool = &localnp
			}
		}
	}
	if nodePool != nil {
		osDiskType, osDiskSizeGB, err := az.getOSDiskValues(scaleRequest.NodeType.Name)
		if err != nil {
			return nodePoolName, nil, err
		}
		npMatchSkipNodeType := matchNodePoolConfigSkipNodeType(
			nodePool,
			scaleRequest.NodeType.Name,
			scaleRequest.NodeLabels,
			scaleRequest.NodeTaints,
			az.getMaxPods(scaleRequest.MaxPods),
			az.enableUltraSSD,
			az.KubeletDiskType,
			osDiskSizeGB,
			osDiskType,
			az.enableArtifactStreaming,
			useSpot,
		)
		matchNodeType := nodeTypeMatch(nodePool, scaleRequest.NodeType.Name)
		if npMatchSkipNodeType && !matchNodeType && az.binPackingKeepNodeType {
			existingNodeType, ok := scaleRequest.CandidateShapes[*nodePool.Properties.VMSize]
			if ok {
				klog.V(2).Infof("using existing bp node pool %s shape %s rather than new shape %s",
					*nodePool.Name, *nodePool.Properties.VMSize, scaleRequest.NodeType.Name)
				matchNodeType = true
				scaleRequest.NodeType = existingNodeType
			}
		}
		if npMatchSkipNodeType && matchNodeType {
			klog.V(3).Infof("existing bp node pool %s config matches new config", *nodePool.Name)
			nodePoolName = *nodePool.Name
			// GetNodePools can return stale value for count field; get fresh version with GetNodePool.
			nodePool, err = az.azureClient.GetNodePool(ctx, nodePoolName)
			return nodePoolName, nodePool, err
		}
		klog.Warningf("existing bp node pool %s config doesn't match new config; deselecting",
			*nodePool.Name)
		err = az.azureClient.DeleteNodePoolSelectKey(ctx, *nodePool)
		nodePool = nil
		if err == nil {
			nodePoolName, err = cloudprovider.MakeNewBpNodePoolName(nodePoolName, "%s%s", bpNodePoolNames)
		}
		return nodePoolName, nodePool, err
	}

	if len(bpNodePoolNames) > 0 {
		nodePoolName, err = cloudprovider.MakeNewBpNodePoolName(nodePoolName, "%s%s", bpNodePoolNames)
	}
	// else no bin packing node pool currently exists; will be created with default name

	return nodePoolName, nodePool, err
}

// Similar to GCP, nodeLabels can be set only once, on nodepool creation, so we need to modify scaleRequest here,
// because setting scaleRequest.InternalId won't be added to the node when we resize an existing nodepool.
// We reuse the value from the node.elotl.co/scale-request-id label on the existing node pool.
func resetScaleRequestInternalIdToExisting(
	nodePool *armcontainerservice.AgentPool,
	scaleRequest *cloudprovider.ScaleRequest,
	nodePoolName string) {
	if val, found := nodePool.Properties.NodeLabels[cloudprovider.ScaleRequestNodeLabelKey]; found {
		scaleRequest.InternalId = *val
		klog.V(3).Infof("Setting scaleRequest.InternalId to %s from existing nodepool %s", *val, nodePoolName)
	}
}

func (az *CloudProviderAzure) ScaleUpNodePool(
	ctx context.Context,
	scaleRequest *cloudprovider.ScaleRequest,
	fullNodePoolName string,
) (*string, error) {
	klog.V(4).Infof("In Azure ScaleUpNodePool: %v", scaleRequest)

	numNodes := int32(scaleRequest.NumNodes)

	useSpot := scaleRequest.Pricing.Spot() && scaleRequest.NodeType.SpotSupported

	nodePoolName, nodePool, err := az.getNodePoolCurrent(ctx, scaleRequest, fullNodePoolName, useSpot)
	scaleRequest.NodeType.PoolName = nodePoolName // passed on scaling error call to ScaleDownNodePool
	klog.V(2).Infof("ScaleUpNodePool: node pool request name %s mapped to azure node pool name %s",
		fullNodePoolName, nodePoolName)

	if err != nil {
		return nil, err
	}

	if nodePool == nil {
		var osDiskType, osDiskSizeGB, err = az.getOSDiskValues(scaleRequest.NodeType.Name)
		if err != nil {
			return nil, err
		}

		return az.azureClient.CreateNodePool(
			ctx,
			nodePoolName,
			&numNodes,
			scaleRequest.NodeType.Name,
			scaleRequest.NodeLabels,
			scaleRequest.NodeTaints,
			scaleRequest.AKSPodSubnet,
			useSpot,
			az.reuseBinSelectNodes,
			az.enableNodePublicIP,
			scaleRequest.NodeDestinationId,
			az.getMaxPods(scaleRequest.MaxPods),
			az.nodeTags,
			az.enableUltraSSD,
			az.KubeletDiskType,
			osDiskSizeGB,
			osDiskType,
			az.enableArtifactStreaming,
			scaleRequest,
		)
	}

	resetScaleRequestInternalIdToExisting(nodePool, scaleRequest, nodePoolName)

	targetNumNodes := numNodes
	if nodePool.Properties.Count != nil && nodePool.Properties.ProvisioningState != nil && *nodePool.Properties.ProvisioningState == "Succeeded" {
		targetNumNodes += *nodePool.Properties.Count
	}
	return az.azureClient.UpdateNodePoolSize(ctx, nodePoolName, &targetNumNodes)
}

// ProviderID Format: <ProviderName>://<ProviderSpecificNodeID>, where ProviderSpecificNodeID is
// azure:///subscriptions/<subscriptionId>/resourceGroups/mc_<resgroupname>_<clustername>_<location>/providers/Microsoft.Compute/virtualMachineScaleSets/<vmssname>/virtualMachines/<instanceId>
func (az *CloudProviderAzure) parseProviderID(providerID string) (string, string, string, error) {
	vmssVMProviderIDRE := regexp.MustCompile(`azure:///subscriptions/(?:.*)/resourceGroups/(.+)/providers/Microsoft.Compute/virtualMachineScaleSets/(.+)/virtualMachines/(.+)`)
	matches := vmssVMProviderIDRE.FindStringSubmatch(providerID)
	if len(matches) != 4 {
		return "", "", "", fmt.Errorf("could not parse providerID: %v", providerID)
	}
	return matches[1], matches[2], matches[3], nil
}

func (az *CloudProviderAzure) TerminateNode(ctx context.Context, node *apiv1.Node) error {
	klog.V(4).Infof("In Azure TerminateNode: %v", node)

	resourceGroupName, vmssName, instanceId, err := az.parseProviderID(node.Spec.ProviderID)
	if err != nil {
		return err
	}
	// Pass resourceGroup name, vmss name, and instance id
	return az.azureClient.DeleteVirtualMachine(ctx, resourceGroupName, vmssName, instanceId)
}

// K8s node has non-zero DeletionTimestamp & luna finalizer; check if cloud instance is terminated
func (az *CloudProviderAzure) IsCloudInstanceTerminated(ctx context.Context, node *apiv1.Node) bool {
	resourceGroupName, vmssName, instanceId, err := az.parseProviderID(node.Spec.ProviderID)
	if err != nil {
		klog.Errorf("Error getting instanceId for node %s to check if cloud instance is terminated: %s", node.Name, err)
		return false
	}
	// Pass resourceGroup name, vmss name, and instance id
	vmInst, err := az.azureClient.GetVirtualMachine(ctx, resourceGroupName, vmssName, instanceId)
	if err != nil {
		if az.isErrVMNotFound(err) {
			return true
		}
		klog.Errorf("Error getting instance for node %s to check if cloud instance is terminated: %s", node.Name, err)
	}
	if (vmInst.Properties != nil) && (vmInst.Properties.InstanceView != nil) && (vmInst.Properties.InstanceView.VMHealth != nil) {
		klog.V(3).Infof("IsCloudInstanceTerminated: node %s is currently in state %v", node.Name, *vmInst.Properties.InstanceView.VMHealth)
	}
	return false
}

func (c *CloudProviderAzure) IsNodeNeededForZoneSpread(
	ctx context.Context, node *apiv1.Node, unneededNodes []*apiv1.Node, minNodeCountPerZone uint,
) bool {
	return false // zone spread not supported by Luna on Azure
}

// Zone spread not supported by Luna on Azure
func (c *CloudProviderAzure) MaintainMinNodesForZoneSpread(
	ctx context.Context,
	scaleRequests map[string]*cloudprovider.ScaleRequest,
	minNodeCountPerZone uint,
	appName string,
	nodeTaints []apiv1.Taint,
	maxPods uint,
) {
}

// A shape family is the uppercase first character(s) of the name.
// https://learn.microsoft.com/en-us/azure/virtual-machines/vm-naming-conventions
//
// There are 2 "types" of families:
// - Full name family like "NV16as_v4"
// - Short name family like "NV"
func (a *CloudProviderAzure) IsFamily(nodeTypeName string, family string) bool {
	var s = getInstanceFamily(nodeTypeName)
	// Check full family name to match what Pex required.
	if family == s {
		return true
	}
	var index = strings.IndexFunc(s, func(r rune) bool { return !unicode.IsUpper(r) })
	if index == -1 {
		klog.Warningf("Unable to parse shape type: %s", nodeTypeName)
		return false
	}
	return s[:index] == family
}
