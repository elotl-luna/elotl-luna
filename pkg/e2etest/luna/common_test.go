// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package luna

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/client-go/util/retry"

	"github.com/elotl-luna/elotl-luna/pkg/luna"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider/azure"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider/gcp"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider/oci"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	elotlk8s "github.com/elotl-luna/elotl-luna/pkg/kubernetes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"
)

func describeAWSInstanceOfCurrentRun(e *ec2.Client) *ec2.DescribeInstancesOutput {
	filters := []ec2types.Filter{
		{
			Name:   aws.String("tag:testTag"),
			Values: []string{"*"},
		},
		{
			Name:   aws.String("instance-state-name"),
			Values: []string{"pending", "running"},
		},
	}
	resp, err := e.DescribeInstances(context.TODO(), &ec2.DescribeInstancesInput{
		Filters: filters,
	})
	if err != nil {
		fmt.Printf("cannot describe instances: %s", err)
	}
	return resp
}

func describeAWSSpotInstanceOfCurrentRun(
	t *testing.T,
	e *ec2.Client,
	systestId string,
) *ec2.DescribeInstancesOutput {
	t.Helper()
	filters := []ec2types.Filter{
		{
			Name:   aws.String("tag:testTag"),
			Values: []string{systestId},
		},
		{
			Name:   aws.String("instance-state-name"),
			Values: []string{"pending", "running"},
		},
		{
			Name:   aws.String("instance-lifecycle"),
			Values: []string{"spot"},
		},
	}
	resp, err := e.DescribeInstances(context.TODO(), &ec2.DescribeInstancesInput{
		Filters: filters,
	})
	assert.NoError(t, err)
	return resp
}

func terminateAWSInstancesOfCurrentRun(e *ec2.Client) {
	//  Name=tag:testTag,Values=$node_tag_values Name=instance-state-name,Values=pending,running
	resp := describeAWSInstanceOfCurrentRun(e)

	var instanceIds []string //nolint:prealloc

	fmt.Printf("Terminating %d EC2 instances...\n", len(resp.Reservations))
	for _, res := range resp.Reservations {
		for _, instance := range res.Instances {
			instanceIds = append(instanceIds, aws.ToString(instance.InstanceId))
		}
	}
	if len(instanceIds) == 0 {
		fmt.Println("no instances to terminate")
		return
	}

	fmt.Printf("terminating following instances: %s\n", instanceIds)
	_, err := e.TerminateInstances(context.TODO(), &ec2.TerminateInstancesInput{InstanceIds: instanceIds})
	if err != nil {
		fmt.Printf("cannot terminate instances: %s %s\n", instanceIds, err)
	}

	removeEKSTopAwareVolume()
}

func isTryAgainLaterError(error string) bool {
	return strings.Contains(strings.ToLower(error), "try again later")
}

var nodePoolDeleteRetry = wait.Backoff{
	Steps:    12,
	Duration: 30 * time.Second,
	Factor:   1.0,
	Jitter:   0.1,
}

func deleteGKENodePoolsFromTestSuite(c client.Client, gcpClient gcp.GCPClient) {
	fmt.Println("trying to clean orphan GKE nodes...")
	ctx := context.TODO()
	nodePools, err := gcpClient.ListNodePools(ctx)
	if err != nil {
		panic(err)
	}

	for _, np := range nodePools {
		// Note: not checking luna.NodeManagedByKey value; expects only 1 test suite copy running
		_, found := np.Config.GetLabels()[luna.NodeManagedByKey]
		if found {
			nodePoolName := np.Name
			fmt.Printf("deleting node pool %s\n", nodePoolName)
			// GCP limits concurrent operations; if >5 outstanding, issues "try again later" error.
			err = retry.OnError(nodePoolDeleteRetry, func(err error) bool {
				if err == nil {
					return false
				}
				return isTryAgainLaterError(err.Error())
			}, func() error {
				return gcpClient.DeleteNodePool(ctx, np)
			})
			if err != nil {
				fmt.Printf("error deleting nodepool %s : %s\n", nodePoolName, err)
				continue
			}
			fmt.Printf("successfully deleted nodepool %s\n", nodePoolName)
		}
	}
}

