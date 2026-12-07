// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package luna

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/elotl-luna/elotl-luna/pkg/e2etest"
	elotlk8s "github.com/elotl-luna/elotl-luna/pkg/kubernetes"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestHighUtilizationManagerCpu(t *testing.T) {
	// CPU stress tests:
	// * A bin-packing pod [busynores.yaml] with no resource requests and low actual utilization
	//   is submitted to the cluster and Luna allocates a bin-packing node to handle the pod.
	//   Note that since I was running on a regional cluster, 3 bin-packing nodes were launched;
	//   I waited for the 2 unused nodes to be scaled down.
	// * Next, 2 more bin-packing pods [stresscpu.yaml] with no resource requests are submitted,
	//   and the kube scheduler places both on the existing bin-packing node. Each of the 2 new
	//   pods is running a CPU load that consumes 51% of the node (total 100%+), so the node then
	//   surpasses the yellow and red CPU utilization thresholds.
	// * Luna adds the high-utilization taint to the node and evicts one of the CPU load pods,
	//   which becomes pending until Luna allocates a second bin-packing node. The cluster is now stable.
	// * Next, the 2 CPU load pods are deleted. Luna scales down one of the bin-packing nodes
	//   and removes the high utilization taint from the remaining node, so other pods can again
	//   be scheduled on the node. I waited for this to finish.
	// * Next, a new version of the 2 CPU load pods [stresscpudonotevict.yaml] is deployed,
	//   but they have do-not-evict annotations. They are added to the existing node, which
	//   enters the red zone, but Luna recognizes that they cannot be evicted. Luna evicts the
	//   other bin-packing pod that has a light workload, since that is its only choice.

	runHighUtilizationTest(
		t,
		"testdata/utilization-manager/busynores-cpu.yaml",
		"app=busybox-cpu",
		"testdata/utilization-manager/stresscpu.yaml",
		"testdata/utilization-manager/stresscpudonotevict.yaml",
		"app=cpu-stress",
	)
}

func TestHighUtilizationManagerMem(t *testing.T) {
	// Memory stress tests:
	// * A bin-packing pod [busynores.yaml] with no resource requests and low actual utilization
	//   is submitted to the cluster and Luna allocates a bin-packing node to handle the pod.
	//   Note that since I was running on a regional cluster, 3 bin-packing nodes were launched;
	//   I waited for the 2 unused nodes to be scaled down.
	// * Next, 2 more bin-packing pods [stressmem.yaml] with no resource requests are submitted,
	//   and the kube scheduler places both on the existing bin-packing node. Each of the 2 new
	//   pods is running a memory load that consumes ~44% of the node (total 88%+), so the node
	//   then surpasses the yellow and red memory utilization thresholds.
	// * Luna adds the high-utilization taint to the node and evicts one of the memory load pods,
	//   which becomes pending until Luna allocates a second bin-packing node. The cluster is now stable.
	// * Next, the 2 memory load pods are deleted. Luna scales down one of the bin-packing nodes
	//   and removes the high utilization taint from the remaining node, so other pods can again
	//   be scheduled on the node. I waited for this to finish.
	// * Next, a new version of the 2 memory load pods [stressmemdonotevict.yaml] is deployed,
	//   but they have do-not-evict annotations. They are added to the existing node, which enters
	//   the red zone, but Luna recognizes that they cannot be evicted. Luna evicts the other
	//   bin-packing pod that has a light workload, since that is its only choice.

	runHighUtilizationTest(
		t,
		"testdata/utilization-manager/busynores-mem.yaml",
		"app=busybox-mem",
		"testdata/utilization-manager/stressmem.yaml",
		"testdata/utilization-manager/stressmemdonotevict.yaml",
		"app=mem-stress",
	)
}

