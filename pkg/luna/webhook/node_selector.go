// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package webhook

import (
	"maps"

	"github.com/elotl-luna/elotl-luna/pkg/luna"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/klog/v2"
)

func supportedNodeSelector(
	podName string,
	pod *corev1.Pod,
	placeNodeSelector bool,
	archFilter luna.ArchFilter,
) bool {
	if len(pod.Spec.NodeSelector) == 0 {
		klog.V(4).Infof("Pod %s/%s has no node selector", pod.Namespace, podName)
		return true
	}

	if placeNodeSelector {
		klog.Infof(
			"Pod %s/%s has an existing nodeSelector %v",
			pod.Namespace,
			podName,
			pod.Spec.NodeSelector,
		)
		return true
	}

	var (
		nodeSelector         = maps.Clone(pod.Spec.NodeSelector)
		archNodeSelector, ok = nodeSelector[corev1.LabelArchStable]
		supported            = true
	)
	// Validate this particular node selector works with Luna's configuration.
	if ok {
		delete(nodeSelector, corev1.LabelArchStable)
		if !archFilter.Supported(archNodeSelector) {
			klog.Infof(
				"Skipping pod %s/%s, unsupported architecture: %s",
				pod.Namespace,
				podName,
				archNodeSelector,
			)
			supported = false
		}
	}
	// If there are extra node selectors in the pod spec: they aren't supported.
	if len(nodeSelector) > 0 {
		klog.Infof(
			"Skipping pod %s/%s, unsupported node selectors: %v",
			pod.Namespace,
			podName,
			nodeSelector,
		)
		supported = false
	}
	return supported
}
