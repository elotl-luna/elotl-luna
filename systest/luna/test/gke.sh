#!/bin/sh
# Copyright The Luna Authors
# SPDX-License-Identifier: Apache-2.0

exec \
    go test -p 20 ./pkg/e2etest/luna -v -e2e-luna -e2e-luna-gke -timeout 90m $@
