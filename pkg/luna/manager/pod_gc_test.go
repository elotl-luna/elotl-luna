// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"testing"

	"github.com/elotl-luna/elotl-luna/pkg/kubernetes"
	"github.com/stretchr/testify/assert"

	apiv1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/labels"
)

type GCTestNodeLister struct {
	nodes []*apiv1.Node
}

func (f *GCTestNodeLister) Get(string) (*apiv1.Node, error) {
	return f.nodes[0], nil
}

func (f *GCTestNodeLister) List(_ labels.Selector) ([]*apiv1.Node, error) {
	return f.nodes, nil
}

func TestShouldGarbageCollectPod(t *testing.T) {
	t.Run("test gc failed nodeaffinity pod", func(t *testing.T) {
		pod := &apiv1.Pod{}
		pod.Name = "gcpod"
		pod.Status.Phase = apiv1.PodFailed
		pod.Status.Reason = "NodeAffinity"
		p := NewPodGC(nil, nil, nil)
		assert.True(t, p.shouldGarbageCollectPod(pod))
	})
	t.Run("test not gc running pod", func(t *testing.T) {
		pod := &apiv1.Pod{}
		pod.Name = "notgcpod"
		pod.Status.Phase = apiv1.PodRunning
		p := NewPodGC(nil, nil, nil)
		assert.False(t, p.shouldGarbageCollectPod(pod))
	})
	t.Run("test gc daemonset pod", func(t *testing.T) {
		pod := &apiv1.Pod{}
		kubernetes.LoadResourceFromYaml(t, "testdata/pod_datadog.yaml", pod)
		pod.Spec.NodeName = ""
		pod.Status.Phase = apiv1.PodRunning
		p := NewPodGC(nil, nil, nil)
		assert.True(t, p.shouldGarbageCollectPod(pod))
	})
	t.Run("test not gc daemonset pod", func(t *testing.T) {
		pod := &apiv1.Pod{}
		kubernetes.LoadResourceFromYaml(t, "testdata/pod_datadog.yaml", pod)
		node := &apiv1.Node{}
		nodes := []*apiv1.Node{node}
		p := NewPodGC(nil, &GCTestNodeLister{nodes: nodes}, nil)
		assert.False(t, p.shouldGarbageCollectPod(pod))
	})
}
