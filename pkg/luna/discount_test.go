// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package luna

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"gopkg.in/yaml.v3"
)

func TestDiscountPercent(t *testing.T) {
	var discount DiscountPercent
	err := yaml.Unmarshal([]byte(`0`), &discount)
	assert.NoError(t, err)
	assert.Equal(t, 100.0, discount.CalculatePrice(100))
	assert.Equal(t, 42.0, discount.CalculatePrice(42))
	assert.Equal(t, 3.0, discount.CalculatePrice(3))
	assert.Equal(t, "0%", discount.String())

	err = yaml.Unmarshal([]byte(`10`), &discount)
	assert.NoError(t, err)
	assert.Equal(t, 90.0, discount.CalculatePrice(100))
	assert.Equal(t, "10%", discount.String())

	err = yaml.Unmarshal([]byte(`50`), &discount)
	assert.NoError(t, err)
	assert.Equal(t, 50.0, discount.CalculatePrice(100))
	assert.Equal(t, 10.0, discount.CalculatePrice(20))
	assert.Equal(t, "50%", discount.String())

	err = yaml.Unmarshal([]byte(`90`), &discount)
	assert.NoError(t, err)
	assert.Equal(t, 10.0, discount.CalculatePrice(100))
	assert.Equal(t, "90%", discount.String())

	err = yaml.Unmarshal([]byte(`12.34`), &discount)
	assert.NoError(t, err)
	assert.Equal(t, 87.66, discount.CalculatePrice(100))
	assert.Equal(t, "12.34%", discount.String())
}

func TestDiscountPercentError(t *testing.T) {
	var discount DiscountPercent
	err := yaml.Unmarshal([]byte(`-0.01`), &discount)
	assert.Error(t, err)
	assert.ErrorContains(t, err, "discount percent must be positive:")

	err = yaml.Unmarshal([]byte(`100`), &discount)
	assert.Error(t, err)
	assert.ErrorContains(t, err, "discount percent must be less than 100:")
}
