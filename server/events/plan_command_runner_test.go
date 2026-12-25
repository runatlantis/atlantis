// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package events_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/runatlantis/atlantis/server/core/db"
	"github.com/runatlantis/atlantis/server/events/mocks"

	"github.com/google/go-github/v93/github"
	. "github.com/petergtz/pegomock/v4"
	"github.com/runatlantis/atlantis/server/core/boltdb"
	"github.com/runatlantis/atlantis/server/events"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/events/models/testdata"
	"github.com/runatlantis/atlantis/server/logging"
	"github.com/runatlantis/atlantis/server/metrics/metricstest"
	. "github.com/runatlantis/atlantis/testing"
	"github.com/stretchr/testify/require"
)

func TestPlanCommandRunner_IsSilenced(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	RegisterMockTestingT(t)

	cases := []struct {
		Description       string
		Matched           bool
		Targeted          bool
		VCSStatusSilence  bool
		PrevPlanStored    bool // stores a 1/1 passing plan in the database
		ExpVCSStatusSet   bool
		ExpVCSStatusTotal int
		ExpVCSStatusSucc  int
		ExpSilenced       bool
	}{
		{
			Description:     "When planning, don't comment but set the 0/0 VCS status",
			ExpVCSStatusSet: true,
			ExpSilenced:     true,
		},
		{
			Description:     "When planning with any previous plans, don't comment but set the 0/0 VCS status",
			PrevPlanStored:  true,
			ExpVCSStatusSet: true,
			ExpSilenced:     true,
		},
		{
			Description:     "When planning with unmatched target, don't comment but set the 0/0 VCS status",
			Targeted:        true,
			ExpVCSStatusSet: true,
			ExpSilenced:     true,
		},
		{
			Description:       "When planning with unmatched target and any previous plans, don't comment and maintain VCS status",
			Targeted:          true,
			PrevPlanStored:    true,
			ExpVCSStatusSet:   true,
			ExpSilenced:       true,
			ExpVCSStatusSucc:  1,
			ExpVCSStatusTotal: 1,
		},
		{
			Description:      "When planning with silenced VCS status, don't set any status",
			VCSStatusSilence: true,
			ExpVCSStatusSet:  false, // Silence means no status updates at all
			ExpSilenced:      true,
		},
		{
			Description:       "When planning with matching projects, comment as usual",
			Matched:           true,
			ExpVCSStatusSet:   true,
			ExpSilenced:       false,
			ExpVCSStatusSucc:  1,
			ExpVCSStatusTotal: 1,
		},
	}

	for _, c := range cases {
		t.Run(c.Description, func(t *testing.T) {
			// create an empty DB
			tmp := t.TempDir()
			db, err := boltdb.New(tmp)
			t.Cleanup(func() {
				db.Close()
			})
			Ok(t, err)

			vcsClient := setup(t, func(tc *TestConfig) {
				tc.SilenceNoProjects = true
				tc.silenceVCSStatusNoProjects = c.VCSStatusSilence
				tc.database = db
			})

			scopeNull := metricstest.NewLoggingScope(t, logger, "atlantis")
			modelPull := models.PullRequest{BaseRepo: testdata.GithubRepo, State: models.OpenPullState, Num: testdata.Pull.Num}

			cmd := &events.CommentCommand{Name: command.Plan}
			if c.Targeted {
				cmd.RepoRelDir = "mydir"
			}

			ctx := &command.Context{
				User:     testdata.User,
				Log:      logging.NewNoopLogger(t),
				Scope:    scopeNull,
				Pull:     modelPull,
				HeadRepo: testdata.GithubRepo,
				Trigger:  command.CommentTrigger,
			}
			if c.PrevPlanStored {
				_, err = db.UpdatePullWithResults(modelPull, []command.ProjectResult{
					{
						Command:    command.Plan,
						RepoRelDir: "prevdir",
						Workspace:  "default",
						ProjectCommandOutput: command.ProjectCommandOutput{
							PlanSuccess: &models.PlanSuccess{},
						},
					},
				})
				Ok(t, err)
			}

			When(projectCommandBuilder.BuildPlanCommands(ctx, cmd)).Then(func(args []Param) ReturnValues {
				if c.Matched {
					return ReturnValues{[]command.ProjectContext{{CommandName: command.Plan}}, nil}
				}
				return ReturnValues{[]command.ProjectContext{}, nil}
			})
			When(projectCommandRunner.Plan(Any[command.ProjectContext]())).ThenReturn(command.ProjectCommandOutput{PlanSuccess: &models.PlanSuccess{}})

			planCommandRunner.Run(ctx, cmd)

			timesComment := 1
			if c.ExpSilenced {
				timesComment = 0
			}

			vcsClient.VerifyWasCalled(Times(timesComment)).CreateComment(
				Any[logging.SimpleLogging](), Any[models.Repo](), Any[int](), Any[string](), Any[string]())
			if c.ExpVCSStatusSet {
				commitUpdater.VerifyWasCalledOnce().UpdateCombinedCount(
					Any[logging.SimpleLogging](),
					Any[models.Repo](),
					Any[models.PullRequest](),
					Eq[models.CommitStatus](models.SuccessCommitStatus),
					Eq[command.Name](command.Plan),
					Eq(models.ProjectCounts{Success: c.ExpVCSStatusSucc, Total: c.ExpVCSStatusTotal}),
				)
			} else {
				commitUpdater.VerifyWasCalled(Never()).UpdateCombinedCount(
					Any[logging.SimpleLogging](),
					Any[models.Repo](),
					Any[models.PullRequest](),
					Any[models.CommitStatus](),
					Eq[command.Name](command.Plan),
					Any[models.ProjectCounts](),
				)
			}
		})
	}
}

func TestPlanCommandRunner_IgnoredTargetedDirNoOp(t *testing.T) {
	RegisterMockTestingT(t)
	vcsClient := setup(t)
	planCommandRunner.DiscardApprovalOnPlan = true
	scopeNull := metricstest.NewLoggingScope(t, logging.NewNoopLogger(t), "atlantis")
	modelPull := models.PullRequest{BaseRepo: testdata.GithubRepo, State: models.OpenPullState, Num: testdata.Pull.Num}
	cmd := &events.CommentCommand{Name: command.Plan, RepoRelDir: "ignored"}
	ctx := &command.Context{
		User:     testdata.User,
		Log:      logging.NewNoopLogger(t),
		Scope:    scopeNull,
		Pull:     modelPull,
		HeadRepo: testdata.GithubRepo,
		Trigger:  command.CommentTrigger,
	}

	When(projectCommandBuilder.BuildPlanCommands(ctx, cmd)).ThenReturn([]command.ProjectContext{}, events.ErrIgnoredTargetedDir)

	planCommandRunner.Run(ctx, cmd)
	Assert(t, ctx.CommandSkipped, "expected ignored targeted dir to mark the command skipped")

	vcsClient.VerifyWasCalled(Never()).CreateComment(
		Any[logging.SimpleLogging](), Any[models.Repo](), Any[int](), Any[string](), Any[string]())
	commitUpdater.VerifyWasCalled(Never()).UpdateCombined(
		Any[logging.SimpleLogging](), Any[models.Repo](), Any[models.PullRequest](), Any[models.CommitStatus](), Any[command.Name]())
	commitUpdater.VerifyWasCalled(Never()).UpdateCombinedCount(
		Any[logging.SimpleLogging](), Any[models.Repo](), Any[models.PullRequest](), Any[models.CommitStatus](), Any[command.Name](), Any[models.ProjectCounts]())
	vcsClient.VerifyWasCalled(Never()).DiscardReviews(Any[logging.SimpleLogging](), Any[models.Repo](), Any[models.PullRequest]())
	projectCommandRunner.VerifyWasCalled(Never()).Plan(Any[command.ProjectContext]())
}

