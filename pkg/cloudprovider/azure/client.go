// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	toazcore "github.com/Azure/azure-sdk-for-go/sdk/azcore/to"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/compute/armcompute/v8"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/containerservice/armcontainerservice/v9"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/google/uuid"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/klog/v2"
)

const (
	ResourceTypeVM                                 = "virtualMachines"
	AzureErrorInsufficientQuotaToSatisfyRequest    = "InsufficientQuotaToSatisfyRequest"
	AzureErrorInsufficientCapacityToSatisfyRequest = "InsufficientCapacityToSatisfyRequest"
	HTTPTimeout                                    = 60 * time.Second
)

// Example message: "Operation could not be completed as it results in exceeding approved standardNCFamily Cores quota."
func IsQuotaExceededError(error string) bool {
	return strings.Contains(strings.ToLower(error), "quota")
}

// Example message: "Allocation failed. VM(s) with the following constraints cannot be allocated"
func IsCapacityExceededError(error string) bool {
	lowerError := strings.ToLower(error)
	return strings.Contains(lowerError, "sufficient capacity") || strings.Contains(lowerError, "allocation failed")
}

type AzureClient struct {
	Skus               armcompute.ResourceSKUsClient
	Vmss               armcompute.VirtualMachineScaleSetVMsClient
	AgentPools         armcontainerservice.AgentPoolsClient
	ManagedClusters    armcontainerservice.ManagedClustersClient
	ResourceGroupName  string
	ResourceName       string
	RequestMap         map[string]*runtime.Poller[armcontainerservice.AgentPoolsClientCreateOrUpdateResponse]
	LunaNodeMgmtKey    string
	LunaNodeSelectKey  string
	LunaNodeBPGroupKey string
	sysVnetSubnetID    *string
	sysPodSubnetID     *string
}

func NewAzureClient(
	subscriptionId, resourceGroupName, resourceName, lunaNodeMgmtKey, lunaNodeSelectKey, lunaNodeBPGroupKey string,
) (*AzureClient, error) {
	// https://pkg.go.dev/github.com/Azure/azure-sdk-for-go/sdk/azcore@v1.6.0/policy#RetryOptions
	cred, err := azidentity.NewDefaultAzureCredential(
		&azidentity.DefaultAzureCredentialOptions{ClientOptions: policy.ClientOptions{Retry: policy.RetryOptions{TryTimeout: HTTPTimeout}}})
	if err != nil {
		klog.Errorf("Unable the create Azure credential: %s", err)
		return nil, err
	}

	skusClient, err := armcompute.NewResourceSKUsClient(subscriptionId, cred, nil)
	if err != nil {
		klog.Errorf("Unable the create Azure Resource SKU client: %s", err)
		return nil, err
	}

	vmssClient, err := armcompute.NewVirtualMachineScaleSetVMsClient(subscriptionId, cred, nil)
	if err != nil {
		klog.Errorf("Unable the create Azure VM ScaleSet client: %s", err)
		return nil, err
	}

	containersClient, err := armcontainerservice.NewAgentPoolsClient(subscriptionId, cred, nil)
	if err != nil {
		klog.Errorf("Unable the create Azure Agent Pools client: %s", err)
		return nil, err
	}

	managedClustersClient, err := armcontainerservice.NewManagedClustersClient(subscriptionId, cred, nil)
	if err != nil {
		klog.Errorf("Unable the create Azure Managed Clusters client: %s", err)
		return nil, err
	}

	requestMap := make(map[string]*runtime.Poller[armcontainerservice.AgentPoolsClientCreateOrUpdateResponse])

	return &AzureClient{
		Skus:               *skusClient,
		Vmss:               *vmssClient,
		AgentPools:         *containersClient,
		ManagedClusters:    *managedClustersClient,
		ResourceGroupName:  resourceGroupName,
		ResourceName:       resourceName,
		RequestMap:         requestMap,
		LunaNodeMgmtKey:    lunaNodeMgmtKey,
		LunaNodeSelectKey:  lunaNodeSelectKey,
		LunaNodeBPGroupKey: lunaNodeBPGroupKey,
	}, nil
}

func (c *AzureClient) GetSystemNetworkSubnets(ctx context.Context) error {
	nodePools, err := c.GetNodePools(ctx)
	if err != nil {
		return err
	}
	for _, np := range nodePools {
		if np.Properties.Mode != nil && *np.Properties.Mode == armcontainerservice.AgentPoolModeSystem {
			c.sysVnetSubnetID = np.Properties.VnetSubnetID
			c.sysPodSubnetID = np.Properties.PodSubnetID
			break
		}
	}
	return nil
}

