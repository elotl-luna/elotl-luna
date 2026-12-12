// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"encoding/hex"
	"fmt"
	"hash/fnv"
	"io"
	"maps"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"cloud.google.com/go/compute/apiv1/computepb"
	"cloud.google.com/go/container/apiv1/containerpb"
	"github.com/google/uuid"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apimachinery/pkg/util/rand"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/klog/v2"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/elotl-luna/elotl-luna/pkg/kubernetes"
)

const (
	nodePoolLabelKey = "cloud.google.com/gke-nodepool"
	zoneLabelKey     = "topology.kubernetes.io/zone"
)

type CloudProviderGoogle struct {
	client                         GCPClient
	projectId                      string
	location                       string
	clusterId                      string
	machineTypes                   map[string][]MachineType
	defaultZones                   []string
	reuseBinSelectNodes            bool
	binPackingKeepNodeType         bool
	imageType                      string
	diskType                       string
	diskSizeGb                     int32
	localSsdCount                  int32
	localNvmeSsdBlockConfig        *containerpb.LocalNvmeSsdBlockConfig
	ephemeralStorageLocalSsdConfig *containerpb.EphemeralStorageLocalSsdConfig
	minCpuPlatform                 string
	nodeServiceAccount             string
	networkTags                    []string
	gceInstanceMetadata            map[string]string
	binPackingZoneSpread           bool
	binPackingZoneAffinity         bool
	autoUpgrade                    bool
	autoRepair                     bool
	enableSecureBoot               bool
	enableIntegrityMonitoring      bool
	version                        string
	oauthScopes                    []string
	resourceLabels                 map[string]string
	linuxNodeConfig                *containerpb.LinuxNodeConfig
	lunaNodeBPGroupKey             string

	lunaPodManagedByKey string
	listerRegistry      *kubernetes.ListerRegistry
}

func isRegional(location string) bool {
	res, _ := regexp.MatchString("^[a-z]+-[a-z]+[0-9]$", location)
	return res
}

// Return a list of MachineType present in all the zones parameters based on the
// machineType map of zone to MachineType list.
func getMachineTypesInAllZonesInList(machineTypes map[string][]MachineType, zones []string) []MachineType {
	if len(zones) == 1 {
		return machineTypes[zones[0]]
	}

	machineTypesInAllZonesInList := make([]MachineType, 0)
	for _, machineTypeZone0 := range machineTypes[zones[0]] {
		foundInAllZones := true
		for _, zoneN := range zones[1:] {
			foundInZoneN := false
			for _, machineTypeZoneN := range machineTypes[zoneN] {
				if reflect.DeepEqual(machineTypeZone0, machineTypeZoneN) {
					foundInZoneN = true
					break
				}
			}
			if !foundInZoneN {
				klog.V(4).Infof("machine type %v found in zone %s but not in zone %s",
					machineTypeZone0, zones[0], zoneN)
				foundInAllZones = false
				break
			}
		}
		if foundInAllZones {
			machineTypesInAllZonesInList = append(machineTypesInAllZonesInList, machineTypeZone0)
		}
	}

	return machineTypesInAllZonesInList
}

func getGPUAccsForZoneWithPrices(ctx context.Context, client *gcpClient, zone, region string) ([]*GPUAccelerator, error) {
	gpuAccsForZone, err := client.GetGPUsInZone(ctx, zone)
	if err != nil {
		return nil, err
	}

	gpuData, err := LoadGCPGPUData(region)
	if err != nil {
		return nil, err
	}

	// Add pricing info to gpu accs for zone & exclude those w/o pricing info
	gpuAccsForZoneWithPrices := make([]*GPUAccelerator, 0)
	for _, acc := range gpuAccsForZone {
		found := false
		for _, gpuPricing := range gpuData {
			if acc.Name == gpuPricing.Name {
				acc.Pricing = gpuPricing
				found = true
				break
			}
		}
		if found {
			gpuAccsForZoneWithPrices = append(gpuAccsForZoneWithPrices, acc)
		} else {
			klog.Warningf("%s pricing not found for zone %s", acc.Name, zone)
		}
	}
	return gpuAccsForZoneWithPrices, nil
}

func getMachineTypesInZone(ctx context.Context, client *gcpClient, zone, region string, imageStreaming bool) (
	[]MachineType, error,
) {
	gpuAccsForZoneWithPrices, err := getGPUAccsForZoneWithPrices(ctx, client, zone, region)
	if err != nil {
		return nil, err
	}

	machineTypesForZone, err := LoadGCPMachineTypesData(zone, gpuAccsForZoneWithPrices, imageStreaming)
	if err != nil {
		return nil, err
	}

	n1MachineTypes := getMachineTypesForFamily("n1-", machineTypesForZone)
	n1WithGPUs := createN1MachineTypesWithGpu(n1MachineTypes, gpuAccsForZoneWithPrices, zone)
	machineTypesForZone = append(machineTypesForZone, n1WithGPUs...)
	return machineTypesForZone, nil
}

func minCpuPlatform(
	options *Options,
	binPackingNodeTypeRegexp string,
) string {
	var minCpuPlatform = options.MinCpuPlatform
	if minCpuPlatform != "" && binPackingNodeTypeRegexp == "" {
		klog.Warningf(
			"gcp.minCpuPlatform is set to %s, but binPackingNodeTypeRegexp is not set."+
				" IGNORING gcp.minCpuPlatform setting.",
			minCpuPlatform,
		)
		return ""
	}
	return minCpuPlatform
}

func New(
	ctx context.Context,
	location string,
	clusterId,
	nodeKey,
	nodeValue,
	lunaNodeSelectKey string,
	lunaNodeBPGroupKey string,
	reuseBinSelectNodes bool,
	binPackingKeepNodeType bool,
	options *Options,
	lunaPodManagedByKey string,
	listerRegistry *kubernetes.ListerRegistry,
	binPackingNodeTypeRegexp string,
) (*CloudProviderGoogle, error) {
	client, err := NewClient(
		ctx,
		location,
		clusterId,
		options.ProjectId,
		nodeKey,
		nodeValue,
		lunaNodeSelectKey,
		lunaNodeBPGroupKey)
	if err != nil {
		return nil, err
	}

	cluster, err := client.GetCluster(ctx)
	if err != nil {
		return nil, err
	}
	defaultZones := []string{location}
	machineTypes := make(map[string][]MachineType)

	imageStreaming := false
	if cluster.NodePoolDefaults != nil && cluster.NodePoolDefaults.NodeConfigDefaults != nil &&
		cluster.NodePoolDefaults.NodeConfigDefaults.GcfsConfig != nil {
		imageStreaming := cluster.NodePoolDefaults.NodeConfigDefaults.GcfsConfig.Enabled
		if imageStreaming {
			klog.V(3).Infof("Cluster has image streaming enabled")
		}
	}

	if isRegional(location) {
		zones := cluster.Locations
		if len(zones) == 0 {
			return nil, fmt.Errorf("no default zones in regional cluster %s", clusterId)
		}
		defaultZones = zones
		for _, zone := range zones {
			machineTypesForZone, err := getMachineTypesInZone(ctx, client, zone, location, imageStreaming)
			if err != nil {
				return nil, err
			}
			machineTypes[zone] = machineTypesForZone
		}
		machineTypes[location] = getMachineTypesInAllZonesInList(machineTypes, defaultZones)
	} else {
		region := location[:len(location)-2]
		var machineTypesForZone []MachineType
		machineTypesForZone, err = getMachineTypesInZone(ctx, client, location, region, imageStreaming)
		if err != nil {
			return nil, err
		}
		machineTypes[location] = machineTypesForZone
	}

	var localNvmeSsdBlockConfig *containerpb.LocalNvmeSsdBlockConfig
	if options.LocalNvmeSsdBlockConfig.LocalSsdCount != 0 {
		localNvmeSsdBlockConfig = &containerpb.LocalNvmeSsdBlockConfig{
			LocalSsdCount: options.LocalNvmeSsdBlockConfig.LocalSsdCount,
		}
	}
	var ephemeralStorageLocalSsdConfig *containerpb.EphemeralStorageLocalSsdConfig
	if options.EphemeralStorageLocalSsdConfig.LocalSsdCount != 0 {
		ephemeralStorageLocalSsdConfig = &containerpb.EphemeralStorageLocalSsdConfig{
			LocalSsdCount: options.EphemeralStorageLocalSsdConfig.LocalSsdCount,
		}
	}

	var linuxNodeConfig = options.LinuxNodeConfig.intoContainerpbLinuxNodeConfig()

	// GKE injects "disable-legacy-endpoints:true" and setting the key to false is not supported.
	// https://cloud.google.com/compute/docs/metadata/predefined-metadata-keys .  Add the key to
	// gceInstanceMetadata to allow direct compare w/nodePool.Config.Metadata in node pool match.
	var gceInstanceMetadata = options.GceInstanceMetadata
	if gceInstanceMetadata == nil {
		gceInstanceMetadata = make(map[string]string)
	}
	gceInstanceMetadata["disable-legacy-endpoints"] = "true"

	return &CloudProviderGoogle{
		client:                         client,
		projectId:                      client.projectId,
		location:                       location,
		clusterId:                      clusterId,
		machineTypes:                   machineTypes,
		defaultZones:                   defaultZones,
		reuseBinSelectNodes:            reuseBinSelectNodes,
		binPackingKeepNodeType:         binPackingKeepNodeType,
		imageType:                      options.ImageType,
		diskType:                       options.DiskType,
		diskSizeGb:                     options.DiskSizeGb,
		localSsdCount:                  options.LocalSsdCount,
		localNvmeSsdBlockConfig:        localNvmeSsdBlockConfig,
		ephemeralStorageLocalSsdConfig: ephemeralStorageLocalSsdConfig,
		minCpuPlatform:                 minCpuPlatform(options, binPackingNodeTypeRegexp),
		nodeServiceAccount:             options.NodeServiceAccount,
		networkTags:                    options.NetworkTags,
		gceInstanceMetadata:            gceInstanceMetadata,
		binPackingZoneSpread:           options.BinPackingZoneSpread,
		binPackingZoneAffinity:         options.BinPackingZoneAffinity,
		autoUpgrade:                    options.AutoUpgrade,
		autoRepair:                     options.AutoRepair,
		enableSecureBoot:               options.EnableSecureBoot,
		enableIntegrityMonitoring:      options.EnableIntegrityMonitoring,
		version:                        options.Version,
		oauthScopes:                    options.OauthScopes,
		resourceLabels:                 options.ResourceLabels,
		linuxNodeConfig:                linuxNodeConfig,
		lunaNodeBPGroupKey:             lunaNodeBPGroupKey,

		lunaPodManagedByKey: lunaPodManagedByKey,
		listerRegistry:      listerRegistry,
	}, nil
}

