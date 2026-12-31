// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	ekstypes "github.com/aws/aws-sdk-go-v2/service/eks/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/smithy-go"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/patrickmn/go-cache"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type MockAWSClient struct {
	describeImage func(
		ctx context.Context,
		imageId string,
		architecture ec2types.ArchitectureValues,
	) (*ec2.DescribeImagesOutput, error)
	describeCluster        func(ctx context.Context, clusterName string) (*eks.DescribeClusterOutput, error)
	describeInstanceStatus func(ctx context.Context, instanceIDs []string) (*ec2.DescribeInstanceStatusOutput, error)
	describeSecurityGroups func(ctx context.Context, filters []ec2types.Filter) (*ec2.DescribeSecurityGroupsOutput, error)
	runInstances           func(ctx context.Context, input *ec2.RunInstancesInput) (*ec2.RunInstancesOutput, error)
	describeInstances      func(ctx context.Context, input *ec2.DescribeInstancesInput) (*ec2.DescribeInstancesOutput, error)
	terminateInstance      func(ctx context.Context, instanceIDs []string) (*ec2.TerminateInstancesOutput, error)
	getInstanceProfile     func(ctx context.Context, instanceProfileName string) (*iam.GetInstanceProfileOutput, error)
	describeInstanceTypes  func(ctx context.Context, filters []ec2types.Filter) ([]ec2types.InstanceTypeInfo, error)
	describeSubnets        func(ctx context.Context, subnetIds []string) ([]ec2types.Subnet, error)
	getSsmParameter        func(ctx context.Context, path string) (string, error)
}

func (m *MockAWSClient) DescribeImage(
	ctx context.Context,
	imageId string,
	architecture ec2types.ArchitectureValues,
) (*ec2.DescribeImagesOutput, error) {
	return m.describeImage(ctx, imageId, architecture)
}

func (m *MockAWSClient) DescribeCluster(ctx context.Context, clusterName string) (*eks.DescribeClusterOutput, error) {
	return m.describeCluster(ctx, clusterName)
}

func (m *MockAWSClient) DescribeInstanceStatus(ctx context.Context, instanceIDs []string) (*ec2.DescribeInstanceStatusOutput, error) {
	return m.describeInstanceStatus(ctx, instanceIDs)
}

func (m *MockAWSClient) DescribeSecurityGroups(ctx context.Context, filters []ec2types.Filter) (*ec2.DescribeSecurityGroupsOutput, error) {
	return m.describeSecurityGroups(ctx, filters)
}

func (m *MockAWSClient) RunInstances(ctx context.Context, input *ec2.RunInstancesInput) (*ec2.RunInstancesOutput, error) {
	return m.runInstances(ctx, input)
}

func (m *MockAWSClient) DescribeInstances(ctx context.Context, input *ec2.DescribeInstancesInput) (*ec2.DescribeInstancesOutput, error) {
	return m.describeInstances(ctx, input)
}

func (m *MockAWSClient) TerminateInstance(ctx context.Context, instanceIDs []string) (*ec2.TerminateInstancesOutput, error) {
	return m.terminateInstance(ctx, instanceIDs)
}

func (m *MockAWSClient) GetInstanceProfile(ctx context.Context, instanceProfileName string) (*iam.GetInstanceProfileOutput, error) {
	return m.getInstanceProfile(ctx, instanceProfileName)
}

func (m *MockAWSClient) DescribeInstanceTypes(ctx context.Context, filters []ec2types.Filter) ([]ec2types.InstanceTypeInfo, error) {
	return m.describeInstanceTypes(ctx, filters)
}

func (m *MockAWSClient) DescribeSubnets(ctx context.Context, subnetIds []string) ([]ec2types.Subnet, error) {
	return m.describeSubnets(ctx, subnetIds)
}

func (m *MockAWSClient) GetSsmParameter(ctx context.Context, path string) (string, error) {
	return m.getSsmParameter(ctx, path)
}

