// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package configuration

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestGpuLabelUnmarshalYAML tests the custom unmarshaler for GpuLabel
func TestGpuLabelUnmarshalYAML(t *testing.T) {
	tests := []struct {
		name        string
		yamlInput   string
		expected    GpuLabel
		expectError bool
		errorSubstr string
	}{
		{
			name:        "Valid NVIDIA GPU Label",
			yamlInput:   "gpuLabel: " + NvidiaGpuLabel,
			expected:    GpuLabel(NvidiaGpuLabel),
			expectError: false,
		},
		{
			name:        "Valid AMD GPU Label",
			yamlInput:   "gpuLabel: " + AmdGpuLabel,
			expected:    GpuLabel(AmdGpuLabel),
			expectError: false,
		},
		{
			name:        "Empty GPU Label",
			yamlInput:   "gpuLabel: ''",
			expectError: true,
			errorSubstr: "GPU label cannot be empty",
		},
		{
			name:        "Invalid GPU Label",
			yamlInput:   "gpuLabel: intel.com/gpu",
			expectError: true,
			errorSubstr: "invalid GPU label",
		},
		{
			name:        "Similar but incorrect GPU Label",
			yamlInput:   "gpuLabel: nVidia.com/gpu",
			expectError: true,
			errorSubstr: "invalid GPU label",
		},
		{
			name:        "Case sensitive validation",
			yamlInput:   "gpuLabel: NVIDIA.COM/GPU",
			expectError: true,
			errorSubstr: "invalid GPU label",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			type Config struct {
				GpuLabel GpuLabel `yaml:"gpuLabel"`
			}

			var config Config
			err := yaml.Unmarshal([]byte(tt.yamlInput), &config)

			if tt.expectError {
				if err == nil {
					t.Errorf("expected error but got nil")
				} else if !strings.Contains(err.Error(), tt.errorSubstr) {
					t.Errorf("expected error containing '%s', got '%s'", tt.errorSubstr, err.Error())
				}
			} else {
				if err != nil {
					t.Errorf("unexpected error: %v", err)
				}
				if config.GpuLabel != tt.expected {
					t.Errorf("expected GPU label '%s', got '%s'", tt.expected, config.GpuLabel)
				}
			}
		})
	}
}
