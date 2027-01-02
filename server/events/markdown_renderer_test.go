// Copyright 2017 HootSuite Media Inc.
// SPDX-License-Identifier: Apache-2.0
// Modified hereafter by contributors to runatlantis/atlantis.

package events_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/runatlantis/atlantis/server/events"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/i18n"
	"github.com/runatlantis/atlantis/server/logging"
	. "github.com/runatlantis/atlantis/testing"
)

// Strip Carriage Returns, leading and trailing spaces and replace 'dollar' with 'backtick' in the string
func normalize(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "$", "`"), "\r", ""))
}

func TestRenderErr(t *testing.T) {
	err := errors.New("err")
	cases := []struct {
		Description string
		Command     command.Name
		Error       error
		Expected    string
	}{
		{
			"apply error",
			command.Apply,
			err,
			"**Apply Error**\n```\nerr\n```",
		},
		{
			"plan error",
			command.Plan,
			err,
			"**Plan Error**\n```\nerr\n```",
		},
		{
			"policy check error",
			command.PolicyCheck,
			fmt.Errorf("some conftest error"),
			"**Policy Check Error**\n```\nsome conftest error\n```",
		},
	}

	r := events.NewMarkdownRenderer(
		false,      // gitlabSupportsCommonMark
		false,      // disableApplyAll
		false,      // disableApply
		false,      // disableMarkdownFolding
		false,      // disableRepoLocking
		false,      // enableDiffMarkdownFormat
		"",         // markdownTemplateOverridesDir
		"atlantis", // executableName
		false,      // hideUnchangedPlanComments
		false,      // quietPolicyChecks
	)
	logger := logging.NewNoopLogger(t).WithHistory()
	logText := "log"
	logger.Info("%s", logText)
	ctx := &command.Context{
		Log: logger,
		Pull: models.PullRequest{
			BaseRepo: models.Repo{
				VCSHost: models.VCSHost{
					Type: models.Github,
				},
			},
		},
	}
	for _, c := range cases {
		res := command.Result{
			Error: c.Error,
		}
		for _, verbose := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s_%t", c.Description, verbose), func(t *testing.T) {
				cmd := &events.CommentCommand{
					Name:    c.Command,
					Verbose: verbose,
				}
				s := r.Render(ctx, res, cmd)
				if !verbose {
					Equals(t, normalize(c.Expected), normalize(s))
				} else {
					log := fmt.Sprintf("[INFO] %s", logText)
					Equals(t, normalize(c.Expected+
						fmt.Sprintf("\n<details><summary>Log</summary>\n<p>\n\n```\n%s\n```\n</p></details>", log)), normalize(s))
				}
			})
		}
	}
}

func TestRenderWorkingDirLockMetadata(t *testing.T) {
	const sha = "0123456789abcdef0123456789abcdef01234567"
	const commitURL = "https://github.com/owner/repo/commit/" + sha
	const jobURL = "https://atlantis.example.com/jobs/job-id"
	metadata := events.WorkingDirLockMetadata{HeadCommit: sha, CommitURL: commitURL, JobURL: jobURL}
	newLockError := func(ownerMetadata events.WorkingDirLockMetadata) error {
		locker := events.NewDefaultWorkingDirLocker()
		_, err := locker.TryLock("owner/repo", 1, "default", ".", "project", command.Plan, ownerMetadata)
		Ok(t, err)
		_, err = locker.TryLock("owner/repo", 1, "default", ".", "project", command.Apply, events.WorkingDirLockMetadata{})
		return err
	}
	newMultipleJobsLockError := func() error {
		locker := events.NewDefaultWorkingDirLocker()
		_, err := locker.TryLockPull("owner/repo", 1, command.Plan, metadata)
		Ok(t, err)
		for i, url := range []string{jobURL + "-1", jobURL + "-2"} {
			_, err = locker.TryLock("owner/repo", 1, "default", ".", fmt.Sprintf("project-%d", i), command.Plan, events.WorkingDirLockMetadata{HeadCommit: sha, JobURL: url})
			Ok(t, err)
		}
		_, err = locker.TryLockPull("owner/repo", 1, command.Apply, events.WorkingDirLockMetadata{})
		return err
	}
	newRenderer := func(language string) *events.MarkdownRenderer {
		return events.NewMarkdownRenderer(false, false, false, false, false, false, "", "atlantis", false, false, i18n.TranslatorConfig{LanguageCode: language})
	}
	ctx := &command.Context{
		Log:  logging.NewNoopLogger(t).WithHistory(),
		Pull: models.PullRequest{BaseRepo: models.Repo{VCSHost: models.VCSHost{Type: models.Github}}},
	}
	ctx.Log.Info("log output")

	t.Run("command error renders links before log", func(t *testing.T) {
		rendered := newRenderer("en").Render(ctx, command.Result{Error: newLockError(metadata)}, &events.CommentCommand{Name: command.Plan, Verbose: true})
		commitLink := "- Commit: [" + sha + "](" + commitURL + ")"
		jobLink := "- Blocking job: [View Atlantis execution](" + jobURL + ")"
		for _, text := range []string{"```\ncannot run", commitLink + "\n" + jobLink, "<details><summary>Log</summary>"} {
			if !strings.Contains(rendered, text) {
				t.Fatalf("expected %q in:\n%s", text, rendered)
			}
		}
		if strings.Index(rendered, "```") >= strings.Index(rendered, commitLink) || strings.Index(rendered, commitLink) >= strings.Index(rendered, jobLink) || strings.Index(rendered, jobLink) >= strings.Index(rendered, "<details><summary>Log</summary>") {
			t.Fatalf("unexpected command error ordering:\n%s", rendered)
		}
	})

	t.Run("link fallbacks are independent", func(t *testing.T) {
		shaOnly := newRenderer("en").Render(ctx, command.Result{Error: newLockError(events.WorkingDirLockMetadata{HeadCommit: sha})}, &events.CommentCommand{Name: command.Plan})
		if !strings.Contains(shaOnly, "for commit 0123456") || strings.Contains(shaOnly, "for commit "+sha) || strings.Contains(shaOnly, "- Commit:") || strings.Contains(shaOnly, "- Blocking job:") {
			t.Fatalf("unexpected SHA-only fallback:\n%s", shaOnly)
		}
		jobOnly := newRenderer("en").Render(ctx, command.Result{Error: newLockError(events.WorkingDirLockMetadata{JobURL: jobURL})}, &events.CommentCommand{Name: command.Plan})
		if strings.Contains(jobOnly, "- Commit:") || !strings.Contains(jobOnly, "- Blocking job: [View Atlantis execution]("+jobURL+")") {
			t.Fatalf("unexpected job-only fallback:\n%s", jobOnly)
		}
	})

	t.Run("project error renders links before context", func(t *testing.T) {
		result := command.ProjectResult{
			RepoRelDir: ".",
			Workspace:  "default",
			ProjectCommandOutput: command.ProjectCommandOutput{
				Error: newLockError(metadata),
				PlanSuccess: &models.PlanSuccess{
					TerraformOutput: "rendered context",
				},
			},
		}
		rendered := newRenderer("en").Render(ctx, command.Result{ProjectResults: []command.ProjectResult{result}}, &events.CommentCommand{Name: command.Plan})
		if !strings.Contains(rendered, "```\ncannot run") || strings.Index(rendered, "- Commit:") <= strings.Index(rendered, "```\ncannot run") || strings.Index(rendered, "rendered context") <= strings.Index(rendered, "- Blocking job:") {
			t.Fatalf("unexpected unwrapped error ordering:\n%s", rendered)
		}
	})

	t.Run("wrapped project error keeps context in details and links after", func(t *testing.T) {
		result := command.ProjectResult{
			RepoRelDir: ".",
			Workspace:  "default",
			ProjectCommandOutput: command.ProjectCommandOutput{
				Error: fmt.Errorf("%s%w", strings.Repeat("line\n", 13), newLockError(metadata)),
				PlanSuccess: &models.PlanSuccess{
					TerraformOutput: "rendered context",
				},
			},
		}
		rendered := newRenderer("en").Render(ctx, command.Result{ProjectResults: []command.ProjectResult{result}}, &events.CommentCommand{Name: command.Plan})
		closeDetails := strings.Index(rendered, "</details>")
		if strings.Index(rendered, "rendered context") >= closeDetails || closeDetails >= strings.Index(rendered, "- Commit:") || strings.Index(rendered, "- Commit:") >= strings.Index(rendered, "- Blocking job:") {
			t.Fatalf("unexpected wrapped error ordering:\n%s", rendered)
		}
	})

	t.Run("Spanish template has the same link structure", func(t *testing.T) {
		rendered := newRenderer("es").Render(ctx, command.Result{Error: newLockError(metadata)}, &events.CommentCommand{Name: command.Plan})
		if !strings.Contains(rendered, "- Commit: ["+sha+"]("+commitURL+")") || !strings.Contains(rendered, "- Trabajo bloqueante: [Ver ejecución de Atlantis]("+jobURL+")") {
			t.Fatalf("expected localized links in:\n%s", rendered)
		}
	})

	t.Run("multiple jobs notice is localized and outside error details", func(t *testing.T) {
		for _, tt := range []struct {
			language string
			notice   string
		}{
			{language: "en", notice: "- Multiple Atlantis jobs are currently running for this commit."},
			{language: "es", notice: "- Actualmente se están ejecutando varios trabajos de Atlantis para este commit."},
		} {
			t.Run(tt.language, func(t *testing.T) {
				err := newMultipleJobsLockError()
				unwrapped := newRenderer(tt.language).Render(ctx, command.Result{Error: err}, &events.CommentCommand{Name: command.Apply})
				fence := strings.Index(unwrapped, "\n```\n- Commit:")
				if notice := strings.Index(unwrapped, tt.notice); fence < 0 || notice < fence {
					t.Fatalf("expected notice below fenced error:\n%s", unwrapped)
				}

				result := command.ProjectResult{ProjectCommandOutput: command.ProjectCommandOutput{Error: fmt.Errorf("%s%w", strings.Repeat("line\n", 13), err)}}
				wrapped := newRenderer(tt.language).Render(ctx, command.Result{ProjectResults: []command.ProjectResult{result}}, &events.CommentCommand{Name: command.Apply})
				details := strings.Index(wrapped, "</details>")
				if notice := strings.Index(wrapped, tt.notice); details < 0 || notice < details {
					t.Fatalf("expected notice below wrapped error details:\n%s", wrapped)
				}
			})
		}
	})
}

func TestRenderFailure(t *testing.T) {
	cases := []struct {
		Description string
		Command     command.Name
		Failure     string
		Expected    string
	}{
		{
			"apply failure",
			command.Apply,
			"failure",
			"**Apply Failed**: failure",
		},
		{
			"plan failure",
			command.Plan,
			"failure",
			"**Plan Failed**: failure",
		},
		{
			"policy check failure",
			command.PolicyCheck,
			"failure",
			"**Policy Check Failed**: failure",
		},
	}

	r := events.NewMarkdownRenderer(
		false,      // gitlabSupportsCommonMark
		false,      // disableApplyAll
		false,      // disableApply
		false,      // disableMarkdownFolding
		false,      // disableRepoLocking
		false,      // enableDiffMarkdownFormat
		"",         // markdownTemplateOverridesDir
		"atlantis", // executableName
		false,      // hideUnchangedPlanComments
		false,      // quietPolicyChecks
	)
	logger := logging.NewNoopLogger(t).WithHistory()
	logText := "log"
	logger.Info("%s", logText)
	ctx := &command.Context{
		Log: logger,
		Pull: models.PullRequest{
			BaseRepo: models.Repo{
				VCSHost: models.VCSHost{
					Type: models.Github,
				},
			},
		},
	}

	for _, c := range cases {
		res := command.Result{
			Failure: c.Failure,
		}
		for _, verbose := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s_%t", c.Description, verbose), func(t *testing.T) {
				cmd := &events.CommentCommand{
					Name:    c.Command,
					Verbose: verbose,
				}
				s := r.Render(ctx, res, cmd)
				if !verbose {
					Equals(t, normalize(c.Expected), normalize(s))
				} else {
					log := fmt.Sprintf("[INFO] %s", logText)
					Equals(t, normalize(c.Expected+
						fmt.Sprintf("\n<details><summary>Log</summary>\n<p>\n\n```\n%s\n```\n</p></details>", log)), normalize(s))
				}
			})
		}
	}
}

func TestRenderSpanishLocalization(t *testing.T) {
	r := events.NewMarkdownRenderer(
		false,      // gitlabSupportsCommonMark
		false,      // disableApplyAll
		false,      // disableApply
		false,      // disableMarkdownFolding
		false,      // disableRepoLocking
		false,      // enableDiffMarkdownFormat
		"",         // markdownTemplateOverridesDir
		"atlantis", // executableName
		false,      // hideUnchangedPlanComments
		false,      // quietPolicyChecks
		i18n.TranslatorConfig{
			LanguageCode: "es", // language
		},
	)
	ctx := &command.Context{
		Log: logging.NewNoopLogger(t).WithHistory(),
		Pull: models.PullRequest{
			BaseRepo: models.Repo{
				VCSHost: models.VCSHost{
					Type: models.Github,
				},
			},
		},
	}

	planResult := command.Result{
		ProjectResults: []command.ProjectResult{
			{
				ProjectCommandOutput: command.ProjectCommandOutput{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "terraform-output",
						LockURL:         "lock-url",
						RePlanCmd:       "atlantis plan -d path -w workspace",
						ApplyCmd:        "atlantis apply -d path -w workspace",
					},
				},
				Workspace:  "workspace",
				RepoRelDir: "path",
			},
		},
	}
	planOutput := r.Render(ctx, planResult, &events.CommentCommand{Name: command.Plan})
	if !strings.Contains(planOutput, "Se ejecutó Planificar para directorio:") {
		t.Fatalf("expected Spanish plan header, got: %s", planOutput)
	}
	if !strings.Contains(planOutput, "Para **aplicar**") {
		t.Fatalf("expected Spanish plan apply instruction, got: %s", planOutput)
	}
	if !strings.Contains(planOutput, "Para **aplicar** este plan") {
		t.Fatalf("expected Spanish nested plan apply instruction, got: %s", planOutput)
	}
	if !strings.Contains(planOutput, "Para **eliminar** este plan y bloqueo") {
		t.Fatalf("expected Spanish nested plan delete instruction, got: %s", planOutput)
	}
	if !strings.Contains(planOutput, "Para **planificar** este proyecto de nuevo") {
		t.Fatalf("expected Spanish nested plan rerun instruction, got: %s", planOutput)
	}
	if strings.Contains(planOutput, "To **apply** this plan") || strings.Contains(planOutput, "To **delete** this plan and lock") || strings.Contains(planOutput, "To **plan** this project again") {
		t.Fatalf("expected no English nested plan instructions, got: %s", planOutput)
	}

	wrappedPlanResult := planResult
	wrappedPlanResult.ProjectResults[0].PlanSuccess = &models.PlanSuccess{
		TerraformOutput: strings.Repeat("terraform-output\n", 14),
		LockURL:         "lock-url",
		RePlanCmd:       "atlantis plan -d path -w workspace",
		ApplyCmd:        "atlantis apply -d path -w workspace",
	}
	wrappedPlanOutput := r.Render(ctx, wrappedPlanResult, &events.CommentCommand{Name: command.Plan})
	if !strings.Contains(wrappedPlanOutput, "<details><summary>Mostrar salida</summary>") {
		t.Fatalf("expected Spanish wrapped plan output summary, got: %s", wrappedPlanOutput)
	}
	if !strings.Contains(wrappedPlanOutput, "Para **aplicar** este plan") {
		t.Fatalf("expected Spanish wrapped plan apply instruction, got: %s", wrappedPlanOutput)
	}
	if strings.Contains(wrappedPlanOutput, "Show Output") || strings.Contains(wrappedPlanOutput, "To **apply** this plan") {
		t.Fatalf("expected no English wrapped plan text, got: %s", wrappedPlanOutput)
	}

	failureOutput := r.Render(ctx, command.Result{Failure: "fallo"}, &events.CommentCommand{Name: command.Apply})
	if !strings.Contains(failureOutput, "**Aplicar falló**: fallo") {
		t.Fatalf("expected Spanish failure rendering, got: %s", failureOutput)
	}

	importResult := command.Result{
		ProjectResults: []command.ProjectResult{
			{
				ProjectCommandOutput: command.ProjectCommandOutput{
					ImportSuccess: &models.ImportSuccess{
						Output:    "import-output",
						RePlanCmd: "atlantis plan -d path -w workspace",
					},
				},
				Workspace:   "workspace",
				RepoRelDir:  "path",
				ProjectName: "projectname",
			},
		},
	}
	importOutput := r.Render(ctx, importResult, &events.CommentCommand{Name: command.Import})
	if !strings.Contains(importOutput, "Se ejecutó Importar para proyecto:") {
		t.Fatalf("expected Spanish import header, got: %s", importOutput)
	}
	if !strings.Contains(importOutput, "Se descartó un archivo de plan") {
		t.Fatalf("expected Spanish import discarded-plan message, got: %s", importOutput)
	}
	if !strings.Contains(importOutput, "Para **planificar** este proyecto de nuevo") {
		t.Fatalf("expected Spanish import re-plan instruction, got: %s", importOutput)
	}
	if strings.Contains(importOutput, "Ran Importar") || strings.Contains(importOutput, "A plan file was discarded") || strings.Contains(importOutput, "To **plan** this project again") {
		t.Fatalf("expected no English import fallback text, got: %s", importOutput)
	}
}

func TestRenderCustomLanguageConfigOverride(t *testing.T) {
	tempDir := t.TempDir()
	customCatalogPath := filepath.Join(tempDir, "custom-language.yaml")
	err := os.WriteFile(customCatalogPath, []byte(`
pull_request_label: Pull Request (custom)
command_titles:
  plan: Plan (custom)
`), 0o600)
	Ok(t, err)

	r := events.NewMarkdownRenderer(
		false,      // gitlabSupportsCommonMark
		false,      // disableApplyAll
		false,      // disableApply
		false,      // disableMarkdownFolding
		false,      // disableRepoLocking
		false,      // enableDiffMarkdownFormat
		"",         // markdownTemplateOverridesDir
		"atlantis", // executableName
		false,      // hideUnchangedPlanComments
		false,      // quietPolicyChecks
		i18n.TranslatorConfig{
			LanguageCode: "de",              // unsupported without custom file
			CatalogPath:  customCatalogPath, // custom language config file
		},
	)
	ctx := &command.Context{
		Log: logging.NewNoopLogger(t).WithHistory(),
		Pull: models.PullRequest{
			BaseRepo: models.Repo{
				VCSHost: models.VCSHost{
					Type: models.Github,
				},
			},
		},
	}

	res := command.Result{
		ProjectResults: []command.ProjectResult{
			{
				ProjectCommandOutput: command.ProjectCommandOutput{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: "terraform-output",
						LockURL:         "lock-url",
						RePlanCmd:       "atlantis plan -d path -w workspace",
						ApplyCmd:        "atlantis apply -d path -w workspace",
					},
				},
				Workspace:  "workspace",
				RepoRelDir: "path",
			},
		},
	}

	output := r.Render(ctx, res, &events.CommentCommand{Name: command.Plan})
	if !strings.Contains(output, "Ran Plan (custom) for dir: `path` workspace: `workspace`") {
		t.Fatalf("expected command title override, got: %s", output)
	}
	if !strings.Contains(output, "Pull Request (custom)") {
		t.Fatalf("expected pull request label override, got: %s", output)
	}
}

