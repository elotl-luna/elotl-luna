// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package oci

import (
	"embed"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"

	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/klog/v2"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
)

//go:embed data
var fs embed.FS

const (
	StandardShapeFile  string = "data/oci_standard.json"
	FlexibleShapeFile  string = "data/oci_flexible.json"
	GPUShapeFile       string = "data/oci_gpu.json"
	PriceFile          string = "data/oci_price.json"
	K8sMaxPodsPerNode  uint   = 110
	DefaultPodsPerNode uint   = 31
)

var (
	standardShapes    []ComputeShapeOCI
	standardShapesMap map[string]ComputeShapeOCI
	flexibleShapes    []FlexibleShape
	pricingMap        map[SeriesType]SeriesPricing
	// This is required to determine the processor type of the shapes
	// from the `cloudprovider.NodeType` since the information is "lost"
	// during conversion.
	processorTypes map[string]ProcessorType
)

type ProcessorType string

const (
	ProcessorTypeARM_A1 ProcessorType = "ARM_A1"
	ProcessorTypeARM_A2 ProcessorType = "ARM_A2"
	ProcessorTypeAMD    ProcessorType = "AMD"
	ProcessorTypeIntel  ProcessorType = "Intel"
)

type ComputeShapeOCI struct {
	Shape        string        `json:"Shape"`
	Processor    ProcessorType `json:"Processor"`
	Series       SeriesType    `json:"Series"`
	OCPU         int           `json:"OCPU"`
	Memory       int           `json:"Memory"`
	IsFlex       bool          `json:"IsFlex"`
	GPU          int           `json:"GPU,omitempty"`
	MaxVNICs     uint          `json:"Max VNICs Total: Linux"`
	nodePoolName string
	cpu          int
	pricePerHour float64
	gpuSku       string
}

// OCI flex maxVNICs scales with ocpu, w/min of 2 VNICs and max of 24 VNICs
func getFlexMaxVNICs(ocpu uint) uint {
	maxVNICs := ocpu
	if maxVNICs > 24 {
		maxVNICs = 24
	} else if maxVNICs == 1 {
		maxVNICs = 2
	}
	return maxVNICs
}

func GetMaxVNICs(shapeName string, ocpu float32) uint {
	if standardVal, standardOk := standardShapesMap[shapeName]; standardOk {
		return standardVal.MaxVNICs
	}
	return getFlexMaxVNICs(uint(ocpu))
}

func NewComputeShapeFromFlex(shape FlexibleShape, requiredvCpu, requiredMemory int) ComputeShapeOCI {
	minVcpu := ocpuToVcpu(shape.MinOCPU, shape.Processor)
	ocpu := vcpuToOcpu(max(requiredvCpu, minVcpu), shape.Processor)
	cpu := ocpuToVcpu(ocpu, shape.Processor)

	// From experimentation: A2 processor requires memGB >= 2*ocpu; other processors require memGB >= ocpu.
	memory := max(requiredMemory, shape.MinMemory)
	if shape.Processor == ProcessorTypeARM_A2 {
		if memory < (ocpu * 2) {
			memory = 2 * ocpu
		}
	} else if memory < ocpu {
		memory = ocpu
	}

	maxVNICs := getFlexMaxVNICs(uint(ocpu))
	pricePerHour := getPricePerHour(shape.Series, ocpu, memory, 0) // No flex w/gpu
	newComputeShape := ComputeShapeOCI{
		nodePoolName: fmt.Sprintf("%s.%d.%d", shape.Shape, cpu, memory),
		Shape:        shape.Shape,
		Processor:    shape.Processor,
		Series:       shape.Series,
		Memory:       memory,
		OCPU:         ocpu,
		IsFlex:       true,
		MaxVNICs:     maxVNICs,
		cpu:          cpu,
		pricePerHour: pricePerHour,
		gpuSku:       shape.gpuSku,
	}
	klog.V(4).Infof("NewComputeShapeFromFlex returning %+v", newComputeShape)
	return newComputeShape
}

