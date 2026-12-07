// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"testing"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/elotl-luna/elotl-luna/pkg/luna"
	"github.com/stretchr/testify/require"
)

const (
	// Node type that doesn't support spot
	noSpotNodeTypeName  = "nodetype.nospot"
	noSpotNodeTypePrice = 1.0
	// Node type that support spot
	spotNodeTypeName  = "nodetype.spot"
	spotNodeTypePrice = 2.0
)

func testFindLowestPriceNodeTypeDiscount(
	t *testing.T,
	onDemandDiscount float64,
	spotDiscount float64,
	spotConsidered bool,
	spotRequired bool,
	expectedNodeTypeName string,
	expectedPrice float64,
	expectedPricing cloudprovider.Pricing,
) {
	var (
		nodeTypes = []cloudprovider.NodeType{
			cloudprovider.NodeType{
				Name:          noSpotNodeTypeName,
				OnDemandPrice: noSpotNodeTypePrice,
			},
			cloudprovider.NodeType{
				Name:          spotNodeTypeName,
				OnDemandPrice: spotNodeTypePrice,
				SpotSupported: true,
			},
		}
		nm = &NodeManager{
			mode:                         luna.BinPackingMode,
			store:                        NewFakeStore(t, nil),
			spotPriceRatioEstimate:       0.5,
			onDemandPriceDiscountPercent: luna.DiscountPercent(onDemandDiscount),
			spotPriceDiscountPercent:     luna.DiscountPercent(spotDiscount),
		}
		result, price, pricing, _ = nm.findLowestPriceShape(
			nodeTypes,
			spotConsidered, // Spot considered
			spotRequired,   // Spot required
			0,              // maxCost
			&NodeTypeFilter{
				archFilter: luna.ArchFilterAny,
			},
			ShapeProvisioningMsg,
		)
	)

	require.NotNil(t, result)
	require.Equal(t, expectedNodeTypeName, result.Name)
	require.Equal(t, expectedPricing, pricing)
	require.Equal(t, expectedPrice, price)
}

func TestFindLowestPriceNodeTypeDiscount(t *testing.T) {
	// Use spot when spot price < on-demand price
	testFindLowestPriceNodeTypeDiscount(
		t,
		0,
		50,
		true,  // consider spot
		false, // spot required
		spotNodeTypeName,
		spotNodeTypePrice/4, // 50% * 50% = 75% discount
		cloudprovider.PricingSpot,
	)

	// Use spot when spot price < on-demand price
	testFindLowestPriceNodeTypeDiscount(
		t,
		20,
		50,
		true,  // consider spot
		false, // spot required
		spotNodeTypeName,
		spotNodeTypePrice/4, // 50% * 50% = 75% discount
		cloudprovider.PricingSpot,
	)

	// Use on-demand when on-demand price < spot price
	testFindLowestPriceNodeTypeDiscount(
		t,
		75,
		0,
		true,  // consider spot
		false, // spot not required
		noSpotNodeTypeName,
		noSpotNodeTypePrice/4, // 75% discount
		cloudprovider.PricingOnDemand,
	)

	// Use spot when required, even when on-demand price < spot price
	testFindLowestPriceNodeTypeDiscount(
		t,
		75,
		0,
		true, // consider spot
		true, // spot required
		spotNodeTypeName,
		spotNodeTypePrice/2, // spot ratio is 0.5
		cloudprovider.PricingSpot,
	)

	// Spot not considered
	testFindLowestPriceNodeTypeDiscount(
		t,
		50,
		50,
		false, // consider spot
		false, // spot not required
		noSpotNodeTypeName,
		noSpotNodeTypePrice/2,
		cloudprovider.PricingOnDemand,
	)

	// Use on-demand when on-demand price == spot price
	testFindLowestPriceNodeTypeDiscount(
		t,
		75,
		50,
		true,  // consider spot
		false, // spot not required
		noSpotNodeTypeName,
		noSpotNodeTypePrice/4, // 75% discount
		cloudprovider.PricingOnDemand,
	)
}
