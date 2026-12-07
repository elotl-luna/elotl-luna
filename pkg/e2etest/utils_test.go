// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package e2etest

import (
	"testing"

	elotlk8s "github.com/elotl-luna/elotl-luna/pkg/kubernetes"
	"github.com/stretchr/testify/assert"
	corev1 "k8s.io/api/core/v1"
)

func TestCheckIfPodsFromDifferentCIRunsCanReuseNode(t *testing.T) {
	pod1 := &corev1.Pod{}
	pod2 := &corev1.Pod{}
	elotlk8s.LoadResourceFromYaml(t, "testdata/specify-gpu-sku.yaml", pod1)
	elotlk8s.LoadResourceFromYaml(t, "testdata/specify-gpu-sku.yaml", pod2)

	systest1 := "aws-pr-922-132423452"
	systest2 := "aws-pr-911-934534557"

	pod1.Spec.Containers = SetSystestInstanceAsContainerName(&pod1.Spec, systest1)
	pod2.Spec.Containers = SetSystestInstanceAsContainerName(&pod2.Spec, systest2)

	for i := range pod1.Spec.Containers {
		assert.NotEqual(t, pod1.Spec.Containers[i].Name, pod2.Spec.Containers[i].Name)
	}

}
