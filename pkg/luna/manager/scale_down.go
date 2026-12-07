// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/elotl-luna/elotl-luna/pkg/luna"
	"github.com/elotl-luna/elotl-luna/pkg/luna/logger"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider/aws"
	"github.com/elotl-luna/elotl-luna/pkg/clusterstate"
	"github.com/elotl-luna/elotl-luna/pkg/configuration"
	"github.com/elotl-luna/elotl-luna/pkg/kubernetes"

	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	"k8s.io/apimachinery/pkg/labels"
	kube_client "k8s.io/client-go/kubernetes"
)

const (
	// MaxCloudProviderNodeDeletionTime is the maximum time needed by cloud provider to delete a node.
	MaxCloudProviderNodeDeletionTime = 5 * time.Minute
)

type TerminationCause string

const (
	CloudExternalDeletion       TerminationCause = "cloud external deletion"
	KubernetesGracefulDeletion  TerminationCause = "kubernetes graceful deletion"
	KubernetesImmediateDeletion TerminationCause = "kubernetes immediate deletion"
	SpotTerminationEvent        TerminationCause = "spot termination event"
	TTLGracefulExpired          TerminationCause = "ttl expired graceful"
	TTLImmediateExpired         TerminationCause = "ttl expired"
	LowUtilization              TerminationCause = "low utilization"
)

type DeletionFailureReason int

const (
	NoReason DeletionFailureReason = iota
	TaintAddFailure
	NodeDrainError
	NodeDrainIncomplete
	NodeDrainBlocked
	NodeTerminationFailure
)

// errDrainBlockedGiveUp marks a drain that was deliberately given up after the
// per-node block-retry limit was reached, so it can be reported distinctly from
// a genuine eviction/drain error.
var errDrainBlockedGiveUp = errors.New("drain blocked and given up")

type NodeDeletionResult struct {
	NodeName      string
	FailureReason DeletionFailureReason
}

func (result NodeDeletionResult) WasDeletionSuccessful() bool {
	return result.FailureReason == NoReason
}

type ScaleDownResult struct {
	NodeDeletionResults []*NodeDeletionResult
}

type ScaleDown struct {
	luna.ScaleDownOptions
	kubernetes.ListerRegistry
	cloudprovider.CloudProvider

	kubeClient          kube_client.Interface
	k8s                 kubernetes.NodeDeletionOperator
	podsEvictedCounter  *prometheus.CounterVec
	nodesDrainedCounter *prometheus.CounterVec
	nodesRemovedCounter *prometheus.CounterVec
	scaleActions        *prometheus.CounterVec
	scaleErrors         *prometheus.CounterVec
	appName             string
	pdbManager          *PodDisruptionBudgetManager
	drainBlockRetry     *sync.Map
}

const defaultMaxDrainBlockRetries = 5

func NewScaleDown(
	scaleDownOptions luna.ScaleDownOptions,
	listerRegistry kubernetes.ListerRegistry,
	provider cloudprovider.CloudProvider,
	kubeClient kube_client.Interface,
	podsEvictedCounter *prometheus.CounterVec,
	nodesDrainedCounter *prometheus.CounterVec,
	nodesRemovedCounter *prometheus.CounterVec,
	scaleActions *prometheus.CounterVec,
	scaleErrors *prometheus.CounterVec,
	appName string,
	pdbManager *PodDisruptionBudgetManager,
) *ScaleDown {
	return &ScaleDown{
		ScaleDownOptions:    scaleDownOptions,
		ListerRegistry:      listerRegistry,
		CloudProvider:       provider,
		kubeClient:          kubeClient,
		k8s:                 &kubernetes.NodeDeletionOperatorKubernetes{},
		podsEvictedCounter:  podsEvictedCounter,
		nodesDrainedCounter: nodesDrainedCounter,
		nodesRemovedCounter: nodesRemovedCounter,
		scaleActions:        scaleActions,
		scaleErrors:         scaleErrors,
		appName:             appName,
		pdbManager:          pdbManager,
		drainBlockRetry:     &sync.Map{},
	}
}

// This method is called with a node that was already vetted as being managed by the running Luna instance and mode, so
// if any of its pods have their node selector set to the luna.NodeSelectorKey, the node is running a Luna-managed pod.
// Note: a previous version of this method required the pod's luna.NodeSelectorKey value match the node label value for
// that luna.NodeSelectorKey, but if the node belongs to a inactive nodepool, it no longer has a luna.NodeSelectorKey label.
func isNodeRunningLunaManagedPod(nodeName string, nodeUsage *clusterstate.NodeUsage) bool {
	for _, pod := range nodeUsage.Pods {
		if _, found := pod.Spec.NodeSelector[luna.NodeSelectorKey]; found {
			return true
		}
	}

	return false
}

func (sd *ScaleDown) isRemoveCandidate(
	nodeName string,
	nodeUsage *clusterstate.NodeUsage,
	logger *logger.LoggerWithPrefix,
) bool {
	if isBinPackCandidate(nodeUsage.Node) {
		return sd.isRemoveCandidateForBinPacking(nodeName, nodeUsage, logger)
	}
	return sd.isRemoveCandidateForBinSelection(nodeName, nodeUsage, logger)
}

func (sd *ScaleDown) isRemoveCandidateForBinSelection(
	nodeName string,
	nodeUsage *clusterstate.NodeUsage,
	logger *logger.LoggerWithPrefix,
) bool {
	// a binselection node is considered as a remove candidate when no designated pod is running on it
	if isNodeRunningLunaManagedPod(nodeName, nodeUsage) {
		logger.Infof("Bin-select node %s is not eligible for scale down: has designated pod running", nodeName)
		return false
	}

	return true
}

func (sd *ScaleDown) isRemoveCandidateForBinPacking(
	nodeName string,
	nodeUsage *clusterstate.NodeUsage,
	logger *logger.LoggerWithPrefix,
) bool {
	// a binpacking node is considered as a remove candidate when its utilization is below threshold
	// or when no designated pod is running on it
	nodeUtil := nodeUsage.Utilization(false)
	switch {
	case nodeUtil.Utilization < sd.BinPackNodeUtilizationThreshold:
		logger.V(3).Infof("Bin-pack node %s is underutilized: %.02f of %s", nodeName, nodeUtil.Utilization, nodeUtil.ResourceName)
		return true
	case !isNodeRunningLunaManagedPod(nodeName, nodeUsage):
		logger.V(3).Infof("Bin-pack node %s is not running any designated pods", nodeName)
		return true
	default:
		logger.V(4).Infof("Bin-pack node %s is running designated pod(s) and is not underutilized: %.02f of %s",
			nodeName, nodeUtil.Utilization, nodeUtil.ResourceName)
		return false
	}
}

func (sd *ScaleDown) nodeManagedBy(node *corev1.Node) bool {
	var managedBy = node.Labels[luna.NodeManagedByKey]
	return managedBy == sd.appName
}

