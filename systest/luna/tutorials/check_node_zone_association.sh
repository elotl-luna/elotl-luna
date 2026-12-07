#!/bin/bash
# Copyright The Luna Authors
# SPDX-License-Identifier: Apache-2.0


# Define the function with a parameter
check_node_zone_association() {
  local app_label=$1
  local luna_label_key=$2
  local luna_label_value=$3

  # Get the nodes running the pods
  echo "Nodes running the $app_label pods:"
  pods_output=$(kubectl get pods -l $luna_label_key=$luna_label_value -l app="$app_label" -o jsonpath='{range .items[*]}{.metadata.name}{"\t"}{.spec.nodeName}{"\n"}{end}')
  echo "$pods_output"

  # Check the zones associated with those nodes to see the spread
  echo "Zones associated with those nodes:"
  node_zones_output=$(kubectl get nodes -o jsonpath='{range .items[*]}{.metadata.name}{"\t"}{.metadata.labels.topology\.kubernetes\.io/zone}{"\n"}{end}')
  echo "$node_zones_output"

  # Verify that each node running a pod has a zone associated with it
  missing_zones=false
  for node in $(echo "$pods_output" | awk '{print $2}'); do
    if ! echo "$node_zones_output" | grep -q "^$node\s"; then
      echo "Error: Node $node running a $app_label pod does not have a zone associated with it"
      missing_zones=true
    fi
  done

  if [ "$missing_zones" = true ]; then
    exit 1
  else
    echo "All nodes running $app_label pods have zones associated with them"
    exit 0
  fi
}

check_node_zone_association "$1" "$2" "$3"
