// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"fmt"
	"testing"

	"cloud.google.com/go/compute/apiv1/computepb"
	"cloud.google.com/go/container/apiv1/containerpb"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type fakeGCPClient struct {
	createNodePool               func(ctx context.Context, req *containerpb.CreateNodePoolRequest) (*containerpb.Operation, error)
	getNodePool                  func(ctx context.Context, name string) (*containerpb.NodePool, error)
	getContainerOperation        func(ctx context.Context, operationName string) (*containerpb.Operation, error)
	getComputeOperations         func(ctx context.Context, operationName string) ([]*computepb.Operation, error)
	deleteInstances              func(ctx context.Context, req *computepb.DeleteInstancesInstanceGroupManagerRequest) error
	getInstance                  func(ctx context.Context, req *computepb.GetInstanceRequest) (*computepb.Instance, error)
	listManagedInstances         func(ctx context.Context, req *computepb.ListManagedInstancesInstanceGroupManagersRequest) ([]*computepb.ManagedInstance, error)
	resizeInstanceGroup          func(ctx context.Context, req *computepb.ResizeInstanceGroupManagerRequest) (*computepb.Operation, error)
	getCluster                   func(ctx context.Context) (*containerpb.Cluster, error)
	getInstanceGroup             func(ctx context.Context, instanceGroupName string) (*computepb.InstanceGroupManager, error)
	getInstanceGroupErrors       func(ctx context.Context, instanceGroupName string) ([]string, error)
	listNodePools                func(ctx context.Context) ([]*containerpb.NodePool, error)
	deleteNodePool               func(ctx context.Context, pool *containerpb.NodePool) error
	isManagedBySelf              func(pool *containerpb.NodePool) bool
	getNodePoolSelectKeyVal      func(pool *containerpb.NodePool) string
	getNodePoolBPGroupKeyVal     func(pool *containerpb.NodePool) string
	getNodePoolMgmtKeyVal        func(pool *containerpb.NodePool) string
	deleteNodePoolSelectKey      func(ctx context.Context, pool *containerpb.NodePool) error
	getNodePoolInstanceTemplates func(ctx context.Context, nodePoolName string) ([]string, error)
	deleteInstanceTemplate       func(ctx context.Context, instanceTemplateName string) error
}

func (f *fakeGCPClient) CreateNodePool(ctx context.Context, req *containerpb.CreateNodePoolRequest) (*containerpb.Operation, error) {
	return f.createNodePool(ctx, req)
}

func (f *fakeGCPClient) GetNodePool(ctx context.Context, name string) (*containerpb.NodePool, error) {
	return f.getNodePool(ctx, name)
}

func (f *fakeGCPClient) GetContainerOperation(ctx context.Context, operationName string) (*containerpb.Operation, error) {
	return f.getContainerOperation(ctx, operationName)
}

func (f *fakeGCPClient) GetComputeOperations(ctx context.Context, operationName string) ([]*computepb.Operation, error) {
	return f.getComputeOperations(ctx, operationName)
}

func (f *fakeGCPClient) DeleteInstances(ctx context.Context, req *computepb.DeleteInstancesInstanceGroupManagerRequest) error {
	return f.deleteInstances(ctx, req)
}

func (f *fakeGCPClient) GetInstance(ctx context.Context, req *computepb.GetInstanceRequest) (*computepb.Instance, error) {
	return f.getInstance(ctx, req)
}

func (f *fakeGCPClient) ListManagedInstances(ctx context.Context, req *computepb.ListManagedInstancesInstanceGroupManagersRequest) ([]*computepb.ManagedInstance, error) {
	return f.listManagedInstances(ctx, req)
}

func (f *fakeGCPClient) ResizeInstanceGroup(ctx context.Context, req *computepb.ResizeInstanceGroupManagerRequest) (*computepb.Operation, error) {
	return f.resizeInstanceGroup(ctx, req)
}

func (f *fakeGCPClient) GetCluster(ctx context.Context) (*containerpb.Cluster, error) {
	return f.getCluster(ctx)
}

func (f *fakeGCPClient) GetInstanceGroup(ctx context.Context, instanceGroupName, zone string) (*computepb.InstanceGroupManager, error) {
	return f.getInstanceGroup(ctx, instanceGroupName)
}

