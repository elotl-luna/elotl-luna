// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package clusterstate

import (
	"testing"

	"github.com/elotl-luna/elotl-luna/pkg/configuration"
	"github.com/elotl-luna/elotl-luna/pkg/kubernetes"
	"github.com/stretchr/testify/assert"

	apiv1 "k8s.io/api/core/v1"
)

func TestClusterState(t *testing.T) {
	podList := apiv1.PodList{}
	nodeList := apiv1.NodeList{}

	kubernetes.LoadResourceFromYaml(t, "testdata/podlist_oke.yaml", &podList)
	kubernetes.LoadResourceFromYaml(t, "testdata/nodelist_oke.yaml", &nodeList)

	nodeLister := kubernetes.NewTestNodeLister(kubernetes.ToPointerNodeList(nodeList.Items))
	podLister := kubernetes.NewTestPodLister(kubernetes.ToPointerPodList(podList.Items))
	listers := kubernetes.NewListerRegistry(nodeLister, nil, podLister, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)

	nodeUsageMap, err := BuildNodeUsageMapForCluster(listers, configuration.NvidiaGpuLabel)
	assert.NoError(t, err)
	assert.Equal(t, len(nodeList.Items), len(nodeUsageMap))

	nodeName := "10.0.10.98"
	nodeUsage := nodeUsageMap[nodeName]
	nodeUtil := nodeUsage.Utilization(false)
	nodeUtilAllPods := nodeUsage.Utilization(true)

	assert.Equal(t, 6, len(nodeUsage.Pods))
	assert.Equal(t, float64(0.64), nodeUtilAllPods.CpuUtil)
	assert.Equal(t, float64(0.42799655653516194), nodeUtilAllPods.MemUtil)
	assert.True(t, nodeUtilAllPods.CpuUtil > nodeUtil.CpuUtil)
	assert.True(t, nodeUtilAllPods.MemUtil > nodeUtil.MemUtil)
	assert.Equal(t, nodeUtilAllPods.CpuUtil, nodeUtilAllPods.Utilization)
}
