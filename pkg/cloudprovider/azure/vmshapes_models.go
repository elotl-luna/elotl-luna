// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"math"
	"strconv"
	"strings"
	"unicode"

	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/compute/armcompute/v8"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"k8s.io/klog/v2"
)

const (
	ProcessorTypeARM   = "ARM"
	ProcessorTypeAMD   = "AMD"
	ProcessorTypeIntel = "Intel"
	maxPodsPerNode     = 110 // https://learn.microsoft.com/en-us/azure/aks/quotas-skus-regions
)

type ComputeShapeAzure struct {
	shape                    string
	memoryGb                 float64
	cpu                      int
	gpu                      int
	unitPriceUSD             float64
	nodePoolName             string
	processorType            string
	spotSupported            bool
	instFamily               string
	gpuType                  string
	availableMilliCpu        int
	availableMemoryGB        float64
	ephemeralOsDiskSupported bool
	cachedDiskGB             int32
}

func (c ComputeShapeAzure) Name() string {
	return c.shape
}

func (c ComputeShapeAzure) architecture() cloudprovider.Architecture {
	if c.processorType == ProcessorTypeARM {
		return cloudprovider.Arm64Architecture
	} else {
		// Assume amd64 for everything else
		return cloudprovider.Amd64Architecture
	}
}

func (c ComputeShapeAzure) NodePoolName() string {
	return c.nodePoolName
}

func (c ComputeShapeAzure) Cpu() int {
	return c.cpu
}

func (c ComputeShapeAzure) MemGb() float64 {
	return c.memoryGb
}

func (c ComputeShapeAzure) Gpu() int {
	return c.gpu
}

func (c ComputeShapeAzure) SpotSupported() bool {
	return c.spotSupported
}

func (c ComputeShapeAzure) GpuType() string {
	return c.gpuType
}

func (c ComputeShapeAzure) AvailMilliCpu() int {
	return c.availableMilliCpu
}

func (c ComputeShapeAzure) AvailMemoryGB() float64 {
	return c.availableMemoryGB
}

func (c ComputeShapeAzure) UnitPriceUSD() float64 {
	return c.unitPriceUSD
}

func (c *ComputeShapeAzure) NodeType(clusterName string) cloudprovider.NodeType {
	return cloudprovider.NodeType{
		Name:              c.Name(),
		PoolName:          c.NodePoolName(),
		Architecture:      c.architecture(),
		Cpu:               c.Cpu(),
		Memory:            c.MemGb(),
		Gpu:               c.Gpu(),
		SpotSupported:     c.SpotSupported(),
		GpuType:           c.GpuType(),
		AvailableMilliCpu: c.AvailMilliCpu(),
		AvailableMemoryGB: c.AvailMemoryGB(),
		OnDemandPrice:     c.UnitPriceUSD(),
		SubnetLocations:   clusterName, // Treat AKS cluster as having single subnet wrt free addresses out backoff
	}
}

func (c *ComputeShapeAzure) IsSpecSatisfied(
	requiredCpuMilli, requiredMemory, requiredGpu, gpuSlices, maxGPUs int, numPods uint, useAvailableShape bool,
) bool {
	var shapeCpuMilli int
	var shapeMemoryGB float64
	if useAvailableShape {
		shapeCpuMilli = c.availableMilliCpu
		shapeMemoryGB = c.availableMemoryGB
	} else {
		shapeCpuMilli = c.cpu * 1000
		shapeMemoryGB = c.memoryGb
	}
	return (shapeCpuMilli >= requiredCpuMilli) &&
		(shapeMemoryGB >= float64(requiredMemory)) &&
		cloudprovider.SatisfiesGPUValue(requiredGpu, gpuSlices, c.gpu, maxGPUs) &&
		(maxPodsPerNode >= numPods)
}

// shapeName has arm processor if a 'p' char follows "Standard_<1-2letters><1-3digits>"
// e.g., Standard_D8pds_v5 has an arm processor; Standard_D8ds_v5 does not.
// See:
// https://learn.microsoft.com/en-us/azure/virtual-machines/sizes/overview#name-structure-breakdown
func isArmProcessorType(shapeName string) bool {
	// Remove the Basic_ and Standard_ prefixes
	shape := strings.TrimPrefix(shapeName, "Standard_")
	// Remove the uppercase letters and digits
	features := strings.TrimLeftFunc(shape, func(r rune) bool {
		return unicode.IsUpper(r) || unicode.IsDigit(r)
	})
	// Check if p is present in the features substring
	return strings.Contains(features, "p")
}

