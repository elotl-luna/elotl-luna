// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"fmt"

	"cloud.google.com/go/container/apiv1/containerpb"
	"k8s.io/klog/v2"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/elotl-luna/elotl-luna/pkg/configuration"
	"github.com/elotl-luna/elotl-luna/pkg/labelkeys"
)

const (
	LocalSsdCountAnnotationKey                  = labelkeys.NodePrefix + "gcp.localSsdCount"
	LocalNvmeSsdBlockConfigAnnotationKey        = labelkeys.NodePrefix + "gcp.localNvmeSsdBlockConfig.localSsdCount"
	EphemeralStorageLocalSsdConfigAnnotationKey = labelkeys.NodePrefix + "gcp.ephemeralStorageLocalSsdConfig.localSsdCount"
	MinCpuPlatformAnnotationKey                 = labelkeys.NodePrefix + "gcp.minCpuPlatform"
)

// Annotations used to configure
var BinSelectPodAnnotations = []string{
	LocalSsdCountAnnotationKey,
	LocalNvmeSsdBlockConfigAnnotationKey,
	EphemeralStorageLocalSsdConfigAnnotationKey,
	MinCpuPlatformAnnotationKey,
}

func getInt32AnnotationFromPod(req *cloudprovider.ScaleRequest, key string) int32 {
	// Annotation configuration is only supported for bin-selected nodes
	if !req.IsBinSelect {
		// This query should never happen in practice. All the pods with
		// node configuration annotations should have been bin-selected.
		klog.Warningf("Annotation %s is not supported with bin-packing", key)
		return 0
	}
	var result int32
	var value = req.PodAnnotations[key]
	if value != "" {
		if _, err := fmt.Sscanf(value, "%d", &result); err != nil {
			klog.Errorf("Unable to parse annotation %s from pod: %s", key, err)
		}
	}
	return result
}

func (c *CloudProviderGoogle) getLocalSsdCount(req *cloudprovider.ScaleRequest) int32 {
	var result = getInt32AnnotationFromPod(req, LocalSsdCountAnnotationKey)
	if result == 0 {
		return c.localSsdCount
	} else {
		klog.V(3).Infof(
			"Using pod annotation %s: %d",
			LocalSsdCountAnnotationKey,
			result,
		)
		return result
	}
}

func (c *CloudProviderGoogle) getLocalNvmeSsdBlockConfig(
	req *cloudprovider.ScaleRequest,
) *containerpb.LocalNvmeSsdBlockConfig {
	var result = getInt32AnnotationFromPod(req, LocalNvmeSsdBlockConfigAnnotationKey)
	if result == 0 {
		return c.localNvmeSsdBlockConfig
	} else {
		klog.V(3).Infof(
			"Using pod annotation %s: %d",
			LocalNvmeSsdBlockConfigAnnotationKey,
			result,
		)
		return &containerpb.LocalNvmeSsdBlockConfig{
			LocalSsdCount: result,
		}
	}
}

func (c *CloudProviderGoogle) getEphemeralStorageLocalSsdConfig(
	req *cloudprovider.ScaleRequest,
) *containerpb.EphemeralStorageLocalSsdConfig {
	var result = getInt32AnnotationFromPod(req, EphemeralStorageLocalSsdConfigAnnotationKey)
	if result == 0 {
		return c.ephemeralStorageLocalSsdConfig
	} else {
		klog.V(3).Infof(
			"Using pod annotation %s: %d",
			EphemeralStorageLocalSsdConfigAnnotationKey,
			result,
		)
		return &containerpb.EphemeralStorageLocalSsdConfig{
			LocalSsdCount: result,
		}
	}
}

func (c *CloudProviderGoogle) getMinCpuPlatform(
	req *cloudprovider.ScaleRequest,
) string {
	var m, ok = req.PodAnnotations[MinCpuPlatformAnnotationKey]
	if req.IsBinSelect && ok {
		if m == "" {
			klog.V(3).Infof(
				"Using empty pod annotation %s", MinCpuPlatformAnnotationKey,
			)
		} else {
			if req.PodAnnotations[configuration.InstanceFamilyInclusions] == "" &&
				req.PodAnnotations[configuration.InstanceTypeRegexp] == "" {
				klog.Warningf(
					"The annotation %s is set to %s, but the annotations %s and %s are not "+
						"set. IGNORING %s annotation.",
					MinCpuPlatformAnnotationKey,
					m,
					configuration.InstanceFamilyInclusions,
					configuration.InstanceTypeRegexp,
					MinCpuPlatformAnnotationKey,
				)
				return ""
			}
			klog.V(3).Infof(
				"Using pod annotation %s: %s", MinCpuPlatformAnnotationKey, m,
			)
		}
		return m
	} else {
		return c.minCpuPlatform
	}
}