// Return all the matching node types in location.
// The returned slice is unsorted.
func (c *CloudProviderGoogle) nodeTypesForLocation(
	match func(*MachineType) bool,
	location string,
) []cloudprovider.NodeType {
	var nodeTypes []cloudprovider.NodeType

	// If type location is a region, machineTypes are those found in all of its
	// default zones.
	for _, machineType := range c.machineTypes[location] {
		if match(&machineType) {
			var nodeType = machineType.NodeType(c.location)
			nodeType.TypeLocation = location
			nodeTypes = append(nodeTypes, nodeType)
		}
	}
	return nodeTypes
}

// Note: nodeTypes gets modified by this function.
func sortByOnDemandPrice(
	nodeTypes []cloudprovider.NodeType,
) []cloudprovider.NodeType {
	sort.SliceStable(nodeTypes, func(i, j int) bool {
		return nodeTypes[i].OnDemandPrice < nodeTypes[j].OnDemandPrice
	})
	return nodeTypes
}

func (c *CloudProviderGoogle) findNodeTypes(match func(*MachineType) bool, location string) []cloudprovider.NodeType {
	return sortByOnDemandPrice(c.nodeTypesForLocation(match, location))
}

// Return node types accross all zones.
// In GKE some node types are only available on some zones This prioritize the
// zones in the order of `c.defaultZones`.
// This means that if "e2-standard-4" is available in zone1 and zone2, it will
// be created in zone1. If "c4a-standard-4" is only availabled in zone2, it
// will be created in zone2.
func (c *CloudProviderGoogle) findNodeTypesInAllZones(
	match func(*MachineType) bool,
) []cloudprovider.NodeType {
	var nodeTypes = make(map[string]cloudprovider.NodeType)

	for _, location := range c.defaultZones {
		for _, nodeType := range c.nodeTypesForLocation(match, location) {
			if _, ok := nodeTypes[nodeType.Name]; !ok {
				nodeTypes[nodeType.Name] = nodeType
			}
		}
	}

	return sortByOnDemandPrice(slices.Collect(maps.Values(nodeTypes)))
}

func (c *CloudProviderGoogle) FindNodeTypesWithSpec(ctx context.Context, spec *cloudprovider.NodeTypeSpec, spotRequired bool) []cloudprovider.NodeType {
	match := func(m *MachineType) bool {
		maxGPUs := 0 // 0 -> no maximum set
		return spec.Satisfies(int64(m.CPU)*1000, m.MemGB, int64(m.GPU), maxGPUs, spec.NumPods)
	}

	// If zone spread is enabled, we must return node types that are available in
	// all zones.
	if isRegional(c.location) && !c.binPackingZoneSpread && !c.binPackingZoneAffinity {
		return c.findNodeTypesInAllZones(match)
	} else {
		return c.findNodeTypes(match, c.location)
	}
}

func (c *CloudProviderGoogle) FindNodeTypesWithCapacity(ctx context.Context, req *cloudprovider.NodeTypeRequirements) []cloudprovider.NodeType {
	match := func(m *MachineType) bool {
		machineFamily, _ := machineTypeFamily(m.Name)
		var gpuSKU string
		if m.GPUType != "" {
			gpuSKU = acceleratorNameToSKU(m.GPUType)
		}
		return req.Satisfies(
			int64(m.AvailableMilliCpu),
			m.AvailableMemoryGB,
			int64(m.GPU),
			req.NumPods,
			m.Name,
			machineFamily,
			gpuSKU,
			m.NodeType(c.location).SpotSupported,
		)
	}

	if isRegional(c.location) && req.PodConfiguration != nil {
		switch {
		case len(req.PodConfiguration.ZoneAffinity) > 0:
			return c.findNodeTypes(match, req.PodConfiguration.ZoneAffinity[0])
		case !req.PodConfiguration.ZoneSpread:
			return c.findNodeTypesInAllZones(match)
		}
	}
	return c.findNodeTypes(match, c.location)
}

func taints(taints []v1.Taint) []*containerpb.NodeTaint {
	results := make([]*containerpb.NodeTaint, 0, len(taints))
	for _, taint := range taints {
		var effect containerpb.NodeTaint_Effect
		switch taint.Effect {
		case v1.TaintEffectNoExecute:
			effect = containerpb.NodeTaint_NO_EXECUTE
		case v1.TaintEffectNoSchedule:
			effect = containerpb.NodeTaint_NO_SCHEDULE
		case v1.TaintEffectPreferNoSchedule:
			effect = containerpb.NodeTaint_PREFER_NO_SCHEDULE
		}
		results = append(results, &containerpb.NodeTaint{
			Key:    taint.Key,
			Value:  taint.Value,
			Effect: effect,
		})
	}
	return results
}

func (c *CloudProviderGoogle) isNodePoolMatch(
	np *containerpb.NodePool,
	nodeDestinationId string,
	scaleRequest *cloudprovider.ScaleRequest,
	cluster *containerpb.Cluster,
) bool {
	selectorVal := c.client.GetNodePoolSelectKeyVal(np)
	return selectorVal == nodeDestinationId && c.matchNodePoolConfig(np, scaleRequest, cluster)
}

func (c *CloudProviderGoogle) getReusableNodePool(
	ctx context.Context,
	nodeDestinationId string,
	scaleRequest *cloudprovider.ScaleRequest,
) *containerpb.NodePool {
	nodePools, err := c.client.ListNodePools(ctx)
	if err != nil {
		klog.Errorf("Unable to list node pools: %s", err)
		return nil
	}
	cluster, err := c.client.GetCluster(ctx)
	if err != nil {
		klog.Errorf("Unable to get cluster: %s", err)
		return nil
	}
	for _, np := range nodePools {
		if c.isNodePoolMatch(np, nodeDestinationId, scaleRequest, cluster) &&
			c.client.IsManagedBySelf(np) {
			return np
		}
	}
	return nil
}