func TestPlanCommandRunner_ExecutionOrder(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	RegisterMockTestingT(t)

	cases := []struct {
		Description           string
		ProjectContexts       []command.ProjectContext
		ProjectCommandOutputs []command.ProjectCommandOutput
		RunnerInvokeMatch     []*EqMatcher
		PrevPlanStored        bool
		PlanFailed            bool
	}{
		{
			Description: "When first plan fails, the second don't run",
			ProjectContexts: []command.ProjectContext{
				{
					CommandName:               command.Plan,
					ExecutionOrderGroup:       0,
					Workspace:                 "first",
					ProjectName:               "First",
					ParallelPlanEnabled:       true,
					AbortOnExecutionOrderFail: true,
				},
				{
					CommandName:               command.Plan,
					ExecutionOrderGroup:       1,
					Workspace:                 "second",
					ProjectName:               "Second",
					ParallelPlanEnabled:       true,
					AbortOnExecutionOrderFail: true,
				},
			},
			ProjectCommandOutputs: []command.ProjectCommandOutput{
				{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "true",
					},
				},
				{
					Error: errors.New("shabang"),
				},
			},
			RunnerInvokeMatch: []*EqMatcher{
				Once(),
				Once(),
			},
			PlanFailed: true,
		},
		{
			Description: "When first fails, the second will not run",
			ProjectContexts: []command.ProjectContext{
				{
					CommandName:               command.Plan,
					ExecutionOrderGroup:       0,
					ProjectName:               "First",
					ParallelPlanEnabled:       true,
					AbortOnExecutionOrderFail: true,
				},
				{
					CommandName:               command.Plan,
					ExecutionOrderGroup:       1,
					ProjectName:               "Second",
					ParallelPlanEnabled:       true,
					AbortOnExecutionOrderFail: true,
				},
			},
			ProjectCommandOutputs: []command.ProjectCommandOutput{
				{
					Error: errors.New("shabang"),
				},

				{
					PlanSuccess: &models.PlanSuccess{},
				},
			},
			RunnerInvokeMatch: []*EqMatcher{
				Once(),
				Never(),
			},
			PlanFailed: true,
		},
		{
			Description: "When first fails by autorun, the second will not run",
			ProjectContexts: []command.ProjectContext{
				{
					CommandName:               command.Plan,
					AutoplanEnabled:           true,
					ExecutionOrderGroup:       0,
					ProjectName:               "First",
					ParallelPlanEnabled:       true,
					AbortOnExecutionOrderFail: true,
				},
				{
					CommandName:               command.Plan,
					AutoplanEnabled:           true,
					ExecutionOrderGroup:       1,
					ProjectName:               "Second",
					ParallelPlanEnabled:       true,
					AbortOnExecutionOrderFail: true,
				},
			},
			ProjectCommandOutputs: []command.ProjectCommandOutput{
				{
					Error: errors.New("shabang"),
				},

				{
					PlanSuccess: &models.PlanSuccess{},
				},
			},
			RunnerInvokeMatch: []*EqMatcher{
				Once(),
				Never(),
			},
			PlanFailed: true,
		},
		{
			Description: "When both in a group of two succeeds, the following two will run",
			ProjectContexts: []command.ProjectContext{
				{
					CommandName:               command.Plan,
					ExecutionOrderGroup:       0,
					ProjectName:               "First",
					ParallelPlanEnabled:       true,
					AbortOnExecutionOrderFail: true,
				},
				{
					CommandName:               command.Plan,
					ExecutionOrderGroup:       0,
					ProjectName:               "Second",
					AbortOnExecutionOrderFail: true,
				},
				{
					CommandName:               command.Plan,
					ExecutionOrderGroup:       1,
					ProjectName:               "Third",
					AbortOnExecutionOrderFail: true,
				},
				{
					CommandName:               command.Plan,
					ExecutionOrderGroup:       1,
					ProjectName:               "Fourth",
					AbortOnExecutionOrderFail: true,
				},
			},
			ProjectCommandOutputs: []command.ProjectCommandOutput{
				{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "true",
					},
				},
				{
					Error: errors.New("shabang"),
				},
				{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "true",
					},
				},
				{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "true",
					},
				},
			},
			RunnerInvokeMatch: []*EqMatcher{
				Once(),
				Once(),
				Never(),
				Never(),
			},
			PlanFailed: true,
		},
		{
			Description: "When one out of two fails, the following two will not run",
			ProjectContexts: []command.ProjectContext{
				{
					CommandName:               command.Plan,
					ExecutionOrderGroup:       0,
					ProjectName:               "First",
					ParallelPlanEnabled:       true,
					AbortOnExecutionOrderFail: true,
				},
				{
					CommandName:               command.Plan,
					ExecutionOrderGroup:       0,
					ProjectName:               "Second",
					AbortOnExecutionOrderFail: true,
				},
				{
					CommandName:               command.Plan,
					ExecutionOrderGroup:       1,
					ProjectName:               "Third",
					AbortOnExecutionOrderFail: true,
				},
				{
					CommandName:               command.Plan,
					ExecutionOrderGroup:       1,
					AbortOnExecutionOrderFail: true,
					ProjectName:               "Fourth",
				},
			},
			ProjectCommandOutputs: []command.ProjectCommandOutput{
				{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "true",
					},
				},

				{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "true",
					},
				},

				{
					Error: errors.New("shabang"),
				},

				{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "true",
					},
				},
			},
			RunnerInvokeMatch: []*EqMatcher{
				Once(),
				Once(),
				Once(),
				Once(),
			},
			PlanFailed: true,
		},
		{
			Description: "Don't block when parallel is not set",
			ProjectContexts: []command.ProjectContext{
				{
					CommandName:               command.Plan,
					ExecutionOrderGroup:       0,
					ProjectName:               "First",
					AbortOnExecutionOrderFail: true,
				},
				{
					CommandName:               command.Plan,
					ExecutionOrderGroup:       1,
					ProjectName:               "Second",
					AbortOnExecutionOrderFail: true,
				},
			},
			ProjectCommandOutputs: []command.ProjectCommandOutput{
				{
					Error: errors.New("shabang"),
				},
				{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "true",
					},
				},
			},
			RunnerInvokeMatch: []*EqMatcher{
				Once(),
				Once(),
			},
			PlanFailed: true,
		},
		{
			Description: "All project finished successfully",
			ProjectContexts: []command.ProjectContext{
				{
					CommandName:         command.Plan,
					ExecutionOrderGroup: 0,
					ProjectName:         "First",
				},
				{
					CommandName:         command.Plan,
					ExecutionOrderGroup: 1,
					ProjectName:         "Second",
				},
			},
			ProjectCommandOutputs: []command.ProjectCommandOutput{
				{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "true",
					},
				},
				{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "true",
					},
				},
			},
			RunnerInvokeMatch: []*EqMatcher{
				Once(),
				Once(),
			},
			PlanFailed: false,
		},
		{
			Description: "Don't block when abortOnExecutionOrderFail is not set",
			ProjectContexts: []command.ProjectContext{
				{
					CommandName:         command.Plan,
					ExecutionOrderGroup: 0,
					ProjectName:         "First",
				},
				{
					CommandName:         command.Plan,
					ExecutionOrderGroup: 1,
					ProjectName:         "Second",
				},
			},
			ProjectCommandOutputs: []command.ProjectCommandOutput{
				{
					Error: errors.New("shabang"),
				},
				{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "true",
					},
				},
			},
			RunnerInvokeMatch: []*EqMatcher{
				Once(),
				Once(),
			},
			PlanFailed: true,
		},
	}

	for _, c := range cases {
		t.Run(c.Description, func(t *testing.T) {
			// vcsClient := setup(t)

			tmp := t.TempDir()
			db, err := boltdb.New(tmp)
			t.Cleanup(func() {
				db.Close()
			})
			Ok(t, err)

			vcsClient := setup(t, func(tc *TestConfig) {
				tc.database = db
			})

			scopeNull := metricstest.NewLoggingScope(t, logger, "atlantis")

			pull := &github.PullRequest{
				State: new("open"),
			}
			modelPull := models.PullRequest{BaseRepo: testdata.GithubRepo, State: models.OpenPullState, Num: testdata.Pull.Num}

			cmd := &events.CommentCommand{Name: command.Plan}

			ctx := &command.Context{
				User:     testdata.User,
				Log:      logging.NewNoopLogger(t),
				Scope:    scopeNull,
				Pull:     modelPull,
				HeadRepo: testdata.GithubRepo,
				Trigger:  command.CommentTrigger,
			}

			When(githubGetter.GetPullRequest(Any[logging.SimpleLogging](), Eq(testdata.GithubRepo), Eq(testdata.Pull.Num))).ThenReturn(pull, nil)
			When(eventParsing.ParseGithubPull(Any[logging.SimpleLogging](), Eq(pull))).ThenReturn(modelPull, modelPull.BaseRepo, testdata.GithubRepo, nil)

			When(projectCommandBuilder.BuildPlanCommands(ctx, cmd)).ThenReturn(c.ProjectContexts, nil)
			// When(projectCommandBuilder.BuildPlanCommands(ctx, cmd)).Then(func(args []Param) ReturnValues {
			// 	return ReturnValues{[]command.ProjectContext{{CommandName: command.Plan}}, nil}
			// })
			for i := range c.ProjectContexts {
				When(projectCommandRunner.Plan(c.ProjectContexts[i])).ThenReturn(c.ProjectCommandOutputs[i])
			}

			planCommandRunner.Run(ctx, cmd)

			for i := range c.ProjectContexts {
				projectCommandRunner.VerifyWasCalled(c.RunnerInvokeMatch[i]).Plan(c.ProjectContexts[i])
			}

			require.Equal(t, c.PlanFailed, ctx.CommandHasErrors)

			vcsClient.VerifyWasCalledOnce().CreateComment(
				Any[logging.SimpleLogging](), Any[models.Repo](), Eq(modelPull.Num), Any[string](), Eq("plan"),
			)
		})
	}
}

