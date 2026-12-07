// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package luna

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
)

func waitForAnnotations(fixture *Fixture, name string, annotations map[string]string) {
	deadlineCtx, deadlineCancel := context.WithTimeout(fixture.Context, *waitTimeout)
	defer deadlineCancel()

	require.NoError(
		fixture.T,
		wait.PollUntilContextCancel(
			deadlineCtx,
			1*time.Second,
			false,
			func(ctx context.Context) (bool, error) {
				var c = fixture.lunaClientSet.CoreV1()
				var pod, err = c.Pods(fixture.Namespace).Get(ctx, name, metav1.GetOptions{})
				if err != nil {
					fixture.T.Logf("Unable to get pod %s/%s: %s", fixture.Namespace, name, err)
					return false, err
				}
				// Verify that all the annotations we expect are present
				for key, value := range annotations {
					if pod.Annotations[key] != value {
						return false, nil
					}
				}
				return true, nil
			},
		),
	)
}

func TestRetryPod(t *testing.T) {
	fixture := SystestFixtureWithConfig(t,
		map[string]string{
			"maxPodRetries":                          "1",
			"podRetryPeriod":                         "1s",
			"scaleUpTimeout":                         "1s",
			"placeNodeSelector":                      "true",
			"backoffDurations.scaleUpTimeoutBackoff": "0s",
		},
	)

	var pod = &v1.Pod{}
	const podYaml = `apiVersion: v1
kind: Pod
metadata:
  name: retry
spec:
  nodeSelector:
    do-not-run-on-node: true
  restartPolicy: OnFailure
  containers:
    - name: retry
      image: docker.io/nginx
`
	fixture.Resource(podYaml, pod)
	fixture.Pod(pod)
	fixture.Create(pod)

	pod, err := waitForPod(fixture.lunaClient, pod.Namespace, pod.Name)
	require.NoError(t, err)
	// Should be handled by Luna
	require.NotEmpty(t, pod.Spec.NodeSelector)

	waitForAnnotations(
		fixture,
		"retry",
		map[string]string{
			"pod.elotl.co/retry-count": "1",
			"pod.elotl.co/ignore":      "true",
		},
	)
	fixture.Delete(pod)
}
