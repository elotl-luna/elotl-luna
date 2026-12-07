// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package oci

import (
	"context"
	"testing"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/oracle/oci-go-sdk/v65/common"
	"github.com/oracle/oci-go-sdk/v65/containerengine"
	"github.com/oracle/oci-go-sdk/v65/core"
	"github.com/oracle/oci-go-sdk/v65/identity"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var TestShapes []string = []string{
	"VM.Optimized3.Flex",
	"VM.Standard.A1.Flex",
	"VM.Standard.E2.1",
	"VM.Standard.E2.2",
	"VM.Standard.E2.4",
	"VM.Standard.E2.8",
	"VM.Standard.E3.Flex",
	"VM.Standard.E4.Flex",
	"VM.Standard1.1",
	"VM.Standard1.2",
	"VM.Standard2.1",
	"VM.Standard2.2",
}

func TestOciFindNodeTypesWithCapacity(t *testing.T) {
	availableComputeShapes := make(map[string]struct{})

	for _, shape := range TestShapes {
		availableComputeShapes[shape] = struct{}{}
	}

	testCases := []struct {
		name           string
		requiredCpu    string
		requiredMemory string

		bestArm64NodeType string
		bestAmd64NodeType string
	}{
		{
			name:              "include_arm",
			requiredCpu:       "100m",
			requiredMemory:    "100Mi",
			bestArm64NodeType: "VM.Standard.A1.Flex.1.2",
			bestAmd64NodeType: "VM.Standard.E3.Flex.2.2",
		},
		{
			name:              "include_arm_large",
			requiredCpu:       "3.5",
			requiredMemory:    "15.5Gi",
			bestArm64NodeType: "VM.Standard.A1.Flex.4.18",
			bestAmd64NodeType: "VM.Standard.E3.Flex.4.18",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			oci := CloudProviderOci{
				availableComputeShapes: availableComputeShapes,
			}

			cpu := resource.MustParse(testCase.requiredCpu)
			mem := resource.MustParse(testCase.requiredMemory)
			gpu := resource.MustParse("0")

			allShapes := oci.FindNodeTypesWithCapacity(
				context.TODO(),
				&cloudprovider.NodeTypeRequirements{
					NodeTypeSpec: cloudprovider.NodeTypeSpec{
						Cpu:     &cpu,
						Memory:  &mem,
						GPU:     &gpu,
						NumPods: 1,
					},
				},
			)

			var (
				bestArm64NodeType string
				bestAmd64NodeType string
			)
			for _, shape := range allShapes {
				_, found := availableComputeShapes[shape.Name]
				assert.True(t, found, shape.Name)
				switch shape.Architecture {
				case cloudprovider.Amd64Architecture:
					if bestAmd64NodeType == "" {
						bestAmd64NodeType = shape.PoolName
					}
				case cloudprovider.Arm64Architecture:
					if bestArm64NodeType == "" {
						bestArm64NodeType = shape.PoolName
					}
				}
			}

			assert.Equal(t, testCase.bestAmd64NodeType, bestAmd64NodeType)
			assert.Equal(t, testCase.bestArm64NodeType, bestArm64NodeType)
		})
	}

}

func TestBuildPlacementConfigs(t *testing.T) {
	notRegional := "not-regional"
	regional := "regional"
	publicSubnet := "public-subnet"
	cases := []struct {
		name                    string
		subnets                 []core.Subnet
		ads                     []identity.AvailabilityDomain
		expectedPlacementConfig []containerengine.NodePoolPlacementConfigDetails
		expectedSubnetIds       []string
	}{
		{
			name: "happy path",
			subnets: []core.Subnet{
				{
					Id:                     common.String(notRegional),
					AvailabilityDomain:     common.String("ad-1"),
					ProhibitPublicIpOnVnic: common.Bool(true),
				},
				{
					Id:                     common.String(regional),
					ProhibitPublicIpOnVnic: common.Bool(true),
				},
				{
					Id:                     common.String(publicSubnet),
					ProhibitPublicIpOnVnic: common.Bool(false),
				},
			},
			ads: []identity.AvailabilityDomain{
				{
					Name: common.String("ad-1"),
				},
				{
					Name: common.String("ad-2"),
				},
			},
			expectedPlacementConfig: []containerengine.NodePoolPlacementConfigDetails{
				{
					SubnetId:           common.String(notRegional),
					AvailabilityDomain: common.String("ad-1"),
				},
				// associate regional subnet with all ADs
				{
					SubnetId:           common.String(regional),
					AvailabilityDomain: common.String("ad-1"),
				},
				{
					SubnetId:           common.String(regional),
					AvailabilityDomain: common.String("ad-2"),
				},
			},
			expectedSubnetIds: []string{regional},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := buildPlacementConfigs(tc.subnets, tc.ads, false)
			assert.Equal(t, tc.expectedPlacementConfig, got)
			regionalPrivateSubnetIds := getRegionalPrivateSubnets(tc.subnets)
			assert.Equal(t, tc.expectedSubnetIds, regionalPrivateSubnetIds)
		})
	}
}

