// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"context"
	"errors"
	"slices"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/elotl-luna/elotl-luna/pkg/luna"

	"github.com/elotl-luna/elotl-luna/pkg/clusterstate"
	"github.com/elotl-luna/elotl-luna/pkg/kubernetes"
	"github.com/elotl-luna/elotl-luna/pkg/luna/logger"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apiv1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	kube_client "k8s.io/client-go/kubernetes"
	appsv1lister "k8s.io/client-go/listers/apps/v1"
	batchv1lister "k8s.io/client-go/listers/batch/v1"
	corev1lister "k8s.io/client-go/listers/core/v1"
	policyv1lister "k8s.io/client-go/listers/policy/v1"
	storagev1lister "k8s.io/client-go/listers/storage/v1"
)

type NodeDeletionOperatorMock struct {
	drainNode                     func(node *apiv1.Node, pods []*apiv1.Pod, daemonSetPods []*apiv1.Pod, evictInProgress bool, client kube_client.Interface) (evictionResults map[string]kubernetes.PodEvictionResult, err error)
	getPodsForDeletionOnNodeDrain func(
		podList []*apiv1.Pod,
		canBeEvicted func(*apiv1.Pod, []*apiv1.Pod) bool,
		hasPdbAssigned func(*apiv1.Pod) bool,
		skipNodesWithSystemPods bool,
		skipNodesWithLocalStorage bool,
		checkReferences bool,
		listers kubernetes.ListerRegistry,
		minReplica int32,
		currentTime time.Time,
	) (
		pods []*apiv1.Pod,
		daemonSetPods []*apiv1.Pod,
		blockingPod *kubernetes.BlockingPod,
		err error,
	)
	markToBeDeleted           func(node apiv1.Node, client kube_client.Interface, cordonNode bool) error
	markToBeGracefullyDeleted func(node apiv1.Node, client kube_client.Interface, cordonNode bool) error
	hasToBeDeletedTaint       func(node apiv1.Node) bool
	getToBeDeletedTime        func(node *apiv1.Node) (*time.Time, error)
	cleanToBeDeleted          func(node apiv1.Node, client kube_client.Interface, cordonNode bool) (bool, error)
	deleteNode                func(nodeName string) error
}

func (s *NodeDeletionOperatorMock) DrainNode(ctx context.Context, node *apiv1.Node, pods []*apiv1.Pod, daemonSetPods []*apiv1.Pod, evictInProgress bool, client kube_client.Interface) (evictionResults map[string]kubernetes.PodEvictionResult, err error) {
	return s.drainNode(node, pods, daemonSetPods, evictInProgress, client)
}

func (s *NodeDeletionOperatorMock) GetPodsForDeletionOnNodeDrain(
	podList []*apiv1.Pod,
	canBeEvicted func(*apiv1.Pod, []*apiv1.Pod) bool,
	hasPdbAssigned func(*apiv1.Pod) bool,
	skipNodesWithSystemPods bool,
	skipNodesWithLocalStorage bool,
	checkReferences bool,
	listers kubernetes.ListerRegistry,
	minReplica int32,
	currentTime time.Time) (
	pods []*apiv1.Pod,
	daemonSetPods []*apiv1.Pod,
	blockingPod *kubernetes.BlockingPod,
	err error,
) {
	return s.getPodsForDeletionOnNodeDrain(
		podList,
		canBeEvicted,
		hasPdbAssigned,
		skipNodesWithSystemPods,
		skipNodesWithLocalStorage,
		checkReferences,
		listers,
		minReplica,
		currentTime)
}

func (s *NodeDeletionOperatorMock) MarkToBeDeleted(ctx context.Context, node apiv1.Node, client kube_client.Interface, cordonNode bool) error {
	return s.markToBeDeleted(node, client, cordonNode)
}

func (s *NodeDeletionOperatorMock) MarkToBeGracefullyDeleted(ctx context.Context, node apiv1.Node, client kube_client.Interface, cordonNode bool) error {
	return s.markToBeGracefullyDeleted(node, client, cordonNode)
}

func (s *NodeDeletionOperatorMock) HasToBeDeletedTaint(node apiv1.Node) bool {
	return s.hasToBeDeletedTaint(node)
}
func (s *NodeDeletionOperatorMock) GetToBeDeletedTime(node *apiv1.Node) (*time.Time, error) {
	return s.getToBeDeletedTime(node)
}

func (s *NodeDeletionOperatorMock) CleanToBeDeleted(ctx context.Context, node apiv1.Node, client kube_client.Interface, cordonNode bool) (bool, error) {
	return s.cleanToBeDeleted(node, client, cordonNode)
}

func (s *NodeDeletionOperatorMock) DeleteNode(_ context.Context, _ kube_client.Interface, nodeName string) error {
	return s.deleteNode(nodeName)
}

