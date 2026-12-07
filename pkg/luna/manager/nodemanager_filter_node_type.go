// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
)

func (n *NodeManager) nodeTypeCost(
	nodeType *cloudprovider.NodeType,
	spotConsidered bool,
	spotRequired bool,
	maxCost float64,
) (skip bool, spot bool, cost float64) {
	var logger = n.logger()

	cost = n.onDemandPrice(*nodeType, logger)

	if spotConsidered && nodeType.SpotSupported {
		var spotCost = n.getSpotPrice(*nodeType, logger)
		if spotCost < cost {
			cost = spotCost
			spot = true
		} else {
			logger.Infof(
				"%s: on-demand cost %f is less than spot cost %f",
				nodeType.Name,
				cost,
				spotCost,
			)
			if spotRequired {
				cost = spotCost
				spot = true
			}
		}
	}

	if cost == 0.0 {
		logger.Warningf(
			"Skipping node type %s (spot=%t): hourly cost is 0", nodeType.Name, spot,
		)
		skip = true
		return
	}

	if maxCost > 0 && cost > maxCost {
		logger.V(1).Infof(
			"Skipping node type %s (spot=%t): cost $%.04f/hr > maxCost $%.04f/hr.",
			nodeType.Name, spot, cost, maxCost,
		)
		skip = true
	}
	return
}

// Consider whether a node type is appropriate.
//
// If `spotConsidered` is false, only on-demand node types and pricing are
// considered.
//
// If spot isn't available for `nodeType`, is will be marked as not supporting
// spot.
//
// Return 3 values:
// - skip a boolean indicating if the node is inappropriate
// - spot a boolean indicating if the pricing considered is spot
// - cost the hourly cost of the node type
func (n *NodeManager) considerNodeType(
	nodeType *cloudprovider.NodeType,
	spotConsidered bool,
	spotRequired bool,
	maxCost float64,
	filter *NodeTypeFilter,
) (skip bool, spot bool, cost float64) {
	var (
		logger = n.logger()
		name   = nodeType.Name
	)
	spot = spotConsidered

	if !filter.Match(nodeType, logger) {
		skip = true
		return
	}

	if nodeType.Gpu > 0 && nodeType.GpuType == "" {
		logger.Warningf(
			"Skipping node type %s with %v GPUs and empty GpuType", name, nodeType.Gpu,
		)
		skip = true
		return
	}

	if spotRequired && !nodeType.SpotSupported {
		logger.V(4).Infof(
			"Skipping node type %s: spot required but not supported.", nodeType.Name,
		)
		skip = true
		return
	}

	var backoffActiveCallback = func(reason string) {
		n.backoffActive.With(
			map[string]string{
				NodeTypeLabelKey: nodeType.Name,
				ReasonLabelKey:   reason,
			},
		).Set(0)
	}

	if spot && !n.store.IsNodeTypeAvailable(
		getShapeStorageKey(*nodeType, true /* spot */),
		backoffActiveCallback,
	) {
		if spotRequired {
			logger.V(1).Infof(
				"Skipping node type %s with spot: marked as unavailable.", name,
			)
			skip = true
			return
		}
		logger.V(4).Infof("Node type %s with spot is marked as unavailable")
		nodeType.SpotSupported = false
		spot = false
	}

	if !n.store.IsNodeTypeAvailable(
		getShapeStorageKey(*nodeType, false /* spot */),
		backoffActiveCallback,
	) {
		logger.V(1).Infof("Skipping node type %s: marked as unavailable.", name)
		skip = true
		return
	}

	skip, spot, cost = n.nodeTypeCost(
		nodeType, spot, spot && spotRequired, maxCost,
	)

	return
}
