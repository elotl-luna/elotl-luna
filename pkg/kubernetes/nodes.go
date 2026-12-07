/*
Copyright 2016 The Kubernetes Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package kubernetes

import (
	"context"
	"fmt"
	"slices"
	"time"

	apiv1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	kube_errors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	kube_client "k8s.io/client-go/kubernetes"
	klog "k8s.io/klog/v2"
)

type PodEvictionResult struct {
	Pod      *apiv1.Pod
	TimedOut bool
	Err      error
}

const (
	// MaxGracefulTerminationSec is maximum number of seconds scale down waits for pod graceful termination.
	MaxGracefulTerminationSec = apiv1.DefaultTerminationGracePeriodSeconds
	// MaxPodEvictionTime is the maximum time retries are issued for the evict API for a pod before giving up.
	MaxPodEvictionTime = 2 * time.Minute
	// EvictionRetryTime is the wait time between retries for failed pod eviction API calls.
	EvictionRetryTime = 10 * time.Second
	// PodEvictionHeadroom is the extra time to wait when a pod is ignoring SIGTERM and is killed with SIGKILL
	// after its graceful termination time has expired
	PodEvictionHeadroom = 30 * time.Second
)

// WasEvictionSuccessful tells if the pod was successfully evicted.
func (per PodEvictionResult) WasEvictionSuccessful() bool {
	return per.Err == nil && !per.TimedOut
}

func setDefaultEvictionResultsToTimedOut(pods []*apiv1.Pod) (evictionResults map[string]PodEvictionResult) {
	evictionResults = make(map[string]PodEvictionResult, len(pods))
	for _, pod := range pods {
		evictionResults[pod.Name] = PodEvictionResult{Pod: pod, TimedOut: true, Err: nil}
	}
	return
}

func evictPods(
	ctx context.Context,
	nodeName string,
	pods []*apiv1.Pod,
	daemonSetPods []*apiv1.Pod,
	client kube_client.Interface,
	maxPodEvictionTime time.Duration,
	waitBetweenRetries time.Duration,
) (evictionResults map[string]PodEvictionResult, err error) {
	evictionResults = setDefaultEvictionResultsToTimedOut(pods)
	retryUntil := time.Now().Add(maxPodEvictionTime)
	confirmations := make(chan PodEvictionResult, len(pods))
	daemonSetConfirmations := make(chan PodEvictionResult, len(daemonSetPods))
	for _, pod := range pods {
		go func(podToEvict apiv1.Pod) {
			confirmations <- EvictPod(
				ctx,
				podToEvict,
				false,
				client,
				retryUntil,
				waitBetweenRetries,
			)
		}(*pod)
	}

	// Perform eviction of daemonset. We don't want to raise an error if
	// daemonsetPod wasn't evicted properly.
	for _, daemonSetPod := range daemonSetPods {
		go func(podToEvict apiv1.Pod) {
			daemonSetConfirmations <- EvictPod(
				ctx,
				podToEvict,
				true,
				client,
				retryUntil,
				waitBetweenRetries,
			)
		}(*daemonSetPod)
	}

	podsEvictionCounter := 0
	for range len(pods) + len(daemonSetPods) {
		select {
		case evictionResult := <-confirmations:
			podsEvictionCounter++
			evictionResults[evictionResult.Pod.Name] = evictionResult
		case <-daemonSetConfirmations:
			// no-op
		case <-time.After(time.Until(retryUntil) + waitBetweenRetries):
			klog.Infof("Timeout while waiting for pods eviction creation")
			if podsEvictionCounter < len(pods) {
				// All pods initially had results with TimedOut set to true, so the ones
				// that didn't receive an actual result are correctly marked as timed out.
				err = fmt.Errorf(
					"failed to drain node %s: timeout when waiting for evictions creation",
					nodeName,
				)
				return
			}
		}
	}
	return
}

func updatePodEvictionResults(
	ctx context.Context,
	client kube_client.Interface,
	evictionResults map[string]PodEvictionResult,
	pods []*apiv1.Pod,
	nodeName string,
) map[string]PodEvictionResult {
	for _, pod := range pods {
		p, err := client.CoreV1().Pods(pod.Namespace).Get(ctx, pod.Name, metav1.GetOptions{})
		switch {
		case kube_errors.IsNotFound(err):
			// Pod was evicted
			evictionResults[pod.Name] = PodEvictionResult{Pod: pod, TimedOut: false, Err: nil}
		case err == nil && p != nil && p.Spec.NodeName == nodeName:
			evictionResults[pod.Name] = PodEvictionResult{Pod: pod, TimedOut: true, Err: nil}
		default:
			// There was an error querying the pod
			evictionResults[pod.Name] = PodEvictionResult{Pod: pod, TimedOut: true, Err: err}
		}
	}

	klog.Warningf("Failed to drain node %s: pod(s) remain after timeout", nodeName)
	return evictionResults
}

// Start node drain if !evictInProgress.  Sets evictionResults to eviction status of each pod in pods list,
// checked up to elapsed time maxDeletionPollTime (MaxGracefulTerminationSec+PodEvictionHeadroom) secs.
// Returns non-nil err if any eviction API call fails (->eviction disallowed) for any pod in pods list.
func DrainNode(
	ctx context.Context,
	node *apiv1.Node,
	pods []*apiv1.Pod,
	daemonSetPods []*apiv1.Pod,
	evictInProgress bool,
	client kube_client.Interface,
) (evictionResults map[string]PodEvictionResult, err error) {
	if !evictInProgress {
		klog.V(4).Infof("Starting eviction of %d pod(s) on node %s", len(pods), node.Name)
		evictionResults, err = evictPods(
			ctx,
			node.Name,
			pods,
			daemonSetPods,
			client,
			MaxPodEvictionTime,
			EvictionRetryTime,
		)
		if err != nil {
			return
		}

		evictionErrs := make([]error, 0)
		for _, result := range evictionResults {
			if !result.WasEvictionSuccessful() {
				evictionErrs = append(evictionErrs, result.Err)
			}
		}
		if len(evictionErrs) != 0 {
			return evictionResults, fmt.Errorf(
				"failed to drain node %s due to following errors: %v",
				node.Name,
				evictionErrs,
			)
		}
	} else {
		// If evictInProgress, then some pod evictions must have previously timed out.
		// Set default pod eviction results to timed out; loop below will update w/current status.
		klog.V(4).Infof("Eviction of node %s already in progress", node.Name)
		evictionResults = setDefaultEvictionResultsToTimedOut(pods)
	}

	// Check pods eviction status up to max time of MaxGracefulTerminationSec + PodEvictionHeadroom
	maxDeletionPollTime := time.Duration(MaxGracefulTerminationSec)*time.Second + PodEvictionHeadroom
	klog.V(4).Infof("Polling for pod deletion up to max duration of %v", maxDeletionPollTime)
	err = wait.PollUntilContextTimeout(
		ctx,
		5*time.Second,
		maxDeletionPollTime,
		true, /* immediate */
		func(ctx context.Context) (bool, error) {
			for _, pod := range pods {
				var p *apiv1.Pod
				p, err = client.CoreV1().Pods(pod.Namespace).Get(ctx, pod.Name, metav1.GetOptions{})
				if err == nil && p != nil && p.Spec.NodeName == node.Name {
					klog.V(4).Infof("Pod %s/%s not deleted yet.", pod.Namespace, pod.Name)
					return false, nil
				}
				if err != nil && !kube_errors.IsNotFound(err) {
					klog.Errorf("Failed to check pod %s/%s: %s", pod.Namespace, pod.Name, err)
					return false, err
				}
			}
			return true, nil
		},
	)
	if err == nil {
		return evictionResults, nil
	}

	// Evictions created successfully, but some pods may remain. Set evictionResults but do not return error from DrainNode.
	return updatePodEvictionResults(
		ctx,
		client,
		evictionResults,
		pods,
		node.Name,
	), nil
}

