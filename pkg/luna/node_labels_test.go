// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package luna

import (
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestConfigNodeLabelsNoError(t *testing.T) {
	var input = []byte(`
one: one1
two: two2
`)

	var l nodeLabels
	require.NoError(t, yaml.Unmarshal(input, &l))
	var expected = nodeLabels(map[string]string{
		"one": "one1",
		"two": "two2",
	})
	require.Equal(t, expected, l)
}

func TestConfigNodeLabelsBadKey(t *testing.T) {
	var input = []byte(`
one: one1
two: two2
node.elotl.co/mode: foo
`)

	var l nodeLabels
	var err = yaml.Unmarshal(input, &l)
	require.EqualError(
		t,
		err,
		"reserved node label key(s): node.elotl.co/mode",
	)
}

func TestConfigNodeLabelsBadKeys(t *testing.T) {
	var input = []byte(`
one: one1
two: two2
node.elotl.co/mode: foo
node.elotl.co/destination: foo
node.elotl.co/managed-by: foo
node.elotl.co/created-by: foo
node.elotl.co/scale-request-id: foo
`)

	var l nodeLabels
	var err = yaml.Unmarshal(input, &l)
	require.EqualError(
		t,
		err,
		"reserved node label key(s): node.elotl.co/created-by, "+
			"node.elotl.co/destination, node.elotl.co/managed-by, node.elotl.co/mode, "+
			"node.elotl.co/scale-request-id",
	)
}
