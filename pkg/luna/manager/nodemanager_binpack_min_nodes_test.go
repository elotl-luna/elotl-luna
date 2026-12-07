// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/elotl-luna/elotl-luna/pkg/clusterstate"
	"github.com/elotl-luna/elotl-luna/pkg/luna"
)

// binPackingNodeUsage returns usage entries for bin-packing nodes with the given names.
func binPackingNodeUsage(names ...string) map[string]*clusterstate.NodeUsage {
	var usage = make(map[string]*clusterstate.NodeUsage)
	for _, name := range names {
		usage[name] = &clusterstate.NodeUsage{
			Node: &corev1.Node{
				ObjectMeta: metav1.ObjectMeta{
					Name:   name,
					Labels: map[string]string{luna.NodeSelectorKey: "luna-app"},
				},
			},
		}
	}
	return usage
}

// Scale-down never removes so many bin-packing nodes that fewer than the minimum remain.
func TestPreserveMinimumBinPackingNodeCount(t *testing.T) {
	var tests = map[string]struct {
		minimumNodeCount uint
		unneededNodes    []string
		expected         []string
	}{
		"keeps enough nodes to stay at the minimum": {
			minimumNodeCount: 2,
			unneededNodes:    []string{"node-a", "node-b", "node-c"},
			expected:         []string{"node-a"},
		},
		"removes nothing when already at the minimum": {
			minimumNodeCount: 3,
			unneededNodes:    []string{"node-a", "node-b", "node-c"},
			expected:         []string{},
		},
		"removes all unneeded nodes when above the minimum": {
			minimumNodeCount: 1,
			unneededNodes:    []string{"node-a"},
			expected:         []string{"node-a"},
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			var n = &NodeManager{
				mode: luna.BinPackingMode,
				binPacking: &binPacking{
					MinimumNodeCount: tc.minimumNodeCount,
					NodeSelector:     "luna-app",
				},
			}
			var usage = binPackingNodeUsage("node-a", "node-b", "node-c")

			require.Equal(t, tc.expected, n.preserveMinimumBinPackingNodeCount(usage, tc.unneededNodes))
		})
	}
}

// A scale request for the minimum node count must still be created when no pods
// are pending. There is no sample pod to take annotations from in that case, so
// the request must not index the empty pod slice.
func TestCreateBinPackingScaleRequestNoPods(t *testing.T) {
	var nm = nodeManagerNodeTypeMatch(t, luna.BinPackingMode, "", "", "")
	nm.binPacking = &binPacking{
		VCPU:             resource.MustParse("4"),
		Memory:           resource.MustParse("8Gi"),
		GPU:              resource.MustParse("0"),
		PodCount:         4,
		MinimumNodeCount: 2,
		NodeSelector:     "luna-app",
	}
	nm.CloudProvider = &CloudProviderMock{
		findNodeTypesWithSpec: func(_ context.Context, _ *cloudprovider.NodeTypeSpec) []cloudprovider.NodeType {
			return []cloudprovider.NodeType{{
				Name:              "n1",
				Cpu:               4,
				Memory:            8,
				AvailableMilliCpu: 4000,
				AvailableMemoryGB: 8,
				OnDemandPrice:     0.1,
			}}
		},
	}

	var scaleRequests = make(map[string]*cloudprovider.ScaleRequest)
	require.NotPanics(t, func() {
		require.NoError(t, nm.createBinPackingScaleRequest(
			scaleRequests, 2, []*corev1.Pod{}, nil))
	})
	require.Len(t, scaleRequests, 1)
	for _, request := range scaleRequests {
		require.Equal(t, 2, request.NumNodes)
		require.Empty(t, request.Pods)
		require.Nil(t, request.PodAnnotations)
	}
}