func TestCloudProviderAWS_GetScaleUpRequestStatus(t *testing.T) {
	cases := []struct {
		name            string
		mockClient      *MockAWSClient
		instanceIds     string
		expectedStatus  cloudprovider.RequestStatus
		expectedFailure *cloudprovider.ScaleUpError
		shouldErr       bool
	}{
		{
			name: "status unknown describe instance status err",
			mockClient: &MockAWSClient{
				describeInstanceStatus: func(ctx context.Context, instanceIDs []string) (*ec2.DescribeInstanceStatusOutput, error) {
					return nil, errors.New("aws err")
				},
			},
			instanceIds:     "dummy-id",
			expectedStatus:  cloudprovider.RequestStatusUnknown,
			expectedFailure: nil,
			shouldErr:       true,
		},
		{
			name: "status unknown describe instance empty resp",
			mockClient: &MockAWSClient{
				describeInstanceStatus: func(ctx context.Context, instanceIDs []string) (*ec2.DescribeInstanceStatusOutput, error) {
					return &ec2.DescribeInstanceStatusOutput{InstanceStatuses: []ec2types.InstanceStatus{}}, nil
				},
			},
			instanceIds:     "dummy-id",
			expectedStatus:  cloudprovider.RequestStatusUnknown,
			expectedFailure: nil,
			shouldErr:       false,
		},
		{
			name: "status succeeded all instances running",
			mockClient: &MockAWSClient{
				describeInstanceStatus: func(ctx context.Context, instanceIDs []string) (*ec2.DescribeInstanceStatusOutput, error) {
					return &ec2.DescribeInstanceStatusOutput{InstanceStatuses: []ec2types.InstanceStatus{
						{
							InstanceId: aws.String("dummy-id-1"),
							SystemStatus: &ec2types.InstanceStatusSummary{
								Status: ec2types.SummaryStatusOk,
							},
							InstanceState: &ec2types.InstanceState{
								Name: ec2types.InstanceStateNameRunning,
							},
						},
						{
							InstanceId: aws.String("dummy-id-2"),
							SystemStatus: &ec2types.InstanceStatusSummary{
								Status: ec2types.SummaryStatusOk,
							},
							InstanceState: &ec2types.InstanceState{
								Name: ec2types.InstanceStateNameRunning,
							},
						},
					}}, nil
				},
			},
			instanceIds:     "dummy-id-1,dummy-id-2",
			expectedStatus:  cloudprovider.RequestStatusSucceeded,
			expectedFailure: nil,
			shouldErr:       false,
		},
		{
			name: "status in progress some instances pending",
			mockClient: &MockAWSClient{
				describeInstanceStatus: func(ctx context.Context, instanceIDs []string) (*ec2.DescribeInstanceStatusOutput, error) {
					return &ec2.DescribeInstanceStatusOutput{InstanceStatuses: []ec2types.InstanceStatus{
						{
							InstanceId: aws.String("dummy-id-1"),
							SystemStatus: &ec2types.InstanceStatusSummary{
								Status: ec2types.SummaryStatusOk,
							},
							InstanceState: &ec2types.InstanceState{
								Name: ec2types.InstanceStateNamePending,
							},
						},
						{
							InstanceId: aws.String("dummy-id-2"),
							SystemStatus: &ec2types.InstanceStatusSummary{
								Status: ec2types.SummaryStatusOk,
							},
							InstanceState: &ec2types.InstanceState{
								Name: ec2types.InstanceStateNameRunning,
							},
						},
					}}, nil
				},
			},
			instanceIds:     "dummy-id-1,dummy-id-2",
			expectedStatus:  cloudprovider.RequestStatusInProgress,
			expectedFailure: nil,
			shouldErr:       false,
		},
		{
			name: "status in progress some instances initializing",
			mockClient: &MockAWSClient{
				describeInstanceStatus: func(ctx context.Context, instanceIDs []string) (*ec2.DescribeInstanceStatusOutput, error) {
					return &ec2.DescribeInstanceStatusOutput{InstanceStatuses: []ec2types.InstanceStatus{
						{
							InstanceId: aws.String("dummy-id-1"),
							SystemStatus: &ec2types.InstanceStatusSummary{
								Status: ec2types.SummaryStatusInitializing,
							},
							InstanceState: &ec2types.InstanceState{
								Name: ec2types.InstanceStateNameRunning,
							},
						},
						{
							InstanceId: aws.String("dummy-id-2"),
							SystemStatus: &ec2types.InstanceStatusSummary{
								Status: ec2types.SummaryStatusOk,
							},
							InstanceState: &ec2types.InstanceState{
								Name: ec2types.InstanceStateNameRunning,
							},
						},
					}}, nil
				},
			},
			instanceIds:     "dummy-id-1,dummy-id-2",
			expectedStatus:  cloudprovider.RequestStatusInProgress,
			expectedFailure: nil,
			shouldErr:       false,
		},
		{
			name: "status failed some instances stopped",
			mockClient: &MockAWSClient{
				describeInstanceStatus: func(ctx context.Context, instanceIDs []string) (*ec2.DescribeInstanceStatusOutput, error) {
					return &ec2.DescribeInstanceStatusOutput{InstanceStatuses: []ec2types.InstanceStatus{
						{
							InstanceId: aws.String("dummy-id-1"),
							SystemStatus: &ec2types.InstanceStatusSummary{
								Status: ec2types.SummaryStatusOk,
							},
							InstanceState: &ec2types.InstanceState{
								Name: ec2types.InstanceStateNameStopped,
							},
						},
						{
							InstanceId: aws.String("dummy-id-2"),
							SystemStatus: &ec2types.InstanceStatusSummary{
								Status: ec2types.SummaryStatusOk,
							},
							InstanceState: &ec2types.InstanceState{
								Name: ec2types.InstanceStateNameRunning,
							},
						},
					}}, nil
				},
			},
			instanceIds:    "dummy-id-1,dummy-id-2",
			expectedStatus: cloudprovider.RequestStatusFailed,
			expectedFailure: &cloudprovider.ScaleUpError{
				Code:           "dummy-id-1 State: stopped SystemStatus: ok",
				NumFailedNodes: 1,
			},
			shouldErr: false,
		},
		{
			name: "status failed some instances stopping",
			mockClient: &MockAWSClient{
				describeInstanceStatus: func(ctx context.Context, instanceIDs []string) (*ec2.DescribeInstanceStatusOutput, error) {
					return &ec2.DescribeInstanceStatusOutput{InstanceStatuses: []ec2types.InstanceStatus{
						{
							InstanceId: aws.String("dummy-id-1"),
							SystemStatus: &ec2types.InstanceStatusSummary{
								Status: ec2types.SummaryStatusOk,
							},
							InstanceState: &ec2types.InstanceState{
								Name: ec2types.InstanceStateNameStopping,
							},
						},
						{
							InstanceId: aws.String("dummy-id-2"),
							SystemStatus: &ec2types.InstanceStatusSummary{
								Status: ec2types.SummaryStatusOk,
							},
							InstanceState: &ec2types.InstanceState{
								Name: ec2types.InstanceStateNameRunning,
							},
						},
					}}, nil
				},
			},
			instanceIds:    "dummy-id-1,dummy-id-2",
			expectedStatus: cloudprovider.RequestStatusFailed,
			expectedFailure: &cloudprovider.ScaleUpError{
				Code:           "dummy-id-1 State: stopping SystemStatus: ok",
				NumFailedNodes: 1,
			},
			shouldErr: false,
		},
		{
			name: "status failed some instances shutting down",
			mockClient: &MockAWSClient{
				describeInstanceStatus: func(ctx context.Context, instanceIDs []string) (*ec2.DescribeInstanceStatusOutput, error) {
					return &ec2.DescribeInstanceStatusOutput{InstanceStatuses: []ec2types.InstanceStatus{
						{
							InstanceId: aws.String("dummy-id-1"),
							SystemStatus: &ec2types.InstanceStatusSummary{
								Status: ec2types.SummaryStatusOk,
							},
							InstanceState: &ec2types.InstanceState{
								Name: ec2types.InstanceStateNameShuttingDown,
							},
						},
						{
							InstanceId: aws.String("dummy-id-2"),
							SystemStatus: &ec2types.InstanceStatusSummary{
								Status: ec2types.SummaryStatusOk,
							},
							InstanceState: &ec2types.InstanceState{
								Name: ec2types.InstanceStateNameRunning,
							},
						},
					}}, nil
				},
			},
			instanceIds:    "dummy-id-1,dummy-id-2",
			expectedStatus: cloudprovider.RequestStatusFailed,
			expectedFailure: &cloudprovider.ScaleUpError{
				Code:           "dummy-id-1 State: shutting-down SystemStatus: ok",
				NumFailedNodes: 1,
			},
			shouldErr: false,
		},
		{
			name: "status failed some instances terminated",
			mockClient: &MockAWSClient{
				describeInstanceStatus: func(ctx context.Context, instanceIDs []string) (*ec2.DescribeInstanceStatusOutput, error) {
					return &ec2.DescribeInstanceStatusOutput{InstanceStatuses: []ec2types.InstanceStatus{
						{
							InstanceId: aws.String("dummy-id-1"),
							SystemStatus: &ec2types.InstanceStatusSummary{
								Status: ec2types.SummaryStatusOk,
							},
							InstanceState: &ec2types.InstanceState{
								Name: ec2types.InstanceStateNameTerminated,
							},
						},
						{
							InstanceId: aws.String("dummy-id-2"),
							SystemStatus: &ec2types.InstanceStatusSummary{
								Status: ec2types.SummaryStatusOk,
							},
							InstanceState: &ec2types.InstanceState{
								Name: ec2types.InstanceStateNameRunning,
							},
						},
					}}, nil
				},
			},
			instanceIds:    "dummy-id-1,dummy-id-2",
			expectedStatus: cloudprovider.RequestStatusFailed,
			expectedFailure: &cloudprovider.ScaleUpError{
				Code:           "dummy-id-1 State: terminated SystemStatus: ok",
				NumFailedNodes: 1,
			},
			shouldErr: false,
		},
		{
			name: "status failed some running some pending some failed",
			mockClient: &MockAWSClient{
				describeInstanceStatus: func(ctx context.Context, instanceIDs []string) (*ec2.DescribeInstanceStatusOutput, error) {
					return &ec2.DescribeInstanceStatusOutput{InstanceStatuses: []ec2types.InstanceStatus{
						{
							InstanceId: aws.String("dummy-id-1"),
							SystemStatus: &ec2types.InstanceStatusSummary{
								Status: ec2types.SummaryStatusOk,
							},
							InstanceState: &ec2types.InstanceState{
								Name: ec2types.InstanceStateNameTerminated,
							},
						},
						{
							InstanceId: aws.String("dummy-id-2"),
							SystemStatus: &ec2types.InstanceStatusSummary{
								Status: ec2types.SummaryStatusOk,
							},
							InstanceState: &ec2types.InstanceState{
								Name: ec2types.InstanceStateNameStopping,
							},
						},
						{
							InstanceId: aws.String("dummy-id-3"),
							SystemStatus: &ec2types.InstanceStatusSummary{
								Status: ec2types.SummaryStatusOk,
							},
							InstanceState: &ec2types.InstanceState{
								Name: ec2types.InstanceStateNameRunning,
							},
						},
						{
							InstanceId: aws.String("dummy-id-4"),
							SystemStatus: &ec2types.InstanceStatusSummary{
								Status: ec2types.SummaryStatusInitializing,
							},
							InstanceState: &ec2types.InstanceState{
								Name: ec2types.InstanceStateNameRunning,
							},
						},
					}}, nil
				},
			},
			instanceIds:    "dummy-id-1,dummy-id-2,dummy-id-3,dummy-id-4",
			expectedStatus: cloudprovider.RequestStatusFailed,
			expectedFailure: &cloudprovider.ScaleUpError{
				Code:           "dummy-id-1 State: terminated SystemStatus: ok, dummy-id-2 State: stopping SystemStatus: ok",
				NumFailedNodes: 2,
			},
			shouldErr: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cp := &CloudProviderAWS{client: tc.mockClient, cache: cache.New(time.Hour, time.Hour)}
			status, failure, err := cp.GetScaleUpRequestStatus(context.TODO(), &tc.instanceIds)
			if tc.shouldErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
			assert.Equal(t, tc.expectedStatus, status)
			assert.Equal(t, tc.expectedFailure, failure)
		})
	}
}

