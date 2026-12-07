// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package oci

import (
	"context"
	"fmt"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/oracle/oci-go-sdk/v65/common"
	"github.com/oracle/oci-go-sdk/v65/containerengine"
	"github.com/oracle/oci-go-sdk/v65/core"
	"github.com/oracle/oci-go-sdk/v65/identity"

	"k8s.io/klog/v2"
)

type OciClient interface {
	GetCluster(ctx context.Context, clusterId *string) (*containerengine.Cluster, error)
	ListAvailabilityDomains(ctx context.Context, compartmentId *string) ([]identity.AvailabilityDomain, error)
	ListSubnets(ctx context.Context, compartmentId, vcnId *string) ([]core.Subnet, error)
	GetNodePoolOptions(ctx context.Context, clusterId *string) (*containerengine.NodePoolOptions, error)
	ListNodePool(ctx context.Context, compartmentId, clusterId, name *string) (*containerengine.NodePoolSummary, error)
	ListNodePools(ctx context.Context, compartmentId, clusterId *string) (containerengine.ListNodePoolsResponse, error)
	GetWorkRequest(ctx context.Context, workRequestId *string) (*containerengine.WorkRequest, error)
	ListWorkRequestLogs(ctx context.Context, compartmentId, workRequestId *string) ([]containerengine.WorkRequestLogEntry, error)
	TerminateInstance(ctx context.Context, instanceId *string) error
	DeleteNode(ctx context.Context, nodeId, nodePoolId *string) error
	GetInstance(ctx context.Context, instanceId *string) (core.GetInstanceResponse, error)
	// Create/Update/Delete operations in OCI are generally async request. Each async request is associated with a workflow request id.
	// See https://docs.oracle.com/en-us/iaas/Content/API/Concepts/workrequests.htm
	CreateNodePool(
		ctx context.Context,
		cluster *containerengine.Cluster,
		newPoolName, nodeShape, imageId *string,
		initialSize int,
		ocpus, memoryInGBs *float32,
		labels []containerengine.KeyValue,
		placementConfig []containerengine.NodePoolPlacementConfigDetails,
		nodeTags map[string]string,
		regionalPrivateSubnetIds []string,
		maxPodsPerNodeOption uint,
		useSpot bool,
	) (*string, error)
	UpdateNodePoolTargetSize(ctx context.Context, nodePoolId *string, targetSize *int) (*string, error)
	UpdateNodePoolInitialNodeLabels(ctx context.Context, nodePoolId *string, initialNodeLabels []containerengine.KeyValue) (*string, error)
	DeleteNodePool(ctx context.Context, nodePoolId *string) (*string, error)
}

// ociClientImpl implementes ociClient interface
type ociClientImpl struct {
	ceClient       containerengine.ContainerEngineClient
	identityClient identity.IdentityClient
	vncClient      core.VirtualNetworkClient
	computeClient  core.ComputeClient
}

// NewOciClient creates a new ociClient based on oci's configuration provider
func NewOciClient(configProvider common.ConfigurationProvider) OciClient {

	ceClient, err := containerengine.NewContainerEngineClientWithConfigurationProvider(configProvider)
	if err != nil {
		klog.Fatal("Unable to create new container engine client", err)
	}

	identityClient, err := identity.NewIdentityClientWithConfigurationProvider(configProvider)

	if err != nil {
		klog.Fatal("Unable to create identity client", err)
	}

	vncClient, err := core.NewVirtualNetworkClientWithConfigurationProvider(configProvider)

	if err != nil {
		klog.Fatal("Unable to create virtual network client", err)
	}

	computeClient, err := core.NewComputeClientWithConfigurationProvider(configProvider)

	if err != nil {
		klog.Fatal("Unable to create compute client", err)
	}

	return &ociClientImpl{
		ceClient:       ceClient,
		identityClient: identityClient,
		vncClient:      vncClient,
		computeClient:  computeClient,
	}
}

func (client *ociClientImpl) GetCluster(ctx context.Context, clusterId *string) (*containerengine.Cluster, error) {
	resp, err := client.ceClient.GetCluster(ctx, containerengine.GetClusterRequest{
		ClusterId: clusterId,
	})

	if err != nil {
		return nil, err
	}

	return &resp.Cluster, nil
}

