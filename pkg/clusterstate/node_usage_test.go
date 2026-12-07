// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package clusterstate

import (
	"testing"

	"github.com/elotl-luna/elotl-luna/pkg/configuration"
	"github.com/elotl-luna/elotl-luna/pkg/kubernetes"
	"github.com/stretchr/testify/assert"

	apiv1 "k8s.io/api/core/v1"
)

func TestNodeUsage(t *testing.T) {

	testCases := []struct {
		name        string
		nodeFile    string
		cpuCapacity int64
	}{
		{"test_aks_node", "testdata/node_aks.yaml", 4000},
		{"test_oke_node", "testdata/node_oke.yaml", 2000},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			node := apiv1.Node{}

			kubernetes.LoadResourceFromYaml(t, testCase.nodeFile, &node)
			nodeUsage := NewNodeUsage(&node, configuration.NvidiaGpuLabel)

			assert.Equal(t, kubernetes.NewResource(node.Status.Allocatable, configuration.NvidiaGpuLabel), nodeUsage.Allocatable)
			assert.Equal(t, kubernetes.NewResource(node.Status.Capacity, configuration.NvidiaGpuLabel), nodeUsage.Capacity)
			assert.True(t, nodeUsage.Capacity.MilliCPU >= nodeUsage.Allocatable.MilliCPU)
			assert.True(t, nodeUsage.Capacity.Memory >= nodeUsage.Allocatable.Memory)
			assert.Equal(t, testCase.cpuCapacity, nodeUsage.Capacity.MilliCPU)

			nodeUtil := nodeUsage.Utilization(true)
			assert.Equal(t, float64(0), nodeUtil.CpuUtil)
			assert.Equal(t, float64(0), nodeUtil.MemUtil)
		})
	}

}
