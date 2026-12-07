#!/bin/sh
# Copyright The Luna Authors
# SPDX-License-Identifier: Apache-2.0


exec \
    go test -p 8 ./pkg/e2etest/luna -v -e2e-luna -e2e-luna-aks -timeout 90m $@
