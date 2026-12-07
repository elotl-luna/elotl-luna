// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package webhook

import (
	"errors"
	"fmt"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/stretchr/testify/assert"
	"gomodules.xyz/jsonpatch/v2"
	admissionv1 "k8s.io/api/admission/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	v1lister "k8s.io/client-go/listers/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/elotl-luna/elotl-luna/pkg/configuration"
	"github.com/elotl-luna/elotl-luna/pkg/luna"
)

type pvcListerMock struct {
	list                   func(selector labels.Selector) (ret []*corev1.PersistentVolumeClaim, err error)
	persistentVolumeClaims func(namespace string) v1lister.PersistentVolumeClaimNamespaceLister
}

func (p *pvcListerMock) List(selector labels.Selector) (ret []*corev1.PersistentVolumeClaim, err error) {
	return p.list(selector)
}

func (p *pvcListerMock) PersistentVolumeClaims(namespace string) v1lister.PersistentVolumeClaimNamespaceLister {
	return p.persistentVolumeClaims(namespace)
}

type eventMock struct {
	object    runtime.Object
	eventtype string
	reason    string
	message   string
}

type eventRecorderMock struct {
	events []eventMock
}

func (e *eventRecorderMock) Event(object runtime.Object, eventtype, reason, message string) {
	e.events = append(e.events, eventMock{
		object:    object,
		eventtype: eventtype,
		reason:    reason,
		message:   message,
	})
}

func (e *eventRecorderMock) Eventf(object runtime.Object, eventtype, reason, messageFmt string, args ...interface{}) {
	message := fmt.Sprintf(messageFmt, args...)
	e.events = append(e.events, eventMock{
		object:    object,
		eventtype: eventtype,
		reason:    reason,
		message:   message,
	})
}

func (e *eventRecorderMock) AnnotatedEventf(object runtime.Object, annotations map[string]string, eventtype, reason, messageFmt string, args ...interface{}) {
	// TODO implement me
}

