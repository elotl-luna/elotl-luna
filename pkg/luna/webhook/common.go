// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package webhook

import (
	"slices"
	"strings"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider/gcp"
	"github.com/elotl-luna/elotl-luna/pkg/configuration"
	"github.com/elotl-luna/elotl-luna/pkg/luna"

	k8s "github.com/elotl-luna/elotl-luna/pkg/kubernetes"
	"gomodules.xyz/jsonpatch/v2"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/klog/v2"
)

func addOrReplacePath(path string, target map[string]string, added map[string]string) jsonpatch.Operation {
	if target == nil {
		target = map[string]string{}
	}
	for key, value := range added {
		target[key] = value
	}
	return jsonpatch.Operation{
		Operation: "add",
		Path:      path,
		Value:     target,
	}
}

func addLabelsAnnotationsNodeSelector(
	pod *corev1.Pod, labels map[string]string, annotations map[string]string, nodeselector map[string]string,
) []jsonpatch.Operation {
	var patch []jsonpatch.Operation
	patch = append(patch, addOrReplacePath("/metadata/labels", pod.Labels, labels))
	if len(annotations) > 0 {
		patch = append(patch, addOrReplacePath("/metadata/annotations", pod.Annotations, annotations))
	}
	if len(nodeselector) > 0 {
		patch = append(patch, addOrReplacePath("/spec/nodeSelector", pod.Spec.NodeSelector, nodeselector))
	}
	return patch
}

func isNodeSelectorExcludingLunaNodes(expressions []corev1.NodeSelectorRequirement, lunaAppName string) bool {
	for _, expression := range expressions {
		if expression.Key == luna.NodeManagedByKey && expression.Operator == corev1.NodeSelectorOpDoesNotExist {
			return true
		}
		if expression.Key == luna.NodeManagedByKey && expression.Operator == corev1.NodeSelectorOpNotIn {
			for _, value := range expression.Values {
				if value == luna.BinSelectionAppName(lunaAppName) || value == luna.BinPackingAppName(lunaAppName) {
					return true
				}
			}
		}
	}
	return false
}

// isPodExcludedFromLunaNodes return true if the pod already has the NodeAffinity that prevents pod from running in luna
// managed nodes
func isPodExcludedFromLunaNodes(pod *corev1.Pod, lunaAppName string) bool {
	if pod.Spec.Affinity != nil &&
		pod.Spec.Affinity.NodeAffinity != nil &&
		pod.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution != nil &&
		pod.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms != nil {

		for _, term := range pod.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms {
			if isNodeSelectorExcludingLunaNodes(term.MatchExpressions, lunaAppName) {
				return true
			}
		}
	}

	return false
}

// addAffinityToExcludePodFromLunaNodes creates a jsonpatch operation that adds the nodeAffinity to prevent pod from
// running in luna managed nodes
func addAffinityToExcludePodFromLunaNodes(pod *corev1.Pod, lunaAppName string) []jsonpatch.Operation {
	if isPodExcludedFromLunaNodes(pod, lunaAppName) {
		return nil
	}
	if pod.Spec.Affinity == nil {
		pod.Spec.Affinity = &corev1.Affinity{}
	}
	if pod.Spec.Affinity.NodeAffinity == nil {
		pod.Spec.Affinity.NodeAffinity = &corev1.NodeAffinity{}
	}
	if pod.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution == nil {
		pod.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution = &corev1.NodeSelector{}
	}

	exclusionAdded := false
	for termIndex, term := range pod.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms {
		for exprIndex, expression := range term.MatchExpressions {
			if expression.Key == luna.NodeManagedByKey && expression.Operator == corev1.NodeSelectorOpNotIn {
				pod.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.
					NodeSelectorTerms[termIndex].MatchExpressions[exprIndex].Values =
					append(pod.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.
						NodeSelectorTerms[termIndex].MatchExpressions[exprIndex].Values,
						luna.BinPackingAppName(lunaAppName), luna.BinSelectionAppName(lunaAppName))
				exclusionAdded = true
				break
			}
		}
		if exclusionAdded {
			break
		}
	}

	if !exclusionAdded {
		pod.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms =
			append(pod.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms,
				corev1.NodeSelectorTerm{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{
							Key:      luna.NodeManagedByKey,
							Operator: corev1.NodeSelectorOpNotIn,
							Values:   []string{luna.BinPackingAppName(lunaAppName), luna.BinSelectionAppName(lunaAppName)},
						},
					},
				},
			)
	}

	return []jsonpatch.Operation{
		{
			Operation: "add",
			Path:      "/spec/affinity",
			Value:     pod.Spec.Affinity,
		},
	}
}

// Comprises pod fields with node selection impact
type podHashFields struct {
	annotations               map[string]string
	volumes                   []corev1.Volume
	containersVolumeMounts    []corev1.VolumeMount
	containersResources       []corev1.ResourceRequirements
	initContainersResources   []corev1.ResourceRequirements
	overhead                  corev1.ResourceList
	nodeName                  string
	nodeSelector              map[string]string
	affinity                  *corev1.Affinity
	topologySpreadConstraints []corev1.TopologySpreadConstraint
}

