// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
)

// Every Luna metric is created, with known label combinations starting at zero.
//
// NewMetrics registers its metrics with the default Prometheus registry,
// so it can only be called once per test binary.
func TestNewMetrics(t *testing.T) {
	var m = NewMetrics()

	// Metrics with known label values start at zero for every combination,
	// so dashboards show them before the first event.
	// One series per action (up/down) or result (success/error) and packing mode.
	require.Equal(t, 4, testutil.CollectAndCount(m.ScaleActions))
	require.Equal(t, 4, testutil.CollectAndCount(m.ScaleErrors))
	require.Equal(t, 4, testutil.CollectAndCount(m.PodsEvicted))
	require.Equal(t, 4, testutil.CollectAndCount(m.NodesDrained))
	// One series per node state or skip reason and packing mode.
	require.Equal(t, 4, testutil.CollectAndCount(m.NodesRemoved))
	require.Equal(t, 4, testutil.CollectAndCount(m.PodsSkipped))
	// One series per packing mode.
	require.Equal(t, 2, testutil.CollectAndCount(m.NodeStartupDuration))
	require.Equal(t, 2, testutil.CollectAndCount(m.UnschedulablePods))
	require.Equal(t, 2, testutil.CollectAndCount(m.ClusterGPUExceeded))
	require.Equal(t, 2, testutil.CollectAndCount(m.NodesScaleUpRequestExpired))
	require.Equal(t, 2, testutil.CollectAndCount(m.InsufficientFreeAddressesInSubnetThrown))

	// Metrics labelled by node type only appear once a node type is used.
	require.Equal(t, 0, testutil.CollectAndCount(m.StartedNodeTypes))
	require.Equal(t, 0, testutil.CollectAndCount(m.BackoffActive))
}
