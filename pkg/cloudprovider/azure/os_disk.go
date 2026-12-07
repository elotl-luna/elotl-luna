// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"fmt"

	acs "github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/containerservice/armcontainerservice/v9"
	"k8s.io/klog/v2"
)

var osDiskTypeEphemeral = acs.OSDiskTypeEphemeral

// Determine the OS disk type and size
func (az *CloudProviderAzure) getOSDiskValues(
	nodeTypeName string,
) (
	*acs.OSDiskType,
	*int32,
	error,
) {
	var shape = az.shapesProvider.shapeMap[nodeTypeName]

	if !shape.ephemeralOsDiskSupported {
		if az.osDiskType != nil &&
			*az.osDiskType == acs.OSDiskTypeEphemeral {
			var err = fmt.Errorf(
				"node type %s does not support %s OS disk type",
				nodeTypeName,
				acs.OSDiskTypeEphemeral,
			)
			return nil, nil, err
		}
		return az.osDiskType, az.osDiskSizeGB, nil
	}

	// Ephemeral OS disks are free, while Azure charges for managed OS disks.
	// See https://learn.microsoft.com/en-us/azure/virtual-machines/ephemeral-os-disks
	if az.opportunisticEphemeralOSDiskSizeGB <= shape.cachedDiskGB &&
		shape.ephemeralOsDiskSupported {
		klog.V(2).Infof(
			"OS Disk can fit in %s VM cache (%dGB), using ephemeral OS disk.",
			nodeTypeName,
			shape.cachedDiskGB,
		)
		return &osDiskTypeEphemeral, &az.opportunisticEphemeralOSDiskSizeGB, nil
	}

	return az.osDiskType, az.osDiskSizeGB, nil
}
