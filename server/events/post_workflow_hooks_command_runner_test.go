// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package events_test

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"testing"

	"github.com/google/uuid"
	. "github.com/petergtz/pegomock/v4"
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

type WorkflowHookCommandContextMatcher struct {
	expected models.WorkflowHookCommandContext
}

func (m WorkflowHookCommandContextMatcher) Matches(param Param) bool {
	actual, ok := param.(models.WorkflowHookCommandContext)
	if !ok {
		return false
	}

	if err := uuid.Validate(actual.HookID); err != nil {
		return false
	}

	actual.HookID = ""
	m.expected.HookID = ""
	return reflect.DeepEqual(m.expected, actual)
}

func (m WorkflowHookCommandContextMatcher) String() string {
	return fmt.Sprintf("WorkflowHookCommandContex(%#v)", m.expected)
}

var postWh events.DefaultPostWorkflowHooksCommandRunner
var postWhWorkingDir *mocks.MockWorkingDir
var postWhWorkingDirLocker *mocks.MockWorkingDirLocker
var whPostWorkflowHookRunner *runtime_mocks.MockPostWorkflowHookRunner
var postCommitStatusUpdater *mocks.MockCommitStatusUpdater

func postWorkflowHooksSetup(t *testing.T) {
	RegisterMockTestingT(t)
	vcsClient := vcsmocks.NewMockClient()
	postWhWorkingDir = mocks.NewMockWorkingDir()
	postWhWorkingDirLocker = mocks.NewMockWorkingDirLocker()
	whPostWorkflowHookRunner = runtime_mocks.NewMockPostWorkflowHookRunner()
	postCommitStatusUpdater = mocks.NewMockCommitStatusUpdater()
	postWorkflowHookURLGenerator := mocks.NewMockPostWorkflowHookURLGenerator()

	postWh = events.DefaultPostWorkflowHooksCommandRunner{
		VCSClient:              vcsClient,
		WorkingDirLocker:       postWhWorkingDirLocker,
		WorkingDir:             postWhWorkingDir,
		PostWorkflowHookRunner: whPostWorkflowHookRunner,
		CommitStatusUpdater:    postCommitStatusUpdater,
		Router:                 postWorkflowHookURLGenerator,
	}
}

