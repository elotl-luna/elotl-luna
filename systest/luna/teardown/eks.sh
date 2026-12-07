#!/bin/sh
# Copyright The Luna Authors
# SPDX-License-Identifier: Apache-2.0


set -ex

export AWS_REGION="$CLUSTER_REGION"
(
	cd deploy/eks
	./uninstall.sh \
		"$CLUSTER_NAME" \
		"$CLUSTER_REGION"
)

go test ./pkg/e2etest/luna -v -e2e-luna -e2e-luna-eks -e2e-cleanup=only -timeout 10m

# Get the directory of the current script
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"

"$SCRIPT_DIR/remove_namespaces.sh" aws
"$SCRIPT_DIR/remove_webhooks.sh"