func (f *fakeGCPClient) GetInstanceGroupErrors(ctx context.Context, instanceGroupName, zone string) ([]string, error) {
	return f.getInstanceGroupErrors(ctx, instanceGroupName)
}

func (f *fakeGCPClient) DeleteNodePool(ctx context.Context, pool *containerpb.NodePool) error {
	return f.deleteNodePool(ctx, pool)
}

func (f *fakeGCPClient) ListNodePools(ctx context.Context) ([]*containerpb.NodePool, error) {
	return f.listNodePools(ctx)
}

func (f *fakeGCPClient) IsManagedBySelf(pool *containerpb.NodePool) bool {
	return f.isManagedBySelf(pool)
}

func (f *fakeGCPClient) GetNodePoolSelectKeyVal(pool *containerpb.NodePool) string {
	return f.getNodePoolSelectKeyVal(pool)
}

func (f *fakeGCPClient) GetNodePoolBPGroupKeyVal(pool *containerpb.NodePool) string {
	return f.getNodePoolBPGroupKeyVal(pool)
}

func (f *fakeGCPClient) GetNodePoolMgmtKeyVal(pool *containerpb.NodePool) string {
	return f.getNodePoolMgmtKeyVal(pool)
}

func (f *fakeGCPClient) DeleteNodePoolSelectKey(ctx context.Context, pool *containerpb.NodePool) error {
	return f.deleteNodePoolSelectKey(ctx, pool)
}

func (f *fakeGCPClient) GetNodePoolInstanceTemplates(ctx context.Context, nodePoolName string) ([]string, error) {
	return f.getNodePoolInstanceTemplates(ctx, nodePoolName)
}

func (f *fakeGCPClient) DeleteInstanceTemplate(ctx context.Context, instanceTemplateName string) error {
	return f.deleteInstanceTemplate(ctx, instanceTemplateName)
}

func TestGetInstanceGroupName(t *testing.T) {
	const (
		project = "https://www.googleapis.com/compute/v1/projects/example-project/"
		groupA  = project + "zones/us-central1-a/instanceGroupManagers/group-a"
		groupB  = project + "zones/us-central1-b/instanceGroupManagers/group-b"
	)
	cases := []struct {
		name     string
		urls     []string
		location string
		wantName string
		wantZone string
	}{
		{
			name:     "zonal",
			urls:     []string{groupA, groupB},
			location: "us-central1-b",
			wantName: "group-b",
			wantZone: "us-central1-b",
		},
		{
			name:     "regional",
			urls:     []string{groupA, groupB},
			location: "us-central1",
			wantName: "group-a",
			wantZone: "us-central1-a",
		},
		{
			name:     "query is not part of the group name",
			urls:     []string{groupA + "?alt=json"},
			location: "us-central1-a",
			wantName: "group-a",
			wantZone: "us-central1-a",
		},
		{
			name:     "valid relative path after malformed URL",
			urls:     []string{"bad", "projects/example-project/zones/us-central1-b/instanceGroupManagers/group-b"},
			location: "us-central1-b",
			wantName: "group-b",
			wantZone: "us-central1-b",
		},
		{name: "empty URL", urls: []string{""}, location: "us-central1"},
		{name: "too short", urls: []string{"projects/example-project"}, location: "us-central1"},
		{name: "invalid escape", urls: []string{groupA + "%zz"}, location: "us-central1"},
		{name: "missing zones", urls: []string{project + "us-central1-a/instanceGroupManagers/group-a"}, location: "us-central1"},
		{name: "wrong resource", urls: []string{project + "zones/us-central1-a/instances/vm"}, location: "us-central1"},
		{name: "missing name", urls: []string{project + "zones/us-central1-a/instanceGroupManagers/"}, location: "us-central1"},
		{name: "different region", urls: []string{groupA}, location: "us-east1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pool := &containerpb.NodePool{InstanceGroupUrls: tc.urls}
			name, zone, err := GetInstanceGroupName(pool, "pool", tc.location)
			if tc.wantName == "" {
				assert.Error(t, err)
				assert.Nil(t, name)
				assert.Nil(t, zone)
				return
			}
			if assert.NoError(t, err) {
				assert.Equal(t, tc.wantName, *name)
				assert.Equal(t, tc.wantZone, *zone)
			}
		})
	}
}