func (c *CloudProviderGoogle) nodePoolLocations(
	scaleRequest *cloudprovider.ScaleRequest,
) []string {
	nodePoolLocation := c.location
	nodePoolLocations := []string{nodePoolLocation}
	if isRegional(nodePoolLocation) {
		nodePoolLocation = scaleRequest.NodeType.TypeLocation
		nodePoolLocations = []string{nodePoolLocation}
		if isRegional(nodePoolLocation) {
			// if scaleRequest.NodeType.TypeLocation is also regional, then use regional node pool
			nodePoolLocations = c.defaultZones
		}
	}
	return nodePoolLocations
}

// If an existing node pool can be reused, return existing node pool name and operationId of the scaling request.
// Else return empty name and nil operationId.
func (c *CloudProviderGoogle) tryReuseNodePool(
	ctx context.Context,
	scaleRequest *cloudprovider.ScaleRequest,
) (string, *string) {
	// nodeDestinationId is passed in scaleRequest for bin selection node pool creation; it is a
	// hash that includes all node type selection factors, including pod spec & elotl annotations.
	nodeDestinationId := scaleRequest.NodeDestinationId
	if c.reuseBinSelectNodes && len(nodeDestinationId) > 0 {
		reusableNodePool := c.getReusableNodePool(ctx, nodeDestinationId, scaleRequest)
		if reusableNodePool != nil {
			// Below code only tries NP reuse if managed instance group is stable (not being updated).
			// This improves placement time, but consumes more NPs & isn't needed for correctness.
			// The code could instead try NP reuse even if NP managed instance group is busy, which
			// may fail, but Luna pending pod placement retry succeeds once the NP isn't busy.
			reusableNodePoolName := reusableNodePool.Name
			reusableLocations := chooseNodePoolScaleUpLocations(reusableNodePool, scaleRequest)
			operationId, err := c.increaseNodePoolSize(
				ctx, scaleRequest, reusableNodePool, reusableNodePoolName, reusableLocations, true,
			)
			if err == nil {
				return reusableNodePoolName, operationId
			}
		}
	}
	return "", nil
}

const gpuOauthScope = "https://www.googleapis.com/auth/devstorage.read_only"

// If needed add OauthScope required to run GPU workload. See:
// https://cloud.google.com/kubernetes-engine/docs/how-to/access-scopes#standard-scopes
func (c *CloudProviderGoogle) makeOauthScope(
	scaleRequest *cloudprovider.ScaleRequest,
	nodePoolName string,
) []string {
	var scopes = slices.Clone(c.oauthScopes)
	if scaleRequest.NodeType.Gpu < 1 {
		return scopes
	}
	if len(scopes) == 0 && c.nodeServiceAccount == "" {
		return scopes
	}
	if !slices.Contains(scopes, gpuOauthScope) {
		klog.V(3).Infof(
			"Adding Oauth scope %s to node pool %s to support Nivida GPU",
			gpuOauthScope,
			nodePoolName,
		)
		// this is needed for nvidia drivers daemonset to run
		scopes = append(scopes, gpuOauthScope)
	}
	return scopes
}

func (c *CloudProviderGoogle) createNewNodePool(
	ctx context.Context, scaleRequest *cloudprovider.ScaleRequest, nodePoolName string,
) (*string, error) {
	if reusableNodePoolName, operationId := c.tryReuseNodePool(ctx, scaleRequest); operationId != nil {
		scaleRequest.NodeType.PoolName = reusableNodePoolName // // passed on scaling error call to ScaleDownNodePool
		return operationId, nil
	}

	var (
		shieldedInstanceConfig = &containerpb.ShieldedInstanceConfig{
			EnableSecureBoot:          c.enableSecureBoot,
			EnableIntegrityMonitoring: c.enableIntegrityMonitoring,
		}
		oauthScopes    = c.makeOauthScope(scaleRequest, nodePoolName)
		useSpot        = (scaleRequest.Pricing.Spot() && scaleRequest.NodeType.SpotSupported)
		minCpuPlatform = c.getMinCpuPlatform(scaleRequest)
	)

	// Set defaults and if bin-select, check if there is a pod setting that should override.
	localSsdCount := c.localSsdCount
	localNvmeSsdBlockConfig := c.localNvmeSsdBlockConfig
	ephemeralStorageLocalSsdConfig := c.ephemeralStorageLocalSsdConfig
	if scaleRequest.IsBinSelect {
		localSsdCount = c.getLocalSsdCount(scaleRequest)
		localNvmeSsdBlockConfig = c.getLocalNvmeSsdBlockConfig(scaleRequest)
		ephemeralStorageLocalSsdConfig = c.getEphemeralStorageLocalSsdConfig(scaleRequest)
	}

	nodeConfig := &containerpb.NodeConfig{
		MachineType:                    scaleRequest.NodeType.Name,
		ImageType:                      c.imageType,
		DiskType:                       c.diskType,
		DiskSizeGb:                     c.diskSizeGb,
		LocalSsdCount:                  localSsdCount,
		LocalNvmeSsdBlockConfig:        localNvmeSsdBlockConfig,
		EphemeralStorageLocalSsdConfig: ephemeralStorageLocalSsdConfig,
		ServiceAccount:                 c.nodeServiceAccount,
		Labels:                         scaleRequest.NodeLabels,
		Tags:                           c.networkTags,
		Metadata:                       c.gceInstanceMetadata,
		MinCpuPlatform:                 minCpuPlatform,
		Taints:                         taints(scaleRequest.NodeTaints),
		ShieldedInstanceConfig:         shieldedInstanceConfig,
		LinuxNodeConfig:                c.linuxNodeConfig,
		OauthScopes:                    oauthScopes,
		ResourceLabels:                 c.resourceLabels,
		Spot:                           useSpot,
	}

	if scaleRequest.NodeType.Gpu > 0 {
		if !IsGPUAcceleratedInstanceType(scaleRequest.NodeType.Name) {
			nodeConfig.Accelerators = []*containerpb.AcceleratorConfig{
				{
					AcceleratorCount: int64(scaleRequest.NodeType.Gpu),
					AcceleratorType:  strings.ToLower(scaleRequest.NodeType.GpuType),
				},
			}
		}
		if scaleRequest.GPUTimeSlices > 1 {
			gpuSharingStrategy := containerpb.GPUSharingConfig_TIME_SHARING
			gpuSharingConfig := containerpb.GPUSharingConfig{
				GpuSharingStrategy:     &gpuSharingStrategy,
				MaxSharedClientsPerGpu: int64(scaleRequest.GPUTimeSlices),
			}
			if len(nodeConfig.Accelerators) > 0 {
				nodeConfig.Accelerators[0].GpuSharingConfig = &gpuSharingConfig
			} else {
				// TODO: rename NVIDIA-L4-GPU -> NVIDIA-L4
				accType := strings.TrimSuffix(scaleRequest.NodeType.GpuType, "-GPU")
				nodeConfig.Accelerators = []*containerpb.AcceleratorConfig{
					{
						AcceleratorCount: int64(scaleRequest.NodeType.Gpu),
						AcceleratorType:  strings.ToLower(accType), // required
						GpuSharingConfig: &gpuSharingConfig,
					},
				}
			}
		}
	}

	nodePoolLocations := c.nodePoolLocations(scaleRequest)
	klog.Infof("Creating a new nodePool %s in locations %v", nodePoolName, nodePoolLocations)

	initialNodeCount := int32(scaleRequest.NumNodes)
	if len(nodePoolLocations) > 1 && len(scaleRequest.ZoneAffinity) == 0 {
		// For a scaleRequest without zone affinity, the nodes from all zones can be used to satisfy NumNodes
		initialNodeCount /= int32(len(nodePoolLocations))
		if scaleRequest.NumNodes%len(nodePoolLocations) > 0 {
			initialNodeCount += 1
		}
		klog.V(3).Infof("Setting initial node count for creating multi-zone node pool %s to %d for scaleRequest %d",
			nodePoolName, initialNodeCount, scaleRequest.NumNodes)
	}

	maxPodsConstraint := &containerpb.MaxPodsConstraint{
		MaxPodsPerNode: getMaxPods(scaleRequest.MaxPods),
	}
	management := &containerpb.NodeManagement{
		AutoUpgrade: c.autoUpgrade,
		AutoRepair:  c.autoRepair,
	}

	operation, err := c.client.CreateNodePool(
		ctx,
		&containerpb.CreateNodePoolRequest{
			NodePool: &containerpb.NodePool{
				Name:              nodePoolName,
				Config:            nodeConfig,
				InitialNodeCount:  initialNodeCount,
				Locations:         nodePoolLocations,
				MaxPodsConstraint: maxPodsConstraint,
				Management:        management,
				Version:           c.version,
			},
			Parent: c.getClusterGCPPath(),
		},
	)
	if err != nil {
		klog.Warningf("Failed to create nodepool %s: %s", nodePoolName, err)
		gcpError := getErrorFromMessage(err.Error())
		if len(gcpError) > 0 {
			nodePoolLocation := ""
			if operation != nil {
				nodePoolLocation = getContainerOperationStatusLocation(operation)
			}
			return packError(
				nodePoolLocation,
				gcpError,
			), nil
		}
		return nil, err
	}
	gcpError, gcpErrorLocation := c.checkNewNodePoolMIGError(ctx, nodePoolName, nodePoolLocations)
	if len(gcpError) > 0 {
		klog.Warningf("Got MIG error %s when creating nodepool %s", gcpError, nodePoolName)
		return packError(
			gcpErrorLocation,
			gcpError,
		), nil
	}

	operationId := combineOperationDataIntoAString(c.location, operation.Name, Container)
	return &operationId, nil
}