func (sd *ScaleDown) nodeTTLExpired(
	nodeName string,
	node *corev1.Node,
	logger *logger.LoggerWithPrefix,
) bool {
	expired := false
	if sd.NodeTTL > 0 {
		deadline := time.Now().Add(-sd.NodeTTL)
		expired = node.CreationTimestamp.Time.Before(deadline)
		if expired {
			logger.V(3).Infof("Node %s TTL expired at %v", nodeName, deadline)
		}
	}
	return expired
}

func nodeContainsDoNotEvictPod(
	targetHostPods []*corev1.Pod,
	nodeName string,
	logger *logger.LoggerWithPrefix,
) bool {
	for _, pod := range targetHostPods {
		if !kubernetes.SafeToEvict(pod) {
			logger.V(2).Infof("node %s contains do-not-evict pod %s", nodeName, pod.Name)
			return true
		}
	}
	return false
}

func hasLunaFinalizer(node *corev1.Node) bool {
	return slices.Contains(node.Finalizers, luna.NodeFinalizerKey)
}

// When node w/finalizer has pending delete operation, its DeletionTimestamp gets populated.
// https://kubernetes.io/docs/concepts/overview/working-with-objects/finalizers/
func (sd *ScaleDown) pendingManagedNodeDelete(node *corev1.Node) bool {
	return sd.ManagedNodeDelete &&
		!node.DeletionTimestamp.IsZero() &&
		hasLunaFinalizer(node)
}

func isBinPackCandidate(node *corev1.Node) bool {
	return strings.HasSuffix(node.Labels[luna.NodeManagedByKey], luna.AppSuffixBinPacking)
}

// Check if specified node is removable and if so return the TerminationCause
// for the node.
// If node can be a target for pod removal from underutilization, it also adds
// its name to nodeDestinationCandidates.
func (sd *ScaleDown) checkIfNodeRemovable(
	ctx context.Context,
	nodeName string,
	nodeUsage *clusterstate.NodeUsage,
	nodeDestinationCandidates []string,
	removalCandidatesNodes []*corev1.Node,
	logger *logger.LoggerWithPrefix,
) (TerminationCause, []string) {
	var (
		terminationCause      TerminationCause
		node                  = nodeUsage.Node
		isRemoveCandidate     = false
		isBinPackingCandidate = false
	)

	switch {
	case sd.pendingManagedNodeDelete(node):
		if sd.IsCloudInstanceTerminated(ctx, node) {
			terminationCause = CloudExternalDeletion
		} else {
			if nodeContainsDoNotEvictPod(nodeUsage.Pods, nodeName, logger) {
				terminationCause = KubernetesGracefulDeletion
			} else {
				terminationCause = KubernetesImmediateDeletion
			}
		}
	case node.GetLabels()[aws.SpotEventKey] == aws.SpotEventKeyValue:
		terminationCause = SpotTerminationEvent
	case sd.nodeTTLExpired(nodeName, node, logger):
		if nodeContainsDoNotEvictPod(nodeUsage.Pods, nodeName, logger) {
			terminationCause = TTLGracefulExpired
		} else {
			terminationCause = TTLImmediateExpired
		}
	case isBinPackCandidate(node):
		if nodeContainsDoNotEvictPod(nodeUsage.Pods, nodeName, logger) {
			logger.V(2).Infof("Node %s with do-not-evict pod is not a scale-down candidate", nodeName)
		} else {
			isRemoveCandidate = sd.isRemoveCandidateForBinPacking(nodeName, nodeUsage, logger)
		}
		isBinPackingCandidate = true
	default:
		isRemoveCandidate = sd.isRemoveCandidateForBinSelection(nodeName, nodeUsage, logger)
	}

	// Includes check if remove candidate is unneeded at cloud provider
	if isRemoveCandidate && !sd.IsNodeNeededForZoneSpread(ctx, node,
		removalCandidatesNodes, sd.MinNodeCountPerZone) {
		terminationCause = LowUtilization
	} else if isBinPackingCandidate {
		nodeDestinationCandidates = append(nodeDestinationCandidates, nodeName)
	}

	return terminationCause, nodeDestinationCandidates
}

func canBeRemoved(node *corev1.Node, logger *logger.LoggerWithPrefix) bool {
	if node.GetLabels()[luna.NodeDoNotRemoveKey] == "true" ||
		node.GetAnnotations()[luna.NodeDoNotRemoveKey] == "true" {
		logger.V(2).Infof(
			"Skip scale down for node %s with %s=true label/annotation.",
			node.Name,
			luna.NodeDoNotRemoveKey,
		)
		return false
	}
	return true
}

// Loop through nodes belonging to the current Luna instance: add finalizer
// if appropriate and mark any removable nodes in `nodeTerminationReason`.
// Return `nodeDestinationCandidates` to support evaluation of terminating
// underutilized nodes.
func (sd *ScaleDown) findRemovableNodes(
	ctx context.Context,
	nodeUsageMap map[string]*clusterstate.NodeUsage,
	nodeTerminationReason map[string]TerminationCause,
	logger *logger.LoggerWithPrefix,
) []string {
	nodeDestinationCandidates := []string{}
	// in check if node needed for zone spread, zones of these nodes slated for removal won't count
	removalCandidatesNodes := []*corev1.Node{}

	// Consider nodes in repeatable order to avoid churn wrt zone spread preserving min one node in each zone
	nodeKeys := make([]string, 0, len(nodeUsageMap))
	for k := range nodeUsageMap {
		nodeKeys = append(nodeKeys, k)
	}
	sort.Strings(nodeKeys)
	for _, nodeName := range nodeKeys {
		nodeUsage := nodeUsageMap[nodeName]
		if nodeUsage == nil {
			logger.Warningf("nodeName %s not found in nodeUsageMap; skipping in findRemovableNodes", nodeName)
			continue
		}

		// only consider nodes managed by node manager
		if sd.nodeManagedBy(nodeUsage.Node) {
			// If ManagedNodeDelete, add node finalizer if not already present and node not already deleting
			if sd.ManagedNodeDelete &&
				!hasLunaFinalizer(nodeUsage.Node) &&
				!sd.k8s.HasToBeDeletedTaint(*nodeUsage.Node) &&
				!nodeUsage.Node.Spec.Unschedulable {
				logger.V(3).Infof("Adding luna finalizer to node %s", nodeName)
				_, err := kubernetes.AddFinalizerToNode(
					ctx,
					sd.kubeClient,
					nodeUsage.Node,
					luna.NodeFinalizerKey,
				)
				if err != nil {
					logger.Warningf(
						"Could not add luna finalizer to node %s: error %s; retried in future pass",
						nodeName, err.Error())
				}
			}

			var terminationCause TerminationCause
			terminationCause, nodeDestinationCandidates = sd.checkIfNodeRemovable(
				ctx,
				nodeName,
				nodeUsage,
				nodeDestinationCandidates,
				removalCandidatesNodes,
				logger,
			)
			if terminationCause != "" && canBeRemoved(nodeUsage.Node, logger) {
				removalCandidatesNodes = append(removalCandidatesNodes, nodeUsage.Node)
				nodeTerminationReason[nodeName] = terminationCause
			}
		} else {
			logger.V(4).Infof("Skipping node %s", nodeName)
		}
	}

	return nodeDestinationCandidates
}

