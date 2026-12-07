// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"

	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"k8s.io/apimachinery/pkg/util/rand"
	"k8s.io/klog/v2"
)

//go:embed data
var fs embed.FS

type SpotPrice struct {
	Zone  string  `json:"zone"`
	Price float64 `json:"price"`
}

type InstanceType struct {
	TypeName      string      `json:"type"`
	CPU           int         `json:"cpusPerVm"`
	MemGB         float64     `json:"memPerVm"`
	GPU           float64     `json:"gpusPerVm"`
	OnDemandPrice float64     `json:"onDemandPrice"`
	SpotPrices    []SpotPrice `json:"spotPrice"` // only used to get zones that contain instance type

	AvailableMilliCpu int
	AvailableMemoryGB float64

	MaxPods         uint
	GpuManufacturer string
	GpuSku          string
	SpotSupported   bool

	// If SpotPriceRatio > 0.0, these fields were populated from spot advisor data
	SpotPriceRatio      float64
	SpotInterruptBucket SpotInterruptBucket
}

type RegionFile struct {
	Products []InstanceType `json:"products"`
}

type instanceTypeExtraData struct {
	GpuManufacturer string
	GpuSku          string
	SpotSupported   bool
	MaxPods         uint
}

func getLocationStringFromSubnets(locations []string, subnets []ec2types.Subnet) string {
	subnetsInCommonLocations := make([]string, 0)
	for _, subnet := range subnets {
		for _, zone := range locations {
			if zone == *subnet.AvailabilityZone {
				subnetsInCommonLocations = append(subnetsInCommonLocations, *subnet.SubnetId)
			}
		}
	}

	return strings.Join(subnetsInCommonLocations, ":")
}

// Node group names are limited to 63 characters.
func nodePoolName(clusterId string) string {
	const nameCharLimit = 63
	const uidLen = 8
	if len(clusterId) > nameCharLimit-uidLen {
		clusterId = clusterId[:nameCharLimit-uidLen-1]
	}
	return fmt.Sprintf("%s-%s", clusterId, rand.String(uidLen))
}

func (i *InstanceType) NodeType(
	clusterName string,
	subnets []ec2types.Subnet,
	maxSpotPriceRatio float64,
	maxSpotInterruptBucket SpotInterruptBucket,
) cloudprovider.NodeType {
	var arch = cloudprovider.Amd64Architecture
	// isArmInstanceType uses hardcoded instance prefixes.
	// This needs to be kept up to date whenever AWS instance types are refreshed.
	if isArmInstanceType(i.TypeName) {
		arch = cloudprovider.Arm64Architecture
	}

	locations := make([]string, 0, len(i.SpotPrices))
	for _, sp := range i.SpotPrices {
		locations = append(locations, sp.Zone)
	}
	locationString := getLocationStringFromSubnets(locations, subnets)

	spotPrice := 0.0 // If spotPrice==0.0, node mgr computes spot price using configured ratio of OnDemandPrice.
	spotSupported := i.SpotSupported
	if spotSupported && i.SpotPriceRatio > 0.0 { // i.SpotPriceRatio > 0.0 -> spot advisor data available.
		if i.SpotPriceRatio > maxSpotPriceRatio || i.SpotInterruptBucket > maxSpotInterruptBucket {
			klog.V(4).Infof("Filtering %s since either spot price ratio %f>%f or spot interrupt bucket %d>%d",
				i.TypeName, i.SpotPriceRatio, maxSpotPriceRatio, i.SpotInterruptBucket, maxSpotInterruptBucket)
			spotSupported = false
		} else {
			spotPrice = i.SpotPriceRatio * i.OnDemandPrice
		}
	}
	klog.V(4).Infof("For %s with spotSupported=%v, SpotPriceRatio=%f, and OnDemandPrice=%f, setting spotPrice to %f",
		i.TypeName, spotSupported, i.SpotPriceRatio, i.OnDemandPrice, spotPrice)

	return cloudprovider.NodeType{
		Name:              i.TypeName,
		Architecture:      arch,
		PoolName:          nodePoolName(clusterName),
		Cpu:               i.CPU,
		Memory:            i.MemGB,
		Gpu:               int(math.Floor(i.GPU)), // Luna is not allocating fractional GPUs
		GpuType:           i.GpuSku,
		AvailableMilliCpu: i.AvailableMilliCpu,
		AvailableMemoryGB: i.AvailableMemoryGB,
		MaxPods:           i.MaxPods,
		SubnetLocations:   locationString,
		OnDemandPrice:     i.OnDemandPrice,
		SpotPrice:         spotPrice,
		SpotSupported:     spotSupported,
	}
}

