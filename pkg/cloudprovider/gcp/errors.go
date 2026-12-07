// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"strings"

	"k8s.io/klog/v2"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
)

type ErrorType string

const (
	ErrorInsufficientQuota         ErrorType = "InsufficientQuota"
	ErrorInstanceTypeOutOfStock    ErrorType = "InstanceTypeOutOfStock"
	ErrorIncompatibleOperation     ErrorType = "IncompatibleOperation"
	ErrorTooManyConcurrentOps      ErrorType = "TooManyConcurrentOps"
	ErrorInsufficientFreeAddresses ErrorType = "InsufficientFreeAddresses"
)

func getErrorFromMessage(errMessage string) ErrorType {
	var gcpError ErrorType
	switch {
	case strings.Contains(strings.ToLower(errMessage), "creation failed: quota"):
		// Example message: Instance '<INSTANCE_NAME>' creation failed: Quota '<QUOTA_NAME>' exceeded.
		gcpError = ErrorInsufficientQuota
	case strings.Contains(strings.ToLower(errMessage), "does not have enough resources available"):
		// Example message: The zone '<ZONE>' does not have enough resources available to fulfill the request.
		gcpError = ErrorInstanceTypeOutOfStock
	case strings.Contains(strings.ToLower(errMessage), "is running incompatible operation"):
		// Example message: Cluster is running incompatible operation <OPERATION>.
		gcpError = ErrorIncompatibleOperation
	case strings.Contains(strings.ToLower(errMessage), "hits the concurrent operations quota"):
		// Example message: cluster "CLUSTER_NAME" hits the concurrent operations quota VALUE
		gcpError = ErrorTooManyConcurrentOps
	case strings.Contains(strings.ToLower(errMessage), "insufficient free ip addresses in the ip range"):
		// Example message: Insufficient free IP addresses in the IP range
		gcpError = ErrorInsufficientFreeAddresses
	}
	klog.V(3).Infof("GCP error type (%s) derived from message: %s", gcpError, errMessage)
	return gcpError
}

// Location may be set to URL e.g. https://www.googleapis.com/compute/v1/projects/example-project/zones/us-central1-c
func getSimpleLocation(location string) string {
	locationSplit := strings.Split(location, "/")
	return locationSplit[len(locationSplit)-1]
}

func quotaError(location string) *cloudprovider.ScaleUpError {
	return &cloudprovider.ScaleUpError{
		Code:           cloudprovider.NodeCreationErrorLimitExceeded,
		NumFailedNodes: 1,
		Subnet:         getSimpleLocation(location),
	}
}

func capacityError(location string) *cloudprovider.ScaleUpError {
	return &cloudprovider.ScaleUpError{
		Code:           cloudprovider.NodeCreationErrorOutOfCapacity,
		NumFailedNodes: 1,
		Subnet:         getSimpleLocation(location),
	}
}

func incompatibleOperationError(location string) *cloudprovider.ScaleUpError {
	return &cloudprovider.ScaleUpError{
		Code:           cloudprovider.NodeCreationErrorIncompatibleOperation,
		NumFailedNodes: 1,
		Subnet:         getSimpleLocation(location),
	}
}

func tooManyOperationsError(location string) *cloudprovider.ScaleUpError {
	return &cloudprovider.ScaleUpError{
		Code:           cloudprovider.NodeCreationErrorTooManyConcurrentOps,
		NumFailedNodes: 1,
		Subnet:         getSimpleLocation(location),
	}
}

func insufficientFreeAddressesError(location string) *cloudprovider.ScaleUpError {
	return &cloudprovider.ScaleUpError{
		Code:           cloudprovider.NodeCreationErrorInsufficientFreeAddresses,
		NumFailedNodes: 1,
		Subnet:         getSimpleLocation(location),
	}
}

func scaleUpErrorFromMessage(message string, location, clusterLocation string) *cloudprovider.ScaleUpError {
	switch getErrorFromMessage(message) {
	case ErrorInsufficientQuota:
		return quotaError(location)
	case ErrorInstanceTypeOutOfStock:
		return capacityError(location)
	case ErrorIncompatibleOperation:
		return incompatibleOperationError(location)
	case ErrorTooManyConcurrentOps:
		return tooManyOperationsError(location)
	case ErrorInsufficientFreeAddresses:
		return insufficientFreeAddressesError(clusterLocation) // only 1 subnet per cluster
	}
	return nil
}

func packError(location string, errorType ErrorType) *string {
	var requestId = strings.Join([]string{"error", location, string(errorType)}, ":")
	return &requestId
}

func unpackError(requestId *string) (errorType ErrorType, location string, ok bool) {
	if after, found := strings.CutPrefix(*requestId, "error:"); found {
		if loc, errType, found := strings.Cut(after, ":"); found {
			location = loc
			errorType = ErrorType(errType)
			ok = true
			return
		} else {
			klog.Errorf("Unable to parse GCP error: %v", *requestId)
		}
	}
	return
}
