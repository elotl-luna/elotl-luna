// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"embed"
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"k8s.io/klog/v2"
)

//go:embed data
var fs embed.FS

type SpotPrice struct {
	Zone  string  `json:"zone"`
	Price float64 `json:"price"`
}

type MachineType struct {
	Name              string      `json:"type"`
	CPU               int         `json:"cpusPerVm"`
	MemGB             float64     `json:"memPerVm"`
	GPU               int         `json:"gpusPerVm"`
	OnDemandPrice     float64     `json:"onDemandPrice"`
	SpotPrices        []SpotPrice // `json:"spotPrice"` not currently used & format not zone friendly
	NetworkPerf       string      `json:"ntwPerf"`
	AvailableMilliCpu int
	AvailableMemoryGB float64
	GPUType           string
}

type ZoneFile struct {
	Products []MachineType `json:"products"`
}

func machineTypeFamily(machineTypeName string) (string, bool) {
	var fam, _, ok = strings.Cut(machineTypeName, "-")
	return fam, ok
}

// From https://cloud.google.com/compute/docs/cpu-platforms#arm_processors
var armMachineTypes = []string{"c4a", "t2a", "a4x", "n4a"}

func isArmInstanceType(name string) bool {
	var family, ok = machineTypeFamily(name)
	if ok {
		return slices.Contains(armMachineTypes, family)
	} else {
		klog.Warningf("Unable to parse node type: %s", name)
		return false
	}
}

// GCP node types look like this: c4a-highcpu-4
func (m *MachineType) architecture() cloudprovider.Architecture {
	if isArmInstanceType(m.Name) {
		return cloudprovider.Arm64Architecture
	} else {
		return cloudprovider.Amd64Architecture
	}
}

func (m *MachineType) NodeType(location string) cloudprovider.NodeType {
	return cloudprovider.NodeType{
		Name:              m.Name,
		PoolName:          m.Name, // TODO: reconsider
		Architecture:      m.architecture(),
		Cpu:               m.CPU,
		Memory:            m.MemGB,
		Gpu:               m.GPU,
		OnDemandPrice:     m.OnDemandPrice,
		AvailableMilliCpu: m.AvailableMilliCpu,
		AvailableMemoryGB: m.AvailableMemoryGB,
		MaxPods:           maxPodsPerNodeDefault,
		SpotSupported:     true, // all GKE instances can be run as spot/preemptible
		GpuType:           m.GPUType,
		SubnetLocations:   location, // GKE cluster has single subnet; setting location to cluster location
	}
}

func regionToFirstZone(location string) string {
	if isRegional(location) {
		return location + "-a"
	}
	return location
}

func getInstanceTypeBasicData(zone string) (products *ZoneFile, err error) {
	filePath := "data/" + zone + ".json"
	instanceTypesContent, err := fs.ReadFile(filePath)
	if err != nil {
		// Fallback to reading the first zone's data if `zone` is a region.
		// This lets callers pass a regional cluster's location.
		zone = regionToFirstZone(zone)
		filePath = "data/" + zone + ".json"
		instanceTypesContent, err = fs.ReadFile(filePath)
		if err != nil {
			klog.Errorf("Cannot read instance type data from %s: %s", filePath, err)
			return nil, err
		}
	}
	err = json.Unmarshal(instanceTypesContent, &products)
	if err != nil {
		return nil, err
	}
	return products, nil
}

func isA100GPUAcceleratedInstanceType(instanceType string) bool {
	return strings.HasPrefix(instanceType, "a2-")
}

func isH100H200GPUAcceleratedInstanceType(instanceType string) bool {
	return strings.HasPrefix(instanceType, "a3-")
}

func isL4GPUAcceleratedInstanceType(instanceType string) bool {
	return strings.HasPrefix(instanceType, "g2-")
}

func isRTX6000GPUAcceleratedInstanceType(instanceType string) bool {
	return strings.HasPrefix(instanceType, "g4-")
}

func IsGPUAcceleratedInstanceType(instanceType string) bool {
	return isA100GPUAcceleratedInstanceType(instanceType) ||
		isH100H200GPUAcceleratedInstanceType(instanceType) ||
		isL4GPUAcceleratedInstanceType(instanceType) ||
		isRTX6000GPUAcceleratedInstanceType(instanceType)
}

