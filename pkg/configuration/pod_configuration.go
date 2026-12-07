// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package configuration

import (
	"reflect"
	"strconv"
	"strings"

	"github.com/elotl-luna/elotl-luna/pkg/labelkeys"
	apiv1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	v1lister "k8s.io/client-go/listers/core/v1"
	v1storagelister "k8s.io/client-go/listers/storage/v1"
	"k8s.io/klog/v2"
)

const (
	ElotlNodeKeyPrefix = labelkeys.NodePrefix
	// if pod has the annotation of "node.elotl.co/instance-family-exclusions=g3,g3s"
	// then g3, g3s instances should be excluded
	// otherwise all instances are considered by default
	InstanceFamilyExclusions = ElotlNodeKeyPrefix + "instance-family-exclusions"
	// if pod has the annotation of "node.elotl.co/instance-family-inclusions=g3,g3s"
	// then only g3, g3s instances should be considered
	// otherwise all instances are considered by default
	InstanceFamilyInclusions = ElotlNodeKeyPrefix + "instance-family-inclusions"
	// if pod has the annotation of "node.elotl.co/instance-type-regexp=^c6g.4xlarge$"
	// then only instances matching that pattern should be considered
	// otherwise all instances are considered by default
	InstanceTypeRegexp = ElotlNodeKeyPrefix + "instance-type-regexp"
	// if pod has the annotation of "node.elotl.co/instance-gpu-skus=V100,T4"
	// then only v100 and T4 gpus instances should be considered
	// otherwise all instances are considered by default
	InstanceGPUSkus = ElotlNodeKeyPrefix + "instance-gpu-skus"
	// if pod has the annotation of "node.elotl.co/instance-max-gpus=2"
	// then only instances with 2 gpus or fewer should be considered
	// otherwise all instances are considered by default (0==default)
	InstanceMaxGPUs = ElotlNodeKeyPrefix + "instance-max-gpus"
	// if pod has the annotation of "node.elotl.co/instance-max-cost=5.75"
	// then only instances that cost $5.75 or less per hour should be considered
	// otherwise all instances are considered by default
	InstanceMaxCost = ElotlNodeKeyPrefix + "instance-max-cost"
	// if pod has the annotation "node.elotl.co/force-bin-select"=true then Luna uses
	// bin-select node allocation, even if it would otherwise use bin-packing for the pod;
	// if false or absent, Luna uses its normal process to chose bin-select vs bin-packing.
	ForceBinSelect = ElotlNodeKeyPrefix + "force-bin-select"
	// if pod has the annotation of "node.elotl.co/aks-pod-subnet:podsubnet1"
	// then Azure Luna should schedule it in a node pool that specifies that podsubnet.
	// Note: podsubnet specification is only used by Dynamic Azure CNI networking.
	AKSPodSubnet = ElotlNodeKeyPrefix + "aks-pod-subnet"
	// If pod has the annotation "node.elotl.co/instance-offerings=XXX" then Luna
	// will use the specified offering to provision the node.
	// Note that multple offerings can be specified.
	InstanceOfferings = ElotlNodeKeyPrefix + "instance-offerings"

	InstanceOfferingOnDemand = "on-demand"
	InstanceOfferingSpot     = "spot"

	ZoneLabelKey      = "topology.kubernetes.io/zone"
	ZoneLabelKeyPVEKS = "topology.ebs.csi.aws.com/zone"
	ZoneLabelKeyPVGKE = "topology.gke.io/zone"
	hostLabelKey      = "kubernetes.io/hostname"
)

// Pod Annotations used to configure the node(s).
var PodAnnotations = []string{
	AKSPodSubnet,
	ForceBinSelect,
	InstanceGPUSkus,
	InstanceMaxCost,
	InstanceMaxGPUs,
	InstanceOfferings,
	// Used by node type filtering. See pkg/luna/manager/node_type_filter.go
	InstanceTypeRegexp,
	InstanceFamilyExclusions,
	InstanceFamilyInclusions,
}

type PodPlacementConfiguration struct {
	GPUSkus      map[string]struct{}
	AKSPodSubnet string
	ZoneAffinity []string
	ZoneSpread   bool
	MaxGPUs      int
	MaxCost      float64
}

func (pd *PodPlacementConfiguration) IsGPUSkuConsidered(gpuSku string) bool {
	if len(pd.GPUSkus) == 0 {
		return true
	}

	_, found := pd.GPUSkus[gpuSku]
	return found
}

