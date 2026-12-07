// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

// Package labelkeys defines the domain and prefixes used for every Luna label,
// annotation, finalizer and cloud resource tag key. All such keys must be built
// from these constants so the domain can be changed in one place.
//
// This package must not import any other package in this module, so that it
// can be used from all of them without import cycles.
package labelkeys

const (
	// Domain is the DNS domain that owns Luna's label and annotation keys.
	Domain = "elotl.co"

	// NodePrefix prefixes node labels and the pod annotations that configure
	// node selection, e.g. node.elotl.co/instance-gpu-skus.
	NodePrefix = "node." + Domain + "/"

	// PodPrefix prefixes pod labels and annotations that control how Luna
	// treats the pod itself, e.g. pod.elotl.co/ignore.
	PodPrefix = "pod." + Domain + "/"

	// TagPrefix prefixes cloud resource tags, e.g. elotl.co/nodeless-cluster/name.
	TagPrefix = Domain + "/"
)
