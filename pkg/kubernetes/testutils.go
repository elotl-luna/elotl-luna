// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	apiv1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/yaml"
)

func ResourceFromYaml(reader io.Reader, output interface{}) error {
	return yaml.NewYAMLOrJSONDecoder(reader, 4096).Decode(output)
}

func ResourceFromString(t *testing.T, input string, output interface{}) {
	if err := ResourceFromYaml(strings.NewReader(input), output); err != nil {
		t.Fatalf("failed to load %s: %s", input, err)
	}
}

func LoadResourceFromYamlError(filename string, data interface{}) error {
	reader, err := os.Open(filepath.Clean(filename))
	if err != nil {
		return err
	}
	defer reader.Close()
	return ResourceFromYaml(reader, data)
}

func LoadResourceFromYaml(t *testing.T, filepath string, data interface{}) {
	if err := LoadResourceFromYamlError(filepath, data); err != nil {
		t.Fatalf("failed to load %s: %s", filepath, err)
	}
}

func ToPointerNodeList(slice []apiv1.Node) []*apiv1.Node {
	res := make([]*apiv1.Node, len(slice))
	for i, item := range slice {
		res[i] = item.DeepCopy()
	}
	return res
}

func ToPointerPodList(slice []apiv1.Pod) []*apiv1.Pod {
	res := make([]*apiv1.Pod, len(slice))
	for i, item := range slice {
		res[i] = item.DeepCopy()
	}
	return res
}
