// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsFamily(t *testing.T) {
	var c = CloudProviderAzure{}

	assert.True(t, c.IsFamily("Standard_M416ms_v2", "M416ms_v2"))
	assert.True(t, c.IsFamily("Standard_M416ms_v2", "M"))
	assert.False(t, c.IsFamily("Standard_M416ms_v2", "N"))
	assert.True(t, c.IsFamily("Standard_NC4as_T4_v3", "NC4as_T4_v3"))
	assert.True(t, c.IsFamily("Standard_NC4as_T4_v3", "NC"))
	assert.False(t, c.IsFamily("Standard_M416ms_v2", "N"))
}
