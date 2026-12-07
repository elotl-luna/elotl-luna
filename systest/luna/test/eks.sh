#!/bin/sh
# Copyright The Luna Authors
# SPDX-License-Identifier: Apache-2.0

exec \
    env \
        AWS_REGION="$CLUSTER_REGION" \
    go test -p 8 ./pkg/e2etest/luna -v -e2e-luna -e2e-luna-eks -timeout 90m $@
