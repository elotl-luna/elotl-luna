// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	policyv1lister "k8s.io/client-go/listers/policy/v1"
	"k8s.io/klog/v2"
)

type PodDisruptionBudgetSnapshot struct {
	pdb      *policyv1.PodDisruptionBudget
	selector labels.Selector
	// Number of pods evicted matching the PodDisruptionBudgetSnapshot
	evicted int32
}

// disruptedPodsStaleAfter mirrors the DisruptionController's 2-minute timer
// (see pkg/controller/disruption/disruption.go: DeletionTimeout). Entries
// older than this are effectively garbage and the controller will GC them.
const disruptedPodsStaleAfter = 2 * time.Minute

func NewPodDisruptionBudgetSnapshot(
	pdb *policyv1.PodDisruptionBudget,
) (*PodDisruptionBudgetSnapshot, error) {
	s, err := metav1.LabelSelectorAsSelector(pdb.Spec.Selector)
	if err != nil {
		klog.Errorf(
			"Unable to parse PodDisruptionBudget %s/%s selector %s: %s",
			pdb.Namespace,
			pdb.Name,
			pdb.Spec.Selector,
			err,
		)
		return nil, err
	}
	return &PodDisruptionBudgetSnapshot{
		pdb:      pdb,
		selector: s,
	}, nil
}

func (ps *PodDisruptionBudgetSnapshot) healthy() bool {
	var p = ps.pdb

	// 1. Controller has reconciled the current spec.
	if p.Status.ObservedGeneration < p.Generation {
		klog.V(3).Infof(
			"Stale PodDisruptionBudget %s/%s: observedGeneration=%d < generation=%d",
			p.Namespace,
			p.Name,
			p.Status.ObservedGeneration,
			p.Generation,
		)
		return false
	}

	// 2. No in-flight evictions the controller hasn't reconciled yet.
	now := time.Now()
	for podName, t := range p.Status.DisruptedPods {
		if now.Sub(t.Time) < disruptedPodsStaleAfter {
			klog.V(1).Infof(
				"In-flight eviction for PodDisruptionBudget %s/%s: pod %s was evicted at %s",
				p.Namespace,
				p.Name,
				podName,
				t.Format(time.RFC3339),
			)
			return false
		}
	}

	// 3. Controller is not in a failed sync state.
	for _, cond := range p.Status.Conditions {
		if cond.Type == policyv1.DisruptionAllowedCondition && cond.Reason == policyv1.SyncFailedReason {
			klog.Infof(
				"PodDisruptionBudget %s/%s DisruptionAllowed=SyncFailed: %s",
				p.Namespace,
				p.Name,
				cond.Message,
			)
			return false
		}
	}

	return true
}

func (ps *PodDisruptionBudgetSnapshot) matches(pod *corev1.Pod) bool {
	return (ps.pdb.Namespace == pod.Namespace &&
		ps.selector.Matches(labels.Set(pod.Labels)))
}

func (ps *PodDisruptionBudgetSnapshot) canBeEvicted(
	pod *corev1.Pod,
	pods []*corev1.Pod,
) bool {
	if !ps.healthy() {
		return false
	}

	if ps.matches(pod) {
		// How many pods matching the PodDisruptionBudget have been evicted.
		var evicted = ps.evicted
		for _, p := range pods {
			if ps.matches(p) {
				evicted += 1
				if ps.pdb.Status.DisruptionsAllowed < evicted {
					klog.V(4).Infof(
						"Cannot evict %s/%s because %s/%s DisruptionAllowed=%d",
						pod.Namespace,
						pod.Name,
						ps.pdb.Namespace,
						ps.pdb.Name,
						ps.pdb.Status.DisruptionsAllowed,
					)
					return false
				}
			}
		}
	}

	return true
}

