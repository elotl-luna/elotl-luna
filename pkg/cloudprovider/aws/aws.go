// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	ekstypes "github.com/aws/aws-sdk-go-v2/service/eks/types"
	"github.com/aws/smithy-go"
	"github.com/patrickmn/go-cache"
	apiv1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/labels"
	client "k8s.io/client-go/kubernetes"
	corelisters "k8s.io/client-go/listers/core/v1"
	"k8s.io/klog/v2"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/elotl-luna/elotl-luna/pkg/configuration"
	"github.com/elotl-luna/elotl-luna/pkg/labelkeys"
)

const (
	NodelessClusterResourceTagKey = labelkeys.TagPrefix + "nodeless-cluster/name"
	awsGenericImagePrefix         = "amazon-eks-node-"
	awsGenericArm64ImagePrefix    = "amazon-eks-arm64-node-"
	awsGpuImagePrefix             = "amazon-eks-gpu-node-"
	defaultCacheExpireTime        = time.Minute * 5
)

const (
	SecurityGroupCacheKey      = "aws.eks.security_group"
	ClusterDescriptionCacheKey = "aws.eks.cluster_description"
	SubnetsDescriptionCacheKey = "aws.eks.subnets_description"
)

// The EC2 error codes that RunInstances answers with when the instance can't be had right now.
// https://docs.aws.amazon.com/AWSEC2/latest/APIReference/errors-overview.html
const (
	EC2ErrorInsufficientInstanceCapacity      = "InsufficientInstanceCapacity"
	EC2ErrorInsufficientFreeAddressesInSubnet = "InsufficientFreeAddressesInSubnet"
	EC2ErrorMaxSpotInstanceCountExceeded      = "MaxSpotInstanceCountExceeded"
	// The type isn't offered in that Availability Zone.
	EC2ErrorUnsupported = "Unsupported"
	// Other capacity shortages: the type, or the hosts that would run it, are full.
	EC2ErrorInsufficientCapacity     = "InsufficientCapacity"
	EC2ErrorInsufficientHostCapacity = "InsufficientHostCapacity"
	// The spot price is above the maximum that Luna may pay.
	EC2ErrorSpotMaxPriceTooLow = "SpotMaxPriceTooLow"
)

// AWS names the Availability Zones that could take the instance in two wordings: one when the zone is out of
// capacity, and one when the zone doesn't offer the instance type at all.
var altZonePatterns = []*regexp.Regexp{
	// "... capacity by not specifying an Availability Zone in your request or choosing us-west-2b, us-west-2c."
	regexp.MustCompile(`(.*) capacity by not specifying an Availability Zone in your request or choosing (.*)\.$`),
	// "Please retry your request by not specifying an Availability Zone or choosing us-east-1a, us-east-1b."
	regexp.MustCompile(`(.*) by not specifying an Availability Zone or choosing (.*)\.$`),
}

type CloudProviderAWS struct {
	client AWSClient
	cache  *cache.Cache

	// keys
	podManagedByKey     string
	nodeManagedByKey    string
	nodeSelectorKey     string
	appSuffixBinPacking string
	nodeKeyPrefix       string

	// Configuration
	region                  string
	instanceTypes           []InstanceType
	nodeInstanceProfileName string
	nodeTags                map[string]string
	clusterName             string
	amiIdGeneric            string
	amiIdGenericArm         string
	amiIdGpu                string
	amiIdGpuArm             string
	isBottlerocketImage     bool
	binPackingZoneSpread    bool
	subnets                 []string
	securityGroups          []string
	securityGroupSelector   SecurityGroupSelector
	useSpotAdvisor          bool
	maxSpotPriceRatio       float64
	maxSpotInterruptBucket  SpotInterruptBucket
	spotAdvisorData         *SpotAdvisorData

	imageSsmQueryGeneric    string
	imageSsmQueryGenericArm string
	imageSsmQueryGpu        string
	imageSsmQueryGpuArm     string

	blockDeviceMappings []ec2types.BlockDeviceMapping
	userData            UserDataGenerator
	metaData            ec2types.InstanceMetadataOptionsRequest
	nodeLister          *corelisters.NodeLister
	podLister           *corelisters.PodLister
}

func New(
	ctx context.Context,
	clusterName string,
	nodeTags map[string]string,
	options *Options,
	podManagedByKey string,
	nodeManagedByKey string,
	nodeSelectorKey string,
	appSuffixBinPacking string,
	nodeKeyPrefix string,
	clientSet client.Interface,
	nodeLister *corelisters.NodeLister,
	podLister *corelisters.PodLister,
	gpuLabel string,
) (*CloudProviderAWS, error) {
	blockDeviceMappings, err := DecodeBlockDeviceMappings(options.BlockDeviceMappings)
	if err != nil {
		return nil, err
	}
	if blockDeviceMappings != nil {
		klog.V(4).Infof("Using custom block device mappings: %s\n", options.BlockDeviceMappings)
	}

	instanceMetaData, err := DecodeMetaData(options.MetaData)
	if err != nil {
		return nil, err
	}

	client, err := NewAWSClient(ctx, options.DisablePqcCurves)
	if err != nil {
		return nil, err
	}
	// check if cluster exists
	_, err = client.DescribeCluster(ctx, clusterName)
	if err != nil {
		klog.Errorf("Cluster %s does not exist", clusterName)
		return nil, err
	}
	userData, err := NewUserData(
		options.UserDataType,
		options.IsBottlerocketImage,
		options.UserData,
		ctx,
		clientSet,
		client,
	)
	if err != nil {
		return nil, err
	}
	var nodeInstanceProfile = options.NodeInstanceProfile
	if nodeInstanceProfile == "" {
		nodeInstanceProfile, err = queryNodeInstanceProfile(ctx, client, clusterName)
		if err != nil {
			klog.Errorf(
				"Unable to determine node instance profile. "+
					"Set `aws.nodeInstanceProfileName` to fix this: %s",
				err,
			)
			return nil, err
		}
		klog.V(2).Infof("Using node instance profile: %s", nodeInstanceProfile)
	}

	// Let's set InstanceProfile for new nodes
	_, err = client.GetInstanceProfile(ctx, nodeInstanceProfile)
	if err != nil {
		klog.Errorf("Instance profile %s does not exist", nodeInstanceProfile)
		return nil, err
	}

	// Let's check if security group we want to use for instances exists
	var cache = cache.New(defaultCacheExpireTime, 10*time.Minute)
	sg, err := queryNodeSecurityGroups(
		ctx,
		client,
		cache,
		options.SecurityGroups,
		options.SecurityGroupSelector,
		clusterName,
	)
	if err != nil {
		klog.Errorf("Cannot find security group(s) for nodes: %s", err)
		return nil, err
	}
	klog.V(1).Infof("Nodes security group(s): %s", sg)

	instanceTypes, err := LoadAWSInstanceTypesData(ctx, client.Region, client, gpuLabel)
	if err != nil {
		klog.Errorf("Cannot read AWS instance data: %s", err)
		return nil, err
	}

	var spotAdvisorData *SpotAdvisorData
	if options.UseSpotAdvisor {
		spotAdvisorData, err := FetchSpotAdvisorData(ctx)
		if err != nil {
			klog.Warningf("Cannot get AWS spot advisor data: %s", err)
		}
		AddSpotAdvisorDataToInstanceTypes(ctx, instanceTypes, client.Region, spotAdvisorData)
	}

	cp := &CloudProviderAWS{
		client:                  client,
		region:                  client.Region,
		instanceTypes:           instanceTypes,
		nodeTags:                nodeTags,
		clusterName:             clusterName,
		nodeInstanceProfileName: nodeInstanceProfile,
		cache:                   cache,

		podManagedByKey:     podManagedByKey,
		nodeManagedByKey:    nodeManagedByKey,
		nodeSelectorKey:     nodeSelectorKey,
		appSuffixBinPacking: appSuffixBinPacking,
		nodeKeyPrefix:       nodeKeyPrefix,

		amiIdGeneric:            options.AmiIdGeneric,
		amiIdGenericArm:         options.AmiIdGenericArm,
		amiIdGpu:                options.AmiIdGpu,
		amiIdGpuArm:             options.AmiIdGpuArm,
		binPackingZoneSpread:    options.BinPackingZoneSpread,
		isBottlerocketImage:     options.IsBottlerocketImage,
		imageSsmQueryGeneric:    options.ImageSsmQueryGeneric,
		imageSsmQueryGenericArm: options.ImageSsmQueryGenericArm,
		imageSsmQueryGpu:        options.ImageSsmQueryGpu,
		imageSsmQueryGpuArm:     options.ImageSsmQueryGpuArm,
		blockDeviceMappings:     blockDeviceMappings,
		subnets:                 options.Subnets,
		securityGroups:          options.SecurityGroups,
		securityGroupSelector:   options.SecurityGroupSelector,
		userData:                userData,
		metaData:                instanceMetaData,
		useSpotAdvisor:          options.UseSpotAdvisor,
		maxSpotPriceRatio:       options.MaxSpotPriceRatio,
		maxSpotInterruptBucket:  options.MaxSpotInterruptBucket,
		spotAdvisorData:         spotAdvisorData,

		nodeLister: nodeLister,
		podLister:  podLister,
	}

	return cp, nil
}