func TestGetPodPatches(t *testing.T) {
	appName := "elotl-luna"

	reqUID := types.UID("b32229ff-97e3-480b-a312-7df6a964c749")
	expectedBinSelectionNodePoolName := "elotl-luna-b84e5006"

	cases := []struct {
		name            string
		pod             *corev1.Pod
		req             *admission.Request
		expectedPatches []jsonpatch.Operation
	}{
		{
			name: "bin packing happy path",
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"app": "my-deployment",
					},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name: "container-1",
						},
					},
					NodeSelector: nil,
				}},
			req: &admission.Request{
				AdmissionRequest: admissionv1.AdmissionRequest{
					UID:  reqUID,
					Name: "my-deployment-7bd532lmn",
				},
			},
			expectedPatches: []jsonpatch.Operation{
				{
					Operation: "add",
					Path:      "/metadata/labels",
					Value: map[string]string{
						"app":                     "my-deployment",
						"pod.elotl.co/managed-by": "elotl-luna-bin-pack",
					},
				},
				{
					Operation: "add",
					Path:      "/spec/nodeSelector",
					Value: map[string]string{
						luna.NodeSelectorKey: "elotl-luna-bin-pack",
					},
				},
			},
		},
		{
			name: "ignored path due to label mismatch - pod affinity added by another luna instance",
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"env": "production",
					},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name: "container-1",
						},
					},
					Affinity: &corev1.Affinity{
						NodeAffinity: &corev1.NodeAffinity{
							RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{
								NodeSelectorTerms: []corev1.NodeSelectorTerm{
									{
										MatchExpressions: []corev1.NodeSelectorRequirement{
											{
												Key:      luna.NodeManagedByKey,
												Operator: corev1.NodeSelectorOpNotIn,
												Values:   []string{luna.BinPackingAppName("anotherApp"), luna.BinSelectionAppName("anotherApp")},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			req: &admission.Request{
				AdmissionRequest: admissionv1.AdmissionRequest{
					UID:  reqUID,
					Name: "my-deployment-7bd532lmn",
				},
			},
			expectedPatches: []jsonpatch.Operation{
				{
					Operation: "add",
					Path:      "/spec/affinity",
					Value: &corev1.Affinity{
						NodeAffinity: &corev1.NodeAffinity{
							RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{
								NodeSelectorTerms: []corev1.NodeSelectorTerm{
									{
										MatchExpressions: []corev1.NodeSelectorRequirement{
											{
												Key:      luna.NodeManagedByKey,
												Operator: corev1.NodeSelectorOpNotIn,
												Values: []string{luna.BinPackingAppName("anotherApp"),
													luna.BinSelectionAppName("anotherApp"),
													luna.BinPackingAppName(appName),
													luna.BinSelectionAppName(appName)},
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
		{
			name: "idempotent bin packing",
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"app":                     "my-deployment",
						"pod.elotl.co/managed-by": luna.BinPackingAppName(appName),
					},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name: "container-1",
						},
					},
				}},
			req: &admission.Request{
				AdmissionRequest: admissionv1.AdmissionRequest{
					UID:  reqUID,
					Name: "my-deployment-7bd532lmn",
				},
			},
			expectedPatches: nil,
		},
		{
			name: "pod with ignored labels",
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"app": "ignored",
					},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name: "container-1",
						},
					},
					NodeSelector: map[string]string{
						"my-key": "my-deployment-7bd532lmn",
					},
				}},
			req: &admission.Request{
				AdmissionRequest: admissionv1.AdmissionRequest{
					UID:  reqUID,
					Name: "my-deployment-7bd532lmn",
				},
			},
			expectedPatches: []jsonpatch.Operation{
				{
					Operation: "add",
					Path:      "/spec/affinity",
					Value: &corev1.Affinity{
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
		{
			name: "pod created by daemonset",
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					OwnerReferences: []metav1.OwnerReference{
						{
							Kind:       "DaemonSet",
							Controller: aws.Bool(true),
							APIVersion: "apps/v1",
						},
					},
				},

				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name: "container-1",
						},
					},
				}},
			req: &admission.Request{
				AdmissionRequest: admissionv1.AdmissionRequest{
					UID:  reqUID,
					Name: "my-deployment-7bd532lmn",
				},
			},
			expectedPatches: nil,
		},
		{
			name: "pod in kube-system namespace",
			pod: &corev1.Pod{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name: "container-1",
						},
					},
				}},
			req: &admission.Request{
				AdmissionRequest: admissionv1.AdmissionRequest{
					UID:       reqUID,
					Name:      "coredns-7bd532lmn",
					Namespace: "kube-system",
				},
			},
			expectedPatches: []jsonpatch.Operation{
				{
					Operation: "add",
					Path:      "/spec/affinity",
					Value: &corev1.Affinity{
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
		{
			name: "pod is part of luna",
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{"app.kubernetes.io/managed-by": "luna"},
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
												Operator: corev1.NodeSelectorOpDoesNotExist,
											},
										},
									},
								},
							},
						},
					},
				},
			},
			req: &admission.Request{
				AdmissionRequest: admissionv1.AdmissionRequest{
					UID:       reqUID,
					Name:      "luna-manager-xyz",
					Namespace: "luna",
				},
			},
			expectedPatches: nil,
		},
		{
			name: "pod has node selector",
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name: "pod_with_node_selector",
				},
				Spec: corev1.PodSpec{
					NodeSelector: map[string]string{"test-node": "true"},
				}},
			req: &admission.Request{
				AdmissionRequest: admissionv1.AdmissionRequest{
					UID:       reqUID,
					Name:      "luna-manager-xyz",
					Namespace: "luna",
				},
			},
			expectedPatches: []jsonpatch.Operation{
				{
					Operation: "add",
					Path:      "/spec/affinity",
					Value: &corev1.Affinity{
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

		{
			name: "dual mode - pod for bin-packing",
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"app": "my-deployment",
					},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Resources: corev1.ResourceRequirements{
								Requests: corev1.ResourceList{
									corev1.ResourceCPU:    resource.MustParse("0.5"),
									corev1.ResourceMemory: resource.MustParse("1Gi"),
								},
							},
						},
					},
				}},
			req: &admission.Request{
				AdmissionRequest: admissionv1.AdmissionRequest{
					Name: "my-deployment-7bd532lmn",
				},
			},
			expectedPatches: []jsonpatch.Operation{
				{
					Operation: "add",
					Path:      "/metadata/labels",
					Value: map[string]string{
						"app":                     "my-deployment",
						"pod.elotl.co/managed-by": luna.BinPackingAppName(appName),
					},
				},
				{
					Operation: "add",
					Path:      "/spec/nodeSelector",
					Value: map[string]string{
						luna.NodeSelectorKey: "elotl-luna-bin-pack",
					},
				},
			},
		},
		{
			name: "dual mode - pod for bin-selection because of high memory",
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"app": "my-deployment",
					},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Resources: corev1.ResourceRequirements{
								Requests: corev1.ResourceList{
									corev1.ResourceCPU:    resource.MustParse("1.0"),
									corev1.ResourceMemory: resource.MustParse("2.5Gi"),
								},
							},
						},
					},
				}},
			req: &admission.Request{
				AdmissionRequest: admissionv1.AdmissionRequest{
					UID:  reqUID,
					Name: "my-deployment-7bd532lmn",
				},
			},
			expectedPatches: []jsonpatch.Operation{
				{
					Operation: "add",
					Path:      "/metadata/labels",
					Value: map[string]string{
						"app":                     "my-deployment",
						"pod.elotl.co/managed-by": luna.BinSelectionAppName(appName),
					},
				},
				{
					Operation: "add",
					Path:      "/metadata/annotations",
					Value: map[string]string{
						"node.elotl.co/node-pool-name": expectedBinSelectionNodePoolName,
					},
				},
				{
					Operation: "add",
					Path:      "/spec/nodeSelector",
					Value: map[string]string{
						luna.NodeSelectorKey: "4c0ebd883d72850df6a21686b5d36bfd", // gitleaks:allow (test hash, not a secret)
					},
				},
			},
		},
		{
			name: "dual mode - pod for bin-selection because of high cpu",
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"app": "my-deployment",
					},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Resources: corev1.ResourceRequirements{
								Requests: corev1.ResourceList{
									corev1.ResourceCPU:    resource.MustParse("2.25"),
									corev1.ResourceMemory: resource.MustParse("1Gi"),
								},
							},
						},
					},
				}},
			req: &admission.Request{
				AdmissionRequest: admissionv1.AdmissionRequest{
					Name: "my-deployment-7bd532lmn",
					UID:  reqUID,
				},
			},
			expectedPatches: []jsonpatch.Operation{
				{
					Operation: "add",
					Path:      "/metadata/labels",
					Value: map[string]string{
						"app":                     "my-deployment",
						"pod.elotl.co/managed-by": luna.BinSelectionAppName(appName),
					},
				},
				{
					Operation: "add",
					Path:      "/metadata/annotations",
					Value: map[string]string{
						"node.elotl.co/node-pool-name": expectedBinSelectionNodePoolName,
					},
				},
				{
					Operation: "add",
					Path:      "/spec/nodeSelector",
					Value: map[string]string{
						luna.NodeSelectorKey: "41ebc94b7a8461384d24b6aad9cb3080", // gitleaks:allow (test hash, not a secret)
					},
				},
			},
		},
		{
			name: "bin selection if instance type annotation set",
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"app": "my-deployment",
					},
					Annotations: map[string]string{
						configuration.InstanceOfferings: "t3.xlarge",
					},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Resources: corev1.ResourceRequirements{
								Requests: corev1.ResourceList{
									corev1.ResourceCPU:    resource.MustParse("0.25"),
									corev1.ResourceMemory: resource.MustParse("1Gi"),
								},
							},
						},
					},
				}},
			req: &admission.Request{
				AdmissionRequest: admissionv1.AdmissionRequest{
					Name: "my-deployment-7bd532lmn",
					UID:  reqUID,
				},
			},
			expectedPatches: []jsonpatch.Operation{
				{
					Operation: "add",
					Path:      "/metadata/labels",
					Value: map[string]string{
						"app":                     "my-deployment",
						"pod.elotl.co/managed-by": luna.BinSelectionAppName(appName),
					},
				},
				{
					Operation: "add",
					Path:      "/metadata/annotations",
					Value: map[string]string{
						"node.elotl.co/instance-offerings": "t3.xlarge",
						"node.elotl.co/node-pool-name":     expectedBinSelectionNodePoolName,
					},
				},
				{
					Operation: "add",
					Path:      "/spec/nodeSelector",
					Value: map[string]string{
						luna.NodeSelectorKey: "122887d6fb8fb958476271dc54f2fb6e", // gitleaks:allow (test hash, not a secret)
					},
				},
			},
		},
		{
			name: "bin selection if gpu sku annotation set",
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"app": "my-deployment",
					},
					Annotations: map[string]string{
						configuration.InstanceGPUSkus: "v100",
					},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Resources: corev1.ResourceRequirements{
								Requests: corev1.ResourceList{
									corev1.ResourceCPU:    resource.MustParse("0.25"),
									corev1.ResourceMemory: resource.MustParse("1Gi"),
								},
								Limits: corev1.ResourceList{
									configuration.NvidiaGpuLabel: resource.MustParse("1"),
								},
							},
						},
					},
				}},
			req: &admission.Request{
				AdmissionRequest: admissionv1.AdmissionRequest{
					Name: "my-deployment-7bd532lmn",
					UID:  reqUID,
				},
			},
			expectedPatches: []jsonpatch.Operation{
				{
					Operation: "add",
					Path:      "/metadata/labels",
					Value: map[string]string{
						"app":                     "my-deployment",
						"pod.elotl.co/managed-by": luna.BinSelectionAppName(appName),
					},
				},
				{
					Operation: "add",
					Path:      "/metadata/annotations",
					Value: map[string]string{
						"node.elotl.co/instance-gpu-skus": "v100",
						"node.elotl.co/node-pool-name":    expectedBinSelectionNodePoolName,
					},
				},
				{
					Operation: "add",
					Path:      "/spec/nodeSelector",
					Value: map[string]string{
						luna.NodeSelectorKey: "5578bb211d1aeb1e5702a91cc3214492", // gitleaks:allow (test hash, not a secret)
					},
				},
			},
		},
		{
			name: "bin selection if instance exclusion set",
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"app": "my-deployment",
					},
					Annotations: map[string]string{
						configuration.InstanceFamilyExclusions: "t3.*",
					},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Resources: corev1.ResourceRequirements{
								Requests: corev1.ResourceList{
									corev1.ResourceCPU:    resource.MustParse("0.25"),
									corev1.ResourceMemory: resource.MustParse("1Gi"),
								},
							},
						},
					},
				}},
			req: &admission.Request{
				AdmissionRequest: admissionv1.AdmissionRequest{
					Name: "my-deployment-7bd532lmn",
					UID:  reqUID,
				},
			},
			expectedPatches: []jsonpatch.Operation{
				{
					Operation: "add",
					Path:      "/metadata/labels",
					Value: map[string]string{
						"app":                     "my-deployment",
						"pod.elotl.co/managed-by": luna.BinSelectionAppName(appName),
					},
				},
				{
					Operation: "add",
					Path:      "/metadata/annotations",
					Value: map[string]string{
						"node.elotl.co/instance-family-exclusions": "t3.*",
						"node.elotl.co/node-pool-name":             expectedBinSelectionNodePoolName,
					},
				},
				{
					Operation: "add",
					Path:      "/spec/nodeSelector",
					Value: map[string]string{
						luna.NodeSelectorKey: "02ec3bcb5274c5d33d3e6cf38c60ad5a", // gitleaks:allow (test hash, not a secret)
					},
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var (
				conf = luna.LunaOptions{
					Labels:              "app=my-deployment,env=test",
					PlaceBoundPVC:       true,
					NamespacesExclude:   []string{"kube-system"},
					ReuseBinSelectNodes: true,
					BinSelectOptions: luna.BinSelectOptions{
						BinSelectPodCpuThreshold:    "2",
						BinSelectPodMemoryThreshold: "2Gi",
						BinSelectPodGPUThreshold:    "1",
					},
					AppName:  appName,
					GpuLabel: configuration.NvidiaGpuLabel,
				}
				mh, err = NewMutatingHandler(
					&conf,
					&pvcListerMock{
						list: func(selector labels.Selector) (ret []*corev1.PersistentVolumeClaim, err error) {
							return ret, nil
						},
					},
					nil, // pvLister
					nil, // scLister
					luna.CloudProviderAWS,
					&eventRecorderMock{},
				)
			)
			assert.NoError(t, err)
			m := mh.(*MutatingHandler)

			patches := m.getPodPatches(tc.pod, tc.req)
			assert.Equal(t, tc.expectedPatches, patches)
		})
	}

}

