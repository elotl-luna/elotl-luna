// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"context"
	"fmt"
	"time"

	"github.com/elotl-luna/elotl-luna/pkg/kubernetes"
	"github.com/elotl-luna/elotl-luna/pkg/luna"

	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	k8s "k8s.io/client-go/kubernetes"
	corelisters "k8s.io/client-go/listers/core/v1"
	"k8s.io/klog/v2"
	metricsapi "k8s.io/metrics/pkg/apis/metrics"
	metricsV1beta1api "k8s.io/metrics/pkg/apis/metrics/v1beta1"
	metricsclientset "k8s.io/metrics/pkg/client/clientset/versioned"
)

type NodeUtilizationManager struct {
	metricsClient      metricsclientset.Interface
	kubeClient         *k8s.Clientset
	nodeLister         corelisters.NodeLister
	podLister          corelisters.PodLister
	lunaManagedByLabel string
	utilRedCPU         int
	utilYellowCPU      int
	utilGreenCPU       int
	utilRedMemory      int
	utilYellowMemory   int
	utilGreenMemory    int
	loopPeriod         time.Duration
	listerRegistry     kubernetes.ListerRegistry
	skipSystemPods     bool
	skipLocalStorage   bool
	minReplicaCount    uint
	pdbManager         *PodDisruptionBudgetManager
}

const (
	// Could consider making the following field configurable for node utilization manager (and for scale-down)
	HighUtilizationMaxPodEvictionTime = 30 * time.Second

	HighUtilizationTaint = "HighlyUtilizedNoNewWorkloads"
)

// Optionally manage Luna node utilization by taking action if utilization is too high.
// Requires metrics server to be running on the cluster.
func NewNodeUtilizationManager(
	options *luna.LunaOptions,
	kubeClient *k8s.Clientset,
	metricsClient *metricsclientset.Clientset,
	nodeLister corelisters.NodeLister,
	podLister corelisters.PodLister,
	pdbManager *PodDisruptionBudgetManager,
) *NodeUtilizationManager {
	if !options.ManageHighUtilization.Enabled {
		return nil
	}

	// Initialize utilization thresholds.
	utilRedCPU := int(options.ManageHighUtilization.RedCPU)
	utilYellowCPU := int(options.ManageHighUtilization.YellowCPU)
	utilGreenCPU := int(options.ManageHighUtilization.GreenCPU)
	if utilRedCPU < utilYellowCPU || utilYellowCPU <= utilGreenCPU {
		klog.Errorf("Error in CPU NodeUtilization values; red(%d)<yellow(%d) or yellow(%d)<=green(%d)",
			utilRedCPU, utilYellowCPU, utilYellowCPU, utilGreenCPU)
		return nil
	}
	utilRedMemory := int(options.ManageHighUtilization.RedMemory)
	utilYellowMemory := int(options.ManageHighUtilization.YellowMemory)
	utilGreenMemory := int(options.ManageHighUtilization.GreenMemory)
	if utilRedMemory < utilYellowMemory || utilYellowMemory <= utilGreenMemory {
		klog.Errorf("Error in Memory NodeUtilization values; red(%d)<yellow(%d) or yellow(%d)<=green(%d)",
			utilRedMemory, utilYellowMemory, utilYellowMemory, utilGreenMemory)
		return nil
	}

	// Set up arguments to check Luna-managed pod eviction candidates as per scale-down pod restrictions
	listerRegistryStopChannel := make(chan struct{})
	listerRegistry := kubernetes.NewListerRegistryWithDefaultListers(kubeClient, listerRegistryStopChannel)
	skipSystemPods := options.ScaleDownOptions.SkipNodesWithSystemPods     // if set, don't evict Luna-managed system pod
	skipLocalStorage := options.ScaleDownOptions.SkipNodesWithLocalStorage // if set, don't evict Luna-managed local storage pod
	minReplicaCount := options.ScaleDownOptions.MinReplicaCount            // don't evict Luna-managed replica pod if min count violated

	klog.Info("Initializing node utilization manager")
	return &NodeUtilizationManager{
		metricsClient:      metricsClient,
		kubeClient:         kubeClient,
		nodeLister:         nodeLister,
		podLister:          podLister,
		lunaManagedByLabel: luna.BinPackingAppName(options.AppName),
		utilRedCPU:         utilRedCPU,
		utilYellowCPU:      utilYellowCPU,
		utilGreenCPU:       utilGreenCPU,
		utilRedMemory:      utilRedMemory,
		utilYellowMemory:   utilYellowMemory,
		utilGreenMemory:    utilGreenMemory,
		loopPeriod:         options.ManageHighUtilization.LoopPeriod,
		listerRegistry:     listerRegistry,
		skipSystemPods:     skipSystemPods,
		skipLocalStorage:   skipLocalStorage,
		minReplicaCount:    minReplicaCount,
		pdbManager:         pdbManager,
	}
}

