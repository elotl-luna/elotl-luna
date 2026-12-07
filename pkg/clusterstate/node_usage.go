// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package clusterstate

import (
	"slices"
	"time"

	"github.com/elotl-luna/elotl-luna/pkg/kubernetes"
	apiv1 "k8s.io/api/core/v1"
	"k8s.io/klog/v2"
)

type UtilizationInfo struct {
	CpuUtil float64
	MemUtil float64
	GpuUtil float64
	// Resource name of highest utilization resource
	ResourceName apiv1.ResourceName
	// Max(CpuUtil, MemUtil, GpuUtil)
	Utilization float64
}

type NodeUsage struct {
	// Overall Node information.
	Node *apiv1.Node

	// Pods running on the node.
	Pods []*apiv1.Pod

	// The subset of pods with affinity.
	PodsWithAffinity []*apiv1.Pod

	// The subset of pods with required anti-affinity.
	PodsWithRequiredAntiAffinity []*apiv1.Pod

	// Total requested resource by a normal pod(non daemonset, not a mirror pod)
	PodsRequested *kubernetes.Resource

	DaemonSetAndMirrorPodsRequested *kubernetes.Resource

	PodsUtilization *kubernetes.Resource

	DaemonSetAndMirrorPodsUtilization *kubernetes.Resource

	Allocatable *kubernetes.Resource

	Capacity *kubernetes.Resource

	GpuLabel string
}

func NewNodeUsage(node *apiv1.Node, gpuLabel string) *NodeUsage {
	return &NodeUsage{
		Node:                              node,
		PodsRequested:                     &kubernetes.Resource{},
		DaemonSetAndMirrorPodsRequested:   &kubernetes.Resource{},
		PodsUtilization:                   &kubernetes.Resource{},
		DaemonSetAndMirrorPodsUtilization: &kubernetes.Resource{},
		Allocatable:                       kubernetes.NewResource(node.Status.Allocatable, gpuLabel),
		Capacity:                          kubernetes.NewResource(node.Status.Capacity, gpuLabel),
		GpuLabel:                          gpuLabel,
	}
}

// Clone returns a deep copy of the NodeUsage so that callers can run
// destructive simulations (AddPod/DelPod) without mutating the source.
// The Node and Pod pointers are shared, since they are never mutated; the
// pod-containing slices and the Resource accounting (which AddPod/DelPod
// rewrite in place) are copied.
func (n *NodeUsage) Clone() *NodeUsage {
	if n == nil {
		return nil
	}
	return &NodeUsage{
		Node:                              n.Node,
		Pods:                              slices.Clone(n.Pods),
		PodsWithAffinity:                  slices.Clone(n.PodsWithAffinity),
		PodsWithRequiredAntiAffinity:      slices.Clone(n.PodsWithRequiredAntiAffinity),
		PodsRequested:                     n.PodsRequested.Clone(),
		DaemonSetAndMirrorPodsRequested:   n.DaemonSetAndMirrorPodsRequested.Clone(),
		PodsUtilization:                   n.PodsUtilization.Clone(),
		DaemonSetAndMirrorPodsUtilization: n.DaemonSetAndMirrorPodsUtilization.Clone(),
		Allocatable:                       n.Allocatable.Clone(),
		Capacity:                          n.Capacity.Clone(),
		GpuLabel:                          n.GpuLabel,
	}
}

// deletePodFromList removes pods matching podToDelete's UID from podList.
func deletePodFromList(podList []*apiv1.Pod, podToDelete apiv1.Pod) []*apiv1.Pod {
	podList = slices.DeleteFunc(podList, func(pod *apiv1.Pod) bool {
		return pod.UID == podToDelete.UID
	})
	return podList
}

func (n *NodeUsage) DelPod(podToDelete apiv1.Pod) {
	if kubernetes.IsPodLongTerminating(&podToDelete, time.Now()) {
		return
	}
	podRes := kubernetes.CalculateResourceRequest(&podToDelete.Spec, n.GpuLabel)
	podUtil := kubernetes.CalculateResourceUtilization(&podToDelete.Spec, n.GpuLabel)

	if kubernetes.IsDaemonSetPod(&podToDelete) || kubernetes.IsMirrorPod(&podToDelete) {
		n.DaemonSetAndMirrorPodsRequested.Sub(podRes)
		n.DaemonSetAndMirrorPodsUtilization.Sub(podUtil)
	} else {
		n.PodsRequested.Sub(podRes)
		n.PodsUtilization.Sub(podUtil)
	}

	// Remove pod from n.Pods, n.PodsWithAffinity, n.PodsWithRequiredAntiAffinity
	n.Pods = deletePodFromList(n.Pods, podToDelete)
	if podWithAffinity(&podToDelete) {
		n.PodsWithAffinity = deletePodFromList(n.PodsWithAffinity, podToDelete)
	}
	if podWithRequiredAntiAffinity(&podToDelete) {
		n.PodsWithRequiredAntiAffinity = deletePodFromList(n.PodsWithRequiredAntiAffinity, podToDelete)
	}
}