func (sd *ScaleDown) canPodsRunOnDestinationCandidates(
	pods []*corev1.Pod,
	nodeDestinationCandidates []string,
	removeCandidate string,
	nodeUsageMap map[string]*clusterstate.NodeUsage,
	logger *logger.LoggerWithPrefix,
) bool {
	// try to find nodes for evicted pods
	unschedulablePods := []string{}
	for _, pod := range pods {
		if !sd.canFitPodInCluster(nodeDestinationCandidates, pod, removeCandidate, nodeUsageMap, logger) {
			unschedulablePods = append(unschedulablePods, pod.Name)
		}
	}

	if len(unschedulablePods) > 0 {
		logger.Infof(
			"Node %s cannot be removed because these pods cannot be scheduled on another of %v node choices(%s): %s",
			removeCandidate, len(nodeDestinationCandidates),
			strings.Join(nodeDestinationCandidates, ", "),
			strings.Join(unschedulablePods, ", "),
		)
		return false
	}
	logger.V(4).Infof(
		"Node %s can be removed because its %d pods can be scheduled on another of %v node choices(%s)",
		removeCandidate, len(pods), len(nodeDestinationCandidates), strings.Join(nodeDestinationCandidates, ", "),
	)
	return true
}

// cloneNodeUsageMap returns a deep copy of the nodeUsageMap. The fit
// simulation (canFitPodInCluster) destructively mutates NodeUsage objects via
// AddPod/DelPod while evaluating whether nodes can be evacuated. Operating on a
// clone keeps those mutations from corrupting the live nodeUsageMap that is
// shared with the caller and later scale-down stages.
func cloneNodeUsageMap(nodeUsageMap map[string]*clusterstate.NodeUsage) map[string]*clusterstate.NodeUsage {
	cloned := make(map[string]*clusterstate.NodeUsage, len(nodeUsageMap))
	for name, usage := range nodeUsageMap {
		cloned[name] = usage.Clone()
	}
	return cloned
}

func getNodesWithTerminationCause(
	nodeTerminated map[string]TerminationCause,
	causes []TerminationCause,
) []string {
	var result []string

	for nodeName, cause := range nodeTerminated {
		if slices.Contains(causes, cause) {
			result = append(result, nodeName)
		}
	}

	return result
}

func getTerminatedNodes(nodeTerminated map[string]TerminationCause) []string {
	return getNodesWithTerminationCause(
		nodeTerminated, []TerminationCause{CloudExternalDeletion},
	)
}

func getImmediateDeletionNodes(
	nodeTerminated map[string]TerminationCause,
) []string {
	return getNodesWithTerminationCause(
		nodeTerminated, []TerminationCause{
			KubernetesImmediateDeletion,
			SpotTerminationEvent,
			TTLImmediateExpired,
		},
	)
}

func getGracefulDeletionNodes(
	nodeTerminated map[string]TerminationCause,
) []string {
	return getNodesWithTerminationCause(
		nodeTerminated,
		[]TerminationCause{KubernetesGracefulDeletion, TTLGracefulExpired},
	)
}

func getUnderutilizedNodes(
	nodeTerminated map[string]TerminationCause,
) []string {
	return getNodesWithTerminationCause(
		nodeTerminated, []TerminationCause{LowUtilization},
	)
}

func (sd *ScaleDown) podsForDeletionOnNodeDrain(
	pods []*corev1.Pod,
	now time.Time,
) (
	[]*corev1.Pod,
	[]*corev1.Pod,
	*kubernetes.BlockingPod,
	error,
) {

	return sd.k8s.GetPodsForDeletionOnNodeDrain(
		pods,
		sd.pdbManager.CanBeEvicted,
		sd.pdbManager.HasPdbAssigned,
		sd.SkipNodesWithSystemPods,
		sd.SkipNodesWithLocalStorage,
		true,
		sd.ListerRegistry,
		int32(sd.MinReplicaCount),
		now,
	)
}

