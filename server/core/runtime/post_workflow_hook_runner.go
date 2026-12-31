// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/jobs"
)

//go:generate go tool pegomock generate --package mocks -o mocks/mock_post_workflows_hook_runner.go PostWorkflowHookRunner
type PostWorkflowHookRunner interface {
	Run(ctx models.WorkflowHookCommandContext, command string, shell string, shellArgs string, path string) (string, string, error)
}

type DefaultPostWorkflowHookRunner struct {
	Jobs          *jobs.Service
	OutputHandler jobs.ProjectCommandOutputHandler
}

func (wh DefaultPostWorkflowHookRunner) Run(ctx models.WorkflowHookCommandContext, command string, shell string, shellArgs string, path string) (output, status string, err error) {
	if wh.Jobs != nil {
		if err = wh.Jobs.BeginHook(ctx); err != nil {
			return "", "", err
		}
		defer func() { err = errors.Join(err, wh.Jobs.FinishHook(ctx, err)) }()
	}

	outputFilePath := filepath.Join(path, "OUTPUT_STATUS_FILE")

	shellArgsSlice := append(strings.Split(shellArgs, " "), command)
	cmd := exec.Command(shell, shellArgsSlice...) // #nosec
	cmd.Dir = path

	baseEnvVars := os.Environ()
	customEnvVars := map[string]string{
		"BASE_BRANCH_NAME":   ctx.Pull.BaseBranch,
		"BASE_REPO_NAME":     ctx.BaseRepo.Name,
		"BASE_REPO_OWNER":    ctx.BaseRepo.Owner,
		"COMMENT_ARGS":       strings.Join(ctx.EscapedCommentArgs, ","),
		"DIR":                path,
		"HEAD_BRANCH_NAME":   ctx.Pull.HeadBranch,
		"HEAD_COMMIT":        ctx.Pull.HeadCommit,
		"HEAD_REPO_NAME":     ctx.HeadRepo.Name,
		"HEAD_REPO_OWNER":    ctx.HeadRepo.Owner,
		"PULL_AUTHOR":        ctx.Pull.Author,
		"PULL_NUM":           fmt.Sprintf("%d", ctx.Pull.Num),
		"PULL_URL":           ctx.Pull.URL,
		"USER_NAME":          ctx.User.Username,
		"OUTPUT_STATUS_FILE": outputFilePath,
		"COMMAND_NAME":       ctx.CommandName,
		"COMMAND_HAS_ERRORS": fmt.Sprintf("%t", ctx.CommandHasErrors),
		"PROJECT_NAME":       ctx.ProjectName,
	}

	finalEnvVars := baseEnvVars
	for key, val := range customEnvVars {
		finalEnvVars = append(finalEnvVars, fmt.Sprintf("%s=%s", key, val))
	}

	cmd.Env = finalEnvVars
	out, err := cmd.CombinedOutput()

	outString := strings.ReplaceAll(string(out), "\n", "\r\n")
	if !ctx.SuppressJobOutput {
		wh.OutputHandler.SendWorkflowHook(ctx, outString, false)
		wh.OutputHandler.SendWorkflowHook(ctx, "\n", true)
	}

	if err != nil {
		err = fmt.Errorf("%s: running '%s' in '%s': \n%s", err, shell+" "+shellArgs+" "+command, path, out)
		ctx.Log.Debug("error: %s", err)
		return string(out), "", err
	}

	// Read the value from the "outputFilePath" file
	// to be returned as a custom description.
	var customStatusOut []byte
	if _, err := os.Stat(outputFilePath); err == nil {
		var customStatusErr error
		customStatusOut, customStatusErr = os.ReadFile(outputFilePath)
		if customStatusErr != nil {
			err = fmt.Errorf("reading workflow hook status file %q after running %q in %q: %w\n%s", outputFilePath, shell+" "+shellArgs+" "+command, path, customStatusErr, out)
			ctx.Log.Debug("error: %s", err)
			return string(out), "", err
		}
	}

	ctx.Log.Info("Successfully ran '%s' in '%s'", shell+" "+shellArgs+" "+command, path)
	return string(out), strings.Trim(string(customStatusOut), "\n"), nil
}
