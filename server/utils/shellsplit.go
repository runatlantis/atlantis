// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package utils

import (
	"errors"
	"strings"
)

// ShellSplit splits s into words using POSIX-like shell quoting rules, without
// performing any expansion (no variables, globbing or command substitution).
//
// It replaces github.com/google/shlex and keeps its behavior:
//   - words are separated by unquoted space, tab, CR or LF
//   - 'single quotes' preserve everything literally
//   - "double quotes" preserve everything except backslash, which makes the
//     next rune literal (the backslash itself is always dropped)
//   - a backslash outside quotes makes the next rune literal
//   - a # at the start of a word begins a comment that runs to end of line;
//     a # in the middle of a word is a literal character
//   - an empty quoted string yields an empty word
//
// On error the words parsed so far are returned along with the error.
func ShellSplit(s string) ([]string, error) {
	const (
		start = iota
		inWord
		escaping
		escapingQuoted
		inDouble
		inSingle
		inComment
	)

	words := make([]string, 0)
	var cur strings.Builder
	state := start

	for _, r := range s {
		switch state {
		case start:
			switch r {
			case ' ', '\t', '\r', '\n':
			case '"':
				state = inDouble
			case '\'':
				state = inSingle
			case '\\':
				state = escaping
			case '#':
				state = inComment
			default:
				cur.WriteRune(r)
				state = inWord
			}
		case inWord:
			switch r {
			case ' ', '\t', '\r', '\n':
				words = append(words, cur.String())
				cur.Reset()
				state = start
			case '"':
				state = inDouble
			case '\'':
				state = inSingle
			case '\\':
				state = escaping
			default:
				cur.WriteRune(r)
			}
		case escaping:
			cur.WriteRune(r)
			state = inWord
		case escapingQuoted:
			cur.WriteRune(r)
			state = inDouble
		case inDouble:
			switch r {
			case '"':
				state = inWord
			case '\\':
				state = escapingQuoted
			default:
				cur.WriteRune(r)
			}
		case inSingle:
			if r == '\'' {
				state = inWord
			} else {
				cur.WriteRune(r)
			}
		case inComment:
			if r == '\n' {
				state = start
			}
		}
	}

	switch state {
	case inWord:
		words = append(words, cur.String())
	case escaping, escapingQuoted:
		return words, errors.New("EOF found after escape character")
	case inDouble, inSingle:
		return words, errors.New("EOF found when expecting closing quote")
	}
	return words, nil
}
