// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider/oci"
	"github.com/elotl-luna/elotl-luna/pkg/configuration"
	"github.com/elotl-luna/elotl-luna/pkg/kubernetes"
	"github.com/elotl-luna/elotl-luna/pkg/luna"
)

type CloudProviderMock struct {
	findNodeTypesWithSpec func(
		ctx context.Context,
		spec *cloudprovider.NodeTypeSpec,
	) []cloudprovider.NodeType
	findNodeTypesWithCapacity func(
		ctx context.Context,
		spec *cloudprovider.NodeTypeRequirements,
	) []cloudprovider.NodeType
	scaleUpNodePool func(
		ctx context.Context,
		computeShape cloudprovider.NodeType,
		nodeLabels map[string]string,
		overrideNodePoolName string,
		numNodes int,
	) (*string, error)
	scaleUpNodeArgs   scaleUpPoolArgs
	scaleDownNodePool func(
		ctx context.Context,
		nodePoolName string,
		scaleUpError *cloudprovider.ScaleUpError,
	) error
	getScaleUpRequestStatus func(
		ctx context.Context,
		requestId *string,
	) (cloudprovider.RequestStatus, *cloudprovider.ScaleUpError, error)
	terminateNode                 func(ctx context.Context, Node *corev1.Node) error
	isNodeNeededForZoneSpread     func(ctx context.Context, Node *corev1.Node, unneededNodes []*corev1.Node, minNodeCountPerZone uint) bool
	maintainMinNodesForZoneSpread func(
		ctx context.Context,
		scaleRequests map[string]*cloudprovider.ScaleRequest,
		minNodeCountPerZone uint,
		appName string,
		nodeTaints []corev1.Taint,
		maxPods uint,
	)
}

func (c *CloudProviderMock) FindNodeTypesWithSpec(ctx context.Context, spec *cloudprovider.NodeTypeSpec, spotRequired bool) []cloudprovider.NodeType {
	return c.findNodeTypesWithSpec(ctx, spec)
}

func (c *CloudProviderMock) FindNodeTypesWithCapacity(ctx context.Context, r *cloudprovider.NodeTypeRequirements) []cloudprovider.NodeType {
	return c.findNodeTypesWithCapacity(ctx, r)
}

func (c *CloudProviderMock) IsFamily(_, _ string) bool { return true }

type scaleUpPoolArgs struct {
	ctx                  context.Context
	nodeType             cloudprovider.NodeType
	nodeLabels           map[string]string
	overrideNodePoolName string
	numNodes             int
	pricing              cloudprovider.Pricing
}

func (c *CloudProviderMock) ScaleUpNodePool(
	ctx context.Context,
	scaleRequest *cloudprovider.ScaleRequest,
	overrideNodePoolName string,
) (*string, error) {
	c.scaleUpNodeArgs.ctx = ctx
	c.scaleUpNodeArgs.nodeType = scaleRequest.NodeType
	c.scaleUpNodeArgs.nodeLabels = scaleRequest.NodeLabels
	c.scaleUpNodeArgs.overrideNodePoolName = overrideNodePoolName
	c.scaleUpNodeArgs.numNodes = scaleRequest.NumNodes
	c.scaleUpNodeArgs.pricing = scaleRequest.Pricing
	return c.scaleUpNodePool(ctx, scaleRequest.NodeType, scaleRequest.NodeLabels, overrideNodePoolName, scaleRequest.NumNodes)
}

func (c *CloudProviderMock) ScaleDownNodePool(ctx context.Context, nodePoolName string, scaleUpError *cloudprovider.ScaleUpError) error {
	return c.scaleDownNodePool(ctx, nodePoolName, scaleUpError)
}

func (c *CloudProviderMock) GetScaleUpRequestStatus(
	ctx context.Context,
	requestId *string,
) (cloudprovider.RequestStatus, *cloudprovider.ScaleUpError, error) {
	return c.getScaleUpRequestStatus(ctx, requestId)
}

func (c *CloudProviderMock) TerminateNode(ctx context.Context, node *corev1.Node) error {
	return c.terminateNode(ctx, node)
}

func (c *CloudProviderMock) IsCloudInstanceTerminated(ctx context.Context, node *corev1.Node) bool {
	return false
}

func (c *CloudProviderMock) IsNodeNeededForZoneSpread(ctx context.Context, node *corev1.Node, unneededNodes []*corev1.Node, minNodeCountPerZone uint) bool {
	return c.isNodeNeededForZoneSpread(ctx, node, unneededNodes, minNodeCountPerZone)
}

func (c *CloudProviderMock) MaintainMinNodesForZoneSpread(
	ctx context.Context,
	scaleRequests map[string]*cloudprovider.ScaleRequest,
	minNodeCountPerZone uint,
	appName string,
	nodeTaints []corev1.Taint,
	maxPods uint,
) {
	c.maintainMinNodesForZoneSpread(ctx,
		scaleRequests,
		minNodeCountPerZone,
		appName,
		nodeTaints,
		maxPods,
	)
}

func NewMockStore(t *testing.T) *Store {
	client := fake.NewSimpleClientset(
		&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "namespace", Name: configMapName,
			},
			BinaryData: map[string][]byte{
				IdleNodeDeadlinesKey: []byte(
					fmt.Sprintf(`{"node1": %s, "node2": %s}`, timestamp1, timestamp2),
				),
				UnavailableNodeTypeDeadlinesKey: []byte(
					fmt.Sprintf(`{"type1": %s, "type2": %s}`, timestamp1, timestamp2),
				),
			},
		},
	)
	var store, err = NewStore(
		context.TODO(),
		"namespace",
		"name",
		client.CoreV1(),
	)
	require.NoError(t, err)
	return store
}

