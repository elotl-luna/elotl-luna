// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package luna

import (
	"fmt"

	k8s "github.com/elotl-luna/elotl-luna/pkg/kubernetes"
)

// NodePoolName :
// on EKS, clusterId (cluster name) can be up to 100 characters
// but the node group name is limited to 63 characters
// on GKE, nodepool name is limited to 40 characters
// GKE: Node pool names must start with a lowercase letter followed by up to 39 lowercase letters, numbers, or hyphens.
// They can't end with a hyphen. You cannot change the node pool's name once it's created
// on AKS node pool name is limited to 6 or 12 characters only!
// AKS: The name of a node pool must start with a lowercase letter and can only contain alphanumeric characters.
// For Linux node pools the length must be between 1 and 12 characters,
// for Windows node pools the length must be between 1 and 6 characters.
func NodePoolName(reqUID, appName, cloudProvider string) string {
	reqUIDHash := k8s.ComputeShortHashFromString(reqUID)
	switch cloudProvider {
	case CloudProviderAWS:
		const nameCharLimit = 63
		if len(appName) > nameCharLimit-len(reqUIDHash) {
			appName = appName[:nameCharLimit-len(reqUIDHash)-1]
		}
		return fmt.Sprintf("%s-%s", appName, reqUIDHash)
	case CloudProviderGoogle:
		const nameCharLimit = 40
		if len(appName) > nameCharLimit-len(reqUIDHash) {
			appName = appName[:nameCharLimit-len(reqUIDHash)-1]
		}
		return fmt.Sprintf("%s-%s", appName, reqUIDHash)
	case CloudProviderAzure:
		return fmt.Sprintf("np%s", reqUIDHash)
	case CloudProviderOCI:
		return fmt.Sprintf("np%s", reqUIDHash)
	default:
		panic("unknown cloud provider " + cloudProvider)
	}
}
