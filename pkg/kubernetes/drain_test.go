// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func pod(annotations map[string]string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Annotations: annotations},
	}
}

func managedPod(name string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: name,
			Labels: map[string]string{
				PodManagedByKey: "luna",
			},
		},
	}
}

// TestBlockingPodReportedWhenBlocked verifies the drain contract that matters:
// when a pod blocks node removal, GetPodsForDeletionOnNodeDrain returns an empty
// pods list plus a non-nil *BlockingPod (with a reason) and a non-nil error. A
// caller must treat a non-nil blockingPod as authoritative "do not drain" for
// this pass rather than scoring the empty list as a complete drain.
func TestBlockingPodReportedWhenBlocked(t *testing.T) {
	blocked := managedPod("workload-0")
	canBeEvicted := func(_ *corev1.Pod, _ []*corev1.Pod) bool { return false }

	pods, dsPods, blockingPod, err := GetPodsForDeletionOnNodeDrain(
		[]*corev1.Pod{blocked},
		canBeEvicted,
		func(_ *corev1.Pod) bool { return false },
		false, // skipNodesWithSystemPods
		false, // skipNodesWithLocalStorage
		true,  // checkReferences (pod has no controller ref, so listers unused)
		nil,
		1,
		time.Now(),
	)

	require.Empty(t, pods)
	require.Empty(t, dsPods)
	require.NotNil(t, blockingPod)
	require.Equal(t, "workload-0", blockingPod.Pod.Name)
	require.Equal(t, NotEnoughPdb, blockingPod.Reason)
	require.Error(t, err)
}

// TestBlockingPodReasonNotReplicated verifies a blocking drain that is triggered
// before the PDB check (a not-replicated, not-safe-to-evict pod) also reports the
// blockage through *BlockingPod rather than returning a nil blockingPod that a
// caller could mistake for a clean, drainable result.
func TestBlockingPodReasonNotReplicated(t *testing.T) {
	notSafe := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "workload-b",
			Labels:      map[string]string{PodManagedByKey: "luna"},
			Annotations: map[string]string{FalsePodSafeToEvictKey: "true"},
		},
	}
	canBeEvicted := func(_ *corev1.Pod, _ []*corev1.Pod) bool { return true }

	pods, _, blockingPod, err := GetPodsForDeletionOnNodeDrain(
		[]*corev1.Pod{notSafe},
		canBeEvicted,
		func(_ *corev1.Pod) bool { return false },
		false, false, true, nil, 1, time.Now(),
	)

	require.Empty(t, pods)
	require.NotNil(t, blockingPod)
	require.Equal(t, "workload-b", blockingPod.Pod.Name)
	require.Equal(t, NotReplicated, blockingPod.Reason)
	require.Error(t, err)
}

func TestSafeToEvict(t *testing.T) {
	require.Equal(
		t,
		true,
		SafeToEvict(pod(map[string]string{})),
	)
	require.Equal(
		t,
		true,
		SafeToEvict(pod(map[string]string{"pod.elotl.co/do-not-evict": "false"})),
	)
	require.Equal(
		t,
		false,
		SafeToEvict(pod(map[string]string{"pod.elotl.co/do-not-evict": "true"})),
	)
	require.Equal(
		t,
		true,
		SafeToEvict(pod(map[string]string{
			"cluster-autoscaler.kubernetes.io/safe-to-evict": "true",
		})),
	)
	require.Equal(
		t,
		false,
		SafeToEvict(pod(map[string]string{
			"cluster-autoscaler.kubernetes.io/safe-to-evict": "false",
		})),
	)
	require.Equal(
		t,
		true,
		SafeToEvict(pod(map[string]string{
			"pod.elotl.co/do-not-evict":                      "false",
			"cluster-autoscaler.kubernetes.io/safe-to-evict": "true",
		})),
	)
	require.Equal(
		t,
		false,
		SafeToEvict(pod(map[string]string{
			"pod.elotl.co/do-not-evict":                      "true",
			"cluster-autoscaler.kubernetes.io/safe-to-evict": "true",
		})),
	)
	require.Equal(
		t,
		false,
		SafeToEvict(pod(map[string]string{
			"pod.elotl.co/do-not-evict":                      "false",
			"cluster-autoscaler.kubernetes.io/safe-to-evict": "false",
		})),
	)
	require.Equal(
		t,
		false,
		SafeToEvict(pod(map[string]string{
			"pod.elotl.co/do-not-evict":                      "true",
			"cluster-autoscaler.kubernetes.io/safe-to-evict": "false",
		})),
	)
}
