// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package events

import (
	"testing"

	"github.com/runatlantis/atlantis/server/events/command"
)

func TestResolvedProjectName(t *testing.T) {
	cases := []struct {
		name    string
		results []command.ProjectResult
		exp     string
	}{
		{
			"no results",
			nil,
			"",
		},
		{
			"single project",
			[]command.ProjectResult{{ProjectName: "projecta"}},
			"projecta",
		},
		{
			"same project twice",
			[]command.ProjectResult{{ProjectName: "projecta"}, {ProjectName: "projecta"}},
			"projecta",
		},
		{
			"several projects",
			[]command.ProjectResult{{ProjectName: "projecta"}, {ProjectName: "projectb"}},
			"",
		},
		{
			"unnamed results are ignored",
			[]command.ProjectResult{{ProjectName: ""}, {ProjectName: "projecta"}},
			"projecta",
		},
		{
			"all unnamed",
			[]command.ProjectResult{{ProjectName: ""}, {ProjectName: ""}},
			"",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := command.Result{ProjectResults: c.results}
			if got := resolvedProjectName(res); got != c.exp {
				t.Errorf("resolvedProjectName() = %q, expected %q", got, c.exp)
			}
		})
	}
}
