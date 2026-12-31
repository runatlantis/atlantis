// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package jobs_test

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/runatlantis/atlantis/server/core/db"
	"github.com/runatlantis/atlantis/server/core/sqlstore"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/jobs"
	"github.com/runatlantis/atlantis/server/logging"
	. "github.com/runatlantis/atlantis/testing"
)

func TestDurableOutputSurvivesCleanupAndRestart(t *testing.T) {
	dataDir := t.TempDir()
	store, err := sqlstore.OpenServer(dataDir)
	Ok(t, err)
	service := &jobs.Service{Store: store}
	handler := &jobs.DurableOutputHandler{Service: service}
	repo := models.Repo{FullName: "org/repo", VCSHost: models.VCSHost{Hostname: "git.example"}}
	pull := models.PullRequest{BaseRepo: repo, Num: 1, Execution: &models.Execution{ID: uuid.NewString()}}
	ctx := command.ProjectContext{JobID: uuid.NewString(), CommandName: command.Version, BaseRepo: repo, Pull: pull, RepoRelDir: ".", Workspace: "default", Log: logging.NewNoopLogger(t)}
	Ok(t, store.AcquireClaim(pull, pull.ExecutionID(), "version"))
	Ok(t, service.Begin(ctx))
	handler.Send(ctx, "line one", false)
	handler.Send(ctx, "line two", false)
	Ok(t, service.Finish(ctx, command.ProjectCommandOutput{}))
	handler.CleanUp(jobs.PullInfo{PullNum: 1, RepoFullName: repo.FullName})
	Ok(t, store.Close())
	store, err = sqlstore.OpenServer(dataDir)
	Ok(t, err)
	defer store.Close()
	handler = &jobs.DurableOutputHandler{Service: &jobs.Service{Store: store}}
	Assert(t, handler.IsKeyExists(ctx.JobID), "lost job on restart")
	receiver := make(chan string, 4)
	go handler.Register(ctx.JobID, receiver)
	var lines []string
	for {
		select {
		case line, ok := <-receiver:
			if !ok {
				Equals(t, []string{"line one", "line two"}, lines)
				return
			}
			lines = append(lines, line)
		case <-time.After(2 * time.Second):
			t.Fatal("replay did not finish")
		}
	}
}

type finishAfterEmptyLogRead struct {
	db.JobStore
	finish func()
	once   sync.Once
}

func (s *finishAfterEmptyLogRead) ReadLogJournal(id string, offset, limit int64) (*models.LogStream, []byte, error) {
	stream, data, err := s.JobStore.ReadLogJournal(id, offset, limit)
	if err == nil && stream != nil && len(data) == 0 {
		s.once.Do(s.finish)
	}
	return stream, data, err
}

func TestDurableOutputDrainsFinalFlushAfterEmptyRead(t *testing.T) {
	store, err := sqlstore.OpenServer(t.TempDir())
	Ok(t, err)
	defer store.Close()
	pull := models.PullRequest{Num: 1, BaseRepo: models.Repo{FullName: "org/repo"}, Execution: &models.Execution{ID: uuid.NewString()}}
	Ok(t, store.AcquireClaim(pull, pull.ExecutionID(), "plan"))
	job := models.Job{ID: uuid.NewString(), Pull: pull, Kind: models.CommandJob, Command: "version", Project: models.NewProject(pull.BaseRepo.FullName, ".", ""), Workspace: "default"}
	Ok(t, store.StartJob(job))
	// Finish synchronously after returning an empty journal snapshot, before the
	// subscriber checks whether the stream was sealed.
	journal := &finishAfterEmptyLogRead{JobStore: store, finish: func() {
		Ok(t, store.AppendLogChunk(job.ID, []byte("last line\nunterminated tail")))
		Ok(t, store.FinishJob(job.ID, job.Pull.ExecutionID(), "succeeded", ""))
	}}
	handler := &jobs.DurableOutputHandler{Service: &jobs.Service{Store: journal}}
	receiver := make(chan string, 4)
	finished := make(chan struct{})
	go func() { defer close(finished); handler.Register(job.ID, receiver) }()
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		handler.Deregister(job.ID, receiver)
		<-finished
		t.Fatal("sealed output replay did not finish")
	}
	var lines []string
	for line := range receiver {
		lines = append(lines, line)
	}
	Equals(t, []string{"last line", "unterminated tail"}, lines)
}

type failingLogRead struct{ db.JobStore }

