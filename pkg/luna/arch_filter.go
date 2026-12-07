// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package luna

import (
	"fmt"
	"slices"

	"gopkg.in/yaml.v3"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/klog/v2"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
)

// Used to filter out node types based on the configured architecture or the
// pods' arch node selector.
//
// amd64 -> amd64 only
// arm64 -> arm64 only
// amd64/arm64 -> amd64 by default, arm64 when required by node selector
// arm64/amd64 -> arm64 by default, amd64 when required by node selector
// any -> amd64 and arm64
type ArchFilter string

const (
	ArchFilterAmd64Only    ArchFilter = "amd64"
	ArchFilterArm64Only    ArchFilter = "arm64"
	ArchFilterAmd64Default ArchFilter = "amd64|arm64"
	ArchFilterArm64Default ArchFilter = "arm64|amd64"
	ArchFilterAny          ArchFilter = "amd64+arm64"
)

var validArchFilter = []string{
	string(ArchFilterAmd64Only),
	string(ArchFilterArm64Only),
	string(ArchFilterAmd64Default),
	string(ArchFilterArm64Default),
	string(ArchFilterAny),
}

func parseArchFilter(s string) (ArchFilter, error) {
	if s == "" {
		// Default filter is amd64 only
		return ArchFilterAmd64Only, nil
	}
	if !slices.Contains(validArchFilter, s) {
		return "", fmt.Errorf("invalid architecture filter: %s", s)
	}
	return ArchFilter(s), nil
}

func (a *ArchFilter) UnmarshalYAML(value *yaml.Node) error {
	var s string

	if err := value.Decode(&s); err != nil {
		return fmt.Errorf("failed to decode node architecture filter: %s", err)
	}

	var result, err = parseArchFilter(s)
	if err != nil {
		return err
	}
	*a = result

	return nil
}

// Return true if the node selector value is supported by the filter.
func (a ArchFilter) Supported(arch string) bool {
	switch arch {
	case "amd64":
		return a != ArchFilterArm64Only
	case "arm64":
		return a != ArchFilterAmd64Only
	default:
		klog.Warningf("Unknown value for %s: %s", corev1.LabelArchStable, arch)
		return false
	}
}

// Filter nodes when the pod doesn't have node selector.
// In this case we'll only consider the architectures that match the default.
func (a ArchFilter) matches(arch cloudprovider.Architecture) bool {
	if arch == cloudprovider.Amd64Architecture {
		return (a == ArchFilterAmd64Only ||
			a == ArchFilterAmd64Default ||
			a == ArchFilterAny)
	} else {
		return (a == ArchFilterArm64Only ||
			a == ArchFilterArm64Default ||
			a == ArchFilterAny)
	}
}

// Return true is the node selector is invalid.
//
// This shouldn’t happen in practice. The webhook should reject pods with
// invalid node selector arch.
// This function is put here as a precaution.
func (a ArchFilter) invalidNodeSelector(
	nodeSelectorArch string,
) bool {
	switch nodeSelectorArch {
	case "amd64":
		if a == ArchFilterArm64Only {
			klog.Warningf("Requested amd64 but only arm64 is acceptable")
			return true
		}
	case "arm64":
		if a == ArchFilterAmd64Only {
			klog.Warningf("Requested arm64 but only amd64 is acceptable")
			return true
		}
	default:
		klog.Warningf("Unknown architecture %s", nodeSelectorArch)
		return true
	}
	return false
}

func (a ArchFilter) Matches(
	nodeArchitecture cloudprovider.Architecture,
	nodeSelectorArch string,
) bool {
	if nodeSelectorArch == "" {
		return a.matches(nodeArchitecture)
	} else {
		if a.invalidNodeSelector(nodeSelectorArch) {
			return false
		}
		switch nodeSelectorArch {
		case "amd64":
			return nodeArchitecture == cloudprovider.Amd64Architecture
		case "arm64":
			return nodeArchitecture == cloudprovider.Arm64Architecture
		default:
			// Should be caught by invalidNodeSelector()
			return false
		}
	}
}
