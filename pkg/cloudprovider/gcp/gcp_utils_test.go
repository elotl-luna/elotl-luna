// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestGetMaxPods(t *testing.T) {
	assert.Equal(
		t,
		int64(110),
		getMaxPods(0),
	)
	for i := 1; i <= 8; i++ {
		assert.Equal(
			t,
			int64(8),
			getMaxPods(uint(i)),
		)
	}
	for i := 9; i <= 256; i++ {
		assert.Equal(
			t,
			int64(i),
			getMaxPods(uint(i)),
		)
	}
	assert.Equal(
		t,
		int64(256),
		getMaxPods(uint(257)),
	)
	assert.Equal(
		t,
		int64(256),
		getMaxPods(uint(1000)),
	)
}
