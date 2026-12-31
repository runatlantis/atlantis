// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package runtime_test

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	version "github.com/hashicorp/go-version"
	. "github.com/petergtz/pegomock/v4"
	"github.com/runatlantis/atlantis/server/core/artifacts"
	"github.com/runatlantis/atlantis/server/core/runtime"
	runtimemocks "github.com/runatlantis/atlantis/server/core/runtime/mocks"
	runtimemodels "github.com/runatlantis/atlantis/server/core/runtime/models"
	tf "github.com/runatlantis/atlantis/server/core/terraform"
	"github.com/runatlantis/atlantis/server/core/terraform/mocks"
	tfclientmocks "github.com/runatlantis/atlantis/server/core/terraform/tfclient/mocks"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/logging"

	. "github.com/runatlantis/atlantis/testing"
)

func TestRun_NoDir(t *testing.T) {
	o := runtime.ApplyStepRunner{
		TerraformExecutor: nil,
		PlanStore:         &runtime.LocalPlanStore{},
	}
	_, err := o.Run(command.ProjectContext{
		RepoRelDir: ".",
		Workspace:  "workspace",
	}, nil, "/nonexistent/path", map[string]string(nil))
	ErrEquals(t, "no plan found at path \".\" and workspace \"workspace\"–did you run plan?", err)
}

func TestRun_NoPlanFile(t *testing.T) {
	tmpDir := t.TempDir()
	o := runtime.ApplyStepRunner{
		TerraformExecutor: nil,
		PlanStore:         &runtime.LocalPlanStore{},
	}
	_, err := o.Run(command.ProjectContext{
		RepoRelDir: ".",
		Workspace:  "workspace",
	}, nil, tmpDir, map[string]string(nil))
	ErrEquals(t, "no plan found at path \".\" and workspace \"workspace\"–did you run plan?", err)
}

func TestRun_TruncatedPlanUsesLocalApply(t *testing.T) {
	tmpDir := t.TempDir()
	planPath := filepath.Join(tmpDir, "workspace.tfplan")
	err := os.WriteFile(planPath, []byte("Atlantis: this plan was created by remote ops"), 0600)
	Ok(t, err)

	logger := logging.NewNoopLogger(t)
	ctx := command.ProjectContext{
		ExpectedPlanHash: expectedPlanHash(t, planPath),
		Log:              logger,
		Workspace:        "workspace",
		RepoRelDir:       ".",
	}

	RegisterMockTestingT(t)
	terraform := tfclientmocks.NewMockClient()
	mockDownloader := mocks.NewMockDownloader()
	tfDistribution := tf.NewDistributionTerraformWithDownloader(mockDownloader)
	applyErr := errors.New("terraform rejected truncated plan")
	o := runtime.ApplyStepRunner{
		TerraformExecutor:     terraform,
		DefaultTFDistribution: tfDistribution,
		PlanStore:             &runtime.LocalPlanStore{},
	}

	var executionPlanPath string
	When(terraform.RunCommandWithVersion(Any[command.ProjectContext](), Any[string](), Any[[]string](), Any[map[string]string](), Any[tf.Distribution](), Any[*version.Version](), Any[string]())).
		Then(func(params []Param) ReturnValues {
			args := params[2].([]string)
			executionPlanPath = args[len(args)-1]
			Assert(t, executionPlanPath != planPath, "must consume a snapshot")
			bytes, readErr := os.ReadFile(executionPlanPath)
			Ok(t, readErr)
			Equals(t, expectedPlanHash(t, planPath), fmt.Sprintf("%x", sha256.Sum256(bytes)))
			info, statErr := os.Stat(executionPlanPath)
			Ok(t, statErr)
			Equals(t, os.FileMode(0400), info.Mode().Perm())
			return ReturnValues{"", applyErr}
		})
	_, err = o.Run(ctx, nil, tmpDir, nil)

	Assert(t, errors.Is(err, applyErr), "expected the local apply error, got %v", err)
	terraform.VerifyWasCalledOnce().RunCommandWithVersion(ctx, tmpDir, []string{"apply", "-input=false", executionPlanPath}, nil, tfDistribution, nil, "workspace")
	_, statErr := os.Stat(planPath)
	Ok(t, statErr)
}