func getGPUCountFromAcceleratedInstanceType(instanceType string) int {
	familySplit := strings.Split(instanceType, "-")
	if len(familySplit) < 3 {
		klog.Warningf("Cannot parse instance type %s", instanceType)
		return 0
	}
	gpuInType := strings.TrimSuffix(familySplit[2], "g")
	gpuInTypeInt, err := strconv.Atoi(gpuInType)
	if err != nil {
		klog.Warningf("Cannot parse gpus from %s: %s", instanceType, err)
		return 0
	}
	return gpuInTypeInt
}

// nolint:cyclop
func getGPUsFromGPUAcceleratedInstanceType(instanceType string) (int, string) {
	if isA100GPUAcceleratedInstanceType(instanceType) {
		gpuCount := getGPUCountFromAcceleratedInstanceType(instanceType)
		if strings.Contains(instanceType, "ultragpu") {
			return gpuCount, "NVIDIA-A100-80GB"
		}
		return gpuCount, "NVIDIA-TESLA-A100"
	}

	if isH100H200GPUAcceleratedInstanceType(instanceType) {
		gpuCount := getGPUCountFromAcceleratedInstanceType(instanceType)
		if strings.Contains(instanceType, "ultragpu") {
			return gpuCount, strings.ToUpper(NVIDIA_H200_GPU_NAME)
		}
		if strings.Contains(instanceType, "megagpu") {
			return gpuCount, strings.ToUpper(NVIDIA_H100_MEGA_GPU_NAME)
		}
		return gpuCount, strings.ToUpper(NVIDIA_H100_GPU_NAME)
	}

	if isRTX6000GPUAcceleratedInstanceType(instanceType) {
		rtx6000name := strings.ToUpper(NVIDIA_RTX6000_GPU_NAME)
		switch instanceType {
		case "g4-standard-48":
			return 1, rtx6000name
		case "g4-standard-96":
			return 2, rtx6000name
		case "g4-standard-192":
			return 4, rtx6000name
		case "g4-standard-384":
			return 8, rtx6000name
		default:
			klog.Warningf("Unrecognized instance type %s", instanceType)
			return 0, ""
		}
	}

	// else isL4GPUAcceleratedInstanceType(instanceType)
	l4Name := strings.ToUpper(NVIDIA_L4_GPU_NAME)
	switch instanceType {
	case "g2-standard-4", "g2-standard-8", "g2-standard-12", "g2-standard-16", "g2-standard-32":
		return 1, l4Name
	case "g2-standard-24":
		return 2, l4Name
	case "g2-standard-48":
		return 4, l4Name
	case "g2-standard-96":
		return 8, l4Name
	default:
		klog.Warningf("Unrecognized instance type %s", instanceType)
		return 0, ""
	}
}

func getGPUAccPrice(gpuType string, gpuAccsForZoneWithPrices []*GPUAccelerator) float64 {
	for _, gpuAcc := range gpuAccsForZoneWithPrices {
		if gpuType == strings.ToUpper(gpuAcc.Name) {
			return gpuAcc.Pricing.GetPriceAsFloat64()
		}
	}
	return -1.0
}

func LoadGCPMachineTypesData(
	zone string,
	gpuAccsForZoneWithPrices []*GPUAccelerator,
	imageStreaming bool,
) ([]MachineType, error) {
	products, err := getInstanceTypeBasicData(zone)
	if err != nil {
		return nil, err
	}

	result := make([]MachineType, 0, len(products.Products))
	for _, product := range products.Products {
		product.AvailableMilliCpu = product.CPU*1000 - CalculateSystemReservedCpuMillicores(product.CPU)
		product.AvailableMemoryGB = product.MemGB - CalculateSystemReservedMemoryInGB(product.MemGB, imageStreaming)
		if IsGPUAcceleratedInstanceType(product.Name) {
			product.GPU, product.GPUType = getGPUsFromGPUAcceleratedInstanceType(product.Name)
			gpuAccPrice := getGPUAccPrice(product.GPUType, gpuAccsForZoneWithPrices)
			if gpuAccPrice < 0.0 {
				klog.Warningf("Skipping %s; cannot get gpu accelerator price for %s", product.Name, product.GPUType)
				continue
			}
			product.OnDemandPrice += gpuAccPrice * float64(product.GPU)
		}
		result = append(result, product)
	}

	return result, nil
}

