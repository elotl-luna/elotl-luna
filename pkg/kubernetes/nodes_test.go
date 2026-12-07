// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apiv1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	testclient "k8s.io/client-go/kubernetes/fake"
)

func fakeNode(name string) *apiv1.Node {
	return &apiv1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: name},
	}
}
func TestAddLabelToNode(t *testing.T) {
	node := fakeNode("nodeName")
	k8sClient := testclient.NewSimpleClientset(node)

	node, err := AddLabelToNode(context.TODO(), k8sClient, node, "my_label", "my_value")
	assert.Nil(t, err)
	assert.Equal(t, "my_value", node.Labels["my_label"])
}

func TestRemoveLabelFromNode(t *testing.T) {
	node := fakeNode("nodeName")
	node.Labels = map[string]string{"key": "value", "other": "other"}
	k8sClient := testclient.NewSimpleClientset(node)

	n, err := RemoveLabelFromNode(context.TODO(), k8sClient, node, "key")
	assert.Nil(t, err)
	assert.Equal(t, map[string]string{"other": "other"}, n.Labels)
}

func TestAddAnnotationToNode(t *testing.T) {
	node := fakeNode("nodeName")
	node.Annotations = map[string]string{"foo": "bar"}
	k8sClient := testclient.NewSimpleClientset(node)

	node, err := AddAnnotationToNode(context.TODO(), k8sClient, node, "key", "value")
	require.NoError(t, err)
	assert.Equal(
		t,
		map[string]string{"foo": "bar", "key": "value"},
		node.GetAnnotations(),
	)
}

func TestAddFinalizerToNode(t *testing.T) {
	node := fakeNode("nodeName")
	node.Finalizers = []string{"foo"}
	k8sClient := testclient.NewSimpleClientset(node)

	node, err := AddFinalizerToNode(context.TODO(), k8sClient, node, "bar")
	assert.Nil(t, err)
	assert.Equal(
		t,
		[]string{"bar", "foo"},
		node.Finalizers,
	)
}

func TestRemoveFinalizerFromNodeEmpty(t *testing.T) {
	node := fakeNode("nodeName")
	node.Finalizers = []string{}
	k8sClient := testclient.NewSimpleClientset(node)

	node, err := RemoveFinalizerFromNode(context.TODO(), k8sClient, node, "bar")
	assert.Nil(t, err)
	assert.Equal(t, []string{}, node.Finalizers)
}

func TestRemoveFinalizerFromNode(t *testing.T) {
	node := fakeNode("nodeName")
	node.Finalizers = []string{"foo", "bar", "baz"}
	k8sClient := testclient.NewSimpleClientset(node)

	node, err := RemoveFinalizerFromNode(context.TODO(), k8sClient, node, "bar")
	assert.Nil(t, err)
	assert.Equal(t, []string{"foo", "baz"}, node.Finalizers)
}
