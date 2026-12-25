// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package events_test

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	. "github.com/petergtz/pegomock/v4"
	"github.com/runatlantis/atlantis/server/core/config"
	"github.com/runatlantis/atlantis/server/core/config/valid"
	runtime_mocks "github.com/runatlantis/atlantis/server/core/runtime/mocks"
	"github.com/runatlantis/atlantis/server/events"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/mocks"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/events/models/testdata"
	vcsmocks "github.com/runatlantis/atlantis/server/events/vcs/mocks"
	"github.com/runatlantis/atlantis/server/logging"
	. "github.com/runatlantis/atlantis/testing"
)

var preWh events.DefaultPreWorkflowHooksCommandRunner
var preWhWorkingDir *mocks.MockWorkingDir
var preWhWorkingDirLocker *mocks.MockWorkingDirLocker
var whPreWorkflowHookRunner *runtime_mocks.MockPreWorkflowHookRunner
var preCommitStatusUpdater *mocks.MockCommitStatusUpdater

func preWorkflowHooksSetup(t *testing.T) {
	RegisterMockTestingT(t)
	vcsClient := vcsmocks.NewMockClient()
	preWhWorkingDir = mocks.NewMockWorkingDir()
	preWhWorkingDirLocker = mocks.NewMockWorkingDirLocker()
	whPreWorkflowHookRunner = runtime_mocks.NewMockPreWorkflowHookRunner()
	preCommitStatusUpdater = mocks.NewMockCommitStatusUpdater()
	preWorkflowHookURLGenerator := mocks.NewMockPreWorkflowHookURLGenerator()

	preWh = events.DefaultPreWorkflowHooksCommandRunner{
		VCSClient:             vcsClient,
		WorkingDirLocker:      preWhWorkingDirLocker,
		WorkingDir:            preWhWorkingDir,
		PreWorkflowHookRunner: whPreWorkflowHookRunner,
		CommitStatusUpdater:   preCommitStatusUpdater,
		Router:                preWorkflowHookURLGenerator,
	}
}

func newBool(b bool) *bool {
	return &b
}