func (c *CloudProviderAWS) selectSpec(spec *cloudprovider.NodeTypeSpec, spotRequired bool) func(*InstanceType) bool {
	return func(i *InstanceType) bool {
		if spotRequired && !i.SpotSupported {
			return false
		}
		return i.satisfiesSpec(spec)
	}
}

func (c *CloudProviderAWS) FindNodeTypesWithSpec(
	ctx context.Context, spec *cloudprovider.NodeTypeSpec, spotRequired bool,
) []cloudprovider.NodeType {
	return c.findInstanceTypesStatic(ctx, c.selectSpec(spec, spotRequired))
}

func (c *CloudProviderAWS) selectRequirements(req *cloudprovider.NodeTypeRequirements) func(*InstanceType) bool {
	return func(i *InstanceType) bool {
		return i.satisfiesCapacityRequirements(req)
	}
}

func (c *CloudProviderAWS) FindNodeTypesWithCapacity(
	ctx context.Context, req *cloudprovider.NodeTypeRequirements,
) []cloudprovider.NodeType {
	return c.findInstanceTypesStatic(ctx, c.selectRequirements(req))
}

// TODO: Do we really want to cache the list of subnets? If the cluster’s
// subnets change somehow, Luna will use the outdated subnets for up to 5
// minutes which may disrupt the service or cluster operation.
var subnetCacheRefresh = 5 * time.Minute

func (c *CloudProviderAWS) getSubnetsFromIds(ctx context.Context, subnetIds []string) ([]ec2types.Subnet, error) {
	if value, found := c.cache.Get(SubnetsDescriptionCacheKey); found {
		klog.V(4).Info("found subnets description in cache")
		return value.([]ec2types.Subnet), nil
	}

	subnets, err := c.client.DescribeSubnets(ctx, subnetIds)
	if err != nil {
		klog.Error(err)
		return nil, err
	}
	c.cache.Set(SubnetsDescriptionCacheKey, subnets, subnetCacheRefresh)
	return subnets, nil
}

func (c *CloudProviderAWS) getSubnets(ctx context.Context) ([]ec2types.Subnet, error) {
	// get subnet ids
	subnetIds, err := c.listSubnets(ctx)
	if err != nil {
		klog.Error(err)
		return nil, err
	}
	if len(subnetIds) == 0 {
		klog.Error("no subnets returned from describe-cluster")
		return nil, fmt.Errorf("no subnets returned from describe-cluster")
	}

	// get subnets proper
	subnets, err := c.getSubnetsFromIds(ctx, subnetIds)
	if err != nil {
		klog.Error(err)
		return nil, err
	}

	return subnets, nil
}

func (c *CloudProviderAWS) getSubnetsWithZones(ctx context.Context) ([]ec2types.Subnet, map[string]struct{}, error) {
	var locationSet = map[string]struct{}{}
	subnets, err := c.getSubnets(ctx)
	if err == nil {
		for _, subnet := range subnets {
			locationSet[*subnet.AvailabilityZone] = struct{}{}
		}
	}
	return subnets, locationSet, err
}

// findInstanceTypesStatic returns a list of possible instance types generated from static data
func (c *CloudProviderAWS) findInstanceTypesStatic(
	ctx context.Context, selected func(*InstanceType) bool,
) []cloudprovider.NodeType {
	if c.useSpotAdvisor && IsSpotAdvisorDataStale(c.spotAdvisorData) {
		// TODO: Consider moving this fetch off of the findInstanceTypes path and into a goroutine
		// that does an hourly fetch of the data and updates the spot prices w/concurrency control.
		spotAdvisorData, err := FetchSpotAdvisorData(ctx)
		if err != nil {
			klog.Warningf("Cannot get updated AWS spot advisor data: %s", err)
		} else {
			c.spotAdvisorData = spotAdvisorData
			AddSpotAdvisorDataToInstanceTypes(ctx, c.instanceTypes, c.region, spotAdvisorData)
		}
	}

	subnets, locationSet, err := c.getSubnetsWithZones(ctx)
	if err != nil {
		return nil
	}

	// Filter out instance types from AZs outside of the ones we run.
	suitableInstanceTypes := c.findInstanceTypes(c.instanceTypes, selected)
	result := make([]cloudprovider.NodeType, 0)
	for _, instance := range suitableInstanceTypes {
		// Ensure this instance type is available in the selected location
		for _, s := range instance.SpotPrices {
			if _, ok := locationSet[s.Zone]; ok {
				result = append(result, instance.NodeType(c.clusterName, subnets,
					c.maxSpotPriceRatio, c.maxSpotInterruptBucket))
				break
			}
		}
	}
	return result
}

