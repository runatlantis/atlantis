// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package events

import (
	"fmt"

	"github.com/google/uuid"
	"github.com/runatlantis/atlantis/server/core/config/valid"
	"github.com/runatlantis/atlantis/server/core/runtime"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/events/vcs"
)

//go:generate go tool pegomock generate --package mocks -o mocks/mock_post_workflow_hook_url_generator.go PostWorkflowHookURLGenerator

// PostWorkflowHookURLGenerator generates urls to view the post workflow progress.
type PostWorkflowHookURLGenerator interface {
	GenerateProjectWorkflowHookURL(hookID string) (string, error)
}

//go:generate go tool pegomock generate --package mocks -o mocks/mock_post_workflows_hooks_command_runner.go PostWorkflowHooksCommandRunner

type PostWorkflowHooksCommandRunner interface {
	RunPostHooks(ctx *command.Context, cmd *CommentCommand) error
	RunPostHooksForProject(pctx command.ProjectContext, commandHasErrors bool) error
}

// DefaultPostWorkflowHooksCommandRunner is the first step when processing a workflow hook commands.
type DefaultPostWorkflowHooksCommandRunner struct {
	VCSClient              vcs.Client                     `validate:"required"`
	WorkingDirLocker       WorkingDirLocker               `validate:"required"`
	WorkingDir             WorkingDir                     `validate:"required"`
	GlobalCfg              valid.GlobalCfg                `validate:"required"`
	PostWorkflowHookRunner runtime.PostWorkflowHookRunner `validate:"required"`
	CommitStatusUpdater    CommitStatusUpdater            `validate:"required"`
	Router                 PostWorkflowHookURLGenerator   `validate:"required"`
}

// RunPostHooks runs post_workflow_hooks after a plan/apply has completed
func (w *DefaultPostWorkflowHooksCommandRunner) RunPostHooks(ctx *command.Context, cmd *CommentCommand) error {
	postWorkflowHooks := make([]*valid.WorkflowHook, 0)
	for _, repo := range w.GlobalCfg.Repos {
		if repo.IDMatches(ctx.Pull.BaseRepo.ID()) && repo.BranchMatches(ctx.Pull.BaseBranch) {
			for _, hook := range repo.PostWorkflowHooks {
				if !hook.RunsPerProject() {
					postWorkflowHooks = append(postWorkflowHooks, hook)
				}
			}
		}
	}

	// short circuit any other calls if there are no post-hooks configured
	if len(postWorkflowHooks) == 0 {
		return nil
	}

	ctx.Log.Info("Post-workflow hooks configured, running...")

	metadata := WorkingDirLockMetadataForPull(ctx.Pull)
	var unlockFn func()
	var err error
	if cmd.Name.IsInspection() {
		unlockFn, err = w.WorkingDirLocker.TryLockCheckout(WorkingDirectoryRepoKey(ctx.Pull.BaseRepo), ctx.Pull.Num, DefaultWorkspace, cmd.Name, metadata)
	} else {
		unlockFn, err = w.WorkingDirLocker.TryLock(WorkingDirectoryRepoKey(ctx.Pull.BaseRepo), ctx.Pull.Num, DefaultWorkspace, DefaultRepoRelDir, "", cmd.Name, metadata)
	}
	if err != nil {
		return err
	}
	ctx.Log.Debug("got workspace lock")
	defer unlockFn()

	repoDir, err := w.WorkingDir.Clone(ctx.Log, ctx.HeadRepo, ctx.Pull, DefaultWorkspace)
	if err != nil {
		return err
	}

	var escapedArgs []string
	if cmd != nil {
		escapedArgs = escapeArgs(cmd.Flags)
	}

	err = w.runHooks(
		models.WorkflowHookCommandContext{
			BaseRepo:           ctx.Pull.BaseRepo,
			HeadRepo:           ctx.HeadRepo,
			Log:                ctx.Log,
			Pull:               ctx.Pull,
			User:               ctx.User,
			Verbose:            false,
			EscapedCommentArgs: escapedArgs,
			CommandName:        cmd.Name.String(),
			CommandHasErrors:   ctx.CommandHasErrors,
			API:                ctx.API,
			ProjectName:        cmd.ProjectName,
			SuppressJobOutput:  ctx.SuppressJobOutput,
		},
		postWorkflowHooks, repoDir, ctx.SuppressVCSStatus)

	if err != nil {
		ctx.Log.Err("Error running post-workflow hooks %s.", err)
		return err
	}

	return nil
}