func TestRenderUsesStableCommandIdentifierWhenTitlesCollide(t *testing.T) {
	tempDir := t.TempDir()
	customCatalogPath := filepath.Join(tempDir, "colliding-language.yaml")
	err := os.WriteFile(customCatalogPath, []byte(`
command_titles:
  plan: Run
  apply: Run
`), 0o600)
	Ok(t, err)

	r := events.NewMarkdownRenderer(
		false,      // gitlabSupportsCommonMark
		false,      // disableApplyAll
		false,      // disableApply
		false,      // disableMarkdownFolding
		false,      // disableRepoLocking
		false,      // enableDiffMarkdownFormat
		"",         // markdownTemplateOverridesDir
		"atlantis", // executableName
		false,      // hideUnchangedPlanComments
		false,      // quietPolicyChecks
		i18n.TranslatorConfig{
			LanguageCode: "de",
			CatalogPath:  customCatalogPath,
		},
	)
	ctx := &command.Context{
		Log: logging.NewNoopLogger(t).WithHistory(),
		Pull: models.PullRequest{
			BaseRepo: models.Repo{
				VCSHost: models.VCSHost{
					Type: models.Github,
				},
			},
		},
	}

	res := command.Result{
		ProjectResults: []command.ProjectResult{
			{
				ProjectCommandOutput: command.ProjectCommandOutput{
					ApplySuccess: "apply-success-output",
				},
				Workspace:  "workspace",
				RepoRelDir: "path",
			},
		},
	}

	output := r.Render(ctx, res, &events.CommentCommand{Name: command.Apply})
	if !strings.Contains(output, "Ran Run for dir: `path` workspace: `workspace`") {
		t.Fatalf("expected localized custom command title in output, got: %s", output)
	}
	if strings.Contains(output, "To **apply** all unapplied plans") {
		t.Fatalf("expected apply template selection despite colliding titles, got: %s", output)
	}
}

func TestRenderPolicyCheckIncludesPolicyOutputForLocalizedCommand(t *testing.T) {
	r := events.NewMarkdownRenderer(
		false,      // gitlabSupportsCommonMark
		false,      // disableApplyAll
		false,      // disableApply
		false,      // disableMarkdownFolding
		false,      // disableRepoLocking
		false,      // enableDiffMarkdownFormat
		"",         // markdownTemplateOverridesDir
		"atlantis", // executableName
		false,      // hideUnchangedPlanComments
		false,      // quietPolicyChecks
		i18n.TranslatorConfig{
			LanguageCode: "es",
		},
	)
	ctx := &command.Context{
		Log: logging.NewNoopLogger(t).WithHistory(),
		Pull: models.PullRequest{
			BaseRepo: models.Repo{
				VCSHost: models.VCSHost{
					Type: models.Github,
				},
			},
		},
	}

	res := command.Result{
		ProjectResults: []command.ProjectResult{
			{
				ProjectCommandOutput: command.ProjectCommandOutput{
					PolicyCheckResults: &models.PolicyCheckResults{
						PreConftestOutput: "pre-policy-output",
						PolicySetResults: []models.PolicySetResult{
							{PolicySetName: "set-a", PolicyOutput: "1 test, 1 passed, 0 warnings, 0 failures, 0 exceptions", Passed: true},
						},
						PostConftestOutput: "post-policy-output",
						LockURL:            "lock-url",
						RePlanCmd:          "atlantis plan -d path -w workspace",
						ApplyCmd:           "atlantis apply -d path -w workspace",
					},
				},
				Workspace:  "workspace",
				RepoRelDir: "path",
			},
		},
	}

	output := r.Render(ctx, res, &events.CommentCommand{Name: command.PolicyCheck})
	if !strings.Contains(output, "pre-policy-output") {
		t.Fatalf("expected policy pre-conftest output in localized rendering, got: %s", output)
	}
	if !strings.Contains(output, "post-policy-output") {
		t.Fatalf("expected policy post-conftest output in localized rendering, got: %s", output)
	}

	wrappedRes := command.Result{
		ProjectResults: []command.ProjectResult{
			{
				ProjectCommandOutput: command.ProjectCommandOutput{
					PolicyCheckResults: &models.PolicyCheckResults{
						PolicySetResults: []models.PolicySetResult{
							{
								PolicySetName: "set-a",
								PolicyOutput:  strings.Repeat("policy-output\n", 14) + "1 test, 1 passed, 0 warnings, 0 failures, 0 exceptions",
								Passed:        true,
							},
						},
						LockURL:   "lock-url",
						RePlanCmd: "atlantis plan -d path -w workspace",
						ApplyCmd:  "atlantis apply -d path -w workspace",
					},
				},
				Workspace:  "workspace",
				RepoRelDir: "path",
			},
		},
	}

	wrappedOutput := r.Render(ctx, wrappedRes, &events.CommentCommand{Name: command.PolicyCheck})
	if strings.Count(wrappedOutput, "<details") != strings.Count(wrappedOutput, "</details>") {
		t.Fatalf("expected balanced details tags in wrapped localized policy output, got: %s", wrappedOutput)
	}
	closeDetailsIndex := strings.Index(wrappedOutput, "</details>")
	applyInstructionIndex := strings.Index(wrappedOutput, "Para **aplicar** este plan")
	if closeDetailsIndex == -1 || applyInstructionIndex == -1 || closeDetailsIndex > applyInstructionIndex {
		t.Fatalf("expected Spanish policy apply instruction after closed output details block, got: %s", wrappedOutput)
	}
}

func TestRenderErrAndFailure(t *testing.T) {
	r := events.NewMarkdownRenderer(
		false,      // gitlabSupportsCommonMark
		false,      // disableApplyAll
		false,      // disableApply
		false,      // disableMarkdownFolding
		false,      // disableRepoLocking
		false,      // enableDiffMarkdownFormat
		"",         // markdownTemplateOverridesDir
		"atlantis", // executableName
		false,      // hideUnchangedPlanComments
		false,      // quietPolicyChecks
	)
	logger := logging.NewNoopLogger(t).WithHistory()
	ctx := &command.Context{
		Log: logger,
		Pull: models.PullRequest{
			BaseRepo: models.Repo{
				VCSHost: models.VCSHost{
					Type: models.Github,
				},
			},
		},
	}
	res := command.Result{
		Error:   errors.New("error"),
		Failure: "failure",
	}
	cmd := &events.CommentCommand{
		Name:    command.Plan,
		Verbose: false,
	}

	s := r.Render(ctx, res, cmd)
	Equals(t, "**Plan Error**\n```\nerror\n```", normalize(s))
}

