// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package events

import (
	"errors"
	"math"
	"testing"
	"testing/synctest"

	"github.com/google/uuid"
	"github.com/runatlantis/atlantis/server/core/config/valid"
	"github.com/runatlantis/atlantis/server/core/db"
	"github.com/runatlantis/atlantis/server/core/runtime"
	"github.com/runatlantis/atlantis/server/jobs"

	"github.com/runatlantis/atlantis/server/core/sqlstore"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/logging"
	. "github.com/runatlantis/atlantis/testing"
)

func TestExecutionDrainsBeforeStorageShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store, err := sqlstore.OpenServer(t.TempDir())
		Ok(t, err)
		defer store.Close()
		drainer := &Drainer{}
		runner := &ExecutionCoordinator{Store: store, Drainer: drainer}
		ctx := &command.Context{Pull: models.PullRequest{Num: 1, BaseRepo: models.Repo{FullName: "org/repo"}}, Log: logging.NewNoopLogger(t)}
		release, err := runner.Acquire(ctx, command.Plan)
		Ok(t, err)
		defer release()
		Equals(t, 1, drainer.GetStatus().InProgressOps)
		Equals(t, ctx.Pull.Execution, ctx.Pull.BaseRepo.Execution)
		// A rejected competing claim must not leak a drain operation.
		competitor := &command.Context{Pull: models.PullRequest{Num: 1, BaseRepo: ctx.Pull.BaseRepo}, Log: ctx.Log}
		competitor.Pull.BaseRepo.Execution = nil
		_, err = runner.Acquire(competitor, command.Plan)
		Assert(t, err != nil, "competing execution acquired ownership")
		Equals(t, 1, drainer.GetStatus().InProgressOps)
		drained := make(chan struct{})
		go func() { drainer.ShutdownBlocking(); close(drained) }()
		synctest.Wait()
		Assert(t, drainer.GetStatus().ShuttingDown, "shutdown did not start")
		select {
		case <-drained:
			t.Fatal("shutdown passed an active execution")
		default:
		}
		rejected := &command.Context{Pull: models.PullRequest{Num: -2, BaseRepo: competitor.Pull.BaseRepo}, Log: ctx.Log}
		_, err = runner.Acquire(rejected, command.Plan)
		Assert(t, err != nil, "execution started during shutdown")
		closing := &command.Context{Pull: models.PullRequest{Num: 2, BaseRepo: competitor.Pull.BaseRepo}, Log: ctx.Log}
		cleaned := false
		runner.CloseCleanup = func(models.PullRequest, logging.SimpleLogging) error { cleaned = true; return nil }
		finishClose, err := runner.AcquireClose(closing)
		Ok(t, err)
		Equals(t, 2, drainer.GetStatus().InProgressOps)
		release()
		release()
		synctest.Wait()
		select {
		case <-drained:
			t.Fatal("shutdown passed active close cleanup")
		default:
		}
		Ok(t, finishClose())
		Assert(t, cleaned, "close cleanup did not run")
		synctest.Wait()
		select {
		case <-drained:
		default:
			t.Fatal("completed execution prevented shutdown")
		}
		Equals(t, 0, drainer.GetStatus().InProgressOps)
		_, err = runner.AcquireClose(closing)
		Assert(t, err != nil, "close started after the drain finished")
	})
}

func TestAPICollisionRetriesBeforeReturningExecutionContext(t *testing.T) {
	store, err := sqlstore.OpenServer(t.TempDir())
	Ok(t, err)
	defer store.Close()
	repo := models.Repo{FullName: "org/repo"}
	historical := models.PullRequest{Num: -1, BaseRepo: repo, Execution: &models.Execution{ID: "old"}}
	Ok(t, store.AcquireClaim(historical, "old", "plan"))
	Ok(t, store.ReleaseClaim(historical))
	attempts := 0
	coordinator := &ExecutionCoordinator{Store: store, newAPIPullNumber: func() int { attempts++; return -2 }}
	ctx := &command.Context{API: true, Pull: models.PullRequest{Num: -1, BaseRepo: repo}, Log: logging.NewNoopLogger(t)}
	release, err := coordinator.Acquire(ctx, command.Plan)
	Ok(t, err)
	defer release()
	Equals(t, -2, ctx.Pull.Num)
	Equals(t, 1, attempts)
	Ok(t, store.CheckClaim(ctx.Pull))

	coordinator.newAPIPullNumber = func() int { return -1 }
	_, err = coordinator.Acquire(&command.Context{API: true, Pull: models.PullRequest{Num: -1, BaseRepo: repo}, Log: ctx.Log}, command.Plan)
	Assert(t, err != nil, "exhausted collision retries reused historical identity")
}

