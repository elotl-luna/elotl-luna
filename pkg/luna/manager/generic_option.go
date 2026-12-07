// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"slices"
	"strings"

	"github.com/elotl-luna/elotl-luna/pkg/luna"
)

// A generic option has 3 possible values:
//
// 1. global (applies to both binPacking and binSelect)
// 2. binSelect
// 3. binPacking
type GenericOption[T comparable] struct {
	global     T
	binSelect  T
	binPacking T
}

func NewGenericOption[T comparable](
	global T,
	binSelect T,
	binPacking T,
) GenericOption[T] {
	return GenericOption[T]{
		global:     global,
		binSelect:  binSelect,
		binPacking: binPacking,
	}
}

func (o *GenericOption[T]) Get(mode luna.PackingMode) T {
	var zero T

	switch mode {
	case luna.BinPackingMode:
		if o.binPacking != zero {
			return o.binPacking
		}
	case luna.BinSelectionMode:
		if o.binSelect != zero {
			return o.binSelect
		}
	}
	return o.global
}

type NodeTypeFamilies string

func NewNodeTypeFamilies(elems []string) NodeTypeFamilies {
	var e = slices.Clone(elems)
	slices.Sort(e)
	return NodeTypeFamilies(strings.Join(e, ","))
}

func (n NodeTypeFamilies) AsSlice() []string {
	if n == "" {
		return nil
	} else {
		return strings.Split(string(n), ",")
	}
}
