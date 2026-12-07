// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"text/template"

	"gopkg.in/yaml.v3"
	v1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"
)

type UserDataType string

const (
	EmptyUserData        UserDataType = ""
	EksUserData          UserDataType = "EKS"
	BottleRocketUserData UserDataType = "BottleRocket"
	TemplateUserData     UserDataType = "Template"
)

var userDataTypeValues = map[string]struct{}{
	string(EmptyUserData):        {},
	string(EksUserData):          {},
	string(BottleRocketUserData): {},
	string(TemplateUserData):     {},
}

func (ud *UserDataType) UnmarshalYAML(value *yaml.Node) error {
	var s string

	if err := value.Decode(&s); err != nil {
		return fmt.Errorf("failed to decode user data type: %w", err)
	}

	if _, ok := userDataTypeValues[s]; !ok {
		return fmt.Errorf("invalid user data type: %s", s)
	}

	*ud = UserDataType(s)
	return nil
}

type UserDataGenerator interface {
	Generate(
		clusterName string,
		nodeLabels map[string]string,
		nodeTaints []v1.Taint,
		maxPodsPerNode uint,
	) (string, error)
}

func taintsToStrings(taints []v1.Taint) []string {
	var result = make([]string, len(taints))
	for i, t := range taints {
		result[i] = t.ToString()
	}
	return result
}

func generateFromTemplate(
	tmpl *template.Template,
	userData string,
	clusterName string,
	nodeLabels map[string]string,
	nodeTaints []v1.Taint,
	maxPodsPerNode uint,
) (string, error) {
	var (
		output bytes.Buffer
		values = struct {
			ClusterName string
			MaxPods     uint
			Labels      map[string]string
			Taints      []string
			UserData    string
		}{
			ClusterName: clusterName,
			Labels:      nodeLabels,
			Taints:      taintsToStrings(nodeTaints),
			MaxPods:     maxPodsPerNode,
			UserData:    userData,
		}
		err = tmpl.Execute(&output, values)
	)
	if err != nil {
		klog.Errorf("Unable to generate user data: %s", err)
		return "", err
	}
	return base64.StdEncoding.EncodeToString(output.Bytes()), nil
}

var bottlerocketUserDataTemplate = template.Must(
	template.New("bottlerocket").Parse(`{{.UserData}}
{{- if .ClusterName}}settings.kubernetes.cluster-name = '{{.ClusterName}}'
settings.kubernetes.node-labels.'alpha.eksctl.io/cluster-name' = '{{.ClusterName}}'{{end}}
settings.kubernetes.max-pods = {{.MaxPods}}
{{- range $key, $value := .Labels}}
settings.kubernetes.node-labels.'{{$key}}' = '{{$value}}'
{{- end}}
{{- if .Taints}}
{{- range $taint := .Taints}}
settings.kubernetes.node-taints.'{{$taint}}'
{{- end}}
{{- end}}
`))

type BottleRocketUserDataGenerator struct {
	userData string
}

func NewBottleRocketUserDataGenerator(
	userData string,
) (*BottleRocketUserDataGenerator, error) {
	if len(userData) == 0 {
		klog.Errorf("Must specify user data for bottlerocket; see Luna documentation or bottlerocket QUICKSTART-EKS.md")
		return nil, errors.New("empty user data for bottlerocket")
	}
	return &BottleRocketUserDataGenerator{
		userData: userData,
	}, nil
}

func (g *BottleRocketUserDataGenerator) Generate(
	clusterName string,
	nodeLabels map[string]string,
	nodeTaints []v1.Taint,
	maxPodsPerNode uint,
) (string, error) {
	return generateFromTemplate(
		bottlerocketUserDataTemplate,
		g.userData,
		clusterName,
		nodeLabels,
		nodeTaints,
		maxPodsPerNode,
	)
}

type TemplateUserDataGenerator struct {
	Template *template.Template
}

func (g *TemplateUserDataGenerator) Generate(
	clusterName string,
	nodeLabels map[string]string,
	nodeTaints []v1.Taint,
	maxPodsPerNode uint,
) (string, error) {
	return generateFromTemplate(
		g.Template,
		"",
		clusterName,
		nodeLabels,
		nodeTaints,
		maxPodsPerNode,
	)
}

func NewUserData(
	t UserDataType,
	isBottlerocketImage bool,
	userData string,
	ctx context.Context,
	clientSet kubernetes.Interface,
	awsClient AWSClient,
) (UserDataGenerator, error) {
	switch t {
	case EksUserData:
		return &EksUserDataGenerator{
			ctx:        ctx,
			kubeClient: clientSet,
			awsClient:  awsClient,
		}, nil
	case BottleRocketUserData:
		return NewBottleRocketUserDataGenerator(userData)
	case TemplateUserData:
		var tmpl, err = template.New("custom template").Parse(userData)
		if err != nil {
			klog.Errorf("Unable to parse custom user data template: %s", err)
			return nil, err
		}
		return &TemplateUserDataGenerator{
			Template: tmpl,
		}, nil
	default:
		if isBottlerocketImage {
			return NewBottleRocketUserDataGenerator(userData)
		} else {
			return &EksUserDataGenerator{
				ctx:        ctx,
				kubeClient: clientSet,
				awsClient:  awsClient,
			}, nil
		}
	}
}