type OCIClientMock struct {
	getCluster                      func(ctx context.Context, clusterId *string) (*containerengine.Cluster, error)
	listAvailabilityDomains         func(ctx context.Context, clusterId *string) ([]identity.AvailabilityDomain, error)
	listSubnets                     func(ctx context.Context, compartmentId, vcnId *string) ([]core.Subnet, error)
	getNodePoolOptions              func(ctx context.Context, clusterId *string) (*containerengine.NodePoolOptions, error)
	listNodePool                    func(ctx context.Context, compartmentId, clusterId, name *string) (*containerengine.NodePoolSummary, error)
	getWorkRequest                  func(ctx context.Context, workRequestId *string) (*containerengine.WorkRequest, error)
	listWorkRequestLogs             func(ctx context.Context, compartmentId, workRequestId *string) ([]containerengine.WorkRequestLogEntry, error)
	terminateInstance               func(ctx context.Context, instanceId *string) error
	createNodePool                  func(ctx context.Context, cluster *containerengine.Cluster, newPoolName, nodeShape, imageId *string, initialSize int, ocpus, memoryInGBs *float32, labels []containerengine.KeyValue, placementConfig []containerengine.NodePoolPlacementConfigDetails, nodeTags map[string]string, maxPodsPerNodeOption uint) (*string, error)
	updateNodePoolTargetSize        func(ctx context.Context, nodePoolId *string, targetSize *int) (*string, error)
	updateNodePoolInitialNodeLabels func(ctx context.Context, nodePoolId *string, initialNodeLabels []containerengine.KeyValue) (*string, error)
	deleteNodePool                  func(ctx context.Context, nodePoolId *string) (*string, error)
}

func (oci *OCIClientMock) GetCluster(ctx context.Context, clusterId *string) (*containerengine.Cluster, error) {
	return oci.getCluster(ctx, clusterId)
}

func (oci *OCIClientMock) ListAvailabilityDomains(ctx context.Context, compartmentId *string) ([]identity.AvailabilityDomain, error) {
	return oci.listAvailabilityDomains(ctx, compartmentId)
}

func (oci *OCIClientMock) ListSubnets(ctx context.Context, compartmentId, vcnId *string) ([]core.Subnet, error) {
	return oci.listSubnets(ctx, compartmentId, vcnId)
}

func (oci *OCIClientMock) GetNodePoolOptions(ctx context.Context, clusterId *string) (*containerengine.NodePoolOptions, error) {
	return oci.getNodePoolOptions(ctx, clusterId)
}

func (oci *OCIClientMock) ListNodePool(ctx context.Context, compartmentId, clusterId, name *string) (*containerengine.NodePoolSummary, error) {
	return oci.listNodePool(ctx, compartmentId, clusterId, name)
}

func (oci *OCIClientMock) GetWorkRequest(ctx context.Context, workRequestId *string) (*containerengine.WorkRequest, error) {
	return oci.getWorkRequest(ctx, workRequestId)
}

func (oci *OCIClientMock) ListWorkRequestLogs(ctx context.Context, compartmentId, workRequestId *string) ([]containerengine.WorkRequestLogEntry, error) {
	return oci.listWorkRequestLogs(ctx, compartmentId, workRequestId)
}

func (oci *OCIClientMock) TerminateInstance(ctx context.Context, instanceId *string) error {
	return oci.terminateInstance(ctx, instanceId)
}

func (oci *OCIClientMock) CreateNodePool(ctx context.Context, cluster *containerengine.Cluster, newPoolName, nodeShape, imageId *string, initialSize int, ocpus, memoryInGBs *float32, labels []containerengine.KeyValue, placementConfig []containerengine.NodePoolPlacementConfigDetails, nodeTags map[string]string, maxPodsPerNodeOption uint) (*string, error) {
	return oci.createNodePool(ctx, cluster, newPoolName, nodeShape, imageId, initialSize, ocpus, memoryInGBs, labels, placementConfig, nodeTags, maxPodsPerNodeOption)
}

func (oci *OCIClientMock) UpdateNodePoolTargetSize(ctx context.Context, nodePoolId *string, targetSize *int) (*string, error) {
	return oci.updateNodePoolTargetSize(ctx, nodePoolId, targetSize)
}

func (oci *OCIClientMock) UpdateNodePoolInitialNodeLabels(ctx context.Context, nodePoolId *string, initialNodeLabels []containerengine.KeyValue) (*string, error) {
	return oci.updateNodePoolInitialNodeLabels(ctx, nodePoolId, initialNodeLabels)
}

func (oci *OCIClientMock) DeleteNodePool(ctx context.Context, nodePoolId *string) (*string, error) {
	return oci.deleteNodePool(ctx, nodePoolId)
}

