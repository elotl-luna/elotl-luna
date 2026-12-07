// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"k8s.io/klog/v2"
)

var (
	errNodeInstanceProfileNotFound = errors.New(
		"no node instance profile found",
	)
	errNodeInstanceProfileInvalidRoleArn = errors.New(
		"invalid node instance profile role arn",
	)
)

func getNameFromInstanceProfileArn(arnString string) (string, error) {
	var a, err = arn.Parse(arnString)
	if err != nil {
		klog.Errorf("Unable to parse instance profile ARN: %s", arnString)
		return "", err
	}

	// For instance profile, resource format is "instance-profile"
	const prefix = "instance-profile/"
	if a.Service == "iam" && strings.HasPrefix(a.Resource, prefix) {
		return strings.TrimPrefix(a.Resource, prefix), nil
	}
	klog.Errorf("Invalid instance profile ARN: %s", arnString)
	return "", errNodeInstanceProfileInvalidRoleArn
}

func queryInstanceFromCluster(
	ctx context.Context,
	client AWSClient,
	clusterName string,
) (*ec2.DescribeInstancesOutput, error) {
	return client.DescribeInstances(
		ctx,
		&ec2.DescribeInstancesInput{
			Filters: []ec2types.Filter{
				{
					Name:   aws.String("instance-state-name"),
					Values: []string{"running"},
				},
				{
					Name: aws.String(
						fmt.Sprintf(
							"tag:kubernetes.io/cluster/%s",
							clusterName,
						)),
					Values: []string{"owned"},
				},
			},
		},
	)
}

// Return the node instance profile for the cluster `clusterName`.
// If there are multiple node instance profiles returns an error.
func queryNodeInstanceProfile(
	ctx context.Context,
	client AWSClient,
	clusterName string,
) (string, error) {
	var output, err = queryInstanceFromCluster(ctx, client, clusterName)
	if err != nil {
		klog.Errorf(
			"Unable to list instances in the cluster %s: %s",
			clusterName,
			err,
		)
		return "", err
	}

	if len(output.Reservations) < 1 {
		klog.Errorf(
			"No instance found for cluster %s.",
			clusterName,
		)
		return "", errNodeInstanceProfileNotFound
	}

	for _, reservation := range output.Reservations {
		for _, instance := range reservation.Instances {
			if instance.IamInstanceProfile == nil {
				klog.Infof(
					"No IAM instance profile for instance %s",
					*instance.InstanceId,
				)
				continue
			}
			if instance.IamInstanceProfile.Arn == nil {
				klog.Infof(
					"No IAM instance profile ARN for instance %s",
					*instance.InstanceId,
				)
				continue
			}
			var instanceProfile, err = getNameFromInstanceProfileArn(
				*instance.IamInstanceProfile.Arn,
			)
			if err != nil {
				klog.Errorf(
					"Unable to get instance profile from instance %s",
					*instance.InstanceId,
				)
				continue
			}
			return instanceProfile, nil
		}
	}
	klog.Errorf("No instance profile found")
	return "", errNodeInstanceProfileNotFound
}
