// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package luna

import (
	"context"
	"flag"
	"fmt"
	"os"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ec2"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider/azure"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider/gcp"
	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider/oci"
	"github.com/elotl-luna/elotl-luna/pkg/luna"
	"github.com/oracle/oci-go-sdk/v65/common"
)

var (
	e2eLuna    = flag.Bool("e2e-luna", false, "set this flag to run Luna E2E test")
	e2eLunaGKE = flag.Bool("e2e-luna-gke", false, "set this flag to run Luna E2E test on GKE")
	e2eLunaAKS = flag.Bool("e2e-luna-aks", false, "set this flag to run Luna E2E test on AKS")
	e2eLunaOKE = flag.Bool("e2e-luna-oke", false, "set this flag to run Luna E2E test on OKE")
	e2eLunaEKS = flag.Bool("e2e-luna-eks", false, "set this flag to run Luna E2E test on EKS") //nolint:unused
	cleanup    = flag.String("e2e-cleanup", "never", "e2e cleanup directive, either: never, always, success, only")

	waitTimeout = flag.Duration("e2e-wait-timeout", 20*time.Minute, "wait timeout duration")

	// We use this to track the number of Luna helm installs in the cluster.
	// This is necessary to prevent the common namespace deletion before all the
	// helm uninstall runs have completed.
	lunaInstalls sync.WaitGroup
)

func removeSystestResources(kubeClients *e2eKubeClients) {
	var namespace = os.Getenv("LUNA_CLUSTER_NAMESPACE")

	// Ensure Luna instances uninstalled first, so they don't interfere w/resource cleanup
	var prewg sync.WaitGroup
	prewg.Add(1)
	go func() {
		lunaInstalls.Wait()
		deleteNamespace(namespace, kubeClients.lunaClient)
		prewg.Done()
	}()
	prewg.Wait()

	removeSystestResource(kubeClients, namespace)
	fmt.Println("Clean up done")
}

func removeSystestResource(kubeClients *e2eKubeClients, namespace string) {
	removeLunaNodeFinalizer()
	switch {
	case *e2eLunaGKE:
		gcpZone := os.Getenv("CLUSTER_REGION")
		gkeClusterName := os.Getenv("CLUSTER_NAME")
		gcpProject := os.Getenv("PROJECT_NAME")
		if gcpProject == "" {
			noError(fmt.Errorf("PROJECT_NAME not set"), "PROJECT_NAME must be set to the GCP project ID for GKE systest cleanup")
		}
		gcpClient, err := gcp.NewClient(
			context.TODO(),
			gcpZone,
			gkeClusterName,
			gcpProject,
			luna.NodeManagedByKey,
			"elotl-luna", // XXX fix
			luna.NodeSelectorKey,
			luna.NodePoolBPGroupKey,
		)
		noError(err, "unable to set up gcp client")

		// clean up other GCP resources
		deleteGKENodePoolsFromTestSuite(kubeClients.lunaClient, gcpClient)
	case *e2eLunaAKS:
		aksSubscriptionId := os.Getenv("SUBSCRIPTION_ID")
		aksResourceGroup := os.Getenv("RESOURCE_GROUP")
		aksClusterName := os.Getenv("CLUSTER_NAME")
		aksClient, err := azure.NewAzureClient(
			aksSubscriptionId,
			aksResourceGroup,
			aksClusterName,
			luna.NodeManagedByKey,
			luna.NodeSelectorKey,
			luna.NodePoolBPGroupKey,
		)
		noError(err, "unable to set up aks client")

		// clean up other AKS resources
		deleteAKSNodePoolsFromTestSuite(kubeClients.lunaClient, aksClient)
	case *e2eLunaOKE:
		okeClient := oci.NewOciClient(common.DefaultConfigProvider())

		// clean up other OKE resources
		deleteOKENodePoolsFromTestSuite(kubeClients.lunaClient, okeClient)
	default:
		awsCfg, err := config.LoadDefaultConfig(context.TODO())
		noError(err, "unable to load SDK config")
		ec2Client := ec2.NewFromConfig(awsCfg)

		// clean up other AWS resources
		terminateAWSInstancesOfCurrentRun(ec2Client)
	}
}

func noError(err error, msgsAndArgs ...interface{}) {
	if err != nil {
		errorMsg := fmt.Sprintf("%+v", msgsAndArgs...)

		// get filename and line number from which we are called
		callerMsg := "no caller info"
		_, file, line, ok := runtime.Caller(1)
		if ok {
			callerMsg = fmt.Sprintf("%v, line %v", file, line)
		}

		fmt.Printf("Unexpected error (%s): %s; %s\n", callerMsg, err.Error(), errorMsg)
		os.Exit(1)
	}
}

/*
TestMain: the entry point for the end to end tests.

If anything fails in TestMain the tests aren’t executed; an error message
is written on stdout; and the binary exits with code 1.
*/

func TestMain(m *testing.M) {
	flag.Parse()

	if !*e2eLuna {
		fmt.Println("skipping e2etest because -e2e-luna flag was not set")
		return
	}

	kubeClients := getKubeClients()
	if *cleanup == "only" {
		*e2eLuna = false
	}

	// Run the tests and exit
	code := m.Run()

	switch *cleanup {
	case "always", "only":
		removeSystestResources(kubeClients)
	case "never":
		break
	case "success":
		if code == 0 {
			removeSystestResources(kubeClients)
		}
	default:
		fmt.Println("Invalid -e2e-cleanup flag:", *cleanup)
	}
	os.Exit(code)
}
