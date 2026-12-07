// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"testing"

	acs "github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/containerservice/armcontainerservice/v9"
	"github.com/stretchr/testify/assert"
	v1 "k8s.io/api/core/v1"
)

func makeTaints(taints []v1.Taint) []*string {
	nodeTaints := make([]*string, 0, len(taints))
	for _, t := range taints {
		var x = t.ToString()
		nodeTaints = append(nodeTaints, &x)
	}
	return nodeTaints
}

func pool(
	nodeType string,
	labels map[string]string,
	taints []v1.Taint,
) *acs.AgentPool {
	nodeLabels := make(map[string]*string)
	for k, v := range labels {
		var x = v
		nodeLabels[k] = &x
	}
	var name = "name"
	return &acs.AgentPool{
		Name: &name,
		Properties: &acs.ManagedClusterAgentPoolProfileProperties{
			VMSize:     &nodeType,
			NodeLabels: nodeLabels,
			NodeTaints: makeTaints(taints),
		},
	}
}

func TestMatchNodePoolConfig(t *testing.T) {
	npMatch := matchNodePoolConfig(
		pool("type", nil, nil),
		"type",
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		false,
	)
	assert.True(
		t,
		npMatch,
	)
	ntMatch := nodeTypeMatch(
		pool("type", nil, nil),
		"type",
	)
	assert.True(
		t,
		ntMatch,
	)
	ntMatchSpot := priceTypeMatch(
		pool("type", nil, nil),
		"type",
		true,
	)
	assert.False(
		t,
		ntMatchSpot,
	)

	npMatch = matchNodePoolConfig(
		pool("type1", nil, nil),
		"type2",
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		false,
	)
	assert.False(
		t,
		npMatch,
	)
	ntMatch = nodeTypeMatch(
		pool("type1", nil, nil),
		"type2",
	)
	assert.False(
		t,
		ntMatch,
	)

	var labels = map[string]string{
		"foo": "foo",
		"bar": "bar",
	}
	npMatch = matchNodePoolConfig(
		pool("type", labels, nil),
		"type",
		labels,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		false,
	)
	assert.True(
		t,
		npMatch,
	)

	var taints = []v1.Taint{
		{Key: "foo", Value: "foo", Effect: v1.TaintEffectNoSchedule},
		{Key: "bar", Value: "bar", Effect: v1.TaintEffectNoExecute},
	}
	npMatch = matchNodePoolConfig(
		pool("type", labels, taints),
		"type",
		labels,
		taints,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		false,
	)
	assert.True(
		t,
		npMatch,
	)

	var maxPodsPool = pool("type", nil, nil)
	var maxPodsPerNode = int32(42)
	maxPodsPool.Properties.MaxPods = &maxPodsPerNode
	npMatch = matchNodePoolConfig(
		maxPodsPool,
		"type",
		nil,
		nil,
		&maxPodsPerNode,
		nil,
		nil,
		nil,
		nil,
		nil,
		false,
	)
	assert.True(
		t,
		npMatch,
	)

	npMatch = matchNodePoolConfig(
		pool("type", nil, nil),
		"type",
		nil,
		nil,
		&maxPodsPerNode,
		nil,
		nil,
		nil,
		nil,
		nil,
		false,
	)
	assert.False(
		t,
		npMatch,
	)

	npMatch = matchNodePoolConfig(
		maxPodsPool,
		"type",
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		false,
	)
	assert.False(
		t,
		npMatch,
	)

	npMatch = matchNodePoolConfig(
		pool("type", labels, nil),
		"type",
		map[string]string{"other": "labels"},
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		false,
	)
	assert.False(
		t,
		npMatch,
	)

	npMatch = matchNodePoolConfig(
		pool("type", labels, taints),
		"type",
		labels,
		[]v1.Taint{{Key: "foo", Value: "bar", Effect: v1.TaintEffectNoSchedule}},
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		false,
	)
	assert.False(
		t,
		npMatch,
	)

	var spotPool = pool("type", nil, nil)
	var spotProfile = acs.ScaleSetPrioritySpot
	spotPool.Properties.ScaleSetPriority = &spotProfile
	npMatch = matchNodePoolConfig(
		spotPool,
		"type",
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		true,
	)
	assert.True(
		t,
		npMatch,
	)

	var imageStreamingPool = pool("type", nil, nil)
	var enableImageStreaming = true
	npMatch = matchNodePoolConfig(
		imageStreamingPool,
		"type",
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		&enableImageStreaming,
		false,
	)
	assert.False(
		t,
		npMatch,
	)

	enableImageStreaming = false
	npMatch = matchNodePoolConfig(
		imageStreamingPool,
		"type",
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		&enableImageStreaming,
		false,
	)
	assert.True(
		t,
		npMatch,
	)

	var imageStreaming = true
	var artifactStreamingProfile = acs.AgentPoolArtifactStreamingProfile{Enabled: &imageStreaming}
	imageStreamingPool.Properties.ArtifactStreamingProfile = &artifactStreamingProfile
	npMatch = matchNodePoolConfig(
		imageStreamingPool,
		"type",
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		false,
	)
	assert.False(
		t,
		npMatch,
	)
	npMatch = matchNodePoolConfig(
		imageStreamingPool,
		"type",
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		&enableImageStreaming,
		false,
	)
	assert.False(
		t,
		npMatch,
	)
	enableImageStreaming = true
	npMatch = matchNodePoolConfig(
		imageStreamingPool,
		"type",
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		&enableImageStreaming,
		false,
	)
	assert.True(
		t,
		npMatch,
	)
	imageStreaming = false
	npMatch = matchNodePoolConfig(
		imageStreamingPool,
		"type",
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		&enableImageStreaming,
		false,
	)
	assert.False(
		t,
		npMatch,
	)
}

