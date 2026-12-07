// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package luna

import (
	"fmt"
	"slices"
	"strings"
)

type CloudProviderFlag string

func (c *CloudProviderFlag) String() string {
	return string(*c)
}

var cloudProviderFlags = []string{
	CloudProviderAWS,
	CloudProviderAzure,
	CloudProviderGoogle,
	CloudProviderOCI,
}

func (c *CloudProviderFlag) Set(value string) error {
	if !slices.Contains(cloudProviderFlags, value) {
		return fmt.Errorf(
			"cloud provider must be one of %s: got %s",
			strings.Join(cloudProviderFlags, ", "),
			value,
		)
	}
	*c = CloudProviderFlag(value)
	return nil
}