func TestRunPostHooks_Clone(t *testing.T) {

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
		HookID:      uuid.NewString(),
		CommandName: "plan",
	}

	planCmd := &events.CommentCommand{
		Name: command.Plan,
	}

	applyCmd := &events.CommentCommand{
		Name: command.Apply,
	}

	t.Run("success hooks in cfg", func(t *testing.T) {
		postWorkflowHooksSetup(t)

		unlockCalled := newBool(false)
		unlockFn := func() {
			unlockCalled = newBool(true)
		}

		globalCfg := valid.GlobalCfg{
			Repos: []valid.Repo{
				{
					ID: testdata.GithubRepo.ID(),
					PostWorkflowHooks: []*valid.WorkflowHook{
						&testHook,
					},
				},
			},
		}

		postWh.GlobalCfg = globalCfg

		When(postWhWorkingDirLocker.TryLock(testdata.GithubRepo.FullName, newPull.Num, events.DefaultWorkspace,
			events.DefaultRepoRelDir, "", command.Plan, events.WorkingDirLockMetadataForPull(newPull))).ThenReturn(unlockFn, nil)
		When(postWhWorkingDir.Clone(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(newPull),
			Eq(events.DefaultWorkspace))).ThenReturn(repoDir, nil)
		When(whPostWorkflowHookRunner.Run(Any[models.WorkflowHookCommandContext](), Eq(testHook.RunCommand), Any[string](),
			Any[string](), Eq(repoDir))).ThenReturn(result, runtimeDesc, nil)

		err := postWh.RunPostHooks(ctx, planCmd)

		Ok(t, err)
		whPostWorkflowHookRunner.VerifyWasCalledOnce().Run(Any[models.WorkflowHookCommandContext](),
			Eq(testHook.RunCommand), Eq(defaultShell), Eq(defaultShellArgs), Eq(repoDir))
		Assert(t, *unlockCalled == true, "unlock function called")
	})
	t.Run("success hooks in cfg, check context with failed command", func(t *testing.T) {
		postWorkflowHooksSetup(t)

		unlockCalled := newBool(false)
		unlockFn := func() {
			unlockCalled = newBool(true)
		}

		globalCfg := valid.GlobalCfg{
			Repos: []valid.Repo{
				{
					ID: testdata.GithubRepo.ID(),
					PostWorkflowHooks: []*valid.WorkflowHook{
						&testHook,
					},
				},
			},
		}

		postWh.GlobalCfg = globalCfg
		ctx.CommandHasErrors = true

		expectedCtx := pCtx
		expectedCtx.CommandHasErrors = true
		expectedCtx.HookStepName = "post plan #0"
		expectedCtx.HookDescription = "Post workflow hook #0"

		When(postWhWorkingDirLocker.TryLock(testdata.GithubRepo.FullName, newPull.Num, events.DefaultWorkspace,
			events.DefaultRepoRelDir, "", command.Plan, events.WorkingDirLockMetadataForPull(newPull))).ThenReturn(unlockFn, nil)
		When(postWhWorkingDir.Clone(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(newPull),
			Eq(events.DefaultWorkspace))).ThenReturn(repoDir, nil)
		When(whPostWorkflowHookRunner.Run(
			ArgThat[models.WorkflowHookCommandContext](WorkflowHookCommandContextMatcher{expected: expectedCtx}),
			Eq(testHook.RunCommand),
			Any[string](),
			Any[string](),
			Eq(repoDir),
		)).ThenReturn(result, runtimeDesc, nil)

		err := postWh.RunPostHooks(ctx, planCmd)

		Ok(t, err)
		whPostWorkflowHookRunner.VerifyWasCalledOnce().Run(
			ArgThat[models.WorkflowHookCommandContext](WorkflowHookCommandContextMatcher{expected: expectedCtx}),
			Eq(testHook.RunCommand),
			Eq(defaultShell),
			Eq(defaultShellArgs),
			Eq(repoDir))
		Assert(t, *unlockCalled == true, "unlock function called")
		ctx.CommandHasErrors = false
	})
	t.Run("success hooks not in cfg", func(t *testing.T) {
		postWorkflowHooksSetup(t)
		globalCfg := valid.GlobalCfg{
			Repos: []valid.Repo{
				// one with hooks but mismatched id
				{
					ID: "id1",
					PostWorkflowHooks: []*valid.WorkflowHook{
						&testHook,
					},
				},
				// one with the correct id but no hooks
				{
					ID:                testdata.GithubRepo.ID(),
					PostWorkflowHooks: []*valid.WorkflowHook{},
				},
			},
		}

		postWh.GlobalCfg = globalCfg

		err := postWh.RunPostHooks(ctx, planCmd)

		Ok(t, err)

		whPostWorkflowHookRunner.VerifyWasCalled(Never()).Run(Any[models.WorkflowHookCommandContext](),
			Eq(testHook.RunCommand), Eq(defaultShell), Eq(defaultShellArgs), Eq(repoDir))
		postWhWorkingDirLocker.VerifyWasCalled(Never()).TryLock(testdata.GithubRepo.FullName, newPull.Num, events.DefaultWorkspace, "path", "", command.Plan, events.WorkingDirLockMetadataForPull(newPull))
		postWhWorkingDir.VerifyWasCalled(Never()).Clone(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(newPull),
			Eq(events.DefaultWorkspace))
	})
	t.Run("error locking work dir", func(t *testing.T) {
		postWorkflowHooksSetup(t)

		globalCfg := valid.GlobalCfg{
			Repos: []valid.Repo{
				{
					ID: testdata.GithubRepo.ID(),
					PostWorkflowHooks: []*valid.WorkflowHook{
						&testHook,
					},
				},
			},
		}

		postWh.GlobalCfg = globalCfg

		When(postWhWorkingDirLocker.TryLock(testdata.GithubRepo.FullName, newPull.Num, events.DefaultWorkspace,
			events.DefaultRepoRelDir, "", command.Plan, events.WorkingDirLockMetadataForPull(newPull))).ThenReturn(func() {}, errors.New("some error"))

		err := postWh.RunPostHooks(ctx, planCmd)

		Assert(t, err != nil, "error not nil")
		postWhWorkingDir.VerifyWasCalled(Never()).Clone(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(newPull),
			Eq(events.DefaultWorkspace))
		whPostWorkflowHookRunner.VerifyWasCalled(Never()).Run(Any[models.WorkflowHookCommandContext](),
			Eq(testHook.RunCommand), Eq(defaultShell), Eq(defaultShellArgs), Eq(repoDir))
	})

	t.Run("error cloning", func(t *testing.T) {
		postWorkflowHooksSetup(t)

		unlockCalled := newBool(false)
		unlockFn := func() {
			unlockCalled = newBool(true)
		}

		globalCfg := valid.GlobalCfg{
			Repos: []valid.Repo{
				{
					ID: testdata.GithubRepo.ID(),
					PostWorkflowHooks: []*valid.WorkflowHook{
						&testHook,
					},
				},
			},
		}

		postWh.GlobalCfg = globalCfg

		When(postWhWorkingDirLocker.TryLock(testdata.GithubRepo.FullName, newPull.Num, events.DefaultWorkspace,
			events.DefaultRepoRelDir, "", command.Plan, events.WorkingDirLockMetadataForPull(newPull))).ThenReturn(unlockFn, nil)
		When(postWhWorkingDir.Clone(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(newPull),
			Eq(events.DefaultWorkspace))).ThenReturn(repoDir, errors.New("some error"))

		err := postWh.RunPostHooks(ctx, planCmd)

		Assert(t, err != nil, "error not nil")

		whPostWorkflowHookRunner.VerifyWasCalled(Never()).Run(Any[models.WorkflowHookCommandContext](),
			Eq(testHook.RunCommand), Eq(defaultShell), Eq(defaultShellArgs), Eq(repoDir))
		Assert(t, *unlockCalled == true, "unlock function called")
	})

	t.Run("error running post hook", func(t *testing.T) {
		postWorkflowHooksSetup(t)

		unlockCalled := newBool(false)
		unlockFn := func() {
			unlockCalled = newBool(true)
		}

		globalCfg := valid.GlobalCfg{
			Repos: []valid.Repo{
				{
					ID: testdata.GithubRepo.ID(),
					PostWorkflowHooks: []*valid.WorkflowHook{
						&testHook,
					},
				},
			},
		}

		postWh.GlobalCfg = globalCfg

		When(postWhWorkingDirLocker.TryLock(testdata.GithubRepo.FullName, newPull.Num, events.DefaultWorkspace,
			events.DefaultRepoRelDir, "", command.Plan, events.WorkingDirLockMetadataForPull(newPull))).ThenReturn(unlockFn, nil)
		When(postWhWorkingDir.Clone(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(newPull),
			Eq(events.DefaultWorkspace))).ThenReturn(repoDir, nil)
		When(whPostWorkflowHookRunner.Run(Any[models.WorkflowHookCommandContext](), Eq(testHook.RunCommand),
			Any[string](), Any[string](), Eq(repoDir))).ThenReturn(result, runtimeDesc, errors.New("some error"))

		err := postWh.RunPostHooks(ctx, planCmd)

		Assert(t, err != nil, "error not nil")
		Assert(t, *unlockCalled == true, "unlock function called")
	})

	t.Run("comment args and projectname passed to webhooks", func(t *testing.T) {
		postWorkflowHooksSetup(t)

		unlockCalled := newBool(false)
		unlockFn := func() {
			unlockCalled = newBool(true)
		}

		globalCfg := valid.GlobalCfg{
			Repos: []valid.Repo{
				{
					ID: testdata.GithubRepo.ID(),
					PostWorkflowHooks: []*valid.WorkflowHook{
						&testHook,
					},
				},
			},
		}
		postWh.GlobalCfg = globalCfg

		planCmd := &events.CommentCommand{
			Name:        command.Plan,
			Flags:       []string{"comment", "args"},
			ProjectName: "*",
		}

		expectedCtx := pCtx
		expectedCtx.HookStepName = "post plan #0"
		expectedCtx.HookDescription = "Post workflow hook #0"
		expectedCtx.EscapedCommentArgs = []string{"\\c\\o\\m\\m\\e\\n\\t", "\\a\\r\\g\\s"}
		expectedCtx.ProjectName = "*"

		When(postWhWorkingDirLocker.TryLock(testdata.GithubRepo.FullName, newPull.Num, events.DefaultWorkspace,
			events.DefaultRepoRelDir, "", command.Plan, events.WorkingDirLockMetadataForPull(newPull))).ThenReturn(unlockFn, nil)
		When(postWhWorkingDir.Clone(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(newPull),
			Eq(events.DefaultWorkspace))).ThenReturn(repoDir, nil)
		When(whPostWorkflowHookRunner.Run(
			ArgThat[models.WorkflowHookCommandContext](WorkflowHookCommandContextMatcher{expected: expectedCtx}),
			Eq(testHook.RunCommand),
			Any[string](),
			Any[string](),
			Eq(repoDir),
		)).ThenReturn(result, runtimeDesc, nil)

		err := postWh.RunPostHooks(ctx, planCmd)

		Ok(t, err)
		whPostWorkflowHookRunner.VerifyWasCalledOnce().Run(
			ArgThat[models.WorkflowHookCommandContext](WorkflowHookCommandContextMatcher{expected: expectedCtx}),
			Eq(testHook.RunCommand),
			Eq(defaultShell),
			Eq(defaultShellArgs),
			Eq(repoDir))
		Assert(t, *unlockCalled == true, "unlock function called")
	})

	t.Run("shell passed to webhooks", func(t *testing.T) {
		postWorkflowHooksSetup(t)

		var unlockCalled = newBool(false)
		unlockFn := func() {
			unlockCalled = newBool(true)
		}

		globalCfg := valid.GlobalCfg{
			Repos: []valid.Repo{
				{
					ID: testdata.GithubRepo.ID(),
					PostWorkflowHooks: []*valid.WorkflowHook{
						&testHookWithShell,
					},
				},
			},
		}

		postWh.GlobalCfg = globalCfg

		When(postWhWorkingDirLocker.TryLock(testdata.GithubRepo.FullName, newPull.Num, events.DefaultWorkspace,
			events.DefaultRepoRelDir, "", command.Plan, events.WorkingDirLockMetadataForPull(newPull))).ThenReturn(unlockFn, nil)
		When(postWhWorkingDir.Clone(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(newPull),
			Eq(events.DefaultWorkspace))).ThenReturn(repoDir, nil)
		When(whPostWorkflowHookRunner.Run(Any[models.WorkflowHookCommandContext](), Eq(testHookWithShell.RunCommand),
			Any[string](), Any[string](), Eq(repoDir))).ThenReturn(result, runtimeDesc, nil)

		err := postWh.RunPostHooks(ctx, planCmd)

		Ok(t, err)
		whPostWorkflowHookRunner.VerifyWasCalledOnce().Run(Any[models.WorkflowHookCommandContext](),
			Eq(testHookWithShell.RunCommand), Eq(testHookWithShell.Shell), Eq(defaultShellArgs), Eq(repoDir))
		Assert(t, *unlockCalled == true, "unlock function called")
	})

	t.Run("shellArgs passed to webhooks", func(t *testing.T) {
		postWorkflowHooksSetup(t)

		var unlockCalled = newBool(false)
		unlockFn := func() {
			unlockCalled = newBool(true)
		}

		globalCfg := valid.GlobalCfg{
			Repos: []valid.Repo{
				{
					ID: testdata.GithubRepo.ID(),
					PostWorkflowHooks: []*valid.WorkflowHook{
						&testHookWithShellArgs,
					},
				},
			},
		}

		postWh.GlobalCfg = globalCfg

		When(postWhWorkingDirLocker.TryLock(testdata.GithubRepo.FullName, newPull.Num, events.DefaultWorkspace,
			events.DefaultRepoRelDir, "", command.Plan, events.WorkingDirLockMetadataForPull(newPull))).ThenReturn(unlockFn, nil)
		When(postWhWorkingDir.Clone(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(newPull),
			Eq(events.DefaultWorkspace))).ThenReturn(repoDir, nil)
		When(whPostWorkflowHookRunner.Run(Any[models.WorkflowHookCommandContext](), Eq(testHook.RunCommand),
			Any[string](), Any[string](), Eq(repoDir))).ThenReturn(result, runtimeDesc, nil)

		err := postWh.RunPostHooks(ctx, planCmd)

		Ok(t, err)
		whPostWorkflowHookRunner.VerifyWasCalledOnce().Run(Any[models.WorkflowHookCommandContext](),
			Eq(testHookWithShellArgs.RunCommand), Eq(defaultShell), Eq(testHookWithShellArgs.ShellArgs), Eq(repoDir))
		Assert(t, *unlockCalled == true, "unlock function called")
	})

	t.Run("Shell and ShellArgs passed to webhooks", func(t *testing.T) {
		postWorkflowHooksSetup(t)

		var unlockCalled = newBool(false)
		unlockFn := func() {
			unlockCalled = newBool(true)
		}

		globalCfg := valid.GlobalCfg{
			Repos: []valid.Repo{
				{
					ID: testdata.GithubRepo.ID(),
					PostWorkflowHooks: []*valid.WorkflowHook{
						&testHookWithShellandShellArgs,
					},
				},
			},
		}

		postWh.GlobalCfg = globalCfg

		When(postWhWorkingDirLocker.TryLock(testdata.GithubRepo.FullName, newPull.Num, events.DefaultWorkspace,
			events.DefaultRepoRelDir, "", command.Plan, events.WorkingDirLockMetadataForPull(newPull))).ThenReturn(unlockFn, nil)
		When(postWhWorkingDir.Clone(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(newPull),
			Eq(events.DefaultWorkspace))).ThenReturn(repoDir, nil)
		When(whPostWorkflowHookRunner.Run(Any[models.WorkflowHookCommandContext](), Eq(testHookWithShellandShellArgs.RunCommand),
			Any[string](), Any[string](), Eq(repoDir))).ThenReturn(result, runtimeDesc, nil)

		err := postWh.RunPostHooks(ctx, planCmd)

		Ok(t, err)
		whPostWorkflowHookRunner.VerifyWasCalledOnce().Run(Any[models.WorkflowHookCommandContext](),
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
		When(whPreWorkflowHookRunner.Run(Any[models.WorkflowHookCommandContext](),
			Eq(testHookWithPlanCommand.RunCommand), Any[string](), Any[string](), Eq(repoDir))).ThenReturn(result, runtimeDesc, nil)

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

func TestRunPostHooks_MultipleMatchingRepos(t *testing.T) {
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
				{IDRegex: regexp.MustCompile(".*"), PostWorkflowHooks: []*valid.WorkflowHook{defaultHook}},
				{ID: repoID, PostWorkflowHooks: []*valid.WorkflowHook{repoHook}},
			},
			expRun: []string{repoHook.RunCommand},
		},
		{
			description: "last of several matching repos wins",
			repos: []valid.Repo{
				{IDRegex: regexp.MustCompile(".*"), PostWorkflowHooks: []*valid.WorkflowHook{defaultHook}},
				{IDRegex: regexp.MustCompile("github.com/.*"), PostWorkflowHooks: []*valid.WorkflowHook{repoHook}},
				{ID: repoID, PostWorkflowHooks: []*valid.WorkflowHook{extraHook}},
			},
			expRun: []string{extraHook.RunCommand},
		},
		{
			description: "all hooks of the overriding repo run in order",
			repos: []valid.Repo{
				{IDRegex: regexp.MustCompile(".*"), PostWorkflowHooks: []*valid.WorkflowHook{defaultHook}},
				{ID: repoID, PostWorkflowHooks: []*valid.WorkflowHook{repoHook, extraHook}},
			},
			expRun: []string{repoHook.RunCommand, extraHook.RunCommand},
		},
		{
			description: "last match wins regardless of match specificity",
			repos: []valid.Repo{
				{ID: repoID, PostWorkflowHooks: []*valid.WorkflowHook{repoHook}},
				{IDRegex: regexp.MustCompile(".*"), PostWorkflowHooks: []*valid.WorkflowHook{defaultHook}},
			},
			expRun: []string{defaultHook.RunCommand},
		},
		{
			description: "later matching repo with matching branch overrides hooks",
			repos: []valid.Repo{
				{IDRegex: regexp.MustCompile(".*"), PostWorkflowHooks: []*valid.WorkflowHook{defaultHook}},
				{ID: repoID, BranchRegex: regexp.MustCompile("^main$"), PostWorkflowHooks: []*valid.WorkflowHook{repoHook}},
			},
			expRun: []string{repoHook.RunCommand},
		},
		{
			description: "later matching repo with non-matching branch does not override hooks",
			repos: []valid.Repo{
				{IDRegex: regexp.MustCompile(".*"), PostWorkflowHooks: []*valid.WorkflowHook{defaultHook}},
				{ID: repoID, BranchRegex: regexp.MustCompile("^release$"), PostWorkflowHooks: []*valid.WorkflowHook{repoHook}},
			},
			expRun: []string{defaultHook.RunCommand},
		},
		{
			description: "later matching repo without hooks inherits hooks of earlier matching repo",
			repos: []valid.Repo{
				{IDRegex: regexp.MustCompile(".*"), PostWorkflowHooks: []*valid.WorkflowHook{defaultHook}},
				{ID: repoID, ApplyRequirements: []string{valid.ApprovedCommandReq}},
			},
			expRun: []string{defaultHook.RunCommand},
		},
		{
			description: "later matching repo with empty hooks disables hooks of earlier matching repo",
			repos: []valid.Repo{
				{IDRegex: regexp.MustCompile(".*"), PostWorkflowHooks: []*valid.WorkflowHook{defaultHook}},
				{ID: repoID, PostWorkflowHooks: []*valid.WorkflowHook{}},
			},
		},
		{
			description: "later matching repo with empty hooks and matching branch disables hooks",
			repos: []valid.Repo{
				{IDRegex: regexp.MustCompile(".*"), PostWorkflowHooks: []*valid.WorkflowHook{defaultHook}},
				{ID: repoID, BranchRegex: regexp.MustCompile("^main$"), PostWorkflowHooks: []*valid.WorkflowHook{}},
			},
		},
		{
			description: "later matching repo with hooks overrides earlier empty hooks",
			repos: []valid.Repo{
				{IDRegex: regexp.MustCompile(".*"), PostWorkflowHooks: []*valid.WorkflowHook{defaultHook}},
				{IDRegex: regexp.MustCompile("github.com/.*"), PostWorkflowHooks: []*valid.WorkflowHook{}},
				{ID: repoID, PostWorkflowHooks: []*valid.WorkflowHook{repoHook}},
			},
			expRun: []string{repoHook.RunCommand},
		},
		{
			description: "later matching repo with empty hooks and non-matching branch does not disable hooks",
			repos: []valid.Repo{
				{IDRegex: regexp.MustCompile(".*"), PostWorkflowHooks: []*valid.WorkflowHook{defaultHook}},
				{ID: repoID, BranchRegex: regexp.MustCompile("^release$"), PostWorkflowHooks: []*valid.WorkflowHook{}},
			},
			expRun: []string{defaultHook.RunCommand},
		},
		{
			description: "later non-matching repo does not override hooks",
			repos: []valid.Repo{
				{IDRegex: regexp.MustCompile(".*"), PostWorkflowHooks: []*valid.WorkflowHook{defaultHook}},
				{ID: "github.com/runatlantis/other", PostWorkflowHooks: []*valid.WorkflowHook{repoHook}},
			},
			expRun: []string{defaultHook.RunCommand},
		},
		{
			description: "no hooks run when no matching repo defines hooks",
			repos: []valid.Repo{
				{IDRegex: regexp.MustCompile(".*"), BranchRegex: regexp.MustCompile("^release$"), PostWorkflowHooks: []*valid.WorkflowHook{defaultHook}},
				{ID: "github.com/runatlantis/other", PostWorkflowHooks: []*valid.WorkflowHook{repoHook}},
			},
		},
	}

	for _, c := range cases {
		t.Run(c.description, func(t *testing.T) {
			postWorkflowHooksSetup(t)
			postWh.GlobalCfg = valid.GlobalCfg{Repos: c.repos}

			pull := testdata.Pull
			pull.BaseRepo = testdata.GithubRepo
			pull.BaseBranch = "main"
			ctx := &command.Context{
				Pull:     pull,
				HeadRepo: testdata.GithubRepo,
				User:     testdata.User,
				Log:      logging.NewNoopLogger(t),
			}
			repoDir := "path/to/repo"
			When(postWhWorkingDirLocker.TryLock(testdata.GithubRepo.FullName, pull.Num, events.DefaultWorkspace,
				events.DefaultRepoRelDir, "", command.Plan, events.WorkingDirLockMetadataForPull(pull))).ThenReturn(func() {}, nil)
			When(postWhWorkingDir.Clone(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(pull),
				Eq(events.DefaultWorkspace))).ThenReturn(repoDir, nil)
			var ran []string
			When(whPostWorkflowHookRunner.Run(Any[models.WorkflowHookCommandContext](), Any[string](),
				Any[string](), Any[string](), Eq(repoDir))).Then(func(args []Param) ReturnValues {
				ran = append(ran, args[1].(string))
				return ReturnValues{"", "", nil}
			})

			Ok(t, postWh.RunPostHooks(ctx, &events.CommentCommand{Name: command.Plan}))
			Equals(t, c.expRun, ran)
		})
	}
}

