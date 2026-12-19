// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package events_test

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/runatlantis/atlantis/server/events"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/i18n"
	"github.com/runatlantis/atlantis/server/logging"
	. "github.com/runatlantis/atlantis/testing"
)

var updateGolden = flag.Bool("update", false, "rewrite the golden files in testdata/compact-comments")

const compactDestroyPlan = `Note: Objects have changed outside of Terraform

Terraform detected the following changes made outside of Terraform since the
last "terraform apply":

  # aws_security_group.legacy has changed
  ~ resource "aws_security_group" "legacy" {
      ~ description = "managed by terraform" -> "edited in console"
        id          = "sg-0a1b2c3d"
    }

Terraform will perform the following actions:

  # aws_security_group.legacy will be destroyed
  - resource "aws_security_group" "legacy" {
      - name = "legacy-security-group" -> null
    }

  # aws_subnet.private[0] will be created
  + resource "aws_subnet" "private" {
      + cidr_block = "10.0.1.0/24"
    }

Plan: 3 to add, 4 to change, 2 to destroy, 1 to forget.`

const compactReadyPlan = `Terraform will perform the following actions:

  # aws_sns_topic.alerts will be created
  + resource "aws_sns_topic" "alerts" {
      + name = "alerts"
    }

Plan: 2 to add, 1 to change, 0 to destroy.`

const compactNoChanges = `No changes. Your infrastructure matches the configuration.`

const compactPlanErr = `running "terraform init" in "/atlantis/repos/acme/infra/42/default/infra/database": exit status 1
Initializing the backend...

Error: Failed to get existing workspaces: the backend credentials have expired`

const compactApplyErr = `running "terraform apply" in "/atlantis/repos/acme/infra/42/default/infra/network": exit status 1
aws_vpc.main: Modifying... [id=vpc-0a1b2c3d]

Error: updating aws_vpc.main: the session token expired`

const compactApplyOut = `aws_subnet.private[0]: Creating...
aws_subnet.private[0]: Creation complete after 3s [id=subnet-0a1b2c3d]

Apply complete! Resources: 3 added, 4 changed, 0 destroyed.`

const compactPolicyOut = `FAIL - <redacted plan file> - main - Production resources must not be destroyed

2 tests, 1 passed, 0 warnings, 1 failure, 0 exceptions`

const compactApprovalFailure = "Pull request must be approved according to the project's approval rules before running %s."

func compactPlan(name, dir, out string) command.ProjectResult {
	return command.ProjectResult{
		ProjectName: name,
		RepoRelDir:  dir,
		Workspace:   "production",
		ProjectCommandOutput: command.ProjectCommandOutput{PlanSuccess: &models.PlanSuccess{
			TerraformOutput: out,
			LockURL:         "https://atlantis.example.com/lock?id=" + name,
			RePlanCmd:       "atlantis plan -p " + name,
			ApplyCmd:        "atlantis apply -p " + name,
		}},
	}
}

func compactResult(name, dir string, out command.ProjectCommandOutput) command.ProjectResult {
	return command.ProjectResult{ProjectName: name, RepoRelDir: dir, Workspace: "production", ProjectCommandOutput: out}
}

func compactPolicy(passed bool) *models.PolicyCheckResults {
	return &models.PolicyCheckResults{
		PolicySetResults: []models.PolicySetResult{{
			PolicySetName:    "production-safety",
			PolicyOutput:     compactPolicyOut,
			Passed:           passed,
			ReqApprovalCount: 1,
		}},
		LockURL:            "https://atlantis.example.com/lock?id=network",
		RePlanCmd:          "atlantis plan -p network",
		ApplyCmd:           "atlantis apply -p network",
		ApprovePoliciesCmd: "atlantis approve_policies -p network",
	}
}

type compactScenario struct {
	name    string
	cmd     command.Name
	vcs     models.VCSHostType
	results []command.ProjectResult
	err     error
	failure string
}

