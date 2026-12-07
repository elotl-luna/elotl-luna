// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package luna

import (
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/stretchr/testify/assert"
)

func unmarshalYaml(input string) (ArchFilter, error) {
	var (
		a   ArchFilter
		err = yaml.Unmarshal([]byte(input), &a)
	)
	return a, err
}

func noErrorUnmarshalYaml(t *testing.T, input string, expected ArchFilter) {
	var a, err = unmarshalYaml(input)
	assert.NoError(t, err)
	assert.Equal(t, expected, a)
}

func TestArchFilterUnmarshalYaml(t *testing.T) {
	noErrorUnmarshalYaml(t, "amd64", ArchFilterAmd64Only)
	noErrorUnmarshalYaml(t, "arm64", ArchFilterArm64Only)
	noErrorUnmarshalYaml(t, "amd64|arm64", ArchFilterAmd64Default)
	noErrorUnmarshalYaml(t, "arm64|amd64", ArchFilterArm64Default)
	noErrorUnmarshalYaml(t, "amd64+arm64", ArchFilterAny)
}

func TestArchFilterMatches(t *testing.T) {
	// Matching cases
	assert.True(t, ArchFilterAmd64Only.Matches(
		cloudprovider.Amd64Architecture, "",
	))
	assert.True(t, ArchFilterAmd64Default.Matches(
		cloudprovider.Amd64Architecture, "",
	))

	assert.True(t, ArchFilterArm64Only.Matches(
		cloudprovider.Arm64Architecture, "",
	))
	assert.True(t, ArchFilterArm64Default.Matches(
		cloudprovider.Arm64Architecture, "",
	))

	assert.True(t, ArchFilterAny.Matches(
		cloudprovider.Amd64Architecture, "",
	))
	assert.True(t, ArchFilterAny.Matches(
		cloudprovider.Arm64Architecture, "",
	))

	// Non-matching cases
	assert.False(t, ArchFilterAmd64Only.Matches(
		cloudprovider.Arm64Architecture, "",
	))
	assert.False(t, ArchFilterAmd64Default.Matches(
		cloudprovider.Arm64Architecture, "",
	))

	assert.False(t, ArchFilterArm64Only.Matches(
		cloudprovider.Amd64Architecture, "",
	))
	assert.False(t, ArchFilterArm64Default.Matches(
		cloudprovider.Amd64Architecture, "",
	))
}

func TestArchFilterMatchesNodeSelector(t *testing.T) {
	// Matching cases
	assert.True(t, ArchFilterAmd64Only.Matches(
		cloudprovider.Amd64Architecture, "amd64",
	))
	assert.True(t, ArchFilterAmd64Default.Matches(
		cloudprovider.Amd64Architecture, "amd64",
	))
	assert.True(t, ArchFilterAny.Matches(
		cloudprovider.Amd64Architecture, "amd64",
	))

	assert.True(t, ArchFilterArm64Only.Matches(
		cloudprovider.Arm64Architecture, "arm64",
	))
	assert.True(t, ArchFilterArm64Default.Matches(
		cloudprovider.Arm64Architecture, "arm64",
	))
	assert.True(t, ArchFilterAny.Matches(
		cloudprovider.Arm64Architecture, "arm64",
	))

	// Non-matching cases
	assert.False(t, ArchFilterAmd64Only.Matches(
		cloudprovider.Arm64Architecture, "amd64",
	))
	assert.False(t, ArchFilterAmd64Only.Matches(
		cloudprovider.Amd64Architecture, "arm64",
	))

	assert.False(t, ArchFilterArm64Only.Matches(
		cloudprovider.Arm64Architecture, "amd64",
	))
	assert.False(t, ArchFilterArm64Only.Matches(
		cloudprovider.Amd64Architecture, "arm64",
	))

	assert.False(t, ArchFilterAmd64Default.Matches(
		cloudprovider.Arm64Architecture, "amd64",
	))
	assert.False(t, ArchFilterAmd64Default.Matches(
		cloudprovider.Amd64Architecture, "arm64",
	))

	assert.False(t, ArchFilterArm64Default.Matches(
		cloudprovider.Arm64Architecture, "amd64",
	))
	assert.False(t, ArchFilterArm64Default.Matches(
		cloudprovider.Amd64Architecture, "arm64",
	))

	assert.False(t, ArchFilterAny.Matches(
		cloudprovider.Arm64Architecture, "amd64",
	))
	assert.False(t, ArchFilterAny.Matches(
		cloudprovider.Amd64Architecture, "arm64",
	))
}