func TestPlanCommandRunner_AtlantisApplyStatus(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	RegisterMockTestingT(t)

	cases := []struct {
		Description            string
		ProjectContexts        []command.ProjectContext
		ProjectCommandOutput   []command.ProjectCommandOutput
		PrevPlanStored         bool // stores a previous "No changes" plan in the database
		DoNotUpdateApply       bool // certain circumstances we want to skip the call to update apply
		ExpVCSApplyStatusTotal int
		ExpVCSApplyStatusSucc  int
		ExpVCSApplyNoChanges   int
	}{
		{
			Description: "When planning with changes, do not change the apply status",
			ProjectContexts: []command.ProjectContext{
				{
					CommandName: command.Plan,
					RepoRelDir:  "mydir",
				},
			},
			ProjectCommandOutput: []command.ProjectCommandOutput{
				{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "Plan: 0 to add, 0 to change, 1 to destroy.",
					},
				},
			},
			DoNotUpdateApply: true,
		},
		{
			Description: "When planning with no changes, set the 1/1 apply status",
			ProjectContexts: []command.ProjectContext{
				{
					CommandName: command.Plan,
					RepoRelDir:  "mydir",
				},
			},
			ProjectCommandOutput: []command.ProjectCommandOutput{
				{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "No changes. Infrastructure is up-to-date.",
					},
				},
			},
			ExpVCSApplyStatusTotal: 1,
			ExpVCSApplyStatusSucc:  1,
			ExpVCSApplyNoChanges:   1,
		},
		{
			Description: "When planning with no changes and previous plan with no changes do not set the apply status",
			ProjectContexts: []command.ProjectContext{
				{
					CommandName: command.Plan,
					RepoRelDir:  "mydir",
				},
			},
			ProjectCommandOutput: []command.ProjectCommandOutput{
				{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "Plan: 0 to add, 0 to change, 1 to destroy.",
					},
				},
			},
			DoNotUpdateApply: true,
			PrevPlanStored:   true,
		},
		{
			Description: "When planning with no changes and previous 'No changes' plan, set the 2/2 apply status",
			ProjectContexts: []command.ProjectContext{
				{
					CommandName: command.Plan,
					RepoRelDir:  "mydir",
				},
			},
			ProjectCommandOutput: []command.ProjectCommandOutput{
				{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "No changes. Infrastructure is up-to-date.",
					},
				},
			},
			PrevPlanStored:         true,
			ExpVCSApplyStatusTotal: 2,
			ExpVCSApplyStatusSucc:  2,
			ExpVCSApplyNoChanges:   2,
		},
		{
			Description: "When planning again with changes following a previous 'No changes' plan do not set the apply status",
			ProjectContexts: []command.ProjectContext{
				{
					CommandName: command.Plan,
					RepoRelDir:  "prevdir",
					Workspace:   "default",
				},
			},
			ProjectCommandOutput: []command.ProjectCommandOutput{
				{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "Plan: 0 to add, 0 to change, 1 to destroy.",
					},
				},
			},
			DoNotUpdateApply: true,
			PrevPlanStored:   true,
		},
		{
			Description: "When planning again with changes following a previous 'No changes' plan, while another plan with 'No changes' do not set the apply status.",
			ProjectContexts: []command.ProjectContext{
				{
					CommandName: command.Plan,
					RepoRelDir:  "prevdir",
					Workspace:   "default",
				},
				{
					CommandName: command.Plan,
					RepoRelDir:  "mydir",
				},
			},
			ProjectCommandOutput: []command.ProjectCommandOutput{
				{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "Plan: 0 to add, 0 to change, 1 to destroy.",
					},
				},
				{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "No changes. Infrastructure is up-to-date.",
					},
				},
			},
			DoNotUpdateApply: true,
			PrevPlanStored:   true,
		},
		{
			Description: "When planning again with no changes following a previous 'No changes' plan, while another plan also with 'No changes', set the 2/2 apply status.",
			ProjectContexts: []command.ProjectContext{
				{
					CommandName: command.Plan,
					RepoRelDir:  "prevdir",
					Workspace:   "default",
				},
				{
					CommandName: command.Plan,
					RepoRelDir:  "mydir",
				},
			},
			ProjectCommandOutput: []command.ProjectCommandOutput{
				{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "No changes. Infrastructure is up-to-date.",
					},
				},
				{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "No changes. Infrastructure is up-to-date.",
					},
				},
			},
			PrevPlanStored:         true,
			ExpVCSApplyStatusTotal: 2,
			ExpVCSApplyStatusSucc:  2,
			ExpVCSApplyNoChanges:   2,
		},
	}

	for _, c := range cases {
		t.Run(c.Description, func(t *testing.T) {
			// create an empty DB
			tmp := t.TempDir()
			db, err := boltdb.New(tmp)
			t.Cleanup(func() {
				db.Close()
			})
			Ok(t, err)

			vcsClient := setup(t, func(tc *TestConfig) {
				tc.database = db
			})

			scopeNull := metricstest.NewLoggingScope(t, logger, "atlantis")
			modelPull := models.PullRequest{BaseRepo: testdata.GithubRepo, State: models.OpenPullState, Num: testdata.Pull.Num}

			cmd := &events.CommentCommand{Name: command.Plan}

			ctx := &command.Context{
				User:     testdata.User,
				Log:      logging.NewNoopLogger(t),
				Scope:    scopeNull,
				Pull:     modelPull,
				HeadRepo: testdata.GithubRepo,
				Trigger:  command.CommentTrigger,
			}

			if c.PrevPlanStored {
				_, err = db.UpdatePullWithResults(modelPull, []command.ProjectResult{
					{
						Command:    command.Plan,
						RepoRelDir: "prevdir",
						Workspace:  "default",
						ProjectCommandOutput: command.ProjectCommandOutput{
							PlanSuccess: &models.PlanSuccess{
								TerraformOutput: "No changes. Your infrastructure matches the configuration.",
							},
						},
					},
				})
				Ok(t, err)
			}

			When(projectCommandBuilder.BuildPlanCommands(ctx, cmd)).ThenReturn(c.ProjectContexts, nil)

			for i := range c.ProjectContexts {
				When(projectCommandRunner.Plan(c.ProjectContexts[i])).ThenReturn(c.ProjectCommandOutput[i])
			}

			planCommandRunner.Run(ctx, cmd)

			vcsClient.VerifyWasCalledOnce().CreateComment(Any[logging.SimpleLogging](), Any[models.Repo](), AnyInt(), AnyString(), AnyString())

			ExpCommitStatus := models.SuccessCommitStatus
			if c.ExpVCSApplyStatusSucc != c.ExpVCSApplyStatusTotal {
				ExpCommitStatus = models.PendingCommitStatus
			}
			if c.DoNotUpdateApply {
				commitUpdater.VerifyWasCalled(Never()).UpdateCombinedCount(
					Any[logging.SimpleLogging](),
					Any[models.Repo](),
					Any[models.PullRequest](),
					Any[models.CommitStatus](),
					Eq[command.Name](command.Apply),
					Any[models.ProjectCounts](),
				)
			} else {
				commitUpdater.VerifyWasCalledOnce().UpdateCombinedCount(
					Any[logging.SimpleLogging](),
					Any[models.Repo](),
					Any[models.PullRequest](),
					Eq[models.CommitStatus](ExpCommitStatus),
					Eq[command.Name](command.Apply),
					Eq(models.ProjectCounts{Success: c.ExpVCSApplyStatusSucc, Total: c.ExpVCSApplyStatusTotal, NoChanges: c.ExpVCSApplyNoChanges}),
				)
			}
		})
	}
}

