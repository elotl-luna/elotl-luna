#!/bin/sh
# Copyright The Luna Authors
# SPDX-License-Identifier: Apache-2.0


set -ex

helm uninstall -n "$LUNA_CLUSTER_NAMESPACE" "$LUNA_RELEASE_NAME"

go test ./pkg/e2etest/luna -v -e2e-luna -e2e-luna-aks -e2e-cleanup=only -timeout 34m

# Get the directory of the current script
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"

"$SCRIPT_DIR/remove_namespaces.sh" aks
"$SCRIPT_DIR/remove_webhooks.sh"
