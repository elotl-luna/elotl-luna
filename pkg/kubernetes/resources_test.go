// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"testing"

	appv1 "k8s.io/api/apps/v1"
	apiv1 "k8s.io/api/core/v1"

	"github.com/stretchr/testify/assert"
)

func TestRequiredResource(t *testing.T) {

	testCases := []struct {
		name           string
		podFile        string
		daemonsetFiles []string
		expectedCpu    float64
		expectedMemory float64
		expectedGPU    int64
	}{
		{"test_single_pod", "testdata/pod_cpu_demo.yaml", []string{}, 2, 2e+09, 0},
		{"test_pods_and_daemonsets", "testdata/pod_cpu_demo.yaml", []string{"testdata/daemonset_fluent.yaml", "testdata/daemonset_fluent.yaml"}, 2.2, 2.4194304e+09, 0},
		{"test_pod_gpu", "testdata/pod_gpu_demo.yaml", []string{}, 1.5, 1e+09, 1},
		{"test_single_pod_with_aws_ds", "testdata/pod_nginx.yaml", []string{"testdata/daemonset_awsnode.yaml", "testdata/daemonset_kubeproxy.yaml"}, 0.36, 2.5e+08, 0},
	}

	for _, test := range testCases {
		t.Run(test.name, func(t *testing.T) {
			pod := apiv1.Pod{}
			daemonsets := make([]*appv1.DaemonSet, len(test.daemonsetFiles))

			LoadResourceFromYaml(t, test.podFile, &pod)

			for i, daemonsetFile := range test.daemonsetFiles {
				daemonset := appv1.DaemonSet{}
				LoadResourceFromYaml(t, daemonsetFile, &daemonset)
				daemonsets[i] = &daemonset
			}

			resReq := CalculateResourceRequest(&pod.Spec, "nvidia.com/gpu")
			resUtil := CalculateResourceUtilization(&pod.Spec, "nvidia.com/gpu")
			assert.Equal(t, resReq, resUtil) // pods that don't have initContainers and overhead should have equal requests and utlization

			res := RequiredResourceForPods([]*apiv1.Pod{&pod}, daemonsets, "nvidia.com/gpu")
			assert.Equal(t, test.expectedCpu, res.CpuQuantity().AsApproximateFloat64())
			assert.Equal(t, test.expectedMemory, res.MemoryQuantity().AsApproximateFloat64())
			assert.Equal(t, test.expectedGPU, res.GPUQuantity().Value())
		})

	}
}
