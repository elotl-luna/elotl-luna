// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCalculateSystemReservedCpuMillicores(t *testing.T) {
	assert.Equal(t, CalculateSystemReservedCpuMillicores(0), reservedMilliCpu1)
	assert.Equal(t, CalculateSystemReservedCpuMillicores(1), reservedMilliCpu1)
	assert.Equal(t, CalculateSystemReservedCpuMillicores(3), 120)
	assert.Equal(t, CalculateSystemReservedCpuMillicores(64), reservedMilliCpu64)
	assert.Equal(t, CalculateSystemReservedCpuMillicores(65), reservedMilliCpu64+(reservedMilliCpu64/64))
}

func TestGetInstanceFamily(t *testing.T) {
	assert.Equal(t, getInstanceFamily("Standard_B4ms"), "B4ms")
	assert.Equal(t, getInstanceFamily("Standard_M8-2ms"), "M8-2ms")
	assert.Equal(t, getInstanceFamily("Standard_NV6_Promo"), "NV6_Promo")
	assert.Equal(t, getInstanceFamily("Standard_D8as_v4"), "D8as_v4")
	assert.Equal(t, getInstanceFamily("Standard_DS12-1_v2"), "DS12-1_v2")
	assert.Equal(t, getInstanceFamily("Standard_ND96amsr_A100_v4"), "ND96amsr_A100_v4")
	assert.Equal(t, getInstanceFamily("Standard_D12_v2_Promo"), "D12_v2_Promo")
}

func TestKubeletReserved(t *testing.T) {
	assert.Equal(t, kubeletReserved(0), 0.0)
	assert.Equal(t, kubeletReserved(0.9999), 0.9999/4)
	for i := 1; i < 5; i++ {
		assert.Equal(t, kubeletReserved(float64(i)), float64(i)/4)
	}
	for i := 5; i < 9; i++ {
		assert.Equal(t, 1.0+float64(i-4)/5, kubeletReserved(float64(i)), i)
	}
	for i := 9; i < 17; i++ {
		assert.InDelta(t, 1.0+0.8+float64(i-8)/10, kubeletReserved(float64(i)), 0.0001, i)
	}
	for i := 17; i < 129; i++ {
		assert.InDelta(t, 1.0+0.8+0.8+float64(i-16)*0.06, kubeletReserved(float64(i)), 0.0001, i)
	}
	for i := 129; i < 1000; i++ {
		assert.InDelta(t, 1.0+0.8+0.8+6.72+float64(i-128)*0.02, kubeletReserved(float64(i)), 0.0001, i)
	}
}

func TestIsArmProcessorType(t *testing.T) {
	assert.True(t, isArmProcessorType("Standard_D8pds_v5"))
	assert.True(t, isArmProcessorType("Standard_B16ps_v2"))
	assert.True(t, isArmProcessorType("Standard_B16ps_v2"))
	assert.True(t, isArmProcessorType("Standard_D96ps_v6"))
	assert.False(t, isArmProcessorType("Standard_A8_v2"))
	assert.False(t, isArmProcessorType("Standard_D8ds_v5"))
	assert.False(t, isArmProcessorType("Standard_DC128es_v6"))
}
