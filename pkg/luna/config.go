// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package luna

import (
	"os"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider/aws"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider/azure"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider/gcp"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider/oci"
	"github.com/elotl-luna/elotl-luna/pkg/configuration"
)

const (
	ConfigPath = "/luna/config.yml"
)

const (
	CloudProviderOCI    = "oci"
	CloudProviderAWS    = "aws"
	CloudProviderGoogle = "gcp"
	CloudProviderAzure  = "azure"
)

type LunaOptions struct {
	BinPackingOptions `yaml:",inline"`
	BinSelectOptions  `yaml:",inline"`

	LoopPeriod               time.Duration          `yaml:"loopPeriod"`
	DaemonSetSelector        string                 `yaml:"daemonSetSelector"`
	DaemonSetExclude         string                 `yaml:"daemonSetExclude"`
	DaemonSetExcludeDesired0 bool                   `yaml:"daemonSetExcludeDesired0"`
	NewPodScaleUpDelay       time.Duration          `yaml:"newPodScaleUpDelay"`
	ScaleUpTimeout           time.Duration          `yaml:"scaleUpTimeout"`
	MaxPodRetries            int                    `yaml:"maxPodRetries"`
	PodRetryPeriod           time.Duration          `yaml:"podRetryPeriod"`
	IncludeArmInstance       bool                   `yaml:"includeArmInstance"`
	PlaceBoundPVC            bool                   `yaml:"placeBoundPVC"`
	PlaceNodeSelector        bool                   `yaml:"placeNodeSelector"`
	NamespacesExclude        []string               `yaml:"namespacesExclude"`
	ReuseBinSelectNodes      bool                   `yaml:"reuseBinSelectNodes"`
	ClusterGPULimit          uint                   `yaml:"clusterGPULimit"`
	NvidiaGPUTimeSlices      int                    `yaml:"nvidiaGPUTimeSlices"`
	NodeLabels               nodeLabels             `yaml:"nodeLabels"`
	NodeTags                 map[string]string      `yaml:"nodeTags"`
	NodeTaints               []string               `yaml:"nodeTaints"`
	AppName                  string                 `yaml:"appName"`
	Labels                   string                 `yaml:"labels"`
	PodAnnotations           string                 `yaml:"podAnnotations"`
	PendingPodReasonRegexp   string                 `yaml:"pendingPodReasonRegexp"`
	SkipIgnoredPods          bool                   `yaml:"skipIgnoredPods"`
	MaxPodsPerNode           *uint                  `yaml:"maxPodsPerNode"`
	NodeTypeRegexp           string                 `yaml:"nodeTypeRegexp"`
	NodeTypeFamilyInclusions []string               `yaml:"nodeTypeFamilyInclusions"`
	NodeTypeFamilyExclusions []string               `yaml:"nodeTypeFamilyExclusions"`
	NodePricing              cloudprovider.Pricing  `yaml:"nodePricing"`
	NodeArchitecture         ArchFilter             `yaml:"nodeArchitecture"`
	GpuLabel                 configuration.GpuLabel `yaml:"gpuLabel"`

	ScaleDownOptions      ScaleDownOptions `yaml:"scaleDown"`
	ManageHighUtilization HighUtilOptions  `yaml:"manageHighUtilization"`
	BackoffDurations      BackoffDurations `yaml:"backoffDurations"`

	// Pricing
	// Ratio is between 0 and 1
	SpotPriceRatioEstimate float64 `yaml:"spotPriceRatioEstimate"`
	// Percent between 0 and 99.9...
	OnDemandPriceDiscountPercent DiscountPercent `yaml:"onDemandPriceDiscountPercent"`
	SpotPriceDiscountPercent     DiscountPercent `yaml:"spotPriceDiscountPercent"`

	// Cloud specific
	GCP   gcp.Options   `yaml:"gcp"`
	AWS   aws.Options   `yaml:"aws"`
	AZURE azure.Options `yaml:"azure"`
	OCI   oci.Options   `yaml:"oci"`
}

type BackoffDurations struct {
	CapacityOutBackoff        time.Duration `yaml:"capacityOutBackoff"`
	QuotaOutBackoff           time.Duration `yaml:"quotaOutBackoff"`
	ScaleUpTimeoutBackoff     time.Duration `yaml:"scaleUpTimeoutBackoff"`
	NodepoolIncompatOpBackoff time.Duration `yaml:"nodepoolIncompatOpBackoff"`
	TooManyOpsBackoff         time.Duration `yaml:"tooManyOpsBackoff"`
	FreeAddressesOutBackoff   time.Duration `yaml:"freeAddressesOutBackoff"`
}

type HighUtilOptions struct {
	Enabled      bool          `yaml:"enabled"`
	RedCPU       uint          `yaml:"redCPU"`
	YellowCPU    uint          `yaml:"yellowCPU"`
	GreenCPU     uint          `yaml:"greenCPU"`
	RedMemory    uint          `yaml:"redMemory"`
	YellowMemory uint          `yaml:"yellowMemory"`
	GreenMemory  uint          `yaml:"greenMemory"`
	LoopPeriod   time.Duration `yaml:"loopPeriod"`
}