func (n *NodeUsage) AddPod(pod apiv1.Pod) {
	if kubernetes.IsPodLongTerminating(&pod, time.Now()) {
		return
	}
	podRes := kubernetes.CalculateResourceRequest(&pod.Spec, n.GpuLabel)
	podUtil := kubernetes.CalculateResourceUtilization(&pod.Spec, n.GpuLabel)

	if kubernetes.IsDaemonSetPod(&pod) || kubernetes.IsMirrorPod(&pod) {
		n.DaemonSetAndMirrorPodsRequested.Add(podRes)
		n.DaemonSetAndMirrorPodsUtilization.Add(podUtil)
	} else {
		n.PodsRequested.Add(podRes)
		n.PodsUtilization.Add(podUtil)
	}

	n.Pods = append(n.Pods, &pod)
	if podWithAffinity(&pod) {
		n.PodsWithAffinity = append(n.PodsWithAffinity, &pod)
	}
	if podWithRequiredAntiAffinity(&pod) {
		n.PodsWithRequiredAntiAffinity = append(n.PodsWithRequiredAntiAffinity, &pod)
	}
}

// Returns true if the node has enough remaining capacity to schedule the pod
func (n *NodeUsage) FitPod(pod apiv1.Pod) bool {
	podRes := kubernetes.CalculateResourceRequest(&pod.Spec, n.GpuLabel)
	cpuRes := podRes.MilliCPU + n.PodsUtilization.MilliCPU + n.DaemonSetAndMirrorPodsUtilization.MilliCPU
	if cpuRes >= n.Allocatable.MilliCPU {
		klog.V(4).Infof("pod %s cpu sum %d >= allocatable cpu %d", pod.Name, cpuRes, n.Allocatable.MilliCPU)
		return false
	}
	memRes := podRes.Memory + n.PodsUtilization.Memory + n.DaemonSetAndMirrorPodsUtilization.Memory
	if memRes >= n.Allocatable.Memory {
		klog.V(4).Infof("pod %s mem sum %d >= allocatable mem %d", pod.Name, memRes, n.Allocatable.Memory)
		return false
	}
	ephemeralStorageRes := podRes.EphemeralStorage + n.PodsUtilization.EphemeralStorage + n.DaemonSetAndMirrorPodsUtilization.EphemeralStorage
	if ephemeralStorageRes >= n.Allocatable.EphemeralStorage {
		klog.V(4).Infof("pod %s ephemeralStorage sum %d >= allocatable ephemeralStorage %d", pod.Name, ephemeralStorageRes, n.Allocatable.EphemeralStorage)
		return false
	}
	if n.Allocatable.AllowedPodNumber <= len(n.Pods) {
		klog.V(4).Infof("pod %s AllowedPodNumber %d <= current pod count %d", pod.Name, n.Allocatable.AllowedPodNumber, len(n.Pods))
		return false
	}
	gpuRes := podRes.GPU + n.PodsUtilization.GPU + n.DaemonSetAndMirrorPodsUtilization.GPU
	if gpuRes > n.Allocatable.GPU {
		klog.V(4).Infof("pod %s gpu sum %d > allocatable gpu %d", pod.Name, gpuRes, n.Allocatable.GPU)
		return false
	}

	return true
}

// (requested by normal pods) / (total allocatable)
func (n *NodeUsage) Utilization(includeAllPods bool) UtilizationInfo {

	var include int64 = 0

	if includeAllPods {
		include = 1
	}

	res := UtilizationInfo{}
	res.CpuUtil = float64(n.PodsUtilization.MilliCPU+n.DaemonSetAndMirrorPodsUtilization.MilliCPU*include) / float64(n.Allocatable.MilliCPU)
	res.MemUtil = float64(n.PodsUtilization.Memory+n.DaemonSetAndMirrorPodsUtilization.Memory*include) / float64(n.Allocatable.Memory)
	if n.Allocatable.GPU > 0 {
		res.GpuUtil = float64(n.PodsUtilization.GPU+n.DaemonSetAndMirrorPodsUtilization.GPU*include) / float64(n.Allocatable.GPU)
	}

	switch {
	case res.CpuUtil >= res.MemUtil && res.CpuUtil >= res.GpuUtil:
		res.ResourceName = apiv1.ResourceCPU
		res.Utilization = res.CpuUtil
	case res.MemUtil >= res.CpuUtil && res.MemUtil >= res.GpuUtil:
		res.ResourceName = apiv1.ResourceMemory
		res.Utilization = res.MemUtil
	case res.GpuUtil >= res.MemUtil && res.GpuUtil >= res.CpuUtil:
		res.ResourceName = apiv1.ResourceName(n.GpuLabel)
		res.Utilization = res.GpuUtil
	}
	return res
}

func podWithAffinity(p *apiv1.Pod) bool {
	affinity := p.Spec.Affinity
	return affinity != nil && (affinity.PodAffinity != nil || affinity.PodAntiAffinity != nil)
}

func podWithRequiredAntiAffinity(p *apiv1.Pod) bool {
	affinity := p.Spec.Affinity
	return affinity != nil && affinity.PodAntiAffinity != nil &&
		len(affinity.PodAntiAffinity.RequiredDuringSchedulingIgnoredDuringExecution) != 0
}
