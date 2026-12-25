// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package events

import (
	"slices"

	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/events/vcs"
)

type PullUpdater struct {
	ClaimCheck           func(models.PullRequest) error
	HidePrevPlanComments bool
	VCSClient            vcs.Client
	MarkdownRenderer     *MarkdownRenderer
}

// resolvedProjectName returns the name of the single project the command ran
// for, derived from the results it produced, or "" when it ran for zero or
// several projects. Only a single resolved project can scope hiding previous
// comments; with several (or none) the project filter is skipped, which is
// the behaviour before this PR.
//
// The names come from the results rather than the -p flag value: with
// --enable-regexp-cmd the flag can be a pattern matching several projects
// (or none), and the literal pattern never appears in a comment header, so
// filtering on it would hide nothing.
func resolvedProjectName(res command.Result) string {
	var name string
	for _, result := range res.ProjectResults {
		if result.ProjectName == "" {
			continue
		}
		if name == "" {
			name = result.ProjectName
		} else if result.ProjectName != name {
			return ""
		}
	}
	return name
}

func (c *PullUpdater) updatePull(ctx *command.Context, cmd PullCommand, res command.Result) {
	if c.ClaimCheck != nil && ctx.Pull.ExecutionID() != "" {
		if err := c.ClaimCheck(ctx.Pull); err != nil {
			ctx.Log.Err("suppressing stale execution publication: %v", err)
			return
		}
	}
	// Log if we got any errors or failures.
	if res.Error != nil {
		ctx.Log.Err("%s", res.Error.Error())
	} else if res.Failure != "" {
		ctx.Log.Warn("%s", res.Failure)
	}

	// HidePrevCommandComments will hide old comments left from previous runs to reduce
	// clutter in a pull/merge request. This will not delete the comment, since the
	// comment trail may be useful in auditing or backtracing problems.
	if c.HidePrevPlanComments {
		// The project filter only applies to a comment command scoped with
		// -p: resolvedProjectName would otherwise switch the filter on for
		// autoplan and plain `atlantis plan` runs too, leaving an older
		// multi-project comment visible where an unscoped run used to hide it.
		project := ""
		if commentCmd, ok := cmd.(*CommentCommand); ok && commentCmd.ProjectName != "" {
			project = resolvedProjectName(res)
		}
		ctx.Log.Debug("hiding previous plan comments for command: '%v', directory: '%v', project: '%v'", cmd.CommandName().TitleString(), cmd.Dir(), project)
		if err := c.VCSClient.HidePrevCommandComments(ctx.Log, ctx.Pull.BaseRepo, ctx.Pull.Num, cmd.CommandName().TitleString(), cmd.Dir(), project); err != nil {
			ctx.Log.Err("unable to hide old comments: %s", err)
		}
	}

	if len(res.ProjectResults) > 0 {
		var commentOnProjects []command.ProjectResult
		for _, result := range res.ProjectResults {
			if slices.Contains(result.SilencePRComments, cmd.CommandName().String()) {
				ctx.Log.Debug("silenced command '%s' comment for project '%s'", cmd.CommandName().String(), result.ProjectName)
				continue
			}
			commentOnProjects = append(commentOnProjects, result)
		}

		if len(commentOnProjects) == 0 {
			return
		}

		res.ProjectResults = commentOnProjects
	}

	comment := c.MarkdownRenderer.Render(ctx, res, cmd)
	if err := c.VCSClient.CreateComment(ctx.Log, ctx.Pull.BaseRepo, ctx.Pull.Num, comment, cmd.CommandName().String()); err != nil {
		ctx.Log.Err("unable to comment: %s", err)
	}
}
