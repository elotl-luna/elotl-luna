// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
)

const podRetryTimeout = 1 * time.Minute

func TestPodRetryCompleted(t *testing.T) {
	var timestamp = time.Date(2023, time.November, 20, 16, 20, 0, 0, time.UTC)
	var expectedTimeout = timestamp.Add(podRetryTimeout)
	var p = &PodRetry{
		maxRetry:     123,
		retryTimeout: podRetryTimeout,
		c:            make(chan time.Time),
		records:      make([]PodsRetryTimeout, 0),
		now:          func() time.Time { return timestamp },
	}
	go func() {
		ts := <-p.c
		require.Equal(t, expectedTimeout, ts)
	}()

	p.Completed(
		[]cloudprovider.PodReference{{Namespace: "ns", Name: "pod"}},
	)
	require.Equal(
		t,
		p.records,
		[]PodsRetryTimeout{
			{
				Timeout: expectedTimeout,
				Pods:    []cloudprovider.PodReference{{Namespace: "ns", Name: "pod"}},
			},
		},
	)
	require.Equal(
		t,
		p.Pods(),
		[]cloudprovider.PodReference{{Namespace: "ns", Name: "pod"}},
	)
}

func fakePodWithPhase(ns, name string, phase corev1.PodPhase) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "nginx", Image: "nginx"}}},
		Status:     corev1.PodStatus{Phase: phase},
	}
}

func TestPodRetryLoop(t *testing.T) {
	// Fake pods we’ll create with the fake client
	var (
		podGood       = fakePodWithPhase("ns", "good", corev1.PodRunning)
		podBad        = fakePodWithPhase("ns", "bad", corev1.PodPending)
		podBadTimeout = fakePodWithPhase("ns", "badto", corev1.PodPending)
	)
	podBadTimeout.SetAnnotations(map[string]string{
		"pod.elotl.co/retry-count": "1",
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	client := fake.NewSimpleClientset()
	// Create podLister
	informers := informers.NewSharedInformerFactory(client, 0)
	podLister := informers.Core().V1().Pods().Lister()
	informers.Start(ctx.Done())

	podClient := client.CoreV1()
	pods := []*corev1.Pod{podGood, podBad, podBadTimeout}
	// Create fixtures
	for _, pod := range pods {
		_, err := podClient.Pods("ns").Create(ctx, pod, metav1.CreateOptions{})
		if err != nil {
			t.Fatalf("Error creating pod %v: %v", pod, err)
		}
	}

	informers.WaitForCacheSync(ctx.Done())

	var podRetry = NewPodRetry(
		context.TODO(),
		1,
		1*time.Millisecond,
		podLister,
		podClient,
	)
	var timeout = 20 * time.Millisecond
	podRetry.retryTimeout = timeout
	var refs = []cloudprovider.PodReference{
		{Namespace: "ns", Name: "good"},
		{Namespace: "ns", Name: "bad"},
		{Namespace: "ns", Name: "badto"},
	}
	time.Sleep(timeout)

	podRetry.Completed(refs)
	time.Sleep(2 * timeout)

	// Records should be processed
	podRetry.mutex.Lock() // Avoid data race
	require.Equal(t, []PodsRetryTimeout{}, podRetry.records)
	podRetry.mutex.Unlock()

	// Pods should have the appropriate annotations
	var verifyPod = func(name string, annotations map[string]string) {
		var pod, err = podClient.Pods("ns").Get(context.TODO(), name, metav1.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, annotations, pod.GetAnnotations(), name)
	}
	verifyPod("good", map[string]string(nil))
	verifyPod("bad", map[string]string{"pod.elotl.co/retry-count": "1"})
	verifyPod(
		"badto",
		map[string]string{
			"pod.elotl.co/retry-count": "1",
			"pod.elotl.co/ignore":      "true",
		},
	)
}
