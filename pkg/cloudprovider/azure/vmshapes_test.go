// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/to"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/compute/armcompute/v8"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/stretchr/testify/assert"
	"k8s.io/apimachinery/pkg/api/resource"
)

var (
	mockedInstances = getMockedInstances()
	mockedPrices    = getMockedRetailPricePageItems()
)

func TestIsShapeRestricted(t *testing.T) {
	assert.True(t, IsShapeRestricted("Standard_A0"), "expecting shape to be restricted")
	assert.True(t, IsShapeRestricted("Standard_E1ps_v7"), "expecting shape to be restricted")
	assert.False(t, IsShapeRestricted("Standard_E2ps_v7"), "expecting shape to not be restricted")
}

func TestIsSkuRestricted(t *testing.T) {
	skuWithVCPUs := func(name, vcpus string) armcompute.ResourceSKU {
		return armcompute.ResourceSKU{
			Name: to.Ptr(name),
			Capabilities: []*armcompute.ResourceSKUCapabilities{
				{Name: to.Ptr("vCPUsAvailable"), Value: to.Ptr(vcpus)},
			},
		}
	}
	assert.True(t, IsSkuRestricted(skuWithVCPUs("Standard_A0", "4")), "name list should restrict")
	assert.True(t, IsSkuRestricted(skuWithVCPUs("Standard_E1ps_v9", "1")), "1 vCPU should restrict")
	assert.False(t, IsSkuRestricted(skuWithVCPUs("Standard_E2ps_v7", "2")), "2 vCPUs should be allowed")
	assert.False(t, IsSkuRestricted(armcompute.ResourceSKU{Name: to.Ptr("Standard_X")}), "missing vCPU info should be allowed")
}

func TestFindInstanceTypesCapacity(t *testing.T) {
	t.Run("Shape not fulfilling requirements filtered out", func(t *testing.T) {
		provider := NewShapesProvider(mockedInstances, &mockedPrices)
		rcpu := resource.MustParse("100m")
		rmemory := resource.MustParse("2Gi")
		rgpu := resource.MustParse("0")
		req := &cloudprovider.NodeTypeRequirements{
			NodeTypeSpec: cloudprovider.NodeTypeSpec{
				Cpu:    &rcpu,
				Memory: &rmemory,
				GPU:    &rgpu,
			},
		}
		shapes := provider.FindInstanceTypesCapacity(req)

		assert.Equal(t, len(shapes), 2)
	})
}

func TestFindInstanceTypes(t *testing.T) {

	t.Run("Returned shapes are ordered by increasing price", func(t *testing.T) {
		provider := NewShapesProvider(mockedInstances, &mockedPrices)

		shapes := provider.FindInstanceTypes(2000, 2, 0, 1, 1, false)
		assert.Equal(t, len(shapes), 2, "expecting 2 entries in result")
		assert.True(t, shapes[0].unitPriceUSD < shapes[1].unitPriceUSD, "expecting result ordered by prices")
	})

	t.Run("Shape not fulfilling requirements filtered out", func(t *testing.T) {
		provider := NewShapesProvider(mockedInstances, &mockedPrices)

		shapes := provider.FindInstanceTypes(2000, 2, 0, 1, 1, false)

		assert.Equal(t, len(shapes), 2, "expecting 2 entries in result")
		assert.True(t, shapes[0].Name() != "Standard_H4", 1, "expecting not to find Standard_H4")
		assert.True(t, shapes[1].Name() != "Standard_H4", 1, "expecting not to find Standard_H4")

	})

	t.Run("Shape should fulfill spot requirement", func(t *testing.T) {
		provider := NewShapesProvider(mockedInstances, &mockedPrices)

		shapes := provider.FindInstanceTypes(2000, 2, 0, 1, 1, true)

		assert.Equal(t, len(shapes), 1, "expecting 1 entry in result")
		assert.True(t, shapes[0].Name() == "Standard_H24", 1, "expecting to find Standard_H24")

	})

	t.Run("Shape with no corresponding price filtered out", func(t *testing.T) {
		provider := NewShapesProvider(mockedInstances, &mockedPrices)

		shapes := provider.FindInstanceTypes(2000, 2, 0, 1, 1, false)

		assert.Equal(t, len(shapes), 2, "expecting 2 entries in result")
		assert.True(t, shapes[0].Name() != "Standard_H32", 1, "expecting not to find Standard_H32")
		assert.True(t, shapes[1].Name() != "Standard_H32", 1, "expecting not to find Standard_H32")

	})

	t.Run("Get Gpu Shape", func(t *testing.T) {
		provider := NewShapesProvider(mockedInstances, &mockedPrices)

		shapes := provider.FindInstanceTypes(2000, 2, 1, 1, 1, false)

		assert.Equal(t, len(shapes), 1, "expecting 1 entry in result")
		assert.True(t, shapes[0].Name() == "Standard_NC6", 1, "expecting to find Standard_NC6")

	})

	t.Run("Request too many pods per node", func(t *testing.T) {
		provider := NewShapesProvider(mockedInstances, &mockedPrices)

		shapes := provider.FindInstanceTypes(1000, 1, 0, 1, 111, false)

		assert.Equal(t, len(shapes), 0, "expecting no entry in result")

	})
}

