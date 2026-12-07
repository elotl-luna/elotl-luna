// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	policyv1lister "k8s.io/client-go/listers/policy/v1"
)

func TestPodDisruptionBudgetSnapshotHealthy(t *testing.T) {
	now := time.Now()

	tests := []struct {
		name     string
		pdb      *policyv1.PodDisruptionBudget
		expected bool
	}{
		{
			name: "healthy - fully reconciled with no disrupted pods and no conditions",
			pdb: &policyv1.PodDisruptionBudget{
				ObjectMeta: metav1.ObjectMeta{
					Generation: 5,
				},
				Status: policyv1.PodDisruptionBudgetStatus{
					ObservedGeneration: 5,
				},
			},
			expected: true,
		},
		{
			name: "healthy - stale disrupted pods are ignored",
			pdb: &policyv1.PodDisruptionBudget{
				ObjectMeta: metav1.ObjectMeta{
					Generation: 3,
				},
				Status: policyv1.PodDisruptionBudgetStatus{
					ObservedGeneration: 3,
					DisruptedPods: map[string]metav1.Time{
						"pod-1": {Time: now.Add(-3 * time.Minute)},
						"pod-2": {Time: now.Add(-5 * time.Minute)},
					},
				},
			},
			expected: true,
		},
		{
			name: "unhealthy - observed generation is stale",
			pdb: &policyv1.PodDisruptionBudget{
				ObjectMeta: metav1.ObjectMeta{
					Generation: 10,
				},
				Status: policyv1.PodDisruptionBudgetStatus{
					ObservedGeneration: 5,
				},
			},
			expected: false,
		},
		{
			name: "unhealthy - in-flight disrupted pod within 2 minutes",
			pdb: &policyv1.PodDisruptionBudget{
				ObjectMeta: metav1.ObjectMeta{
					Generation: 2,
				},
				Status: policyv1.PodDisruptionBudgetStatus{
					ObservedGeneration: 2,
					DisruptedPods: map[string]metav1.Time{
						"pod-1": {Time: now.Add(-30 * time.Second)},
					},
				},
			},
			expected: false,
		},
		{
			name: "unhealthy - mixed disrupted pods with one in-flight",
			pdb: &policyv1.PodDisruptionBudget{
				ObjectMeta: metav1.ObjectMeta{
					Generation: 4,
				},
				Status: policyv1.PodDisruptionBudgetStatus{
					ObservedGeneration: 4,
					DisruptedPods: map[string]metav1.Time{
						"pod-old": {Time: now.Add(-5 * time.Minute)},
						"pod-new": {Time: now.Add(-30 * time.Second)},
					},
				},
			},
			expected: false,
		},
		{
			name: "unhealthy - sync failed condition present",
			pdb: &policyv1.PodDisruptionBudget{
				ObjectMeta: metav1.ObjectMeta{
					Generation: 6,
				},
				Status: policyv1.PodDisruptionBudgetStatus{
					ObservedGeneration: 6,
					Conditions: []metav1.Condition{
						{
							Type:    policyv1.DisruptionAllowedCondition,
							Reason:  policyv1.SyncFailedReason,
							Message: "sync error",
						},
					},
				},
			},
			expected: false,
		},
		{
			name: "healthy - other condition types are ignored",
			pdb: &policyv1.PodDisruptionBudget{
				ObjectMeta: metav1.ObjectMeta{
					Generation: 7,
				},
				Status: policyv1.PodDisruptionBudgetStatus{
					ObservedGeneration: 7,
					Conditions: []metav1.Condition{
						{
							Type:   policyv1.DisruptionAllowedCondition,
							Reason: "SomeOtherReason",
						},
						{
							Type:   "OtherCondition",
							Reason: policyv1.SyncFailedReason,
						},
					},
				},
			},
			expected: true,
		},
		{
			name: "unhealthy - stale generation takes priority over other checks",
			pdb: &policyv1.PodDisruptionBudget{
				ObjectMeta: metav1.ObjectMeta{
					Generation: 8,
				},
				Status: policyv1.PodDisruptionBudgetStatus{
					ObservedGeneration: 3,
					DisruptedPods: map[string]metav1.Time{
						"pod-1": {Time: now.Add(-30 * time.Second)},
					},
					Conditions: []metav1.Condition{
						{
							Type:    policyv1.DisruptionAllowedCondition,
							Reason:  policyv1.SyncFailedReason,
							Message: "sync error",
						},
					},
				},
			},
			expected: false,
		},
		{
			name: "unhealthy - disrupted pod at exactly boundary is still in-flight",
			pdb: &policyv1.PodDisruptionBudget{
				ObjectMeta: metav1.ObjectMeta{
					Generation: 2,
				},
				Status: policyv1.PodDisruptionBudgetStatus{
					ObservedGeneration: 2,
					DisruptedPods: map[string]metav1.Time{
						"pod-1": {Time: now.Add(-disruptedPodsStaleAfter).Add(time.Second)},
					},
				},
			},
			expected: false,
		},
		{
			name: "healthy - disrupted pod exactly at stale boundary",
			pdb: &policyv1.PodDisruptionBudget{
				ObjectMeta: metav1.ObjectMeta{
					Generation: 2,
				},
				Status: policyv1.PodDisruptionBudgetStatus{
					ObservedGeneration: 2,
					DisruptedPods: map[string]metav1.Time{
						"pod-1": {Time: now.Add(-disruptedPodsStaleAfter)},
					},
				},
			},
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := metav1.LabelSelectorAsSelector(tt.pdb.Spec.Selector)
			ps := &PodDisruptionBudgetSnapshot{pdb: tt.pdb, selector: s}
			assert.Equal(t, tt.expected, ps.healthy())
		})
	}
}