func EvictPod(
	ctx context.Context,
	podToEvict apiv1.Pod,
	isDaemonSetPod bool,
	client kube_client.Interface,
	retryUntil time.Time,
	waitBetweenRetries time.Duration,
) PodEvictionResult {
	maxTermination := int64(apiv1.DefaultTerminationGracePeriodSeconds)
	if podToEvict.Spec.TerminationGracePeriodSeconds != nil {
		maxTermination = *podToEvict.Spec.TerminationGracePeriodSeconds
	}

	var lastError error
	for first := true; first || time.Now().Before(retryUntil); time.Sleep(waitBetweenRetries) {
		first = false
		eviction := &policyv1.Eviction{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: podToEvict.Namespace,
				Name:      podToEvict.Name,
			},
			DeleteOptions: &metav1.DeleteOptions{
				GracePeriodSeconds: &maxTermination,
			},
		}
		lastError = client.CoreV1().Pods(podToEvict.Namespace).EvictV1(ctx, eviction)
		if lastError == nil || kube_errors.IsNotFound(lastError) {
			return PodEvictionResult{Pod: &podToEvict, TimedOut: false, Err: nil}
		}
	}
	if !isDaemonSetPod {
		klog.Errorf("Failed to create eviction object for pod %s/%s: %s", podToEvict.Namespace, podToEvict.Name, lastError)
	}
	return PodEvictionResult{Pod: &podToEvict, TimedOut: true, Err: fmt.Errorf(
		"failed to successful run API to evict pod %s/%s within allowed timeout (last error: %v)",
		podToEvict.Namespace, podToEvict.Name, lastError)}
}

