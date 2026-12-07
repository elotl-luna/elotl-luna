// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/stretchr/testify/require"
)

var sampleInstanceProfileArn = "arn:aws:iam::123456789012:instance-profile/" +
	"sample-instance-profile"

func TestQueryNodeInstanceProfileSuccess(t *testing.T) {
	var client = &MockAWSClient{
		describeInstances: func(
			_ context.Context,
			_ *ec2.DescribeInstancesInput,
		) (*ec2.DescribeInstancesOutput, error) {
			return &ec2.DescribeInstancesOutput{
				Reservations: []types.Reservation{
					{
						Instances: []types.Instance{
							{
								InstanceId: aws.String("i-12345"),
								IamInstanceProfile: &types.IamInstanceProfile{
									Arn: aws.String(sampleInstanceProfileArn),
								},
							},
						},
					},
				},
			}, nil
		},
	}

	var result, err = queryNodeInstanceProfile(context.TODO(), client, "cluster")
	require.NoError(t, err)
	require.Equal(t, "sample-instance-profile", result)
}

func TestQueryNodeInstanceProfileNoInstance(t *testing.T) {
	var client = &MockAWSClient{
		describeInstances: func(
			_ context.Context,
			_ *ec2.DescribeInstancesInput,
		) (*ec2.DescribeInstancesOutput, error) {
			return &ec2.DescribeInstancesOutput{
				Reservations: []types.Reservation{},
			}, nil
		},
	}

	var result, err = queryNodeInstanceProfile(context.TODO(), client, "cluster")
	require.Equal(t, errNodeInstanceProfileNotFound, err)
	require.Equal(t, "", result)
}

func TestGetNameFromInstanceProfileArn(t *testing.T) {
	var r, err = getNameFromInstanceProfileArn("bad arn")
	require.Error(t, err)
	require.Equal(t, err.Error(), "arn: invalid prefix")
	require.Equal(t, "", r)

	r, err = getNameFromInstanceProfileArn(
		"arn:aws:iam:something/instance-profile-role",
	)
	require.Error(t, err)
	require.Equal(t, err.Error(), "arn: not enough sections")
	require.Equal(t, "", r)

	r, err = getNameFromInstanceProfileArn(sampleInstanceProfileArn)
	require.NoError(t, err)
	require.Equal(t, "sample-instance-profile", r)
}