func (n *NodeUtilizationManager) getBinPackNodeUsage(
	ctx context.Context, allNodes []*v1.Node,
) (*metricsapi.NodeMetricsList, map[string]*v1.Node, error) {
	usageMetrics := &metricsapi.NodeMetricsList{}
	nodeMap := make(map[string]*v1.Node)

	// For the bin-packing nodes belonging to the current Luna instance,
	// get the versioned usage metrics and allocatable resources.
	versionedMetrics := &metricsV1beta1api.NodeMetricsList{}
	mc := n.metricsClient.MetricsV1beta1()
	nm := mc.NodeMetricses()
	for _, node := range allNodes {
		managedBy := node.Labels[luna.NodeManagedByKey]
		if managedBy != n.lunaManagedByLabel {
			continue
		}
		if kubernetes.HasToBeDeletedTaint(*node) {
			klog.Infof("Node utilization manager skipping node %s with ToBeDeletedTaint", node.Name)
			continue
		}
		if node.Spec.Unschedulable {
			klog.Infof("Node utilization manager skipping node %s that is Unschedulable", node.Name)
			continue
		}
		m, err := nm.Get(ctx, node.Name, metav1.GetOptions{})
		if err != nil {
			klog.Infof(
				"Node utilization manager: currently no usage metrics for node %s created at %v (err %s); skipping",
				node.Name, node.CreationTimestamp.Time, err)
			continue
		}
		versionedMetrics.Items = append(versionedMetrics.Items, *m)
		nodeMap[node.Name] = node
	}
	if len(versionedMetrics.Items) == 0 {
		return usageMetrics, nodeMap, nil
	}

	// Convert the versioned metrics to NodeMetricsList
	err := metricsV1beta1api.Convert_v1beta1_NodeMetricsList_To_metrics_NodeMetricsList(versionedMetrics,
		usageMetrics, nil)
	if err != nil {
		return usageMetrics, nodeMap,
			fmt.Errorf("node utilization manager cannot convert the versioned node metrics: %s", err)
	}
	return usageMetrics, nodeMap, nil
}

func getUsedPercent(nodeMetrics metricsapi.NodeMetrics, nodeMap map[string]*v1.Node) (int, int) {
	nodeName := nodeMetrics.Name
	nodeMapVal, ok := nodeMap[nodeName]
	if !ok || nodeMapVal == nil {
		return 0, 0
	}
	allocatableResources := nodeMapVal.Status.Allocatable

	usedCPU := nodeMetrics.Usage[v1.ResourceCPU]
	allocatableCPU := allocatableResources[v1.ResourceCPU]
	usedPercentCPU := int(float64(usedCPU.MilliValue()) / float64(allocatableCPU.MilliValue()) * 100)
	klog.V(3).Infof("Node utilization manager node %s CPU: used %vm, allocatable %vm, used percent %d",
		nodeName, usedCPU.MilliValue(), allocatableCPU.MilliValue(), usedPercentCPU)

	usedMemory := nodeMetrics.Usage[v1.ResourceMemory]
	allocatableMemory := allocatableResources[v1.ResourceMemory]
	usedPercentMemory := int(float64(usedMemory.MilliValue()) / float64(allocatableMemory.MilliValue()) * 100)
	klog.V(3).Infof("Node utilization manager node %s Memory: used %v, allocatable %v, used percent %d",
		nodeName, usedMemory.Value(), allocatableMemory.Value(), usedPercentMemory)

	return usedPercentCPU, usedPercentMemory
}

func (n *NodeUtilizationManager) getPodsMetrics(
	ctx context.Context, pods []v1.Pod,
) (*metricsapi.PodMetricsList, map[string]v1.Pod, error) {
	usageMetrics := &metricsapi.PodMetricsList{}
	podMap := make(map[string]v1.Pod)

	versionedMetrics := &metricsV1beta1api.PodMetricsList{}
	mc := n.metricsClient.MetricsV1beta1()
	for _, pod := range pods {
		m, err := mc.PodMetricses(pod.Namespace).Get(ctx, pod.Name, metav1.GetOptions{})
		if err != nil {
			klog.Infof(
				"Node utilization manager: currently no usage metrics for pod %s created at %v (err %s); skipping",
				pod.Name, pod.CreationTimestamp.Time, err)
			continue
		}
		versionedMetrics.Items = append(versionedMetrics.Items, *m)
		podMap[pod.Name] = pod
	}
	if len(versionedMetrics.Items) == 0 {
		return usageMetrics, podMap, nil
	}

	// Convert the versioned metrics to PodMetricsList
	err := metricsV1beta1api.Convert_v1beta1_PodMetricsList_To_metrics_PodMetricsList(versionedMetrics, usageMetrics, nil)
	if err != nil {
		return usageMetrics, podMap,
			fmt.Errorf("node utilization manager cannot convert the pod versioned metrics: %s", err)
	}
	return usageMetrics, podMap, nil
}

