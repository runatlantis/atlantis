// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package tfclient_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/runatlantis/atlantis/cmd"
	"github.com/runatlantis/atlantis/server/core/terraform"
	"github.com/runatlantis/atlantis/server/core/terraform/tfclient"
	"github.com/runatlantis/atlantis/server/core/terragrunt"
	"github.com/runatlantis/atlantis/server/events/command"
	jobmocks "github.com/runatlantis/atlantis/server/jobs/mocks"
	"github.com/runatlantis/atlantis/server/logging"
	. "github.com/runatlantis/atlantis/testing"
)

// Runs a full unit through the real terragrunt and terraform binaries: init,
// plan to a saved file, show -json (as policy checks use it) and apply.
// Skipped unless both are on PATH, e.g.
// PATH=/path/to/terragrunt:$PATH go test ./server/core/terraform/tfclient/ -run Terragrunt.
func TestDefaultClient_TerragruntUnit_RealBinaries(t *testing.T) {
	if testing.Short() {
		t.Skip("runs real terragrunt and terraform binaries")
	}
	for _, bin := range []string{"terragrunt", "terraform"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s not on PATH", bin)
		}
	}

	repo := t.TempDir()
	unit := filepath.Join(repo, "live", "dev", "app")
	module := filepath.Join(repo, "modules", "app")
	Ok(t, os.MkdirAll(unit, 0o700))
	Ok(t, os.MkdirAll(module, 0o700))
	writeUnitFile(t, filepath.Join(repo, "root.hcl"), `
remote_state {
  backend  = "local"
  generate = { path = "backend.tf", if_exists = "overwrite_terragrunt" }
  config   = { path = "`+filepath.Join(repo, "state")+`/${path_relative_to_include()}/terraform.tfstate" }
}
inputs = { prefix = "root" }
`)
	writeUnitFile(t, filepath.Join(unit, "terragrunt.hcl"), `
include "root" {
  path = find_in_parent_folders("root.hcl")
}
terraform {
  source = "${get_repo_root()}/modules//app"
}
inputs = { name = "app" }
`)
	writeUnitFile(t, filepath.Join(module, "main.tf"), `
variable "prefix" { type = string }
variable "name" { type = string }
resource "terraform_data" "this" { input = "${var.prefix}-${var.name}" }
`)
	// get_repo_root() needs a git repository.
	gitCmd := exec.Command("git", "init", "-q", repo)
	out, err := gitCmd.CombinedOutput()
	Ok(t, err)
	Equals(t, "", strings.TrimSpace(string(out)))

	logger := logging.NewNoopLogger(t)
	distribution := terraform.NewDistributionTerraform()
	client, err := tfclient.NewTestClient(logger, distribution, t.TempDir(), t.TempDir(), "", "", "", cmd.DefaultTFVersionFlag, cmd.DefaultTFDownloadURL, false, true, jobmocks.NewMockProjectCommandOutputHandler())
	Ok(t, err)
	tg, err := terragrunt.NewBinary("", "", "", false)
	Ok(t, err)
	client.EnableTerragrunt(tg)

	ctx := command.ProjectContext{Log: logger, Workspace: "default", RepoRelDir: "live/dev/app"}
	run := func(args ...string) string {
		t.Helper()
		out, err := client.RunCommandWithVersion(ctx, unit, args, map[string]string{}, distribution, nil, "default")
		Assert(t, err == nil, "%v: %s\n%s", args, err, out)
		return out
	}
	planFile := filepath.Join(unit, "default.tfplan")

	run("init", "-input=false")
	planOut := run("plan", "-input=false", "-refresh", "-out", planFile)
	Assert(t, strings.Contains(planOut, "1 to add, 0 to change, 0 to destroy"), "plan output: %s", planOut)

	var show struct {
		ResourceChanges []struct {
			Address string `json:"address"`
		} `json:"resource_changes"`
	}
	showOut := run("show", "-json", planFile)
	Ok(t, json.Unmarshal([]byte(showOut), &show))
	Equals(t, 1, len(show.ResourceChanges))
	Equals(t, "terraform_data.this", show.ResourceChanges[0].Address)

	applyOut := run("apply", "-input=false", planFile)
	Assert(t, strings.Contains(applyOut, "1 added, 0 changed, 0 destroyed"), "apply output: %s", applyOut)

	replan := run("plan", "-input=false", "-refresh", "-out", planFile)
	Assert(t, strings.Contains(replan, "No changes."), "second plan output: %s", replan)
}

func writeUnitFile(t *testing.T, path string, content string) {
	t.Helper()
	Ok(t, os.WriteFile(path, []byte(content), 0o600))
}
