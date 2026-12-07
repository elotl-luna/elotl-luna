// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package cloudprovider

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestSatisfiesGPUValue(t *testing.T) {
	gpuRequested := 1
	gpuSlices := 1
	gpuSupplied := 1
	maxGPUs := 0
	assert.True(t, SatisfiesGPUValue(gpuRequested, gpuSlices, gpuSupplied, maxGPUs))
	assert.True(t, SatisfiesGPUValue(gpuRequested, gpuSlices, gpuSupplied, 1))
	assert.True(t, SatisfiesGPUValue(gpuRequested, gpuSlices, gpuSupplied, 2))
	assert.True(t, SatisfiesGPUValue(2, 2, 1, 1))
	assert.False(t, SatisfiesGPUValue(gpuRequested, gpuSlices, 0, maxGPUs))
	assert.False(t, SatisfiesGPUValue(gpuRequested, gpuSlices, 2, 1))
	assert.False(t, SatisfiesGPUValue(4, 2, 2, 1))
}

func TestGetAvailableSubnetLocations(t *testing.T) {
	locations := GetAvailableSubnetLocations(
		func(name string, currentTime time.Time) bool {
			return name != "cluster-subnet2"
		},
		&ScaleRequest{
			NodeType: NodeType{
				SubnetLocations: "cluster-subnet1:cluster-subnet2:cluster-subnet3",
			},
		},
	)
	assert.Equal(t, "cluster-subnet1:cluster-subnet3", locations)
}