// Polls fetch, which returns a candidate value and whether it's ready to use, until it reports ready or
// timeout elapses. A non-nil error from fetch just means the value isn't ready yet, not that polling should
// stop early; only a poll-level timeout is surfaced as the returned error.
func pollForResult[T any](
	ctx context.Context, timeout, interval time.Duration, fetch func(ctx context.Context) (T, bool, error),
) (T, error) {
	var result T

	pollCtx := context.WithoutCancel(ctx) // drop parent's deadline to avoid hitting it, keep its values
	err := wait.PollUntilContextTimeout(pollCtx, interval, timeout, true, func(ctx context.Context) (bool, error) {
		val, ready, ferr := fetch(ctx)
		if ferr == nil && ready {
			result = val
			return true, nil
		}
		return false, nil // ignore non-nil ferr, as mentioned in header comment above
	})
	return result, err
}

// Called just after GCP CreateNodePool operation launched.  Waits up to timeout secs for node pool object with instance group
// urls to be available, which occurs well before the operation is complete.
// While the wait increases the latency of the Luna manager call to GCP to create a new node pool, this increased latency
// should not matter, since GCP only allows one op per GKE cluster, so Luna cannot start any other ops during this latency.
func (c *CloudProviderGoogle) waitForNodePool(
	ctx context.Context, nodePoolName string, timeout, interval time.Duration,
) (*containerpb.NodePool, error) {
	return pollForResult(ctx, timeout, interval, func(ctx context.Context) (*containerpb.NodePool, bool, error) {
		np, err := c.client.GetNodePool(ctx, nodePoolName)
		return np, err == nil && len(np.GetInstanceGroupUrls()) > 0, err
	})
}

// Called just after GCP CreateNodePool operation launched.  Waits up to timeout secs for any errors associated w/node pool's
// instance group to be available, which occurs well before the NP create operation is complete.
// While the wait increases the latency of the Luna manager call to GCP to create a new node pool, this increased latency
// should not matter, since GCP only allows one op per GKE cluster, so Luna cannot start any other ops during this latency.
func (c *CloudProviderGoogle) waitForInstanceGroupErrors(
	ctx context.Context, instanceGroupName, zone string, timeout, interval time.Duration,
) ([]string, error) {
	return pollForResult(ctx, timeout, interval, func(ctx context.Context) ([]string, bool, error) {
		gErrors, err := c.client.GetInstanceGroupErrors(ctx, instanceGroupName, zone)
		return gErrors, err == nil && len(gErrors) > 0, err
	})
}

// Called just after GCP CreateNodePool operation launched to check for failures such as GCE_STOCKOUT, which are quickly
// reported at the Managed Instance Group level, but only reported after 35m (untunable) by CreateNodePool operation.
func (c *CloudProviderGoogle) checkNewNodePoolMIGError(
	ctx context.Context, nodePoolName string, nodePoolLocations []string,
) (ErrorType, string) {
	const (
		timeoutNP    = 40 * time.Second
		timeoutIGErr = 20 * time.Second
		interval     = 1 * time.Second
	)
	nodePool, err := c.waitForNodePool(ctx, nodePoolName, timeoutNP, interval)
	if err != nil {
		klog.V(4).Infof("Timed out err %s waiting for new node pool %s; skipping check for MIG errors",
			err, nodePoolName)
		return "", ""
	}

	for _, nodePoolLocation := range nodePoolLocations {
		instanceGroupName, zone, err := GetInstanceGroupName(nodePool, nodePoolName, nodePoolLocation)
		if err != nil {
			klog.V(4).Infof("Err %s getting np %s inst group in location %s; skipping check for MIG errors",
				err, nodePoolName, nodePoolLocation)
			continue
		}
		if instanceGroupName != nil && zone != nil {
			groupErrors, err := c.waitForInstanceGroupErrors(ctx, *instanceGroupName, *zone, timeoutIGErr, interval)
			if err != nil {
				klog.V(4).Infof("Timed out err %s getting inst group errors for inst group %s in zone %s; skipping check for MIG errors",
					err, *instanceGroupName, *zone)
				continue
			}
			klog.V(4).Infof("Get instance group errors: %v", groupErrors)
			for _, groupError := range groupErrors {
				gcpError := getErrorFromMessage(groupError)
				if len(gcpError) > 0 {
					return gcpError, *zone
				}
			}
		}
	}
	return "", ""
}

func (c *CloudProviderGoogle) increaseNodePoolSize(
	ctx context.Context, scaleRequest *cloudprovider.ScaleRequest, nodePool *containerpb.NodePool,
	nodePoolName string, nodePoolLocations []string, requireStable bool,
) (*string, error) {

	operationIds := make([]string, 0)
	for _, nodePoolLocation := range nodePoolLocations {
		operationId, err := c.increaseNodePoolSizeLocation(
			ctx, scaleRequest, nodePool, nodePoolName, nodePoolLocation, requireStable)
		if err != nil {
			return nil, err
		}
		operationIds = append(operationIds, *operationId)
	}
	combinedOperationId := strings.Join(operationIds, ",")
	return &combinedOperationId, nil
}

func (c *CloudProviderGoogle) increaseNodePoolSizeLocationOperation(
	ctx context.Context, nodePool *containerpb.NodePool, nodePoolName, nodePoolLocation string, newSize int32,
) (*computepb.Operation, error) {
	instanceGroupName, zone, err := GetInstanceGroupName(nodePool, nodePoolName, nodePoolLocation)
	if err != nil {
		return nil, err
	}

	requestID := uuid.New().String()
	scaleReq := &computepb.ResizeInstanceGroupManagerRequest{
		InstanceGroupManager: *instanceGroupName,
		Project:              c.projectId,
		RequestId:            &requestID,
		Size:                 newSize,
		Zone:                 *zone,
	}
	return c.client.ResizeInstanceGroup(ctx, scaleReq)
}