func (client *ociClientImpl) ListAvailabilityDomains(ctx context.Context, compartmentId *string) ([]identity.AvailabilityDomain, error) {
	resp, err := client.identityClient.ListAvailabilityDomains(ctx, identity.ListAvailabilityDomainsRequest{
		CompartmentId: compartmentId,
	})

	if err != nil {
		return nil, err
	}

	return resp.Items, nil
}

func (client *ociClientImpl) ListSubnets(ctx context.Context, compartmentId, vcnId *string) ([]core.Subnet, error) {
	resp, err := client.vncClient.ListSubnets(ctx, core.ListSubnetsRequest{
		CompartmentId: compartmentId,
		VcnId:         vcnId,
	})

	if err != nil {
		return nil, err
	}

	return resp.Items, nil
}

func (client *ociClientImpl) GetNodePoolOptions(ctx context.Context, clusterId *string) (*containerengine.NodePoolOptions, error) {
	resp, err := client.ceClient.GetNodePoolOptions(ctx, containerengine.GetNodePoolOptionsRequest{
		NodePoolOptionId: clusterId,
	})

	if err != nil {
		return nil, err
	}

	return &resp.NodePoolOptions, nil
}

func (client *ociClientImpl) ListNodePools(ctx context.Context, compartmentId, clusterId *string) (containerengine.ListNodePoolsResponse, error) {
	return client.ceClient.ListNodePools(ctx, containerengine.ListNodePoolsRequest{
		CompartmentId: compartmentId,
		ClusterId:     clusterId,
	})
}

func (client *ociClientImpl) ListNodePool(ctx context.Context, compartmentId, clusterId, name *string) (*containerengine.NodePoolSummary, error) {
	resp, err := client.ceClient.ListNodePools(ctx, containerengine.ListNodePoolsRequest{
		CompartmentId: compartmentId,
		ClusterId:     clusterId,
		Name:          name,
	})

	if err != nil {
		return nil, err
	}

	if len(resp.Items) == 0 {
		return nil, nil
	}

	return &resp.Items[0], nil
}

func (client *ociClientImpl) GetWorkRequest(ctx context.Context, workRequestId *string) (*containerengine.WorkRequest, error) {
	resp, err := client.ceClient.GetWorkRequest(ctx, containerengine.GetWorkRequestRequest{
		WorkRequestId: workRequestId,
	})

	if err != nil {
		return nil, err
	}

	return &resp.WorkRequest, nil
}

func (client *ociClientImpl) ListWorkRequestLogs(ctx context.Context, compartmentId, workRequestId *string) ([]containerengine.WorkRequestLogEntry, error) {
	resp, err := client.ceClient.ListWorkRequestLogs(ctx, containerengine.ListWorkRequestLogsRequest{
		CompartmentId: compartmentId,
		WorkRequestId: workRequestId,
	})

	if err != nil {
		return nil, err
	}

	return resp.Items, nil
}

// https://docs.oracle.com/en-us/iaas/Content/ContEng/Concepts/contengpodnetworking_topic-flannel_CNI_plugin.htm
func isFlannelNetworking(clusterPodNetworkOption containerengine.ClusterPodNetworkOptionDetails) bool {
	_, flannelOk := clusterPodNetworkOption.(containerengine.FlannelOverlayClusterPodNetworkOptionDetails)
	return flannelOk
}

// https://docs.oracle.com/en-us/iaas/Content/ContEng/Concepts/contengpodnetworking_topic-OCI_CNI_plugin.htm
func isOciVcnNetworking(clusterPodNetworkOption containerengine.ClusterPodNetworkOptionDetails) bool {
	_, ociVcnOk := clusterPodNetworkOption.(containerengine.OciVcnIpNativeClusterPodNetworkOptionDetails)
	return ociVcnOk
}