func TestRenderProjectResults(t *testing.T) {
	cases := []struct {
		Description    string
		Command        command.Name
		SubCommand     string
		ProjectResults []command.ProjectResult
		VCSHost        models.VCSHostType
		Expected       string
	}{
		{
			"no projects",
			command.Plan,
			"",
			[]command.ProjectResult{},
			models.Github,
			"Ran Plan for 0 projects:\n\n",
		},
		{
			"single successful plan",
			command.Plan,
			"",
			[]command.ProjectResult{
				{
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "terraform-output",
							LockURL:         "lock-url",
							RePlanCmd:       "atlantis plan -d path -w workspace",
							ApplyCmd:        "atlantis apply -d path -w workspace",
						},
					},
					Workspace:  "workspace",
					RepoRelDir: "path",
				},
			},
			models.Github,
			`
Ran Plan for dir: $path$ workspace: $workspace$

$$$diff
terraform-output
$$$

* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  atlantis apply -d path -w workspace
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path -w workspace
  $$$

---
* :fast_forward: To **apply** all unapplied plans from this Pull Request, comment:
  $$$shell
  atlantis apply
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this Pull Request, comment:
  $$$shell
  atlantis unlock
  $$$
`,
		},
		{
			"single successful plan with main ahead",
			command.Plan,
			"",
			[]command.ProjectResult{
				{
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "terraform-output",
							LockURL:         "lock-url",
							RePlanCmd:       "atlantis plan -d path -w workspace",
							ApplyCmd:        "atlantis apply -d path -w workspace",
							MergedAgain:     true,
						},
					},
					Workspace:  "workspace",
					RepoRelDir: "path",
				},
			},
			models.Github,
			`
Ran Plan for dir: $path$ workspace: $workspace$

$$$diff
terraform-output
$$$

* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  atlantis apply -d path -w workspace
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path -w workspace
  $$$
:twisted_rightwards_arrows: Upstream was modified, a new merge was performed.

---
* :fast_forward: To **apply** all unapplied plans from this Pull Request, comment:
  $$$shell
  atlantis apply
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this Pull Request, comment:
  $$$shell
  atlantis unlock
  $$$
`,
		},
		{
			"single successful plan with project name",
			command.Plan,
			"",
			[]command.ProjectResult{
				{
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "terraform-output",
							LockURL:         "lock-url",
							RePlanCmd:       "atlantis plan -d path -w workspace",
							ApplyCmd:        "atlantis apply -d path -w workspace",
						},
					},
					Workspace:   "workspace",
					RepoRelDir:  "path",
					ProjectName: "projectname",
				},
			},
			models.Github,
			`
Ran Plan for project: $projectname$ dir: $path$ workspace: $workspace$

$$$diff
terraform-output
$$$

* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  atlantis apply -d path -w workspace
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path -w workspace
  $$$

---
* :fast_forward: To **apply** all unapplied plans from this Pull Request, comment:
  $$$shell
  atlantis apply
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this Pull Request, comment:
  $$$shell
  atlantis unlock
  $$$
`,
		},
		{
			"single successful policy check with multiple policy sets and project name",
			command.PolicyCheck,
			"",
			[]command.ProjectResult{
				{
					ProjectCommandOutput: command.ProjectCommandOutput{
						PolicyCheckResults: &models.PolicyCheckResults{
							PolicySetResults: []models.PolicySetResult{
								{
									PolicySetName: "policy1",
									// strings.Repeat require to get wrapped result
									PolicyOutput: `FAIL - <redacted plan file> - main - WARNING: Null Resource creation is prohibited.

2 tests, 1 passed, 0 warnings, 1 failure, 0 exceptions`,
									Passed:           false,
									ReqApprovalCount: 1,
								},
								{
									PolicySetName: "policy2",
									// strings.Repeat require to get wrapped result
									PolicyOutput:     "2 tests, 2 passed, 0 warnings, 0 failure, 0 exceptions",
									Passed:           true,
									ReqApprovalCount: 1,
								},
							},
							LockURL:   "lock-url",
							RePlanCmd: "atlantis plan -d path -w workspace",
							ApplyCmd:  "atlantis apply -d path -w workspace",
						},
					},
					Workspace:   "workspace",
					RepoRelDir:  "path",
					ProjectName: "projectname",
				},
			},
			models.Github,
			`
Ran Policy Check for project: $projectname$ dir: $path$ workspace: $workspace$

#### Policy Set: $policy1$
$$$diff
FAIL - <redacted plan file> - main - WARNING: Null Resource creation is prohibited.

2 tests, 1 passed, 0 warnings, 1 failure, 0 exceptions
$$$

#### Policy Set: $policy2$
$$$diff
2 tests, 2 passed, 0 warnings, 0 failure, 0 exceptions
$$$


#### Policy Approval Status:
$$$
policy set: policy1: requires: 1 approval(s), have: 0.
policy set: policy2: passed.
$$$
* :heavy_check_mark: To **approve** this project, comment:
  $$$shell
  
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To re-run policies **plan** this project again by commenting:
  $$$shell
  atlantis plan -d path -w workspace
  $$$

---
* :fast_forward: To **apply** all unapplied plans from this Pull Request, comment:
  $$$shell
  atlantis apply
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this Pull Request, comment:
  $$$shell
  atlantis unlock
  $$$
`,
		},
		{
			"single successful policy check with project name",
			command.PolicyCheck,
			"",
			[]command.ProjectResult{
				{
					ProjectCommandOutput: command.ProjectCommandOutput{
						PolicyCheckResults: &models.PolicyCheckResults{
							PolicySetResults: []models.PolicySetResult{
								{
									PolicySetName: "policy1",
									// strings.Repeat require to get wrapped result
									PolicyOutput: strings.Repeat("line\n", 13) + `FAIL - <redacted plan file> - main - WARNING: Null Resource creation is prohibited.

2 tests, 1 passed, 0 warnings, 1 failure, 0 exceptions`,
									Passed:           false,
									ReqApprovalCount: 1,
								},
							},
							LockURL:   "lock-url",
							RePlanCmd: "atlantis plan -d path -w workspace",
							ApplyCmd:  "atlantis apply -d path -w workspace",
						},
					},
					Workspace:   "workspace",
					RepoRelDir:  "path",
					ProjectName: "projectname",
				},
			},
			models.Github,
			`
Ran Policy Check for project: $projectname$ dir: $path$ workspace: $workspace$

<details><summary>Show Output</summary>

#### Policy Set: $policy1$
$$$diff
line
line
line
line
line
line
line
line
line
line
line
line
line
FAIL - <redacted plan file> - main - WARNING: Null Resource creation is prohibited.

2 tests, 1 passed, 0 warnings, 1 failure, 0 exceptions
$$$


</details>

#### Policy Approval Status:
$$$
policy set: policy1: requires: 1 approval(s), have: 0.
$$$
* :heavy_check_mark: To **approve** this project, comment:
  $$$shell
  
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To re-run policies **plan** this project again by commenting:
  $$$shell
  atlantis plan -d path -w workspace
  $$$
$$$
policy set: policy1: 2 tests, 1 passed, 0 warnings, 1 failure, 0 exceptions
$$$

---
* :fast_forward: To **apply** all unapplied plans from this Pull Request, comment:
  $$$shell
  atlantis apply
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this Pull Request, comment:
  $$$shell
  atlantis unlock
  $$$
`,
		},
		{
			"single successful import",
			command.Import,
			"",
			[]command.ProjectResult{
				{
					ProjectCommandOutput: command.ProjectCommandOutput{
						ImportSuccess: &models.ImportSuccess{
							Output:    "import-output",
							RePlanCmd: "atlantis plan -d path -w workspace",
						},
					},
					Workspace:   "workspace",
					RepoRelDir:  "path",
					ProjectName: "projectname",
				},
			},
			models.Github,
			`
Ran Import for project: $projectname$ dir: $path$ workspace: $workspace$

$$$diff
import-output
$$$

:put_litter_in_its_place: A plan file was discarded. Re-plan would be required before applying.

* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path -w workspace
  $$$
`,
		},
		{
			"single successful state rm",
			command.State,
			"rm",
			[]command.ProjectResult{
				{
					ProjectCommandOutput: command.ProjectCommandOutput{
						StateRmSuccess: &models.StateRmSuccess{
							Output:    "state-rm-output",
							RePlanCmd: "atlantis plan -d path -w workspace",
						},
					},
					Workspace:   "workspace",
					RepoRelDir:  "path",
					ProjectName: "projectname",
				},
			},
			models.Github,
			`
Ran State $rm$ for project: $projectname$ dir: $path$ workspace: $workspace$

$$$diff
state-rm-output
$$$

:put_litter_in_its_place: A plan file was discarded. Re-plan would be required before applying.

* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path -w workspace
  $$$
`,
		},
		{
			"single successful apply",
			command.Apply,
			"",
			[]command.ProjectResult{
				{
					ProjectCommandOutput: command.ProjectCommandOutput{
						ApplySuccess: "success",
					},
					Workspace:  "workspace",
					RepoRelDir: "path",
				},
			},
			models.Github,
			`
Ran Apply for dir: $path$ workspace: $workspace$

$$$diff
success
$$$
`,
		},
		{
			"single successful apply with project name",
			command.Apply,
			"",
			[]command.ProjectResult{
				{
					ProjectCommandOutput: command.ProjectCommandOutput{
						ApplySuccess: "success",
					},
					Workspace:   "workspace",
					RepoRelDir:  "path",
					ProjectName: "projectname",
				},
			},
			models.Github,
			`
Ran Apply for project: $projectname$ dir: $path$ workspace: $workspace$

$$$diff
success
$$$
`,
		},
		{
			"multiple successful plans",
			command.Plan,
			"",
			[]command.ProjectResult{
				{
					Workspace:  "workspace",
					RepoRelDir: "path",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "terraform-output",
							LockURL:         "lock-url",
							ApplyCmd:        "atlantis apply -d path -w workspace",
							RePlanCmd:       "atlantis plan -d path -w workspace",
						},
					},
				},
				{
					Workspace:   "workspace",
					RepoRelDir:  "path2",
					ProjectName: "projectname",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "terraform-output2",
							LockURL:         "lock-url2",
							ApplyCmd:        "atlantis apply -d path2 -w workspace",
							RePlanCmd:       "atlantis plan -d path2 -w workspace",
						},
					},
				},
			},
			models.Github,
			`
Ran Plan for 2 projects:

1. dir: $path$ workspace: $workspace$
1. project: $projectname$ dir: $path2$ workspace: $workspace$
---

### 1. dir: $path$ workspace: $workspace$
$$$diff
terraform-output
$$$

* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  atlantis apply -d path -w workspace
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path -w workspace
  $$$

---
### 2. project: $projectname$ dir: $path2$ workspace: $workspace$
$$$diff
terraform-output2
$$$

* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  atlantis apply -d path2 -w workspace
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url2)
* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path2 -w workspace
  $$$

---
### Plan Summary

2 projects, 2 with changes, 0 with no changes, 0 failed

* :fast_forward: To **apply** all unapplied plans from this Pull Request, comment:
  $$$shell
  atlantis apply
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this Pull Request, comment:
  $$$shell
  atlantis unlock
  $$$
`,
		},
		{
			"multiple successful policy checks",
			command.PolicyCheck,
			"",
			[]command.ProjectResult{
				{
					Workspace:  "workspace",
					RepoRelDir: "path",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PolicyCheckResults: &models.PolicyCheckResults{
							PolicySetResults: []models.PolicySetResult{
								{
									PolicySetName: "policy1",
									PolicyOutput:  "4 tests, 4 passed, 0 warnings, 0 failures, 0 exceptions",
									Passed:        true,
								},
							},
							LockURL:   "lock-url",
							ApplyCmd:  "atlantis apply -d path -w workspace",
							RePlanCmd: "atlantis plan -d path -w workspace",
						},
					},
				},
				{
					Workspace:   "workspace",
					RepoRelDir:  "path2",
					ProjectName: "projectname",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PolicyCheckResults: &models.PolicyCheckResults{
							PolicySetResults: []models.PolicySetResult{
								{
									PolicySetName: "policy1",
									PolicyOutput:  "4 tests, 4 passed, 0 warnings, 0 failures, 0 exceptions",
									Passed:        true,
								},
							}, LockURL: "lock-url2",
							ApplyCmd:  "atlantis apply -d path2 -w workspace",
							RePlanCmd: "atlantis plan -d path2 -w workspace",
						},
					},
				},
			},
			models.Github,
			`
Ran Policy Check for 2 projects:

1. dir: $path$ workspace: $workspace$
1. project: $projectname$ dir: $path2$ workspace: $workspace$
---

### 1. dir: $path$ workspace: $workspace$
#### Policy Set: $policy1$
$$$diff
4 tests, 4 passed, 0 warnings, 0 failures, 0 exceptions
$$$


* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  atlantis apply -d path -w workspace
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To re-run policies **plan** this project again by commenting:
  $$$shell
  atlantis plan -d path -w workspace
  $$$

---
### 2. project: $projectname$ dir: $path2$ workspace: $workspace$
#### Policy Set: $policy1$
$$$diff
4 tests, 4 passed, 0 warnings, 0 failures, 0 exceptions
$$$


* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  atlantis apply -d path2 -w workspace
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url2)
* :repeat: To re-run policies **plan** this project again by commenting:
  $$$shell
  atlantis plan -d path2 -w workspace
  $$$

---
* :fast_forward: To **apply** all unapplied plans from this Pull Request, comment:
  $$$shell
  atlantis apply
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this Pull Request, comment:
  $$$shell
  atlantis unlock
  $$$
`,
		},
		{
			"multiple successful applies",
			command.Apply,
			"",
			[]command.ProjectResult{
				{
					RepoRelDir:  "path",
					Workspace:   "workspace",
					ProjectName: "projectname",
					ProjectCommandOutput: command.ProjectCommandOutput{
						ApplySuccess: "success",
					},
				},
				{
					RepoRelDir: "path2",
					Workspace:  "workspace",
					ProjectCommandOutput: command.ProjectCommandOutput{
						ApplySuccess: "success2",
					},
				},
			},
			models.Github,
			`
Ran Apply for 2 projects:

1. project: $projectname$ dir: $path$ workspace: $workspace$
1. dir: $path2$ workspace: $workspace$
---

### 1. project: $projectname$ dir: $path$ workspace: $workspace$
$$$diff
success
$$$

---
### 2. dir: $path2$ workspace: $workspace$
$$$diff
success2
$$$

---
### Apply Summary

2 projects, 2 successful, 0 failed, 0 errored
`,
		},
		{
			"single errored plan",
			command.Plan,
			"",
			[]command.ProjectResult{
				{
					ProjectCommandOutput: command.ProjectCommandOutput{
						Error: errors.New("error"),
					},
					RepoRelDir: "path",
					Workspace:  "workspace",
				},
			},
			models.Github,
			`
Ran Plan for dir: $path$ workspace: $workspace$

**Plan Error**
$$$
error
$$$
`,
		},
		{
			"single failed plan",
			command.Plan,
			"",
			[]command.ProjectResult{
				{
					RepoRelDir: "path",
					Workspace:  "workspace",
					ProjectCommandOutput: command.ProjectCommandOutput{
						Failure: "failure",
					},
				},
			},
			models.Github,
			`
Ran Plan for dir: $path$ workspace: $workspace$

**Plan Failed**: failure
`,
		},
		{
			"successful, failed, and errored plan",
			command.Plan,
			"",
			[]command.ProjectResult{
				{
					Workspace:  "workspace",
					RepoRelDir: "path",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "terraform-output",
							LockURL:         "lock-url",
							ApplyCmd:        "atlantis apply -d path -w workspace",
							RePlanCmd:       "atlantis plan -d path -w workspace",
						},
					},
				},
				{
					Workspace:  "workspace",
					RepoRelDir: "path2",
					ProjectCommandOutput: command.ProjectCommandOutput{
						Failure: "failure",
					},
				},
				{
					Workspace:   "workspace",
					RepoRelDir:  "path3",
					ProjectName: "projectname",
					ProjectCommandOutput: command.ProjectCommandOutput{
						Error: errors.New("error"),
					},
				},
			},
			models.Github,
			`
Ran Plan for 3 projects:

1. dir: $path$ workspace: $workspace$
1. dir: $path2$ workspace: $workspace$
1. project: $projectname$ dir: $path3$ workspace: $workspace$
---

### 1. dir: $path$ workspace: $workspace$
$$$diff
terraform-output
$$$

* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  atlantis apply -d path -w workspace
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path -w workspace
  $$$

---
### 2. dir: $path2$ workspace: $workspace$
**Plan Failed**: failure

---
### 3. project: $projectname$ dir: $path3$ workspace: $workspace$
**Plan Error**
$$$
error
$$$

---
### Plan Summary

3 projects, 1 with changes, 0 with no changes, 2 failed

* :fast_forward: To **apply** all unapplied plans from this Pull Request, comment:
  $$$shell
  atlantis apply
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this Pull Request, comment:
  $$$shell
  atlantis unlock
  $$$
`,
		},
		{
			"successful, failed, and errored policy check",
			command.PolicyCheck,
			"",
			[]command.ProjectResult{
				{
					Workspace:  "workspace",
					RepoRelDir: "path",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PolicyCheckResults: &models.PolicyCheckResults{
							PolicySetResults: []models.PolicySetResult{
								{
									PolicySetName: "policy1",
									PolicyOutput:  "4 tests, 4 passed, 0 warnings, 0 failures, 0 exceptions",
									Passed:        true,
								},
							}, LockURL: "lock-url",
							ApplyCmd:  "atlantis apply -d path -w workspace",
							RePlanCmd: "atlantis plan -d path -w workspace",
						},
					},
				},
				{
					Workspace:  "workspace",
					RepoRelDir: "path2",
					ProjectCommandOutput: command.ProjectCommandOutput{
						Failure: "failure",
						PolicyCheckResults: &models.PolicyCheckResults{
							PolicySetResults: []models.PolicySetResult{
								{
									PolicySetName:    "policy1",
									PolicyOutput:     "4 tests, 2 passed, 0 warnings, 2 failures, 0 exceptions",
									Passed:           false,
									ReqApprovalCount: 1,
								},
							}, LockURL: "lock-url",
							ApplyCmd:  "atlantis apply -d path -w workspace",
							RePlanCmd: "atlantis plan -d path -w workspace",
						},
					},
				},
				{
					Workspace:   "workspace",
					RepoRelDir:  "path3",
					ProjectName: "projectname",
					ProjectCommandOutput: command.ProjectCommandOutput{
						Error: errors.New("error"),
					},
				},
			},
			models.Github,
			`
Ran Policy Check for 3 projects:

1. dir: $path$ workspace: $workspace$
1. dir: $path2$ workspace: $workspace$
1. project: $projectname$ dir: $path3$ workspace: $workspace$
---

### 1. dir: $path$ workspace: $workspace$
#### Policy Set: $policy1$
$$$diff
4 tests, 4 passed, 0 warnings, 0 failures, 0 exceptions
$$$


* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  atlantis apply -d path -w workspace
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To re-run policies **plan** this project again by commenting:
  $$$shell
  atlantis plan -d path -w workspace
  $$$

---
### 2. dir: $path2$ workspace: $workspace$
**Policy Check Failed**: failure
#### Policy Set: $policy1$
$$$diff
4 tests, 2 passed, 0 warnings, 2 failures, 0 exceptions
$$$


#### Policy Approval Status:
$$$
policy set: policy1: requires: 1 approval(s), have: 0.
$$$
* :heavy_check_mark: To **approve** this project, comment:
  $$$shell
  
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To re-run policies **plan** this project again by commenting:
  $$$shell
  atlantis plan -d path -w workspace
  $$$

---
### 3. project: $projectname$ dir: $path3$ workspace: $workspace$
**Policy Check Error**
$$$
error
$$$

---
* :heavy_check_mark: To **approve** all unapplied plans from this Pull Request, comment:
  $$$shell
  atlantis approve_policies
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this Pull Request, comment:
  $$$shell
  atlantis unlock
  $$$
* :repeat: To re-run policies **plan** this project again by commenting:
  $$$shell
  atlantis plan
  $$$
`,
		},
		{
			"approved policy set shows output in details",
			command.PolicyCheck,
			"",
			[]command.ProjectResult{
				{
					Workspace:  "workspace",
					RepoRelDir: "path",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PolicyCheckResults: &models.PolicyCheckResults{
							PolicySetResults: []models.PolicySetResult{
								{
									PolicySetName:    "policy1",
									PolicyOutput:     "FAIL - deny_something\n1 tests, 0 passed, 0 warnings, 1 failure, 0 exceptions",
									Passed:           false,
									ReqApprovalCount: 1,
									PolicyItemRegex:  ".+",
									Hashes: []string{
										models.HashPolicyItem("FAIL - deny_something"),
										models.HashPolicyItem("1 tests, 0 passed, 0 warnings, 1 failure, 0 exceptions"),
									},
									Approvals: []models.PolicySetApproval{{
										Approver: "boss",
										Hashes: []string{
											models.HashPolicyItem("FAIL - deny_something"),
											models.HashPolicyItem("1 tests, 0 passed, 0 warnings, 1 failure, 0 exceptions"),
										},
									}},
								},
								{
									PolicySetName: "policy2",
									PolicyOutput:  "2 tests, 2 passed, 0 warnings, 0 failures, 0 exceptions",
									Passed:        true,
								},
							},
							LockURL:   "lock-url",
							ApplyCmd:  "atlantis apply -d path -w workspace",
							RePlanCmd: "atlantis plan -d path -w workspace",
						},
					},
				},
			},
			models.Github,
			`
Ran Policy Check for dir: $path$ workspace: $workspace$

#### Policy Set: $policy1$
<details><summary>:white_check_mark: 2 previously approved items</summary>

$$$diff
FAIL - deny_something
1 tests, 0 passed, 0 warnings, 1 failure, 0 exceptions
$$$
</details>

#### Policy Set: $policy2$
$$$diff
2 tests, 2 passed, 0 warnings, 0 failures, 0 exceptions
$$$


* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  atlantis apply -d path -w workspace
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To re-run policies **plan** this project again by commenting:
  $$$shell
  atlantis plan -d path -w workspace
  $$$

---
* :fast_forward: To **apply** all unapplied plans from this Pull Request, comment:
  $$$shell
  atlantis apply
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this Pull Request, comment:
  $$$shell
  atlantis unlock
  $$$
`,
		},
		{
			"partially approved multi-set policy check",
			command.PolicyCheck,
			"",
			[]command.ProjectResult{
				{
					Workspace:  "workspace",
					RepoRelDir: "path",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PolicyCheckResults: &models.PolicyCheckResults{
							PolicySetResults: []models.PolicySetResult{
								{
									PolicySetName:    "policy1",
									PolicyOutput:     "FAIL - deny_something\n1 tests, 0 passed, 0 warnings, 1 failure, 0 exceptions",
									Passed:           false,
									ReqApprovalCount: 1,
									PolicyItemRegex:  ".+",
									Hashes: []string{
										models.HashPolicyItem("FAIL - deny_something"),
										models.HashPolicyItem("1 tests, 0 passed, 0 warnings, 1 failure, 0 exceptions"),
									},
									Approvals: []models.PolicySetApproval{{
										Approver: "boss",
										Hashes: []string{
											models.HashPolicyItem("FAIL - deny_something"),
											models.HashPolicyItem("1 tests, 0 passed, 0 warnings, 1 failure, 0 exceptions"),
										},
									}},
								},
								{
									PolicySetName:    "policy2",
									PolicyOutput:     "FAIL - deny_other\n1 tests, 0 passed, 0 warnings, 1 failure, 0 exceptions",
									Passed:           false,
									ReqApprovalCount: 1,
								},
							},
							LockURL:            "lock-url",
							ApplyCmd:           "atlantis apply -d path -w workspace",
							RePlanCmd:          "atlantis plan -d path -w workspace",
							ApprovePoliciesCmd: "atlantis approve_policies -d path -w workspace",
						},
					},
				},
			},
			models.Github,
			`
Ran Policy Check for dir: $path$ workspace: $workspace$

#### Policy Set: $policy1$
<details><summary>:white_check_mark: 2 previously approved items</summary>

$$$diff
FAIL - deny_something
1 tests, 0 passed, 0 warnings, 1 failure, 0 exceptions
$$$
</details>

#### Policy Set: $policy2$
$$$diff
FAIL - deny_other
1 tests, 0 passed, 0 warnings, 1 failure, 0 exceptions
$$$


#### Policy Approval Status:
$$$
policy set: policy1: approved.
policy set: policy2: requires: 1 approval(s), have: 0.
$$$
* :heavy_check_mark: To **approve** this project, comment:
  $$$shell
  atlantis approve_policies -d path -w workspace
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To re-run policies **plan** this project again by commenting:
  $$$shell
  atlantis plan -d path -w workspace
  $$$

---
* :fast_forward: To **apply** all unapplied plans from this Pull Request, comment:
  $$$shell
  atlantis apply
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this Pull Request, comment:
  $$$shell
  atlantis unlock
  $$$
`,
		},
		{
			"per-item filtering with stale approval",
			command.PolicyCheck,
			"",
			[]command.ProjectResult{
				{
					Workspace:  "workspace",
					RepoRelDir: "path",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PolicyCheckResults: &models.PolicyCheckResults{
							PolicySetResults: []models.PolicySetResult{
								{
									PolicySetName:    "policy1",
									PolicyOutput:     "FAIL - deny_something\nFAIL - deny_other",
									Passed:           false,
									ReqApprovalCount: 1,
									PolicyItemRegex:  ".+",
									Hashes: []string{
										models.HashPolicyItem("FAIL - deny_something"),
										models.HashPolicyItem("FAIL - deny_other"),
									},
									Approvals: []models.PolicySetApproval{{
										Approver: "boss",
										Hashes: []string{
											models.HashPolicyItem("FAIL - deny_something"),
											models.HashPolicyItem("old_line"),
										},
									}},
								},
							},
							LockURL:            "lock-url",
							ApplyCmd:           "atlantis apply -d path -w workspace",
							RePlanCmd:          "atlantis plan -d path -w workspace",
							ApprovePoliciesCmd: "atlantis approve_policies -d path -w workspace",
						},
					},
				},
			},
			models.Github,
			`
Ran Policy Check for dir: $path$ workspace: $workspace$

#### Policy Set: $policy1$
$$$diff
FAIL - deny_other
$$$
<details><summary>:white_check_mark: 1 previously approved item</summary>

$$$diff
FAIL - deny_something
$$$
</details>


#### Policy Approval Status:
$$$
policy set: policy1: requires: 1 approval(s), have: 0.
$$$
* :heavy_check_mark: To **approve** this project, comment:
  $$$shell
  atlantis approve_policies -d path -w workspace
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To re-run policies **plan** this project again by commenting:
  $$$shell
  atlantis plan -d path -w workspace
  $$$

---
* :fast_forward: To **apply** all unapplied plans from this Pull Request, comment:
  $$$shell
  atlantis apply
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this Pull Request, comment:
  $$$shell
  atlantis unlock
  $$$
`,
		},
		{
			"successful, failed, and errored apply",
			command.Apply,
			"",
			[]command.ProjectResult{
				{
					Workspace:  "workspace",
					RepoRelDir: "path",
					ProjectCommandOutput: command.ProjectCommandOutput{
						ApplySuccess: "success",
					},
				},
				{
					Workspace:  "workspace",
					RepoRelDir: "path2",
					ProjectCommandOutput: command.ProjectCommandOutput{
						Failure: "failure",
					},
				},
				{
					Workspace:  "workspace",
					RepoRelDir: "path3",
					ProjectCommandOutput: command.ProjectCommandOutput{
						Error: errors.New("error"),
					},
				},
			},
			models.Github,
			`
Ran Apply for 3 projects:

1. dir: $path$ workspace: $workspace$
1. dir: $path2$ workspace: $workspace$
1. dir: $path3$ workspace: $workspace$
---

### 1. dir: $path$ workspace: $workspace$
$$$diff
success
$$$

---
### 2. dir: $path2$ workspace: $workspace$
**Apply Failed**: failure

---
### 3. dir: $path3$ workspace: $workspace$
**Apply Error**
$$$
error
$$$

---
### Apply Summary

3 projects, 1 successful, 1 failed, 1 errored
`,
		},
		{
			"successful, failed, and errored apply",
			command.Apply,
			"",
			[]command.ProjectResult{
				{
					Workspace:  "workspace",
					RepoRelDir: "path",
					ProjectCommandOutput: command.ProjectCommandOutput{
						ApplySuccess: "success",
					},
				},
				{
					Workspace:  "workspace",
					RepoRelDir: "path2",
					ProjectCommandOutput: command.ProjectCommandOutput{
						Failure: "failure",
					},
				},
				{
					Workspace:  "workspace",
					RepoRelDir: "path3",
					ProjectCommandOutput: command.ProjectCommandOutput{
						Error: errors.New("error"),
					},
				},
			},
			models.Github,
			`
Ran Apply for 3 projects:

1. dir: $path$ workspace: $workspace$
1. dir: $path2$ workspace: $workspace$
1. dir: $path3$ workspace: $workspace$
---

### 1. dir: $path$ workspace: $workspace$
$$$diff
success
$$$

---
### 2. dir: $path2$ workspace: $workspace$
**Apply Failed**: failure

---
### 3. dir: $path3$ workspace: $workspace$
**Apply Error**
$$$
error
$$$

---
### Apply Summary

3 projects, 1 successful, 1 failed, 1 errored
`,
		},
	}

	r := events.NewMarkdownRenderer(
		false,      // gitlabSupportsCommonMark
		false,      // disableApplyAll
		false,      // disableApply
		false,      // disableMarkdownFolding
		false,      // disableRepoLocking
		false,      // enableDiffMarkdownFormat
		"",         // markdownTemplateOverridesDir
		"atlantis", // executableName
		false,      // hideUnchangedPlanComments
		false,      // quietPolicyChecks
	)
	logger := logging.NewNoopLogger(t).WithHistory()
	logText := "log"
	logger.Info("%s", logText)
	ctx := &command.Context{
		Log: logger,
		Pull: models.PullRequest{
			BaseRepo: models.Repo{
				VCSHost: models.VCSHost{
					Type: models.Github,
				},
			},
		},
	}
	for _, c := range cases {
		t.Run(c.Description, func(t *testing.T) {
			res := command.Result{
				ProjectResults: c.ProjectResults,
			}
			for _, verbose := range []bool{true, false} {
				t.Run(c.Description, func(t *testing.T) {
					cmd := &events.CommentCommand{
						Name:    c.Command,
						SubName: c.SubCommand,
						Verbose: verbose,
					}
					s := r.Render(ctx, res, cmd)
					if !verbose {
						Equals(t, normalize(c.Expected), normalize(s))
					} else {
						log := fmt.Sprintf("[INFO] %s", logText)
						Equals(t, normalize(c.Expected+
							fmt.Sprintf("<details><summary>Log</summary>\n<p>\n\n```\n%s\n```\n</p></details>", log)), normalize(s))
					}
				})
			}
		})
	}
}

