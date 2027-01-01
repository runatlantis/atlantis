// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package jobs_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/runatlantis/atlantis/server/core/config/valid"
	"github.com/runatlantis/atlantis/server/core/sqlstore"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/jobs"
	. "github.com/runatlantis/atlantis/testing"
)

func setupJob(t *testing.T) (*jobs.Service, command.ProjectContext) {
	t.Helper()
	store, err := sqlstore.OpenServer(t.TempDir())
	Ok(t, err)
	t.Cleanup(func() { Ok(t, store.Close()) })
	repo := models.Repo{FullName: "org/infra", VCSHost: models.VCSHost{Hostname: "git.example", Type: models.Gitlab}}
	execution := &models.Execution{ID: uuid.NewString()}
	ctx := command.ProjectContext{
		JobID: uuid.NewString(), CommandName: command.Plan, BaseRepo: repo,
		Pull:        models.PullRequest{BaseRepo: repo, Num: 7, HeadCommit: "revision", Execution: execution},
		ProjectName: "network", RepoRelDir: "env/prod", Workspace: "production",
		User: models.User{Username: "alice", Teams: []string{"platform"}}, CommentArgs: []string{"-target=module.network"}, Trigger: command.CommentTrigger,
	}
	Ok(t, store.AcquireClaim(ctx.Pull, execution.ID, "plan"))
	return &jobs.Service{Store: store}, ctx
}

func TestJobRecordsInvocation(t *testing.T) {
	service, ctx := setupJob(t)
	Ok(t, service.Begin(ctx))
	Ok(t, service.Finish(ctx, command.ProjectCommandOutput{PlanSuccess: &models.PlanSuccess{}}))
	j, err := service.Store.Job(ctx.JobID)
	Ok(t, err)
	Equals(t, "alice", j.Issuer.Username)
	Equals(t, ctx.CommentArgs, j.Arguments)
	Equals(t, "comment", j.Trigger)
	Equals(t, "plan", j.Command)
	Equals(t, "revision", j.Revision)
	Equals(t, "succeeded", j.State)
	Assert(t, j.FinishedAt != nil, "job never finished")

	failed := ctx
	failed.JobID = uuid.NewString()
	failed.API = true
	Ok(t, service.Begin(failed))
	Ok(t, service.Finish(failed, command.ProjectCommandOutput{Failure: "plan failed"}))
	j, err = service.Store.Job(failed.JobID)
	Ok(t, err)
	Equals(t, "api", j.Trigger)
	Equals(t, "failed", j.State)
}

func TestWrongOwnerCannotCompleteJob(t *testing.T) {
	service, ctx := setupJob(t)
	Ok(t, service.Begin(ctx))
	wrong := ctx
	wrong.Pull.Execution = &models.Execution{ID: "another-owner"}
	Assert(t, service.Finish(wrong, command.ProjectCommandOutput{}) != nil, "another owner completed the job")
	job, err := service.Store.Job(ctx.JobID)
	Ok(t, err)
	Equals(t, "running", job.State)
	Ok(t, (&jobs.Service{Store: service.Store}).Finish(ctx, command.ProjectCommandOutput{}))
}

func TestPersistedStepsExcludeInlineSecrets(t *testing.T) {
	service, ctx := setupJob(t)
	ctx.Steps = []valid.Step{
		{StepName: "env", EnvVarName: "TOKEN", EnvVarValue: "distinct-inline-secret", RunCommand: "echo distinct-command-secret"},
		{StepName: "run", RunCommand: "curl --token distinct-command-secret", ExtraArgs: []string{"distinct-argument-secret"}},
	}
	Ok(t, service.Begin(ctx))
	stored, err := service.Store.Job(ctx.JobID)
	Ok(t, err)
	Equals(t, `[{"name":"env"},{"name":"run","has_extra_args":true}]`, stored.Steps)
	for _, secret := range []string{"distinct-inline-secret", "distinct-command-secret", "distinct-argument-secret"} {
		Assert(t, !strings.Contains(stored.Steps, secret), "inline workflow secret persisted")
	}
	Ok(t, service.Finish(ctx, command.ProjectCommandOutput{}))
}