// TestPlanCommandRunner_SilenceFlagsClearsPendingStatus tests that when silence flags are enabled
// and no projects are found, the pending status that was set earlier is cleared.
// This is a regression test for issue #5389 where PRs were getting stuck with pending status.
func TestPlanCommandRunner_SilenceFlagsClearsPendingStatus(t *testing.T) {
	// Test the specific scenario from issue #5389:
	// When silence flags are enabled and no projects match when_modified patterns,
	// the pending status should be cleared instead of leaving the PR stuck.

	// This test ensures that even when ATLANTIS_SILENCE_VCS_STATUS_NO_PLANS and
	// ATLANTIS_SILENCE_VCS_STATUS_NO_PROJECTS are true, we still update the status
	// to clear any pending state that was set earlier (e.g., in command_runner.go)

	t.Run("silence flags with no projects should not set any status", func(t *testing.T) {
		RegisterMockTestingT(t)

		_ = setup(t, func(tc *TestConfig) {
			tc.SilenceNoProjects = true
			tc.silenceVCSStatusNoProjects = true // This is the key flag
			tc.silenceVCSStatusNoPlans = true    // This is the key flag
		})

		modelPull := models.PullRequest{BaseRepo: testdata.GithubRepo, State: models.OpenPullState, Num: testdata.Pull.Num}
		scopeNull := metricstest.NewLoggingScope(t, logging.NewNoopLogger(t), "atlantis")

		ctx := &command.Context{
			User:     testdata.User,
			Log:      logging.NewNoopLogger(t),
			Scope:    scopeNull,
			Pull:     modelPull,
			HeadRepo: testdata.GithubRepo,
			Trigger:  command.AutoTrigger,
		}

		// Mock no projects found (simulating when_modified patterns not matching)
		When(projectCommandBuilder.BuildAutoplanCommands(ctx)).ThenReturn([]command.ProjectContext{}, nil)

		// This is the key test: when both conditions are true:
		// 1. Silence flags are enabled
		// 2. No projects are found
		// We should NOT set any VCS status at all

		// The plan runner is now configured with silence flags
		// When it finds no projects, it should not set any VCS status
		// because silence means no status checks at all

		// Run through the plan command (which will internally check for projects)
		cmd := &events.CommentCommand{Name: command.Plan}
		planCommandRunner.Run(ctx, cmd)

		// CRITICAL VERIFICATION: With silence flags enabled, no status should be set at all
		// This prevents any VCS status checks from being created (issue #5389)
		// The silence flags mean "don't create any status checks"
		commitUpdater.VerifyWasCalled(Never()).UpdateCombinedCount(
			Any[logging.SimpleLogging](),
			Any[models.Repo](),
			Any[models.PullRequest](),
			Any[models.CommitStatus](),
			Any[command.Name](),
			Any[models.ProjectCounts](),
		)
	})
}
func TestPlanCommandRunner_AutoplanFetchesPullStatus(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	RegisterMockTestingT(t)

	t.Run("autoplan fetches pull request status", func(t *testing.T) {
		tmp := t.TempDir()
		db, err := boltdb.New(tmp)
		t.Cleanup(func() {
			db.Close()
		})
		Ok(t, err)

		_ = setup(t, func(tc *TestConfig) {
			tc.database = db
		})

		scopeNull := metricstest.NewLoggingScope(t, logger, "atlantis")
		modelPull := models.PullRequest{BaseRepo: testdata.GithubRepo, State: models.OpenPullState, Num: testdata.Pull.Num}

		ctx := &command.Context{
			User:     testdata.User,
			Log:      logging.NewNoopLogger(t),
			Scope:    scopeNull,
			Pull:     modelPull,
			HeadRepo: testdata.GithubRepo,
			Trigger:  command.AutoTrigger,
		}

		expectedStatus := models.PullReqStatus{
			MergeableStatus: models.MergeableStatus{IsMergeable: true},
			ApprovalStatus:  models.ApprovalStatus{IsApproved: true},
		}

		When(pullReqStatusFetcher.FetchPullStatus(Any[logging.SimpleLogging](), Eq(modelPull))).ThenReturn(expectedStatus, nil)
		When(projectCommandBuilder.BuildAutoplanCommands(ctx)).ThenReturn([]command.ProjectContext{}, nil)

		cmd := &events.CommentCommand{Name: command.Plan}
		planCommandRunner.Run(ctx, cmd)

		// Verify FetchPullStatus was called
		pullReqStatusFetcher.VerifyWasCalledOnce().FetchPullStatus(Any[logging.SimpleLogging](), Eq(modelPull))

		// Verify the status was set on the context
		require.True(t, ctx.PullRequestStatus.MergeableStatus.IsMergeable, "PullRequestStatus.MergeableStatus.IsMergeable must be true")
		require.True(t, ctx.PullRequestStatus.ApprovalStatus.IsApproved, "PullRequestStatus.ApprovalStatus.IsApproved must be true")
	})

	t.Run("autoplan continues when FetchPullStatus returns error", func(t *testing.T) {
		tmp := t.TempDir()
		db, err := boltdb.New(tmp)
		t.Cleanup(func() {
			db.Close()
		})
		Ok(t, err)

		_ = setup(t, func(tc *TestConfig) {
			tc.database = db
		})

		scopeNull := metricstest.NewLoggingScope(t, logger, "atlantis")
		modelPull := models.PullRequest{BaseRepo: testdata.GithubRepo, State: models.OpenPullState, Num: testdata.Pull.Num}

		ctx := &command.Context{
			User:     testdata.User,
			Log:      logging.NewNoopLogger(t),
			Scope:    scopeNull,
			Pull:     modelPull,
			HeadRepo: testdata.GithubRepo,
			Trigger:  command.AutoTrigger,
		}

		When(pullReqStatusFetcher.FetchPullStatus(Any[logging.SimpleLogging](), Eq(modelPull))).ThenReturn(models.PullReqStatus{}, errors.New("api error"))
		When(projectCommandBuilder.BuildAutoplanCommands(ctx)).ThenReturn([]command.ProjectContext{
			{CommandName: command.Plan},
		}, nil)
		When(projectCommandRunner.Plan(Any[command.ProjectContext]())).ThenReturn(command.ProjectCommandOutput{PlanSuccess: &models.PlanSuccess{}})

		cmd := &events.CommentCommand{Name: command.Plan}
		planCommandRunner.Run(ctx, cmd)

		// Verify FetchPullStatus was called despite returning an error
		pullReqStatusFetcher.VerifyWasCalledOnce().FetchPullStatus(Any[logging.SimpleLogging](), Eq(modelPull))

		// Verify autoplan continued (Plan was still executed)
		projectCommandRunner.VerifyWasCalledOnce().Plan(Any[command.ProjectContext]())

		// Verify status defaults to false when FetchPullStatus errors
		require.False(t, ctx.PullRequestStatus.MergeableStatus.IsMergeable, "IsMergeable must default to false on error")
	})
}

func TestPlanCommandRunner_PendingApplyStatus(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	RegisterMockTestingT(t)

	cases := []struct {
		Description            string
		VCSType                models.VCSHostType
		PendingApplyFlag       bool
		ProjectResults         []command.ProjectCommandOutput
		ExpApplyStatus         models.CommitStatus
		ExpVCSApplyStatusTotal int
		ExpVCSApplyStatusSucc  int
		ExpVCSApplyNoChanges   int
		ExpShouldUpdateStatus  bool
	}{
		{
			Description:      "GitLab with flag enabled and unapplied plans should set pending status",
			VCSType:          models.Gitlab,
			PendingApplyFlag: true,
			ProjectResults: []command.ProjectCommandOutput{
				{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "Plan: 1 to add, 0 to change, 0 to destroy.",
					},
				},
			},
			ExpApplyStatus:         models.PendingCommitStatus,
			ExpVCSApplyStatusTotal: 1,
			ExpVCSApplyStatusSucc:  0,
			ExpShouldUpdateStatus:  true,
		},
		{
			Description:      "GitLab with flag disabled and unapplied plans should NOT update apply status",
			VCSType:          models.Gitlab,
			PendingApplyFlag: false,
			ProjectResults: []command.ProjectCommandOutput{
				{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "Plan: 1 to add, 0 to change, 0 to destroy.",
					},
				},
			},
			ExpShouldUpdateStatus: false,
		},
		{
			Description:      "GitHub with flag enabled should NOT update apply status (default behavior)",
			VCSType:          models.Github,
			PendingApplyFlag: true,
			ProjectResults: []command.ProjectCommandOutput{
				{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "Plan: 1 to add, 0 to change, 0 to destroy.",
					},
				},
			},
			ExpShouldUpdateStatus: false,
		},
		{
			Description:      "GitLab with all plans applied should set success status",
			VCSType:          models.Gitlab,
			PendingApplyFlag: true,
			ProjectResults: []command.ProjectCommandOutput{
				{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "No changes. Infrastructure is up-to-date.",
					},
				},
			},
			ExpApplyStatus:         models.SuccessCommitStatus,
			ExpVCSApplyStatusTotal: 1,
			ExpVCSApplyStatusSucc:  1,
			ExpVCSApplyNoChanges:   1,
			ExpShouldUpdateStatus:  true,
		},
		{
			Description:      "Bitbucket with flag enabled should NOT update apply status",
			VCSType:          models.BitbucketCloud,
			PendingApplyFlag: true,
			ProjectResults: []command.ProjectCommandOutput{
				{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "Plan: 1 to add, 0 to change, 0 to destroy.",
					},
				},
			},
			ExpShouldUpdateStatus: false,
		},
	}

	for _, c := range cases {
		t.Run(c.Description, func(t *testing.T) {
			tmp := t.TempDir()
			db, err := boltdb.New(tmp)
			t.Cleanup(func() {
				db.Close()
			})
			Ok(t, err)

			_ = setup(t, func(tc *TestConfig) {
				tc.database = db
				tc.PendingApplyStatus = c.PendingApplyFlag
			})

			scopeNull := metricstest.NewLoggingScope(t, logger, "atlantis")

			// Create repo with the appropriate VCS type
			repo := testdata.GithubRepo
			repo.VCSHost = models.VCSHost{
				Type: c.VCSType,
			}

			modelPull := models.PullRequest{
				BaseRepo: repo,
				State:    models.OpenPullState,
				Num:      testdata.Pull.Num,
			}

			cmd := &events.CommentCommand{Name: command.Plan}

			ctx := &command.Context{
				User:     testdata.User,
				Log:      logging.NewNoopLogger(t),
				Scope:    scopeNull,
				Pull:     modelPull,
				HeadRepo: repo,
				Trigger:  command.CommentTrigger,
			}

			projectContexts := []command.ProjectContext{
				{
					CommandName: command.Plan,
					RepoRelDir:  "mydir",
				},
			}

			When(projectCommandBuilder.BuildPlanCommands(ctx, cmd)).ThenReturn(projectContexts, nil)
			When(projectCommandRunner.Plan(projectContexts[0])).ThenReturn(c.ProjectResults[0])

			planCommandRunner.Run(ctx, cmd)

			// Verify based on whether we expect a status update
			if c.ExpShouldUpdateStatus {
				commitUpdater.VerifyWasCalledOnce().UpdateCombinedCount(
					Any[logging.SimpleLogging](),
					Any[models.Repo](),
					Any[models.PullRequest](),
					Eq[models.CommitStatus](c.ExpApplyStatus),
					Eq[command.Name](command.Apply),
					Eq(models.ProjectCounts{Success: c.ExpVCSApplyStatusSucc, Total: c.ExpVCSApplyStatusTotal, NoChanges: c.ExpVCSApplyNoChanges}),
				)
			} else {
				// Verify that UpdateCombinedCount was NOT called for Apply command
				commitUpdater.VerifyWasCalled(Never()).UpdateCombinedCount(
					Any[logging.SimpleLogging](),
					Any[models.Repo](),
					Any[models.PullRequest](),
					Any[models.CommitStatus](),
					Eq[command.Name](command.Apply),
					Any[models.ProjectCounts](),
				)
			}
		})
	}
}

