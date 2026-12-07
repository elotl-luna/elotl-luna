// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package luna

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"k8s.io/apimachinery/pkg/labels"

	elotlk8s "github.com/elotl-luna/elotl-luna/pkg/kubernetes"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	v1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/elotl-luna/elotl-luna/pkg/e2etest"
	"k8s.io/client-go/util/retry"

	_ "k8s.io/client-go/plugin/pkg/client/auth/gcp" // required for gke
)

/*

Smoke tests

*/

func TestSingleSpotDeployment(t *testing.T) {
	skipOnAKS(t) // TODO: add test for Spot on AKS; this test uses EC2 client to check spot
	skipOnOKE(t)
	fixture := SystestFixture(t)

	var (
		podName = fmt.Sprintf("spot-nginx-%s", fixture.SystestId)
		podYaml = fmt.Sprintf(`apiVersion: v1
kind: Pod
metadata:
  name: %s
  annotations:
    node.elotl.co/instance-offerings: "spot,on-demand"
spec:
  containers:
    - name: %s
      image: docker.io/nginx
`, podName, podName)
		pod v1.Pod
	)
	fixture.Resource(podYaml, &pod)
	fixture.Pod(&pod)
	fixture.Create(&pod)

	err := e2etest.WaitForPodInPhase(
		fixture.Context,
		t,
		fixture.lunaClientSet,
		pod.GetNamespace(),
		pod.GetName(),
		v1.PodRunning,
		*waitTimeout,
	)
	require.NoError(t, err)

	// Check whether instance lifecycle is spot
	if *e2eLunaEKS {
		ec2Client := setupEc2Client(t)
		resp := describeAWSSpotInstanceOfCurrentRun(t, ec2Client, fixture.SystestId)
		require.Greater(t, len(resp.Reservations), 0)
	}
	if *e2eLunaGKE {
		var (
			pod  = fixture.GetPod(pod.GetName())
			node = fixture.GetNode(pod.Spec.NodeName)
		)
		require.Equal(t, "true", node.GetLabels()["cloud.google.com/gke-spot"])
	}

	// delete nginx deployment
	fixture.Delete(&pod)
}

func testAnnotation(
	fixture *Fixture,
	wg *sync.WaitGroup,
	podNameSuffix string,
	annotations map[string]string,
	nodeTypeCheck func(nodeType string),
) {
	defer wg.Done()
	var (
		podName = fmt.Sprintf("bin-select-%s-%s", podNameSuffix, fixture.SystestId)
		podYaml = fmt.Sprintf(`apiVersion: v1
kind: Pod
metadata:
  name: %s
spec:
  containers:
  - name: nginx
    image: docker.io/nginx
    resources:
      limits:
        cpu: "0.5"
        memory: "1Gi"
`, podName)
		pod = &v1.Pod{}
	)
	fixture.Resource(podYaml, pod)
	fixture.Pod(pod)
	if len(annotations) > 0 {
		pod.Annotations = annotations
	}
	fixture.Create(pod)
	err := e2etest.WaitForPodInPhase(
		fixture.Context,
		fixture.T,
		fixture.lunaClientSet,
		pod.GetNamespace(),
		pod.GetName(),
		v1.PodRunning,
		*waitTimeout,
	)
	require.NoError(fixture.T, err)

	var (
		runningPod       = fixture.GetPod(pod.GetName())
		node             = fixture.GetNode(runningPod.Spec.NodeName)
		nodeInstanceType = node.GetLabels()["node.kubernetes.io/instance-type"]
	)
	require.NotEmpty(
		fixture.T,
		nodeInstanceType,
		"%s pod's node does not have instance-type label",
		podName)
	nodeTypeCheck(nodeInstanceType)
}

func testAnnotationParallel(
	fixture *Fixture,
	wg *sync.WaitGroup,
	podNameSuffix string,
	annotations map[string]string,
	nodeTypeCheck func(nodeType string),
) {
	wg.Add(1)
	go testAnnotation(fixture, wg, podNameSuffix, annotations, nodeTypeCheck)
}