func TestRun_Success(t *testing.T) {
	tmpDir := t.TempDir()
	planPath := filepath.Join(tmpDir, "workspace.tfplan")
	err := os.WriteFile(planPath, nil, 0600)
	logger := logging.NewNoopLogger(t)
	ctx := command.ProjectContext{
		ExpectedPlanHash:   expectedPlanHash(t, planPath),
		Log:                logger,
		Workspace:          "workspace",
		RepoRelDir:         ".",
		CommentArgs:        []string{"comment", "args"},
		EscapedCommentArgs: []string{"comment", "args"},
	}
	// extra_args is marked expandable on the context the client receives.
	ctx.ExpandableArgs = []string{"extra", "args"}
	Ok(t, err)

	RegisterMockTestingT(t)
	terraform := tfclientmocks.NewMockClient()
	mockDownloader := mocks.NewMockDownloader()
	tfDistribution := tf.NewDistributionTerraformWithDownloader(mockDownloader)
	o := runtime.ApplyStepRunner{
		TerraformExecutor:     terraform,
		DefaultTFDistribution: tfDistribution,
		PlanStore:             &runtime.LocalPlanStore{},
	}

	// extra_args is marked expandable on the context the client receives.

	ctx.ExpandableArgs = []string{"extra", "args"}

	var executionPlanPath string
	When(terraform.RunCommandWithVersion(Any[command.ProjectContext](), Any[string](), Any[[]string](), Any[map[string]string](), Any[tf.Distribution](), Any[*version.Version](), Any[string]())).
		Then(func(params []Param) ReturnValues {
			args := params[2].([]string)
			executionPlanPath = args[len(args)-1]
			Assert(t, executionPlanPath != planPath, "must consume a snapshot")
			bytes, readErr := os.ReadFile(executionPlanPath)
			Ok(t, readErr)
			Equals(t, expectedPlanHash(t, planPath), fmt.Sprintf("%x", sha256.Sum256(bytes)))
			info, statErr := os.Stat(executionPlanPath)
			Ok(t, statErr)
			Equals(t, os.FileMode(0400), info.Mode().Perm())
			return ReturnValues{"output", nil}
		})
	output, err := o.Run(ctx, []string{"extra", "args"}, tmpDir, map[string]string(nil))
	Ok(t, err)
	Equals(t, "output", output)
	terraform.VerifyWasCalledOnce().RunCommandWithVersion(ctx, tmpDir, []string{"apply", "-input=false", "extra", "args", "comment", "args", executionPlanPath}, map[string]string(nil), tfDistribution, nil, "workspace")
	_, err = os.Stat(planPath)
	Assert(t, os.IsNotExist(err), "planfile should be deleted")
}

func TestRun_UsesLocalSharePlanDir(t *testing.T) {
	projectPath := t.TempDir()
	sharePlanDir := t.TempDir()
	planPath := filepath.Join(sharePlanDir, "repos", "owner", "repo", "2", "workspace", "env", "workspace.tfplan")
	Ok(t, os.MkdirAll(filepath.Dir(planPath), 0700))
	Ok(t, os.WriteFile(planPath, nil, 0600))

	logger := logging.NewNoopLogger(t)
	ctx := command.ProjectContext{
		ExpectedPlanHash: expectedPlanHash(t, planPath),
		BaseRepo: models.Repo{
			FullName: "owner/repo",
		},
		CommentArgs:        []string{"comment", "args"},
		EscapedCommentArgs: []string{"comment", "args"},
		LocalSharePlanDir:  sharePlanDir,
		Log:                logger,
		Pull: models.PullRequest{
			Num: 2,
		},
		RepoRelDir: "env",
		Workspace:  "workspace",
	}
	// extra_args is marked expandable on the context the client receives.
	ctx.ExpandableArgs = []string{"extra", "args"}

	RegisterMockTestingT(t)
	terraform := tfclientmocks.NewMockClient()
	mockDownloader := mocks.NewMockDownloader()
	tfDistribution := tf.NewDistributionTerraformWithDownloader(mockDownloader)
	o := runtime.ApplyStepRunner{
		TerraformExecutor:     terraform,
		DefaultTFDistribution: tfDistribution,
		PlanStore:             &runtime.LocalPlanStore{},
	}
	var executionPlanPath string
	When(terraform.RunCommandWithVersion(Any[command.ProjectContext](), Any[string](), Any[[]string](), Any[map[string]string](), Any[tf.Distribution](), Any[*version.Version](), Any[string]())).
		Then(func(params []Param) ReturnValues {
			args := params[2].([]string)
			executionPlanPath = args[len(args)-1]
			Assert(t, executionPlanPath != planPath, "must consume a snapshot")
			bytes, readErr := os.ReadFile(executionPlanPath)
			Ok(t, readErr)
			Equals(t, expectedPlanHash(t, planPath), fmt.Sprintf("%x", sha256.Sum256(bytes)))
			info, statErr := os.Stat(executionPlanPath)
			Ok(t, statErr)
			Equals(t, os.FileMode(0400), info.Mode().Perm())
			return ReturnValues{"output", nil}
		})

	output, err := o.Run(ctx, []string{"extra", "args"}, projectPath, map[string]string(nil))
	Ok(t, err)
	Equals(t, "output", output)
	terraform.VerifyWasCalledOnce().RunCommandWithVersion(ctx, projectPath, []string{"apply", "-input=false", "extra", "args", "comment", "args", executionPlanPath}, map[string]string(nil), tfDistribution, nil, "workspace")
	_, err = os.Stat(planPath)
	Assert(t, os.IsNotExist(err), "planfile should be deleted")
}

