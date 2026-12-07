// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package luna

import (
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
)

var reservedKeys = map[string]struct{}{
	NodeManagedByKey:                       {},
	NodeCreatedByKey:                       {},
	NodeSelectorKey:                        {},
	NodeModeKey:                            {},
	cloudprovider.ScaleRequestNodeLabelKey: {},
}

type nodeLabels map[string]string

func (n *nodeLabels) UnmarshalYAML(value *yaml.Node) error {
	var m = make(map[string]string)

	if err := value.Decode(&m); err != nil {
		return fmt.Errorf("failed to decode node labels: %w", err)
	}

	var badKeys []string
	for key := range m {
		if _, ok := reservedKeys[key]; ok {
			badKeys = append(badKeys, key)
		}
	}
	if len(badKeys) > 0 {
		slices.Sort(badKeys)
		return fmt.Errorf(
			"reserved node label key(s): %s",
			strings.Join(badKeys, ", "),
		)
	}

	*n = m
	return nil
}
