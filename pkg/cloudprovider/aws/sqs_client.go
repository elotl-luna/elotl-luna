// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"k8s.io/klog/v2"
)

type SqsClientInterface interface {
	ReceiveMessage(ctx context.Context) (*sqs.ReceiveMessageOutput, error)
	DeleteMessage(ctx context.Context, msgReceiptHandle string) error
}

type SqsClient struct {
	client              sqs.Client
	queueUrl            *string
	timeout             int
	maxNumberOfMessages int
}

func NewSqsClient(ctx context.Context, queueName string) (*SqsClient, error) {
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return nil, fmt.Errorf("unable to load SDK config, %v", err)
	}
	client := sqs.NewFromConfig(cfg)

	// Get URL of queue
	gQInput := &sqs.GetQueueUrlInput{
		QueueName: aws.String(queueName),
	}

	urlResult, err := client.GetQueueUrl(ctx, gQInput)
	if err != nil {
		klog.Warningf("Got an error getting the queue URL for queueName %s in region %s: %s", queueName, cfg.Region, err.Error())
		return nil, err
	}
	queueURL := urlResult.QueueUrl

	sqsClient := &SqsClient{
		client:              *client,
		queueUrl:            queueURL,
		timeout:             5,
		maxNumberOfMessages: 10,
	}
	return sqsClient, nil
}

func (sc *SqsClient) ReceiveMessage(ctx context.Context) (*sqs.ReceiveMessageOutput, error) {
	gMInput := &sqs.ReceiveMessageInput{
		MessageAttributeNames: []string{
			string(types.QueueAttributeNameAll),
			string(types.MessageSystemAttributeNameSentTimestamp),
		},
		QueueUrl:            sc.queueUrl,
		MaxNumberOfMessages: int32(sc.maxNumberOfMessages),
		VisibilityTimeout:   int32(sc.timeout),
	}

	msgResult, err := sc.client.ReceiveMessage(ctx, gMInput)
	if err != nil {
		return nil, err
	}
	return msgResult, nil
}

func (sc *SqsClient) DeleteMessage(ctx context.Context, msgReceiptHandle string) error {
	dMInput := &sqs.DeleteMessageInput{
		QueueUrl:      sc.queueUrl,
		ReceiptHandle: aws.String(msgReceiptHandle),
	}
	_, err := sc.client.DeleteMessage(ctx, dMInput)
	if err != nil {
		return err
	}
	return nil
}