func TestGetPodPatchesLongClusterName(t *testing.T) {
	appName := "elotl-luna"

	reqUID := types.UID("b32229ff-97e3-480b-a312-7df6a964c749")
	longNamesCases := []struct {
		cloudProvider        string
		expectedNodePoolName string
	}{
		{
			cloudProvider:        luna.CloudProviderAWS,
			expectedNodePoolName: "elotl-luna-b84e5006",
		},
		{
			cloudProvider:        luna.CloudProviderGoogle,
			expectedNodePoolName: "elotl-luna-b84e5006",
		},
		{
			cloudProvider:        luna.CloudProviderOCI,
			expectedNodePoolName: "npb84e5006",
		},
		{
			cloudProvider:        luna.CloudProviderAzure,
			expectedNodePoolName: "npb84e5006",
		},
	}

	for _, tc := range longNamesCases {
		t.Run(tc.cloudProvider, func(t *testing.T) {
			var (
				conf = luna.LunaOptions{
					PodAnnotations:      "app=my-deployment,env=test",
					PlaceBoundPVC:       true,
					PlaceNodeSelector:   true,
					NamespacesExclude:   []string{"kube-system"},
					ReuseBinSelectNodes: true,
					BinSelectOptions: luna.BinSelectOptions{
						BinSelectPodCpuThreshold:    "2",
						BinSelectPodMemoryThreshold: "2Gi",
						BinSelectPodGPUThreshold:    "1",
					},
					AppName:  appName,
					GpuLabel: configuration.NvidiaGpuLabel,
				}
				mh, err = NewMutatingHandler(
					&conf,
					&pvcListerMock{
						list: func(selector labels.Selector) (ret []*corev1.PersistentVolumeClaim, err error) {
							return ret, nil
						},
					},
					nil, // pvLister
					nil, // scLister
					tc.cloudProvider,
					&eventRecorderMock{},
				)
			)
			assert.NoError(t, err)
			m := mh.(*MutatingHandler)
			pod := &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Annotations: map[string]string{
						"app": "my-deployment",
					},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Resources: corev1.ResourceRequirements{
								Requests: corev1.ResourceList{
									corev1.ResourceCPU:    resource.MustParse("2.25"),
									corev1.ResourceMemory: resource.MustParse("1Gi"),
								},
							},
						},
					},
				},
			}
			req := &admission.Request{
				AdmissionRequest: admissionv1.AdmissionRequest{
					Name: "my-deployment-7bd532lmn",
					UID:  reqUID,
				},
			}
			expectedPatches := []jsonpatch.Operation{
				{
					Operation: "add",
					Path:      "/metadata/labels",
					Value: map[string]string{
						"pod.elotl.co/managed-by": luna.BinSelectionAppName(appName),
					},
				},
				{
					Operation: "add",
					Path:      "/metadata/annotations",
					Value: map[string]string{
						"app":                          "my-deployment",
						"node.elotl.co/node-pool-name": tc.expectedNodePoolName,
					},
				},
				{
					Operation: "add",
					Path:      "/spec/nodeSelector",
					Value: map[string]string{
						luna.NodeSelectorKey: "41ebc94b7a8461384d24b6aad9cb3080", // gitleaks:allow (test hash, not a secret)
					},
				},
			}

			patches := m.getPodPatches(pod, req)
			assert.Equal(t, expectedPatches, patches)
		})
	}
}

