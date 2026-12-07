// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

func DecodeMetaData(jsonDoc string) (types.InstanceMetadataOptionsRequest, error) {
	var result types.InstanceMetadataOptionsRequest
	if jsonDoc == "" {
		return result, nil
	}
	err := json.Unmarshal([]byte(jsonDoc), &result)
	if err != nil {
		return result, fmt.Errorf("unable to parse IMDS metadata %v: %s", jsonDoc, err)
	}
	return result, err
}