func getNodeType() cloudprovider.NodeType {
	ociShapeStandard := oci.ComputeShapeOCI{
		Shape:     "my-shape",
		Processor: "Intel",
		Series:    "Virtual Machine Standard",
		OCPU:      4,
		Memory:    6,
		IsFlex:    false,
	}
	shape := oci.NewComputeShapeFromStandard(ociShapeStandard)
	clusterId := "clusterId"
	nodeType := shape.NodeType(clusterId)
	nodeType.OnDemandPrice = 0.5
	nodeType.SpotPrice = 0.2
	return nodeType
}

const nodeDestinationId = "node-dest"

func podWithNodePoolName(name string, nodePool string) *corev1.Pod {
	var podSpec = corev1.PodSpec{
		Containers: []corev1.Container{
			{
				Resources: corev1.ResourceRequirements{
					Requests: corev1.ResourceList{
						corev1.ResourceMemory: resource.MustParse("4Gi"),
						corev1.ResourceCPU:    resource.MustParse("2.0"),
					},
				},
			},
		},
		NodeSelector: map[string]string{
			"node.elotl.co/destination": nodeDestinationId,
		},
	}
	return &corev1.Pod{
		Spec: podSpec,
		ObjectMeta: metav1.ObjectMeta{
			Name: name,
			Annotations: map[string]string{
				"node.elotl.co/node-pool-name": nodePool,
			},
		},
	}
}

func TestNodeManager_scaleUpBinSelection(t *testing.T) {
	var (
		nodeType          = getNodeType()
		pod1              = podWithNodePoolName("pod", "node-pool-name")
		pod2              = podWithNodePoolName("pod1", "node-pool-name-1")
		spotPod           = podWithNodePoolName("spot-pod", "node-pool-name")
		cloudProviderMock = &CloudProviderMock{
			scaleUpNodePool: func(
				ctx context.Context,
				computeShape cloudprovider.NodeType,
				nodeLabels map[string]string,
				overrideNodePoolName string,
				numNodes int,
			) (*string, error) {
				requestID := "work-request-id"
				return &requestID, nil
			},

			findNodeTypesWithCapacity: func(
				ctx context.Context,
				r *cloudprovider.NodeTypeRequirements,
			) []cloudprovider.NodeType {
				return []cloudprovider.NodeType{nodeType}
			},
		}
		nodeTypeWithLocation = nodeType
	)
	spotPod.Annotations["node.elotl.co/instance-offerings"] = "spot"
	nodeTypeWithLocation.SubnetLocations = "clusterId"

	cases := []struct {
		name             string
		matchingPodSet   []*corev1.Pod
		expectedNumNodes int
		expectedPricing  cloudprovider.Pricing
	}{
		{
			name:             "1 pod",
			matchingPodSet:   []*corev1.Pod{pod1},
			expectedNumNodes: 1,
			expectedPricing:  cloudprovider.PricingOnDemand,
		},
		{
			name:             "2 pods",
			matchingPodSet:   []*corev1.Pod{pod1, pod2},
			expectedNumNodes: 2,
			expectedPricing:  cloudprovider.PricingOnDemand,
		},
		{
			name:             "spot pod",
			matchingPodSet:   []*corev1.Pod{spotPod},
			expectedNumNodes: 1,
			expectedPricing:  cloudprovider.PricingSpot,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var daemonSetLister, err = kubernetes.NewTestDaemonSetLister(
				[]*appsv1.DaemonSet{},
			)
			assert.NoError(t, err)
			var listerRegistry = kubernetes.NewListerRegistry(
				nil,
				nil,
				nil,
				nil,
				nil,
				nil,
				daemonSetLister,
				nil,
				nil,
				nil,
				nil,
				nil,
				nil,
				nil,
			)
			nm := &NodeManager{
				CloudProvider:       cloudProviderMock,
				ScaleUpOptions:      ScaleUpOptions{},
				ctx:                 context.Background(),
				daemonsetSelector:   labels.Everything(),
				daemonsetExclSet:    sets.New[string](),
				store:               NewMockStore(t),
				scaleActions:        *prometheus.NewCounterVec(prometheus.CounterOpts{}, []string{ActionLabelKey, NodePackingModeLabelKey}),
				startedNodeTypes:    *prometheus.NewCounterVec(prometheus.CounterOpts{}, []string{NodeTypeLabelKey, NodePackingModeLabelKey}),
				nodeStartupDuration: *prometheus.NewHistogramVec(prometheus.HistogramOpts{}, []string{NodePackingModeLabelKey}),
				ListerRegistry:      listerRegistry,
				mode:                luna.BinSelectionMode,
				extraNodeLabels:     map[string]string{},
				archFilter:          luna.ArchFilterAmd64Only,
				pricing: NewGenericOption[cloudprovider.Pricing](
					cloudprovider.PricingOnDemand,
					cloudprovider.PricingOnDemand,
					cloudprovider.PricingOnDemand,
				),
			}
			err = nm.scaleUpBinSelection(tc.matchingPodSet)
			assert.NoError(t, err)
			var nodeArgs = cloudProviderMock.scaleUpNodeArgs
			// scale-request id is random, so let's just test if the key is there
			require.Contains(t, nodeArgs.nodeLabels, cloudprovider.ScaleRequestNodeLabelKey)
			require.Equal(t, nodeArgs.nodeLabels["node.elotl.co/destination"], nodeDestinationId)
			require.Equal(t, nodeTypeWithLocation, nodeArgs.nodeType)
			require.Equal(t, tc.expectedNumNodes, nodeArgs.numNodes)
			require.Equal(t, tc.expectedPricing, nodeArgs.pricing)

			req := nm.store.GetScaleRequests()["node-pool-name"]
			require.Equal(t, req.Status, cloudprovider.RequestStatusInProgress)
			require.Equal(t, tc.expectedNumNodes, req.NumNodes)
			require.Equal(t, true, req.IsBinSelect)
			require.Equal(t, tc.expectedPricing, req.Pricing)
			require.Equal(t, nodeDestinationId, req.NodeDestinationId)
		})
	}
}

