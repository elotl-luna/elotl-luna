#!/bin/sh
# Copyright The Luna Authors
# SPDX-License-Identifier: Apache-2.0

#
# Run this script from the repository's root directory:
#
# 	$ ./systest/luna/run_tutorials.sh <cloud> <cluster name> <cluster region>
#

readonly CLOUD=$1; shift
readonly CLUSTER_NAME=$1; shift
readonly CLUSTER_REGION=$1; shift

: ${LUNA_MANAGER_REPO:=ghcr.io/elotl-luna/luna-dev}
: ${LUNA_WEBHOOK_REPO:=ghcr.io/elotl-luna/luna-admission-webhook-dev}
: ${TELEMETRY:=false}
: ${LUNA_LABEL_KEY:="elotl-systest-instance"}
: ${LUNA_LABEL_VALUE:="setup-$LUNA_CLUSTER_NAMESPACE"}

export CLUSTER_NAME CLUSTER_REGION LUNA_MANAGER_REPO LUNA_WEBHOOK_REPO TELEMETRY LUNA_LABEL_KEY LUNA_LABEL_VALUE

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
    gke)
        echo '### GKE SYSTESTS ###\n'
        ;;
    aks)
        echo '### AKS SYSTESTS ###\n'
        ;;
    oke)
        echo '### OKE SYSTESTS ###\n'
        ;;
    *)
        die "Invalid cloud parameter: $CLOUD"
        ;;
esac

# The GKE tutorial bin-packs pods with zone spread and zone affinity on a
# regional cluster, which requires these options (off by default).
if [ "$CLOUD" = gke ]
then
    : ${LUNA_EXTRA_HELM_VALUES:="--set gcp.binPackingZoneSpread=true --set gcp.binPackingZoneAffinity=true"}
    export LUNA_EXTRA_HELM_VALUES
fi

[ -z "$CLUSTER_NAME" ] && die "CLUSTER_NAME required"
[ -z "$CLUSTER_REGION" ] && die "CLUSTER_REGION required"

RUNME_DIR=$(mktemp -d)
./systest/luna/install_runme.sh "$RUNME_DIR" || die "Unable to install runme"
PATH="$RUNME_DIR:$PATH"
export PATH

echo 'SETUP START\n'

./systest/luna/setup/$CLOUD.sh || {
    ./systest/luna/teardown/$CLOUD.sh || true
    die "Unable to deploy Luna on $CLUSTER_NAME"
}
echo '\nSETUP END\nTEST START\n'

# We store the exit code after the test to run the teardown script before exiting
exitcode=0
case "$CLOUD" in
    gke)
        echo '### GKE Tutorials ###\n'
        ./systest/luna/tutorials/gke.sh $@ || exitcode=$?
        ;;
    *)
        echo "Running tutorials on: $CLOUD not implemented."
        ;;
esac

echo '\nTEST END\nTEARDOWN START\n'

./systest/luna/teardown/$CLOUD.sh

echo '\nTEARDOWN END\n'

exit $exitcode