func TestRunPreHooks_Clone(t *testing.T) {

	log := logging.NewNoopLogger(t)

	var newPull = testdata.Pull
	newPull.BaseRepo = testdata.GithubRepo

	ctx := &command.Context{
		Pull:     newPull,
		HeadRepo: testdata.GithubRepo,
		User:     testdata.User,
		Log:      log,
	}

	defaultShell := "sh"
	defaultShellArgs := "-c"

	testHook := valid.WorkflowHook{
		StepName:   "test",
		RunCommand: "some command",
	}

	testHookWithShell := valid.WorkflowHook{
		StepName:   "test1",
		RunCommand: "echo test1",
		Shell:      "bash",
	}

	testHookWithShellArgs := valid.WorkflowHook{
		StepName:   "test2",
		RunCommand: "echo test2",
		ShellArgs:  "-ce",
	}

	testHookWithShellandShellArgs := valid.WorkflowHook{
		StepName:   "test3",
		RunCommand: "echo test3",
		Shell:      "bash",
		ShellArgs:  "-ce",
	}

	testHookWithPlanCommand := valid.WorkflowHook{
		StepName:   "test4",
		RunCommand: "echo test4",
		Commands:   "plan",
	}

	testHookWithPlanApplyCommands := valid.WorkflowHook{
		StepName:   "test5",
		RunCommand: "echo test5",
		Commands:   "plan, apply",
	}

	repoDir := "path/to/repo"
	result := "some result"
	runtimeDesc := ""

	pCtx := models.WorkflowHookCommandContext{
		BaseRepo:    testdata.GithubRepo,
		HeadRepo:    testdata.GithubRepo,
		Pull:        newPull,
		Log:         log,
		User:        testdata.User,
		Verbose:     false,
		CommandName: "plan",
	}

	planCmd := &events.CommentCommand{
		Name: command.Plan,
	}

	applyCmd := &events.CommentCommand{
		Name: command.Apply,
	}

	t.Run("success hooks in cfg", func(t *testing.T) {
		preWorkflowHooksSetup(t)

		var unlockCalled = newBool(false)
		unlockFn := func() {
			unlockCalled = newBool(true)
		}

		globalCfg := valid.GlobalCfg{
			Repos: []valid.Repo{
				{
					ID: testdata.GithubRepo.ID(),
					PreWorkflowHooks: []*valid.WorkflowHook{
						&testHook,
					},
				},
			},
		}

		preWh.GlobalCfg = globalCfg

		When(preWhWorkingDirLocker.TryLock(testdata.GithubRepo.FullName, newPull.Num, events.DefaultWorkspace,
			events.DefaultRepoRelDir, "", command.Plan, events.WorkingDirLockMetadataForPull(newPull))).ThenReturn(unlockFn, nil)
		When(preWhWorkingDir.Clone(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(newPull),
			Eq(events.DefaultWorkspace))).ThenReturn(repoDir, nil)
		When(whPreWorkflowHookRunner.Run(Any[models.WorkflowHookCommandContext](), Eq(testHook.RunCommand),
			Any[string](), Any[string](), Eq(repoDir))).ThenReturn(result, runtimeDesc, nil)

		err := preWh.RunPreHooks(ctx, planCmd)

		Ok(t, err)
		whPreWorkflowHookRunner.VerifyWasCalledOnce().Run(Any[models.WorkflowHookCommandContext](),
			Eq(testHook.RunCommand), Eq(defaultShell), Eq(defaultShellArgs), Eq(repoDir))
		Assert(t, *unlockCalled == true, "unlock function called")
	})

	t.Run("success hooks not in cfg", func(t *testing.T) {
		preWorkflowHooksSetup(t)
		globalCfg := valid.GlobalCfg{
			Repos: []valid.Repo{
				// one with hooks but mismatched id
				{
					ID: "id1",
					PreWorkflowHooks: []*valid.WorkflowHook{
						&testHook,
					},
				},
				// one with the correct id but no hooks
				{
					ID:               testdata.GithubRepo.ID(),
					PreWorkflowHooks: []*valid.WorkflowHook{},
				},
			},
		}

		preWh.GlobalCfg = globalCfg

		err := preWh.RunPreHooks(ctx, planCmd)

		Ok(t, err)

		whPreWorkflowHookRunner.VerifyWasCalled(Never()).Run(Any[models.WorkflowHookCommandContext](), Eq(testHook.RunCommand),
			Eq(defaultShell), Eq(defaultShellArgs), Eq(repoDir))
		preWhWorkingDirLocker.VerifyWasCalled(Never()).TryLock(testdata.GithubRepo.FullName, newPull.Num, events.DefaultWorkspace, "", "", command.Plan, events.WorkingDirLockMetadataForPull(newPull))
		preWhWorkingDir.VerifyWasCalled(Never()).Clone(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(newPull),
			Eq(events.DefaultWorkspace))
	})

	t.Run("error locking work dir", func(t *testing.T) {
		preWorkflowHooksSetup(t)

		globalCfg := valid.GlobalCfg{
			Repos: []valid.Repo{
				{
					ID: testdata.GithubRepo.ID(),
					PreWorkflowHooks: []*valid.WorkflowHook{
						&testHook,
					},
				},
			},
		}

		preWh.GlobalCfg = globalCfg

		When(preWhWorkingDirLocker.TryLock(testdata.GithubRepo.FullName, newPull.Num, events.DefaultWorkspace,
			events.DefaultRepoRelDir, "", command.Plan, events.WorkingDirLockMetadataForPull(newPull))).ThenReturn(func() {}, errors.New("some error"))

		err := preWh.RunPreHooks(ctx, planCmd)

		Assert(t, err != nil, "error not nil")
		preWhWorkingDir.VerifyWasCalled(Never()).Clone(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(newPull),
			Eq(events.DefaultWorkspace))
		whPreWorkflowHookRunner.VerifyWasCalled(Never()).Run(Any[models.WorkflowHookCommandContext](), Eq(testHook.RunCommand),
			Eq(defaultShell), Eq(defaultShellArgs), Eq(repoDir))
	})

	t.Run("error cloning", func(t *testing.T) {
		preWorkflowHooksSetup(t)

		var unlockCalled = newBool(false)
		unlockFn := func() {
			unlockCalled = newBool(true)
		}

		globalCfg := valid.GlobalCfg{
			Repos: []valid.Repo{
				{
					ID: testdata.GithubRepo.ID(),
					PreWorkflowHooks: []*valid.WorkflowHook{
						&testHook,
					},
				},
			},
		}

		preWh.GlobalCfg = globalCfg

		When(preWhWorkingDirLocker.TryLock(testdata.GithubRepo.FullName, newPull.Num, events.DefaultWorkspace,
			events.DefaultRepoRelDir, "", command.Plan, events.WorkingDirLockMetadataForPull(newPull))).ThenReturn(unlockFn, nil)
		When(preWhWorkingDir.Clone(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(newPull),
			Eq(events.DefaultWorkspace))).ThenReturn(repoDir, errors.New("some error"))

		err := preWh.RunPreHooks(ctx, planCmd)

		Assert(t, err != nil, "error not nil")

		whPreWorkflowHookRunner.VerifyWasCalled(Never()).Run(Any[models.WorkflowHookCommandContext](), Eq(testHook.RunCommand),
			Eq(defaultShell), Eq(defaultShellArgs), Eq(repoDir))
		Assert(t, *unlockCalled == true, "unlock function called")
	})

	t.Run("error running pre hook", func(t *testing.T) {
		preWorkflowHooksSetup(t)

		var unlockCalled = newBool(false)
		unlockFn := func() {
			unlockCalled = newBool(true)
		}

		globalCfg := valid.GlobalCfg{
			Repos: []valid.Repo{
				{
					ID: testdata.GithubRepo.ID(),
					PreWorkflowHooks: []*valid.WorkflowHook{
						&testHook,
					},
				},
			},
		}

		preWh.GlobalCfg = globalCfg

		When(preWhWorkingDirLocker.TryLock(testdata.GithubRepo.FullName, newPull.Num, events.DefaultWorkspace,
			events.DefaultRepoRelDir, "", command.Plan, events.WorkingDirLockMetadataForPull(newPull))).ThenReturn(unlockFn, nil)
		When(preWhWorkingDir.Clone(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(newPull),
			Eq(events.DefaultWorkspace))).ThenReturn(repoDir, nil)
		When(whPreWorkflowHookRunner.Run(Any[models.WorkflowHookCommandContext](), Eq(testHook.RunCommand),
			Any[string](), Any[string](), Eq(repoDir))).ThenReturn(result, runtimeDesc, errors.New("some error"))

		err := preWh.RunPreHooks(ctx, planCmd)

		Assert(t, err != nil, "error not nil")
		Assert(t, *unlockCalled == true, "unlock function called")
	})

	t.Run("comment args and projectname passed to webhooks", func(t *testing.T) {
		preWorkflowHooksSetup(t)

		var unlockCalled = newBool(false)
		unlockFn := func() {
			unlockCalled = newBool(true)
		}

		globalCfg := valid.GlobalCfg{
			Repos: []valid.Repo{
				{
					ID: testdata.GithubRepo.ID(),
					PreWorkflowHooks: []*valid.WorkflowHook{
						&testHook,
					},
				},
			},
		}

		planCmd := &events.CommentCommand{
			Name:        command.Plan,
			Flags:       []string{"comment", "args"},
			ProjectName: "*",
		}

		expectedCtx := pCtx
		expectedCtx.HookDescription = "Pre workflow hook #0"
		expectedCtx.HookStepName = "pre plan #0"
		expectedCtx.EscapedCommentArgs = []string{"\\c\\o\\m\\m\\e\\n\\t", "\\a\\r\\g\\s"}
		expectedCtx.ProjectName = "*"

		preWh.GlobalCfg = globalCfg

		When(preWhWorkingDirLocker.TryLock(testdata.GithubRepo.FullName, newPull.Num, events.DefaultWorkspace,
			events.DefaultRepoRelDir, "", command.Plan, events.WorkingDirLockMetadataForPull(newPull))).ThenReturn(unlockFn, nil)
		When(preWhWorkingDir.Clone(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(newPull),
			Eq(events.DefaultWorkspace))).ThenReturn(repoDir, nil)
		When(whPreWorkflowHookRunner.Run(
			ArgThat[models.WorkflowHookCommandContext](WorkflowHookCommandContextMatcher{expected: expectedCtx}),
			Eq(testHook.RunCommand),
			Any[string](),
			Any[string](),
			Eq(repoDir),
		)).ThenReturn(result, runtimeDesc, nil)

		err := preWh.RunPreHooks(ctx, planCmd)

		Ok(t, err)
		whPreWorkflowHookRunner.VerifyWasCalledOnce().Run(
			ArgThat[models.WorkflowHookCommandContext](WorkflowHookCommandContextMatcher{expected: expectedCtx}),
			Eq(testHook.RunCommand),
			Eq(defaultShell),
			Eq(defaultShellArgs),
			Eq(repoDir))
		Assert(t, *unlockCalled == true, "unlock function called")
	})

	t.Run("shell passed to webhooks", func(t *testing.T) {
		preWorkflowHooksSetup(t)

		var unlockCalled = newBool(false)
		unlockFn := func() {
			unlockCalled = newBool(true)
		}

		globalCfg := valid.GlobalCfg{
			Repos: []valid.Repo{
				{
					ID: testdata.GithubRepo.ID(),
					PreWorkflowHooks: []*valid.WorkflowHook{
						&testHookWithShell,
					},
				},
			},
		}

		preWh.GlobalCfg = globalCfg

		When(preWhWorkingDirLocker.TryLock(testdata.GithubRepo.FullName, newPull.Num, events.DefaultWorkspace,
			events.DefaultRepoRelDir, "", command.Plan, events.WorkingDirLockMetadataForPull(newPull))).ThenReturn(unlockFn, nil)
		When(preWhWorkingDir.Clone(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(newPull),
			Eq(events.DefaultWorkspace))).ThenReturn(repoDir, nil)
		When(whPreWorkflowHookRunner.Run(Any[models.WorkflowHookCommandContext](), Eq(testHookWithShell.RunCommand),
			Any[string](), Any[string](), Eq(repoDir))).ThenReturn(result, runtimeDesc, nil)

		err := preWh.RunPreHooks(ctx, planCmd)

		Ok(t, err)
		whPreWorkflowHookRunner.VerifyWasCalledOnce().Run(Any[models.WorkflowHookCommandContext](),
			Eq(testHookWithShell.RunCommand), Eq(testHookWithShell.Shell), Eq(defaultShellArgs), Eq(repoDir))
		Assert(t, *unlockCalled == true, "unlock function called")
	})

	t.Run("shellArgs passed to webhooks", func(t *testing.T) {
		preWorkflowHooksSetup(t)

		var unlockCalled = newBool(false)
		unlockFn := func() {
			unlockCalled = newBool(true)
		}

		globalCfg := valid.GlobalCfg{
			Repos: []valid.Repo{
				{
					ID: testdata.GithubRepo.ID(),
					PreWorkflowHooks: []*valid.WorkflowHook{
						&testHookWithShellArgs,
					},
				},
			},
		}

		preWh.GlobalCfg = globalCfg

		When(preWhWorkingDirLocker.TryLock(testdata.GithubRepo.FullName, newPull.Num, events.DefaultWorkspace,
			events.DefaultRepoRelDir, "", command.Plan, events.WorkingDirLockMetadataForPull(newPull))).ThenReturn(unlockFn, nil)
		When(preWhWorkingDir.Clone(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(newPull),
			Eq(events.DefaultWorkspace))).ThenReturn(repoDir, nil)
		When(whPreWorkflowHookRunner.Run(Any[models.WorkflowHookCommandContext](), Eq(testHook.RunCommand),
			Any[string](), Any[string](), Eq(repoDir))).ThenReturn(result, runtimeDesc, nil)

		err := preWh.RunPreHooks(ctx, planCmd)

		Ok(t, err)
		whPreWorkflowHookRunner.VerifyWasCalledOnce().Run(Any[models.WorkflowHookCommandContext](),
			Eq(testHookWithShellArgs.RunCommand), Eq(defaultShell), Eq(testHookWithShellArgs.ShellArgs), Eq(repoDir))
		Assert(t, *unlockCalled == true, "unlock function called")
	})

	t.Run("Shell and ShellArgs passed to webhooks", func(t *testing.T) {
		preWorkflowHooksSetup(t)

		var unlockCalled = newBool(false)
		unlockFn := func() {
			unlockCalled = newBool(true)
		}

		globalCfg := valid.GlobalCfg{
			Repos: []valid.Repo{
				{
					ID: testdata.GithubRepo.ID(),
					PreWorkflowHooks: []*valid.WorkflowHook{
						&testHookWithShellandShellArgs,
					},
				},
			},
		}

		preWh.GlobalCfg = globalCfg

		When(preWhWorkingDirLocker.TryLock(testdata.GithubRepo.FullName, newPull.Num, events.DefaultWorkspace,
			events.DefaultRepoRelDir, "", command.Plan, events.WorkingDirLockMetadataForPull(newPull))).ThenReturn(unlockFn, nil)
		When(preWhWorkingDir.Clone(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(newPull),
			Eq(events.DefaultWorkspace))).ThenReturn(repoDir, nil)
		When(whPreWorkflowHookRunner.Run(Any[models.WorkflowHookCommandContext](), Eq(testHookWithShellandShellArgs.RunCommand),
			Any[string](), Any[string](), Eq(repoDir))).ThenReturn(result, runtimeDesc, nil)

		err := preWh.RunPreHooks(ctx, planCmd)

		Ok(t, err)
		whPreWorkflowHookRunner.VerifyWasCalledOnce().Run(Any[models.WorkflowHookCommandContext](),
			Eq(testHookWithShellandShellArgs.RunCommand), Eq(testHookWithShellandShellArgs.Shell),
			Eq(testHookWithShellandShellArgs.ShellArgs), Eq(repoDir))
		Assert(t, *unlockCalled == true, "unlock function called")
	})

	t.Run("Commands 'plan' set on webhook and plan command", func(t *testing.T) {
		preWorkflowHooksSetup(t)

		var unlockCalled = newBool(false)
		unlockFn := func() {
			unlockCalled = newBool(true)
		}

		globalCfg := valid.GlobalCfg{
			Repos: []valid.Repo{
				{
					ID: testdata.GithubRepo.ID(),
					PreWorkflowHooks: []*valid.WorkflowHook{
						&testHookWithPlanCommand,
					},
				},
			},
		}

		preWh.GlobalCfg = globalCfg

		When(preWhWorkingDirLocker.TryLock(testdata.GithubRepo.FullName, newPull.Num, events.DefaultWorkspace,
			events.DefaultRepoRelDir, "", command.Plan, events.WorkingDirLockMetadataForPull(newPull))).ThenReturn(unlockFn, nil)
		When(preWhWorkingDir.Clone(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(newPull),
			Eq(events.DefaultWorkspace))).ThenReturn(repoDir, nil)
		When(whPreWorkflowHookRunner.Run(Any[models.WorkflowHookCommandContext](), Eq(testHookWithPlanCommand.RunCommand),
			Any[string](), Any[string](), Eq(repoDir))).ThenReturn(result, runtimeDesc, nil)

		err := preWh.RunPreHooks(ctx, planCmd)

		Ok(t, err)
		whPreWorkflowHookRunner.VerifyWasCalledOnce().Run(Any[models.WorkflowHookCommandContext](),
			Eq(testHookWithPlanCommand.RunCommand), Any[string](), Any[string](), Eq(repoDir))
		Assert(t, *unlockCalled == true, "unlock function called")
	})

	t.Run("Commands 'plan' set on webhook and non-plan command", func(t *testing.T) {
		preWorkflowHooksSetup(t)

		var unlockCalled = newBool(false)
		unlockFn := func() {
			unlockCalled = newBool(true)
		}

		globalCfg := valid.GlobalCfg{
			Repos: []valid.Repo{
				{
					ID: testdata.GithubRepo.ID(),
					PreWorkflowHooks: []*valid.WorkflowHook{
						&testHookWithPlanCommand,
					},
				},
			},
		}

		preWh.GlobalCfg = globalCfg

		When(preWhWorkingDirLocker.TryLock(testdata.GithubRepo.FullName, newPull.Num, events.DefaultWorkspace,
			events.DefaultRepoRelDir, "", command.Apply, events.WorkingDirLockMetadataForPull(newPull))).ThenReturn(unlockFn, nil)
		When(preWhWorkingDir.Clone(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(newPull),
			Eq(events.DefaultWorkspace))).ThenReturn(repoDir, nil)
		When(whPreWorkflowHookRunner.Run(Any[models.WorkflowHookCommandContext](), Eq(testHookWithPlanCommand.RunCommand),
			Any[string](), Any[string](), Eq(repoDir))).ThenReturn(result, runtimeDesc, nil)

		err := preWh.RunPreHooks(ctx, applyCmd)

		Ok(t, err)
		whPreWorkflowHookRunner.VerifyWasCalled(Never()).Run(Any[models.WorkflowHookCommandContext](),
			Eq(testHookWithPlanCommand.RunCommand), Any[string](), Any[string](), Eq(repoDir))
		Assert(t, *unlockCalled == true, "unlock function called")
	})

	t.Run("Commands 'plan, apply' set on webhook and plan command", func(t *testing.T) {
		preWorkflowHooksSetup(t)

		var unlockCalled = newBool(false)
		unlockFn := func() {
			unlockCalled = newBool(true)
		}

		globalCfg := valid.GlobalCfg{
			Repos: []valid.Repo{
				{
					ID: testdata.GithubRepo.ID(),
					PreWorkflowHooks: []*valid.WorkflowHook{
						&testHookWithPlanApplyCommands,
					},
				},
			},
		}

		preWh.GlobalCfg = globalCfg

		When(preWhWorkingDirLocker.TryLock(testdata.GithubRepo.FullName, newPull.Num, events.DefaultWorkspace,
			events.DefaultRepoRelDir, "", command.Plan, events.WorkingDirLockMetadataForPull(newPull))).ThenReturn(unlockFn, nil)
		When(preWhWorkingDir.Clone(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(newPull),
			Eq(events.DefaultWorkspace))).ThenReturn(repoDir, nil)
		When(whPreWorkflowHookRunner.Run(Any[models.WorkflowHookCommandContext](), Eq(testHookWithPlanApplyCommands.RunCommand),
			Any[string](), Any[string](), Eq(repoDir))).ThenReturn(result, runtimeDesc, nil)

		err := preWh.RunPreHooks(ctx, planCmd)

		Ok(t, err)
		whPreWorkflowHookRunner.VerifyWasCalledOnce().Run(Any[models.WorkflowHookCommandContext](),
			Eq(testHookWithPlanApplyCommands.RunCommand), Any[string](), Any[string](), Eq(repoDir))
		Assert(t, *unlockCalled == true, "unlock function called")
	})
}