func NewComputeShapeFromStandard(shape ComputeShapeOCI) ComputeShapeOCI {
	cpu := ocpuToVcpu(shape.OCPU, shape.Processor)
	pricePerHour := getPricePerHour(shape.Series, shape.OCPU, shape.Memory, shape.GPU)
	newComputeShape := ComputeShapeOCI{
		Shape:        shape.Shape,
		Processor:    shape.Processor,
		Series:       shape.Series,
		OCPU:         shape.OCPU,
		Memory:       shape.Memory,
		GPU:          shape.GPU,
		IsFlex:       false,
		MaxVNICs:     shape.MaxVNICs,
		nodePoolName: fmt.Sprintf("%s.%d.%d", shape.Shape, cpu, shape.Memory),
		cpu:          cpu,
		pricePerHour: pricePerHour,
		gpuSku:       shape.gpuSku,
	}
	klog.V(4).Infof("NewComputeShapeFromStandard returning %+v", newComputeShape)
	return newComputeShape
}

func getPricePerHour(series SeriesType, ocpu, memory, gpu int) float64 {
	// OCI's pricing is linear to the number of OCPUs and Gbs of memory and same across regions.
	// Each series has a different pricing
	// See https://www.oracle.com/cloud/price-list.html#compute-vm and https://www.oracle.com/cloud/pricing/
	pricingInfo := pricingMap[series]
	pricePerHour := float64(ocpu)*pricingInfo.PricePerOCPU + float64(memory)*pricingInfo.PricePerGb
	gpuPrice := float64(gpu) * pricingInfo.PricePerGPU // should be zero for non-gpu instance types
	klog.V(4).Infof(
		"For series=%s, ocpu=%d, memory=%d, gpu=%d, PricePerOCPU=%f, PricePerGb=%f, PricePerGPU=%f: pricePerHour=%f, gpuPrice=%f",
		series, ocpu, memory, gpu, pricingInfo.PricePerOCPU, pricingInfo.PricePerGb, pricingInfo.PricePerGPU, pricePerHour, gpuPrice)

	if gpuPrice > 0 {
		// OCI's gpu price already includes the cpu and memory price
		return gpuPrice
	}

	return pricePerHour
}

func getGpuSkuFromSeries(gpu int, series string) string {
	if gpu > 0 {
		return strings.ToUpper(series[strings.LastIndex(series, " ")+1:])
	} else {
		return ""
	}
}

// Spot is supported on all shapes except VM.Standard.E2.1.Micro
func isSpotSupported(shape string) bool {
	return shape != "VM.Standard.E2.1.Micro"
}

func (s *ComputeShapeOCI) architecture() cloudprovider.Architecture {
	if isARMProcessor(s.Processor) {
		return cloudprovider.Arm64Architecture
	} else {
		return cloudprovider.Amd64Architecture
	}
}

func (shape *ComputeShapeOCI) NodeType(clusterId string) cloudprovider.NodeType {
	memGB := float64(shape.Memory)
	OCISysReservedMemoryGB := CalculateSystemReservedMemoryInGB(memGB)
	OCISysReservedMilliCpu := CalculateSystemReservedCpuMillicores(shape.cpu)
	return cloudprovider.NodeType{
		Name:              shape.Shape,
		PoolName:          shape.nodePoolName,
		Architecture:      shape.architecture(),
		Cpu:               shape.cpu,
		Memory:            memGB,
		Gpu:               shape.GPU,
		AvailableMilliCpu: shape.cpu*1000 - OCISysReservedMilliCpu,
		AvailableMemoryGB: memGB - OCISysReservedMemoryGB,
		OnDemandPrice:     shape.pricePerHour,
		SpotSupported:     isSpotSupported(shape.Shape),
		GpuType:           shape.gpuSku,
		SubnetLocations:   clusterId, // Treat OKE cluster as having single subnet wrt free addresses out backoff
	}
}

type FlexibleShape struct {
	ComputeShapeOCI
	Shape     string `json:"Shape"`
	MinOCPU   int    `json:"Min_OCPU"`
	MaxOCPU   int    `json:"Max_OCPU"`
	MinMemory int    `json:"Min_Memory"`
	MaxMemory int    `json:"Max_Memory"`
}

func (shape *ComputeShapeOCI) MCpu() int64 {
	return 1000 * int64(ocpuToVcpu(shape.OCPU, shape.Processor))
}

func (shape *ComputeShapeOCI) MemoryGB() float64 {
	return float64(shape.Memory)
}

func (shape *FlexibleShape) MCpu() int64 {
	return 1000 * int64(ocpuToVcpu(shape.MaxOCPU, shape.Processor))
}

func (shape *FlexibleShape) MemoryGB() float64 {
	return float64(shape.MaxMemory)
}

