// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	appv1 "k8s.io/api/apps/v1"
	apiv1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/klog/v2"
)

// Resource is a collection of compute resource.
type Resource struct {
	MilliCPU         int64
	Memory           int64
	EphemeralStorage int64
	GPU              int64
	// We store allowedPodNumber (which is Node.Status.Allocatable.Pods().Value())
	// explicitly as int, to avoid conversions and improve performance.
	AllowedPodNumber int
	// ScalarResources
	ScalarResources map[apiv1.ResourceName]int64
}

// NewResource creates a Resource from ResourceList
func NewResource(rl apiv1.ResourceList, gpuLabel string) *Resource {
	r := &Resource{}
	r.AddResourceList(rl)
	addGPUToResource(rl, r, gpuLabel)
	return r
}

// AddResourceList adds ResourceList into Resource.
func (r *Resource) AddResourceList(rl apiv1.ResourceList) {
	for rName, rQuant := range rl {
		switch rName {
		case apiv1.ResourceCPU:
			r.MilliCPU += rQuant.MilliValue()
		case apiv1.ResourceMemory:
			r.Memory += rQuant.Value()
		case apiv1.ResourcePods:
			r.AllowedPodNumber += int(rQuant.Value())
		case apiv1.ResourceEphemeralStorage:
			r.EphemeralStorage += rQuant.Value()
		}
	}
}

func (r *Resource) AddGPU(q resource.Quantity) {
	r.GPU += q.Value()
}

func (r *Resource) Add(other Resource) {
	r.MilliCPU += other.MilliCPU
	r.Memory += other.Memory
	r.AllowedPodNumber += other.AllowedPodNumber
	r.EphemeralStorage += other.EphemeralStorage
	r.GPU += other.GPU

	if r.ScalarResources == nil && len(other.ScalarResources) > 0 {
		r.ScalarResources = map[apiv1.ResourceName]int64{}
	}
	for rName, rQuant := range other.ScalarResources {
		r.ScalarResources[rName] += rQuant
	}
}

func (r *Resource) Sub(other Resource) {
	r.MilliCPU -= other.MilliCPU
	r.Memory -= other.Memory
	r.AllowedPodNumber -= other.AllowedPodNumber
	r.EphemeralStorage -= other.EphemeralStorage
	r.GPU -= other.GPU

	if r.ScalarResources == nil && len(other.ScalarResources) > 0 {
		r.ScalarResources = map[apiv1.ResourceName]int64{}
	}
	for rName, rQuant := range other.ScalarResources {
		r.ScalarResources[rName] -= rQuant
	}
}

// SetMaxResource compares with ResourceList and takes max value for each Resource.
func (r *Resource) SetMaxResource(rl apiv1.ResourceList) {
	for rName, rQuantity := range rl {
		switch rName {
		case apiv1.ResourceMemory:
			r.Memory = max(r.Memory, rQuantity.Value())
		case apiv1.ResourceCPU:
			r.MilliCPU = max(r.MilliCPU, rQuantity.MilliValue())
		case apiv1.ResourceEphemeralStorage:
			r.EphemeralStorage = max(r.EphemeralStorage, rQuantity.Value())
		}
	}
}

// Clone returns a deep copy of the Resource. The ScalarResources map is copied
// so that mutating the clone (via Add/Sub) does not affect the original.
func (r *Resource) Clone() *Resource {
	if r == nil {
		return nil
	}
	clone := &Resource{
		MilliCPU:         r.MilliCPU,
		Memory:           r.Memory,
		EphemeralStorage: r.EphemeralStorage,
		GPU:              r.GPU,
		AllowedPodNumber: r.AllowedPodNumber,
	}
	if len(r.ScalarResources) > 0 {
		clone.ScalarResources = make(map[apiv1.ResourceName]int64, len(r.ScalarResources))
		for name, val := range r.ScalarResources {
			clone.ScalarResources[name] = val
		}
	}
	return clone
}

