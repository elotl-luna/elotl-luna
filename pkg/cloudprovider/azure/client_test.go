// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestGetPodSubnet(t *testing.T) {
	sysPodSubnet := "/subscriptions/00000000-0000-0000-0000-000000000000/resourceGroups/example-rg/providers/Microsoft.Network/virtualNetworks/example-vnet/subnets/podsubnet"
	aksPodSubnet := "podsubnet1"
	podSubnet := getPodSubnet(&sysPodSubnet, "nodePoolName", aksPodSubnet)
	updPodSubnet := "/subscriptions/00000000-0000-0000-0000-000000000000/resourceGroups/example-rg/providers/Microsoft.Network/virtualNetworks/example-vnet/subnets/podsubnet1"
	assert.Equal(t, *podSubnet, updPodSubnet)
}