func deleteAKSNodePoolsFromTestSuite(c client.Client, aksClient *azure.AzureClient) {
	fmt.Println("trying to clean orphan AKS nodes...")
	ctx := context.TODO()
	nodePools, err := aksClient.GetNodePools(ctx)
	if err != nil {
		panic(err)
	}

	for _, np := range nodePools {
		// Note: not checking luna.NodeManagedByKey value; expects only 1 test suite copy running
		_, found := np.Properties.NodeLabels[luna.NodeManagedByKey]
		if found {
			nodePoolName := *np.Name
			fmt.Printf("deleting node pool %s\n", nodePoolName)
			err = aksClient.DeleteNodePool(ctx, np)
			if err != nil {
				fmt.Printf("error deleting nodepool %s : %s\n", nodePoolName, err)
				continue
			}
			fmt.Printf("successfully deleted nodepool %s\n", nodePoolName)
		}
	}
}

func deleteOKENodePoolsFromTestSuite(c client.Client, okeClient oci.OciClient) {
	fmt.Println("trying to clean orphan OKE nodes...")
	ctx := context.TODO()
	clusterId := os.Getenv("OCI_CLUSTER_ID")
	cluster, err := okeClient.GetCluster(ctx, &clusterId)
	if err != nil {
		panic(err)
	}
	compartmentId := *cluster.CompartmentId
	nodePools, err := okeClient.ListNodePools(ctx, &compartmentId, &clusterId)
	if err != nil {
		panic(err)
	}

	for _, np := range nodePools.Items {
		// Note: not checking luna.NodeManagedByKey value; expects only 1 test suite copy running
		if _, found := oci.HasLabelKey(&np, luna.NodePoolNameKey); found { // is managed by Luna
			nodePoolName := *np.Name
			fmt.Printf("deleting node pool %s\n", nodePoolName)
			_, err = okeClient.DeleteNodePool(ctx, np.Id)
			if err != nil {
				fmt.Printf("error deleting nodepool %s : %s\n", nodePoolName, err)
				continue
			}
			fmt.Printf("successfully deleted nodepool %s\n", nodePoolName)
		}
	}
}

func deleteNamespace(name string, c client.Client) {
	fmt.Printf("deleting namespace %s...\n", name)
	err := c.Delete(context.TODO(), &v1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}})
	if err != nil {
		fmt.Printf("Error deleting namespace %s: %s\n", name, err)
	}
	// XXX Does that mean that sometime that delete above doesn’t work???
	// If this FUD?
	err = ensureNamespaceDeleted(name, c)
	if err != nil {
		fmt.Printf("Error deleting namespace %s: %s\n", name, err)
	}
}

func ensureNamespaceDeleted(namespace string, c client.Client) error {
	ctx := context.TODO()
	return wait.PollUntilContextTimeout(ctx, time.Second, 60*time.Second, true, func(_ context.Context) (bool, error) {
		n := &v1.Namespace{}
		err := c.Get(ctx, types.NamespacedName{Name: namespace}, n)
		if errors.IsNotFound(err) {
			fmt.Printf("namespace %s not found\n", namespace)
			return true, nil
		}
		return false, err
	})
}

type e2eKubeClients struct {
	lunaClient    client.Client
	lunaClientSet *kubernetes.Clientset
}

func getKubeClients() *e2eKubeClients {
	lunaKubeconfigPath := os.Getenv("LUNA_KUBECONFIG")

	if lunaKubeconfigPath == "" {
		fmt.Println("please set LUNA_KUBECONFIG env var")
		os.Exit(1)
	}
	log.SetLogger(klog.NewKlogr())
	lunaClient, _, err := elotlk8s.NewClientAndConfig(lunaKubeconfigPath)
	if err != nil {
		fmt.Printf("cannot setup luna kube client for cluster, please set LUNA_KUBECONFIG env to luna kubeconfig path: %s", err)
		os.Exit(1)
	}

	err = os.Setenv("KUBECONFIG", lunaKubeconfigPath)
	if err != nil {
		fmt.Printf("cannot set KUBECONFIG env var %s", err)
		os.Exit(1)
	}
	lunaClientSet, err := elotlk8s.CreateKubeClient(lunaKubeconfigPath)
	if err != nil {
		fmt.Printf("%s", err)
		os.Exit(1)
	}

	return &e2eKubeClients{
		lunaClient:    lunaClient,
		lunaClientSet: lunaClientSet,
	}
}