// A callback at the durable write boundary makes ordering deterministic without
// racing a VCS poll against the plan command.
type observingPlanDatabase struct {
	db.Database
	beforeWrite func()
	writeErr    error
	persisted   bool
	writes      [][]command.ProjectResult
}

func (d *observingPlanDatabase) UpdatePullWithResults(pull models.PullRequest, results []command.ProjectResult) (models.PullStatus, error) {
	d.writes = append(d.writes, append([]command.ProjectResult(nil), results...))
	d.beforeWrite()
	if d.writeErr != nil {
		return models.PullStatus{}, d.writeErr
	}
	status, err := d.Database.UpdatePullWithResults(pull, results)
	d.persisted = err == nil
	return status, err
}

// A completed sequential plan should be durably visible before the next plan starts.
func TestPlanCommandRunner_SequentialProjectProgress(t *testing.T) {
	for _, auto := range []bool{false, true} {
		name := "manual"
		if auto {
			name = "autoplan"
		}
		t.Run(name, func(t *testing.T) {
			RegisterMockTestingT(t)
			storage, err := boltdb.New(t.TempDir())
			Ok(t, err)
			t.Cleanup(func() { storage.Close() })
			database := &observingPlanDatabase{Database: storage, beforeWrite: func() {}}
			setter := mocks.NewMockJobURLSetter()
			messages := mocks.NewMockJobMessageSender()
			setup(t, func(tc *TestConfig) {
				tc.database = database
				tc.planRunnerWrapper = func(r events.ProjectCommandRunner) events.ProjectPlanCommandRunner {
					return events.NewInstrumentedProjectCommandRunner(metricstest.NewLoggingScope(t, logging.NewNoopLogger(t), "atlantis"), &events.ProjectOutputWrapper{ProjectCommandRunner: r, JobURLSetter: setter, JobMessageSender: messages})
				}
			})
			ctx := &command.Context{Log: logging.NewNoopLogger(t), Pull: testdata.Pull, HeadRepo: testdata.GithubRepo, Scope: metricstest.NewLoggingScope(t, logging.NewNoopLogger(t), "atlantis")}
			if auto {
				ctx.Trigger = command.AutoTrigger
			} else {
				ctx.Trigger = command.CommentTrigger
			}
			cmd := &events.CommentCommand{Name: command.Plan, RepoRelDir: "projectA"}
			first := command.ProjectContext{CommandName: command.Plan, RepoRelDir: "projectA", Workspace: "default", Log: ctx.Log}
			second := command.ProjectContext{CommandName: command.Plan, RepoRelDir: "projectB", Workspace: "default", Log: ctx.Log}
			projects := []command.ProjectContext{first, second}
			When(projectCommandBuilder.BuildPlanCommands(ctx, cmd)).ThenReturn(projects, nil)
			When(projectCommandBuilder.BuildAutoplanCommands(ctx)).ThenReturn(projects, nil)
			When(projectCommandRunner.Plan(Any[command.ProjectContext]())).ThenReturn(command.ProjectCommandOutput{PlanSuccess: &models.PlanSuccess{}})
			When(projectCommandRunner.Plan(Eq(second))).Then(func([]Param) ReturnValues {
				stored, err := database.GetPullStatus(ctx.Pull)
				Ok(t, err)
				require.NotNil(t, stored)
				require.Len(t, stored.Projects, 1, "first project must be persisted before the second starts")
				Equals(t, "projectA", stored.Projects[0].RepoRelDir)
				setter.VerifyWasCalledOnce().SetJobURLWithStatus(Eq(first), Eq(command.Plan), Eq(models.SuccessCommitStatus), Any[*command.ProjectCommandOutput]())
				commitUpdater.VerifyWasCalled(Never()).UpdateCombinedCount(Any[logging.SimpleLogging](), Any[models.Repo](), Any[models.PullRequest](), Eq(models.SuccessCommitStatus), Eq(command.Plan), Any[models.ProjectCounts]())
				return ReturnValues{command.ProjectCommandOutput{PlanSuccess: &models.PlanSuccess{}}}
			})
			planCommandRunner.Run(ctx, cmd)
			setter.VerifyWasCalledOnce().SetJobURLWithStatus(Eq(second), Eq(command.Plan), Eq(models.SuccessCommitStatus), Any[*command.ProjectCommandOutput]())
			require.Len(t, database.writes, 2)
			require.Len(t, database.writes[0], 1)
			require.Len(t, database.writes[1], 1, "final write must not re-submit completed projects")
			Equals(t, "projectB", database.writes[1][0].RepoRelDir)
		})
	}
}

func TestPlanCommandRunner_IncrementalPersistenceFailure(t *testing.T) {
	for _, failAt := range []int{1, 2} {
		t.Run(fmt.Sprintf("write_%d", failAt), func(t *testing.T) {
			RegisterMockTestingT(t)
			storage, err := boltdb.New(t.TempDir())
			Ok(t, err)
			t.Cleanup(func() { storage.Close() })
			database := &observingPlanDatabase{Database: storage}
			writes := 0
			database.beforeWrite = func() {
				writes++
				if writes == failAt {
					database.writeErr = errors.New("disk full")
				}
			}
			setter := mocks.NewMockJobURLSetter()
			messages := mocks.NewMockJobMessageSender()
			setup(t, func(tc *TestConfig) {
				tc.database = database
				tc.planRunnerWrapper = func(r events.ProjectCommandRunner) events.ProjectPlanCommandRunner {
					return events.NewInstrumentedProjectCommandRunner(metricstest.NewLoggingScope(t, logging.NewNoopLogger(t), "atlantis"), &events.ProjectOutputWrapper{ProjectCommandRunner: r, JobURLSetter: setter, JobMessageSender: messages})
				}
			})
			ctx := &command.Context{Log: logging.NewNoopLogger(t), Pull: testdata.Pull, HeadRepo: testdata.GithubRepo, Scope: metricstest.NewLoggingScope(t, logging.NewNoopLogger(t), "atlantis"), Trigger: command.CommentTrigger}
			cmd := &events.CommentCommand{Name: command.Plan, RepoRelDir: "projectA"}
			first := command.ProjectContext{CommandName: command.Plan, RepoRelDir: "projectA", Workspace: "default", Log: ctx.Log}
			second := command.ProjectContext{CommandName: command.Plan, RepoRelDir: "projectB", Workspace: "default", Log: ctx.Log}
			When(projectCommandBuilder.BuildPlanCommands(ctx, cmd)).ThenReturn([]command.ProjectContext{first, second}, nil)
			When(projectCommandRunner.Plan(Any[command.ProjectContext]())).ThenReturn(command.ProjectCommandOutput{PlanSuccess: &models.PlanSuccess{}})
			planCommandRunner.Run(ctx, cmd)
			Equals(t, failAt, writes)
			Assert(t, ctx.CommandHasErrors, "persistence failure must fail the command")
			setter.VerifyWasCalledOnce().SetJobURLWithStatus(Eq(first), Eq(command.Plan), Eq(map[int]models.CommitStatus{1: models.FailedCommitStatus, 2: models.SuccessCommitStatus}[failAt]), Any[*command.ProjectCommandOutput]())
			setter.VerifyWasCalled(Never()).SetJobURLWithStatus(Eq(first), Eq(command.Plan), Eq(map[int]models.CommitStatus{1: models.SuccessCommitStatus, 2: models.FailedCommitStatus}[failAt]), Any[*command.ProjectCommandOutput]())
			if failAt == 1 {
				projectCommandRunner.VerifyWasCalled(Never()).Plan(Eq(second))
				setter.VerifyWasCalled(Never()).SetJobURLWithStatus(Eq(second), Eq(command.Plan), Eq(models.SuccessCommitStatus), Any[*command.ProjectCommandOutput]())
			} else {
				projectCommandRunner.VerifyWasCalledOnce().Plan(Eq(second))
				setter.VerifyWasCalledOnce().SetJobURLWithStatus(Eq(second), Eq(command.Plan), Eq(models.FailedCommitStatus), Any[*command.ProjectCommandOutput]())
			}
			for _, name := range []command.Name{command.Plan, command.Apply} {
				commitUpdater.VerifyWasCalledOnce().UpdateCombined(Any[logging.SimpleLogging](), Any[models.Repo](), Any[models.PullRequest](), Eq(models.FailedCommitStatus), Eq(name))
			}
		})
	}
}

