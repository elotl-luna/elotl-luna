// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package webhook

import (
	"testing"

	"github.com/elotl-luna/elotl-luna/pkg/luna"
	"github.com/stretchr/testify/assert"
	corev1 "k8s.io/api/core/v1"
)

func callSupportedNodeSelector(
	nodeSelector map[string]string,
	placeNodeSelector bool,
	archFilter luna.ArchFilter,
) bool {
	var pod = &corev1.Pod{
		Spec: corev1.PodSpec{NodeSelector: nodeSelector},
	}
	return supportedNodeSelector("my-pod", pod, placeNodeSelector, archFilter)
}

func TestSupportedNodeSelectorTrue(t *testing.T) {
	assert.True(t, callSupportedNodeSelector(nil, false, luna.ArchFilterAmd64Only))
	assert.True(t, callSupportedNodeSelector(
		map[string]string{"foo": "bar"}, true, luna.ArchFilterAmd64Only,
	))
	assert.True(t, callSupportedNodeSelector(
		map[string]string{"kubernetes.io/arch": "amd64"},
		false,
		luna.ArchFilterAmd64Only,
	))
	assert.True(t, callSupportedNodeSelector(
		map[string]string{"kubernetes.io/arch": "arm64"},
		false,
		luna.ArchFilterArm64Only,
	))
	for _, arch := range []string{"amd64", "arm64"} {
		for _, filter := range []luna.ArchFilter{
			luna.ArchFilterAmd64Default,
			luna.ArchFilterArm64Default,
			luna.ArchFilterAny,
		} {
			assert.True(t, callSupportedNodeSelector(
				map[string]string{"kubernetes.io/arch": arch},
				false,
				filter,
			))
		}
	}
}

func TestSupportedNodeSelectorFalse(t *testing.T) {
	assert.False(t, callSupportedNodeSelector(
		map[string]string{"foo": "bar"}, false, luna.ArchFilterAmd64Only,
	))
	assert.False(t, callSupportedNodeSelector(
		map[string]string{
			"kubernetes.io/arch": "amd64",
			"foo":                "bar",
		},
		false,
		luna.ArchFilterAmd64Only,
	))
	assert.False(t, callSupportedNodeSelector(
		map[string]string{
			"kubernetes.io/arch": "arm64",
		},
		false,
		luna.ArchFilterAmd64Only,
	))
	assert.False(t, callSupportedNodeSelector(
		map[string]string{
			"kubernetes.io/arch": "amd64",
		},
		false,
		luna.ArchFilterArm64Only,
	))
	assert.False(t, callSupportedNodeSelector(
		map[string]string{
			"kubernetes.io/arch": "unknown",
		},
		false,
		luna.ArchFilterAny,
	))
}