func TestMatchTrue(t *testing.T) {
	mh := &MutatingHandler{podAnnotationsMap: map[string]string{"env": "test", "foo": "bar"}}
	podName := "aaa"
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: podName, Annotations: map[string]string{"foo": "bar"}}}
	assert.True(t, mh.matchAnnotations(podName, pod))
}

func TestHasBinSelectedAnnotation(t *testing.T) {
	var testCases = []struct {
		key    string
		value  string
		result bool
	}{
		{
			key:    "node.elotl.co/force-bin-select",
			value:  "true",
			result: true,
		},
		{
			key:    "node.elotl.co/force-bin-select",
			value:  "false",
			result: false,
		},
		{
			key:    "node.elotl.co/force-bin-select",
			value:  "invalid value",
			result: false,
		},
		{
			key:    "foo",
			value:  "bar",
			result: false,
		},
		{
			key:    "node.elotl.co/gcp.localSsdCount",
			value:  "42",
			result: true,
		},
		{
			key:    "node.elotl.co/instance-offerings",
			value:  "spot",
			result: true,
		},
	}
	for _, c := range testCases {
		t.Run(
			fmt.Sprintf("%s_%s_%t", c.key, c.value, c.result),
			func(t *testing.T) {
				var pod = &corev1.Pod{
					ObjectMeta: metav1.ObjectMeta{
						Name:        "pod",
						Annotations: map[string]string{c.key: c.value},
					},
				}
				assert.Equal(t, c.result, HasBinSelectedAnnotation(pod, "pod"))
			},
		)
	}

	// Validate multiple annotations works.
	var pod = &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "pod",
			Annotations: map[string]string{
				"foo":                              "foo",
				"bar":                              "bar",
				"baz":                              "baz",
				"node.elotl.co/instance-offerings": "spot",
			},
		},
	}
	assert.True(t, HasBinSelectedAnnotation(pod, "pod"))
}

