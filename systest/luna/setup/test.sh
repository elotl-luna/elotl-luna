#!/bin/sh
# Copyright The Luna Authors
# SPDX-License-Identifier: Apache-2.0


go test ./pkg/e2etest/luna/... -v -e2e-setup -timeout 5m
