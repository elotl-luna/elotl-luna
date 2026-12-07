#!/bin/sh
# Copyright The Luna Authors
# SPDX-License-Identifier: Apache-2.0

#
# Run this script from the repository's root directory:
#
# 	$ ./systest/luna/run.sh <cloud> <cluster name> <cluster region>
#

readonly CLOUD=$1; shift
readonly CLUSTER_NAME=$1; shift
readonly CLUSTER_REGION=$1; shift

: ${LUNA_MANAGER_REPO:=ghcr.io/elotl-luna/luna-dev}
: ${LUNA_WEBHOOK_REPO:=ghcr.io/elotl-luna/luna-admission-webhook-dev}
: ${TELEMETRY:=false}

export CLUSTER_NAME CLUSTER_REGION LUNA_MANAGER_REPO LUNA_WEBHOOK_REPO TELEMETRY

die() {
    printf '%s\n' "$@" > /dev/stderr
    exit 1
}

if [ "$(git rev-parse --show-toplevel)" != "$(realpath .)" ]
then
    die "Execute this script from this directory: $(git rev-parse --show-toplevel)"
fi

case "$CLOUD" in
    eks)
        echo '### EKS SYSTESTS ###\n'
        ;;
    eks-trivy)
        echo '### EKS Trivy vulnerability scan ###\n'
        ;;
    gke)
        echo '### GKE SYSTESTS ###\n'
        ;;
    aks)
        echo '### AKS SYSTESTS ###\n'
        ;;
    oke)
        echo '### SKIPPING OKE SYSTESTS ###\n'
        exit 0
        ;;
    *)
        die "Invalid cloud parameter: $CLOUD"
        ;;
esac
[ -z "$CLUSTER_NAME" ] && die "CLUSTER_NAME required"
[ -z "$CLUSTER_REGION" ] && die "CLUSTER_REGION required"

echo 'SETUP START\n'

export HELM_INITIAL_VALUES_FILENAME=$(mktemp -t "${CLUSTER_NAME}_systest.XXXXXX.yaml")
export KEEP_HELM_INITIAL_VALUES=true

./systest/luna/setup/$CLOUD.sh || {
    kubectl -n "$LUNA_CLUSTER_NAMESPACE" describe pod
    kubectl -n "$LUNA_CLUSTER_NAMESPACE" logs deploy/elotl-luna-manager
    ./systest/luna/teardown/$CLOUD.sh || true
    die "Unable to deploy Luna on $CLUSTER_NAME"
}
echo '\nSETUP END\nTEST START\n'

# We store the exit code after the test to run the teardown script before exiting
exitcode=0
./systest/luna/test/$CLOUD.sh $@ || exitcode=$?

echo '\nTEST END\nTEARDOWN START\n'

./systest/luna/teardown/$CLOUD.sh

echo '\nTEARDOWN END\n'

exit $exitcode