func AddLabelToNode(
	ctx context.Context,
	client kube_client.Interface,
	node *apiv1.Node,
	key, value string,
) (*apiv1.Node, error) {
	// Don't patch node if label is already present
	if node.GetLabels()[key] == value {
		return node, nil
	}
	klog.V(3).Infof(
		"AddLabelToNode nodeName=%s key=%s value=%s",
		node.Name, key, value,
	)
	patch := fmt.Sprintf(`{"metadata":{"labels":{"%s": "%s"}}}`, key, value)
	return client.CoreV1().Nodes().Patch(
		ctx,
		node.Name,
		types.StrategicMergePatchType,
		[]byte(patch),
		metav1.PatchOptions{},
	)
}

func RemoveLabelFromNode(
	ctx context.Context,
	client kube_client.Interface,
	node *apiv1.Node,
	key string,
) (*apiv1.Node, error) {
	// Don't patch node if label is absent
	if _, ok := node.GetLabels()[key]; !ok {
		return node, nil
	}
	klog.V(3).Infof(
		"RemoveLabelFromNode nodeName=%s key=%s", node.Name, key,
	)
	patch := fmt.Sprintf(`{"metadata": {"labels": {"%s": null}}}`, key)
	return client.CoreV1().Nodes().Patch(
		ctx,
		node.Name,
		types.StrategicMergePatchType,
		[]byte(patch),
		metav1.PatchOptions{},
	)
}

func AddAnnotationToNode(
	ctx context.Context,
	client kube_client.Interface,
	node *apiv1.Node,
	key string,
	value string,
) (*apiv1.Node, error) {
	if node.GetAnnotations()[key] == value {
		return node, nil
	}
	klog.V(3).Infof(
		"AddAnnotationToNode nodeName=%s key=%s value=%s", node.Name, key, value)
	patch := fmt.Sprintf(`{"metadata": {"annotations": {"%s": "%s"}}}`, key, value)
	return client.CoreV1().Nodes().Patch(
		ctx,
		node.Name,
		types.StrategicMergePatchType,
		[]byte(patch),
		metav1.PatchOptions{},
	)
}

func AddFinalizerToNode(
	ctx context.Context,
	client kube_client.Interface,
	node *apiv1.Node,
	finalizer string,
) (*apiv1.Node, error) {
	if slices.Contains(node.Finalizers, finalizer) {
		return node, nil
	}
	klog.V(3).Infof(
		"AddFinalizerToNode nodeName=%s finalizer=%s", node.Name, finalizer)
	patch := fmt.Sprintf(`{"metadata": {"finalizers": ["%s"]}}`, finalizer)
	return client.CoreV1().Nodes().Patch(
		ctx,
		node.Name,
		types.StrategicMergePatchType,
		[]byte(patch),
		metav1.PatchOptions{},
	)
}

func RemoveFinalizerFromNode(
	ctx context.Context,
	client kube_client.Interface,
	node *apiv1.Node,
	finalizer string,
) (*apiv1.Node, error) {
	if !slices.Contains(node.Finalizers, finalizer) {
		return node, nil
	}
	klog.V(3).Infof(
		"RemoveFinalizerFromNode nodeName=%s finalizer=%s", node.Name, finalizer,
	)
	patch := fmt.Sprintf(
		`{"metadata": {"$deleteFromPrimitiveList/finalizers": ["%s"]}}`, finalizer,
	)
	return client.CoreV1().Nodes().Patch(
		ctx,
		node.Name,
		types.StrategicMergePatchType,
		[]byte(patch),
		metav1.PatchOptions{},
	)
}
