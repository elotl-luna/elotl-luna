// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package configuration

import (
	"testing"

	"github.com/elotl-luna/elotl-luna/pkg/kubernetes"

	"github.com/stretchr/testify/assert"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestArePodsAntiAffine(t *testing.T) {
	podAntiAffinity :=
		&v1.Affinity{
			PodAntiAffinity: &v1.PodAntiAffinity{
				RequiredDuringSchedulingIgnoredDuringExecution: []v1.PodAffinityTerm{
					{
						TopologyKey: "kubernetes.io/hostname",
						LabelSelector: &metav1.LabelSelector{
							MatchExpressions: []metav1.LabelSelectorRequirement{
								{
									Key:      "app.kubernetes.io/name",
									Operator: metav1.LabelSelectorOpIn,
									Values:   []string{"vmagent"},
								},
							},
						},
					},
				},
			},
		}
	podTopConstraints :=
		[]v1.TopologySpreadConstraint{
			{
				MaxSkew:           1,
				WhenUnsatisfiable: v1.DoNotSchedule,
				TopologyKey:       "kubernetes.io/hostname",
				LabelSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{
						"app.kubernetes.io/name": "vmagent",
					},
				},
			},
		}
	podTopConstraintsMultipleLabels :=
		[]v1.TopologySpreadConstraint{
			{
				MaxSkew:           1,
				WhenUnsatisfiable: v1.DoNotSchedule,
				TopologyKey:       "kubernetes.io/hostname",
				LabelSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{
						"app.kubernetes.io/name":      "vmagent",
						"app.kubernetes.io/component": "monitoring",
						"app.kubernetes.io/instance":  "vm-stack-northamerica-northeast1-c",
						"managed-by":                  "vm-operator",
					},
				},
			},
		}
	specPodAntiAffine := v1.PodSpec{Affinity: podAntiAffinity}
	specTopSpread := v1.PodSpec{TopologySpreadConstraints: podTopConstraints}
	specPodAntiAffineTopSpreadMultiple := v1.PodSpec{Affinity: podAntiAffinity, TopologySpreadConstraints: podTopConstraintsMultipleLabels}

	t.Run("test pods w/same host PodAntiAffinity specification, both w/selected labels", func(t *testing.T) {
		pod1 := &v1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "pod1",
			Labels: map[string]string{"app.kubernetes.io/name": "vmagent"}},
			Spec: specPodAntiAffine}
		pod2 := &v1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "pod2",
			Labels: map[string]string{"app.kubernetes.io/name": "vmagent"}},
			Spec: specPodAntiAffine}
		assert.True(t, ArePodsHostAntiAffine(pod1, pod2))
	})

	t.Run("test pods w/same host topologySpread AntiAffinity spec, both w/selected labels", func(t *testing.T) {
		pod1 := &v1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "pod1",
			Labels: map[string]string{"app.kubernetes.io/name": "vmagent"}},
			Spec: specTopSpread}
		pod2 := &v1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "pod2",
			Labels: map[string]string{"app.kubernetes.io/name": "vmagent"}},
			Spec: specTopSpread}
		assert.True(t, ArePodsHostAntiAffine(pod1, pod2))
	})

	t.Run("test pods w/same host PodAntiAffinity specification, not both w/selected labels", func(t *testing.T) {
		pod1 := &v1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "pod1",
			Labels: map[string]string{"app.kubernetes.io/name": "vmagent1"}},
			Spec: specPodAntiAffine}
		pod2 := &v1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "pod2",
			Labels: map[string]string{"app.kubernetes.io/name": "vmagent2"}},
			Spec: specPodAntiAffine}
		assert.False(t, ArePodsHostAntiAffine(pod1, pod2))
	})

	t.Run("test pods w/same host topologySpread AntiAffinity spec, not both w/selected labels", func(t *testing.T) {
		pod1 := &v1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "pod1",
			Labels: map[string]string{"app.kubernetes.io/name": "vmagent1"}},
			Spec: specTopSpread}
		pod2 := &v1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "pod2",
			Labels: map[string]string{"app.kubernetes.io/name": "vmagent2"}},
			Spec: specTopSpread}
		assert.False(t, ArePodsHostAntiAffine(pod1, pod2))
	})

	t.Run("test pods that are host anti-affine, but use PodAntiAffinity vs topologySpread", func(t *testing.T) {
		pod1 := &v1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "pod1",
			Labels: map[string]string{"app.kubernetes.io/name": "vmagent"}},
			Spec: specPodAntiAffine}
		pod2 := &v1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "pod2",
			Labels: map[string]string{"app.kubernetes.io/name": "vmagent"}},
			Spec: specTopSpread}
		assert.True(t, ArePodsHostAntiAffine(pod1, pod2))
	})

	t.Run("test pods that are host anti-affine, but use PodAntiAffinity vs PodAntiAffinity+topologySpread", func(t *testing.T) {
		pod1 := &v1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "pod1",
			Labels: map[string]string{"app.kubernetes.io/name": "vmagent"}},
			Spec: specPodAntiAffine}
		pod2 := &v1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "pod2",
			Labels: map[string]string{"app.kubernetes.io/name": "vmagent"}},
			Spec: specPodAntiAffineTopSpreadMultiple}
		assert.True(t, ArePodsHostAntiAffine(pod1, pod2))
	})
}

func TestNewPodConfiguration(t *testing.T) {
	t.Run("test pod config with no gpu sku specified", func(t *testing.T) {
		pod := &v1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Annotations: map[string]string{
					"node.elotl.co/instance-offerings": "spot",
				},
			},
		}
		zoneAffinity := GetPodOrBoundPVCZoneAffinity(pod, nil, nil, nil)
		podConfiguration := NewPodPlacementConfiguration(pod, zoneAffinity)
		assert.True(t, podConfiguration.IsGPUSkuConsidered("V100"))
		assert.True(t, podConfiguration.IsGPUSkuConsidered("T4"))
	})

	t.Run("test pod config with gpu sku specified", func(t *testing.T) {
		pod := &v1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Annotations: map[string]string{
					"node.elotl.co/instance-offerings": "spot,on-demand",
					"node.elotl.co/instance-gpu-skus":  " V100, T4",
				},
			},
		}
		zoneAffinity := GetPodOrBoundPVCZoneAffinity(pod, nil, nil, nil)
		podConfiguration := NewPodPlacementConfiguration(pod, zoneAffinity)
		assert.True(t, podConfiguration.IsGPUSkuConsidered("V100"))
		assert.True(t, podConfiguration.IsGPUSkuConsidered("T4"))
		assert.False(t, podConfiguration.IsGPUSkuConsidered("A100"))
	})

	t.Run("test pod gpu skus", func(t *testing.T) {
		pod := &v1.Pod{}
		kubernetes.LoadResourceFromYaml(t, "testdata/specify-gpu-sku.yaml", pod)
		zoneAffinity := GetPodOrBoundPVCZoneAffinity(pod, nil, nil, nil)
		podConfiguration := NewPodPlacementConfiguration(pod, zoneAffinity)
		assert.True(t, podConfiguration.IsGPUSkuConsidered("T4"))
	})
}