// Return any unneeded nodes, categorized as follows:
// underutilizedNodes: underuilized nodes to delete if stay idle for specified period & aren't needed for min bin pack count.
// nodesRemoveInstanceTerminated: nodes externally deleted from cloud; pod eviction and consideration of do-not-evict pods unneeded.
// nodesRemoveNowEvict: nodes w/external delete requests or whose ttl expired that don't contain do-not-evict pods [+AWS spot-terminating].
// nodesRemoveGraceful: nodes w/external delete requests or whose ttl expired that do contain do-not-evict pods.
//
//nolint:cyclop
func (sd *ScaleDown) FindUnneededNodes(
	ctx context.Context,
	packingMode luna.PackingMode,
	currentTime time.Time,
	nodeUsageMap map[string]*clusterstate.NodeUsage,
	idleNodes []string,
) (
	nodeTerminationReason map[string]TerminationCause,
	err error,
) {
	var logger = logger.NewLoggerForPackingMode(packingMode)
	logger.V(3).Info("Updating unneeded nodes")

	if err := sd.pdbManager.Refresh(); err != nil {
		return nil, err
	}

	// The rest of this method simulates evacuating pods (canFitPodInCluster
	// calls AddPod/DelPod) to decide which nodes are removable. Run the whole
	// decision on a deep clone so the caller's live nodeUsageMap is not
	// corrupted by evaluations for nodes that are ultimately not removed.
	nodeUsageMap = cloneNodeUsageMap(nodeUsageMap)

	nodeTerminationReason = make(map[string]TerminationCause)
	nodeDestinationCandidates := sd.findRemovableNodes(ctx, nodeUsageMap, nodeTerminationReason, logger)
	var underutilizedCandidates = getUnderutilizedNodes(nodeTerminationReason)

	// The rest of this method analyzes whether the underutilized candidates are needed or can be scaled down.

	// Sort underutilizedCandidates by utilization
	sort.SliceStable(underutilizedCandidates, func(i, j int) bool {
		return nodeUsageMap[underutilizedCandidates[i]].Utilization(false).Utilization <
			nodeUsageMap[underutilizedCandidates[j]].Utilization(false).Utilization
	})

	// Filter any underutilized candidates with blocking pods and add them to the nodeDestinationCandidates list.
	// Find underutilized candidates w/eviction in progress or delete scheduled for preferential pod eviction simulation.
	filteredUnderutilizedCandidates := []string{}
	scheduledUnderutilizedNodes := []string{}
	for _, removeCandidate := range underutilizedCandidates {
		nodeUsage := nodeUsageMap[removeCandidate]
		if nodeUsage == nil {
			logger.Warningf("removeCandidate %s not found in nodeUsageMap; skipping in FindUnneededNodes", removeCandidate)
			continue
		}

		_, _, blockingPod, _ := sd.podsForDeletionOnNodeDrain(
			nodeUsage.Pods, currentTime,
		)

		switch {
		case blockingPod != nil:
			logger.Infof("Node %s cannot be removed because pod %s on node is blocking removal due to %s",
				removeCandidate, blockingPod.Pod.Name, blockingPod.GetReason())
			nodeDestinationCandidates = append(nodeDestinationCandidates, removeCandidate)
			delete(nodeTerminationReason, removeCandidate)
		case nodeUsage.Node.Spec.Unschedulable:
			logger.V(4).Infof("Found underutilized node %s with eviction in progress", removeCandidate)
			scheduledUnderutilizedNodes = append(scheduledUnderutilizedNodes, removeCandidate)
		case slices.Contains(idleNodes, removeCandidate):
			logger.V(4).Infof("Found underutilized node %s already scheduled for deletion", removeCandidate)
			scheduledUnderutilizedNodes = append(scheduledUnderutilizedNodes, removeCandidate)
		default:
			logger.V(4).Infof("Found underutilized node %s candidate", removeCandidate)
			filteredUnderutilizedCandidates = append(filteredUnderutilizedCandidates, removeCandidate)
		}
	}

	// Capture the impact on nodeUsage of evacuating any underutilized candidates w/eviction already in progress or scheduled.
	underutilizedNodesUpdated := false
	for _, removeCandidate := range scheduledUnderutilizedNodes {
		nodeUsage := nodeUsageMap[removeCandidate]
		if nodeUsage == nil {
			logger.Warningf("removeCandidate %s not found in nodeUsageMap; skipping in FindUnneededNodes", removeCandidate)
			continue
		}
		pods, _, blockingPod, _ := sd.podsForDeletionOnNodeDrain(
			nodeUsage.Pods,
			currentTime,
		)
		if blockingPod != nil {
			// A node scheduled for deletion became blocked; do not treat its
			// (possibly empty or partial) list as evictable work.
			logger.V(4).Infof(
				"Node %s scheduled for deletion is now blocked by pod %s (%s); skipping evacuation",
				removeCandidate,
				blockingPod.Pod.Name,
				blockingPod.GetReason(),
			)
			continue
		}
		logger.V(4).Infof("Found %d pods on underutilized node %s scheduled for deletion", len(pods), removeCandidate)
		if !sd.canPodsRunOnDestinationCandidates(pods, nodeDestinationCandidates, removeCandidate, nodeUsageMap, logger) {
			// Eviction from scheduled underutilized node does not fit on non-underutilized nodes; Check if remaining
			// pods (after any removed by canPodsRunOnDestinationCandidates) can fit on any candidate underutilized nodes.
			if len(filteredUnderutilizedCandidates) > 0 {
				remPods, _, remBlocking, _ := sd.podsForDeletionOnNodeDrain(
					nodeUsage.Pods, currentTime,
				)
				if remBlocking != nil {
					// The node is blocked this pass; no remaining
					// pods can be treated as evictable work.
					logger.V(4).Infof(
						"Node %s re-check blocked by pod %s (%s); skipping remaining-pod evacuation",
						removeCandidate,
						remBlocking.Pod.Name,
						remBlocking.GetReason(),
					)
					continue
				}
				logger.V(4).Infof("Found %d pods still on underutilized node %s scheduled for deletion",
					len(remPods), removeCandidate)
				if !sd.canPodsRunOnDestinationCandidates(
					remPods, filteredUnderutilizedCandidates, removeCandidate, nodeUsageMap, logger) {
					logger.V(4).Infof("node %s scheduled for deletion now contains pods that cannot be scheduled on another node",
						removeCandidate)
					nodeDestinationCandidates = append(nodeDestinationCandidates, removeCandidate)
					delete(nodeTerminationReason, removeCandidate)
				} else {
					logger.V(4).Infof("Pods on underutilized node %s that is scheduled for deletion fit on other nodes",
						removeCandidate)
				}
				underutilizedNodesUpdated = true
			} else {
				logger.V(4).Infof("node %s scheduled for deletion now contains pods that cannot be scheduled on another node",
					removeCandidate)
				nodeDestinationCandidates = append(nodeDestinationCandidates, removeCandidate)
				delete(nodeTerminationReason, removeCandidate)
			}
		} else {
			logger.V(4).Infof("Pods on underutilized node %s w/scheduled for deletion fit on non-underutilized nodes",
				removeCandidate)
		}
	}

	// Update the underutilized node information to reflect the impact of any underutilized nodes scheduled for deletion.
	if underutilizedNodesUpdated {
		// Re-sort filteredUnderutilizedCandidates by utilization, since some were targets of pod eviction simulation
		sort.SliceStable(filteredUnderutilizedCandidates, func(i, j int) bool {
			return nodeUsageMap[filteredUnderutilizedCandidates[i]].Utilization(false).Utilization <
				nodeUsageMap[filteredUnderutilizedCandidates[j]].Utilization(false).Utilization
		})
		// Re-Checking if node is still remove candidate, since it may have been the target of pod eviction simulation
		for _, removeCandidate := range filteredUnderutilizedCandidates {
			nodeUsage := nodeUsageMap[removeCandidate]
			if nodeUsage == nil {
				logger.Warningf("removeCandidate %s not found in nodeUsageMap; skipping in FindUnneededNodes",
					removeCandidate)
				continue
			}
			if !sd.isRemoveCandidate(removeCandidate, nodeUsage, logger) {
				logger.V(4).Infof("removeCandidate %s is no longer underutilized", removeCandidate)
				nodeDestinationCandidates = append(nodeDestinationCandidates, removeCandidate)
				delete(nodeTerminationReason, removeCandidate)
			}
		}
	}

	// Identify basic underutilized scale-down node selections: any underutilized nodes that are either empty OR
	// whose pods can be evicted to nodeDestinationCandidates.
	remainingUnderutilizedCandidates := []string{}
	for _, removeCandidate := range filteredUnderutilizedCandidates {
		nodeUsage := nodeUsageMap[removeCandidate]
		if nodeUsage == nil {
			logger.Warningf("removeCandidate %s not found in nodeUsageMap; skipping in FindUnneededNodes", removeCandidate)
			continue
		}
		if underutilizedNodesUpdated {
			// Skip remove candidate if it is not still in the termination map
			if _, ok := nodeTerminationReason[removeCandidate]; !ok {
				continue
			}
		}
		pods, _, blockingPod, _ := sd.podsForDeletionOnNodeDrain(
			nodeUsage.Pods, currentTime,
		)
		if blockingPod != nil {
			// Node became blocked; do not select it for scale-down
			// based on an empty/partial eviction list.
			logger.V(4).Infof(
				"Node %s not selected for scale-down: blocked by pod %s (%s)",
				removeCandidate,
				blockingPod.Pod.Name,
				blockingPod.GetReason(),
			)
			continue
		}

		if sd.canPodsRunOnDestinationCandidates(pods, nodeDestinationCandidates, removeCandidate, nodeUsageMap, logger) {
			logger.V(3).Infof("Selected underutilized node %s for scale-down w/eviction of %d pods", removeCandidate, len(pods))
		} else {
			remainingUnderutilizedCandidates = append(remainingUnderutilizedCandidates, removeCandidate)
			delete(nodeTerminationReason, removeCandidate)
		}
	}

	// If there are multiple remaining underutilized candidates, see if a remaining underutilized candidate can evacuate
	// its remaining pods to another remaining underutilized candidate.  Add a maximum of one such scale-down per round;
	// future rounds can add additional candidates of this type.
	if len(remainingUnderutilizedCandidates) > 1 {
		for ind, removeCandidate := range remainingUnderutilizedCandidates {
			nodeUsage := nodeUsageMap[removeCandidate]
			if nodeUsage == nil {
				logger.Warningf("removeCandidate %s not found in nodeUsageMap; skipping in FindUnneededNodes", removeCandidate)
				continue
			}
			pods, _, blockingPod, _ := sd.podsForDeletionOnNodeDrain(
				nodeUsage.Pods, currentTime,
			)
			if blockingPod != nil {
				// Node became blocked; skip this candidate.
				logger.V(4).Infof(
					"Node %s not considered as remaining candidate: blocked by pod %s (%s)",
					removeCandidate,
					blockingPod.Pod.Name,
					blockingPod.GetReason(),
				)
				continue
			}

			// If removeCandidate pods can be evicted to the other underutilized nodes, add removeCandidate
			// to underutilized list and skip consideration of other underutilized nodes in this pass.
			var underutilizedDestCands = slices.Delete(slices.Clone(remainingUnderutilizedCandidates), ind, ind+1)
			if sd.canPodsRunOnDestinationCandidates(pods, underutilizedDestCands, removeCandidate, nodeUsageMap, logger) {
				logger.V(3).Infof("Selected underutilized node %s for scale-down w/eviction of %d pods to underutilized targets",
					removeCandidate, len(pods))
				nodeTerminationReason[removeCandidate] = LowUtilization
				break
			}
		}
	}

	return nodeTerminationReason, nil
}