func TestCloudProviderAWS_ScaleUpNodePoolInstanceTagging(t *testing.T) {
	mockClient := &MockAWSClient{
		getSsmParameter: func(_ context.Context, path string) (string, error) {
			return "ami-generic-1.20", nil
		},
		describeImage: func(
			_ context.Context,
			amiId string,
			arch ec2types.ArchitectureValues,
		) (*ec2.DescribeImagesOutput, error) {
			return &ec2.DescribeImagesOutput{
				Images: []ec2types.Image{
					{
						ImageId:      aws.String("ami-generic-1.20"),
						Name:         aws.String("amazon-eks-node-1.20-v20211111"),
						CreationDate: aws.String("2021-11-11T00:00:00.000Z"),
						BlockDeviceMappings: []ec2types.BlockDeviceMapping{
							{
								DeviceName: aws.String("/dev/xvda"),
								Ebs: &ec2types.EbsBlockDevice{
									DeleteOnTermination: aws.Bool(true),
									VolumeSize:          aws.Int32(20),
								},
							},
						},
					},
				}, // does not matter
			}, nil
		},
		describeCluster: func(ctx context.Context, clusterName string) (*eks.DescribeClusterOutput, error) {
			return &eks.DescribeClusterOutput{
				Cluster: &ekstypes.Cluster{
					ResourcesVpcConfig: &ekstypes.VpcConfigResponse{
						SubnetIds: []string{"cluster-subnet"},
					},
					Version: aws.String("1.20"),
				}}, nil
		},
		describeSecurityGroups: func(ctx context.Context, filters []ec2types.Filter) (*ec2.DescribeSecurityGroupsOutput, error) {
			return &ec2.DescribeSecurityGroupsOutput{
				SecurityGroups: []ec2types.SecurityGroup{
					{
						GroupId: aws.String("sg-id"),
					},
				},
			}, nil
		},
		runInstances: func(ctx context.Context, input *ec2.RunInstancesInput) (*ec2.RunInstancesOutput, error) {
			for _, tagSpec := range input.TagSpecifications {
				assert.Len(t, tagSpec.Tags, 4, "%#v", tagSpec.Tags)
				for _, tag := range tagSpec.Tags {
					switch *tag.Key {
					case "elotl.co/nodeless-cluster/name/mycluster":
						assert.Equal(t, "owned", *tag.Value)
					case "kubernetes.io/cluster/mycluster":
						assert.Equal(t, "owned", *tag.Value)
					case "Name":
						assert.Equal(t, "mycluster", *tag.Value)
					case "CustomKey":
						assert.Equal(t, *tag.Value, "CustomValue")
					default:
						return nil, errors.New("invalid tag key")
					}
				}
			}
			return &ec2.RunInstancesOutput{}, nil
		},
	}
	cp := CloudProviderAWS{
		client:      mockClient,
		clusterName: "mycluster",
		nodeTags:    map[string]string{"CustomKey": "CustomValue"},
		cache:       cache.New(time.Hour, time.Hour),
		userData:    newUserData(t, BottleRocketUserData, false, "xxx"),
	}
	instanceType := InstanceType{
		TypeName:   "t3.medium",
		SpotPrices: []SpotPrice{{Zone: "us-east-1b"}},
	}
	subnetId := "cluster-subnet"
	zone := "us-east-1b"
	maxSpotPriceRatio := 1.0
	maxSpotInterruptBucket := SpotInterruptBucket(4)
	scaleRequest := cloudprovider.ScaleRequest{
		NodeType:   instanceType.NodeType("mycluster", []ec2types.Subnet{{SubnetId: &subnetId, AvailabilityZone: &zone}}, maxSpotPriceRatio, maxSpotInterruptBucket),
		NodeLabels: nil,
		NumNodes:   1,
	}
	_, err := cp.ScaleUpNodePool(context.TODO(), &scaleRequest, "mycluster")
	assert.NoError(t, err)
}

