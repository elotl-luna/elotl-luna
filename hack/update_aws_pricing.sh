#!/bin/sh
# Copyright The Luna Authors
# SPDX-License-Identifier: Apache-2.0

#
# requirements:
# curl, jq, cloudinfo running

set -ex

base_url="http://localhost:8000/api/v1/providers/amazon/services/compute/regions"
output_dir="$(git rev-parse --show-toplevel)/pkg/cloudprovider/aws/data"

regions=$(curl "$base_url" | jq -r '.[].id')

for region in $regions
do
  curl -s --url "$base_url/$region/products" > "$output_dir/$region.json"
done