func TestPodDisruptionBudgetSnapshotEvictPods(t *testing.T) {
	makeHealthyPDB := func(disruptionsAllowed int32) *policyv1.PodDisruptionBudget {
		return &policyv1.PodDisruptionBudget{
			ObjectMeta: metav1.ObjectMeta{
				Name:       "test-pdb",
				Namespace:  "default",
				Generation: 1,
			},
			Spec: policyv1.PodDisruptionBudgetSpec{
				Selector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"app": "matching"},
				},
			},
			Status: policyv1.PodDisruptionBudgetStatus{
				ObservedGeneration: 1,
				DisruptionsAllowed: disruptionsAllowed,
			},
		}
	}

	makePod := func(name, ns, app string) *corev1.Pod {
		return &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: ns,
				Labels:    map[string]string{"app": app},
			},
		}
	}

	tests := []struct {
		name            string
		ps              *PodDisruptionBudgetSnapshot
		pods            []*corev1.Pod
		expectedEvicted int32
	}{
		{
			name: "no pods to evict",
			ps: func() *PodDisruptionBudgetSnapshot {
				p := makeHealthyPDB(2)
				s, _ := metav1.LabelSelectorAsSelector(p.Spec.Selector)
				return &PodDisruptionBudgetSnapshot{pdb: p, selector: s}
			}(),
			pods:            nil,
			expectedEvicted: 0,
		},
		{
			name: "pod in different namespace is ignored",
			ps: func() *PodDisruptionBudgetSnapshot {
				p := makeHealthyPDB(2)
				s, _ := metav1.LabelSelectorAsSelector(p.Spec.Selector)
				return &PodDisruptionBudgetSnapshot{pdb: p, selector: s}
			}(),
			pods:            []*corev1.Pod{makePod("pod-1", "other-ns", "matching")},
			expectedEvicted: 0,
		},
		{
			name: "pod with non-matching labels is ignored",
			ps: func() *PodDisruptionBudgetSnapshot {
				p := makeHealthyPDB(2)
				s, _ := metav1.LabelSelectorAsSelector(p.Spec.Selector)
				return &PodDisruptionBudgetSnapshot{pdb: p, selector: s}
			}(),
			pods:            []*corev1.Pod{makePod("pod-1", "default", "non-matching")},
			expectedEvicted: 0,
		},
		{
			name: "single matching pod increments evicted",
			ps: func() *PodDisruptionBudgetSnapshot {
				p := makeHealthyPDB(2)
				s, _ := metav1.LabelSelectorAsSelector(p.Spec.Selector)
				return &PodDisruptionBudgetSnapshot{pdb: p, selector: s}
			}(),
			pods:            []*corev1.Pod{makePod("pod-1", "default", "matching")},
			expectedEvicted: 1,
		},
		{
			name: "multiple matching pods increment evicted by count",
			ps: func() *PodDisruptionBudgetSnapshot {
				p := makeHealthyPDB(2)
				s, _ := metav1.LabelSelectorAsSelector(p.Spec.Selector)
				return &PodDisruptionBudgetSnapshot{pdb: p, selector: s}
			}(),
			pods: []*corev1.Pod{
				makePod("pod-1", "default", "matching"),
				makePod("pod-2", "default", "matching"),
			},
			expectedEvicted: 2,
		},
		{
			name: "mixed matching and non-matching pods only counts matching",
			ps: func() *PodDisruptionBudgetSnapshot {
				p := makeHealthyPDB(2)
				s, _ := metav1.LabelSelectorAsSelector(p.Spec.Selector)
				return &PodDisruptionBudgetSnapshot{pdb: p, selector: s}
			}(),
			pods: []*corev1.Pod{
				makePod("pod-1", "default", "non-matching"),
				makePod("pod-2", "default", "matching"),
				makePod("pod-3", "other-ns", "matching"),
			},
			expectedEvicted: 1,
		},
		{
			name: "snapshot with prior evictions accumulates",
			ps: func() *PodDisruptionBudgetSnapshot {
				p := makeHealthyPDB(3)
				s, _ := metav1.LabelSelectorAsSelector(p.Spec.Selector)
				return &PodDisruptionBudgetSnapshot{pdb: p, selector: s, evicted: 1}
			}(),
			pods:            []*corev1.Pod{makePod("pod-1", "default", "matching")},
			expectedEvicted: 2,
		},
		{
			name: "multiple evictions accumulate correctly",
			ps: func() *PodDisruptionBudgetSnapshot {
				p := makeHealthyPDB(5)
				s, _ := metav1.LabelSelectorAsSelector(p.Spec.Selector)
				return &PodDisruptionBudgetSnapshot{pdb: p, selector: s, evicted: 2}
			}(),
			pods: []*corev1.Pod{
				makePod("pod-1", "default", "matching"),
				makePod("pod-2", "default", "matching"),
			},
			expectedEvicted: 4,
		},
		{
			name: "defensive - exceeds DisruptionsAllowed does not increment",
			ps: func() *PodDisruptionBudgetSnapshot {
				p := makeHealthyPDB(0)
				s, _ := metav1.LabelSelectorAsSelector(p.Spec.Selector)
				return &PodDisruptionBudgetSnapshot{pdb: p, selector: s}
			}(),
			pods:            []*corev1.Pod{makePod("pod-1", "default", "matching")},
			expectedEvicted: 0,
		},
		{
			name: "defensive - mixed with one exceeding limit only increments allowed",
			ps: func() *PodDisruptionBudgetSnapshot {
				p := makeHealthyPDB(1)
				s, _ := metav1.LabelSelectorAsSelector(p.Spec.Selector)
				return &PodDisruptionBudgetSnapshot{pdb: p, selector: s}
			}(),
			pods: []*corev1.Pod{
				makePod("pod-1", "default", "matching"),
				makePod("pod-2", "default", "matching"),
			},
			expectedEvicted: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.ps.evictPods(tt.pods)
			assert.Equal(t, tt.expectedEvicted, tt.ps.evicted)
		})
	}
}