func TestRunPreHooks_MultipleMatchingRepos(t *testing.T) {
	repoID := testdata.GithubRepo.ID()
	defaultHook := &valid.WorkflowHook{RunCommand: "echo default"}
	repoHook := &valid.WorkflowHook{RunCommand: "echo repo"}
	extraHook := &valid.WorkflowHook{RunCommand: "echo extra"}

	cases := []struct {
		description string
		repos       []valid.Repo
		expRun      []string
	}{
		{
			description: "later matching repo overrides hooks of earlier matching repo",
			repos: []valid.Repo{
				{IDRegex: regexp.MustCompile(".*"), PreWorkflowHooks: []*valid.WorkflowHook{defaultHook}},
				{ID: repoID, PreWorkflowHooks: []*valid.WorkflowHook{repoHook}},
			},
			expRun: []string{repoHook.RunCommand},
		},
		{
			description: "later matching regex repo overrides hooks of catch-all repo",
			repos: []valid.Repo{
				{IDRegex: regexp.MustCompile(".*"), PreWorkflowHooks: []*valid.WorkflowHook{defaultHook}},
				{IDRegex: regexp.MustCompile(".*atlantis"), PreWorkflowHooks: []*valid.WorkflowHook{repoHook}},
			},
			expRun: []string{repoHook.RunCommand},
		},
		{
			description: "last of several matching repos wins",
			repos: []valid.Repo{
				{IDRegex: regexp.MustCompile(".*"), PreWorkflowHooks: []*valid.WorkflowHook{defaultHook}},
				{IDRegex: regexp.MustCompile("github.com/.*"), PreWorkflowHooks: []*valid.WorkflowHook{repoHook}},
				{ID: repoID, PreWorkflowHooks: []*valid.WorkflowHook{extraHook}},
			},
			expRun: []string{extraHook.RunCommand},
		},
		{
			description: "all hooks of the overriding repo run in order",
			repos: []valid.Repo{
				{IDRegex: regexp.MustCompile(".*"), PreWorkflowHooks: []*valid.WorkflowHook{defaultHook}},
				{ID: repoID, PreWorkflowHooks: []*valid.WorkflowHook{repoHook, extraHook}},
			},
			expRun: []string{repoHook.RunCommand, extraHook.RunCommand},
		},
		{
			description: "last match wins regardless of match specificity",
			repos: []valid.Repo{
				{ID: repoID, PreWorkflowHooks: []*valid.WorkflowHook{repoHook}},
				{IDRegex: regexp.MustCompile(".*"), PreWorkflowHooks: []*valid.WorkflowHook{defaultHook}},
			},
			expRun: []string{defaultHook.RunCommand},
		},
		{
			description: "later matching repo without hooks inherits hooks of earlier matching repo",
			repos: []valid.Repo{
				{IDRegex: regexp.MustCompile(".*"), PreWorkflowHooks: []*valid.WorkflowHook{defaultHook}},
				{ID: repoID, ApplyRequirements: []string{valid.ApprovedCommandReq}},
			},
			expRun: []string{defaultHook.RunCommand},
		},
		{
			description: "later matching repo with empty hooks disables hooks of earlier matching repo",
			repos: []valid.Repo{
				{IDRegex: regexp.MustCompile(".*"), PreWorkflowHooks: []*valid.WorkflowHook{defaultHook}},
				{ID: repoID, PreWorkflowHooks: []*valid.WorkflowHook{}},
			},
		},
		{
			description: "later matching repo with hooks overrides earlier empty hooks",
			repos: []valid.Repo{
				{IDRegex: regexp.MustCompile(".*"), PreWorkflowHooks: []*valid.WorkflowHook{defaultHook}},
				{IDRegex: regexp.MustCompile("github.com/.*"), PreWorkflowHooks: []*valid.WorkflowHook{}},
				{ID: repoID, PreWorkflowHooks: []*valid.WorkflowHook{repoHook}},
			},
			expRun: []string{repoHook.RunCommand},
		},
		{
			description: "later non-matching repo does not override hooks",
			repos: []valid.Repo{
				{IDRegex: regexp.MustCompile(".*"), PreWorkflowHooks: []*valid.WorkflowHook{defaultHook}},
				{ID: "github.com/runatlantis/other", PreWorkflowHooks: []*valid.WorkflowHook{repoHook}},
			},
			expRun: []string{defaultHook.RunCommand},
		},
		{
			description: "later non-matching repo with empty hooks does not disable hooks",
			repos: []valid.Repo{
				{IDRegex: regexp.MustCompile(".*"), PreWorkflowHooks: []*valid.WorkflowHook{defaultHook}},
				{ID: "github.com/runatlantis/other", PreWorkflowHooks: []*valid.WorkflowHook{}},
			},
			expRun: []string{defaultHook.RunCommand},
		},
		{
			description: "no hooks run when no matching repo defines hooks",
			repos: []valid.Repo{
				{IDRegex: regexp.MustCompile(".*")},
				{ID: "github.com/runatlantis/other", PreWorkflowHooks: []*valid.WorkflowHook{repoHook}},
			},
		},
	}

	for _, c := range cases {
		t.Run(c.description, func(t *testing.T) {
			ran, hasHooks := runPreHooksCapturingCommands(t, valid.GlobalCfg{Repos: c.repos})
			Equals(t, c.expRun, ran)
			Equals(t, len(c.expRun) > 0, hasHooks)
		})
	}
}

