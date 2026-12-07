// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package oci

import (
	"context"
	"time"

	"github.com/oracle/oci-go-sdk/v65/common"
	"github.com/oracle/oci-go-sdk/v65/containerengine"
	"k8s.io/klog/v2"
)

type NodePoolGC struct {
	ociClient     OciClient
	clusterId     string
	compartmentId string
	key           string
}

func NewNodePoolGC(
	ctx context.Context,
	ociConfigProvider common.ConfigurationProvider,
	clusterId string,
	key string,
) (*NodePoolGC, error) {
	ociClient := NewOciClient(ociConfigProvider)
	cluster, err := ociClient.GetCluster(ctx, &clusterId)
	if err != nil {
		return nil, err
	}
	return &NodePoolGC{
		ociClient:     ociClient,
		clusterId:     clusterId,
		compartmentId: *cluster.CompartmentId,
		key:           key,
	}, nil
}

func (n *NodePoolGC) RunOnce(ctx context.Context) error {
	nodePools, err := n.ociClient.ListNodePools(ctx, &n.compartmentId, &n.clusterId)
	if err != nil {
		return err
	}

	for _, np := range nodePools.Items {
		if _, found := HasLabelKey(&np, n.key); found { // is managed by Luna
			if n.isRedundant(ctx, &np) {
				klog.V(1).Infof("Nodepool %s is redundant, deleting it...", *np.Name)
				_, err = n.ociClient.DeleteNodePool(ctx, np.Id)
				if err == nil {
					klog.Infof("Nodepool %s delete issued.", *np.Name)
				} else {
					klog.Errorf("error deleting nodepool %s: %v", *np.Name, err)
				}
			}
		}
	}
	return nil
}

func (n *NodePoolGC) isRedundant(ctx context.Context, np *containerengine.NodePoolSummary) bool {
	// Nodepool is redundant if it is size 0 & state is Active.
	return *np.NodeConfigDetails.Size == 0 && np.LifecycleState == containerengine.NodePoolLifecycleStateActive
}

func HasLabelKey(np *containerengine.NodePoolSummary, key string) (string, bool) {
	nodeLabelList := np.InitialNodeLabels
	for _, nodeLabel := range nodeLabelList {
		if *nodeLabel.Key == key {
			return *nodeLabel.Value, true
		}
	}
	return "", false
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
