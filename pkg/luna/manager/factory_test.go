// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/elotl-luna/elotl-luna/pkg/luna"
)

// A bin-packing size below the bin-select threshold is raised to the threshold.
func TestGetBinpackingQuantity(t *testing.T) {
	var tests = map[string]struct {
		value, binselectValue, expected string
	}{
		"value above threshold is kept":   {value: "8", binselectValue: "4", expected: "8"},
		"value below threshold is raised": {value: "2", binselectValue: "4", expected: "4"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			q, err := getBinpackingQuantity("cpu", tc.value, "threshold", tc.binselectValue)

			require.NoError(t, err)
			require.True(t, q.Equal(resource.MustParse(tc.expected)))
		})
	}
}

// A size that cannot be parsed is an error.
func TestGetBinpackingQuantityInvalidValue(t *testing.T) {
	_, err := getBinpackingQuantity("cpu", "not-a-number", "threshold", "4")
	require.Error(t, err)

	_, err = getBinpackingQuantity("cpu", "4", "threshold", "not-a-number")
	require.Error(t, err)
}

// A GPU count below the bin-select threshold is raised to one less than the threshold.
func TestGetBinpackingGPUQuantity(t *testing.T) {
	var tests = map[string]struct {
		value, binselectValue, expected string
	}{
		"value above threshold is kept":          {value: "4", binselectValue: "2", expected: "4"},
		"value below threshold is threshold - 1": {value: "0", binselectValue: "2", expected: "1"},
		"value equal to threshold - 1 is kept":   {value: "1", binselectValue: "2", expected: "1"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			q, err := getBinpackingGPUQuantity("gpu", tc.value, "threshold", tc.binselectValue)

			require.NoError(t, err)
			require.True(t, q.Equal(resource.MustParse(tc.expected)))
		})
	}
}

// GPU counts must be whole numbers.
func TestGetBinpackingGPUQuantityRejectsFractions(t *testing.T) {
	_, err := getBinpackingGPUQuantity("gpu", "500m", "threshold", "2")
	require.Error(t, err)

	_, err = getBinpackingGPUQuantity("gpu", "1", "threshold", "1500m")
	require.Error(t, err)
}

// Bin-packing settings are built from the Luna options.
func TestBinPackingFromOptions(t *testing.T) {
	var options = &luna.LunaOptions{}
	options.BinPackingNodeCpu = "2"
	options.BinPackingNodeMemory = "8Gi"
	options.BinPackingNodeGPU = "1"
	options.BinPackingNodeMinPodCount = 3
	options.BinPackingMinimumNodeCount = 1
	options.BinSelectPodCpuThreshold = "4"
	options.BinSelectPodMemoryThreshold = "4Gi"
	options.BinSelectPodGPUThreshold = "1"

	bp, err := binPackingFromOptions(options, "luna-app")

	require.NoError(t, err)
	require.True(t, bp.VCPU.Equal(resource.MustParse("4")), "CPU is raised to the bin-select threshold")
	require.True(t, bp.Memory.Equal(resource.MustParse("8Gi")))
	require.True(t, bp.GPU.Equal(resource.MustParse("1")))
	require.Equal(t, uint(3), bp.PodCount)
	require.Equal(t, uint(1), bp.MinimumNodeCount)
	require.Equal(t, "luna-app", bp.NodeSelector)
}

// An invalid size in the options is an error.
func TestBinPackingFromOptionsInvalidValue(t *testing.T) {
	var options = &luna.LunaOptions{}
	options.BinPackingNodeCpu = "not-a-number"
	options.BinSelectPodCpuThreshold = "4"

	_, err := binPackingFromOptions(options, "luna-app")

	require.Error(t, err)
}

// A GPU time-slice count below 1 is reset to 1.
func TestValidateGPUTimeSlices(t *testing.T) {
	require.Equal(t, 1, validateGPUTimeSlices(-3))
	require.Equal(t, 1, validateGPUTimeSlices(0))
	require.Equal(t, 1, validateGPUTimeSlices(1))
	require.Equal(t, 4, validateGPUTimeSlices(4))
}

// An empty pattern gives no regexp, a valid one compiles, and an invalid one is an error.
func TestRegexpFromString(t *testing.T) {
	r, err := regexpFromString("empty", "")
	require.NoError(t, err)
	require.Nil(t, r)

	r, err = regexpFromString("valid", "^m5\\.")
	require.NoError(t, err)
	require.True(t, r.MatchString("m5.large"))

	_, err = regexpFromString("invalid", "[")
	require.Error(t, err)
}

// An empty pending-pod reason matches any reason; an invalid pattern is an error.
func TestCompilePendingPodReason(t *testing.T) {
	r, err := compilePendingPodReason("")
	require.NoError(t, err)
	require.Nil(t, r)

	r, err = compilePendingPodReason("Unschedulable")
	require.NoError(t, err)
	require.True(t, r.MatchString("Unschedulable"))

	_, err = compilePendingPodReason("[")
	require.Error(t, err)
}