func TestRunPostHooksSuppressesVCSStatus(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
	}{
		{name: "success"},
		{name: "failure", err: errors.New("hook failed")},
	} {
		t.Run(c.name, func(t *testing.T) {
			postWorkflowHooksSetup(t)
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
			postWh.GlobalCfg = valid.GlobalCfg{Repos: []valid.Repo{{
				ID:                testdata.GithubRepo.ID(),
				PostWorkflowHooks: []*valid.WorkflowHook{&hook},
			}}}
			When(postWhWorkingDirLocker.TryLock(testdata.GithubRepo.FullName, newPull.Num, events.DefaultWorkspace,
				events.DefaultRepoRelDir, "", command.Plan, events.WorkingDirLockMetadataForPull(newPull))).ThenReturn(func() {}, nil)
			When(postWhWorkingDir.Clone(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(newPull),
				Eq(events.DefaultWorkspace))).ThenReturn(repoDir, nil)
			var capturedHookCtx models.WorkflowHookCommandContext
			When(whPostWorkflowHookRunner.Run(Any[models.WorkflowHookCommandContext](), Eq(hook.RunCommand),
				Any[string](), Any[string](), Eq(repoDir))).Then(func(args []Param) ReturnValues {
				capturedHookCtx = args[0].(models.WorkflowHookCommandContext)
				return ReturnValues{"", "", c.err}
			})

			err := postWh.RunPostHooks(ctx, planCmd)
			if c.err != nil {
				ErrContains(t, c.err.Error(), err)
			} else {
				Ok(t, err)
			}
			whPostWorkflowHookRunner.VerifyWasCalledOnce().Run(Any[models.WorkflowHookCommandContext](), Eq(hook.RunCommand),
				Any[string](), Any[string](), Eq(repoDir))
			Assert(t, capturedHookCtx.SuppressJobOutput, "expected hook runtime context to suppress job output")
			postCommitStatusUpdater.VerifyWasCalled(Never()).UpdatePostWorkflowHook(Any[logging.SimpleLogging](),
				Any[models.PullRequest](), Any[models.CommitStatus](), Any[string](), Any[string](), Any[string]())
		})
	}
}