func ParseInstanceOfferings(instanceOfferings map[string]struct{}, offerings string) {
	if len(offerings) > 0 {
		for _, offering := range strings.Split(offerings, ",") {
			instanceOfferings[strings.TrimSpace(offering)] = struct{}{}
		}
	}

	// instance-offerings is empty -> InstanceOfferingOnDemand [default]
	if len(instanceOfferings) == 0 {
		instanceOfferings[InstanceOfferingOnDemand] = struct{}{}
	}
}

// Given a map of pvc names associated with the pod, return the associated list of pvcs.
func GetPodBoundPVCs(
	podPVCsNames map[string]struct{}, pvcLister v1lister.PersistentVolumeClaimLister,
) ([]*apiv1.PersistentVolumeClaim, error) {
	podPVCsList := make([]*apiv1.PersistentVolumeClaim, 0)

	fullPVCsList, err := pvcLister.List(labels.Everything())
	if err != nil {
		return podPVCsList, err
	}

	for _, pvc := range fullPVCsList {
		if _, ok := podPVCsNames[pvc.Name]; ok {
			podPVCsList = append(podPVCsList, pvc)
		}
	}
	return podPVCsList, nil
}

// Return a map of the pod's PVCs names.
func GetPodPVCsNames(pod *apiv1.Pod) map[string]struct{} {
	podPVCsNames := make(map[string]struct{})
	for _, v := range pod.Spec.Volumes {
		if v.PersistentVolumeClaim != nil {
			podPVCsNames[v.PersistentVolumeClaim.ClaimName] = struct{}{}
		}
	}
	return podPVCsNames
}

func isZoneLabelKey(key string) bool {
	return key == ZoneLabelKey || key == ZoneLabelKeyPVEKS || key == ZoneLabelKeyPVGKE
}

// Return any zoneAffinity settings expressed via nodeSelector.
func getPodZoneAffinityNodeSelector(pod *apiv1.Pod) []string {
	zoneAffinity := make([]string, 0)
	nodeSelector := pod.Spec.NodeSelector
	for k, v := range nodeSelector {
		if isZoneLabelKey(k) {
			zoneAffinity = append(zoneAffinity, v)
			return zoneAffinity
		}
	}
	klog.V(4).Infof("pod %s zone affinity from node selector is %v", pod.Name, zoneAffinity)
	return zoneAffinity
}

// Return any zoneAffinity settings expressed via nodeAffinity field.
func getPodZoneAffinityNodeAffinity(pod *apiv1.Pod) []string {
	zoneAffinity := make([]string, 0)
	affinity := pod.Spec.Affinity
	if affinity != nil &&
		affinity.NodeAffinity != nil &&
		affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution != nil &&
		affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms != nil {
		for _, term := range affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms {
			for _, expression := range term.MatchExpressions {
				// Note: expecting that OpIn is the only needed operator here.
				if isZoneLabelKey(expression.Key) && expression.Operator == apiv1.NodeSelectorOpIn {
					zoneAffinity = append(zoneAffinity, expression.Values...)
				}
			}
		}
	}
	klog.V(4).Infof("pod %s zone affinity from node affinity is %v", pod.Name, zoneAffinity)
	return zoneAffinity
}

// Update zoneAffinity with any zoneAffinity settings expressed via bound persistent volume.
func getPVZoneAffinity(
	zoneAffinity []string, pvName string, pvLister v1lister.PersistentVolumeLister,
) ([]string, error) {
	pv, err := pvLister.Get(pvName)
	if err != nil {
		return zoneAffinity, err
	}
	affinity := pv.Spec.NodeAffinity
	if affinity != nil && affinity.Required != nil && affinity.Required.NodeSelectorTerms != nil {
		for _, term := range affinity.Required.NodeSelectorTerms {
			for _, expression := range term.MatchExpressions {
				// Note: expecting that OpIn is the only needed operator here.
				if isZoneLabelKey(expression.Key) && expression.Operator == apiv1.NodeSelectorOpIn {
					zoneAffinity = append(zoneAffinity, expression.Values...)
					klog.V(4).Infof("PV %s has zone affinity: %v", pvName, expression.Values)
				}
			}
		}
	}
	return zoneAffinity, nil
}