func TestPlanCommandRunner_ParallelGroupProgress(t *testing.T) {
	RegisterMockTestingT(t)
	storage, err := boltdb.New(t.TempDir())
	Ok(t, err)
	t.Cleanup(func() { storage.Close() })
	writes := 0
	database := &observingPlanDatabase{Database: storage, beforeWrite: func() { writes++ }}
	setter := mocks.NewMockJobURLSetter()
	messages := mocks.NewMockJobMessageSender()
	setup(t, func(tc *TestConfig) {
		tc.database = database
		tc.parallelPoolSize = 2
		tc.planRunnerWrapper = func(r events.ProjectCommandRunner) events.ProjectPlanCommandRunner {
			return events.NewInstrumentedProjectCommandRunner(metricstest.NewLoggingScope(t, logging.NewNoopLogger(t), "atlantis"), &events.ProjectOutputWrapper{ProjectCommandRunner: r, JobURLSetter: setter, JobMessageSender: messages})
		}
	})
	ctx := &command.Context{Log: logging.NewNoopLogger(t), Pull: testdata.Pull, HeadRepo: testdata.GithubRepo, Scope: metricstest.NewLoggingScope(t, logging.NewNoopLogger(t), "atlantis"), Trigger: command.CommentTrigger}
	cmd := &events.CommentCommand{Name: command.Plan, RepoRelDir: "projectA"}
	first := command.ProjectContext{CommandName: command.Plan, RepoRelDir: "projectA", Workspace: "default", Log: ctx.Log, ParallelPlanEnabled: true}
	second := command.ProjectContext{CommandName: command.Plan, RepoRelDir: "projectB", Workspace: "default", Log: ctx.Log, ParallelPlanEnabled: true}
	third := command.ProjectContext{CommandName: command.Plan, RepoRelDir: "projectC", Workspace: "default", Log: ctx.Log, ParallelPlanEnabled: true, ExecutionOrderGroup: 1}
	When(projectCommandBuilder.BuildPlanCommands(ctx, cmd)).ThenReturn([]command.ProjectContext{first, second, third}, nil)
	When(projectCommandRunner.Plan(Any[command.ProjectContext]())).ThenReturn(command.ProjectCommandOutput{PlanSuccess: &models.PlanSuccess{}})
	When(projectCommandRunner.Plan(Eq(third))).Then(func([]Param) ReturnValues {
		Equals(t, 2, writes)
		stored, err := database.GetPullStatus(ctx.Pull)
		Ok(t, err)
		require.NotNil(t, stored)
		require.Len(t, stored.Projects, 2)
		got := map[string]bool{}
		for _, project := range stored.Projects {
			got[project.RepoRelDir] = true
		}
		Assert(t, got["projectA"] && got["projectB"], "first parallel group must be durable before next group")
		for _, project := range []command.ProjectContext{first, second} {
			setter.VerifyWasCalledOnce().SetJobURLWithStatus(Eq(project), Eq(command.Plan), Eq(models.SuccessCommitStatus), Any[*command.ProjectCommandOutput]())
		}
		commitUpdater.VerifyWasCalled(Never()).UpdateCombinedCount(Any[logging.SimpleLogging](), Any[models.Repo](), Any[models.PullRequest](), Eq(models.SuccessCommitStatus), Eq(command.Plan), Any[models.ProjectCounts]())
		return ReturnValues{command.ProjectCommandOutput{PlanSuccess: &models.PlanSuccess{}}}
	})
	planCommandRunner.Run(ctx, cmd)
	Equals(t, 3, writes)
	setter.VerifyWasCalledOnce().SetJobURLWithStatus(Eq(third), Eq(command.Plan), Eq(models.SuccessCommitStatus), Any[*command.ProjectCommandOutput]())
}

func TestPlanCommandRunner_ParallelProjectProgress(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("writeFailure=%t", fail), func(t *testing.T) {
			RegisterMockTestingT(t)
			storage, err := boltdb.New(t.TempDir())
			Ok(t, err)
			t.Cleanup(func() { storage.Close() })
			database := &observingPlanDatabase{Database: storage, beforeWrite: func() {}}
			if fail {
				database.writeErr = errors.New("disk full")
			}
			setter := mocks.NewMockJobURLSetter()
			messages := mocks.NewMockJobMessageSender()
			setup(t, func(tc *TestConfig) {
				tc.database = database
				tc.parallelPoolSize = 2
				tc.planRunnerWrapper = func(r events.ProjectCommandRunner) events.ProjectPlanCommandRunner {
					return events.NewInstrumentedProjectCommandRunner(metricstest.NewLoggingScope(t, logging.NewNoopLogger(t), "atlantis"), &events.ProjectOutputWrapper{ProjectCommandRunner: r, JobURLSetter: setter, JobMessageSender: messages})
				}
			})
			ctx := &command.Context{Log: logging.NewNoopLogger(t), Pull: testdata.Pull, HeadRepo: testdata.GithubRepo, Scope: metricstest.NewLoggingScope(t, logging.NewNoopLogger(t), "atlantis"), Trigger: command.CommentTrigger}
			cmd := &events.CommentCommand{Name: command.Plan, RepoRelDir: "projectA"}
			first := command.ProjectContext{CommandName: command.Plan, RepoRelDir: "projectA", Workspace: "default", Log: ctx.Log, ParallelPlanEnabled: true}
			second := command.ProjectContext{CommandName: command.Plan, RepoRelDir: "projectB", Workspace: "default", Log: ctx.Log, ParallelPlanEnabled: true}
			When(projectCommandBuilder.BuildPlanCommands(ctx, cmd)).ThenReturn([]command.ProjectContext{first, second}, nil)

			secondStarted := make(chan struct{})
			releaseSecond := make(chan struct{})
			firstPublished := make(chan struct{})
			When(projectCommandRunner.Plan(Eq(first))).Then(func([]Param) ReturnValues {
				<-secondStarted
				return ReturnValues{command.ProjectCommandOutput{PlanSuccess: &models.PlanSuccess{}}}
			})
			When(projectCommandRunner.Plan(Eq(second))).Then(func([]Param) ReturnValues {
				close(secondStarted)
				<-releaseSecond
				return ReturnValues{command.ProjectCommandOutput{PlanSuccess: &models.PlanSuccess{}}}
			})
			When(setter.SetJobURLWithStatus(Eq(first), Eq(command.Plan), Eq(models.SuccessCommitStatus), Any[*command.ProjectCommandOutput]())).Then(func([]Param) ReturnValues {
				close(firstPublished)
				return ReturnValues{nil}
			})
			writeStarted := make(chan struct{})
			if fail {
				database.beforeWrite = func() { close(writeStarted) }
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				planCommandRunner.Run(ctx, cmd)
			}()
			defer func() {
				close(releaseSecond)
				<-done
				if fail {
					setter.VerifyWasCalled(Never()).SetJobURLWithStatus(Eq(first), Eq(command.Plan), Eq(models.SuccessCommitStatus), Any[*command.ProjectCommandOutput]())
					setter.VerifyWasCalledOnce().SetJobURLWithStatus(Eq(first), Eq(command.Plan), Eq(models.FailedCommitStatus), Any[*command.ProjectCommandOutput]())
					Assert(t, ctx.CommandHasErrors, "persistence failure must fail the command")
				}
			}()
			checkpoint := firstPublished
			if fail {
				checkpoint = writeStarted
			}
			select {
			case <-checkpoint:
			case <-time.After(5 * time.Second):
				t.Fatal("project A did not reach its checkpoint while project B was running")
			}
			stored, err := database.GetPullStatus(ctx.Pull)
			Ok(t, err)
			if fail {
				require.Nil(t, stored)
			} else {
				require.NotNil(t, stored)
				require.Len(t, stored.Projects, 1)
				Equals(t, "projectA", stored.Projects[0].RepoRelDir)
			}
			commitUpdater.VerifyWasCalled(Never()).UpdateCombinedCount(Any[logging.SimpleLogging](), Any[models.Repo](), Any[models.PullRequest](), Eq(models.SuccessCommitStatus), Eq(command.Plan), Any[models.ProjectCounts]())
		})
	}
}

