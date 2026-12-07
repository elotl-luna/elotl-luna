// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package cloudprovider

import (
	"maps"

	"k8s.io/klog/v2"
)

// Return a copy of labels without the scale request id label.
func CleanNodeLabels(labels map[string]string) map[string]string {
	var r = maps.Clone(labels)
	delete(r, ScaleRequestNodeLabelKey)
	return r
}

func NodeLabelsMatch(orig, new map[string]string) bool {
	var o = CleanNodeLabels(orig)
	var n = CleanNodeLabels(new)

	var match = maps.Equal(o, n)
	if !match {
		klog.V(2).Infof("Node labels mismatch %s != %s", o, n)
	}
	return match
}
