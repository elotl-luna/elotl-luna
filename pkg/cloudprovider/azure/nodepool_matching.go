// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"reflect"

	acs "github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/containerservice/armcontainerservice/v9"
	apiv1 "k8s.io/api/core/v1"
	"k8s.io/klog/v2"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
)

func nodeLabelsEqual(
	name string,
	nodepool map[string]*string,
	request map[string]string,
) bool {
	var n = make(map[string]string)
	for k, v := range nodepool {
		if v != nil {
			n[k] = string(*v)
		}
	}
	if !cloudprovider.NodeLabelsMatch(request, n) {
		klog.V(2).Infof("Node pool %s node labels mismatch", name)
		return false
	}
	return true
}

func match[T comparable](nodepool *T, requested *T, name string) bool {
	if nodepool == nil {
		if requested != nil {
			klog.V(2).Infof("Node pool %s mismatch: %v %v", name, nodepool, *requested)
			return false
		} else {
			return true
		}
	}
	if requested == nil {
		klog.V(2).Infof("Node pool %s mismatch: %v %v", name, *nodepool, requested)
		return false
	}
	if *nodepool != *requested {
		klog.V(2).Infof("Node pool %s mismatch: %v %v", name, *nodepool, *requested)
		return false
	}
	return true
}

func matchNodePoolDiskConfiguration(
	nodePool *acs.ManagedClusterAgentPoolProfileProperties,
	enableUltraSSD *bool,
	kubeletDiskType *acs.KubeletDiskType,
	osDiskSizeGB *int32,
	osDiskType *acs.OSDiskType,
) bool {
	var p = nodePool
	var result = match(p.EnableUltraSSD, enableUltraSSD, "EnableUltraSSD")
	result = result && match(p.KubeletDiskType, kubeletDiskType, "KubeletDiskType")
	if osDiskSizeGB != nil { // if config is nil, np osDiskSize GB is set based on node type
		result = result && match(p.OSDiskSizeGB, osDiskSizeGB, "OSDiskSizeGB")
	}
	if osDiskType != nil { // if config is nil, np osDiskType is set based on node type
		result = result && match(p.OSDiskType, osDiskType, "OSDiskType")
	}
	return result
}

func nodeTypeMatch(
	nodePool *acs.AgentPool,
	nodeTypeName string,
) bool {
	match := true
	if nodeTypeName != *nodePool.Properties.VMSize {
		klog.V(2).Infof("Node pool %s node type mismatch; existing %s, new %s",
			*nodePool.Name, *nodePool.Properties.VMSize, nodeTypeName)
		match = false
	}
	return match
}

func priceTypeMatch(
	nodePool *acs.AgentPool,
	nodeTypeName string,
	useSpot bool,
) bool {
	match := true
	spotNP := (nodePool.Properties.ScaleSetPriority != nil) &&
		(*nodePool.Properties.ScaleSetPriority == acs.ScaleSetPrioritySpot)
	if useSpot != spotNP {
		klog.V(2).Infof("Node pool %s node type useSpot mismatch; existing %v, new %v",
			*nodePool.Name, spotNP, useSpot)
		match = false
	}
	return match
}

// Check if node pool configuration matches request, skipping node type comparison.
//
//nolint:cyclop
func matchNodePoolConfigSkipNodeType(
	nodePool *acs.AgentPool,
	nodeTypeName string,
	nodeLabels map[string]string,
	nodeTaints []apiv1.Taint,
	maxPods *int32,
	enableUltraSSD *bool,
	kubeletDiskType *acs.KubeletDiskType,
	osDiskSizeGB *int32,
	osDiskType *acs.OSDiskType,
	enableImageStreaming *bool,
	useSpot bool,
) bool {
	match := nodeLabelsEqual(*nodePool.Name, nodePool.Properties.NodeLabels, nodeLabels)
	taints := Taints(nodeTaints)
	if (len(taints) != 0 || len(taints) != len(nodePool.Properties.NodeTaints)) &&
		!reflect.DeepEqual(taints, nodePool.Properties.NodeTaints) {
		klog.V(2).Infof("Node pool %s taints mismatch; existing %v, new %v",
			*nodePool.Name, nodePool.Properties.NodeTaints, taints)
		match = false
	}
	if nodePool.Properties.MaxPods != nil {
		if maxPods == nil ||
			*maxPods != *nodePool.Properties.MaxPods {
			klog.V(2).Infof(
				"Node pool %s MaxPods mismatch; existing %v, new %v",
				*nodePool.Name,
				*nodePool.Properties.MaxPods,
				maxPods,
			)
			match = false
		}
	} else if maxPods != nil {
		klog.V(2).Infof(
			"Node pool %s MaxPods mismatch; existing %v, new %v",
			*nodePool.Name,
			nil,
			*maxPods,
		)
		match = false
	}
	nodePoolImageStreaming := nodePool.Properties.ArtifactStreamingProfile != nil &&
		nodePool.Properties.ArtifactStreamingProfile.Enabled != nil &&
		*nodePool.Properties.ArtifactStreamingProfile.Enabled
	newImageStreaming := enableImageStreaming != nil && *enableImageStreaming
	if nodePoolImageStreaming != newImageStreaming {
		klog.V(2).Infof(
			"Node pool %s ImageStreaming mismatch; existing %v, new %v",
			*nodePool.Name,
			nodePoolImageStreaming,
			newImageStreaming,
		)
		match = false
	}
	matchDiskConfig := matchNodePoolDiskConfiguration(
		nodePool.Properties,
		enableUltraSSD,
		kubeletDiskType,
		osDiskSizeGB,
		osDiskType,
	)
	matchPriceType := priceTypeMatch(nodePool, nodeTypeName, useSpot)
	return match && matchDiskConfig && matchPriceType
}

func matchNodePoolConfig(
	nodePool *acs.AgentPool,
	nodeTypeName string,
	nodeLabels map[string]string,
	nodeTaints []apiv1.Taint,
	maxPods *int32,
	enableUltraSSD *bool,
	kubeletDiskType *acs.KubeletDiskType,
	osDiskSizeGB *int32,
	osDiskType *acs.OSDiskType,
	enableImageStreaming *bool,
	useSpot bool,
) bool {
	matchSkipNodeType := matchNodePoolConfigSkipNodeType(
		nodePool,
		nodeTypeName,
		nodeLabels,
		nodeTaints,
		maxPods,
		enableUltraSSD,
		kubeletDiskType,
		osDiskSizeGB,
		osDiskType,
		enableImageStreaming,
		useSpot,
	)
	matchNodeType := nodeTypeMatch(nodePool, nodeTypeName)
	return matchSkipNodeType && matchNodeType
}