// Update zoneAffinity with any zoneAffinity settings expressed via bound storage class.
func getSCZoneAffinity(
	zoneAffinity []string, scName string, scLister v1storagelister.StorageClassLister,
) ([]string, error) {
	sc, err := scLister.Get(scName)
	if err != nil {
		return zoneAffinity, err
	}
	allowedTopologies := sc.AllowedTopologies
	if len(allowedTopologies) > 0 {
		for _, topSelectorTerm := range allowedTopologies {
			for _, expression := range topSelectorTerm.MatchLabelExpressions {
				if isZoneLabelKey(expression.Key) {
					zoneAffinity = append(zoneAffinity, expression.Values...)
					klog.V(4).Infof("Storage Class %s has zone affinity: %v", scName, expression.Values)
				}
			}
		}
	}
	return zoneAffinity, nil
}

// Return any zoneAffinity settings expressed via bound PVC storage in persistent volume or storage class.
func getPodZoneAffinityStorageAffinity(
	pod *apiv1.Pod, pvcLister v1lister.PersistentVolumeClaimLister,
	pvLister v1lister.PersistentVolumeLister, scLister v1storagelister.StorageClassLister,
) []string {
	zoneAffinity := make([]string, 0)
	podPVCsNames := GetPodPVCsNames(pod)
	if len(podPVCsNames) == 0 {
		return zoneAffinity
	}

	podPVCsList, err := GetPodBoundPVCs(podPVCsNames, pvcLister)
	if err != nil {
		klog.Errorf("cannot obtain bound PVCs for pod %s", pod.Name)
		return zoneAffinity
	}

	for _, podPVC := range podPVCsList {
		pvName := podPVC.Spec.VolumeName
		scName := podPVC.Spec.StorageClassName
		switch {
		case len(pvName) > 0:
			klog.V(4).Infof("checking pv %s for zone affinity constraints", pvName)
			zoneAffinity, err = getPVZoneAffinity(zoneAffinity, pvName, pvLister)
			if err != nil {
				klog.Errorf("cannot obtain bound PV %s for pod %s err %s", pvName, pod.Name, err)
			}
		case scName != nil && len(*scName) > 0:
			klog.V(4).Infof("checking sc %s for zone affinity constraints", *scName)
			zoneAffinity, err = getSCZoneAffinity(zoneAffinity, *scName, scLister)
			if err != nil {
				klog.Errorf("cannot obtain bound SC %s for pod %s err %s", *scName, pod.Name, err)
			}
		default:
			klog.V(3).Infof("pod %s podPVC %s has no persistent volume or storage class name",
				pod.Name, podPVC.Name)
		}
	}
	klog.V(4).Infof("pod %s zone affinity from PVC storage is %v", pod.Name, zoneAffinity)
	return zoneAffinity
}

// Checks first for zone affinity expressed as nodeSelector including ZoneLabelKey: zone-val
// and then alternatively as ZoneLabelKey match in affinity/nodeAffinity/nodeSelectorTerms.
func GetPodZoneAffinity(pod *apiv1.Pod) []string {
	zoneAffinity := getPodZoneAffinityNodeSelector(pod)
	if len(zoneAffinity) > 0 {
		return zoneAffinity
	}
	return getPodZoneAffinityNodeAffinity(pod)
}

// Checks first for zone affinity expressed as nodeSelector including ZoneLabelKey: zone-val
// and then alternatively as ZoneLabelKey match in affinity/nodeAffinity/nodeSelectorTerms,
// and then alternatively as ZoneLabelKey match in any bound pvc pv.
func GetPodOrBoundPVCZoneAffinity(
	pod *apiv1.Pod, pvcLister v1lister.PersistentVolumeClaimLister,
	pvLister v1lister.PersistentVolumeLister, scLister v1storagelister.StorageClassLister,
) []string {
	zoneAffinity := GetPodZoneAffinity(pod)
	if len(zoneAffinity) > 0 {
		return zoneAffinity
	}
	return getPodZoneAffinityStorageAffinity(pod, pvcLister, pvLister, scLister)
}