func (c *CloudProviderAWS) findInstanceTypes(
	instanceTypes []InstanceType,
	selected func(*InstanceType) bool,
) []InstanceType {
	result := make([]InstanceType, 0)
	for _, instance := range instanceTypes {
		if selected(&instance) {
			result = append(result, instance)
		}
	}

	sort.SliceStable(result, func(i, j int) bool {
		return result[i].OnDemandPrice < result[j].OnDemandPrice
	})
	return result
}

func (c *CloudProviderAWS) listSubnets(ctx context.Context) ([]string, error) {
	if len(c.subnets) > 0 {
		return c.subnets, nil
	}
	cluster, err := c.getCluster(ctx)
	if err != nil {
		return nil, err
	}
	return cluster.ResourcesVpcConfig.SubnetIds, nil
}

func querySecurityGroups(
	ctx context.Context, client AWSClient, key string, value string,
) ([]string, error) {
	klog.V(4).Infof(
		"No configured security group. Querying security groups with tag %s=%s",
		key,
		value,
	)
	resp, err := client.DescribeSecurityGroups(ctx, []ec2types.Filter{
		{
			Name:   aws.String("tag:" + key),
			Values: []string{value},
		},
	})
	if err != nil {
		return nil, err
	}
	if len(resp.SecurityGroups) < 1 {
		return nil, fmt.Errorf(
			"no security group with tag %s=%s found", key, value,
		)
	}
	var result = make([]string, 0, len(resp.SecurityGroups))
	for _, sg := range resp.SecurityGroups {
		result = append(result, aws.ToString(sg.GroupId))
	}
	return result, nil
}

func queryNodeSecurityGroups(
	ctx context.Context,
	client AWSClient,
	cache *cache.Cache,
	securityGroups []string,
	securityGroupSelector SecurityGroupSelector,
	clusterName string,
) (securityGroupIds []string, err error) {
	if value, found := cache.Get(SecurityGroupCacheKey); found {
		securityGroupIds = value.([]string)
		klog.V(4).Infof("Using cached security groups: %s", securityGroupIds)
		return
	}

	if len(securityGroups) > 0 {
		securityGroupIds = securityGroups
	} else {
		var (
			securityGroupTagKey   = NodelessClusterResourceTagKey
			securityGroupTagValue = clusterName
		)
		if securityGroupSelector.TagKey != "" {
			securityGroupTagKey = securityGroupSelector.TagKey
			securityGroupTagValue = securityGroupSelector.TagValue
		}

		klog.V(4).Infof(
			"Querying SecurityGroup(s) with tag %s=%s",
			securityGroupTagKey,
			securityGroupTagValue,
		)
		securityGroupIds, err = querySecurityGroups(
			ctx,
			client,
			securityGroupTagKey,
			securityGroupTagValue,
		)
	}

	if err == nil {
		cache.Set(SecurityGroupCacheKey, securityGroupIds, defaultCacheExpireTime)
	}
	return
}

// Return security groups to be associated with worker nodes:
//
//  1. If `aws.securityGroups` is defined use these security groups IDs
//  2. If `aws.securityGroupSelector.tagKey` is defined, use the key/value to
//     query the tagged security groups
//  3. Otherwise use elotl.co/nodeless-cluster/name=<cluster name> to query the
//     tagged security groups
//
// Errors if no security group can be found.
func (c *CloudProviderAWS) getWorkerNodeSecurityGroups(
	ctx context.Context,
) (securityGroupIds []string, err error) {
	return queryNodeSecurityGroups(
		ctx,
		c.client,
		c.cache,
		c.securityGroups,
		c.securityGroupSelector,
		c.clusterName,
	)
}

func (c *CloudProviderAWS) getCluster(ctx context.Context) (*ekstypes.Cluster, error) {
	if value, found := c.cache.Get(ClusterDescriptionCacheKey); found {
		klog.V(4).Info("found cluster description in cache")
		return value.(*ekstypes.Cluster), nil
	}
	output, err := c.client.DescribeCluster(ctx, c.clusterName)

	if err != nil {
		return nil, err
	}

	c.cache.Set(ClusterDescriptionCacheKey, output.Cluster, time.Hour)

	return output.Cluster, nil
}

func (c *CloudProviderAWS) instanceTags(scaleRequest *cloudprovider.ScaleRequest) []ec2types.Tag {
	//nolint:prealloc
	tags := []ec2types.Tag{
		{
			Key:   aws.String("Name"),
			Value: aws.String(scaleRequest.NodeType.PoolName),
		},
		{
			Key:   aws.String("kubernetes.io/cluster/" + c.clusterName),
			Value: aws.String("owned"),
		},
		{
			Key:   aws.String(NodelessClusterResourceTagKey + "/" + c.clusterName),
			Value: aws.String("owned"),
		},
	}
	for _, m := range []map[string]string{c.nodeTags, scaleRequest.NodeLabels} {
		for key, value := range m {
			tags = append(tags,
				ec2types.Tag{Key: aws.String(key), Value: aws.String(value)},
			)
		}
	}
	return tags
}

// Return any suggested alternative zones from message.  Example msg excerpt: "You can currently get g5.12xlarge
// capacity by not specifying an Availability Zone in your request or choosing us-west-2b, us-west-2c."
func getAltZones(msg string) []string {
	var altZones []string
	for _, pattern := range altZonePatterns {
		altZoneMatch := pattern.FindStringSubmatch(msg)
		if len(altZoneMatch) == 3 {
			altZones = strings.Split(strings.ReplaceAll(altZoneMatch[2], " ", ""), ",")
			break
		}
	}
	return altZones
}

// Return error translated into Luna cloudprovider.ScaleUpError type if possible.
// For insufficient capacity, return any suggested alternative zones from error message.
func runInstanceError(
	err error, instanceType string, numNodes int, subnet string, spot bool,
) ([]string, error) {
	// https://aws.github.io/aws-sdk-go-v2/docs/handling-errors/
	var apiError smithy.APIError
	var altZones []string
	if errors.As(err, &apiError) {
		errorCode := apiError.ErrorCode()
		retErr := &cloudprovider.ScaleUpError{
			NumFailedNodes: numNodes,
			Subnet:         subnet,
			Spot:           spot,
		}
		switch errorCode {
		case EC2ErrorInsufficientFreeAddressesInSubnet:
			klog.Errorf(
				"RunInstances failed because of insufficient free addresses in subnet %s: %s",
				subnet, err)
			retErr.Code = cloudprovider.NodeCreationErrorInsufficientFreeAddresses
			return altZones, retErr
		case EC2ErrorInsufficientInstanceCapacity, EC2ErrorUnsupported, EC2ErrorInsufficientCapacity,
			EC2ErrorInsufficientHostCapacity, EC2ErrorSpotMaxPriceTooLow:
			klog.Errorf(
				"RunInstances failed because of insufficient capacity for instance type %s: %s",
				instanceType, err)
			altZones = getAltZones(err.Error())
			retErr.Code = cloudprovider.NodeCreationErrorOutOfCapacity
			return altZones, retErr
		case EC2ErrorMaxSpotInstanceCountExceeded:
			klog.Errorf(
				"RunInstances failed because of insufficient spot instance quota %s: %s",
				instanceType, err)
			retErr.Code = cloudprovider.NodeCreationErrorLimitExceeded
			return altZones, retErr
		default:
			klog.Errorf("RunInstances failed: %s %s", errorCode, err)
		}
	}
	return altZones, err
}