func TestNodeTypeSelection(t *testing.T) {
	skipOnGKE(t)
	skipOnAKS(t)
	skipOnOKE(t)
	var (
		// The cheapest amd64 c7 instance type is c7a.medium.
		// This may change when pricing is updated.
		fixture = SystestFixtureWithConfig(
			t,
			map[string]string{
				"binSelectNodeTypeRegexp":     "^c7.*$",
				"binPackingNodeTypeRegexp":    "^c7.*$",
				"binSelectPodMemoryThreshold": "1Gi",
			},
		)
		// All the testAnnotationParallel() tests run in parallell
		wg sync.WaitGroup
	)

	testAnnotationParallel(
		fixture,
		&wg,
		"no-annotation",
		nil,
		func(nodeType string) {
			require.Contains(t, nodeType, "c7a")
		},
	)
	testAnnotationParallel(
		fixture,
		&wg,
		"family-exclusions",
		map[string]string{"node.elotl.co/instance-family-exclusions": "c7a"},
		func(nodeType string) {
			require.NotContains(
				t,
				nodeType,
				"c7a",
				"pod runs on the excluded instance family c7a",
			)
		},
	)
	testAnnotationParallel(
		fixture,
		&wg,
		"family-inclusions",
		map[string]string{"node.elotl.co/instance-family-inclusions": "c7i"},
		func(nodeType string) {
			require.Contains(
				t,
				nodeType,
				"c7i",
				"pod doesn't run on the included instance family c7i",
			)
		},
	)
	testAnnotationParallel(
		fixture,
		&wg,
		"regexp",
		map[string]string{"node.elotl.co/instance-type-regexp": "^c7i.*$"},
		func(nodeType string) {
			require.Contains(
				t,
				nodeType,
				"c7i",
				"pod doesn't run on the regexp matched instance family c7i",
			)
		},
	)
	wg.Wait()
}

func TestTerminateNodeAfterPodComplete(t *testing.T) {
	fixture := SystestFixture(t)

	const podYaml = `apiVersion: v1
kind: Pod
metadata:
  name: terminate-node-after-pod-complete
spec:
  containers:
  - image: docker.io/nginx:latest
    name: nginx
    resources:
      requests:
        cpu: "3.0"
        memory: "4Gi"
  restartPolicy: Never
`
	pod := &v1.Pod{}
	fixture.Resource(podYaml, pod)
	fixture.Pod(pod)
	fixture.Create(pod)

	// Wait for pod to start running
	err := e2etest.WaitForPodInPhase(
		fixture.Context,
		t,
		fixture.lunaClientSet,
		pod.GetNamespace(),
		pod.GetName(),
		v1.PodRunning,
		*waitTimeout,
	)
	require.NoError(t, err)

	// Get pod node
	var runningPod = fixture.GetPod(pod.GetName())
	nodeName := runningPod.Spec.NodeName
	require.NotEmpty(t, nodeName, "pod has not node set")
	t.Logf("pod %s/%s is running on node %s", pod.GetNamespace(), pod.GetName(), nodeName)

	// Delete pod
	fixture.Delete(pod)

	// Wait for node to terminate
	err = wait.PollUntilContextTimeout(
		fixture.Context,
		time.Second*10,
		*waitTimeout,
		true,
		func(_ context.Context) (done bool, err error) {
			node := &v1.Node{}
			err = fixture.lunaClient.Get(fixture.Context, types.NamespacedName{Name: nodeName}, node)
			if err != nil && errors.IsNotFound(err) {
				return true, nil
			}
			return false, nil
		})
	require.NoError(t, err)
}

