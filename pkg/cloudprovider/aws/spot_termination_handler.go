// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"encoding/json"
	"time"

	apiv1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/labels"
	k8s "k8s.io/client-go/kubernetes"
	corelisters "k8s.io/client-go/listers/core/v1"
	"k8s.io/klog/v2"

	"github.com/elotl-luna/elotl-luna/pkg/kubernetes"
	"github.com/elotl-luna/elotl-luna/pkg/labelkeys"
)

const (
	SpotEventKey           = labelkeys.NodePrefix + "spot-event"
	SpotEventKeyValue      = "termination"
	SpotTerminationMessage = "EC2 Spot Instance Interruption Warning"
)

type Detail struct {
	InstanceID string `json:"instance-id"`
}

type MessageBody struct {
	DetailType string    `json:"detail-type"`
	Detail     Detail    `json:"detail"`
	Time       time.Time `json:"time"`
}

type SpotTerminationHandler struct {
	ctx        context.Context
	client     SqsClientInterface
	nodeLister corelisters.NodeLister
	k8sClient  k8s.Interface
}

func NewSpotTerminationHandler(
	ctx context.Context,
	queueName string,
	nodeLister corelisters.NodeLister,
	k8sClient k8s.Interface,
) (*SpotTerminationHandler, error) {
	sqsClient, err := NewSqsClient(ctx, queueName)
	if err != nil {
		return nil, err
	}

	th := &SpotTerminationHandler{
		ctx:        ctx,
		client:     sqsClient,
		nodeLister: nodeLister,
		k8sClient:  k8sClient,
	}
	return th, nil
}

func (th *SpotTerminationHandler) RunOnce() {
	msgResult, err := th.client.ReceiveMessage(th.ctx)
	if err != nil {
		klog.Errorf("Error receiving messages from spot termination handler: %s", err)
		return
	} else if len(msgResult.Messages) == 0 {
		klog.V(3).Info("No new messages for spot termination handler")
		return
	}

	instanceIDs := make([]string, 0, len(msgResult.Messages))
	for _, msg := range msgResult.Messages {
		var output MessageBody
		err = json.Unmarshal([]byte(*msg.Body), &output)

		if err != nil {
			klog.Errorf("Cannot unmarshal message: %s", err)
			continue
		}

		if output.DetailType != SpotTerminationMessage {
			klog.V(1).Infof("Message about instance %s not supported, ignoring", output.Detail.InstanceID)
			continue
		}

		instanceIDs = append(instanceIDs, output.Detail.InstanceID)

		err = th.client.DeleteMessage(th.ctx, *msg.ReceiptHandle)
		if err != nil {
			klog.Infof("Could not remove sqs message %s", *msg.MessageId)
		}
	}

	if len(instanceIDs) == 0 {
		klog.V(2).Infof("No instances to be removed")
		return
	}

	nodes, err := th.getNodesByInstanceIds(instanceIDs)
	if err != nil {
		klog.Warningf("Error reading nodes: %s", err)
		return
	}

	for _, node := range nodes {
		_, err := kubernetes.AddLabelToNode(
			th.ctx,
			th.k8sClient,
			node,
			SpotEventKey,
			SpotEventKeyValue,
		)
		if err != nil {
			klog.Warningf("Error updating node %s: %s", node.Name, err)
			continue
		}
	}

}

func (th *SpotTerminationHandler) getNodesByInstanceIds(instanceIDs []string) ([]*apiv1.Node, error) {
	instanceIDsMap := make(map[string]struct{}, len(instanceIDs))
	for _, instance := range instanceIDs {
		instanceIDsMap[instance] = struct{}{}
	}

	allNodes, err := th.nodeLister.List(labels.Everything())
	if err != nil {
		return nil, err
	}
	var filteredNodes []*apiv1.Node
	for _, node := range allNodes {
		instanceID, err := extractInstanceId(node.Spec.ProviderID)
		if err != nil {
			klog.Errorf("Error extracting instance id: %s", err)
			continue
		}
		if _, ok := instanceIDsMap[instanceID]; ok {
			filteredNodes = append(filteredNodes, node)
		}
	}
	return filteredNodes, nil
}
