#!/bin/bash
# Copyright The Luna Authors
# SPDX-License-Identifier: Apache-2.0


# Check if a prefix is provided
if [ -z "$1" ]; then
  echo "Usage: $0 <prefix>"
  echo "Example: $0 aks"
  echo "Example: $0 eks"
  echo "Example: $0 gcp"
  echo "Example: $0 oke"
  exit 1
fi

PREFIX=$1

# Get all namespaces
namespaces=$(kubectl get namespaces -o jsonpath='{.items[*].metadata.name}')

# Filter namespaces that start with the specified prefix
filtered_namespaces=$(echo "$namespaces" | tr ' ' '\n' | grep "^${PREFIX}-pr-")

# Delete filtered namespaces
if [ -n "$filtered_namespaces" ]; then
  timeout 300s kubectl delete namespaces $filtered_namespaces
  EXIT_STATUS=$?
  if [ $EXIT_STATUS -eq 124 ]; then
    echo "Delete filtered namespaces timed out"
  fi
else
  echo "No namespaces found matching the pattern '^${PREFIX}-pr-'"
fi