var (
	markToBeDeleted = func(node apiv1.Node, client kube_client.Interface, cordonNode bool) error {
		return nil
	}
	markToBeDeletedError = func(node apiv1.Node, client kube_client.Interface, cordonNode bool) error {
		return errors.New("markToBeDeleted_Error")
	}
	getPodsForDeletionOnNodeDrain = func(
		podList []*apiv1.Pod,
		canBeEvicted func(*apiv1.Pod, []*apiv1.Pod) bool,
		hasPdbAssigned func(*apiv1.Pod) bool,
		skipNodesWithSystemPods bool,
		skipNodesWithLocalStorage bool,
		checkReferences bool, // Setting this to true requires client to be not-null.
		listers kubernetes.ListerRegistry,
		minReplica int32,
		currentTime time.Time,
	) (
		pods []*apiv1.Pod,
		daemonSetPods []*apiv1.Pod,
		blockingPod *kubernetes.BlockingPod,
		err error,
	) {
		return nil, nil, nil, nil
	}
	getPodsForDeletionOnNodeDrainBlockingPod = func(
		podList []*apiv1.Pod,
		canBeEvicted func(*apiv1.Pod, []*apiv1.Pod) bool,
		hasPdbAssigned func(*apiv1.Pod) bool,
		skipNodesWithSystemPods bool,
		skipNodesWithLocalStorage bool,
		checkReferences bool, // Setting this to true requires client to be not-null.
		listers kubernetes.ListerRegistry,
		minReplica int32,
		currentTime time.Time,
	) (
		pods []*apiv1.Pod,
		daemonSetPods []*apiv1.Pod,
		blockingPod *kubernetes.BlockingPod,
		err error,
	) {
		return nil, nil, &kubernetes.BlockingPod{Pod: &apiv1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "name"}}}, nil
	}
	drainNode = func(
		node *apiv1.Node,
		pods []*apiv1.Pod,
		daemonSetPods []*apiv1.Pod,
		evictInProgress bool,
		client kube_client.Interface,
	) (evictionResults map[string]kubernetes.PodEvictionResult, err error) {
		return nil, nil
	}
	cleanToBeDeleted = func(node apiv1.Node, client kube_client.Interface, cordonNode bool) (bool, error) {
		return true, nil
	}
)

func TestDeleteNode(t *testing.T) {
	var testCases = []struct {
		name                  string
		scaleDown             ScaleDown
		nodeUsage             *clusterstate.NodeUsage
		wasDeletionSuccessful bool
		failureReason         DeletionFailureReason
	}{
		{
			name: "test_deletion_successful",
			scaleDown: ScaleDown{
				CloudProvider: &CloudProviderMock{
					terminateNode: func(ctx context.Context, Node *apiv1.Node) error {
						return nil
					},
				},
				k8s: &NodeDeletionOperatorMock{
					drainNode:                     drainNode,
					getPodsForDeletionOnNodeDrain: getPodsForDeletionOnNodeDrain,
					markToBeDeleted:               markToBeDeleted,
					deleteNode:                    func(n string) error { return nil },
				},
			},
			wasDeletionSuccessful: true,
			failureReason:         NoReason,
		},
		{
			name: "test_taint_fails",
			scaleDown: ScaleDown{
				k8s: &NodeDeletionOperatorMock{
					markToBeDeleted: markToBeDeletedError,
				},
			},
			wasDeletionSuccessful: false,
			failureReason:         TaintAddFailure,
		},
		{
			name: "test_drain_node_fails",
			scaleDown: ScaleDown{
				k8s: &NodeDeletionOperatorMock{
					getPodsForDeletionOnNodeDrain: getPodsForDeletionOnNodeDrainBlockingPod,
					markToBeDeleted:               markToBeDeleted,
					cleanToBeDeleted:              cleanToBeDeleted,
				},
			},
			wasDeletionSuccessful: false,
			failureReason:         NodeDrainError,
		},
		{
			// Regression test for the empty-drain bug: on a retry pass a cordoned
			// node whose eviction list comes back empty (e.g. blocked by a PDB)
			// must not be scored as a complete drain and deleted while an
			// evictable pod still runs on it.
			name: "test_cordoned_node_with_evictable_pod_not_drained",
			scaleDown: ScaleDown{
				k8s: &NodeDeletionOperatorMock{
					getPodsForDeletionOnNodeDrain: getPodsForDeletionOnNodeDrainBlockingPod,
					markToBeDeleted:               markToBeDeleted,
					cleanToBeDeleted:              cleanToBeDeleted,
					drainNode: func(
						node *apiv1.Node,
						pods []*apiv1.Pod,
						daemonSetPods []*apiv1.Pod,
						evictInProgress bool,
						client kube_client.Interface,
					) (evictionResults map[string]kubernetes.PodEvictionResult, err error) {
						t.Errorf("doDrainNode should not be reached " +
							"when an evictable pod still holds the node")
						return nil, nil
					},
				},
			},
			nodeUsage: &clusterstate.NodeUsage{
				Node: &apiv1.Node{
					ObjectMeta: metav1.ObjectMeta{Name: "name"},
					Spec:       apiv1.NodeSpec{Unschedulable: true},
				},
				Pods: []*apiv1.Pod{
					{
						ObjectMeta: metav1.ObjectMeta{
							Name:   "lameduck-pod",
							UID:    "lameduck-pod-uid",
							Labels: map[string]string{kubernetes.PodManagedByKey: "luna"},
						},
					},
				},
			},
			wasDeletionSuccessful: false,
			failureReason:         NodeDrainIncomplete,
		},
		{
			name: "test_delete_node_fails",
			scaleDown: ScaleDown{
				k8s: &NodeDeletionOperatorMock{
					drainNode:                     drainNode,
					getPodsForDeletionOnNodeDrain: getPodsForDeletionOnNodeDrain,
					markToBeDeleted:               markToBeDeleted,
					cleanToBeDeleted:              cleanToBeDeleted,
					deleteNode: func(n string) error {
						assert.Equal(t, "name", n)
						return errors.New("fake error")
					},
				},
			},
			wasDeletionSuccessful: false,
			failureReason:         NodeTerminationFailure,
		},
		{
			name: "test_terminate_node_fails",
			scaleDown: ScaleDown{
				CloudProvider: &CloudProviderMock{
					terminateNode: func(ctx context.Context, Node *apiv1.Node) error {
						return errors.New("drainNode_Error")
					},
				},
				k8s: &NodeDeletionOperatorMock{
					drainNode:                     drainNode,
					getPodsForDeletionOnNodeDrain: getPodsForDeletionOnNodeDrain,
					markToBeDeleted:               markToBeDeleted,
					cleanToBeDeleted:              cleanToBeDeleted,
					deleteNode:                    func(n string) error { return nil },
				},
			},
			wasDeletionSuccessful: false,
			failureReason:         NodeTerminationFailure,
		},
	}
	for _, test := range testCases {
		t.Run(test.name, func(t *testing.T) {
			test.scaleDown.podsEvictedCounter = prometheus.NewCounterVec(
				prometheus.CounterOpts{}, []string{ResultLabelKey, NodePackingModeLabelKey},
			)
			test.scaleDown.nodesDrainedCounter = prometheus.NewCounterVec(
				prometheus.CounterOpts{}, []string{ResultLabelKey, NodePackingModeLabelKey},
			)
			test.scaleDown.nodesRemovedCounter = prometheus.NewCounterVec(
				prometheus.CounterOpts{}, []string{NodeStateLabelKey, NodePackingModeLabelKey},
			)
			if test.nodeUsage == nil {
				test.nodeUsage = &clusterstate.NodeUsage{
					Node: &apiv1.Node{
						ObjectMeta: metav1.ObjectMeta{Name: "name"},
					},
				}
			}
			result := test.scaleDown.deleteNode(
				context.TODO(),
				luna.BinPackingMode,
				test.nodeUsage,
				nil,
				true,
				logger.NewLoggerForPackingMode(luna.BinPackingMode),
			)
			assert.Equal(t, test.wasDeletionSuccessful, result.WasDeletionSuccessful(), "Result different than expected")
			assert.Equal(t, test.failureReason, result.FailureReason, "Result different than expected")
		})
	}
}