func TestCloudProviderAWS_ScaleUpNodePoolNoSubnetsError(t *testing.T) {
	mockClient := &MockAWSClient{
		describeCluster: func(ctx context.Context, clusterName string) (*eks.DescribeClusterOutput, error) {
			return &eks.DescribeClusterOutput{
				Cluster: &ekstypes.Cluster{
					ResourcesVpcConfig: &ekstypes.VpcConfigResponse{SubnetIds: []string{}},
					Version:            aws.String(""),
				},
			}, nil
		},
	}
	cp := CloudProviderAWS{
		client:      mockClient,
		clusterName: "mycluster",
		cache:       cache.New(time.Hour, time.Hour),
	}
	instanceType := InstanceType{
		TypeName: "instancetype",
	}
	maxSpotPriceRatio := 1.0
	maxSpotInterruptBucket := SpotInterruptBucket(4)
	scaleRequest := cloudprovider.ScaleRequest{
		NodeType:   instanceType.NodeType("mycluster", []ec2types.Subnet{}, maxSpotPriceRatio, maxSpotInterruptBucket),
		NodeLabels: nil,
		NumNodes:   1,
	}
	_, err := cp.ScaleUpNodePool(context.TODO(), &scaleRequest, "mycluster")
	assert.Error(t, err)
	assert.Equal(t, "no subnets returned from NodeType.SubnetLocations", err.Error())
}

