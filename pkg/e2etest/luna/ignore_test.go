// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package luna

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"

	elotlk8s "github.com/elotl-luna/elotl-luna/pkg/kubernetes"
	"github.com/elotl-luna/elotl-luna/pkg/luna"
)

func waitForPod(client client.Client, namespace, name string) (*v1.Pod, error) {
	updatedPod := &v1.Pod{}
	ctx := context.TODO()
	err := wait.PollUntilContextTimeout(
		ctx,
		2*time.Second,
		*waitTimeout,
		false,
		func(_ context.Context) (bool, error) {
			err := client.Get(
				ctx,
				types.NamespacedName{Namespace: namespace, Name: name},
				updatedPod,
			)
			return (err == nil), err
		})
	return updatedPod, err
}

func ignorePod(fixture *Fixture, pod *v1.Pod) {
	fixture.Create(pod)

	pod, err := waitForPod(fixture.lunaClient, pod.Namespace, pod.Name)
	require.NoError(fixture.T, err)
	// Pod should be ignored by admission webhook, no node selector
	// node.elotl.co/destination should be set.
	require.Empty(
		fixture.T,
		pod.Spec.NodeSelector[luna.NodeSelectorKey],
		"%s is set: %v",
		luna.NodeSelectorKey,
		pod.Spec.NodeSelector,
	)

	// The pod will potentially run on a Luna node; we delete it to prevent interference with other tests.
	fixture.Delete(pod)
}

func ignorePodWithAnnotation(fixture *Fixture) {
	const podYaml = `apiVersion: v1
kind: Pod
metadata:
  name: ignore
  annotations:
    pod.elotl.co/ignore: "true"
spec:
  restartPolicy: OnFailure
  containers:
    - name: ignore
      image: docker.io/nginx
`
	var pod v1.Pod
	fixture.Resource(podYaml, &pod)
	fixture.Pod(&pod)
	ignorePod(fixture, &pod)
}

func ignorePodWithMissingLabel(fixture *Fixture) {
	const podYaml = `apiVersion: v1
kind: Pod
metadata:
  name: ignore-pod-with-missing-label
spec:
  restartPolicy: OnFailure
  containers:
    - name: ignore-pod-with-missing-label
      image: docker.io/nginx:latest
`
	// This pod will be ignored by luna, because it doesn't have a matching label
	var pod v1.Pod
	elotlk8s.ResourceFromString(fixture.T, podYaml, &pod)
	pod.SetNamespace(fixture.Namespace)
	ignorePod(fixture, &pod)
}

func ignorePodWithNodeSelector(fixture *Fixture) {
	const podYaml = `apiVersion: v1
kind: Pod
metadata:
  name: ignore-pod-with-node-selector
spec:
  restartPolicy: OnFailure
  containers:
    - name: ignore-pod-with-node-selector
      image: docker.io/nginx:latest
  nodeSelector:
    unsupported: selector
`
	// This pod will be ignored by luna, because it has an unsupported node
	// selector.
	var pod v1.Pod
	fixture.Resource(podYaml, &pod)
	fixture.Pod(&pod)
	ignorePod(fixture, &pod)
}

func TestIgnorePod(t *testing.T) {
	fixture := SystestFixture(t)

	ignorePodWithAnnotation(fixture)
	ignorePodWithMissingLabel(fixture)
	ignorePodWithNodeSelector(fixture)
}