// func TestCloudProviderOci_ScaleUpNodePool(t *testing.T) {
//	cases := []struct {
//		name      string
//		ociClient OciClient
//	}{
//		{
//			name: "bin selection cannot update node pool",
//			ociClient: &OCIClientMock{
//				listNodePool: func(ctx context.Context, compartmentId, clusterId, name *string) (*containerengine.NodePoolSummary, error) {
//					return &containerengine.NodePoolSummary{
//						Name: common.String("existing-node-pool"),
//					}, nil
//				},
//			},
//		},
//	}
//
//	for _, tc := range cases {
//		t.Run(tc.name, func(t *testing.T) {
//			ociCloudProvider := &CloudProviderOci{
//				OciClient: tc.ociClient,
//			}
//			nodeLabels := make(map[string]string)
//			nodeType := cloudprovider.NodeType{Name: "dummy"}
//			scaleRequest := cloudprovider.ScaleRequest{
//				NodeType:   nodeType,
//				NodeLabels: nodeLabels,
//				NumNodes:   1,
//			}
//			requestID, err := ociCloudProvider.ScaleUpNodePool(context.TODO(), &scaleRequest, "existing-node-pool", nil)
//			assert.Nil(t, requestID)
//			assert.Error(t, err)
//			assert.Equal(t, "attempting to update node pool existing-node-pool, this shouldn't happen in bin-selection mode", err.Error())
//		})
//	}
// }

func stringPtr(s string) *string {
	return &s
}

func TestMatchNodePoolConfig(t *testing.T) {
	var name = "foo"
	var shape = "shape"
	oci := CloudProviderOci{
		nodePoolNameKey: "node.elotl.co/node-pool-name",
	}
	npMatch := oci.matchNodePoolConfig(
		&containerengine.NodePoolSummary{
			Name:      &name,
			NodeShape: &shape,
		},
		&cloudprovider.ScaleRequest{
			NodeType: cloudprovider.NodeType{
				Name: shape,
			},
		},
	)
	require.True(
		t,
		npMatch,
	)
	nsMatch := nodeShapeMatch(
		&containerengine.NodePoolSummary{
			Name:      &name,
			NodeShape: &shape,
		},
		&cloudprovider.ScaleRequest{
			NodeType: cloudprovider.NodeType{
				Name: shape,
			},
		},
	)
	require.True(
		t,
		nsMatch,
	)

	var labels = []containerengine.KeyValue{
		{Key: stringPtr("foo"), Value: stringPtr("foo")},
		{Key: stringPtr("bar"), Value: stringPtr("bar")},
	}
	npMatch = oci.matchNodePoolConfig(
		&containerengine.NodePoolSummary{
			Name:              &name,
			NodeShape:         &shape,
			InitialNodeLabels: labels,
		},
		&cloudprovider.ScaleRequest{
			NodeType: cloudprovider.NodeType{
				Name: shape,
			},
			NodeLabels: map[string]string{
				"foo": "foo",
				"bar": "bar",
			},
		},
	)
	require.True(
		t,
		npMatch,
	)

	npMatch = oci.matchNodePoolConfig(
		&containerengine.NodePoolSummary{Name: &name},
		&cloudprovider.ScaleRequest{},
	)
	require.False(
		t,
		npMatch,
	)
	nsMatch = nodeShapeMatch(
		&containerengine.NodePoolSummary{Name: &name},
		&cloudprovider.ScaleRequest{},
	)
	require.False(
		t,
		nsMatch,
	)

	npMatch = oci.matchNodePoolConfig(
		&containerengine.NodePoolSummary{
			Name:      &name,
			NodeShape: &shape,
		},
		&cloudprovider.ScaleRequest{
			NodeType: cloudprovider.NodeType{
				Name: "othershape",
			},
		},
	)
	require.False(
		t,
		npMatch,
	)
	nsMatch = nodeShapeMatch(
		&containerengine.NodePoolSummary{
			Name:      &name,
			NodeShape: &shape,
		},
		&cloudprovider.ScaleRequest{
			NodeType: cloudprovider.NodeType{
				Name: "othershape",
			},
		},
	)
	require.False(
		t,
		nsMatch,
	)

	npMatch = oci.matchNodePoolConfig(
		&containerengine.NodePoolSummary{
			Name:              &name,
			NodeShape:         &shape,
			InitialNodeLabels: labels,
		},
		&cloudprovider.ScaleRequest{
			NodeType: cloudprovider.NodeType{
				Name: shape,
			},
			NodeLabels: map[string]string{
				"different": "labels",
			},
		},
	)
	require.False(
		t,
		npMatch,
	)
}

func TestIsFamily(t *testing.T) {
	var c = CloudProviderOci{}
	require.True(t, c.IsFamily("VM.GPU.A10.1", "GPU.A10"))
	require.True(t, c.IsFamily("VM.GPU3.4", "GPU3"))
	require.False(t, c.IsFamily("VM.GPU3.4", "GPU"))
	require.True(t, c.IsFamily("VM.DenseIO1.16", "DenseIO1"))
	require.True(t, c.IsFamily("VM.Standard2.16", "Standard2"))
	require.True(t, c.IsFamily("VM.Standard.E2.1.Micro", "Standard.E2.1.Micro"))
}
