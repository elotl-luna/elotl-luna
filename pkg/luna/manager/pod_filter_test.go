// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	apiv1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/elotl-luna/elotl-luna/pkg/kubernetes"
)

func TestFilterOutYoungPods(t *testing.T) {
	newPodScaleUpDelay := time.Duration(30 * time.Second)
	time1, _ := time.Parse(time.RFC3339, "2021-08-01T22:24:48Z")
	time2, _ := time.Parse(time.RFC3339, "2021-09-01T22:25:30Z")
	time3, _ := time.Parse(time.RFC3339, "2023-09-09T23:19:34Z")

	var (
		pod = func(name string, t time.Time) apiv1.Pod {
			return apiv1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name:              name,
					CreationTimestamp: metav1.Time{Time: t.Add(-time.Second)},
				},
			}
		}
		pod1 = pod("1", time1)
		pod2 = pod("2", time2)
		pod3 = pod("3", time3)
		pods = kubernetes.ToPointerPodList([]apiv1.Pod{pod1, pod2, pod3})
	)
	testCases := []struct {
		name     string
		now      time.Time
		expected []*apiv1.Pod
	}{
		{
			"no_pods_are_old",
			time1,
			nil,
		},
		{
			"some_pods_are_old",
			time2,
			kubernetes.ToPointerPodList([]apiv1.Pod{pod1}),
		},
		{
			"some_more_pods_are_old",
			time3,
			kubernetes.ToPointerPodList([]apiv1.Pod{pod1, pod2}),
		},
		{
			"all_pods_are_old",
			time3.Add(time.Minute),
			kubernetes.ToPointerPodList([]apiv1.Pod{pod1, pod2, pod3}),
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			oldPods := podsToConsider(
				pods,
				testCase.now,
				newPodScaleUpDelay,
				nil,
			)
			assert.Equal(t, testCase.expected, oldPods)
			var cutoff = testCase.now.Add(-newPodScaleUpDelay)
			for _, pod := range oldPods {
				var createTimestamp = pod.CreationTimestamp.UTC()
				assert.True(
					t,
					createTimestamp.Before(cutoff),
					"%s after %s", createTimestamp, cutoff,
				)
			}
		})
	}
}

func TestFilterOutPreviouslyCoveredPods(t *testing.T) {
	testCases := []struct {
		name            string
		podsFile        string
		coveredPodsName []string
	}{
		{"no_pods_are_covered", "testdata/podlist_oke.yaml", []string{}},
		{"some_pods_are_covered", "testdata/podlist_oke.yaml", []string{"random_pod_name", "ray-operator-5b985c9d77-msq5w"}},
	}
	layout := "2006-01-02T15:04:05Z"
	now, _ := time.Parse(layout, "2021-09-01T23:33:33Z")

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			podList := apiv1.PodList{}
			kubernetes.LoadResourceFromYaml(t, testCase.podsFile, &podList)
			pods := kubernetes.ToPointerPodList(podList.Items)
			coveredPods := make(map[string]string)
			for _, podName := range testCase.coveredPodsName {
				coveredPods[podName] = "test_id"
			}

			newPods := podsToConsider(pods, now, 10*time.Second, coveredPods)

			for _, pod := range newPods {
				assert.Empty(t, coveredPods[pod.Name])
			}
		})
	}
}

func TestFilterOutMismatchedZoneAffinity(t *testing.T) {
	testCases := []struct {
		name             string
		podsFile         string
		numMatchingPods  int
		numRemainingPods int
	}{
		{"all_pods_match", "testdata/podlist_oke.yaml", 26, 0},
		{"two_pods_match", "testdata/podlist_zone.yaml", 2, 24},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			podList := apiv1.PodList{}
			kubernetes.LoadResourceFromYaml(t, testCase.podsFile, &podList)
			pods := kubernetes.ToPointerPodList(podList.Items)

			newPods, remainingPods := filterOutMismatchedZoneAffinityPods(pods, nil, nil, nil)

			assert.Equal(t, len(newPods), testCase.numMatchingPods)
			assert.Equal(t, len(remainingPods), testCase.numRemainingPods)
		})
	}
}