// Try running specified instances.  If successful, return their IDs as a comma-separated list, else return error.
// For insufficient capacity error, return any alternative zones which are reported to have capacity.
func (c *CloudProviderAWS) runInstances(
	ctx context.Context,
	securityGroups []string,
	subnet string,
	zoneAffineSubnet *string,
	zone string,
	userdata *string,
	shouldRunSpot bool,
	numNodes int,
	nodeTypeName string,
	instTags []ec2types.Tag,
	imageId *string,
	blockDeviceMappings []ec2types.BlockDeviceMapping,
) (*string, []string, error) {
	input := &ec2.RunInstancesInput{
		MaxCount: aws.Int32(int32(numNodes)),
		MinCount: aws.Int32(int32(numNodes)),
		IamInstanceProfile: &ec2types.IamInstanceProfileSpecification{
			Name: aws.String(c.nodeInstanceProfileName),
		},
		ImageId:          imageId,
		InstanceType:     ec2types.InstanceType(nodeTypeName),
		SecurityGroupIds: securityGroups,
		SubnetId:         aws.String(subnet),
		TagSpecifications: []ec2types.TagSpecification{
			{
				ResourceType: ec2types.ResourceTypeInstance,
				Tags:         instTags,
			},
		},
		UserData:            userdata,
		BlockDeviceMappings: blockDeviceMappings,
		MetadataOptions:     &c.metaData,
	}
	if shouldRunSpot {
		input.InstanceMarketOptions = &ec2types.InstanceMarketOptionsRequest{
			MarketType: ec2types.MarketTypeSpot,
			SpotOptions: &ec2types.SpotMarketOptions{
				SpotInstanceType: ec2types.SpotInstanceTypeOneTime,
			},
		}
	}
	if zoneAffineSubnet != nil && *zoneAffineSubnet == subnet {
		input.Placement = &ec2types.Placement{AvailabilityZone: &zone}
	}
	resp, err := c.client.RunInstances(ctx, input)

	var altZones []string
	if err != nil {
		altZones, err = runInstanceError(err, nodeTypeName, numNodes, subnet, shouldRunSpot)
		return nil, altZones, err
	}

	instanceIDs := make([]string, 0, len(resp.Instances))
	for _, i := range resp.Instances {
		instanceIDs = append(instanceIDs, aws.ToString(i.InstanceId))
	}
	instanceIDsList := strings.Join(instanceIDs, ",")
	klog.Infof("started %s instances", instanceIDsList)
	return &instanceIDsList, altZones, nil
}

// Get nodes with specified label and ready status
func (c *CloudProviderAWS) getReadyNodesWithLabel(nodeKey, nodeVal string) ([]*apiv1.Node, error) {
	var nodes []*apiv1.Node
	if c.nodeLister == nil {
		return nodes, fmt.Errorf("no nodeLister to use w/nodeKey %s nodeVal %s", nodeKey, nodeVal)
	}
	nodeLister := *c.nodeLister
	nodeLabelSet := labels.Set(map[string]string{nodeKey: nodeVal})
	nodeLabelSelector := labels.SelectorFromSet(nodeLabelSet)
	nodes, err := nodeLister.List(nodeLabelSelector)
	if err != nil {
		return nodes, err
	}
	readyNodes := make([]*apiv1.Node, 0)
	for _, n := range nodes {
		for _, cond := range n.Status.Conditions {
			if cond.Type == apiv1.NodeReady && cond.Status == apiv1.ConditionTrue {
				readyNodes = append(readyNodes, n)
				break
			}
		}
	}
	return readyNodes, nil
}

// Get pods with specified managedByVal label that include node selector set to nodeSelectorVal
func (c *CloudProviderAWS) getNodeSelectorPods(managedByVal, nodeSelectorVal string) ([]*apiv1.Pod, error) {
	var pods []*apiv1.Pod
	if c.podLister == nil {
		return pods, fmt.Errorf("no podLister to use w/managedByVal %s nodeSelectorVal %s",
			managedByVal, nodeSelectorVal)
	}
	podLister := *c.podLister
	lunaPodLabelSet := labels.Set(map[string]string{c.podManagedByKey: managedByVal})
	lunaPodLabelSelector := labels.SelectorFromSet(lunaPodLabelSet)
	lunaPods, err := podLister.List(lunaPodLabelSelector)
	if err != nil {
		return pods, fmt.Errorf("cannot list luna pods: %s", err)
	}
	for _, pod := range lunaPods {
		nodeSelector := pod.Spec.NodeSelector
		for k, v := range nodeSelector {
			if k == c.nodeSelectorKey && v == nodeSelectorVal {
				pods = append(pods, pod)
			}
		}
	}
	return pods, nil
}

func (c *CloudProviderAWS) updateSubnetMapForZoneSpread(
	ctx context.Context,
	nodesNeeded int,
	subNetIds []string,
	subnetMap map[string]int,
) error {
	subnets, zones, err := c.getSubnetsWithZones(ctx)
	if err != nil {
		return err
	}
	numNodes := nodesNeeded / len(zones)
	if nodesNeeded%len(zones) > 0 {
		numNodes += 1
	}
	for zone := range zones {
		subnetId := getSubnetInZone(subnets, zone) // will not be ""
		klog.V(3).Infof("Zone %s spread selected subnet: %s", zone, subnetId)
		subnetMap[subnetId] = numNodes
	}
	return nil
}

func (c *CloudProviderAWS) getSubnetInZoneFromIds(
	ctx context.Context,
	subNetIds []string,
	zone string,
) (string, error) {
	subnetId := ""
	subnets, err := c.getSubnetsFromIds(ctx, subNetIds)
	if err != nil {
		return subnetId, err
	}
	subnetId = getSubnetInZone(subnets, zone)
	if subnetId == "" {
		err = fmt.Errorf("no subnets in affine zone %s", zone)
	}
	return subnetId, err
}

