// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDecodeMetaData(t *testing.T) {
	result, err := DecodeMetaData(`{
"HttpEndpoint":"enabled",
"HttpProtocolIpv6":"disabled",
"HttpPutResponseHopLimit":42,
"HttpTokens":"required",
"InstanceMetadataTagsState":"disabled"
}`)

	require.NoError(t, err)
	require.Equal(t, "enabled", string(result.HttpEndpoint))
	require.Equal(t, "required", string(result.HttpTokens))
}