func getMockedRetailPricePageItems() []RetailPricePageItem {
	priceItem1 := RetailPricePageItem{
		UnitPrice:  0.085,
		ArmSkuName: "Standard_H4",
	}
	// no matching shape in mocked instances
	priceItem2 := RetailPricePageItem{
		UnitPrice:  1.085,
		ArmSkuName: "Standard_H8",
	}
	priceItem3 := RetailPricePageItem{
		UnitPrice:  2.085,
		ArmSkuName: "Standard_H16p",
	}
	priceItem4 := RetailPricePageItem{
		UnitPrice:  3.085,
		ArmSkuName: "Standard_H24",
	}
	priceItem4a := RetailPricePageItem{
		UnitPrice:  2.085,
		ArmSkuName: "Standard_H24",
		SkuName:    "H24 Spot",
	}
	priceItem5 := RetailPricePageItem{
		UnitPrice:  4.000,
		ArmSkuName: "Standard_NC6",
	}

	priceItems := []RetailPricePageItem{
		priceItem1, priceItem2, priceItem3, priceItem4, priceItem4a, priceItem5,
	}
	return priceItems
}

func getMockedInstances() []armcompute.ResourceSKU {
	// not fitting search filter has price match in mocked prices
	capsList1 := make([]*armcompute.ResourceSKUCapabilities, 0, 2)
	capsCpu1 := &armcompute.ResourceSKUCapabilities{
		Name:  to.Ptr("vCPUsAvailable"),
		Value: to.Ptr("1"),
	}
	capsMem1 := &armcompute.ResourceSKUCapabilities{
		Name:  to.Ptr("MemoryGB"),
		Value: to.Ptr("2"),
	}
	capsList1 = append(capsList1, capsCpu1, capsMem1)

	sku1 := armcompute.ResourceSKU{
		Name:         to.Ptr("Standard_H4"),
		Capabilities: capsList1,
	}

	// fitting search filter has price match in mocked prices
	capsList2 := make([]*armcompute.ResourceSKUCapabilities, 0, 2)
	capsCpu2 := &armcompute.ResourceSKUCapabilities{
		Name:  to.Ptr("vCPUsAvailable"),
		Value: to.Ptr("4"),
	}
	capsMem2 := &armcompute.ResourceSKUCapabilities{
		Name:  to.Ptr("MemoryGB"),
		Value: to.Ptr("4"),
	}
	capsList2 = append(capsList2, capsCpu2, capsMem2)

	sku2 := armcompute.ResourceSKU{
		Name:         to.Ptr("Standard_H16p"),
		Capabilities: capsList2,
	}

	// fitting search filter has price match in mocked prices
	capsList3 := make([]*armcompute.ResourceSKUCapabilities, 0, 2)
	capsCpu3 := &armcompute.ResourceSKUCapabilities{
		Name:  to.Ptr("vCPUsAvailable"),
		Value: to.Ptr("4"),
	}
	capsMem3 := &armcompute.ResourceSKUCapabilities{
		Name:  to.Ptr("MemoryGB"),
		Value: to.Ptr("4"),
	}
	capsList3 = append(capsList3, capsCpu3, capsMem3)

	sku3 := armcompute.ResourceSKU{
		Name:         to.Ptr("Standard_H24"),
		Capabilities: capsList3,
	}

	// fitting search filter has no price match in mocked prices
	capsList4 := make([]*armcompute.ResourceSKUCapabilities, 0, 2)
	capsCpu4 := &armcompute.ResourceSKUCapabilities{
		Name:  to.Ptr("vCPUsAvailable"),
		Value: to.Ptr("8"),
	}
	capsMem4 := &armcompute.ResourceSKUCapabilities{
		Name:  to.Ptr("MemoryGB"),
		Value: to.Ptr("8"),
	}
	capsList4 = append(capsList4, capsCpu4, capsMem4)

	sku4 := armcompute.ResourceSKU{
		Name:         to.Ptr("Standard_H32"),
		Capabilities: capsList4,
	}

	capsList5 := make([]*armcompute.ResourceSKUCapabilities, 0, 3)
	capsCpu5 := &armcompute.ResourceSKUCapabilities{
		Name:  to.Ptr("vCPUsAvailable"),
		Value: to.Ptr("6"),
	}
	capsMem5 := &armcompute.ResourceSKUCapabilities{
		Name:  to.Ptr("MemoryGB"),
		Value: to.Ptr("56"),
	}
	capsGpu5 := &armcompute.ResourceSKUCapabilities{
		Name:  to.Ptr("GPUs"),
		Value: to.Ptr("1"),
	}
	capsList5 = append(capsList5, capsCpu5, capsMem5, capsGpu5)

	sku5 := armcompute.ResourceSKU{
		Name:         to.Ptr("Standard_NC6"),
		Capabilities: capsList5,
	}

	skus := []armcompute.ResourceSKU{
		sku1, sku2, sku3, sku4, sku5,
	}
	return skus
}