func TestCloudProviderAWS_ScaleUpNodePoolUseSpot(t *testing.T) {
	mockClient := &MockAWSClient{
		getSsmParameter: func(_ context.Context, path string) (string, error) {
			return "ami-generic-1.20", nil
		},
		describeImage: func(
			_ context.Context,
			amiId string,
			architecture ec2types.ArchitectureValues,
		) (*ec2.DescribeImagesOutput, error) {
			return &ec2.DescribeImagesOutput{
				Images: []ec2types.Image{
					{
						ImageId:      aws.String("ami-generic-1.20"),
						Name:         aws.String("amazon-eks-node-1.20-v20211111"),
						CreationDate: aws.String("2021-11-11T00:00:00.000Z"),
						BlockDeviceMappings: []ec2types.BlockDeviceMapping{
							{
								DeviceName: aws.String("/dev/xvda"),
								Ebs: &ec2types.EbsBlockDevice{
									DeleteOnTermination: aws.Bool(true),
									VolumeSize:          aws.Int32(20),
								},
							},
						},
					},
				}, // does not matter
			}, nil
		},

		describeCluster: func(ctx context.Context, clusterName string) (*eks.DescribeClusterOutput, error) {
			return &eks.DescribeClusterOutput{
				Cluster: &ekstypes.Cluster{
					ResourcesVpcConfig: &ekstypes.VpcConfigResponse{
						SubnetIds: []string{"cluster-subnet"},
					},
					Version: aws.String("1.20"),
				},
			}, nil
		},
		describeSecurityGroups: func(ctx context.Context, filters []ec2types.Filter) (*ec2.DescribeSecurityGroupsOutput, error) {
			return &ec2.DescribeSecurityGroupsOutput{
				SecurityGroups: []ec2types.SecurityGroup{
					{
						GroupId: aws.String("sg-id"),
					},
				},
			}, nil
		},
		runInstances: func(ctx context.Context, input *ec2.RunInstancesInput) (*ec2.RunInstancesOutput, error) {
			assert.Equal(t, ec2types.MarketTypeSpot, input.InstanceMarketOptions.MarketType)
			assert.Equal(t, ec2types.SpotInstanceTypeOneTime, input.InstanceMarketOptions.SpotOptions.SpotInstanceType)
			return &ec2.RunInstancesOutput{}, nil
		},
	}
	cp := CloudProviderAWS{
		client:      mockClient,
		clusterName: "mycluster",
		cache:       cache.New(time.Hour, time.Hour),
		userData:    newUserData(t, BottleRocketUserData, false, "xxx"),
	}
	instanceType := InstanceType{
		TypeName:      "t3.medium",
		SpotPrices:    []SpotPrice{{Zone: "us-east-1b"}},
		SpotSupported: true,
	}
	subnetId := "cluster-subnet"
	zone := "us-east-1b"
	maxSpotPriceRatio := 1.0
	maxSpotInterruptBucket := SpotInterruptBucket(4)
	scaleRequest := cloudprovider.ScaleRequest{
		NodeType:   instanceType.NodeType("mycluster", []ec2types.Subnet{{SubnetId: &subnetId, AvailabilityZone: &zone}}, maxSpotPriceRatio, maxSpotInterruptBucket),
		NodeLabels: nil,
		NumNodes:   1,
		Pricing:    cloudprovider.Pricing("spot,on-demand"),
	}

	result, _ := cp.ScaleUpNodePool(context.TODO(), &scaleRequest, "test")
	assert.NotNil(t, result)
}

