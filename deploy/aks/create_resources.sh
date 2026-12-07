#!/usr/bin/env bash
# Copyright The Luna Authors
# SPDX-License-Identifier: Apache-2.0

#
# Usage: create_resource.sh resource_group_name cluster_name namespace cluster_location subscription_id tenant_id client_id identity_name service_account_prefix helm_initial_values_filename
#
# AZURE_CLIENT_SECRET is read from the environment (not passed as an argument
# so it does not appear in the process list).
#

readonly RES_GROUP_NAME=${1}
readonly CLUSTER_NAME=${2}
readonly NAMESPACE=${3}
readonly CLUSTER_LOCATION=${4}
readonly SUBSCRIPTION_ID=${5}
readonly TENANT_ID=${6}
readonly CLIENT_ID=${7}
readonly IDENTITY_NAME=${8}
readonly service_account_prefix=${9}
readonly helm_initial_values_filename=${10}

# The release images are public, so no pull secret is needed. To pull from a
# private registry, such as the GHCR development images, set DOCKER_USERNAME
# and DOCKER_PASSWORD, and DOCKER_SERVER for a registry other than ghcr.io: a
# pull secret named dockerhub is then created and used.
DOCKER_SECRET_NAME=""
if [ -n "${DOCKER_USERNAME}" ] && [ -n "${DOCKER_PASSWORD}" ]; then
  DOCKER_SECRET_NAME="dockerhub"
fi

: \
  ${LUNA_MANAGER_REPO:="ghcr.io/elotl-luna/luna"} \
  ${LUNA_WEBHOOK_REPO:="ghcr.io/elotl-luna/luna-admission-webhook"}

function create_namespace_if_not_exist() {
  kubectl create namespace "$NAMESPACE" --dry-run=client -o yaml | kubectl apply -f -
}

function create_docker_secret_if_not_exist() {
  kubectl create secret docker-registry -n "$NAMESPACE" "$DOCKER_SECRET_NAME" \
    --docker-server="${DOCKER_SERVER:-ghcr.io}" \
    --docker-username="$DOCKER_USERNAME" \
    --docker-password="$DOCKER_PASSWORD" \
    --dry-run=client -o yaml | kubectl apply -f -
}

create_namespace_if_not_exist
[ -z "$DOCKER_SECRET_NAME" ] || create_docker_secret_if_not_exist

# Double any single quotes in the Azure client secret so it survives
# being embedded inside the single-quoted YAML value below.
client_secret_yaml=${AZURE_CLIENT_SECRET//\'/\'\'}

cat <<EOF > "$helm_initial_values_filename"
cloudProvider: azure
clusterID: ${CLUSTER_NAME}
azure:
  clusterLocation: ${CLUSTER_LOCATION}
  resourceGroupName: ${RES_GROUP_NAME}
  subscriptionId: ${SUBSCRIPTION_ID}
  tenantId: ${TENANT_ID}
  clientId: ${CLIENT_ID}
  managedIdentity: ${IDENTITY_NAME}
  clientSecret: '${client_secret_yaml}'
imagePullSecretName: ${DOCKER_SECRET_NAME}
imageRepo: ${LUNA_MANAGER_REPO}
webhookRepo: ${LUNA_WEBHOOK_REPO}
serviceAccount:
  prefix: ${service_account_prefix}
EOF