func TestPlanCommandRunner_AutomergeKeepsCommandWidePersistence(t *testing.T) {
	RegisterMockTestingT(t)
	storage, err := boltdb.New(t.TempDir())
	Ok(t, err)
	t.Cleanup(func() { storage.Close() })
	writes := 0
	database := &observingPlanDatabase{Database: storage, beforeWrite: func() { writes++ }}
	setter := mocks.NewMockJobURLSetter()
	messages := mocks.NewMockJobMessageSender()
	setup(t, func(tc *TestConfig) {
		tc.database = database
		tc.planRunnerWrapper = func(r events.ProjectCommandRunner) events.ProjectPlanCommandRunner {
			return events.NewInstrumentedProjectCommandRunner(metricstest.NewLoggingScope(t, logging.NewNoopLogger(t), "atlantis"), &events.ProjectOutputWrapper{ProjectCommandRunner: r, JobURLSetter: setter, JobMessageSender: messages})
		}
	})
	ctx := &command.Context{Log: logging.NewNoopLogger(t), Pull: testdata.Pull, HeadRepo: testdata.GithubRepo, Scope: metricstest.NewLoggingScope(t, logging.NewNoopLogger(t), "atlantis"), Trigger: command.CommentTrigger}
	cmd := &events.CommentCommand{Name: command.Plan, RepoRelDir: "projectA"}
	first := command.ProjectContext{CommandName: command.Plan, RepoRelDir: "projectA", Workspace: "default", Log: ctx.Log, AutomergeEnabled: true}
	second := command.ProjectContext{CommandName: command.Plan, RepoRelDir: "projectB", Workspace: "default", Log: ctx.Log, AutomergeEnabled: true}
	When(projectCommandBuilder.BuildPlanCommands(ctx, cmd)).ThenReturn([]command.ProjectContext{first, second}, nil)
	When(projectCommandRunner.Plan(Any[command.ProjectContext]())).ThenReturn(command.ProjectCommandOutput{PlanSuccess: &models.PlanSuccess{}})
	When(projectCommandRunner.Plan(Eq(second))).Then(func([]Param) ReturnValues {
		Equals(t, 0, writes)
		setter.VerifyWasCalled(Never()).SetJobURLWithStatus(Eq(first), Eq(command.Plan), Eq(models.SuccessCommitStatus), Any[*command.ProjectCommandOutput]())
		return ReturnValues{command.ProjectCommandOutput{PlanSuccess: &models.PlanSuccess{}}}
	})
	planCommandRunner.Run(ctx, cmd)
	Equals(t, 1, writes)
	setter.VerifyWasCalledOnce().SetJobURLWithStatus(Eq(first), Eq(command.Plan), Eq(models.SuccessCommitStatus), Any[*command.ProjectCommandOutput]())
}

func TestPlanCommandRunner_NewRevisionPreservesLaterProjectApprovals(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("writeFailure=%t", fail), func(t *testing.T) {
			RegisterMockTestingT(t)
			storage, err := boltdb.New(t.TempDir())
			Ok(t, err)
			t.Cleanup(func() { storage.Close() })
			oldPull := testdata.Pull
			oldPull.HeadCommit = "old-head"
			pull := oldPull
			pull.HeadCommit = "new-head"
			approvals := []models.PolicySetApproval{{Approver: "reviewer", Hashes: []string{"policy-hash"}}}
			_, err = storage.UpdatePullWithResults(oldPull, []command.ProjectResult{{
				Command: command.PolicyCheck, RepoRelDir: "projectB", Workspace: "default",
				ProjectCommandOutput: command.ProjectCommandOutput{PolicyCheckResults: &models.PolicyCheckResults{
					PolicySetResults: []models.PolicySetResult{{PolicySetName: "policy", Approvals: approvals}},
				}},
			}})
			Ok(t, err)

			database := &observingPlanDatabase{Database: storage, beforeWrite: func() {}}
			if fail {
				database.writeErr = errors.New("disk full")
			}
			setup(t, func(tc *TestConfig) { tc.database = database })
			ctx := &command.Context{Log: logging.NewNoopLogger(t), Pull: pull, HeadRepo: testdata.GithubRepo, Scope: metricstest.NewLoggingScope(t, logging.NewNoopLogger(t), "atlantis"), Trigger: command.CommentTrigger}
			cmd := &events.CommentCommand{Name: command.Plan, RepoRelDir: "projectA"}
			first := command.ProjectContext{CommandName: command.Plan, RepoRelDir: "projectA", Workspace: "default", Log: ctx.Log}
			second := command.ProjectContext{CommandName: command.Plan, RepoRelDir: "projectB", Workspace: "default", Log: ctx.Log}
			When(projectCommandBuilder.BuildPlanCommands(ctx, cmd)).ThenReturn([]command.ProjectContext{first, second}, nil)
			When(projectCommandRunner.Plan(Any[command.ProjectContext]())).ThenReturn(command.ProjectCommandOutput{PlanSuccess: &models.PlanSuccess{}})
			When(projectCommandRunner.Plan(Eq(second))).Then(func([]Param) ReturnValues {
				require.Empty(t, database.writes)
				return ReturnValues{command.ProjectCommandOutput{PlanSuccess: &models.PlanSuccess{}}}
			})
			planCommandRunner.Run(ctx, cmd)
			require.Len(t, database.writes, 1)
			require.Len(t, database.writes[0], 2)

			stored, err := storage.GetPullStatus(pull)
			Ok(t, err)
			require.NotNil(t, stored)
			wantHead := pull.HeadCommit
			if fail {
				wantHead = oldPull.HeadCommit
			}
			Equals(t, wantHead, stored.Pull.HeadCommit)
			for _, project := range stored.Projects {
				if project.RepoRelDir == "projectB" {
					require.Len(t, project.PolicyStatus, 1)
					Equals(t, approvals, project.PolicyStatus[0].Approvals)
					return
				}
			}
			t.Fatal("project B's policy approval disappeared")
		})
	}
}

// An abort ends the command after the current group, retaining its results.
func TestPlanCommandRunner_AbortedParallelGroupPersistsPartialResults(t *testing.T) {
	RegisterMockTestingT(t)
	storage, err := boltdb.New(t.TempDir())
	Ok(t, err)
	t.Cleanup(func() { storage.Close() })
	writes := 0
	database := &observingPlanDatabase{Database: storage, beforeWrite: func() { writes++ }}
	setter := mocks.NewMockJobURLSetter()
	messages := mocks.NewMockJobMessageSender()
	setup(t, func(tc *TestConfig) {
		tc.database = database
		tc.parallelPoolSize = 2
		tc.planRunnerWrapper = func(r events.ProjectCommandRunner) events.ProjectPlanCommandRunner {
			return events.NewInstrumentedProjectCommandRunner(metricstest.NewLoggingScope(t, logging.NewNoopLogger(t), "atlantis"), &events.ProjectOutputWrapper{ProjectCommandRunner: r, JobURLSetter: setter, JobMessageSender: messages})
		}
	})
	ctx := &command.Context{Log: logging.NewNoopLogger(t), Pull: testdata.Pull, HeadRepo: testdata.GithubRepo, Scope: metricstest.NewLoggingScope(t, logging.NewNoopLogger(t), "atlantis"), Trigger: command.CommentTrigger}
	cmd := &events.CommentCommand{Name: command.Plan, RepoRelDir: "projectA"}
	first := command.ProjectContext{CommandName: command.Plan, RepoRelDir: "projectA", Workspace: "default", Log: ctx.Log, ParallelPlanEnabled: true, AbortOnExecutionOrderFail: true}
	second := command.ProjectContext{CommandName: command.Plan, RepoRelDir: "projectB", Workspace: "default", Log: ctx.Log, ParallelPlanEnabled: true, AbortOnExecutionOrderFail: true}
	third := command.ProjectContext{CommandName: command.Plan, RepoRelDir: "projectC", Workspace: "default", Log: ctx.Log, ParallelPlanEnabled: true, AbortOnExecutionOrderFail: true, ExecutionOrderGroup: 1}
	When(projectCommandBuilder.BuildPlanCommands(ctx, cmd)).ThenReturn([]command.ProjectContext{first, second, third}, nil)
	When(projectCommandRunner.Plan(Eq(first))).ThenReturn(command.ProjectCommandOutput{PlanSuccess: &models.PlanSuccess{}})
	When(projectCommandRunner.Plan(Eq(second))).ThenReturn(command.ProjectCommandOutput{Error: errors.New("bad plan")})
	planCommandRunner.Run(ctx, cmd)
	Equals(t, 3, writes)
	Assert(t, ctx.CommandHasErrors, "the partial command must fail")
	projectCommandRunner.VerifyWasCalled(Never()).Plan(Eq(third))
	setter.VerifyWasCalledOnce().SetJobURLWithStatus(Eq(first), Eq(command.Plan), Eq(models.SuccessCommitStatus), Any[*command.ProjectCommandOutput]())
	stored, err := database.GetPullStatus(ctx.Pull)
	Ok(t, err)
	require.NotNil(t, stored)
	require.Len(t, stored.Projects, 2, "both completed project results must be persisted")
}