func TestRun_AppliesCorrectProjectPlan(t *testing.T) {
	// When running for a project, the planfile has a different name.
	tmpDir := t.TempDir()
	planPath := filepath.Join(tmpDir, "projectname-default.tfplan")
	err := os.WriteFile(planPath, nil, 0600)

	logger := logging.NewNoopLogger(t)
	ctx := command.ProjectContext{
		ExpectedPlanHash:   expectedPlanHash(t, planPath),
		Log:                logger,
		Workspace:          "default",
		RepoRelDir:         ".",
		ProjectName:        "projectname",
		CommentArgs:        []string{"comment", "args"},
		EscapedCommentArgs: []string{"comment", "args"},
	}
	// extra_args is marked expandable on the context the client receives.
	ctx.ExpandableArgs = []string{"extra", "args"}
	Ok(t, err)

	RegisterMockTestingT(t)
	terraform := tfclientmocks.NewMockClient()
	mockDownloader := mocks.NewMockDownloader()
	tfDistribution := tf.NewDistributionTerraformWithDownloader(mockDownloader)
	o := runtime.ApplyStepRunner{
		TerraformExecutor:     terraform,
		DefaultTFDistribution: tfDistribution,
		PlanStore:             &runtime.LocalPlanStore{},
	}
	var executionPlanPath string
	When(terraform.RunCommandWithVersion(Any[command.ProjectContext](), Any[string](), Any[[]string](), Any[map[string]string](), Any[tf.Distribution](), Any[*version.Version](), Any[string]())).
		Then(func(params []Param) ReturnValues {
			args := params[2].([]string)
			executionPlanPath = args[len(args)-1]
			Assert(t, executionPlanPath != planPath, "must consume a snapshot")
			bytes, readErr := os.ReadFile(executionPlanPath)
			Ok(t, readErr)
			Equals(t, expectedPlanHash(t, planPath), fmt.Sprintf("%x", sha256.Sum256(bytes)))
			info, statErr := os.Stat(executionPlanPath)
			Ok(t, statErr)
			Equals(t, os.FileMode(0400), info.Mode().Perm())
			return ReturnValues{"output", nil}
		})
	output, err := o.Run(ctx, []string{"extra", "args"}, tmpDir, map[string]string(nil))
	Ok(t, err)
	Equals(t, "output", output)
	terraform.VerifyWasCalledOnce().RunCommandWithVersion(ctx, tmpDir, []string{"apply", "-input=false", "extra", "args", "comment", "args", executionPlanPath}, map[string]string(nil), tfDistribution, nil, "default")
	_, err = os.Stat(planPath)
	Assert(t, os.IsNotExist(err), "planfile should be deleted")
}

func TestApplyStepRunner_TestRun_UsesConfiguredTFVersion(t *testing.T) {
	tmpDir := t.TempDir()
	planPath := filepath.Join(tmpDir, "workspace.tfplan")
	err := os.WriteFile(planPath, nil, 0600)
	Ok(t, err)

	logger := logging.NewNoopLogger(t)
	tfVersion, _ := version.NewVersion("0.11.0")
	ctx := command.ProjectContext{
		ExpectedPlanHash:   expectedPlanHash(t, planPath),
		Workspace:          "workspace",
		RepoRelDir:         ".",
		CommentArgs:        []string{"comment", "args"},
		EscapedCommentArgs: []string{"comment", "args"},
		TerraformVersion:   tfVersion,
		Log:                logger,
	}
	// extra_args is marked expandable on the context the client receives.
	ctx.ExpandableArgs = []string{"extra", "args"}

	RegisterMockTestingT(t)
	terraform := tfclientmocks.NewMockClient()
	mockDownloader := mocks.NewMockDownloader()
	tfDistribution := tf.NewDistributionTerraformWithDownloader(mockDownloader)
	o := runtime.ApplyStepRunner{
		TerraformExecutor:     terraform,
		DefaultTFDistribution: tfDistribution,
		PlanStore:             &runtime.LocalPlanStore{},
	}
	var executionPlanPath string
	When(terraform.RunCommandWithVersion(Any[command.ProjectContext](), Any[string](), Any[[]string](), Any[map[string]string](), Any[tf.Distribution](), Any[*version.Version](), Any[string]())).
		Then(func(params []Param) ReturnValues {
			args := params[2].([]string)
			executionPlanPath = args[len(args)-1]
			Assert(t, executionPlanPath != planPath, "must consume a snapshot")
			bytes, readErr := os.ReadFile(executionPlanPath)
			Ok(t, readErr)
			Equals(t, expectedPlanHash(t, planPath), fmt.Sprintf("%x", sha256.Sum256(bytes)))
			info, statErr := os.Stat(executionPlanPath)
			Ok(t, statErr)
			Equals(t, os.FileMode(0400), info.Mode().Perm())
			return ReturnValues{"output", nil}
		})
	output, err := o.Run(ctx, []string{"extra", "args"}, tmpDir, map[string]string(nil))
	Ok(t, err)
	Equals(t, "output", output)
	terraform.VerifyWasCalledOnce().RunCommandWithVersion(ctx, tmpDir, []string{"apply", "-input=false", "extra", "args", "comment", "args", executionPlanPath}, map[string]string(nil), tfDistribution, tfVersion, "workspace")
	_, err = os.Stat(planPath)
	Assert(t, os.IsNotExist(err), "planfile should be deleted")
}

