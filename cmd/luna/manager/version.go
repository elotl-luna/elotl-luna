// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package main

import "fmt"

var Version = fmt.Sprintf(
	" %s\nbuilt time: %s\ncommit hash: %s",
	BuildVersion, BuildTime, BuildCommit,
)
