// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"encoding/hex"
	"fmt"
	"hash/fnv"
	"strings"

	"github.com/davecgh/go-spew/spew"
	"k8s.io/klog/v2"
)

var computeHashPrinter = spew.ConfigState{
	Indent:         " ",
	SortKeys:       true,
	DisableMethods: true,
	SpewKeys:       true,
}

// ComputeHash hashes the printed form of object. If rewrite is not nil, it is
// applied to the printed form first, for example to drop fields that newer
// API versions added so that existing hashes don't change.
func ComputeHash(object interface{}, rewrite *strings.Replacer) string {
	hasher := fnv.New128a()
	hashString := computeHashPrinter.Sprintf("%#v", object)
	if rewrite != nil {
		hashString = rewrite.Replace(hashString)
	}
	klog.V(4).Infof("ComputeHash string to hash: %s", hashString)
	_, err := fmt.Fprintf(hasher, "%s", hashString)
	// This should never happen in practice
	if err != nil {
		panic(err)
	}
	output := []byte{}
	return hex.EncodeToString(hasher.Sum(output))
}

func ComputeHashFromString(s string) string {
	hasher := fnv.New128a()
	_, err := computeHashPrinter.Fprintf(hasher, "%s", s)
	// This should never happen in practice
	if err != nil {
		panic(err)
	}
	output := []byte{}
	return hex.EncodeToString(hasher.Sum(output))
}

func ComputeShortHashFromString(s string) string {
	// Original result is 32 bytes long, we return an 8 bytes string.
	return ComputeHashFromString(s)[24:]
}
