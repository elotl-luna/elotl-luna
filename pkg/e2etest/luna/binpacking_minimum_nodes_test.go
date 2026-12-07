// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package luna

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/elotl-luna/elotl-luna/pkg/e2etest"
	elotlk8s "github.com/elotl-luna/elotl-luna/pkg/kubernetes"
)

const (
	minimumBinPackingNodes = 2

	// cloudProviderUninitializedTaint is set on a new node until the cloud
	// node manager initializes it. On AKS the node can report Ready before
	// this, and then briefly go NetworkUnavailable while cloud routes are set
	// up.
	cloudProviderUninitializedTaint = "node.cloudprovider.kubernetes.io/uninitialized"
)

// With binPackingMinimumNodeCount set and no pods running, Luna starts the
// minimum number of bin-packing nodes and keeps them, even though they are
// idle for longer than nodeUnneededDuration.
func TestBinPackingMinimumNodeCount(t *testing.T) {
	fixture := SystestFixtureWithConfig(
		t,
		map[string]string{
			"binPackingMinimumNodeCount":     fmt.Sprint(minimumBinPackingNodes),
			"scaleDown.nodeUnneededDuration": "1m",
		},
	)

	// Step 1: Luna starts the minimum number of bin-packing nodes, and they
	// finish initializing.
	err := e2etest.PollUntilTimeout(
		fixture.Context, 10*time.Second, *waitTimeout, true, func(ctx context.Context) (bool, error) {
			nodes, err := listBinPackingNodes(ctx, fixture)
			if err != nil {
				return false, err
			}
			count := 0
			for i := range nodes {
				if isNodeInitialized(&nodes[i]) {
					count++
				}
			}
			return count >= minimumBinPackingNodes, nil
		})
	require.NoError(t, err)
	t.Logf("%d bin-packing nodes are ready", minimumBinPackingNodes)

	// Step 2: The idle nodes are not scaled down. Watch for well past
	// nodeUnneededDuration so scale-down has several chances to remove them.
	// A node only counts as scaled down if it is gone, being deleted, or
	// marked for deletion by Luna; a brief readiness change is not a
	// scale-down.
	deadline := time.Now().Add(5 * time.Minute)
	for time.Now().Before(deadline) {
		nodes, err := listBinPackingNodes(fixture.Context, fixture)
		require.NoError(t, err)
		count := 0
		for i := range nodes {
			if !isNodeBeingRemoved(&nodes[i]) {
				count++
			}
		}
		require.GreaterOrEqual(t, count, minimumBinPackingNodes,
			"idle bin-packing nodes were scaled down below the minimum")
		time.Sleep(10 * time.Second)
	}
	t.Logf("bin-packing nodes stayed at or above the minimum of %d", minimumBinPackingNodes)
}

// listBinPackingNodes lists the bin-packing nodes managed by this test's Luna.
func listBinPackingNodes(ctx context.Context, fixture *Fixture) ([]corev1.Node, error) {
	nodeList, err := fixture.lunaClientSet.CoreV1().Nodes().List(
		ctx,
		metav1.ListOptions{
			LabelSelector: fmt.Sprintf("node.elotl.co/managed-by=%s-bin-pack", fixture.SystestId),
		},
	)
	if err != nil {
		return nil, err
	}
	return nodeList.Items, nil
}

// isNodeInitialized reports whether a node is ready, schedulable, done with
// cloud provider initialization, and not being removed.
func isNodeInitialized(node *corev1.Node) bool {
	return elotlk8s.IsNodeReadyAndSchedulable(node) &&
		!elotlk8s.HasTaint(*node, cloudProviderUninitializedTaint) &&
		!isNodeBeingRemoved(node)
}

// isNodeBeingRemoved reports whether a node is being deleted or has been
// marked for deletion by Luna scale-down.
func isNodeBeingRemoved(node *corev1.Node) bool {
	return node.DeletionTimestamp != nil || elotlk8s.HasToBeDeletedTaint(*node)
}
