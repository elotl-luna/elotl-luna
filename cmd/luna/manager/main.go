// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"

	klog "k8s.io/klog/v2"
)

var (
	BuildVersion = "N/A"
	BuildTime    = "N/A"
	BuildCommit  = "N/A"
)

func main() {
	if err := Root.Execute(); err != nil {
		klog.Error(err)
		os.Exit(1)
	}
}
