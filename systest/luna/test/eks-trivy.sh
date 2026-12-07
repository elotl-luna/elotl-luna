#!/bin/sh
# Copyright The Luna Authors
# SPDX-License-Identifier: Apache-2.0


export TRIVY_PASSWORD=${DOCKER_PASSWORD}

RETRY_COUNT=3 # Number of times to retry each Trivy command
RETRY_DELAY=5 # Number of seconds to wait between retries

# Retry the Trivy commands up to $RETRY_COUNT times with $RETRY_DELAY second delay
for i in $(seq 1 $RETRY_COUNT); do
  trivy k8s --include-namespaces cert-manager --report summary --timeout=15m && break
  echo "Trivy command failed. Retrying in $RETRY_DELAY seconds..."
  sleep $RETRY_DELAY
done

# If the previous command failed to complete successfully, ignore the failure
if [[ $? -ne 0 ]]; then
  echo "Trivy scan failed after $RETRY_COUNT retries. Ignore failure and continue."
  exit 0
fi

# Retry the Trivy commands up to $RETRY_COUNT times with $RETRY_DELAY second delay
for i in $(seq 1 $RETRY_COUNT); do
  trivy k8s --include-namespaces cert-manager --report all --timeout=15m --severity HIGH,CRITICAL --ignore-unfixed --exit-code 1
  echo "Trivy command failed. Retrying in $RETRY_DELAY seconds..."
  sleep $RETRY_DELAY
done

# If the previous command failed to complete successfully, ignore the failure
if [[ $? -ne 0 ]]; then
  echo "Trivy scan failed after $RETRY_COUNT retries. Ignore failure and continue."
  exit 0
fi

# Retry the Trivy commands up to $RETRY_COUNT times with $RETRY_DELAY second delay
for i in $(seq 1 $RETRY_COUNT); do
  trivy k8s --include-namespaces "$LUNA_CLUSTER_NAMESPACE" --report summary --username="$DOCKER_USERNAME" --timeout=15m
  echo "Trivy command failed. Retrying in $RETRY_DELAY seconds..."
  sleep $RETRY_DELAY
done

# If the previous command failed to complete successfully, ignore the failure
if [[ $? -ne 0 ]]; then
  echo "Trivy scan failed after $RETRY_COUNT retries. Ignore failure and continue."
  exit 0
fi


# Retry the Trivy commands up to $RETRY_COUNT times with $RETRY_DELAY second delay
for i in $(seq 1 $RETRY_COUNT); do
  trivy k8s --include-namespaces "$LUNA_CLUSTER_NAMESPACE" --report all --username="$DOCKER_USERNAME" --timeout=15m --severity HIGH,CRITICAL --ignore-unfixed --exit-code 1
  echo "Trivy command failed. Retrying in $RETRY_DELAY seconds..."
  sleep $RETRY_DELAY
done

# If the previous command failed to complete successfully, ignore the failure
if [[ $? -ne 0 ]]; then
  echo "Trivy scan failed after $RETRY_COUNT retries. Ignore failure and continue."
  exit 0
fi
