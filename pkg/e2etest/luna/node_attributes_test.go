// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package luna

import (
	"testing"

	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"

	"github.com/elotl-luna/elotl-luna/pkg/e2etest"
)

func TestLabelsTaintsNodeSelector(t *testing.T) {
	// XXX OKE doesn't support node taints
	skipOnOKE(t)

	fixture := SystestFixtureWithConfig(t,
		map[string]string{
			"nodeLabels.foo": "foo",
			"nodeTaints[0]":  "foo=foo:NoSchedule",
		},
	)

	var pod = &v1.Pod{}
	const podYaml = `apiVersion: v1
kind: Pod
metadata:
  name: labels-taints
spec:
  containers:
    - name: labels-taints
      image: docker.io/nginx
  nodeSelector:
    kubernetes.io/arch: amd64
  tolerations:
    - key: "foo"
      value: "foo"
      operator: "Equal"
      effect: "NoSchedule"
`
	fixture.Resource(podYaml, pod)
	fixture.Pod(pod)
	fixture.Create(pod)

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

	var runningPod = fixture.GetPod(pod.GetName())
	var node = fixture.GetNode(runningPod.Spec.NodeName)
	require.Subset(
		fixture.T,
		node.GetLabels(),
		map[string]string{"foo": "foo"},
	)
	require.Contains(
		t,
		node.Spec.Taints,
		v1.Taint{Key: "foo", Value: "foo", Effect: v1.TaintEffectNoSchedule},
	)

	fixture.Delete(pod)
}