// shapeName beginning w/Standard_NC or Standard_ND has nvidia GPU(s); type may appear in 3rd field, e.g., Standard_NC4as_T4_v3
// shapeName beginning w/Standard_NV36 or Standard_NV72 with v5 suffix has full A10 nvidia GPU(s), e.g., Standard_NV36ads_A10_v5;
// other Standard_NV instances do not have ML-quality nvidia GPUs or have a partial A10 GPU
func isNvidiaGpu(shapeName string) (bool, string) {
	isNvidia := strings.HasPrefix(shapeName, "Standard_NC") || strings.HasPrefix(shapeName, "Standard_ND") ||
		((strings.HasPrefix(shapeName, "Standard_NV36") || strings.HasPrefix(shapeName, "Standard_NV72")) && strings.HasSuffix(shapeName, "v5"))
	if isNvidia {
		shapeNameParts := strings.Split(shapeName, "_")
		if len(shapeNameParts) == 4 {
			return isNvidia, shapeNameParts[2]
		}
		if len(shapeNameParts) >= 3 {
			// Examples: Standard_NC6s_v3 Standard_NC12s_v3 Standard_NC24s_v3 Standard_NC24rs_v3 Standard_ND40rs_v2
			if (strings.HasPrefix(shapeNameParts[1], "NC") && shapeNameParts[2] == "v3") ||
				(strings.HasPrefix(shapeNameParts[1], "ND") && shapeNameParts[2] == "v2") {
				return isNvidia, "V100"
			}
			// Example: Standard_ND96asr_v4
			if strings.HasPrefix(shapeNameParts[1], "ND") && shapeNameParts[2] == "v4" {
				return isNvidia, "A100"
			}
		}
	}
	return isNvidia, ""
}

// Family includes version suffix (if any) since versions can have significant differences.
func getInstanceFamily(shapeName string) string {
	var _, family, ok = strings.Cut(shapeName, "_")
	if !ok {
		klog.Warningf("Unable to parse shape name: %s", shapeName)
		return ""
	}
	return family
}

const (
	reservedMilliCpu1  = 60
	reservedMilliCpu2  = 100
	reservedMilliCpu4  = 140
	reservedMilliCpu8  = 180
	reservedMilliCpu16 = 260
	reservedMilliCpu32 = 420
	reservedMilliCpu64 = 740
)

func estimateIntermediateValue(lowMilli, highMilli, lowInd, highInd, curInd int) int {
	return lowMilli + (((highMilli - lowMilli) / (highInd - lowInd)) * (curInd - lowInd))
}

func CalculateSystemReservedCpuMillicores(cpu int) int {
	// https://learn.microsoft.com/en-us/azure/aks/concepts-clusters-workloads#resource-reservations
	// Note: reference doesn't specify reservation for node os; should it be 100 millicores?
	switch {
	case cpu <= 0:
		klog.Warningf("unexpected cpu: %d; returning min system reserved: %d", cpu, reservedMilliCpu1)
		return reservedMilliCpu1
	case cpu == 1:
		return reservedMilliCpu1
	case cpu == 2:
		return reservedMilliCpu2
	case cpu < 4:
		return estimateIntermediateValue(reservedMilliCpu2, reservedMilliCpu4, 2, 4, cpu)
	case cpu == 4:
		return reservedMilliCpu4
	case cpu < 8:
		return estimateIntermediateValue(reservedMilliCpu4, reservedMilliCpu8, 4, 8, cpu)
	case cpu == 8:
		return reservedMilliCpu8
	case cpu < 16:
		return estimateIntermediateValue(reservedMilliCpu8, reservedMilliCpu16, 8, 16, cpu)
	case cpu == 16:
		return reservedMilliCpu16
	case cpu < 32:
		return estimateIntermediateValue(reservedMilliCpu16, reservedMilliCpu32, 16, 32, cpu)
	case cpu == 32:
		return reservedMilliCpu32
	case cpu < 64:
		return estimateIntermediateValue(reservedMilliCpu32, reservedMilliCpu64, 32, 64, cpu)
	case cpu == 64:
		return reservedMilliCpu64
	default:
		// using conservative estimate for cpu configurations beyond specified range
		return reservedMilliCpu64 + ((reservedMilliCpu64 / 64) * (cpu - 64))
	}
}

