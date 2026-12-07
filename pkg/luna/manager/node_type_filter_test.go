// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/tools/record"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/elotl-luna/elotl-luna/pkg/luna"
	"github.com/elotl-luna/elotl-luna/pkg/luna/logger"
)

func isFamily(name, family string) bool {
	return strings.Contains(family, name)
}

var (
	log          = logger.LoggerWithPrefix{}
	nodeTypeGood = cloudprovider.NodeType{
		Architecture: cloudprovider.Amd64Architecture,
		Name:         "good",
	}
	nodeTypeBad = cloudprovider.NodeType{
		Architecture: cloudprovider.Arm64Architecture,
		Name:         "bad",
	}
)

func TestNodeTypeFilterArchitecture(t *testing.T) {
	var f = NewBinPackNodeTypeFilter(
		"",
		luna.ArchFilterAmd64Only,
		nil,
		nil,
		nil,
		isFamily,
		nil,
	)

	assert.True(t, f.Match(&nodeTypeGood, &log))
	assert.False(t, f.Match(&nodeTypeBad, &log))
	f.podArch = "amd64"
	assert.True(t, f.Match(&nodeTypeGood, &log))
	f.podArch = "arm64"
	assert.False(t, f.Match(&nodeTypeGood, &log))
}

func TestNodeTypeFilterRegexp(t *testing.T) {
	var f = NewBinPackNodeTypeFilter(
		"",
		luna.ArchFilterAny,
		regexp.MustCompile("^good$"),
		nil,
		nil,
		isFamily,
		nil,
	)

	assert.True(t, f.Match(&nodeTypeGood, &log))
	assert.False(t, f.Match(&nodeTypeBad, &log))
}

func TestNodeTypeFilterInclude(t *testing.T) {
	var f = NewBinPackNodeTypeFilter(
		"",
		luna.ArchFilterAny,
		nil,
		[]string{"good"},
		nil,
		isFamily,
		nil,
	)

	assert.True(t, f.Match(&nodeTypeGood, &log))
	assert.False(t, f.Match(&nodeTypeBad, &log))
}

func TestNodeTypeFilterExclude(t *testing.T) {
	var f = NewBinPackNodeTypeFilter(
		"",
		luna.ArchFilterAny,
		nil,
		nil,
		[]string{"bad"},
		isFamily,
		nil,
	)

	assert.True(t, f.Match(&nodeTypeGood, &log))
	assert.False(t, f.Match(&nodeTypeBad, &log))
}

func TestBinSelectNodeTypeFilter(t *testing.T) {
	f, err := NewBinSelectPodNodeTypeFilter(
		&corev1.Pod{
			Spec: corev1.PodSpec{
				NodeSelector: map[string]string{
					"kubernetes.io/arch": "amd64",
				},
			},
			ObjectMeta: metav1.ObjectMeta{
				Annotations: map[string]string{
					"node.elotl.co/instance-type-regexp":       "^good$",
					"node.elotl.co/instance-family-inclusions": "1,2",
					"node.elotl.co/instance-family-exclusions": "3",
				},
			},
		},
		luna.ArchFilterAny,
		nil,
		nil,
		nil,
		isFamily,
		nil,
	)
	require.NoError(t, err)

	assert.Equal(t, "amd64", f.podArch)
	assert.Equal(t, f.regexp.String(), "^good$")
	assert.Equal(t, f.includeFamily, []string{"1", "2"})
	assert.Equal(t, f.excludeFamily, []string{"3"})
}

func TestBinSelectNodeTypeFilterInvalidRegexpFallsBack(t *testing.T) {
	var (
		clusterRegex = regexp.MustCompile("^c7.*$")
		pod          = &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "gpu-pod",
				Namespace: "default",
				UID:       "pod-uid",
				Annotations: map[string]string{
					InstanceTypeRegexp: "^c6g.4xlarge(",
				},
			},
		}
	)
	f, err := NewBinSelectPodNodeTypeFilter(
		pod,
		luna.ArchFilterAny,
		clusterRegex,
		nil,
		nil,
		isFamily,
		&log,
	)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "^c6g.4xlarge(")
	assert.Contains(t, err.Error(), InstanceTypeRegexp)
	require.NotNil(t, f)
	require.NotNil(t, f.regexp)
	assert.Equal(t, clusterRegex.String(), f.regexp.String())
}