func (c *AzureClient) GetVirtualMachinesResourceSkus(ctx context.Context, location string) ([]armcompute.ResourceSKU, error) {
	// We can only filter by location at the moment:
	// https://docs.microsoft.com/pl-pl/rest/api/compute/resource-skus/list

	filter := fmt.Sprintf("location eq '%s'", location)
	pager := c.Skus.NewListPager(&armcompute.ResourceSKUsClientListOptions{Filter: &filter,
		IncludeExtendedLocations: nil,
	})

	var resourceSkus []armcompute.ResourceSKU
	for pager.More() {
		nextResult, err := pager.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, sku := range nextResult.Value {
			if sku.ResourceType != nil && *sku.ResourceType != ResourceTypeVM {
				continue
			}
			skuNameString := ""
			if sku.Name != nil {
				skuNameString = *sku.Name
			}
			// https://docs.microsoft.com/en-us/azure/aks/quotas-skus-regions
			// https://learn.microsoft.com/en-us/azure/confidential-computing/confidential-vm-overview
			if IsSkuRestricted(*sku) || IsShapeConfidential(skuNameString) {
				continue
			}
			resourceSkus = append(resourceSkus, *sku)
		}
	}
	return resourceSkus, nil
}

func (c *AzureClient) GetCluster(ctx context.Context) (armcontainerservice.ManagedClustersClientGetResponse, error) {
	return c.ManagedClusters.Get(ctx, c.ResourceGroupName, c.ResourceName, nil)
}

func (c *AzureClient) GetNodePools(ctx context.Context) ([]armcontainerservice.AgentPool, error) {

	pager := c.AgentPools.NewListPager(c.ResourceGroupName, c.ResourceName, nil)

	var nodePools []armcontainerservice.AgentPool
	for pager.More() {
		nextResult, err := pager.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, pools := range nextResult.Value {
			nodePools = append(nodePools, *pools)
		}
	}
	return nodePools, nil
}

func (c *AzureClient) GetNodePool(ctx context.Context, nodePoolName string) (*armcontainerservice.AgentPool, error) {
	res, err := c.AgentPools.Get(ctx, c.ResourceGroupName, c.ResourceName, nodePoolName, nil)
	if err != nil {
		return nil, err
	}
	return &res.AgentPool, nil
}

func (c *AzureClient) DeleteNodePool(ctx context.Context, np armcontainerservice.AgentPool) error {
	klog.V(3).Infof("Azure DeleteNodePool %s", *np.Name)
	_, err := c.AgentPools.BeginDelete(ctx, c.ResourceGroupName, c.ResourceName, *np.Name, nil)
	return err
}

// Removes lunaNodeSelectKey label from node pool, which in turn removes it from its nodes.
// This update does not impact the nodes' power state or the pods already running on the nodes.
func (c *AzureClient) DeleteNodePoolSelectKey(ctx context.Context, np armcontainerservice.AgentPool) error {
	klog.V(3).Infof("Azure DeleteNodePoolSelectKey %s", *np.Name)
	delete(np.Properties.NodeLabels, c.LunaNodeSelectKey)
	_, err := c.AgentPools.BeginCreateOrUpdate(ctx, c.ResourceGroupName, c.ResourceName, *np.Name, np, nil)
	return err
}

func (c *AzureClient) UpdateNodePoolSize(ctx context.Context, nodePoolName string, targetSize *int32) (*string, error) {
	klog.V(3).Infof("Azure UpdateNodePoolSize nodePoolName %s targetSize %v", nodePoolName, *targetSize)

	res, err := c.AgentPools.Get(ctx, c.ResourceGroupName, c.ResourceName, nodePoolName, nil)
	if err != nil {
		return nil, err
	}

	res.Properties.Count = targetSize

	poller, err := c.AgentPools.BeginCreateOrUpdate(ctx, c.ResourceGroupName, c.ResourceName, nodePoolName, res.AgentPool, nil)
	if err != nil {
		klog.Warningf("Failed to update nodepool %s: %s", nodePoolName, err)
		if IsQuotaExceededError(err.Error()) {
			errOperation := AzureErrorInsufficientQuotaToSatisfyRequest
			return &errOperation, nil
		}
		if IsCapacityExceededError(err.Error()) {
			errOperation := AzureErrorInsufficientCapacityToSatisfyRequest
			return &errOperation, nil
		}
		return nil, err
	}
	requestID := uuid.New().String()
	c.RequestMap[requestID] = poller

	return &requestID, err
}

func getPodSubnet(podSubnet *string, nodePoolName string, aksPodSubnet string) *string {
	if len(aksPodSubnet) > 0 {
		if podSubnet == nil {
			klog.Errorf("Azure CreateNodePool nodePoolName %s ignoring aks-pod-subnet since system podSubnet is nil", nodePoolName)
		} else {
			// format: /subscriptions/<subscription-id>/resourceGroups/<res-group-name>/providers/Microsoft.Network/virtualNetworks/<vnet-name>/subnets/<podsubnet-name>
			overridePodSubnet := *podSubnet
			overridePodSubnet = overridePodSubnet[:strings.LastIndex(overridePodSubnet, "/")+1] + aksPodSubnet
			klog.V(3).Infof("Azure CreateNodePool nodePoolName %s overriding podSubnet to %s", nodePoolName, overridePodSubnet)
			podSubnet = &overridePodSubnet
		}
	}
	return podSubnet
}

