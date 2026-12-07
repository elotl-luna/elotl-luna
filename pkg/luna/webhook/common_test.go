// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package webhook

import (
	"testing"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider/gcp"
	"github.com/elotl-luna/elotl-luna/pkg/configuration"
	elotlk8s "github.com/elotl-luna/elotl-luna/pkg/kubernetes"
	"github.com/stretchr/testify/assert"
	corev1 "k8s.io/api/core/v1"

	"context"
	"encoding/json"

	"github.com/elotl-luna/elotl-luna/pkg/luna"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
)

func TestPodNodeSelector(t *testing.T) {
	replica1 := &corev1.Pod{}
	replica2 := &corev1.Pod{}
	elotlk8s.LoadResourceFromYaml(t, "testdata/pod_nodeselector_replica_1.yaml", replica1)
	elotlk8s.LoadResourceFromYaml(t, "testdata/pod_nodeselector_replica_1.yaml", replica2)

	// let's add unique replica2 serviceAccountToken volume & volumeMounts suffix,
	// normally it's done by k8s controllers
	replica2.Spec.Volumes[0].Name = "kube-api-access-xyz"
	replica2.Spec.Containers[0].VolumeMounts[0].Name = "kube-api-access-xyz"
	assert.Equal(t, podNodeSelector(replica1), podNodeSelector(replica2), "hash from pod spec has to be the same so nodes can be reused")

	// let's rename replica1 volumes/volumemounts name to not have "kube-api-access-" prefix so the volumes/volumemounts
	// info won't be stripped from the podNodeSelector hash, so we can detect if this info gets updated and causes hash impact.
	replica1.Spec.Volumes[0].Name = "check-volume-field-update"
	replica1.Spec.Containers[0].VolumeMounts[0].Name = "check-volume-field-update"
	replica1hash := podNodeSelector(replica1)
	assert.Equal(t, "c1ac8770c2b3cd5f108fc173f4bd70f9", replica1hash)
}

func differentAnnotations(
	t *testing.T,
	hashSet map[string]struct{},
	podAnnotations []string,
	pod *corev1.Pod,
) {
	for _, a := range podAnnotations {
		pod.Annotations[a] = "something"
		newHash := podNodeSelector(pod)
		_, ok := hashSet[newHash]
		assert.False(t, ok)
		hashSet[newHash] = struct{}{}
	}
}

func TestPodNodeSelectorAnnotations(t *testing.T) {
	var pod = &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "pod",
			Annotations: make(map[string]string),
		},
	}

	var h = podNodeSelector(pod)
	assert.Equal(t, "b3d2a75752600069c4d03749cd418390", h)
	// Add an irrelevant annotation; the hash should stay the same.
	pod.Annotations["foo"] = "bar"
	assert.Equal(t, h, podNodeSelector(pod))

	// Add luna.SetNodeSelectorKey annotation; the hash should be set to its value
	myHashVal := "my-hash-val"
	pod.Annotations[luna.SetNodeSelectorKey] = myHashVal
	assert.Equal(t, myHashVal, podNodeSelector(pod))
	// Delete luna.SetNodeSelectorKey annotation; the hash should be set as previously
	delete(pod.Annotations, luna.SetNodeSelectorKey)
	assert.Equal(t, h, podNodeSelector(pod))

	var hashSet = map[string]struct{}{h: struct{}{}}

	differentAnnotations(t, hashSet, configuration.PodAnnotations, pod)
	differentAnnotations(t, hashSet, gcp.BinSelectPodAnnotations, pod)
}

func TestAddAffinityToExcludePodFromLunaNodes(t *testing.T) {
	appName := "luna"
	cases := []struct {
		name string
		pod  *corev1.Pod
	}{
		{
			"simple_pod",
			&corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "simple_pod",
					Namespace: "default",
				},
				Spec: corev1.PodSpec{},
			},
		},
		{
			"pod_with_node_affinity",
			&corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "pod_with_node_affinity",
					Namespace: "another_namespace",
				},
				Spec: corev1.PodSpec{
					Affinity: &corev1.Affinity{
						NodeAffinity: &corev1.NodeAffinity{
							RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{
								NodeSelectorTerms: []corev1.NodeSelectorTerm{
									{
										MatchExpressions: nil,
										MatchFields:      nil,
									},
								},
							},
						},
					},
				},
			},
		},
		{
			"pod_already_excluded_from_luna",
			&corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "pod_already_excluded_from_luna",
					Namespace: "another_namespace",
				},
				Spec: corev1.PodSpec{
					Affinity: &corev1.Affinity{
						NodeAffinity: &corev1.NodeAffinity{
							RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{
								NodeSelectorTerms: []corev1.NodeSelectorTerm{
									{
										MatchExpressions: []corev1.NodeSelectorRequirement{
											{
												Key:      luna.NodeManagedByKey,
												Operator: corev1.NodeSelectorOpNotIn,
												Values:   []string{luna.BinPackingAppName(appName), luna.BinSelectionAppName(appName)},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := fake.NewSimpleClientset(tc.pod)
			if isPodExcludedFromLunaNodes(tc.pod, appName) {
				patch := addAffinityToExcludePodFromLunaNodes(tc.pod, appName)
				assert.Nil(t, patch)
			} else {
				patch := addAffinityToExcludePodFromLunaNodes(tc.pod, appName)
				patchBytes, err := json.Marshal(patch)
				assert.NoError(t, err)
				res, err := client.CoreV1().Pods(tc.pod.Namespace).Patch(context.Background(), tc.pod.Name, types.JSONPatchType, patchBytes, metav1.PatchOptions{})
				assert.NoError(t, err)

				assert.True(t, isPodExcludedFromLunaNodes(res, appName))
			}
		})
	}
}
