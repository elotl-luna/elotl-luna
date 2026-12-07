// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	billing "cloud.google.com/go/billing/apiv1"

	"cloud.google.com/go/billing/apiv1/billingpb"
	resourcemanager "cloud.google.com/go/resourcemanager/apiv3"
	"cloud.google.com/go/resourcemanager/apiv3/resourcemanagerpb"
	"google.golang.org/api/iterator"
	"k8s.io/klog/v2"

	"cloud.google.com/go/container/apiv1/containerpb"

	compute "cloud.google.com/go/compute/apiv1"
	"cloud.google.com/go/compute/apiv1/computepb"
	container "cloud.google.com/go/container/apiv1"
)

type ApiType string

const (
	Compute   ApiType = "compute"
	Container ApiType = "container"
)

type GCPClient interface {
	CreateNodePool(ctx context.Context, req *containerpb.CreateNodePoolRequest) (*containerpb.Operation, error)
	GetNodePool(ctx context.Context, name string) (*containerpb.NodePool, error)
	ListNodePools(ctx context.Context) ([]*containerpb.NodePool, error)
	DeleteNodePool(ctx context.Context, pool *containerpb.NodePool) error
	GetNodePoolSelectKeyVal(np *containerpb.NodePool) string
	GetNodePoolBPGroupKeyVal(np *containerpb.NodePool) string
	GetNodePoolMgmtKeyVal(np *containerpb.NodePool) string
	DeleteNodePoolSelectKey(ctx context.Context, np *containerpb.NodePool) error
	IsManagedBySelf(np *containerpb.NodePool) bool
	GetContainerOperation(ctx context.Context, operationName string) (*containerpb.Operation, error)
	GetComputeOperations(ctx context.Context, operationName string) ([]*computepb.Operation, error)
	GetInstanceGroup(ctx context.Context, instanceGroupName, zone string) (*computepb.InstanceGroupManager, error)
	GetInstanceGroupErrors(ctx context.Context, instanceGroupName, zone string) ([]string, error)
	DeleteInstances(ctx context.Context, req *computepb.DeleteInstancesInstanceGroupManagerRequest) error
	GetInstance(ctx context.Context, req *computepb.GetInstanceRequest) (*computepb.Instance, error)
	ListManagedInstances(ctx context.Context, req *computepb.ListManagedInstancesInstanceGroupManagersRequest) ([]*computepb.ManagedInstance, error)
	ResizeInstanceGroup(ctx context.Context, req *computepb.ResizeInstanceGroupManagerRequest) (*computepb.Operation, error)
	GetCluster(ctx context.Context) (*containerpb.Cluster, error)
	GetNodePoolInstanceTemplates(ctx context.Context, nodePoolName string) ([]string, error)
	DeleteInstanceTemplate(ctx context.Context, instanceTemplateName string) error
}

type gcpClient struct {
	client                     *container.ClusterManagerClient
	instanceGroupClient        *compute.InstanceGroupManagersClient
	computeZoneOperationClient *compute.ZoneOperationsClient
	acceleratorsClient         *compute.AcceleratorTypesClient
	instanceTemplatesClient    *compute.InstanceTemplatesClient
	instancesClient            *compute.InstancesClient
	projectId                  string
	location                   string
	clusterId                  string
	nodeKey                    string
	nodeValue                  string
	lunaNodeSelectKey          string
	lunaNodeBPGroupKey         string
}

func (g *gcpClient) CreateNodePool(ctx context.Context, req *containerpb.CreateNodePoolRequest) (*containerpb.Operation, error) {
	return g.client.CreateNodePool(ctx, req)
}

func (g *gcpClient) GetNodePool(ctx context.Context, name string) (*containerpb.NodePool, error) {
	nodePoolNamePath := g.getNodePoolGCPPath(name)
	return g.client.GetNodePool(ctx, &containerpb.GetNodePoolRequest{
		Name: nodePoolNamePath,
	})
}

func (g *gcpClient) SetNodePoolSize(ctx context.Context, name string, targetSize int32) (*containerpb.Operation, error) {
	nodePoolNamePath := g.getNodePoolGCPPath(name)
	return g.client.SetNodePoolSize(ctx, &containerpb.SetNodePoolSizeRequest{
		NodeCount: targetSize,
		Name:      nodePoolNamePath,
	})
}

func (g *gcpClient) GetContainerOperation(ctx context.Context, operationName string) (*containerpb.Operation, error) {
	requestId := g.createValidContainerOperationId(operationName)
	return g.client.GetOperation(ctx, &containerpb.GetOperationRequest{
		Name: requestId,
	})
}