type SeriesType string
type SeriesPricing struct {
	Series       SeriesType `json:"Series"`
	PricePerOCPU float64    `json:"Price/OCPU"`
	PricePerGb   float64    `json:"Price/Gb"`
	PricePerGPU  float64    `json:"Price/GPU"`
}

func LoadOciComputeData() error {
	standardShapeContent, err := fs.ReadFile(StandardShapeFile)
	if err != nil {
		klog.Errorf("cannot read %s due to %s", StandardShapeFile, err)
		return err
	}
	err = json.Unmarshal(standardShapeContent, &standardShapes)
	if err != nil {
		return err
	}

	flexibleShapeContent, err := fs.ReadFile(FlexibleShapeFile)
	if err != nil {
		klog.Errorf("cannot read %s due to %s", StandardShapeFile, err)
		return err
	}
	err = json.Unmarshal(flexibleShapeContent, &flexibleShapes)
	if err != nil {
		return err
	}

	gpuShapeContent, err := fs.ReadFile(GPUShapeFile)
	if err != nil {
		klog.Errorf("cannot read %s due to %s", GPUShapeFile, err)
		return err
	}
	var gpuShapes []ComputeShapeOCI
	err = json.Unmarshal(gpuShapeContent, &gpuShapes)
	if err != nil {
		return err
	}
	standardShapes = append(standardShapes, gpuShapes...)

	standardShapesMap = make(map[string]ComputeShapeOCI, len(standardShapes))
	processorTypes = make(
		map[string]ProcessorType,
		len(standardShapes)+len(flexibleShapes),
	)
	for _, shape := range standardShapes {
		standardShapesMap[shape.Shape] = shape
		processorTypes[shape.Shape] = shape.Processor
	}
	for _, shape := range flexibleShapes {
		processorTypes[shape.Shape] = shape.Processor
	}

	priceContent, err := fs.ReadFile(PriceFile)
	if err != nil {
		klog.Errorf("cannot read %s due to %s", StandardShapeFile, err)
		return err
	}
	seriesPricing := []SeriesPricing{}
	err = json.Unmarshal(priceContent, &seriesPricing)
	if err != nil {
		return err
	}

	pricingMap = make(map[SeriesType]SeriesPricing)
	for _, pricing := range seriesPricing {
		pricingMap[pricing.Series] = pricing
	}

	return nil
}

func ocpuToVcpu(ocpu int, processor ProcessorType) int {
	// For AMD, Intel, and ARM_A2  processors, 1 OCPU equals 2 vCPU
	// For ARM_A1 processors, 1 OCPU is 1 vCPU
	// See https://docs.oracle.com/en-us/iaas/Content/Compute/References/computeshapes.htm

	switch processor {
	case ProcessorTypeAMD, ProcessorTypeIntel, ProcessorTypeARM_A2:
		return 2 * ocpu
	case ProcessorTypeARM_A1:
		return ocpu
	default:
		panic("unsupported processor " + processor)
	}
}

func vcpuToOcpu(vcpu int, processor ProcessorType) int {
	switch processor {
	case ProcessorTypeAMD, ProcessorTypeIntel, ProcessorTypeARM_A2:
		return (vcpu + 1) / 2
	case ProcessorTypeARM_A1:
		return vcpu
	default:
		panic("unsupported processor " + processor)
	}
}

func max(x, y int) int {
	if x > y {
		return x
	}
	return y
}

func instanceFamily(shape string) string {
	return strings.TrimPrefix(shape[:strings.LastIndex(shape, ".")], "VM.")
}

func getMaxPodsPerNode(setMaxPodsPerNodeFromVNICs bool, maxVNICs, maxPodsPerNodeOption uint) uint {
	maxPodsPerNode := K8sMaxPodsPerNode
	if setMaxPodsPerNodeFromVNICs {
		maxPodsPerNode = (maxVNICs - 1) * 31
		if maxPodsPerNode > K8sMaxPodsPerNode {
			maxPodsPerNode = K8sMaxPodsPerNode
		}
		// If maxPodsPerNodeOption > 0, use its value to cap maxVNICs calculation
		// If maxPodsPerNodeOption == 0, use default value to cap maxVNICs calculation
		if maxPodsPerNodeOption > 0 && maxPodsPerNode > maxPodsPerNodeOption {
			maxPodsPerNode = maxPodsPerNodeOption
		} else if maxPodsPerNodeOption == 0 && maxPodsPerNode > DefaultPodsPerNode {
			maxPodsPerNode = DefaultPodsPerNode
		}
	}
	return maxPodsPerNode
}

