// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/compute/armcompute/v8"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"k8s.io/klog/v2"
)

// Confidential shapes are special-purpose w/restricted quotas and some capability limitations.
func IsShapeConfidential(shapeName string) bool {
	// https://learn.microsoft.com/en-us/azure/confidential-computing/confidential-vm-overview
	return strings.HasPrefix(shapeName, "Standard_EC") || strings.HasPrefix(shapeName, "Standard_DC")
}

// restrictedShapes are VM sizes AKS does not allow for node pools.
// https://docs.microsoft.com/en-us/azure/aks/quotas-skus-regions
var restrictedShapes = map[string]struct{}{
	"Standard_A0":      {},
	"Standard_A1":      {},
	"Standard_A1_v2":   {},
	"Standard_B1ls":    {},
	"Standard_B1s":     {},
	"Standard_B1ms":    {},
	"Standard_F1":      {},
	"Standard_F1s":     {},
	"Standard_A2":      {},
	"Standard_D1":      {},
	"Standard_D1_v2":   {},
	"Standard_DS1":     {},
	"Standard_DS1_v2":  {},
	"Standard_E1ps_v7": {},
}

func IsShapeRestricted(shapeName string) bool {
	_, ok := restrictedShapes[shapeName]
	return ok
}

// AKS rejects VM sizes with fewer than 2 vCPUs (VMSizeRestrictedByAKS); see
// https://aka.ms/aks/restricted-skus. Check the vCPU count in addition to the
// fixed name list so newly introduced 1-vCPU SKUs are excluded too.
const minAKSVCPUs = 2

func IsSkuRestricted(sku armcompute.ResourceSKU) bool {
	if sku.Name != nil && IsShapeRestricted(*sku.Name) {
		return true
	}
	for _, skuCap := range sku.Capabilities {
		if skuCap.Name == nil || skuCap.Value == nil || *skuCap.Name != "vCPUsAvailable" {
			continue
		}
		vcpus, err := strconv.Atoi(*skuCap.Value)
		if err != nil {
			return false
		}
		return vcpus < minAKSVCPUs
	}
	return false
}

func isSpotSku(sku string) bool {
	return strings.HasSuffix(sku, "Spot")
}

type ShapesProvider struct {
	pricingMap map[string][]RetailPricePageItem
	shapeMap   map[string]ComputeShapeAzure
}

func NewShapesProvider(shapes []armcompute.ResourceSKU, pricingList *[]RetailPricePageItem) *ShapesProvider {
	skusWithPrices := make(map[string][]RetailPricePageItem)
	currentTime := time.Now()
	for _, price := range *pricingList {
		if price.EffectiveEndDate.IsZero() || price.EffectiveEndDate.After(currentTime) {
			skusWithPrices[price.ArmSkuName] = append(skusWithPrices[price.ArmSkuName], price)
		}
	}
	shapeMap := make(map[string]ComputeShapeAzure)
	for _, sku := range shapes {
		shape := BuildSkuShape(sku)
		shapeMap[*sku.Name] = shape
	}
	return &ShapesProvider{
		pricingMap: skusWithPrices,
		shapeMap:   shapeMap,
	}
}

// findInstanceTypesSpec returns shapes that fit requiredCpuMilli, requiredMemory, requiredGpu, & includeArmInstance.
func (sp *ShapesProvider) findInstanceTypesSpec(
	requiredCpuMilli, requiredMemory, requiredGpu, gpuSlices int, numPods uint,
) []ComputeShapeAzure {
	klog.V(4).Infof("findInstanceTypesSpec: required cpu: %v, memory: %v, gpu: %v, gpuSlices: %v, numpods: %v",
		requiredCpuMilli, requiredMemory, requiredGpu, gpuSlices, numPods)
	var fitShapes []ComputeShapeAzure
	for _, shape := range sp.shapeMap {
		useAvailableShape := false
		maxGPUs := 0 // 0 -> no maximum set
		if shape.IsSpecSatisfied(requiredCpuMilli, requiredMemory, requiredGpu, gpuSlices, maxGPUs,
			numPods, useAvailableShape) {
			fitShapes = append(fitShapes, shape)
		}
	}
	return fitShapes
}