type FakeNodeLister struct {
	nodes []*corev1.Node
}

func (f *FakeNodeLister) List(_ labels.Selector) ([]*corev1.Node, error) {
	return f.nodes, nil
}

func (f *FakeNodeLister) Get(string) (*corev1.Node, error) {
	return nil, nil
}

func TestNodeManager_checkTotalGPULimit(t *testing.T) {
	cases := []struct {
		name          string
		nodes         []*corev1.Node
		requestGPU    int
		requestCount  int
		totalGPULimit uint
		scaleRequests map[string]*cloudprovider.ScaleRequest
		limitExceeded bool
		limitCount    int
	}{
		{
			name:          "no gpu requested",
			nodes:         []*corev1.Node{},
			requestGPU:    0,
			requestCount:  1,
			totalGPULimit: 1,
			scaleRequests: make(map[string]*cloudprovider.ScaleRequest),
			limitExceeded: false,
			limitCount:    1,
		},
		{
			name:          "request exceeds limit",
			nodes:         []*corev1.Node{},
			requestGPU:    4,
			requestCount:  1,
			totalGPULimit: 2,
			scaleRequests: make(map[string]*cloudprovider.ScaleRequest),
			limitExceeded: true,
			limitCount:    1,
		},
		{
			name:          "request exceeds limit reduce count helps",
			nodes:         []*corev1.Node{},
			requestGPU:    1,
			requestCount:  6,
			totalGPULimit: 4,
			scaleRequests: make(map[string]*cloudprovider.ScaleRequest),
			limitExceeded: false,
			limitCount:    4,
		},
		{
			name: "request exceeds limit",
			nodes: []*corev1.Node{
				{
					Status: corev1.NodeStatus{
						Capacity: corev1.ResourceList{
							configuration.NvidiaGpuLabel: resource.MustParse("2"),
						},
					},
				},
				{
					Status: corev1.NodeStatus{
						Capacity: corev1.ResourceList{
							configuration.NvidiaGpuLabel: resource.MustParse("4"),
						},
					},
				},
			},
			requestGPU:    5,
			requestCount:  1,
			totalGPULimit: 10,
			scaleRequests: make(map[string]*cloudprovider.ScaleRequest),
			limitExceeded: true,
			limitCount:    1,
		},
		{
			name: "request exceeds limit with scale in progress",
			nodes: []*corev1.Node{
				{
					Status: corev1.NodeStatus{
						Capacity: corev1.ResourceList{
							configuration.NvidiaGpuLabel: resource.MustParse("2"),
						},
					},
				},
				{
					Status: corev1.NodeStatus{
						Capacity: corev1.ResourceList{
							configuration.NvidiaGpuLabel: resource.MustParse("4"),
						},
					},
				},
			},
			requestGPU:    5,
			requestCount:  1,
			totalGPULimit: 11,
			scaleRequests: map[string]*cloudprovider.ScaleRequest{"np": scaleRequestGpu(1)},
			limitExceeded: true,
			limitCount:    1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nm := &NodeManager{
				mode:       luna.BinPackingMode,
				nodeLister: &FakeNodeLister{tc.nodes},
				ScaleUpOptions: ScaleUpOptions{
					ClusterGPULimit: tc.totalGPULimit,
				},
				clusterGPULimitExceeded: *prometheus.NewCounterVec(prometheus.CounterOpts{}, []string{NodePackingModeLabelKey}),
				gpuLabel:                configuration.NvidiaGpuLabel,
			}
			result := nm.newGPULimitChecker().check(tc.requestGPU, tc.requestCount, tc.scaleRequests)
			assert.Equal(t, tc.limitExceeded, result.exceeded)
			assert.Equal(t, tc.limitCount, result.count)
		})
	}
}

func TestGPULimitChecker_message(t *testing.T) {
	checker := gpuLimitChecker{limit: 10}
	msg := checker.message(gpuLimitCheck{
		requestedGPUs:    12,
		clusterTotalGPUs: 9,
		scalingUpGPUs:    0,
	})

	assert.Contains(t, msg, "12 GPUs")
	assert.Contains(t, msg, "clusterGPULimit of 10")
	assert.Contains(t, msg, "9 GPUs running")
	assert.Contains(t, msg, "0 GPUs scaling up")
	assert.Contains(t, msg, "increase clusterGPULimit")

	msg = checker.message(gpuLimitCheck{
		requestedGPUs:    4,
		clusterTotalGPUs: 2,
		scalingUpGPUs:    8,
	})
	assert.Contains(t, msg, "4 GPUs")
	assert.Contains(t, msg, "2 GPUs running")
	assert.Contains(t, msg, "8 GPUs scaling up")
}

