// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/kubernetes/fake"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	timestamp1 = `"2021-09-16T05:00:00Z"`
	timestamp2 = `"2021-09-16T10:00:00Z"`
)

var (
	beforeTimestamps  = time.Date(2021, 9, 15, 0, 0, 0, 0, time.UTC)
	betweenTimestamps = time.Date(2021, 9, 16, 8, 0, 0, 0, time.UTC)
	afterTimestamps   = time.Date(2021, 9, 17, 0, 0, 0, 0, time.UTC)
)

var exampleConfigMap = map[string][]byte{
	IdleNodeDeadlinesKey: []byte(
		fmt.Sprintf(`{"node1": %s, "node2": %s}`, timestamp1, timestamp2),
	),
	UnavailableNodeTypeDeadlinesKey: []byte(
		fmt.Sprintf(`{"type1": %s, "type2": %s}`, timestamp1, timestamp2),
	),
	UnavailableNodeTypesKey: []byte(
		fmt.Sprintf(`{"type1": {"reason": "xxx", "timestamp": %s}}`, timestamp1),
	),
	ScaleRequestsKey: []byte(`{}`),
}

func NewFakeStore(
	t *testing.T,
	configMap map[string][]byte,
) *Store {
	var store, err = NewStore(
		context.TODO(),
		"namespace",
		"name",
		fake.NewSimpleClientset(
			&corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "namespace", Name: "name",
				},
				BinaryData: configMap,
			},
		).CoreV1(),
	)
	require.NoError(t, err)
	return store
}

func TestStoreLoad(t *testing.T) {
	store := NewFakeStore(t, exampleConfigMap)
	assert.Equal(
		t, []string(nil), store.GetExpiredNodes(beforeTimestamps))
	assert.Equal(
		t, []string{"node1"}, store.GetExpiredNodes(betweenTimestamps))
	assert.ElementsMatch(
		t, []string{"node1", "node2"}, store.GetExpiredNodes(afterTimestamps))
	assert.Equal(
		t,
		map[string]unavailableNodeType{
			"type1": unavailableNodeType{
				Reason:    "xxx",
				Timestamp: time.Date(2021, time.September, 16, 5, 0, 0, 0, time.UTC),
			},
		},
		store.unavailableNodeTypes,
	)

	store.SetIdleNodesDeadline(
		map[string]time.Time{
			"node1": time.Date(2021, 9, 16, 20, 0, 0, 0, time.UTC),
			"node3": time.Date(2021, 9, 16, 20, 0, 0, 0, time.UTC),
		},
		map[string]TerminationCause{
			"node1": LowUtilization,
			"node3": TTLImmediateExpired,
		},
	)
	assert.Equal(
		t, []string(nil), store.GetExpiredNodes(beforeTimestamps))
	assert.Equal(
		t, []string{"node1"}, store.GetExpiredNodes(betweenTimestamps))
	assert.ElementsMatch(
		t, []string{"node1", "node3"}, store.GetExpiredNodes(afterTimestamps))
}

func TestStoreSave(t *testing.T) {
	store := NewFakeStore(t, map[string][]byte{})
	assert.Nil(t, store.Save())
	assert.Equal(
		t, []string(nil), store.GetExpiredNodes(afterTimestamps))

	store.SetIdleNodesDeadline(
		map[string]time.Time{
			"node1": time.Date(2021, 9, 16, 20, 0, 0, 0, time.UTC),
			"node3": time.Date(2021, 9, 16, 20, 0, 0, 0, time.UTC),
		},
		map[string]TerminationCause{
			"node1": CloudExternalDeletion,
			"node3": SpotTerminationEvent,
		},
	)
	store.MarkNodeTypeAsUnavailableUntil(
		"type1", "reason", time.Duration(time.Hour),
	)
	assert.Nil(t, store.Save())
}

func TestStoreUnavailableNodeType(t *testing.T) {
	store := NewFakeStore(t, exampleConfigMap)

	assert.Equal(
		t, []string(nil), store.GetExpiredNodes(beforeTimestamps))
	assert.Equal(
		t, []string{"node1"}, store.GetExpiredNodes(betweenTimestamps))
	assert.ElementsMatch(
		t, []string{"node1", "node2"}, store.GetExpiredNodes(afterTimestamps))

	store.SetIdleNodesDeadline(
		map[string]time.Time{
			"node1": time.Date(2021, 9, 16, 20, 0, 0, 0, time.UTC),
			"node3": time.Date(2021, 9, 16, 20, 0, 0, 0, time.UTC),
		},
		map[string]TerminationCause{
			"node1": LowUtilization,
			"node3": TTLGracefulExpired,
		},
	)
	assert.ElementsMatch(
		t, []string{"node1", "node3"}, store.GetExpiredNodes(afterTimestamps))

	var (
		called   = false
		callback = func(reason string) {
			called = true
			assert.Equal(t, "xxx", reason)
		}
	)
	assert.True(t, store.IsNodeTypeAvailable("type1", callback))
	assert.True(t, called)

	assert.Nil(t, store.Save())
}

func TestStoreScaleRequests(t *testing.T) {
	store := NewFakeStore(t, exampleConfigMap)

	values := store.GetScaleRequests()
	assert.Equal(t, map[string]*cloudprovider.ScaleRequest{}, values)

	scaleReq := cloudprovider.NewScaleRequest(
		42,
		cloudprovider.RequestStatusInProgress,
		110, /* max pods */
		nil, /* annotations */
	)
	scaleReq.Pods = []cloudprovider.PodReference{
		{Namespace: "namespace", Name: "pod1"},
		{Namespace: "namespace", Name: "pod2"},
	}
	values["pool name"] = scaleReq
	store.SetScaleRequests(values)
	assert.Nil(t, store.Save())
	newValues := store.GetScaleRequests()
	assert.Equal(t, values, newValues)
}

func TestStoreRead(t *testing.T) {
	reference := map[string][]byte{
		"foo": []byte(`{"foo": "foo"}`),
		"bar": []byte(`[1, 2, 3]`),
	}
	store := NewFakeStore(t, reference)
	result, err := store.read()
	assert.NoError(t, err)
	assert.Equal(t, reference, result)

	// New store should be created automatically
	store.name = "other configmap"
	result, err = store.read()
	assert.Nil(t, err)
	assert.Equal(t, map[string][]byte{}, result)
}

func TestStoreWrite(t *testing.T) {
	data := map[string][]byte{
		"foo": []byte(`{"foo": "bar"}`),
		"bar": []byte(`[1, 2, 3, 4]`),
	}
	store := NewFakeStore(t, data)

	err := store.write(data)
	if err != nil {
		t.Errorf("unable to write to store: %s", err)
	}

	result, err := store.read()
	if err != nil {
		t.Errorf("unable to read from store: %s", err)
	}
	assert.Equal(t, data, result)
}