func (c *CloudProviderAWS) getSubnetMapForScaleUp(
	ctx context.Context,
	scaleRequest *cloudprovider.ScaleRequest,
	subNetIds []string,
) (map[string]int, *string, error) {
	subnetMap := make(map[string]int)
	var zoneAffineSubnet *string

	// If scale request is bin-pack and isn't zone spread, bp zone spread support is enabled,
	// and no bp nodes are allocated, allocate a bp node per zone to support future zone spread.
	if !scaleRequest.IsBinSelect && !scaleRequest.ZoneSpread && c.binPackingZoneSpread {
		bpNodes, err := c.getReadyNodesWithLabel(c.nodeSelectorKey, scaleRequest.NodeType.PoolName)
		if err != nil {
			return subnetMap, zoneAffineSubnet, err
		}
		if len(bpNodes) == 0 {
			klog.V(3).Infof("Allocating initial bin pack nodes across zones for future zone spread")
			err := c.updateSubnetMapForZoneSpread(ctx, 1, subNetIds, subnetMap)
			if err != nil {
				return subnetMap, zoneAffineSubnet, err
			}
		}
	}

	switch {
	// If neither zone affinity nor spread: pick first subnet if needed.
	case len(scaleRequest.ZoneAffinity) == 0 && !scaleRequest.ZoneSpread:
		// Use any bp nodes allocated for future zone spread; allocate more nodes if needed
		if scaleRequest.NumNodes > len(subnetMap) {
			nodesToAllocate := scaleRequest.NumNodes - len(subnetMap)
			subnetId := subNetIds[0]
			klog.V(3).Infof("Selected first subnet: %s", subnetId)
			subnetMap[subnetId] += nodesToAllocate
		}
	// If zone affinity: pick subnet in affine zone [currently only support 1 affine zone].
	case len(scaleRequest.ZoneAffinity) > 0:
		zone := scaleRequest.ZoneAffinity[0]
		subnetId, err := c.getSubnetInZoneFromIds(ctx, subNetIds, zone)
		if err != nil {
			return subnetMap, zoneAffineSubnet, err
		}
		klog.V(3).Infof("Zone %s affine selected subnet: %s", zone, subnetId)
		zoneAffineSubnet = &subnetId
		subnetMap[subnetId] = scaleRequest.NumNodes
	// If zone spread: pick subnet for each zone hosting available subnets.
	default:
		err := c.updateSubnetMapForZoneSpread(ctx, scaleRequest.NumNodes, subNetIds, subnetMap)
		if err != nil {
			return subnetMap, zoneAffineSubnet, err
		}
	}
	return subnetMap, zoneAffineSubnet, nil
}

func (c *CloudProviderAWS) getBlockDeviceMappings(image *ec2types.Image) []ec2types.BlockDeviceMapping {
	var blockDeviceMappings []ec2types.BlockDeviceMapping
	if len(c.blockDeviceMappings) > 0 {
		blockDeviceMappings = c.blockDeviceMappings
	} else {
		blockDeviceMappings = image.BlockDeviceMappings
	}
	return blockDeviceMappings
}

func (c *CloudProviderAWS) ScaleUpNodePool(
	ctx context.Context,
	scaleRequest *cloudprovider.ScaleRequest,
	nodePoolName string,
) (*string, error) {
	var nodeType = &scaleRequest.NodeType

	nodeType.PoolName = nodePoolName // passed on scaling error call to ScaleDownNodePool
	if len(nodeType.SubnetLocations) == 0 {
		return nil, errors.New("no subnets returned from NodeType.SubnetLocations")
	}
	subNetIds := strings.Split(nodeType.SubnetLocations, ":")
	subnetMap, zoneAffineSubnet, err := c.getSubnetMapForScaleUp(ctx, scaleRequest, subNetIds)
	if err != nil {
		return nil, err
	}
	zone := ""
	if len(scaleRequest.ZoneAffinity) > 0 {
		zone = scaleRequest.ZoneAffinity[0]
	}

	image, err := c.findEksImage(ctx, nodeType)
	if err != nil {
		return nil, err
	}

	sgIds, err := c.getWorkerNodeSecurityGroups(ctx)
	if err != nil {
		return nil, err
	}

	var maxPods = scaleRequest.MaxPods
	// If max pods isn't set use the instance's default
	if maxPods == 0 {
		maxPods = nodeType.MaxPods
	} else if maxPods > nodeType.MaxPods {
		klog.Warningf(
			"Node type %s doesn't support %d max pods; setting max pods to %d.",
			nodeType.Name,
			scaleRequest.MaxPods,
			nodeType.MaxPods,
		)
		maxPods = nodeType.MaxPods
	}

	userdata, err := c.userData.Generate(
		c.clusterName,
		scaleRequest.NodeLabels,
		scaleRequest.NodeTaints,
		maxPods,
	)
	if err != nil {
		return nil, err
	}

	useSpotInstances := shouldRunSpotInstance(scaleRequest)
	instTags := c.instanceTags(scaleRequest)
	blockDeviceMappings := c.getBlockDeviceMappings(image)

	// Start requested instances for each subnet.  Multiple subnets -> zone spread.
	instanceIDsList, err := c.startRequestedInstances(
		ctx, scaleRequest, subnetMap, sgIds, zoneAffineSubnet, zone,
		userdata, useSpotInstances, instTags, image, blockDeviceMappings, subNetIds)
	if err != nil {
		return nil, err
	}

	return &instanceIDsList, nil
}

// Start requested instances for each subnet in subnetMap.  Multiple subnets -> zone spread.
func (c *CloudProviderAWS) startRequestedInstances(
	ctx context.Context,
	scaleRequest *cloudprovider.ScaleRequest,
	subnetMap map[string]int,
	sgIds []string,
	zoneAffineSubnet *string,
	zone string,
	userdata string,
	useSpotInstances bool,
	instTags []ec2types.Tag,
	image *ec2types.Image,
	blockDeviceMappings []ec2types.BlockDeviceMapping,
	subNetIds []string,
) (string, error) {
	instanceIDsList := ""
	instanceCount := 0
	for subnet, count := range subnetMap {
		instanceIDs, altZones, err := c.runInstances(
			ctx, sgIds, subnet, zoneAffineSubnet, zone, &userdata,
			useSpotInstances, count, scaleRequest.NodeType.Name, instTags, image.ImageId, blockDeviceMappings,
		)
		if err != nil {
			// If there are alternative zones (i.e., len(altZones) > 0) and no placement constraints for zone
			// affinity (i.e., zone == "") and zone spread (i.e., len(subnetMap) == 1), retry w/alt zone.
			if len(altZones) > 0 && zone == "" && len(subnetMap) == 1 {
				for _, altZone := range altZones {
					subnetId, altErr := c.getSubnetInZoneFromIds(ctx, subNetIds, altZone)
					if altErr != nil {
						continue
					}
					klog.Infof("Retrying RunInstances with alternative zone %s", altZone)
					instanceIDs, _, err = c.runInstances(
						ctx, sgIds, subnetId, &subnetId, zone, &userdata,
						useSpotInstances, count, scaleRequest.NodeType.Name, instTags, image.ImageId,
						blockDeviceMappings)
					if err == nil {
						break
					}
					klog.Warningf("Retrying %d RunInstances in alternative zone %s failed: %s", count, altZone, err)
				}
			}
			if err != nil {
				return instanceIDsList, err
			}
		}
		instanceIDsList += *instanceIDs + ","
		instanceCount += count
	}

	// Update scaleRequest node count to include any increase (e.g., for zone spread) for accurate tracking
	if instanceCount > scaleRequest.NumNodes {
		scaleRequest.NumNodes = instanceCount
	}

	instanceIDsList = strings.TrimSuffix(instanceIDsList, ",")
	return instanceIDsList, nil
}

