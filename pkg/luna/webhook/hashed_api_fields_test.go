// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package webhook

import (
	"flag"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

var updateHashedAPIFields = flag.Bool("update-hashed-api-fields", false,
	"rewrite testdata/hashed_api_fields.txt from the current Kubernetes API types")

const hashedAPIFieldsFile = "testdata/hashed_api_fields.txt"

// TestHashedAPIFieldsUnchanged lists every field of every struct type that
// podNodeSelector hashes. When a Kubernetes library upgrade adds a field, this
// fails and shows the new field: add it to newAPIFieldsToRemove (in its
// printed form when unset), then run
//
//	go test ./pkg/luna/webhook -run TestHashedAPIFieldsUnchanged -update-hashed-api-fields
func TestHashedAPIFieldsUnchanged(t *testing.T) {
	got := strings.Join(hashedAPIFields(reflect.TypeOf(podHashFields{})), "\n") + "\n"
	if *updateHashedAPIFields {
		if err := os.WriteFile(hashedAPIFieldsFile, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(hashedAPIFieldsFile)
	if err != nil {
		t.Fatal(err)
	}
	assert.Equal(t, string(want), got,
		"the hashed Kubernetes API types changed; see the comment on TestHashedAPIFieldsUnchanged")
}

func hashedAPIFields(root reflect.Type) []string {
	seen := map[reflect.Type]bool{}
	var fields []string
	var walk func(t reflect.Type)
	walk = func(t reflect.Type) {
		for {
			switch t.Kind() {
			case reflect.Pointer, reflect.Slice, reflect.Array:
				t = t.Elem()
				continue
			case reflect.Map:
				walk(t.Key())
				t = t.Elem()
				continue
			}
			break
		}
		if t.Kind() != reflect.Struct || seen[t] {
			return
		}
		seen[t] = true
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			fields = append(fields, fmt.Sprintf("%s.%s.%s %s", t.PkgPath(), t.Name(), f.Name, f.Type))
			walk(f.Type)
		}
	}
	walk(root)
	sort.Strings(fields)
	return fields
}