//nolint:cyclop
func runHighUtilizationTest(
	t *testing.T,
	busysnoresPath string,
	busysnoresSelector string,
	deploymentPath string,
	doNotEvictDeploymentPath string,
	appSelector string,
) {
	if *e2eLunaGKE == false {
		t.Skip("running on GKE only")
	}
	fixture := SystestFixtureWithConfig(
		t,
		map[string]string{
			"scaleDown.binPackNodeUtilizationThreshold": "0",
			"manageHighUtilization.enabled":             "true",
			"manageHighUtilization.greenMemory":         "30",
			"manageHighUtilization.redMemory":           "80",
			"manageHighUtilization.loopPeriod":          "1m",
			"scaleDown.nodeUnneededDuration":            "1m",
		},
	)

	// Step 1: Deploy busynores.yaml
	busyNoresDeploy := deployBusyNores(fixture, busysnoresPath, waitTimeout)

	// Step 2: Get pod for the deployment
	pod := getPodForDeployment(fixture, busyNoresDeploy.GetNamespace(), busysnoresSelector)

	// Step 3: Wait for unused nodes to scale down
	waitForUnusedNodesScaleDown(fixture, pod, waitTimeout)

	// Step 4: Deploy stress pods with no resources
	stressDeploy := deployStressPods(fixture, deploymentPath, waitTimeout)

	// Step 5: Wait for high utilization taint
	waitForHighUtilizationTaint(fixture, pod, waitTimeout)

	// Step 6: Wait for additional bin-packing nodes
	waitForAdditionalBinPackingNodes(fixture, waitTimeout)

	// Step 7: Delete high stress deployment
	fixture.Delete(stressDeploy)

	// Step 8: Wait for nodes to scale down
	waitForNodesScaleDown(fixture, waitTimeout)

	// Step 9: Wait for high utilization taint removal
	waitForTaintRemoval(fixture, pod, waitTimeout)

	// Step 10: Deploy stress pods with no eviction
	stressCpuDoNotEvictDeploy := deployNoEvictStressPods(fixture, doNotEvictDeploymentPath, waitTimeout)

	// Step 11: Check that stress pods are not evicted
	checkNoEviction(fixture, stressCpuDoNotEvictDeploy.GetNamespace(), appSelector, pod.Spec.NodeName)

	// Step 12: Check other deployment was moved to a different node
	checkDeploymentMoved(fixture, busyNoresDeploy.GetNamespace(), busysnoresSelector, pod.Spec.NodeName, waitTimeout)

	// Step 13: Cleanup deployments
	fixture.Delete(stressCpuDoNotEvictDeploy)
	fixture.Delete(busyNoresDeploy)
}

func deployBusyNores(
	fixture *Fixture,
	filename string,
	waitTimeout *time.Duration,
) *appsv1.Deployment {
	busyNoresDeploy := &appsv1.Deployment{}
	elotlk8s.LoadResourceFromYaml(fixture.T, filename, busyNoresDeploy)
	fixture.Deployment(busyNoresDeploy)
	fixture.Create(busyNoresDeploy)
	require.NoError(
		fixture.T,
		e2etest.WaitForDeploymentRunning(
			fixture.Context,
			fixture.T,
			fixture.lunaClientSet,
			busyNoresDeploy.GetNamespace(),
			busyNoresDeploy.GetName(),
			1,
			*waitTimeout,
		),
	)

	return busyNoresDeploy
}

func getPodForDeployment(fixture *Fixture, namespace, labelSelector string) v1.Pod {
	deploySelector, err := labels.Parse(labelSelector)
	require.NoError(fixture.T, err)

	podList := &v1.PodList{}
	require.NoError(fixture.T, fixture.lunaClient.List(fixture.Context, podList, &client.ListOptions{
		LabelSelector: deploySelector,
		Namespace:     namespace,
	}))
	require.Len(fixture.T, podList.Items, 1)
	pod := podList.Items[0]
	fixture.T.Logf("pod %s/%s running on node %s", pod.GetNamespace(), pod.GetName(), pod.Spec.NodeName)
	return pod
}

func waitForUnusedNodesScaleDown(fixture *Fixture, pod v1.Pod, waitTimeout *time.Duration) {
	err := e2etest.PollUntilTimeout(
		fixture.Context, time.Second*5, *waitTimeout, true, func(ctx context.Context) (bool, error) {
			nodeList, listErr := fixture.lunaClientSet.CoreV1().Nodes().List(
				ctx,
				metav1.ListOptions{
					LabelSelector: fmt.Sprintf(
						"node.elotl.co/managed-by=%s-bin-pack", fixture.SystestId,
					),
				},
			)
			if listErr != nil {
				return false, listErr
			}
			return len(nodeList.Items) == 1 && nodeList.Items[0].Name == pod.Spec.NodeName, nil
		})
	require.NoError(fixture.T, err)
	fixture.T.Logf("1 node %s exists", pod.Spec.NodeName)
}

func deployStressPods(fixture *Fixture, path string, waitTimeout *time.Duration) *appsv1.Deployment {
	stressDeploy := &appsv1.Deployment{}
	elotlk8s.LoadResourceFromYaml(fixture.T, path, stressDeploy)
	fixture.Deployment(stressDeploy)

	require.NoError(fixture.T, fixture.lunaClient.Create(fixture.Context, stressDeploy))
	require.NoError(
		fixture.T,
		e2etest.WaitForDeploymentRunning(
			fixture.Context,
			fixture.T,
			fixture.lunaClientSet,
			stressDeploy.GetNamespace(),
			stressDeploy.GetName(),
			2,
			*waitTimeout,
		),
	)

	return stressDeploy
}

func waitForHighUtilizationTaint(fixture *Fixture, pod v1.Pod, waitTimeout *time.Duration) {
	err := e2etest.PollUntilTimeout(
		fixture.Context, time.Second*5, *waitTimeout, true, func(ctx context.Context) (bool, error) {
			node, getErr := fixture.lunaClientSet.CoreV1().Nodes().Get(ctx, pod.Spec.NodeName, metav1.GetOptions{})
			if getErr != nil {
				return false, getErr
			}

			for _, taint := range node.Spec.Taints {
				if taint.Key == "HighlyUtilizedNoNewWorkloads" {
					return true, nil
				}
			}

			return false, nil
		},
	)
	require.NoError(fixture.T, err)
	fixture.T.Logf("node %s marked with HighlyUtilizedNoNewWorkloads taint", pod.Spec.NodeName)
}

