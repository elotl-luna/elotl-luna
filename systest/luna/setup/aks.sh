#!/bin/sh
# Copyright The Luna Authors
# SPDX-License-Identifier: Apache-2.0


set -ex

(
    kubectl delete namespace cert-manager --ignore-not-found=true # for test to exercise cert-manager install and use
    cd deploy/aks
    ./deploy.sh \
        --name $CLUSTER_NAME \
        --location $CLUSTER_REGION \
        --resource-group $RESOURCE_GROUP \
        --subscription $SUBSCRIPTION_ID \
        --tenant $TENANT_ID \
        --id $CLIENT_ID \
        --identity-name "$AZURE_MANAGED_IDENTITY" \
        --namespace $LUNA_CLUSTER_NAMESPACE \
        --helm-release-name $LUNA_RELEASE_NAME \
        --additional-helm-values "--debug \
        --set imageRepo=$LUNA_MANAGER_REPO \
        --set webhookRepo=$LUNA_WEBHOOK_REPO \
        --set imagePullSecretName=dockerhub \
        --set nodeTags.testTag=$SYSTEST_INSTANCE_ID \
        --set labels=elotl-systest-instance=$SYSTEST_INSTANCE_ID \
        --set fullnameOverride=$LUNA_RELEASE_NAME \
        --set telemetry=false \
        --set webhook.replicas=1 \
        --wait \
        --timeout=5m"
)