func TestRenderProjectResultsWithQuietPolicyChecks(t *testing.T) {
	cases := []struct {
		Description    string
		Command        command.Name
		SubCommand     string
		ProjectResults []command.ProjectResult
		VCSHost        models.VCSHostType
		Expected       string
	}{
		{
			"single successful policy check with multiple policy sets and project name",
			command.PolicyCheck,
			"",
			[]command.ProjectResult{
				{
					ProjectCommandOutput: command.ProjectCommandOutput{
						PolicyCheckResults: &models.PolicyCheckResults{
							PolicySetResults: []models.PolicySetResult{
								{
									PolicySetName: "policy1",
									PolicyOutput: `FAIL - <redacted plan file> - main - WARNING: Null Resource creation is prohibited.

2 tests, 1 passed, 0 warnings, 1 failure, 0 exceptions`,
									Passed:           false,
									ReqApprovalCount: 1,
								},
								{
									PolicySetName:    "policy2",
									PolicyOutput:     "2 tests, 2 passed, 0 warnings, 0 failure, 0 exceptions",
									Passed:           true,
									ReqApprovalCount: 1,
								},
							},
							LockURL:   "lock-url",
							RePlanCmd: "atlantis plan -d path -w workspace",
							ApplyCmd:  "atlantis apply -d path -w workspace",
						},
					},
					Workspace:   "workspace",
					RepoRelDir:  "path",
					ProjectName: "projectname",
				},
			},
			models.Github,
			`
Ran Policy Check for project: $projectname$ dir: $path$ workspace: $workspace$

#### Policy Set: $policy1$
$$$diff
FAIL - <redacted plan file> - main - WARNING: Null Resource creation is prohibited.

2 tests, 1 passed, 0 warnings, 1 failure, 0 exceptions
$$$

#### Policy Set: $policy2$
$$$diff
2 tests, 2 passed, 0 warnings, 0 failure, 0 exceptions
$$$


#### Policy Approval Status:
$$$
policy set: policy1: requires: 1 approval(s), have: 0.
policy set: policy2: passed.
$$$
* :heavy_check_mark: To **approve** this project, comment:
  $$$shell
  
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To re-run policies **plan** this project again by commenting:
  $$$shell
  atlantis plan -d path -w workspace
  $$$

---
* :fast_forward: To **apply** all unapplied plans from this Pull Request, comment:
  $$$shell
  atlantis apply
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this Pull Request, comment:
  $$$shell
  atlantis unlock
  $$$
`,
		},
		{
			"single successful policy check with project name",
			command.PolicyCheck,
			"",
			[]command.ProjectResult{
				{
					ProjectCommandOutput: command.ProjectCommandOutput{
						PolicyCheckResults: &models.PolicyCheckResults{
							PolicySetResults: []models.PolicySetResult{
								{
									PolicySetName: "policy1",
									// strings.Repeat require to get wrapped result
									PolicyOutput: strings.Repeat("line\n", 13) + `FAIL - <redacted plan file> - main - WARNING: Null Resource creation is prohibited.

2 tests, 1 passed, 0 warnings, 1 failure, 0 exceptions`,
									Passed:           false,
									ReqApprovalCount: 1,
								},
							},
							LockURL:   "lock-url",
							RePlanCmd: "atlantis plan -d path -w workspace",
							ApplyCmd:  "atlantis apply -d path -w workspace",
						},
					},
					Workspace:   "workspace",
					RepoRelDir:  "path",
					ProjectName: "projectname",
				},
			},
			models.Github,
			`
Ran Policy Check for project: $projectname$ dir: $path$ workspace: $workspace$

<details><summary>Show Output</summary>

#### Policy Set: $policy1$
$$$diff
line
line
line
line
line
line
line
line
line
line
line
line
line
FAIL - <redacted plan file> - main - WARNING: Null Resource creation is prohibited.

2 tests, 1 passed, 0 warnings, 1 failure, 0 exceptions
$$$


</details>

#### Policy Approval Status:
$$$
policy set: policy1: requires: 1 approval(s), have: 0.
$$$
* :heavy_check_mark: To **approve** this project, comment:
  $$$shell
  
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To re-run policies **plan** this project again by commenting:
  $$$shell
  atlantis plan -d path -w workspace
  $$$
$$$
policy set: policy1: 2 tests, 1 passed, 0 warnings, 1 failure, 0 exceptions
$$$

---
* :fast_forward: To **apply** all unapplied plans from this Pull Request, comment:
  $$$shell
  atlantis apply
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this Pull Request, comment:
  $$$shell
  atlantis unlock
  $$$
`,
		},
		{
			"multiple successful policy checks",
			command.PolicyCheck,
			"",
			[]command.ProjectResult{
				{
					Workspace:  "workspace",
					RepoRelDir: "path",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PolicyCheckResults: &models.PolicyCheckResults{
							PolicySetResults: []models.PolicySetResult{
								{
									PolicySetName: "policy1",
									PolicyOutput:  "4 tests, 4 passed, 0 warnings, 0 failures, 0 exceptions",
									Passed:        true,
								},
							},
							LockURL:   "lock-url",
							ApplyCmd:  "atlantis apply -d path -w workspace",
							RePlanCmd: "atlantis plan -d path -w workspace",
						},
					},
				},
				{
					Workspace:   "workspace",
					RepoRelDir:  "path2",
					ProjectName: "projectname",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PolicyCheckResults: &models.PolicyCheckResults{
							PolicySetResults: []models.PolicySetResult{
								{
									PolicySetName: "policy1",
									PolicyOutput:  "4 tests, 4 passed, 0 warnings, 0 failures, 0 exceptions",
									Passed:        true,
								},
							}, LockURL: "lock-url2",
							ApplyCmd:  "atlantis apply -d path2 -w workspace",
							RePlanCmd: "atlantis plan -d path2 -w workspace",
						},
					},
				},
			},
			models.Github,
			`
Ran Policy Check for 2 projects:

1. dir: $path$ workspace: $workspace$
1. project: $projectname$ dir: $path2$ workspace: $workspace$
---

* :fast_forward: To **apply** all unapplied plans from this Pull Request, comment:
  $$$shell
  atlantis apply
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this Pull Request, comment:
  $$$shell
  atlantis unlock
  $$$
`,
		},
		{
			"successful, failed, and errored policy check",
			command.PolicyCheck,
			"",
			[]command.ProjectResult{
				{
					Workspace:  "workspace",
					RepoRelDir: "path",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PolicyCheckResults: &models.PolicyCheckResults{
							PolicySetResults: []models.PolicySetResult{
								{
									PolicySetName: "policy1",
									PolicyOutput:  "4 tests, 4 passed, 0 warnings, 0 failures, 0 exceptions",
									Passed:        true,
								},
							}, LockURL: "lock-url",
							ApplyCmd:  "atlantis apply -d path -w workspace",
							RePlanCmd: "atlantis plan -d path -w workspace",
						},
					},
				},
				{
					Workspace:  "workspace",
					RepoRelDir: "path2",
					ProjectCommandOutput: command.ProjectCommandOutput{
						Failure: "failure",
						PolicyCheckResults: &models.PolicyCheckResults{
							PolicySetResults: []models.PolicySetResult{
								{
									PolicySetName:    "policy1",
									PolicyOutput:     "4 tests, 2 passed, 0 warnings, 2 failures, 0 exceptions",
									Passed:           false,
									ReqApprovalCount: 1,
								},
							}, LockURL: "lock-url",
							ApplyCmd:  "atlantis apply -d path -w workspace",
							RePlanCmd: "atlantis plan -d path -w workspace",
						},
					},
				},
				{
					Workspace:   "workspace",
					RepoRelDir:  "path3",
					ProjectName: "projectname",
					ProjectCommandOutput: command.ProjectCommandOutput{
						Error: errors.New("error"),
					},
				},
			},
			models.Github,
			`
Ran Policy Check for 3 projects:

1. dir: $path$ workspace: $workspace$
1. dir: $path2$ workspace: $workspace$
1. project: $projectname$ dir: $path3$ workspace: $workspace$
---

### 2. dir: $path2$ workspace: $workspace$
**Policy Check Failed**: failure
#### Policy Set: $policy1$
$$$diff
4 tests, 2 passed, 0 warnings, 2 failures, 0 exceptions
$$$


#### Policy Approval Status:
$$$
policy set: policy1: requires: 1 approval(s), have: 0.
$$$
* :heavy_check_mark: To **approve** this project, comment:
  $$$shell
  
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To re-run policies **plan** this project again by commenting:
  $$$shell
  atlantis plan -d path -w workspace
  $$$

---
### 3. project: $projectname$ dir: $path3$ workspace: $workspace$
**Policy Check Error**
$$$
error
$$$

---
* :heavy_check_mark: To **approve** all unapplied plans from this Pull Request, comment:
  $$$shell
  atlantis approve_policies
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this Pull Request, comment:
  $$$shell
  atlantis unlock
  $$$
* :repeat: To re-run policies **plan** this project again by commenting:
  $$$shell
  atlantis plan
  $$$
`,
		},
	}

	r := events.NewMarkdownRenderer(
		false,      // gitlabSupportsCommonMark
		false,      // disableApplyAll
		false,      // disableApply
		false,      // disableMarkdownFolding
		false,      // disableRepoLocking
		false,      // enableDiffMarkdownFormat
		"",         // markdownTemplateOverridesDir
		"atlantis", // executableName
		false,      // hideUnchangedPlanComments
		true,       // quietPolicyChecks
	)
	logger := logging.NewNoopLogger(t).WithHistory()
	logText := "log"
	logger.Info("%s", logText)
	ctx := &command.Context{
		Log: logger,
		Pull: models.PullRequest{
			BaseRepo: models.Repo{
				VCSHost: models.VCSHost{
					Type: models.Github,
				},
			},
		},
	}
	for _, c := range cases {
		t.Run(c.Description, func(t *testing.T) {
			res := command.Result{
				ProjectResults: c.ProjectResults,
			}
			for _, verbose := range []bool{true, false} {
				t.Run(c.Description, func(t *testing.T) {
					cmd := &events.CommentCommand{
						Name:    c.Command,
						SubName: c.SubCommand,
						Verbose: verbose,
					}
					s := r.Render(ctx, res, cmd)
					if !verbose {
						Equals(t, normalize(c.Expected), normalize(s))
					} else {
						log := fmt.Sprintf("[INFO] %s", logText)
						Equals(t, normalize(c.Expected+
							fmt.Sprintf("<details><summary>Log</summary>\n<p>\n\n```\n%s\n```\n</p></details>", log)), normalize(s))
					}
				})
			}
		})
	}
}

// Test that if disable apply all is set then the apply all footer is not added
func TestRenderProjectResultsDisableApplyAll(t *testing.T) {
	cases := []struct {
		Description    string
		Command        command.Name
		ProjectResults []command.ProjectResult
		VCSHost        models.VCSHostType
		Expected       string
	}{
		{
			"single successful plan with disable apply all set",
			command.Plan,
			[]command.ProjectResult{
				{
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "terraform-output",
							LockURL:         "lock-url",
							RePlanCmd:       "atlantis plan -d path -w workspace",
							ApplyCmd:        "atlantis apply -d path -w workspace",
						},
					},
					Workspace:  "workspace",
					RepoRelDir: "path",
				},
			},
			models.Github,
			`
Ran Plan for dir: $path$ workspace: $workspace$

$$$diff
terraform-output
$$$

* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  atlantis apply -d path -w workspace
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path -w workspace
  $$$
`,
		},
		{
			"single successful plan with project name with disable apply all set",
			command.Plan,
			[]command.ProjectResult{
				{
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "terraform-output",
							LockURL:         "lock-url",
							RePlanCmd:       "atlantis plan -d path -w workspace",
							ApplyCmd:        "atlantis apply -d path -w workspace",
						},
					},
					Workspace:   "workspace",
					RepoRelDir:  "path",
					ProjectName: "projectname",
				},
			},
			models.Github,
			`
Ran Plan for project: $projectname$ dir: $path$ workspace: $workspace$

$$$diff
terraform-output
$$$

* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  atlantis apply -d path -w workspace
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path -w workspace
  $$$
`,
		},
		{
			"multiple successful plans, disable apply all set",
			command.Plan,
			[]command.ProjectResult{
				{
					Workspace:  "workspace",
					RepoRelDir: "path",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "terraform-output",
							LockURL:         "lock-url",
							ApplyCmd:        "atlantis apply -d path -w workspace",
							RePlanCmd:       "atlantis plan -d path -w workspace",
						},
					},
				},
				{
					Workspace:   "workspace",
					RepoRelDir:  "path2",
					ProjectName: "projectname",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "terraform-output2",
							LockURL:         "lock-url2",
							ApplyCmd:        "atlantis apply -d path2 -w workspace",
							RePlanCmd:       "atlantis plan -d path2 -w workspace",
						},
					},
				},
			},
			models.Github,
			`
Ran Plan for 2 projects:

1. dir: $path$ workspace: $workspace$
1. project: $projectname$ dir: $path2$ workspace: $workspace$
---

### 1. dir: $path$ workspace: $workspace$
$$$diff
terraform-output
$$$

* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  atlantis apply -d path -w workspace
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path -w workspace
  $$$

---
### 2. project: $projectname$ dir: $path2$ workspace: $workspace$
$$$diff
terraform-output2
$$$

* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  atlantis apply -d path2 -w workspace
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url2)
* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path2 -w workspace
  $$$

---
### Plan Summary

2 projects, 2 with changes, 0 with no changes, 0 failed
`,
		},
	}
	r := events.NewMarkdownRenderer(
		false,      // gitlabSupportsCommonMark
		true,       // disableApplyAll
		false,      // disableApply
		false,      // disableMarkdownFolding
		false,      // disableRepoLocking
		false,      // enableDiffMarkdownFormat
		"",         // markdownTemplateOverridesDir
		"atlantis", // executableName
		false,      // hideUnchangedPlanComments
		false,      // quietPolicyChecks
	)
	logger := logging.NewNoopLogger(t).WithHistory()
	logText := "log"
	logger.Info("%s", logText)
	ctx := &command.Context{
		Log: logger,
		Pull: models.PullRequest{
			BaseRepo: models.Repo{
				VCSHost: models.VCSHost{
					Type: models.Github,
				},
			},
		},
	}
	for _, c := range cases {
		t.Run(c.Description, func(t *testing.T) {
			res := command.Result{
				ProjectResults: c.ProjectResults,
			}
			for _, verbose := range []bool{true, false} {
				t.Run(c.Description, func(t *testing.T) {
					cmd := &events.CommentCommand{
						Name:    c.Command,
						Verbose: verbose,
					}
					s := r.Render(ctx, res, cmd)
					if !verbose {
						Equals(t, normalize(c.Expected), normalize(s))
					} else {
						log := fmt.Sprintf("[INFO] %s", logText)
						Equals(t, normalize(c.Expected)+
							fmt.Sprintf("\n<details><summary>Log</summary>\n<p>\n\n```\n%s\n```\n</p></details>", log), normalize(s))
					}
				})
			}
		})
	}
}

// Test that if disable apply is set then the apply footer is not added
func TestRenderProjectResultsDisableApply(t *testing.T) {
	cases := []struct {
		Description    string
		Command        command.Name
		ProjectResults []command.ProjectResult
		VCSHost        models.VCSHostType
		Expected       string
	}{
		{
			"single successful plan with disable apply set",
			command.Plan,
			[]command.ProjectResult{
				{
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "terraform-output",
							LockURL:         "lock-url",
							RePlanCmd:       "atlantis plan -d path -w workspace",
							ApplyCmd:        "atlantis apply -d path -w workspace",
						},
					},
					Workspace:  "workspace",
					RepoRelDir: "path",
				},
			},
			models.Github,
			`
Ran Plan for dir: $path$ workspace: $workspace$

$$$diff
terraform-output
$$$

* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path -w workspace
  $$$
`,
		},
		{
			"single successful plan with project name with disable apply set",
			command.Plan,
			[]command.ProjectResult{
				{
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "terraform-output",
							LockURL:         "lock-url",
							RePlanCmd:       "atlantis plan -d path -w workspace",
							ApplyCmd:        "atlantis apply -d path -w workspace",
						},
					},
					Workspace:   "workspace",
					RepoRelDir:  "path",
					ProjectName: "projectname",
				},
			},
			models.Github,
			`
Ran Plan for project: $projectname$ dir: $path$ workspace: $workspace$

$$$diff
terraform-output
$$$

* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path -w workspace
  $$$
`,
		},
		{
			"multiple successful plans, disable apply set",
			command.Plan,
			[]command.ProjectResult{
				{
					Workspace:  "workspace",
					RepoRelDir: "path",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "terraform-output",
							LockURL:         "lock-url",
							ApplyCmd:        "atlantis apply -d path -w workspace",
							RePlanCmd:       "atlantis plan -d path -w workspace",
						},
					},
				},
				{
					Workspace:   "workspace",
					RepoRelDir:  "path2",
					ProjectName: "projectname",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "terraform-output2",
							LockURL:         "lock-url2",
							ApplyCmd:        "atlantis apply -d path2 -w workspace",
							RePlanCmd:       "atlantis plan -d path2 -w workspace",
						},
					},
				},
			},
			models.Github,
			`
Ran Plan for 2 projects:

1. dir: $path$ workspace: $workspace$
1. project: $projectname$ dir: $path2$ workspace: $workspace$
---

### 1. dir: $path$ workspace: $workspace$
$$$diff
terraform-output
$$$

* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path -w workspace
  $$$

---
### 2. project: $projectname$ dir: $path2$ workspace: $workspace$
$$$diff
terraform-output2
$$$

* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url2)
* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path2 -w workspace
  $$$

---
### Plan Summary

2 projects, 2 with changes, 0 with no changes, 0 failed
`,
		},
	}

	r := events.NewMarkdownRenderer(
		false,      // gitlabSupportsCommonMark
		true,       // disableApplyAll
		true,       // disableApply
		false,      // disableMarkdownFolding
		false,      // disableRepoLocking
		false,      // enableDiffMarkdownFormat
		"",         // markdownTemplateOverridesDir
		"atlantis", // executableName
		false,      // hideUnchangedPlanComments
		false,      // quietPolicyChecks
	)
	logger := logging.NewNoopLogger(t).WithHistory()
	logText := "log"
	logger.Info("%s", logText)
	ctx := &command.Context{
		Log: logger,
		Pull: models.PullRequest{
			BaseRepo: models.Repo{
				VCSHost: models.VCSHost{
					Type: models.Github,
				},
			},
		},
	}
	for _, c := range cases {
		t.Run(c.Description, func(t *testing.T) {
			res := command.Result{
				ProjectResults: c.ProjectResults,
			}
			for _, verbose := range []bool{true, false} {
				t.Run(c.Description, func(t *testing.T) {
					cmd := &events.CommentCommand{
						Name:    c.Command,
						Verbose: verbose,
					}
					s := r.Render(ctx, res, cmd)
					if !verbose {
						Equals(t, normalize(c.Expected), normalize(s))
					} else {
						log := fmt.Sprintf("[INFO] %s", logText)
						Equals(t, normalize(c.Expected)+
							fmt.Sprintf("\n<details><summary>Log</summary>\n<p>\n\n```\n%s\n```\n</p></details>", log), normalize(s))
					}
				})
			}
		})
	}
}

func TestRenderCustomMarkdownTemplateWithSprig(t *testing.T) {
	dir := t.TempDir()
	const override = `{{ define "unwrappedErrWithLog" }}{{ list "first" "second" | join "," }}{{ end }}`
	Ok(t, os.WriteFile(filepath.Join(dir, "override.tmpl"), []byte(override), 0600))
	renderer := events.NewMarkdownRenderer(false, false, false, false, false, false, dir, "atlantis", false, false)
	ctx := &command.Context{Log: logging.NewNoopLogger(t).WithHistory()}
	result := renderer.Render(ctx, command.Result{Error: errors.New("test")}, &events.CommentCommand{Name: command.Plan})
	Equals(t, "first,second", result)
}

