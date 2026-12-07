// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package luna

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

type DiscountPercent float64

func NewDiscountPercent(percent float64) DiscountPercent {
	if percent < 0.0 || percent >= 100.0 {
		panic("percent discount must be between 0 and 100.0")
	}
	return DiscountPercent(percent)
}

func (d DiscountPercent) CalculatePrice(orig float64) float64 {
	return (100 - float64(d)) * orig / 100
}

func (d DiscountPercent) String() string {
	return strings.TrimRight(
		strings.TrimRight(
			fmt.Sprintf("%.15f", float64(d)),
			"0",
		), ".",
	) + "%"
}

func (d *DiscountPercent) UnmarshalYAML(value *yaml.Node) error {
	var discount float64
	if err := value.Decode(&discount); err != nil {
		return err
	}

	if discount < 0 {
		return fmt.Errorf("discount percent must be positive: %f", discount)
	}

	if discount >= 100 {
		return fmt.Errorf("discount percent must be less than 100: %f", discount)
	}

	*d = NewDiscountPercent(discount)
	return nil
}