func TestIsPodWithBoundPVC(t *testing.T) {
	testCases := []struct {
		name         string
		podFile      string
		boundWithPVC bool
	}{
		{"test_non_ds_pod", "testdata/pod_cpu_demo.yaml", false},
		{"test_ds_pod", "testdata/pod_datadog.yaml", true},
	}

	pvcMap := make(map[string]struct{})
	pvcMap["task-pv-claim"] = struct{}{}

	for _, test := range testCases {
		t.Run(test.name, func(t *testing.T) {
			pod := corev1.Pod{}
			nm := &NodeManager{mode: luna.BinPackingMode}
			kubernetes.LoadResourceFromYaml(t, test.podFile, &pod)
			assert.Equal(t, test.boundWithPVC, nm.isPodWithBoundPVC(&pod, pvcMap))
		})

	}
}

func scaleRequestCpu(numNodes int) *cloudprovider.ScaleRequest {
	return &cloudprovider.ScaleRequest{
		InternalId:  "dummy",
		NumNodes:    numNodes,
		IsBinSelect: true,
	}
}

func scaleRequestGpu(numNodes int) *cloudprovider.ScaleRequest {
	return &cloudprovider.ScaleRequest{
		InternalId:  "dummy",
		NumNodes:    numNodes,
		IsBinSelect: true,
		NodeType:    cloudprovider.NodeType{Gpu: 2},
	}
}

func TestCheckNodeInRequestJoined(t *testing.T) {
	cases := []struct {
		name           string
		request        *cloudprovider.ScaleRequest
		cloudStatus    cloudprovider.RequestStatus
		readyNodes     []*corev1.Node
		podsPending    []*corev1.Pod
		requestExpired bool
		expectedStatus cloudprovider.RequestStatus
	}{
		{
			name:           "instance ready node not in cluster",
			request:        scaleRequestCpu(1),
			cloudStatus:    cloudprovider.RequestStatusSucceeded,
			readyNodes:     []*corev1.Node{{}},
			requestExpired: false,
			expectedStatus: cloudprovider.RequestStatusInProgress,
		},
		{
			name:           "instance ready node not in cluster request expired",
			request:        scaleRequestCpu(1),
			cloudStatus:    cloudprovider.RequestStatusSucceeded,
			readyNodes:     []*corev1.Node{{}},
			requestExpired: true,
			expectedStatus: cloudprovider.RequestStatusFailed,
		},
		{
			name:        "instance ready node in cluster",
			request:     scaleRequestCpu(1),
			cloudStatus: cloudprovider.RequestStatusSucceeded,
			readyNodes: []*corev1.Node{
				{
					ObjectMeta: metav1.ObjectMeta{
						Labels: map[string]string{
							cloudprovider.ScaleRequestNodeLabelKey: "dummy",
						},
					},
				},
			},
			requestExpired: false,
			expectedStatus: cloudprovider.RequestStatusSucceeded,
		},
		{
			name:        "instance ready node in cluster not yet reporting GPU",
			request:     scaleRequestGpu(1),
			cloudStatus: cloudprovider.RequestStatusSucceeded,
			readyNodes: []*corev1.Node{
				{
					ObjectMeta: metav1.ObjectMeta{
						Labels: map[string]string{
							cloudprovider.ScaleRequestNodeLabelKey: "dummy",
						},
					},
				},
			},
			requestExpired: false,
			expectedStatus: cloudprovider.RequestStatusInProgress,
		},
		{
			name:        "instance ready node in cluster and reporting GPU",
			request:     scaleRequestGpu(1),
			cloudStatus: cloudprovider.RequestStatusSucceeded,
			readyNodes: []*corev1.Node{
				{
					ObjectMeta: metav1.ObjectMeta{
						Labels: map[string]string{
							cloudprovider.ScaleRequestNodeLabelKey: "dummy",
						},
					},
					Status: corev1.NodeStatus{
						Capacity: corev1.ResourceList{
							configuration.NvidiaGpuLabel: resource.MustParse("1"),
						},
					},
				},
			},
			requestExpired: false,
			expectedStatus: cloudprovider.RequestStatusSucceeded,
		},
		{
			name:        "instance not ready node in cluster",
			request:     scaleRequestCpu(1),
			cloudStatus: cloudprovider.RequestStatusInProgress,
			readyNodes: []*corev1.Node{
				{
					ObjectMeta: metav1.ObjectMeta{
						Labels: map[string]string{
							cloudprovider.ScaleRequestNodeLabelKey: "dummy",
						},
					},
				},
			},
			requestExpired: false,
			expectedStatus: cloudprovider.RequestStatusSucceeded,
		},
		{
			name:        "instance state unknown but node in cluster",
			request:     scaleRequestCpu(1),
			cloudStatus: cloudprovider.RequestStatusUnknown,
			readyNodes: []*corev1.Node{
				{
					ObjectMeta: metav1.ObjectMeta{
						Labels: map[string]string{
							cloudprovider.ScaleRequestNodeLabelKey: "dummy",
						},
					},
				},
			},
			requestExpired: false,
			expectedStatus: cloudprovider.RequestStatusSucceeded,
		},
		{
			name:        "too few nodes joined cluster",
			request:     scaleRequestCpu(2),
			cloudStatus: cloudprovider.RequestStatusSucceeded,
			readyNodes: []*corev1.Node{
				{
					ObjectMeta: metav1.ObjectMeta{
						Labels: map[string]string{
							cloudprovider.ScaleRequestNodeLabelKey: "dummy",
						},
					},
				},
			},
			requestExpired: false,
			expectedStatus: cloudprovider.RequestStatusInProgress,
		},
		{
			name: "node in cluster but not all pods are running",
			request: &cloudprovider.ScaleRequest{
				InternalId: "dummy",
				NumNodes:   1,
				Pods: []cloudprovider.PodReference{
					{
						Namespace: "default",
						Name:      "busybox-1",
					},
					{
						Namespace: "default",
						Name:      "busybox-2",
					},
				},
			},
			podsPending: []*corev1.Pod{},
			cloudStatus: cloudprovider.RequestStatusInProgress,
			readyNodes: []*corev1.Node{
				{
					ObjectMeta: metav1.ObjectMeta{
						Labels: map[string]string{
							cloudprovider.ScaleRequestNodeLabelKey: "dummy",
						},
					},
				},
			},
			requestExpired: false,
			expectedStatus: cloudprovider.RequestStatusSucceeded,
		},
		{
			name:        "node in cluster some pods are pending",
			cloudStatus: cloudprovider.RequestStatusSucceeded,
			request: &cloudprovider.ScaleRequest{
				NumNodes:   1,
				InternalId: "dummy",
				Pods: []cloudprovider.PodReference{
					{
						Namespace: "default",
						Name:      "busybox-1",
					},
					{
						Namespace: "default",
						Name:      "busybox-2",
					},
				},
			},
			readyNodes: []*corev1.Node{
				{
					ObjectMeta: metav1.ObjectMeta{
						Labels: map[string]string{
							cloudprovider.ScaleRequestNodeLabelKey: "dummy",
						},
					},
				},
			},
			podsPending: []*corev1.Pod{
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "busybox-1"},
					Status: corev1.PodStatus{
						Conditions: []corev1.PodCondition{
							{
								Type:   corev1.PodScheduled,
								Status: corev1.ConditionFalse,
								Reason: corev1.PodReasonUnschedulable,
							},
						},
					},
				},
			},
			expectedStatus: cloudprovider.RequestStatusSucceeded,
		},
		{
			name: "expired node in cluster some pods are pending",
			request: &cloudprovider.ScaleRequest{
				NumNodes:   1,
				InternalId: "dummy",
				Pods: []cloudprovider.PodReference{
					{
						Namespace: "default",
						Name:      "busybox-1",
					},
				},
			},
			requestExpired: true,
			podsPending: []*corev1.Pod{
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "busybox-1"},
					Status: corev1.PodStatus{
						Conditions: []corev1.PodCondition{
							{
								Type:   corev1.PodScheduled,
								Status: corev1.ConditionFalse,
								Reason: corev1.PodReasonUnschedulable,
							},
						},
					},
				},
			},
			expectedStatus: cloudprovider.RequestStatusFailed,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nm := &NodeManager{mode: luna.BinPackingMode, gpuLabel: configuration.NvidiaGpuLabel}
			status, _ := nm.checkNodeInRequestJoinedAndPodsAreRunning(
				tc.request, tc.cloudStatus, nil, tc.readyNodes, tc.podsPending,
				func(request *cloudprovider.ScaleRequest) bool {
					return tc.requestExpired
				})
			assert.Equal(t, tc.expectedStatus, status)
		})

	}
}

