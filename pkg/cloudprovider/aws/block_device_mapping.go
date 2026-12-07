// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

func DecodeBlockDeviceMappings(jsonDoc string) ([]types.BlockDeviceMapping, error) {
	if jsonDoc == "" {
		return nil, nil
	}
	var result []types.BlockDeviceMapping
	err := json.Unmarshal([]byte(jsonDoc), &result)
	if err != nil {
		return nil, fmt.Errorf("unable to parse block device mappings %v: %s", jsonDoc, err)
	}
	return result, err
}