func waitForAdditionalBinPackingNodes(fixture *Fixture, waitTimeout *time.Duration) {
	err := e2etest.PollUntilTimeout(
		fixture.Context, time.Second*5, *waitTimeout, true, func(ctx context.Context) (bool, error) {
			nodeList, listErr := fixture.lunaClientSet.CoreV1().Nodes().List(
				ctx,
				metav1.ListOptions{
					LabelSelector: fmt.Sprintf(
						"node.elotl.co/managed-by=%s-bin-pack", fixture.SystestId,
					),
				},
			)
			if listErr != nil {
				return false, listErr
			}
			return len(nodeList.Items) >= 2, nil
		})
	require.NoError(fixture.T, err)
	fixture.T.Log("more bin packing nodes allocated")
}

func waitForNodesScaleDown(fixture *Fixture, waitTimeout *time.Duration) {
	err := e2etest.PollUntilTimeout(
		fixture.Context, time.Second*5, *waitTimeout, true, func(ctx context.Context) (bool, error) {
			nodeList, listErr := fixture.lunaClientSet.CoreV1().Nodes().List(
				ctx,
				metav1.ListOptions{
					LabelSelector: fmt.Sprintf(
						"node.elotl.co/managed-by=%s-bin-pack", fixture.SystestId,
					),
				},
			)
			if listErr != nil {
				return false, listErr
			}
			return len(nodeList.Items) == 1, nil
		})
	require.NoError(fixture.T, err)
	fixture.T.Log("bin packing nodes scaled down")
}

func waitForTaintRemoval(fixture *Fixture, pod v1.Pod, waitTimeout *time.Duration) {
	err := e2etest.PollUntilTimeout(
		fixture.Context, time.Second*5, *waitTimeout, true, func(ctx context.Context) (bool, error) {
			node, getErr := fixture.lunaClientSet.CoreV1().Nodes().Get(ctx, pod.Spec.NodeName, metav1.GetOptions{})
			if getErr != nil {
				return false, getErr
			}

			for _, taint := range node.Spec.Taints {
				if taint.Key == "HighlyUtilizedNoNewWorkloads" {
					return false, nil
				}
			}

			return true, nil
		},
	)
	require.NoError(fixture.T, err)
	fixture.T.Logf("HighlyUtilizedNoNewWorkloads taint removed from node %s", pod.Spec.NodeName)
}

func deployNoEvictStressPods(fixture *Fixture, path string, waitTimeout *time.Duration) *appsv1.Deployment {
	stressCpuDoNotEvictDeploy := &appsv1.Deployment{}
	elotlk8s.LoadResourceFromYaml(fixture.T, path, stressCpuDoNotEvictDeploy)
	fixture.Deployment(stressCpuDoNotEvictDeploy)
	fixture.Create(stressCpuDoNotEvictDeploy)
	require.NoError(
		fixture.T,
		e2etest.WaitForDeploymentRunning(
			fixture.Context,
			fixture.T,
			fixture.lunaClientSet,
			stressCpuDoNotEvictDeploy.GetNamespace(),
			stressCpuDoNotEvictDeploy.GetName(),
			2,
			*waitTimeout,
		),
	)

	return stressCpuDoNotEvictDeploy
}

func checkNoEviction(fixture *Fixture, namespace, labelSelector, nodeName string) {
	noEvictDeploySelector, err := labels.Parse(labelSelector)
	require.NoError(fixture.T, err)

	noEvictPodList := &v1.PodList{}
	require.NoError(
		fixture.T,
		fixture.lunaClient.List(fixture.Context, noEvictPodList, &client.ListOptions{
			LabelSelector: noEvictDeploySelector,
			Namespace:     namespace,
		}))
	require.Len(fixture.T, noEvictPodList.Items, 2)
	require.Equal(fixture.T, nodeName, noEvictPodList.Items[0].Spec.NodeName)
	require.Equal(fixture.T, nodeName, noEvictPodList.Items[1].Spec.NodeName)
}

func checkDeploymentMoved(fixture *Fixture, namespace, labelSelector, nodeName string, waitTimeout *time.Duration) {
	deploySelector, err := labels.Parse(labelSelector)
	require.NoError(fixture.T, err)

	err = e2etest.PollUntilTimeout(
		fixture.Context, time.Second*5, *waitTimeout, true, func(ctx context.Context) (bool, error) {
			podList := &v1.PodList{}
			err := fixture.lunaClient.List(ctx, podList, &client.ListOptions{
				LabelSelector: deploySelector,
				Namespace:     namespace,
			})
			if err != nil {
				return false, err
			}
			if len(podList.Items) != 1 {
				return false, nil
			}
			return nodeName != podList.Items[0].Spec.NodeName, nil
		},
	)
	require.NoError(fixture.T, err)
	fixture.T.Logf("pod with selector %s landed on %s", deploySelector, nodeName)
}