func fakeManagedClusterAgentPoolProfileProperties(
	enableUltraSSD *bool,
	kubeletDiskType *acs.KubeletDiskType,
	osDiskSizeGB *int32,
	osDiskType *acs.OSDiskType,
) *acs.ManagedClusterAgentPoolProfileProperties {
	return &acs.ManagedClusterAgentPoolProfileProperties{
		EnableUltraSSD:  enableUltraSSD,
		KubeletDiskType: kubeletDiskType,
		OSDiskSizeGB:    osDiskSizeGB,
		OSDiskType:      osDiskType,
	}
}

func TestMatchNodePoolDiskConfiguration(t *testing.T) {
	var (
		True               = true
		f                  = false
		kOs                = acs.KubeletDiskTypeOS
		kTemporary         = acs.KubeletDiskTypeTemporary
		size1        int32 = 1
		size2        int32 = 2
		odtManaged         = acs.OSDiskTypeManaged
		odtEphemeral       = acs.OSDiskTypeEphemeral
	)

	assert.True(
		t,
		matchNodePoolDiskConfiguration(
			fakeManagedClusterAgentPoolProfileProperties(
				nil, nil, nil, nil,
			),
			nil, nil, nil, nil,
		),
	)
	assert.True(
		t,
		matchNodePoolDiskConfiguration(
			fakeManagedClusterAgentPoolProfileProperties(
				&True, nil, nil, nil,
			),
			&True, nil, nil, nil,
		),
	)
	assert.True(
		t,
		matchNodePoolDiskConfiguration(
			fakeManagedClusterAgentPoolProfileProperties(
				&f, nil, nil, nil,
			),
			&f, nil, nil, nil,
		),
	)
	assert.False(
		t,
		matchNodePoolDiskConfiguration(
			fakeManagedClusterAgentPoolProfileProperties(
				nil, nil, nil, nil,
			),
			&f, nil, nil, nil,
		),
	)
	assert.False(
		t,
		matchNodePoolDiskConfiguration(
			fakeManagedClusterAgentPoolProfileProperties(
				&True, nil, nil, nil,
			),
			&f, nil, nil, nil,
		),
	)
	assert.True(
		t,
		matchNodePoolDiskConfiguration(
			fakeManagedClusterAgentPoolProfileProperties(
				nil, &kOs, nil, nil,
			),
			nil, &kOs, nil, nil,
		),
	)
	assert.False(
		t,
		matchNodePoolDiskConfiguration(
			fakeManagedClusterAgentPoolProfileProperties(
				nil, &kOs, nil, nil,
			),
			nil, &kTemporary, nil, nil,
		),
	)
	assert.True(
		t,
		matchNodePoolDiskConfiguration(
			fakeManagedClusterAgentPoolProfileProperties(
				nil, nil, &size1, nil,
			),
			nil, nil, &size1, nil,
		),
	)
	assert.False(
		t,
		matchNodePoolDiskConfiguration(
			fakeManagedClusterAgentPoolProfileProperties(
				nil, nil, &size1, nil,
			),
			nil, nil, &size2, nil,
		),
	)
	assert.True(
		t,
		matchNodePoolDiskConfiguration(
			fakeManagedClusterAgentPoolProfileProperties(
				nil, nil, nil, &odtEphemeral,
			),
			nil, nil, nil, &odtEphemeral,
		),
	)
	assert.False(
		t,
		matchNodePoolDiskConfiguration(
			fakeManagedClusterAgentPoolProfileProperties(
				nil, nil, nil, &odtEphemeral,
			),
			nil, nil, nil, &odtManaged,
		),
	)
}