func (c *AzureClient) isNodePoolMatch(np armcontainerservice.AgentPool, nodeDestinationId string) bool {
	selectorVal, found := np.Properties.NodeLabels[c.LunaNodeSelectKey]
	return found && (selectorVal != nil) && (*selectorVal == nodeDestinationId)
}

func (c *AzureClient) getReusableNodePool(
	ctx context.Context,
	nodeDestinationId string,
	nodeTypeName string,
	nodeLabels map[string]string,
	nodeTaints []corev1.Taint,
	maxPods *int32,
	enableUltraSSD *bool,
	kubeletDiskType *armcontainerservice.KubeletDiskType,
	osDiskSizeGB *int32,
	osDiskType *armcontainerservice.OSDiskType,
	enableArtifactStreaming *bool,
	useSpot bool,
) *armcontainerservice.AgentPool {
	nodePools, err := c.GetNodePools(ctx)
	if err == nil {
		for _, np := range nodePools {
			// GetNodePools can return stale value for count field; get fresh version with GetNodePool.
			nodePoolName := *np.Name
			nodePool, err := c.GetNodePool(ctx, nodePoolName)
			if err != nil {
				return nil
			}
			// Below code only tries NP reuse if NP provisioning state currently allows scaling.
			// This improves placement time, but consumes more NPs & isn't needed for correctness.
			// The code could instead try NP reuse even if NP provisioning state is busy, which
			// will fail, but Luna pending pod placement retry succeeds once the NP isn't busy.
			if nodePool.Properties.Count != nil && nodePool.Properties.ProvisioningState != nil &&
				*nodePool.Properties.ProvisioningState == "Succeeded" &&
				c.isNodePoolMatch(*nodePool, nodeDestinationId) {
				npMatch := matchNodePoolConfig(
					nodePool,
					nodeTypeName,
					nodeLabels,
					nodeTaints,
					maxPods,
					enableUltraSSD,
					kubeletDiskType,
					osDiskSizeGB,
					osDiskType,
					enableArtifactStreaming,
					useSpot,
				)
				if npMatch {
					return nodePool
				}
			}
		}
	}
	return nil
}

func Taints(nodeTaints []corev1.Taint) []*string {
	var results = make([]*string, len(nodeTaints))
	for index, t := range nodeTaints {
		var s = t.ToString()
		results[index] = &s
	}
	return results
}

