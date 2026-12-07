# Luna Systests

## Setup

For EKS install the nvidia daemonset on your cluster before running the systests:

kubectl create -f https://raw.githubusercontent.com/NVIDIA/k8s-device-plugin/v0.18.2/deployments/static/nvidia-device-plugin.yml

Otherwise the GPU tests will fail.

## How to run EKS

Create a script with the following:

    #!/bin/sh

    systestInstanceId=<unique ID>
    clusterName=<cluster name>
    clusterRegion=<cluster region>

    export \
        DOCKER_SERVER=ghcr.io \
        DOCKER_USERNAME=<your-github-username> \
        DOCKER_PASSWORD=<github-token-with-read:packages> \
        CHART_PATH=$PWD/manifests/luna/ \
        CLUSTER_NAME=$clusterName \
        AWS_REGION=$clusterRegion \
        LUNA_RELEASE_NAME=elotl-luna \
        LUNA_CLUSTER_NAMESPACE=elotl \
        LUNA_KUBECONFIG=$HOME/.kube/config \
        SYSTEST_INSTANCE_ID=$systestInstanceId

    ./systest/luna/run.sh eks $CLUSTER_NAME $AWS_REGION $@

You can pass extra parameters to `go test` by appending them to the run.sh script.