func TestApplyStepRunner_TestRun_UsesConfiguredDistribution(t *testing.T) {
	tmpDir := t.TempDir()
	planPath := filepath.Join(tmpDir, "workspace.tfplan")
	err := os.WriteFile(planPath, nil, 0600)
	Ok(t, err)

	logger := logging.NewNoopLogger(t)
	mockDownloader := mocks.NewMockDownloader()
	tfDistribution := tf.NewDistributionTerraformWithDownloader(mockDownloader)
	tfVersion, _ := version.NewVersion("0.11.0")
	projTFDistribution := "opentofu"
	ctx := command.ProjectContext{
		ExpectedPlanHash:      expectedPlanHash(t, planPath),
		Workspace:             "workspace",
		RepoRelDir:            ".",
		CommentArgs:           []string{"comment", "args"},
		EscapedCommentArgs:    []string{"comment", "args"},
		TerraformDistribution: &projTFDistribution,
		Log:                   logger,
	}
	// extra_args is marked expandable on the context the client receives.
	ctx.ExpandableArgs = []string{"extra", "args"}

	RegisterMockTestingT(t)
	terraform := tfclientmocks.NewMockClient()
	o := runtime.ApplyStepRunner{
		TerraformExecutor:     terraform,
		DefaultTFDistribution: tfDistribution,
		DefaultTFVersion:      tfVersion,
		PlanStore:             &runtime.LocalPlanStore{},
	}
	var executionPlanPath string
	When(terraform.RunCommandWithVersion(Any[command.ProjectContext](), Any[string](), Any[[]string](), Any[map[string]string](), NotEq[tf.Distribution](tfDistribution), Any[*version.Version](), Any[string]())).
		Then(func(params []Param) ReturnValues {
			args := params[2].([]string)
			executionPlanPath = args[len(args)-1]
			Assert(t, executionPlanPath != planPath, "must consume a snapshot")
			bytes, readErr := os.ReadFile(executionPlanPath)
			Ok(t, readErr)
			Equals(t, expectedPlanHash(t, planPath), fmt.Sprintf("%x", sha256.Sum256(bytes)))
			info, statErr := os.Stat(executionPlanPath)
			Ok(t, statErr)
			Equals(t, os.FileMode(0400), info.Mode().Perm())
			return ReturnValues{"output", nil}
		})
	output, err := o.Run(ctx, []string{"extra", "args"}, tmpDir, map[string]string(nil))
	Ok(t, err)
	Equals(t, "output", output)
	terraform.VerifyWasCalledOnce().RunCommandWithVersion(Eq(ctx), Eq(tmpDir), Eq([]string{"apply", "-input=false", "extra", "args", "comment", "args", executionPlanPath}), Eq(map[string]string(nil)), NotEq[tf.Distribution](tfDistribution), Eq(tfVersion), Eq("workspace"))
	_, err = os.Stat(planPath)
	Assert(t, os.IsNotExist(err), "planfile should be deleted")
}

// Apply ignores the -target flag when used with a planfile so we should give
// an error if it's being used with -target.