// Run policy check with a custom template to validate custom template rendering.
func TestRenderCustomPolicyCheckTemplate_DisableApplyAll(t *testing.T) {
	var exp string
	tmpDir := t.TempDir()
	filePath := fmt.Sprintf("%s/templates.tmpl", tmpDir)
	_, err := os.Create(filePath)
	Ok(t, err)
	err = os.WriteFile(filePath, []byte("{{ define \"PolicyCheckResultsUnwrapped\" -}}somecustometext{{- end}}\n"), 0600)
	Ok(t, err)
	r := events.NewMarkdownRenderer(
		false,      // gitlabSupportsCommonMark
		true,       // disableApplyAll
		true,       // disableApply
		false,      // disableMarkdownFolding
		false,      // disableRepoLocking
		false,      // enableDiffMarkdownFormat
		tmpDir,     // markdownTemplateOverridesDir
		"atlantis", // executableName
		false,      // hideUnchangedPlanComments
		false,      // quietPolicyChecks
	)
	logger := logging.NewNoopLogger(t).WithHistory()
	logText := "log"
	logger.Info("%s", logText)
	ctx := &command.Context{
		Log: logger,
		Pull: models.PullRequest{
			BaseRepo: models.Repo{
				VCSHost: models.VCSHost{
					Type: models.Github,
				},
			},
		},
	}

	res := command.Result{
		ProjectResults: []command.ProjectResult{
			{
				Workspace:  "workspace",
				RepoRelDir: "path",
				ProjectCommandOutput: command.ProjectCommandOutput{
					PolicyCheckResults: &models.PolicyCheckResults{
						PolicySetResults: []models.PolicySetResult{
							{
								PolicySetName: "policy1",
								PolicyOutput:  "4 tests, 4 passed, 0 warnings, 0 failures, 0 exceptions",
								Passed:        true,
							},
						}, LockURL: "lock-url",
						ApplyCmd:  "atlantis apply -d path -w workspace",
						RePlanCmd: "atlantis plan -d path -w workspace",
					},
				},
			},
		},
	}
	cmd := &events.CommentCommand{
		Name:    command.PolicyCheck,
		Verbose: false,
	}
	rendered := r.Render(ctx, res, cmd)
	exp = `
Ran Policy Check for dir: $path$ workspace: $workspace$

#### Policy Set: $policy1$
$$$diff
4 tests, 4 passed, 0 warnings, 0 failures, 0 exceptions
$$$


* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  atlantis apply -d path -w workspace
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To re-run policies **plan** this project again by commenting:
  $$$shell
  atlantis plan -d path -w workspace
  $$$
`

	Equals(t, normalize(exp), normalize(rendered))
}

// Test that if folding is disabled that it's not used.
func TestRenderProjectResults_DisableFolding(t *testing.T) {
	mr := events.NewMarkdownRenderer(
		false,      // gitlabSupportsCommonMark
		false,      // disableApplyAll
		false,      // disableApply
		true,       // disableMarkdownFolding
		false,      // disableRepoLocking
		false,      // enableDiffMarkdownFormat
		"",         // markdownTemplateOverridesDir
		"atlantis", // executableName
		false,      // hideUnchangedPlanComments
		false,      // quietPolicyChecks
	)
	logger := logging.NewNoopLogger(t).WithHistory()
	logText := "log"
	logger.Info("%s", logText)
	ctx := &command.Context{
		Log: logger,
		Pull: models.PullRequest{
			BaseRepo: models.Repo{
				VCSHost: models.VCSHost{
					Type: models.Github,
				},
			},
		},
	}
	res := command.Result{
		ProjectResults: []command.ProjectResult{
			{
				RepoRelDir: ".",
				Workspace:  "default",
				ProjectCommandOutput: command.ProjectCommandOutput{
					Error: errors.New(strings.Repeat("line\n", 13)),
				},
			},
		},
	}
	cmd := &events.CommentCommand{
		Name:    command.Plan,
		Verbose: false,
	}
	rendered := mr.Render(ctx, res, cmd)
	Equals(t, false, strings.Contains(rendered, "\n<details>"))
}

// Test that if the output is longer than 12 lines, it gets wrapped on the right
// VCS hosts during an error.
func TestRenderProjectResults_WrappedErr(t *testing.T) {
	cases := []struct {
		VCSHost                 models.VCSHostType
		GitlabCommonMarkSupport bool
		Output                  string
		ShouldWrap              bool
	}{
		{
			VCSHost:    models.Github,
			Output:     strings.Repeat("line\n", 1),
			ShouldWrap: false,
		},
		{
			VCSHost:    models.Github,
			Output:     strings.Repeat("line\n", 13),
			ShouldWrap: true,
		},
		{
			VCSHost:                 models.Gitlab,
			GitlabCommonMarkSupport: false,
			Output:                  strings.Repeat("line\n", 1),
			ShouldWrap:              false,
		},
		{
			VCSHost:                 models.Gitlab,
			GitlabCommonMarkSupport: false,
			Output:                  strings.Repeat("line\n", 13),
			ShouldWrap:              false,
		},
		{
			VCSHost:                 models.Gitlab,
			GitlabCommonMarkSupport: true,
			Output:                  strings.Repeat("line\n", 1),
			ShouldWrap:              false,
		},
		{
			VCSHost:                 models.Gitlab,
			GitlabCommonMarkSupport: true,
			Output:                  strings.Repeat("line\n", 13),
			ShouldWrap:              true,
		},
		{
			VCSHost:    models.BitbucketCloud,
			Output:     strings.Repeat("line\n", 1),
			ShouldWrap: false,
		},
		{
			VCSHost:    models.BitbucketCloud,
			Output:     strings.Repeat("line\n", 13),
			ShouldWrap: false,
		},
		{
			VCSHost:    models.BitbucketServer,
			Output:     strings.Repeat("line\n", 1),
			ShouldWrap: false,
		},
		{
			VCSHost:    models.BitbucketServer,
			Output:     strings.Repeat("line\n", 13),
			ShouldWrap: false,
		},
	}

	for _, c := range cases {
		t.Run(fmt.Sprintf("%s_%v", c.VCSHost.String(), c.ShouldWrap),
			func(t *testing.T) {
				mr := events.NewMarkdownRenderer(
					c.GitlabCommonMarkSupport, // gitlabSupportsCommonMark
					false,                     // disableApplyAll
					false,                     // disableApply
					false,                     // disableMarkdownFolding
					false,                     // disableRepoLocking
					false,                     // enableDiffMarkdownFormat
					"",                        // markdownTemplateOverridesDir
					"atlantis",                // executableName
					false,                     // hideUnchangedPlanComments
					false,                     // quietPolicyChecks
				)
				logger := logging.NewNoopLogger(t).WithHistory()
				logText := "log"
				logger.Info("%s", logText)
				ctx := &command.Context{
					Log: logger,
					Pull: models.PullRequest{
						BaseRepo: models.Repo{
							VCSHost: models.VCSHost{
								Type: c.VCSHost,
							},
						},
					},
				}
				res := command.Result{
					ProjectResults: []command.ProjectResult{
						{
							RepoRelDir: ".",
							Workspace:  "default",
							ProjectCommandOutput: command.ProjectCommandOutput{
								Error: errors.New(c.Output),
							},
						},
					},
				}
				cmd := &events.CommentCommand{
					Name:    command.Plan,
					Verbose: false,
				}
				rendered := mr.Render(ctx, res, cmd)
				var exp string
				if c.ShouldWrap {
					exp = `
Ran Plan for dir: $.$ workspace: $default$

**Plan Error**
<details><summary>Show Output</summary>

$$$
` + c.Output + `
$$$
</details>
`
				} else {
					exp = `Ran Plan for dir: $.$ workspace: $default$

**Plan Error**
$$$
` + c.Output + `
$$$
`
				}
				Equals(t, normalize(exp), normalize(rendered))
			})
	}
}

// Test that if the output is longer than 12 lines, it gets wrapped on the right
// VCS hosts for a single project.
func TestRenderProjectResults_WrapSingleProject(t *testing.T) {
	cases := []struct {
		VCSHost                 models.VCSHostType
		VcsRequestType          string
		GitlabCommonMarkSupport bool
		Output                  string
		ShouldWrap              bool
	}{
		{
			VCSHost:        models.Github,
			VcsRequestType: "Pull Request",
			Output:         strings.Repeat("line\n", 1),
			ShouldWrap:     false,
		},
		{
			VCSHost:        models.Github,
			VcsRequestType: "Pull Request",
			Output:         strings.Repeat("line\n", 13) + "No changes. Infrastructure is up-to-date.",
			ShouldWrap:     true,
		},
		{
			VCSHost:                 models.Gitlab,
			VcsRequestType:          "Merge Request",
			GitlabCommonMarkSupport: false,
			Output:                  strings.Repeat("line\n", 1),
			ShouldWrap:              false,
		},
		{
			VCSHost:                 models.Gitlab,
			VcsRequestType:          "Merge Request",
			GitlabCommonMarkSupport: false,
			Output:                  strings.Repeat("line\n", 13),
			ShouldWrap:              false,
		},
		{
			VCSHost:                 models.Gitlab,
			VcsRequestType:          "Merge Request",
			GitlabCommonMarkSupport: true,
			Output:                  strings.Repeat("line\n", 1),
			ShouldWrap:              false,
		},
		{
			VCSHost:                 models.Gitlab,
			VcsRequestType:          "Merge Request",
			GitlabCommonMarkSupport: true,
			Output:                  strings.Repeat("line\n", 13) + "No changes. Infrastructure is up-to-date.",
			ShouldWrap:              true,
		},
		{
			VCSHost:        models.BitbucketCloud,
			VcsRequestType: "Pull Request",
			Output:         strings.Repeat("line\n", 1),
			ShouldWrap:     false,
		},
		{
			VCSHost:        models.BitbucketCloud,
			VcsRequestType: "Pull Request",
			Output:         strings.Repeat("line\n", 13),
			ShouldWrap:     false,
		},
		{
			VCSHost:        models.BitbucketServer,
			VcsRequestType: "Pull Request",
			Output:         strings.Repeat("line\n", 1),
			ShouldWrap:     false,
		},
		{
			VCSHost:        models.BitbucketServer,
			VcsRequestType: "Pull Request",
			Output:         strings.Repeat("line\n", 13),
			ShouldWrap:     false,
		},
	}

	for _, c := range cases {
		for _, cmdName := range []command.Name{command.Plan, command.Apply} {
			t.Run(fmt.Sprintf("%s_%s_%v", c.VCSHost.String(), cmdName.String(), c.ShouldWrap),
				func(t *testing.T) {
					mr := events.NewMarkdownRenderer(
						c.GitlabCommonMarkSupport, // gitlabSupportsCommonMark
						false,                     // disableApplyAll
						false,                     // disableApply
						false,                     // disableMarkdownFolding
						false,                     // disableRepoLocking
						false,                     // enableDiffMarkdownFormat
						"",                        // markdownTemplateOverridesDir
						"atlantis",                // executableName
						false,                     // hideUnchangedPlanComments
						false,                     // quietPolicyChecks
					)
					logger := logging.NewNoopLogger(t).WithHistory()
					logText := "log"
					logger.Info("%s", logText)
					ctx := &command.Context{
						Log: logger,
						Pull: models.PullRequest{
							BaseRepo: models.Repo{
								VCSHost: models.VCSHost{
									Type: c.VCSHost,
								},
							},
						},
					}

					var pr command.ProjectResult
					switch cmdName {
					case command.Plan:
						pr = command.ProjectResult{
							RepoRelDir: ".",
							Workspace:  "default",
							ProjectCommandOutput: command.ProjectCommandOutput{
								PlanSuccess: &models.PlanSuccess{
									TerraformOutput: c.Output,
									LockURL:         "lock-url",
									RePlanCmd:       "replancmd",
									ApplyCmd:        "applycmd",
								},
							},
						}
					case command.Apply:
						pr = command.ProjectResult{
							RepoRelDir: ".",
							Workspace:  "default",
							ProjectCommandOutput: command.ProjectCommandOutput{
								ApplySuccess: c.Output,
							},
						}
					}
					res := command.Result{
						ProjectResults: []command.ProjectResult{pr},
					}
					cmd := &events.CommentCommand{
						Name:    cmdName,
						Verbose: false,
					}
					rendered := mr.Render(ctx, res, cmd)

					// Check result.
					var exp string
					switch cmdName {
					case command.Plan:
						if c.ShouldWrap {
							exp = `
Ran Plan for dir: $.$ workspace: $default$

<details><summary>Show Output</summary>

$$$diff
` + strings.TrimSpace(c.Output) + `
$$$
</details>

* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  applycmd
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To **plan** this project again, comment:
  $$$shell
  replancmd
  $$$
No changes. Infrastructure is up-to-date.

---
* :fast_forward: To **apply** all unapplied plans from this ` + c.VcsRequestType + `, comment:
  $$$shell
  atlantis apply
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this ` + c.VcsRequestType + `, comment:
  $$$shell
  atlantis unlock
  $$$
`
						} else {
							exp = `
Ran Plan for dir: $.$ workspace: $default$

$$$diff
` + strings.TrimSpace(c.Output) + `
$$$

* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  applycmd
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To **plan** this project again, comment:
  $$$shell
  replancmd
  $$$

---
* :fast_forward: To **apply** all unapplied plans from this ` + c.VcsRequestType + `, comment:
  $$$shell
  atlantis apply
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this ` + c.VcsRequestType + `, comment:
  $$$shell
  atlantis unlock
  $$$
`
						}
					case command.Apply:
						if c.ShouldWrap {
							exp = `
Ran Apply for dir: $.$ workspace: $default$

<details><summary>Show Output</summary>

$$$diff
` + strings.TrimSpace(c.Output) + `
$$$

</details>
`
						} else {
							exp = `
Ran Apply for dir: $.$ workspace: $default$

$$$diff
` + strings.TrimSpace(c.Output) + `
$$$
`
						}
					}

					Equals(t, normalize(exp), normalize(rendered))
				})
		}
	}
}

func TestRenderProjectResults_MultiProjectApplyWrapped(t *testing.T) {
	mr := events.NewMarkdownRenderer(
		false,      // gitlabSupportsCommonMark
		false,      // disableApplyAll
		false,      // disableApply
		false,      // disableMarkdownFolding
		false,      // disableRepoLocking
		false,      // enableDiffMarkdownFormat
		"",         // markdownTemplateOverridesDir
		"atlantis", // executableName
		false,      // hideUnchangedPlanComments
		false,      // quietPolicyChecks
	)
	logger := logging.NewNoopLogger(t).WithHistory()
	logText := "log"
	logger.Info("%s", logText)
	ctx := &command.Context{
		Log: logger,
		Pull: models.PullRequest{
			BaseRepo: models.Repo{
				VCSHost: models.VCSHost{
					Type: models.Github,
				},
			},
		},
	}
	tfOut := strings.Repeat("line\n", 13)
	res := command.Result{
		ProjectResults: []command.ProjectResult{
			{
				RepoRelDir: ".",
				Workspace:  "staging",
				ProjectCommandOutput: command.ProjectCommandOutput{
					ApplySuccess: tfOut,
				},
			},
			{
				RepoRelDir: ".",
				Workspace:  "production",
				ProjectCommandOutput: command.ProjectCommandOutput{
					ApplySuccess: tfOut,
				},
			},
		},
	}
	cmd := &events.CommentCommand{
		Name:    command.Apply,
		Verbose: false,
	}
	rendered := mr.Render(ctx, res, cmd)
	exp := `
Ran Apply for 2 projects:

1. dir: $.$ workspace: $staging$
1. dir: $.$ workspace: $production$
---

### 1. dir: $.$ workspace: $staging$
<details><summary>Show Output</summary>

$$$diff
` + strings.TrimSpace(tfOut) + `
$$$

</details>

---
### 2. dir: $.$ workspace: $production$
<details><summary>Show Output</summary>

$$$diff
` + strings.TrimSpace(tfOut) + `
$$$

</details>

---
### Apply Summary

2 projects, 2 successful, 0 failed, 0 errored
`
	Equals(t, normalize(exp), normalize(rendered))
}

func TestRenderProjectResults_MultiProjectPlanWrapped(t *testing.T) {
	mr := events.NewMarkdownRenderer(
		false,      // gitlabSupportsCommonMark
		false,      // disableApplyAll
		false,      // disableApply
		false,      // disableMarkdownFolding
		false,      // disableRepoLocking
		false,      // enableDiffMarkdownFormat
		"",         // markdownTemplateOverridesDir
		"atlantis", // executableName
		false,      // hideUnchangedPlanComments
		false,      // quietPolicyChecks
	)
	logger := logging.NewNoopLogger(t).WithHistory()
	logText := "log"
	logger.Info("%s", logText)
	ctx := &command.Context{
		Log: logger,
		Pull: models.PullRequest{
			BaseRepo: models.Repo{
				VCSHost: models.VCSHost{
					Type: models.Github,
				},
			},
		},
	}
	tfOut := strings.Repeat("line\n", 13) + "Plan: 1 to add, 0 to change, 0 to destroy."
	res := command.Result{
		ProjectResults: []command.ProjectResult{
			{
				RepoRelDir: ".",
				Workspace:  "staging",
				ProjectCommandOutput: command.ProjectCommandOutput{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: tfOut,
						LockURL:         "staging-lock-url",
						ApplyCmd:        "staging-apply-cmd",
						RePlanCmd:       "staging-replan-cmd",
					},
				},
			},
			{
				RepoRelDir: ".",
				Workspace:  "production",
				ProjectCommandOutput: command.ProjectCommandOutput{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: tfOut,
						LockURL:         "production-lock-url",
						ApplyCmd:        "production-apply-cmd",
						RePlanCmd:       "production-replan-cmd",
					},
				},
			},
		},
	}
	cmd := &events.CommentCommand{
		Name:    command.Plan,
		Verbose: false,
	}
	rendered := mr.Render(ctx, res, cmd)
	exp := `
Ran Plan for 2 projects:

1. dir: $.$ workspace: $staging$
1. dir: $.$ workspace: $production$
---

### 1. dir: $.$ workspace: $staging$
<details><summary>Show Output</summary>

$$$diff
` + tfOut + `
$$$
</details>

* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  staging-apply-cmd
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](staging-lock-url)
* :repeat: To **plan** this project again, comment:
  $$$shell
  staging-replan-cmd
  $$$
Plan: 1 to add, 0 to change, 0 to destroy.

---
### 2. dir: $.$ workspace: $production$
<details><summary>Show Output</summary>

$$$diff
` + tfOut + `
$$$
</details>

* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  production-apply-cmd
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](production-lock-url)
* :repeat: To **plan** this project again, comment:
  $$$shell
  production-replan-cmd
  $$$
Plan: 1 to add, 0 to change, 0 to destroy.

---
### Plan Summary

2 projects, 2 with changes, 0 with no changes, 0 failed

* :fast_forward: To **apply** all unapplied plans from this Pull Request, comment:
  $$$shell
  atlantis apply
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this Pull Request, comment:
  $$$shell
  atlantis unlock
  $$$
`
	Equals(t, normalize(exp), normalize(rendered))
}

