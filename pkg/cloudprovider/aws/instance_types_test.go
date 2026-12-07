// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	ekstypes "github.com/aws/aws-sdk-go-v2/service/eks/types"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/elotl-luna/elotl-luna/pkg/configuration"

	"github.com/patrickmn/go-cache"
	"github.com/stretchr/testify/assert"
	"k8s.io/apimachinery/pkg/api/resource"
)

func mockDescribeInstanceTypes(
	ctx context.Context, filters []ec2types.Filter,
) ([]ec2types.InstanceTypeInfo, error) {
	// load all the data we need from a json file in ./test-data
	resp := make([]ec2types.InstanceTypeInfo, 0)
	file, err := os.ReadFile("test-data/DescribeInstanceTypesData-NoFilter.json")
	if err != nil {
		return nil, err
	}
	err = json.Unmarshal(file, &resp)

	return resp, err
}

func newMockAWSClient() *MockAWSClient {
	return &MockAWSClient{describeInstanceTypes: mockDescribeInstanceTypes}
}

func MockAWSClientFromAvailabilityZones(zones []string) *MockAWSClient {
	return &MockAWSClient{
		describeInstanceTypes: mockDescribeInstanceTypes,
		describeCluster: func(ctx context.Context, clusterName string) (*eks.DescribeClusterOutput, error) {
			return &eks.DescribeClusterOutput{
				Cluster: &ekstypes.Cluster{
					ResourcesVpcConfig: &ekstypes.VpcConfigResponse{
						SubnetIds: zones,
					},
				},
			}, nil
		},
		describeSubnets: func(ctx context.Context, subnetIds []string) ([]ec2types.Subnet, error) {
			result := make([]ec2types.Subnet, 0, len(zones))
			for _, az := range zones {
				aZ := az
				result = append(result, ec2types.Subnet{
					AvailabilityZone: &aZ,
					SubnetId:         &aZ,
				})
			}
			return result, nil
		},
	}
}

func TestLoadInstanceTypesData(t *testing.T) {
	awsClient := newMockAWSClient()
	data, err := LoadAWSInstanceTypesData(context.TODO(), "us-east-1", awsClient, configuration.NvidiaGpuLabel)
	assert.Nil(t, err)

	for _, i := range data {
		assert.NotEmpty(t, i.TypeName, "instance does not have a name")
		assert.NotZero(t, i.CPU, i.TypeName+" does not have CPU")
		assert.NotZero(t, i.MemGB, i.TypeName+" does not have Memory")
		assert.NotZero(t, i.AvailableMilliCpu, i.TypeName+" does not have reserved CPU")
		assert.NotZero(t, i.AvailableMemoryGB, i.TypeName+" does not have reserved memory")
		assert.GreaterOrEqual(t, i.AvailableMilliCpu, i.CPU, i.TypeName+" does not have reserved CPU")
		assert.NotZero(t, i.AvailableMemoryGB, i.MemGB, i.TypeName+" does not have reserved memory")

		assert.NotZero(t, i.OnDemandPrice, i.TypeName+" does not have on demand price")
		if i.GPU > 0 {
			assert.NotZero(t, i.GpuManufacturer, i.TypeName+" does not have GPU vendor")
			assert.NotZero(t, i.GpuSku, i.TypeName+" does not have GPU sku")
		}
	}
}

