// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package events

import (
	"testing"

	. "github.com/petergtz/pegomock/v4"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/events/models/testdata"
	vcsmocks "github.com/runatlantis/atlantis/server/events/vcs/mocks"
	"github.com/runatlantis/atlantis/server/logging"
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

func TestPullUpdater_UpdatePull_ScopesProjectFilter(t *testing.T) {
	RegisterMockTestingT(t)

	pull := models.PullRequest{
		BaseRepo:   testdata.GithubRepo,
		State:      models.OpenPullState,
		Num:        testdata.Pull.Num,
		HeadCommit: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		BaseBranch: "main",
	}
	singleProjectRes := command.Result{ProjectResults: []command.ProjectResult{
		internalPlannedProjectResult("dirA", DefaultWorkspace, "projecta"),
	}}
	multiProjectRes := command.Result{ProjectResults: []command.ProjectResult{
		internalPlannedProjectResult("dirA", DefaultWorkspace, "projecta"),
		internalPlannedProjectResult("dirB", DefaultWorkspace, "projectb"),
	}}

	cases := []struct {
		name       string
		cmd        PullCommand
		res        command.Result
		expProject string
	}{
		{
			"comment command with -p scopes the filter to the resolved project",
			&CommentCommand{Name: command.Plan, ProjectName: "projecta"},
			singleProjectRes,
			"projecta",
		},
		{
			"comment command without -p leaves the filter off",
			&CommentCommand{Name: command.Plan},
			singleProjectRes,
			"",
		},
		{
			"autoplan leaves the filter off",
			AutoplanCommand{},
			singleProjectRes,
			"",
		},
		{
			"comment command with -p but several projects leaves the filter off",
			&CommentCommand{Name: command.Plan, ProjectName: "projecta"},
			multiProjectRes,
			"",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			vcsClient := vcsmocks.NewMockClient()
			updater := &PullUpdater{
				HidePrevPlanComments: true,
				VCSClient:            vcsClient,
				MarkdownRenderer:     NewMarkdownRenderer(false, false, false, false, false, false, "", "atlantis", false, false),
			}
			ctx := newInternalApplyContext(t, pull)
			updater.updatePull(ctx, c.cmd, c.res)
			vcsClient.VerifyWasCalledOnce().HidePrevCommandComments(
				Any[logging.SimpleLogging](), Any[models.Repo](), Any[int](), Any[string](), Any[string](), Eq(c.expProject))
		})
	}
}
