// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"encoding/base64"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	ekstypes "github.com/aws/aws-sdk-go-v2/service/eks/types"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func newFakeClientWithKubeDnsClusterIP(clusterIp string) *fake.Clientset {
	return fake.NewSimpleClientset(
		&corev1.Service{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "kube-system", Name: "kube-dns",
			},
			Spec: corev1.ServiceSpec{ClusterIP: clusterIp},
		},
	)
}

func TestEksUserDataGeneratorKubeDnsClusterIP(t *testing.T) {
	var (
		clusterIP = "10.100.0.10"
		client    = newFakeClientWithKubeDnsClusterIP(clusterIP)
		generator = EksUserDataGenerator{ctx: context.TODO(), kubeClient: client}
		c, err    = generator.kubeDnsClusterIP()
	)
	require.NoError(t, err)
	require.Equal(t, clusterIP, c)
}

func fakeCluster() *ekstypes.Cluster {
	return &ekstypes.Cluster{
		CertificateAuthority: &ekstypes.Certificate{Data: aws.String("foo")},
		Endpoint:             aws.String("https://12345.eks.amazonaws.com"),
		KubernetesNetworkConfig: &ekstypes.KubernetesNetworkConfigResponse{
			ServiceIpv4Cidr: aws.String("1.2.0.0/16"),
		},
	}
}

const expectedOutput = `MIME-Version: 1.0
Content-Type: multipart/mixed; boundary="//"

--//
Content-Type: application/node.eks.aws

---
apiVersion: node.eks.aws/v1alpha1
kind: NodeConfig
spec:
  cluster:
    apiServerEndpoint: https://12345.eks.amazonaws.com
    certificateAuthority: foo
    cidr: 1.2.0.0/16
    name: my-cluster
  kubelet:
    config:
      maxPods: 42
      clusterDNS:
      - 1.2.3.4
      registerWithTaints:
      - key: "foo"
        value: "bar"
        effect: "NoSchedule"
      - key: "bar"
        value: "baz"
        effect: "NoSchedule"
    flags:
    - "--node-labels=a=1,b=2"

--//--`

func TestEksUserDataGeneratorGenerateFromTemplate(t *testing.T) {
	var (
		generator   = EksUserDataGenerator{ctx: context.TODO()}
		output, err = generator.generateFromTemplate(
			"my-cluster",
			map[string]string{"a": "1", "b": "2"},
			taints,
			42,
			"1.2.3.4",
			fakeCluster(),
		)
	)
	require.NoError(t, err)
	require.Equal(t, expectedOutput, string(output))
}

func TestEksUserDataGeneratorGenerate(t *testing.T) {
	var (
		client    = newFakeClientWithKubeDnsClusterIP("1.2.3.4")
		generator = EksUserDataGenerator{
			ctx:        context.TODO(),
			kubeClient: client,
			awsClient: &MockAWSClient{
				describeCluster: func(
					_ context.Context, _ string,
				) (
					*eks.DescribeClusterOutput,
					error,
				) {
					return &eks.DescribeClusterOutput{Cluster: fakeCluster()}, nil
				},
			},
		}
		output, err = generator.Generate(
			"my-cluster",
			map[string]string{"a": "1", "b": "2"},
			taints,
			42,
		)
	)
	require.NoError(t, err)
	require.Equal(
		t,
		base64.StdEncoding.EncodeToString([]byte(expectedOutput)),
		output,
	)
}