func TestPlanCommandRunner_LaterPlanFailureKeepsEarlierSuccess(t *testing.T) {
	RegisterMockTestingT(t)
	storage, err := boltdb.New(t.TempDir())
	Ok(t, err)
	t.Cleanup(func() { storage.Close() })
	database := &observingPlanDatabase{Database: storage, beforeWrite: func() {}}
	setter := mocks.NewMockJobURLSetter()
	messages := mocks.NewMockJobMessageSender()
	setup(t, func(tc *TestConfig) {
		tc.database = database
		tc.planRunnerWrapper = func(r events.ProjectCommandRunner) events.ProjectPlanCommandRunner {
			return events.NewInstrumentedProjectCommandRunner(metricstest.NewLoggingScope(t, logging.NewNoopLogger(t), "atlantis"), &events.ProjectOutputWrapper{ProjectCommandRunner: r, JobURLSetter: setter, JobMessageSender: messages})
		}
	})
	ctx := &command.Context{Log: logging.NewNoopLogger(t), Pull: testdata.Pull, HeadRepo: testdata.GithubRepo, Scope: metricstest.NewLoggingScope(t, logging.NewNoopLogger(t), "atlantis"), Trigger: command.CommentTrigger}
	cmd := &events.CommentCommand{Name: command.Plan, RepoRelDir: "projectA"}
	first := command.ProjectContext{CommandName: command.Plan, RepoRelDir: "projectA", Workspace: "default", Log: ctx.Log}
	second := command.ProjectContext{CommandName: command.Plan, RepoRelDir: "projectB", Workspace: "default", Log: ctx.Log}
	When(projectCommandBuilder.BuildPlanCommands(ctx, cmd)).ThenReturn([]command.ProjectContext{first, second}, nil)
	When(projectCommandRunner.Plan(Any[command.ProjectContext]())).ThenReturn(command.ProjectCommandOutput{PlanSuccess: &models.PlanSuccess{}})
	When(projectCommandRunner.Plan(Eq(second))).ThenReturn(command.ProjectCommandOutput{Error: errors.New("bad plan")})
	planCommandRunner.Run(ctx, cmd)
	Assert(t, ctx.CommandHasErrors, "later failure must fail command")
	setter.VerifyWasCalledOnce().SetJobURLWithStatus(Eq(first), Eq(command.Plan), Eq(models.SuccessCommitStatus), Any[*command.ProjectCommandOutput]())
	setter.VerifyWasCalled(Never()).SetJobURLWithStatus(Eq(first), Eq(command.Plan), Eq(models.FailedCommitStatus), Any[*command.ProjectCommandOutput]())
	setter.VerifyWasCalledOnce().SetJobURLWithStatus(Eq(second), Eq(command.Plan), Eq(models.FailedCommitStatus), Any[*command.ProjectCommandOutput]())
	stored, err := database.GetPullStatus(ctx.Pull)
	Ok(t, err)
	require.NotNil(t, stored)
	require.Len(t, stored.Projects, 2)
	commitUpdater.VerifyWasCalledOnce().UpdateCombinedCount(Any[logging.SimpleLogging](), Any[models.Repo](), Any[models.PullRequest](), Eq(models.FailedCommitStatus), Eq(command.Plan), Any[models.ProjectCounts]())
}

func TestPlanCommandRunner_PersistenceBeforePublication(t *testing.T) {
	for _, auto := range []bool{false, true} {
		for _, fail := range []bool{false, true} {
			name := "manual"
			if auto {
				name = "autoplan"
			}
			if fail {
				name += "_write_failure"
			}
			t.Run(name, func(t *testing.T) {
				RegisterMockTestingT(t)
				storage, err := boltdb.New(t.TempDir())
				Ok(t, err)
				t.Cleanup(func() { storage.Close() })
				database := &observingPlanDatabase{Database: storage}
				if fail {
					database.writeErr = errors.New("disk full")
				}
				setter := mocks.NewMockJobURLSetter()
				messages := mocks.NewMockJobMessageSender()
				vcsClient := setup(t, func(tc *TestConfig) {
					tc.database = database
					tc.planRunnerWrapper = func(r events.ProjectCommandRunner) events.ProjectPlanCommandRunner {
						return events.NewInstrumentedProjectCommandRunner(metricstest.NewLoggingScope(t, logging.NewNoopLogger(t), "atlantis"), &events.ProjectOutputWrapper{ProjectCommandRunner: r, JobURLSetter: setter, JobMessageSender: messages})
					}
				})
				ctx := &command.Context{Log: logging.NewNoopLogger(t), Pull: testdata.Pull, HeadRepo: testdata.GithubRepo, Scope: metricstest.NewLoggingScope(t, logging.NewNoopLogger(t), "atlantis")}
				if auto {
					ctx.Trigger = command.AutoTrigger
				} else {
					ctx.Trigger = command.CommentTrigger
				}
				cmd := &events.CommentCommand{Name: command.Plan, RepoRelDir: "project"}
				project := command.ProjectContext{CommandName: command.Plan, RepoRelDir: "project", Workspace: "default", Log: ctx.Log}
				When(projectCommandBuilder.BuildPlanCommands(ctx, cmd)).ThenReturn([]command.ProjectContext{project}, nil)
				When(projectCommandBuilder.BuildAutoplanCommands(ctx)).ThenReturn([]command.ProjectContext{project}, nil)
				When(projectCommandRunner.Plan(Any[command.ProjectContext]())).ThenReturn(command.ProjectCommandOutput{PlanSuccess: &models.PlanSuccess{}})
				database.beforeWrite = func() {
					setter.VerifyWasCalled(Never()).SetJobURLWithStatus(Any[command.ProjectContext](), Eq(command.Plan), Eq(models.SuccessCommitStatus), Any[*command.ProjectCommandOutput]())
					vcsClient.VerifyWasCalled(Never()).CreateComment(Any[logging.SimpleLogging](), Any[models.Repo](), Any[int](), Any[string](), Any[string]())
					commitUpdater.VerifyWasCalled(Never()).UpdateCombinedCount(Any[logging.SimpleLogging](), Any[models.Repo](), Any[models.PullRequest](), Eq(models.SuccessCommitStatus), Eq(command.Plan), Any[models.ProjectCounts]())
				}
				When(setter.SetJobURLWithStatus(Any[command.ProjectContext](), Eq(command.Plan), Eq(models.SuccessCommitStatus), Any[*command.ProjectCommandOutput]())).Then(func([]Param) ReturnValues {
					Assert(t, database.persisted, "project success must follow persistence")
					return ReturnValues{nil}
				})
				planCommandRunner.Run(ctx, cmd)
				Equals(t, !fail, database.persisted)
				if fail {
					Assert(t, ctx.CommandHasErrors, "persistence failure must fail the command")
					setter.VerifyWasCalledOnce().SetJobURLWithStatus(Any[command.ProjectContext](), Eq(command.Plan), Eq(models.FailedCommitStatus), Any[*command.ProjectCommandOutput]())
					setter.VerifyWasCalled(Never()).SetJobURLWithStatus(Any[command.ProjectContext](), Eq(command.Plan), Eq(models.SuccessCommitStatus), Any[*command.ProjectCommandOutput]())
					for _, name := range []command.Name{command.Plan, command.Apply} {
						commitUpdater.VerifyWasCalledOnce().UpdateCombined(Any[logging.SimpleLogging](), Any[models.Repo](), Any[models.PullRequest](), Eq(models.FailedCommitStatus), Eq(name))
					}
					_, _, _, comment, _ := vcsClient.VerifyWasCalledOnce().CreateComment(Any[logging.SimpleLogging](), Any[models.Repo](), Any[int](), Any[string](), Any[string]()).GetCapturedArguments()
					Assert(t, strings.Contains(comment, "disk full") && strings.Contains(comment, "atlantis plan"), "expected actionable persistence error: %s", comment)
				} else {
					setter.VerifyWasCalledOnce().SetJobURLWithStatus(Any[command.ProjectContext](), Eq(command.Plan), Eq(models.SuccessCommitStatus), Any[*command.ProjectCommandOutput]())
				}
			})
		}
	}
}
