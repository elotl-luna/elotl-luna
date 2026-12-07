// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"fmt"

	acs "github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/containerservice/armcontainerservice/v9"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/klog/v2"
)

type Options struct {
	Location                string `yaml:"clusterLocation"`
	ResourceGroupName       string `yaml:"resourceGroupName"`
	SubscriptionId          string `yaml:"subscriptionId"`
	BinPackingNodePodSubnet string `yaml:"binPackingNodePodSubnet"`
	EnableNodePublicIP      bool   `yaml:"enableNodePublicIP"`

	OpportunisticEphemeralOSDiskSizeGB int32           `yaml:"opportunisticEphemeralOSDiskSizeGB"`
	EnableUltraSSD                     *bool           `yaml:"enableUltraSSD"`
	KubeletDiskType                    KubeletDiskType `yaml:"kubeletDiskType"`
	OSDiskSizeGB                       *int32          `yaml:"osDiskSizeGB"`
	OSDiskType                         OSDiskType      `yaml:"osDiskType"`
	EnableArtifactStreaming            *bool           `yaml:"enableArtifactStreaming"`
	// XXX This configuration option is deprecated
	UseEphemeralOsDisk UseEphemeralOsDiskDeprecated `yaml:"useEphemeralOsDisk"`
}

type UseEphemeralOsDiskDeprecated bool

func (ue *UseEphemeralOsDiskDeprecated) UnmarshalText(text []byte) error {
	switch string(text) {
	case "true":
		klog.Warning("useEphemeralOsDisk is deprecated, use opportunisticEphemeralOSDiskSizeGB instead")
		*ue = UseEphemeralOsDiskDeprecated(true)
		return nil
	case "false":
		*ue = UseEphemeralOsDiskDeprecated(false)
		return nil
	default:
		return fmt.Errorf("invalid boolean value: %s", string(text))
	}
}

type KubeletDiskType string

func (kdt *KubeletDiskType) Empty() bool {
	return *kdt == ""
}

var kubeletDiskTypeValues = sets.New[string](
	string(acs.KubeletDiskTypeOS), string(acs.KubeletDiskTypeTemporary),
)

func (kdt *KubeletDiskType) UnmarshalText(text []byte) error {
	var x = string(text)
	if x == "" {
		*kdt = KubeletDiskType("")
		return nil
	}
	if !kubeletDiskTypeValues.Has(x) {
		*kdt = KubeletDiskType("")
		return fmt.Errorf("unable to parse KubeletDiskType: %s", x)
	}
	*kdt = KubeletDiskType(x)
	return nil
}

type OSDiskType string

func (odt *OSDiskType) Empty() bool {
	return *odt == ""
}

var osDiskTypeValues = sets.New[string](
	string(acs.OSDiskTypeManaged), string(acs.OSDiskTypeEphemeral),
)

func (odt *OSDiskType) UnmarshalText(text []byte) error {
	var x = string(text)
	if x == "" {
		*odt = OSDiskType("")
		return nil
	}
	if !osDiskTypeValues.Has(x) {
		*odt = OSDiskType("")
		return fmt.Errorf("unable to parse OSDiskType: %s", x)
	}
	*odt = OSDiskType(x)
	return nil
}
