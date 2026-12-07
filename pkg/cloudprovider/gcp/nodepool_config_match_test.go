// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"testing"

	"cloud.google.com/go/container/apiv1/containerpb"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/stretchr/testify/assert"
)

func TestMatchLinuxNodeConfig(t *testing.T) {
	var m = func(n, o *containerpb.LinuxNodeConfig) bool {
		return (&CloudProviderGoogle{
			linuxNodeConfig: n,
		}).matchLinuxNodeConfig("", o)
	}

	assert.True(t, m(nil, nil))
	var empty = &containerpb.LinuxNodeConfig{}
	assert.True(t, m(empty, nil))
	assert.True(t, m(nil, empty))

	var (
		sysctl1 = &containerpb.LinuxNodeConfig{
			Sysctls: map[string]string{"foo": "1"},
		}
		sysctl2 = &containerpb.LinuxNodeConfig{
			Sysctls: map[string]string{"foo": "2"},
		}
	)
	assert.True(t, m(sysctl1, sysctl1))
	assert.False(t, m(sysctl1, nil))
	assert.False(t, m(sysctl1, empty))
	assert.False(t, m(nil, sysctl1))
	assert.False(t, m(sysctl1, sysctl2))
	assert.False(t, m(sysctl2, sysctl1))

	var (
		cgroup1 = &containerpb.LinuxNodeConfig{
			CgroupMode: containerpb.LinuxNodeConfig_CGROUP_MODE_UNSPECIFIED,
		}
		cgroup2 = &containerpb.LinuxNodeConfig{
			CgroupMode: containerpb.LinuxNodeConfig_CGROUP_MODE_V2,
		}
	)
	assert.True(t, m(cgroup1, cgroup1))
	assert.False(t, m(cgroup1, cgroup2))
	assert.True(t, m(cgroup1, nil))
	assert.True(t, m(cgroup1, empty))
	assert.False(t, m(cgroup2, nil))

	var (
		one        = int32(1)
		two        = int32(2)
		hugepages1 = &containerpb.LinuxNodeConfig{
			Hugepages: &containerpb.LinuxNodeConfig_HugepagesConfig{
				HugepageSize2M: &one,
			},
		}
		hugepages2 = &containerpb.LinuxNodeConfig{
			Hugepages: &containerpb.LinuxNodeConfig_HugepagesConfig{
				HugepageSize2M: &two,
			},
		}
		hugepagesEmpty = &containerpb.LinuxNodeConfig{
			Hugepages: &containerpb.LinuxNodeConfig_HugepagesConfig{},
		}
	)
	assert.True(t, m(hugepages1, hugepages1))
	assert.False(t, m(hugepages1, hugepages2))
	assert.False(t, m(hugepages1, hugepagesEmpty))
	assert.False(t, m(hugepages1, empty))
	assert.False(t, m(hugepages1, nil))
	assert.True(t, m(hugepagesEmpty, empty))
	assert.True(t, m(hugepagesEmpty, nil))

	var (
		hugepageDefragDefault = &containerpb.LinuxNodeConfig{
			TransparentHugepageDefrag: containerpb.LinuxNodeConfig_TRANSPARENT_HUGEPAGE_DEFRAG_UNSPECIFIED,
		}
		hugepageDefrag1 = &containerpb.LinuxNodeConfig{
			TransparentHugepageDefrag: containerpb.LinuxNodeConfig_TRANSPARENT_HUGEPAGE_DEFRAG_DEFER,
		}
		hugepageDefrag2 = &containerpb.LinuxNodeConfig{
			TransparentHugepageDefrag: containerpb.LinuxNodeConfig_TRANSPARENT_HUGEPAGE_DEFRAG_MADVISE,
		}
	)
	assert.True(t, m(hugepageDefrag1, hugepageDefrag1))
	assert.False(t, m(hugepageDefrag1, hugepageDefrag2))
	assert.False(t, m(hugepageDefrag1, hugepageDefragDefault))
	assert.False(t, m(hugepageDefrag1, empty))
	assert.False(t, m(hugepageDefrag1, nil))
	assert.True(t, m(hugepageDefragDefault, empty))
	assert.True(t, m(hugepageDefragDefault, nil))

	var (
		hugepageEnabledDefault = &containerpb.LinuxNodeConfig{
			TransparentHugepageEnabled: containerpb.LinuxNodeConfig_TRANSPARENT_HUGEPAGE_ENABLED_UNSPECIFIED,
		}
		hugepageEnabled1 = &containerpb.LinuxNodeConfig{
			TransparentHugepageEnabled: containerpb.LinuxNodeConfig_TRANSPARENT_HUGEPAGE_ENABLED_ALWAYS,
		}
		hugepageEnabled2 = &containerpb.LinuxNodeConfig{
			TransparentHugepageEnabled: containerpb.LinuxNodeConfig_TRANSPARENT_HUGEPAGE_ENABLED_NEVER,
		}
	)
	assert.True(t, m(hugepageEnabled1, hugepageEnabled1))
	assert.False(t, m(hugepageEnabled1, hugepageEnabled2))
	assert.False(t, m(hugepageEnabled1, hugepageEnabledDefault))
	assert.False(t, m(hugepageEnabled1, empty))
	assert.False(t, m(hugepageEnabled1, nil))
	assert.True(t, m(hugepageEnabledDefault, empty))
	assert.True(t, m(hugepageEnabledDefault, nil))
}

func matchLocalDisk(
	origLocal int32,
	origEphemeral int32,
	targetLocal int32,
	targetEphemeral int32,
) bool {
	var c = CloudProviderGoogle{
		localNvmeSsdBlockConfig: &containerpb.LocalNvmeSsdBlockConfig{
			LocalSsdCount: origLocal,
		},
		ephemeralStorageLocalSsdConfig: &containerpb.EphemeralStorageLocalSsdConfig{
			LocalSsdCount: origEphemeral,
		},
	}
	return c.matchLocalDisk(
		&containerpb.NodePool{
			Config: &containerpb.NodeConfig{
				LocalNvmeSsdBlockConfig: &containerpb.LocalNvmeSsdBlockConfig{
					LocalSsdCount: targetLocal,
				},
				EphemeralStorageLocalSsdConfig: &containerpb.EphemeralStorageLocalSsdConfig{
					LocalSsdCount: targetEphemeral,
				},
			},
		},
		"c4-highmem-24-lssd",
		&cloudprovider.ScaleRequest{
			IsBinSelect: false,
		},
	)
}

// Here we validate that c4-highmem-24-lssd gets handled correctly.
func TestMatchLocalDisk(t *testing.T) {
	assert.True(t, matchLocalDisk(4, 0, 4, 0))
	// Special case where the configured ephemeral is 0, but gets
	// automatically set to 4 when the node gets created
	assert.True(t, matchLocalDisk(0, 0, 0, 4))

	assert.False(t, matchLocalDisk(0, 0, 0, 0))
	assert.False(t, matchLocalDisk(4, 0, 0, 0))
	assert.False(t, matchLocalDisk(4, 0, 0, 4))
	assert.False(t, matchLocalDisk(0, 4, 4, 0))

	// This case should not happen in practice.
	assert.True(t, matchLocalDisk(4, 4, 4, 4))
}