func TestTryDrainNodeBlockingPodRetry(t *testing.T) {
	blockingPod := &kubernetes.BlockingPod{
		Pod:    &apiv1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "blocked-pod"}},
		Reason: kubernetes.NotEnoughPdb,
	}
	cordonedNodeUsage := &clusterstate.NodeUsage{
		Node: &apiv1.Node{
			ObjectMeta: metav1.ObjectMeta{Name: "node1"},
			Spec:       apiv1.NodeSpec{Unschedulable: true},
		},
	}
	logger := logger.NewLoggerForPackingMode(luna.BinPackingMode)

	drainCalled := false
	blockingPods := func(
		podList []*apiv1.Pod,
		canBeEvicted func(*apiv1.Pod, []*apiv1.Pod) bool,
		hasPdbAssigned func(*apiv1.Pod) bool,
		skipNodesWithSystemPods bool,
		skipNodesWithLocalStorage bool,
		checkReferences bool,
		listers kubernetes.ListerRegistry,
		minReplica int32,
		currentTime time.Time,
	) ([]*apiv1.Pod, []*apiv1.Pod, *kubernetes.BlockingPod, error) {
		return nil, nil, blockingPod, nil
	}
	noBlockingPods := func(
		podList []*apiv1.Pod,
		canBeEvicted func(*apiv1.Pod, []*apiv1.Pod) bool,
		hasPdbAssigned func(*apiv1.Pod) bool,
		skipNodesWithSystemPods bool,
		skipNodesWithLocalStorage bool,
		checkReferences bool,
		listers kubernetes.ListerRegistry,
		minReplica int32,
		currentTime time.Time,
	) ([]*apiv1.Pod, []*apiv1.Pod, *kubernetes.BlockingPod, error) {
		return nil, nil, nil, nil
	}
	drainNode := func(
		node *apiv1.Node,
		pods []*apiv1.Pod,
		daemonSetPods []*apiv1.Pod,
		evictInProgress bool,
		client kube_client.Interface,
	) (map[string]kubernetes.PodEvictionResult, error) {
		drainCalled = true
		return nil, nil
	}

	t.Run("retries_bounded_then_gives_up", func(t *testing.T) {
		sd := &ScaleDown{
			ScaleDownOptions: luna.ScaleDownOptions{MaxDrainBlockRetries: 3},
			drainBlockRetry:  &sync.Map{},
			nodesDrainedCounter: prometheus.NewCounterVec(
				prometheus.CounterOpts{}, []string{ResultLabelKey, NodePackingModeLabelKey},
			),
			podsEvictedCounter: prometheus.NewCounterVec(
				prometheus.CounterOpts{}, []string{ResultLabelKey, NodePackingModeLabelKey},
			),
			k8s: &NodeDeletionOperatorMock{
				getPodsForDeletionOnNodeDrain: blockingPods,
				drainNode: func(
					node *apiv1.Node,
					pods []*apiv1.Pod,
					daemonSetPods []*apiv1.Pod,
					evictInProgress bool,
					client kube_client.Interface,
				) (map[string]kubernetes.PodEvictionResult, error) {
					t.Errorf("doDrainNode should not be reached while a pod blocks the drain")
					return nil, nil
				},
			},
		}
		// Passes 1 and 2: keep cordon, retry (NodeDrainIncomplete).
		for i := 0; i < 2; i++ {
			ok, err := sd.tryDrainNode(
				context.TODO(), luna.BinPackingMode, cordonedNodeUsage, nil, true, logger,
			)
			assert.False(t, ok)
			assert.NoError(t, err)
		}
		assert.Equal(t, 2, sd.drainBlockRetriesFor("node1"))
		// Pass 3: retry limit reached, give up with an error.
		ok, err := sd.tryDrainNode(
			context.TODO(), luna.BinPackingMode, cordonedNodeUsage, nil, true, logger,
		)
		assert.False(t, ok)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "blocking removal")
		// Counter is reset after giving up.
		assert.Equal(t, 0, sd.drainBlockRetriesFor("node1"))
		// Next pass starts retrying again from scratch.
		ok, err = sd.tryDrainNode(
			context.TODO(), luna.BinPackingMode, cordonedNodeUsage, nil, true, logger,
		)
		assert.False(t, ok)
		assert.NoError(t, err)
		assert.Equal(t, 1, sd.drainBlockRetriesFor("node1"))
	})

	t.Run("surfaces_underlying_error_on_give_up", func(t *testing.T) {
		causeErr := errors.New("not enough pod disruption budget to move ns/blocked-pod")
		blockingWithCause := func(
			podList []*apiv1.Pod,
			canBeEvicted func(*apiv1.Pod, []*apiv1.Pod) bool,
			hasPdbAssigned func(*apiv1.Pod) bool,
			skipNodesWithSystemPods bool,
			skipNodesWithLocalStorage bool,
			checkReferences bool,
			listers kubernetes.ListerRegistry,
			minReplica int32,
			currentTime time.Time,
		) ([]*apiv1.Pod, []*apiv1.Pod, *kubernetes.BlockingPod, error) {
			return nil, nil, blockingPod, causeErr
		}
		sd := &ScaleDown{
			ScaleDownOptions: luna.ScaleDownOptions{MaxDrainBlockRetries: 1},
			drainBlockRetry:  &sync.Map{},
			nodesDrainedCounter: prometheus.NewCounterVec(
				prometheus.CounterOpts{}, []string{ResultLabelKey, NodePackingModeLabelKey},
			),
			podsEvictedCounter: prometheus.NewCounterVec(
				prometheus.CounterOpts{}, []string{ResultLabelKey, NodePackingModeLabelKey},
			),
			k8s: &NodeDeletionOperatorMock{
				getPodsForDeletionOnNodeDrain: blockingWithCause,
			},
		}
		// With MaxDrainBlockRetries=1 the single blocked pass hits the retry limit
		// and gives up immediately.
		ok, err := sd.tryDrainNode(
			context.TODO(), luna.BinPackingMode, cordonedNodeUsage, nil, true, logger,
		)
		assert.False(t, ok)
		assert.Error(t, err)
		// The descriptive cause (not just the bare reason code) is surfaced.
		assert.Contains(t, err.Error(), causeErr.Error())
		assert.Contains(t, err.Error(), "blocking removal")
	})

	t.Run("resets_when_block_clears", func(t *testing.T) {
		sd := &ScaleDown{
			ScaleDownOptions: luna.ScaleDownOptions{MaxDrainBlockRetries: 3},
			drainBlockRetry:  &sync.Map{},
			nodesDrainedCounter: prometheus.NewCounterVec(
				prometheus.CounterOpts{}, []string{ResultLabelKey, NodePackingModeLabelKey},
			),
			podsEvictedCounter: prometheus.NewCounterVec(
				prometheus.CounterOpts{}, []string{ResultLabelKey, NodePackingModeLabelKey},
			),
			k8s: &NodeDeletionOperatorMock{
				getPodsForDeletionOnNodeDrain: blockingPods,
				drainNode: func(
					node *apiv1.Node,
					pods []*apiv1.Pod,
					daemonSetPods []*apiv1.Pod,
					evictInProgress bool,
					client kube_client.Interface,
				) (map[string]kubernetes.PodEvictionResult, error) {
					t.Errorf("doDrainNode should not be reached while a pod blocks the drain")
					return nil, nil
				},
			},
		}
		// One blocked pass increments the counter.
		ok, _ := sd.tryDrainNode(
			context.TODO(), luna.BinPackingMode, cordonedNodeUsage, nil, true, logger,
		)
		assert.False(t, ok)
		assert.Equal(t, 1, sd.drainBlockRetriesFor("node1"))

		// The block clears; doDrainNode is reached and the counter resets.
		sd.k8s = &NodeDeletionOperatorMock{
			getPodsForDeletionOnNodeDrain: noBlockingPods,
			drainNode:                     drainNode,
		}
		ok, err := sd.tryDrainNode(
			context.TODO(), luna.BinPackingMode, cordonedNodeUsage, nil, true, logger,
		)
		assert.NoError(t, err)
		assert.True(t, ok)
		assert.True(t, drainCalled)
		assert.Equal(t, 0, sd.drainBlockRetriesFor("node1"))
	})

	t.Run("uses_default_when_option_unset", func(t *testing.T) {
		sd := &ScaleDown{
			ScaleDownOptions: luna.ScaleDownOptions{},
			drainBlockRetry:  &sync.Map{},
			nodesDrainedCounter: prometheus.NewCounterVec(
				prometheus.CounterOpts{}, []string{ResultLabelKey, NodePackingModeLabelKey},
			),
			podsEvictedCounter: prometheus.NewCounterVec(
				prometheus.CounterOpts{}, []string{ResultLabelKey, NodePackingModeLabelKey},
			),
			k8s: &NodeDeletionOperatorMock{
				getPodsForDeletionOnNodeDrain: blockingPods,
				drainNode: func(
					node *apiv1.Node,
					pods []*apiv1.Pod,
					daemonSetPods []*apiv1.Pod,
					evictInProgress bool,
					client kube_client.Interface,
				) (map[string]kubernetes.PodEvictionResult, error) {
					t.Errorf("doDrainNode should not be reached while a pod blocks the drain")
					return nil, nil
				},
			},
		}
		assert.Equal(t, defaultMaxDrainBlockRetries, sd.maxDrainBlockRetries())
		// Still returns nil error (retry) before the default limit is reached.
		ok, err := sd.tryDrainNode(
			context.TODO(), luna.BinPackingMode, cordonedNodeUsage, nil, true, logger,
		)
		assert.False(t, ok)
		assert.NoError(t, err)
	})

	t.Run(
		"in_progress_eviction_keeps_waiting_without_consuming_retries",
		func(t *testing.T) {
			inProgressPod := &apiv1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name:              "terminating-pod",
					UID:               "terminating-pod-uid",
					Labels:            map[string]string{kubernetes.PodManagedByKey: "luna"},
					DeletionTimestamp: &metav1.Time{Time: time.Now()},
				},
			}
			sd := &ScaleDown{
				ScaleDownOptions: luna.ScaleDownOptions{MaxDrainBlockRetries: 3},
				drainBlockRetry:  &sync.Map{},
				k8s: &NodeDeletionOperatorMock{
					getPodsForDeletionOnNodeDrain: blockingPods,
					drainNode: func(
						node *apiv1.Node,
						pods []*apiv1.Pod,
						daemonSetPods []*apiv1.Pod,
						evictInProgress bool,
						client kube_client.Interface,
					) (map[string]kubernetes.PodEvictionResult, error) {
						t.Errorf("doDrainNode should not be reached while a pod blocks the drain")
						return nil, nil
					},
				},
			}
			nodeUsage := &clusterstate.NodeUsage{
				Node: &apiv1.Node{
					ObjectMeta: metav1.ObjectMeta{Name: "node1"},
					Spec:       apiv1.NodeSpec{Unschedulable: true},
				},
				Pods: []*apiv1.Pod{inProgressPod},
			}
			// Even well past the retry limit, an in-flight eviction keeps the cordon
			// and never consumes a retry.
			for i := 0; i < 2*int(sd.maxDrainBlockRetries()); i++ {
				ok, err := sd.tryDrainNode(
					context.TODO(), luna.BinPackingMode, nodeUsage, nil, true, logger,
				)
				assert.False(t, ok)
				assert.NoError(t, err)
			}
			assert.Equal(t, 0, sd.drainBlockRetriesFor("node1"))
		})
}

