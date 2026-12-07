// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"time"

	apiv1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/klog/v2"
)

const (
	// PodLongTerminatingExtraThreshold - time after which a pod, that is terminating and that has run over its terminationGracePeriod, should be ignored and considered as deleted
	PodLongTerminatingExtraThreshold = 30 * time.Second
)

// from pkg/apis/scheduling/types.go
const (
	// DefaultPriorityWhenNoDefaultClassExists is used to set priority of pods
	// that do not specify any priority class and there is no priority class
	// marked as default.
	DefaultPriorityWhenNoDefaultClassExists = 0
	// HighestUserDefinablePriority is the highest priority for user defined priority classes. Priority values larger than 1 billion are reserved for Kubernetes system use.
	HighestUserDefinablePriority = int32(1000000000)
	// SystemCriticalPriority is the beginning of the range of priority values for critical system components.
	SystemCriticalPriority = 2 * HighestUserDefinablePriority
	// SystemPriorityClassPrefix is the prefix reserved for system priority class names. Other priority
	// classes are not allowed to start with this prefix.
	// NOTE: In order to avoid conflict of names with user-defined priority classes, all the names must
	// start with SystemPriorityClassPrefix.
	SystemPriorityClassPrefix = "system-"
	// SystemClusterCritical is the system priority class name that represents cluster-critical.
	SystemClusterCritical = SystemPriorityClassPrefix + "cluster-critical"
	// SystemNodeCritical is the system priority class name that represents node-critical.
	SystemNodeCritical = SystemPriorityClassPrefix + "node-critical"
)

// IsDaemonSetPod returns true if the Pod should be considered as Pod managed by a DaemonSet
func IsDaemonSetPod(pod *apiv1.Pod) bool {
	controllerRef := metav1.GetControllerOf(pod)
	if controllerRef != nil && controllerRef.Kind == "DaemonSet" {
		return true
	}

	return false
}

// IsMirrorPod checks whether the pod is a mirror pod.
func IsMirrorPod(pod *apiv1.Pod) bool {
	if pod.Annotations == nil {
		return false
	}
	_, found := pod.Annotations[apiv1.MirrorPodAnnotationKey]
	return found
}

// IsCriticalPod returns true if pod's priority is greater than or equal to SystemCriticalPriority.
func IsCriticalPod(pod *apiv1.Pod) bool {
	priority := pod.Spec.Priority
	return priority != nil && *priority >= SystemCriticalPriority
}

// IsNodeCriticalPod checks if the given pod is a system-node-critical
func IsNodeCriticalPod(pod *apiv1.Pod) bool {
	return IsCriticalPod(pod) && (pod.Spec.PriorityClassName == SystemNodeCritical)
}

// IsPodLongTerminating checks if a pod has been terminating for a long time (pod's terminationGracePeriod + an additional const buffer)
func IsPodLongTerminating(pod *apiv1.Pod, currentTime time.Time) bool {
	// pod has not even been deleted
	if pod.DeletionTimestamp == nil {
		return false
	}

	gracePeriod := pod.Spec.TerminationGracePeriodSeconds
	if gracePeriod == nil {
		defaultGracePeriod := int64(apiv1.DefaultTerminationGracePeriodSeconds)
		gracePeriod = &defaultGracePeriod
	}
	return pod.DeletionTimestamp.Time.Add(time.Duration(*gracePeriod) * time.Second).Add(PodLongTerminatingExtraThreshold).Before(currentTime)
}

func PodToleratesNodeTaints(podSpec *apiv1.PodSpec, nodeTaints []apiv1.Taint) bool {
	if len(nodeTaints) == 0 {
		return true
	}

	if len(podSpec.Tolerations) == 0 && len(nodeTaints) > 0 {
		return false
	}
	if len(nodeTaints) > len(podSpec.Tolerations) {
		return false
	}

	allTaintsTolerated := true
	taintTolerated := false
	for _, taint := range nodeTaints {
		for _, toleration := range podSpec.Tolerations {
			if toleration.ToleratesTaint(klog.Background(), &taint, false) {
				taintTolerated = true
				break
			}
		}

		if !taintTolerated {
			allTaintsTolerated = false
			break
		}
	}
	return allTaintsTolerated
}

func IsPodUnschedulable(podStatus *apiv1.PodStatus) bool {
	for _, podCondition := range podStatus.Conditions {
		if podCondition.Status == apiv1.ConditionFalse &&
			podCondition.Reason == apiv1.PodReasonUnschedulable &&
			podCondition.Type == apiv1.PodScheduled {
			return true
		}
	}
	return false
}
