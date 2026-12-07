// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	metricsapi "k8s.io/metrics/pkg/apis/metrics"

	"github.com/elotl-luna/elotl-luna/pkg/luna"
)

// No manager is created when high-utilization handling is turned off.
func TestNewNodeUtilizationManagerReturnsNilWhenDisabled(t *testing.T) {
	var options = &luna.LunaOptions{}
	options.ManageHighUtilization.Enabled = false

	require.Nil(t, NewNodeUtilizationManager(options, nil, nil, nil, nil, nil))
}

// No manager is created when the red/yellow/green thresholds are out of order.
func TestNewNodeUtilizationManagerReturnsNilForInvalidThresholds(t *testing.T) {
	// Each case breaks one rule: red >= yellow > green.
	var tests = map[string]func(*luna.HighUtilOptions){
		"cpu red below yellow":    func(o *luna.HighUtilOptions) { o.RedCPU = 70 },
		"cpu yellow equals green": func(o *luna.HighUtilOptions) { o.GreenCPU = 80 },
		"memory red below yellow": func(o *luna.HighUtilOptions) { o.RedMemory = 70 },
	}
	for name, breakThresholds := range tests {
		t.Run(name, func(t *testing.T) {
			var options = &luna.LunaOptions{
				ManageHighUtilization: luna.HighUtilOptions{
					Enabled:      true,
					RedCPU:       90,
					YellowCPU:    80,
					GreenCPU:     50,
					RedMemory:    90,
					YellowMemory: 80,
					GreenMemory:  50,
				},
			}
			breakThresholds(&options.ManageHighUtilization)

			require.Nil(t, NewNodeUtilizationManager(options, nil, nil, nil, nil, nil))
		})
	}
}

// Node usage is reported as a percentage of the node's allocatable CPU and memory.
func TestGetUsedPercent(t *testing.T) {
	var node = &corev1.Node{
		Status: corev1.NodeStatus{
			Allocatable: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("4"),
				corev1.ResourceMemory: resource.MustParse("8Gi"),
			},
		},
	}
	var nodeMetrics = metricsapi.NodeMetrics{
		ObjectMeta: metav1.ObjectMeta{Name: "node-1"},
		Usage: corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("1"),
			corev1.ResourceMemory: resource.MustParse("6Gi"),
		},
	}

	cpu, memory := getUsedPercent(nodeMetrics, map[string]*corev1.Node{"node-1": node})

	require.Equal(t, 25, cpu)
	require.Equal(t, 75, memory)
}

// A node with metrics but no matching node object reports 0% usage.
func TestGetUsedPercentForUnknownNode(t *testing.T) {
	var nodeMetrics = metricsapi.NodeMetrics{ObjectMeta: metav1.ObjectMeta{Name: "unknown"}}

	cpu, memory := getUsedPercent(nodeMetrics, map[string]*corev1.Node{})

	require.Equal(t, 0, cpu)
	require.Equal(t, 0, memory)
}

// podMetrics returns metrics for a single-container pod.
func podMetrics(name, cpu, memory string) metricsapi.PodMetrics {
	return metricsapi.PodMetrics{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Containers: []metricsapi.ContainerMetrics{{
			Usage: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse(cpu),
				corev1.ResourceMemory: resource.MustParse(memory),
			},
		}},
	}
}

// The pod picked for eviction is the one using the most of the critical resource.
func TestGetHighestUsagePod(t *testing.T) {
	var pods = &metricsapi.PodMetricsList{
		Items: []metricsapi.PodMetrics{
			podMetrics("busy-cpu", "2", "1Gi"),
			podMetrics("busy-memory", "1", "4Gi"),
		},
	}

	require.Equal(t, "busy-cpu", getHighestUsagePod(pods, corev1.ResourceCPU))
	require.Equal(t, "busy-memory", getHighestUsagePod(pods, corev1.ResourceMemory))
}

// Pod usage is the sum of all its containers.
func TestGetPodUsageAddsAllContainers(t *testing.T) {
	var pod = podMetrics("pod", "500m", "1Gi")
	pod.Containers = append(pod.Containers, pod.Containers[0])

	var usage = getPodUsage(pod)

	require.True(t, usage.Cpu().Equal(resource.MustParse("1")))
	require.True(t, usage.Memory().Equal(resource.MustParse("2Gi")))
}
