#!/bin/sh
# Copyright The Luna Authors
# SPDX-License-Identifier: Apache-2.0

#
# Run the GKE tutorial with runme. Called by systest/luna/run_tutorials.sh
# from the repository's root directory.
#
# Each step applies the tutorial's input, runs its asserts, and always runs
# its cleanup. If a step fails, diagnostics are printed and the remaining
# steps are skipped.
#

set -e

readonly TUTORIAL=public-docs/luna/Tutorials/gke-poc-testing.md
readonly ASSERTS=public-docs/luna/Tutorials/.gke-poc-testing.md

runme_tag() {
    runme run --filename "$1" -t "$2" --allow-unnamed --all --skip-prompts
}

# Print what is needed to debug a failed step, before cleanup deletes it.
diagnostics() {
    deployment=$1
    echo "### Diagnostics for $deployment ###"
    set +e
    kubectl describe deployment "$deployment"
    kubectl get pods -o wide -l "app=$deployment"
    kubectl describe pods -l "app=$deployment" | grep -A20 '^Events:' | head -60
    kubectl get nodes -L topology.kubernetes.io/zone,node.kubernetes.io/instance-type
    kubectl get events --sort-by=.lastTimestamp | tail -40
    kubectl logs -n "$LUNA_CLUSTER_NAMESPACE" "deployment/$LUNA_RELEASE_NAME-manager" \
        -c luna-manager --since=15m --tail=500
    set -e
}

# run_step <number> <description> <deployment>
run_step() {
    echo "Running **$2**"
    status=0
    (
        set -x
        runme_tag "$TUTORIAL" "input_$1" &&
        runme_tag "$ASSERTS" "asserts_$1"
    ) || status=$?
    [ "$status" -ne 0 ] && diagnostics "$3"
    echo "Running cleanup_$1"
    runme_tag "$ASSERTS" "cleanup_$1" || true
    [ "$status" -ne 0 ] && exit "$status"
    sleep 5
}

run_step 1 "Small busybox zone spread deployment" busybox-small-zone-spread
run_step 2 "Small busybox zone affinity deployment" busybox-small-zone-affinity
run_step 3 "Large busybox zone spread deployment" busybox-spread
run_step 4 "Large busybox zone affinity deployment" busybox-affinity
