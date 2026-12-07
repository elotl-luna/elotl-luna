#!/bin/sh
# Copyright The Luna Authors
# SPDX-License-Identifier: Apache-2.0


set -ex

(
    kubectl delete namespace cert-manager --ignore-not-found=true # for test to exercise cert-manager install and use
    cd deploy/gke
    ./deploy.sh \
        --project $PROJECT_NAME \
        --name $CLUSTER_NAME \
        --region $CLUSTER_REGION \
        --namespace $LUNA_CLUSTER_NAMESPACE \
        --node-pool $LUNA_NODEPOOL \
        --helm-release-name $LUNA_RELEASE_NAME \
        --enable-workload-identity \
        --additional-helm-values "--debug \
        --set imageRepo=$LUNA_MANAGER_REPO \
        --set webhookRepo=$LUNA_WEBHOOK_REPO \
        --set imagePullSecretName=dockerhub \
        --set reuseBinSelectNodes=true \
        --set nodeTags.testTag=setup-$LUNA_CLUSTER_NAMESPACE \
        --set labels=elotl-systest-instance=setup-$LUNA_CLUSTER_NAMESPACE \
        --set fullnameOverride=$LUNA_RELEASE_NAME \
        --set telemetry=false \
        --set webhook.replicas=1 \
        $LUNA_EXTRA_HELM_VALUES \
        --wait \
        --timeout=5m"
)
