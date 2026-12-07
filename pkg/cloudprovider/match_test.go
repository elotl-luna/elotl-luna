// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package cloudprovider

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNodeLabelsEqual(t *testing.T) {
	assert.True(
		t,
		NodeLabelsMatch(
			map[string]string{
				ScaleRequestNodeLabelKey: "foo",
				"foo":                    "bar",
			},
			map[string]string{
				ScaleRequestNodeLabelKey: "bar",
				"foo":                    "bar",
			}),
	)

	assert.True(
		t,
		NodeLabelsMatch(
			map[string]string{
				ScaleRequestNodeLabelKey: "foo",
				"foo":                    "bar",
			},
			map[string]string{
				"foo": "bar",
			}),
	)

	assert.True(
		t,
		NodeLabelsMatch(
			map[string]string{
				"foo": "bar",
			},
			map[string]string{
				"foo": "bar",
			}),
	)

	assert.False(
		t,
		NodeLabelsMatch(
			map[string]string{
				ScaleRequestNodeLabelKey: "foo",
				"foo":                    "foo",
			},
			map[string]string{
				ScaleRequestNodeLabelKey: "foo",
				"foo":                    "bar",
			}),
	)
}
