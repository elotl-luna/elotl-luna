// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestExtractInstanceId(t *testing.T) {
	testData := []struct {
		inputProviderId    string
		expectedInstanceId string
		errorExpected      bool
	}{
		{"aws:///eu-west-3a/i-03b04118a32bd8788", "i-03b04118a32bd8788", false},
		{"", "", true},
	}

	for _, data := range testData {
		instanceId, err := extractInstanceId(data.inputProviderId)

		assert.Equal(t, data.errorExpected, err != nil, "Error shouldn't be thrown.")
		assert.Equal(t, data.expectedInstanceId, instanceId, "Expected to return instance id.")
	}
}

func TestIsArmInstanceType(t *testing.T) {
	assert.True(t, isArmInstanceType("a1.large"))
	assert.False(t, isArmInstanceType("g4dn.16xlarge"))
}