func (c *CloudProviderGoogle) increaseNodePoolSizeLocation(
	ctx context.Context, scaleRequest *cloudprovider.ScaleRequest, nodePool *containerpb.NodePool,
	nodePoolName, nodePoolLocation string, requireStable bool,
) (*string, error) {
	currentSize, stable, err := c.getNodePoolCurrentSize(ctx, nodePool, nodePoolLocation)
	if err != nil {
		return nil, err
	}
	if requireStable && !stable {
		return nil, fmt.Errorf("node pool %s location %s not stable", nodePoolName, nodePoolLocation)
	}
	newSize := int32(scaleRequest.NumNodes) + currentSize

	operation, err := c.increaseNodePoolSizeLocationOperation(ctx, nodePool, nodePoolName, nodePoolLocation, newSize)
	if err != nil {
		return nil, err
	}

	// Unfortunately, scaleRequestId does not make much sense in GCP context;
	// nodeLabels can be set only once, on nodepool creation. So we need to modify scaleRequest here,
	// because setting scaleRequest.InternalId won't be added to the node once we resize existing nodepool.
	// It such case, we should reuse value from node.elotl.co/scale-request-id label on existing nodes,
	// as the other ones will share it.
	if val, ok := nodePool.Config.GetLabels()[cloudprovider.ScaleRequestNodeLabelKey]; ok {
		scaleRequest.InternalId = val
		klog.V(3).Infof("Setting scaleRequest.InternalId to %s from existing nodepool %s", val, nodePoolName)
	}

	klog.V(1).Infof("Scaling nodepool %s in location %s from %d to %d",
		nodePoolName, nodePoolLocation, currentSize, newSize)
	operationId := combineOperationDataIntoAString(nodePoolLocation, *operation.Name, Compute)
	return &operationId, nil
}

func chooseNodePoolScaleUpLocations(nodePool *containerpb.NodePool, scaleRequest *cloudprovider.ScaleRequest) []string {
	nodePoolLocations := []string{nodePool.Locations[0]}
	if len(nodePool.Locations) > 1 {
		// This code assumes that zone spread needs to make all of the zones in node pool available
		// for potential placement and that zone affinity is used for single-zone targeting, and
		// not combined with spread to subset the node pool zones for spread.
		if len(scaleRequest.ZoneAffinity) > 0 {
			// Choose one affine zone to scale up, to allow placement with resource efficiency.
			nodePoolLocations = []string{scaleRequest.ZoneAffinity[0]}
		}
		if scaleRequest.ZoneSpread {
			nodePoolLocations = nodePool.Locations
		}
	}
	return nodePoolLocations
}

// Create a node pool name from n that adheres to GCP node pool naming rules; names are comprised of only
// alphanumerics and '-' and are a max of 40 characters.  This code limits the length to 37 characters to
// allow room for suffix "-v#" for bin-pack node pool versioning.
func makeNodePoolName(n string) string {
	if len(n) > 37 {
		hasher := fnv.New32()
		_, _ = io.WriteString(hasher, n)
		// This is 8 bytes long
		var h = hex.EncodeToString(hasher.Sum([]byte{}))
		return n[:28] + "-" + h
	} else {
		return n
	}
}

// Return the node pool (if any) currently associated w/the specified nodePoolName and scaleRequest.
// For a bin-select node pool, this is the node pool fetched directly via its name if it exists.
// For a bin-pack node pool, which can have multiple active instances if the np config has changed &
// has pods in older instances, the node pool labeled with the NodePoolSelectKey is considered if any.
// If its config matches the latest desired configuration, that np is returned.  If its config does
// not, the NodePoolSelectKey is removed from that np and a new np name to be created is returned.
//
//nolint:cyclop
func (c *CloudProviderGoogle) getNodePoolCurrent(
	ctx context.Context, scaleRequest *cloudprovider.ScaleRequest, fullNodePoolName string,
) (string, *containerpb.NodePool, error) {
	nodePoolName := makeNodePoolName(fullNodePoolName)

	var nodePool *containerpb.NodePool
	var err error
	if scaleRequest.IsBinSelect {
		nodePool, err = c.client.GetNodePool(ctx, nodePoolName)
		if err != nil {
			if c.isErrNodePoolNotFound(err) {
				err = nil // ignore error if node pool doesn't exist (must be created)
			}
			nodePool = nil
		} else if nodePool != nil && (!machineTypeMatch(nodePool, scaleRequest) || !priceTypeMatch(nodePool, scaleRequest)) {
			klog.V(3).Infof("existing node pool %s machine type or price type mismatch; creating new node pool",
				nodePoolName)
			nodePool = nil
			nodePoolName = makeNodePoolName(fullNodePoolName + rand.String(4))
		}
		klog.V(3).Infof("getNodePoolCurrent: bin select node pool request %s mapped to %s",
			fullNodePoolName, nodePoolName)
		return nodePoolName, nodePool, err
	}

	// bin-pack
	klog.V(3).Infof("getNodePoolCurrent: bin pack node pool request %s", fullNodePoolName)
	nodePools, err := c.client.ListNodePools(ctx)
	if err != nil {
		return nodePoolName, nodePool, err
	}
	bpNodePoolGroupVal := scaleRequest.NodeLabels[c.lunaNodeBPGroupKey]
	bpNodePoolNames := make([]string, 0)
	for _, np := range nodePools {
		if c.client.GetNodePoolMgmtKeyVal(np) == fullNodePoolName {
			bpNodePoolNames = append(bpNodePoolNames, np.Name)
			if c.client.GetNodePoolBPGroupKeyVal(np) == bpNodePoolGroupVal &&
				c.client.GetNodePoolSelectKeyVal(np) != "" {
				nodePool = np
			}
		}
	}
	if nodePool != nil {
		cluster, err := c.client.GetCluster(ctx)
		if err != nil {
			return nodePoolName, nil, err
		}
		npMatchSkipNodeType := c.matchNodePoolConfigSkipMachineType(nodePool, scaleRequest, cluster)
		matchNodeType := machineTypeMatch(nodePool, scaleRequest)
		if npMatchSkipNodeType && !matchNodeType && c.binPackingKeepNodeType {
			existingNodeType, ok := scaleRequest.CandidateShapes[nodePool.Config.MachineType]
			if ok {
				klog.V(2).Infof("using existing bp node pool %s shape %s rather than new shape %s",
					nodePool.Name, nodePool.Config.MachineType, scaleRequest.NodeType.Name)
				matchNodeType = true
				scaleRequest.NodeType = existingNodeType
			}
		}
		if npMatchSkipNodeType && matchNodeType {
			klog.V(3).Infof("existing bp node pool %s config matches new config", nodePool.Name)
			nodePoolName = nodePool.Name
			return nodePoolName, nodePool, err
		}
		klog.Warningf("existing bp node pool %s config doesn't match new config; deselecting",
			nodePool.Name)
		err = c.client.DeleteNodePoolSelectKey(ctx, nodePool)
		nodePool = nil
		if err == nil {
			nodePoolName, err = cloudprovider.MakeNewBpNodePoolName(nodePoolName, "%s-v%s", bpNodePoolNames)
		}
		return nodePoolName, nodePool, err
	}

	if len(bpNodePoolNames) > 0 {
		nodePoolName, err = cloudprovider.MakeNewBpNodePoolName(nodePoolName, "%s-v%s", bpNodePoolNames)
	}
	// else no bin packing node pool currently exists; will be created with default name

	return nodePoolName, nodePool, err
}

func (c *CloudProviderGoogle) ScaleUpNodePool(
	ctx context.Context, scaleRequest *cloudprovider.ScaleRequest, nodePoolName string,
) (*string, error) {
	nodePoolName, nodePool, err := c.getNodePoolCurrent(ctx, scaleRequest, nodePoolName)
	scaleRequest.NodeType.PoolName = nodePoolName // // passed on scaling error call to ScaleDownNodePool

	if err != nil {
		return nil, err
	}

	// if nodePool doesn't exist, create it
	if nodePool == nil {
		return c.createNewNodePool(ctx, scaleRequest, nodePoolName)
	}

	nodePoolLocations := chooseNodePoolScaleUpLocations(nodePool, scaleRequest)
	return c.increaseNodePoolSize(ctx, scaleRequest, nodePool, nodePoolName, nodePoolLocations, false)
}

