#!/bin/sh
# Copyright The Luna Authors
# SPDX-License-Identifier: Apache-2.0

#

disabled_regions='
ap-south-2
eu-south-1
eu-south-2
me-central-1
il-central-1
mx-central-1
eu-central-2
af-south-1
me-south-1
ap-east-1
ca-west-1
ap-southeast-3
ap-southeast-4
ap-southeast-5
ap-southeast-7
'

is_opt_in_status() {
    if [ $(aws account get-region-opt-status --region-name $1 --output json | jq '.RegionOptStatus == "'$2'"') = true ]
    then
        echo "$1 is $2"
        return 0
    else
        echo "$1 is not $2"
        return 1
    fi
}

switch_regions_status() {
    local command=$1
    local initial_status=$2
    local final_status=$3

    for region in $disabled_regions
    do
        if is_opt_in_status "$region" "$initial_status"
        then
            echo -n "Setting $region to $final_status..."
            aws account "$command" --region-name "$region" || {
                echo "failed"
                exit 1
            }

            while ! is_opt_in_status "$region" "$final_status"
            do
                sleep 10
            done

            echo "done"
        fi
    done
}

switch_regions_status enable-region DISABLED ENABLED

echo "Regions enabled. Run cloudinfo and press enter to disable the regions again."
read _

switch_regions_status disable-region ENABLED DISABLED
