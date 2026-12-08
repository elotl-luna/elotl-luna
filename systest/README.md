# System tests

## LUNA

To run systests via Github actions, add a comment to the pull request you
want to run the systests against: `test luna <sha>`, where `<sha>` is the
full 40-character head commit you reviewed, optionally followed by
`with gcp` or `with azure` (`with oci` is accepted, but the OKE jobs are
disabled). The run uses the pull request's code with the cloud credentials,
so read the whole diff first. The run is refused if the pull request's head
is any other commit, and pull requests from forks must name it. Within this
repository, plain `test luna` still runs the head commit. The tutorial tests
use `tutorials luna <sha>` the same way. The comment must start with the
command on its first line; comments that only mention it are ignored.

A rocket emoji on the comment will confirm that the request is processed,
after the run has completed a comment with the results and a link to the
build will be posted in the pull request.

### Overview

CI runs the tests against existing workload clusters in GKE and AKS. Tests
are isolated to a unique namespace in their cluster with the format
`<provider>-pr<pr_number>-<run_id>`. The Luna deployment pods are also in
this namespace, so it's clear which objects and resources belong to which
run.

### Repository configuration

The workflows ([`luna_e2e.yaml`](../.github/workflows/luna_e2e.yaml) and
[`luna_tutorials.yml`](../.github/workflows/luna_tutorials.yml)) read the
clusters to test against from these repository settings (Settings → Secrets
and variables → Actions). Values that identify the project's cloud resources
are secrets, so they are masked in the public run logs; the region and zone
are plain variables. A run fails early, naming the missing ones, if the
credentials are available but one of these is not set.

| Name | Kind | Used for |
| --- | --- | --- |
| `E2E_GCP_PROJECT_ID` | Secret | GCP project that holds the GKE test cluster |
| `E2E_GKE_WORKLOAD_IDENTITY_PROVIDER` | Secret | Workload Identity Federation provider the workflow authenticates to GCP with (`projects/<number>/locations/global/workloadIdentityPools/<pool>/providers/<provider>`) |
| `E2E_GKE_CLUSTER_NAME` | Secret | GKE test cluster |
| `E2E_GKE_CLUSTER_REGION` | Variable | GKE test cluster's region (or zone) |
| `E2E_AKS_CLUSTER_NAME` | Secret | AKS test cluster |
| `E2E_AKS_CLUSTER_ZONE` | Variable | AKS test cluster's location |
| `E2E_AKS_CLUSTER_RESOURCE_GROUP` | Secret | AKS test cluster's resource group |
| `E2E_AKS_CLIENT_ID` | Secret | Client ID of the managed identity Luna uses through workload identity |
| `E2E_AKS_MANAGED_IDENTITY` | Secret | Name of that managed identity |
| `E2E_OCI_CLUSTER_ID` | Secret | OKE test cluster OCID (the OKE jobs are currently disabled) |

Credentials stay in repository secrets: `LUNA_E2E_SERVICE_ACCOUNT_OAUTH2_EMAIL`
(GCP login), `AZURE_CLIENT_ID`, `AZURE_TENANT_ID` and `AZURE_SUBSCRIPTION_ID`
(Azure login), and the `OCI_CLI_*` secrets. Runs without the secrets, such as
pull requests from forks and Dependabot, skip the tests.

The test images are pushed to `ghcr.io/elotl-luna/luna-dev` and
`ghcr.io/elotl-luna/luna-admission-webhook-dev` with the workflow's
`GITHUB_TOKEN`, so no registry secret is needed. The test clusters pull them
with an image pull secret built from the same token (`DOCKER_SERVER=ghcr.io`),
which expires when the job ends.

To get a kubeconfig for a test cluster:

```shell
gcloud container clusters get-credentials "$E2E_GKE_CLUSTER_NAME" --region "$E2E_GKE_CLUSTER_REGION" --project "$E2E_GCP_PROJECT_ID"
az aks get-credentials --name "$E2E_AKS_CLUSTER_NAME" --resource-group "$E2E_AKS_CLUSTER_RESOURCE_GROUP"
```

### Common issues & debugging entry points
<details>
<summary>Systest file locations & summary</summary>

The Github actions workflow is defined by `.github/workflows/luna_e2e.yaml`.