func nodeContainsHostAntiAffinePod(podToMove *corev1.Pod, targetHostPods []*corev1.Pod) bool {
	for _, pod := range targetHostPods {
		if configuration.GetPodHostSpread(pod) && configuration.ArePodsHostAntiAffine(podToMove, pod) {
			return true
		}
	}
	return false
}

func (sd *ScaleDown) canFitPodInCluster(
	destinations []string,
	pod *corev1.Pod,
	removeCandidate string,
	nodeUsageMap map[string]*clusterstate.NodeUsage,
	logger *logger.LoggerWithPrefix,
) bool {
	zoneAffinity := configuration.GetPodOrBoundPVCZoneAffinity(
		pod, sd.PVCLister(), sd.PVLister(), sd.SCLister())
	zoneSpread := configuration.GetPodZoneSpread(pod)
	hostSpread := configuration.GetPodHostSpread(pod)
	podArch := pod.Spec.NodeSelector[corev1.LabelArchStable]
	nodeUsageRemoveCand := nodeUsageMap[removeCandidate]
	if nodeUsageRemoveCand == nil {
		logger.Warningf("removeCandidate %s not found in nodeUsageMap; returning false for canFitPodInCluster", removeCandidate)
		return false
	}
	for _, destinationNode := range destinations {
		nodeUsage := nodeUsageMap[destinationNode]
		if nodeUsage == nil {
			logger.Warningf("destinationNode %s not found in nodeUsageMap; skipping in canFitPodInCluster", destinationNode)
			continue
		}
		nodeArch := nodeUsage.Node.Labels[corev1.LabelArchStable]
		if podArch != "" && podArch != nodeArch {
			logger.V(4).Infof("Destination %s arch %v does not match pod %s arch %v",
				destinationNode, nodeArch, pod.Name, podArch)
			continue
		}
		if len(zoneAffinity) > 0 {
			nodeZone := nodeUsage.Node.Labels[configuration.ZoneLabelKey]
			if !slices.Contains(zoneAffinity, nodeZone) {
				logger.V(4).Infof("Destination %s nodeZone %s does not match pod %s zoneAffinity %v",
					destinationNode, nodeZone, pod.Name, zoneAffinity)
				continue
			}
		}
		// If the pod requires zone spread, don’t consider nodes outside the zone where the pod is running.
		if zoneSpread {
			nodeZone := nodeUsage.Node.Labels[configuration.ZoneLabelKey]
			removeCandidateZone := nodeUsageRemoveCand.Node.Labels[configuration.ZoneLabelKey]
			if nodeZone != removeCandidateZone {
				logger.V(4).Infof("Destination %s nodeZone %s does not match pod %s removeCandidateZone %v",
					destinationNode, nodeZone, pod.Name, removeCandidateZone)
				continue
			}
		}
		// If the pod requires host spread, don't consider destination node running host anti-affine pod
		if hostSpread && nodeContainsHostAntiAffinePod(pod, nodeUsage.Pods) {
			logger.V(4).Infof("Destination %s contains pod that is host-affine with pod %s",
				destinationNode, pod.Name)
			continue
		}
		if nodeUsage.FitPod(*pod) {
			nodeUsage.AddPod(*pod)
			nodeUsageRemoveCand.DelPod(*pod)
			return true
		}
		logger.V(4).Infof("Destination %s cannot fit pod %s", destinationNode, pod.Name)
	}
	return false
}

func getPodsToEvictForGracefulScaleDown(
	node *corev1.Node,
	pods []*corev1.Pod,
) []*corev1.Pod {
	var podsToEvict = []*corev1.Pod{}
	for _, pod := range pods {
		if (pod.Namespace != "kube-system") && (!kubernetes.IsDaemonSetPod(pod)) &&
			kubernetes.SafeToEvict(pod) && pod.Spec.NodeName == node.Name {
			podsToEvict = append(podsToEvict, pod)
		}
	}
	return podsToEvict
}

func (sd *ScaleDown) GracefulScaleDownRunning(node *corev1.Node) bool {
	return node.Annotations != nil && node.Annotations[sd.DrainedAnnotation.Key] == sd.DrainedAnnotation.Value
}