func (failingLogRead) ReadLogJournal(string, int64, int64) (*models.LogStream, []byte, error) {
	return nil, nil, fmt.Errorf("journal unavailable")
}

func TestDurableOutputReportsReadFailure(t *testing.T) {
	store, err := sqlstore.OpenServer(t.TempDir())
	Ok(t, err)
	t.Cleanup(func() { Ok(t, store.Close()) })
	pull := models.PullRequest{Num: 1, BaseRepo: models.Repo{FullName: "org/repo"}, Execution: &models.Execution{ID: uuid.NewString()}}
	Ok(t, store.AcquireClaim(pull, pull.ExecutionID(), "plan"))
	job := models.Job{ID: uuid.NewString(), Pull: pull, Kind: models.CommandJob, Command: "version", Project: models.NewProject(pull.BaseRepo.FullName, ".", ""), Workspace: "default"}
	Ok(t, store.StartJob(job))
	journal := failingLogRead{store}

	handler := &jobs.DurableOutputHandler{Service: &jobs.Service{Store: journal}, Logger: logging.NewNoopLogger(t)}
	Assert(t, handler.IsKeyExists(job.ID), "job should remain visible")
	receiver := make(chan string, 1)
	handler.Register(job.ID, receiver)
	line, ok := <-receiver
	Assert(t, ok, "read failure was reported as a normal end of output")
	Equals(t, "Atlantis could not read this job's log. See the server log for details.", line)
	_, ok = <-receiver
	Assert(t, !ok, "stream should end after the read error")
}

func TestDurableOutputHidesPrivateJobs(t *testing.T) {
	service, ctx := setupJob(t)
	ctx.SuppressJobOutput = true
	Ok(t, service.Begin(ctx))
	handler := &jobs.DurableOutputHandler{Service: service}
	handler.Send(ctx, "secret", false)
	Ok(t, service.Finish(ctx, command.ProjectCommandOutput{}))
	Assert(t, !handler.IsKeyExists(ctx.JobID), "private job is visible")
	stream, _, err := service.Store.ReadLogJournal(ctx.JobID, 0, 1024)
	Ok(t, err)
	Equals(t, int64(0), stream.ByteLength)
	receiver := make(chan string, 1)
	handler.Register(ctx.JobID, receiver)
	_, open := <-receiver
	Assert(t, !open, "private job streamed output")
}

type fixedLogRead struct {
	db.JobStore
	stream *models.LogStream
}

func (s fixedLogRead) ReadLogJournal(string, int64, int64) (*models.LogStream, []byte, error) {
	return s.stream, nil, nil
}

func TestDurableOutputExplainsMissingLogs(t *testing.T) {
	now := time.Now()
	for name, tc := range map[string]struct {
		stream *models.LogStream
		want   string
	}{
		"not recorded": {want: "Atlantis did not record output for this job."},
		"expired":      {stream: &models.LogStream{ByteLength: 5, SealedAt: &now, DeletedAt: &now}, want: "This job's output has expired and was deleted."},
	} {
		t.Run(name, func(t *testing.T) {
			service, ctx := setupJob(t)
			Ok(t, service.Begin(ctx))
			handler := &jobs.DurableOutputHandler{Service: &jobs.Service{Store: fixedLogRead{service.Store, tc.stream}}}
			receiver := make(chan string, 2)
			handler.Register(ctx.JobID, receiver)
			var lines []string
			for line := range receiver {
				lines = append(lines, line)
			}
			Equals(t, []string{tc.want}, lines)
		})
	}
}

func TestDurableOutputDeregisterStopsReader(t *testing.T) {
	for _, order := range []string{"before register", "during blocked send"} {
		t.Run(order, func(t *testing.T) {
			service, ctx := setupJob(t)
			Ok(t, service.Begin(ctx))
			handler := &jobs.DurableOutputHandler{Service: service}
			receiver := make(chan string)
			if order == "before register" {
				handler.Deregister(ctx.JobID, receiver)
			} else {
				Ok(t, service.Store.AppendLogChunk(ctx.JobID, []byte("first\nsecond\n")))
			}
			finished := make(chan struct{})
			go func() { defer close(finished); handler.Register(ctx.JobID, receiver) }()
			if order == "during blocked send" {
				Equals(t, "first", <-receiver)
				handler.Deregister(ctx.JobID, receiver)
			}
			select {
			case <-finished:
			case <-time.After(2 * time.Second):
				t.Fatal("reader kept running after deregistration")
			}
		})
	}
}