func (c *CloudProviderGoogle) scaleDownNodePoolLocation(
	ctx context.Context,
	nodePool *containerpb.NodePool,
	nodePoolName, nodePoolLocation string,
	numNodesToRemove int,
) error {
	currentSize, _, err := c.getNodePoolCurrentSize(ctx, nodePool, nodePoolLocation)
	if err != nil {
		return err
	}

	targetSize := currentSize - int32(numNodesToRemove)
	if targetSize < 0 {
		return fmt.Errorf("can't remove %d nodes, only %d nodes available", numNodesToRemove, currentSize)
	}

	klog.V(1).Infof("Scaling down existing nodepool %s in location %s from %d to %d", nodePoolName, nodePoolLocation, currentSize, targetSize)
	instanceGroupName, zone, err := GetInstanceGroupName(nodePool, nodePoolName, nodePoolLocation)
	if err != nil {
		return err
	}

	requestID := uuid.New().String()
	scaleReq := &computepb.ResizeInstanceGroupManagerRequest{
		InstanceGroupManager: *instanceGroupName,
		Project:              c.projectId,
		RequestId:            &requestID,
		Size:                 targetSize,
		Zone:                 *zone,
	}
	_, err = c.client.ResizeInstanceGroup(ctx, scaleReq)
	return err
}

// Called when scale up fails, to allow cloudprovider-specific code to reset the node pool node count
// back down to match the actual node count.
func (c *CloudProviderGoogle) ScaleDownNodePool(
	ctx context.Context,
	nodePoolName string,
	scaleUpError *cloudprovider.ScaleUpError,
) error {
	nodePool, err := c.client.GetNodePool(ctx, nodePoolName)
	if err != nil {
		if c.isErrNodePoolNotFound(err) {
			klog.Infof("Nodepool %s not found: %s", nodePoolName, err)
			return nil
		} else {
			return err
		}
	}

	nodePoolLocationErr := scaleUpError.Subnet
	if len(nodePoolLocationErr) == 0 {
		npLocations := nodePool.Locations
		if len(npLocations) == 1 && !isRegional(npLocations[0]) {
			// For zonal np, there is no ambiguity about the zone in which the error occurred.
			nodePoolLocationErr = npLocations[0]
		} else {
			klog.Infof("Nodepool %s location of ScaleUpError %v unset; skipping scaledown", nodePoolName, scaleUpError)
			return nil
		}
	}

	if !isRegional(nodePoolLocationErr) {
		return c.scaleDownNodePoolLocation(ctx, nodePool, nodePoolName, nodePoolLocationErr, scaleUpError.NumFailedNodes)
	}

	// GKE only has 1 subnet per cluster, so NodeCreationErrorInsufficientFreeAddresses sets the scaleUpError.Subnet location
	// to the region for regional clusters; the zone failure location is not tracked and zone scale down is skipped.
	if scaleUpError.Code == cloudprovider.NodeCreationErrorInsufficientFreeAddresses {
		klog.Infof("Zone scale down of nodepool %s in location %s skipped for insufficient free addresses",
			nodePoolName, nodePoolLocationErr)
		return nil
	}

	for _, nodePoolLocation := range nodePool.Locations {
		err = c.scaleDownNodePoolLocation(ctx, nodePool, nodePoolName, nodePoolLocation, scaleUpError.NumFailedNodes)
		if err != nil {
			klog.Warningf("Zone scale down of nodepool %s in location %s got error: %s",
				nodePoolName, nodePoolLocation, err)
		}
	}
	return nil
}

func getContainerOperationStatusLocation(op *containerpb.Operation) string {
	if op == nil {
		klog.Errorf("Unable to get container operation status from nil operation")
		return ""
	}
	// Zone is supposed to be deprecated, but from my tests location isn't populated
	var location = op.GetLocation()
	if location == "" {
		// SA1019: deprecated but no alternative available yet
		location = op.GetZone() //nolint:staticcheck
	}
	return location
}

func (c *CloudProviderGoogle) handleContainerStatus(
	ctx context.Context,
	requestId *string,
) (cloudprovider.RequestStatus, *cloudprovider.ScaleUpError, error) {
	op, err := c.client.GetContainerOperation(ctx, *requestId)
	if err != nil {
		klog.Errorf("Unable to get container operation: %s", err)
		return cloudprovider.RequestStatusUnknown, nil, err
	}
	containerStatus, errMessage := c.getContainerOperationStatus(op)
	if errMessage == nil {
		return containerStatus, nil, nil
	}
	var scaleUpError = scaleUpErrorFromMessage(
		*errMessage,
		getContainerOperationStatusLocation(op),
		c.location,
	)
	if scaleUpError == nil {
		klog.Errorf(
			"getContainerOperationStatus returned unrecognized error: %s",
			*errMessage,
		)
		return containerStatus, nil, nil
	}
	return cloudprovider.RequestStatusFailed, scaleUpError, nil
}

func (c *CloudProviderGoogle) handleComputeStatus(
	ctx context.Context,
	requestId *string,
) (cloudprovider.RequestStatus, *cloudprovider.ScaleUpError, error) {
	ops, err := c.client.GetComputeOperations(ctx, *requestId)
	if err != nil {
		return cloudprovider.RequestStatusUnknown, nil, err
	}
	for opIndex := 0; opIndex < len(ops); opIndex += 1 {
		var op = ops[opIndex]
		status, errMessage := c.getComputeOperationStatus(ctx, op)
		if status != cloudprovider.RequestStatusSucceeded {
			if errMessage == nil {
				return status, nil, nil
			}
			var location = op.GetZone()
			if location == "" {
				location = op.GetRegion()
			}
			var scaleUpError = scaleUpErrorFromMessage(*errMessage, location, c.location)
			if scaleUpError == nil {
				klog.Errorf(
					"getComputeOperationStatus returned unrecognized error: %s",
					*errMessage,
				)
				return status, nil, nil
			} else {
				return cloudprovider.RequestStatusFailed, scaleUpError, nil
			}
		}
	}
	return cloudprovider.RequestStatusSucceeded, nil, nil
}

func (c *CloudProviderGoogle) GetScaleUpRequestStatus(
	ctx context.Context,
	requestId *string,
) (cloudprovider.RequestStatus, *cloudprovider.ScaleUpError, error) {
	// Note: not making these ScaleUpError variables global, since caller may
	// update spot field for a particular request status.
	if errorType, location, ok := unpackError(requestId); ok {
		var err *cloudprovider.ScaleUpError
		switch errorType {
		case ErrorInsufficientQuota:
			err = quotaError(location)
		case ErrorInstanceTypeOutOfStock:
			err = capacityError(location)
		case ErrorIncompatibleOperation:
			err = incompatibleOperationError(location)
		case ErrorTooManyConcurrentOps:
			err = tooManyOperationsError(location)
		case ErrorInsufficientFreeAddresses:
			err = insufficientFreeAddressesError(c.location) // only 1 subnet per cluster
		}
		return cloudprovider.RequestStatusFailed, err, nil
	}

	if strings.HasPrefix(*requestId, string(Container)) {
		return c.handleContainerStatus(ctx, requestId)
	} else if strings.HasPrefix(*requestId, string(Compute)) {
		return c.handleComputeStatus(ctx, requestId)
	}
	return cloudprovider.RequestStatusUnknown, nil, fmt.Errorf("unsupported api type for request id: %s", *requestId)
}

func (c *CloudProviderGoogle) TerminateNode(ctx context.Context, node *v1.Node) error {
	nodePoolName := node.GetLabels()[nodePoolLabelKey]
	nodePoolZone := node.GetLabels()[zoneLabelKey]
	nodePool, err := c.client.GetNodePool(ctx, nodePoolName)
	if err != nil && !c.isErrNodePoolNotFound(err) {
		return err
	}

	instanceGroupName, _, err := GetInstanceGroupName(nodePool, nodePoolName, nodePoolZone)
	if err != nil {
		return err
	}
	instanceId := c.getInstanceUrlFromProviderId(node.Spec.ProviderID)

	// Delete instance
	skip := true
	delReq := &computepb.DeleteInstancesInstanceGroupManagerRequest{
		InstanceGroupManager: *instanceGroupName,
		InstanceGroupManagersDeleteInstancesRequestResource: &computepb.InstanceGroupManagersDeleteInstancesRequest{
			Instances:                      []string{instanceId},
			SkipInstancesOnValidationError: &skip,
		},
		Project: c.projectId,
		Zone:    nodePoolZone,
	}
	return c.client.DeleteInstances(ctx, delReq)
}

