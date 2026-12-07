// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package webhook

import (
	"testing"

	"github.com/stretchr/testify/assert"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/elotl-luna/elotl-luna/pkg/configuration"
)

// The bin-select node selector is a hash of parts of the pod spec. If a
// Kubernetes library upgrade adds fields to the hashed API types, the hash of
// an unchanged pod changes, pods stop matching their existing nodes after a
// Luna upgrade, and Luna scales up new ones.
//
// The expected hashes below were recorded with k8s.io/api v0.32. A Kubernetes
// library upgrade must keep them unchanged: strip the new fields in
// podNodeSelector (see newAPIFieldsToRemove) instead of updating the hashes.
func TestPodNodeSelectorHashStableAcrossAPIVersions(t *testing.T) {
	int32p := func(i int32) *int32 { return &i }
	int64p := func(i int64) *int64 { return &i }
	boolp := func(b bool) *bool { return &b }
	quantityp := func(s string) *resource.Quantity { q := resource.MustParse(s); return &q }
	items := []corev1.KeyToPath{{Key: "config.yaml", Path: "config.yaml", Mode: int32p(0o400)}}
	labels := &metav1.LabelSelector{
		MatchLabels: map[string]string{"app": "web"},
		MatchExpressions: []metav1.LabelSelectorRequirement{
			{Key: "tier", Operator: metav1.LabelSelectorOpIn, Values: []string{"frontend"}},
		},
	}

	tests := []struct {
		name string
		spec corev1.PodSpec
		ann  map[string]string
		want string
	}{
		{
			name: "volume sources",
			spec: corev1.PodSpec{
				Volumes: []corev1.Volume{
					{Name: "cm", VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{
						LocalObjectReference: corev1.LocalObjectReference{Name: "cm"}, Items: items, DefaultMode: int32p(0o644)}}},
					{Name: "secret", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{
						SecretName: "secret", Items: items, Optional: boolp(true)}}},
					{Name: "downward", VolumeSource: corev1.VolumeSource{DownwardAPI: &corev1.DownwardAPIVolumeSource{
						Items: []corev1.DownwardAPIVolumeFile{{Path: "labels", Mode: int32p(0o444),
							FieldRef: &corev1.ObjectFieldSelector{FieldPath: "metadata.labels"}}}}}},
					{Name: "projected", VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{
						DefaultMode: int32p(0o420),
						Sources: []corev1.VolumeProjection{
							{ServiceAccountToken: &corev1.ServiceAccountTokenProjection{
								Audience: "vault", ExpirationSeconds: int64p(3600), Path: "token"}},
							{ConfigMap: &corev1.ConfigMapProjection{
								LocalObjectReference: corev1.LocalObjectReference{Name: "cm"}, Items: items}},
							{Secret: &corev1.SecretProjection{
								LocalObjectReference: corev1.LocalObjectReference{Name: "secret"}, Items: items}},
							{DownwardAPI: &corev1.DownwardAPIProjection{Items: []corev1.DownwardAPIVolumeFile{
								{Path: "name", FieldRef: &corev1.ObjectFieldSelector{FieldPath: "metadata.name"}}}}},
							{ClusterTrustBundle: &corev1.ClusterTrustBundleProjection{
								Name: func() *string { s := "bundle"; return &s }(), Path: "ca.pem"}},
						}}}},
					{Name: "scratch", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
					{Name: "shm", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{
						Medium: corev1.StorageMediumMemory, SizeLimit: quantityp("1Gi")}}},
					{Name: "host", VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: "/var/log"}}},
					{Name: "data", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{
						ClaimName: "data-web-0"}}},
					{Name: "csi", VolumeSource: corev1.VolumeSource{CSI: &corev1.CSIVolumeSource{
						Driver: "secrets-store.csi.k8s.io", ReadOnly: boolp(true)}}},
					{Name: "nfs", VolumeSource: corev1.VolumeSource{NFS: &corev1.NFSVolumeSource{Server: "nfs", Path: "/export"}}},
				},
				Containers: []corev1.Container{{
					Name: "web",
					VolumeMounts: []corev1.VolumeMount{
						{Name: "cm", MountPath: "/etc/app", ReadOnly: true},
						{Name: "data", MountPath: "/data", SubPath: "web"},
						{Name: "shm", MountPath: "/dev/shm"},
					},
				}},
			},
			want: "410cf315f29a57061cf74a4e3cdfb9d0",
		},
		{
			name: "emptyDir as the only volume",
			spec: corev1.PodSpec{
				Volumes: []corev1.Volume{{Name: "scratch", VolumeSource: corev1.VolumeSource{
					EmptyDir: &corev1.EmptyDirVolumeSource{SizeLimit: quantityp("500Mi")}}}},
				Containers: []corev1.Container{{Name: "app",
					VolumeMounts: []corev1.VolumeMount{{Name: "scratch", MountPath: "/tmp"}}}},
			},
			want: "49721b50965ca10475fdb904087263d8",
		},
		{
			name: "resources, scheduling and annotations",
			spec: corev1.PodSpec{
				Containers: []corev1.Container{{Name: "app", Resources: corev1.ResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2"), corev1.ResourceMemory: resource.MustParse("4Gi")},
					Limits:   corev1.ResourceList{"nvidia.com/gpu": resource.MustParse("1")},
					Claims:   []corev1.ResourceClaim{{Name: "gpu"}},
				}}},
				InitContainers: []corev1.Container{{Name: "init", Resources: corev1.ResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m")}}}},
				Overhead:     corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("128Mi")},
				NodeSelector: map[string]string{"kubernetes.io/arch": "amd64"},
				Affinity: &corev1.Affinity{
					NodeAffinity: &corev1.NodeAffinity{RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{
						NodeSelectorTerms: []corev1.NodeSelectorTerm{{MatchExpressions: []corev1.NodeSelectorRequirement{
							{Key: "topology.kubernetes.io/zone", Operator: corev1.NodeSelectorOpIn, Values: []string{"us-central1-a"}}}}}}},
					PodAffinity: &corev1.PodAffinity{PreferredDuringSchedulingIgnoredDuringExecution: []corev1.WeightedPodAffinityTerm{
						{Weight: 50, PodAffinityTerm: corev1.PodAffinityTerm{LabelSelector: labels, TopologyKey: "kubernetes.io/hostname"}}}},
					PodAntiAffinity: &corev1.PodAntiAffinity{RequiredDuringSchedulingIgnoredDuringExecution: []corev1.PodAffinityTerm{
						{LabelSelector: labels, TopologyKey: "kubernetes.io/hostname", MatchLabelKeys: []string{"pod-template-hash"}}}},
				},
				TopologySpreadConstraints: []corev1.TopologySpreadConstraint{{
					MaxSkew: 1, TopologyKey: "topology.kubernetes.io/zone", WhenUnsatisfiable: corev1.DoNotSchedule,
					LabelSelector: labels, MinDomains: int32p(2)}},
			},
			ann:  map[string]string{configuration.InstanceTypeRegexp: "^n2-"},
			want: "de054cd9d7cc794c5d132a62636e97b0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "web-0", Annotations: tt.ann}, Spec: tt.spec}
			assert.Equal(t, tt.want, podNodeSelector(pod))
		})
	}
}
