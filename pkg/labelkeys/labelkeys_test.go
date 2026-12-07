// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package labelkeys

import "testing"

// The prefixes are part of Luna's user-facing API: users set these
// annotations on pods and existing nodes carry these labels. Changing them
// breaks existing installations, so this test pins their values.
func TestPrefixes(t *testing.T) {
	for got, want := range map[string]string{
		NodePrefix: "node.elotl.co/",
		PodPrefix:  "pod.elotl.co/",
		TagPrefix:  "elotl.co/",
	} {
		if got != want {
			t.Errorf("prefix = %q, want %q", got, want)
		}
	}
}