func getPodUsage(m metricsapi.PodMetrics) v1.ResourceList {
	podUsage := make(v1.ResourceList)
	UtilizationResources := []v1.ResourceName{v1.ResourceCPU, v1.ResourceMemory}
	for _, res := range UtilizationResources {
		podUsage[res], _ = resource.ParseQuantity("0")
	}

	for _, c := range m.Containers {
		for _, res := range UtilizationResources {
			quantity := podUsage[res]
			quantity.Add(c.Usage[res])
			podUsage[res] = quantity
		}
	}
	return podUsage
}

func getHighestUsagePod(podsMetrics *metricsapi.PodMetricsList, criticalResource v1.ResourceName) string {
	maxUsagePod := podsMetrics.Items[0]
	maxUsage := getPodUsage(maxUsagePod)
	for _, podMetrics := range podsMetrics.Items[1:] {
		podUsage := getPodUsage(podMetrics)
		podResUsage := podUsage[criticalResource]
		if podResUsage.Cmp(maxUsage[criticalResource]) == 1 {
			maxUsagePod = podMetrics
			maxUsage = podUsage
		}
	}
	return maxUsagePod.Name
}

func (n *NodeUtilizationManager) manageNodeRed(
	ctx context.Context, nodeName string, usedPercentCPU, usedPercentMemory int,
) {
	pods, err := n.kubeClient.CoreV1().Pods("").List(
		ctx, metav1.ListOptions{FieldSelector: "spec.nodeName=" + nodeName})
	if err != nil {
		klog.Warningf("Node utilization manager could not list pods on high utilization node %s: %s", nodeName, err)
		return
	}

	if err := n.pdbManager.Refresh(); err != nil {
		klog.Warningf("Node utilization manager could not list pdbs for handling high utilization node %s: %s", nodeName, err)
		return
	}
	currentTime := time.Now()

	evictionCandidates := make([]v1.Pod, 0)
	lunaManagedPodCount := 0
	for _, pod := range pods.Items {
		managedBy := pod.Labels[luna.PodManagedByKey]
		if managedBy != n.lunaManagedByLabel {
			continue
		}
		if !pod.DeletionTimestamp.IsZero() {
			klog.Infof("Node utilization manager node %s pod %s eviction in progress",
				nodeName, pod.Name)
			return // Let eviction complete and see impact on node utilization.
		}
		lunaManagedPodCount += 1

		// Apply the same rules for high-utilization pod eviction that are applied wrt pod blocking scale down
		podList := []*v1.Pod{&pod}
		_, _, blockingPod, _ := kubernetes.GetPodsForDeletionOnNodeDrain(
			podList,
			n.pdbManager.CanBeEvicted,
			n.pdbManager.HasPdbAssigned,
			n.skipSystemPods,
			n.skipLocalStorage,
			true,
			n.listerRegistry,
			int32(n.minReplicaCount),
			currentTime,
		)
		if blockingPod == nil {
			evictionCandidates = append(evictionCandidates, pod)
		} else {
			klog.Infof("Node utilization manager node %s pod %s not considered for eviction %v",
				nodeName, pod.Name, blockingPod.GetReason())
		}
	}
	if lunaManagedPodCount > 1 && len(evictionCandidates) > 0 { // Eviction only beneficial if >1 Luna-managed pod.

		// Evict Luna-managed pod with highest utilization
		podsMetrics, podMap, err := n.getPodsMetrics(ctx, evictionCandidates)
		if err != nil {
			klog.Warningf("Node utilization manager cannot get pods usage on high utilization node %s: %s",
				nodeName, err)
			return
		}
		if len(podsMetrics.Items) > 0 {
			criticalResource := v1.ResourceCPU
			if usedPercentMemory > usedPercentCPU {
				criticalResource = v1.ResourceMemory
			}
			podToEvict := podMap[getHighestUsagePod(podsMetrics, criticalResource)]
			klog.Infof("Evicting Luna-managed pod %s from highly utilized node %s", podToEvict.Name,
				nodeName)
			retryUntil := time.Now().Add(HighUtilizationMaxPodEvictionTime)
			kubernetes.EvictPod(
				ctx,
				podToEvict,
				false,
				n.kubeClient,
				retryUntil,
				kubernetes.EvictionRetryTime,
			)
		}
	} else {
		klog.V(3).Infof("Skipping red node %s: lunaManagedPodCount=%v, len(evictionCandidates)=%v",
			nodeName, lunaManagedPodCount, len(evictionCandidates))
	}
}