func TestMatchFalse(t *testing.T) {
	mh := &MutatingHandler{podAnnotationsMap: map[string]string{"env": "test", "foo": "bar"}}
	podName := "aaa"
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: podName, Annotations: map[string]string{"baz": ""}}}
	assert.False(t, mh.matchAnnotations(podName, pod))
}

func TestPodAnnotationsMap(t *testing.T) {
	expectedMap := map[string]string{"aa": "bb", "foo": "bar"}
	for k, v := range getPodAnnotationsMap(" aa=bb,foo=bar") {
		t.Log("case 1")
		t.Logf("index, key: %s, val: %s", k, v)
		assert.Equal(t, expectedMap[k], v)
	}
	for k, v := range getPodAnnotationsMap("aa=bb, foo=bar") {
		t.Log("case 2")
		t.Logf("index, key: %s, val: %s", k, v)
		assert.Equal(t, expectedMap[k], v)
	}
	for k, v := range getPodAnnotationsMap("aa=bb,foo=bar ") {
		t.Log("case 3")
		t.Logf("index, key: %s, val: %s", k, v)
		assert.Equal(t, expectedMap[k], v)
	}
	for k, v := range getPodAnnotationsMap("aa=bb,foo=bar, ") {
		t.Log("case 4")
		t.Logf("index, key: %s, val: %s", k, v)
		assert.Equal(t, expectedMap[k], v)
	}
}