func TestRun_UsingTarget(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	cases := []struct {
		commentFlags []string
		extraArgs    []string
		expErr       bool
	}{
		{
			commentFlags: []string{"-target", "mytarget"},
			expErr:       true,
		},
		{
			commentFlags: []string{"-target=mytarget"},
			expErr:       true,
		},
		{
			extraArgs: []string{"-target", "mytarget"},
			expErr:    true,
		},
		{
			extraArgs: []string{"-target=mytarget"},
			expErr:    true,
		},
		{
			commentFlags: []string{"-target", "mytarget"},
			extraArgs:    []string{"-target=mytarget"},
			expErr:       true,
		},
		// Test false positives.
		{
			commentFlags: []string{"-targethahagotcha"},
			expErr:       false,
		},
		{
			extraArgs: []string{"-targethahagotcha"},
			expErr:    false,
		},
		{
			commentFlags: []string{"-targeted=weird"},
			expErr:       false,
		},
		{
			extraArgs: []string{"-targeted=weird"},
			expErr:    false,
		},
	}

	RegisterMockTestingT(t)

	for _, c := range cases {
		descrip := fmt.Sprintf("comments flags: %s extra args: %s",
			strings.Join(c.commentFlags, ", "), strings.Join(c.extraArgs, ", "))
		t.Run(descrip, func(t *testing.T) {
			tmpDir := t.TempDir()
			planPath := filepath.Join(tmpDir, "workspace.tfplan")
			err := os.WriteFile(planPath, nil, 0600)
			Ok(t, err)
			terraform := tfclientmocks.NewMockClient()
			step := runtime.ApplyStepRunner{
				TerraformExecutor: terraform,
				PlanStore:         &runtime.LocalPlanStore{},
			}

			output, err := step.Run(command.ProjectContext{
				ExpectedPlanHash:   expectedPlanHash(t, planPath),
				Log:                logger,
				Workspace:          "workspace",
				RepoRelDir:         ".",
				CommentArgs:        c.commentFlags,
				EscapedCommentArgs: escapeForTest(c.commentFlags),
			}, c.extraArgs, tmpDir, map[string]string(nil))
			Equals(t, "", output)
			if c.expErr {
				ErrEquals(t, "cannot run apply with -target because we are applying an already generated plan. Instead, run -target with atlantis plan", err)
			} else {
				Ok(t, err)
			}
		})
	}
}

// Test that apply works for remote applies.
func TestRun_RemoteApply_Success(t *testing.T) {
	tmpDir := t.TempDir()
	planPath := filepath.Join(tmpDir, "workspace.tfplan")
	planFileContents := `
An execution plan has been generated and is shown below.
Resource actions are indicated with the following symbols:
  - destroy

Terraform will perform the following actions:

  - null_resource.hi[1]


Plan: 0 to add, 0 to change, 1 to destroy.`
	err := os.WriteFile(planPath, []byte("Atlantis: this plan was created by remote ops\n"+planFileContents), 0600)
	Ok(t, err)

	RegisterMockTestingT(t)
	tfOut := fmt.Sprintf(preConfirmOutFmt, planFileContents) + postConfirmOut
	tfExec := &remoteApplyMock{LinesToSend: tfOut, DoneCh: make(chan bool)}
	updater := runtimemocks.NewMockStatusUpdater()
	o := runtime.ApplyStepRunner{
		AsyncTFExec:         tfExec,
		CommitStatusUpdater: updater,
		PlanStore:           &runtime.LocalPlanStore{},
	}
	tfVersion, _ := version.NewVersion("0.11.0")
	var remoteApplyRunURL string
	ctx := command.ProjectContext{
		ExpectedPlanHash:   expectedPlanHash(t, planPath),
		Log:                logging.NewNoopLogger(t),
		Workspace:          "workspace",
		RepoRelDir:         ".",
		CommentArgs:        []string{"comment", "args"},
		EscapedCommentArgs: []string{"comment", "args"},
		TerraformVersion:   tfVersion,
		RemoteApplyRunURL:  &remoteApplyRunURL,
	}
	// extra_args is marked expandable on the context the client receives.
	ctx.ExpandableArgs = []string{"extra", "args"}
	output, err := o.Run(ctx, []string{"extra", "args"}, tmpDir, map[string]string(nil))
	<-tfExec.DoneCh

	Ok(t, err)
	Equals(t, "yes\n", tfExec.PassedInput)
	Equals(t, `
2019/02/27 21:47:36 [DEBUG] Using modified User-Agent: Terraform/0.11.11 TFE/d161c1b
null_resource.dir2[1]: Destroying... (ID: 8554368366766418126)
null_resource.dir2[1]: Destruction complete after 0s

Apply complete! Resources: 0 added, 0 changed, 1 destroyed.
`, output)

	Equals(t, []string{"apply", "-input=false", "-no-color", "extra", "args", "comment", "args"}, tfExec.CalledArgs)
	_, err = os.Stat(planPath)
	Assert(t, os.IsNotExist(err), "planfile should be deleted")

	// Check that the status was updated with the run url.
	runURL := "https://app.terraform.io/app/lkysow-enterprises/atlantis-tfe-test-dir2/runs/run-PiDsRYKGcerTttV2"
	Equals(t, runURL, remoteApplyRunURL)
	updater.VerifyWasCalledOnce().UpdateProject(ctx, command.Apply, models.PendingCommitStatus, runURL, nil)
	updater.VerifyWasCalled(Never()).UpdateProject(ctx, command.Apply, models.SuccessCommitStatus, runURL, nil)
}