func shouldRunSpotInstance(req *cloudprovider.ScaleRequest) bool {
	return req.NodeType.SpotSupported && req.Pricing.Spot()
}

// Called when scale up fails, to allow cloudprovider-specific code to reset the node pool node count
// back down to match the actual node count.  This is a no-op in AWS, which does not use node pools.
func (c *CloudProviderAWS) ScaleDownNodePool(
	ctx context.Context,
	nodePoolName string,
	scaleUpError *cloudprovider.ScaleUpError,
) error {
	return nil
}

// GetScaleUpRequestStatus - InstanceIDs is comma separated list of instance ids
func (c *CloudProviderAWS) GetScaleUpRequestStatus(
	ctx context.Context,
	instanceIDs *string,
) (cloudprovider.RequestStatus, *cloudprovider.ScaleUpError, error) {
	instanceIDsList := strings.Split(*instanceIDs, ",")
	// We use following assumptions to determine status:
	// 1. If all instances are in running state and has status OK, we consider request as succeeded
	// 2. If any instance is stopped, stopping, shutting down or terminated, we consider request as failed
	// 3. If there are no failed instances and any instance is initializing
	// or in state Pending, we consider request as in progress
	// 4. If we can't get instance statuses, we consider request to be in unknown state
	// all cases are covered in TestCloudProviderAWS_getUpdateStatus

	resp, err := c.client.DescribeInstanceStatus(ctx, instanceIDsList)
	if err != nil {
		return cloudprovider.RequestStatusUnknown, nil, err
	}
	if len(resp.InstanceStatuses) == 0 {
		return cloudprovider.RequestStatusUnknown, nil, nil
	}
	var failedNodes int
	var errMsg string
	var inProgressNodes int

	for _, status := range resp.InstanceStatuses {
		if status.SystemStatus.Status == ec2types.SummaryStatusOk &&
			status.InstanceState.Name == ec2types.InstanceStateNameRunning {
			continue
		}

		if status.SystemStatus.Status == ec2types.SummaryStatusInitializing ||
			status.InstanceState.Name == ec2types.InstanceStateNamePending {
			inProgressNodes++
		}

		if status.InstanceState.Name == ec2types.InstanceStateNameStopped ||
			status.InstanceState.Name == ec2types.InstanceStateNameStopping ||
			status.InstanceState.Name == ec2types.InstanceStateNameShuttingDown ||
			status.InstanceState.Name == ec2types.InstanceStateNameTerminated {
			errMsg += fmt.Sprintf(
				"%s State: %s SystemStatus: %s, ",
				aws.ToString(status.InstanceId), status.InstanceState.Name, status.SystemStatus.Status,
			)
			failedNodes++
		}
	}
	if failedNodes > 0 {
		return cloudprovider.RequestStatusFailed, &cloudprovider.ScaleUpError{
			Code:           cloudprovider.ErrorCode(strings.TrimSuffix(errMsg, ", ")),
			NumFailedNodes: failedNodes,
		}, nil
	}
	if inProgressNodes > 0 {
		return cloudprovider.RequestStatusInProgress, nil, nil
	}
	return cloudprovider.RequestStatusSucceeded, nil, nil

}

func rke2DescribeInstancesInput(providerId, region string) *ec2.DescribeInstancesInput {
	var privateDnsName = fmt.Sprintf(
		"%s.%s.compute.internal", strings.TrimPrefix(providerId, "rke2://"), region,
	)
	return &ec2.DescribeInstancesInput{
		Filters: []ec2types.Filter{{
			Name:   aws.String("private-dns-name"),
			Values: []string{privateDnsName},
		}},
	}
}

func queryRke2InstanceId(
	ctx context.Context,
	client AWSClient,
	providerID string,
	region string,
) (string, error) {
	var r, err = client.DescribeInstances(
		ctx, rke2DescribeInstancesInput(providerID, region),
	)
	if err != nil {
		return "", err
	}
	if len(r.Reservations) > 0 &&
		len(r.Reservations[0].Instances) > 0 &&
		r.Reservations[0].Instances[0].InstanceId != nil {
		return *r.Reservations[0].Instances[0].InstanceId, nil
	} else {
		return "", fmt.Errorf("RKE2 node with provider ID %s not found", providerID)
	}
}

func (c *CloudProviderAWS) getNodeInstanceId(
	ctx context.Context, providerId string,
) (string, error) {
	if strings.HasPrefix(providerId, "aws://") {
		return extractInstanceId(providerId)
	}
	if strings.HasPrefix(providerId, "rke2://") {
		return queryRke2InstanceId(ctx, c.client, providerId, c.region)
	}
	return "", fmt.Errorf("unknown provider ID format: %s", providerId)
}

func (c *CloudProviderAWS) TerminateNode(ctx context.Context, node *apiv1.Node) error {
	instanceId, err := c.getNodeInstanceId(ctx, node.Spec.ProviderID)
	if err != nil {
		return err
	}
	_, err = c.client.TerminateInstance(ctx, []string{instanceId})
	if err != nil {
		return err
	}
	return nil
}

func getDescribeInstancesInput(
	node *apiv1.Node,
	region string,
) (*ec2.DescribeInstancesInput, error) {
	var providerID = node.Spec.ProviderID
	if strings.HasPrefix(providerID, "aws://") {
		instanceId, err := extractInstanceId(providerID)
		if err != nil {
			klog.Errorf(
				"Error getting instanceId for node %s to check if cloud instance is terminated: %s",
				node.Name,
				err,
			)
			return nil, err
		}
		return &ec2.DescribeInstancesInput{InstanceIds: []string{instanceId}}, nil
	}
	if strings.HasPrefix(providerID, "rke2://") {
		return rke2DescribeInstancesInput(providerID, region), nil
	}
	return nil, fmt.Errorf(
		"unknown provider ID type for node %s: %s",
		node.Name,
		providerID,
	)
}

// K8s node has non-zero DeletionTimestamp & luna finalizer; check if cloud instance is terminated
func (c *CloudProviderAWS) IsCloudInstanceTerminated(ctx context.Context, node *apiv1.Node) bool {
	input, err := getDescribeInstancesInput(node, c.region)
	if err != nil {
		klog.Errorf("Error querying cloud instance state for node %s: %s", node.Name, err)
		return false
	}
	resp, err := c.client.DescribeInstances(ctx, input)
	if err != nil {
		if apierrors.IsNotFound(err) {
			return true
		}
		klog.Errorf("Error describing instance for node %s to check if cloud instance is terminated: %s", node.Name, err)
	} else if len(resp.Reservations) > 0 && len(resp.Reservations[0].Instances) > 0 {
		instanceInfo := resp.Reservations[0].Instances[0]
		klog.V(3).Infof("IsCloudInstanceTerminated: node %s is currently in state %s", node.Name, instanceInfo.State.Name)
		if instanceInfo.State.Name == ec2types.InstanceStateNameTerminated ||
			instanceInfo.State.Name == ec2types.InstanceStateNameShuttingDown {
			return true
		}
	}
	return false
}

