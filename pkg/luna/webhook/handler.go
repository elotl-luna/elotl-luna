// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package webhook

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"gomodules.xyz/jsonpatch/v2"
	admissionv1 "k8s.io/api/admission/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/tools/record"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/elotl-luna/elotl-luna/pkg/configuration"
	"github.com/elotl-luna/elotl-luna/pkg/kubernetes"
	"github.com/elotl-luna/elotl-luna/pkg/luna"
)

type MutatingHandler struct {
	podSelectors        []labels.Selector
	podAnnotationsMap   map[string]string
	podConf             configuration.PodStorageConf
	thresholdCpu        resource.Quantity
	thresholdMemory     resource.Quantity
	thresholdGPU        resource.Quantity
	placeBoundPVC       bool
	placeNodeSelector   bool
	namespacesExclude   []string
	reuseBinSelectNodes bool
	skipIgnoredPods     bool
	appName             string
	archFilter          luna.ArchFilter
	cloudProvider       string
	eventRecorder       record.EventRecorder
	gpuLabel            string
}

// For some cloud providers req.Name will be empty so we use pod.Name instead;
// then if pod.Name is not yet populated, we use first container name
func name(pod *corev1.Pod, req *admission.Request) string {
	var podName = req.Name
	if podName == "" {
		podName = pod.Name
	}
	if podName == "" && len(pod.Spec.Containers) > 0 {
		podName = pod.Spec.Containers[0].Name
	}
	return podName
}

func (mh *MutatingHandler) Handle(_ context.Context, req admission.Request) admission.Response {
	var pod corev1.Pod
	if err := json.Unmarshal(req.Object.Raw, &pod); err != nil {
		klog.Errorf("failed to unmarshal raw pod object: %v", err)
		return admission.Errored(http.StatusBadRequest, err)
	}

	patches := mh.getPodPatches(&pod, &req)
	if patches == nil {
		return admission.Response{
			AdmissionResponse: admissionv1.AdmissionResponse{
				Allowed: true,
			},
		}
	}
	klog.Infof("AdmissionReview Kind=%q\n"+
		"Namespace=%q "+
		"Name=%q/%q "+
		"UID=%v "+
		"patchOperation=%v "+
		"UserInfo=%v"+
		"AdmissionResponse=%v",
		req.Kind,
		req.Namespace,
		req.Namespace,
		name(&pod, &req),
		req.UID,
		req.Operation,
		req.UserInfo,
		patches)

	return admission.Response{
		Patches: patches,
		AdmissionResponse: admissionv1.AdmissionResponse{
			Allowed: true,
		},
	}
}

func (mh *MutatingHandler) isPodProcessed(pod *corev1.Pod, lunaAppName string) bool {
	return isPodExcludedFromLunaNodes(pod, lunaAppName) || mh.alreadyMutated(pod)
}

// shouldPodBeExcludedFromLunaNodes returns true if the pod should be excluded from being assigned to a Node managed by Luna
func (mh *MutatingHandler) shouldPodBeExcludedFromLunaNodes(pod *corev1.Pod, req *admission.Request) bool {
	if mh.shouldPodBeAssignedToLunaNodes(pod, req) {
		return false
	}

	// we want to allow daemon set pods and critical pods to run on luna managed nodes
	return !kubernetes.IsDaemonSetPod(pod) && !kubernetes.IsCriticalPod(pod)
}

// shouldPodBeAssignedToLunaNodes returns true if the pod should be assigned to a Node managed by Luna
func (mh *MutatingHandler) shouldPodBeAssignedToLunaNodes(pod *corev1.Pod, req *admission.Request) bool {
	var podName = name(pod, req)
	if kubernetes.IsDaemonSetPod(pod) {
		klog.Infof("Skipping pod %s because it's a part of daemonset", podName)
		return false
	}
	if slices.Contains(mh.namespacesExclude, req.Namespace) {
		klog.Infof("Skipping pod %s because it's in excluded namespace %s", podName, req.Namespace)
		return false
	}

	if !mh.matchSelectors(podName, pod) && !mh.matchAnnotations(podName, pod) {
		klog.Infof("Skipping pod %s because it doesn't match any label selectors or annotations", podName)
		return false
	}

	if value, ok := pod.GetAnnotations()[luna.PodIgnoreKey]; ok && value == "true" {
		klog.Infof(
			"Skipping pod %s because it has the %s annotation set to true",
			podName,
			luna.PodIgnoreKey,
		)
		return false
	}

	if !supportedNodeSelector(podName, pod, mh.placeNodeSelector, mh.archFilter) {
		return false
	}

	// If the pod's any PVC is bounded, whether to assign this pod to Luna depends on the webhook flag
	if mh.skipBoundedPVC(pod) {
		klog.Infof("skipping pod %s because it has a PVC that's bounded", podName)
		return false
	}

	zoneAffinity := configuration.GetPodZoneAffinity(pod)
	if len(zoneAffinity) > 0 {
		if configuration.GetPodZoneSpread(pod) {
			klog.Infof("Skipping pod %s because its spec includes both zone affinity and zone spread", podName)
			return false
		}
		if len(zoneAffinity) > 1 {
			klog.Warningf("Pod %s has %d affinity zones; Luna only uses 1 of the zones in supported affinity",
				podName, len(zoneAffinity))
		}
	}

	return true
}