// Returns at most 1 constraint for the given topologyKey and whenUnsatisfiable value, as per K8s spec
func getPodTopologySpreadConstraint(pod *apiv1.Pod, topologyKey string) *apiv1.TopologySpreadConstraint {
	if pod.Spec.TopologySpreadConstraints != nil {
		for _, constraint := range pod.Spec.TopologySpreadConstraints {
			if constraint.TopologyKey == topologyKey && constraint.WhenUnsatisfiable == "DoNotSchedule" {
				return &constraint
			}
		}
	}
	return nil
}

func GetPodZoneSpread(pod *apiv1.Pod) bool {
	return getPodTopologySpreadConstraint(pod, ZoneLabelKey) != nil
}

func getPodHostAntiAffinity(pod *apiv1.Pod) []apiv1.PodAffinityTerm {
	antiAffinityTerms := make([]apiv1.PodAffinityTerm, 0)
	affinity := pod.Spec.Affinity
	if affinity != nil &&
		affinity.PodAntiAffinity != nil &&
		len(affinity.PodAntiAffinity.RequiredDuringSchedulingIgnoredDuringExecution) > 0 {
		for _, antiTerm := range affinity.PodAntiAffinity.RequiredDuringSchedulingIgnoredDuringExecution {
			if antiTerm.TopologyKey == hostLabelKey {
				antiAffinityTerms = append(antiAffinityTerms, antiTerm)
			}
		}
	}
	return antiAffinityTerms
}

func getPodHostTopologySpreadConstraint(pod *apiv1.Pod) *apiv1.TopologySpreadConstraint {
	return getPodTopologySpreadConstraint(pod, hostLabelKey)
}

func GetPodHostSpread(pod *apiv1.Pod) bool {
	return getPodHostTopologySpreadConstraint(pod) != nil ||
		len(getPodHostAntiAffinity(pod)) != 0
}

// Given 2 host spread pods, return true if they are in the same namespace and have exactly
// matching host spread configuration.  Used to form a pod group for scale request creation.
func IsHostSpreadConfigMatch(pod1, pod2 *apiv1.Pod) bool {
	if pod1.GetNamespace() != pod2.GetNamespace() {
		return false
	}

	pod1SpreadConstraint := getPodHostTopologySpreadConstraint(pod1)
	pod2SpreadConstraint := getPodHostTopologySpreadConstraint(pod2)
	if !reflect.DeepEqual(pod1SpreadConstraint, pod2SpreadConstraint) {
		return false
	}

	pod1AntiAffinity := getPodHostAntiAffinity(pod1)
	pod2AntiAffinity := getPodHostAntiAffinity(pod2)
	return reflect.DeepEqual(pod1AntiAffinity, pod2AntiAffinity)
}

func podMatchesHostTopologySpreadConstraint(
	pod1HostTopologySpreadConstraint *apiv1.TopologySpreadConstraint,
	pod1 *apiv1.Pod,
	pod2Labels labels.Labels,
) bool {
	if pod1HostTopologySpreadConstraint != nil {
		selector, err := metav1.LabelSelectorAsSelector(pod1HostTopologySpreadConstraint.LabelSelector)
		if err != nil {
			klog.Errorf("error when forming selector from pod %s topology spread constraint: %s", pod1.Name, err)
			return true // Be conservative if error occurs
		}
		if selector.Matches(pod2Labels) {
			return true
		}
	}
	return false
}

func podMatchesHostAntiAffinity(
	pod1HostAntiAffinity []apiv1.PodAffinityTerm,
	pod1 *apiv1.Pod,
	pod2Labels labels.Labels,
) bool {
	for _, aaterm := range pod1HostAntiAffinity {
		selector, err := metav1.LabelSelectorAsSelector(aaterm.LabelSelector)
		if err != nil {
			klog.Errorf("error when forming selector from pod %s anti-affinity constraint: %s", pod1.Name, err)
			return true // Be conservative if error occurs
		}
		if selector.Matches(pod2Labels) {
			return true
		}
	}
	return false
}

