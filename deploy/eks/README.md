# Deploy Luna to an existing EKS cluster

## Prerequisites

0. [aws cli][0]
1. [kubectl][1] with correct context selected: pointing to the cluster you want
   to deploy Luna on. If the name of the cluster passed to the deploy script
   doesn’t match the name of the EKS cluster in the kubectl context, the deploy
   script will exit with an error.
2. [helm](https://helm.sh/docs/intro/install/): the package manager for
   Kubernetes
3. [eksctl](https://github.com/weaveworks/eksctl#installation) >= 0.104.0: to
   manage the EKS OpenID connect provider.
4. An existing EKS cluster. If you don't have one, you can create a new one
   with [eksctl](https://eksctl.io/):
   `eksctl --region=... create cluster --name=...`

[0]: https://docs.aws.amazon.com/cli/latest/userguide/getting-started-install.html
[1]: https://kubernetes.io/docs/tasks/tools/#kubectl

## Considerations

### Spot
Luna running on EKS supports allocating Spot instances for bin selection.

If you would like Luna to consider a Spot instance for your workload, but use an on-demand instance if spot is not available, please include the following annotation in your configuration:

    annotations:
       node.elotl.co/instance-offerings: "spot, on-demand"

Luna will allocate a Spot instance if available for the lowest-priced right-sized instance type; otherwise, it will allocate an on-demand instance.

If you would like Luna to only consider a Spot instance for your workload, and leave the workload pending if no spot instance is available, please include the following annotation:

    annotations:
       node.elotl.co/instance-offerings: "spot"

If a Luna-allocated Spot instance node is terminated, the associated workload will become pending and Luna will again select a node for it.

The user can set up an AWS SQS queue to receive Spot interruption messages, delivered two minutes before termination, and can provide that queue name to Luna via the AWS option spotSqsQueueName.  When Luna receives a Spot termination message, it marks the node with "node.elotl.co/spot-event: termination".  Nodes with this annotation are targeted in Luna's scale down selection.

## Step 1(optional): Install Nvidia gpu driver for gpu workload

    kubectl create -f https://raw.githubusercontent.com/NVIDIA/k8s-device-plugin/v0.18.2/deployments/static/nvidia-device-plugin.yml

## Step 2: Deploy Luna
Luna needs cert-manager running in the cluster. Deploy script tries to detect cert-manager in the cluster and installs cert-manager to cert-manager namespace otherwise

    ./deploy.sh --name <cluster-name> --region <compute-region> [--helm-release-name <release-name>] [--namespace <namespace>] [--additional-helm-values "<additional-helm-values>"]

Note: This command generates a eks-cluster-name_values.yaml file and (in post 0.6.0 Luna) a eks-cluster-name_helm-release-name_values_full.yaml file; please retain these files for use in future upgrades.

## Step 3: Verify Luna

    kubectl get all -n elotl

Sample Output

    NAME                                READY   STATUS    RESTARTS   AGE
    pod/luna-manager-5d8578565d-86jwc   1/1     Running   0          56s
    pod/luna-webhook-58b7b5dcfb-dwpcb   1/1     Running   0          56s
    pod/luna-webhook-58b7b5dcfb-xmlds   1/1     Running   0          56s

    NAME                   TYPE        CLUSTER-IP       EXTERNAL-IP   PORT(S)    AGE
    service/luna-webhook   ClusterIP   x.x.x.x          <none>        8443/TCP   57s

    NAME                           READY   UP-TO-DATE   AVAILABLE   AGE
    deployment.apps/luna-manager   1/1     1            1           57s
    deployment.apps/luna-webhook   2/2     2            2           57s

    NAME                                      DESIRED   CURRENT   READY   AGE
    replicaset.apps/luna-manager-5d8578565d   1         1         1       57s
    replicaset.apps/luna-webhook-58b7b5dcfb   2         2         2       57s


## Step 4: Testing

Refer to the [tutorial](https://docs.elotl.co/luna/Tutorials/eks-poc-testing/) for some basic tests/examples

## Step 5: Verify test pod launch and dynamic worker node addition/removal (while testing)

    kubectl get pods --selector=elotl-luna=true -o wide -w
    kubectl get nodes -w

## Upgrade

When running the upgrade command described below, set <retained-values-file> to <retained-path>/<cluster-name>_values_full.yaml, if your installation version was post 0.5.4 Luna, and to <retained-path>/<cluster-name>_values.yaml otherwise.

To upgrade an existing luna deployment, run:

    helm upgrade elotl-luna <chart-path> --wait --namespace=<cluster-namespace> --values=<retained-values-file> <additional-helm-values(optional)>

For example, to upgrade my-cluster from luna-v0.4.6 to luna-v0.5.0 and set an additional helm value binPackingNodeCpu=2, run:

    helm upgrade elotl-luna ./elotl-luna-v0.5.0.tgz --wait --namespace=elotl --values=../../luna-v0.4.6/eks/my-cluster_values.yaml --set binPackingNodeCpu=2

And validate the upgrade as follows:

    helm ls -A
    NAME              NAMESPACE        REVISION        UPDATED                                     STATUS          CHART                    APP VERSION
    elotl-luna        elotl            4               2023-05-19 14:15:30.686251 -0700 PDT        deployed        elotl-luna-v0.5.0        v0.5.0

## Cleanup

    ./uninstall.sh <eks-cluster-name> <aws-region>

This will not remove the left over nodes that Luna manager hasn’t scaled down
yet. To get the list of orphan nodes’ instance IDs you can use the following
command by replacing <eks-cluster-name> with the name of your cluster:

    aws ec2 describe-instances \
      --filters Name=tag:elotl.co/nodeless-cluster/name/<eks-cluster-name>,Values=owned \
      --query "Reservations[*].Instances[*].[InstanceId]" \
      --output text

To ensure all the nodes managed by Luna manager are deleted, execute the
following command replacing <eks-cluster-name> with the name of your cluster:

    aws ec2 terminate-instances --instance-ids \
      $(aws ec2 describe-instances \
        --filters Name=tag:elotl.co/nodeless-cluster/name/<eks-cluster-name>,Values=owned \
        --query "Reservations[*].Instances[*].[InstanceId]" \
        --output text)