func (mh *MutatingHandler) getPodPatches(pod *corev1.Pod, req *admission.Request) []jsonpatch.Operation {
	var podName = name(pod, req)
	if mh.isPodProcessed(pod, mh.appName) {
		klog.Infof("skipping pod %s/%s because it's already processed.", pod.Namespace, podName)
		return nil
	}

	if mh.shouldPodBeAssignedToLunaNodes(pod, req) {
		return mh.assignPodToLunaNodes(pod, req)
	}

	if mh.shouldPodBeExcludedFromLunaNodes(pod, req) {
		if mh.skipIgnoredPods {
			klog.Infof("Ignored pod %s skipped, node selector not set", podName)
		} else {
			klog.Infof("Ignored pod %s updated, node selector set to prevent running on Luna nodes", podName)
			return addAffinityToExcludePodFromLunaNodes(pod, mh.appName)
		}
	}
	return nil
}

func (mh *MutatingHandler) alreadyMutated(pod *corev1.Pod) bool {
	value, ok := pod.Labels[luna.PodManagedByKey]
	// if already mutated, the value must exist and the value is either app bin-packing or app bin-selection
	return ok && (value == luna.BinPackingAppName(mh.appName) || value == luna.BinSelectionAppName(mh.appName))
}

// Returns true if pod matches any of the Luna pod selectors
func (mh *MutatingHandler) matchSelectors(podName string, pod *corev1.Pod) bool {
	for _, podSelector := range mh.podSelectors {
		if podSelector.Matches(labels.Set(pod.GetLabels())) {
			klog.Infof("matchSelectors true for pod %s", podName)
			return true
		}
	}
	return false
}

// Returns true if pod matches any of the Luna annotations
func (mh *MutatingHandler) matchAnnotations(podName string, pod *corev1.Pod) bool {
	for k, v := range pod.Annotations {
		val, ok := mh.podAnnotationsMap[k]
		if ok && val == v {
			klog.Infof("matchAnnotations true for pod %s; key=%s, val=%s", podName, k, v)
			return true
		}
	}
	return false
}

func (mh *MutatingHandler) anyOfPVCsBounded(podPVCsNames map[string]struct{}) (bool, error) {
	podPVCsList, err := mh.podConf.GetPodBoundPVCs(podPVCsNames)
	return len(podPVCsList) > 0, err
}

func (mh *MutatingHandler) skipBoundedPVC(pod *corev1.Pod) bool {
	if podPVCsNames := configuration.GetPodPVCsNames(pod); len(podPVCsNames) > 0 {
		// we check whether pod's PVC is already bounded to any node
		hasBoundedPVC, err := mh.anyOfPVCsBounded(podPVCsNames)
		if err != nil {
			klog.Errorf("Cannot list PVCs: %s", err)
			return true
		}
		if hasBoundedPVC && !mh.placeBoundPVC {
			return true
		}
	}
	return false
}