This workflow builds new Luna images from your branch, and uses helm to deploy it to the GKE or AKS workload cluster. The workflow then uses `go test ...` to call the actual systests defined in `pkg/e2etest/luna/e2e_test.go`.

These tests rely on k8s objects defined in `pkg/e2etest/luna/testdata`, which are applied to the workload cluster to be managed by your Luna deployment.
</details>
<details>
<summary>Webhook (Luna pods fail to scale up)</summary>

From time to time the uninstall / clean-up process for the integration tests leaves the webhook behind.

On each cloud provider, integration tests first run the deployment script (`helm install ...`), and then run the systests (`go test ...`). If the integration test becomes stuck on this first deployment step due to the Luna pods being unable to scale up / become available, it is likely the fault of an erroneous webhook.

1. Get the kubeconfig/context for the cluster in which the deployment step is failing (see the "Overview" section)
2. See if there are any unexpected webhooks. Webhooks should never be >1hr old, as the timeout for the tests would not normally allow it. 

```
$ kubectl get mutatingwebhookconfigurations.admissionregistration.k8s.io
```

```
NAME                                             WEBHOOKS   AGE
04999-luna-1b98f84-webhook                       1          14m     <-- webhook for your test run that's currently unable to scale up
04999-luna-865b8b9-webhook                       1          179m    <-- unexpected webhook
0500-amazon-eks-fargate-mutation.amazonaws.com   2          3d21h
cert-manager-webhook                             1          9d
pod-identity-webhook                             1          14d
vpc-resource-mutating-webhook                    1          14d
```

3. Delete the unexpected webhook

```
kubectl delete mutatingwebhookconfigurations.admissionregistration.k8s.io 04999-luna-865b8b9-webhook
```

4. Confirm deletion

```
$ kubectl get mutatingwebhookconfigurations.admissionregistration.k8s.io
```

```
NAME                                             WEBHOOKS   AGE
04999-luna-1b98f84-webhook                       1          14m
0500-amazon-eks-fargate-mutation.amazonaws.com   2          3d21h
cert-manager-webhook                             1          9d
pod-identity-webhook                             1          14d
vpc-resource-mutating-webhook                    1          14d
```

Now your pods should be created, and the integration test should move on past the deployment step. If your test has already failed due to a timeout waiting for these pods to be created, it may be necessary to push a new commit to re-trigger the tests in a clean environment (see "").
</details>
<details>
<summary>Re-run tests with a new commit</summary>
Sometimes it appears resources can be improperly cleaned up after a failed test. Because tests are namespaced by `systestInstance` (commit short SHA) and PR number, re-running the tests on the same commit can cause issues conflicting with these resources. If you're worried this is happening (apparently random failures occuring) you might try amending your latest commit with no change, and force pushing this.

```
git commit --amend --allow-empty
git push -f
```

This should re-trigger the tests under a new namespace, and avoid any unexpected errors.
</details>


### Adding new systest clusters
When adding new clusters, ensure that this file is updated to reflect them.

<details>
<summary>Add a new EKS cluster</summary>

1. Create cluster

```
eksctl --region=<region> create cluster --name=<cluster_name>
```

2. Create new IAM policy `<cluster_name>-assumable` with the permissions below

```
{
    "Statement": [
        {
            "Action": [
                "ec2:*",
                "eks:DescribeCluster",
                "sts:AssumeRole"
            ],
            "Effect": "Allow",
            "Resource": "*"
        }
    ],
    "Version": "2012-10-17"
}
```

3. Create new IAM (user/account) role `<cluster_name>` with policy attached, and with trust relationship below

```
{
    "Version": "2012-10-17",
    "Statement": [
        {
            "Sid": "",
            "Effect": "Allow",
            "Principal": {
                "AWS": "arn:aws:iam::<awsAccountId>:root"
            },
            "Action": "sts:AssumeRole"
        }
    ]
}
```

4. Edit aws-auth configmap in the new workload cluster (while using valid kubeconfig from creating this cluster)

```
kubectl edit -n kube-system configmap/aws-auth
```

5. Under mapRoles, add a new group for the new role

```
    - groups:
      - system:masters
      rolearn: arn:aws:iam::<awsAccountId>:role/<role_name>
      username: <role_name>
```

