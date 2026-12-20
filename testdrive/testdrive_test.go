// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package testdrive

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestColorize(t *testing.T) {
	tests := []struct {
		name string
		text string
		want string
	}{
		{"plain", "no color", "no color"},
		{"unknown tag", "[press Ctrl-c to exit]", "[press Ctrl-c to exit]"},
		{"prompt", "[bold]github.com username: ", "\x1b[1mgithub.com username: \x1b[0m"},
		{"foreground and reset", "[green]done[reset]", "\x1b[32mdone\x1b[0m\x1b[0m"},
		{"background and foreground", "[_green_][light_green]running [reset]", "\x1b[42m\x1b[92mrunning \x1b[0m\x1b[0m"},
		{"multiple attributes", "[green]url [bold][underline]%s\n[reset]", "\x1b[32murl \x1b[1m\x1b[4m%s\n\x1b[0m\x1b[0m"},
		{"red and yellow", "[red]error[reset] [yellow]warning[reset]", "\x1b[31merror\x1b[0m \x1b[33mwarning\x1b[0m\x1b[0m"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, colorize(tt.text))
		})
	}
}
