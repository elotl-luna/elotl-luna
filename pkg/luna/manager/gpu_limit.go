// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"fmt"

	"github.com/prometheus/client_golang/prometheus"
	"k8s.io/apimachinery/pkg/labels"
	corelisters "k8s.io/client-go/listers/core/v1"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/elotl-luna/elotl-luna/pkg/kubernetes"
	"github.com/elotl-luna/elotl-luna/pkg/luna"
	"github.com/elotl-luna/elotl-luna/pkg/luna/logger"
)

// gpuLimitChecker holds the cluster GPU limit configuration and the
// dependencies needed to check scale-up requests against it.
type gpuLimitChecker struct {
	limit      uint
	gpuLabel   string
	nodeLister corelisters.NodeLister
	logger     *logger.LoggerWithPrefix
	metric     *prometheus.CounterVec
	mode       luna.PackingMode
}

// gpuLimitCheck captures the GPU accounting for a scale-up request checked
// against clusterGPULimit. count is the number of nodes to request: it is
// reduced when the request can be partially satisfied without exceeding the
// limit.
type gpuLimitCheck struct {
	exceeded         bool
	count            int
	requestedGPUs    uint
	clusterTotalGPUs uint
	scalingUpGPUs    uint
}

// gpuLimitChecker builds the checker from the NodeManager's current GPU limit
// configuration and dependencies.
func (n *NodeManager) newGPULimitChecker() gpuLimitChecker {
	return gpuLimitChecker{
		limit:      n.ClusterGPULimit,
		gpuLabel:   n.gpuLabel,
		nodeLister: n.nodeLister,
		logger:     n.logger(),
		metric:     &n.clusterGPULimitExceeded,
		mode:       n.mode,
	}
}

func (g gpuLimitChecker) totalGPUInCluster() (uint, error) {
	nodeList, err := g.nodeLister.List(labels.Everything())
	if err != nil {
		return 0, err
	}
	totalNodesCapacity := kubernetes.CalculateClusterCapacity(nodeList, g.gpuLabel)
	return uint(totalNodesCapacity.GPU), nil
}

func isScaleRequestDone(requestStatus cloudprovider.RequestStatus) bool {
	return requestStatus == cloudprovider.RequestStatusFailed ||
		requestStatus == cloudprovider.RequestStatusSucceeded ||
		requestStatus == cloudprovider.RequestStatusCanceled
}

// check returns the GPU accounting for a scale-up request and whether the
// request would exceed clusterGPULimit. The accounting is returned so callers
// can report the real cause when the limit is exceeded.
func (g gpuLimitChecker) check(
	requestedGPU, requestedCount int, scaleRequests map[string]*cloudprovider.ScaleRequest,
) gpuLimitCheck {
	result := gpuLimitCheck{count: requestedCount}
	requestedGPUs := uint(requestedGPU * requestedCount)
	if requestedGPUs == 0 {
		return result
	}
	clusterTotalGPUs, err := g.totalGPUInCluster()
	if err != nil {
		g.logger.Errorf("Cannot aggregate cluster nodes resources: %s", err)
		return result
	}
	scalingUpGPUs := uint(0)
	for _, scaleRequest := range scaleRequests {
		if scaleRequest.NodeType.Gpu > 0 && !isScaleRequestDone(scaleRequest.Status) {
			scalingUpGPUs += uint(scaleRequest.NodeType.Gpu * scaleRequest.NumNodes)
		}
	}
	allocatedGPUs := clusterTotalGPUs + scalingUpGPUs
	if requestedGPUs+allocatedGPUs > g.limit {
		result.exceeded = true

		// Check if reducing requestedCount can avoid exceeding the limit
		if (allocatedGPUs < g.limit) && (requestedCount > 1) {
			reducedRequestedCount := requestedCount
			for reducedRequestedCount > 1 {
				reducedRequestedCount -= 1
				reducedRequestedGPUs := uint(requestedGPU * reducedRequestedCount)
				if reducedRequestedGPUs+allocatedGPUs <= g.limit {
					requestedCount = reducedRequestedCount
					requestedGPUs = reducedRequestedGPUs
					result.exceeded = false
					break
				}
			}
		}
	}
	result.count = requestedCount
	result.requestedGPUs = requestedGPUs
	result.clusterTotalGPUs = clusterTotalGPUs
	result.scalingUpGPUs = scalingUpGPUs
	if result.exceeded {
		g.logger.V(2).Infof(
			"clusterGPULimit=%d exceeded for %v GPUs request, %v GPUs running, %v GPUs scaling up",
			g.limit, requestedGPUs, clusterTotalGPUs, scalingUpGPUs)
		g.metric.With(prometheus.Labels{NodePackingModeLabelKey: string(g.mode)}).Inc()
	}
	return result
}

func (g gpuLimitChecker) message(check gpuLimitCheck) string {
	return fmt.Sprintf(
		"requesting %d GPUs would exceed clusterGPULimit of %d "+
			"(%d GPUs running, %d GPUs scaling up); "+
			"increase clusterGPULimit to allow more GPU nodes",
		check.requestedGPUs, g.limit, check.clusterTotalGPUs, check.scalingUpGPUs)
}