func TestRunPreHooks_ParsedRepoConfig(t *testing.T) {
	cases := []struct {
		description string
		repoCfg     string
		expRun      []string
	}{
		{
			description: "later matching repo overrides hooks",
			repoCfg: `
repos:
- id: /.*/
  pre_workflow_hooks:
  - run: echo 'running default flow...'
  apply_requirements: [approved, mergeable, undiverged]
  allowed_overrides: [workflow]
  allow_custom_workflows: true
- id: /.*atlantis/
  pre_workflow_hooks:
  - run: echo 'running atlantis flow'
`,
			expRun: []string{"echo 'running atlantis flow'"},
		},
		{
			description: "later matching repo with empty hooks disables hooks",
			repoCfg: `
repos:
- id: /.*/
  pre_workflow_hooks:
  - run: echo 'running default flow...'
- id: /.*atlantis/
  pre_workflow_hooks: []
`,
		},
		{
			description: "later matching repo with null hooks inherits hooks",
			repoCfg: `
repos:
- id: /.*/
  pre_workflow_hooks:
  - run: echo 'running default flow...'
- id: /.*atlantis/
  pre_workflow_hooks:
`,
			expRun: []string{"echo 'running default flow...'"},
		},
	}

	for _, c := range cases {
		t.Run(c.description, func(t *testing.T) {
			cfgPath := filepath.Join(t.TempDir(), "repos.yaml")
			Ok(t, os.WriteFile(cfgPath, []byte(c.repoCfg), 0600))
			globalCfg, err := (&config.ParserValidator{}).ParseGlobalCfg(cfgPath, valid.NewGlobalCfgFromArgs(valid.GlobalCfgArgs{}))
			Ok(t, err)

			ran, hasHooks := runPreHooksCapturingCommands(t, globalCfg)
			Equals(t, c.expRun, ran)
			Equals(t, len(c.expRun) > 0, hasHooks)
		})
	}
}

