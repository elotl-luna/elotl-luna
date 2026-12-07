// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"strings"

	"cloud.google.com/go/billing/apiv1/billingpb"
	"k8s.io/klog/v2"
)

// GPU names used in pricing data
const (
	NVIDIA_L4_GPU_NAME        = "nvidia-l4-gpu"
	NVIDIA_RTX6000_GPU_NAME   = "rtx-6000-96gb"
	NVIDIA_H100_GPU_NAME      = "nvidia-h100-80gb"
	NVIDIA_H100_MEGA_GPU_NAME = "nvidia-h100-80gb-mega"
	NVIDIA_H200_GPU_NAME      = "h200-141gb-gpu"
)

func acceleratorNameToSKUSpecialCase(name, sku, accNamePrefix string) string {
	if strings.Contains(strings.ToUpper(name), sku) {
		return sku
	}

	if len(name) >= len(accNamePrefix) && strings.EqualFold(name[0:len(accNamePrefix)], accNamePrefix) {
		return sku
	}
	return ""
}

func acceleratorNameToSKU(name string) string {
	// special case for a100 since it contains a suffix which breaks parsing
	sku := acceleratorNameToSKUSpecialCase(name, "A100", "nvidia-a100-80gb")
	if sku != "" {
		return sku
	}
	// special case for h200 since it contains a suffix which breaks parsing
	sku = acceleratorNameToSKUSpecialCase(name, "H200", NVIDIA_H200_GPU_NAME)
	if sku != "" {
		return sku
	}
	// special case for h100 (nvidia-h100-[80gb/80gb-mega/mega-80gb]); suffix breaks parsing
	sku = acceleratorNameToSKUSpecialCase(name, "H100", "nvidia-h100-")
	if sku != "" {
		return sku
	}
	// special case for l4 since it contains a suffix which breaks parsing
	sku = acceleratorNameToSKUSpecialCase(name, "L4", NVIDIA_L4_GPU_NAME)
	if sku != "" {
		return sku
	}
	// special case for rtx6000 since it contains a hypen and a suffix which breaks parsing
	sku = acceleratorNameToSKUSpecialCase(name, "RTX-6000", NVIDIA_RTX6000_GPU_NAME)
	if sku != "" {
		return sku
	}

	parts := strings.Split(name, "-")
	if len(parts) >= 3 {
		sku = parts[2]
	} else {
		klog.Warningf("sku not found for acceleratorName %s", name)
	}
	return strings.ToUpper(sku)
}

func isGPUOndemandCategory(cat *billingpb.Category) bool {
	// "serviceDisplayName": "Compute Engine",
	//        "resourceFamily": "Compute",
	//        "resourceGroup": "GPU",
	//        "usageType": "OnDemand"
	if cat == nil {
		return false
	}
	return cat.GetResourceFamily() == "Compute" && cat.GetResourceGroup() == "GPU" && cat.GetUsageType() == "OnDemand"
}

// https://cloud.google.com/kubernetes-engine/docs/how-to/flexible-pod-cidr#max_pods_default
const (
	maxPodsPerNodeDefault = 110
	maxPodsPerNodeMin     = 8
	maxPodsPerNodeMax     = 256
)

func getMaxPods(maxPods uint) int64 {
	switch {
	case maxPods == 0:
		return maxPodsPerNodeDefault
	case maxPods < maxPodsPerNodeMin:
		klog.Warningf(
			"Max pods per node %d is too low, setting it to %d",
			maxPods,
			maxPodsPerNodeMin,
		)
		return maxPodsPerNodeMin
	case maxPods > maxPodsPerNodeMax:
		klog.Errorf(
			"Max pods per node %d is too high, setting it to %d",
			maxPods,
			maxPodsPerNodeMax,
		)
		return maxPodsPerNodeMax
	default:
		klog.V(4).Infof("Max pods per node set to %d", maxPods)
		return int64(maxPods)
	}
}