func kubeletReserved(memGB float64) float64 {
	// https://learn.microsoft.com/en-us/azure/aks/concepts-clusters-workloads#resource-reservations
	// For kubelet, AKS reserves the following:
	// 25% of the first 4GB of memory
	// 20% of the next 4GB of memory (up to 8GB)
	// 10% of the next 8GB of memory (up to 16GB)
	// 6% of the next 112GB of memory (up to 128GB)
	// 2% of any memory above 128GB
	upTo4 := math.Min(memGB, 4)
	upTo8 := math.Max(math.Min(memGB-4, 4), 0)
	upTo16 := math.Max(math.Min(memGB-8, 8), 0)
	upTo128 := math.Max(math.Min(memGB-16, 112), 0)
	above128 := math.Max(memGB-128, 0)

	return upTo4*0.25 + upTo8*0.2 + upTo16*0.1 + upTo128*0.06 + above128*0.02
}

const evictionThresholdGB = 750. / 1024

func CalculateSystemReservedMemoryInGB(memGB float64) float64 {
	// https://learn.microsoft.com/en-us/azure/aks/concepts-clusters-workloads#resource-reservations
	// System reserved memory = eviction threshold + Kubelet reserved
	// Note: reference doesn't specify reservation for node os; should it be 100 MB?
	return evictionThresholdGB + kubeletReserved(memGB)
}

func BuildSkuShape(sku armcompute.ResourceSKU) ComputeShapeAzure {
	var shape ComputeShapeAzure
	shape.shape = ""
	if sku.Name != nil {
		shape.shape = *sku.Name
	}
	for _, skuCap := range sku.Capabilities {
		capKey := ""
		if skuCap.Name != nil {
			capKey = *skuCap.Name
		}
		capVal := ""
		if skuCap.Value != nil {
			capVal = *skuCap.Value
		}
		klog.V(4).Infof("%s Capabilities: %s=%s", shape.shape, capKey, capVal)
		switch capKey {
		case "vCPUsAvailable":
			intVar, _ := strconv.Atoi(capVal)
			shape.cpu = intVar
		case "MemoryGB":
			intVar, _ := strconv.Atoi(capVal)
			shape.memoryGb = float64(intVar)
		case "GPUs":
			intVar, _ := strconv.Atoi(capVal)
			shape.gpu = intVar
		case "EphemeralOSDiskSupported":
			boolVar, _ := strconv.ParseBool(capVal)
			shape.ephemeralOsDiskSupported = boolVar
		case "CachedDiskBytes":
			int64Var, _ := strconv.ParseInt(capVal, 10, 64)
			shape.cachedDiskGB = int32(int64Var / (1024 * 1024 * 1024))
		}
	}
	shape.availableMilliCpu = (shape.cpu * 1000) - CalculateSystemReservedCpuMillicores(shape.cpu)
	shape.availableMemoryGB = shape.memoryGb - CalculateSystemReservedMemoryInGB(shape.memoryGb)

	if isArmProcessorType(shape.shape) {
		shape.processorType = ProcessorTypeARM
	} else {
		// TODO: distinguish between AMD and Intel
		shape.processorType = ProcessorTypeAMD
	}
	if shape.gpu > 0 {
		isNvidia, gpuType := isNvidiaGpu(shape.shape)
		if isNvidia {
			shape.gpuType = gpuType
		} else {
			shape.gpu = 0
		}
	}
	shape.instFamily = getInstanceFamily(shape.shape)

	// Can only contain lower-case alphanumeric chars with max length of 12
	// https://learn.microsoft.com/en-us/azure/aks/use-multiple-node-pools
	r := strings.NewReplacer("-", "x", "_", "y")
	shape.nodePoolName = strings.ToLower(r.Replace(shape.instFamily))
	maxNodePoolNameLen := 12
	if len(shape.nodePoolName) > maxNodePoolNameLen {
		shape.nodePoolName = shape.nodePoolName[:maxNodePoolNameLen]
	}

	return shape
}