func getNodePoolPodNetworkOptionDetails(
	clusterPodNetworkOption containerengine.ClusterPodNetworkOptionDetails,
	nodeConfigDetails *containerengine.CreateNodePoolNodeConfigDetails,
	newPoolName *string,
	regionalPrivateSubnetIds []string,
	maxVNICs uint,
	maxPodsPerNodeOption uint,
) error {
	switch {
	case isFlannelNetworking(clusterPodNetworkOption):
		// FlannelOverlay node pool network (only option until 6/2022) does not require additional config.
		klog.V(3).Infof("node pool %s using FlannelOverlay network option", *newPoolName)
		nodeConfigDetails.NodePoolPodNetworkOptionDetails =
			containerengine.FlannelOverlayNodePoolPodNetworkOptionDetails{}
	case isOciVcnNetworking(clusterPodNetworkOption):
		// OciVcnIpNative node pool network (added 6/2022) requires maxPodsPerNode & PodSubnetIds setting.
		klog.V(3).Infof("node pool %s using OciVcnIpNative network option", *newPoolName)
		maxPodsPerNode := int(getMaxPodsPerNode(true, maxVNICs, maxPodsPerNodeOption))
		nodeConfigDetails.NodePoolPodNetworkOptionDetails =
			containerengine.OciVcnIpNativeNodePoolPodNetworkOptionDetails{
				MaxPodsPerNode: &maxPodsPerNode,
				PodSubnetIds:   regionalPrivateSubnetIds,
			}
	default:
		return fmt.Errorf("unrecognized ClusterPodNetworkOptions field for node pool %s", *newPoolName)
	}
	return nil
}

func (client *ociClientImpl) CreateNodePool(
	ctx context.Context,
	cluster *containerengine.Cluster,
	newPoolName, nodeShape, imageId *string,
	initialSize int,
	ocpus, memoryInGBs *float32,
	labels []containerengine.KeyValue,
	placementConfigs []containerengine.NodePoolPlacementConfigDetails,
	nodeTags map[string]string,
	regionalPrivateSubnetIds []string,
	maxPodsPerNodeOption uint,
	useSpot bool,
) (*string, error) {
	klog.Infof("creating node pool %s with nodeShape %s and imageID %s", *newPoolName, *nodeShape, *imageId)
	placementConfigs = client.ensurePlacementConfigs(ctx, cluster, placementConfigs, *nodeShape, *imageId)
	if len(placementConfigs) == 0 {
		// No placementConfigs -> capacity issue, return associated cloudprovider.ScaleUpError type
		retErr := &cloudprovider.ScaleUpError{
			NumFailedNodes: initialSize,
			Spot:           useSpot,
			Code:           cloudprovider.NodeCreationErrorOutOfCapacity,
		}
		return nil, retErr
	}
	nodeConfigDetails := containerengine.CreateNodePoolNodeConfigDetails{
		Size:             &initialSize,
		PlacementConfigs: placementConfigs,
		FreeformTags:     nodeTags,
	}
	if len(cluster.ClusterPodNetworkOptions) > 0 {
		maxVNICs := GetMaxVNICs(*nodeShape, *ocpus)
		err := getNodePoolPodNetworkOptionDetails(
			cluster.ClusterPodNetworkOptions[0], &nodeConfigDetails,
			newPoolName, regionalPrivateSubnetIds, maxVNICs, maxPodsPerNodeOption,
		)
		if err != nil {
			return nil, err
		}
	}
	resp, err := client.ceClient.CreateNodePool(ctx, containerengine.CreateNodePoolRequest{
		CreateNodePoolDetails: containerengine.CreateNodePoolDetails{
			CompartmentId:     cluster.CompartmentId,
			ClusterId:         cluster.Id,
			Name:              newPoolName,
			KubernetesVersion: cluster.KubernetesVersion,
			NodeShape:         nodeShape,
			NodeShapeConfig: &containerengine.CreateNodeShapeConfigDetails{
				Ocpus:       ocpus,
				MemoryInGBs: memoryInGBs,
			},
			NodeConfigDetails: &nodeConfigDetails,
			InitialNodeLabels: labels,
			NodeSourceDetails: &containerengine.NodeSourceViaImageDetails{
				ImageId: imageId,
			},
		},
	})

	if err != nil {
		return nil, err
	}

	return resp.OpcWorkRequestId, nil
}