func TestDurableRunnerRecordsJobBeforeWorkAndReturnsID(t *testing.T) {
	db, err := sqlstore.OpenServer(t.TempDir())
	Ok(t, err)
	defer db.Close()
	service := &jobs.Service{Store: db}
	runner := &DefaultProjectCommandRunner{Jobs: service, Execution: &ExecutionCoordinator{Store: db}}
	repo := models.Repo{FullName: "org/repo", VCSHost: models.VCSHost{Hostname: "git.example"}}
	ctx := command.ProjectContext{JobID: uuid.NewString(), BaseRepo: repo, Pull: models.PullRequest{BaseRepo: repo, Num: 1, HeadCommit: "abc"}, RepoRelDir: ".", Workspace: "default", User: models.User{Username: "alice"}}
	ctx.Pull.Execution = &models.Execution{ID: uuid.NewString()}
	Ok(t, db.AcquireClaim(ctx.Pull, ctx.Pull.ExecutionID(), "plan"))
	result := runner.withDurableJob(ctx, command.Plan, func(actual command.ProjectContext) command.ProjectCommandOutput {
		j, err := db.Job(actual.JobID)
		Ok(t, err)
		Equals(t, "running", j.State)
		return command.ProjectCommandOutput{PlanSuccess: &models.PlanSuccess{}}
	})
	Ok(t, result.Error)
	Equals(t, ctx.JobID, result.JobID)
}

func TestDurableCancellationLetsActiveJobFinishItsSteps(t *testing.T) {
	store, err := sqlstore.OpenServer(t.TempDir())
	Ok(t, err)
	defer store.Close()
	service := &jobs.Service{Store: store}
	runner := &DefaultProjectCommandRunner{Jobs: service, Execution: &ExecutionCoordinator{Store: store}, WorkingDir: durableRunnerWorkingDir{}, EnvStepRunner: &runtime.EnvStepRunner{}}
	repo := models.Repo{FullName: "org/repo"}
	ctx := command.ProjectContext{JobID: uuid.NewString(), Pull: models.PullRequest{BaseRepo: repo, Num: 1, Execution: &models.Execution{ID: "owner"}}, RepoRelDir: ".", Workspace: "default"}
	Ok(t, store.AcquireClaim(ctx.Pull, "owner", "plan"))
	result := runner.withDurableJob(ctx, command.Version, func(active command.ProjectContext) command.ProjectCommandOutput {
		Ok(t, store.CancelPull(active.Pull))
		_, err := runner.runSteps([]valid.Step{{StepName: "env", EnvVarName: "VALUE", EnvVarValue: "finished"}}, active, t.TempDir())
		return command.ProjectCommandOutput{Error: err}
	})
	Ok(t, result.Error)
	job, err := store.Job(ctx.JobID)
	Ok(t, err)
	Equals(t, "succeeded", job.State)
	ctx.JobID = uuid.NewString()
	queued := runner.withDurableJob(ctx, command.Version, func(command.ProjectContext) command.ProjectCommandOutput {
		t.Fatal("cancelled queued job executed")
		return command.ProjectCommandOutput{}
	})
	Assert(t, queued.Error != nil, "cancelled queued job succeeded")
	Ok(t, store.ReleaseClaim(ctx.Pull))
}

type durableRunnerWorkingDir struct{ WorkingDir }

func (durableRunnerWorkingDir) GitReadLock(models.Repo, models.PullRequest, string) func() {
	return func() {}
}

func TestNegativePullNumberAtIntegerBounds(t *testing.T) {
	for _, random := range []uint64{0, 1, math.MaxUint64, 1 << 63, uint64(math.MaxInt), uint64(math.MaxInt) + 1} {
		Assert(t, negativePullNumber(random) < 0, "a synthetic pull number must be negative for %#x", random)
	}
}

func TestCloseDuringExecutionRunsCleanupOnceAtRelease(t *testing.T) {
	store, err := sqlstore.OpenServer(t.TempDir())
	Ok(t, err)
	defer store.Close()
	var cleanups []string
	cleanupErr := errors.New("disk error")
	coordinator := &ExecutionCoordinator{Store: store, CloseCleanup: func(p models.PullRequest, _ logging.SimpleLogging) error {
		Ok(t, store.CheckClaim(p))
		cleanups = append(cleanups, p.ExecutionID())
		return cleanupErr
	}}
	log := logging.NewNoopLogger(t)
	pull := models.PullRequest{Num: 1, BaseRepo: models.Repo{FullName: "org/repo"}}
	active := &command.Context{Pull: pull, Log: log}
	release, err := coordinator.Acquire(active, command.Plan)
	Ok(t, err)

	_, err = coordinator.AcquireClose(&command.Context{Pull: pull, Log: log})
	Assert(t, errors.Is(err, db.ErrExecutionBusy), "claim was not busy")
	Equals(t, 0, len(cleanups))

	release()
	Equals(t, []string{active.Pull.ExecutionID()}, cleanups)
	ErrContains(t, "claim is missing", store.CheckClaim(active.Pull))

	// A failed cleanup is not carried into the next command's release.
	next := &command.Context{Pull: pull, Log: log}
	release, err = coordinator.Acquire(next, command.Plan)
	Ok(t, err)
	release()
	Equals(t, 1, len(cleanups))

	// A later close runs it again.
	cleanupErr = nil
	finish, err := coordinator.AcquireClose(&command.Context{Pull: pull, Log: log})
	Ok(t, err)
	Ok(t, finish())
	Equals(t, 2, len(cleanups))
}
