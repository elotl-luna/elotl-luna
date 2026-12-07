// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"fmt"
	"strings"

	"github.com/elotl-luna/elotl-luna/pkg/configuration"

	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	v1 "k8s.io/api/core/v1"
	"k8s.io/klog/v2"
)

func extractInstanceId(providerId string) (string, error) {
	providerIdParts := strings.Split(providerId, "/")
	if len(providerIdParts) <= 1 {
		return "", fmt.Errorf("cannot extract instance-id from %s", providerId)
	}
	return providerIdParts[len(providerIdParts)-1], nil
}

var armInstanceFamilies = map[string]struct{}{
	// To list Arm instance families in one region:
	//
	//     aws ec2 describe-instance-types --output json \
	//         --filters=Name=processor-info.supported-architecture,Values=arm64 \
	//         --query='InstanceTypes[*].InstanceType' | \
	//     jq -r '.[]' | sed 's#\.\w\+$##' | sort -u
	//
	// for Arm instance families in all regions:
	// REGIONS=$(aws ec2 describe-regions --output json | jq '.Regions[].RegionName')
	// for region in $REGIONS;
	//   do aws ec2 describe-instance-types --output json \
	//     --filters=Name=processor-info.supported-architecture,Values=arm64 \
	//     --region=$region | jq '[.InstanceTypes[].InstanceType] | join(",")' >> arm_instances.txt;
	//   done
	"a1":     {}, // Not supported on AL2023
	"c6g":    {},
	"c6gd":   {},
	"c6gn":   {},
	"c7g":    {},
	"c7gd":   {},
	"c7gn":   {},
	"c8g":    {},
	"c8gb":   {},
	"c8gd":   {},
	"c8gn":   {},
	"g5g":    {},
	"hpc7g":  {},
	"i4g":    {},
	"i8g":    {},
	"i8ge":   {},
	"im4gn":  {},
	"is4gen": {},
	"m6g":    {},
	"m6gd":   {},
	"m7g":    {},
	"m7gd":   {},
	"m8g":    {},
	"m8gb":   {},
	"m8gd":   {},
	"m8gn":   {},
	"r6g":    {},
	"r6gd":   {},
	"r7g":    {},
	"r7gd":   {},
	"r8g":    {},
	"r8gb":   {},
	"r8gd":   {},
	"r8gn":   {},
	"t4g":    {},
	"x2gd":   {},
	"x8g":    {},
}

var nvidiaGpuInstanceFamilies = map[string]struct{}{
	"g3":        {},
	"g3s":       {},
	"g4dn":      {},
	"g5":        {},
	"g5g":       {},
	"g6":        {},
	"g6e":       {},
	"g7e":       {},
	"gr6":       {},
	"p3":        {},
	"p3dn":      {},
	"p4d":       {},
	"p4de":      {},
	"p5":        {},
	"p5e":       {},
	"p5en":      {},
	"p6-b200":   {},
	"p6-b300":   {},
	"p6e-gb200": {},
}

var fractionalGpuInstanceFamilies = map[string]struct{}{
	"g6f":  {},
	"gr6f": {},
}

var amdGpuInstanceFamilies = map[string]struct{}{
	"g4ad": {},
	"vt1":  {},
}

var neuronGpuInstanceFamilies = map[string]struct{}{
	"inf1":  {},
	"inf2":  {},
	"trn1":  {},
	"trn1n": {},
	"trn2":  {},
}

var intelGpuInstanceFamilies = map[string]struct{}{
	"dl1": {},
}

var qualcommGpuInstanceFamilies = map[string]struct{}{
	"dl2q": {},
}

var fpgaInstanceFamilies = map[string]struct{}{
	"f1": {},
	"f2": {},
}

func instanceTypeFamily(instanceTypeName string) (string, bool) {
	var family, _, ok = strings.Cut(instanceTypeName, ".")
	if !ok {
		klog.Warningf("Unable to parse instance type: %s", instanceTypeName)
	}
	return family, ok
}

