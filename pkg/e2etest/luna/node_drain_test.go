// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package luna

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/elotl-luna/elotl-luna/pkg/e2etest"
	"github.com/elotl-luna/elotl-luna/pkg/luna"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	deleteNodePodYaml = `apiVersion: v1
kind: Pod
metadata:
  name: delete
  labels:
    luna-e2e-test: "true"
spec:
  restartPolicy: OnFailure
  containers:
    - name: delete
      image: docker.io/nginx
      resources:
        requests:
          memory: 1.25Gi
`
	ttlNodePodYaml = `apiVersion: v1
kind: Pod
metadata:
  name: ttl
  labels:
    luna-e2e-test: "true"
spec:
  restartPolicy: OnFailure
  containers:
    - name: ttl
      image: docker.io/nginx
      resources:
        requests:
          memory: 1.25Gi
`
	doNotEvictPodYaml = `apiVersion: v1
kind: Pod
metadata:
  name: do-not-evict
  labels:
    luna-e2e-test: "true"
  annotations:
    pod.elotl.co/do-not-evict: "true"
spec:
  restartPolicy: OnFailure
  containers:
    - name: do-not-evict
      image: docker.io/nginx
      resources:
        requests:
          memory: 1.25Gi
`
)

func TestNodeDrain(t *testing.T) {
	/*
	 * Each pod above requires 1.25Gi of memory, and the bin selection threshold is 1Gi.
	 * This ensures each pod will be bin-selected and (reuseBinSelectNodes=false) run on a separate single node.
	 */
	fixture := SystestFixtureWithConfig(
		t,
		map[string]string{
			"reuseBinSelectNodes":         "false",
			"binSelectPodMemoryThreshold": "1Gi",
			"scaleDown.nodeTTL":           "10m",
		},
	)
	for _, podYaml := range []string{deleteNodePodYaml, ttlNodePodYaml, doNotEvictPodYaml} {
		pod := &corev1.Pod{}
		fixture.Resource(podYaml, pod)
		fixture.Pod(pod)
		fixture.Create(pod)
	}
	for _, name := range []string{"delete", "ttl", "do-not-evict"} {
		require.NoError(
			t,
			e2etest.WaitForPodInPhase(
				fixture.Context,
				t,
				fixture.lunaClientSet,
				fixture.Namespace,
				name,
				corev1.PodRunning,
				*waitTimeout,
			),
		)
	}

	deleteNodePod, err := waitForPod(fixture.lunaClient, fixture.Namespace, "delete")
	require.NoError(t, err)
	t.Logf("pod %s running on node %s", "delete", deleteNodePod.Spec.NodeName)

	ttlNodePod, err := waitForPod(fixture.lunaClient, fixture.Namespace, "ttl")
	require.NoError(t, err)
	t.Logf("pod %s running on node %s", "ttl", ttlNodePod.Spec.NodeName)

	doNotEvictPod, err := waitForPod(fixture.lunaClient, fixture.Namespace, "do-not-evict")
	require.NoError(t, err)
	t.Logf("pod %s running on node %s", "do-not-evict", doNotEvictPod.Spec.NodeName)

	// Delete node and wait for Luna to detect it
	fixture.Delete(
		&corev1.Node{
			ObjectMeta: metav1.ObjectMeta{
				Name: deleteNodePod.Spec.NodeName,
			},
		},
	)
	// Wait for the deleted node deletion
	deleteLog := fmt.Sprintf("RemoveFinalizerFromNode nodeName=%s", deleteNodePod.Spec.NodeName)
	fixture.WaitForLog(deleteLog, *waitTimeout)

	// Wait for the expired node deletion
	ttlLog := fmt.Sprintf("Node %s TTL expired at", ttlNodePod.Spec.NodeName)
	fixture.WaitForLog(ttlLog, *waitTimeout)

	// Verify the do not evict node is still there
	pod, err := waitForPod(fixture.lunaClient, fixture.Namespace, "do-not-evict")
	require.NoError(t, err)
	// Ensure the pod runs on the same node.
	require.Equal(
		t,
		doNotEvictPod.Spec.NodeName,
		pod.Spec.NodeName,
	)
	// Delete the pod so the node can be garbage collected.
	fixture.Delete(doNotEvictPod)
}

func requirePodsOnDistinctNodes(
	fixture *Fixture,
	labelSelector string,
	nodeCount int,
	podsPerNode int,
) {
	t := fixture.T
	t.Helper()
	totalPods := nodeCount * podsPerNode
	sel, err := labels.Parse(labelSelector)
	require.NoError(t, err)
	podList := &corev1.PodList{}
	err = fixture.lunaClient.List(fixture.Context, podList, &client.ListOptions{
		Namespace:     fixture.Namespace,
		LabelSelector: sel,
	})
	require.NoError(t, err, "cannot list pods")
	require.Len(t, podList.Items, totalPods, "expected %d pods", totalPods)
	nodePods := make(map[string]int)
	for _, pod := range podList.Items {
		nodePods[pod.Spec.NodeName]++
	}
	require.Len(t,
		nodePods,
		nodeCount,
		"expected %d pods on %d different nodes",
		totalPods,
		nodeCount,
	)
	for node, podCount := range nodePods {
		require.Equal(t, podsPerNode, podCount, "node %s has %d pods, expected %d", node, podCount, podsPerNode)
	}
}

func requireManagedNodeCount(
	fixture *Fixture,
	count int,
) {
	t := fixture.T
	t.Helper()
	t.Log("Waiting for all pdb pods to end on a single node.")
	managedByLabel := luna.BinPackingAppName(fixture.SystestId)
	require.Eventually(t, func() bool {
		nodes := &corev1.NodeList{}
		err := fixture.lunaClient.List(context.TODO(), nodes, client.MatchingLabels{
			luna.NodeManagedByKey: managedByLabel,
		})
		if err != nil {
			return false
		}
		return len(nodes.Items) == count
	}, *waitTimeout, 5*time.Second, "expected %d Luna-managed node(s)", count)
}

