// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"fmt"
	"maps"

	"cloud.google.com/go/container/apiv1/containerpb"
	"gopkg.in/yaml.v3"
)

type LocalSsdCount struct {
	LocalSsdCount int32 `yaml:"localSsdCount"`
}

type LocalNvmeSsdBlockConfig LocalSsdCount
type EphemeralStorageLocalSsdConfig LocalSsdCount

func int32FromEnum(
	value *yaml.Node,
	name string,
	enums map[string]int32,
) (int32, error) {
	var s string
	if err := value.Decode(&s); err != nil {
		return 0, fmt.Errorf("failed to decode %s type: %s", name, err)
	}

	var v, ok = enums[s]
	if !ok {
		return 0, fmt.Errorf("invalid %s value: %s", name, s)
	}

	return v, nil
}

type CgroupMode containerpb.LinuxNodeConfig_CgroupMode

func (cm *CgroupMode) UnmarshalYAML(value *yaml.Node) error {
	var v, err = int32FromEnum(
		value, "cgroup mode", containerpb.LinuxNodeConfig_CgroupMode_value,
	)
	if err == nil {
		*cm = CgroupMode(v)
	}
	return err
}

type HugepagesConfig struct {
	HugepageSize2M *int32 `yaml:"hugepageSize2m,omitempty"`
	HugepageSize1G *int32 `yaml:"hugepageSize1g,omitempty"`
}

type TransparentHugepageEnabled containerpb.LinuxNodeConfig_TransparentHugepageEnabled

func (the *TransparentHugepageEnabled) UnmarshalYAML(value *yaml.Node) error {
	var v, err = int32FromEnum(
		value,
		"transparent hugepage enabled",
		containerpb.LinuxNodeConfig_TransparentHugepageEnabled_value,
	)
	if err == nil {
		*the = TransparentHugepageEnabled(v)
	}
	return err
}

type TransparentHugepageDefrag containerpb.LinuxNodeConfig_TransparentHugepageDefrag

func (thd *TransparentHugepageDefrag) UnmarshalYAML(value *yaml.Node) error {
	var v, err = int32FromEnum(
		value,
		"transparent hugepage defrag",
		containerpb.LinuxNodeConfig_TransparentHugepageDefrag_value,
	)
	if err == nil {
		*thd = TransparentHugepageDefrag(v)
	}
	return err
}

type LinuxNodeConfig struct {
	Sysctls                    map[string]string          `yaml:"sysctls"`
	CgroupMode                 CgroupMode                 `yaml:"cgroupMode"`
	Hugepages                  HugepagesConfig            `yaml:"hugepages"`
	TransparentHugepageEnabled TransparentHugepageEnabled `yaml:"transparentHugepageEnabled"`
	TransparentHugepageDefrag  TransparentHugepageDefrag  `yaml:"transparentHugepageDefrag"`
}

func (lnc *LinuxNodeConfig) intoContainerpbLinuxNodeConfig() *containerpb.LinuxNodeConfig {
	if lnc == nil {
		return nil
	}
	var result containerpb.LinuxNodeConfig
	result.Sysctls = maps.Clone(lnc.Sysctls)
	result.CgroupMode = containerpb.LinuxNodeConfig_CgroupMode(lnc.CgroupMode)
	result.Hugepages = &containerpb.LinuxNodeConfig_HugepagesConfig{
		HugepageSize2M: lnc.Hugepages.HugepageSize2M,
		HugepageSize1G: lnc.Hugepages.HugepageSize1G,
	}
	result.TransparentHugepageEnabled = containerpb.LinuxNodeConfig_TransparentHugepageEnabled(
		lnc.TransparentHugepageEnabled,
	)
	result.TransparentHugepageDefrag = containerpb.LinuxNodeConfig_TransparentHugepageDefrag(
		lnc.TransparentHugepageDefrag,
	)
	return &result
}

type Options struct {
	Location                       string                         `yaml:"clusterLocation"`
	ProjectId                      string                         `yaml:"projectId"`
	ImageType                      string                         `yaml:"imageType"`
	DiskType                       string                         `yaml:"diskType"`
	DiskSizeGb                     int32                          `yaml:"diskSizeGb"`
	LocalSsdCount                  int32                          `yaml:"localSsdCount"`
	LocalNvmeSsdBlockConfig        LocalNvmeSsdBlockConfig        `yaml:"localNvmeSsdBlockConfig"`
	EphemeralStorageLocalSsdConfig EphemeralStorageLocalSsdConfig `yaml:"ephemeralStorageLocalSsdConfig"`
	NodeServiceAccount             string                         `yaml:"nodeServiceAccount"`
	MaxPodsPerNode                 uint                           `yaml:"maxPodsPerNode"`
	MinCpuPlatform                 string                         `yaml:"minCpuPlatform"`
	NetworkTags                    []string                       `yaml:"networkTags"`
	GceInstanceMetadata            map[string]string              `yaml:"gceInstanceMetadata"`
	AutoUpgrade                    bool                           `yaml:"autoUpgrade"`
	BinPackingZoneSpread           bool                           `yaml:"binPackingZoneSpread"`
	BinPackingZoneAffinity         bool                           `yaml:"binPackingZoneAffinity"`
	AutoRepair                     bool                           `yaml:"autoRepair"`
	EnableSecureBoot               bool                           `yaml:"enableSecureBoot"`
	EnableIntegrityMonitoring      bool                           `yaml:"enableIntegrityMonitoring"`
	Version                        string                         `yaml:"version"`
	OauthScopes                    []string                       `yaml:"oauthScopes"`
	ResourceLabels                 map[string]string              `yaml:"resourceLabels"`
	LinuxNodeConfig                *LinuxNodeConfig               `yaml:"linuxNodeConfig"`
}
