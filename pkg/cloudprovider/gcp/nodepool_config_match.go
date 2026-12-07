// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"maps"
	"reflect"
	"slices"
	"sort"
	"strings"

	"cloud.google.com/go/container/apiv1/containerpb"
	"k8s.io/klog/v2"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/elotl-luna/elotl-luna/pkg/configuration"
)

func getExistingMaxPodsPerNode(nodePool *containerpb.NodePool) int64 {
	if nodePool.MaxPodsConstraint != nil {
		return nodePool.MaxPodsConstraint.MaxPodsPerNode
	} else {
		return int64(maxPodsPerNodeDefault)
	}
}

func (c *CloudProviderGoogle) matchNodeManagement(
	name string,
	orig *containerpb.NodeManagement,
) bool {
	var nodeManagement = &containerpb.NodeManagement{
		AutoUpgrade: c.autoUpgrade,
		AutoRepair:  c.autoRepair,
	}
	if !reflect.DeepEqual(nodeManagement, orig) {
		klog.V(2).Infof("Node pool %s node management mismatch; existing %#v, new %#v",
			name, orig, nodeManagement)
		return false
	}
	return true
}

func (c *CloudProviderGoogle) matchShieldedInstanceConfig(
	name string,
	orig *containerpb.ShieldedInstanceConfig,
) bool {
	var shieldedInstanceConfig = &containerpb.ShieldedInstanceConfig{
		EnableSecureBoot:          c.enableSecureBoot,
		EnableIntegrityMonitoring: c.enableIntegrityMonitoring,
	}
	if !reflect.DeepEqual(shieldedInstanceConfig, orig) {
		klog.V(2).Infof("Node pool %s shielded instance configuration mismatch; existing %#v, new %#v",
			name, orig, shieldedInstanceConfig)
		return false
	}
	return true
}

func (c *CloudProviderGoogle) matchLinuxNodeConfig(
	name string,
	orig *containerpb.LinuxNodeConfig,
) bool {
	var (
		o = orig
		n = c.linuxNodeConfig
	)
	if !maps.Equal(n.GetSysctls(), o.GetSysctls()) ||
		n.GetCgroupMode() != o.GetCgroupMode() ||
		n.GetHugepages().GetHugepageSize2M() != o.GetHugepages().GetHugepageSize2M() ||
		n.GetHugepages().GetHugepageSize1G() != o.GetHugepages().GetHugepageSize1G() ||
		n.GetTransparentHugepageDefrag() != o.GetTransparentHugepageDefrag() ||
		n.GetTransparentHugepageEnabled() != o.GetTransparentHugepageEnabled() {
		klog.V(2).Infof(
			"Node pool %s LinuxNodeConfig mismatch; existing %#v, new %#v",
			name,
			orig,
			c.linuxNodeConfig,
		)
		return false
	}
	return true
}

func (c *CloudProviderGoogle) matchNodePoolLocations(
	name string,
	newNodePoolLocations, oldNodePoolLocations []string,
) bool {
	cloneNewNPLocations := slices.Clone(newNodePoolLocations)
	sort.Strings(cloneNewNPLocations)
	cloneOldNPLocations := slices.Clone(oldNodePoolLocations)
	sort.Strings(cloneOldNPLocations)
	if !slices.Equal(cloneNewNPLocations, cloneOldNPLocations) {
		klog.V(2).Infof("Node pool %s locations mismatch; existing %v, new %v",
			name, cloneOldNPLocations, cloneNewNPLocations)
		return false
	}
	return true
}

