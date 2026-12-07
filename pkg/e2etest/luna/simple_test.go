// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package luna

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	batchv1 "k8s.io/api/batch/v1"
	v1 "k8s.io/api/core/v1"

	"github.com/elotl-luna/elotl-luna/pkg/e2etest"
	elotlk8s "github.com/elotl-luna/elotl-luna/pkg/kubernetes"
	"github.com/elotl-luna/elotl-luna/pkg/luna"
)

// This test is used to verify
func TestSingleDeploymentWithService(t *testing.T) {
	fixture := SystestFixture(t)

	var serviceYaml = `apiVersion: v1
kind: Service
metadata:
  name: single-deployment-with-service
  labels:
    app: single-deployment-with-service
    luna-e2e-test: "true"
    luna-e2e-test-gke: "true"
spec:
  ports:
    - port: 8080
      targetPort: 80
      protocol: TCP
      name: http
  selector:
    app: single-deployment-with-service
`
	nginxSvc := &v1.Service{}
	fixture.Resource(serviceYaml, nginxSvc)
	fixture.Service(nginxSvc)
	fixture.Create(nginxSvc)

	var podYaml = fmt.Sprintf(`apiVersion: v1
kind: Pod
metadata:
  name: nginx-%s
  labels:
    app: single-deployment-with-service
spec:
  containers:
    - name: nginx
      image: docker.io/nginx
      resources:
        limits:
          cpu: "1"
          memory: "1G"
      ports:
        - containerPort: 80
`, fixture.SystestId)
	nginx := &v1.Pod{}
	fixture.Resource(podYaml, nginx)
	fixture.Pod(nginx)
	fixture.Create(nginx)

	require.NoError(
		t,
		e2etest.WaitForPodInPhase(
			fixture.Context,
			t,
			fixture.lunaClientSet,
			nginx.GetNamespace(),
			nginx.GetName(),
			v1.PodRunning,
			*waitTimeout,
		),
	)

	var jobYaml = `apiVersion: batch/v1
kind: Job
metadata:
  name: single-deployment-curl
spec:
  template:
    metadata:
      labels:
        luna-e2e-test: "true"
        luna-e2e-test-gke: "true"
    spec:
      containers:
        - name: curl-nginx
          image: docker.io/curlimages/curl
          command: ["curl", "-v", "single-deployment-with-service:8080"]
      restartPolicy: Never
`
	curlJob := &batchv1.Job{}
	elotlk8s.ResourceFromString(t, jobYaml, curlJob)
	fixture.Job(curlJob)
	fixture.Create(curlJob)

	require.NoError(
		t,
		e2etest.WaitForJobComplete(
			fixture.Context,
			t,
			fixture.lunaClientSet,
			curlJob.GetNamespace(),
			curlJob.GetName(),
			*waitTimeout,
		), "job did not succeed in %s", *waitTimeout)

	// Verify the labels are correctly applied to the node
	var pod = fixture.GetPod(nginx.GetName())
	var node = fixture.GetNode(pod.Spec.NodeName)
	require.Subset(
		fixture.T,
		node.GetLabels(),
		map[string]string{
			luna.NodeModeKey:      string(luna.BinPackingMode),
			luna.NodeCreatedByKey: string(luna.NodeCreatedByValue),
			luna.NodeManagedByKey: luna.BinPackingAppName(fixture.SystestId),
		},
	)
}
