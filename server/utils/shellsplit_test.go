// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package utils_test

import (
	"testing"

	"github.com/runatlantis/atlantis/server/utils"
	. "github.com/runatlantis/atlantis/testing"
)

func TestShellSplit(t *testing.T) {
	cases := []struct {
		in     string
		exp    []string
		expErr string
	}{
		{"", []string{}, ""},
		{"   \t\n", []string{}, ""},
		{"atlantis plan", []string{"atlantis", "plan"}, ""},
		{"  a   b\tc\r\nd ", []string{"a", "b", "c", "d"}, ""},
		{`echo 'a  b' "c  d"`, []string{"echo", "a  b", "c  d"}, ""},
		{`a\ b c`, []string{"a b", "c"}, ""},
		{`"a\"b" 'c\d'`, []string{`a"b`, `c\d`}, ""},
		{`"a\nb"`, []string{"anb"}, ""},
		{`x"a"'b'y`, []string{"xaby"}, ""},
		{`"" ''`, []string{"", ""}, ""},
		{"a#b c", []string{"a#b", "c"}, ""},
		{"a # comment\nb", []string{"a", "b"}, ""},
		{"# only comment", []string{}, ""},
		{"-var=a=b --flag $HOME `x`", []string{"-var=a=b", "--flag", "$HOME", "`x`"}, ""},
		{"héllo wörld", []string{"héllo", "wörld"}, ""},
		{"echo 'a b", []string{"echo"}, "EOF found when expecting closing quote"},
		{`echo "a b`, []string{"echo"}, "EOF found when expecting closing quote"},
		{`echo a\`, []string{"echo"}, "EOF found after escape character"},
		{`echo "a\`, []string{"echo"}, "EOF found after escape character"},
	}
	for _, c := range cases {
		t.Run(c.in, func(t *testing.T) {
			got, err := utils.ShellSplit(c.in)
			if c.expErr != "" {
				ErrEquals(t, c.expErr, err)
			} else {
				Ok(t, err)
			}
			Equals(t, c.exp, got)
		})
	}
}