func Test_ScaleUp_NodePool_WithFake(t *testing.T) {
	cpGoogle := &CloudProviderGoogle{
		client: &fakeGCPClient{
			getCluster: func(_ context.Context) (*containerpb.Cluster, error) {
				return nil, nil
			},
			getNodePool: func(ctx context.Context, name string) (*containerpb.NodePool, error) {
				madeName := makeNodePoolName("projects/example-project/locations/us-central1-c/clusters/test-cluster-1/nodePools/pool-1")
				if name == madeName {
					resp := &containerpb.NodePool{
						InstanceGroupUrls: []string{"projects/example-project/zones/us-central1-c/instanceGroupManagers/fake-cluster-default-pool-fe13c6e6-grp"},
						Locations:         []string{"us-central1-c"},
						Config:            &containerpb.NodeConfig{MachineType: "machine-type"},
					}
					return resp, nil
				}
				return nil, fmt.Errorf("Not found: node pool")
			},
			getInstanceGroup: func(ctx context.Context, instanceGroupName string) (*computepb.InstanceGroupManager, error) {
				targetSize := int32(1)
				return &computepb.InstanceGroupManager{TargetSize: &targetSize}, nil
			},
			createNodePool: func(ctx context.Context, req *containerpb.CreateNodePoolRequest) (*containerpb.Operation, error) {
				resp := &containerpb.Operation{
					Name: "operation_create",
				}
				return resp, nil
			},
			resizeInstanceGroup: func(ctx context.Context, req *computepb.ResizeInstanceGroupManagerRequest) (*computepb.Operation, error) {
				name := "operation_resize"
				return &computepb.Operation{
					Name: &name,
				}, nil
			},
		},
		projectId: "example-project",
		location:  "us-central1-c",
		clusterId: "test-cluster-1",
	}

	cases := []struct {
		name                  string
		nodePoolName          string
		expectedOperationName string
	}{
		{
			name:                  "set size when scaling up existing node pool",
			nodePoolName:          "projects/example-project/locations/us-central1-c/clusters/test-cluster-1/nodePools/pool-1",
			expectedOperationName: "compute:us-central1-c:operation_resize",
		},
		{
			name:                  "create node pool when scaling up not existing node pool",
			nodePoolName:          "projects/example-project/locations/us-central1-c/clusters/test-cluster-1/nodePools/pool-2",
			expectedOperationName: "container:us-central1-c:operation_create",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			name, err := cpGoogle.ScaleUpNodePool(context.TODO(), &cloudprovider.ScaleRequest{
				NumNodes:          1,
				NodeDestinationId: "dummy",
				IsBinSelect:       true,
				NodeType: cloudprovider.NodeType{
					Name: "machine-type",
				},
			}, tc.nodePoolName)

			assert.Nil(t, err)
			assert.Equal(t, tc.expectedOperationName, *name)
		})
	}

}

// Exercises checkNewNodePoolMIGError's detection path: once the newly-created node pool's instance group
// is visible and GetInstanceGroupErrors reports a stockout, ScaleUpNodePool must surface that as a packed
// error rather than returning the create operation as if it had succeeded. Both fakes respond on their
// first poll, so this runs near-instantly instead of paying waitForNodePool/waitForInstanceGroupErrors' timeouts.
func Test_ScaleUp_NodePool_MIGError_WithFake(t *testing.T) {
	nodePoolName := "projects/example-project/locations/us-central1-c/clusters/test-cluster-1/nodePools/pool-migerr"
	madeName := makeNodePoolName(nodePoolName)
	created := false // flips once CreateNodePool is called, simulating the node pool becoming visible via GetNodePool

	cpGoogle := &CloudProviderGoogle{
		client: &fakeGCPClient{
			getCluster: func(_ context.Context) (*containerpb.Cluster, error) {
				return nil, nil
			},
			getNodePool: func(ctx context.Context, name string) (*containerpb.NodePool, error) {
				if name == madeName && created {
					return &containerpb.NodePool{
						InstanceGroupUrls: []string{"projects/example-project/zones/us-central1-c/instanceGroupManagers/fake-cluster-migerr-pool-grp"},
						Locations:         []string{"us-central1-c"},
						Config:            &containerpb.NodeConfig{MachineType: "machine-type"},
					}, nil
				}
				return nil, fmt.Errorf("Not found: node pool")
			},
			createNodePool: func(ctx context.Context, req *containerpb.CreateNodePoolRequest) (*containerpb.Operation, error) {
				created = true
				return &containerpb.Operation{Name: "operation_create"}, nil
			},
			getInstanceGroupErrors: func(ctx context.Context, instanceGroupName string) ([]string, error) {
				return []string{"The zone 'us-central1-c' does not have enough resources available to fulfill the request."}, nil
			},
		},
		projectId: "example-project",
		location:  "us-central1-c",
		clusterId: "test-cluster-1",
	}

	name, err := cpGoogle.ScaleUpNodePool(context.TODO(), &cloudprovider.ScaleRequest{
		NumNodes:          1,
		NodeDestinationId: "dummy-migerr",
		IsBinSelect:       true,
		NodeType: cloudprovider.NodeType{
			Name: "machine-type",
		},
	}, nodePoolName)

	assert.Nil(t, err)
	if assert.NotNil(t, name) {
		assert.Equal(t, *packError("us-central1-c", ErrorInstanceTypeOutOfStock), *name)
	}
}