// Compare OAuth scopes based on what’s documented at:
// https://cloud.google.com/kubernetes-engine/docs/how-to/access-scopes#standard-scopes
func (c *CloudProviderGoogle) matchOauthScopes(
	name string,
	orig []string,
	cluster *containerpb.Cluster,
	gpu bool,
) bool {
	// Whether logging & monitoring are enabled on the cluster
	var logging = cluster.LoggingService != "none"
	var monitoring = cluster.MonitoringService != "none"

	var scopes []string
	if c.nodeServiceAccount == "" {
		if len(c.oauthScopes) == 0 {
			scopes = []string{
				"https://www.googleapis.com/auth/devstorage.read_only",
				"https://www.googleapis.com/auth/service.management.readonly",
				"https://www.googleapis.com/auth/servicecontrol",
				"https://www.googleapis.com/auth/trace.append",
			}
		} else {
			scopes = slices.Clone(c.oauthScopes)
		}
		if logging {
			scopes = append(scopes, "https://www.googleapis.com/auth/logging.write")
		}
		if monitoring {
			scopes = append(scopes, "https://www.googleapis.com/auth/monitoring")
		} else {
			scopes = append(scopes, "https://www.googleapis.com/auth/monitoring.write")
		}
	} else {
		if len(c.oauthScopes) == 0 {
			scopes = []string{
				"https://www.googleapis.com/auth/userinfo.email",
				"https://www.googleapis.com/auth/cloud-platform",
			}
		} else {
			scopes = slices.Clone(c.oauthScopes)
			if logging {
				scopes = append(scopes, "https://www.googleapis.com/auth/logging.write")
			}
			if monitoring {
				scopes = append(scopes, "https://www.googleapis.com/auth/monitoring")
			} else {
				scopes = append(scopes, "https://www.googleapis.com/auth/monitoring.write")
			}
		}
	}

	if gpu && !slices.Contains(scopes, gpuOauthScope) {
		scopes = append(scopes, gpuOauthScope)
	}

	o := slices.Clone(orig)
	sort.Strings(scopes)
	sort.Strings(o)
	var equal = slices.Equal(scopes, o)
	if !equal {
		klog.V(2).Infof(
			"Node pool %s Oauth scopes mismatch; existing %s, new %s",
			name, o, scopes)
	}
	return equal
}

func nodePoolHasGPU(nodePool *containerpb.NodePool) bool {
	return IsGPUAcceleratedInstanceType(nodePool.Config.MachineType) || len(nodePool.Config.Accelerators) > 0
}

func nodePoolHasARM(nodePool *containerpb.NodePool) bool {
	return isArmInstanceType(nodePool.Config.MachineType)
}

func (c *CloudProviderGoogle) matchGPUConfig(
	nodePool *containerpb.NodePool,
	scaleRequest *cloudprovider.ScaleRequest,
) bool {
	equal := true
	name := nodePool.Name

	npHasGPU := nodePoolHasGPU(nodePool)
	reqHasGPU := scaleRequest.NodeType.Gpu > 0
	if npHasGPU && reqHasGPU {
		var npGPUCount int
		var npGPUType string
		if IsGPUAcceleratedInstanceType(nodePool.Config.MachineType) {
			npGPUCount, npGPUType = getGPUsFromGPUAcceleratedInstanceType(nodePool.Config.MachineType)
		} else {
			npGPUCount = int(nodePool.Config.Accelerators[0].AcceleratorCount)
			npGPUType = nodePool.Config.Accelerators[0].AcceleratorType
		}
		reqGPUCount := scaleRequest.NodeType.Gpu
		if npGPUCount != reqGPUCount {
			klog.V(2).Infof("Node pool %s GPU count mismatch; existing %v, new %v", name, npGPUCount, reqGPUCount)
			equal = false
		}
		if !strings.EqualFold(npGPUType, scaleRequest.NodeType.GpuType) {
			klog.V(2).Infof("Node pool %s GPU type mismatch; existing %v, new %v", name, npGPUType, scaleRequest.NodeType.GpuType)
			equal = false
		}
		npTimeSlices := 1
		if len(nodePool.Config.Accelerators) > 0 && nodePool.Config.Accelerators[0].GpuSharingConfig != nil {
			npTimeSlices = int(nodePool.Config.Accelerators[0].GpuSharingConfig.MaxSharedClientsPerGpu)
		}
		if npTimeSlices != scaleRequest.GPUTimeSlices {
			klog.V(2).Infof("Node pool %s GPU slices mismatch; existing %v, new %v", name, npTimeSlices, scaleRequest.GPUTimeSlices)
			equal = false
		}
	} else if npHasGPU != reqHasGPU {
		klog.V(2).Infof("Node pool %s has GPU mismatch; existing %v, new %v", name, npHasGPU, reqHasGPU)
		equal = false
	}
	return equal
}

