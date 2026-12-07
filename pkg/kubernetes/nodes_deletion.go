// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"context"
	"time"

	apiv1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kube_client "k8s.io/client-go/kubernetes"
)

type NodeDeletionOperator interface {
	DrainNode(
		ctx context.Context,
		node *apiv1.Node,
		pods []*apiv1.Pod,
		daemonSetPods []*apiv1.Pod,
		evictInProgress bool,
		client kube_client.Interface,
	) (evictionResults map[string]PodEvictionResult, err error)
	GetPodsForDeletionOnNodeDrain(
		podList []*apiv1.Pod,
		canBeEvicted func(*apiv1.Pod, []*apiv1.Pod) bool,
		hasPdbAssigned func(*apiv1.Pod) bool,
		skipNodesWithSystemPods bool,
		skipNodesWithLocalStorage bool,
		checkReferences bool, // Setting this to true requires client to be not-null.
		listers ListerRegistry,
		minReplica int32,
		currentTime time.Time,
	) (
		pods []*apiv1.Pod,
		daemonSetPods []*apiv1.Pod,
		blockingPod *BlockingPod,
		err error,
	)
	MarkToBeDeleted(
		ctx context.Context,
		node apiv1.Node,
		client kube_client.Interface,
		cordonNode bool,
	) error
	MarkToBeGracefullyDeleted(
		ctx context.Context,
		node apiv1.Node,
		client kube_client.Interface,
		cordonNode bool,
	) error
	HasToBeDeletedTaint(node apiv1.Node) bool
	GetToBeDeletedTime(node *apiv1.Node) (*time.Time, error)
	CleanToBeDeleted(
		ctx context.Context,
		node apiv1.Node,
		client kube_client.Interface,
		cordonNode bool,
	) (bool, error)
	DeleteNode(
		ctx context.Context,
		client kube_client.Interface,
		nodeName string,
	) error
}

type NodeDeletionOperatorKubernetes struct {
}

func (s *NodeDeletionOperatorKubernetes) DrainNode(
	ctx context.Context,
	node *apiv1.Node,
	pods []*apiv1.Pod,
	daemonSetPods []*apiv1.Pod,
	evictInProgress bool,
	client kube_client.Interface,
) (evictionResults map[string]PodEvictionResult, err error) {
	return DrainNode(ctx, node, pods, daemonSetPods, evictInProgress, client)
}

func (s *NodeDeletionOperatorKubernetes) GetPodsForDeletionOnNodeDrain(
	podList []*apiv1.Pod,
	canBeEvicted func(*apiv1.Pod, []*apiv1.Pod) bool,
	hasPdbAssigned func(*apiv1.Pod) bool,
	skipNodesWithSystemPods bool,
	skipNodesWithLocalStorage bool,
	checkReferences bool,
	listers ListerRegistry,
	minReplica int32,
	currentTime time.Time,
) (
	pods []*apiv1.Pod,
	daemonSetPods []*apiv1.Pod,
	blockingPod *BlockingPod,
	err error,
) {
	return GetPodsForDeletionOnNodeDrain(
		podList,
		canBeEvicted,
		hasPdbAssigned,
		skipNodesWithSystemPods,
		skipNodesWithLocalStorage,
		checkReferences,
		listers,
		minReplica,
		currentTime,
	)
}

func (s *NodeDeletionOperatorKubernetes) MarkToBeDeleted(
	ctx context.Context,
	node apiv1.Node,
	client kube_client.Interface,
	cordonNode bool,
) error {
	return MarkToBeDeleted(ctx, node, client, cordonNode)
}

func (s *NodeDeletionOperatorKubernetes) MarkToBeGracefullyDeleted(
	ctx context.Context,
	node apiv1.Node,
	client kube_client.Interface,
	cordonNode bool,
) error {
	return MarkToBeGracefullyDeleted(ctx, node, client, cordonNode)
}

func (s *NodeDeletionOperatorKubernetes) HasToBeDeletedTaint(node apiv1.Node) bool {
	return HasToBeDeletedTaint(node)
}

func (s *NodeDeletionOperatorKubernetes) GetToBeDeletedTime(node *apiv1.Node) (*time.Time, error) {
	return GetToBeDeletedTime(node)
}

func (s *NodeDeletionOperatorKubernetes) CleanToBeDeleted(
	ctx context.Context,
	node apiv1.Node,
	client kube_client.Interface,
	cordonNode bool,
) (bool, error) {
	return CleanToBeDeleted(ctx, node, client, cordonNode)
}

func (s *NodeDeletionOperatorKubernetes) DeleteNode(
	ctx context.Context,
	client kube_client.Interface,
	nodeName string,
) error {
	return client.CoreV1().Nodes().Delete(
		ctx,
		nodeName,
		metav1.DeleteOptions{},
	)
}