func labelSelectorFromReleaseName(systestId string) labels.Selector {
	req, err := labels.NewRequirement(
		"app.kubernetes.io/part-of",
		selection.Equals,
		[]string{systestId},
	)
	noError(err, "can't create label requirement")
	sel := labels.NewSelector()
	sel = sel.Add(*req)

	return sel
}

func ensureLunaIsNotRunningOnNodeManagedByLuna(
	t *testing.T,
	c client.Client,
	systestId string,
) {
	sel := labelSelectorFromReleaseName(systestId)

	podList := &v1.PodList{}
	err := c.List(
		context.TODO(),
		podList,
		&client.ListOptions{
			LabelSelector: sel,
			Namespace:     os.Getenv("LUNA_CLUSTER_NAMESPACE"),
		},
	)
	require.NoError(t, err, "Listing pods: %s", sel)
	if len(podList.Items) != 2 {
		t.Fatalf("bad pod list length got %d expected 2", len(podList.Items))
	}
	for _, pod := range podList.Items {
		podNode := &v1.Node{}
		err = c.Get(context.TODO(), types.NamespacedName{Name: pod.Spec.NodeName}, podNode)
		require.NoError(t, err)
		for key := range podNode.GetLabels() {
			if luna.NodeManagedByKey == key {
				t.Fatalf(
					"Pod %s is running on node %s managed by luna, verify NodeAffinity in luna manifest",
					pod.GetName(),
					podNode.GetName(),
				)
			}
		}
	}

}

func setupEc2Client(t *testing.T) *ec2.Client {
	awsCfg, err := config.LoadDefaultConfig(context.TODO())
	require.NoError(t, err)
	return ec2.NewFromConfig(awsCfg)
}

func skipOnGKE(t *testing.T) {
	if *e2eLunaGKE {
		t.Skip("not running on GKE")
	}
}

func skipOnAKS(t *testing.T) {
	if *e2eLunaAKS {
		t.Skip("not running on AKS")
	}
}

func skipOnOKE(t *testing.T) {
	if *e2eLunaOKE {
		t.Skip("not running on OKE")
	}
}

//nolint:unused
func skipOnEKS(t *testing.T) {
	if *e2eLunaEKS {
		t.Skip("not running on EKS")
	}
}

func removeLunaNodeFinalizer() {
	removeLunaFinalizerCmd := `kubectl get nodes -ojsonpath='{range .items[*].metadata}{@.name}:{@.finalizers}{"\n"}' | grep "node.elotl.co/graceful-termination" | cut -d ':' -f 1 | xargs kubectl patch node --type='json' -p='[{"op": "remove", "path": "/metadata/finalizers"}]'`
	cmd := exec.Command("/bin/bash", "-c", removeLunaFinalizerCmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		fmt.Printf("error while removing luna finalizer out=%v, err=%v\n", string(out), err)
	}
}

// The pvc and sc created by TestEKSTopAwareVolumeZoneAffinity are not namespaced, and can leak if the test fails.
// Issue delete command for them.
func removeEKSTopAwareVolume() {
	removePVCCmd := "kubectl delete pvc/ebs-claim"
	pvccmd := exec.Command("/bin/bash", "-c", removePVCCmd)
	pvcout, pvcerr := pvccmd.CombinedOutput()
	fmt.Printf("removing pvc if it still exists out=%v, err=%v\n", string(pvcout), pvcerr)

	removeSCCmd := "kubectl delete sc/ebs-sc"
	sccmd := exec.Command("/bin/bash", "-c", removeSCCmd)
	scout, scerr := sccmd.CombinedOutput()
	fmt.Printf("removing sc if it still exists out=%v, err=%v\n", string(scout), scerr)
}
