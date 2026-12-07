// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"testing"
	"time"

	"cloud.google.com/go/compute/apiv1/computepb"
	"cloud.google.com/go/container/apiv1/containerpb"
	"github.com/stretchr/testify/assert"
)

func TestNodePoolGC_RunOnce(t *testing.T) {

	cases := []struct {
		name             string
		listNodePools    func(ctx context.Context) ([]*containerpb.NodePool, error)
		getInstanceGroup func(ctx context.Context, instanceGroupName string) (*computepb.InstanceGroupManager, error)
		isManagedBySelf  func(pool *containerpb.NodePool) bool
		nodePoolToDelete string
		shouldErr        bool
	}{
		{
			name:      "happy path",
			shouldErr: false,
			listNodePools: func(ctx context.Context) ([]*containerpb.NodePool, error) {
				return []*containerpb.NodePool{
					{
						Name: "managed-by-luna-empty-and-old",
						InstanceGroupUrls: []string{
							"https://www.googleapis.com/compute/v1/projects/example-project/zones/us-central1-c/instanceGroupManagers/managed-by-luna-empty-and-old",
						},
					},
					{
						Name: "managed-by-luna-empty-but-new",
						InstanceGroupUrls: []string{
							"https://www.googleapis.com/compute/v1/projects/example-project/zones/us-central1-c/instanceGroupManagers/managed-by-luna-empty-but-new",
						},
					},
					{
						Name: "managed-by-luna-in-use",
						InstanceGroupUrls: []string{
							"https://www.googleapis.com/compute/v1/projects/example-project/zones/us-central1-c/instanceGroupManagers/managed-by-luna-in-use",
						},
					},
					{
						Name: "not-managed-by-luna",
						InstanceGroupUrls: []string{
							"https://www.googleapis.com/compute/v1/projects/example-project/zones/us-central1-c/instanceGroupManagers/gke-example-test-cluster-default-pool-fe13c6e6-grp",
						},
					},
				}, nil
			},
			getInstanceGroup: func(ctx context.Context, instanceGroupName string) (*computepb.InstanceGroupManager, error) {
				var targetSize int32
				var creationTimestamp string
				switch instanceGroupName {
				case "managed-by-luna-empty-and-old":
					targetSize = 0
					creationTimestamp = time.Now().Add(-31 * time.Minute).Format(time.RFC3339)
				case "managed-by-luna-empty-but-new":
					targetSize = 0
					creationTimestamp = time.Now().Format(time.RFC3339)
				case "managed-by-luna-in-use":
					targetSize = 1
					creationTimestamp = time.Now().Add(-29 * time.Minute).Format(time.RFC3339)
				}
				return &computepb.InstanceGroupManager{
					CreationTimestamp: &creationTimestamp,
					TargetSize:        &targetSize,
				}, nil
			},
			isManagedBySelf: func(pool *containerpb.NodePool) bool {
				return false
			},
			nodePoolToDelete: "managed-by-luna-empty-and-old",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fc := &fakeGCPClient{
				listNodePools:    tc.listNodePools,
				getInstanceGroup: tc.getInstanceGroup,
				isManagedBySelf:  tc.isManagedBySelf,
			}
			fc.deleteNodePool = func(ctx context.Context, pool *containerpb.NodePool) error {
				assert.Equal(t, tc.nodePoolToDelete, pool.Name)
				return nil
			}
			gc := &NodePoolGC{client: fc}
			err := gc.RunOnce(context.TODO())
			if tc.shouldErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestNodePoolGC_RunOnce_SkipProvisioningNodePools(t *testing.T) {
	cases := []struct {
		name             string
		listNodePools    func(ctx context.Context) ([]*containerpb.NodePool, error)
		getInstanceGroup func(ctx context.Context, instanceGroupName string) (*computepb.InstanceGroupManager, error)
		isManagedBySelf  func(pool *containerpb.NodePool) bool
		nodePoolToDelete string
		shouldErr        bool
		description      string
	}{
		{
			name:        "skip provisioning nodepool without instance group",
			shouldErr:   false,
			description: "Should skip GC for nodepools in PROVISIONING state even if they don't have instance groups",
			listNodePools: func(ctx context.Context) ([]*containerpb.NodePool, error) {
				return []*containerpb.NodePool{
					{
						Name:              "managed-by-luna-provisioning",
						Status:            containerpb.NodePool_PROVISIONING,
						Locations:         []string{"us-central1-c"},
						InstanceGroupUrls: []string{}, // No instance group yet
					},
					{
						Name:      "managed-by-luna-reconciling",
						Status:    containerpb.NodePool_RECONCILING,
						Locations: []string{"us-central1-c"},
						InstanceGroupUrls: []string{
							"https://www.googleapis.com/compute/v1/projects/example-project/zones/us-central1-c/instanceGroupManagers/managed-by-luna-reconciling",
						},
					},
					{
						Name:      "managed-by-luna-running-redundant",
						Status:    containerpb.NodePool_RUNNING,
						Locations: []string{"us-central1-c"},
						InstanceGroupUrls: []string{
							"https://www.googleapis.com/compute/v1/projects/example-project/zones/us-central1-c/instanceGroupManagers/managed-by-luna-running-redundant",
						},
					},
				}, nil
			},
			getInstanceGroup: func(ctx context.Context, instanceGroupName string) (*computepb.InstanceGroupManager, error) {
				switch instanceGroupName {
				case "managed-by-luna-running-redundant":
					// This one should be considered redundant
					targetSize := int32(0)
					creationTimestamp := time.Now().Add(-31 * time.Minute).Format(time.RFC3339)
					isStable := true
					return &computepb.InstanceGroupManager{
						CreationTimestamp: &creationTimestamp,
						TargetSize:        &targetSize,
						Status: &computepb.InstanceGroupManagerStatus{
							IsStable: &isStable,
						},
					}, nil
				default:
					// For reconciling nodepool, return some instance group
					targetSize := int32(1)
					creationTimestamp := time.Now().Format(time.RFC3339)
					isStable := false
					return &computepb.InstanceGroupManager{
						CreationTimestamp: &creationTimestamp,
						TargetSize:        &targetSize,
						Status: &computepb.InstanceGroupManagerStatus{
							IsStable: &isStable,
						},
					}, nil
				}
			},
			isManagedBySelf: func(pool *containerpb.NodePool) bool {
				return true // All nodepools are managed by us in this test
			},
			nodePoolToDelete: "managed-by-luna-running-redundant", // Only this one should be deleted
		},
		{
			name:        "skip stopping nodepool",
			shouldErr:   false,
			description: "Should skip GC for nodepools in STOPPING state",
			listNodePools: func(ctx context.Context) ([]*containerpb.NodePool, error) {
				return []*containerpb.NodePool{
					{
						Name:      "managed-by-luna-stopping",
						Status:    containerpb.NodePool_STOPPING,
						Locations: []string{"us-central1-c"},
						InstanceGroupUrls: []string{
							"https://www.googleapis.com/compute/v1/projects/example-project/zones/us-central1-c/instanceGroupManagers/managed-by-luna-stopping",
						},
					},
				}, nil
			},
			getInstanceGroup: func(ctx context.Context, instanceGroupName string) (*computepb.InstanceGroupManager, error) {
				// This shouldn't be called since we skip STOPPING nodepools
				t.Errorf("getInstanceGroup should not be called for STOPPING nodepool")
				return nil, nil
			},
			isManagedBySelf: func(pool *containerpb.NodePool) bool {
				return true
			},
			nodePoolToDelete: "", // No nodepool should be deleted
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deleteCalled := false
			fc := &fakeGCPClient{
				listNodePools:    tc.listNodePools,
				getInstanceGroup: tc.getInstanceGroup,
				isManagedBySelf:  tc.isManagedBySelf,
			}
			// Add mock for GetNodePoolInstanceTemplates to prevent nil pointer dereference
			fc.getNodePoolInstanceTemplates = func(ctx context.Context, nodePoolName string) ([]string, error) {
				// Return empty slice - this method might be called during GC but not relevant for status check test
				return []string{}, nil
			}
			// Add mock for GetNodePoolInstanceTemplates to prevent nil pointer dereference
			fc.getNodePoolInstanceTemplates = func(ctx context.Context, nodePoolName string) ([]string, error) {
				// Return empty slice - this method might be called during GC but not relevant for status check test
				return []string{}, nil
			}
			fc.deleteNodePool = func(ctx context.Context, pool *containerpb.NodePool) error {
				deleteCalled = true
				if tc.nodePoolToDelete == "" {
					t.Errorf("deleteNodePool should not be called, but was called for %s", pool.Name)
				} else {
					assert.Equal(t, tc.nodePoolToDelete, pool.Name)
				}
				return nil
			}

			gc := &NodePoolGC{client: fc}
			err := gc.RunOnce(context.TODO())

			if tc.shouldErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}

			// Verify deletion behavior
			if tc.nodePoolToDelete == "" {
				assert.False(t, deleteCalled, "No nodepool should be deleted")
			} else {
				assert.True(t, deleteCalled, "Expected nodepool should be deleted")
			}
		})
	}
}
