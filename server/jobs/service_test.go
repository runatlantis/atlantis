// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package jobs_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/runatlantis/atlantis/server/core/config/valid"
	"github.com/runatlantis/atlantis/server/core/db"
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
	service := &jobs.Service{Store: store}
	// Stop log writers before the store closes.
	t.Cleanup(func() { _ = service.Close() })
	return service, ctx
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
	Ok(t, service.Finish(ctx, command.ProjectCommandOutput{}))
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

func TestLogChunksPersistDuringExecutionAndReplayOnce(t *testing.T) {
	service, ctx := setupJob(t)
	Ok(t, service.Begin(ctx))
	Ok(t, service.AppendLog(ctx.JobID, "first"))
	deadline := time.Now().Add(3 * time.Second)
	for {
		_, data, err := service.Store.ReadLogJournal(ctx.JobID, 0, 1024)
		Ok(t, err)
		if string(data) == "first\n" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("output was not persisted while job was running")
		}
		time.Sleep(10 * time.Millisecond)
	}
	job, err := service.Store.Job(ctx.JobID)
	Ok(t, err)
	Equals(t, "running", job.State)
	handler := &jobs.DurableOutputHandler{Service: service}
	receiver := make(chan string, 4)
	go handler.Register(ctx.JobID, receiver)
	Ok(t, service.AppendLog(ctx.JobID, "second"))
	Ok(t, service.Finish(ctx, command.ProjectCommandOutput{}))
	var lines []string
	for {
		select {
		case line, open := <-receiver:
			if !open {
				Equals(t, []string{"first", "second"}, lines)
				return
			}
			lines = append(lines, line)
		case <-time.After(3 * time.Second):
			t.Fatal("job replay did not complete")
		}
	}
}

type rejectedLogStore struct{ db.JobStore }

func (rejectedLogStore) AppendLogChunk(string, []byte) error {
	return fmt.Errorf("injected journal write failure")
}

func TestLogWriteFailurePreventsSuccessfulCompletion(t *testing.T) {
	service, ctx := setupJob(t)
	service.Store = rejectedLogStore{service.Store}
	Ok(t, service.Begin(ctx))
	Ok(t, service.AppendLog(ctx.JobID, "output"))
	Assert(t, service.Finish(ctx, command.ProjectCommandOutput{}) != nil, "log failure allowed success")
	job, err := service.Store.Job(ctx.JobID)
	Ok(t, err)
	Equals(t, "failed", job.State)
}

func TestShutdownPreservesLogFailuresUntilCompletion(t *testing.T) {
	for _, failure := range []string{"flush", "late-output"} {
		t.Run(failure, func(t *testing.T) {
			service, ctx := setupJob(t)
			Ok(t, service.Begin(ctx))
			if failure == "flush" {
				service.Store = rejectedLogStore{service.Store}
				Ok(t, service.AppendLog(ctx.JobID, "output"))
				Assert(t, service.Close() != nil, "shutdown ignored failed output flush")
			} else {
				Ok(t, service.Close())
				Assert(t, service.AppendLog(ctx.JobID, "late output") != nil, "closed writer accepted output")
			}
			Assert(t, service.Finish(ctx, command.ProjectCommandOutput{}) != nil, "lost output allowed success")
			job, err := service.Store.Job(ctx.JobID)
			Ok(t, err)
			Equals(t, "failed", job.State)
			Equals(t, "job output could not be persisted", job.Error)
		})
	}
}

func TestUnknownWriterCannotCompleteJob(t *testing.T) {
	service, ctx := setupJob(t)
	Ok(t, service.Store.StartJob(models.Job{ID: ctx.JobID, Kind: models.CommandJob, Pull: ctx.Pull, Project: models.NewProject(ctx.BaseRepo.FullName, ctx.RepoRelDir, ctx.ProjectName), Workspace: ctx.Workspace}))
	Assert(t, service.Finish(ctx, command.ProjectCommandOutput{}) != nil, "missing writer allowed completion")
	job, err := service.Store.Job(ctx.JobID)
	Ok(t, err)
	Equals(t, "running", job.State)
}

func TestClosedServiceRejectsNewJobs(t *testing.T) {
	service, ctx := setupJob(t)
	Ok(t, service.Close())
	Assert(t, service.Begin(ctx) != nil, "closed service started a writer")
	job, err := service.Store.Job(ctx.JobID)
	Ok(t, err)
	Assert(t, job == nil, "closed service created a job")
}

func TestLogWriteFailureIsReportedOnce(t *testing.T) {
	service, ctx := setupJob(t)
	Ok(t, service.Begin(ctx))
	service.Store = rejectedLogStore{service.Store}
	// Reaching the size threshold flushes without waiting for the timer.
	ErrContains(t, "injected journal write failure", service.AppendLog(ctx.JobID, strings.Repeat("x", 64*1024)))
	Ok(t, service.AppendLog(ctx.JobID, "next line"))
	ErrContains(t, "injected journal write failure", service.Finish(ctx, command.ProjectCommandOutput{}))
}

type rejectedFinishStore struct{ db.JobStore }

func (rejectedFinishStore) FinishJob(string, string, string, string) error {
	return fmt.Errorf("injected completion failure")
}

func TestFailedCompletionReleasesWriter(t *testing.T) {
	service, ctx := setupJob(t)
	Ok(t, service.Begin(ctx))
	service.Store = rejectedFinishStore{service.Store}
	ErrContains(t, "injected completion failure", service.Finish(ctx, command.ProjectCommandOutput{}))
	ErrContains(t, "writer is missing", service.AppendLog(ctx.JobID, "late output"))
}