func (w *DefaultPostWorkflowHooksCommandRunner) RunPostHooksForProject(pctx command.ProjectContext, commandHasErrors bool) error {
	postWorkflowHooks := make([]*valid.WorkflowHook, 0)
	for _, repo := range w.GlobalCfg.Repos {
		if repo.IDMatches(pctx.Pull.BaseRepo.ID()) && repo.BranchMatches(pctx.Pull.BaseBranch) {
			for _, hook := range repo.PostWorkflowHooks {
				if hook.RunsPerProject() {
					postWorkflowHooks = append(postWorkflowHooks, hook)
				}
			}
		}
	}
	if len(postWorkflowHooks) == 0 {
		return nil
	}

	unlockFn, err := w.WorkingDirLocker.TryLock(pctx.Pull.BaseRepo.FullName, pctx.Pull.Num, DefaultWorkspace, DefaultRepoRelDir, pctx.ProjectName, pctx.CommandName, WorkingDirLockMetadataForPull(pctx.Pull))
	if err != nil {
		return err
	}
	defer unlockFn()

	repoDir, err := w.WorkingDir.Clone(pctx.Log, pctx.HeadRepo, pctx.Pull, DefaultWorkspace)
	if err != nil {
		return err
	}

	err = w.runHooks(
		models.WorkflowHookCommandContext{
			BaseRepo:           pctx.Pull.BaseRepo,
			HeadRepo:           pctx.HeadRepo,
			Log:                pctx.Log,
			Pull:               pctx.Pull,
			User:               pctx.User,
			Verbose:            false,
			EscapedCommentArgs: pctx.EscapedCommentArgs,
			CommandName:        pctx.CommandName.String(),
			CommandHasErrors:   commandHasErrors,
			API:                pctx.API,
			ProjectName:        pctx.ProjectName,
			RepoRelDir:         pctx.RepoRelDir,
			Workspace:          pctx.Workspace,
			SuppressJobOutput:  pctx.SuppressJobOutput,
		},
		postWorkflowHooks, repoDir, pctx.SuppressVCSStatus)

	if err != nil {
		pctx.Log.Err("Error running project-scoped post-workflow hooks: %s", err)
		return err
	}
	return nil
}

func (w *DefaultPostWorkflowHooksCommandRunner) runHooks(
	ctx models.WorkflowHookCommandContext,
	postWorkflowHooks []*valid.WorkflowHook,
	repoDir string,
	suppressVCSStatus bool,
) error {

	for i, hook := range postWorkflowHooks {
		ctx.HookDescription = hook.StepDescription
		if ctx.HookDescription == "" {
			ctx.HookDescription = fmt.Sprintf("Post workflow hook #%d", i)
		}

		ctx.HookStepName = fmt.Sprintf("post %s #%d", ctx.CommandName, i)

		ctx.Log.Debug("Processing post workflow hook '%s', Command '%s', Target commands [%s]",
			ctx.HookDescription, ctx.CommandName, hook.Commands)
		if !hook.MatchesCommand(ctx.CommandName) {
			ctx.Log.Debug("Skipping post workflow hook '%s' as command '%s' is not in Commands [%s]",
				ctx.HookDescription, ctx.CommandName, hook.Commands)
			continue
		}

		ctx.Log.Debug("Running post workflow hook: '%s'", ctx.HookDescription)
		ctx.HookID = uuid.NewString()
		shell := hook.Shell
		if shell == "" {
			ctx.Log.Debug("Setting shell to default: '%s'", shell)
			shell = "sh"
		}
		shellArgs := hook.ShellArgs
		if shellArgs == "" {
			ctx.Log.Debug("Setting shellArgs to default: '%s'", shellArgs)
			shellArgs = "-c"
		}
		url, err := w.Router.GenerateProjectWorkflowHookURL(ctx.HookID)
		if err != nil && !ctx.API {
			return err
		}

		if !suppressVCSStatus {
			if err := w.CommitStatusUpdater.UpdatePostWorkflowHook(ctx.Log, ctx.Pull, models.PendingCommitStatus, ctx.HookDescription, "", url); err != nil {
				ctx.Log.Warn("unable to update post workflow hook status: %s", err)
			}
		}

		_, runtimeDesc, err := w.PostWorkflowHookRunner.Run(ctx, hook.RunCommand, shell, shellArgs, repoDir)

		if err != nil {
			if !suppressVCSStatus {
				if err := w.CommitStatusUpdater.UpdatePostWorkflowHook(ctx.Log, ctx.Pull, models.FailedCommitStatus, ctx.HookDescription, runtimeDesc, url); err != nil {
					ctx.Log.Warn("unable to update post workflow hook status: %s", err)
				}
			}
			return err
		}

		if !suppressVCSStatus {
			if err := w.CommitStatusUpdater.UpdatePostWorkflowHook(ctx.Log, ctx.Pull, models.SuccessCommitStatus, ctx.HookDescription, runtimeDesc, url); err != nil {
				ctx.Log.Warn("unable to update post workflow hook status: %s", err)
			}
		}
	}

	ctx.Log.Info("Post-workflow hooks completed")

	return nil
}