func isARMProcessor(processor ProcessorType) bool {
	return processor == ProcessorTypeARM_A1 || processor == ProcessorTypeARM_A2
}

// Determines the lowest-cost instance type based on the minimum required cpu and memory.
func findInstanceTypes(
	match matchFunc,
	cpu *resource.Quantity,
	memory *resource.Quantity,
	setMaxPodsPerNodeFromVNICs bool,
	maxPodsPerNodeOption uint,
	isBinSelect bool,
) []ComputeShapeOCI {
	var shapes []ComputeShapeOCI

	for _, shape := range standardShapes {
		shape.gpuSku = getGpuSkuFromSeries(shape.GPU, string(shape.Series))
		newComputeShape := NewComputeShapeFromStandard(shape)
		maxPodsPerNode := getMaxPodsPerNode(setMaxPodsPerNodeFromVNICs, newComputeShape.MaxVNICs, maxPodsPerNodeOption)
		if match(newComputeShape.MCpu(), newComputeShape.MemoryGB(), int64(shape.GPU), maxPodsPerNode, isSpotSupported(shape.Shape), shape.Shape,
			instanceFamily(shape.Shape), shape.gpuSku) {
			shapes = append(shapes, newComputeShape)
		}
	}

	var (
		rcpu         = int(cpu.Value())
		rcpuMilli    = int(cpu.MilliValue())
		rmemoryFloat = float64(memory.Value()) / (1024 * 1024 * 1024)
		rmemory      = int(math.Ceil(rmemoryFloat))
	)
	for _, shape := range flexibleShapes {
		shape.gpuSku = getGpuSkuFromSeries(0, string(shape.Series)) // No flex w/gpu
		var newComputeShape ComputeShapeOCI
		if isBinSelect {
			// Specified flex shape should include both requested resources and system resources.
			updatedRcpu := int(math.Ceil(float64(rcpuMilli+CalculateSystemReservedCpuMillicores(rcpu)) / 1000.0))
			updatedRmemory := int(math.Ceil(rmemoryFloat + CalculateSystemReservedMemoryInGB(float64(rmemory))))
			newComputeShape = NewComputeShapeFromFlex(shape, updatedRcpu, updatedRmemory)
		} else {
			newComputeShape = NewComputeShapeFromFlex(shape, rcpu, rmemory)
		}
		maxPodsPerNode := getMaxPodsPerNode(setMaxPodsPerNodeFromVNICs, newComputeShape.MaxVNICs, maxPodsPerNodeOption)
		if match(newComputeShape.MCpu(), newComputeShape.MemoryGB(), int64(shape.GPU), maxPodsPerNode, isSpotSupported(shape.Shape), shape.Shape,
			instanceFamily(shape.Shape), shape.gpuSku) {
			shapes = append(shapes, newComputeShape)
		}
	}

	sort.SliceStable(shapes, func(i, j int) bool {
		return shapes[i].pricePerHour < shapes[j].pricePerHour
	})

	return shapes
}

// Reserved system resource information, for OKE images created June 2024 or later
// https://docs.oracle.com/en-us/iaas/Content/ContEng/Tasks/contengtroubleshooting_topic-node_issues.htm

func CalculateSystemReservedCpuMillicores(cpu int) int {
	switch cpu {
	case 1:
		return 60
	case 2:
		return 70
	case 3:
		return 80
	case 4:
		return 85
	case 5:
		return 90
	default:
		millicores := float64(cpu-5) * 2.5
		return 90 + int(math.Ceil(millicores))
	}
}

const evictionThresholdGB = 100. / 1024
const osReservedGB = 100. / 1024

func kubeletReserved(memGB float64) float64 {
	if memGB < 16 {
		return 1.0
	}
	if memGB < 128 {
		return 2.0
	}
	return 9.0 + ((memGB - 128) * (20. / 1024))
}

func CalculateSystemReservedMemoryInGB(memGB float64) float64 {
	return evictionThresholdGB + osReservedGB + kubeletReserved(memGB)
}

func init() {
	if err := LoadOciComputeData(); err != nil {
		// panic here to exit the process
		panic(err)
	}
}