func TestDrainRespectPDB(t *testing.T) {
	const pdbPodCount = 6
	const minAvailable = pdbPodCount - 1

	fixture := SystestFixtureWithConfig(
		t,
		map[string]string{
			"binPackingNodeCpu":              "1",
			"binPackingNodeMemory":           "8Gi",
			"binSelectPodMemoryThreshold":    "7Gi",
			"scaleDown.nodeUnneededDuration": "2m",
		},
	)

	// Create a PDB that requires minAvailable out of pdbPodCount pdb-labeled pods to be available.
	pdbYaml := fmt.Sprintf(`apiVersion: policy/v1
kind: PodDisruptionBudget
metadata:
  name: nginx-pdb
spec:
  minAvailable: %d
  selector:
    matchLabels:
      pdb: "true"
`, minAvailable)
	var pdb policyv1.PodDisruptionBudget
	fixture.Resource(pdbYaml, &pdb)
	fixture.Create(&pdb)

	// Filler deployment to create 3 bin-packed nodes.
	noPdbDeployYaml := `apiVersion: apps/v1
kind: Deployment
metadata:
  name: nginx-no-pdb
spec:
  replicas: 3
  selector:
    matchLabels:
      app: nginx-no-pdb
  template:
    metadata:
      labels:
        app: nginx-no-pdb
    spec:
      topologySpreadConstraints:
      - maxSkew: 1
        topologyKey: kubernetes.io/hostname
        whenUnsatisfiable: ScheduleAnyway
        labelSelector:
          matchLabels:
            app: nginx-no-pdb
      containers:
      - name: nginx
        image: docker.io/nginx
        resources:
          requests:
            memory: 4Gi
`
	noPdbDeploy := &appsv1.Deployment{}
	fixture.Resource(noPdbDeployYaml, noPdbDeploy)
	fixture.Deployment(noPdbDeploy)
	fixture.Create(noPdbDeploy)

	require.NoError(
		t,
		e2etest.WaitForDeploymentRunning(
			fixture.Context,
			t,
			fixture.lunaClientSet,
			fixture.Namespace,
			noPdbDeploy.GetName(),
			3,
			*waitTimeout,
		),
	)

	// PDB pods we care about. Use topologySpreadConstraints to spread
	// them on the 3 existing nodes.
	pdbDeployYaml := fmt.Sprintf(`apiVersion: apps/v1
kind: Deployment
metadata:
  name: nginx-pdb
spec:
  replicas: %d
  selector:
    matchLabels:
      app: nginx-pdb
      pdb: "true"
  template:
    metadata:
      labels:
        app: nginx-pdb
        pdb: "true"
    spec:
      topologySpreadConstraints:
      - maxSkew: 1
        topologyKey: kubernetes.io/hostname
        whenUnsatisfiable: ScheduleAnyway
        labelSelector:
          matchLabels:
            app: nginx-pdb
      containers:
      - name: nginx
        image: docker.io/nginx
        resources:
          requests:
            memory: 100Mi
`, pdbPodCount)
	pdbDeploy := &appsv1.Deployment{}
	fixture.Resource(pdbDeployYaml, pdbDeploy)
	fixture.Deployment(pdbDeploy)
	fixture.Create(pdbDeploy)

	require.NoError(
		t,
		e2etest.WaitForDeploymentRunning(
			fixture.Context,
			t,
			fixture.lunaClientSet,
			fixture.Namespace,
			pdbDeploy.GetName(),
			pdbPodCount,
			*waitTimeout,
		),
	)

	// Verify that all PDB pods are on distinct nodes.
	requirePodsOnDistinctNodes(fixture, "pdb=true", 3, pdbPodCount/3)

	// Delete the non-PDB deployment so the nodes become underutilized.
	fixture.Delete(noPdbDeploy)

	// With pdbPodCount pods on 3 nodes (~2 per node) and a disruption
	// budget of 1 (pdbPodCount - minAvailable), draining any node would
	// evict too many PDB pods. Wait for Luna to block all drains.
	fixture.WaitForLog(
		`cannot be removed because pod nginx-pdb-.* on node is blocking removal `+
			`due to it doesn't have enough PDB left`,
		*waitTimeout,
	)

	// Scale down the PDB deployment to 3 replicas and reduce minAvailable
	// to 2 so nodes can be drained.
	pdbPatch := []byte(`{"spec":{"minAvailable":2}}`)
	_, err := fixture.lunaClientSet.PolicyV1().PodDisruptionBudgets(fixture.Namespace).Patch(
		context.TODO(), pdb.GetName(), types.MergePatchType, pdbPatch, metav1.PatchOptions{},
	)
	require.NoError(t, err)

	deployPatch := []byte(`{"spec":{"replicas":3}}`)
	_, err = fixture.lunaClientSet.AppsV1().Deployments(fixture.Namespace).Patch(
		context.TODO(), pdbDeploy.GetName(), types.MergePatchType, deployPatch, metav1.PatchOptions{},
	)
	require.NoError(t, err)
	t.Log("scaled PDB deployment to 3 replicas and minAvailable to 2")

	// Wait for Luna to drain PDB nodes.
	fixture.WaitForLog(`node .* drained`, *waitTimeout)

	// After draining, only 1 node should remain managed by Luna.
	requireManagedNodeCount(fixture, 1)

	fixture.Delete(&pdb)
	fixture.Delete(pdbDeploy)
}