// This function should only be called after canBeEvicted validated the pods
// can be evicted.
func (ps *PodDisruptionBudgetSnapshot) evictPods(pods []*corev1.Pod) {
	var p = ps.pdb

	for _, pod := range pods {
		if ps.matches(pod) {
			if p.Status.DisruptionsAllowed < ps.evicted+1 {
				// This shouldn't happen since canBeEvicted must be called before.
				klog.Errorf(
					"Bad pod eviction %s/%s because %s/%s DisruptionAllowed=%d < %d",
					pod.Namespace,
					pod.Name,
					p.Namespace,
					p.Name,
					p.Status.DisruptionsAllowed,
					ps.evicted+1,
				)
			} else {
				ps.evicted += 1
			}
		}
	}
}

// This object ensures we have "fresh" PDB objects when doing the scale-down.
// PDB usually get updated pretty fast, but because they are eventually
// consistent objects we need to be careful and ensure we give the kube
// controller enough time to update them.
type PodDisruptionBudgetManager struct {
	lister policyv1lister.PodDisruptionBudgetLister
	// Last time the list was refreshed
	timestamp time.Time
	// How long we should wait before refreshing the PDB list
	staleDuration time.Duration
	mutex         sync.RWMutex

	pdbs []*PodDisruptionBudgetSnapshot
}

func NewPodDisruptionBudgetManager(
	lister policyv1lister.PodDisruptionBudgetLister,
	staleDuration time.Duration,
) *PodDisruptionBudgetManager {
	return &PodDisruptionBudgetManager{
		lister:        lister,
		staleDuration: staleDuration,
	}
}

func (pdbm *PodDisruptionBudgetManager) refresh(now time.Time) error {
	pdbm.mutex.Lock()
	defer pdbm.mutex.Unlock()

	// Wait until we can update the pdb list
	var next = pdbm.timestamp.Add(pdbm.staleDuration)
	if now.Before(next) {
		klog.V(4).Infof(
			"PodDisruptionBudget list may be stale: %s",
			next.Sub(now),
		)
		return nil
	}

	var pdbs, err = pdbm.lister.List(labels.Everything())
	if err != nil {
		klog.Errorf("Unable to list PodDisruptionBudgets: %s", err)
		return err
	}

	pdbm.pdbs = make([]*PodDisruptionBudgetSnapshot, 0, len(pdbs))
	for _, p := range pdbs {
		var ps, err = NewPodDisruptionBudgetSnapshot(p)
		if err != nil {
			klog.Errorf(
				"Skipping invalid PodDisruptionBudget %s/%s: %s",
				p.Namespace,
				p.Name,
				err,
			)
			return err
		}
		pdbm.pdbs = append(pdbm.pdbs, ps)
	}
	pdbm.timestamp = now

	return nil
}

func (pdbm *PodDisruptionBudgetManager) Refresh() error {
	return pdbm.refresh(time.Now())
}

func (pdbm *PodDisruptionBudgetManager) CanBeEvicted(
	pod *corev1.Pod,
	pods []*corev1.Pod,
) bool {
	pdbm.mutex.RLock()
	defer pdbm.mutex.RUnlock()

	for i := range pdbm.pdbs {
		if !pdbm.pdbs[i].canBeEvicted(pod, pods) {
			return false
		}
	}
	return true
}

func (pdbm *PodDisruptionBudgetManager) EvictPods(pods []*corev1.Pod) {
	pdbm.mutex.Lock()
	defer pdbm.mutex.Unlock()

	for i := range pdbm.pdbs {
		pdbm.pdbs[i].evictPods(pods)
	}
	// Every eviction means that the PDB database in the control-plane may be
	// outdated.
	pdbm.timestamp = time.Now()
}

// Check if pod has an assigned PodDisruptionBudget
func (pdbm *PodDisruptionBudgetManager) HasPdbAssigned(pod *corev1.Pod) bool {
	pdbm.mutex.RLock()
	defer pdbm.mutex.RUnlock()

	for _, p := range pdbm.pdbs {
		if p.matches(pod) {
			return true
		}
	}
	return false
}
