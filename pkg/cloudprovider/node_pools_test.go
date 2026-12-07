// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package cloudprovider

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func allVariants(base, suffixPattern string) []string {
	names := make([]string, 0, 1+len(nameSuffixTokens))
	names = append(names, base)
	for _, tok := range nameSuffixTokens {
		names = append(names, formatNodePoolName(base, suffixPattern, tok))
	}
	return names
}

func TestMakeNewBpNodePoolName(t *testing.T) {
	gcpAllDigits := allVariants("luna-infra-bin-pack", "%s-v%s")[:11]
	azAllDigits := allVariants("pool", "%s%s")[:11]
	azAllButLast := allVariants("pool", "%s%s")[:len(allVariants("pool", "%s%s"))-1]

	testCases := []struct {
		name          string
		base          string
		suffixPattern string
		used          []string
		expected      string
		expectError   bool
	}{
		{
			name:          "base name unused",
			base:          "luna-infra-bin-pack",
			suffixPattern: "%s-v%s",
			used:          []string{"other-pool"},
			expected:      "luna-infra-bin-pack",
		},
		{
			name:          "first digit variant",
			base:          "luna-infra-bin-pack",
			suffixPattern: "%s-v%s",
			used:          []string{"luna-infra-bin-pack"},
			expected:      "luna-infra-bin-pack-v0",
		},
		{
			name:          "all digits used, first letter (gcp)",
			base:          "luna-infra-bin-pack",
			suffixPattern: "%s-v%s",
			used:          gcpAllDigits,
			expected:      "luna-infra-bin-pack-va",
		},
		{
			name:          "digits and letters partially used",
			base:          "luna-infra-bin-pack",
			suffixPattern: "%s-v%s",
			used:          []string{"luna-infra-bin-pack", "luna-infra-bin-pack-v0", "luna-infra-bin-pack-v9", "luna-infra-bin-pack-va", "luna-infra-bin-pack-vb"},
			expected:      "luna-infra-bin-pack-v1",
		},
		{
			name:          "all digits used, first letter (azure/oci style)",
			base:          "pool",
			suffixPattern: "%s%s",
			used:          azAllDigits,
			expected:      "poola",
		},
		{
			name:          "last letter variant",
			base:          "pool",
			suffixPattern: "%s%s",
			used:          azAllButLast,
			expected:      "poolz",
		},
		{
			name:          "exhausted",
			base:          "pool",
			suffixPattern: "%s%s",
			used:          allVariants("pool", "%s%s"),
			expectError:   true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := MakeNewBpNodePoolName(tc.base, tc.suffixPattern, tc.used)
			if tc.expectError {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tc.expected, result)
			}
		})
	}
}