// Start graceful scale down of specified nodes: condon node with taint ToBeGracefullyDeleted, remove its non-critical pods,
// and add drained annotation.  Luna will remove a gracefully scaled-down node in subsequent scale-down rounds, once external
// code removes all do-not-evict annotations from its pods.
func (sd *ScaleDown) StartGracefulScaleDown(
	ctx context.Context,
	packingMode luna.PackingMode,
	nodeUsageMap map[string]*clusterstate.NodeUsage,
	nodesRemoveGraceful []string,
) {
	var logger = logger.NewLoggerForPackingMode(packingMode)
	for _, nodeName := range nodesRemoveGraceful {
		nodeUsage := nodeUsageMap[nodeName]
		if nodeUsage == nil {
			logger.Warningf("Cannot find node %s in node usage map", nodeName)
			continue
		}
		node := nodeUsage.Node
		if sd.GracefulScaleDownRunning(node) {
			// Graceful shutdown already underway
			continue
		}

		// Mark the node to be gracefully deleted; Cordon the node if not already marked unschedulable
		nodeAlreadyUnschedulable := node.Spec.Unschedulable
		err := sd.k8s.MarkToBeGracefullyDeleted(ctx, *node, sd.kubeClient, !nodeAlreadyUnschedulable)
		if err != nil {
			logger.Warningf("Unable to mark toBeGracefullyDeleted taint to node %s: error %s", nodeName, err.Error())
			continue
		}
		logger.Infof("Node %s marked for node graceful shutdown with cordonNode=%v", nodeName, !nodeAlreadyUnschedulable)

		// If node not already unschedulable, start eviction of node's non-critical pods; else, eviction is already in progress.
		// Wait up to time limit during this scale-down pass for drain completion; else, drain continues and checked in next pass.
		podsToEvict := getPodsToEvictForGracefulScaleDown(node, nodeUsage.Pods)
		drainSuccessful, err := sd.doDrainNode(ctx, packingMode, node, podsToEvict, nil, nodeAlreadyUnschedulable, logger)
		if !drainSuccessful { // Note: drainSuccessful -> err == nil
			if err != nil {
				logger.Warningf("Error while draining node %s: error %s", nodeName, err.Error())
			} else {
				logger.V(4).Infof("Draining node %s is not yet successful", nodeName)
			}
			continue
		}

		// Add the Drained Annotation to the node
		nodeUsage.Node, err = kubernetes.AddAnnotationToNode(
			ctx,
			sd.kubeClient,
			node,
			sd.DrainedAnnotation.Key,
			sd.DrainedAnnotation.Value,
		)
		if err != nil {
			logger.Warningf("Unable to add drained annotation to node %s: error %s", nodeName, err.Error())
			continue
		}
		logger.Infof("node %s successfully cordoned, drained, and annotated for graceful shutdown", nodeName)
	}
}

func (sd *ScaleDown) TryScaleDown(
	ctx context.Context,
	packingMode luna.PackingMode,
	nodeUsageMap map[string]*clusterstate.NodeUsage,
	unneededNodes, nodesRemoveInstanceTerminated []string,
	currentTime time.Time,
) (*ScaleDownResult, error) {
	pdbs, err := sd.ListerRegistry.PodDisruptionBudgetLister().List(labels.Everything())

	if err != nil {
		return nil, err
	}

	nodeDeletionResults := []*NodeDeletionResult{}

	var logger = logger.NewLoggerForPackingMode(packingMode)
	// Delete unneeded nodes, which deletes the associated node pools if any
	for _, nodeName := range unneededNodes {
		nodeUsage := nodeUsageMap[nodeName]

		if nodeUsage == nil {
			logger.Warningf("Cannot find node %s in node usage map", nodeName)
			continue
		}

		node := nodeUsage.Node
		if sd.k8s.HasToBeDeletedTaint(*node) {
			logger.V(3).Infof("Node %s already has ToBeDeletedTaint", nodeName)
			deleteTime, _ := sd.k8s.GetToBeDeletedTime(node)
			if deleteTime != nil {
				if currentTime.Sub(*deleteTime) < MaxCloudProviderNodeDeletionTime {
					continue
				}
			}
			// Remove ToBeDeleted taint from node so cloud provider deletion will be retried.
			// Leave cordon setting as is to avoid opening pod placement window for node being deleted.
			logger.V(3).Infof("Removing node %s ToBeDeletedTaint so node deletion will be retried", nodeName)
			_, _ = sd.k8s.CleanToBeDeleted(ctx, *node, sd.kubeClient, false)
		}

		cloudInstanceTerminated := slices.Contains(nodesRemoveInstanceTerminated, nodeName)
		if cloudInstanceTerminated {
			logger.Infof("Deleting node %s because the underlying cloud instance was terminated", nodeName)
		}
		nodeDeletionResult := sd.deleteNode(
			ctx,
			packingMode,
			nodeUsage,
			pdbs,
			!cloudInstanceTerminated,
			logger,
		)

		nodeDeletionResults = append(nodeDeletionResults, nodeDeletionResult)
		if nodeDeletionResult.WasDeletionSuccessful() {
			logger.V(3).Infof("Scale down performed on node %s", nodeName)
			sd.scaleActions.With(
				prometheus.Labels{
					ActionLabelKey:          ActionLabelValueDown,
					NodePackingModeLabelKey: string(packingMode),
				},
			).Inc()
		} else if nodeDeletionResult.FailureReason == NodeTerminationFailure {
			sd.scaleErrors.With(
				prometheus.Labels{
					ActionLabelKey:          ActionLabelValueDown,
					NodePackingModeLabelKey: string(packingMode),
				},
			).Inc()
		}
	}

	return &ScaleDownResult{
		NodeDeletionResults: nodeDeletionResults,
	}, nil
}

// Deletes a node from cluster by doing the following steps.
// 1. Taint the node and mark it as schedulingDisabled
// 2. Drain the pods on that node, if evict is set true
// 3. Terminate the node by calling the cloud provider, unless drain unsuccessful
func (sd *ScaleDown) deleteNode(
	ctx context.Context,
	packingMode luna.PackingMode,
	nodeUsage *clusterstate.NodeUsage,
	pdbs []*policyv1.PodDisruptionBudget,
	evict bool,
	logger *logger.LoggerWithPrefix,
) (result *NodeDeletionResult) {
	var node = nodeUsage.Node
	nodeName := node.Name
	logger.Infof("Deleting node %s", nodeName)

	result = &NodeDeletionResult{
		NodeName:      nodeName,
		FailureReason: NoReason,
	}
	nodeState := NodeStateLabelValueReady
	nodeAlreadyUnschedulable := node.Spec.Unschedulable

	if nodeAlreadyUnschedulable {
		nodeState = NodeStateLabelValueNotReady
	}

	// Mark the node to be deleted; Cordon the node if not already marked unschedulable
	if err := sd.k8s.MarkToBeDeleted(ctx, *node, sd.kubeClient, !nodeAlreadyUnschedulable); err != nil {
		logger.Warningf("Unable to mark toBeDeleted taint to node %s: error %s", nodeName, err.Error())
		result.FailureReason = TaintAddFailure
		return
	}
	logger.Infof("Node %s marked for node deletion with cordonNode=%v", nodeName, !nodeAlreadyUnschedulable)

	var err error
	drainSuccessful := true
	if evict {
		drainSuccessful, err = sd.tryDrainNode(ctx, packingMode, nodeUsage, pdbs, nodeAlreadyUnschedulable, logger)
	}

	if !drainSuccessful { // Note: drainSuccessful -> err == nil
		if err != nil {
			if errors.Is(err, errDrainBlockedGiveUp) {
				// The drain was deliberately given up because a blocking pod
				// prevented progress past the retry limit; this is not an eviction
				// failure, so report it distinctly and restore the node to service.
				logger.V(2).Infof("Node %s drain blocked; giving up, node will be uncordoned: %s",
					nodeName, err.Error())
				result.FailureReason = NodeDrainBlocked
			} else {
				logger.Warningf("Error while attempting to drain node %s: %s", nodeName, err.Error())
				result.FailureReason = NodeDrainError
			}
		} else {
			logger.V(4).Infof("Draining node %s is not yet successful", nodeName)
			result.FailureReason = NodeDrainIncomplete
		}
	} else {
		if evict {
			logger.Infof("node %s drained", nodeName)
		}

		// Remove finalizer from node, delete node object, and terminate
		// underlying cloud instance
		if err := sd.terminateNode(ctx, nodeName, node, logger); err != nil {
			result.FailureReason = NodeTerminationFailure
		}
	}

	if !result.WasDeletionSuccessful() {
		dropCordon := result.FailureReason != NodeDrainIncomplete
		_, err = sd.k8s.CleanToBeDeleted(ctx, *node, sd.kubeClient, dropCordon)
		if err != nil {
			logger.Warningf("Unable to clean ToBeDeleted taint from node %s: error %s", nodeName, err.Error())
		}
		return
	}
	logger.Infof("node %s successfully terminated", nodeName)
	sd.nodesRemovedCounter.With(
		map[string]string{
			NodeStateLabelKey:       nodeState,
			NodePackingModeLabelKey: string(packingMode),
		},
	).Inc()
	return
}

