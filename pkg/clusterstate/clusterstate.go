// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package clusterstate

import (
	"strings"

	"github.com/elotl-luna/elotl-luna/pkg/kubernetes"
	apiv1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/labels"
)

func getPodsForNodes(listers kubernetes.ListerRegistry) (map[string][]*apiv1.Pod, error) {
	pods, err := listers.ScheduledPodLister().List(labels.Everything())

	if err != nil {
		return nil, err
	}
	podsForNodes := map[string][]*apiv1.Pod{}
	for _, p := range pods {
		podsForNodes[p.Spec.NodeName] = append(podsForNodes[p.Spec.NodeName], p)
	}

	return podsForNodes, nil
}

func BuildNodeUsageMapForCluster(listers kubernetes.ListerRegistry, gpuLabel string) (map[string]*NodeUsage, error) {
	podsForNodes, err := getPodsForNodes(listers)
	nodeUsageMap := make(map[string]*NodeUsage)
	if err != nil {
		return nil, err
	}

	for nodeName, pods := range podsForNodes {
		node, err := listers.AllNodeLister().Get(nodeName)
		if err != nil {
			if strings.Contains(err.Error(), "not found") {
				// node could be terminating and not found in the lister
				continue
			}
			return nil, err
		}

		nodeUsage := NewNodeUsage(node, gpuLabel)
		for _, pod := range pods {
			nodeUsage.AddPod(*pod)
		}

		nodeUsageMap[nodeName] = nodeUsage
	}

	return nodeUsageMap, nil
}