func TestPodDisruptionBudgetSnapshotCanBeEvicted(t *testing.T) {
	makeHealthyPDB := func(disruptionsAllowed int32) *policyv1.PodDisruptionBudget {
		return &policyv1.PodDisruptionBudget{
			ObjectMeta: metav1.ObjectMeta{
				Name:       "test-pdb",
				Namespace:  "default",
				Generation: 1,
			},
			Spec: policyv1.PodDisruptionBudgetSpec{
				Selector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"app": "matching"},
				},
			},
			Status: policyv1.PodDisruptionBudgetStatus{
				ObservedGeneration: 1,
				DisruptionsAllowed: disruptionsAllowed,
			},
		}
	}

	makePod := func(name, ns, app string) *corev1.Pod {
		return &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: ns,
				Labels:    map[string]string{"app": app},
			},
		}
	}

	dummyNonMatchingPod := makePod("dummy", "default", "non-matching")

	tests := []struct {
		name     string
		ps       *PodDisruptionBudgetSnapshot
		pod      *corev1.Pod
		pods     []*corev1.Pod
		expected bool
	}{
		{
			name: "not healthy returns false",
			ps: func() *PodDisruptionBudgetSnapshot {
				p := makeHealthyPDB(1)
				p.Status.ObservedGeneration = 0
				s, _ := metav1.LabelSelectorAsSelector(p.Spec.Selector)
				return &PodDisruptionBudgetSnapshot{pdb: p, selector: s, evicted: 1}
			}(),
			pod:      dummyNonMatchingPod,
			pods:     nil,
			expected: false,
		},
		{
			name: "no pods to evict returns true",
			ps: func() *PodDisruptionBudgetSnapshot {
				p := makeHealthyPDB(1)
				s, _ := metav1.LabelSelectorAsSelector(p.Spec.Selector)
				return &PodDisruptionBudgetSnapshot{pdb: p, selector: s}
			}(),
			pod:      dummyNonMatchingPod,
			pods:     nil,
			expected: true,
		},
		{
			name: "pod in different namespace is ignored",
			ps: func() *PodDisruptionBudgetSnapshot {
				p := makeHealthyPDB(1)
				s, _ := metav1.LabelSelectorAsSelector(p.Spec.Selector)
				return &PodDisruptionBudgetSnapshot{pdb: p, selector: s}
			}(),
			pod: makePod("pod-1", "other-ns", "matching"),
			pods: []*corev1.Pod{
				makePod("pod-1", "other-ns", "matching"),
			},
			expected: true,
		},
		{
			name: "pod with non-matching labels is ignored",
			ps: func() *PodDisruptionBudgetSnapshot {
				p := makeHealthyPDB(1)
				s, _ := metav1.LabelSelectorAsSelector(p.Spec.Selector)
				return &PodDisruptionBudgetSnapshot{pdb: p, selector: s}
			}(),
			pod: makePod("pod-1", "default", "non-matching"),
			pods: []*corev1.Pod{
				makePod("pod-1", "default", "non-matching"),
			},
			expected: true,
		},
		{
			name: "matching pod with enough DisruptionsAllowed returns true",
			ps: func() *PodDisruptionBudgetSnapshot {
				p := makeHealthyPDB(1)
				s, _ := metav1.LabelSelectorAsSelector(p.Spec.Selector)
				return &PodDisruptionBudgetSnapshot{pdb: p, selector: s}
			}(),
			pod: makePod("pod-1", "default", "matching"),
			pods: []*corev1.Pod{
				makePod("pod-1", "default", "matching"),
			},
			expected: true,
		},
		{
			name: "matching pod exceeds DisruptionsAllowed returns false",
			ps: func() *PodDisruptionBudgetSnapshot {
				p := makeHealthyPDB(0)
				s, _ := metav1.LabelSelectorAsSelector(p.Spec.Selector)
				return &PodDisruptionBudgetSnapshot{pdb: p, selector: s}
			}(),
			pod: makePod("pod-1", "default", "matching"),
			pods: []*corev1.Pod{
				makePod("pod-1", "default", "matching"),
			},
			expected: false,
		},
		{
			name: "multiple matching pods within limit returns true",
			ps: func() *PodDisruptionBudgetSnapshot {
				p := makeHealthyPDB(2)
				s, _ := metav1.LabelSelectorAsSelector(p.Spec.Selector)
				return &PodDisruptionBudgetSnapshot{pdb: p, selector: s}
			}(),
			pod: makePod("pod-1", "default", "matching"),
			pods: []*corev1.Pod{
				makePod("pod-1", "default", "matching"),
				makePod("pod-2", "default", "matching"),
			},
			expected: true,
		},
		{
			name: "multiple matching pods exceed limit returns false",
			ps: func() *PodDisruptionBudgetSnapshot {
				p := makeHealthyPDB(1)
				s, _ := metav1.LabelSelectorAsSelector(p.Spec.Selector)
				return &PodDisruptionBudgetSnapshot{pdb: p, selector: s}
			}(),
			pod: makePod("pod-1", "default", "matching"),
			pods: []*corev1.Pod{
				makePod("pod-1", "default", "matching"),
				makePod("pod-2", "default", "matching"),
			},
			expected: false,
		},
		{
			name: "mixed matching and non-matching pods within limit returns true",
			ps: func() *PodDisruptionBudgetSnapshot {
				p := makeHealthyPDB(1)
				s, _ := metav1.LabelSelectorAsSelector(p.Spec.Selector)
				return &PodDisruptionBudgetSnapshot{pdb: p, selector: s}
			}(),
			pod: makePod("pod-2", "default", "matching"),
			pods: []*corev1.Pod{
				makePod("pod-1", "default", "non-matching"),
				makePod("pod-2", "default", "matching"),
				makePod("pod-3", "other-ns", "matching"),
			},
			expected: true,
		},
		{
			name: "mixed matching and non-matching pods exceed limit returns false",
			ps: func() *PodDisruptionBudgetSnapshot {
				p := makeHealthyPDB(1)
				s, _ := metav1.LabelSelectorAsSelector(p.Spec.Selector)
				return &PodDisruptionBudgetSnapshot{pdb: p, selector: s}
			}(),
			pod: makePod("pod-1", "default", "matching"),
			pods: []*corev1.Pod{
				makePod("pod-1", "default", "matching"),
				makePod("pod-2", "default", "non-matching"),
				makePod("pod-3", "default", "matching"),
			},
			expected: false,
		},
		{
			name: "snapshot with prior evictions within remaining limit returns true",
			ps: func() *PodDisruptionBudgetSnapshot {
				p := makeHealthyPDB(2)
				s, _ := metav1.LabelSelectorAsSelector(p.Spec.Selector)
				return &PodDisruptionBudgetSnapshot{pdb: p, selector: s, evicted: 1}
			}(),
			pod:      makePod("pod-1", "default", "matching"),
			pods:     []*corev1.Pod{makePod("pod-1", "default", "matching")},
			expected: true,
		},
		{
			name: "snapshot with prior evictions exceeding limit returns false",
			ps: func() *PodDisruptionBudgetSnapshot {
				p := makeHealthyPDB(1)
				s, _ := metav1.LabelSelectorAsSelector(p.Spec.Selector)
				return &PodDisruptionBudgetSnapshot{pdb: p, selector: s, evicted: 1}
			}(),
			pod:      makePod("pod-1", "default", "matching"),
			pods:     []*corev1.Pod{makePod("pod-1", "default", "matching")},
			expected: false,
		},
		{
			name: "exactly at limit then one more returns false",
			ps: func() *PodDisruptionBudgetSnapshot {
				p := makeHealthyPDB(2)
				s, _ := metav1.LabelSelectorAsSelector(p.Spec.Selector)
				return &PodDisruptionBudgetSnapshot{pdb: p, selector: s, evicted: 0}
			}(),
			pod: makePod("pod-1", "default", "matching"),
			pods: []*corev1.Pod{
				makePod("pod-1", "default", "matching"),
				makePod("pod-2", "default", "matching"),
				makePod("pod-3", "default", "matching"),
			},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := tt.ps.canBeEvicted(tt.pod, tt.pods)
			assert.Equal(t, tt.expected, result)
		})
	}
}

