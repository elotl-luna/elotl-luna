// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apiv1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes/fake"
	corelisters "k8s.io/client-go/listers/core/v1"
)

type mockedSqsClient struct {
	Resp sqs.ReceiveMessageOutput
}

func (m mockedSqsClient) ReceiveMessage(ctx context.Context) (*sqs.ReceiveMessageOutput, error) {
	return &m.Resp, nil
}

func (m mockedSqsClient) DeleteMessage(ctx context.Context, msgReceiptHandle string) error {
	return nil
}

// TODO: do not use hardcoded date
const message = `{
	"detail-type": "EC2 Spot Instance Interruption Warning",
	"time": "2070-01-01T00:00:00Z",
	"detail": {
	    "instance-id": "i-0b662ef9931388ba0",
	    "instance-action": "terminate"
	}
}`

func fakeClientSet(
	t *testing.T,
	ctx context.Context,
	nodes []*apiv1.Node,
) (*fake.Clientset, corelisters.NodeLister) {
	client := fake.NewSimpleClientset()
	informers := informers.NewSharedInformerFactory(client, 0)
	lister := informers.Core().V1().Nodes().Lister()
	for _, node := range nodes {
		_, err := client.CoreV1().Nodes().Create(ctx, node, metav1.CreateOptions{})
		require.NoError(t, err)
	}
	informers.Start(ctx.Done())
	informers.WaitForCacheSync(ctx.Done())

	return client, lister
}

func TestRun(t *testing.T) {
	ctx := context.TODO()
	clientSet, lister := fakeClientSet(
		t,
		ctx,
		[]*apiv1.Node{
			{
				ObjectMeta: metav1.ObjectMeta{Name: "nodeName"},
				Spec: apiv1.NodeSpec{
					ProviderID: "aws:///us-east-1b/i-0b662ef9931388ba0",
				},
			},
		},
	)
	handler := SpotTerminationHandler{
		ctx: ctx,
		client: mockedSqsClient{
			Resp: sqs.ReceiveMessageOutput{
				Messages: []types.Message{
					{
						Body:          aws.String(message),
						ReceiptHandle: aws.String("AQEBdFvUW==="),
					},
				},
			},
		},
		nodeLister: lister,
		k8sClient:  clientSet,
	}
	handler.RunOnce()
	err := wait.PollUntilContextTimeout(
		context.TODO(),
		100*time.Millisecond,
		3*time.Second,
		true,
		func(_ context.Context) (bool, error) {
			node, err := clientSet.CoreV1().Nodes().Get(ctx, "nodeName", metav1.GetOptions{})
			if err != nil {
				return false, err
			}
			return node.Labels[SpotEventKey] == "termination", nil
		},
	)
	assert.NoError(t, err)
}

func TestGetNodesByInstanceIds(t *testing.T) {
	ctx := context.TODO()
	clientSet, lister := fakeClientSet(
		t,
		ctx,
		[]*apiv1.Node{
			{
				ObjectMeta: metav1.ObjectMeta{Name: "node1"},
				Spec: apiv1.NodeSpec{
					ProviderID: "aws:///us-east-1b/i-03b2ba11e8d0c987a",
				},
			},
			{
				ObjectMeta: metav1.ObjectMeta{Name: "node2"},
				Spec: apiv1.NodeSpec{
					ProviderID: "aws:///us-east-1b/i-03b2ba11e8d0c123a",
				},
			},
		},
	)
	handler := SpotTerminationHandler{
		nodeLister: lister,
		k8sClient:  clientSet,
	}
	nodes, err := handler.getNodesByInstanceIds([]string{"i-03b2ba11e8d0c987a", "no_node"})
	assert.Nil(t, err)
	assert.Equal(t, 1, len(nodes))
	assert.Equal(t, "aws:///us-east-1b/i-03b2ba11e8d0c987a", nodes[0].Spec.ProviderID)
}