func (g *gcpClient) GetComputeOperations(ctx context.Context, operationName string) ([]*computepb.Operation, error) {
	// operationName is a list of one or more items comprised of apiType:zoneLocation:operation separated by commas
	operationList := strings.Split(operationName, ",")
	numOperations := len(operationList)
	operations := make([]*computepb.Operation, numOperations)
	for opInd := 0; opInd < numOperations; opInd++ {
		parts := strings.Split(operationList[opInd], ":")
		operation, err := g.computeZoneOperationClient.Get(ctx, &computepb.GetZoneOperationRequest{
			Operation: parts[2],
			Project:   g.projectId,
			Zone:      parts[1],
		})
		if err != nil {
			return operations, err
		}
		operations[opInd] = operation
	}
	return operations, nil
}

func (g *gcpClient) DeleteInstances(ctx context.Context, req *computepb.DeleteInstancesInstanceGroupManagerRequest) error {
	_, err := g.instanceGroupClient.DeleteInstances(ctx, req)
	return err
}

func (g *gcpClient) GetInstance(ctx context.Context, req *computepb.GetInstanceRequest) (*computepb.Instance, error) {
	return g.instancesClient.Get(ctx, req)
}

func (g *gcpClient) ListManagedInstances(ctx context.Context, req *computepb.ListManagedInstancesInstanceGroupManagersRequest) ([]*computepb.ManagedInstance, error) {
	managedInstances := make([]*computepb.ManagedInstance, 0)
	it := g.instanceGroupClient.ListManagedInstances(ctx, req)
	for {
		resp, err := it.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			return managedInstances, err
		}
		managedInstances = append(managedInstances, resp)
	}
	return managedInstances, nil
}

func (g *gcpClient) ResizeInstanceGroup(ctx context.Context, req *computepb.ResizeInstanceGroupManagerRequest) (*computepb.Operation, error) {
	op, err := g.instanceGroupClient.Resize(ctx, req)
	if err != nil {
		return nil, err
	}
	return op.Proto(), nil
}

func (g *gcpClient) GetInstanceGroup(ctx context.Context, instanceGroupName, zone string) (*computepb.InstanceGroupManager, error) {
	return g.instanceGroupClient.Get(ctx, &computepb.GetInstanceGroupManagerRequest{
		InstanceGroupManager: instanceGroupName,
		Project:              g.projectId,
		Zone:                 zone,
	})
}

func (g *gcpClient) GetInstanceGroupErrors(ctx context.Context, instanceGroupName, zone string) ([]string, error) {
	it := g.instanceGroupClient.ListErrors(ctx, &computepb.ListErrorsInstanceGroupManagersRequest{
		InstanceGroupManager: instanceGroupName,
		Project:              g.projectId,
		Zone:                 zone,
	})
	result := make([]string, 0)
	for {
		item, err := it.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			return nil, err
		}
		e := item.GetError()
		result = append(result, e.GetMessage())
	}
	return result, nil
}

func (g *gcpClient) GetNodePoolInstanceTemplates(ctx context.Context, nodePoolName string) ([]string, error) {
	req := &computepb.ListInstanceTemplatesRequest{Project: g.projectId}
	it := g.instanceTemplatesClient.List(ctx, req)
	result := make([]string, 0)
	for {
		resp, err := it.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			return nil, err
		}
		if resp.Name != nil {
			labels := resp.Properties.Labels
			if val, ok := labels["goog-k8s-node-pool-name"]; ok && val == nodePoolName {
				result = append(result, *resp.Name)
			}
		}
	}
	return result, nil
}

func (g *gcpClient) DeleteInstanceTemplate(ctx context.Context, instanceTemplateName string) error {
	_, err := g.instanceTemplatesClient.Delete(ctx, &computepb.DeleteInstanceTemplateRequest{
		Project:          g.projectId,
		InstanceTemplate: instanceTemplateName,
	})
	return err
}

func (g *gcpClient) ListNodePools(ctx context.Context) ([]*containerpb.NodePool, error) {
	resp, err := g.client.ListNodePools(ctx, &containerpb.ListNodePoolsRequest{
		Parent: g.getClusterGCPPath(),
	})
	if err != nil {
		return nil, err
	}
	return resp.NodePools, nil
}

func (g *gcpClient) DeleteNodePool(ctx context.Context, np *containerpb.NodePool) error {
	_, err := g.client.DeleteNodePool(ctx, &containerpb.DeleteNodePoolRequest{
		Name: g.getNodePoolGCPPath(np.Name),
	})
	return err
}

func (g *gcpClient) IsManagedBySelf(np *containerpb.NodePool) bool {
	return strings.HasPrefix(np.Config.GetLabels()[g.nodeKey], g.nodeValue)
}

func (g *gcpClient) GetNodePoolSelectKeyVal(np *containerpb.NodePool) string {
	return np.Config.GetLabels()[g.lunaNodeSelectKey]
}

