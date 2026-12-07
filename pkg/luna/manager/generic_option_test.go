// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elotl-luna/elotl-luna/pkg/luna"
)

func TestGenericOptionUint(t *testing.T) {
	var o = NewGenericOption[uint](1, 2, 3)
	require.Equal(t, uint(2), o.Get(luna.BinSelectionMode))
	require.Equal(t, uint(3), o.Get(luna.BinPackingMode))

	o = NewGenericOption[uint](1, 0, 0)
	require.Equal(t, uint(1), o.Get(luna.BinSelectionMode))
	require.Equal(t, uint(1), o.Get(luna.BinPackingMode))

	o = NewGenericOption[uint](0, 0, 0)
	require.Equal(t, uint(0), o.Get(luna.BinSelectionMode))
	require.Equal(t, uint(0), o.Get(luna.BinPackingMode))
}

func TestGenericOptionUintPtr(t *testing.T) {
	var (
		zero  uint = 0
		one   uint = 1
		two   uint = 2
		three uint = 3
		o          = NewGenericOption[*uint](nil, nil, nil)
	)
	require.Equal(t, (*uint)(nil), o.Get(luna.BinSelectionMode))
	require.Equal(t, (*uint)(nil), o.Get(luna.BinPackingMode))

	o = NewGenericOption[*uint](&one, &two, &three)
	require.Equal(t, &two, o.Get(luna.BinSelectionMode))
	require.Equal(t, &three, o.Get(luna.BinPackingMode))

	o = NewGenericOption[*uint](nil, &two, &three)
	require.Equal(t, &two, o.Get(luna.BinSelectionMode))
	require.Equal(t, &three, o.Get(luna.BinPackingMode))

	o = NewGenericOption[*uint](&one, nil, nil)
	require.Equal(t, &one, o.Get(luna.BinSelectionMode))
	require.Equal(t, &one, o.Get(luna.BinPackingMode))

	o = NewGenericOption[*uint](&one, &zero, &zero)
	require.Equal(t, &zero, o.Get(luna.BinSelectionMode))
	require.Equal(t, &zero, o.Get(luna.BinPackingMode))
}

func TestGenericOptionRegexp(t *testing.T) {
	var (
		a  = regexp.MustCompile("^a$")
		ab = regexp.MustCompile("^(a|b)$")
		o  = NewGenericOption[*regexp.Regexp](
			a,
			ab,
			nil,
		)
	)
	require.Equal(t, ab, o.Get(luna.BinSelectionMode))
	require.Equal(t, a, o.Get(luna.BinPackingMode))
	require.True(t, o.Get(luna.BinSelectionMode).MatchString("b"))
	require.True(t, o.Get(luna.BinSelectionMode).MatchString("a"))
	require.True(t, o.Get(luna.BinPackingMode).MatchString("a"))
	require.False(t, o.Get(luna.BinPackingMode).MatchString("b"))
}

func TestNodeTypeFamilies(t *testing.T) {
	require.Equal(t, []string(nil), NewNodeTypeFamilies(nil).AsSlice())
	require.Equal(t, []string{"a"}, NewNodeTypeFamilies([]string{"a"}).AsSlice())
	require.Equal(t, []string{"a", "b"}, NewNodeTypeFamilies([]string{"a", "b"}).AsSlice())
}