func TestSingleDeploymentNodeReuse(t *testing.T) {
	fixture := SystestFixtureWithConfig(
		t,
		map[string]string{
			"reuseBinSelectNodes": "true",
		},
	)
	ctx := fixture.Context

	t.Logf("Run w/2 host-spread bin-select replicas to exercise combined placement w/reuseBinSelectNodes")
	nginxDeploy := &appsv1.Deployment{}
	elotlk8s.LoadResourceFromYaml(t, "testdata/single-deployment-node-reuse.yaml", nginxDeploy)
	fixture.Deployment(nginxDeploy)
	fixture.Create(nginxDeploy)

	err := e2etest.WaitForDeploymentRunning(
		ctx,
		t,
		fixture.lunaClientSet,
		nginxDeploy.GetNamespace(),
		nginxDeploy.GetName(),
		2,
		*waitTimeout,
	)
	require.NoError(t, err)

	// check whether scaling down and up will reuse existing node
	// Normally it would be run as a separate test, but it would probably mean additional
	// 2-3 mins on each test suite. If we reuse existing node here, it would be a matter of seconds.
	deployRef := types.NamespacedName{Name: nginxDeploy.GetName(), Namespace: nginxDeploy.GetNamespace()}
	deploySelector, err := labels.Parse("app=single-deployment-node-reuse")
	require.NoError(t, err)

	podList := &v1.PodList{}
	require.NoError(t, fixture.lunaClient.List(ctx, podList, &client.ListOptions{
		LabelSelector: deploySelector,
		Namespace:     nginxDeploy.GetNamespace(),
	}))
	require.Len(t, podList.Items, 2)
	pod1 := podList.Items[0]
	pod2 := podList.Items[1]
	t.Logf("pod %s/%s running on node %s", pod1.GetNamespace(), pod1.GetName(), pod1.Spec.NodeName)
	t.Logf("pod %s/%s running on node %s", pod2.GetNamespace(), pod2.GetName(), pod2.Spec.NodeName)

	// Get list of bin selected nodes.
	nodeList, err := fixture.lunaClientSet.CoreV1().Nodes().List(
		ctx,
		metav1.ListOptions{
			LabelSelector: fmt.Sprintf(
				"node.elotl.co/managed-by=%s-bin-sel", fixture.SystestId,
			),
		},
	)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(nodeList.Items), 2, "len(%#v) != 2", nodeList.Items) // extra node on regional cluster
	// We can’t rely on the name of the node from the pods, since both pods may run on the same node.
	nodeNames := make([]string, len(nodeList.Items))
	for ind, node := range nodeList.Items {
		nodeNames[ind] = node.Name
	}
	t.Logf("Nodes %v", nodeNames)

	// now, let's scale deployment to 0
	require.NoError(t, retry.RetryOnConflict(retry.DefaultRetry, func() error {
		if err := fixture.lunaClient.Get(ctx, deployRef, nginxDeploy); err != nil {
			return err
		}
		zero := int32(0)
		nginxDeploy.Spec.Replicas = &zero
		if err := fixture.lunaClient.Update(ctx, nginxDeploy); err != nil {
			return err
		}
		return nil
	}))

	// let's ensure that no replicas are running
	require.NoError(t, e2etest.WaitForObjectDeletion(
		ctx,
		t,
		fixture.lunaClientSet,
		pod1.GetNamespace(),
		pod1.GetName(),
		*waitTimeout,
	))
	require.NoError(t, e2etest.WaitForObjectDeletion(
		ctx,
		t,
		fixture.lunaClientSet,
		pod2.GetNamespace(),
		pod2.GetName(),
		*waitTimeout,
	))

	// let's scale back to 2
	require.NoError(t, retry.RetryOnConflict(retry.DefaultRetry, func() error {
		if err := fixture.lunaClient.Get(ctx, deployRef, nginxDeploy); err != nil {
			return err
		}
		two := int32(2)
		nginxDeploy.Spec.Replicas = &two
		if err := fixture.lunaClient.Update(ctx, nginxDeploy); err != nil {
			return err
		}
		return nil
	}))
	err = e2etest.WaitForDeploymentRunning(
		ctx,
		t,
		fixture.lunaClientSet,
		nginxDeploy.GetNamespace(),
		nginxDeploy.GetName(),
		2,
		*waitTimeout,
	)
	require.NoError(t, err)

	// let's check if new deployment pods are running on the same nodes
	require.NoError(t, fixture.lunaClient.List(ctx, podList, &client.ListOptions{
		LabelSelector: deploySelector,
		Namespace:     nginxDeploy.GetNamespace(),
	}))
	numRunning := 0
	for _, pod := range podList.Items {
		if pod.Status.Phase == v1.PodRunning {
			numRunning += 1
			t.Logf("pod %s/%s running on node %s", pod.GetNamespace(), pod.GetName(), pod.Spec.NodeName)
			require.True(t, slices.Contains(nodeNames, pod.Spec.NodeName),
				"pod should reuse nodes %v created for previous replicas", nodeNames)
		}
	}
	require.True(t, numRunning >= 2, "deployment should be running full set of replicas")

	// delete nginx deployment
	err = fixture.lunaClient.Delete(ctx, nginxDeploy)
	require.NoError(t, err)
}

