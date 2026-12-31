// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testKubeConfig = `apiVersion: v1
kind: Config
clusters:
- cluster:
    server: https://example.invalid
  name: test
contexts:
- context:
    cluster: test
    user: test
  name: test
current-context: test
users:
- name: test
  user:
    token: test
`

func writeTestKubeConfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kubeconfig")
	require.NoError(t, os.WriteFile(path, []byte(testKubeConfig), 0o600))
	return path
}

// The manager's client uses the rate limits it was configured with, instead of a hard-coded pair.
func TestCreateKubeCfgAppliesTheRateLimits(t *testing.T) {
	cfg, err := CreateKubeCfg(writeTestKubeConfig(t), 10, 20)

	require.NoError(t, err)
	assert.Equal(t, float32(10), cfg.QPS)
	assert.Equal(t, 20, cfg.Burst)
}

// The defaults are 40 and 60, which is what the issue asked for. The manager itself used client-go's 5 and 10
// before this change, so a deployment that sets neither option sees a higher rate after upgrading.
func TestCreateKubeCfgDefaults(t *testing.T) {
	assert.Equal(t, float32(40), DefaultKubeClientQPS)
	assert.Equal(t, 60, DefaultKubeClientBurst)
}
