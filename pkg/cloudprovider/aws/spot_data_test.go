// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testRegionUSEast1   = "us-east-1"
	testInstanceT2Micro = "t2.micro"
)

func TestFetchSpotAdvisorData_FallbackToEmbedded(t *testing.T) {
	tests := []struct {
		name        string
		ctx         context.Context
		description string
	}{
		{
			name:        "cancelled context forces fallback",
			ctx:         func() context.Context { ctx, cancel := context.WithCancel(context.Background()); cancel(); return ctx }(),
			description: "cancelled context should force fallback to embedded data",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := FetchSpotAdvisorData(tt.ctx)

			// Should successfully get data from embedded fallback
			require.NoError(t, err)
			assert.NotNil(t, data)
			assert.NotNil(t, data.Regions)
			assert.NotEmpty(t, data.Regions)

			// Verify we have expected regions in embedded data
			assert.Contains(t, data.Regions, testRegionUSEast1)

			// Verify data structure integrity
			usEast1 := data.Regions[testRegionUSEast1]
			assert.NotNil(t, usEast1.Linux)
			assert.NotEmpty(t, usEast1.Linux)
		})
	}
}

func TestLoadEmbeddedAdvisorData(t *testing.T) {
	data, err := loadEmbeddedAdvisorData()

	require.NoError(t, err)
	assert.NotNil(t, data)
	assert.NotEmpty(t, data.Regions)

	// Test that we can access specific data
	usEast1, exists := data.Regions[testRegionUSEast1]
	assert.True(t, exists, "us-east-1 should exist in embedded data")
	assert.NotNil(t, usEast1.Linux)
	assert.NotEmpty(t, usEast1.Linux)

	// Test that embedded data has expected instance types
	found := false
	for instanceType := range usEast1.Linux {
		if instanceType == testInstanceT2Micro {
			found = true
			break
		}
	}
	assert.True(t, found, "t2.micro should be found in embedded advisor data")
}

func TestFetchSpotAdvisorData_WithValidContext(t *testing.T) {
	// Test with a reasonable timeout that might succeed if network is available
	// but will fallback gracefully if not
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	data, err := FetchSpotAdvisorData(ctx)

	// Should always succeed (either from network or fallback)
	require.NoError(t, err)
	assert.NotNil(t, data)
	assert.NotEmpty(t, data.Regions)
}