/*

GPU tests

*/

func TestSingleGpuJob(t *testing.T) {
	skipOnOKE(t) // Reduce overhead and avoid out-of-capacity failures
	fixture := SystestFixture(t)

	gpuJob := &batchv1.Job{}
	elotlk8s.LoadResourceFromYaml(t, "testdata/single-gpu-job.yaml", gpuJob)
	fixture.Job(gpuJob)
	fixture.Create(gpuJob)
	ctx := fixture.Context
	doubleWaitTimeout := *waitTimeout * 2

	// Can take extra time, due to retry for GPU instance availability
	require.NoError(
		t,
		e2etest.WaitForJobComplete(ctx, t, fixture.lunaClientSet, gpuJob.GetNamespace(), gpuJob.GetName(), doubleWaitTimeout),
		"job did not succeed in %s", doubleWaitTimeout,
	)

	podsList, err := fixture.lunaClientSet.CoreV1().Pods(gpuJob.GetNamespace()).List(ctx, metav1.ListOptions{
		LabelSelector: fmt.Sprintf("job-name=%s", gpuJob.GetName()),
	})
	require.NoError(t, err)
	require.NotEqual(t, 0, podsList.Items)
	pod := podsList.Items[0]

	nodeName := pod.Spec.NodeName
	node := fixture.GetNode(nodeName)
	t.Logf("pod %s/%s is running on node %s", pod.GetNamespace(), pod.GetName(), node.GetName())
	t.Logf("node %s is %s instance type", node.GetName(), node.GetLabels()["node.kubernetes.io/instance-type"])
	t.Logf("node %s is managed by %s", node.GetName(), node.GetLabels()["node.elotl.co/managed-by"])
}

func TestSpecifyGpuSku(t *testing.T) {
	skipOnOKE(t) // Reduce overhead and avoid out-of-capacity failures
	fixture := SystestFixture(t)
	ctx := fixture.Context
	gpuPod := &v1.Pod{}
	elotlk8s.LoadResourceFromYaml(t, "testdata/specify-gpu-sku.yaml", gpuPod)
	fixture.Pod(gpuPod)
	if *e2eLunaOKE {
		annotations := gpuPod.GetAnnotations()
		annotations["node.elotl.co/instance-gpu-skus"] = "V100"
		gpuPod.SetAnnotations(annotations)
	}
	fixture.Create(gpuPod)

	err := e2etest.WaitForPodInPhase(ctx, t, fixture.lunaClientSet, gpuPod.GetNamespace(), gpuPod.GetName(), v1.PodSucceeded, *waitTimeout)
	require.NoError(t, err)

	// check if pod's node's instance type
	var pod = fixture.GetPod(gpuPod.GetName())

	nodeName := pod.Spec.NodeName
	require.NotEmpty(t, nodeName, "pod has not node set")

	gpuNode := fixture.GetNode(nodeName)

	if *e2eLunaGKE {
		acceleratorType := gpuNode.GetLabels()["cloud.google.com/gke-accelerator"]
		require.Equal(t, "nvidia-tesla-t4", acceleratorType)
	} else {
		instanceType := gpuNode.GetLabels()["node.kubernetes.io/instance-type"]

		t.Logf("node %s is managed by %s", gpuNode.GetName(), gpuNode.GetLabels()["node.elotl.co/managed-by"])
		var gpuSubstring string
		switch {
		case *e2eLunaAKS:
			// should be T4 family, exact instance type depends on the availability of specific instance types
			gpuSubstring = "_T4_"
		case *e2eLunaOKE:
			// should be GPU3 family, exact instance type depends on the availability of specific instance types
			gpuSubstring = "GPU3"
		default:
			// should be g4dn family, exact instance type depends on the availability of specific instance types
			gpuSubstring = "g4dn."
		}
		require.Contains(
			t, instanceType, gpuSubstring,
			"pod %s/%s should be running on a node from %s family, is running on %s node which is %s",
			gpuPod.GetNamespace(), gpuPod.GetName(), gpuSubstring, gpuNode.GetName(), instanceType,
		)
	}
}