type ScaleDownOptions struct {
	NodeUnneededDuration      time.Duration `yaml:"nodeUnneededDuration"`      // nodes will be selected for scale down after it's unneeded for nodeUnneededDuration
	SkipNodesWithSystemPods   bool          `yaml:"skipNodesWithSystemPods"`   // if true, luna-manager will never delete nodes with pods from kube-system
	SkipNodesWithLocalStorage bool          `yaml:"skipNodesWithLocalStorage"` // if true, luna-manager will never delete nodes with pods with local storage
	SkipEvictDaemonSetPods    bool          `yaml:"skipEvictDaemonSetPods"`    // if true, luna-manager will skip evicting daemonset pods from nodes removed for scale down
	MinReplicaCount           uint          `yaml:"minReplicaCount"`           // min number of replicas that a replica set should have to allow pod deletion in scale down
	MinNodeCountPerZone       uint          `yaml:"minNodeCountPerZone"`       // min number of nodes (0 or 1) to keep on in each zone for zone spread support

	// Utilization threshold to scale down bin packed nodes
	BinPackNodeUtilizationThreshold float64 `yaml:"binPackNodeUtilizationThreshold"`
	// node time to live; if 0, unlimited; if > 0, luna-created node is scaled down when lifetime > nodeTTL (min non-zero value is ScaleUpTimeout)
	NodeTTL time.Duration `yaml:"nodeTTL"`
	// if true, luna manages graceful pod eviction when luna-created node deleted, e.g., by "kubectl delete node"
	ManagedNodeDelete bool `yaml:"managedNodeDelete"`
	// annotation added to nodes when they have been drained of non-critical pods for nodeTTL or managedNodeDelete
	DrainedAnnotation struct {
		Key   string `yaml:"key"`
		Value string `yaml:"value"`
	} `yaml:"drainedAnnotation"`
	// Pod disruption budgets are refreshed on a set period to ensure pod
	// evictions are up to date. With a busy control plane, it can take
	// longer to update the PDBs.
	PdbRefreshPeriod time.Duration `yaml:"pdbRefreshPeriod"`
	// MaxDrainBlockRetries is the number of consecutive scale-down passes a node
	// is kept cordoned and retried while a blocking pod prevents eviction before
	// the drain is given up and the node is uncordoned. 0 uses a built-in default.
	MaxDrainBlockRetries uint `yaml:"maxDrainBlockRetries"`
}

type BinPackingOptions struct {
	BinPackingNodeCpu                  string                `yaml:"binPackingNodeCpu"`
	BinPackingNodeMemory               string                `yaml:"binPackingNodeMemory"`
	BinPackingNodeGPU                  string                `yaml:"binPackingNodeGPU"`
	BinPackingNodeMinPodCount          uint                  `yaml:"binPackingNodeMinPodCount"`
	BinPackingNodeTypeRegexp           string                `yaml:"binPackingNodeTypeRegexp"`
	BinPackingNodePricing              cloudprovider.Pricing `yaml:"binPackingNodePricing"`
	BinPackingNodeTypeFamilyInclusions []string              `yaml:"binPackingNodeTypeFamilyInclusions"`
	BinPackingNodeTypeFamilyExclusions []string              `yaml:"binPackingNodeTypeFamilyExclusions"`
	BinPackingMinimumNodeCount         uint                  `yaml:"binPackingMinimumNodeCount"`
	BinPackingMaxPodsPerNode           *uint                 `yaml:"binPackingMaxPodsPerNode"`
	BinPackingKeepNodeType             bool                  `yaml:"binPackingKeepNodeType"`
}

type BinSelectOptions struct {
	BinSelectPodCpuThreshold          string                `yaml:"binSelectPodCpuThreshold"`
	BinSelectPodMemoryThreshold       string                `yaml:"binSelectPodMemoryThreshold"`
	BinSelectPodGPUThreshold          string                `yaml:"binSelectPodGPUThreshold"`
	BinSelectMaxPodsPerNode           *uint                 `yaml:"binSelectMaxPodsPerNode"`
	BinSelectNodeTypeRegexp           string                `yaml:"binSelectNodeTypeRegexp"`
	BinSelectNodePricing              cloudprovider.Pricing `yaml:"binSelectNodePricing"`
	BinSelectNodeTypeFamilyInclusions []string              `yaml:"binSelectNodeTypeFamilyInclusions"`
	BinSelectNodeTypeFamilyExclusions []string              `yaml:"binSelectNodeTypeFamilyExclusions"`
}

func GetConf() (*LunaOptions, error) {
	c := &LunaOptions{
		NodeTags: map[string]string{},
	}
	yamlFile, err := os.ReadFile(ConfigPath)
	if err != nil {
		return c, err
	}
	err = yaml.Unmarshal(yamlFile, c)
	if err != nil {
		return c, err
	}

	return c, nil
}