func TestDeleteNodeBlockingPodGiveUp(t *testing.T) {
	blockingPod := &kubernetes.BlockingPod{
		Pod:    &apiv1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "blocked-pod"}},
		Reason: kubernetes.NotEnoughPdb,
	}
	blockingPods := func(
		podList []*apiv1.Pod,
		canBeEvicted func(*apiv1.Pod, []*apiv1.Pod) bool,
		hasPdbAssigned func(*apiv1.Pod) bool,
		skipNodesWithSystemPods bool,
		skipNodesWithLocalStorage bool,
		checkReferences bool,
		listers kubernetes.ListerRegistry,
		minReplica int32,
		currentTime time.Time,
	) ([]*apiv1.Pod, []*apiv1.Pod, *kubernetes.BlockingPod, error) {
		return nil, nil, blockingPod, nil
	}
	sd := &ScaleDown{
		ScaleDownOptions: luna.ScaleDownOptions{MaxDrainBlockRetries: 2},
		drainBlockRetry:  &sync.Map{},
		nodesDrainedCounter: prometheus.NewCounterVec(
			prometheus.CounterOpts{}, []string{ResultLabelKey, NodePackingModeLabelKey},
		),
		podsEvictedCounter: prometheus.NewCounterVec(
			prometheus.CounterOpts{}, []string{ResultLabelKey, NodePackingModeLabelKey},
		),
		nodesRemovedCounter: prometheus.NewCounterVec(
			prometheus.CounterOpts{}, []string{NodeStateLabelKey, NodePackingModeLabelKey},
		),
		k8s: &NodeDeletionOperatorMock{
			getPodsForDeletionOnNodeDrain: blockingPods,
			markToBeDeleted:               markToBeDeleted,
			cleanToBeDeleted:              cleanToBeDeleted,
			drainNode: func(
				node *apiv1.Node,
				pods []*apiv1.Pod,
				daemonSetPods []*apiv1.Pod,
				evictInProgress bool,
				client kube_client.Interface,
			) (map[string]kubernetes.PodEvictionResult, error) {
				t.Errorf("doDrainNode should not be reached while a pod blocks the drain")
				return nil, nil
			},
		},
	}
	nodeUsage := &clusterstate.NodeUsage{
		Node: &apiv1.Node{
			ObjectMeta: metav1.ObjectMeta{Name: "name"},
			Spec:       apiv1.NodeSpec{Unschedulable: true},
		},
		Pods: []*apiv1.Pod{
			{
				ObjectMeta: metav1.ObjectMeta{
					Name:   "stuck-pod",
					UID:    "stuck-pod-uid",
					Labels: map[string]string{kubernetes.PodManagedByKey: "luna"},
				},
			},
		},
	}
	logger := logger.NewLoggerForPackingMode(luna.BinPackingMode)

	// Pass 1: blocked but below the retry limit -> retried (drain incomplete).
	result := sd.deleteNode(
		context.TODO(), luna.BinPackingMode, nodeUsage, nil, true, logger,
	)
	assert.Equal(t, NodeDrainIncomplete, result.FailureReason)

	// Pass 2: retry limit reached -> given up, reported distinctly from a real
	// eviction error, and the node is uncordoned (dropCordon inferred from a
	// failure reason other than NodeDrainIncomplete).
	result = sd.deleteNode(
		context.TODO(), luna.BinPackingMode, nodeUsage, nil, true, logger,
	)
	assert.Equal(t, NodeDrainBlocked, result.FailureReason)
	assert.NotEqual(t, NodeDrainError, result.FailureReason)
	assert.False(t, result.WasDeletionSuccessful())
}