func TestRunPostHooks_MatchesExactCommands(t *testing.T) {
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
			postWorkflowHooksSetup(t)
			pull := testdata.Pull
			pull.BaseRepo = testdata.GithubRepo
			ctx := &command.Context{Pull: pull, HeadRepo: testdata.GithubRepo, Log: logging.NewNoopLogger(t), SuppressVCSStatus: true}
			hook := &valid.WorkflowHook{RunCommand: "echo hook", Commands: tc.commands}
			postWh.GlobalCfg = valid.GlobalCfg{Repos: []valid.Repo{{ID: testdata.GithubRepo.ID(), PostWorkflowHooks: []*valid.WorkflowHook{hook}}}}
			When(postWhWorkingDirLocker.TryLock(Any[string](), Any[int](), Any[string](), Any[string](), Any[string](), Any[command.Name](), Any[events.WorkingDirLockMetadata]())).ThenReturn(func() {}, nil)
			When(postWhWorkingDirLocker.TryLockCheckout(pull.BaseRepo.FullName, pull.Num, events.DefaultWorkspace, tc.name, events.WorkingDirLockMetadataForPull(pull))).ThenReturn(func() {}, nil)
			When(postWhWorkingDir.Clone(Any[logging.SimpleLogging](), Any[models.Repo](), Any[models.PullRequest](), Any[string]())).ThenReturn("checkout", nil)
			When(whPostWorkflowHookRunner.Run(Any[models.WorkflowHookCommandContext](), Any[string](), Any[string](), Any[string](), Any[string]())).ThenReturn("", "", nil)
			Ok(t, postWh.RunPostHooks(ctx, &events.CommentCommand{Name: tc.name}))
			if tc.name.IsInspection() {
				postWhWorkingDirLocker.VerifyWasCalledOnce().TryLockCheckout(pull.BaseRepo.FullName, pull.Num, events.DefaultWorkspace, tc.name, events.WorkingDirLockMetadataForPull(pull))
			}
			if tc.want {
				whPostWorkflowHookRunner.VerifyWasCalledOnce().Run(Any[models.WorkflowHookCommandContext](), Eq("echo hook"), Any[string](), Any[string](), Eq("checkout"))
			} else {
				whPostWorkflowHookRunner.VerifyWasCalled(Never()).Run(Any[models.WorkflowHookCommandContext](), Any[string](), Any[string](), Any[string](), Any[string]())
			}
		})
	}
}
