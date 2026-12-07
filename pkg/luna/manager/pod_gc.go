// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"context"
	"fmt"
	"time"

	"github.com/elotl-luna/elotl-luna/pkg/kubernetes"

	apiv1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	k8s "k8s.io/client-go/kubernetes"
	corelisters "k8s.io/client-go/listers/core/v1"
	"k8s.io/klog/v2"
)

type PodGC struct {
	client     *k8s.Clientset
	nodeLister corelisters.NodeLister
	podLister  corelisters.PodLister
}

const (
	minimumPodAge time.Duration = 300 * time.Second
)

func NewPodGC(
	client *k8s.Clientset, nodeLister corelisters.NodeLister, podLister corelisters.PodLister,
) *PodGC {
	return &PodGC{client: client, nodeLister: nodeLister, podLister: podLister}
}

func (d *PodGC) garbageCollectPod(ctx context.Context, pod *apiv1.Pod) error {
	propPolicy := metav1.DeletePropagationForeground
	if !pod.DeletionTimestamp.IsZero() {
		klog.Infof("Delete pending for pod %s in %s state on node %s; rerun delete w/background propagation",
			pod.Name, pod.Status.Phase, pod.Spec.NodeName)
		propPolicy = metav1.DeletePropagationBackground
	}
	var graceSecs int64 = 0
	deleteOptions := metav1.DeleteOptions{GracePeriodSeconds: &graceSecs, PropagationPolicy: &propPolicy}
	return d.client.CoreV1().Pods(pod.Namespace).Delete(ctx, pod.Name, deleteOptions)
}

// If pod has node name & node can be fetched, return false; else return true.
func (d *PodGC) isOrphanPod(pod *apiv1.Pod) bool {
	nodeName := pod.Spec.NodeName
	if len(nodeName) != 0 {
		_, err := d.nodeLister.Get(nodeName)
		if err == nil {
			return false
		}
		// else pod is associated w/offline node
	}
	return true
}

// Garbage collect the following categories of pods that can annoyingly persist in the K8s inventory:
// Daemonset pods not associated w/current cluster nodes, which got orphaned when their nodes were removed.
// Failed Pods w/reason NodeAffinity; kube scheduler saw NodeSelector label on node, but due to race, kubelet didn't.
func (d *PodGC) shouldGarbageCollectPod(pod *apiv1.Pod) bool {
	// If pod is an orphaned daemonset, should garbage collect
	if kubernetes.IsDaemonSetPod(pod) && d.isOrphanPod(pod) {
		klog.Infof("Will garbage collect orphan daemonset pod %s in %s state on node %s",
			pod.Name, pod.Status.Phase, pod.Spec.NodeName)
		return true
	}

	// If pod is in Failed NodeAffinity status, should garbage collect
	if pod.Status.Phase == apiv1.PodFailed && pod.Status.Reason == "NodeAffinity" {
		klog.Infof("Will garbage collect failed nodeaffinity pod %s in %s state on node %s",
			pod.Name, pod.Status.Phase, pod.Spec.NodeName)
		return true
	}
	return false
}

func (d *PodGC) RunOnce(ctx context.Context, currentTime time.Time) error {
	// List the pods
	allPods, err := d.podLister.List(labels.Everything())
	if err != nil {
		return fmt.Errorf("pod gc cannot list pods: %s", err)
	}

	for _, pod := range allPods {
		// If pod was recently created, skip
		podAge := currentTime.Sub(pod.CreationTimestamp.Time)
		if podAge < minimumPodAge {
			continue
		}

		if d.shouldGarbageCollectPod(pod) {
			err := d.garbageCollectPod(ctx, pod)
			if err != nil && !errors.IsNotFound(err) {
				klog.Warningf("error garbage collecting pod %s: err %s", pod.Name, err)
			}
		}
	}
	return nil
}