// fakePDBLister implements policyv1lister.PodDisruptionBudgetLister for testing.
type fakePDBLister struct {
	pdbs []*policyv1.PodDisruptionBudget
	err  error
}

func (f *fakePDBLister) List(selector labels.Selector) ([]*policyv1.PodDisruptionBudget, error) {
	return f.pdbs, f.err
}

func (f *fakePDBLister) PodDisruptionBudgets(
	namespace string,
) policyv1lister.PodDisruptionBudgetNamespaceLister {
	return nil
}

// satisfy PodDisruptionBudgetListerExpansion
func (f *fakePDBLister) GetPodPodDisruptionBudgets(
	pod *corev1.Pod,
) ([]*policyv1.PodDisruptionBudget, error) {
	return f.List(labels.Everything())
}

func TestPodDisruptionBudgetManagerRefresh(t *testing.T) {
	staleDuration := 30 * time.Second

	makeHealthyPDB := func(name, ns string) *policyv1.PodDisruptionBudget {
		return &policyv1.PodDisruptionBudget{
			ObjectMeta: metav1.ObjectMeta{
				Name:       name,
				Namespace:  ns,
				Generation: 1,
			},
			Status: policyv1.PodDisruptionBudgetStatus{
				ObservedGeneration: 1,
			},
		}
	}

	t.Run("returns true and populates snapshots on successful list", func(t *testing.T) {
		lister := &fakePDBLister{
			pdbs: []*policyv1.PodDisruptionBudget{
				makeHealthyPDB("pdb-1", "default"),
				makeHealthyPDB("pdb-2", "kube-system"),
			},
		}
		pdbm := NewPodDisruptionBudgetManager(lister, staleDuration)

		now := time.Now()
		result := pdbm.refresh(now)

		assert.NoError(t, result)
		require.Len(t, pdbm.pdbs, 2)
		assert.Equal(t, "pdb-1", pdbm.pdbs[0].pdb.Name)
		assert.Equal(t, "pdb-2", pdbm.pdbs[1].pdb.Name)
		assert.Equal(t, now, pdbm.timestamp)
	})

	t.Run("returns false and leaves pdbs unchanged when lister errors", func(t *testing.T) {
		err := errors.New("lister failure")
		lister := &fakePDBLister{
			err: err,
		}
		pdbm := NewPodDisruptionBudgetManager(lister, staleDuration)
		pdbm.pdbs = []*PodDisruptionBudgetSnapshot{
			func() *PodDisruptionBudgetSnapshot {
				p := makeHealthyPDB("existing", "default")
				s, _ := metav1.LabelSelectorAsSelector(p.Spec.Selector)
				return &PodDisruptionBudgetSnapshot{pdb: p, selector: s}
			}(),
		}
		before := pdbm.timestamp

		result := pdbm.Refresh()

		assert.ErrorIs(t, result, err)
		require.Len(t, pdbm.pdbs, 1)
		assert.Equal(t, "existing", pdbm.pdbs[0].pdb.Name)
		assert.Equal(t, before, pdbm.timestamp)
	})

	t.Run("returns false immediately when still within stale window", func(t *testing.T) {
		lister := &fakePDBLister{
			pdbs: []*policyv1.PodDisruptionBudget{makeHealthyPDB("should-not-be-listed", "default")},
		}
		pdbm := NewPodDisruptionBudgetManager(lister, staleDuration)
		now := time.Now()
		pdbm.timestamp = now

		result := pdbm.refresh(now.Add(10 * time.Second))

		assert.NoError(t, result)
		assert.Empty(t, pdbm.pdbs)
	})

	t.Run("returns true and refreshes after stale window expires", func(t *testing.T) {
		lister := &fakePDBLister{
			pdbs: []*policyv1.PodDisruptionBudget{makeHealthyPDB("refreshed", "ns")},
		}
		pdbm := NewPodDisruptionBudgetManager(lister, staleDuration)
		now := time.Now()
		pdbm.timestamp = now

		result := pdbm.refresh(now.Add(time.Minute))

		assert.NoError(t, result)
		require.Len(t, pdbm.pdbs, 1)
		assert.Equal(t, "refreshed", pdbm.pdbs[0].pdb.Name)
	})

	t.Run("stores empty list when no PDBs exist", func(t *testing.T) {
		lister := &fakePDBLister{pdbs: nil}
		pdbm := NewPodDisruptionBudgetManager(lister, staleDuration)

		result := pdbm.Refresh()

		assert.NoError(t, result)
		assert.Empty(t, pdbm.pdbs)
		assert.False(t, pdbm.timestamp.IsZero())
	})

	t.Run("skips invalid selector and keeps valid pdbs", func(t *testing.T) {
		badPDB := &policyv1.PodDisruptionBudget{
			ObjectMeta: metav1.ObjectMeta{
				Name:       "bad-pdb",
				Namespace:  "default",
				Generation: 1,
			},
			Spec: policyv1.PodDisruptionBudgetSpec{
				Selector: &metav1.LabelSelector{
					MatchExpressions: []metav1.LabelSelectorRequirement{
						{Key: "app", Operator: metav1.LabelSelectorOpNotIn, Values: []string{}},
					},
				},
			},
			Status: policyv1.PodDisruptionBudgetStatus{
				ObservedGeneration: 1,
			},
		}
		goodPDB := makeHealthyPDB("good-pdb", "default")
		lister := &fakePDBLister{pdbs: []*policyv1.PodDisruptionBudget{badPDB, goodPDB}}
		pdbm := NewPodDisruptionBudgetManager(lister, staleDuration)

		result := pdbm.Refresh()

		assert.Error(t, result)
		require.Len(t, pdbm.pdbs, 0)
		// Should be safe to call any method without a nil panic
		assert.True(t, pdbm.CanBeEvicted(nil, nil))
	})
}