func TestIncrementDrainBlockRetryConcurrent(t *testing.T) {
	sd := &ScaleDown{drainBlockRetry: &sync.Map{}}
	const goroutines = 8
	const incs = 100
	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < incs; i++ {
				sd.incrementDrainBlockRetry("node1")
			}
		}()
	}
	wg.Wait()
	assert.Equal(t, goroutines*incs, sd.drainBlockRetriesFor("node1"))
}

// fakeListerRegistry implements kubernetes.ListerRegistry for tests that need a
// ScaleDown whose canFitPodInCluster path calls PVCLister/PVLister/SCLister.
// All listers are nil; the candidate/survivor pods used in the tests carry no
// PVC or affinity, so getPodZoneAffinityStorageAffinity short-circuits and the
// nil listers are never dereferenced.
type fakeListerRegistry struct{}

func (fakeListerRegistry) AllNodeLister() kubernetes.NodeLister           { return nil }
func (fakeListerRegistry) ReadyNodeLister() kubernetes.NodeLister         { return nil }
func (fakeListerRegistry) ScheduledPodLister() kubernetes.PodLister       { return nil }
func (fakeListerRegistry) UnschedulablePodLister() kubernetes.PodLister   { return nil }
func (fakeListerRegistry) SchedulingGatedPodLister() kubernetes.PodLister { return nil }
func (fakeListerRegistry) PodDisruptionBudgetLister() policyv1lister.PodDisruptionBudgetLister {
	return nil
}
func (fakeListerRegistry) DaemonSetLister() appsv1lister.DaemonSetLister { return nil }
func (fakeListerRegistry) ReplicationControllerLister() corev1lister.ReplicationControllerLister {
	return nil
}
func (fakeListerRegistry) JobLister() batchv1lister.JobLister                  { return nil }
func (fakeListerRegistry) ReplicaSetLister() appsv1lister.ReplicaSetLister     { return nil }
func (fakeListerRegistry) StatefulSetLister() appsv1lister.StatefulSetLister   { return nil }
func (fakeListerRegistry) PVCLister() corev1lister.PersistentVolumeClaimLister { return nil }
func (fakeListerRegistry) PVLister() corev1lister.PersistentVolumeLister       { return nil }
func (fakeListerRegistry) SCLister() storagev1lister.StorageClassLister        { return nil }

