// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"fmt"
	"regexp"
	"strings"

	corev1 "k8s.io/api/core/v1"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/elotl-luna/elotl-luna/pkg/configuration"
	"github.com/elotl-luna/elotl-luna/pkg/luna"
	"github.com/elotl-luna/elotl-luna/pkg/luna/logger"
)

// Pod annotations read by NodeTypeFilter; defined and documented in
// pkg/configuration.
const (
	InstanceFamilyExclusions = configuration.InstanceFamilyExclusions
	InstanceFamilyInclusions = configuration.InstanceFamilyInclusions
	InstanceTypeRegexp       = configuration.InstanceTypeRegexp
)

type NodeTypeFilter struct {
	archFilter    luna.ArchFilter
	podArch       string
	regexp        *regexp.Regexp
	includeFamily []string
	excludeFamily []string
	isFamily      func(name string, family string) bool
}

func NewBinPackNodeTypeFilter(
	archSelector string,
	archFilter luna.ArchFilter,
	nodeTypeRegexp *regexp.Regexp,
	includeFamily []string,
	excludeFamily []string,
	isFamily func(string, string) bool,
	logger *logger.LoggerWithPrefix,
) *NodeTypeFilter {
	if isFamily == nil {
		panic("isFamily callback can't be nil")
	}

	return &NodeTypeFilter{
		podArch:       archSelector,
		archFilter:    archFilter,
		regexp:        nodeTypeRegexp,
		includeFamily: includeFamily,
		excludeFamily: excludeFamily,
		isFamily:      isFamily,
	}
}

func familiesAsSlice(families string) []string {
	var (
		s      = strings.Split(families, ",")
		result = make([]string, 0, len(s))
	)
	for _, f := range s {
		var x = strings.TrimSpace(f)
		if x != "" {
			result = append(result, x)
		}
	}
	return result
}

// NewBinSelectPodNodeTypeFilter builds the node type filter for a bin-select
// pod. A malformed instance type regexp annotation does not fail filtering: the
// annotation is ignored and the returned filter falls back to nodeTypeRegexp,
// which may be nil when no cluster-level regexp is configured. The returned
// error describes the ignored annotation so the caller can surface it.
func NewBinSelectPodNodeTypeFilter(
	pod *corev1.Pod,
	archFilter luna.ArchFilter,
	nodeTypeRegexp *regexp.Regexp,
	includeFamily []string,
	excludeFamily []string,
	isFamily func(string, string) bool,
	logger *logger.LoggerWithPrefix,
) (*NodeTypeFilter, error) {
	var (
		a       = pod.GetAnnotations()
		re      = a[InstanceTypeRegexp]
		include = familiesAsSlice(a[InstanceFamilyInclusions])
		exclude = familiesAsSlice(a[InstanceFamilyExclusions])
		result  = NewBinPackNodeTypeFilter(
			pod.Spec.NodeSelector[corev1.LabelArchStable],
			archFilter,
			nodeTypeRegexp,
			includeFamily,
			excludeFamily,
			isFamily,
			logger,
		)
	)
	if len(include) > 0 {
		result.includeFamily = include
	}
	if len(exclude) > 0 {
		result.excludeFamily = exclude
	}
	if re != "" {
		reCompiled, err := regexp.Compile(re)
		if err != nil {
			logger.Warningf(
				"Invalid regular expression %s in annotation %s: %s",
				re,
				InstanceTypeRegexp,
				err,
			)
			return result, fmt.Errorf(
				"invalid instance type regexp %q in annotation %s: %w",
				re,
				InstanceTypeRegexp,
				err,
			)
		}
		result.regexp = reCompiled
	}
	return result, nil
}

func (f *NodeTypeFilter) Match(
	nodeType *cloudprovider.NodeType,
	logger *logger.LoggerWithPrefix,
) bool {
	var (
		name  = nodeType.Name
		match = true
	)

	if !f.archFilter.Matches(nodeType.Architecture, f.podArch) {
		logger.V(4).Infof(
			"Node type %s architecture mismatch (%s != %s)",
			name,
			nodeType.Architecture,
			f.archFilter,
		)
		match = false
	}

	if f.regexp != nil && !f.regexp.MatchString(name) {
		logger.V(4).Infof(
			"Node type %s: doesn't match regexp: %s",
			name,
			f.regexp.String(),
		)
		match = false
	}

	if len(f.includeFamily) > 0 {
		var includeMatch = false
		for _, include := range f.includeFamily {
			if f.isFamily(name, include) {
				logger.V(4).Infof(
					"Node type %s matches include family %s",
					name,
					include,
				)
				includeMatch = true
				break
			}
		}
		if !includeMatch {
			logger.V(4).Infof("Node Type %s doesn't match included families", name)
			match = false
		}
	}
	for _, exclude := range f.excludeFamily {
		if f.isFamily(name, exclude) {
			logger.V(4).Infof(
				"Node type %s matches excluded family %s",
				name,
				exclude,
			)
			match = false
			break
		}
	}

	return match
}