// Check if `key` is part of a bin-selection node configuration annotation
func nodeConfigurationAnnotation(key string) bool {
	return (slices.Contains(configuration.PodAnnotations, key) ||
		slices.Contains(gcp.BinSelectPodAnnotations, key))
}

// newAPIFieldsToRemove drops fields that Kubernetes API versions added after
// bin-select hashes were first computed, when they are unset, so upgrading
// the Kubernetes libraries doesn't change the hash of an unchanged pod and
// break node reuse. TestPodNodeSelectorHashStableAcrossAPIVersions checks it.
//
// When upgrading k8s.io/api, add each new field of the hashed types (volumes,
// volume mounts, resource requirements, affinity, topology spread
// constraints) here, in its printed form when unset.
var newAPIFieldsToRemove = strings.NewReplacer(
	" RecursiveReadOnly:(*v1.RecursiveReadOnlyMode)<nil>", "",
	" Image:(*v1.ImageVolumeSource)<nil>", "",
	// Added by k8s.io/api v0.37.
	" User:(*int64)<nil>", "",
	" DefaultUser:(*int64)<nil>", "",
	" PodCertificate:(*v1.PodCertificateProjection)<nil>", "",
	" BindMountOptions:([]string)<nil>", "",
	// EmptyDirVolumeSource.Mode, also added by v0.37. Other types already had
	// a Mode field, so match it by the field that follows EmptyDir in
	// VolumeSource.
	" Mode:(*int32)<nil>} GCEPersistentDisk:", "} GCEPersistentDisk:",
)

// podNodeSelector returns a nodeSelector value to use for the bin-selection pod when reuseBinSelectNodes=true.
// We use the hash of the fields from the pod Spec and ObjectMeta that impact node selection to determine the
// node destination id, so such pods can be placed into same nodes.  If the pod has the luna.SetNodeSelectorKey
// annotation, that value is returned rather than a computed hash.
func podNodeSelector(pod *corev1.Pod) string {
	var podNodeSelectionFields podHashFields

	podNodeSelectionFields.annotations = make(map[string]string)
	podAnnotations := pod.GetAnnotations()
	if val, ok := podAnnotations[luna.SetNodeSelectorKey]; ok {
		return val
	}
	for annotation, val := range podAnnotations {
		if nodeConfigurationAnnotation(annotation) {
			podNodeSelectionFields.annotations[annotation] = val
		}
	}

	newVolumes, newMounts := getNodeSelectVolumesAndMounts(pod.Spec)
	podNodeSelectionFields.volumes = newVolumes
	podNodeSelectionFields.containersVolumeMounts = newMounts

	podNodeSelectionFields.containersResources = getResourcesFromContainers(pod.Spec.Containers)
	podNodeSelectionFields.initContainersResources = getResourcesFromContainers(pod.Spec.InitContainers)
	podNodeSelectionFields.overhead = pod.Spec.Overhead

	podNodeSelectionFields.nodeName = pod.Spec.NodeName
	podNodeSelectionFields.nodeSelector = pod.Spec.NodeSelector
	podNodeSelectionFields.affinity = pod.Spec.Affinity
	podNodeSelectionFields.topologySpreadConstraints = pod.Spec.TopologySpreadConstraints

	h := k8s.ComputeHash(podNodeSelectionFields, newAPIFieldsToRemove)
	klog.V(4).Infof("Hash %s for podNodeSelector", h)
	return h
}

func getNodeSelectVolumesAndMounts(ps corev1.PodSpec) ([]corev1.Volume, []corev1.VolumeMount) {
	// we need to strip kube-api-access-<unique-suffix> volume,
	// because suffix is always different, and it breaks consistent hashing of pod spec
	var serviceAccountTokenPrefix = "kube-api-access-"
	var newVolumes []corev1.Volume
	for _, vol := range ps.Volumes {
		if !strings.HasPrefix(vol.Name, serviceAccountTokenPrefix) {
			if vol.PersistentVolumeClaim != nil {
				// We strip ClaimName from PersistentVolumeClaim in hash, because name is
				// different for each stateful set pod and doesn't directly affect node reuse.
				klog.V(4).Infof("Clearing ClaimName %s", vol.PersistentVolumeClaim.ClaimName)
				vol.PersistentVolumeClaim.ClaimName = ""
			}
			newVolumes = append(newVolumes, vol)
		}
	}

	// remove mount in containers
	var newMounts []corev1.VolumeMount
	for _, c := range ps.Containers {
		for _, vm := range c.VolumeMounts {
			if !strings.HasPrefix(vm.Name, serviceAccountTokenPrefix) {
				newMounts = append(newMounts, vm)
			}
		}
	}
	return newVolumes, newMounts
}

// Clear containers' name, env, and image since they do not affect node type selection
func getResourcesFromContainers(containers []corev1.Container) []corev1.ResourceRequirements {
	newResourceRequirements := make([]corev1.ResourceRequirements, 0, len(containers))
	for _, c := range containers {
		newResourceRequirements = append(newResourceRequirements, c.Resources)
	}
	return newResourceRequirements
}