type remotePlanRecords struct {
	artifacts.PlanRecords
	saved artifacts.PlanArtifact
}

func (r *remotePlanRecords) SavePlanArtifact(_ models.PullRequest, _ models.Project, _ string, plan artifacts.PlanArtifact) error {
	r.saved = plan
	return nil
}

func TestDurableRemoteApplyRejectsChangedPlanAfterRestore(t *testing.T) {
	RegisterMockTestingT(t)
	records := &remotePlanRecords{}
	service := &artifacts.PlanService{Records: records}
	ctx := command.ProjectContext{Workspace: "default", Log: logging.NewNoopLogger(t)}
	original := t.TempDir()
	path := runtime.GetPlanFilePath(ctx, original)
	Ok(t, os.WriteFile(path, []byte("Atlantis: this plan was created by remote ops\nreviewed plan"), 0600))
	ctx.ExpectedPlanHash = expectedPlanHash(t, path)
	Ok(t, service.Save(ctx, path, ctx.ExpectedPlanHash))
	Ok(t, os.RemoveAll(original))
	clone := t.TempDir()
	ctx.ArtifactsDir = runtime.ArtifactDir(clone, ctx.Workspace, "")
	Ok(t, artifacts.RestorePlan(ctx, &records.saved, runtime.GetPlanFilePath(ctx, clone)))
	tfExec := &remoteApplyMock{
		LinesToSend: fmt.Sprintf(preConfirmOutFmt, "different plan") + noConfirmationOut,
		Err:         errors.New("exit status 1"), DoneCh: make(chan bool),
	}
	runner := runtime.ApplyStepRunner{
		AsyncTFExec: tfExec, CommitStatusUpdater: runtimemocks.NewMockStatusUpdater(),
		PlanStore: &runtime.LocalPlanStore{}, DefaultTFVersion: version.Must(version.NewVersion("1.15.0")),
	}
	_, err := runner.Run(ctx, nil, clone, nil)
	ErrContains(t, "did not match", err)
	<-tfExec.DoneCh
	Equals(t, "no\n", tfExec.PassedInput)
}

// Test that if the plan is different, we error out.
func TestRun_RemoteApply_PlanChanged(t *testing.T) {
	tmpDir := t.TempDir()
	planPath := filepath.Join(tmpDir, "workspace.tfplan")
	planFileContents := `
An execution plan has been generated and is shown below.
Resource actions are indicated with the following symbols:
  - destroy

Terraform will perform the following actions:

  - null_resource.hi[1]


Plan: 0 to add, 0 to change, 1 to destroy.`
	err := os.WriteFile(planPath, []byte("Atlantis: this plan was created by remote ops\n"+planFileContents), 0600)
	Ok(t, err)

	RegisterMockTestingT(t)
	tfOut := fmt.Sprintf(preConfirmOutFmt, "not the expected plan!") + noConfirmationOut
	tfExec := &remoteApplyMock{
		LinesToSend: tfOut,
		Err:         errors.New("exit status 1"),
		DoneCh:      make(chan bool),
	}
	o := runtime.ApplyStepRunner{
		AsyncTFExec:         tfExec,
		CommitStatusUpdater: runtimemocks.NewMockStatusUpdater(),
		PlanStore:           &runtime.LocalPlanStore{},
	}
	tfVersion, _ := version.NewVersion("0.11.0")

	output, err := o.Run(command.ProjectContext{
		ExpectedPlanHash:   expectedPlanHash(t, planPath),
		Log:                logging.NewNoopLogger(t),
		Workspace:          "workspace",
		RepoRelDir:         ".",
		CommentArgs:        []string{"comment", "args"},
		EscapedCommentArgs: []string{"comment", "args"},
		TerraformVersion:   tfVersion,
	}, []string{"extra", "args"}, tmpDir, map[string]string(nil))
	<-tfExec.DoneCh
	ErrEquals(t, `Plan generated during apply phase did not match plan generated during plan phase.
Aborting apply.

Expected Plan:

An execution plan has been generated and is shown below.
Resource actions are indicated with the following symbols:
  - destroy

Terraform will perform the following actions:

  - null_resource.hi[1]


Plan: 0 to add, 0 to change, 1 to destroy.
**************************************************

Actual Plan:

not the expected plan!
**************************************************

This likely occurred because someone applied a change to this state in-between
your plan and apply commands.
To resolve, re-run plan.`, err)
	Equals(t, "", output)
	Equals(t, "no\n", tfExec.PassedInput)

	// Planfile should not be deleted.
	_, err = os.Stat(planPath)
	Ok(t, err)
}

