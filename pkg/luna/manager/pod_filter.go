// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"reflect"
	"time"

	appv1 "k8s.io/api/apps/v1"
	apiv1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	v1lister "k8s.io/client-go/listers/core/v1"
	v1storagelister "k8s.io/client-go/listers/storage/v1"
	"k8s.io/klog/v2"

	"github.com/elotl-luna/elotl-luna/pkg/configuration"
)

const (
	WaitingForNode = "waiting for node"
	Ignored        = "ignored"
)

// Return subset of pods with matching values for zone affinity, zone spread, and host spread; they can
// be considered as a group.  Note: Luna does not expect pods to have both zone affinity & zone spread set.
func filterOutMismatchedZoneAffinityPods(
	allUnschedulablePods []*apiv1.Pod,
	pvcLister v1lister.PersistentVolumeClaimLister,
	pvLister v1lister.PersistentVolumeLister,
	scLister v1storagelister.StorageClassLister,
) ([]*apiv1.Pod, []*apiv1.Pod) {
	var remainingPods []*apiv1.Pod
	if len(allUnschedulablePods) <= 1 {
		return allUnschedulablePods, remainingPods
	}

	refPod := allUnschedulablePods[0]
	zoneAffinityMatchedUnschedulablePods := []*apiv1.Pod{refPod}
	refZoneAffinity := configuration.GetPodOrBoundPVCZoneAffinity(refPod, pvcLister, pvLister, scLister)
	refZoneSpread := configuration.GetPodZoneSpread(refPod)
	refHostSpread := configuration.GetPodHostSpread(refPod)
	for _, pod := range allUnschedulablePods[1:] {
		podZoneAffinity := configuration.GetPodOrBoundPVCZoneAffinity(pod, pvcLister, pvLister, scLister)
		podZoneSpread := configuration.GetPodZoneSpread(pod)
		podHostSpread := configuration.GetPodHostSpread(pod)
		if refZoneSpread == podZoneSpread && reflect.DeepEqual(refZoneAffinity, podZoneAffinity) &&
			refHostSpread == podHostSpread &&
			(!refHostSpread || configuration.IsHostSpreadConfigMatch(refPod, pod)) {
			zoneAffinityMatchedUnschedulablePods = append(zoneAffinityMatchedUnschedulablePods, pod)
		} else {
			klog.V(3).Infof("Pod %s does not have the same zone affinity and spread as pod %s",
				pod.Name, allUnschedulablePods[0].Name)
			remainingPods = append(remainingPods, pod)
		}
	}
	return zoneAffinityMatchedUnschedulablePods, remainingPods
}

// Filter out pods that are too recent or have already been covered.
//
// Consider pods old than newPodScaleUpDelay old as unschedulable.
// If a pod is too young, we want to give the scheduler some time to schedule it.
// Consider pods that have not been covered by a previous scaling up decision.
func podsToConsider(
	pods []*apiv1.Pod,
	now time.Time,
	waitPeriod time.Duration,
	previouslyCoveredPods map[string]string,
) []*apiv1.Pod {
	if len(pods) < 1 {
		return nil
	}
	var (
		newPods         []*apiv1.Pod
		cutOffTimestamp = now.Add(-waitPeriod)
		l               = klog.V(3)
	)
	for _, pod := range pods {
		var creationTime = pod.CreationTimestamp.Time
		if creationTime.After(cutOffTimestamp) {
			l.Infof(
				"Pod %s is %.3f seconds old, too new to consider for scaling",
				pod.Name,
				cutOffTimestamp.Sub(creationTime).Seconds(),
			)
			continue
		}
		switch requestId := previouslyCoveredPods[pod.Name]; requestId {
		case "":
			// requestId == "" means the pod wasn't covered
			newPods = append(newPods, pod)
		case WaitingForNode:
			l.Infof(
				"Pod %s workrequest completed, waiting for node placement...",
				pod.Name,
			)
		case Ignored:
			l.Infof("Pod %s is ignored", pod.Name)
		default:
			l.Infof(
				"Pod %s was covered by in progress workrequest %s",
				pod.Name,
				requestId,
			)
		}
	}
	return newPods
}

func filterOutExcludedDaemonSets(
	daemonSets []*appv1.DaemonSet,
	daemonsetExclSet sets.Set[string],
	daemonsetExclDes0 bool,
) []*appv1.DaemonSet {
	var filteredDaemonSets []*appv1.DaemonSet
	for _, ds := range daemonSets {
		switch {
		case daemonsetExclSet.Has(ds.GetName()):
			klog.V(3).Infof("Excluding daemonset %s as per list in daemonSetExclude", ds.GetName())
		case daemonsetExclDes0 && (ds.Status.DesiredNumberScheduled == 0):
			klog.V(3).Infof("Excluding daemonset %s with Desired=0 as per daemonSetExcludeDesired0", ds.GetName())
		default:
			filteredDaemonSets = append(filteredDaemonSets, ds)
		}
	}
	return filteredDaemonSets
}