func TestGetShapeStorageKey(t *testing.T) {
	cases := []struct {
		name                  string
		nodeType              cloudprovider.NodeType
		isSpotConsideredInPod bool
		expectedKey           string
	}{
		{
			name: "Not spot instance name returned",
			nodeType: cloudprovider.NodeType{
				Name:          "t1.micro",
				SpotSupported: false,
			},
			isSpotConsideredInPod: true,
			expectedKey:           `{"type":"t1.micro","cpu":"0","mem":"0","gpu":"0","gpuType":"","pricing":"ondemand"}`,
		},
		{
			name: "Spot instance name returned with prefix returned",
			nodeType: cloudprovider.NodeType{
				Name:          "t1.micro",
				SpotSupported: true,
			},
			isSpotConsideredInPod: true,
			expectedKey:           `{"type":"t1.micro","cpu":"0","mem":"0","gpu":"0","gpuType":"","pricing":"spot"}`,
		},
		{
			name: "Not Spot N1 instance with attached GPUs",
			nodeType: cloudprovider.NodeType{
				Name:          "n1-standard-32",
				Cpu:           32,
				Memory:        120,
				Gpu:           2,
				GpuType:       "NVIDIA-TESLA-T4",
				SpotSupported: true,
			},
			isSpotConsideredInPod: false,
			expectedKey:           `{"type":"n1-standard-32","cpu":"32","mem":"120","gpu":"2","gpuType":"NVIDIA-TESLA-T4","pricing":"ondemand"}`,
		},
		{
			name: "Spot N1 instance with attached GPUs",
			nodeType: cloudprovider.NodeType{
				Name:          "n1-standard-32",
				Cpu:           32,
				Memory:        120,
				Gpu:           2,
				GpuType:       "NVIDIA-TESLA-T4",
				SpotSupported: true,
			},
			isSpotConsideredInPod: true,
			expectedKey:           `{"type":"n1-standard-32","cpu":"32","mem":"120","gpu":"2","gpuType":"NVIDIA-TESLA-T4","pricing":"spot"}`,
		},
		{
			name: "Not Spot Flex instance",
			nodeType: cloudprovider.NodeType{
				Name:          "VM.Standard.E3.Flex",
				Cpu:           2,
				Memory:        2,
				SpotSupported: true,
			},
			isSpotConsideredInPod: false,
			expectedKey:           `{"type":"VM.Standard.E3.Flex","cpu":"2","mem":"2","gpu":"0","gpuType":"","pricing":"ondemand"}`,
		},
		{
			name: "Spot Flex instance",
			nodeType: cloudprovider.NodeType{
				Name:          "VM.Standard.E3.Flex",
				Cpu:           4,
				Memory:        9,
				SpotSupported: true,
			},
			isSpotConsideredInPod: true,
			expectedKey:           `{"type":"VM.Standard.E3.Flex","cpu":"4","mem":"9","gpu":"0","gpuType":"","pricing":"spot"}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expectedKey, getShapeStorageKey(
				tc.nodeType,
				tc.nodeType.SpotSupported && tc.isSpotConsideredInPod,
			))
		})

	}
}

func fakeContainers(cpu, mem, gpu string) []corev1.Container {
	return []corev1.Container{
		{
			Resources: corev1.ResourceRequirements{
				Requests: corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse(cpu),
					corev1.ResourceMemory: resource.MustParse(mem),
				},
				Limits: corev1.ResourceList{
					corev1.ResourceName(configuration.NvidiaGpuLabel): resource.MustParse(gpu),
				},
			},
		},
	}
}

func fakePod(cpu, mem, gpu string) *corev1.Pod {
	return &corev1.Pod{
		Spec: corev1.PodSpec{Containers: fakeContainers(cpu, mem, gpu)},
	}
}

func fakeDaemonSet(cpu, mem string) *appsv1.DaemonSet {
	return &appsv1.DaemonSet{
		Spec: appsv1.DaemonSetSpec{
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: fakeContainers(cpu, mem, "0"),
				},
			},
		},
	}
}

func TestGetNodeCountForBinpacking(t *testing.T) {
	nodeTypeSmall := &cloudprovider.NodeType{
		AvailableMilliCpu: 1000,
		AvailableMemoryGB: 2.0,
	}
	nodeTypeBig := &cloudprovider.NodeType{
		AvailableMilliCpu: 2000,
		AvailableMemoryGB: 4.0,
	}
	nodeTypeGpu1 := &cloudprovider.NodeType{
		AvailableMilliCpu: 2000,
		AvailableMemoryGB: 4.0,
		Gpu:               1.0,
	}
	nodeTypeGpu2 := &cloudprovider.NodeType{
		AvailableMilliCpu: 2000,
		AvailableMemoryGB: 4.0,
		Gpu:               2.0,
	}
	daemonSet := fakeDaemonSet("100m", "100Mi")

	pod := fakePod("250m", "500Mi", "0")
	pods4 := []*corev1.Pod{pod, pod, pod, pod}
	pods6 := []*corev1.Pod{pod, pod, pod, pod, pod, pod}
	pods7 := []*corev1.Pod{pod, pod, pod, pod, pod, pod, pod}
	pods8 := []*corev1.Pod{pod, pod, pod, pod, pod, pod, pod, pod}

	podGpu := fakePod("250m", "500Mi", "1")
	podsGpu2 := []*corev1.Pod{podGpu, podGpu}
	podsGpu4 := []*corev1.Pod{podGpu, podGpu, podGpu, podGpu}

	var testCases = []struct {
		name       string
		pods       []*corev1.Pod
		daemonSets []*appsv1.DaemonSet
		nodeType   *cloudprovider.NodeType
		expected   int
	}{
		{
			name:     "1 1-gpu pod on 1 1-gpu node",
			pods:     []*corev1.Pod{podGpu},
			nodeType: nodeTypeGpu1,
			expected: 1,
		},
		{
			name:     "4 1-gpu pods on 4 1-gpu nodes",
			pods:     podsGpu4,
			nodeType: nodeTypeGpu1,
			expected: 4,
		},
		{
			name:     "2 1-gpu pods on 1 2-gpu node",
			pods:     podsGpu2,
			nodeType: nodeTypeGpu2,
			expected: 1,
		},
		{
			name:     "pod 1 small node",
			pods:     []*corev1.Pod{pod},
			nodeType: nodeTypeSmall,
			expected: 1,
		},
		{
			name:     "4 pods on small node type",
			pods:     pods4,
			nodeType: nodeTypeSmall,
			expected: 1,
		},
		{
			name:       "4 pods + 1 daemonset on small node type",
			pods:       pods4,
			daemonSets: []*appsv1.DaemonSet{daemonSet},
			nodeType:   nodeTypeSmall,
			expected:   2,
		},
		{
			name:       "4 pods + 1 daemonset on big node type",
			pods:       pods4,
			daemonSets: []*appsv1.DaemonSet{daemonSet},
			nodeType:   nodeTypeBig,
			expected:   1,
		},
		{
			name:       "6 pods + 1 daemonset on small node type",
			pods:       pods6,
			daemonSets: []*appsv1.DaemonSet{daemonSet},
			nodeType:   nodeTypeSmall,
			expected:   2,
		},
		{
			name:       "7 pods + 1 daemonset on small node type",
			pods:       pods7,
			daemonSets: []*appsv1.DaemonSet{daemonSet},
			nodeType:   nodeTypeSmall,
			expected:   3,
		},
		{
			name:       "7 pods + 1 daemonset on big node type",
			pods:       pods7,
			daemonSets: []*appsv1.DaemonSet{daemonSet},
			nodeType:   nodeTypeBig,
			expected:   1,
		},
		{
			name:       "8 pods + 1 daemonset on big node type",
			pods:       pods8,
			daemonSets: []*appsv1.DaemonSet{daemonSet},
			nodeType:   nodeTypeBig,
			expected:   2,
		},
		{
			name:     "8 pods on big node type",
			pods:     pods8,
			nodeType: nodeTypeBig,
			expected: 1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			nm := &NodeManager{mode: luna.BinPackingMode, gpuLabel: configuration.NvidiaGpuLabel}
			assert.Equal(
				t,
				tc.expected,
				nm.getNodeCountForPacking(tc.pods, tc.daemonSets, tc.nodeType))
		})
	}
}

func TestShapeFamiliesToString(t *testing.T) {
	assert.Equal(
		t,
		shapeFamiliesToString(
			map[string]struct{}{
				"family1": {},
			},
		),
		"family1",
	)
	assert.Equal(
		t,
		shapeFamiliesToString(
			map[string]struct{}{
				"family1": {},
				"family2": {},
				"family3": {},
			},
		),
		"family1, family2, family3",
	)
}

func nodeManagerNodeTypeMatch(
	t *testing.T,
	mode luna.PackingMode,
	global string,
	binSelect string,
	binPacking string,
) *NodeManager {
	var ntm, err = nodeTypeMatcher(
		&luna.LunaOptions{
			NodeTypeRegexp: global,
			BinSelectOptions: luna.BinSelectOptions{
				BinSelectNodeTypeRegexp: binSelect,
			},
			BinPackingOptions: luna.BinPackingOptions{
				BinPackingNodeTypeRegexp: binPacking,
			},
		},
	)
	require.NoError(t, err)

	return &NodeManager{
		nodeTypeMatch: ntm,
		mode:          mode,
		store:         NewFakeStore(t, nil),
		archFilter:    luna.ArchFilterAny,
	}
}

func TestFindLowestPriceShapeNodeTypeMatch(t *testing.T) {
	var nodeTypes = []cloudprovider.NodeType{
		cloudprovider.NodeType{Name: "t3a.medium", OnDemandPrice: 0.0376},
		cloudprovider.NodeType{Name: "t3a.large", OnDemandPrice: 0.0752},
		cloudprovider.NodeType{Name: "m5.xlarge", OnDemandPrice: 0.192},
	}

	var cases = []struct {
		global      string
		binSelect   string
		binPacking  string
		isBinSelect bool    // bin packing is the default
		expected    string  // name of the expected shape
		price       float64 // price of the expected shape
	}{
		{
			expected: "t3a.medium",
			price:    0.0376,
		},
		{
			global:   `^m5\.xlarge$`,
			expected: "m5.xlarge",
			price:    0.192,
		},
		{
			global:   `^m5\..*$`,
			expected: "m5.xlarge",
			price:    0.192,
		},
		{
			global:   `^.*\.large$`,
			expected: "t3a.large",
			price:    0.0752,
		},
		{
			global:     `^t3a\..*$`,
			binPacking: `^m5\.xlarge$`,
			expected:   "m5.xlarge",
			price:      0.192,
		},
		{
			global:      `^t3a\..*$`,
			binSelect:   `^m5\.xlarge$`,
			isBinSelect: true,
			expected:    "m5.xlarge",
			price:       0.192,
		},
	}

	for _, c := range cases {
		t.Run(
			fmt.Sprintf(
				"%s_%s_%s_%t",
				c.global,
				c.binSelect,
				c.binPacking,
				c.isBinSelect,
			),
			func(t *testing.T) {
				var mode = luna.BinPackingMode
				if c.isBinSelect {
					mode = luna.BinSelectionMode
				}
				var nm = nodeManagerNodeTypeMatch(
					t,
					mode,
					c.global,
					c.binSelect,
					c.binPacking,
				)
				var result, price, _, _ = nm.findLowestPriceShape(
					nodeTypes,
					false, // Spot considered
					false, // Spot required
					0,     // maxCost
					&NodeTypeFilter{
						archFilter: nm.archFilter,
						regexp:     nm.nodeTypeMatch.Get(nm.mode),
					},
					ShapeProvisioningMsg,
				)
				require.NotNil(t, result)
				require.Equal(t, c.expected, result.Name)
				require.Equal(t, c.price, price)
			},
		)
	}
}

func TestFindLowestPriceShapeNodeTypeMatchNotFound(t *testing.T) {
	var nodeTypes = []cloudprovider.NodeType{
		cloudprovider.NodeType{Name: "t3a.medium"},
		cloudprovider.NodeType{Name: "t3a.large"},
		cloudprovider.NodeType{Name: "m5.xlarge"},
	}

	var nm = nodeManagerNodeTypeMatch(
		t,
		luna.BinPackingMode,
		`^c6\..*$`,
		"",
		"",
	)
	var result, _, _, _ = nm.findLowestPriceShape(
		nodeTypes,
		false, // SpotConsidered
		false, // SpotRequired
		0,     // maxCost
		&NodeTypeFilter{},
		ShapeProvisioningMsg,
	)
	require.Nil(t, result)
}

func TestFindLowestPriceShapeNodeTypePodConfigRegexp(t *testing.T) {
	var (
		foundNodeType = cloudprovider.NodeType{Name: "m5.xlarge", OnDemandPrice: 0.1920}
		nodeTypes     = []cloudprovider.NodeType{
			cloudprovider.NodeType{Name: "t3a.medium", OnDemandPrice: 0.0376},
			cloudprovider.NodeType{Name: "t3a.large", OnDemandPrice: 0.0752},
			foundNodeType,
		}
		nm = nodeManagerNodeTypeMatch(
			t,
			luna.BinPackingMode,
			``,
			"",
			"",
		)
		regexpNoMatch = regexp.MustCompile(`^c6\..*$`)
		regexpMatch   = regexp.MustCompile(`^m5\..*$`)
	)
	var result, _, _, _ = nm.findLowestPriceShape(
		nodeTypes,
		false, // SpotConsidered
		false, // SpotRequired
		0,     // maxCost
		&NodeTypeFilter{archFilter: nm.archFilter, regexp: regexpNoMatch},
		ShapeProvisioningMsg,
	)
	require.Nil(t, result)
	result, _, _, _ = nm.findLowestPriceShape(
		nodeTypes,
		false, // SpotConsidered
		false, // SpotRequired
		0,     // maxCoast
		&NodeTypeFilter{archFilter: nm.archFilter, regexp: regexpMatch},
		ShapeProvisioningMsg,
	)
	require.Equal(t, &foundNodeType, result)
}

func TestFindLowestPriceShapeArchitecture(t *testing.T) {
	var (
		foundNodeTypeT4G = cloudprovider.NodeType{
			Name:          "t4g.medium",
			Architecture:  cloudprovider.Arm64Architecture,
			OnDemandPrice: 0.03,
		}
		foundNodeTypeT3A = cloudprovider.NodeType{
			Name:          "t3a.medium",
			Architecture:  cloudprovider.Amd64Architecture,
			OnDemandPrice: 0.0376,
		}
		nodeTypes = []cloudprovider.NodeType{
			foundNodeTypeT4G,
			foundNodeTypeT3A,
			cloudprovider.NodeType{
				Name:          "t3a.large",
				Architecture:  cloudprovider.Amd64Architecture,
				OnDemandPrice: 0.0752,
			},
			cloudprovider.NodeType{
				Name:          "t4g.large",
				Architecture:  cloudprovider.Amd64Architecture,
				OnDemandPrice: 0.06,
			},
		}
		nm = nodeManagerNodeTypeMatch(
			t,
			luna.BinPackingMode,
			``,
			"",
			"",
		)
	)
	var result, _, _, _ = nm.findLowestPriceShape(
		nodeTypes,
		false, // SpotConsidered
		false, // SpotRequired
		0,     // maxCost
		&NodeTypeFilter{podArch: "arm64"},
		ShapeProvisioningMsg,
	)
	require.Equal(t, &foundNodeTypeT4G, result)
	result, _, _, _ = nm.findLowestPriceShape(
		nodeTypes,
		false, // SpotConsidered
		false, // SpotRequired
		0,     // maxCoast
		&NodeTypeFilter{podArch: "amd64"},
		ShapeProvisioningMsg,
	)
	require.Equal(t, &foundNodeTypeT3A, result)
	result, _, _, _ = nm.findLowestPriceShape(
		nodeTypes,
		false, // SpotConsidered
		false, // SpotRequired
		0,     // maxCoast
		&NodeTypeFilter{
			archFilter:    luna.ArchFilterAny,
			includeFamily: []string{"t3a"},
			isFamily:      strings.HasPrefix,
		},
		ShapeProvisioningMsg,
	)
	require.Equal(t, &foundNodeTypeT3A, result)
	result, _, _, _ = nm.findLowestPriceShape(
		nodeTypes,
		false, // SpotConsidered
		false, // SpotRequired
		0,     // maxCoast
		&NodeTypeFilter{
			archFilter:    luna.ArchFilterAny,
			includeFamily: []string{"t4g"},
			isFamily:      strings.HasPrefix,
		},
		ShapeProvisioningMsg,
	)
	require.Equal(t, &foundNodeTypeT4G, result)
	result, _, _, _ = nm.findLowestPriceShape(
		nodeTypes,
		false, // SpotConsidered
		false, // SpotRequired
		0,     // maxCoast
		&NodeTypeFilter{
			archFilter:    luna.ArchFilterAny,
			excludeFamily: []string{"t3a"},
			isFamily:      strings.HasPrefix,
		},
		ShapeProvisioningMsg,
	)
	require.Equal(t, &foundNodeTypeT4G, result)
	result, _, _, _ = nm.findLowestPriceShape(
		nodeTypes,
		false, // SpotConsidered
		false, // SpotRequired
		0,     // maxCoast
		&NodeTypeFilter{
			archFilter:    luna.ArchFilterAny,
			excludeFamily: []string{"t4g"},
			isFamily:      strings.HasPrefix,
		},
		ShapeProvisioningMsg,
	)
	require.Equal(t, &foundNodeTypeT3A, result)
}