type remoteApplyMock struct {
	// LinesToSend will be sent on the channel.
	LinesToSend string
	// Err will be sent on the channel after all LinesToSend.
	Err error
	// CalledArgs is what args we were called with.
	CalledArgs []string
	// PassedInput is set to the last string passed to our input channel.
	PassedInput string
	// DoneCh callers should wait on the done channel to ensure we're done.
	DoneCh chan bool
}

// RunCommandAsync fakes out running terraform async.
func (r *remoteApplyMock) RunCommandAsync(_ command.ProjectContext, _ string, args []string, _ map[string]string, _ tf.Distribution, _ *version.Version, _ string) (chan<- string, <-chan runtimemodels.Line) {
	r.CalledArgs = args

	in := make(chan string)
	out := make(chan runtimemodels.Line)

	// We use a wait group to ensure our sending and receiving routines have
	// completed.
	wg := new(sync.WaitGroup)
	wg.Add(2)
	go func() {
		wg.Wait()
		// When they're done, we signal the done channel.
		r.DoneCh <- true
	}()

	// Asynchronously process input.
	go func() {
		inLine := <-in
		r.PassedInput = inLine
		close(in)
		wg.Done()
	}()

	// Asynchronously send the lines we're supposed to.
	go func() {
		for line := range strings.SplitSeq(r.LinesToSend, "\n") {
			out <- runtimemodels.Line{Line: line}
		}
		if r.Err != nil {
			out <- runtimemodels.Line{Err: r.Err}
		}
		close(out)
		wg.Done()
	}()
	return in, out
}

var preConfirmOutFmt = `
Running apply in the remote backend. Output will stream here. Pressing Ctrl-C
will cancel the remote apply if its still pending. If the apply started it
will stop streaming the logs, but will not stop the apply running remotely.

Preparing the remote apply...

To view this run in a browser, visit:
https://app.terraform.io/app/lkysow-enterprises/atlantis-tfe-test-dir2/runs/run-PiDsRYKGcerTttV2

Waiting for the plan to start...

Terraform v0.11.11

Configuring remote state backend...
Initializing Terraform configuration...
2019/02/27 21:50:44 [DEBUG] Using modified User-Agent: Terraform/0.11.11 TFE/d161c1b
Refreshing Terraform state in-memory prior to plan...
The refreshed state will be used to calculate this plan, but will not be
persisted to local or remote state storage.

null_resource.dir2[0]: Refreshing state... (ID: 8492616078576984857)

------------------------------------------------------------------------
%s

Do you want to perform these actions in workspace "atlantis-tfe-test-dir2"?
  Terraform will perform the actions described above.
  Only 'yes' will be accepted to approve.

  Enter a value: `

var postConfirmOut = `

2019/02/27 21:47:36 [DEBUG] Using modified User-Agent: Terraform/0.11.11 TFE/d161c1b
null_resource.dir2[1]: Destroying... (ID: 8554368366766418126)
null_resource.dir2[1]: Destruction complete after 0s

Apply complete! Resources: 0 added, 0 changed, 1 destroyed.
`

var noConfirmationOut = `

Error: Apply discarded.
`

// escapeForTest mirrors the production escaping applied to EscapedCommentArgs,
// so that a test setting both fields reflects what a real context looks like.
func escapeForTest(args []string) []string {
	var escaped []string
	for _, arg := range args {
		var b strings.Builder
		for i := range arg {
			b.WriteString("\\" + string(arg[i]))
		}
		escaped = append(escaped, b.String())
	}
	return escaped
}