func getMachineTypesForFamily(family string, allMachineTypes []MachineType) []MachineType {
	var result []MachineType
	for _, mt := range allMachineTypes {
		if strings.HasPrefix(mt.Name, family) {
			result = append(result, mt)
		}
	}
	return result
}

func LoadGCPGPUData(region string) ([]GPUPricing, error) {
	filePath := "data/" + "gpu_" + region + ".json"
	gpuPricingContent, err := fs.ReadFile(filePath)
	if err != nil {
		klog.Errorf("Cannot read GPU data from %s: %s", filePath, err)
		return nil, err
	}
	var gpuPricing []GPUPricing
	err = json.Unmarshal(gpuPricingContent, &gpuPricing)
	if err != nil {
		return nil, err
	}
	return gpuPricing, nil
}

// Invoked to check if N1 VM with specified cpu count and memory size is supported for GPU sku and count.
// nolint:cyclop
func isN1VMSupportedForGPU(zone, gpuSku string, gpuCount, vmCpu int, vmMemory float64) bool {
	switch gpuSku {
	case "T4": // https://cloud.google.com/compute/docs/gpus#t4-gpus
		switch gpuCount {
		case 1:
			return (vmCpu <= 48) && (vmMemory <= 312)
		case 2:
			return (vmCpu <= 48) && (vmMemory <= 312)
		case 4:
			return (vmCpu <= 96) && (vmMemory <= 624)
		}
	case "P4": // https://cloud.google.com/compute/docs/gpus#p4-gpus
		switch gpuCount {
		case 1:
			return (vmCpu <= 24) && (vmMemory <= 156)
		case 2:
			return (vmCpu <= 48) && (vmMemory <= 312)
		case 4:
			return (vmCpu <= 96) && (vmMemory <= 624)
		}
	case "V100": // https://cloud.google.com/compute/docs/gpus#v100-gpus
		switch gpuCount {
		case 1:
			return (vmCpu <= 12) && (vmMemory <= 78)
		case 2:
			return (vmCpu <= 24) && (vmMemory <= 156)
		case 4:
			return (vmCpu <= 48) && (vmMemory <= 312)
		case 8:
			return (vmCpu <= 96) && (vmMemory <= 624)
		}
	case "P100": // https://cloud.google.com/compute/docs/gpus#p100-gpus
		switch gpuCount {
		case 1:
			return (vmCpu <= 16) && (vmMemory <= 104)
		case 2:
			return (vmCpu <= 32) && (vmMemory <= 208)
		case 4:
			if (zone == "us-east1-c") || (zone == "europe-west1-d") || (zone == "europe-west1-b") {
				return (vmCpu <= 64) && (vmMemory <= 208)
			}
			return (vmCpu <= 96) && (vmMemory <= 624)
		}
	default:
		klog.Warningf("Unrecognized gpu sku %s", gpuSku)
	}
	return false
}