// TestFindUnneededNodesDoesNotMutateNodeUsageMap guards the fix where
// FindUnneededNodes runs its pod-evacuation simulation on a clone so the
// caller's live nodeUsageMap is not rewritten.
//
// The scenario mirrors a real malfunction: an underutilized bin-packing node N
// running pods P1/P2 is a scale-down candidate, and its pods can be evacuated
// to survivor node D. FindUnneededNodes runs canFitPodInCluster, which calls
// AddPod/DelPod to simulate moving P1/P2 off N onto D. Before the clone fix
// that mutation leaked into the shared map, so by the time the same scaleDown()
// call handed nodeUsageMap to TryScaleDown, node N's drain set had been
// stripped of P1/P2 - and deleteNode would terminate N with P1/P2 still
// running, orphaning them.
//
// With the fix, the caller's map must be untouched: N still hosts P1/P2 and D
// is still empty, even though the decision (N selected for scale-down) was made.
func TestFindUnneededNodesDoesNotMutateNodeUsageMap(t *testing.T) {
	appName := luna.BinPackingAppName("test")

	podNames := func(pods []*apiv1.Pod) []string {
		names := make([]string, 0, len(pods))
		for _, p := range pods {
			names = append(names, p.Name)
		}
		sort.Strings(names)
		return names
	}

	makeNode := func(name string) *apiv1.Node {
		return &apiv1.Node{
			ObjectMeta: metav1.ObjectMeta{
				Name:   name,
				Labels: map[string]string{luna.NodeManagedByKey: appName},
			},
			Status: apiv1.NodeStatus{
				Allocatable: apiv1.ResourceList{
					apiv1.ResourceCPU:              resource.MustParse("10"),
					apiv1.ResourceMemory:           resource.MustParse("10Gi"),
					apiv1.ResourcePods:             resource.MustParse("110"),
					apiv1.ResourceEphemeralStorage: resource.MustParse("10Gi"),
				},
			},
		}
	}
	makePod := func(name string) *apiv1.Pod {
		return &apiv1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:   name,
				UID:    types.UID(name),
				Labels: map[string]string{kubernetes.PodManagedByKey: appName},
			},
			Spec: apiv1.PodSpec{
				NodeName: "nodeN",
				Containers: []apiv1.Container{
					{
						Resources: apiv1.ResourceRequirements{
							Requests: apiv1.ResourceList{
								apiv1.ResourceCPU: resource.MustParse("1"),
							},
						},
					},
				},
			},
		}
	}

	// Node N: underutilized bin-packing candidate running P1 and P2.
	nodeN := makeNode("nodeN")
	usageN := clusterstate.NewNodeUsage(nodeN, "")
	p1 := makePod("p1")
	p2 := makePod("p2")
	usageN.AddPod(*p1)
	usageN.AddPod(*p2)

	// Node D: survivor destined to receive N's pods (empty, zone-needed so it
	// is not itself a scale-down candidate).
	nodeD := makeNode("nodeD")
	usageD := clusterstate.NewNodeUsage(nodeD, "")

	nodeUsageMap := map[string]*clusterstate.NodeUsage{
		"nodeN": usageN,
		"nodeD": usageD,
	}

	provider := &CloudProviderMock{
		isNodeNeededForZoneSpread: func(
			_ context.Context, node *apiv1.Node, _ []*apiv1.Node, _ uint,
		) bool {
			// Only nodeD must be kept for zone spread, so nodeN becomes a
			// LowUtilization removal candidate while nodeD is a destination.
			return node.Name == "nodeD"
		},
	}

	sd := &ScaleDown{
		ScaleDownOptions: luna.ScaleDownOptions{
			BinPackNodeUtilizationThreshold: 0.5,
		},
		ListerRegistry: fakeListerRegistry{},
		CloudProvider:  provider,
		appName:        appName,
		pdbManager:     NewPodDisruptionBudgetManager(&fakePDBLister{}, time.Minute),
		k8s: &NodeDeletionOperatorMock{
			getPodsForDeletionOnNodeDrain: func(
				podList []*apiv1.Pod,
				_ func(*apiv1.Pod, []*apiv1.Pod) bool,
				_ func(*apiv1.Pod) bool,
				_ bool,
				_ bool,
				_ bool,
				_ kubernetes.ListerRegistry,
				_ int32,
				_ time.Time,
			) ([]*apiv1.Pod, []*apiv1.Pod, *kubernetes.BlockingPod, error) {
				// Treat every Luna pod on the node as evictable (no blocking pod).
				// Return a copy: the drain-loop iterates this slice while
				// canFitPodInCluster's DelPod mutates nodeUsage.Pods' backing
				// array (slices.DeleteFunc nils cleared slots), which would
				// otherwise turn a later element into nil mid-iteration.
				return slices.Clone(podList), nil, nil, nil
			},
		},
	}

	beforeN := podNames(nodeUsageMap["nodeN"].Pods)

	reason, err := sd.FindUnneededNodes(
		context.TODO(), luna.BinPackingMode, time.Now(), nodeUsageMap, []string{},
	)
	require.NoError(t, err)

	// The decision must actually be made - N is selected for scale-down - which
	// proves the evacuation simulation (AddPod/DelPod) ran.
	assert.Equal(t, TerminationCause(LowUtilization), reason["nodeN"])
	assert.NotContains(t, reason, "nodeD")

	// The caller's map must remain intact: N still hosts P1 and P2, and D is
	// still empty. Before the clone fix, N's pods were stripped and D polluted.
	assert.Equal(t, beforeN, podNames(nodeUsageMap["nodeN"].Pods),
		"candidate node N lost its pods to the scale-down simulation")
	assert.Empty(t, usageD.Pods, "survivor node D was polluted by the simulation")
	assert.Empty(t, nodeUsageMap["nodeD"].Pods, "survivor node D's pod slice was mutated")
}