func Test_ScaleDown_NodePool_WithFake(t *testing.T) {
	cpGoogle := &CloudProviderGoogle{
		client: &fakeGCPClient{
			getNodePool: func(ctx context.Context, name string) (*containerpb.NodePool, error) {
				if name == "projects/example-project/locations/us-central1-c/clusters/test-cluster-1/nodePools/pool-1" {
					resp := &containerpb.NodePool{
						InitialNodeCount:  1,
						InstanceGroupUrls: []string{"projects/example-project/zones/us-central1-c/instanceGroupManagers/fake-cluster-default-pool-fe13c6e6-grp"},
						Locations:         []string{"us-central1-c"},
					}
					return resp, nil
				}
				return nil, fmt.Errorf("Not found: node pool")
			},
			createNodePool: func(ctx context.Context, req *containerpb.CreateNodePoolRequest) (*containerpb.Operation, error) {
				resp := &containerpb.Operation{
					Name: "operation_create",
				}
				return resp, nil
			},
			getInstanceGroup: func(ctx context.Context, instanceGroupName string) (*computepb.InstanceGroupManager, error) {
				targetSize := int32(1)
				return &computepb.InstanceGroupManager{TargetSize: &targetSize}, nil
			},
			resizeInstanceGroup: func(ctx context.Context, req *computepb.ResizeInstanceGroupManagerRequest) (*computepb.Operation, error) {
				name := "operation_resize"
				return &computepb.Operation{
					Name: &name,
				}, nil
			},
		},
		projectId: "example-project",
		location:  "us-central1-c",
		clusterId: "test-cluster-1",
	}

	cases := []struct {
		name         string
		nodePoolName string
	}{
		{
			name:         "set size when scaling up existing node pool",
			nodePoolName: "projects/example-project/locations/us-central1-c/clusters/test-cluster-1/nodePools/pool-1",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			scaleUpError := cloudprovider.ScaleUpError{
				Code:           cloudprovider.NodeCreationErrorScaleUpTimeoutExceeded,
				NumFailedNodes: 1,
				Subnet:         "us-central1-c",
				Spot:           false,
			}
			err := cpGoogle.ScaleDownNodePool(context.TODO(), tc.nodePoolName, &scaleUpError)

			assert.Nil(t, err)
		})
	}

}

