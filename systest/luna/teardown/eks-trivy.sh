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

# Get the directory of the current script
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"

"$SCRIPT_DIR/remove_namespaces.sh" aws
"$SCRIPT_DIR/remove_webhooks.sh"