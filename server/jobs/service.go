// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package jobs

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/runatlantis/atlantis/server/core/db"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
)

// Buffered output is written once it reaches flushBytes or is flushInterval old.
const (
	flushBytes    = 64 * 1024
	flushInterval = 200 * time.Millisecond
)

// Service records durable jobs and their output for the project commands and
// workflow hooks that own an execution claim.
//
// Each running job has a jobRun in runs, whose mutex orders appends, timed
// flushes and completion. lifecycle keeps start from adding a run after Close
// sets closed, so Close flushes every run before the database closes.
type Service struct {
	Store     db.JobStore
	runs      sync.Map
	lifecycle sync.RWMutex
	closed    bool
}

type jobRun struct {
	id          string
	executionID string
	mu          sync.Mutex
	output      strings.Builder
	err         error
	closed      bool
	reported    bool
	timer       *time.Timer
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
	return s.start(j)
}

func (s *Service) start(j models.Job) error {
	s.lifecycle.RLock()
	defer s.lifecycle.RUnlock()
	if s.closed {
		return fmt.Errorf("job service is closed")
	}
	if err := s.Store.StartJob(j); err != nil {
		return err
	}
	s.runs.Store(j.ID, &jobRun{id: j.ID, executionID: j.ExecutionID})
	return nil
}

func (s *Service) Finish(ctx command.ProjectContext, result command.ProjectCommandOutput) error {
	message := ""
	if result.Error != nil || result.Failure != "" {
		message = "command failed"
	}
	return s.complete(ctx.JobID, ctx.Pull.ExecutionID(), message)
}

// complete refuses another execution before it stops the job's writer.
func (s *Service) complete(id, executionID, message string) error {
	value, ok := s.runs.Load(id)
	if !ok {
		return fmt.Errorf("job output writer is missing")
	}
	run := value.(*jobRun)
	if executionID == "" || run.executionID != executionID {
		return fmt.Errorf("job %q belongs to another execution", id)
	}
	run.mu.Lock()
	defer run.mu.Unlock()
	run.closed = true
	s.flushLocked(run)
	if run.err != nil {
		message = "job output could not be persisted"
	}
	state := "succeeded"
	if message != "" {
		state = "failed"
	}
	// Callers do not retry completion, so the writer is done even if this fails.
	s.runs.Delete(id)
	return errors.Join(run.err, s.Store.FinishJob(id, executionID, state, message))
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

// AppendLog buffers one message. It returns a write failure once, so callers log
// it once; complete returns it again and fails the job.
func (s *Service) AppendLog(id, message string) error {
	value, ok := s.runs.Load(id)
	if !ok {
		return fmt.Errorf("job output writer is missing")
	}
	run := value.(*jobRun)
	run.mu.Lock()
	defer run.mu.Unlock()
	if run.closed {
		if run.err == nil {
			run.err = fmt.Errorf("job output writer is closed")
		}
		return run.reportOnce()
	}
	if run.err != nil {
		return run.reportOnce()
	}
	run.output.WriteString(message)
	run.output.WriteByte('\n')
	if run.output.Len() >= flushBytes {
		s.flushLocked(run)
	} else if run.timer == nil {
		run.timer = time.AfterFunc(flushInterval, func() {
			run.mu.Lock()
			defer run.mu.Unlock()
			s.flushLocked(run)
		})
	}
	return run.reportOnce()
}

func (run *jobRun) reportOnce() error {
	if run.reported {
		return nil
	}
	run.reported = run.err != nil
	return run.err
}

func (s *Service) flushLocked(run *jobRun) {
	if run.timer != nil {
		run.timer.Stop()
		run.timer = nil
	}
	if run.err != nil || run.output.Len() == 0 {
		return
	}
	run.err = s.Store.AppendLogChunk(run.id, []byte(run.output.String()))
	run.output.Reset()
}

// Close flushes active writers without claiming that their commands completed.
func (s *Service) Close() error {
	s.lifecycle.Lock()
	s.closed = true
	s.lifecycle.Unlock()
	var err error
	s.runs.Range(func(_, value any) bool {
		run := value.(*jobRun)
		run.mu.Lock()
		run.closed = true
		s.flushLocked(run)
		err = errors.Join(err, run.err)
		run.mu.Unlock()
		return true
	})
	return err
}

// BeginHook starts a pull-scoped job. Steps holds the hook's description.
func (s *Service) BeginHook(ctx models.WorkflowHookCommandContext) error {
	return s.start(models.Job{Kind: models.WorkflowHookJob, ID: ctx.HookID, ExecutionID: ctx.Pull.ExecutionID(), Pull: ctx.Pull,
		Command: ctx.HookStepName, Arguments: ctx.EscapedCommentArgs, Steps: ctx.HookDescription, Issuer: ctx.User, Trigger: "workflow-hook", Revision: ctx.Pull.HeadCommit, Private: ctx.SuppressJobOutput})
}

func (s *Service) FinishHook(ctx models.WorkflowHookCommandContext, outcome error) error {
	message := ""
	if outcome != nil {
		message = "workflow hook failed"
	}
	return s.complete(ctx.HookID, ctx.Pull.ExecutionID(), message)
}