func TestCloudProviderAWS_shouldRunSpotInstance(t *testing.T) {
	testCases := []struct {
		name                  string
		instanceSupportsSpot  bool
		isSpotConsideredByPod bool
		expected              bool
	}{
		{
			name:                  "pod annotations do not support spot and instance supports spot",
			instanceSupportsSpot:  true,
			isSpotConsideredByPod: false,
			expected:              false,
		},
		{
			name:                  "pod annotations do not support spot and instance does not support spot",
			instanceSupportsSpot:  false,
			isSpotConsideredByPod: false,
			expected:              false,
		},
		{
			name:                  "pod annotations support spot and instance does not support spot",
			instanceSupportsSpot:  false,
			isSpotConsideredByPod: true,
			expected:              false,
		},
		{
			name:                  "pod annotations support spot and instance supports spot",
			instanceSupportsSpot:  true,
			isSpotConsideredByPod: true,
			expected:              true,
		},
	}
	for _, testCase := range testCases {
		t.Run(t.Name(), func(t *testing.T) {
			var pricing, err = cloudprovider.NewPricing("on-demand")
			assert.NoError(t, err)
			if testCase.isSpotConsideredByPod {
				pricing, _ = cloudprovider.NewPricing("spot,on-demand")
				assert.NoError(t, err)
			}
			var request = &cloudprovider.ScaleRequest{
				NodeType: cloudprovider.NodeType{
					SpotSupported: testCase.instanceSupportsSpot,
				},
				Pricing: pricing,
			}
			result := shouldRunSpotInstance(request)
			assert.Equal(t, testCase.expected, result)
		})
	}
}

func awsToCloudproviderArchitecture(arch ec2types.ArchitectureValues) cloudprovider.Architecture {
	if arch == ec2types.ArchitectureValuesArm64 {
		return cloudprovider.Arm64Architecture
	} else {
		return cloudprovider.Amd64Architecture
	}
}

