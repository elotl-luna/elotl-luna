// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"bytes"
	"context"
	"encoding/base64"
	"text/template"

	"github.com/aws/aws-sdk-go-v2/service/eks"
	ekstypes "github.com/aws/aws-sdk-go-v2/service/eks/types"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"
)

// See: https://awslabs.github.io/amazon-eks-ami/nodeadm/
var eksUserDataTemplate = template.Must(
	template.New("eks").Parse(`MIME-Version: 1.0
Content-Type: multipart/mixed; boundary="//"

--//
Content-Type: application/node.eks.aws

---
apiVersion: node.eks.aws/v1alpha1
kind: NodeConfig
spec:
  cluster:
    apiServerEndpoint: {{ .Cluster.Endpoint }}
    certificateAuthority: {{ .Cluster.CertificateAuthority.Data }}
    cidr: {{ .Cluster.KubernetesNetworkConfig.ServiceIpv4Cidr }}
    name: {{ .ClusterName }}
  kubelet:
    config:
{{- if .MaxPods }}
      maxPods: {{ .MaxPods }}
{{- end }}
      clusterDNS:
      - {{ .ClusterDnsIp }}
{{- if .Taints }}
      registerWithTaints:
{{- range $t := .Taints }}
      - key: "{{ $t.Key }}"
        value: "{{ $t.Value }}"
        effect: "{{ $t.Effect }}"
{{- end }}
{{- end }}
{{- define "csm" }}
{{- $first := true}}
{{- range $k, $v := . }}
    {{- if $first }}{{$first = false}}{{else}},{{end -}}
    {{- printf "%s=%s" $k $v -}}
{{- end}}
{{- end }}
{{- if .Labels }}
    flags:
    - "--node-labels={{ template "csm" .Labels }}"
{{- end }}

--//--`),
)

type EksUserDataGenerator struct {
	ctx        context.Context
	kubeClient kubernetes.Interface
	awsClient  AWSClient
}

func (e *EksUserDataGenerator) kubeDnsClusterIP() (string, error) {
	var s = e.kubeClient.CoreV1().Services("kube-system")
	var service, err = s.Get(e.ctx, "kube-dns", metav1.GetOptions{})
	if err != nil {
		return "", err
	}
	return service.Spec.ClusterIP, nil
}

func (e EksUserDataGenerator) generateFromTemplate(
	clusterName string,
	nodeLabels map[string]string,
	nodeTaints []corev1.Taint,
	maxPodsPerNode uint,
	clusterDnsIp string,
	cluster *ekstypes.Cluster,
) ([]byte, error) {
	var (
		values = struct {
			ClusterName  string
			MaxPods      uint
			Labels       map[string]string
			Taints       []corev1.Taint
			ClusterDnsIp string
			Cluster      *ekstypes.Cluster
		}{
			ClusterName:  clusterName,
			Labels:       nodeLabels,
			Taints:       nodeTaints,
			MaxPods:      maxPodsPerNode,
			ClusterDnsIp: clusterDnsIp,
			Cluster:      cluster,
		}
		output bytes.Buffer
		err    = eksUserDataTemplate.Execute(&output, values)
	)
	if err != nil {
		klog.Errorf("Unable to generate user data from template: %s", err)
		return nil, err
	}
	return output.Bytes(), err
}

func (e *EksUserDataGenerator) Generate(
	clusterName string,
	nodeLabels map[string]string,
	nodeTaints []corev1.Taint,
	maxPodsPerNode uint,
) (string, error) {
	var (
		err           error
		clusterDnsIp  string
		clusterOutput *eks.DescribeClusterOutput
		output        []byte
	)
	clusterDnsIp, err = e.kubeDnsClusterIP()
	if err != nil {
		klog.Errorf("Unable to query cluster DNS IP: %s", err)
		return "", err
	}
	clusterOutput, err = e.awsClient.DescribeCluster(e.ctx, clusterName)
	if err != nil {
		klog.Errorf("Unable to get cluster description: %s", err)
		return "", err
	}
	output, err = e.generateFromTemplate(
		clusterName,
		nodeLabels,
		nodeTaints,
		maxPodsPerNode,
		clusterDnsIp,
		clusterOutput.Cluster,
	)
	return base64.StdEncoding.EncodeToString(output), err
}
