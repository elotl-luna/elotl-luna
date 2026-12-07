// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"testing"

	acs "github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/containerservice/armcontainerservice/v9"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/util/yaml"
)

func TestUnmarshalKubeletDiskType(t *testing.T) {
	var kdt KubeletDiskType
	var err = yaml.Unmarshal([]byte("INVALID"), &kdt)
	require.EqualError(
		t,
		err,
		"error unmarshaling JSON: while decoding JSON: unable to parse KubeletDiskType: INVALID",
	)
	require.Equal(t, KubeletDiskType(""), kdt)

	require.NoError(
		t,
		yaml.Unmarshal([]byte(acs.KubeletDiskTypeTemporary), &kdt),
	)
	require.Equal(t, KubeletDiskType(acs.KubeletDiskTypeTemporary), kdt)

	require.NoError(
		t,
		yaml.Unmarshal([]byte(acs.KubeletDiskTypeOS), &kdt),
	)
	require.Equal(t, KubeletDiskType(acs.KubeletDiskTypeOS), kdt)
}

func TestUnmarshalOSDiskType(t *testing.T) {
	var odt OSDiskType
	var err = yaml.Unmarshal([]byte("INVALID"), &odt)
	require.EqualError(
		t,
		err,
		"error unmarshaling JSON: while decoding JSON: unable to parse OSDiskType: INVALID",
	)
	require.Equal(t, OSDiskType(""), odt)

	require.NoError(
		t,
		yaml.Unmarshal([]byte(acs.OSDiskTypeManaged), &odt),
	)
	require.Equal(t, OSDiskType(acs.OSDiskTypeManaged), odt)

	require.NoError(
		t,
		yaml.Unmarshal([]byte(acs.OSDiskTypeEphemeral), &odt),
	)
	require.Equal(t, OSDiskType(acs.OSDiskTypeEphemeral), odt)
}

var (
	empty = []byte(`
enableUltraSSD:
kubeletDiskType:
osDiskSizeGB:
osDiskType:
`)
	filled = []byte(`
enableUltraSSD: true
kubeletDiskType: Temporary
osDiskSizeGB: 123
osDiskType: Ephemeral
`)
)

func TestUnmarshalOptionsDisk(t *testing.T) {
	var o Options
	var err = yaml.UnmarshalStrict(empty, &o)
	require.NoError(t, err)
	require.Equal(
		t,
		Options{
			EnableUltraSSD:  nil,
			KubeletDiskType: KubeletDiskType(""),
			OSDiskSizeGB:    nil,
			OSDiskType:      OSDiskType(""),
		},
		o,
	)
	require.True(t, o.KubeletDiskType.Empty())
	require.True(t, o.OSDiskType.Empty())

	err = yaml.UnmarshalStrict(filled, &o)
	require.NoError(t, err)
	var trueValue = true
	var sizeValue int32 = 123
	require.Equal(
		t,
		Options{
			EnableUltraSSD:  &trueValue,
			KubeletDiskType: KubeletDiskType("Temporary"),
			OSDiskSizeGB:    &sizeValue,
			OSDiskType:      OSDiskType("Ephemeral"),
		},
		o,
	)
}