func createN1MachineTypesWithGpu(
	machineTypes []MachineType, gpuAccs []*GPUAccelerator, zone string,
) []MachineType {
	var result []MachineType
	for _, acc := range gpuAccs {
		accSKU := strings.ToUpper(acc.SKU)
		if accSKU == "A100" || accSKU == "H100" || accSKU == "H200" || accSKU == "L4" || accSKU == "RTX-6000" {
			// A100 cannot be attached to n1 machine family; it is only used in a2- machine family
			// H100 and H200 cannot be attached to n1 machine family; only used in a3- machine family
			// L4 cannot be attached to n1 machine family; it is only used in g2- machine family
			// RTX-6000 cannot be attached to n1 machine family; it is only used in g4- machine family
			continue
		}
		var gpus []int32
		switch acc.MaxGpu {
		case 1:
			gpus = []int32{1}
		case 2:
			gpus = []int32{1, 2}
		case 4:
			gpus = []int32{1, 2, 4}
		case 8:
			gpus = []int32{1, 2, 4, 8}
		case 16:
			gpus = []int32{1, 2, 4, 16}
		}

		for _, gpu := range gpus {
			for _, mt := range machineTypes {
				gpuMt := mt
				gpuMt.GPU = int(gpu)
				gpuMt.GPUType = strings.ToUpper(acc.Name)
				if !isN1VMSupportedForGPU(zone, accSKU, gpuMt.GPU, mt.CPU, mt.MemGB) {
					continue
				}
				klog.V(3).Infof("Adding %v with %v %v GPUs (SKU %v) in zone %s ($%v ea., $%v total, new price $%v)",
					gpuMt.Name,
					gpuMt.GPU,
					acc.Name,
					acc.SKU,
					zone,
					acc.Pricing.GetPriceAsFloat64(),
					acc.Pricing.GetPriceAsFloat64()*float64(gpu),
					gpuMt.OnDemandPrice+acc.Pricing.GetPriceAsFloat64()*float64(gpu))
				gpuMt.OnDemandPrice = mt.OnDemandPrice + (acc.Pricing.GetPriceAsFloat64() * float64(gpu))
				result = append(result, gpuMt)
			}
		}
	}
	klog.V(2).Infof("Added %d machine types with GPU accelerators in zone %s.", len(result), zone)
	return result
}

func CalculateSystemReservedCpuMillicores(cpu int) int {
	// For CPU resources, GKE reserves:
	// 6% of the first core
	// 1% of the next core (up to 2 cores)
	// 0.5% of the next 2 cores (up to 4 cores)
	// 0.25% of any cores above 4 cores
	// source: https://learnk8s.io/allocatable-resources
	// primary source: https://cloud.google.com/kubernetes-engine/docs/concepts/cluster-architecture#memory_cpu
	switch cpu {
	case 1:
		return 60
	case 2:
		return 70
	case 3:
		return 75
	case 4:
		return 80
	default:
		millicores := float64(cpu-4) * 2.5
		return 80 + int(math.Ceil(millicores))
	}
}

const minKubeletReserved = 255. / 1024

func kubeletReserved(memGB float64, imageStreaming bool) float64 {
	// For kubelet, GKE reserves the following:
	// 255 MiB of memory for machines with less than 1 GB of memory
	// 25% of the first 4GB of memory
	// 20% of the next 4GB of memory (up to 8GB)
	// 10% of the next 8GB of memory (up to 16GB)
	// 6% of the next 112GB of memory (up to 128GB)
	// 2% of any memory above 128GB
	// AND:
	// OS reserved = 100 Mb
	// Eviction threshold = 100 Mb
	// source: https://learnk8s.io/allocatable-resources
	if memGB < 1 {
		return minKubeletReserved
	} else {
		upTo4 := math.Min(memGB, 4)
		upTo8 := math.Max(math.Min(memGB-4, 4), 0)
		upTo16 := math.Max(math.Min(memGB-8, 8), 0)
		upTo128 := math.Max(math.Min(memGB-16, 112), 0)
		above128 := math.Max(memGB-128, 0)
		if imageStreaming {
			// https://cloud.google.com/kubernetes-engine/docs/how-to/image-streaming#memory_reservation_for
			return upTo4*0.26 + upTo8*0.208 + upTo16*0.104 + upTo128*0.0624 + above128*0.0208
		}
		return upTo4*0.25 + upTo8*0.2 + upTo16*0.1 + upTo128*0.06 + above128*0.02
	}
}

const evictionThresholdGB = 100. / 1024
const osReservedGB = 100. / 1024

func CalculateSystemReservedMemoryInGB(memGB float64, imageStreaming bool) float64 {
	return evictionThresholdGB + osReservedGB + kubeletReserved(memGB, imageStreaming)
}

