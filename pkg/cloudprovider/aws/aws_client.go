// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	ekstypes "github.com/aws/aws-sdk-go-v2/service/eks/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
)

type AWSClient interface {
	DescribeImage(
		ctx context.Context,
		imageId string,
		architecture ec2types.ArchitectureValues,
	) (*ec2.DescribeImagesOutput, error)
	DescribeCluster(ctx context.Context, clusterName string) (*eks.DescribeClusterOutput, error)
	DescribeInstanceStatus(ctx context.Context, instanceIDs []string) (*ec2.DescribeInstanceStatusOutput, error)
	DescribeSecurityGroups(ctx context.Context, filters []ec2types.Filter) (*ec2.DescribeSecurityGroupsOutput, error)
	RunInstances(ctx context.Context, input *ec2.RunInstancesInput) (*ec2.RunInstancesOutput, error)
	DescribeInstances(ctx context.Context, input *ec2.DescribeInstancesInput) (*ec2.DescribeInstancesOutput, error)
	TerminateInstance(ctx context.Context, instanceIDs []string) (*ec2.TerminateInstancesOutput, error)
	GetInstanceProfile(ctx context.Context, instanceProfileName string) (*iam.GetInstanceProfileOutput, error)
	DescribeInstanceTypes(ctx context.Context, filters []ec2types.Filter) ([]ec2types.InstanceTypeInfo, error)
	DescribeSubnets(ctx context.Context, subnetIds []string) ([]ec2types.Subnet, error)
	GetSsmParameter(ctx context.Context, path string) (string, error)
}

type awsClient struct {
	eksClient *eks.Client
	ec2Client *ec2.Client
	iamClient *iam.Client
	ssmClient *ssm.Client
	Region    string
}

func NewAWSClient(ctx context.Context, disablePqcCurves bool) (*awsClient, error) {
	var configOpts []func(*config.LoadOptions) error

	// Configure custom HTTP client with TLS settings if PQC curves should be disabled
	if disablePqcCurves {
		httpClient := &http.Client{
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{
					MinVersion: tls.VersionTLS12,
					CurvePreferences: []tls.CurveID{
						tls.X25519,
						tls.CurveP256,
						tls.CurveP384,
						tls.CurveP521,
					},
				},
			},
		}
		configOpts = append(configOpts, config.WithHTTPClient(httpClient))
	}

	cfg, err := config.LoadDefaultConfig(ctx, configOpts...)
	if err != nil {
		return nil, fmt.Errorf("unable to load SDK config: %w", err)
	}

	return &awsClient{
		eksClient: eks.NewFromConfig(cfg),
		ec2Client: ec2.NewFromConfig(cfg),
		iamClient: iam.NewFromConfig(cfg),
		ssmClient: ssm.NewFromConfig(cfg),
		Region:    cfg.Region,
	}, nil
}

func (ac *awsClient) DescribeImage(
	ctx context.Context,
	imageId string,
	architecture ec2types.ArchitectureValues,
) (*ec2.DescribeImagesOutput, error) {
	return ac.ec2Client.DescribeImages(ctx, &ec2.DescribeImagesInput{
		ImageIds: []string{imageId},
		Filters: []ec2types.Filter{
			{
				Name:   aws.String("architecture"),
				Values: []string{string(architecture)},
			},
			{
				Name:   aws.String("virtualization-type"),
				Values: []string{"hvm"},
			},
		},
	})
}

func (ac *awsClient) DescribeCluster(ctx context.Context, clusterName string) (*eks.DescribeClusterOutput, error) {
	return ac.eksClient.DescribeCluster(ctx, &eks.DescribeClusterInput{Name: aws.String(clusterName)})
}

func (ac *awsClient) DescribeInstanceStatus(ctx context.Context, instanceIDs []string) (*ec2.DescribeInstanceStatusOutput, error) {
	return ac.ec2Client.DescribeInstanceStatus(ctx, &ec2.DescribeInstanceStatusInput{
		IncludeAllInstances: aws.Bool(true),
		InstanceIds:         instanceIDs,
	})
}