func runPreHooksCapturingCommands(t *testing.T, globalCfg valid.GlobalCfg) ([]string, bool) {
	t.Helper()
	preWorkflowHooksSetup(t)
	preWh.GlobalCfg = globalCfg

	pull := testdata.Pull
	pull.BaseRepo = testdata.GithubRepo
	ctx := &command.Context{
		Pull:     pull,
		HeadRepo: testdata.GithubRepo,
		User:     testdata.User,
		Log:      logging.NewNoopLogger(t),
	}
	repoDir := "path/to/repo"
	When(preWhWorkingDirLocker.TryLock(testdata.GithubRepo.FullName, pull.Num, events.DefaultWorkspace,
		events.DefaultRepoRelDir, "", command.Plan, events.WorkingDirLockMetadataForPull(pull))).ThenReturn(func() {}, nil)
	When(preWhWorkingDir.Clone(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(pull),
		Eq(events.DefaultWorkspace))).ThenReturn(repoDir, nil)
	var ran []string
	When(whPreWorkflowHookRunner.Run(Any[models.WorkflowHookCommandContext](), Any[string](),
		Any[string](), Any[string](), Eq(repoDir))).Then(func(args []Param) ReturnValues {
		ran = append(ran, args[1].(string))
		return ReturnValues{"", "", nil}
	})

	Ok(t, preWh.RunPreHooks(ctx, &events.CommentCommand{Name: command.Plan}))
	return ran, preWh.HasPreWorkflowHooks(ctx)
}