// Machine types with an automatic fixed number of local ssd disks attached.
// See https://docs.cloud.google.com/compute/docs/disks/local-ssd#lssd_disks_fixed
var fixedLocalSsdCount = map[string]int32{
	"c4-standard-4-lssd":   1,
	"c4-highmem-4-lssd":    1,
	"c4-standard-8-lssd":   1,
	"c4-highmem-8-lssd":    1,
	"c4-standard-16-lssd":  2,
	"c4-highmem-16-lssd":   2,
	"c4-standard-24-lssd":  4,
	"c4-highmem-24-lssd":   4,
	"c4-standard-32-lssd":  5,
	"c4-highmem-32-lssd":   5,
	"c4-standard-48-lssd":  8,
	"c4-highmem-48-lssd":   8,
	"c4-standard-96-lssd":  16,
	"c4-highmem-96-lssd":   16,
	"c4-standard-144-lssd": 24,
	"c4-highmem-144-lssd":  24,
	"c4-standard-192-lssd": 32,
	"c4-highmem-192-lssd":  32,
	"c4-standard-288-lssd": 48,
	"c4-highmem-288-lssd":  48,

	"c4a-standard-4-lssd":  1,
	"c4a-highmem-4-lssd":   1,
	"c4a-standard-8-lssd":  2,
	"c4a-highmem-8-lssd":   2,
	"c4a-standard-16-lssd": 4,
	"c4a-highmem-16-lssd":  4,
	"c4a-standard-32-lssd": 6,
	"c4a-highmem-32-lssd":  6,
	"c4a-standard-48-lssd": 10,
	"c4a-highmem-48-lssd":  10,
	"c4a-standard-64-lssd": 14,
	"c4a-highmem-64-lssd":  14,
	"c4a-standard-72-lssd": 16,
	"c4a-highmem-72-lssd":  16,

	"c4d-standard-8-lssd":   1,
	"c4d-highmem-8-lssd":    1,
	"c4d-standard-16-lssd":  1,
	"c4d-highmem-16-lssd":   1,
	"c4d-standard-32-lssd":  2,
	"c4d-highmem-32-lssd":   2,
	"c4d-standard-48-lssd":  4,
	"c4d-highmem-48-lssd":   4,
	"c4d-standard-64-lssd":  6,
	"c4d-highmem-64-lssd":   6,
	"c4d-standard-96-lssd":  8,
	"c4d-highmem-96-lssd":   8,
	"c4d-standard-192-lssd": 16,
	"c4d-highmem-192-lssd":  16,
	"c4d-standard-384-lssd": 32,
	"c4d-highmem-384-lssd":  32,

	"c3-standard-4-lssd":   1,
	"c3-standard-8-lssd":   2,
	"c3-standard-22-lssd":  4,
	"c3-standard-44-lssd":  8,
	"c3-standard-88-lssd":  16,
	"c3-standard-176-lssd": 32,

	"c3d-standard-8-lssd":   1,
	"c3d-highmem-8-lssd":    1,
	"c3d-standard-16-lssd":  1,
	"c3d-highmem-16-lssd":   1,
	"c3d-standard-30-lssd":  2,
	"c3d-highmem-30-lssd":   2,
	"c3d-standard-60-lssd":  4,
	"c3d-highmem-60-lssd":   4,
	"c3d-standard-90-lssd":  8,
	"c3d-highmem-90-lssd":   8,
	"c3d-standard-180-lssd": 16,
	"c3d-highmem-180-lssd":  16,
	"c3d-standard-360-lssd": 32,
	"c3d-highmem-360-lssd":  32,

	"a3-ultragpu-8g": 32,
	"a3-megagpu-8g":  16,
	"a3-highgpu-1g":  2,
	"a3-highgpu-2g":  4,
	"a3-highgpu-4g":  8,
	"a3-highgpu-8g":  16,
	"a3-edgegpu-8g":  16,

	"a2-ultragpu-1g": 1,
	"a2-ultragpu-2g": 2,
	"a2-ultragpu-4g": 4,
	"a2-ultragpu-8g": 8,

	"z3-highmem-8-highlssd":       1,
	"z3-highmem-14-standardlssd":  1,
	"z3-highmem-16-highlssd":      2,
	"z3-highmem-22-standardlssd":  2,
	"z3-highmem-22-highlssd":      3,
	"z3-highmem-44-standardlssd":  3,
	"z3-highmem-32-highlssd":      4,
	"z3-highmem-44-highlssd":      6,
	"z3-highmem-88-standardlssd":  6,
	"z3-highmem-88-highlssd":      12,
	"z3-highmem-176-standardlssd": 12,
}
