// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"errors"
	"time"

	"google.golang.org/api/googleapi"

	"k8s.io/klog/v2"

	"cloud.google.com/go/container/apiv1/containerpb"
)

const (
	minGCNodePoolAge = 15 * time.Minute
)

type NodePoolGC struct {
	client GCPClient
}

func NewNodePoolGC(
	ctx context.Context,
	clusterName,
	location,
	projectId,
	nodeKey,
	nodeValue,
	lunaNodeSelectKey,
	lunaNodeBPGroupKey string,
) (*NodePoolGC, error) {
	gcpClient, err := NewClient(
		ctx, location, clusterName, projectId, nodeKey, nodeValue, lunaNodeSelectKey, lunaNodeBPGroupKey)
	if err != nil {
		return nil, err
	}
	return &NodePoolGC{client: gcpClient}, nil
}

func (n *NodePoolGC) RunOnce(ctx context.Context) error {
	nodePools, err := n.client.ListNodePools(ctx)
	if err != nil {
		return err
	}

	for _, np := range nodePools {
		if n.client.IsManagedBySelf(np) {
			if np.Status == containerpb.NodePool_PROVISIONING ||
				np.Status == containerpb.NodePool_RECONCILING ||
				np.Status == containerpb.NodePool_STOPPING {
				klog.V(2).Infof("Nodepool %s is in %s state, skipping GC",
					np.GetName(), np.Status.String())
				continue
			}

			isRedundant, err := n.isRedundant(ctx, np)
			if err != nil {
				klog.Warning(err)
				continue
			}
			if isRedundant {
				klog.V(1).Infof("Nodepool %s is redundant, deleting it...", np.GetName())
				err = n.client.DeleteNodePool(ctx, np)
				if err != nil {
					klog.Warningf("Nodepool %s garbage collect failed (%s); nodepool is rechecked in future pass",
						np.GetName(), err)
					continue
				}
				klog.Infof("Nodepool %s deleted.", np.GetName())

				// Delete any orphaned instance templates
				instanceTemplates, err := n.client.GetNodePoolInstanceTemplates(ctx, np.GetName())
				if err != nil {
					klog.Warningf("Nodepool %s garbage collect failed (%s) to get any orphaned instance templates",
						np.GetName(), err)
				} else if len(instanceTemplates) > 0 {
					for _, instanceTemplateName := range instanceTemplates {
						err = n.client.DeleteInstanceTemplate(ctx, instanceTemplateName)
						if err != nil {
							klog.Warningf(
								"Nodepool %s garbage collect failed (%s) to delete instance template %s",
								np.GetName(), err, instanceTemplateName)
						} else {
							klog.Infof("Nodepool %s instance template %s deleted.",
								np.GetName(), instanceTemplateName)
						}
					}
				}
				break // breaking because only 1 operation at the time can be happening.
			}
		}
	}
	return nil
}

func (n *NodePoolGC) isRedundant(ctx context.Context, np *containerpb.NodePool) (bool, error) {
	// Nodepool is considered redundant if all of its zone location instance groups are redundant
	for _, nodePoolLocation := range np.Locations {
		redundant, err := n.isRedundantZoneLocation(ctx, np, nodePoolLocation)
		if err != nil || !redundant {
			return false, err
		}
	}
	return true, nil
}

func (n *NodePoolGC) isRedundantZoneLocation(ctx context.Context, np *containerpb.NodePool, nodePoolLocation string) (bool, error) {
	// A nodepool zone location is considered redundant if it:
	// a) has no instance group, we consider it empty.
	// b) has size 0 and was created more than minGCNodePoolAge ago
	// c) is stable, i.e., has no running or queued operations
	igName, _, err := GetInstanceGroupName(np, np.Name, nodePoolLocation)
	if err != nil {
		return false, err
	}
	ig, err := n.client.GetInstanceGroup(ctx, *igName, nodePoolLocation)

	if err != nil {
		var gErr *googleapi.Error

		if ok := errors.As(err, &gErr); ok {
			if gErr.Code == 404 {
				// Let's assume that if nodepool has no instance group it's safe to delete it.
				klog.V(1).Infof("cannot find instance group for nodepool %s location %s, assuming redundant",
					np.GetName(), nodePoolLocation)
				return true, nil
			}
		}
		klog.Errorf("cannot get instance group %s for nodepool %s location %s, err: %s",
			*igName, np.GetName(), nodePoolLocation, err)
		return false, err
	}
	creationTime, err := time.Parse(time.RFC3339, *ig.CreationTimestamp)
	if err != nil {
		return false, err
	}
	if time.Since(creationTime) > minGCNodePoolAge && *ig.TargetSize == 0 &&
		ig.Status != nil && *ig.Status.IsStable {
		return true, nil
	}
	return false, nil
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
