// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"

	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"k8s.io/klog/v2"
)

const imageCacheTTL = time.Hour * 2

var errNoMatchingImage = errors.New("no matching image")

func ssmQueryCacheKey(x string) string {
	return fmt.Sprintf("aws.eks.ssmQuery.%s", x)
}

func imageCacheKey(x string) string {
	return fmt.Sprintf("aws.eks.image.%s", x)
}

func (c *CloudProviderAWS) getImageIdFromSsm(
	ctx context.Context,
	ssmQuery string,
) (string, error) {
	cluster, err := c.getCluster(ctx)
	if err != nil {
		return "", err
	}
	ssmQuery = fmt.Sprintf(ssmQuery, *cluster.Version)
	ssmImageId, err := c.client.GetSsmParameter(ctx, ssmQuery)
	if err != nil {
		klog.Errorf("Unable to get SSM parameter %s: %s", ssmQuery, err.Error())
		return "", err
	} else {
		return ssmImageId, nil
	}
}

// Reference: https://docs.aws.amazon.com/eks/latest/userguide/retrieve-ami-id.html
const (
	amd64Standard = "/aws/service/eks/optimized-ami/%s/amazon-linux-2023/x86_64/standard/recommended/image_id"
	arm64Standard = "/aws/service/eks/optimized-ami/%s/amazon-linux-2023/arm64/standard/recommended/image_id"
	amd64Nvidia   = "/aws/service/eks/optimized-ami/%s/amazon-linux-2023/x86_64/nvidia/recommended/image_id"
	arm64Nvidia   = "/aws/service/eks/optimized-ami/%s/amazon-linux-2023/arm64/nvidia/recommended/image_id"
)

func (c *CloudProviderAWS) getImageParameters(
	nodeType *cloudprovider.NodeType,
) (imageId string, ssmQuery string) {
	switch nodeType.Architecture {
	case cloudprovider.Arm64Architecture:
		if nodeType.Gpu > 0 {
			imageId = c.amiIdGpuArm
			if c.imageSsmQueryGpuArm != "" {
				ssmQuery = c.imageSsmQueryGpuArm
			} else {
				ssmQuery = arm64Nvidia
			}
		} else {
			imageId = c.amiIdGenericArm
			if c.imageSsmQueryGenericArm != "" {
				ssmQuery = c.imageSsmQueryGenericArm
			} else {
				ssmQuery = arm64Standard
			}
		}
	case cloudprovider.Amd64Architecture:
		if nodeType.Gpu > 0 {
			imageId = c.amiIdGpu
			if c.imageSsmQueryGpu != "" {
				ssmQuery = c.imageSsmQueryGpu
			} else {
				ssmQuery = amd64Nvidia
			}
		} else {
			imageId = c.amiIdGeneric
			if c.imageSsmQueryGeneric != "" {
				ssmQuery = c.imageSsmQueryGeneric
			} else {
				ssmQuery = amd64Standard
			}
		}
	}
	return
}

func AwsArchitecture(a cloudprovider.Architecture) ec2types.ArchitectureValues {
	switch a {
	case cloudprovider.Arm64Architecture:
		return ec2types.ArchitectureValuesArm64
	default:
		return ec2types.ArchitectureValuesX8664
	}
}

// Return the Image specified by the operator in the configuration,
// if no AMI ID was specified returns nil.
func (c *CloudProviderAWS) getConfiguredAmiId(
	ctx context.Context,
	nodeType *cloudprovider.NodeType,
) (*ec2types.Image, error) {
	var amiId, ssmQuery = c.getImageParameters(nodeType)

	if amiId == "" {
		var i, found = c.cache.Get(ssmQueryCacheKey(ssmQuery))
		if found {
			amiId = i.(string)
			klog.V(4).Infof("Found SSM query %s in cache: %s", ssmQuery, amiId)
		} else {
			var err error
			amiId, err = c.getImageIdFromSsm(ctx, ssmQuery)
			if err != nil {
				return nil, err
			}
			c.cache.Set(ssmQueryCacheKey(ssmQuery), amiId, imageCacheTTL)
		}
	}

	if value, found := c.cache.Get(imageCacheKey(amiId)); found {
		klog.V(4).Infof("Found EKS image in cache: %s", amiId)
		return value.(*ec2types.Image), nil
	}

	output, err := c.client.DescribeImage(
		ctx, amiId, AwsArchitecture(nodeType.Architecture),
	)
	if err != nil {
		return nil, err
	}

	if len(output.Images) != 1 {
		return nil, fmt.Errorf("AMI %s not found", amiId)
	}

	image := &output.Images[0]
	c.cache.Set(imageCacheKey(amiId), image, imageCacheTTL)
	return image, nil
}

func (c *CloudProviderAWS) findEksImage(
	ctx context.Context,
	nodeType *cloudprovider.NodeType,
) (*ec2types.Image, error) {
	image, err := c.getConfiguredAmiId(ctx, nodeType)
	if err != nil {
		klog.Errorf("Unable to get image for node type %s: %s", nodeType.Name, err)
	}
	if image != nil {
		klog.V(3).Infof("Using configured AMI: %s", aws.ToString(image.ImageId))
	} else {
		return nil, errNoMatchingImage
	}
	return image, nil
}