func (i *InstanceType) satisfiesCapacityRequirements(req *cloudprovider.NodeTypeRequirements) bool {
	maxGPUs := 0 // 0 -> no maximum set
	if req.PodConfiguration != nil {
		if i.GPU > 0 && !req.PodConfiguration.IsGPUSkuConsidered(i.GpuSku) {
			klog.V(3).Infof("Skipping %s because it doesn't have an acceptable GPU SKU", i.GpuSku)
			return false
		}
		if req.SpotRequired() && !i.SpotSupported {
			klog.V(3).Infof("Skipping %s since spot required", i.TypeName)
			return false
		}
		maxGPUs = req.PodConfiguration.MaxGPUs
	}

	requiredCPUInMillicores := req.Cpu.MilliValue()
	requiredMemoryInGB := float64(req.Memory.Value()) / (1024 * 1024 * 1024)

	enoughCpu := int64(i.AvailableMilliCpu) > requiredCPUInMillicores
	enoughMem := i.AvailableMemoryGB > requiredMemoryInGB
	enoughGpu := cloudprovider.SatisfiesGPU(req.GPU, req.GPUSlices, int64(i.GPU), maxGPUs)
	enoughPods := i.MaxPods >= req.NumPods
	matching := enoughCpu && enoughMem && enoughGpu && enoughPods
	return matching
}

func (i *InstanceType) satisfiesSpec(spec *cloudprovider.NodeTypeSpec) bool {
	maxGPUs := 0 // 0 -> no maximum set
	return (int64(i.CPU*1000) >= spec.Cpu.MilliValue() &&
		i.MemGB >= float64(spec.Memory.Value())/1024/1024/1024 &&
		cloudprovider.SatisfiesGPU(spec.GPU, spec.GPUSlices, int64(i.GPU), maxGPUs) &&
		i.MaxPods >= spec.NumPods)
}

func LoadAWSInstanceTypesData(
	ctx context.Context,
	region string,
	client AWSClient,
	gpuLabel string,
) ([]InstanceType, error) {
	products, err := getInstanceTypeBasicData(region)
	if err != nil {
		return nil, err
	}

	instanceTypesExtraData, err := getInstanceTypeExtraData(ctx, client)
	if err != nil {
		return nil, err
	}

	result := make([]InstanceType, 0, len(products.Products))
	for _, product := range products.Products {
		if isMetalInstanceType(product.TypeName) {
			// Metal instances cannot be run in EKS clusters
			continue
		}

		if isUnsupportedAcceleratorInstanceType(product.TypeName, gpuLabel) {
			continue
		}

		if isUnsupportedAL2023InstanceType(product.TypeName) {
			continue
		}

		extraData, ok := instanceTypesExtraData[ec2types.InstanceType(product.TypeName)]
		if !ok {
			// skip if extra is missing for given instance type
			// data fetched from API is more likely to be up to date than data from the prices file
			klog.Warningf("Missing extra data for instance type: %s", product.TypeName)
			continue
		}

		product.MaxPods = extraData.MaxPods
		product.GpuManufacturer = extraData.GpuManufacturer
		product.GpuSku = extraData.GpuSku
		product.SpotSupported = extraData.SpotSupported
		product.AvailableMilliCpu = product.CPU*1000 - CalculateSystemReservedCpuMillicores(product.CPU)

		// Assumes 92.5% of instance memory is available to EC2
		// source: https://github.com/aws/karpenter/blob/fdb0b0f4409f7b9b6d3158820d3ecbe7e79719ed/pkg/cloudprovider/aws/instancetype.go#L30
		const EC2VMAvailableMemoryFactor = .925
		product.AvailableMemoryGB = (product.MemGB*EC2VMAvailableMemoryFactor -
			CalculateSystemReservedMemoryInGB(extraData.MaxPods))

		klog.V(4).Infof("Adding AWS instance %+v", product)
		result = append(result, product)
	}

	return result, nil
}