func (c *AzureClient) CreateNodePool(
	ctx context.Context,
	nodePoolName string,
	targetSize *int32,
	nodeTypeName string,
	nodeLabels map[string]string,
	nodeTaints []corev1.Taint,
	aksPodSubnet string,
	useSpot, reuseBinSel, enableNodePublicIP bool,
	nodeDestinationId string,
	maxPods *int32,
	nodeTags map[string]string,
	enableUltraSSD *bool,
	kubeletDiskType *armcontainerservice.KubeletDiskType,
	osDiskSizeGB *int32,
	osDiskType *armcontainerservice.OSDiskType,
	enableArtifactStreaming *bool,
	scaleRequest *cloudprovider.ScaleRequest,
) (*string, error) {
	var v3 = klog.V(3)
	v3.Infof(
		"CreateNodePool nodePoolName %s targetSize %v nodeTypeName %s "+
			"nodeLabels %v useSpot %v aksPodSubnet %s reuseBinSel %v "+
			"enableNodePublicIP %v maxPods %v nodeLabels %v",
		nodePoolName,
		*targetSize,
		nodeTypeName,
		nodeLabels,
		useSpot,
		aksPodSubnet,
		reuseBinSel,
		enableNodePublicIP,
		maxPods,
		nodeLabels,
	)
	if enableUltraSSD != nil {
		v3.Infof("CreateNodePool enableUltraSSD: %v", *enableUltraSSD)
	}
	if kubeletDiskType != nil {
		v3.Infof("CreateNodePool kubeletDiskType: %v", *kubeletDiskType)
	}
	if osDiskSizeGB != nil {
		v3.Infof("CreateNodePool osDiskSizeGB: %d", *osDiskSizeGB)
	}
	if osDiskType != nil {
		v3.Infof("CreateNodePool osDiskType: %v", *osDiskType)

	}
	if enableArtifactStreaming != nil {
		v3.Infof("CreateNodePool enableArtifactStreaming: %v", *enableArtifactStreaming)
	}

	// nodeDestinationId is passed to this method for bin selection node pool creation; it is a
	// hash that includes all node type selection factors, including pod spec & elotl annotations.
	if reuseBinSel && len(nodeDestinationId) > 0 {
		reusableNodePool := c.getReusableNodePool(
			ctx,
			nodeDestinationId,
			nodeTypeName,
			nodeLabels,
			nodeTaints,
			maxPods,
			enableUltraSSD,
			kubeletDiskType,
			osDiskSizeGB,
			osDiskType,
			enableArtifactStreaming,
			useSpot,
		)
		if reusableNodePool != nil {
			reusableNodePoolName := *reusableNodePool.Name
			reusableTargetCount := *targetSize + *reusableNodePool.Properties.Count
			klog.V(1).Infof("nodePoolName %s reusing node pool %s scaling to %d",
				nodePoolName, reusableNodePoolName, reusableTargetCount)
			resetScaleRequestInternalIdToExisting(reusableNodePool, scaleRequest, reusableNodePoolName)
			return c.UpdateNodePoolSize(ctx, reusableNodePoolName, &reusableTargetCount)
		}
	}

	nodeLabelsAzure := toAzureMapping(nodeLabels)
	nodeTagsAzure := toAzureMapping(nodeTags)

	podSubnet := getPodSubnet(c.sysPodSubnetID, nodePoolName, aksPodSubnet)

	agentPoolProfile := armcontainerservice.ManagedClusterAgentPoolProfileProperties{
		Count:              targetSize,
		VMSize:             &nodeTypeName,
		NodeLabels:         nodeLabelsAzure,
		VnetSubnetID:       c.sysVnetSubnetID,
		PodSubnetID:        podSubnet,
		NodeTaints:         Taints(nodeTaints),
		EnableNodePublicIP: toazcore.Ptr(enableNodePublicIP),
		MaxPods:            maxPods,
		Tags:               nodeTagsAzure,
		EnableUltraSSD:     enableUltraSSD,
		KubeletDiskType:    kubeletDiskType,
		OSDiskSizeGB:       osDiskSizeGB,
		OSDiskType:         osDiskType,
	}
	if useSpot {
		spotMaxPrice := float32(-1) // will pay up to on-demand price -> no eviction for price
		agentPoolProfile.SpotMaxPrice = &spotMaxPrice
		spotPriority := armcontainerservice.ScaleSetPrioritySpot
		agentPoolProfile.ScaleSetPriority = &spotPriority
	}
	if enableArtifactStreaming != nil {
		artifactStreamingProfile := armcontainerservice.AgentPoolArtifactStreamingProfile{Enabled: enableArtifactStreaming}
		agentPoolProfile.ArtifactStreamingProfile = &artifactStreamingProfile
	}
	agentPool := armcontainerservice.AgentPool{Properties: &agentPoolProfile}

	poller, err := c.AgentPools.BeginCreateOrUpdate(ctx, c.ResourceGroupName, c.ResourceName, nodePoolName, agentPool, nil)
	if err != nil {
		klog.Warningf("Failed to create nodepool %s: %s", nodePoolName, err)
		if IsQuotaExceededError(err.Error()) {
			errOperation := AzureErrorInsufficientQuotaToSatisfyRequest
			return &errOperation, nil
		}
		if IsCapacityExceededError(err.Error()) {
			errOperation := AzureErrorInsufficientCapacityToSatisfyRequest
			return &errOperation, nil
		}
		return nil, err
	}
	requestID := uuid.New().String()
	c.RequestMap[requestID] = poller

	return &requestID, err
}

func (c *AzureClient) DeleteVirtualMachine(ctx context.Context, resGroup, vmssName, instanceId string) error {
	klog.V(3).Infof("Azure DeleteVirtualMachine resGroup %s vmssName %s instanceId %s", resGroup, vmssName, instanceId)

	_, err := c.Vmss.BeginDelete(ctx, resGroup, vmssName, instanceId,
		&armcompute.VirtualMachineScaleSetVMsClientBeginDeleteOptions{ForceDeletion: toazcore.Ptr(true)})
	return err
}

func (c *AzureClient) GetVirtualMachine(
	ctx context.Context, resGroup, vmssName, instanceId string,
) (armcompute.VirtualMachineScaleSetVMsClientGetResponse, error) {
	klog.V(3).Infof("Azure GetVirtualMachine resGroup %s vmssName %s instanceId %s", resGroup, vmssName, instanceId)

	return c.Vmss.Get(ctx, resGroup, vmssName, instanceId, &armcompute.VirtualMachineScaleSetVMsClientGetOptions{})
}

func toAzureMapping(orig map[string]string) map[string]*string {
	var result = make(map[string]*string)
	for k, v := range orig {
		c := strings.Clone(v)
		result[k] = &c
	}
	return result
}