func (mh *MutatingHandler) assignPodToLunaNodes(pod *corev1.Pod, req *admission.Request) []jsonpatch.Operation {
	var podName = name(pod, req)
	podLabels := map[string]string{}
	podAnnotations := map[string]string{}
	nodeSelector := map[string]string{}
	mh.CheckResources(pod, podName)
	if mh.IsBinSelected(pod, podName) {
		var nodePoolName = luna.NodePoolName(string(req.UID), mh.appName, mh.cloudProvider)
		podLabels[luna.PodManagedByKey] = luna.BinSelectionAppName(mh.appName)
		if mh.reuseBinSelectNodes {
			nodeSelector[luna.NodeSelectorKey] = podNodeSelector(pod)
		} else {
			nodeSelector[luna.NodeSelectorKey] = nodePoolName
		}
		podAnnotations[luna.NodePoolNameKey] = nodePoolName
	} else {
		var binPackingAppName = luna.BinPackingAppName(mh.appName)
		podLabels[luna.PodManagedByKey] = binPackingAppName
		nodeSelector[luna.NodeSelectorKey] = binPackingAppName
	}
	klog.Infof(
		"Setting node selector to %s for %s",
		nodeSelector[luna.NodeSelectorKey],
		podName,
	)
	return addLabelsAnnotationsNodeSelector(pod, podLabels, podAnnotations, nodeSelector)
}

func HasBinSelectedAnnotation(pod *corev1.Pod, podName string) bool {
	// Check if pod has an instance-specific or force-bin-select annotation
	annotations := pod.GetAnnotations()
	for k, v := range annotations {
		if k == configuration.ForceBinSelect {
			boolVal, err := strconv.ParseBool(v)
			if err == nil {
				return boolVal
			} else {
				klog.Warningf(
					"ignoring unexpected value %s for annotation %s on pod %s",
					v, k, podName)
			}
		} else if nodeConfigurationAnnotation(k) {
			return true
		}
	}
	return false
}

func (mh *MutatingHandler) IsBinSelected(pod *corev1.Pod, podName string) bool {
	if HasBinSelectedAnnotation(pod, podName) {
		return true
	}
	res := kubernetes.CalculateResourceRequest(&pod.Spec, mh.gpuLabel)
	if res.CpuQuantity().Cmp(mh.thresholdCpu) == -1 &&
		res.MemoryQuantity().Cmp(mh.thresholdMemory) == -1 &&
		res.GPUQuantity().Cmp(mh.thresholdGPU) == -1 {
		return false
	} else {
		return true
	}
}

func (mh *MutatingHandler) CheckResources(pod *corev1.Pod, podName string) {
	// Log warning if pod is missing CPU or memory resource requests, since Luna uses these settings to
	// categorize placement as bin-pack vs bin-select, to allocate node resoures for scale up, and to
	// consolidate pods during scale-down of non-empty bin-pack nodes.
	res := kubernetes.CalculateResourceRequest(&pod.Spec, mh.gpuLabel)
	if res.CpuQuantity().Sign() != 1 {
		klog.Warningf("pod %s does not include cpu in its resources requests spec", podName)
		mh.eventRecorder.Eventf(
			pod,
			corev1.EventTypeWarning,
			luna.MissingResourceRequestEvent,
			"pod %s does not include cpu in its resources requests spec", podName,
		)
	}
	if res.MemoryQuantity().Sign() != 1 {
		klog.Warningf("pod %s does not include memory in its resources requests spec", podName)
		mh.eventRecorder.Eventf(
			pod,
			corev1.EventTypeWarning,
			luna.MissingResourceRequestEvent,
			"pod %s does not include memory in its resources requests spec", podName,
		)
	}
}

type BinSelectionThresholds struct {
	Cpu resource.Quantity
	Mem resource.Quantity
	GPU resource.Quantity
}

type namedError struct {
	Err  error
	Name string
}

func formatErrors(errs []namedError) error {
	var s = make([]string, 0, len(errs))
	for _, e := range errs {
		s = append(s, fmt.Sprintf("%s: %s", e.Name, e.Err))
	}

	return fmt.Errorf(
		"unable to parse the following: %s",
		strings.Join(s, ", "),
	)
}

func NewBinSelectionThresholds(cpu, mem, gpu string) (*BinSelectionThresholds, error) {
	var errors []namedError

	cpuQty, err := resource.ParseQuantity(cpu)
	if err != nil {
		errors = append(errors, namedError{Err: err, Name: "binSelectPodCpuThreshold"})
	}
	memQty, err := resource.ParseQuantity(mem)
	if err != nil {
		errors = append(errors, namedError{Err: err, Name: "binSelectPodMemoryThreshold"})
	}
	gpuQty, err := resource.ParseQuantity(gpu)
	if err != nil {
		errors = append(errors, namedError{Err: err, Name: "binSelectPodGPUThreshold"})
	}

	if len(errors) > 0 {
		return nil, formatErrors(errors)
	}

	return &BinSelectionThresholds{
		Cpu: cpuQty,
		Mem: memQty,
		GPU: gpuQty,
	}, nil
}