func compactScenarios() []compactScenario {
	planBlocked := strings.Replace(compactApprovalFailure, "%s", "plan", 1)
	applyBlocked := strings.Replace(compactApprovalFailure, "%s", "apply", 1)
	longErr := compactPlanErr + strings.Repeat("\nretrying", 15)
	return []compactScenario{
		{name: "plan-destroy-drift", cmd: command.Plan, results: []command.ProjectResult{compactPlan("network", "infra/network", compactDestroyPlan)}},
		{name: "plan-ready", cmd: command.Plan, results: []command.ProjectResult{compactPlan("monitoring", "infra/monitoring", compactReadyPlan)}},
		{name: "plan-no-changes", cmd: command.Plan, results: []command.ProjectResult{compactPlan("dns", "infra/dns", compactNoChanges)}},
		{name: "plan-blocked", cmd: command.Plan, results: []command.ProjectResult{compactResult("database", "infra/database", command.ProjectCommandOutput{Failure: planBlocked})}},
		{name: "plan-error", cmd: command.Plan, results: []command.ProjectResult{compactResult("database", "infra/database", command.ProjectCommandOutput{Error: errors.New(compactPlanErr)})}},
		{name: "plan-error-long", cmd: command.Plan, results: []command.ProjectResult{compactResult("", "infra/database", command.ProjectCommandOutput{Error: errors.New(longErr)})}},
		{name: "plan-command-failure", cmd: command.Plan, failure: planBlocked},
		{name: "plan-command-error", cmd: command.Plan, err: errors.New("cloning repository: authentication failed")},
		{name: "apply-blocked", cmd: command.Apply, results: []command.ProjectResult{compactResult("network", "infra/network", command.ProjectCommandOutput{Failure: applyBlocked})}},
		{name: "apply-error", cmd: command.Apply, results: []command.ProjectResult{compactResult("network", "infra/network", command.ProjectCommandOutput{Error: errors.New(compactApplyErr)})}},
		{name: "apply-completed", cmd: command.Apply, results: []command.ProjectResult{compactResult("network", "infra/network", command.ProjectCommandOutput{ApplySuccess: compactApplyOut})}},
		{name: "apply-command-error", cmd: command.Apply, err: errors.New("fetching pull request status: connection refused")},
		{name: "apply-no-plans", cmd: command.Apply, results: []command.ProjectResult{}},
		{name: "policy-needs-approval", cmd: command.PolicyCheck, results: []command.ProjectResult{compactResult("network", "infra/network", command.ProjectCommandOutput{
			PolicyCheckResults: compactPolicy(false), Failure: "Some policy sets did not pass.",
		})}},
		{name: "policy-passed", cmd: command.PolicyCheck, results: []command.ProjectResult{compactResult("network", "infra/network", command.ProjectCommandOutput{PolicyCheckResults: compactPolicy(true)})}},
		{name: "multi-plan-mixed", cmd: command.Plan, results: []command.ProjectResult{
			compactPlan("network", "infra/network", compactDestroyPlan),
			compactResult("database", "infra/database", command.ProjectCommandOutput{Error: errors.New(compactPlanErr)}),
			compactPlan("monitoring", "infra/monitoring", compactReadyPlan),
			compactPlan("dns", "infra/dns", compactNoChanges),
		}},
		{name: "multi-plan-ready", cmd: command.Plan, results: []command.ProjectResult{
			compactPlan("monitoring", "infra/monitoring", compactReadyPlan),
			compactPlan("dns", "infra/dns", compactNoChanges),
		}},
		{name: "multi-plan-gitlab", cmd: command.Plan, vcs: models.Gitlab, results: []command.ProjectResult{
			compactPlan("network", "infra/network", compactDestroyPlan),
			compactPlan("dns", "infra/dns", compactNoChanges),
		}},
		{name: "multi-apply-mixed", cmd: command.Apply, results: []command.ProjectResult{
			compactResult("network", "infra/network", command.ProjectCommandOutput{ApplySuccess: compactApplyOut}),
			compactResult("database", "infra/database", command.ProjectCommandOutput{Failure: applyBlocked}),
			compactResult("monitoring", "infra/monitoring", command.ProjectCommandOutput{Error: errors.New(compactApplyErr)}),
		}},
		{name: "multi-policy-mixed", cmd: command.PolicyCheck, results: []command.ProjectResult{
			compactResult("network", "infra/network", command.ProjectCommandOutput{PolicyCheckResults: compactPolicy(false), Failure: "Some policy sets did not pass."}),
			compactResult("dns", "infra/dns", command.ProjectCommandOutput{PolicyCheckResults: compactPolicy(true)}),
		}},
		{name: "approve-policies", cmd: command.ApprovePolicies, results: []command.ProjectResult{
			compactResult("network", "infra/network", command.ProjectCommandOutput{PolicyCheckResults: compactPolicy(true)}),
			compactResult("dns", "infra/dns", command.ProjectCommandOutput{PolicyCheckResults: compactPolicy(true)}),
		}},
	}
}