func (g *gcpClient) GetNodePoolBPGroupKeyVal(np *containerpb.NodePool) string {
	return np.Config.GetLabels()[g.lunaNodeBPGroupKey]
}

func (g *gcpClient) GetNodePoolMgmtKeyVal(np *containerpb.NodePool) string {
	return np.Config.GetLabels()[g.nodeKey]
}

// Removes lunaNodeSelectKey label from node pool, which in turn removes it from its nodes.
// This update does not impact the nodes' power state or the pods already running on the nodes.
func (g *gcpClient) DeleteNodePoolSelectKey(ctx context.Context, np *containerpb.NodePool) error {
	labels := np.Config.GetLabels()
	delete(labels, g.lunaNodeSelectKey)
	nodeLabels := &containerpb.NodeLabels{Labels: labels}
	req := &containerpb.UpdateNodePoolRequest{
		Name:   g.getNodePoolGCPPath(np.Name),
		Labels: nodeLabels,
	}
	_, err := g.client.UpdateNodePool(ctx, req)
	return err
}

func (g *gcpClient) getClusterGCPPath() string {
	return fmt.Sprintf("projects/%s/locations/%s/clusters/%s", g.projectId, g.location, g.clusterId)
}

func (g *gcpClient) getNodePoolGCPPath(nodePoolId string) string {
	return fmt.Sprintf("%s/nodePools/%s", g.getClusterGCPPath(), nodePoolId)
}

func (g *gcpClient) createValidContainerOperationId(operationName string) string {
	parts := strings.Split(operationName, ":")
	return fmt.Sprintf("projects/%s/locations/%s/operations/%s", g.projectId, parts[1], parts[2])
}

func (g *gcpClient) GetCluster(ctx context.Context) (*containerpb.Cluster, error) {
	return g.client.GetCluster(ctx, &containerpb.GetClusterRequest{
		Name: g.getClusterGCPPath(),
	})
}

type GPUPricing struct {
	Name  string
	Price string
}

func (g *GPUPricing) GetPriceAsFloat64() float64 {
	f, _ := strconv.ParseFloat(g.Price, 64)
	return f
}

type SKUClient struct {
	ctx context.Context
	c   *billing.CloudCatalogClient
}

type GPUAccelerator struct {
	Name    string
	SKU     string
	MaxGpu  int32
	Pricing GPUPricing
}

func skipAccelerator(accelerator *computepb.AcceleratorType) bool {
	name := accelerator.GetName()
	if name == "" {
		klog.Warningf("Empty accelerator name: %#v", accelerator)
		return true
	}
	if strings.HasSuffix(name, "-vws") {
		klog.V(3).Infof("skipping virtual-workstation accelerator: %s", name)
		return true
	}
	if strings.HasPrefix(name, "ct") || strings.HasPrefix(name, "tpu") {
		klog.V(3).Infof("skipping tpu accelerator: %s", name)
		return true
	}
	if strings.HasSuffix(name, "-gb200") || strings.HasSuffix(name, "-gb300") {
		klog.V(3).Infof("skipping gb200/gb300 superchip accelerator: %s", name)
		return true
	}
	return false
}

func (g *gcpClient) GetGPUsInZone(ctx context.Context, zone string) ([]*GPUAccelerator, error) {
	req := &computepb.AggregatedListAcceleratorTypesRequest{
		Project: g.projectId,
	}
	var result []*GPUAccelerator
	it := g.acceleratorsClient.AggregatedList(ctx, req)
	for {
		resp, err := it.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			return nil, err
		}

		z := strings.TrimPrefix(resp.Key, "zones/")
		if zone == z {
			for _, acc := range resp.Value.AcceleratorTypes {
				if skipAccelerator(acc) {
					continue
				}

				// parse GPU SKU (V100, P4, A100, etc.) from name
				accName := acc.GetName()

				if strings.HasSuffix(accName, "rtx-pro-6000") {
					accName = NVIDIA_RTX6000_GPU_NAME
				}
				if strings.HasSuffix(accName, "-l4") {
					accName = NVIDIA_L4_GPU_NAME
				}
				if accName == "nvidia-h100-mega-80gb" {
					accName = NVIDIA_H100_MEGA_GPU_NAME
				}
				if accName == "nvidia-h200-141gb" {
					accName = NVIDIA_H200_GPU_NAME
				}

				gpuAcc := GPUAccelerator{
					Name:   accName,
					SKU:    acceleratorNameToSKU(accName),
					MaxGpu: *acc.MaximumCardsPerInstance,
				}
				klog.V(4).Infof("Zone %s gpuAcc %v", zone, gpuAcc)
				result = append(result, &gpuAcc)
			}

		}

	}
	return result, nil
}