func TestFindEksImageSuccess(t *testing.T) {
	testCases := []struct {
		name            string
		architecture    ec2types.ArchitectureValues
		version         string
		gpu             int
		expectedSsmPath string
		expectedError   error
	}{
		{
			name:            "x86_1.32_gpu",
			architecture:    ec2types.ArchitectureValuesX8664,
			version:         "1.32",
			gpu:             1,
			expectedSsmPath: "/aws/service/eks/optimized-ami/1.32/amazon-linux-2023/x86_64/nvidia/recommended/image_id",
		},
		{
			name:            "x86_1.32_nogpu",
			architecture:    ec2types.ArchitectureValuesX8664,
			version:         "1.32",
			gpu:             0,
			expectedSsmPath: "/aws/service/eks/optimized-ami/1.32/amazon-linux-2023/x86_64/standard/recommended/image_id",
		},
		{
			name:            "x86_1.33_gpu",
			architecture:    ec2types.ArchitectureValuesX8664,
			version:         "1.33",
			gpu:             1,
			expectedSsmPath: "/aws/service/eks/optimized-ami/1.33/amazon-linux-2023/x86_64/nvidia/recommended/image_id",
		},
		{
			name:            "arm_1.32_nogpu",
			architecture:    ec2types.ArchitectureValuesArm64,
			version:         "1.32",
			gpu:             0,
			expectedSsmPath: "/aws/service/eks/optimized-ami/1.32/amazon-linux-2023/arm64/standard/recommended/image_id",
		},
		{
			name:            "arm_1.32_gpu",
			architecture:    ec2types.ArchitectureValuesArm64,
			version:         "1.32",
			gpu:             1,
			expectedSsmPath: "/aws/service/eks/optimized-ami/1.32/amazon-linux-2023/arm64/nvidia/recommended/image_id",
		},
	}

	for _, testCase := range testCases {
		t.Run(
			testCase.name,
			func(t *testing.T) {
				mockClient := &MockAWSClient{
					getSsmParameter: func(_ context.Context, path string) (string, error) {
						assert.Equal(t, testCase.expectedSsmPath, path)
						return "ami-12345", nil
					},
					describeImage: func(
						ctx context.Context,
						amiId string,
						architecture ec2types.ArchitectureValues,
					) (*ec2.DescribeImagesOutput, error) {
						assert.Equal(t, "ami-12345", amiId)
						assert.Equal(t, testCase.architecture, architecture)
						return &ec2.DescribeImagesOutput{
							Images: []ec2types.Image{{
								ImageId:      aws.String(amiId),
								Architecture: ec2types.ArchitectureValues(architecture)},
							}}, nil
					},
					describeCluster: func(_ context.Context, name string) (
						*eks.DescribeClusterOutput, error,
					) {
						return &eks.DescribeClusterOutput{
							Cluster: &ekstypes.Cluster{Version: &testCase.version},
						}, nil
					},
				}
				nodeType := cloudprovider.NodeType{
					Architecture: awsToCloudproviderArchitecture(testCase.architecture),
					Gpu:          testCase.gpu,
				}
				cp := CloudProviderAWS{client: mockClient, clusterName: "mycluster", cache: cache.New(time.Hour, time.Hour)}

				_, err := cp.findEksImage(context.TODO(), &nodeType)
				if testCase.expectedError != nil {
					assert.Equal(t, testCase.expectedError, err)
				} else {
					assert.Equal(t, nil, err)
				}

			},
		)
	}

}

func testFindEksImage(
	t *testing.T,
	p *CloudProviderAWS,
	nodeType *cloudprovider.NodeType,
	expectedImageId string,
	expectedArch ec2types.ArchitectureValues,
) {
	var image = ec2types.Image{ImageId: aws.String("ami")}
	client := &MockAWSClient{
		describeImage: func(
			ctx context.Context,
			imageId string,
			architecture ec2types.ArchitectureValues,
		) (*ec2.DescribeImagesOutput, error) {
			assert.Equal(t, expectedImageId, imageId)
			assert.Equal(t, expectedArch, architecture)
			return &ec2.DescribeImagesOutput{
				Images: []ec2types.Image{image},
			}, nil
		},
	}
	p.client = client
	img, err := p.findEksImage(context.TODO(), nodeType)
	assert.Nil(t, err)
	assert.Equal(t, &image, img)
}

const (
	amiIdGeneric    = "ami-generic"
	amiIdGenericArm = "ami-generic-arm"
	amiIdGpu        = "ami-gpu"
	archX8664       = string(ec2types.ArchitectureTypeX8664)
	archArm         = string(ec2types.ArchitectureTypeArm64)
)

func TestGetConfiguredImage(t *testing.T) {
	cp := &CloudProviderAWS{client: &MockAWSClient{}, cache: cache.New(time.Hour, time.Hour)}

	amiIdGeneric := "ami-generic"
	cp.amiIdGeneric = amiIdGeneric
	cp.amiIdGenericArm = amiIdGenericArm
	cp.amiIdGpu = amiIdGpu

	testFindEksImage(
		t,
		cp,
		&cloudprovider.NodeType{Architecture: cloudprovider.Amd64Architecture},
		amiIdGeneric,
		ec2types.ArchitectureValuesX8664,
	)
	testFindEksImage(
		t,
		cp,
		&cloudprovider.NodeType{Architecture: cloudprovider.Arm64Architecture},
		amiIdGenericArm,
		ec2types.ArchitectureValuesArm64,
	)
	testFindEksImage(
		t,
		cp,
		&cloudprovider.NodeType{Architecture: cloudprovider.Amd64Architecture, Gpu: 1},
		amiIdGpu,
		ec2types.ArchitectureValuesX8664,
	)
}

