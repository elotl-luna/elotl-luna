// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/elotl-luna/elotl-luna/pkg/luna"
)

// nodeWithSelector returns a node with the given bin-packing node selector label.
func nodeWithSelector(selector string) *corev1.Node {
	return &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Labels: map[string]string{luna.NodeSelectorKey: selector},
		},
	}
}

// A node is a bin-packing node when its node selector label matches.
func TestIsBinPackingNode(t *testing.T) {
	require.True(t, isBinPackingNode(nodeWithSelector("luna-app"), "luna-app"))
	require.False(t, isBinPackingNode(nodeWithSelector("other-app"), "luna-app"))
	require.False(t, isBinPackingNode(&corev1.Node{}, "luna-app"))
}

// The count includes nodes still being created as well as ready nodes.
func TestGetBinPackingNodeCount(t *testing.T) {
	var scaleRequests = map[string]*cloudprovider.ScaleRequest{
		"pending-luna": {
			NumNodes:   2,
			NodeLabels: map[string]string{luna.NodeSelectorKey: "luna-app"},
		},
		"pending-other": {
			NumNodes:   5,
			NodeLabels: map[string]string{luna.NodeSelectorKey: "other-app"},
		},
	}
	var readyNodes = []*corev1.Node{
		nodeWithSelector("luna-app"),
		nodeWithSelector("other-app"),
	}

	// 2 nodes from the pending luna-app request plus 1 ready luna-app node.
	require.Equal(t, 3, getBinPackingNodeCount(scaleRequests, readyNodes, "luna-app"))
}

// removeStrings returns the list without the given values.
func TestRemoveStrings(t *testing.T) {
	require.Equal(t, []string{"a", "c"}, removeStrings([]string{"a", "b", "c"}, []string{"b"}))
	require.Equal(t, []string{"a"}, removeStrings([]string{"a"}, nil))
	require.Empty(t, removeStrings([]string{"a"}, []string{"a"}))
}
