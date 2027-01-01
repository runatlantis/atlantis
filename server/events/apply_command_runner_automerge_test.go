// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package events_test

import (
	"testing"

	. "github.com/petergtz/pegomock/v4"
	"github.com/runatlantis/atlantis/server/events"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/events/models/testdata"
	"github.com/runatlantis/atlantis/server/logging"
	"github.com/runatlantis/atlantis/server/metrics/metricstest"
	. "github.com/runatlantis/atlantis/testing"
)

func TestApplyCommandRunner_DoesNotAutomergeWhenNoProjectsApplied(t *testing.T) {
	database := newTestBoltDB(t)
	head := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	vcsClient := setup(t, func(tc *TestConfig) {
		tc.database = database
		tc.livePullHeadFetcher = fakeLivePullHeadFetcher{head: head, base: "main"}
	})
	autoMerger.GlobalAutomerge = true
	defer func() { autoMerger.GlobalAutomerge = false }()
	pull := models.PullRequest{BaseRepo: testdata.GithubRepo, State: models.OpenPullState, Num: testdata.Pull.Num, HeadCommit: head, BaseBranch: "main"}
	_, err := database.UpdatePullWithResults(pull, nil)
	Ok(t, err)
	cmd := &events.CommentCommand{Name: command.Apply}
	ctx := &command.Context{
		User:     testdata.User,
		Log:      logging.NewNoopLogger(t),
		Scope:    metricstest.NewLoggingScope(t, logging.NewNoopLogger(t), "atlantis"),
		Pull:     pull,
		HeadRepo: testdata.GithubRepo,
		Trigger:  command.CommentTrigger,
	}
	When(projectCommandBuilder.BuildApplyCommands(ctx, cmd)).ThenReturn([]command.ProjectContext{}, nil)

	applyCommandRunner.Run(ctx, cmd)

	vcsClient.VerifyWasCalled(Never()).MergePull(Any[logging.SimpleLogging](), Any[models.PullRequest](), Any[models.PullRequestOptions]())
}

// An autoplan that builds no project commands writes an empty plan status for
// the current head even when Terraform projects were modified, for example when
// those projects set autoplan.enabled: false. That empty record is not proof
// that the pull request is a no-op, so a later apply that finds no plan files
// must not automerge it.
func TestApplyCommandRunner_DoesNotAutomergeAfterAutoplanSkippedProjects(t *testing.T) {
	database := newTestBoltDB(t)
	head := "cccccccccccccccccccccccccccccccccccccccc"
	vcsClient := setup(t, func(tc *TestConfig) {
		tc.database = database
		tc.livePullHeadFetcher = fakeLivePullHeadFetcher{head: head, base: "main"}
	})
	autoMerger.GlobalAutomerge = true
	defer func() { autoMerger.GlobalAutomerge = false }()
	pull := models.PullRequest{BaseRepo: testdata.GithubRepo, State: models.OpenPullState, Num: testdata.Pull.Num, HeadCommit: head, BaseBranch: "main"}
	newCtx := func(trigger command.Trigger) *command.Context {
		return &command.Context{
			User:     testdata.User,
			Log:      logging.NewNoopLogger(t),
			Scope:    metricstest.NewLoggingScope(t, logging.NewNoopLogger(t), "atlantis"),
			Pull:     pull,
			HeadRepo: testdata.GithubRepo,
			Trigger:  trigger,
		}
	}

	// Autoplan skips every modified project (autoplan disabled), so it builds
	// no commands and records an empty status for the current head.
	When(projectCommandBuilder.BuildAutoplanCommands(Any[*command.Context]())).ThenReturn([]command.ProjectContext{}, nil)
	planCommandRunner.Run(newCtx(command.AutoTrigger), &events.CommentCommand{Name: command.Plan})
	status, err := database.GetPullStatus(pull)
	Ok(t, err)
	Assert(t, status != nil, "expected autoplan to record a pull status")
	Equals(t, head, status.Pull.HeadCommit)
	Equals(t, 0, len(status.Projects))

	// Nobody ran `atlantis plan`, so there are no plan files to apply.
	cmd := &events.CommentCommand{Name: command.Apply}
	When(projectCommandBuilder.BuildApplyCommands(Any[*command.Context](), Any[*events.CommentCommand]())).ThenReturn([]command.ProjectContext{}, nil)
	applyCommandRunner.Run(newCtx(command.CommentTrigger), cmd)

	vcsClient.VerifyWasCalled(Never()).MergePull(Any[logging.SimpleLogging](), Any[models.PullRequest](), Any[models.PullRequestOptions]())
}