// K8s node has non-zero DeletionTimestamp & luna finalizer; check if cloud instance is terminated
func (c *CloudProviderGoogle) IsCloudInstanceTerminated(ctx context.Context, node *v1.Node) bool {
	nodePoolZone := node.GetLabels()[zoneLabelKey]
	instanceId := c.getInstanceIdFromProviderId(node.Spec.ProviderID)

	// Get instance
	getReq := &computepb.GetInstanceRequest{
		Instance: instanceId,
		Project:  c.projectId,
		Zone:     nodePoolZone,
	}
	vmInst, err := c.client.GetInstance(ctx, getReq)
	if err != nil {
		if c.isErrNodeNotFound(err) {
			return true
		}
		klog.Errorf("Error getting instance for node %s to check if cloud instance is terminated: %s", node.Name, err)
	}
	if vmInst.Status != nil {
		klog.V(3).Infof("IsCloudInstanceTerminated: node %s is currently is state %s", node.Name, *vmInst.Status)
		if *vmInst.Status == "TERMINATED" {
			return true
		}
	}
	return false
}

func (c *CloudProviderGoogle) getClusterGCPPath() string {
	return fmt.Sprintf("projects/%s/locations/%s/clusters/%s", c.projectId, c.location, c.clusterId)
}

func (c *CloudProviderGoogle) isErrNodePoolNotFound(err error) bool {
	return strings.Contains(err.Error(), "Not found: node pool")
}

func (c *CloudProviderGoogle) isErrNodeNotFound(err error) bool {
	// googleapi: Error 404: The resource 'projects/example-project/zones/us-central1-a/instances/gke-example-cluster-default-pool-077735a8-ffgm' was not found
	return strings.Contains(err.Error(), " was not found")
}

func (c *CloudProviderGoogle) getInstanceIdFromProviderId(providerId string) string {
	// gce://example-project/europe-central2-b/gke-example-cluster-n1-standard-8-bb6b7123-m8qs
	parts := strings.Split(providerId, "/")
	instanceId := parts[len(parts)-1]
	return instanceId
}

func (c *CloudProviderGoogle) getInstanceUrlFromProviderId(providerId string) string {
	instanceId := c.getInstanceIdFromProviderId(providerId)
	return fmt.Sprintf("zones/%s/instances/%s", c.location, instanceId)
}

func combineOperationDataIntoAString(location, operation string, apiType ApiType) string {
	return fmt.Sprintf("%s:%s:%s", apiType, location, operation)
}

func (c *CloudProviderGoogle) getContainerOperationStatus(op *containerpb.Operation) (cloudprovider.RequestStatus, *string) {
	klog.V(4).Infof("getContainerOperationStatus: op=%+v", op)
	switch op.Status {
	case containerpb.Operation_DONE:
		if op.Error != nil {
			return cloudprovider.RequestStatusFailed, &op.Error.Message
		} else {
			return cloudprovider.RequestStatusSucceeded, nil
		}
	case containerpb.Operation_RUNNING:
		return cloudprovider.RequestStatusInProgress, nil
	case containerpb.Operation_PENDING:
		return cloudprovider.RequestStatusInProgress, nil
	case containerpb.Operation_ABORTING:
		return cloudprovider.RequestStatusFailed, nil
	default:
		return cloudprovider.RequestStatusUnknown, nil
	}
}

//nolint:cyclop
func (c *CloudProviderGoogle) getComputeOperationStatus(ctx context.Context, op *computepb.Operation) (cloudprovider.RequestStatus, *string) {
	klog.V(4).Infof("getComputeOperationStatus: op=%+v", op)
	if op.Status == nil {
		return cloudprovider.RequestStatusUnknown, nil
	}
	switch *op.Status {
	case computepb.Operation_DONE:
		if op.Error != nil {
			return cloudprovider.RequestStatusFailed, op.Error.Errors[0].Message
		} else {
			// As per https://docs.cloud.google.com/compute/docs/reference/rest/beta/instanceGroupManagers/resize:
			// The resize operation is marked DONE when the resize actions are scheduled even if the group has not yet
			// added or deleted any instances.  You must separately verify the status of the creating or deleting actions
			// with the listmanagedinstances method.
			// Note: Luna uses per-zone resize for regional nodepools
			if (op.OperationType != nil) && (*op.OperationType == "compute.instanceGroupManagers.resize") &&
				(op.TargetLink != nil) {
				// Example https://www.googleapis.com/compute/v1/projects/example-project/zones/us-central1-c/instanceGroupManagers/gke-ip-test-cluster-elotl-luna-67bc42-49f39e99-grp
				targetLinkFields := strings.Split(*op.TargetLink, "/")
				req := &computepb.ListManagedInstancesInstanceGroupManagersRequest{
					InstanceGroupManager: targetLinkFields[len(targetLinkFields)-1],
					Zone:                 targetLinkFields[len(targetLinkFields)-3],
					Project:              targetLinkFields[len(targetLinkFields)-5]}
				managedInstances, err := c.client.ListManagedInstances(ctx, req)
				if err != nil {
					errString := err.Error()
					return cloudprovider.RequestStatusFailed, &errString
				}
				for _, managedInstance := range managedInstances {
					currentAction := managedInstance.CurrentAction
					if (currentAction == nil) || (*currentAction != "NONE") {
						klog.V(4).Infof("Managed instance resize incomplete: %+v", managedInstance)
						lastAttempt := managedInstance.LastAttempt
						if (lastAttempt != nil) && len(lastAttempt.Errors.Errors) > 0 {
							return cloudprovider.RequestStatusFailed, lastAttempt.Errors.Errors[0].Message
						}
						return cloudprovider.RequestStatusInProgress, nil
					}
				}
			}
			return cloudprovider.RequestStatusSucceeded, nil
		}
	case computepb.Operation_RUNNING:
		return cloudprovider.RequestStatusInProgress, nil
	case computepb.Operation_PENDING:
		return cloudprovider.RequestStatusInProgress, nil
	case computepb.Operation_UNDEFINED_STATUS:
		return cloudprovider.RequestStatusUnknown, nil
	default:
		return cloudprovider.RequestStatusUnknown, nil
	}
}

func (c *CloudProviderGoogle) getNodePoolCurrentSize(
	ctx context.Context, np *containerpb.NodePool, nodePoolLocation string,
) (int32, bool, error) {
	isStable := true
	igName, _, err := GetInstanceGroupName(np, np.Name, nodePoolLocation)
	if err != nil {
		return 0, isStable, err
	}
	ig, err := c.client.GetInstanceGroup(ctx, *igName, nodePoolLocation)
	if err != nil {
		return 0, isStable, err
	}
	size := ig.TargetSize
	if ig.Status != nil {
		// Stable -> instance group has no running or queued operations
		isStable = *ig.Status.IsStable
	}
	return *size, isStable, nil
}

// Match the resource path in both full Compute URLs and relative GKE resource names.
var instanceGroupPath = regexp.MustCompile(`(?:^|/)projects/[^/]+/zones/([^/]+)/instanceGroupManagers/([^/]+)$`)

func GetInstanceGroupName(nodePool *containerpb.NodePool, nodePoolName string, location string) (*string, *string, error) {
	instanceGroupUrls := nodePool.GetInstanceGroupUrls()
	if len(instanceGroupUrls) < 1 {
		return nil, nil, fmt.Errorf("node pool %s has no instance groups attached", nodePoolName)
	}
	for _, instanceGroupUrl := range instanceGroupUrls {
		u, err := url.Parse(instanceGroupUrl)
		if err != nil {
			continue
		}
		match := instanceGroupPath.FindStringSubmatch(u.Path)
		if match == nil {
			continue
		}
		urlZone, instanceGroupName := match[1], match[2]
		if strings.HasPrefix(urlZone, location) { // using HasPrefix since location may be either zone or region
			return &instanceGroupName, &urlZone, nil
		}
	}
	return nil, nil, fmt.Errorf("node pool %s has no instance groups attached for location %s", nodePoolName, location)
}

// Check if currentSize==1, if reduced by nodes already designated as unneeded have same nodePool & nodePoolZone
func isEffectiveCurrentSize1(currentSize int32, nodePoolName, nodePoolZone string, unneededNodes []*v1.Node) bool {
	for _, unneededNode := range unneededNodes {
		unneededNPName := unneededNode.GetLabels()[nodePoolLabelKey]
		unneededNPZone := unneededNode.GetLabels()[zoneLabelKey]
		if unneededNPName == nodePoolName && unneededNPZone == nodePoolZone {
			currentSize -= 1
			if currentSize == 1 {
				return true
			}
		}
	}
	return false
}

