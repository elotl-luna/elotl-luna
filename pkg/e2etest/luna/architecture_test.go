// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package luna

import (
	"fmt"
	"testing"

	"github.com/elotl-luna/elotl-luna/pkg/e2etest"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
)

func createPod(fixture *Fixture, yaml string) (namespace string, name string) {
	var pod corev1.Pod

	fixture.Resource(yaml, &pod)
	fixture.Pod(&pod)
	fixture.Create(&pod)

	return pod.Namespace, pod.Name
}

func validatePod(
	fixture *Fixture,
	namespace string,
	name string,
	nodeArch string,
) {
	var err = e2etest.WaitForPodInPhase(
		fixture.Context,
		fixture.T,
		fixture.lunaClientSet,
		namespace,
		name,
		corev1.PodRunning,
		*waitTimeout,
	)
	require.NoError(fixture.T, err)

	var (
		runningPod = fixture.GetPod(name)
		node       = fixture.GetNode(runningPod.Spec.NodeName)
	)
	require.Equal(
		fixture.T,
		nodeArch,
		node.GetLabels()["kubernetes.io/arch"],
		fmt.Sprintf("%#v", node.GetLabels()),
	)
}

func TestArchitecture(t *testing.T) {
	// We need to use bin-selection to work around the lack of Arm node types in
	// some GKE zones. Also we need to create a node that’s big enough to work
	// around the Azure limitation on inexpensive node types.
	//
	// GKE automatically adds the taint: kubernetes.io/arch=arm64:NoSchedule
	// to its Arm nodes.
	var (
		fixture = SystestFixtureWithConfig(
			t, map[string]string{
				"binSelectPodCpuThreshold":    "1",
				"binSelectPodMemoryThreshold": "1Gi",
				"binPackingNodeCpu":           "1",
				"binPackingNodeMemory":        "1Gi",
				"nodeArchitecture":            "arm64|amd64",
			},
		)
		armPodYaml = fmt.Sprintf(`apiVersion: v1
kind: Pod
metadata:
  name: arm-nginx-%s
spec:
  containers:
    - name: arm-nginx-%s
      image: docker.io/nginx:latest
      resources:
        requests:
          memory: 2Gi
  tolerations:
    - key: "kubernetes.io/arch"
      operator: "Equal"
      value: "arm64"
      effect: "NoSchedule"
`, fixture.SystestId, fixture.SystestId)
		armPodNamespace, armPodName = createPod(fixture, armPodYaml)
		amdPodYaml                  = fmt.Sprintf(`apiVersion: v1
kind: Pod
metadata:
  name: amd-nginx-%s
spec:
  nodeSelector:
    kubernetes.io/arch: amd64
  containers:
    - name: amd-nginx-%s
      image: docker.io/nginx:latest
      resources:
        requests:
          memory: 2Gi
`, fixture.SystestId, fixture.SystestId)
		amdPodNamespace, amdPodName = createPod(fixture, amdPodYaml)
	)

	// Pod without node selector should use the default arch.
	validatePod(fixture, armPodNamespace, armPodName, "arm64")
	// Pod with node selector should use the alternative arch.
	validatePod(fixture, amdPodNamespace, amdPodName, "amd64")
}
