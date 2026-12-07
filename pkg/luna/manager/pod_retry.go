// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	coreapi "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	coretypes "k8s.io/client-go/kubernetes/typed/core/v1"
	corelisters "k8s.io/client-go/listers/core/v1"
	"k8s.io/klog/v2"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/elotl-luna/elotl-luna/pkg/luna"
)

type PodsRetryTimeout struct {
	Timeout time.Time
	Pods    []cloudprovider.PodReference
}

type PodRetry struct {
	// PodRetry runs its own goroutine, therefore we use a mutex to ensure the
	// processed pod list is consistent across goroutines.
	mutex sync.RWMutex

	// Notifies the goroutine that a new record came in
	c chan time.Time

	maxRetry     int
	retryTimeout time.Duration
	records      []PodsRetryTimeout

	// Used to mock time.Now in tests
	now func() time.Time
}

func NewPodRetry(
	ctx context.Context,
	maxRetry int,
	retryTimeout time.Duration,
	podLister corelisters.PodLister,
	coreClient coretypes.CoreV1Interface,
) *PodRetry {
	var p = &PodRetry{
		maxRetry:     maxRetry,
		retryTimeout: retryTimeout,
		c:            make(chan time.Time, 8),
		records:      make([]PodsRetryTimeout, 0),
		now:          time.Now,
	}
	go p.loop(ctx, podLister, coreClient)

	return p
}

// This method is called when the node associated with pods gets online.
// The call is from a goroutine separate from this object’s node.
func (p *PodRetry) Completed(pods []cloudprovider.PodReference) {
	var timeout = p.now().Add(p.retryTimeout)
	klog.V(3).Infof(
		"Request for pods %v completed, will check status at: %s",
		pods,
		timeout,
	)
	p.mutex.Lock()
	p.records = append(
		p.records,
		PodsRetryTimeout{
			Timeout: timeout,
			Pods:    pods,
		},
	)
	p.mutex.Unlock()
	p.c <- timeout
}

// List of pods currently waiting to be checked and potentially retried.
// We need to ignore those until they have timed out.
func (p *PodRetry) Pods() []cloudprovider.PodReference {
	p.mutex.RLock()
	// Copy pod list and return it to the goroutine
	var podCount int
	for _, record := range p.records {
		podCount += len(record.Pods)
	}
	var x = make([]cloudprovider.PodReference, podCount)
	var i = 0
	for _, record := range p.records {
		copy(x[i:], record.Pods)
		i += len(record.Pods)
	}
	p.mutex.RUnlock()
	return x
}

// If there’s no pod record, an empty loop will run every 24 hours
func defaultLoopTimeout(now time.Time) time.Time {
	return now.Add(24 * time.Hour)
}

func (p *PodRetry) empty() (isEmpty bool, firstRetryRecord PodsRetryTimeout) {
	p.mutex.RLock()
	defer p.mutex.RUnlock()
	isEmpty = len(p.records) == 0
	if !isEmpty {
		firstRetryRecord = p.records[0]
	}
	return
}

func (p *PodRetry) loop(
	ctx context.Context,
	podLister corelisters.PodLister,
	coreClient coretypes.CoreV1Interface,
) {
	var nextTimeout = defaultLoopTimeout(p.now())

	for {
		to := nextTimeout.Sub(p.now())
		if to < 0*time.Second {
			to = 0 * time.Second
		}
		klog.V(3).Infof("Next loop will run in %s", to)

		var timer = time.NewTimer(to)
		select {
		case t := <-p.c:
			// If we don’t have any record, use the timeout we just got as the next one.
			if t.Before(nextTimeout) {
				nextTimeout = t
			}
		case <-timer.C:
			var err error
			if nextTimeout, err = p.processCompletedPods(ctx, podLister, coreClient); err != nil {
				klog.Errorf("Unable to check processed pods status: %s", err)
			}
		}

		// Drain the timer so we dont leak resources
		timer.Stop()
	}
}

func (p *PodRetry) processCompletedPods(
	ctx context.Context,
	podLister corelisters.PodLister,
	coreClient coretypes.CoreV1Interface,
) (time.Time, error) {
	isEmpty, record := p.empty()
	if isEmpty {
		klog.V(3).Infof("No completed pod to process")
		return defaultLoopTimeout(p.now()), nil
	}

	klog.V(3).Infof("Checking retry status of pods: %v", record.Pods)
	for _, podRef := range record.Pods {
		klog.V(4).Infof("Before call to podLister with %s/%s", podRef.Namespace, podRef.Name)
		var pod, err = podLister.Pods(podRef.Namespace).Get(podRef.Name)
		klog.V(4).Infof("After call to podLister got pod=%v, err=%v", pod, err)
		switch {
		case pod == nil:
			klog.Infof("Skipping pod %s/%s: query returns nil pod", podRef.Namespace, podRef.Name)
		case err != nil:
			klog.Infof("Skipping pod %s/%s: query returns error %s", podRef.Namespace, podRef.Name, err)
		case pod.Status.Phase != coreapi.PodPending:
			klog.V(3).Infof("Skipping pod %s/%s: not pending", podRef.Namespace, podRef.Name)
		default:
			klog.V(3).Infof("Handling pod %s/%s: pending", podRef.Namespace, podRef.Name)
			if err := p.handlePendingPod(ctx, coreClient, pod); err != nil {
				klog.Errorf(
					"Unable to process pod %s/%s: %s", podRef.Namespace, podRef.Name, err,
				)
			}
		}
	}

	var nextTimeout time.Time
	p.mutex.Lock()
	p.records = p.records[1:]
	if len(p.records) > 0 {
		nextTimeout = p.records[0].Timeout
	} else {
		nextTimeout = defaultLoopTimeout(p.now())
	}
	p.mutex.Unlock()
	return nextTimeout, nil
}

func (p *PodRetry) handlePendingPod(
	ctx context.Context,
	coreClient coretypes.CoreV1Interface,
	pod *coreapi.Pod,
) error {
	klog.V(3).Infof("Pod %s/%s is still pending", pod.Namespace, pod.Name)
	// Retry pod
	var (
		annotations = pod.GetAnnotations()
		retryCount  int
	)
	if annotations == nil {
		annotations = make(map[string]string)
	}

	// Parse annotations[pod.elotl.co/retry-count] into an int
	if value, ok := annotations[luna.PodRetryCountKey]; ok {
		var err error
		retryCount, err = strconv.Atoi(value)
		if err != nil {
			// If we can’t parse retryCount, we just reset it to 0
			klog.Errorf(
				"Reset to 0. Unable to parse annotation %v from %s/%s: %s",
				value,
				pod.Namespace,
				pod.Name,
				err,
			)
		}
	}

	retryCount += 1
	if p.maxRetry >= 0 && retryCount > p.maxRetry {
		klog.Infof(
			"Pod %s/%s hit max retries (%d), marking it as failed with annotation '%s: true'",
			pod.Namespace,
			pod.Name,
			p.maxRetry,
			luna.PodIgnoreKey,
		)
		annotations[luna.PodIgnoreKey] = "true"
	} else {
		var denom string
		if p.maxRetry > 0 {
			denom = fmt.Sprintf("/%d", p.maxRetry)
		}

		klog.Infof(
			"Retrying pod %s/%s... %d%s",
			pod.Namespace,
			pod.Name,
			retryCount,
			denom,
		)
		annotations[luna.PodRetryCountKey] = strconv.Itoa(retryCount)
	}
	pod.SetAnnotations(annotations)
	_, err := coreClient.Pods(pod.Namespace).Update(ctx, pod, meta.UpdateOptions{})
	return err
}
