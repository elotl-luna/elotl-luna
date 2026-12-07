// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package cloudprovider

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/lithammer/shortuuid"
	apiv1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/types"

	"github.com/elotl-luna/elotl-luna/pkg/configuration"
	"github.com/elotl-luna/elotl-luna/pkg/labelkeys"
)

type CloudProvider interface {
	// Find node types configuration matching the specification
	FindNodeTypesWithSpec(
		ctx context.Context, spec *NodeTypeSpec, spotRequired bool,
	) []NodeType
	// Find node types with a capacity matching requirements
	FindNodeTypesWithCapacity(
		ctx context.Context, requirements *NodeTypeRequirements,
	) []NodeType

	ScaleUpNodePool(ctx context.Context, scaleRequest *ScaleRequest, nodePoolName string) (*string, error)
	ScaleDownNodePool(ctx context.Context, nodePoolName string, scaleUpError *ScaleUpError) error
	GetScaleUpRequestStatus(ctx context.Context, requestId *string) (RequestStatus, *ScaleUpError, error)
	IsNodeNeededForZoneSpread(ctx context.Context, Node *apiv1.Node, unneededNodes []*apiv1.Node, minNodeCountPerZone uint) bool
	MaintainMinNodesForZoneSpread(
		ctx context.Context,
		scaleRequests map[string]*ScaleRequest,
		minNodeCountPerZone uint,
		appName string,
		nodeTaints []apiv1.Taint,
		maxPods uint,
	)
	TerminateNode(ctx context.Context, Node *apiv1.Node) error
	IsCloudInstanceTerminated(ctx context.Context, Node *apiv1.Node) bool

	// Check whether nodeTypeName is part of the node family
	IsFamily(nodeTypeName string, family string) bool
}

type RequestStatus string

const (
	RequestStatusPlanned    RequestStatus = "PLANNED"
	RequestStatusInProgress RequestStatus = "IN_PROGRESS"
	RequestStatusFailed     RequestStatus = "FAILED"
	RequestStatusCanceled   RequestStatus = "CANCELED"
	RequestStatusSucceeded  RequestStatus = "SUCCEEDED"
	RequestStatusUnknown    RequestStatus = "UNKNOWN"
)

type Architecture string

const (
	DefaultArchitecture Architecture = ""
	Amd64Architecture   Architecture = "amd64"
	Arm64Architecture   Architecture = "arm64"
)

// If the string is empty assume amd64
func (a *Architecture) Amd64() bool {
	return Amd64Architecture == *a || DefaultArchitecture == *a
}

func (a *Architecture) Arm64() bool {
	return Arm64Architecture == *a
}

type PodReference struct {
	Namespace string
	Name      string
	Uid       types.UID
}

type ScaleRequest struct {
	InternalId        string
	NodeType          NodeType
	NumNodes          int
	Pods              []PodReference
	PodAnnotations    map[string]string
	ProviderRequestId string
	Status            RequestStatus
	NodeLabels        map[string]string
	NodeTaints        []apiv1.Taint
	MaxPods           uint
	CreatedAt         time.Time
	Pricing           Pricing
	ZoneAffinity      []string
	ZoneSpread        bool
	NodeDestinationId string
	AKSPodSubnet      string
	IsBinSelect       bool
	GPUTimeSlices     int
	CandidateShapes   map[string]NodeType
}

const ScaleRequestNodeLabelKey = labelkeys.NodePrefix + "scale-request-id"

func NewScaleRequest(
	numNodes int,
	status RequestStatus,
	maxPods uint,
	annotations map[string]string,
) *ScaleRequest {
	internalId := shortuuid.New()
	return &ScaleRequest{
		CreatedAt:  time.Now(),
		InternalId: internalId,
		MaxPods:    maxPods,
		NodeLabels: map[string]string{
			ScaleRequestNodeLabelKey: internalId,
		},
		NumNodes:       numNodes,
		PodAnnotations: annotations,
		Status:         status,
		Pricing:        Pricing("on-demand"),
	}
}

type ErrorCode string

const (
	NodeCreationErrorLimitExceeded             ErrorCode = "ServiceLimitExceeded"
	NodeCreationErrorOutOfCapacity             ErrorCode = "OutOfCapacity"
	NodeCreationErrorInsufficientFreeAddresses ErrorCode = "InsufficientFreeAddresses"
	NodeCreationErrorScaleUpTimeoutExceeded    ErrorCode = "ScaleUpTimeoutExceeded"
	NodeCreationErrorIncompatibleOperation     ErrorCode = "IncompatibleOperation"
	NodeCreationErrorTooManyConcurrentOps      ErrorCode = "TooManyConcurrentOps"
)

type ScaleUpError struct {
	Code           ErrorCode
	NumFailedNodes int
	Subnet         string
	Spot           bool
}