func (c *CloudProviderAWS) isNodeInZoneSpreadCohort(
	nodeName, nodeManagedByVal string, cohortPods []*apiv1.Pod,
) bool {
	isBpNode := strings.HasSuffix(nodeManagedByVal, c.appSuffixBinPacking)
	if isBpNode {
		// Return false if bin pack node and bin pack zone spread not enabled
		if !c.binPackingZoneSpread {
			klog.V(3).Infof("Bin-pack node %s not in zone spread cohort; binPackingZoneSpread=false",
				nodeName)
			return false
		}
	} else {
		// Return false if bin select pod not zone spread (all bs cohort pods have same configuration)
		if !configuration.GetPodZoneSpread(cohortPods[0]) {
			klog.V(3).Infof("Bin-select node %s not in zone spread cohort; not zone spread pod",
				nodeName)
			return false
		}
	}
	return true
}

// A node is needed for zone spread if in an active zone spread cohort & will be only node in its zone.
// A zone spread cohort is 1+ nodes w/same nodeSelectorKey label that may run zone spread pods.
// A bin-pack node is in a zone spread cohort if the Luna option binPackingZoneSpread is set.
// A bin-select node is in a zone spread cohort if cohort is running a Luna-placed pod w/zone-spread.
// The zone spread cohort is active if it is running 1+ luna pods.
func (c *CloudProviderAWS) IsNodeNeededForZoneSpread(
	ctx context.Context, node *apiv1.Node, unneededNodes []*apiv1.Node, minNodeCountPerZone uint,
) bool {
	nodeName := node.GetName()

	// Nodes that are marked Unschedulable are not useful in supporting zone spread
	if node.Spec.Unschedulable {
		klog.V(3).Infof("Node %s not considered for zone spread because it is unschedulable", nodeName)
		return false
	}

	// Return false if no active luna pods running on cohort nodes
	if minNodeCountPerZone > 0 {
		klog.Errorf("IsNodeNeededForZoneSpread node %s called w/minNodeCountPerZone=%d; treating as 0",
			nodeName, minNodeCountPerZone)
	}
	nodeManagedByVal := node.GetLabels()[c.nodeManagedByKey]
	destinationId := node.GetLabels()[c.nodeSelectorKey]
	cohortPods, err := c.getNodeSelectorPods(nodeManagedByVal, destinationId)
	if err != nil {
		klog.Errorf("IsNodeNeededForZoneSpread node %s: cannot list luna pods matching node selector: %s",
			nodeName, err)
		return false
	}
	if len(cohortPods) == 0 {
		klog.V(3).Infof("IsNodeNeededForZoneSpread node %s unneeded; no active luna pods", nodeName)
		return false
	}

	// Return false if node not in zone spread cohort
	if !c.isNodeInZoneSpreadCohort(nodeName, nodeManagedByVal, cohortPods) {
		return false
	}

	// Get cohort nodes
	cohortNodes, err := c.getReadyNodesWithLabel(c.nodeSelectorKey, destinationId)
	if err != nil {
		klog.Errorf("IsNodeNeededForZoneSpread node %s: cannot list matching node selector nodes: %s",
			nodeName, err)
		return false
	}
	klog.V(3).Infof("IsNodeNeededForZoneSpread node %s: got %d cohort nodes for dest %s", nodeName,
		len(cohortNodes), destinationId)

	// Determine if node will be the only one in its zone.
	nodesByZone := getNodesByZone(cohortNodes)
	nodeZone := node.GetLabels()[configuration.ZoneLabelKey]
	currentSize := len(nodesByZone[nodeZone])
	nodeNeeded := currentSize == 1 || isEffectiveCurrentSize1(
		currentSize,
		c.nodeSelectorKey,
		destinationId,
		nodeZone,
		unneededNodes,
	)
	klog.V(3).Infof("IsNodeNeededForZoneSpread node %s returning %v", nodeName, nodeNeeded)
	return nodeNeeded
}

// Note: We need to get the node’s configuration by cloning another node because we don’t have the node requirements
// for maintaining zone spread, i.e., no pod placement request is coming in with requirements.
func (c *CloudProviderAWS) cloneNodeIntoZone(
	ctx context.Context,
	zone string,
	subnets []ec2types.Subnet,
	sgIds []string,
	nodeToClone *apiv1.Node,
	nodeTaints []apiv1.Taint,
	maxPods uint,
) (*string, error) {
	nodeName := nodeToClone.GetName()
	klog.Infof("cloneNodeIntoZone cloning %s into zone %s", nodeName, zone)

	subnet := getSubnetInZone(subnets, zone)
	if subnet == "" {
		return nil, fmt.Errorf("cannot get subnet in zone %s", zone)
	}
	instanceId, err := c.getNodeInstanceId(ctx, nodeToClone.Spec.ProviderID)
	if err != nil {
		return nil, fmt.Errorf("node %s cannot extract instance id: %s", nodeName, err)
	}

	input := &ec2.DescribeInstancesInput{InstanceIds: []string{instanceId}}
	resp, err := c.client.DescribeInstances(ctx, input)
	if err == nil && len(resp.Reservations) > 0 && len(resp.Reservations[0].Instances) > 0 {
		instanceInfo := resp.Reservations[0].Instances[0]

		respImage, err := c.client.DescribeImage(ctx, *instanceInfo.ImageId, instanceInfo.Architecture)
		if err == nil && len(respImage.Images) > 0 {
			blockDeviceMappings := c.getBlockDeviceMappings(&respImage.Images[0])

			userdata, err := c.userData.Generate(
				c.clusterName,
				updateLabels(c.nodeKeyPrefix, nodeToClone.GetLabels()),
				nodeTaints,
				maxPods,
			)
			if err != nil {
				return nil, err
			}

			instanceIDs, _, err := c.runInstances(
				ctx,
				sgIds,
				subnet,
				nil,
				zone,
				&userdata,
				instanceInfo.InstanceLifecycle == "spot",
				1,
				string(instanceInfo.InstanceType),
				updateTags(instanceInfo.Tags),
				instanceInfo.ImageId,
				blockDeviceMappings,
			)
			if err != nil {
				return nil, fmt.Errorf("node %s runInstances err: %s", nodeName, err)
			}
			klog.Infof("cloneNodeIntoZone: started clone instanceId %s instanceIDs %s", instanceId, *instanceIDs)
			return instanceIDs, nil
		} else {
			return nil, fmt.Errorf("node %s unexpected image description or err: %s", nodeName, err)
		}
	}
	return nil, fmt.Errorf("node %s unexpected instance description or err: %s", nodeName, err)
}

