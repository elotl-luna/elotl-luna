// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package cloudprovider

import (
	"fmt"
	"slices"

	"k8s.io/klog/v2"
)

// Suffix tokens used to generate bin packing node pool name variants.
// Single digits first to stay w/i np name length restrictions, then
// single lowercase letters for a wider range.
var nameSuffixTokens = []string{
	"0", "1", "2", "3", "4", "5", "6", "7", "8", "9",
	"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l", "m",
	"n", "o", "p", "q", "r", "s", "t", "u", "v", "w", "x", "y", "z",
}

func formatNodePoolName(baseNodePoolName, suffixPattern, token string) string {
	return fmt.Sprintf(suffixPattern, baseNodePoolName, token)
}

// Create a new bin packing node pool name that is not already in usedNodePoolNames.
// Try variants bpBaseNodePoolName or bpBaseNodePoolName<suffixPattern> to stay w/i np name length restrictions.
func MakeNewBpNodePoolName(bpBaseNodePoolName, suffixPattern string, usedNodePoolNames []string) (string, error) {
	if !slices.Contains(usedNodePoolNames, bpBaseNodePoolName) {
		klog.V(3).Infof("makeNewBpNodePoolName: returning %s", bpBaseNodePoolName)
		return bpBaseNodePoolName, nil
	}
	for _, token := range nameSuffixTokens {
		nodePoolName := formatNodePoolName(bpBaseNodePoolName, suffixPattern, token)
		if !slices.Contains(usedNodePoolNames, nodePoolName) {
			klog.V(3).Infof("makeNewBpNodePoolName: returning %s", nodePoolName)
			return nodePoolName, nil
		}
	}
	return "", fmt.Errorf("no bin pack nodepool name available for: %s", bpBaseNodePoolName)
}