// Test rendering when there was an error in one of the plans and we deleted
// all the plans as a result.
func TestRenderProjectResults_PlansDeleted(t *testing.T) {
	cases := map[string]struct {
		res command.Result
		exp string
	}{
		"one failure": {
			res: command.Result{
				ProjectResults: []command.ProjectResult{
					{
						RepoRelDir: ".",
						Workspace:  "staging",
						ProjectCommandOutput: command.ProjectCommandOutput{
							Failure: "failure",
						},
					},
				},
				PlansDeleted: true,
			},
			exp: `
Ran Plan for dir: $.$ workspace: $staging$

**Plan Failed**: failure
`,
		},
		"two failures": {
			res: command.Result{
				ProjectResults: []command.ProjectResult{
					{
						RepoRelDir: ".",
						Workspace:  "staging",
						ProjectCommandOutput: command.ProjectCommandOutput{
							Failure: "failure",
						},
					},
					{
						RepoRelDir: ".",
						Workspace:  "production",
						ProjectCommandOutput: command.ProjectCommandOutput{
							Failure: "failure",
						},
					},
				},
				PlansDeleted: true,
			},
			exp: `
Ran Plan for 2 projects:

1. dir: $.$ workspace: $staging$
1. dir: $.$ workspace: $production$
---

### 1. dir: $.$ workspace: $staging$
**Plan Failed**: failure

---
### 2. dir: $.$ workspace: $production$
**Plan Failed**: failure

---
### Plan Summary

2 projects, 0 with changes, 0 with no changes, 2 failed
`,
		},
		"one failure, one success": {
			res: command.Result{
				ProjectResults: []command.ProjectResult{
					{
						RepoRelDir: ".",
						Workspace:  "staging",
						ProjectCommandOutput: command.ProjectCommandOutput{
							Failure: "failure",
						},
					},
					{
						RepoRelDir: ".",
						Workspace:  "production",
						ProjectCommandOutput: command.ProjectCommandOutput{
							PlanSuccess: &models.PlanSuccess{
								TerraformOutput: "tf out",
								LockURL:         "lock-url",
								RePlanCmd:       "re-plan cmd",
								ApplyCmd:        "apply cmd",
							},
						},
					},
				},
				PlansDeleted: true,
			},
			exp: `
Ran Plan for 2 projects:

1. dir: $.$ workspace: $staging$
1. dir: $.$ workspace: $production$
---

### 1. dir: $.$ workspace: $staging$
**Plan Failed**: failure

---
### 2. dir: $.$ workspace: $production$
$$$diff
tf out
$$$

This plan was not saved because one or more projects failed and automerge requires all plans pass.

---
### Plan Summary

2 projects, 1 with changes, 0 with no changes, 1 failed
`,
		},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			mr := events.NewMarkdownRenderer(
				false,      // gitlabSupportsCommonMark
				false,      // disableApplyAll
				false,      // disableApply
				false,      // disableMarkdownFolding
				false,      // disableRepoLocking
				false,      // enableDiffMarkdownFormat
				"",         // markdownTemplateOverridesDir
				"atlantis", // executableName
				false,      // hideUnchangedPlanComments
				false,      // quietPolicyChecks
			)
			logger := logging.NewNoopLogger(t).WithHistory()
			logText := "log"
			logger.Info("%s", logText)
			ctx := &command.Context{
				Log: logger,
				Pull: models.PullRequest{
					BaseRepo: models.Repo{
						VCSHost: models.VCSHost{
							Type: models.Github,
						},
					},
				},
			}
			cmd := &events.CommentCommand{
				Name:    command.Plan,
				Verbose: false,
			}
			rendered := mr.Render(ctx, c.res, cmd)
			Equals(t, normalize(c.exp), normalize(rendered))
		})
	}
}

// test that id repo locking is disabled the link to unlock the project is not rendered
func TestRenderProjectResultsWithRepoLockingDisabled(t *testing.T) {
	cases := []struct {
		Description    string
		Command        command.Name
		ProjectResults []command.ProjectResult
		VCSHost        models.VCSHostType
		Expected       string
	}{
		{
			"no projects",
			command.Plan,
			[]command.ProjectResult{},
			models.Github,
			"Ran Plan for 0 projects:\n\n",
		},
		{
			"single successful plan",
			command.Plan,
			[]command.ProjectResult{
				{
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "terraform-output",
							LockURL:         "lock-url",
							RePlanCmd:       "atlantis plan -d path -w workspace",
							ApplyCmd:        "atlantis apply -d path -w workspace",
						},
					},
					Workspace:  "workspace",
					RepoRelDir: "path",
				},
			},
			models.Github,
			`
Ran Plan for dir: $path$ workspace: $workspace$

$$$diff
terraform-output
$$$

* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  atlantis apply -d path -w workspace
  $$$
* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path -w workspace
  $$$

---
* :fast_forward: To **apply** all unapplied plans from this Pull Request, comment:
  $$$shell
  atlantis apply
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this Pull Request, comment:
  $$$shell
  atlantis unlock
  $$$
`,
		},
		{
			"single successful plan with main ahead",
			command.Plan,
			[]command.ProjectResult{
				{
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "terraform-output",
							LockURL:         "lock-url",
							RePlanCmd:       "atlantis plan -d path -w workspace",
							ApplyCmd:        "atlantis apply -d path -w workspace",
							MergedAgain:     true,
						},
					},
					Workspace:  "workspace",
					RepoRelDir: "path",
				},
			},
			models.Github,
			`
Ran Plan for dir: $path$ workspace: $workspace$

$$$diff
terraform-output
$$$

* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  atlantis apply -d path -w workspace
  $$$
* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path -w workspace
  $$$
:twisted_rightwards_arrows: Upstream was modified, a new merge was performed.

---
* :fast_forward: To **apply** all unapplied plans from this Pull Request, comment:
  $$$shell
  atlantis apply
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this Pull Request, comment:
  $$$shell
  atlantis unlock
  $$$
`,
		},
		{
			"single successful plan with project name",
			command.Plan,
			[]command.ProjectResult{
				{
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "terraform-output",
							LockURL:         "lock-url",
							RePlanCmd:       "atlantis plan -d path -w workspace",
							ApplyCmd:        "atlantis apply -d path -w workspace",
						},
					},
					Workspace:   "workspace",
					RepoRelDir:  "path",
					ProjectName: "projectname",
				},
			},
			models.Github,
			`
Ran Plan for project: $projectname$ dir: $path$ workspace: $workspace$

$$$diff
terraform-output
$$$

* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  atlantis apply -d path -w workspace
  $$$
* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path -w workspace
  $$$

---
* :fast_forward: To **apply** all unapplied plans from this Pull Request, comment:
  $$$shell
  atlantis apply
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this Pull Request, comment:
  $$$shell
  atlantis unlock
  $$$
`,
		},
		{
			"single successful apply",
			command.Apply,
			[]command.ProjectResult{
				{
					ProjectCommandOutput: command.ProjectCommandOutput{
						ApplySuccess: "success",
					},
					Workspace:  "workspace",
					RepoRelDir: "path",
				},
			},
			models.Github,
			`
Ran Apply for dir: $path$ workspace: $workspace$

$$$diff
success
$$$
`,
		},
		{
			"single successful apply with project name",
			command.Apply,
			[]command.ProjectResult{
				{
					ProjectCommandOutput: command.ProjectCommandOutput{
						ApplySuccess: "success",
					},
					Workspace:   "workspace",
					RepoRelDir:  "path",
					ProjectName: "projectname",
				},
			},
			models.Github,
			`
Ran Apply for project: $projectname$ dir: $path$ workspace: $workspace$

$$$diff
success
$$$
`,
		},
		{
			"multiple successful plans",
			command.Plan,
			[]command.ProjectResult{
				{
					Workspace:  "workspace",
					RepoRelDir: "path",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "terraform-output",
							LockURL:         "lock-url",
							ApplyCmd:        "atlantis apply -d path -w workspace",
							RePlanCmd:       "atlantis plan -d path -w workspace",
						},
					},
				},
				{
					Workspace:   "workspace",
					RepoRelDir:  "path2",
					ProjectName: "projectname",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "terraform-output2",
							LockURL:         "lock-url2",
							ApplyCmd:        "atlantis apply -d path2 -w workspace",
							RePlanCmd:       "atlantis plan -d path2 -w workspace",
						},
					},
				},
			},
			models.Github,
			`
Ran Plan for 2 projects:

1. dir: $path$ workspace: $workspace$
1. project: $projectname$ dir: $path2$ workspace: $workspace$
---

### 1. dir: $path$ workspace: $workspace$
$$$diff
terraform-output
$$$

* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  atlantis apply -d path -w workspace
  $$$
* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path -w workspace
  $$$

---
### 2. project: $projectname$ dir: $path2$ workspace: $workspace$
$$$diff
terraform-output2
$$$

* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  atlantis apply -d path2 -w workspace
  $$$
* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path2 -w workspace
  $$$

---
### Plan Summary

2 projects, 2 with changes, 0 with no changes, 0 failed

* :fast_forward: To **apply** all unapplied plans from this Pull Request, comment:
  $$$shell
  atlantis apply
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this Pull Request, comment:
  $$$shell
  atlantis unlock
  $$$
`,
		},
		{
			"multiple successful applies",
			command.Apply,
			[]command.ProjectResult{
				{
					RepoRelDir:  "path",
					Workspace:   "workspace",
					ProjectName: "projectname",
					ProjectCommandOutput: command.ProjectCommandOutput{
						ApplySuccess: "success",
					},
				},
				{
					RepoRelDir: "path2",
					Workspace:  "workspace",
					ProjectCommandOutput: command.ProjectCommandOutput{
						ApplySuccess: "success2",
					},
				},
			},
			models.Github,
			`
Ran Apply for 2 projects:

1. project: $projectname$ dir: $path$ workspace: $workspace$
1. dir: $path2$ workspace: $workspace$
---

### 1. project: $projectname$ dir: $path$ workspace: $workspace$
$$$diff
success
$$$

---
### 2. dir: $path2$ workspace: $workspace$
$$$diff
success2
$$$

---
### Apply Summary

2 projects, 2 successful, 0 failed, 0 errored
`,
		},
		{
			"single errored plan",
			command.Plan,
			[]command.ProjectResult{
				{
					ProjectCommandOutput: command.ProjectCommandOutput{
						Error: errors.New("error"),
					},
					RepoRelDir: "path",
					Workspace:  "workspace",
				},
			},
			models.Github,
			`
Ran Plan for dir: $path$ workspace: $workspace$

**Plan Error**
$$$
error
$$$
`,
		},
		{
			"single failed plan",
			command.Plan,
			[]command.ProjectResult{
				{
					RepoRelDir: "path",
					Workspace:  "workspace",
					ProjectCommandOutput: command.ProjectCommandOutput{
						Failure: "failure",
					},
				},
			},
			models.Github,
			`
Ran Plan for dir: $path$ workspace: $workspace$

**Plan Failed**: failure
`,
		},
		{
			"successful, failed, and errored plan",
			command.Plan,
			[]command.ProjectResult{
				{
					Workspace:  "workspace",
					RepoRelDir: "path",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "terraform-output",
							LockURL:         "lock-url",
							ApplyCmd:        "atlantis apply -d path -w workspace",
							RePlanCmd:       "atlantis plan -d path -w workspace",
						},
					},
				},
				{
					Workspace:  "workspace",
					RepoRelDir: "path2",
					ProjectCommandOutput: command.ProjectCommandOutput{
						Failure: "failure",
					},
				},
				{
					Workspace:   "workspace",
					RepoRelDir:  "path3",
					ProjectName: "projectname",
					ProjectCommandOutput: command.ProjectCommandOutput{
						Error: errors.New("error"),
					},
				},
			},
			models.Github,
			`
Ran Plan for 3 projects:

1. dir: $path$ workspace: $workspace$
1. dir: $path2$ workspace: $workspace$
1. project: $projectname$ dir: $path3$ workspace: $workspace$
---

### 1. dir: $path$ workspace: $workspace$
$$$diff
terraform-output
$$$

* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  atlantis apply -d path -w workspace
  $$$
* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path -w workspace
  $$$

---
### 2. dir: $path2$ workspace: $workspace$
**Plan Failed**: failure

---
### 3. project: $projectname$ dir: $path3$ workspace: $workspace$
**Plan Error**
$$$
error
$$$

---
### Plan Summary

3 projects, 1 with changes, 0 with no changes, 2 failed

* :fast_forward: To **apply** all unapplied plans from this Pull Request, comment:
  $$$shell
  atlantis apply
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this Pull Request, comment:
  $$$shell
  atlantis unlock
  $$$
`,
		},
		{
			"successful, failed, and errored apply",
			command.Apply,
			[]command.ProjectResult{
				{
					Workspace:  "workspace",
					RepoRelDir: "path",
					ProjectCommandOutput: command.ProjectCommandOutput{
						ApplySuccess: "success",
					},
				},
				{
					Workspace:  "workspace",
					RepoRelDir: "path2",
					ProjectCommandOutput: command.ProjectCommandOutput{
						Failure: "failure",
					},
				},
				{
					Workspace:  "workspace",
					RepoRelDir: "path3",
					ProjectCommandOutput: command.ProjectCommandOutput{
						Error: errors.New("error"),
					},
				},
			},
			models.Github,
			`
Ran Apply for 3 projects:

1. dir: $path$ workspace: $workspace$
1. dir: $path2$ workspace: $workspace$
1. dir: $path3$ workspace: $workspace$
---

### 1. dir: $path$ workspace: $workspace$
$$$diff
success
$$$

---
### 2. dir: $path2$ workspace: $workspace$
**Apply Failed**: failure

---
### 3. dir: $path3$ workspace: $workspace$
**Apply Error**
$$$
error
$$$

---
### Apply Summary

3 projects, 1 successful, 1 failed, 1 errored
`,
		},
		{
			"successful, failed, and errored apply",
			command.Apply,
			[]command.ProjectResult{
				{
					Workspace:  "workspace",
					RepoRelDir: "path",
					ProjectCommandOutput: command.ProjectCommandOutput{
						ApplySuccess: "success",
					},
				},
				{
					Workspace:  "workspace",
					RepoRelDir: "path2",
					ProjectCommandOutput: command.ProjectCommandOutput{
						Failure: "failure",
					},
				},
				{
					Workspace:  "workspace",
					RepoRelDir: "path3",
					ProjectCommandOutput: command.ProjectCommandOutput{
						Error: errors.New("error"),
					},
				},
			},
			models.Github,
			`
Ran Apply for 3 projects:

1. dir: $path$ workspace: $workspace$
1. dir: $path2$ workspace: $workspace$
1. dir: $path3$ workspace: $workspace$
---

### 1. dir: $path$ workspace: $workspace$
$$$diff
success
$$$

---
### 2. dir: $path2$ workspace: $workspace$
**Apply Failed**: failure

---
### 3. dir: $path3$ workspace: $workspace$
**Apply Error**
$$$
error
$$$

---
### Apply Summary

3 projects, 1 successful, 1 failed, 1 errored
`,
		},
	}

	r := events.NewMarkdownRenderer(
		false,      // gitlabSupportsCommonMark
		false,      // disableApplyAll
		false,      // disableApply
		false,      // disableMarkdownFolding
		true,       // disableRepoLocking
		false,      // enableDiffMarkdownFormat
		"",         // markdownTemplateOverridesDir
		"atlantis", // executableName
		false,      // hideUnchangedPlanComments
		false,      // quietPolicyChecks
	)
	logger := logging.NewNoopLogger(t).WithHistory()
	logText := "log"
	logger.Info("%s", logText)
	ctx := &command.Context{
		Log: logger,
		Pull: models.PullRequest{
			BaseRepo: models.Repo{
				VCSHost: models.VCSHost{
					Type: models.Github,
				},
			},
		},
	}
	for _, c := range cases {
		t.Run(c.Description, func(t *testing.T) {
			res := command.Result{
				ProjectResults: c.ProjectResults,
			}
			for _, verbose := range []bool{true, false} {
				t.Run(c.Description, func(t *testing.T) {
					cmd := &events.CommentCommand{
						Name:    c.Command,
						Verbose: verbose,
					}
					s := r.Render(ctx, res, cmd)
					if !verbose {
						Equals(t, normalize(c.Expected), normalize(s))
					} else {
						log := fmt.Sprintf("[INFO] %s", logText)
						Equals(t, normalize(c.Expected+
							fmt.Sprintf("<details><summary>Log</summary>\n<p>\n\n```\n%s\n```\n</p></details>", log)), normalize(s))
					}
				})
			}
		})
	}
}

func TestRenderProjectResultsWithGitLab(t *testing.T) {
	cases := []struct {
		Description    string
		Command        command.Name
		ProjectResults []command.ProjectResult
		VCSHost        models.VCSHostType
		Expected       string
	}{
		{
			"multiple successful plans",
			command.Plan,
			[]command.ProjectResult{
				{
					Workspace:  "workspace",
					RepoRelDir: "path",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "terraform-output",
							LockURL:         "lock-url",
							ApplyCmd:        "atlantis apply -d path -w workspace",
							RePlanCmd:       "atlantis plan -d path -w workspace",
						},
					},
				},
				{
					Workspace:   "workspace",
					RepoRelDir:  "path2",
					ProjectName: "projectname",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "terraform-output2",
							LockURL:         "lock-url2",
							ApplyCmd:        "atlantis apply -d path2 -w workspace",
							RePlanCmd:       "atlantis plan -d path2 -w workspace",
						},
					},
				},
			},
			models.Gitlab,
			`
Ran Plan for 2 projects:

1. dir: $path$ workspace: $workspace$
1. project: $projectname$ dir: $path2$ workspace: $workspace$
---

### 1. dir: $path$ workspace: $workspace$
$$$diff
terraform-output
$$$

* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  atlantis apply -d path -w workspace
  $$$
* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path -w workspace
  $$$

---
### 2. project: $projectname$ dir: $path2$ workspace: $workspace$
$$$diff
terraform-output2
$$$

* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  atlantis apply -d path2 -w workspace
  $$$
* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path2 -w workspace
  $$$

---
### Plan Summary

2 projects, 2 with changes, 0 with no changes, 0 failed

* :fast_forward: To **apply** all unapplied plans from this Merge Request, comment:
  $$$shell
  atlantis apply
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this Merge Request, comment:
  $$$shell
  atlantis unlock
  $$$
`,
		},
	}

	r := events.NewMarkdownRenderer(
		false,      // gitlabSupportsCommonMark
		false,      // disableApplyAll
		false,      // disableApply
		false,      // disableMarkdownFolding
		true,       // disableRepoLocking
		false,      // enableDiffMarkdownFormat
		"",         // markdownTemplateOverridesDir
		"atlantis", // executableName
		false,      // hideUnchangedPlanComments
		false,      // quietPolicyChecks
	)
	logger := logging.NewNoopLogger(t).WithHistory()
	logText := "log"
	logger.Info("%s", logText)
	for _, c := range cases {
		t.Run(c.Description, func(t *testing.T) {
			ctx := &command.Context{
				Log: logger,
				Pull: models.PullRequest{
					BaseRepo: models.Repo{
						VCSHost: models.VCSHost{
							Type: c.VCSHost,
						},
					},
				},
			}
			res := command.Result{
				ProjectResults: c.ProjectResults,
			}
			for _, verbose := range []bool{true, false} {
				t.Run(c.Description, func(t *testing.T) {
					cmd := &events.CommentCommand{
						Name:    c.Command,
						Verbose: verbose,
					}
					s := r.Render(ctx, res, cmd)
					if !verbose {
						Equals(t, normalize(c.Expected), normalize(s))
					} else {
						log := fmt.Sprintf("[INFO] %s", logText)
						Equals(t, normalize(c.Expected)+
							fmt.Sprintf("\n<details><summary>Log</summary>\n<p>\n\n```\n%s\n```\n</p></details>", log), normalize(s))
					}
				})
			}
		})
	}
}