func removeKeyFromTaints(npTaints []*containerpb.NodeTaint, keyToFilter string) []*containerpb.NodeTaint {
	var npTaintsFiltered []*containerpb.NodeTaint
	for _, npTaint := range npTaints {
		if npTaint.Key != keyToFilter {
			npTaintsFiltered = append(npTaintsFiltered, npTaint)
		}
	}
	return npTaintsFiltered
}

// Some machine types have a fixed number of local disks. We need to handle these
// in a special way to ensure proper configuration matching.
func (c *CloudProviderGoogle) matchLocalDisk(
	nodePool *containerpb.NodePool,
	machineType string,
	scaleRequest *cloudprovider.ScaleRequest,
) bool {
	var (
		match           = true
		localOrig       = nodePool.Config.LocalNvmeSsdBlockConfig.GetLocalSsdCount()
		localTarget     = c.localNvmeSsdBlockConfig.GetLocalSsdCount()
		ephemeralOrig   = nodePool.Config.EphemeralStorageLocalSsdConfig.GetLocalSsdCount()
		ephemeralTarget = c.ephemeralStorageLocalSsdConfig.GetLocalSsdCount()
	)
	if scaleRequest.IsBinSelect {
		localTarget = c.getLocalNvmeSsdBlockConfig(scaleRequest).GetLocalSsdCount()
		ephemeralTarget = c.getEphemeralStorageLocalSsdConfig(scaleRequest).GetLocalSsdCount()
	}
	if localOrig != localTarget {
		klog.V(2).Infof(
			"Node pool %s LocalNvmeSsdBlockConfig mismatch; existing %d, new %d",
			nodePool.Name,
			localOrig,
			localTarget,
		)
		match = false
	}

	if fixedLocalSsdCount, found := fixedLocalSsdCount[machineType]; found {
		// We have a machine type with a fixed number of local ssd. Therefore if
		// localTarget == 0 and ephemeralTarget == 0 then ephemeralTarget must be
		// set to this fixed number of local disk which is the value the GCP will
		// assume when ephemeralTarget is set to 0.
		if localTarget == 0 {
			klog.V(2).Infof(
				"Using default EphemeralStorageLocalSsdConfig=%d",
				fixedLocalSsdCount,
			)
			ephemeralTarget = fixedLocalSsdCount
		}
	}
	if ephemeralOrig != ephemeralTarget {
		klog.V(2).Infof(
			"Node pool %s EphemeralStorageLocalSsdConfig mismatch; existing %d, new %d",
			nodePool.Name,
			ephemeralOrig,
			ephemeralTarget,
		)
		match = false
	}
	return match
}

// https://cloud.google.com/compute/docs/disks#disk-types
// Default disk type for c4a-/c4-/n4-/a3-/n4a-/n4d-/g4-/h4d- is hyperdisk-balanced
func isDefaultHyperdisk(machineType string) bool {
	return strings.HasPrefix(machineType, "c4a-") || strings.HasPrefix(machineType, "c4-") ||
		strings.HasPrefix(machineType, "n4-") || strings.HasPrefix(machineType, "a3-") ||
		strings.HasPrefix(machineType, "n4a-") || strings.HasPrefix(machineType, "n4d-") ||
		strings.HasPrefix(machineType, "g4-") || strings.HasPrefix(machineType, "h4d-")
}