func TestBinPacking(t *testing.T) {
	fixture := SystestFixture(t)

	// This entire deployment of 6 replicas with 1 VCPU & 2GB should be fully
	// bin-packed on 2 nodes. This assumes that the bin packing configuration
	// is going to be 4 vcpu and 8G of memory.
	reader := strings.NewReader(`
apiVersion: apps/v1
kind: Deployment
metadata:
  name: nginx-bin-packing
  labels:
    luna-e2e-test: "true"
    luna-e2e-test-gke: "true"
spec:
  replicas: 6
  selector:
    matchLabels:
      app: nginx-bin-packing
  template:
    metadata:
      labels:
        app: nginx-bin-packing
        luna-e2e-test: "true"
        luna-e2e-test-gke: "true"
    spec:
      containers:
        - name: nginx-bin-packing
          image: docker.io/nginx
          resources:
            limits:
              cpu: "1"
              memory: "2G"
          ports:
            - containerPort: 80
`)
	deploy := &appsv1.Deployment{}
	require.NoError(t, yaml.NewYAMLOrJSONDecoder(reader, 4096).Decode(deploy))
	fixture.Deployment(deploy)
	fixture.Create(deploy)
	ctx := fixture.Context

	require.NoError(
		t,
		e2etest.WaitForDeploymentRunning(
			ctx,
			t,
			fixture.lunaClientSet,
			deploy.GetNamespace(),
			deploy.GetName(),
			6,
			*waitTimeout,
		),
	)

	podList := &v1.PodList{}
	sel, err := labels.Parse("app=nginx-bin-packing")
	require.NoError(t, err)
	err = fixture.lunaClient.List(ctx, podList, &client.ListOptions{Namespace: deploy.GetNamespace(), LabelSelector: sel})
	require.NoError(t, err, "cannot get pod list")
	require.Equal(t, len(podList.Items), 6)
	// Use the map as a set. We don’t want duplicate node names.
	nodes := make(map[string]struct{})
	for _, pod := range podList.Items {
		if strings.Contains(pod.Name, "nginx-bin-packing") {
			nodes[pod.Spec.NodeName] = struct{}{}
		}
	}

	// XXX: we need to do this for now because bin packing nodes may
	// not get scaled down fast enough.
	require.LessOrEqual(t, len(nodes), 6, "len(%#v) < 6", nodes)
	require.GreaterOrEqual(t, len(nodes), 2, "len(%#v) != 2", nodes)
	managedByRegexp := regexp.MustCompile(".*-bin-pack$")
	for nodeName := range nodes {
		node := &v1.Node{}
		err = fixture.lunaClient.Get(ctx, types.NamespacedName{Name: nodeName}, node)
		require.NoError(t, err, "cannot get node %s", nodeName)

		labels := node.GetLabels()
		require.Regexp(t, managedByRegexp, labels["node.elotl.co/managed-by"], "%s: %v", nodeName, labels)
		require.Regexp(t, managedByRegexp, labels["node.elotl.co/destination"], "%s: %v", nodeName, labels)
	}
}

