// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package luna

import (
	"testing"

	"github.com/elotl-luna/elotl-luna/pkg/kubernetes"
	"github.com/stretchr/testify/assert"
)

func TestLabelValueMatch(t *testing.T) {

	t.Run("Luna value of PodManagedByKey should match value in k8s package", func(t *testing.T) {
		assert.Equal(t, kubernetes.PodManagedByKey, PodManagedByKey)
	})

}