func isArmInstanceType(instanceTypeName string) bool {
	var family, ok = instanceTypeFamily(instanceTypeName)
	if !ok {
		return false
	}
	_, ok = armInstanceFamilies[family]
	return ok
}

// https://docs.aws.amazon.com/linux/al2023/ug/system-requirements.html
func isUnsupportedAL2023InstanceType(instanceTypeName string) bool {
	return strings.HasPrefix(instanceTypeName, "a1.")
}

func isUnsupportedAcceleratorInstanceType(instanceTypeName string, gpuLabel string) bool {
	x := strings.SplitN(instanceTypeName, ".", 2)
	if len(x) < 1 {
		return false
	}

	if gpuLabel == configuration.AmdGpuLabel {
		if _, ok := nvidiaGpuInstanceFamilies[x[0]]; ok {
			return ok
		}
	}

	if gpuLabel == configuration.NvidiaGpuLabel {
		if _, ok := amdGpuInstanceFamilies[x[0]]; ok {
			return ok
		}
	}
	if _, ok := fractionalGpuInstanceFamilies[x[0]]; ok {
		return ok
	}
	if _, ok := neuronGpuInstanceFamilies[x[0]]; ok {
		return ok
	}
	if _, ok := intelGpuInstanceFamilies[x[0]]; ok {
		return ok
	}
	if _, ok := qualcommGpuInstanceFamilies[x[0]]; ok {
		return ok
	}
	_, ok := fpgaInstanceFamilies[x[0]]
	return ok
}

func isMetalInstanceType(instanceTypeName string) bool {
	return strings.Contains(instanceTypeName, "metal")
}

func getSubnetInZone(subnets []ec2types.Subnet, zone string) string {
	for _, sn := range subnets {
		klog.V(4).Infof("comparing subnet zone %s with zone %s", *sn.AvailabilityZone, zone)
		if *sn.AvailabilityZone == zone {
			klog.V(4).Infof("found subnet %s in zone %s", *sn.SubnetId, zone)
			return *sn.SubnetId
		}
	}
	klog.V(4).Infof("found no subnet in zone %s", zone)
	return ""
}

func getNodesByZone(cohortNodes []*v1.Node) map[string][]*v1.Node {
	nodesByZone := make(map[string][]*v1.Node, 0)
	for _, cohortNode := range cohortNodes {
		cohortNodeZone := cohortNode.GetLabels()[configuration.ZoneLabelKey]
		nodesByZone[cohortNodeZone] = append(nodesByZone[cohortNodeZone], cohortNode)
	}
	return nodesByZone
}

// Check if currentSize==1, if reduced by nodes already designated as unneeded having same nodeSelectorVal & zone
func isEffectiveCurrentSize1(
	currentSize int,
	nodeSelectorKey string,
	nodeSelectorVal,
	zone string,
	unneededNodes []*v1.Node) bool {
	for _, unneededNode := range unneededNodes {
		unneededNSVal := unneededNode.GetLabels()[nodeSelectorKey]
		unneededZone := unneededNode.GetLabels()[configuration.ZoneLabelKey]
		if unneededNSVal == nodeSelectorVal && unneededZone == zone {
			currentSize -= 1
			if currentSize == 1 {
				return true
			}
		}
	}
	return false
}

// Remove tags with "aws:" prefix
func updateTags(tags []ec2types.Tag) []ec2types.Tag {
	updatedTags := make([]ec2types.Tag, 0)
	for _, tag := range tags {
		if !strings.HasPrefix(*tag.Key, "aws:") {
			updatedTags = append(updatedTags, tag)
		}
	}
	return updatedTags
}

// Remove any labels that don't start with node.elotl.co/
func updateLabels(prefix string, nodeLabels map[string]string) map[string]string {
	updatedLabels := make(map[string]string, 0)
	for nodeKey, nodeValue := range nodeLabels {
		if strings.HasPrefix(nodeKey, prefix) {
			updatedLabels[nodeKey] = nodeValue
		}
	}
	return updatedLabels
}