const tfOutput = `
An execution plan has been generated and is shown below.
Resource actions are indicated with the following symbols:
~ update in-place
-/+ destroy and then create replacement

Terraform will perform the following actions:

  # module.redacted.aws_instance.redacted must be replaced
-/+ resource "aws_instance" "redacted" {
      ~ ami                          = "ami-redacted" -> "ami-redacted" # forces replacement
      ~ arn                          = "arn:aws:ec2:us-east-1:redacted:instance/i-redacted" -> (known after apply)
      ~ associate_public_ip_address  = false -> (known after apply)
        availability_zone            = "us-east-1b"
      ~ cpu_core_count               = 4 -> (known after apply)
      ~ cpu_threads_per_core         = 2 -> (known after apply)
      - disable_api_termination      = false -> null
      - ebs_optimized                = false -> null
        get_password_data            = false
      - hibernation                  = false -> null
      + host_id                      = (known after apply)
        iam_instance_profile         = "remote_redacted_profile"
      ~ id                           = "i-redacted" -> (known after apply)
      ~ instance_state               = "running" -> (known after apply)
        instance_type                = "c5.2xlarge"
      ~ ipv6_address_count           = 0 -> (known after apply)
      ~ ipv6_addresses               = [] -> (known after apply)
        key_name                     = "RedactedRedactedRedacted"
      - monitoring                   = false -> null
      + outpost_arn                  = (known after apply)
      + password_data                = (known after apply)
      + placement_group              = (known after apply)
      ~ primary_network_interface_id = "eni-redacted" -> (known after apply)
      ~ private_dns                  = "ip-redacted.ec2.internal" -> (known after apply)
      ~ private_ip                   = "redacted" -> (known after apply)
      + public_dns                   = (known after apply)
      + public_ip                    = (known after apply)
      ~ secondary_private_ips        = [] -> (known after apply)
      ~ security_groups              = [] -> (known after apply)
        source_dest_check            = true
        subnet_id                    = "subnet-redacted"
        tags                         = {
            "Name" = "redacted-redacted"
        }
      ~ tenancy                      = "default" -> (known after apply)
        user_data                    = "redacted"
      ~ volume_tags                  = {} -> (known after apply)
        vpc_security_group_ids       = [
            "sg-redactedsecuritygroup",
        ]

      + ebs_block_device {
          + delete_on_termination = (known after apply)
          + device_name           = (known after apply)
          + encrypted             = (known after apply)
          + iops                  = (known after apply)
          + kms_key_id            = (known after apply)
          + snapshot_id           = (known after apply)
          + volume_id             = (known after apply)
          + volume_size           = (known after apply)
          + volume_type           = (known after apply)
        }

      + ephemeral_block_device {
          + device_name  = (known after apply)
          + no_device    = (known after apply)
          + virtual_name = (known after apply)
        }

      ~ metadata_options {
          ~ http_endpoint               = "enabled" -> (known after apply)
          ~ http_put_response_hop_limit = 1 -> (known after apply)
          ~ http_tokens                 = "optional" -> (known after apply)
        }

      + network_interface {
          + delete_on_termination = (known after apply)
          + device_index          = (known after apply)
          + network_interface_id  = (known after apply)
        }

      ~ root_block_device {
          ~ delete_on_termination = true -> (known after apply)
          ~ device_name           = "/dev/sda1" -> (known after apply)
          ~ encrypted             = false -> (known after apply)
          ~ iops                  = 600 -> (known after apply)
          + kms_key_id            = (known after apply)
          ~ volume_id             = "vol-redacted" -> (known after apply)
          ~ volume_size           = 200 -> (known after apply)
          ~ volume_type           = "gp2" -> (known after apply)
        }
    }

  # module.redacted.aws_route53_record.redacted_record will be updated in-place
~ resource "aws_route53_record" "redacted_record" {
        fqdn    = "redacted.redacted.redacted.io"
        id      = "redacted_redacted.redacted.redacted.io_A"
        name    = "redacted.redacted.redacted.io"
      ~ records = [
            "foo",
          - "redacted",
        ] -> (known after apply)
        ttl     = 300
        type    = "A"
        zone_id = "redacted"
    }

  # module.redacted.aws_route53_record.redacted_record_2 will be created
+ resource "aws_route53_record" "redacted_record" {
      + fqdn    = "redacted.redacted.redacted.io"
      + id      = "redacted_redacted.redacted.redacted.io_A"
      + name    = "redacted.redacted.redacted.io"
      + records = [
            "foo",
        ]
      + ttl     = 300
      + type    = "A"
      + zone_id = "redacted"
    }

# helm_release.external_dns[0] will be updated in-place
~ resource "helm_release" "external_dns" {
      id                         = "external-dns"
      name                       = "external-dns"
    ~ values                     = [
        - <<-EOT
            image:
              tag: "0.12.0"
              pullSecrets:
              - XXXXX

            domainFilters: ["xxxxx","xxxxx"]
            base64:
              +dGhpcyBpcyBzb21lIHN0cmluZyBvciBzb21ldGhpbmcKCg==
          EOT,
        + <<-EOT
            image:
              tag: "0.12.0"
              pullSecrets:
              - XXXXX

            domainFilters: ["xxxxx","xxxxx"]
            base64:
              +dGhpcyBpcyBzb21lIHN0cmluZyBvciBzb21ldGhpbmcKCg==
          EOT,
      ]
    }

# aws_api_gateway_rest_api.rest_api will be updated in-place
~ resource "aws_api_gateway_rest_api" "rest_api" {
    ~ body                         = <<-EOT
          openapi: 3.0.0
          security:
            - SomeAuth: []
          paths:
            /someEndpoint:
              get:
        -       operationId: someOperation
        +       operationId: someOperation2
                responses:
                  204:
                    description: Empty response.
          components:
            schemas:
              SomeEnum:
                type: string
                enum:
                  - value1
                  - value2
            securitySchemes:
              SomeAuth:
                type: apiKey
                in: header
                name: Authorization
      EOT
      id                           = "4i5suz5c4l"
      name                         = "test"
      tags                         = {}
      # (9 unchanged attributes hidden)
      # (1 unchanged block hidden)
  }

Plan: 1 to add, 2 to change, 1 to destroy.
`

var cases = []struct {
	Description    string
	Command        command.Name
	ProjectResults []command.ProjectResult
	VCSHost        models.VCSHostType
	Expected       string
}{
	{
		"single successful plan with diff markdown formatted",
		command.Plan,
		[]command.ProjectResult{
			{
				ProjectCommandOutput: command.ProjectCommandOutput{
					PlanSuccess: &models.PlanSuccess{
						TerraformOutput: tfOutput,
						LockURL:         "lock-url",
						RePlanCmd:       "atlantis plan -d path -w workspace",
						ApplyCmd:        "atlantis apply -d path -w workspace",
					},
				},
				Workspace:  "workspace",
				RepoRelDir: "path",
			},
		},
		models.Github,
		`
Ran Plan for dir: $path$ workspace: $workspace$

<details><summary>Show Output</summary>

$$$diff
An execution plan has been generated and is shown below.
Resource actions are indicated with the following symbols:
! update in-place
-/+ destroy and then create replacement

Terraform will perform the following actions:

  # module.redacted.aws_instance.redacted must be replaced
-/+ resource "aws_instance" "redacted" {
!       ami                          = "ami-redacted" -> "ami-redacted" # forces replacement
!       arn                          = "arn:aws:ec2:us-east-1:redacted:instance/i-redacted" -> (known after apply)
!       associate_public_ip_address  = false -> (known after apply)
        availability_zone            = "us-east-1b"
!       cpu_core_count               = 4 -> (known after apply)
!       cpu_threads_per_core         = 2 -> (known after apply)
-       disable_api_termination      = false -> null
-       ebs_optimized                = false -> null
        get_password_data            = false
-       hibernation                  = false -> null
+       host_id                      = (known after apply)
        iam_instance_profile         = "remote_redacted_profile"
!       id                           = "i-redacted" -> (known after apply)
!       instance_state               = "running" -> (known after apply)
        instance_type                = "c5.2xlarge"
!       ipv6_address_count           = 0 -> (known after apply)
!       ipv6_addresses               = [] -> (known after apply)
        key_name                     = "RedactedRedactedRedacted"
-       monitoring                   = false -> null
+       outpost_arn                  = (known after apply)
+       password_data                = (known after apply)
+       placement_group              = (known after apply)
!       primary_network_interface_id = "eni-redacted" -> (known after apply)
!       private_dns                  = "ip-redacted.ec2.internal" -> (known after apply)
!       private_ip                   = "redacted" -> (known after apply)
+       public_dns                   = (known after apply)
+       public_ip                    = (known after apply)
!       secondary_private_ips        = [] -> (known after apply)
!       security_groups              = [] -> (known after apply)
        source_dest_check            = true
        subnet_id                    = "subnet-redacted"
        tags                         = {
            "Name" = "redacted-redacted"
        }
!       tenancy                      = "default" -> (known after apply)
        user_data                    = "redacted"
!       volume_tags                  = {} -> (known after apply)
        vpc_security_group_ids       = [
            "sg-redactedsecuritygroup",
        ]

+       ebs_block_device {
+           delete_on_termination = (known after apply)
+           device_name           = (known after apply)
+           encrypted             = (known after apply)
+           iops                  = (known after apply)
+           kms_key_id            = (known after apply)
+           snapshot_id           = (known after apply)
+           volume_id             = (known after apply)
+           volume_size           = (known after apply)
+           volume_type           = (known after apply)
        }

+       ephemeral_block_device {
+           device_name  = (known after apply)
+           no_device    = (known after apply)
+           virtual_name = (known after apply)
        }

!       metadata_options {
!           http_endpoint               = "enabled" -> (known after apply)
!           http_put_response_hop_limit = 1 -> (known after apply)
!           http_tokens                 = "optional" -> (known after apply)
        }

+       network_interface {
+           delete_on_termination = (known after apply)
+           device_index          = (known after apply)
+           network_interface_id  = (known after apply)
        }

!       root_block_device {
!           delete_on_termination = true -> (known after apply)
!           device_name           = "/dev/sda1" -> (known after apply)
!           encrypted             = false -> (known after apply)
!           iops                  = 600 -> (known after apply)
+           kms_key_id            = (known after apply)
!           volume_id             = "vol-redacted" -> (known after apply)
!           volume_size           = 200 -> (known after apply)
!           volume_type           = "gp2" -> (known after apply)
        }
    }

  # module.redacted.aws_route53_record.redacted_record will be updated in-place
! resource "aws_route53_record" "redacted_record" {
        fqdn    = "redacted.redacted.redacted.io"
        id      = "redacted_redacted.redacted.redacted.io_A"
        name    = "redacted.redacted.redacted.io"
!       records = [
            "foo",
-           "redacted",
        ] -> (known after apply)
        ttl     = 300
        type    = "A"
        zone_id = "redacted"
    }

  # module.redacted.aws_route53_record.redacted_record_2 will be created
+ resource "aws_route53_record" "redacted_record" {
+       fqdn    = "redacted.redacted.redacted.io"
+       id      = "redacted_redacted.redacted.redacted.io_A"
+       name    = "redacted.redacted.redacted.io"
+       records = [
            "foo",
        ]
+       ttl     = 300
+       type    = "A"
+       zone_id = "redacted"
    }

# helm_release.external_dns[0] will be updated in-place
! resource "helm_release" "external_dns" {
      id                         = "external-dns"
      name                       = "external-dns"
!     values                     = [
-         <<-EOT
            image:
              tag: "0.12.0"
              pullSecrets:
              - XXXXX

            domainFilters: ["xxxxx","xxxxx"]
            base64:
              +dGhpcyBpcyBzb21lIHN0cmluZyBvciBzb21ldGhpbmcKCg==
          EOT,
+         <<-EOT
            image:
              tag: "0.12.0"
              pullSecrets:
              - XXXXX

            domainFilters: ["xxxxx","xxxxx"]
            base64:
              +dGhpcyBpcyBzb21lIHN0cmluZyBvciBzb21ldGhpbmcKCg==
          EOT,
      ]
    }

# aws_api_gateway_rest_api.rest_api will be updated in-place
! resource "aws_api_gateway_rest_api" "rest_api" {
!     body                         = <<-EOT
          openapi: 3.0.0
          security:
            - SomeAuth: []
          paths:
            /someEndpoint:
              get:
-               operationId: someOperation
+               operationId: someOperation2
                responses:
                  204:
                    description: Empty response.
          components:
            schemas:
              SomeEnum:
                type: string
                enum:
                  - value1
                  - value2
            securitySchemes:
              SomeAuth:
                type: apiKey
                in: header
                name: Authorization
      EOT
      id                           = "4i5suz5c4l"
      name                         = "test"
      tags                         = {}
      # (9 unchanged attributes hidden)
      # (1 unchanged block hidden)
  }

Plan: 1 to add, 2 to change, 1 to destroy.
$$$
</details>

* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path -w workspace
  $$$
Plan: 1 to add, 2 to change, 1 to destroy.
`,
	},
}

func TestRenderProjectResultsWithEnableDiffMarkdownFormat(t *testing.T) {
	r := events.NewMarkdownRenderer(
		false,      // gitlabSupportsCommonMark
		true,       // disableApplyAll
		true,       // disableApply
		false,      // disableMarkdownFolding
		false,      // disableRepoLocking
		true,       // enableDiffMarkdownFormat
		"",         // markdownTemplateOverridesDir
		"atlantis", // executableName
		false,      // hideUnchangedPlanComments
		false,      // quietPolicyChecks
	)
	logger := logging.NewNoopLogger(t).WithHistory()
	logText := "log"
	logger.Info("%s", logText)

	for _, c := range cases {
		t.Run(c.Description, func(t *testing.T) {
			ctx := &command.Context{
				Log: logger,
				Pull: models.PullRequest{
					BaseRepo: models.Repo{
						VCSHost: models.VCSHost{
							Type: models.Github,
						},
					},
				},
			}
			res := command.Result{
				ProjectResults: c.ProjectResults,
			}
			for _, verbose := range []bool{true, false} {
				t.Run(c.Description, func(t *testing.T) {
					cmd := &events.CommentCommand{
						Name:    c.Command,
						Verbose: verbose,
					}
					s := r.Render(ctx, res, cmd)
					if !verbose {
						Equals(t, normalize(c.Expected), normalize(s))
					} else {
						log := fmt.Sprintf("[INFO] %s", logText)
						Equals(t, normalize(c.Expected)+
							fmt.Sprintf("\n<details><summary>Log</summary>\n<p>\n\n```\n%s\n```\n</p></details>", log), normalize(s))
					}
				})
			}
		})
	}
}

var Render string

func BenchmarkRenderProjectResultsWithEnableDiffMarkdownFormat(b *testing.B) {
	var render string

	r := events.NewMarkdownRenderer(
		false,      // gitlabSupportsCommonMark
		true,       // disableApplyAll
		true,       // disableApply
		false,      // disableMarkdownFolding
		false,      // disableRepoLocking
		true,       // enableDiffMarkdownFormat
		"",         // markdownTemplateOverridesDir
		"atlantis", // executableName
		false,      // hideUnchangedPlanComments
		false,      // quietPolicyChecks
	)
	logger := logging.NewNoopLogger(b).WithHistory()
	logText := "log"
	logger.Info("%s", logText)

	for _, c := range cases {
		b.Run(c.Description, func(b *testing.B) {
			ctx := &command.Context{
				Log: logger,
				Pull: models.PullRequest{
					BaseRepo: models.Repo{
						VCSHost: models.VCSHost{
							Type: c.VCSHost,
						},
					},
				},
			}
			res := command.Result{
				ProjectResults: c.ProjectResults,
			}
			for _, verbose := range []bool{true, false} {
				b.Run(fmt.Sprintf("verbose %t", verbose), func(b *testing.B) {
					cmd := &events.CommentCommand{
						Name:    c.Command,
						Verbose: verbose,
					}
					b.ReportAllocs()
					for i := 0; i < b.N; i++ {
						render = r.Render(ctx, res, cmd)
					}
					Render = render
				})
			}
		})
	}
}

func TestRenderProjectResultsHideUnchangedPlans(t *testing.T) {
	cases := []struct {
		Description    string
		Command        command.Name
		SubCommand     string
		ProjectResults []command.ProjectResult
		VCSHost        models.VCSHostType
		Expected       string
	}{
		{
			"multiple successful plans, hide unchanged plans",
			command.Plan,
			"",
			[]command.ProjectResult{
				{
					Workspace:  "workspace",
					RepoRelDir: "path",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "terraform-output",
							LockURL:         "lock-url",
							ApplyCmd:        "atlantis apply -d path -w workspace",
							RePlanCmd:       "atlantis plan -d path -w workspace",
						},
					},
				},
				{
					Workspace:   "workspace",
					RepoRelDir:  "path2",
					ProjectName: "projectname",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "No changes. Infrastructure is up-to-date.",
							LockURL:         "lock-url2",
							ApplyCmd:        "atlantis apply -d path2 -w workspace",
							RePlanCmd:       "atlantis plan -d path2 -w workspace",
						},
					},
				},
				{
					Workspace:   "workspace",
					RepoRelDir:  "path3",
					ProjectName: "projectname2",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "terraform-output3",
							LockURL:         "lock-url3",
							ApplyCmd:        "atlantis apply -d path3 -w workspace",
							RePlanCmd:       "atlantis plan -d path3 -w workspace",
						},
					},
				},
			},
			models.Github,
			`
Ran Plan for 3 projects:

1. dir: $path$ workspace: $workspace$
1. project: $projectname$ dir: $path2$ workspace: $workspace$
1. project: $projectname2$ dir: $path3$ workspace: $workspace$
---

### 1. dir: $path$ workspace: $workspace$
$$$diff
terraform-output
$$$

* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  atlantis apply -d path -w workspace
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url)
* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path -w workspace
  $$$

---
### 3. project: $projectname2$ dir: $path3$ workspace: $workspace$
$$$diff
terraform-output3
$$$

* :arrow_forward: To **apply** this plan, comment:
  $$$shell
  atlantis apply -d path3 -w workspace
  $$$
* :put_litter_in_its_place: To **delete** this plan and lock, click [here](lock-url3)
* :repeat: To **plan** this project again, comment:
  $$$shell
  atlantis plan -d path3 -w workspace
  $$$

---
### Plan Summary

3 projects, 2 with changes, 1 with no changes, 0 failed

* :fast_forward: To **apply** all unapplied plans from this Pull Request, comment:
  $$$shell
  atlantis apply
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this Pull Request, comment:
  $$$shell
  atlantis unlock
  $$$
`,
		},
		{
			"multiple successful plans, hide unchanged plans, all plans are unchanged",
			command.Plan,
			"",
			[]command.ProjectResult{
				{
					Workspace:  "workspace",
					RepoRelDir: "path",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "No changes. Infrastructure is up-to-date.",
							LockURL:         "lock-url",
							ApplyCmd:        "atlantis apply -d path -w workspace",
							RePlanCmd:       "atlantis plan -d path -w workspace",
						},
					},
				},
				{
					Workspace:   "workspace",
					RepoRelDir:  "path2",
					ProjectName: "projectname",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "No changes. Infrastructure is up-to-date.",
							LockURL:         "lock-url2",
							ApplyCmd:        "atlantis apply -d path2 -w workspace",
							RePlanCmd:       "atlantis plan -d path2 -w workspace",
						},
					},
				},
				{
					Workspace:   "workspace",
					RepoRelDir:  "path3",
					ProjectName: "projectname2",
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "No changes. Infrastructure is up-to-date.",
							LockURL:         "lock-url3",
							ApplyCmd:        "atlantis apply -d path3 -w workspace",
							RePlanCmd:       "atlantis plan -d path3 -w workspace",
						},
					},
				},
			},
			models.Github,
			`
Ran Plan for 3 projects:

1. dir: $path$ workspace: $workspace$
1. project: $projectname$ dir: $path2$ workspace: $workspace$
1. project: $projectname2$ dir: $path3$ workspace: $workspace$
---

### Plan Summary

3 projects, 0 with changes, 3 with no changes, 0 failed

* :fast_forward: To **apply** all unapplied plans from this Pull Request, comment:
  $$$shell
  atlantis apply
  $$$
* :put_litter_in_its_place: To **delete** all plans and locks from this Pull Request, comment:
  $$$shell
  atlantis unlock
  $$$
`,
		},
	}

	r := events.NewMarkdownRenderer(
		false,      // gitlabSupportsCommonMark
		false,      // disableApplyAll
		false,      // disableApply
		false,      // disableMarkdownFolding
		false,      // disableRepoLocking
		false,      // enableDiffMarkdownFormat
		"",         // markdownTemplateOverridesDir
		"atlantis", // executableName
		true,       // hideUnchangedPlanComments
		false,      // quietPolicyChecks
	)
	logger := logging.NewNoopLogger(t).WithHistory()
	logText := "log"
	logger.Info("%s", logText)

	for _, c := range cases {
		t.Run(c.Description, func(t *testing.T) {
			ctx := &command.Context{
				Log: logger,
				Pull: models.PullRequest{
					BaseRepo: models.Repo{
						VCSHost: models.VCSHost{
							Type: c.VCSHost,
						},
					},
				},
			}
			res := command.Result{
				ProjectResults: c.ProjectResults,
			}
			for _, verbose := range []bool{true, false} {
				t.Run(c.Description, func(t *testing.T) {
					cmd := &events.CommentCommand{
						Name:    c.Command,
						SubName: c.SubCommand,
						Verbose: verbose,
					}
					s := r.Render(ctx, res, cmd)
					if !verbose {
						Equals(t, normalize(c.Expected), normalize(s))
					} else {
						log := fmt.Sprintf("[INFO] %s", logText)
						Equals(t, normalize(c.Expected)+
							fmt.Sprintf("\n<details><summary>Log</summary>\n<p>\n\n```\n%s\n```\n</p></details>", log), normalize(s))
					}
				})
			}
		})
	}
}