func TestPodDisruptionBudgetManagerCanBeEvictedAndEvictPods(t *testing.T) {
	staleDuration := 1 * time.Second

	makePDB := func(allowed int32) *policyv1.PodDisruptionBudget {
		return &policyv1.PodDisruptionBudget{
			ObjectMeta: metav1.ObjectMeta{
				Name:       "etcd-lockserver-hzdb-topo",
				Namespace:  "default",
				Generation: 1,
			},
			Spec: policyv1.PodDisruptionBudgetSpec{
				Selector: &metav1.LabelSelector{
					MatchLabels: map[string]string{
						"etcd.psdb.co/lockserver": "hzdb-topo",
					},
				},
			},
			Status: policyv1.PodDisruptionBudgetStatus{
				ObservedGeneration: 1,
				DisruptionsAllowed: allowed,
			},
		}
	}

	makePod := func(name string) *corev1.Pod {
		return &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: "default",
				Labels: map[string]string{
					"etcd.psdb.co/lockserver": "hzdb-topo",
				},
			},
		}
	}

	lister := &fakePDBLister{pdbs: []*policyv1.PodDisruptionBudget{makePDB(1)}}
	pdbm := NewPodDisruptionBudgetManager(lister, staleDuration)
	pdbm.timestamp = time.Now().Add(-staleDuration)

	assert.NoError(t, pdbm.Refresh())
	pod1 := makePod("hzdb-topo-1")
	assert.True(t, pdbm.CanBeEvicted(pod1, []*corev1.Pod{pod1}))
	pdbm.EvictPods([]*corev1.Pod{pod1})
	pod2 := makePod("hzdb-topo-2")
	assert.False(t, pdbm.CanBeEvicted(pod2, []*corev1.Pod{pod2}))
}

