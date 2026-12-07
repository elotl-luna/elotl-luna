// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"encoding/base64"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"
)

func TestTaintsToStrings(t *testing.T) {
	assert.Equal(
		t,
		[]string{},
		taintsToStrings([]v1.Taint{}),
	)

	assert.Equal(
		t,
		[]string{"foo=bar:NoSchedule", "bar=baz:NoSchedule"},
		taintsToStrings([]v1.Taint{
			{Key: "foo", Value: "bar", Effect: v1.TaintEffectNoSchedule},
			{Key: "bar", Value: "baz", Effect: v1.TaintEffectNoSchedule},
		}),
	)
}

var (
	fakeLabels = map[string]string{
		"node.kubernetes.io/created-by": "elotl-luna",
		"node.kubernetes.io/managed-by": "elotl-luna",
	}
	taints = []v1.Taint{
		{Key: "foo", Value: "bar", Effect: v1.TaintEffectNoSchedule},
		{Key: "bar", Value: "baz", Effect: v1.TaintEffectNoSchedule},
	}
)

func newUserData(
	t *testing.T,
	udType UserDataType,
	isBottlerocketImage bool,
	ud string,
) UserDataGenerator {
	var u, err = NewUserData(
		udType,
		isBottlerocketImage,
		ud,
		context.TODO(),
		nil,
		nil,
	)
	require.NoError(t, err)
	return u
}

func encoded(s string) string {
	return base64.StdEncoding.EncodeToString([]byte(s))
}

const addedUserData = "settings.kubernetes.api-server = 'https://gr7.us-west-2.eks.amazonaws.com'\nsettings.kubernetes.cluster-certificate = 'XXX'\n"

func TestUserDataBottleRocket(t *testing.T) {
	userData := newUserData(t, BottleRocketUserData, false, addedUserData)
	result, err := userData.Generate("cluster", fakeLabels, nil, 0)
	require.NoError(t, err)

	const expected = `settings.kubernetes.api-server = 'https://gr7.us-west-2.eks.amazonaws.com'
settings.kubernetes.cluster-certificate = 'XXX'
settings.kubernetes.cluster-name = 'cluster'
settings.kubernetes.node-labels.'alpha.eksctl.io/cluster-name' = 'cluster'
settings.kubernetes.max-pods = 0
settings.kubernetes.node-labels.'node.kubernetes.io/created-by' = 'elotl-luna'
settings.kubernetes.node-labels.'node.kubernetes.io/managed-by' = 'elotl-luna'
`
	require.Equal(t, encoded(expected), result)
}

func TestUserDataBottleRocketExtra(t *testing.T) {
	userData := newUserData(t, BottleRocketUserData, false, addedUserData)
	result, err := userData.Generate("cluster", fakeLabels, taints, 110)
	require.NoError(t, err)

	const expected = `settings.kubernetes.api-server = 'https://gr7.us-west-2.eks.amazonaws.com'
settings.kubernetes.cluster-certificate = 'XXX'
settings.kubernetes.cluster-name = 'cluster'
settings.kubernetes.node-labels.'alpha.eksctl.io/cluster-name' = 'cluster'
settings.kubernetes.max-pods = 110
settings.kubernetes.node-labels.'node.kubernetes.io/created-by' = 'elotl-luna'
settings.kubernetes.node-labels.'node.kubernetes.io/managed-by' = 'elotl-luna'
settings.kubernetes.node-taints.'foo=bar:NoSchedule'
settings.kubernetes.node-taints.'bar=baz:NoSchedule'
`
	require.Equal(t, encoded(expected), result)
}

func TestUserDataTemplateRKE2(t *testing.T) {
	const customTemplate = `
curl -sfL https://get.rke2.io | INSTALL_RKE2_TYPE="agent" sh -
systemctl enable rke2-agent.service
mkdir -p /etc/rancher/rke2/
cat <<EOF > /etc/rancher/rke2/config.yaml
server: http://0.0.0.0:9345
token: T0K3N
node-label:
{{- range $k, $v := .Labels }}
  - "{{ $k }}={{ $v }}"
{{- end }}
node-taint:
{{- range $t := .Taints }}
  - "{{ $t }}"
{{- end }}
kubelet-arg: "--max-pods={{.MaxPods}}"
EOF
systemctl start rke2-agent.service`
	userData := newUserData(t, TemplateUserData, false, customTemplate)
	result, err := userData.Generate("cluster", fakeLabels, taints, 110)
	require.NoError(t, err)

	const expected = `
curl -sfL https://get.rke2.io | INSTALL_RKE2_TYPE="agent" sh -
systemctl enable rke2-agent.service
mkdir -p /etc/rancher/rke2/
cat <<EOF > /etc/rancher/rke2/config.yaml
server: http://0.0.0.0:9345
token: T0K3N
node-label:
  - "node.kubernetes.io/created-by=elotl-luna"
  - "node.kubernetes.io/managed-by=elotl-luna"
node-taint:
  - "foo=bar:NoSchedule"
  - "bar=baz:NoSchedule"
kubelet-arg: "--max-pods=110"
EOF
systemctl start rke2-agent.service`
	require.Equal(t, encoded(expected), string(result))
}