func TestRunPreHooksSuppressesVCSStatus(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
	}{
		{name: "success"},
		{name: "failure", err: errors.New("hook failed")},
	} {
		t.Run(c.name, func(t *testing.T) {
			preWorkflowHooksSetup(t)
			log := logging.NewNoopLogger(t)
			var newPull = testdata.Pull
			newPull.BaseRepo = testdata.GithubRepo
			ctx := &command.Context{
				Pull:              newPull,
				HeadRepo:          testdata.GithubRepo,
				User:              testdata.User,
				Log:               log,
				SuppressVCSStatus: true,
				SuppressJobOutput: true,
			}
			planCmd := &events.CommentCommand{Name: command.Plan}
			hook := valid.WorkflowHook{RunCommand: "echo hook"}
			repoDir := "path/to/repo"
			preWh.GlobalCfg = valid.GlobalCfg{Repos: []valid.Repo{{
				ID:               testdata.GithubRepo.ID(),
				PreWorkflowHooks: []*valid.WorkflowHook{&hook},
			}}}
			When(preWhWorkingDirLocker.TryLock(testdata.GithubRepo.FullName, newPull.Num, events.DefaultWorkspace,
				events.DefaultRepoRelDir, "", command.Plan, events.WorkingDirLockMetadataForPull(newPull))).ThenReturn(func() {}, nil)
			When(preWhWorkingDir.Clone(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(newPull),
				Eq(events.DefaultWorkspace))).ThenReturn(repoDir, nil)
			var capturedHookCtx models.WorkflowHookCommandContext
			When(whPreWorkflowHookRunner.Run(Any[models.WorkflowHookCommandContext](), Eq(hook.RunCommand),
				Any[string](), Any[string](), Eq(repoDir))).Then(func(args []Param) ReturnValues {
				capturedHookCtx = args[0].(models.WorkflowHookCommandContext)
				return ReturnValues{"", "", c.err}
			})

			err := preWh.RunPreHooks(ctx, planCmd)
			if c.err != nil {
				ErrContains(t, c.err.Error(), err)
			} else {
				Ok(t, err)
			}
			whPreWorkflowHookRunner.VerifyWasCalledOnce().Run(Any[models.WorkflowHookCommandContext](), Eq(hook.RunCommand),
				Any[string](), Any[string](), Eq(repoDir))
			Assert(t, capturedHookCtx.SuppressJobOutput, "expected hook runtime context to suppress job output")
			preCommitStatusUpdater.VerifyWasCalled(Never()).UpdatePreWorkflowHook(Any[logging.SimpleLogging](),
				Any[models.PullRequest](), Any[models.CommitStatus](), Any[string](), Any[string](), Any[string]())
		})
	}
}