func TestBinSelectNodeTypeFilterInvalidRegexpFallsBackWithoutClusterRegexp(t *testing.T) {
	f, err := NewBinSelectPodNodeTypeFilter(
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Annotations: map[string]string{
					InstanceTypeRegexp: "^c6g.4xlarge(",
				},
			},
		},
		luna.ArchFilterAny,
		nil,
		nil,
		nil,
		isFamily,
		&log,
	)

	require.Error(t, err)
	require.NotNil(t, f)
	assert.Nil(t, f.regexp)
}

func TestBinSelectNodeTypeFilterValidRegexp(t *testing.T) {
	podRegexp := "^c7i.*$"
	f, err := NewBinSelectPodNodeTypeFilter(
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "gpu-pod",
				Namespace: "default",
				UID:       "pod-uid",
				Annotations: map[string]string{
					InstanceTypeRegexp: podRegexp,
				},
			},
		},
		luna.ArchFilterAny,
		nil,
		nil,
		nil,
		isFamily,
		&log,
	)

	require.NoError(t, err)
	require.NotNil(t, f.regexp)
	assert.Equal(t, podRegexp, f.regexp.String())
}

func TestInvalidInstanceTypeRegexpEvent(t *testing.T) {
	var (
		pod = &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "gpu-pod",
				Namespace: "default",
				UID:       "pod-uid",
			},
		}
		annotationErr = fmt.Errorf(
			"invalid instance type regexp %q in annotation %s",
			"^c6g.4xlarge(", InstanceTypeRegexp,
		)
		clusterRegex = regexp.MustCompile("^c7.*$")
	)
	for _, tc := range []struct {
		name               string
		clusterRegex       *regexp.Regexp
		expectedSubstrings []string
	}{
		{
			name:         "cluster regexp configured",
			clusterRegex: clusterRegex,
			expectedSubstrings: []string{
				`falling back to the cluster-level instance type regexp "^c7.*$"`,
				"^c6g.4xlarge(",
			},
		},
		{
			name:         "no cluster regexp configured",
			clusterRegex: nil,
			expectedSubstrings: []string{
				"no cluster-level instance type regexp is configured",
				"no instance type regexp restriction applies",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var (
				recorder = record.NewFakeRecorder(1)
				nm       = &NodeManager{
					kubeClient:    fake.NewSimpleClientset(),
					ctx:           context.Background(),
					eventRecorder: recorder,
					mode:          luna.BinSelectionMode,
				}
			)
			nm.invalidInstanceTypeRegexpEvent(pod, annotationErr, tc.clusterRegex)
			select {
			case event := <-recorder.Events:
				assert.Contains(t, event, corev1.EventTypeWarning)
				assert.Contains(t, event, InvalidInstanceTypeRegexpEventName)
				for _, expected := range tc.expectedSubstrings {
					assert.Contains(t, event, expected)
				}
			case <-time.After(time.Second):
				t.Fatal("expected an invalid instance type regexp event")
			}
		})
	}
}

func TestInvalidInstanceTypeRegexpEventSkipsExistingEvent(t *testing.T) {
	var (
		pod = &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "gpu-pod",
				Namespace: "default",
				UID:       "pod-uid",
			},
		}
		existing = &corev1.Event{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "existing-event",
				Namespace: "default",
			},
			Reason: InvalidInstanceTypeRegexpEventName,
			InvolvedObject: corev1.ObjectReference{
				Kind:      "Pod",
				Name:      pod.Name,
				Namespace: pod.Namespace,
				UID:       pod.UID,
			},
		}
		recorder = record.NewFakeRecorder(1)
		nm       = &NodeManager{
			kubeClient:    fake.NewSimpleClientset(existing),
			ctx:           context.Background(),
			eventRecorder: recorder,
			mode:          luna.BinSelectionMode,
		}
	)
	nm.invalidInstanceTypeRegexpEvent(pod, errors.New("invalid regexp"), nil)
	select {
	case event := <-recorder.Events:
		t.Fatalf("unexpected event: %s", event)
	default:
	}
}

func TestFamiliesAsSlice(t *testing.T) {
	assert.Equal(t, []string{}, familiesAsSlice(""))
	assert.Equal(t, []string{"a"}, familiesAsSlice("a"))
	assert.Equal(t, []string{"a", "b"}, familiesAsSlice("a,b"))
}