func (n *NodeUtilizationManager) manageNodeHighUtilization(
	ctx context.Context, usedPercentCPU, usedPercentMemory int, nodeMetrics metricsapi.NodeMetrics, nodeMap map[string]*v1.Node,
) {
	nodeName := nodeMetrics.Name
	nodeMapVal, ok := nodeMap[nodeName]
	if !ok || nodeMapVal == nil {
		klog.Warningf("Node utilization manager could not get nodeMap entry for %s", nodeName)
		return
	}

	if (usedPercentCPU >= n.utilYellowCPU) || (usedPercentMemory >= n.utilYellowMemory) {
		klog.Infof(
			"Node %s CPU utilization %d or Memory utilization %d >= CPU threshold %d or Memory threshold %d for node taint",
			nodeName, usedPercentCPU, usedPercentMemory, n.utilYellowCPU, n.utilYellowMemory)
		if !kubernetes.HasTaint(*nodeMapVal, HighUtilizationTaint) {
			err := kubernetes.AddTaint(
				ctx,
				*nodeMapVal,
				n.kubeClient,
				HighUtilizationTaint,
				v1.TaintEffectNoSchedule,
				false,
			)
			if err != nil {
				klog.Warningf("Node utilization manager could not add taint for high utilization node %s: %s",
					nodeName, err)
				return
			}
		}

		if (usedPercentCPU >= n.utilRedCPU) || (usedPercentMemory >= n.utilRedMemory) {
			klog.Infof(
				"Node %s CPU utilization %d or Memory utilization %d >= CPU threshold %d or Memory threshold %d to evict",
				nodeName, usedPercentCPU, usedPercentMemory, n.utilRedCPU, n.utilRedMemory)
			n.manageNodeRed(ctx, nodeName, usedPercentCPU, usedPercentMemory)
		}
	} else if (usedPercentCPU < n.utilGreenCPU) && (usedPercentMemory < n.utilGreenMemory) &&
		kubernetes.HasTaint(*nodeMapVal, HighUtilizationTaint) {
		klog.Infof(
			"Node %s CPU utilization %d and Memory utilization %d < CPU threshold %d and Memory threshold %d to remove taint",
			nodeName, usedPercentCPU, usedPercentMemory, n.utilGreenCPU, n.utilGreenMemory)
		_, err := kubernetes.CleanTaint(ctx, *nodeMapVal, n.kubeClient, HighUtilizationTaint, false)
		if err != nil {
			klog.Warningf("Node utilization manager could not remove taint for high utilization node %s: %s",
				nodeName, err)
			return
		}
	}
}

func (n *NodeUtilizationManager) RunOnce(ctx context.Context) error {

	// Get usage metrics and allocatable resources for bin-packing nodes managed by current Luna instance.
	allNodes, err := n.nodeLister.List(labels.Everything())
	if err != nil {
		return fmt.Errorf("node utilization manager cannot list nodes: %s", err)
	}
	usageMetrics, nodeMap, err := n.getBinPackNodeUsage(ctx, allNodes)
	if err != nil {
		return err
	}
	if len(usageMetrics.Items) == 0 {
		klog.V(3).Info("Node utilization manager found no bin-packing node usage metrics")
		return nil
	}

	// Get each node's used percent CPU and memory, compare to configured thresholds, and take associated action.
	for _, nodeMetrics := range usageMetrics.Items {
		usedPercentCPU, usedPercentMemory := getUsedPercent(nodeMetrics, nodeMap)
		n.manageNodeHighUtilization(ctx, usedPercentCPU, usedPercentMemory, nodeMetrics, nodeMap)
	}
	return nil
}

func RunNodeUtilizationManager(ctx context.Context, num *NodeUtilizationManager) {
	go func() {
		klog.V(1).Info("Running node utilization manager")
		for {
			select {
			case <-time.After(num.loopPeriod):
				err := num.RunOnce(ctx)
				if err != nil {
					klog.Error(err)
				}
			case <-ctx.Done():
				return
			}
		}
	}()
}
