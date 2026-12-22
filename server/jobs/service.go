// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package jobs

import (
	"encoding/json"

	"github.com/runatlantis/atlantis/server/core/db"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
)

// Service records durable jobs for the project commands that own an execution claim.
type Service struct {
	Store db.JobStore
}

func (s *Service) Begin(ctx command.ProjectContext) error {
	j := jobFromContext(ctx)
	steps := make([]models.JobStep, 0, len(ctx.Steps))
	for _, step := range ctx.Steps {
		steps = append(steps, models.JobStep{Name: step.StepName, HasExtraArgs: len(step.ExtraArgs) > 0})
	}
	encodedSteps, err := json.Marshal(steps)
	if err != nil {
		return err
	}
	j.Steps = string(encodedSteps)
	return s.Store.StartJob(j)
}

func (s *Service) Finish(ctx command.ProjectContext, result command.ProjectCommandOutput) error {
	if result.Error != nil || result.Failure != "" {
		return s.Store.FinishJob(ctx.JobID, ctx.Pull.ExecutionID(), "failed", "command failed")
	}
	return s.Store.FinishJob(ctx.JobID, ctx.Pull.ExecutionID(), "succeeded", "")
}

func jobFromContext(ctx command.ProjectContext) models.Job {
	trigger := "comment"
	if ctx.API {
		trigger = "api"
	} else if ctx.Trigger == command.AutoTrigger {
		trigger = "automatic"
	}
	return models.Job{Kind: models.CommandJob, ID: ctx.JobID, ExecutionID: ctx.Pull.ExecutionID(), Pull: ctx.Pull, Project: models.NewProject(ctx.BaseRepo.FullName, ctx.RepoRelDir, ctx.ProjectName), Workspace: ctx.Workspace,
		Command: ctx.CommandName.String(), SubCommand: ctx.SubCommand, Arguments: ctx.CommentArgs, Issuer: ctx.User, Trigger: trigger,
		Revision: ctx.Pull.HeadCommit, State: "running", Private: ctx.SuppressJobOutput}
}
