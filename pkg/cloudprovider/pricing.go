// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package cloudprovider

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

type Pricing string

const (
	PricingOnDemand     Pricing = "on-demand"
	PricingSpotOnDemand Pricing = "spot,on-demand"
	PricingSpot         Pricing = "spot"
)

var validPricings = map[string]Pricing{
	"":                          PricingOnDemand,
	string(PricingOnDemand):     PricingOnDemand,
	string(PricingSpotOnDemand): PricingSpotOnDemand,
	string(PricingSpot):         PricingSpot,
}

// Node pricing object. If empty we assume on-demand.
// "on-demand" means use only on-demand
// "spot,on-demand" means prefer spot and fall back to on-demand.
// "spot" means use only spot.
func NewPricing(s string) (p Pricing, err error) {
	var x, ok = validPricings[s]
	if !ok {
		err = fmt.Errorf("invalid node pricing: %s", s)
	} else {
		p = x
	}
	return
}

func (p *Pricing) UnmarshalYAML(value *yaml.Node) error {
	var s string
	if err := value.Decode(&s); err != nil {
		return err
	}
	var pricing, err = NewPricing(s)
	if err == nil {
		*p = pricing
	}
	return err
}

func (n *Pricing) String() string {
	return string(*n)
}

func (n *Pricing) OnDemand() bool {
	return (*n == PricingOnDemand || *n == PricingSpotOnDemand)
}

func (n *Pricing) Spot() bool {
	return (*n == PricingSpot || *n == PricingSpotOnDemand)
}

func (n *Pricing) SpotRequired() bool {
	return *n == PricingSpot
}