func (sd *ScaleDown) terminateNode(
	ctx context.Context,
	nodeName string,
	node *corev1.Node,
	logger *logger.LoggerWithPrefix,
) error {
	// If present, remove Luna finalizer
	if hasLunaFinalizer(node) {
		logger.V(3).Infof("Removing luna finalizer from node %s", nodeName)
		_, err := kubernetes.RemoveFinalizerFromNode(
			ctx,
			sd.kubeClient,
			node,
			luna.NodeFinalizerKey,
		)
		if err != nil {
			logger.Errorf(
				"Could not remove finalizer from node %s: error %s",
				nodeName,
				err,
			)
			return err
		}
	}

	// Remove the Kubernetes node object if it wasn’t deleted yet.
	if node.DeletionTimestamp == nil {
		logger.V(3).Infof("Removing node %s", nodeName)
		if err := sd.k8s.DeleteNode(ctx, sd.kubeClient, nodeName); err != nil {
			logger.Errorf("Could not delete node %s: error %s", nodeName, err)
			return err
		}
	}

	// Terminate the underlying cloud instance
	err := sd.TerminateNode(ctx, node)
	if err != nil {
		logger.Warningf(
			"Unable to terminate node %s by calling cloud provider: error %s",
			nodeName,
			err,
		)
	}
	return err
}

// If node not already unschedulable, start eviction; else, eviction is already in progress.  Wait up to time
// limit during this scale-down pass for drain completion; else, drain continues and checked in next pass.
func (sd *ScaleDown) tryDrainNode(
	ctx context.Context,
	packingMode luna.PackingMode,
	nodeUsage *clusterstate.NodeUsage,
	pdbs []*policyv1.PodDisruptionBudget,
	nodeAlreadyUnschedulable bool,
	logger *logger.LoggerWithPrefix,
) (bool, error) {
	pods, dsPods, blockingPod, err := sd.podsForDeletionOnNodeDrain(
		nodeUsage.Pods, time.Now(),
	)

	if blockingPod != nil && !nodeAlreadyUnschedulable {
		return false, fmt.Errorf(
			"node %s cannot be removed because pod %s on node is blocking removal due to %s: %v",
			nodeUsage.Node.Name, blockingPod.Pod.Name, blockingPod.GetReason(), err,
		)
	}

	// On a cordoned node a blocking pod no longer means "fail immediately"; that
	// produced the cordon/drain-time-out/uncordon cycle fixed by #2895. Instead
	// keep the node cordoned and retry the drain across a bounded number of
	// passes, giving up (and letting the node be uncordoned) only once the
	// per-node retry limit is reached.
	if blockingPod != nil { // nodeAlreadyUnschedulable is true here
		return sd.handleCordonedNodeBlockingPod(nodeUsage.Node.Name, nodeUsage.Pods, blockingPod, err, logger)
	}

	// Drain is making progress for this node (no blocking pod); clear any prior
	// block-retry count so a future block is evaluated fresh.
	sd.resetDrainBlockRetry(nodeUsage.Node.Name)

	if sd.SkipEvictDaemonSetPods {
		logger.Infof("skipping eviction of %d daemonset pods from node %s because skipEvictDaemonSetPods is true",
			len(dsPods), nodeUsage.Node.Name)
		dsPods = nil
	}

	// Do not treat an empty/partial eviction list as a complete drain when the
	// node still holds an evictable pod that is not a DaemonSet pod (e.g. one
	// whose eviction was blocked by a PDB on a prior pass). On a retry pass
	// podsForDeletionOnNodeDrain can return an empty list while such a pod is
	// still running; draining zero of zero pods would otherwise be scored as a
	// complete drain and the node (and its still-running pod) would be deleted.
	if nodeStillHoldsEvictablePod(nodeUsage.Pods, pods, time.Now()) {
		logger.Warningf(
			"Node %s still holds an evictable pod; drain incomplete, not removing node",
			nodeUsage.Node.Name,
		)
		return false, nil
	}

	return sd.doDrainNode(
		ctx,
		packingMode,
		nodeUsage.Node,
		pods,
		dsPods,
		nodeAlreadyUnschedulable,
		logger,
	)
}

// nodeStillHoldsEvictablePod returns true if the node still hosts a pod that
// Luna is responsible for draining (a Luna-managed, non-DaemonSet, non-mirror,
// non-node-critical pod that is not long since terminating) and that pod is not
// part of the pods being evicted in this pass. It is used to distinguish a
// genuinely complete drain (e.g. only DaemonSets or unmanaged pods remain)
// from a drain that reports nothing to evict while a pod Luna must evict still
// runs on the node.
func nodeStillHoldsEvictablePod(
	nodePods, draining []*corev1.Pod, now time.Time,
) bool {
	drainingSet := make(map[string]struct{}, len(draining))
	for _, p := range draining {
		drainingSet[string(p.UID)] = struct{}{}
	}
	for _, pod := range nodePods {
		// Unmanaged and DaemonSet pods are not drained by Luna and do not block
		// node removal, so they are excluded.
		if !labels.Set(pod.GetLabels()).Has(kubernetes.PodManagedByKey) {
			continue
		}
		if kubernetes.IsMirrorPod(pod) ||
			kubernetes.IsNodeCriticalPod(pod) ||
			kubernetes.IsDaemonSetPod(pod) {
			continue
		}
		if kubernetes.IsPodLongTerminating(pod, now) {
			continue
		}
		if _, ok := drainingSet[string(pod.UID)]; ok {
			continue
		}
		return true
	}
	return false
}

