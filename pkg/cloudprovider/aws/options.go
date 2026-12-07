// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"time"
)

type SecurityGroupSelector struct {
	TagKey   string `yaml:"tagKey"`
	TagValue string `yaml:"tagValue"`
}

type Options struct {
	SpotSqsQueueName     string        `yaml:"spotSqsQueueName"`
	SpotEventsLoopPeriod time.Duration `yaml:"spotEventsLoopPeriod"`
	NodeInstanceProfile  string        `yaml:"nodeInstanceProfile"`

	AmiIdGeneric    string `yaml:"amiIdGeneric"`
	AmiIdGenericArm string `yaml:"amiIdGenericArm"`
	AmiIdGpu        string `yaml:"amiIdGpu"`
	AmiIdGpuArm     string `yaml:"amiIdGpuArm"`

	ImageSsmQueryGeneric    string `yaml:"imageSsmQueryGeneric"`
	ImageSsmQueryGenericArm string `yaml:"imageSsmQueryGenericArm"`
	ImageSsmQueryGpu        string `yaml:"imageSsmQueryGpu"`
	ImageSsmQueryGpuArm     string `yaml:"imageSsmQueryGpuArm"`

	BlockDeviceMappings string       `yaml:"blockDeviceMappings"`
	UserData            string       `yaml:"userData"`
	UserDataType        UserDataType `yaml:"userDataType"`
	MetaData            string       `yaml:"metaData"`

	IsBottlerocketImage  bool `yaml:"isBottlerocketImage"`
	BinPackingZoneSpread bool `yaml:"binPackingZoneSpread"`

	Subnets               []string              `yaml:"subnets"`
	SecurityGroups        []string              `yaml:"securityGroups"`
	SecurityGroupSelector SecurityGroupSelector `yaml:"securityGroupSelector"`

	UseSpotAdvisor         bool                `yaml:"useSpotAdvisor"`
	MaxSpotPriceRatio      float64             `yaml:"maxSpotPriceRatio"`
	MaxSpotInterruptBucket SpotInterruptBucket `yaml:"maxSpotInterruptBucket"`

	DisablePqcCurves bool `yaml:"disablePqcCurves"`
}