func TestRunPreHooks_MatchesExactCommands(t *testing.T) {
	for _, tc := range []struct {
		commands string
		name     command.Name
		want     bool
	}{
		{"", command.State, true},
		{"state_list", command.State, false},
		{"state_show", command.State, false},
		{"state_list,state_show", command.State, false},
		{"state_list", command.StateList, true},
		{"state_show", command.StateShow, true},
		{"state", command.StateList, false},
		{"plan, state_list , apply", command.StateList, true},
		{"plan, state , apply", command.State, true},
	} {
		t.Run(tc.commands+"/"+tc.name.String(), func(t *testing.T) {
			preWorkflowHooksSetup(t)
			pull := testdata.Pull
			pull.BaseRepo = testdata.GithubRepo
			ctx := &command.Context{Pull: pull, HeadRepo: testdata.GithubRepo, Log: logging.NewNoopLogger(t), SuppressVCSStatus: true}
			hook := &valid.WorkflowHook{RunCommand: "echo hook", Commands: tc.commands}
			preWh.GlobalCfg = valid.GlobalCfg{Repos: []valid.Repo{{ID: testdata.GithubRepo.ID(), PreWorkflowHooks: []*valid.WorkflowHook{hook}}}}
			When(preWhWorkingDirLocker.TryLock(Any[string](), Any[int](), Any[string](), Any[string](), Any[string](), Any[command.Name](), Any[events.WorkingDirLockMetadata]())).ThenReturn(func() {}, nil)
			When(preWhWorkingDirLocker.TryLockCheckout(pull.BaseRepo.FullName, pull.Num, events.DefaultWorkspace, tc.name, events.WorkingDirLockMetadataForPull(pull))).ThenReturn(func() {}, nil)
			When(preWhWorkingDir.Clone(Any[logging.SimpleLogging](), Any[models.Repo](), Any[models.PullRequest](), Any[string]())).ThenReturn("checkout", nil)
			When(whPreWorkflowHookRunner.Run(Any[models.WorkflowHookCommandContext](), Any[string](), Any[string](), Any[string](), Any[string]())).ThenReturn("", "", nil)
			Ok(t, preWh.RunPreHooks(ctx, &events.CommentCommand{Name: tc.name}))
			if tc.name.IsInspection() {
				preWhWorkingDirLocker.VerifyWasCalledOnce().TryLockCheckout(pull.BaseRepo.FullName, pull.Num, events.DefaultWorkspace, tc.name, events.WorkingDirLockMetadataForPull(pull))
			}
			if tc.want {
				whPreWorkflowHookRunner.VerifyWasCalledOnce().Run(Any[models.WorkflowHookCommandContext](), Eq("echo hook"), Any[string](), Any[string](), Eq("checkout"))
			} else {
				whPreWorkflowHookRunner.VerifyWasCalled(Never()).Run(Any[models.WorkflowHookCommandContext](), Any[string](), Any[string](), Any[string](), Any[string]())
			}
		})
	}
}