func TestFindInstanceTypesStatic(t *testing.T) {
	awsClient := newMockAWSClient()
	data, err := LoadAWSInstanceTypesData(context.TODO(), "us-east-1", awsClient, configuration.NvidiaGpuLabel)
	assert.Nil(t, err)

	availabilityZones := []string{"us-east-1a", "us-east-1b", "us-east-1c", "us-east-1d", "us-east-1e", "us-east-1f"}

	cases := []struct {
		name                     string
		cpu                      string
		mem                      string
		gpu                      string
		numPods                  uint
		excludedInstanceFamilies map[string]struct{}
		gpuSkus                  map[string]struct{}
		expectedInstanceType     string
	}{
		{
			name:                 "small pod include eviction threshold",
			cpu:                  "0",
			mem:                  "112Mi",
			gpu:                  "0",
			numPods:              4,
			expectedInstanceType: "t4g.micro",
		},
		{
			name:                 "pod without resource requirements",
			cpu:                  "0",
			mem:                  "0",
			gpu:                  "0",
			numPods:              4,
			expectedInstanceType: "t4g.micro",
		},
		{
			name:                 "small node",
			cpu:                  "1.0",
			mem:                  "1.0Gi",
			gpu:                  "0",
			numPods:              4,
			expectedInstanceType: "t4g.small",
		},
		{
			name:                 "small node many pods",
			cpu:                  "1.0",
			mem:                  "1.0Gi",
			gpu:                  "0",
			numPods:              12,
			expectedInstanceType: "t4g.medium",
		},
		{
			name:                 "gpu",
			cpu:                  "2.0",
			mem:                  "6.5Gi",
			gpu:                  "1",
			numPods:              3,
			expectedInstanceType: "g4dn.xlarge",
		},
		{
			name:                 "gpu, large numPods",
			cpu:                  "2.0",
			mem:                  "6.5Gi",
			gpu:                  "1",
			numPods:              10,
			expectedInstanceType: "g4dn.xlarge",
		},
		{
			name:                 "gpu, with A10G gpu sku",
			cpu:                  "2.0",
			mem:                  "6.5Gi",
			gpu:                  "1",
			numPods:              1,
			expectedInstanceType: "g5.xlarge",
			gpuSkus: map[string]struct{}{
				"A10G": {},
			},
		},
		{
			name:                 "gpu, with V100 gpu skus",
			cpu:                  "2.0",
			mem:                  "6.5Gi",
			gpu:                  "1",
			numPods:              1,
			expectedInstanceType: "p3.2xlarge",
			gpuSkus: map[string]struct{}{
				"V100": {},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {

			c := CloudProviderAWS{
				cache: cache.New(defaultCacheExpireTime, 1*time.Minute),
			}
			c.client = MockAWSClientFromAvailabilityZones(availabilityZones)
			cpu := resource.MustParse(tc.cpu)
			mem := resource.MustParse(tc.mem)
			gpu := resource.MustParse(tc.gpu)

			requirements := &cloudprovider.NodeTypeRequirements{
				NodeTypeSpec: cloudprovider.NodeTypeSpec{
					Cpu:     &cpu,
					Memory:  &mem,
					GPU:     &gpu,
					NumPods: tc.numPods,
				},
				PodConfiguration: &configuration.PodPlacementConfiguration{
					GPUSkus: tc.gpuSkus,
				},
			}
			c.instanceTypes = data
			matchingInstances := c.findInstanceTypesStatic(context.TODO(), c.selectRequirements(requirements))

			if len(matchingInstances) == 0 {
				assert.Emptyf(t, tc.expectedInstanceType, "expected %s but no matching instance type found", tc.expectedInstanceType)
			} else {
				assert.True(t, len(matchingInstances) > 0)
				assert.Equal(t, tc.expectedInstanceType, matchingInstances[0].Name)
			}
		})
	}
}

func TestFindInstanceTypesStaticWithSpec(t *testing.T) {
	awsClient := newMockAWSClient()
	data, err := LoadAWSInstanceTypesData(context.TODO(), "us-east-1", awsClient, configuration.NvidiaGpuLabel)
	assert.Nil(t, err)

	availabilityZones := []string{"us-east-1a", "us-east-1b", "us-east-1c", "us-east-1d", "us-east-1e", "us-east-1f"}

	cases := []struct {
		name                     string
		cpu                      string
		mem                      string
		gpu                      string
		numPods                  uint
		excludedInstanceFamilies map[string]struct{}
		gpuSkus                  map[string]struct{}
		expectedInstanceType     string
		spotRequired             bool
	}{
		{
			name:                 "small pod include eviction threshold",
			cpu:                  "0",
			mem:                  "112Mi",
			gpu:                  "0",
			numPods:              4,
			expectedInstanceType: "t4g.nano",
			spotRequired:         false,
		},
		{
			name:                 "small pod with spot required",
			cpu:                  "0",
			mem:                  "112Mi",
			gpu:                  "0",
			numPods:              4,
			expectedInstanceType: "t4g.nano",
			spotRequired:         true,
		},
		{
			name:                 "pod without resource requirements",
			cpu:                  "0",
			mem:                  "0",
			gpu:                  "0",
			numPods:              4,
			expectedInstanceType: "t4g.nano",
			spotRequired:         false,
		},
		{
			name:                 "no gpu",
			cpu:                  "2.0",
			mem:                  "3.5Gi",
			gpu:                  "0",
			numPods:              10,
			expectedInstanceType: "t4g.medium",
			spotRequired:         false,
		},
		{
			name:                 "small node",
			cpu:                  "1.0",
			mem:                  "1.0Gi",
			gpu:                  "0",
			numPods:              4,
			expectedInstanceType: "t4g.micro",
			spotRequired:         false,
		},
		{
			name:                 "small node many pods",
			cpu:                  "1.0",
			mem:                  "1.0Gi",
			gpu:                  "0",
			numPods:              12,
			expectedInstanceType: "t4g.medium",
			spotRequired:         false,
		},
		{
			name:                 "gpu",
			cpu:                  "4.0",
			mem:                  "16Gi",
			gpu:                  "1",
			numPods:              3,
			expectedInstanceType: "g4dn.xlarge",
			spotRequired:         false,
		},
		{
			name:                 "gpu, large numPods",
			cpu:                  "3.5",
			mem:                  "15Gi",
			gpu:                  "1",
			numPods:              10,
			expectedInstanceType: "g4dn.xlarge",
			spotRequired:         false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := CloudProviderAWS{
				cache:  cache.New(defaultCacheExpireTime, 1*time.Minute),
				client: MockAWSClientFromAvailabilityZones(availabilityZones),
			}
			cpu := resource.MustParse(tc.cpu)
			mem := resource.MustParse(tc.mem)
			gpu := resource.MustParse(tc.gpu)

			spec := &cloudprovider.NodeTypeSpec{
				Cpu:     &cpu,
				Memory:  &mem,
				GPU:     &gpu,
				NumPods: tc.numPods,
			}

			c.instanceTypes = data
			matchingInstances := c.findInstanceTypesStatic(context.TODO(), c.selectSpec(spec, tc.spotRequired))

			if len(matchingInstances) == 0 {
				assert.Emptyf(t, tc.expectedInstanceType, "expected %s but no matching instance type found", tc.expectedInstanceType)
			} else {
				assert.True(t, len(matchingInstances) > 0)
				assert.Equal(t, tc.expectedInstanceType, matchingInstances[0].Name)
			}
		})
	}
}

func TestFindInstanceTypesNotMatchingAZs(t *testing.T) {
	notMatchingZones := []string{"us-east-1x", "us-east-1y"}
	awsClient := MockAWSClientFromAvailabilityZones(notMatchingZones)
	data, err := LoadAWSInstanceTypesData(context.TODO(), "us-east-1", awsClient, configuration.NvidiaGpuLabel)
	assert.Nil(t, err)

	cases := []struct {
		name    string
		cpu     string
		mem     string
		gpu     string
		numPods uint
	}{
		{
			name:    "small node with not matching availability zones",
			cpu:     "1.0",
			mem:     "1.0Gi",
			gpu:     "0",
			numPods: 4,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {

			c := CloudProviderAWS{
				client:        awsClient,
				cache:         cache.New(time.Hour, time.Hour),
				instanceTypes: data,
			}
			matchingInstances := c.findInstanceTypesStatic(
				context.TODO(), func(*InstanceType) bool { return true },
			)

			assert.True(t, len(matchingInstances) == 0)

		})
	}
}