func TestDoDrainNode(t *testing.T) {
	node := &apiv1.Node{ObjectMeta: metav1.ObjectMeta{Name: "node1"}}
	logger := logger.NewLoggerForPackingMode(luna.BinPackingMode)

	newDrainCounter := func() *prometheus.CounterVec {
		return prometheus.NewCounterVec(
			prometheus.CounterOpts{},
			[]string{ResultLabelKey, NodePackingModeLabelKey},
		)
	}
	newEvictedCounter := func() *prometheus.CounterVec {
		return prometheus.NewCounterVec(
			prometheus.CounterOpts{},
			[]string{ResultLabelKey, NodePackingModeLabelKey},
		)
	}
	drainedCounterVal := func(counter *prometheus.CounterVec, result string) float64 {
		return testutil.ToFloat64(counter.With(
			map[string]string{
				ResultLabelKey:          result,
				NodePackingModeLabelKey: string(luna.BinPackingMode),
			},
		))
	}

	okPod := &apiv1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "ok"}}
	timedOutPod := &apiv1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "timed-out"}}

	testCases := []struct {
		name            string
		pods            []*apiv1.Pod
		evictionResults map[string]kubernetes.PodEvictionResult
		drainErr        error
		wantCompleted   bool
		wantDrainedRes  string
		wantPodsEvicted float64
	}{
		{
			name:            "all_evictions_succeed",
			pods:            []*apiv1.Pod{okPod},
			evictionResults: map[string]kubernetes.PodEvictionResult{"ok": {Pod: okPod}},
			wantCompleted:   true,
			wantDrainedRes:  ResultLabelValueSuccess,
			wantPodsEvicted: 1,
		},
		{
			name: "drain_succeeds_but_eviction_incomplete",
			pods: []*apiv1.Pod{okPod, timedOutPod},
			evictionResults: map[string]kubernetes.PodEvictionResult{
				"ok":        {Pod: okPod},
				"timed-out": {Pod: timedOutPod, TimedOut: true},
			},
			// DrainNode returned no error, yet one pod was not evicted. The
			// node drain must be reported as incomplete (regression for the
			// nodesDrainedCounter success-ahead-of-results bug).
			wantCompleted:   false,
			wantDrainedRes:  ResultLabelValueFailure,
			wantPodsEvicted: 1,
		},
		{
			name:            "drain_node_returns_error",
			pods:            []*apiv1.Pod{okPod},
			evictionResults: map[string]kubernetes.PodEvictionResult{"ok": {Pod: okPod}},
			drainErr:        errors.New("boom"),
			wantCompleted:   false,
			wantDrainedRes:  ResultLabelValueFailure,
			wantPodsEvicted: 0,
		},
		{
			name:            "no_pods_to_evict",
			evictionResults: map[string]kubernetes.PodEvictionResult{},
			wantCompleted:   true,
			wantDrainedRes:  ResultLabelValueSuccess,
			wantPodsEvicted: 0,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			drainedCounter := newDrainCounter()
			evictedCounter := newEvictedCounter()
			sd := &ScaleDown{
				nodesDrainedCounter: drainedCounter,
				podsEvictedCounter:  evictedCounter,
				k8s: &NodeDeletionOperatorMock{
					drainNode: func(
						node *apiv1.Node,
						pods []*apiv1.Pod,
						daemonSetPods []*apiv1.Pod,
						evictInProgress bool,
						client kube_client.Interface,
					) (map[string]kubernetes.PodEvictionResult, error) {
						return tc.evictionResults, tc.drainErr
					},
				},
			}

			completed, err := sd.doDrainNode(
				context.TODO(), luna.BinPackingMode, node, tc.pods, nil, false, logger,
			)
			assert.Equal(t, tc.wantCompleted, completed)
			if tc.drainErr != nil {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
			assert.Equal(t, float64(1), drainedCounterVal(drainedCounter, tc.wantDrainedRes),
				"expected exactly one drained counter event for %s", tc.wantDrainedRes)
			assert.Equal(t, tc.wantPodsEvicted,
				drainedCounterVal(evictedCounter, ResultLabelValueSuccess))
		})
	}
}