func CalculateSystemReservedCpuMillicores(cpu int) int {
	// For CPU resources, EKS copies the GKE implementation and reserves:
	// 6% of the first core
	// 1% of the next core (up to 2 cores)
	// 0.5% of the next 2 cores (up to 4 cores)
	// 0.25% of any cores above 4 cores
	// source: https://learnk8s.io/allocatable-resources
	switch cpu {
	case 1:
		return 60
	case 2:
		return 70
	case 3:
		return 75
	case 4:
		return 80
	default:
		millicores := float64(cpu-4) * 2.5
		return 80 + int(math.Ceil(millicores))
	}
}

func CalculateSystemReservedMemoryInGB(maxPods uint) float64 {
	// System reserved memory = Kubelet reserved + OS reserved + eviction threshold
	// Kubelet reserved = 255Mi + 11MiB * 29 = 574MiB
	// OS reserved = 100 Mb
	// Eviction threshold = 100 Mb
	// source 1: https://learnk8s.io/allocatable-resources
	// source 2: https://github.com/awslabs/amazon-eks-ami/blob/master/files/bootstrap.sh#L438

	const evictionThreshold float64 = 100.

	const osReserved float64 = 100.

	kubeletReserved := 255.0 + 11*float64(maxPods)

	return (kubeletReserved + evictionThreshold + osReserved) / 1024
}

func getInstanceTypeBasicData(region string) (products *RegionFile, err error) {
	filePath := "data/" + region + ".json"
	instanceTypesContent, err := fs.ReadFile(filePath)
	if err != nil {
		klog.Errorf("Cannot read instance type from %s: %s", filePath, err)
		return nil, err
	}
	err = json.Unmarshal(instanceTypesContent, &products)
	if err != nil {
		return nil, err
	}
	return products, nil
}

func getInstanceTypeExtraData(ctx context.Context, client AWSClient) (instanceTypesExtraData map[ec2types.InstanceType]instanceTypeExtraData, err error) {
	resp, err := client.DescribeInstanceTypes(ctx, nil)
	if err != nil {
		return nil, err
	}
	instanceTypesExtraData = make(map[ec2types.InstanceType]instanceTypeExtraData)
	for _, it := range resp {
		var extraData instanceTypeExtraData

		if it.GpuInfo != nil && len(it.GpuInfo.Gpus) > 0 {
			extraData.GpuManufacturer = *it.GpuInfo.Gpus[0].Manufacturer
			extraData.GpuSku = strings.ToUpper(aws.ToString(it.GpuInfo.Gpus[0].Name))
		}

		spotSupported := false
		for _, v := range it.SupportedUsageClasses {
			if v == ec2types.UsageClassTypeSpot {
				spotSupported = true
			}
		}
		if spotSupported {
			extraData.SpotSupported = spotSupported
		}

		if it.NetworkInfo != nil {
			extraData.MaxPods = maxPods(it.NetworkInfo)
		}

		if extraData != (instanceTypeExtraData{}) {
			instanceTypesExtraData[it.InstanceType] = extraData
		}
	}
	return instanceTypesExtraData, nil
}

func maxPods(ni *ec2types.NetworkInfo) uint {
	// The number of pods per node is calculated using the formula:
	// max number of ENIs * (IPv4 Addresses per ENI -1) + 2
	// https://github.com/awslabs/amazon-eks-ami/blob/master/files/eni-max-pods.txt#L20
	return uint(*ni.MaximumNetworkInterfaces*(*ni.Ipv4AddressesPerInterface-1) + 2)
}
