// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package runtime_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	. "github.com/petergtz/pegomock/v4"
	"github.com/runatlantis/atlantis/cmd"
	"github.com/runatlantis/atlantis/server/core/runtime"
	runtimemocks "github.com/runatlantis/atlantis/server/core/runtime/mocks"
	tf "github.com/runatlantis/atlantis/server/core/terraform"
	"github.com/runatlantis/atlantis/server/core/terraform/tfclient"
	"github.com/runatlantis/atlantis/server/core/terragrunt"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	jobmocks "github.com/runatlantis/atlantis/server/jobs/mocks"
	"github.com/runatlantis/atlantis/server/logging"
	. "github.com/runatlantis/atlantis/testing"
)

// The built-in init, plan, show and apply step runners, unchanged, drive a
// Terragrunt unit end to end once the client has Terragrunt enabled. Skipped
// unless terragrunt and terraform are on PATH.
func TestBuiltInSteps_TerragruntUnit_RealBinaries(t *testing.T) {
	if testing.Short() {
		t.Skip("runs real terragrunt and terraform binaries")
	}
	for _, bin := range []string{"terragrunt", "terraform"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s not on PATH", bin)
		}
	}
	RegisterMockTestingT(t)

	repo := t.TempDir()
	unit := filepath.Join(repo, "live", "dev", "app")
	for name, content := range map[string]string{
		"root.hcl": `
remote_state {
  backend  = "local"
  generate = { path = "backend.tf", if_exists = "overwrite_terragrunt" }
  config   = { path = "` + filepath.ToSlash(filepath.Join(repo, "state")) + `/${path_relative_to_include()}/terraform.tfstate" }
}
inputs = { prefix = "root" }
`,
		"live/dev/app/terragrunt.hcl": `
include "root" {
  path = find_in_parent_folders("root.hcl")
}
terraform {
  source = "${get_repo_root()}/modules//app"
}
inputs = { name = "app" }
`,
		"modules/app/main.tf": `
variable "prefix" { type = string }
variable "name" { type = string }
resource "terraform_data" "this" { input = "${var.prefix}-${var.name}" }
`,
	} {
		p := filepath.Join(repo, filepath.FromSlash(name))
		Ok(t, os.MkdirAll(filepath.Dir(p), 0o700))
		Ok(t, os.WriteFile(p, []byte(content), 0o600))
	}
	out, err := exec.Command("git", "init", "-q", repo).CombinedOutput()
	Assert(t, err == nil, "git init: %s", out)

	logger := logging.NewNoopLogger(t)
	dist := tf.NewDistributionTerraform()
	client, err := tfclient.NewTestClient(logger, dist, t.TempDir(), t.TempDir(), "", "", "", cmd.DefaultTFVersionFlag, cmd.DefaultTFDownloadURL, false, true, jobmocks.NewMockProjectCommandOutputHandler())
	Ok(t, err)
	tg, err := terragrunt.NewBinary("", "", "", false)
	Ok(t, err)
	client.EnableTerragrunt(tg)
	tfVersion := client.DefaultVersion()

	ctx := command.ProjectContext{
		Log:        logger,
		Workspace:  "default",
		RepoRelDir: "live/dev/app",
		User:       models.User{Username: "username"},
		Pull:       models.PullRequest{Num: 2},
		BaseRepo:   models.Repo{FullName: "owner/repo", Owner: "owner", Name: "repo"},
	}
	statusUpdater := runtimemocks.NewMockStatusUpdater()
	planStore := &runtime.LocalPlanStore{}

	initOut, err := (&runtime.InitStepRunner{TerraformExecutor: client, DefaultTFDistribution: dist, DefaultTFVersion: tfVersion}).
		Run(ctx, nil, unit, map[string]string{})
	Assert(t, err == nil, "init: %v\n%s", err, initOut)

	planOut, err := runtime.NewPlanStepRunner(client, dist, tfVersion, statusUpdater, client, planStore).Run(ctx, nil, unit, map[string]string{})
	Assert(t, err == nil, "plan: %v\n%s", err, planOut)
	Assert(t, strings.Contains(planOut, "Plan: 1 to add, 0 to change, 0 to destroy."), "plan output: %s", planOut)
	_, err = os.Stat(runtime.GetPlanFilePath(ctx, unit))
	Ok(t, err)

	showRunner, err := runtime.NewShowStepRunner(client, dist, tfVersion)
	Ok(t, err)
	_, err = showRunner.Run(ctx, nil, unit, map[string]string{})
	Ok(t, err)
	showJSON, err := os.ReadFile(filepath.Join(unit, ctx.GetShowResultFileName()))
	Ok(t, err)
	var show map[string]any
	Assert(t, json.Unmarshal(showJSON, &show) == nil, "show output is not JSON: %s", showJSON)

	// Atlantis records the plan file hash after the plan stage; apply checks it.
	planBytes, err := os.ReadFile(runtime.GetPlanFilePath(ctx, unit))
	Ok(t, err)
	digest := sha256.Sum256(planBytes)
	ctx.ExpectedPlanHash = hex.EncodeToString(digest[:])

	applyOut, err := (&runtime.ApplyStepRunner{
		TerraformExecutor:     client,
		DefaultTFDistribution: dist,
		DefaultTFVersion:      tfVersion,
		CommitStatusUpdater:   statusUpdater,
		AsyncTFExec:           client,
		PlanStore:             planStore,
	}).Run(ctx, nil, unit, map[string]string{})
	Assert(t, err == nil, "apply: %v\n%s", err, applyOut)
	Assert(t, strings.Contains(applyOut, "Apply complete! Resources: 1 added, 0 changed, 0 destroyed."), "apply output: %s", applyOut)

	// `workspace show`, which the plan step uses to skip `workspace select`,
	// prints only the workspace name through Terragrunt.
	ws, err := client.RunCommandWithVersion(ctx, unit, []string{"workspace", "show"}, map[string]string{}, dist, tfVersion, "default")
	Ok(t, err)
	Equals(t, "default", strings.TrimSpace(ws))
}