func TestGetAltZones(t *testing.T) {
	msg1 := "You can currently get g5.12xlarge capacity by not specifying an Availability Zone in your request or choosing us-west-2b, us-west-2c."
	altZones := getAltZones(msg1)
	assert.Equal(t, len(altZones), 2)
	assert.Equal(t, altZones[0], "us-west-2b")
	assert.Equal(t, altZones[1], "us-west-2c")

	msg2 := "You can currently get g5.12xlarge capacity by not specifying an Availability Zone in your request or choosing us-west-2b."
	altZones = getAltZones(msg2)
	assert.Equal(t, len(altZones), 1)
	assert.Equal(t, altZones[0], "us-west-2b")

	msg3 := "You cannot currently get g5.12xlarge capacity in any Availability Zone so just pony up more money for a better instance type."
	altZones = getAltZones(msg3)
	assert.Equal(t, len(altZones), 0)

	// A type that the zone doesn't offer at all is reported in other words, and names the zones that do.
	msg4 := "Your requested instance type (c5.2xlarge) is not supported in your requested Availability Zone (us-east-1e). Please retry your request by not specifying an Availability Zone or choosing us-east-1a, us-east-1b, us-east-1c."
	altZones = getAltZones(msg4)
	assert.Equal(t, []string{"us-east-1a", "us-east-1b", "us-east-1c"}, altZones)
}

// apiError is a failed AWS call, as the SDK reports it.
type apiError struct {
	code    string
	message string
}

func (e apiError) Error() string                 { return e.code + ": " + e.message }
func (e apiError) ErrorCode() string             { return e.code }
func (e apiError) ErrorMessage() string          { return e.message }
func (e apiError) ErrorFault() smithy.ErrorFault { return smithy.FaultClient }

// Every code that means "not now, try another type or zone" is turned into a ScaleUpError, so that Luna backs off
// instead of asking for the same instance type again.
func TestRunInstanceErrorMapsTheCapacityCodes(t *testing.T) {
	capacityMessage := "You can currently get g5.12xlarge capacity by not specifying an Availability Zone in your request or choosing us-west-2b, us-west-2c."
	for _, test := range []struct {
		name         string
		code         string
		message      string
		want         cloudprovider.ErrorCode
		wantAltZones []string
	}{
		{
			name:         "insufficient instance capacity",
			code:         EC2ErrorInsufficientInstanceCapacity,
			message:      capacityMessage,
			want:         cloudprovider.NodeCreationErrorOutOfCapacity,
			wantAltZones: []string{"us-west-2b", "us-west-2c"},
		},
		{
			name:         "the type isn't offered in that zone",
			code:         EC2ErrorUnsupported,
			message:      "Your requested instance type (c5.2xlarge) is not supported in your requested Availability Zone (us-east-1e). Please retry your request by not specifying an Availability Zone or choosing us-east-1a, us-east-1b, us-east-1c.",
			want:         cloudprovider.NodeCreationErrorOutOfCapacity,
			wantAltZones: []string{"us-east-1a", "us-east-1b", "us-east-1c"},
		},
		{
			name:    "insufficient capacity",
			code:    EC2ErrorInsufficientCapacity,
			message: "There is no capacity available for the instance type.",
			want:    cloudprovider.NodeCreationErrorOutOfCapacity,
		},
		{
			name:    "insufficient host capacity",
			code:    EC2ErrorInsufficientHostCapacity,
			message: "There is not enough capacity on the host for the instance type.",
			want:    cloudprovider.NodeCreationErrorOutOfCapacity,
		},
		{
			name:    "the spot price is above the maximum",
			code:    EC2ErrorSpotMaxPriceTooLow,
			message: "Your Max Spot Price is below the current Spot price.",
			want:    cloudprovider.NodeCreationErrorOutOfCapacity,
		},
		{
			name:    "insufficient free addresses in the subnet",
			code:    EC2ErrorInsufficientFreeAddressesInSubnet,
			message: "There are not enough free addresses in subnet subnet-1.",
			want:    cloudprovider.NodeCreationErrorInsufficientFreeAddresses,
		},
		{
			name:    "the spot instance quota is used up",
			code:    EC2ErrorMaxSpotInstanceCountExceeded,
			message: "Max spot instance count exceeded.",
			want:    cloudprovider.NodeCreationErrorLimitExceeded,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			altZones, err := runInstanceError(apiError{test.code, test.message}, "g5.xlarge", 2, "subnet-1", true)

			require.Error(t, err)
			var scaleUpError *cloudprovider.ScaleUpError
			require.ErrorAs(t, err, &scaleUpError)
			assert.Equal(t, test.want, scaleUpError.Code)
			assert.Equal(t, 2, scaleUpError.NumFailedNodes)
			assert.Equal(t, "subnet-1", scaleUpError.Subnet)
			assert.True(t, scaleUpError.Spot)
			assert.Equal(t, test.wantAltZones, altZones)
		})
	}
}

// A code that Luna doesn't know is passed on as it is: the caller can't back off for a reason nobody decided on.
func TestRunInstanceErrorLeavesUnknownCodesAlone(t *testing.T) {
	unknown := apiError{"VcpuLimitExceeded", "Your quota allows for 0 more running instance(s)."}

	_, err := runInstanceError(unknown, "g5.xlarge", 1, "subnet-1", false)

	require.Equal(t, unknown, err)
}