func TestCheckResources(t *testing.T) {
	podName := "test-name"

	cases := []struct {
		name        string
		pod         *corev1.Pod
		expectEvent func(t *testing.T, eventRecorder *eventRecorderMock)
	}{
		{
			name: "pod with resources set",
			pod: &corev1.Pod{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name:  "example-container",
							Image: "docker.io/nginx:latest",
							Resources: corev1.ResourceRequirements{
								Requests: corev1.ResourceList{
									corev1.ResourceCPU:    resource.MustParse("500m"),
									corev1.ResourceMemory: resource.MustParse("256Mi"),
								},
							},
						},
					},
				},
			},
			expectEvent: func(t *testing.T, eventRecorder *eventRecorderMock) {
				assert.Len(t, eventRecorder.events, 0)
			},
		},
		{
			name: "pod with cpu resources not set",
			pod: &corev1.Pod{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name:  "example-container",
							Image: "docker.io/nginx:latest",
							Resources: corev1.ResourceRequirements{
								Requests: corev1.ResourceList{
									corev1.ResourceMemory: resource.MustParse("256Mi"),
								},
							},
						},
					},
				},
			},
			expectEvent: func(t *testing.T, eventRecorder *eventRecorderMock) {
				assert.Len(t, eventRecorder.events, 1)
				event := eventRecorder.events[0]
				assert.Equal(t, luna.MissingResourceRequestEvent, event.reason)
				assert.Equal(t, corev1.EventTypeWarning, event.eventtype)
				assert.Equal(t, fmt.Sprintf("pod %s does not include cpu in its resources requests spec", podName),
					event.message,
				)
			},
		},
		{
			name: "pod with mem resources not set",
			pod: &corev1.Pod{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name:  "example-container",
							Image: "docker.io/nginx:latest",
							Resources: corev1.ResourceRequirements{
								Requests: corev1.ResourceList{
									corev1.ResourceCPU: resource.MustParse("500m"),
								},
							},
						},
					},
				},
			},
			expectEvent: func(t *testing.T, eventRecorder *eventRecorderMock) {
				assert.Len(t, eventRecorder.events, 1)
				event := eventRecorder.events[0]
				assert.Equal(t, luna.MissingResourceRequestEvent, event.reason)
				assert.Equal(t, corev1.EventTypeWarning, event.eventtype)
				assert.Equal(t, fmt.Sprintf("pod %s does not include memory in its resources requests spec", podName),
					event.message,
				)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var (
				conf = luna.LunaOptions{
					Labels:         "defaultPodLabels",
					PodAnnotations: "defaultPodAnnotations",
					BinSelectOptions: luna.BinSelectOptions{
						BinSelectPodCpuThreshold:    "2",
						BinSelectPodMemoryThreshold: "2Gi",
						BinSelectPodGPUThreshold:    "1",
					},
					AppName:  "defaultAppName",
					GpuLabel: configuration.NvidiaGpuLabel,
				}
				mockedEventRecorder = &eventRecorderMock{}
				mh, err             = NewMutatingHandler(
					&conf,
					nil,                    // pvcLister
					nil,                    // pvLister
					nil,                    // scLister
					"defaultCloudProvider", // cloudProvider
					mockedEventRecorder,    // eventRecorder
				)
			)
			assert.NoError(t, err)
			m := mh.(*MutatingHandler)

			m.CheckResources(tc.pod, podName)
			tc.expectEvent(t, mockedEventRecorder)
		})
	}
}

func TestFormatErrors(t *testing.T) {
	assert.Equal(
		t,
		formatErrors([]namedError{{Err: errors.New("foo"), Name: "bar"}}),
		errors.New("unable to parse the following: bar: foo"),
	)
	assert.Equal(
		t,
		formatErrors(
			[]namedError{
				{Err: errors.New("1"), Name: "one"},
				{Err: errors.New("2"), Name: "two"},
			},
		),
		errors.New("unable to parse the following: one: 1, two: 2"),
	)
}

func TestNameWithNoContainers(t *testing.T) {
	pod := &corev1.Pod{}
	assert.Equal(t, "pod-name", name(pod, &admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{Name: "pod-name"}}))
	assert.Equal(t, "", name(pod, &admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{}}))
}