6. Get the kubeconfig via new role

```
aws eks --region <cluster_region> update-kubeconfig --name <cluster_name> --role-arn <role_arn>
```

7. Install Nvidia drivers

```
kubectl create -f https://raw.githubusercontent.com/NVIDIA/k8s-device-plugin/v0.18.2/deployments/static/nvidia-device-plugin.yml
```

</details>
<details>
<summary>Add a new GKE cluster</summary>

1. Create cluster (must be zonal, with autoscaling disabled)
2. Install Nvidia drivers

```
kubectl apply -f https://raw.githubusercontent.com/GoogleCloudPlatform/container-engine-accelerators/master/nvidia-driver-installer/cos/daemonset-preloaded.yaml
```

</details>

### Run Luna systest locally

Build and push images for your current commit and create Chart.yaml:

    $ make clean luna-images push-luna-images package-luna
    $ tar zxf luna-v*.tar.gz
    $ cd luna-v*/eks

Deploy Luna on the cluster(make sure your kube context is pointing to the right cluster) :

AWS:

	$ ./deploy.sh <cluster-name> <region> \
        --set imageRepo=ghcr.io/elotl-luna/luna-dev \
        --set webhookRepo=ghcr.io/elotl-luna/luna-admission-webhook-dev \
        --set labels=elotl-systest-instance=$(whoami) \
        --set nodeTags.testTag=$(whoami) \
        --wait \
        --timeout 5m

GKE:

    $ ./deploy.sh <project-id> <cluster-name> <zone> <nodepool> \
        --set imageRepo=ghcr.io/elotl-luna/luna-dev \
        --set webhookRepo=ghcr.io/elotl-luna/luna-admission-webhook-dev \
        --set labels=elotl-systest-instance=$(whoami) \
        --set nodeTags.testTag=$(whoami) \
        --wait \
        --timeout 5m

Note:
1. You need to run above every time you have a new Luna version to be tested.
2. This will install helm chart `elotl-luna` in `elotl` namespace


Then run all the tests:

	$ env \
        SYSTEST_INSTANCE_ID=$(whoami) \
        LUNA_CLUSTER_NAMESPACE=elotl \
        LUNA_RELEASE_NAME=elotl-luna \
        LUNA_KUBECONFIG=$HOME/.kube/config \
        go test -p 16 ./pkg/e2etest/luna -v -e2e-luna --timeout 34m

or run a single test

    $ env \
        SYSTEST_INSTANCE_ID=$(whoami) \
        LUNA_CLUSTER_NAMESPACE=elotl \
        LUNA_RELEASE_NAME=elotl-luna \
        LUNA_KUBECONFIG=$HOME/.kube/config \
        go test -p 16 ./pkg/e2etest/luna -v -e2e-luna --timeout 34m -run TestSingleSpotDeployment

Once the test are run, you need to clean them up like this:

	$ env \
        SYSTEST_INSTANCE_ID=$(whoami) \
        LUNA_CLUSTER_NAMESPACE=elotl \
        LUNA_RELEASE_NAME=elotl-luna \
        LUNA_KUBECONFIG=$HOME/.kube/config \
        go test ./pkg/e2etest/luna -v -e2e-luna -e2e-cleanup=only

-e2e-cleanup can also be set to `always` to always clean up the resources
after the systests are run. This way you won’t have to run the command above.

This will remove all the leftover resources: pods, nodes, etc... from the
cluster.

Nodes created for each tests are tagged with `testTag:$(whoami)`. The test script will automatically
delete the helm chart and terminate node instances in the cleanup, using the
following API call:

    $ aws ec2 terminate-instances --instance-ids \
        $(aws ec2 describe-instances --filters Name=tag:testTag,Values=$(whoami) --query "Reservations[*].Instances[*].[InstanceId]" --output text)

The following commands could be useful for local debugging:

1. Show all nodes and some useful labels: `kubectl get nodes -L node.kubernetes.io/instance-type -L node.elotl.co/managed-by`
2. Get the log of luna-manager: `kubectl logs -f deployment/elotl-luna-manager -n elotl`
3. Show everything in elotl namespace: `kubectl get all -n elotl`