// implements the error interface
func (e ScaleUpError) Error() string {
	return fmt.Sprintf("error scaling up %d nodes: %s (Subnet/Location=%s, Spot=%v)",
		e.NumFailedNodes, e.Code, e.Subnet, e.Spot)
}

func GetAvailableSubnetLocations(isSubnetAvailable func(name string, currentTime time.Time) bool, request *ScaleRequest) string {
	filtered := []string{}
	subnetIds := strings.Split(request.NodeType.SubnetLocations, ":")

	for i := range subnetIds {
		if isSubnetAvailable(subnetIds[i], time.Now().UTC()) {
			filtered = append(filtered, subnetIds[i])
		}
	}

	return strings.Join(filtered, ":")
}

type NodeType struct {
	Name         string
	PoolName     string
	Architecture Architecture

	Cpu    int     // In VCPU, we cannot represent fractions
	Memory float64 // In GB
	Gpu    int

	AvailableMilliCpu int
	AvailableMemoryGB float64
	MaxPods           uint
	SubnetLocations   string

	SpotSupported bool
	TypeLocation  string
	Zone          string
	GpuType       string
	OnDemandPrice float64
	SpotPrice     float64 // Use if >0.0, else compute as configured ratio of OnDemandPrice
}

type InstanceShapeRequirements struct {
	RequiredCpu    *resource.Quantity
	RequiredMemory *resource.Quantity
	RequiredGPU    *resource.Quantity
	NumPods        uint
}

type NodeTypeSpec struct {
	Cpu       *resource.Quantity
	Memory    *resource.Quantity
	GPU       *resource.Quantity
	GPUSlices int
	NumPods   uint
}

const BytesPerGiga = 1024. * 1024 * 1024

func SatisfiesGPUValue(gpuRequested, gpuSlices, gpuSupplied, maxGPUs int) bool {
	if gpuRequested > 0 {
		if gpuSlices > 1 {
			// Scale down the GPUs requested by GPU slices and round up the result.
			gpuRequested = int(math.Ceil(float64(gpuRequested) / float64(gpuSlices)))
		}
		satisfiesGPUs := gpuRequested <= gpuSupplied
		if satisfiesGPUs && maxGPUs > 0 {
			satisfiesGPUs = gpuSupplied <= maxGPUs
		}
		return satisfiesGPUs
	}
	// We only consider GPU nodes when the workload requires GPU, regardless of cost.
	return gpuSupplied == 0
}

func SatisfiesGPU(gpuRequested *resource.Quantity, gpuSlices int, gpuSupplied int64, maxGPUs int) bool {
	if gpuRequested.CmpInt64(0) == 1 {
		var satisfiesGPUs bool
		if gpuSlices > 1 {
			// Scale down the GPUs requested by GPU slices and round up the result.
			gpuReq := int64(math.Ceil(gpuRequested.AsApproximateFloat64() / float64(gpuSlices)))
			satisfiesGPUs = gpuReq <= gpuSupplied
		} else {
			satisfiesGPUs = gpuRequested.CmpInt64(gpuSupplied) <= 0
		}
		if satisfiesGPUs && maxGPUs > 0 {
			satisfiesGPUs = gpuSupplied <= int64(maxGPUs)
		}
		return satisfiesGPUs
	}
	// We only consider GPU nodes when the workload requires GPU, regardless of cost.
	return gpuSupplied == 0
}

func (nts *NodeTypeSpec) Satisfies(mcpu int64, memoryGB float64, gpu int64, maxGPUs int, numPods uint) bool {
	memoryBytes := memoryGB * BytesPerGiga
	c := nts.Cpu.MilliValue() <= mcpu
	m := nts.Memory.AsApproximateFloat64() <= memoryBytes
	g := SatisfiesGPU(nts.GPU, nts.GPUSlices, gpu, maxGPUs)
	p := nts.NumPods <= numPods

	return c && m && g && p
}

type NodeTypeRequirements struct {
	NodeTypeSpec
	Pricing
	PodConfiguration *configuration.PodPlacementConfiguration
}

func (ntr *NodeTypeRequirements) Satisfies(
	cpu int64,
	memory float64,
	gpu int64,
	numPods uint,
	nodeTypeName string,
	nodeFamilyName string,
	gpuTypeName string,
	spotSupported bool,
) bool {
	pc := ntr.PodConfiguration
	maxGPUs := 0 // 0 -> no maximum set
	if pc != nil {
		if gpu > 0 && !pc.IsGPUSkuConsidered(gpuTypeName) {
			return false
		}
		if ntr.SpotRequired() && !spotSupported {
			return false
		}
		maxGPUs = pc.MaxGPUs
	}
	return ntr.NodeTypeSpec.Satisfies(cpu, memory, gpu, maxGPUs, numPods)
}