// getFitShapesPrices returns fitShapes, along with their prices, in ascending on-demand price-sorted order.
func (sp *ShapesProvider) getFitShapesPrices(fitShapes []ComputeShapeAzure, spotRequired bool) []ComputeShapeAzure {
	fitShapesWithPrices := make([]ComputeShapeAzure, 0, len(fitShapes))
	for _, shape := range fitShapes {
		pricingInfo := sp.pricingMap[shape.shape]
		shapeWithPrice := shape
		// If len(pricingInfo) > 0, expected to have Linux on-demand price and optionally spot price.
		numPrices := len(pricingInfo)
		switch {
		case numPrices == 0:
			continue
		case numPrices > 2:
			klog.Warningf("Skipping shape %s since pricingInfo has unexpected length %v", shape.shape, numPrices)
			for pind, pinfo := range pricingInfo {
				klog.V(4).Infof("pricingInfo shape %s item %d is %v", shape.shape, pind, pinfo)
			}
			continue
		case numPrices == 1:
			if isSpotSku(pricingInfo[0].SkuName) {
				klog.Warningf("Skipping shape %s since unexpectedly only has spot pricingInfo %v", shape.shape, pricingInfo[0])
				continue
			}
			if spotRequired {
				klog.V(3).Infof("Skipping %s since spot required", shape.shape)
				continue
			}
			shapeWithPrice.unitPriceUSD = pricingInfo[0].UnitPrice
		case numPrices == 2:
			spot0 := isSpotSku(pricingInfo[0].SkuName)
			spot1 := isSpotSku(pricingInfo[1].SkuName)
			if spot0 == spot1 {
				klog.Warningf("Skipping shape %s since unexpectedly spot0==spot1=%v", shape.shape, spot0)
				continue
			}
			if spot0 {
				shapeWithPrice.unitPriceUSD = pricingInfo[1].UnitPrice
			} else {
				shapeWithPrice.unitPriceUSD = pricingInfo[0].UnitPrice
			}
			shapeWithPrice.spotSupported = true
		}
		if shapeWithPrice.unitPriceUSD == 0.0 {
			klog.Warningf("Skipping shape %s since it unexpectedly has unitPriceUSD==0.0", shape.shape)
			continue
		}
		fitShapesWithPrices = append(fitShapesWithPrices, shapeWithPrice)
	}

	sort.SliceStable(fitShapesWithPrices, func(i, j int) bool {
		return fitShapesWithPrices[i].unitPriceUSD < fitShapesWithPrices[j].unitPriceUSD
	})
	return fitShapesWithPrices
}

// FindInstanceTypes returns cost-sorted instance types that fit requiredCpuMilli, requiredMemory, requiredGpu, numPods, includeArmInstance, & spotRequired.
func (sp *ShapesProvider) FindInstanceTypes(
	requiredCpuMilli, requiredMemory, requiredGpu, gpuSlices int, numPods uint, spotRequired bool,
) []ComputeShapeAzure {
	fitShapes := sp.findInstanceTypesSpec(requiredCpuMilli, requiredMemory, requiredGpu, gpuSlices, numPods)
	return sp.getFitShapesPrices(fitShapes, spotRequired)
}

// findInstanceTypesCapacity returns instance types that fit NodeTypeSpec and pod configuration
func (sp *ShapesProvider) findInstanceTypesCapacity(
	req *cloudprovider.NodeTypeRequirements,
) []ComputeShapeAzure {
	reqCpuMilli := int(req.Cpu.MilliValue())
	reqMem := int(math.Ceil(float64(req.Memory.Value()) / cloudprovider.BytesPerGiga))
	reqGPU := int(req.GPU.Value())
	gpuSlices := req.GPUSlices
	reqPods := req.NumPods
	pc := req.PodConfiguration

	klog.V(4).Infof("findInstanceTypesCapacity: required cpu: %v, memory: %v, gpu: %v, gpuSlices: %v, numpods: %v",
		reqCpuMilli, reqMem, reqGPU, gpuSlices, reqPods)
	var fitShapes []ComputeShapeAzure
	for _, shape := range sp.shapeMap {
		maxGPUs := 0 // 0 -> no maximum set
		if pc != nil {
			if (reqGPU > 0) && !pc.IsGPUSkuConsidered(shape.gpuType) {
				klog.V(4).Infof("Skipping %s because it doesn't match GPU requirements", shape.instFamily)
				continue
			}
			maxGPUs = pc.MaxGPUs
		}
		useAvailableShape := true
		if shape.IsSpecSatisfied(reqCpuMilli, reqMem, reqGPU, gpuSlices, maxGPUs,
			reqPods, useAvailableShape) {
			fitShapes = append(fitShapes, shape)
		}
	}
	klog.V(4).Infof("%d node type(s) matched", len(fitShapes))
	return fitShapes
}

// FindInstanceTypesCapacity returns cost-sorted instance types that fit NodeTypeSpec and pod configuration
func (sp *ShapesProvider) FindInstanceTypesCapacity(
	req *cloudprovider.NodeTypeRequirements,
) []ComputeShapeAzure {
	fitShapes := sp.findInstanceTypesCapacity(req)
	return sp.getFitShapesPrices(fitShapes, req.SpotRequired())
}
