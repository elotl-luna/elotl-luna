// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package main

import "fmt"

var Version = fmt.Sprintf(
	"luna-webhook\nversion: %s\nbuilt at:(%s)\ncommit has: (%s)\n",
	BuildVersion, BuildTime, BuildCommit,
)
