// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package oci

import (
	"math"
	"sort"
	"testing"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/api/resource"
)

func TestOcpuVcpuConversion(t *testing.T) {
	testCases := []struct {
		name      string
		ocpu      int
		processor ProcessorType
		vcpu      int
	}{
		{"test_convert_intel_1", 1, ProcessorTypeIntel, 2},
		{"test_convert_intel_2", 2, ProcessorTypeIntel, 4},
		{"test_convert_amd", 3, ProcessorTypeAMD, 6},
		{"test_convert_arm1", 4, ProcessorTypeARM_A1, 4},
		{"test_convert_arm2", 5, ProcessorTypeARM_A2, 10},
	}

	for _, test := range testCases {
		t.Run(test.name, func(t *testing.T) {
			vcpu := ocpuToVcpu(test.ocpu, test.processor)
			assert.Equal(t, test.vcpu, vcpu)
			ocpu := vcpuToOcpu(test.vcpu, test.processor)
			assert.Equal(t, test.ocpu, ocpu)
		})
	}

	assert.Equal(t, 4, vcpuToOcpu(7, "Intel"))
	assert.Panics(t, func() { ocpuToVcpu(1, "Not_Exist_Processor") })
}

func TestFindInstanceTypes(t *testing.T) {
	testCases := []struct {
		name        string
		requiredCpu string
		requiredMem string
		requiredGPU string
		poolName    string
		isFlex      bool
	}{
		{"cpu_0_mem_0", "0m", "0Mi", "0", "VM.Standard.A1.Flex.1.2", true},
		{"cpu_1_mem_1", "100m", "100Mi", "0", "VM.Standard.A1.Flex.1.2", true},
		{"cpu_1_mem_1G", "1", "1G", "0", "VM.Standard.E3.Flex.2.3", true},
		{"cpu_1_mem_6", "1", "6G", "0", "VM.Standard.A2.Flex.2.7", true},
		{"cpu_1_mem_70", "1", "70G", "0", "VM.Standard.A1.Flex.2.68", true},
		{"cpu_2_mem_15", "2", "15G", "0", "VM.Standard2.2.4.30", false},
		{"cpu_2_mem_8_gpu_1", "2", "8G", "1", "VM.GPU2.1.24.72", false},
		{"cpu_2_mem_73_gpu_1", "2", "73Gi", "1", "VM.GPU.A10.1.30.240", false},
		{"gpu_2", "2", "8G", "2", "VM.GPU.A10.2.60.480", false},
		{"gpu_4", "2", "8G", "4", "VM.GPU3.4.48.360", false},
	}

	for _, test := range testCases {
		t.Run(test.name, func(t *testing.T) {
			rcpu := resource.MustParse(test.requiredCpu)
			rmemory := resource.MustParse(test.requiredMem)
			rgpu := resource.MustParse(test.requiredGPU)
			req := &cloudprovider.NodeTypeRequirements{
				NodeTypeSpec: cloudprovider.NodeTypeSpec{
					Cpu:    &rcpu,
					Memory: &rmemory,
					GPU:    &rgpu,
				},
			}
			allShapes := findInstanceTypes(
				requirementsMatch(req),
				&rcpu,
				&rmemory,
				false,
				0,
				true,
			)
			require.GreaterOrEqual(t, len(allShapes), 1, "empty list of shape returned")
			assert.True(t, sort.SliceIsSorted(allShapes, func(i, j int) bool {
				return allShapes[i].pricePerHour < allShapes[j].pricePerHour
			}))
			clusterId := "clusterId"
			for _, shape := range allShapes {
				nt := shape.NodeType(clusterId)
				assert.Equal(t, shape.Shape, nt.Name)
				assert.GreaterOrEqual(t, int64(shape.cpu), rcpu.Value(), nt.Name)
				reqMem := int64(math.Ceil(float64(rmemory.Value()) / (1024 * 1024 * 1024)))
				assert.GreaterOrEqual(t, int64(shape.Memory), reqMem, nt.Name)
			}
			// Ensure the shape we are expecting was returned
			var found = false
			for _, shape := range allShapes {
				if shape.IsFlex == test.isFlex || shape.nodePoolName == test.poolName {
					found = true
					break
				}
			}
			assert.True(t, found, "shape %s (flex=%v) not found", test.poolName, test.isFlex)
		})
	}

	t.Run("no suitable resource", func(t *testing.T) {
		rcpu := resource.NewQuantity(1000, resource.DecimalSI)
		rmemory := resource.NewScaledQuantity(1000, resource.Giga)
		req := &cloudprovider.NodeTypeRequirements{
			NodeTypeSpec: cloudprovider.NodeTypeSpec{
				Cpu:    rcpu,
				Memory: rmemory,
				GPU:    resource.NewQuantity(0, resource.DecimalSI),
			},
		}
		allShapes := findInstanceTypes(
			requirementsMatch(req),
			rcpu,
			rmemory,
			true,
			15,
			false,
		)

		assert.Empty(t, allShapes)
	})
}
