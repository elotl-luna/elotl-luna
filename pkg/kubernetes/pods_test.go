// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"testing"

	"github.com/stretchr/testify/assert"
	apiv1 "k8s.io/api/core/v1"
)

func TestIsDaemonSetPod(t *testing.T) {

	testCases := []struct {
		name           string
		podFile        string
		isDaemonSetPod bool
	}{
		{"test_non_ds_pod", "testdata/pod_cpu_demo.yaml", false},
		{"test_ds_pod", "testdata/pod_datadog.yaml", true},
	}

	for _, test := range testCases {
		t.Run(test.name, func(t *testing.T) {
			pod := apiv1.Pod{}
			LoadResourceFromYaml(t, test.podFile, &pod)
			assert.Equal(t, test.isDaemonSetPod, IsDaemonSetPod(&pod))
			assert.Equal(t, test.isDaemonSetPod, IsDaemonSetPod(&pod))
		})

	}
}

func TestPodToleratesNodeTaints(t *testing.T) {
	testCases := []struct {
		name           string
		nodeTaints     []apiv1.Taint
		podTolerations []apiv1.Toleration
		expected       bool
	}{
		{
			name:           "no taints no tolerations",
			nodeTaints:     []apiv1.Taint{},
			podTolerations: []apiv1.Toleration{},
			expected:       true,
		},
		{
			name: "node has taint pod has no tolerations",
			nodeTaints: []apiv1.Taint{
				{
					Key:    "key1",
					Value:  "val1",
					Effect: apiv1.TaintEffectNoSchedule,
				},
			},
			podTolerations: []apiv1.Toleration{},
			expected:       false,
		},
		{
			name: "node has taint pod different toleration",
			nodeTaints: []apiv1.Taint{
				{
					Key:    "key1",
					Value:  "val1",
					Effect: apiv1.TaintEffectNoSchedule,
				},
			},
			podTolerations: []apiv1.Toleration{
				{
					Key:      "key2",
					Operator: apiv1.TolerationOpEqual,
					Value:    "val2",
					Effect:   apiv1.TaintEffectNoSchedule,
				},
			},
			expected: false,
		},
		{
			name: "node has taint pod has the same toleration",
			nodeTaints: []apiv1.Taint{
				{
					Key:    "key1",
					Value:  "val1",
					Effect: apiv1.TaintEffectNoSchedule,
				},
			},
			podTolerations: []apiv1.Toleration{
				{
					Key:      "key1",
					Operator: apiv1.TolerationOpEqual,
					Value:    "val1",
					Effect:   apiv1.TaintEffectNoSchedule,
				},
			},
			expected: true,
		},
		{
			name: "node has taint pod has many tolerations",
			nodeTaints: []apiv1.Taint{
				{
					Key:    "key1",
					Value:  "val1",
					Effect: apiv1.TaintEffectNoSchedule,
				},
			},
			podTolerations: []apiv1.Toleration{
				{
					Key:      "key2",
					Operator: apiv1.TolerationOpEqual,
					Value:    "val2",
					Effect:   apiv1.TaintEffectNoSchedule,
				},
				{
					Key:      "key1",
					Operator: apiv1.TolerationOpEqual,
					Value:    "val1",
					Effect:   apiv1.TaintEffectNoSchedule,
				},
			},
			expected: true,
		},
		{
			name: "node has many taints pod tolerates only one of them",
			nodeTaints: []apiv1.Taint{
				{
					Key:    "key1",
					Value:  "val1",
					Effect: apiv1.TaintEffectNoSchedule,
				},
				{
					Key:    "key2",
					Value:  "val2",
					Effect: apiv1.TaintEffectNoSchedule,
				},
			},
			podTolerations: []apiv1.Toleration{
				{
					Key:      "key1",
					Operator: apiv1.TolerationOpEqual,
					Value:    "val1",
					Effect:   apiv1.TaintEffectNoSchedule,
				},
			},
			expected: false,
		},
		{
			name: "node has many taints pod tolerates all of them",
			nodeTaints: []apiv1.Taint{
				{
					Key:    "key1",
					Value:  "val1",
					Effect: apiv1.TaintEffectNoSchedule,
				},
				{
					Key:    "key2",
					Value:  "val2",
					Effect: apiv1.TaintEffectNoSchedule,
				},
			},
			podTolerations: []apiv1.Toleration{
				{
					Key:      "key2",
					Operator: apiv1.TolerationOpEqual,
					Value:    "val2",
					Effect:   apiv1.TaintEffectNoSchedule,
				},
				{
					Key:      "key1",
					Operator: apiv1.TolerationOpEqual,
					Value:    "val1",
					Effect:   apiv1.TaintEffectNoSchedule,
				},
			},
			expected: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expected, PodToleratesNodeTaints(
				&apiv1.PodSpec{
					Tolerations: tc.podTolerations,
				}, tc.nodeTaints))
		})
	}
}
