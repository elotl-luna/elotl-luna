// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDecodeBlockDeviceMappings(t *testing.T) {
	result, err := DecodeBlockDeviceMappings(`
[{
  "DeviceName": "/dev/sda1",
  "Encrytped": false,
  "DeleteOnTermination": true,
  "Ebs": {
     "VolumeSize": 300,
     "VolumeType": "gp2"
  }
}]
`)
	require.NoError(t, err)
	require.Len(t, result, 1)
	require.Equal(t, "/dev/sda1", *result[0].DeviceName)
}
