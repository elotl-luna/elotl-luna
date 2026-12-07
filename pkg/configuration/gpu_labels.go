// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package configuration

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

const (
	NvidiaGpuLabel = "nvidia.com/gpu"
	AmdGpuLabel    = "amd.com/gpu"
)

var validGpuLabels = map[string]struct{}{
	NvidiaGpuLabel: {},
	AmdGpuLabel:    {},
}

type GpuLabel string

func (g *GpuLabel) UnmarshalYAML(value *yaml.Node) error {
	var s string
	if err := value.Decode(&s); err != nil {
		return err
	}

	if s == "" {
		return fmt.Errorf("GPU label cannot be empty. Allowed values are %s and %s",
			NvidiaGpuLabel, AmdGpuLabel)
	}

	if _, ok := validGpuLabels[s]; !ok {
		return fmt.Errorf("invalid GPU label: %s. Allowed values are %s and %s",
			s, NvidiaGpuLabel, AmdGpuLabel)
	}

	*g = GpuLabel(s)
	return nil
}

func (g GpuLabel) String() string {
	return string(g)
}