func (ac *awsClient) DescribeSecurityGroups(ctx context.Context, filters []ec2types.Filter) (*ec2.DescribeSecurityGroupsOutput, error) {
	return ac.ec2Client.DescribeSecurityGroups(ctx, &ec2.DescribeSecurityGroupsInput{
		Filters: filters,
	})
}

func (ac *awsClient) RunInstances(ctx context.Context, input *ec2.RunInstancesInput) (*ec2.RunInstancesOutput, error) {
	return ac.ec2Client.RunInstances(ctx, input)

}

func (ac *awsClient) DescribeInstances(ctx context.Context, input *ec2.DescribeInstancesInput) (*ec2.DescribeInstancesOutput, error) {
	return ac.ec2Client.DescribeInstances(ctx, input)

}

func (ac *awsClient) TerminateInstance(ctx context.Context, instanceIDs []string) (*ec2.TerminateInstancesOutput, error) {
	return ac.ec2Client.TerminateInstances(
		ctx,
		&ec2.TerminateInstancesInput{
			InstanceIds: instanceIDs,
		},
	)
}

func (ac *awsClient) GetInstanceProfile(ctx context.Context, instanceProfileName string) (*iam.GetInstanceProfileOutput, error) {
	return ac.iamClient.GetInstanceProfile(
		ctx,
		&iam.GetInstanceProfileInput{
			InstanceProfileName: aws.String(instanceProfileName),
		},
	)
}

func (ac *awsClient) DescribeInstanceTypes(ctx context.Context, filters []ec2types.Filter) ([]ec2types.InstanceTypeInfo, error) {
	paginator := ec2.NewDescribeInstanceTypesPaginator(
		ac.ec2Client,
		&ec2.DescribeInstanceTypesInput{
			Filters: filters,
		},
	)

	var instanceTypes []ec2types.InstanceTypeInfo
	for paginator.HasMorePages() {
		result, err := paginator.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		instanceTypes = append(instanceTypes, result.InstanceTypes...)
	}

	return instanceTypes, nil
}

func (ac *awsClient) DescribeSubnets(ctx context.Context, subnetIds []string) ([]ec2types.Subnet, error) {
	result, err := ac.ec2Client.DescribeSubnets(ctx, &ec2.DescribeSubnetsInput{
		SubnetIds: subnetIds,
	})
	if err != nil {
		return nil, err
	}

	return result.Subnets, nil
}

func (c *awsClient) GetSsmParameter(ctx context.Context, path string) (string, error) {
	o, err := c.ssmClient.GetParameter(ctx, &ssm.GetParameterInput{Name: &path})
	if err != nil || o.Parameter == nil || o.Parameter.Value == nil {
		return "", err
	}
	return *o.Parameter.Value, nil
}

func (c *awsClient) ListNodeGroups(
	ctx context.Context, name string,
) ([]string, error) {
	var output, err = c.eksClient.ListNodegroups(
		ctx, &eks.ListNodegroupsInput{ClusterName: &name},
	)
	if err != nil {
		return nil, err
	}
	return output.Nodegroups, nil
}

func (c *awsClient) DescribeNodeGroup(
	ctx context.Context, clusterName, nodeGroupName string,
) (*ekstypes.Nodegroup, error) {
	var output, err = c.eksClient.DescribeNodegroup(
		ctx,
		&eks.DescribeNodegroupInput{
			ClusterName:   &clusterName,
			NodegroupName: &nodeGroupName,
		},
	)
	if err != nil {
		return nil, err
	}
	return output.Nodegroup, nil
}

func (c *awsClient) ListInstanceProfileNamesForRole(
	ctx context.Context, role string,
) ([]string, error) {
	var output, err = c.iamClient.ListInstanceProfilesForRole(
		ctx,
		&iam.ListInstanceProfilesForRoleInput{RoleName: &role},
	)
	if err != nil {
		return nil, err
	}
	var result = make([]string, len(output.InstanceProfiles))
	for i, profile := range output.InstanceProfiles {
		result[i] = *profile.InstanceProfileName
	}
	return result, nil
}