// Checks if node pool currently running any normal (not daemonset or mirror) luna pods.  Called on
// multi-zone node pool when at least 1 zone has effectively <= 1 node running and user set
// minNodeCountPerZone==0 -> if no normal luna pods are running, np can be scaled to 0.
func (c *CloudProviderGoogle) isNodePoolRunningNormalPods(nodePool *containerpb.NodePool) bool {
	runningNormalPods := true // conservative default
	if c.listerRegistry == nil {
		klog.Error("isNodePoolRunningNormalPods: listerRegistry not set")
		return runningNormalPods
	}
	listerRegistry := *c.listerRegistry

	// Get list of ready nodes in nodepool
	readyNodes, err := listerRegistry.ReadyNodeLister().List()
	if err != nil {
		klog.Errorf("isNodePoolRunningNormalPods: cannot list ready nodes: %s", err)
		return runningNormalPods
	}
	nodesInPool := make([]string, 0)
	for _, node := range readyNodes {
		nodePoolName := node.GetLabels()[nodePoolLabelKey]
		if nodePoolName == nodePool.Name {
			nodesInPool = append(nodesInPool, node.Name)
		}
	}
	if len(nodesInPool) == 0 { // implies no normal luna pods are running
		klog.V(3).Infof("isNodePoolRunningNormalPods: returning false, pool %s has no ready nodes", nodePool.Name)
		return false
	}
	if len(nodesInPool) > len(nodePool.Locations) { // implies normal luna pods prevent luna scaling down to 1 node/zone
		klog.V(3).Infof("isNodePoolRunningNormalPods: returning false, pool %s ready nodes > locations", nodePool.Name)
		return false
	}

	// Check if any normal luna pod running on any of ready nodes in the pool
	klog.V(3).Infof("isNodePoolRunningNormalPods: checking pool %s contains normal pod with luna label %ss",
		nodePool.Name, c.lunaPodManagedByKey)
	podSelector := labels.NewSelector()
	req, err := labels.NewRequirement(c.lunaPodManagedByKey, selection.Exists, []string{})
	if err != nil {
		klog.Errorf("isNodePoolRunningNormalPods: cannot form pod selector: %s", err)
		return runningNormalPods
	}
	podSelector.Add(*req)
	pods, err := listerRegistry.ScheduledPodLister().List(podSelector)
	if err != nil {
		klog.Errorf("isNodePoolRunningNormalPods: cannot list scheduled pods: %s", err)
		return runningNormalPods
	}
	for _, pod := range pods {
		if !kubernetes.IsDaemonSetPod(pod) && !kubernetes.IsMirrorPod(pod) &&
			slices.Contains(nodesInPool, pod.Spec.NodeName) {
			klog.V(3).Infof("isNodePoolRunningNormalPods: returning true, pool %s contains normal luna pod %s",
				nodePool.Name, pod.Name)
			return runningNormalPods
		}
	}
	klog.V(3).Infof("isNodePoolRunningNormalPods: returning false, pool %s has no normal luna pods", nodePool.Name)
	return false
}

func (c *CloudProviderGoogle) IsNodeNeededForZoneSpread(
	ctx context.Context,
	node *v1.Node,
	unneededNodes []*v1.Node,
	minNodeCountPerZone uint,
) bool {

	// Nodes that are marked Unschedulable are not useful in supporting zone spread
	if node.Spec.Unschedulable {
		klog.V(3).Infof("Node %s not considered for zone spread because it is unschedulable", node.GetName())
		return false
	}

	// For multi-zone node pool, keep 1 node per zone running to support zone spread
	nodePoolName := node.GetLabels()[nodePoolLabelKey]
	nodePool, err := c.client.GetNodePool(ctx, nodePoolName)
	if err == nil && len(nodePool.Locations) > 1 && c.binPackingZoneSpread {
		// Nodes pools not having the Luna node pool select key label are not useful in supporting zone spread
		if c.client.GetNodePoolSelectKeyVal(nodePool) == "" {
			klog.V(3).Infof("Node %s not considered for zone spread because it has no Luna select key label",
				node.GetName())
			return false
		}
		nodePoolZone := node.GetLabels()[zoneLabelKey]
		currentSize, _, err := c.getNodePoolCurrentSize(ctx, nodePool, nodePoolZone)
		if err == nil && currentSize > 0 {
			if currentSize == 1 || isEffectiveCurrentSize1(currentSize, nodePoolName, nodePoolZone, unneededNodes) {
				if minNodeCountPerZone > 0 || c.isNodePoolRunningNormalPods(nodePool) {
					if minNodeCountPerZone > 1 {
						klog.Warningf("minNodeCountPerZone value %d capped at 1", minNodeCountPerZone)
					}
					klog.V(4).Infof("Node %s is needed for zone spread", node.GetName())
					return true
				}
			}
		}
	}
	klog.V(4).Infof("Node %s is not needed for zone spread", node.GetName())
	return false
}

func (c *CloudProviderGoogle) scaleNodePoolUpTo1(ctx context.Context, np *containerpb.NodePool, nodePoolLocation string) {
	klog.V(3).Infof("Node pool %s doesn’t have a node running at location %s; adding a node.", np.Name, nodePoolLocation)
	_, err := c.increaseNodePoolSizeLocationOperation(ctx, np, np.Name, nodePoolLocation, 1)
	if err != nil {
		klog.Errorf("Error scaling node pool %s at location %s to 1: %v", np.Name, nodePoolLocation, err)
	}
}

func (c *CloudProviderGoogle) getEmptyLocations(ctx context.Context, np *containerpb.NodePool) []string {
	emptyLocations := make([]string, 0)
	for _, nodePoolLocation := range np.Locations {
		currentSize, stable, err := c.getNodePoolCurrentSize(ctx, np, nodePoolLocation)
		if err == nil && currentSize == 0 && stable {
			emptyLocations = append(emptyLocations, nodePoolLocation)
		}
	}
	return emptyLocations
}

// For regional GKE cluster, ensure multi-zone node pools maintain at least 1 node in each zone,
// unless binPackingZoneSpread is false.
// Note: This function handles the case that the node is completely removed from GCP; if a node
// is only deleted from GKE (e.g., via "kubectl delete node <node-name>") but not deleted from
// the node pool, GKE will eventually "repair" the node, i.e., will readd it to the GKE cluster.
func (c *CloudProviderGoogle) MaintainMinNodesForZoneSpread(
	ctx context.Context,
	scaleRequests map[string]*cloudprovider.ScaleRequest,
	minNodeCountPerZone uint,
	appName string,
	nodeTaints []v1.Taint,
	maxPods uint,
) {
	if !isRegional(c.location) || !c.binPackingZoneSpread {
		return
	}
	nodePools, err := c.client.ListNodePools(ctx)
	if err != nil {
		klog.Errorf("error getting node pool list for cluster: %v", err)
		return
	}
	for _, np := range nodePools {
		// If zone in multi-zone node pool w/o active scale requests contain 0 nodes, scale it up to 1.
		_, scaleInProgress := scaleRequests[np.Name]
		if !scaleInProgress && c.client.GetNodePoolMgmtKeyVal(np) == appName &&
			c.client.GetNodePoolSelectKeyVal(np) != "" && len(np.Locations) > 1 {
			emptyLocations := c.getEmptyLocations(ctx, np)
			if len(emptyLocations) > 0 {
				if minNodeCountPerZone > 0 ||
					(len(emptyLocations) < len(np.Locations) && c.isNodePoolRunningNormalPods(np)) {
					if minNodeCountPerZone > 1 {
						klog.Warningf("minNodeCountPerZone value %d capped at 1", minNodeCountPerZone)
					}
					// scale at most 1 nodePoolLocation at a time per node pool
					c.scaleNodePoolUpTo1(ctx, np, emptyLocations[0])
				}
			}
		}
	}
}

func (g *CloudProviderGoogle) IsFamily(nodeTypeName string, family string) bool {
	var fam, ok = machineTypeFamily(nodeTypeName)
	return (ok && fam == family)
}
