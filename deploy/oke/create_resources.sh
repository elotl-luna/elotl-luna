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
DOCKER_USERNAME=${DOCKER_USERNAME:-"@@DOCKER_PULL_USERNAME@@"}
DOCKER_PASSWORD=${DOCKER_PASSWORD:-"@@DOCKER_PULL_PASSWORD@@"}
# The release packaging (package_luna.sh) fills in these defaults with the
# read-only customer pull credentials. From a source checkout, set
# DOCKER_USERNAME and DOCKER_PASSWORD in the environment, and DOCKER_SERVER for
# a registry other than docker.io.
case "${DOCKER_USERNAME}${DOCKER_PASSWORD}" in
  ""|*@@DOCKER_PULL_*)
    echo "ERROR: DOCKER_USERNAME and DOCKER_PASSWORD must be set" >&2
    exit 1
    ;;
esac
readonly DOCKER_SECRET_NAME="dockerhub"
readonly OCI_SECRET_NAME="oci-config"

function create_namespace_if_not_exist() {
  kubectl create namespace "$NAMESPACE" --dry-run=client -o yaml | kubectl apply -f -
}

function create_docker_secret_if_not_exist() {
  kubectl create secret docker-registry -n "$NAMESPACE" "$DOCKER_SECRET_NAME" \
    --docker-server="${DOCKER_SERVER:-docker.io}" \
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
create_docker_secret_if_not_exist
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