func (r *Resource) CpuQuantity() *resource.Quantity {
	return resource.NewMilliQuantity(r.MilliCPU, resource.DecimalExponent)
}

func (r *Resource) MemoryQuantity() *resource.Quantity {
	return resource.NewQuantity(r.Memory, resource.DecimalExponent)
}

func (r *Resource) EphemeralStorageQuantity() *resource.Quantity {
	return resource.NewQuantity(r.EphemeralStorage, resource.DecimalExponent)
}

func (r *Resource) GPUQuantity() *resource.Quantity {
	return resource.NewQuantity(r.GPU, resource.DecimalSI)
}

func max(a, b int64) int64 {
	if a >= b {
		return a
	}
	return b
}

// resourceRequest = max(sum(podSpec.Containers), podSpec.InitContainers) + overHead, resource needed for scheduling
func CalculateResourceRequest(podSpec *apiv1.PodSpec, gpuLabel string) (res Resource) {
	resPtr := &res
	for _, c := range podSpec.Containers {
		resPtr.AddResourceList(c.Resources.Requests)

		// GPU can be only specified in limits
		addGPUToResource(c.Resources.Limits, resPtr, gpuLabel)
	}

	for _, ic := range podSpec.InitContainers {
		resPtr.SetMaxResource(ic.Resources.Requests)
	}

	// If Overhead is being utilized, add to the total requests for the pod
	if podSpec.Overhead != nil {
		resPtr.AddResourceList(podSpec.Overhead)
	}

	return
}

// resourceUtilization = sum(podSpec.Containers), resource utilization of a pod at runtime(i.e., running)
func CalculateResourceUtilization(podSpec *apiv1.PodSpec, gpuLabel string) (res Resource) {
	resPtr := &res
	for _, c := range podSpec.Containers {
		resPtr.AddResourceList(c.Resources.Requests)
		addGPUToResource(c.Resources.Limits, resPtr, gpuLabel)
	}
	return
}

func AddNodeCapacity(resPtr *Resource, node *apiv1.Node, gpuLabel string) {
	resPtr.AddResourceList(node.Status.Capacity)
	addGPUToResource(node.Status.Capacity, resPtr, gpuLabel)
}

func CalculateNodeCapacity(node *apiv1.Node, gpuLabel string) (res Resource) {
	resPtr := &res
	AddNodeCapacity(resPtr, node, gpuLabel)
	return
}

func CalculateClusterCapacity(nodeList []*apiv1.Node, gpuLabel string) (res Resource) {
	resPtr := &res
	for _, node := range nodeList {
		AddNodeCapacity(resPtr, node, gpuLabel)
	}

	return
}

func addGPUToResource(podResources apiv1.ResourceList, res *Resource, gpuLabel string) {
	gpu, ok := podResources[apiv1.ResourceName(gpuLabel)]
	if ok {
		res.AddGPU(gpu)
		return
	}
}

func RequiredResourceForDaemonSets(daemonSets []*appv1.DaemonSet, gpuLabel string) Resource {
	r := Resource{}
	for _, d := range daemonSets {
		resReq := CalculateResourceRequest(&d.Spec.Template.Spec, gpuLabel)
		klog.V(4).Infof("RequiredResourceForDaemonSets for %s is %v", d.GetName(), resReq)
		r.Add(resReq)
	}
	return r
}

func RequiredResourceForPod(pod *apiv1.Pod, gpuLabel string) Resource {
	resReq := CalculateResourceRequest(&pod.Spec, gpuLabel)
	klog.V(4).Infof("RequiredResourceForPod for %s is %v", pod.GetName(), resReq)
	return resReq
}

// RequiredResourceForPods returns the minimum resources required to schedule a pod
func RequiredResourceForPods(pods []*apiv1.Pod, daemonSets []*appv1.DaemonSet, gpuLabel string) Resource {
	r := RequiredResourceForDaemonSets(daemonSets, gpuLabel)

	for _, pod := range pods {
		r.Add(RequiredResourceForPod(pod, gpuLabel))
	}

	return r
}
