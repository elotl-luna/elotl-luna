// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"fmt"
	"testing"

	acs "github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/containerservice/armcontainerservice/v9"
	"github.com/stretchr/testify/require"
)

var fakeShapesProvider = ShapesProvider{
	shapeMap: map[string]ComputeShapeAzure{
		"ephemeral_yes_cachedDisk_30": ComputeShapeAzure{
			ephemeralOsDiskSupported: true,
			cachedDiskGB:             30,
		},
		"ephemeral_yes_cachedDisk_100": ComputeShapeAzure{
			ephemeralOsDiskSupported: true,
			cachedDiskGB:             100,
		},
		"ephemeral_no_cachedDisk_30": ComputeShapeAzure{
			ephemeralOsDiskSupported: false,
			cachedDiskGB:             30,
		},
	},
}

func TestGetOSDiskValues(t *testing.T) {
	// Required since we use pointers
	var (
		osDiskTypeEphemeral = acs.OSDiskTypeEphemeral
		osDiskTypeManaged   = acs.OSDiskTypeManaged
	)

	var testCases = []struct {
		nodeTypeName  string
		opportunistic int32
		diskType      *acs.OSDiskType
		diskSize      int32 // 0 means nil
		expectedType  *acs.OSDiskType
		expectedSize  int32 // 0 means nil
		expectedError error
	}{
		{
			nodeTypeName:  "ephemeral_yes_cachedDisk_30",
			opportunistic: 30,
			diskType:      &osDiskTypeManaged,
			diskSize:      10,
			expectedType:  &osDiskTypeEphemeral,
			expectedSize:  30,
		},
		{
			nodeTypeName:  "ephemeral_yes_cachedDisk_30",
			opportunistic: 40,
			diskType:      &osDiskTypeManaged,
			diskSize:      0,
			expectedType:  &osDiskTypeManaged,
			expectedSize:  0,
		},
		{
			nodeTypeName:  "ephemeral_yes_cachedDisk_100",
			opportunistic: 40,
			diskType:      &osDiskTypeManaged,
			diskSize:      0,
			expectedType:  &osDiskTypeEphemeral,
			expectedSize:  40,
		},
		{
			nodeTypeName:  "ephemeral_no_cachedDisk_30",
			opportunistic: 1,
			diskType:      &osDiskTypeManaged,
			diskSize:      0,
			expectedType:  &osDiskTypeManaged,
			expectedSize:  0,
		},
		{
			nodeTypeName:  "ephemeral_no_cachedDisk_30",
			opportunistic: 1,
			diskType:      &osDiskTypeManaged,
			diskSize:      10,
			expectedType:  &osDiskTypeManaged,
			expectedSize:  10,
		},
		// Don't switch ephemeral to managed even when not supported
		{
			nodeTypeName:  "ephemeral_no_cachedDisk_30",
			opportunistic: 1,
			diskType:      &osDiskTypeEphemeral,
			diskSize:      10,
			expectedError: fmt.Errorf(
				"node type ephemeral_no_cachedDisk_30 does not support Ephemeral OS " +
					"disk type"),
		},
	}
	for _, c := range testCases {
		t.Run(
			fmt.Sprintf(
				"%s_%d_%s_%d",
				c.nodeTypeName,
				c.opportunistic,
				string(*c.diskType),
				c.diskSize,
			),
			func(t *testing.T) {
				var diskSize *int32 = nil
				if c.diskSize > 0 {
					diskSize = &c.diskSize
				}
				var az = &CloudProviderAzure{
					shapesProvider:                     fakeShapesProvider,
					opportunisticEphemeralOSDiskSizeGB: c.opportunistic,
					osDiskType:                         c.diskType,
					osDiskSizeGB:                       diskSize,
				}
				var diskType, size, err = az.getOSDiskValues(c.nodeTypeName)

				require.Equal(t, c.expectedError, err)
				require.Equal(t, c.expectedType, diskType)
				var expectedDiskSize *int32 = nil
				if c.expectedSize > 0 {
					expectedDiskSize = &c.expectedSize
				}
				require.Equal(t, expectedDiskSize, size)
			})
	}
}