func (c *CloudProviderGoogle) matchDisk(
	nodePool *containerpb.NodePool,
	machineType string,
	scaleRequest *cloudprovider.ScaleRequest,
) bool {
	var match = true
	var name = nodePool.Name
	var diskType = c.diskType
	if diskType == "" {
		// https://cloud.google.com/compute/docs/disks#disk-types
		// Default disk type is pd-balanced, except for some specific families
		if isDefaultHyperdisk(machineType) {
			diskType = "hyperdisk-balanced"
		} else {
			diskType = "pd-balanced"
		}
	}
	if diskType != nodePool.Config.DiskType {
		klog.V(2).Infof("Node pool %s disk type mismatch; existing %s, new %s",
			name, nodePool.Config.DiskType, diskType)
		match = false
	}

	var diskSizeGb = c.diskSizeGb
	if diskSizeGb == 0 {
		// From https://cloud.google.com/kubernetes-engine/docs/reference/rest/v1/NodeConfig#FIELDS.disk_size_gb
		diskSizeGb = 100
	}
	if nodePool.Config.DiskSizeGb != diskSizeGb {
		klog.V(2).Infof("Node pool %s disk size mismatch; existing %d, new %d",
			name, nodePool.Config.DiskSizeGb, diskSizeGb)
		match = false
	}
	localSsdCount := c.localSsdCount
	if scaleRequest.IsBinSelect {
		localSsdCount = c.getLocalSsdCount(scaleRequest)
	}
	if nodePool.Config.LocalSsdCount != localSsdCount {
		klog.V(2).Infof("Node pool %s LocalSsdCount mismatch; existing %d, new %d",
			name, nodePool.Config.LocalSsdCount, localSsdCount)
		match = false
	}

	if !c.matchLocalDisk(nodePool, machineType, scaleRequest) {
		match = false
	}

	return match
}

func machineTypeMatch(
	nodePool *containerpb.NodePool,
	scaleRequest *cloudprovider.ScaleRequest,
) bool {
	name := nodePool.Name
	if nodePool.Config == nil {
		klog.Warningf("Node pool %s node type mismatch; no existing node pool config", name)
		return false
	}

	match := true
	if scaleRequest.NodeType.Name != nodePool.Config.MachineType {
		klog.V(2).Infof("Node pool %s node type mismatch; existing %s, new %s",
			name, nodePool.Config.MachineType, scaleRequest.NodeType.Name)
		match = false
	}
	return match
}

func priceTypeMatch(
	nodePool *containerpb.NodePool,
	scaleRequest *cloudprovider.ScaleRequest,
) bool {
	name := nodePool.Name
	useSpot := scaleRequest.Pricing.Spot() && scaleRequest.NodeType.SpotSupported
	match := true
	if useSpot != nodePool.Config.Spot {
		klog.V(2).Infof("Node pool %s node type useSpot mismatch; existing %v, new %v",
			name, nodePool.Config.Spot, useSpot)
		match = false
	}
	return match
}