// handleCordonedNodeBlockingPod decides what to do when the drain of an
// already-cordoned node is blocked by a pod. If the drain is still making
// progress (an eviction is in flight for an evictable pod), the node is kept
// cordoned and we keep waiting without consuming the retry budget, preserving
// the #2895 behavior for slow-but-progressing drains. Otherwise the drain is
// genuinely stuck: it is retried (kept cordoned) for up to maxDrainBlockRetries
// passes, then given up and the node is uncordoned and restored to service.
func (sd *ScaleDown) handleCordonedNodeBlockingPod(
	nodeName string,
	nodePods []*corev1.Pod,
	blockingPod *kubernetes.BlockingPod,
	blockErr error,
	logger *logger.LoggerWithPrefix,
) (bool, error) {
	// Surface the descriptive cause (e.g. which pod/budget is responsible) in
	// every log plus the give-up error, instead of burying it in a verbose log.
	cause := drainBlockCause(blockingPod, blockErr)

	if nodeHasPodBeingDrained(nodePods) {
		sd.resetDrainBlockRetry(nodeName)
		logger.V(2).Infof(
			"Node %s drain blocked by pod %s (%s): %s; an eviction is in "+
				"progress, continuing to wait",
			nodeName,
			blockingPod.Pod.Name,
			blockingPod.GetReason(),
			cause,
		)
		return false, nil
	}

	count := sd.incrementDrainBlockRetry(nodeName)
	maxRetries := sd.maxDrainBlockRetries()
	if count < maxRetries {
		logger.Infof(
			"Node %s drain blocked by pod %s (%s): %s; retrying (%d/%d)",
			nodeName,
			blockingPod.Pod.Name,
			blockingPod.GetReason(),
			cause,
			count,
			maxRetries,
		)
		return false, nil
	}
	logger.Warningf(
		"Node %s drain blocked by pod %s (%s): %s; giving up after %d retries",
		nodeName,
		blockingPod.Pod.Name,
		blockingPod.GetReason(),
		cause,
		maxRetries,
	)
	sd.resetDrainBlockRetry(nodeName)
	return false, fmt.Errorf(
		"%w: node %s cannot be removed because pod %s on node is blocking "+
			"removal due to %s: %s",
		errDrainBlockedGiveUp,
		nodeName,
		blockingPod.Pod.Name,
		blockingPod.GetReason(),
		cause,
	)
}

// drainBlockCause returns a human-readable description of why a node's drain is
// blocked. When the underlying error from GetPodsForDeletionOnNodeDrain is
// available it is used, since it carries the descriptive message (e.g. which pod
// or controller is responsible); otherwise the bare blocking reason is returned.
func drainBlockCause(blockingPod *kubernetes.BlockingPod, blockErr error) string {
	if blockErr != nil {
		return blockErr.Error()
	}
	return blockingPod.GetReason()
}

// nodeHasPodBeingDrained returns true if the node hosts a Luna-managed,
// non-DaemonSet pod that has been marked for deletion (an eviction is already
// in flight for it), indicating the drain is making progress.
func nodeHasPodBeingDrained(pods []*corev1.Pod) bool {
	for _, pod := range pods {
		if !labels.Set(pod.GetLabels()).Has(kubernetes.PodManagedByKey) {
			continue
		}
		if kubernetes.IsDaemonSetPod(pod) {
			continue
		}
		if pod.DeletionTimestamp != nil {
			return true
		}
	}
	return false
}

// maxDrainBlockRetries returns the configured limit of consecutive scale-down
// passes a node is retried while blocked, falling back to a built-in default
// when the option is not set.
func (sd *ScaleDown) maxDrainBlockRetries() int {
	if sd.MaxDrainBlockRetries == 0 {
		return defaultMaxDrainBlockRetries
	}
	return int(sd.MaxDrainBlockRetries)
}

// drainBlockRetriesFor returns the current block-retry count for a node.
func (sd *ScaleDown) drainBlockRetriesFor(nodeName string) int {
	if sd.drainBlockRetry == nil {
		return 0
	}
	count, _ := sd.drainBlockRetry.Load(nodeName)
	n, _ := count.(int)
	return n
}

// incrementDrainBlockRetry atomically increments the block-retry counter for a
// node and returns the new count.
func (sd *ScaleDown) incrementDrainBlockRetry(nodeName string) int {
	if sd.drainBlockRetry == nil {
		sd.drainBlockRetry = &sync.Map{}
	}
	for {
		cur, loaded := sd.drainBlockRetry.LoadOrStore(nodeName, 1)
		if !loaded {
			return 1
		}
		n, _ := cur.(int)
		if sd.drainBlockRetry.CompareAndSwap(nodeName, cur, n+1) {
			return n + 1
		}
	}
}

// resetDrainBlockRetry clears the block-retry counter for a node.
func (sd *ScaleDown) resetDrainBlockRetry(nodeName string) {
	if sd.drainBlockRetry != nil {
		sd.drainBlockRetry.Delete(nodeName)
	}
}

func (sd *ScaleDown) doDrainNode(
	ctx context.Context,
	packingMode luna.PackingMode,
	node *corev1.Node,
	pods []*corev1.Pod,
	dsPods []*corev1.Pod,
	evictInProgress bool,
	logger *logger.LoggerWithPrefix,
) (bool, error) {
	evictionResults, err := sd.k8s.DrainNode(ctx, node, pods, dsPods, evictInProgress, sd.kubeClient)
	if err != nil {
		sd.nodesDrainedCounter.With(
			map[string]string{
				ResultLabelKey:          ResultLabelValueFailure,
				NodePackingModeLabelKey: string(packingMode),
			},
		).Inc()
		return false, err
	}

	successfulEvictions := 0.
	for podName, result := range evictionResults {
		if !result.WasEvictionSuccessful() {
			errorStr := ""
			if result.Err != nil {
				errorStr = result.Err.Error()
			}
			logger.Warningf("pod %s in node %s was not evicted successfully (err=%s)",
				podName, node.Name, errorStr)
			sd.podsEvictedCounter.With(
				map[string]string{
					ResultLabelKey:          ResultLabelValueFailure,
					NodePackingModeLabelKey: string(packingMode),
				},
			).Inc()
		} else {
			logger.Infof("pod %s in node %s was evicted successfully", podName, node.Name)
			successfulEvictions++
		}
	}
	sd.podsEvictedCounter.With(
		map[string]string{
			ResultLabelKey:          ResultLabelValueSuccess,
			NodePackingModeLabelKey: string(packingMode),
		},
	).Add(successfulEvictions)

	// A drain is only complete once every target pod has actually been evicted.
	// DrainNode can return a nil error with failed/timed-out eviction results
	// (its poll is bounded), so node drain success must be derived from the
	// per-pod results rather than from err == nil. Emit exactly one counter
	// event per call.
	completed := int(successfulEvictions) == len(evictionResults)
	drainedResult := ResultLabelValueSuccess
	if !completed {
		drainedResult = ResultLabelValueFailure
	}
	sd.nodesDrainedCounter.With(
		map[string]string{
			ResultLabelKey:          drainedResult,
			NodePackingModeLabelKey: string(packingMode),
		},
	).Inc()
	return completed, nil
}
