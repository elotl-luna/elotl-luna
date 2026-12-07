// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"context"
	"sync/atomic"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/leaderelection"
	"k8s.io/client-go/tools/leaderelection/resourcelock"
	"k8s.io/klog/v2"
)

func RunWithLeaderElection(
	ctx context.Context,
	cancel context.CancelFunc,
	run func(context.Context) error,
	client *kubernetes.Clientset,
	namespace string,
	podName string,
	leaseName string,
	leaseDuration time.Duration,
	renewDeadline time.Duration,
	retryPeriod time.Duration,
) error {
	var (
		leading          atomic.Bool
		onStartedLeading = func(ctx context.Context) {
			klog.Infof("Started leading (%s)", podName)
			leading.Store(true)
			var err = run(ctx)
			if err != nil {
				klog.Errorf("Run loop errored: %s", err)
			} else {
				klog.Infof("Run loop finished: releasing the lease.")
			}
			// Cancel the context to release the lease immediatly
			cancel()
		}
		onStoppedLeading = func() {
			klog.Infof("Leader stopped leading...")
			if leading.Load() {
				klog.Infof("Luna instance lost leadership: stopping the run loop.")
				// We lost the lead. Terminate the run loop.
				cancel()
			}
		}
		onNewLeader = func(id string) {
			// If we didn't get the lead, log who go it.
			if id != podName {
				klog.Infof("New leader elected: %s", id)
			}
		}
		config = leaderelection.LeaderElectionConfig{
			Lock: &resourcelock.LeaseLock{
				LeaseMeta: metav1.ObjectMeta{
					Name:      leaseName,
					Namespace: namespace,
				},
				Client: client.CoordinationV1(),
				LockConfig: resourcelock.ResourceLockConfig{
					Identity: podName,
				},
			},
			ReleaseOnCancel: true,
			LeaseDuration:   leaseDuration,
			RenewDeadline:   renewDeadline,
			RetryPeriod:     retryPeriod,
			Callbacks: leaderelection.LeaderCallbacks{
				OnStartedLeading: onStartedLeading,
				OnStoppedLeading: onStoppedLeading,
				OnNewLeader:      onNewLeader,
			},
		}
	)

	leaderelection.RunOrDie(ctx, config)

	return ctx.Err()
}
