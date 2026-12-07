#!/usr/bin/env bash
# Copyright The Luna Authors
# SPDX-License-Identifier: Apache-2.0


# requirements:
# curl, jq, cloudinfo
# (Pawel): TODO: clean this up
# get all regions

# TODO: parameterize url
regions=$(curl http://localhost:8000/api/v1/providers/google/services/compute/regions | jq '.[].id')
base_url="http://localhost:8000/api/v1/providers/google/services/compute/regions/"
suffix="/products"
SCRIPT_DIR="$( cd "$( dirname "$0" )" && pwd )"
OUTPUT_DIR=$SCRIPT_DIR/../pkg/cloudprovider/gcp/data

# get region pricing
for region in $regions
do
  r=$(echo $region | sed 's/\"//g')
  final_url=$(echo $base_url$r$suffix)
  file_path=$(echo "$OUTPUT_DIR/$r.json")
  echo $final_url
  curl --request GET -sL \
       --url $final_url > $file_path
done