func TestPodDisruptionBudgetManagerHasPdbAssigned(t *testing.T) {
	makePDB := func(name, ns string, selector map[string]string) *policyv1.PodDisruptionBudget {
		return &policyv1.PodDisruptionBudget{
			ObjectMeta: metav1.ObjectMeta{
				Name:       name,
				Namespace:  ns,
				Generation: 1,
			},
			Spec: policyv1.PodDisruptionBudgetSpec{
				Selector: &metav1.LabelSelector{
					MatchLabels: selector,
				},
			},
			Status: policyv1.PodDisruptionBudgetStatus{
				ObservedGeneration: 1,
			},
		}
	}

	makePod := func(name, ns string, labels map[string]string) *corev1.Pod {
		return &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: ns,
				Labels:    labels,
			},
		}
	}

	selector := map[string]string{"app": "test"}

	tests := []struct {
		name     string
		pdbs     []*policyv1.PodDisruptionBudget
		pod      *corev1.Pod
		expected bool
	}{
		{
			name:     "no pdbs returns false",
			pdbs:     nil,
			pod:      makePod("pod-1", "default", selector),
			expected: false,
		},
		{
			name: "pod in different namespace returns false",
			pdbs: []*policyv1.PodDisruptionBudget{
				makePDB("pdb-1", "other-ns", selector),
			},
			pod:      makePod("pod-1", "default", selector),
			expected: false,
		},
		{
			name: "pod with non-matching labels returns false",
			pdbs: []*policyv1.PodDisruptionBudget{
				makePDB("pdb-1", "default", selector),
			},
			pod:      makePod("pod-1", "default", map[string]string{"app": "other"}),
			expected: false,
		},
		{
			name: "pod with matching namespace and labels returns true",
			pdbs: []*policyv1.PodDisruptionBudget{
				makePDB("pdb-1", "default", selector),
			},
			pod:      makePod("pod-1", "default", selector),
			expected: true,
		},
		{
			name: "multiple pdbs with one matching returns true",
			pdbs: []*policyv1.PodDisruptionBudget{
				makePDB("pdb-1", "default", map[string]string{"app": "other"}),
				makePDB("pdb-2", "default", selector),
			},
			pod:      makePod("pod-1", "default", selector),
			expected: true,
		},
		{
			name: "multiple pdbs none matching returns false",
			pdbs: []*policyv1.PodDisruptionBudget{
				makePDB("pdb-1", "default", map[string]string{"app": "other"}),
				makePDB("pdb-2", "other-ns", selector),
			},
			pod:      makePod("pod-1", "default", selector),
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lister := &fakePDBLister{pdbs: tt.pdbs}
			pdbm := NewPodDisruptionBudgetManager(lister, 1*time.Second)
			pdbm.timestamp = time.Now().Add(-2 * time.Second)
			assert.NoError(t, pdbm.Refresh())
			assert.Equal(t, tt.expected, pdbm.HasPdbAssigned(tt.pod))
		})
	}
}