func expectedPlanHash(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	Ok(t, err)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func TestApplyStepRunner_SnapshotIntegrity(t *testing.T) {
	for _, scenario := range []string{"valid", "missing hash", "mutated before snapshot", "mutated after snapshot"} {
		t.Run(scenario, func(t *testing.T) {
			RegisterMockTestingT(t)
			dir := t.TempDir()
			planPath := filepath.Join(dir, "default.tfplan")
			original := []byte("accepted plan bytes")
			Ok(t, os.WriteFile(planPath, original, 0600))
			ctx := command.ProjectContext{Workspace: "default", RepoRelDir: "infra", ProjectName: "", Log: logging.NewNoopLogger(t), ExpectedPlanHash: expectedPlanHash(t, planPath)}
			if scenario == "missing hash" {
				ctx.ExpectedPlanHash = ""
			}
			if scenario == "mutated before snapshot" {
				Ok(t, os.WriteFile(planPath, []byte("unapproved plan"), 0600))
			}
			executor := tfclientmocks.NewMockClient()
			called := false
			var snapshot string
			When(executor.RunCommandWithVersion(Any[command.ProjectContext](), Any[string](), Any[[]string](), Any[map[string]string](), Any[tf.Distribution](), Any[*version.Version](), Any[string]())).Then(func(params []Param) ReturnValues {
				called = true
				args := params[2].([]string)
				snapshot = args[len(args)-1]
				if scenario == "mutated after snapshot" {
					Ok(t, os.WriteFile(planPath, []byte("replaced after verification"), 0600))
				}
				data, err := os.ReadFile(snapshot)
				Ok(t, err)
				Equals(t, original, data)
				Equals(t, ".tfplan", filepath.Ext(snapshot))
				info, err := os.Stat(snapshot)
				Ok(t, err)
				Equals(t, os.FileMode(0400), info.Mode().Perm())
				return ReturnValues{"applied", nil}
			})
			runner := runtime.ApplyStepRunner{TerraformExecutor: executor, PlanStore: &runtime.LocalPlanStore{}}
			_, err := runner.Run(ctx, nil, dir, nil)
			if scenario == "missing hash" || scenario == "mutated before snapshot" {
				Assert(t, err != nil && !called, "must reject before execution: %v", err)
				Assert(t, strings.Contains(err.Error(), `dir "infra" workspace "default" project ""`), "error must identify the project: %v", err)
				_, statErr := os.Stat(planPath)
				Ok(t, statErr)
			} else {
				Ok(t, err)
				Assert(t, called, "expected execution")
				_, statErr := os.Stat(snapshot)
				Assert(t, os.IsNotExist(statErr), "snapshot must be removed")
				_, statErr = os.Stat(planPath)
				Assert(t, os.IsNotExist(statErr), "successful apply must preserve main's cleanup")
			}
		})
	}
}

func TestRun_CloudSavedPlanNoChanges(t *testing.T) {
	const cloudPlan = `{"remote_plan_format":1,"run_id":"run-abc123","hostname":"app.terraform.io"}`
	const noChangesOut = `
Error: Saved plan has no changes

The given plan file contains no changes, so it cannot be applied. For more
details, view this run in a browser at:
https://app.terraform.io/app/org/workspace/runs/run-abc123
`
	cases := []struct {
		name     string
		plan     string
		tfOut    string
		expOut   string
		expErr   bool
		planKept bool
	}{
		{
			name:   "cloud saved plan with no changes succeeds",
			plan:   cloudPlan,
			tfOut:  noChangesOut,
			expOut: "No changes. The saved plan contains no changes, so there is nothing to apply.\n",
		},
		{
			name:     "cloud saved plan with other error fails",
			plan:     cloudPlan,
			tfOut:    "Error: Apply discarded",
			expOut:   "Error: Apply discarded",
			expErr:   true,
			planKept: true,
		},
		{
			name:     "local plan keeps the error",
			plan:     "binary plan",
			tfOut:    noChangesOut,
			expOut:   noChangesOut,
			expErr:   true,
			planKept: true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			planPath := filepath.Join(tmpDir, "workspace.tfplan")
			Ok(t, os.WriteFile(planPath, []byte(c.plan), 0600))
			ctx := command.ProjectContext{
				ExpectedPlanHash: expectedPlanHash(t, planPath),
				Log:              logging.NewNoopLogger(t),
				Workspace:        "workspace",
				RepoRelDir:       ".",
			}

			RegisterMockTestingT(t)
			terraform := tfclientmocks.NewMockClient()
			o := runtime.ApplyStepRunner{
				TerraformExecutor:     terraform,
				DefaultTFDistribution: tf.NewDistributionTerraformWithDownloader(mocks.NewMockDownloader()),
				PlanStore:             &runtime.LocalPlanStore{},
			}
			When(terraform.RunCommandWithVersion(Any[command.ProjectContext](), Any[string](), Any[[]string](), Any[map[string]string](), Any[tf.Distribution](), Any[*version.Version](), Any[string]())).
				ThenReturn(c.tfOut, errors.New("exit status 1"))

			out, err := o.Run(ctx, nil, tmpDir, nil)

			Equals(t, c.expOut, out)
			Equals(t, c.expErr, err != nil)
			_, statErr := os.Stat(planPath)
			Equals(t, c.planKept, statErr == nil)
		})
	}
}
