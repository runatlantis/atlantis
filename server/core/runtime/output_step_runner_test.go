// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package runtime_test

import (
	"testing"

	"github.com/hashicorp/go-version"
	. "github.com/petergtz/pegomock/v4"
	"github.com/runatlantis/atlantis/server/core/runtime"
	tf "github.com/runatlantis/atlantis/server/core/terraform"
	"github.com/runatlantis/atlantis/server/core/terraform/tfclient/mocks"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/logging"
	. "github.com/runatlantis/atlantis/testing"
)

func TestOutputStepRunner_Run(t *testing.T) {
	t.Run("all outputs", func(t *testing.T) {
		assertOutputStepRunnerRunsCommand(t, []string{}, []string{"output"})
	})
	t.Run("named output", func(t *testing.T) {
		assertOutputStepRunnerRunsCommand(t, []string{"endpoint"}, []string{"output", "endpoint"})
	})
}

func TestOutputStepRunner_ConfiguredExtraArgs(t *testing.T) {
	assertOutputStepRunnerRunsCommand(t, []string{"endpoint"}, []string{"output", "-json", "endpoint"}, "-json")
}

func TestOutputStepRunner_UsesDefaultVersionAndDistribution(t *testing.T) {
	assertOutputStepRunnerUsesDefaults(t, []string{}, []string{"output"})
}

func assertOutputStepRunnerRunsCommand(t *testing.T, args, want []string, extraArgs ...string) {
	t.Helper()
	RegisterMockTestingT(t)
	executor := mocks.NewMockClient()
	dir := t.TempDir()
	def := version.Must(version.NewVersion("1.10.0"))
	project := version.Must(version.NewVersion("1.11.1"))
	distributionName := "opentofu"
	defaultDistribution := tf.NewDistribution("terraform", "", tf.APIAuth{})
	distribution := tf.SelectDistribution(defaultDistribution, &distributionName)
	ctx := command.ProjectContext{Log: logging.NewNoopLogger(t), CommandName: command.Output, Workspace: "production", CommentArgs: args, TerraformVersion: project, TerraformDistribution: &distributionName}
	When(executor.RunCommandWithVersion(Any[command.ProjectContext](), Any[string](), Eq([]string{"workspace", "list"}), Any[map[string]string](), Any[tf.Distribution](), Any[*version.Version](), Any[string]())).ThenReturn("* production\n", nil)
	When(executor.RunCommandWithVersion(Any[command.ProjectContext](), Any[string](), Eq(want), Any[map[string]string](), Any[tf.Distribution](), Any[*version.Version](), Any[string]())).ThenReturn("result", nil)
	runner := runtime.NewOutputStepRunner(executor, defaultDistribution, def)
	out, err := runner.Run(ctx, extraArgs, dir, nil)
	Ok(t, err)
	Equals(t, "result", out)
	expectedCtx := ctx
	if len(extraArgs) > 0 {
		expectedCtx.ExpandableArgs = extraArgs
	}
	executor.VerifyWasCalledOnce().RunCommandWithVersion(expectedCtx, dir, want, map[string]string(nil), distribution, project, "production")
}

func assertOutputStepRunnerUsesDefaults(t *testing.T, args, want []string) {
	t.Helper()
	RegisterMockTestingT(t)
	executor := mocks.NewMockClient()
	dir := t.TempDir()
	tfVersion := version.Must(version.NewVersion("1.11.1"))
	distribution := tf.NewDistribution("terraform", "", tf.APIAuth{})
	ctx := command.ProjectContext{Log: logging.NewNoopLogger(t), CommandName: command.Output, Workspace: "default", CommentArgs: args}
	When(executor.RunCommandWithVersion(Any[command.ProjectContext](), Any[string](), Eq([]string{"workspace", "list"}), Any[map[string]string](), Any[tf.Distribution](), Any[*version.Version](), Any[string]())).ThenReturn("* default\n", nil)
	When(executor.RunCommandWithVersion(Any[command.ProjectContext](), Any[string](), Eq(want), Any[map[string]string](), Any[tf.Distribution](), Any[*version.Version](), Any[string]())).ThenReturn("result", nil)
	out, err := runtime.NewOutputStepRunner(executor, distribution, tfVersion).Run(ctx, nil, dir, nil)
	Ok(t, err)
	Equals(t, "result", out)
	executor.VerifyWasCalledOnce().RunCommandWithVersion(ctx, dir, want, map[string]string(nil), distribution, tfVersion, "default")
}

func TestOutputStepRunnerRejectsMissingWorkspace(t *testing.T) {
	RegisterMockTestingT(t)
	executor := mocks.NewMockClient()
	dir := t.TempDir()
	tfVersion := version.Must(version.NewVersion("1.11.1"))
	distribution := tf.NewDistribution("terraform", "", tf.APIAuth{})
	ctx := command.ProjectContext{Log: logging.NewNoopLogger(t), CommandName: command.Output, Workspace: "missing"}
	When(executor.RunCommandWithVersion(ctx, dir, []string{"workspace", "list"}, map[string]string(nil), distribution, tfVersion, "missing")).ThenReturn("* default\n", nil)

	_, err := runtime.NewOutputStepRunner(executor, distribution, tfVersion).Run(ctx, nil, dir, nil)

	ErrEquals(t, `workspace "missing" does not exist`, err)
	executor.VerifyWasCalledOnce().RunCommandWithVersion(Any[command.ProjectContext](), Any[string](), Any[[]string](), Any[map[string]string](), Any[tf.Distribution](), Any[*version.Version](), Any[string]())
}
