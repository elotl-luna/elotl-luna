// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/containerservice/armcontainerservice/v9"
	"k8s.io/klog/v2"
)

type NodePoolGC struct {
	client   *AzureClient
	location string
}

func NewNodePoolGC(
	location, subscriptionId, resourceGroupName, clusterName, lunaNodeMgmtKey, lunaNodeSelectKey, lunaNodeBPGroupKey string,
) (*NodePoolGC, error) {
	azureClient, err := NewAzureClient(
		subscriptionId, resourceGroupName, clusterName, lunaNodeMgmtKey, lunaNodeSelectKey, lunaNodeBPGroupKey,
	)
	if err != nil {
		return nil, err
	}
	return &NodePoolGC{client: azureClient, location: location}, nil
}

func (n *NodePoolGC) RunOnce(ctx context.Context) error {
	nodePools, err := n.client.GetNodePools(ctx)
	if err != nil {
		return err
	}

	for _, np := range nodePools {
		if n.isManagedByLuna(&np) {
			// GetNodePools can return stale value for count field; get fresh version with GetNodePool.
			nodePoolName := *np.Name
			nodePool, err := n.client.GetNodePool(ctx, nodePoolName)
			if err != nil {
				return err
			}
			if n.isRedundant(ctx, nodePool) {
				klog.V(1).Infof("Nodepool %s is redundant, deleting it...", nodePoolName)
				err = n.client.DeleteNodePool(ctx, *nodePool)
				if err == nil {
					klog.Infof("Nodepool %s delete issued.", nodePoolName)
				} else {
					klog.Errorf("error deleting nodepool %s: %v", nodePoolName, err)
				}
			}
		}
	}
	return nil
}

func (n *NodePoolGC) isRedundant(ctx context.Context, np *armcontainerservice.AgentPool) bool {
	// Nodepool is redundant if it is size 0, a user pool, & provisioning state is Succeeded.
	return np.Properties.Count != nil && *np.Properties.Count == 0 &&
		np.Properties.Mode != nil && *np.Properties.Mode == armcontainerservice.AgentPoolModeUser &&
		np.Properties.ProvisioningState != nil &&
		(*np.Properties.ProvisioningState == "Succeeded" || *np.Properties.ProvisioningState == "Failed")
}

func (n *NodePoolGC) isManagedByLuna(np *armcontainerservice.AgentPool) bool {
	_, found := np.Properties.NodeLabels[n.client.LunaNodeMgmtKey]
	return found
}

func RunNodePoolGC(ctx context.Context, gc *NodePoolGC) {
	go func() {
		klog.V(1).Info("Running nodepool garbage collector")
		for {
			select {
			case <-time.After(45 * time.Second):
				err := gc.RunOnce(ctx)
				if err != nil {
					klog.Error(err)
				}
			case <-ctx.Done():
				return
			}
		}
	}()
}