func Test_ScaleUp_NodePool_RegionalCluster_WithFake(t *testing.T) {
	cpGoogle := &CloudProviderGoogle{
		client: &fakeGCPClient{
			getCluster: func(_ context.Context) (*containerpb.Cluster, error) {
				return nil, nil
			},
			getNodePool: func(ctx context.Context, name string) (*containerpb.NodePool, error) {
				madeName := makeNodePoolName("projects/example-project/locations/us-central1-c/clusters/test-cluster-1/nodePools/pool-1")
				if name == madeName {
					resp := &containerpb.NodePool{
						InitialNodeCount:  1,
						InstanceGroupUrls: []string{"projects/example-project/zones/us-central1-c/instanceGroupManagers/fake-cluster-default-pool-fe13c6e6-grp"},
						Locations:         []string{"us-central1-c"},
						Config:            &containerpb.NodeConfig{MachineType: "machine-type"},
					}
					return resp, nil
				}
				return nil, fmt.Errorf("Not found: node pool")
			},
			createNodePool: func(ctx context.Context, req *containerpb.CreateNodePoolRequest) (*containerpb.Operation, error) {
				var op = containerpb.Operation{Location: "somezone"}
				switch req.NodePool.Name {
				case makeNodePoolName("projects/example-project/locations/us-central1-c/clusters/test-cluster-1/nodePools/pool-3"):
					return &op, status.Error(
						codes.PermissionDenied,
						"Instance XXX creation failed: Quota YYY exceeded.",
					)
				case makeNodePoolName("projects/example-project/locations/us-central1-c/clusters/test-cluster-1/nodePools/pool-4"):
					return &op, status.Error(
						codes.ResourceExhausted,
						"The zone 'us-central1-c' does not have enough resources available to fulfill the request.",
					)
				case makeNodePoolName("projects/example-project/locations/us-central1-c/clusters/test-cluster-1/nodePools/pool-5"):
					return &op, status.Error(
						codes.PermissionDenied,
						"Cluster is running incompatible operation",
					)
				case makeNodePoolName("projects/example-project/locations/us-central1-c/clusters/test-cluster-1/nodePools/pool-6"):
					return &op, status.Error(
						codes.PermissionDenied,
						"Cluster XXX hits the concurrent operations quota 10",
					)
				default:
					resp := &containerpb.Operation{
						Name: "operation_create",
					}
					return resp, nil
				}
			},
			getInstanceGroup: func(ctx context.Context, instanceGroupName string) (*computepb.InstanceGroupManager, error) {
				targetSize := int32(1)
				return &computepb.InstanceGroupManager{TargetSize: &targetSize}, nil
			},
			resizeInstanceGroup: func(ctx context.Context, req *computepb.ResizeInstanceGroupManagerRequest) (*computepb.Operation, error) {
				name := "operation_resize"
				return &computepb.Operation{
					Name: &name,
				}, nil
			},
		},
		projectId: "example-project",
		location:  "us-central1",
		clusterId: "test-cluster-1",
	}

	cases := []struct {
		name                  string
		nodePoolName          string
		expectedOperationName string
	}{
		{
			name:                  "set size when scaling up existing node pool",
			nodePoolName:          "projects/example-project/locations/us-central1-c/clusters/test-cluster-1/nodePools/pool-1",
			expectedOperationName: "compute:us-central1-c:operation_resize",
		},
		{
			name:                  "create node pool when scaling up not existing node pool",
			nodePoolName:          "projects/example-project/locations/us-central1-c/clusters/test-cluster-1/nodePools/pool-2",
			expectedOperationName: "container:us-central1:operation_create",
		},
		{
			name:                  "handle insufficient quota regional error when scaling up not existing node pool",
			nodePoolName:          "projects/example-project/locations/us-central1-c/clusters/test-cluster-1/nodePools/pool-3",
			expectedOperationName: "error:somezone:InsufficientQuota",
		},
		{
			name:                  "handle instance type out of stock error when scaling up not existing node pool",
			nodePoolName:          "projects/example-project/locations/us-central1-c/clusters/test-cluster-1/nodePools/pool-4",
			expectedOperationName: "error:somezone:InstanceTypeOutOfStock",
		},
		{
			name:                  "handle incompatible operation error when scaling up not existing node pool",
			nodePoolName:          "projects/example-project/locations/us-central1-c/clusters/test-cluster-1/nodePools/pool-5",
			expectedOperationName: "error:somezone:IncompatibleOperation",
		},
		{
			name:                  "handle too many concurrent operations error when scaling up not existing node pool",
			nodePoolName:          "projects/example-project/locations/us-central1-c/clusters/test-cluster-1/nodePools/pool-6",
			expectedOperationName: "error:somezone:TooManyConcurrentOps",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			name, err := cpGoogle.ScaleUpNodePool(context.TODO(), &cloudprovider.ScaleRequest{
				NumNodes: 1,
				NodeType: cloudprovider.NodeType{
					TypeLocation: "us-central1-c",
					Name:         "machine-type",
				},
				NodeDestinationId: "dummy",
				IsBinSelect:       true,
			}, tc.nodePoolName)

			assert.Nil(t, err)
			assert.Equal(t, tc.expectedOperationName, *name)
		})
	}

}
