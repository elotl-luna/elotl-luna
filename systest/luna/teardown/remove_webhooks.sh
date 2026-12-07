#!/bin/bash
# Copyright The Luna Authors
# SPDX-License-Identifier: Apache-2.0


# Get all mutating webhook configurations
webhooks=$(kubectl get mutatingwebhookconfigurations -o jsonpath='{.items[*].metadata.name}')

# Filter webhooks that start with '04999-' and end with '-webhook'
filtered_webhooks=$(echo "$webhooks" | tr ' ' '\n' | grep '^04999-.*-webhook$')

# Delete filtered webhooks
if [ -n "$filtered_webhooks" ]; then
  kubectl delete mutatingwebhookconfiguration $filtered_webhooks
else
  echo "No mutating webhook configurations found matching the pattern '^04999-.*-webhook$'"
fi