func (client *ociClientImpl) UpdateNodePoolTargetSize(
	ctx context.Context, nodePoolId *string, targetSize *int,
) (*string, error) {
	resp, err := client.ceClient.UpdateNodePool(ctx, containerengine.UpdateNodePoolRequest{
		NodePoolId: nodePoolId,
		UpdateNodePoolDetails: containerengine.UpdateNodePoolDetails{
			NodeConfigDetails: &containerengine.UpdateNodePoolNodeConfigDetails{
				Size: targetSize,
			},
		},
	})
	if err != nil {
		return nil, err
	}
	return resp.OpcWorkRequestId, nil
}

func (client *ociClientImpl) UpdateNodePoolInitialNodeLabels(
	ctx context.Context, nodePoolId *string, initialNodeLabels []containerengine.KeyValue,
) (*string, error) {
	resp, err := client.ceClient.UpdateNodePool(ctx, containerengine.UpdateNodePoolRequest{
		NodePoolId:            nodePoolId,
		UpdateNodePoolDetails: containerengine.UpdateNodePoolDetails{InitialNodeLabels: initialNodeLabels},
	})
	if err != nil {
		return nil, err
	}
	return resp.OpcWorkRequestId, nil
}

func (client *ociClientImpl) DeleteNodePool(ctx context.Context, nodePoolId *string) (*string, error) {
	resp, err := client.ceClient.DeleteNodePool(ctx, containerengine.DeleteNodePoolRequest{
		NodePoolId:                                nodePoolId,
		OverrideEvictionGraceDuration:             common.String("PT0M"),
		IsForceDeletionAfterOverrideGraceDuration: common.Bool(true),
	})

	if err != nil {
		return nil, err
	}
	return resp.OpcWorkRequestId, nil
}

func (client *ociClientImpl) TerminateInstance(ctx context.Context, instanceId *string) error {
	_, err := client.computeClient.TerminateInstance(ctx, core.TerminateInstanceRequest{
		InstanceId: instanceId,
	})
	return err
}

func (client *ociClientImpl) DeleteNode(ctx context.Context, nodeId, nodePoolId *string) error {
	_, err := client.ceClient.DeleteNode(ctx, containerengine.DeleteNodeRequest{
		NodeId:                        nodeId,
		NodePoolId:                    nodePoolId,
		IsDecrementSize:               common.Bool(true),
		OverrideEvictionGraceDuration: common.String("PT0M"),
		IsForceDeletionAfterOverrideGraceDuration: common.Bool(true),
	})
	return err
}

func (client *ociClientImpl) GetInstance(ctx context.Context, instanceId *string) (core.GetInstanceResponse, error) {
	return client.computeClient.GetInstance(ctx, core.GetInstanceRequest{InstanceId: instanceId})
}

func (client *ociClientImpl) ensurePlacementConfigs(ctx context.Context, cluster *containerengine.Cluster, placementConfigs []containerengine.NodePoolPlacementConfigDetails, shapeName, imageID string) []containerengine.NodePoolPlacementConfigDetails {
	var (
		finalPCs []containerengine.NodePoolPlacementConfigDetails
	)

	for _, pc := range placementConfigs {
		listShapesReq := core.ListShapesRequest{
			CompartmentId:      cluster.CompartmentId,
			AvailabilityDomain: pc.AvailabilityDomain,
			ImageId:            common.String(imageID),
		}
		res, err := client.computeClient.ListShapes(ctx, listShapesReq)
		if err != nil {
			klog.Errorf("cannot get list of shapes for ad.ID: %s imageID: %s in compartment %s", *pc.AvailabilityDomain, imageID, *cluster.CompartmentId)
			continue
		}
		for _, shape := range res.Items {
			if *shape.Shape == shapeName {
				finalPCs = append(finalPCs, pc)
				break
			}
		}
		if len(finalPCs) == 0 {
			klog.Warningf("shape %s unavailable (ad.ID: %s, imageID: %s, compartment %s); available shapes are %v", shapeName, *pc.AvailabilityDomain, imageID, *cluster.CompartmentId, res.Items)
		}
	}
	klog.Infof("verified that shape %s is available in %d out of %d previously selected availability domains", shapeName, len(finalPCs), len(placementConfigs))
	return finalPCs

}