func TestEKSTopAwareVolumeZoneAffinity(t *testing.T) {
	skipOnGKE(t)
	skipOnAKS(t)
	skipOnOKE(t)

	// This test checks that Luna respects AWS EBS zone affinity for pod with
	// bound pvc.
	//
	// This test requires:
	// 1. The EBS CSI driver be installed in the cluster.
	// 2. AmazonEBSCSIDriverPolicy attached to the node instance's profile role.
	fixture := SystestFixtureWithConfig(
		t,
		map[string]string{
			"placeBoundPVC":                  "true",
			"scaleDown.nodeUnneededDuration": "1m30s",
		},
	)

	// Apply StorageClass with zone affinity
	storageZone, exists := os.LookupEnv("AWS_EBS_ZONE")
	if !exists {
		t.Skip("skipping since test requires AWS_EBS_ZONE environment variable be set")
	}
	storageClassYaml := `apiVersion: storage.k8s.io/v1
kind: StorageClass
metadata:
  name: ebs-sc
provisioner: ebs.csi.aws.com
volumeBindingMode: WaitForFirstConsumer
allowedTopologies:
- matchLabelExpressions:
  - key: topology.ebs.csi.aws.com/zone
    values:
    - %s
`
	t.Logf("applying storage class w/zone affinity %s", storageZone)
	storageClassYaml = fmt.Sprintf(storageClassYaml, storageZone)
	storageClass := &storagev1.StorageClass{}
	fixture.ResourceCreate(storageClassYaml, storageClass)

	// Apply PersistentVolumeClaim for that StorageClass
	persistentVolumeClaimYaml := `apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: ebs-claim
spec:
  accessModes:
    - ReadWriteOnce
  storageClassName: ebs-sc
  resources:
    requests:
      storage: 4Gi
`
	t.Logf("applying persistent volume claim for storage class")
	persistentVolumeClaim := &v1.PersistentVolumeClaim{}
	fixture.ResourceCreate(persistentVolumeClaimYaml, persistentVolumeClaim)

	// Apply Pod with that PVC, this exercises StorageClass zone affine path
	podYaml := `apiVersion: v1
kind: Pod
metadata:
  name: app
spec:
  containers:
  - name: app
    image: docker.io/busybox:stable
    command: ["/bin/sh"]
    args: ["-c", "while true; do echo $(date -u) >> /data/out.txt; sleep 5; done"]
    volumeMounts:
    - name: persistent-storage
      mountPath: /data
  volumes:
  - name: persistent-storage
    persistentVolumeClaim:
      claimName: ebs-claim
`
	t.Logf("creating pod that uses persistent volume claim; this will create pv in sc zone")
	pvcPod1 := &v1.Pod{}
	fixture.Resource(podYaml, pvcPod1)
	fixture.Pod(pvcPod1)
	fixture.Create(pvcPod1)

	// Wait for pod running, pod will stay pending if it is not placed in sc affine zone
	t.Logf("waiting for pod %s/%s to reach running state; indicates correct sc zone affinity placement",
		pvcPod1.GetNamespace(), pvcPod1.GetName())
	ctx := fixture.Context
	err := e2etest.WaitForPodInPhase(ctx, t, fixture.lunaClientSet, pvcPod1.GetNamespace(),
		pvcPod1.GetName(), v1.PodRunning, *waitTimeout)
	require.NoError(t, err)

	// Get pod node
	var pod = fixture.GetPod(pvcPod1.GetName())
	nodeName := pod.Spec.NodeName
	require.NotEmpty(t, nodeName, "pvcPod1 has no node set")
	t.Logf("pod %s/%s is running on node %s", pod.GetNamespace(), pod.GetName(), nodeName)

	// Delete Pod
	t.Logf("deleting pod %s/%s", pvcPod1.GetNamespace(), pvcPod1.GetName())
	fixture.Delete(&pod)

	// Wait for pod's node to be removed
	t.Logf("waiting for deleted pod node %s to be removed", nodeName)
	err = wait.PollUntilContextTimeout(ctx, time.Second*10, *waitTimeout, true, func(_ context.Context) (done bool, err error) {
		node := &v1.Node{}
		err = fixture.lunaClient.Get(ctx, types.NamespacedName{Name: nodeName}, node)
		if err != nil && errors.IsNotFound(err) {
			return true, nil
		}
		return false, nil
	})
	require.NoError(t, err)

	// Re-Apply Pod with same PVC, this exercises PersistentVolume zone affine path
	t.Logf("re-creating pod that uses persistent volume claim, will use existing zone affine pv")
	pvcPod2 := &v1.Pod{}
	fixture.Resource(podYaml, pvcPod2)
	fixture.Pod(pvcPod2)
	fixture.Create(pvcPod2)

	// Wait for pod running, pod will stay pending if it is not placed in pv affine zone
	t.Logf("waiting for pod %s/%s to reach running state; indicates correct pv zone affinity placement",
		pvcPod2.GetNamespace(), pvcPod2.GetName())
	err = e2etest.WaitForPodInPhase(ctx, t, fixture.lunaClientSet, pvcPod2.GetNamespace(),
		pvcPod2.GetName(), v1.PodRunning, *waitTimeout)
	require.NoError(t, err)

	// Delete Pod, PVC, and SC; this deletes indirectly-created PV
	t.Logf("deleting pod %s/%s, pvc, and sc", pvcPod2.GetNamespace(), pvcPod2.GetName())
	err = fixture.lunaClient.Delete(ctx, pvcPod2)
	require.NoError(t, err, "cannot delete pvcPod2")
	err = fixture.lunaClient.Delete(ctx, persistentVolumeClaim)
	require.NoError(t, err, "cannot delete persistentVolumeClaim")
	err = fixture.lunaClient.Delete(ctx, storageClass)
	require.NoError(t, err, "cannot delete storageClass")
}