func (c *CloudProviderAWS) addNodeInEmptyZone(
	ctx context.Context,
	destinationId string,
	cohortNodes []*apiv1.Node,
	zones map[string]struct{},
	subnets []ec2types.Subnet,
	sgIds []string,
	nodeToClone *apiv1.Node,
	scaleRequests map[string]*cloudprovider.ScaleRequest,
	nodeTaints []apiv1.Taint,
	maxPods uint,
) {
	nodeName := nodeToClone.GetName()
	nodesByZone := getNodesByZone(cohortNodes)
	for zone := range zones {
		if len(nodesByZone[zone]) == 0 {
			// Use existing internalId, embedded in cloned userdata, w/full node count for Luna tracking
			internalId := cohortNodes[0].GetLabels()[cloudprovider.ScaleRequestNodeLabelKey]
			internalIdNodes, err := c.getReadyNodesWithLabel(cloudprovider.ScaleRequestNodeLabelKey, internalId)
			if err != nil {
				klog.Errorf("MaintainMinNodesForZoneSpread node %s: cannot get internalId nodes: %s",
					nodeName, err)
				break
			}
			instanceIDs, err := c.cloneNodeIntoZone(ctx, zone, subnets, sgIds, cohortNodes[0], nodeTaints, maxPods)
			if err != nil {
				klog.Errorf("cloneNodeIntoZone err: %s", err)
			} else {
				// Return scale request to prevent future redundant node clone operations
				scaleRequest := cloudprovider.NewScaleRequest(
					len(internalIdNodes)+1,
					cloudprovider.RequestStatusInProgress,
					maxPods,
					nil, /* annotations */
				)
				scaleRequest.InternalId = internalId
				scaleRequest.NodeDestinationId = destinationId
				scaleRequest.ProviderRequestId = *instanceIDs
				scaleRequests[destinationId] = scaleRequest
				klog.V(2).Infof("MaintainMinNodesForZoneSpread node %s: adding scale request %s for %s",
					nodeName, internalId, destinationId)
			}
			break // Handle one empty zone at a time for cohortNodes
		}
	}
}

func scaleRequestInFlight(requestStatus cloudprovider.RequestStatus) bool {
	return requestStatus == cloudprovider.RequestStatusInProgress ||
		requestStatus == cloudprovider.RequestStatusPlanned ||
		requestStatus == cloudprovider.RequestStatusUnknown
}

// Returns true if MaintainMinNodesForZoneSpread should skip node-add due cohort scale requests, else returns false.
func (c *CloudProviderAWS) skipCohortScaleRequests(
	ctx context.Context, nodeName, destinationId string, cohortScaleRequests []*cloudprovider.ScaleRequest,
) bool {
	for _, scaleRequest := range cohortScaleRequests {
		if scaleRequestInFlight(scaleRequest.Status) && scaleRequest.ProviderRequestId != "" {
			// Maintaining min nodes for zone spread is best effort.  If scale request fails, not triggering
			// nodemanager handleScaleUpError, which will be triggered if scale up for pod placement fails.
			currentStatus, _, err := c.GetScaleUpRequestStatus(ctx, &scaleRequest.ProviderRequestId)
			if err != nil {
				klog.V(2).Infof("MaintainMinNodesForZoneSpread node %s skip: scale request %s for %s err %s",
					nodeName, scaleRequest.InternalId, destinationId, err)
				return true
			}
			scaleRequest.Status = currentStatus
		}
		if scaleRequestInFlight(scaleRequest.Status) || scaleRequest.Status == cloudprovider.RequestStatusFailed {
			klog.V(2).Infof("MaintainMinNodesForZoneSpread node %s skip: scale request %s for %s status %s",
				nodeName, scaleRequest.InternalId, destinationId, scaleRequest.Status)
			return true
		}
		// a non-failed completed scale request does not inhibit MaintainMinNodesForZoneSpread
	}
	return false
}

// Invoked separately by luna instance bin pack and select loops to ensure min nodes for zone spread.
// Clones existing nodes when needed.
func (c *CloudProviderAWS) MaintainMinNodesForZoneSpread(
	ctx context.Context,
	scaleRequests map[string]*cloudprovider.ScaleRequest,
	minNodeCountPerZone uint,
	appName string,
	nodeTaints []apiv1.Taint,
	maxPods uint,
) {
	// Get nodes managed by current luna instance, as per appName for bp or bs
	managedNodes, err := c.getReadyNodesWithLabel(c.nodeManagedByKey, appName)
	if err != nil {
		klog.Errorf("MaintainMinNodesForZoneSpread: cannot list luna managed nodes: %s", err)
		return
	}

	// Get subnets and associated zones, get security groups
	subnets, zones, err := c.getSubnetsWithZones(ctx)
	if err != nil {
		klog.Errorf("MaintainMinNodesForZoneSpread: cannot get zones from subnets: %s", err)
		return
	}
	sgIds, err := c.getWorkerNodeSecurityGroups(ctx)
	if err != nil {
		klog.Errorf("MaintainMinNodesForZoneSpread: cannot get security group ids: %s", err)
		return
	}

	// Organize nodes as cohort node sets based on destination id
	cohortNodeSets := make(map[string][]*apiv1.Node, 0)
	for _, node := range managedNodes {
		destinationId := node.GetLabels()[c.nodeSelectorKey]
		cohortNodeSets[destinationId] = append(cohortNodeSets[destinationId], node)
	}

	// Organize outstanding scaleRequests based on destination id, which for bin packing == npName
	cohortScaleRequests := make(map[string][]*cloudprovider.ScaleRequest, 0)
	for npName, scaleRequest := range scaleRequests {
		if scaleRequest.NodeDestinationId != "" {
			cohortScaleRequests[scaleRequest.NodeDestinationId] =
				append(cohortScaleRequests[scaleRequest.NodeDestinationId], scaleRequest)
		} else {
			cohortScaleRequests[npName] =
				append(cohortScaleRequests[npName], scaleRequest)
		}
	}

	// For any active zone spread cohort node set, ensure at least one node per zone
	for destinationId, cohortNodes := range cohortNodeSets {
		nodeName := cohortNodes[0].GetName()
		if _, ok := cohortScaleRequests[destinationId]; ok && len(cohortScaleRequests[destinationId]) > 0 {
			skipForScaleRequests := c.skipCohortScaleRequests(
				ctx, nodeName, destinationId, cohortScaleRequests[destinationId])
			if skipForScaleRequests {
				continue
			}
		}

		cohortPods, err := c.getNodeSelectorPods(appName, destinationId)
		if err != nil {
			klog.Errorf("MaintainMinNodesForZoneSpread node %s: cannot list luna cohort pods: %s",
				nodeName, err)
			continue
		}
		if len(cohortPods) == 0 {
			klog.V(3).Infof("MaintainMinNodesForZoneSpread node %s: no active luna cohort pods",
				nodeName)
			continue
		}
		if !c.isNodeInZoneSpreadCohort(nodeName, appName, cohortPods) {
			continue
		}

		// If an empty zone in the zone spread cohort, clone a cohort node from another zone
		c.addNodeInEmptyZone(
			ctx,
			destinationId,
			cohortNodes,
			zones,
			subnets,
			sgIds,
			cohortNodes[0],
			scaleRequests,
			nodeTaints,
			maxPods,
		)
	}
}

func (a *CloudProviderAWS) IsFamily(instanceTypeName string, family string) bool {
	var fam, ok = instanceTypeFamily(instanceTypeName)
	return (ok && fam == family)
}