// Given 2 host spread pods, return true if they are host anti-affine.
// Check if incomingPod matches any host AntiAffinity term in existingPod
// or if existingPod matches any host AntiAffinity term in incomingPod.
func ArePodsHostAntiAffine(incomingPod, existingPod *apiv1.Pod) bool {

	incomingPodLabels := labels.Set(incomingPod.Labels)
	existingPodLabels := labels.Set(existingPod.Labels)

	incomingPodHostTopologySpreadConstraint := getPodHostTopologySpreadConstraint(incomingPod)
	existingPodHostTopologySpreadConstraint := getPodHostTopologySpreadConstraint(existingPod)
	if podMatchesHostTopologySpreadConstraint(incomingPodHostTopologySpreadConstraint, incomingPod, existingPodLabels) ||
		podMatchesHostTopologySpreadConstraint(existingPodHostTopologySpreadConstraint, existingPod, incomingPodLabels) {
		klog.V(4).Infof("pod %s and pod %s are host anti-affine, detected via topologySpreadConstraint",
			incomingPod.Name, existingPod.Name)
		return true
	}

	incomingPodHostAntiAffinity := getPodHostAntiAffinity(incomingPod)
	existingPodHostAntiAffinity := getPodHostAntiAffinity(existingPod)
	if podMatchesHostAntiAffinity(incomingPodHostAntiAffinity, incomingPod, existingPodLabels) ||
		podMatchesHostAntiAffinity(existingPodHostAntiAffinity, existingPod, incomingPodLabels) {
		klog.V(4).Infof("pod %s and pod %s are host anti-affine, detected via host pod antiaffinity",
			incomingPod.Name, existingPod.Name)
		return true
	}

	klog.V(4).Infof("pod %s and pod %s are not host anti-affine", incomingPod.Name, existingPod.Name)
	return false
}

func NewPodPlacementConfiguration(pod *apiv1.Pod, zoneAffinity []string) *PodPlacementConfiguration {
	zoneSpread := GetPodZoneSpread(pod)
	podConf := PodPlacementConfiguration{
		GPUSkus:      map[string]struct{}{},
		AKSPodSubnet: "",
		ZoneAffinity: zoneAffinity,
		ZoneSpread:   zoneSpread,
	}

	gpuSkus, found := pod.GetAnnotations()[InstanceGPUSkus]
	if found {
		for _, gpuSku := range strings.Split(gpuSkus, ",") {
			normalizedGPUSKU := strings.ToUpper(strings.TrimSpace(gpuSku))
			podConf.GPUSkus[normalizedGPUSKU] = struct{}{}
		}
	}

	aksPodSubnet, found := pod.GetAnnotations()[AKSPodSubnet]
	if found {
		podConf.AKSPodSubnet = aksPodSubnet
	}

	maxGPUs, found := pod.GetAnnotations()[InstanceMaxGPUs]
	if found {
		maxGPUsInt, err := strconv.Atoi(maxGPUs)
		if err != nil || maxGPUsInt < 0 {
			klog.Warningf("Ignoring pod %s unexpected value %s for annotation %s",
				pod.Name, maxGPUs, InstanceMaxGPUs)
		} else {
			podConf.MaxGPUs = maxGPUsInt
		}
	}

	maxCost, found := pod.GetAnnotations()[InstanceMaxCost]
	if found {
		maxCostFloat, err := strconv.ParseFloat(maxCost, 64)
		if err != nil || maxCostFloat < 0 {
			klog.Warningf("Ignoring pod %s unexpected value %s for annotation %s",
				pod.Name, maxCost, InstanceMaxCost)
		} else {
			podConf.MaxCost = maxCostFloat
		}
	}

	return &podConf
}

type PodStorageConf struct {
	pvcLister v1lister.PersistentVolumeClaimLister
	pvLister  v1lister.PersistentVolumeLister
	scLister  v1storagelister.StorageClassLister
}

func NewPodStorageConf(
	pvcLister v1lister.PersistentVolumeClaimLister,
	pvLister v1lister.PersistentVolumeLister,
	scLister v1storagelister.StorageClassLister,
) PodStorageConf {
	return PodStorageConf{
		pvcLister: pvcLister,
		pvLister:  pvLister,
		scLister:  scLister,
	}
}

// Given a map of pvc names associated with the pod, return the associated list of pvcs.
func (pc *PodStorageConf) GetPodBoundPVCs(podPVCsNames map[string]struct{}) ([]*apiv1.PersistentVolumeClaim, error) {
	podPVCsList := make([]*apiv1.PersistentVolumeClaim, 0)

	fullPVCsList, err := pc.pvcLister.List(labels.Everything())
	if err != nil {
		return podPVCsList, err
	}

	for _, pvc := range fullPVCsList {
		if _, ok := podPVCsNames[pvc.Name]; ok {
			podPVCsList = append(podPVCsList, pvc)
		}
	}
	return podPVCsList, nil
}