func TestGPUBinPacking(t *testing.T) {
	skipOnOKE(t) // Reduce overhead and avoid out-of-capacity failures
	fixture := SystestFixtureWithConfig(
		t,
		map[string]string{
			"binPackingNodeGPU":        "1",
			"binSelectPodGPUThreshold": "2",
			"daemonSetExclude":         "fluentbit-gke-256pd\\,fluentbit-gke-max\\,gke-metrics-agent-scaling-500\\,gke-metrics-agent-scaling-200\\,gke-metrics-agent-windows\\,pdcsi-node-windows\\,tpu-device-plugin",
		},
	)

	// Checking gpu bin packing inexpensively by placing 1 replica that requires GPU and ensuring
	// it's placed on a node is labeled with both managed-by and destination suffix set to -bin-pack.
	reader := strings.NewReader(`
apiVersion: apps/v1
kind: Deployment
metadata:
  name: gpu-bin-packing
  labels:
    luna-e2e-test: "true"
    luna-e2e-test-gke: "true"
spec:
  replicas: 1
  selector:
    matchLabels:
      app: gpu-bin-packing
  template:
    metadata:
      labels:
        app: gpu-bin-packing
        luna-e2e-test: "true"
        luna-e2e-test-gke: "true"
    spec:
      containers:
        - name: gpu-bin-packing
          image: docker.io/nginx
          resources:
            limits:
              cpu: "1"
              memory: "2G"
              nvidia.com/gpu: 1 # requesting 1 GPU
          ports:
            - containerPort: 80
`)
	deploy := &appsv1.Deployment{}
	require.NoError(t, yaml.NewYAMLOrJSONDecoder(reader, 4096).Decode(deploy))
	fixture.Deployment(deploy)
	fixture.Create(deploy)
	ctx := fixture.Context

	require.NoError(
		t,
		e2etest.WaitForDeploymentRunning(
			ctx,
			t,
			fixture.lunaClientSet,
			deploy.GetNamespace(),
			deploy.GetName(),
			1,
			*waitTimeout,
		),
	)

	podList := &v1.PodList{}
	sel, err := labels.Parse("app=gpu-bin-packing")
	require.NoError(t, err)
	err = fixture.lunaClient.List(ctx, podList, &client.ListOptions{Namespace: deploy.GetNamespace(), LabelSelector: sel})
	require.NoError(t, err, "cannot get pod list")
	require.Equal(t, len(podList.Items), 1)
	// Use the map as a set. We don’t want duplicate node names.
	nodes := make(map[string]struct{})
	for _, pod := range podList.Items {
		if strings.Contains(pod.Name, "gpu-bin-packing") {
			nodes[pod.Spec.NodeName] = struct{}{}
		}
	}

	managedByRegexp := regexp.MustCompile(".*-bin-pack$")
	for nodeName := range nodes {
		node := fixture.GetNode(nodeName)
		labels := node.GetLabels()
		require.Regexp(t, managedByRegexp, labels["node.elotl.co/managed-by"], "%s: %v", nodeName, labels)
		require.Regexp(t, managedByRegexp, labels["node.elotl.co/destination"], "%s: %v", nodeName, labels)
	}
}