// Check if node pool configuration matches request, skipping machine type comparison
//
// nolint:cyclop
func (c *CloudProviderGoogle) matchNodePoolConfigSkipMachineType(
	nodePool *containerpb.NodePool,
	scaleRequest *cloudprovider.ScaleRequest,
	cluster *containerpb.Cluster,
) bool {
	name := nodePool.Name
	if nodePool.Config == nil {
		klog.Warningf("Node pool %s node type mismatch; no existing node pool config", name)
		return false
	}

	match := true
	if !c.matchGPUConfig(nodePool, scaleRequest) {
		klog.V(2).Infof("Node pool %s GPU configuration mismatch", name)
		match = false
	}
	if !cloudprovider.NodeLabelsMatch(
		scaleRequest.NodeLabels,
		nodePool.Config.Labels,
	) {
		klog.V(2).Infof("Node pool %s node labels mismatch", name)
		match = false
	}
	if c.nodeServiceAccount != "" && c.nodeServiceAccount != nodePool.Config.ServiceAccount {
		klog.V(2).Infof("Node pool %s service account mismatch; existing %s, new %s",
			name, nodePool.Config.ServiceAccount, c.nodeServiceAccount)
		match = false
	}
	if c.imageType != "" && c.imageType != nodePool.Config.ImageType {
		klog.V(2).Infof("Node pool %s image type mismatch; existing %s, new %s",
			name, nodePool.Config.ImageType, c.imageType)
		match = false
	}
	minCpuPlatform := c.getMinCpuPlatform(scaleRequest)
	if minCpuPlatform != nodePool.Config.MinCpuPlatform {
		klog.V(2).Infof("Node pool %s minCpuPlatform mismatch; existing %s, new %s",
			name, nodePool.Config.MinCpuPlatform, minCpuPlatform)
		match = false
	}

	var disk = c.matchDisk(nodePool, scaleRequest.NodeType.Name, scaleRequest)

	var version = c.version
	if version == "" {
		// https://cloud.google.com/kubernetes-engine/versioning#specifying_node_version
		// If the master cluster version gets updated new node pools will be created.
		version = cluster.GetCurrentMasterVersion()
	}
	if version != "" && version != nodePool.Version {
		klog.V(2).Infof("Node pool %s Kubernetes version mismatch; existing %s, new %s",
			name, nodePool.Version, version)
		match = false
	}

	existingMaxPodsPerNode := getExistingMaxPodsPerNode(nodePool)
	if getMaxPods(scaleRequest.MaxPods) != existingMaxPodsPerNode {
		klog.V(2).Infof("Node pool %s max pods per node mismatch; existing %v, new %v",
			name, existingMaxPodsPerNode, scaleRequest.MaxPods)
		match = false
	}
	npTaints := nodePool.Config.Taints
	if nodePoolHasGPU(nodePool) {
		// Avoid taint mismatch coming from GCP adding nvidia.com/gpu taint to GPU node
		npTaints = removeKeyFromTaints(npTaints, configuration.NvidiaGpuLabel)
	}
	if nodePoolHasARM(nodePool) {
		// Avoid taint mismatch coming from GCP adding "kubernetes.io/arch" taint to ARM node
		npTaints = removeKeyFromTaints(npTaints, "kubernetes.io/arch")
	}
	nodeTaints := taints(scaleRequest.NodeTaints)
	if (len(nodeTaints) != 0 || len(nodeTaints) != len(npTaints)) &&
		!reflect.DeepEqual(nodeTaints, npTaints) {
		klog.V(2).Infof("Node pool %s taints mismatch; existing %v, new %v",
			name, npTaints, nodeTaints)
		match = false
	}
	if (len(c.networkTags) != 0 || len(c.networkTags) != len(nodePool.Config.Tags)) &&
		!reflect.DeepEqual(c.networkTags, nodePool.Config.Tags) {
		klog.V(2).Infof("Node pool %s tags mismatch; existing %v, new %v",
			name, nodePool.Config.Tags, c.networkTags)
		match = false
	}
	// DeepEqual alone is ok since neither nil; both contain at least "disable-legacy-endpoints:true"
	if !reflect.DeepEqual(c.gceInstanceMetadata, nodePool.Config.Metadata) {
		klog.V(2).Infof("Node pool %s metadata mismatch; existing %v, new %v",
			name, nodePool.Config.Metadata, c.gceInstanceMetadata)
		match = false
	}

	oauthScopes := c.matchOauthScopes(
		name,
		nodePool.Config.OauthScopes,
		cluster,
		scaleRequest.NodeType.Gpu > 0,
	)
	nodeManagement := c.matchNodeManagement(name, nodePool.GetManagement())
	shieldedInstanceConfig := c.matchShieldedInstanceConfig(
		name, nodePool.Config.GetShieldedInstanceConfig())
	linuxNodeConfig := c.matchLinuxNodeConfig(
		name, nodePool.Config.GetLinuxNodeConfig())
	nodePoolLocations := c.matchNodePoolLocations(
		name, c.nodePoolLocations(scaleRequest), nodePool.Locations)

	existingResLabels := nodePool.Config.ResourceLabels
	delete(existingResLabels, "goog-gke-node-pool-provisioning-model")
	delete(existingResLabels, "goog-gke-accelerator-type")
	resourceLabels := maps.Equal(existingResLabels, c.resourceLabels)
	if !resourceLabels {
		klog.V(2).Infof("Node pool %s resource labels mismatch; existing %v, new %v",
			name, existingResLabels, c.resourceLabels)
	}

	priceType := priceTypeMatch(nodePool, scaleRequest)
	match = (match &&
		disk &&
		oauthScopes &&
		nodeManagement &&
		shieldedInstanceConfig &&
		linuxNodeConfig &&
		nodePoolLocations &&
		resourceLabels &&
		priceType)
	return match
}

func (c *CloudProviderGoogle) matchNodePoolConfig(
	nodePool *containerpb.NodePool,
	scaleRequest *cloudprovider.ScaleRequest,
	cluster *containerpb.Cluster,
) bool {
	matchSkipMachineType := c.matchNodePoolConfigSkipMachineType(nodePool, scaleRequest, cluster)
	matchMachineType := machineTypeMatch(nodePool, scaleRequest)
	return matchSkipMachineType && matchMachineType
}