func TestOutputRenderingHandlesEmptyOutputAndLocalization(t *testing.T) {
	name := command.Output
	for _, language := range []string{"en", "es"} {
		t.Run(name.String()+language, func(t *testing.T) {
			renderer := events.NewMarkdownRenderer(false, false, false, false, false, false, "", "atlantis", false, false, i18n.TranslatorConfig{LanguageCode: language})
			ctx := &command.Context{Log: logging.NewNoopLogger(t).WithHistory()}
			output := command.ProjectCommandOutput{OutputSuccess: &models.OutputSuccess{}}
			result := command.Result{ProjectResults: []command.ProjectResult{{ProjectCommandOutput: output, Command: name, ProjectName: "app", RepoRelDir: ".", Workspace: "production"}}}
			out := renderer.Render(ctx, result, events.CommentCommand{Name: name})
			empty := "No results."
			if language == "es" {
				empty = "Sin resultados."
			}
			Assert(t, strings.Contains(out, empty), "missing empty output result: %s", out)
			Assert(t, !strings.Contains(out, "bug"), "missing template: %s", out)
			Assert(t, !strings.Contains(out, "atlantis plan"), "inspection should not prompt a re-plan: %s", out)
		})
	}
}

func TestStateListRenderingHandlesEmptyOutputAndLocalization(t *testing.T) {
	name := command.StateList
	for _, language := range []string{"en", "es"} {
		t.Run(name.String()+language, func(t *testing.T) {
			renderer := events.NewMarkdownRenderer(false, false, false, false, false, false, "", "atlantis", false, false, i18n.TranslatorConfig{LanguageCode: language})
			ctx := &command.Context{Log: logging.NewNoopLogger(t).WithHistory()}
			output := command.ProjectCommandOutput{StateListSuccess: &models.StateListSuccess{}}
			result := command.Result{ProjectResults: []command.ProjectResult{{ProjectCommandOutput: output, Command: name, ProjectName: "app", RepoRelDir: ".", Workspace: "production"}}}
			out := renderer.Render(ctx, result, events.CommentCommand{Name: name})
			empty := "No results."
			if language == "es" {
				empty = "Sin resultados."
			}
			Assert(t, strings.Contains(out, empty), "missing empty output result: %s", out)
			Assert(t, !strings.Contains(out, "bug"), "missing template: %s", out)
			Assert(t, !strings.Contains(out, "atlantis plan"), "inspection should not prompt a re-plan: %s", out)
		})
	}
}

func TestStateShowRenderingHandlesEmptyOutputAndLocalization(t *testing.T) {
	name := command.StateShow
	for _, language := range []string{"en", "es"} {
		t.Run(name.String()+language, func(t *testing.T) {
			renderer := events.NewMarkdownRenderer(false, false, false, false, false, false, "", "atlantis", false, false, i18n.TranslatorConfig{LanguageCode: language})
			ctx := &command.Context{Log: logging.NewNoopLogger(t).WithHistory()}
			output := command.ProjectCommandOutput{StateShowSuccess: &models.StateShowSuccess{}}
			result := command.Result{ProjectResults: []command.ProjectResult{{ProjectCommandOutput: output, Command: name, ProjectName: "app", RepoRelDir: ".", Workspace: "production"}}}
			out := renderer.Render(ctx, result, events.CommentCommand{Name: name})
			empty := "No results."
			if language == "es" {
				empty = "Sin resultados."
			}
			Assert(t, strings.Contains(out, empty), "missing empty output result: %s", out)
			Assert(t, !strings.Contains(out, "bug"), "missing template: %s", out)
			Assert(t, !strings.Contains(out, "atlantis plan"), "inspection should not prompt a re-plan: %s", out)
		})
	}
}

func TestOutputRenderingShowsFailures(t *testing.T) {
	renderer := events.NewMarkdownRenderer(false, false, false, false, false, false, "", "atlantis", false, false)
	ctx := &command.Context{Log: logging.NewNoopLogger(t).WithHistory()}
	result := command.Result{ProjectResults: []command.ProjectResult{{ProjectCommandOutput: command.ProjectCommandOutput{Error: errors.New("backend unavailable")}, Command: command.Output, ProjectName: "app"}}}
	out := renderer.Render(ctx, result, events.CommentCommand{Name: command.Output})
	Assert(t, strings.Contains(out, "backend unavailable"), "missing error: %s", out)
	Assert(t, !strings.Contains(out, "No results."), "failure rendered as empty success: %s", out)
}

func TestStateListRenderingShowsFailures(t *testing.T) {
	renderer := events.NewMarkdownRenderer(false, false, false, false, false, false, "", "atlantis", false, false)
	ctx := &command.Context{Log: logging.NewNoopLogger(t).WithHistory()}
	result := command.Result{ProjectResults: []command.ProjectResult{{ProjectCommandOutput: command.ProjectCommandOutput{Error: errors.New("backend unavailable")}, Command: command.StateList, ProjectName: "app"}}}
	out := renderer.Render(ctx, result, events.CommentCommand{Name: command.StateList})
	Assert(t, strings.Contains(out, "backend unavailable"), "missing error: %s", out)
	Assert(t, !strings.Contains(out, "No results."), "failure rendered as empty success: %s", out)
}

func TestStateShowRenderingShowsFailures(t *testing.T) {
	renderer := events.NewMarkdownRenderer(false, false, false, false, false, false, "", "atlantis", false, false)
	ctx := &command.Context{Log: logging.NewNoopLogger(t).WithHistory()}
	result := command.Result{ProjectResults: []command.ProjectResult{{ProjectCommandOutput: command.ProjectCommandOutput{Error: errors.New("backend unavailable")}, Command: command.StateShow, ProjectName: "app"}}}
	out := renderer.Render(ctx, result, events.CommentCommand{Name: command.StateShow})
	Assert(t, strings.Contains(out, "backend unavailable"), "missing error: %s", out)
	Assert(t, !strings.Contains(out, "No results."), "failure rendered as empty success: %s", out)
}

func TestRenderExecutionTime(t *testing.T) {
	newCtx := func() *command.Context {
		return &command.Context{
			Log: logging.NewNoopLogger(t).WithHistory(),
			Pull: models.PullRequest{
				BaseRepo: models.Repo{
					VCSHost: models.VCSHost{Type: models.Github},
				},
			},
		}
	}

	t.Run("disabled by default even when ExecutionTime is populated", func(t *testing.T) {
		r := events.NewMarkdownRenderer(false, false, false, false, false, false, "", "atlantis", false, false)
		res := command.Result{
			ExecutionTime: 12 * time.Second,
			ProjectResults: []command.ProjectResult{
				{
					Command:       command.Plan,
					RepoRelDir:    "infra",
					Workspace:     "default",
					ExecutionTime: 12 * time.Second,
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{
							TerraformOutput: "No changes.",
							LockURL:         "lock-url",
							RePlanCmd:       "atlantis plan -d infra",
							ApplyCmd:        "atlantis apply -d infra",
						},
					},
				},
			},
		}
		out := r.Render(newCtx(), res, &events.CommentCommand{Name: command.Plan})
		Assert(t, strings.HasPrefix(out, "Ran Plan for dir: `infra` workspace: `default`\n"), "unexpected header: %s", out)
		Assert(t, !strings.Contains(out, "(12s)"), "execution time should not render when disabled: %s", out)
	})

	t.Run("single project plan success and sub-second rounding", func(t *testing.T) {
		r := events.NewMarkdownRenderer(false, false, false, false, false, false, "", "atlantis", false, false).WithShowExecutionTime(true)
		cases := []struct {
			name        string
			projectName string
			duration    time.Duration
			wantHeader  string
		}{
			{
				name:       "seconds",
				duration:   12400 * time.Millisecond,
				wantHeader: "Ran Plan for dir: `infra` workspace: `default` (12s)\n",
			},
			{
				name:        "with project name and minutes",
				projectName: "app",
				duration:    65 * time.Second,
				wantHeader:  "Ran Plan for project: `app` dir: `infra` workspace: `default` (1m5s)\n",
			},
			{
				name:       "sub-second rounds to <1s",
				duration:   250 * time.Millisecond,
				wantHeader: "Ran Plan for dir: `infra` workspace: `default` (<1s)\n",
			},
			{
				name:       "500ms rounds to 1s",
				duration:   500 * time.Millisecond,
				wantHeader: "Ran Plan for dir: `infra` workspace: `default` (1s)\n",
			},
			{
				name:       "zero duration omitted",
				duration:   0,
				wantHeader: "Ran Plan for dir: `infra` workspace: `default`\n",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				res := command.Result{
					ExecutionTime: tc.duration,
					ProjectResults: []command.ProjectResult{
						{
							Command:       command.Plan,
							ProjectName:   tc.projectName,
							RepoRelDir:    "infra",
							Workspace:     "default",
							ExecutionTime: tc.duration,
							ProjectCommandOutput: command.ProjectCommandOutput{
								PlanSuccess: &models.PlanSuccess{
									TerraformOutput: "No changes.",
									LockURL:         "lock-url",
									RePlanCmd:       "atlantis plan -d infra",
									ApplyCmd:        "atlantis apply -d infra",
								},
							},
						},
					},
				}
				out := r.Render(newCtx(), res, &events.CommentCommand{Name: command.Plan})
				Assert(t, strings.HasPrefix(out, tc.wantHeader), "got:\n%s\nwant prefix:\n%s", out, tc.wantHeader)
			})
		}
	})

	t.Run("single project plan unsuccessful", func(t *testing.T) {
		r := events.NewMarkdownRenderer(false, false, false, false, false, false, "", "atlantis", false, false).WithShowExecutionTime(true)
		res := command.Result{
			ExecutionTime: 7 * time.Second,
			ProjectResults: []command.ProjectResult{
				{
					Command:       command.Plan,
					RepoRelDir:    "infra",
					Workspace:     "default",
					ExecutionTime: 7 * time.Second,
					ProjectCommandOutput: command.ProjectCommandOutput{
						Error: errors.New("plan failed"),
					},
				},
			},
		}
		out := r.Render(newCtx(), res, &events.CommentCommand{Name: command.Plan})
		Assert(t, strings.HasPrefix(out, "Ran Plan for dir: `infra` workspace: `default` (7s)\n"), "unexpected output:\n%s", out)
	})

	t.Run("single project apply", func(t *testing.T) {
		r := events.NewMarkdownRenderer(false, false, false, false, false, false, "", "atlantis", false, false).WithShowExecutionTime(true)
		res := command.Result{
			ExecutionTime: 92 * time.Second,
			ProjectResults: []command.ProjectResult{
				{
					Command:       command.Apply,
					ProjectName:   "prod",
					RepoRelDir:    "env/prod",
					Workspace:     "default",
					ExecutionTime: 92 * time.Second,
					ProjectCommandOutput: command.ProjectCommandOutput{
						ApplySuccess: "Apply complete!",
					},
				},
			},
		}
		out := r.Render(newCtx(), res, &events.CommentCommand{Name: command.Apply})
		Assert(t, strings.HasPrefix(out, "Ran Apply for project: `prod` dir: `env/prod` workspace: `default` (1m32s)\n"), "unexpected output:\n%s", out)
	})

	t.Run("multi project plan and apply", func(t *testing.T) {
		r := events.NewMarkdownRenderer(false, false, false, false, false, false, "", "atlantis", false, false).WithShowExecutionTime(true)
		planRes := command.Result{
			ExecutionTime: 45 * time.Second,
			ProjectResults: []command.ProjectResult{
				{
					Command:       command.Plan,
					ProjectName:   "fast",
					RepoRelDir:    "fast",
					Workspace:     "default",
					ExecutionTime: 3 * time.Second,
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{TerraformOutput: "Plan: 1 to add, 0 to change, 0 to destroy.", LockURL: "u", RePlanCmd: "p", ApplyCmd: "a"},
					},
				},
				{
					Command:       command.Plan,
					RepoRelDir:    "slow",
					Workspace:     "prod",
					ExecutionTime: 45 * time.Second,
					ProjectCommandOutput: command.ProjectCommandOutput{
						PlanSuccess: &models.PlanSuccess{TerraformOutput: "Plan: 2 to add, 0 to change, 0 to destroy.", LockURL: "u", RePlanCmd: "p", ApplyCmd: "a"},
					},
				},
				{
					Command:       command.Plan,
					RepoRelDir:    "cancelled",
					Workspace:     "default",
					ExecutionTime: 0,
					ProjectCommandOutput: command.ProjectCommandOutput{
						Error: errors.New("cancelled"),
					},
				},
			},
		}
		planOut := r.Render(newCtx(), planRes, &events.CommentCommand{Name: command.Plan})
		Assert(t, strings.Contains(planOut, "Ran Plan for 3 projects (45s):"), "missing total plan duration:\n%s", planOut)
		Assert(t, strings.Contains(planOut, "1. project: `fast` dir: `fast` workspace: `default` (3s)"), "missing fast TOC duration:\n%s", planOut)
		Assert(t, strings.Contains(planOut, "1. dir: `slow` workspace: `prod` (45s)"), "missing slow TOC duration:\n%s", planOut)
		Assert(t, strings.Contains(planOut, "1. dir: `cancelled` workspace: `default`\n"), "cancelled project should not show duration:\n%s", planOut)
		Assert(t, strings.Contains(planOut, "### 1. project: `fast` dir: `fast` workspace: `default` (3s)"), "missing fast heading duration:\n%s", planOut)
		Assert(t, strings.Contains(planOut, "### 2. dir: `slow` workspace: `prod` (45s)"), "missing slow heading duration:\n%s", planOut)
		Assert(t, strings.Contains(planOut, "### 3. dir: `cancelled` workspace: `default`\n"), "cancelled heading should not show duration:\n%s", planOut)

		applyRes := command.Result{
			ExecutionTime: 2 * time.Minute,
			ProjectResults: []command.ProjectResult{
				{
					Command:              command.Apply,
					RepoRelDir:           "dir1",
					Workspace:            "default",
					ExecutionTime:        15 * time.Second,
					ProjectCommandOutput: command.ProjectCommandOutput{ApplySuccess: "Apply complete!"},
				},
				{
					Command:              command.Apply,
					RepoRelDir:           "dir2",
					Workspace:            "default",
					ExecutionTime:        2 * time.Minute,
					ProjectCommandOutput: command.ProjectCommandOutput{ApplySuccess: "Apply complete!"},
				},
			},
		}
		applyOut := r.Render(newCtx(), applyRes, &events.CommentCommand{Name: command.Apply})
		Assert(t, strings.Contains(applyOut, "Ran Apply for 2 projects (2m0s):"), "missing total apply duration:\n%s", applyOut)
		Assert(t, strings.Contains(applyOut, "### 1. dir: `dir1` workspace: `default` (15s)"), "missing dir1 apply heading duration:\n%s", applyOut)
		Assert(t, strings.Contains(applyOut, "### 2. dir: `dir2` workspace: `default` (2m0s)"), "missing dir2 apply heading duration:\n%s", applyOut)
	})

	t.Run("non-plan non-apply commands do not render execution time", func(t *testing.T) {
		r := events.NewMarkdownRenderer(false, false, false, false, false, false, "", "atlantis", false, false).WithShowExecutionTime(true)
		policyRes := command.Result{
			ExecutionTime: 8 * time.Second,
			ProjectResults: []command.ProjectResult{
				{
					Command:       command.PolicyCheck,
					RepoRelDir:    "infra",
					Workspace:     "default",
					ExecutionTime: 8 * time.Second,
					ProjectCommandOutput: command.ProjectCommandOutput{
						PolicyCheckResults: &models.PolicyCheckResults{
							PolicySetResults: []models.PolicySetResult{{PolicySetName: "p1", Passed: true}},
						},
					},
				},
			},
		}
		out := r.Render(newCtx(), policyRes, &events.CommentCommand{Name: command.PolicyCheck})
		Assert(t, !strings.Contains(out, "(8s)"), "policy check should not render execution time:\n%s", out)
	})

	t.Run("spanish localization renders execution time", func(t *testing.T) {
		r := events.NewMarkdownRenderer(false, false, false, false, false, false, "", "atlantis", false, false, i18n.TranslatorConfig{LanguageCode: "es"}).WithShowExecutionTime(true)
		res := command.Result{
			ExecutionTime: 18 * time.Second,
			ProjectResults: []command.ProjectResult{
				{
					Command:              command.Apply,
					RepoRelDir:           "infra",
					Workspace:            "default",
					ExecutionTime:        18 * time.Second,
					ProjectCommandOutput: command.ProjectCommandOutput{ApplySuccess: "ok"},
				},
			},
		}
		out := r.Render(newCtx(), res, &events.CommentCommand{Name: command.Apply})
		Assert(t, strings.HasPrefix(out, "Se ejecutó Aplicar para directorio: `infra` espacio de trabajo: `default` (18s)\n"), "unexpected es output:\n%s", out)
	})

	t.Run("custom markdown template can access ExecutionTime directly", func(t *testing.T) {
		dir := t.TempDir()
		tmpl := `{{ define "singleProjectApply" }}{{ $result := index .Results 0 }}custom total={{ .ExecutionTime }} proj={{ $result.ExecutionTime }}{{ end }}`
		Ok(t, os.WriteFile(filepath.Join(dir, "single_project_apply.tmpl"), []byte(tmpl), 0600))

		r := events.NewMarkdownRenderer(false, false, false, false, false, false, dir, "atlantis", false, false)
		res := command.Result{
			ExecutionTime: 11 * time.Second,
			ProjectResults: []command.ProjectResult{
				{
					Command:              command.Apply,
					RepoRelDir:           ".",
					Workspace:            "default",
					ExecutionTime:        9 * time.Second,
					ProjectCommandOutput: command.ProjectCommandOutput{ApplySuccess: "ok"},
				},
			},
		}
		out := r.Render(newCtx(), res, &events.CommentCommand{Name: command.Apply})
		Equals(t, "custom total=11s proj=9s", out)
	})
}
