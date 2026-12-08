#!/usr/bin/env bash
# Copyright The Luna Authors
# SPDX-License-Identifier: Apache-2.0

#
# Usage: create_resource.sh <cluster-ocid> <use-instance-principal> <config-file-full-path> <pem-file-full-path> <namespace>
#

readonly CLUSTER_OCID=${1}
readonly USE_INSTANCE_PRINCIPAL=${2}
readonly CONFIG_FILE_FULL_NAME=${3}
readonly PEM_FILE_FULL_NAME=${4}
readonly NAMESPACE=${5}
readonly service_account_prefix=${6}
readonly HELM_INITIAL_VALUES_FILENAME=${7}
# The release images are public, so no pull secret is needed. To pull from a
# private registry, such as the GHCR development images, set DOCKER_USERNAME
# and DOCKER_PASSWORD, and DOCKER_SERVER for a registry other than ghcr.io: a
# pull secret named dockerhub is then created and used.
DOCKER_SECRET_NAME=""
if [ -n "${DOCKER_USERNAME}" ] && [ -n "${DOCKER_PASSWORD}" ]; then
  DOCKER_SECRET_NAME="dockerhub"
fi
readonly OCI_SECRET_NAME="oci-config"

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

function create_oci_secret_if_not_exist() {
  kubectl create secret generic -n "$NAMESPACE" "$OCI_SECRET_NAME" \
    --from-file="$CONFIG_FILE_FULL_NAME" \
    --from-file="$PEM_FILE_FULL_NAME" \
    --dry-run=client -o yaml | kubectl apply -f -
}

create_namespace_if_not_exist
[ -z "$DOCKER_SECRET_NAME" ] || create_docker_secret_if_not_exist
if [ "$USE_INSTANCE_PRINCIPAL" == "false" ]; then
    create_oci_secret_if_not_exist
fi

cat <<EOF > "$HELM_INITIAL_VALUES_FILENAME"
clusterID: ${CLUSTER_OCID}
cloudProvider: oci
oci:
  useInstancePrincipal: ${USE_INSTANCE_PRINCIPAL}
  configFile: ${CONFIG_FILE_FULL_NAME}
  pemFile: ${PEM_FILE_FULL_NAME}
imagePullSecretName: ${DOCKER_SECRET_NAME}
EOF