func NewSKUClient(ctx context.Context) (*SKUClient, error) {
	billingClient, err := billing.NewCloudCatalogClient(ctx)
	if err != nil {
		return nil, err
	}
	return &SKUClient{ctx: ctx, c: billingClient}, nil
}

func (s *SKUClient) ListOnDemandComputeSKUs() ([]*billingpb.Sku, error) {
	var result []*billingpb.Sku
	it := s.c.ListSkus(s.ctx, &billingpb.ListSkusRequest{
		Parent: "services/6F81-5844-456A",
	})
	for {
		resp, err := it.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			klog.Error(err)
			return nil, err
		}
		if isGPUOndemandCategory(resp.Category) {
			result = append(result, resp)

		}
	}
	return result, nil
}

func resolveProjectID(
	ctx context.Context,
	containerClient *container.ClusterManagerClient,
	location,
	clusterId string,
) (string, error) {
	tryGetCluster := func(projectId string) bool {
		clusterPath := fmt.Sprintf(
			"projects/%s/locations/%s/clusters/%s",
			projectId,
			location,
			clusterId,
		)
		_, err := containerClient.GetCluster(ctx, &containerpb.GetClusterRequest{
			Name: clusterPath,
		})
		return err == nil
	}

	klog.V(2).Infof(
		"Searching for cluster %q at location %q in accessible projects",
		clusterId,
		location,
	)

	projectId, searchedProjects, err := findProjectsForCluster(ctx, clusterId, tryGetCluster)
	if err != nil {
		return "", err
	}
	if projectId == "" {
		if searchedProjects == 0 {
			return "", fmt.Errorf(
				"cluster %q not found at location %q: no projects accessible via "+
					"Resource Manager API. Set gcp.projectId in config to specify it directly",
				clusterId,
				location,
			)
		}
		return "", fmt.Errorf(
			"cluster %q not found in %d accessible project(s) at location %q; "+
				"set gcp.projectId in config to specify it directly",
			clusterId,
			searchedProjects,
			location,
		)
	}
	return projectId, nil
}

func findProjectsForCluster(
	ctx context.Context,
	clusterId string,
	tryGetCluster func(string) bool,
) (string, int, error) {
	rmClient, err := resourcemanager.NewProjectsClient(ctx)
	if err != nil {
		return "", 0, fmt.Errorf("could not create resource manager client: %w", err)
	}
	defer rmClient.Close()

	searchedProjects := 0
	it := rmClient.SearchProjects(ctx, &resourcemanagerpb.SearchProjectsRequest{})
	for {
		project, err := it.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			return "", searchedProjects, fmt.Errorf(
				"error searching projects: %w; set gcp.projectId in config to bypass project search",
				err,
			)
		}
		if project.State != resourcemanagerpb.Project_ACTIVE {
			continue
		}
		searchedProjects++
		klog.V(4).Infof(
			"Searching project %q (state=%s)",
			project.ProjectId,
			project.State,
		)
		if tryGetCluster(project.ProjectId) {
			klog.V(2).Infof(
				"Found cluster %q in project %q",
				clusterId,
				project.ProjectId,
			)
			return project.ProjectId, searchedProjects, nil
		}
	}

	return "", searchedProjects, nil
}

func NewClient(
	ctx context.Context,
	location,
	clusterId,
	projectId,
	nodeKey,
	nodeValue,
	lunaNodeSelectKey,
	lunaNodeBPGroupKey string,
) (*gcpClient, error) {
	c, err := container.NewClusterManagerClient(ctx)
	if err != nil {
		return nil, err
	}
	ic, err := compute.NewInstanceGroupManagersRESTClient(ctx)
	if err != nil {
		return nil, err
	}

	czo, err := compute.NewZoneOperationsRESTClient(ctx)
	if err != nil {
		return nil, err
	}

	if projectId == "" {
		projectId, err = resolveProjectID(ctx, c, location, clusterId)
		if err != nil {
			return nil, err
		}
	}

	acc, err := compute.NewAcceleratorTypesRESTClient(ctx)
	if err != nil {
		return nil, err
	}

	itc, err := compute.NewInstanceTemplatesRESTClient(ctx)
	if err != nil {
		return nil, err
	}

	instc, err := compute.NewInstancesRESTClient(ctx)
	if err != nil {
		return nil, err
	}

	return &gcpClient{
		client:                     c,
		instanceGroupClient:        ic,
		computeZoneOperationClient: czo,
		acceleratorsClient:         acc,
		instanceTemplatesClient:    itc,
		instancesClient:            instc,
		projectId:                  projectId,
		location:                   location,
		clusterId:                  clusterId,
		nodeKey:                    nodeKey,
		nodeValue:                  nodeValue,
		lunaNodeSelectKey:          lunaNodeSelectKey,
		lunaNodeBPGroupKey:         lunaNodeBPGroupKey,
	}, nil
}