func newCompactRenderer(overridesDir string, language string) *events.MarkdownRenderer {
	return events.NewMarkdownRenderer(
		true,         // gitlabSupportsCommonMark
		false,        // disableApplyAll
		false,        // disableApply
		false,        // disableMarkdownFolding
		false,        // disableRepoLocking
		false,        // enableDiffMarkdownFormat
		overridesDir, // markdownTemplateOverridesDir
		"atlantis",   // executableName
		false,        // hideUnchangedPlanComments
		false,        // quietPolicyChecks
		true,         // compactComments
		i18n.TranslatorConfig{LanguageCode: language},
	)
}

func renderCompact(t *testing.T, r *events.MarkdownRenderer, s compactScenario) string {
	t.Helper()
	vcs := s.vcs
	if vcs == 0 {
		vcs = models.Github
	}
	ctx := &command.Context{
		Log:  logging.NewNoopLogger(t).WithHistory(),
		Pull: models.PullRequest{BaseRepo: models.Repo{VCSHost: models.VCSHost{Type: vcs}}},
	}
	res := command.Result{ProjectResults: s.results, Error: s.err, Failure: s.failure}
	return r.Render(ctx, res, &events.CommentCommand{Name: s.cmd})
}

func TestRenderCompactComments(t *testing.T) {
	r := newCompactRenderer("", "en")
	for _, s := range compactScenarios() {
		t.Run(s.name, func(t *testing.T) {
			got := renderCompact(t, r, s) + "\n"
			path := filepath.Join("testdata", "compact-comments", s.name+".md")
			if *updateGolden {
				Ok(t, os.WriteFile(path, []byte(got), 0o600))
			}
			want, err := os.ReadFile(path)
			Ok(t, err)
			Equals(t, string(want), got)
			Assert(t, !strings.Contains(got, "this is a bug"), "template error in %s:\n%s", s.name, got)
		})
	}
}

func TestRenderCompactCommentsFallsBackOutsideEnglish(t *testing.T) {
	s := compactScenarios()[0]
	got := renderCompact(t, newCompactRenderer("", "es"), s)
	Assert(t, !strings.Contains(got, "## ⚠️"), "expected the Spanish layout, got:\n%s", got)
}

func TestRenderCompactCommentsOverridesWin(t *testing.T) {
	dir := t.TempDir()
	tmpl := `{{ define "singleProjectPlanSuccess" }}custom plan comment{{ end }}`
	Ok(t, os.WriteFile(filepath.Join(dir, "plan.tmpl"), []byte(tmpl), 0o600))
	got := renderCompact(t, newCompactRenderer(dir, "en"), compactScenarios()[1])
	Equals(t, "custom plan comment", got)
}
