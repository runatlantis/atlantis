// Copyright 2017 HootSuite Media Inc.
// SPDX-License-Identifier: Apache-2.0
// Modified hereafter by contributors to runatlantis/atlantis.

package events

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/runatlantis/atlantis/server/core/artifacts"
	"github.com/runatlantis/atlantis/server/core/config/valid"
	"github.com/runatlantis/atlantis/server/core/runtime"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/events/vcs"
	"github.com/runatlantis/atlantis/server/events/webhooks"
	"github.com/runatlantis/atlantis/server/jobs"
	"github.com/runatlantis/atlantis/server/logging"
	"github.com/runatlantis/atlantis/server/utils"
)

const OperationComplete = true

// DirNotExistErr is an error caused by the directory not existing.
type DirNotExistErr struct {
	RepoRelDir string
}

// Error implements the error interface.
func (d DirNotExistErr) Error() string {
	return fmt.Sprintf("dir %q does not exist", d.RepoRelDir)
}

// checkProjectDir verifies that the project directory for ctx exists inside
// repoDir once symlinks are resolved. A pull request can commit a symlink
// named as the project directory whose target lies outside the clone, so a
// lexical check alone is not enough. It returns DirNotExistErr when the
// directory is missing so callers keep their existing behaviour.
func checkProjectDir(ctx command.ProjectContext, repoDir, absPath string) error {
	err := utils.EnsureSubPathResolved(repoDir, absPath)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrNotExist):
		return DirNotExistErr{RepoRelDir: ctx.RepoRelDir}
	case errors.Is(err, utils.ErrPathEscapesBase):
		return fmt.Errorf("project path traversal detected: %w", err)
	default:
		return fmt.Errorf("resolving project path: %w", err)
	}
}

//go:generate go tool pegomock generate --package mocks -o mocks/mock_lock_url_generator.go LockURLGenerator

// LockURLGenerator generates urls to locks.
type LockURLGenerator interface {
	// GenerateLockURL returns the full URL to the lock at lockID.
	GenerateLockURL(lockID string) string
}

//go:generate go tool pegomock generate --package mocks -o mocks/mock_step_runner.go StepRunner

// StepRunner runs steps. Steps are individual pieces of execution like
// `terraform plan`.
type StepRunner interface {
	// Run runs the step.
	Run(ctx command.ProjectContext, extraArgs []string, path string, envs map[string]string) (string, error)
}

//go:generate go tool pegomock generate --package mocks -o mocks/mock_custom_step_runner.go CustomStepRunner

// CustomStepRunner runs custom run steps.
type CustomStepRunner interface {
	// Run cmd in path.
	Run(
		ctx command.ProjectContext,
		shell *valid.CommandShell,
		cmd string,
		path string,
		envs map[string]string,
		streamOutput bool,
		postProcessOutput []valid.PostProcessRunOutputOption,
		postProcessFilterRegexes []*regexp.Regexp,
	) (string, error)
}

//go:generate go tool pegomock generate --package mocks -o mocks/mock_env_step_runner.go EnvStepRunner

// EnvStepRunner runs env steps.
type EnvStepRunner interface {
	Run(
		ctx command.ProjectContext,
		shell *valid.CommandShell,
		cmd string,
		value string,
		path string,
		envs map[string]string,
	) (string, error)
}

// MultiEnvStepRunner runs multienv steps.
type MultiEnvStepRunner interface {
	// Run cmd in path.
	Run(
		ctx command.ProjectContext,
		shell *valid.CommandShell,
		cmd string,
		path string,
		envs map[string]string,
		postProcessOutput []valid.PostProcessRunOutputOption,
	) (string, error)
}

//go:generate go tool pegomock generate --package mocks -o mocks/mock_webhooks_sender.go WebhooksSender

// WebhooksSender sends webhook.
type WebhooksSender interface {
	// Send sends the webhook.
	Send(log logging.SimpleLogging, res webhooks.ApplyResult) error
}

//go:generate go tool pegomock generate --package mocks -o mocks/mock_project_command_runner.go ProjectCommandRunner

type ProjectPlanCommandRunner interface {
	// Plan runs terraform plan for the project described by ctx.
	Plan(ctx command.ProjectContext) command.ProjectCommandOutput
}

type ProjectApplyCommandRunner interface {
	// Apply runs terraform apply for the project described by ctx.
	Apply(ctx command.ProjectContext) command.ProjectCommandOutput
}

type ProjectPolicyCheckCommandRunner interface {
	// PolicyCheck runs OPA defined policies for the project described by ctx.
	PolicyCheck(ctx command.ProjectContext) command.ProjectCommandOutput
}

type ProjectApprovePoliciesCommandRunner interface {
	// Approves any failing OPA policies.
	ApprovePolicies(ctx command.ProjectContext) command.ProjectCommandOutput
}

type ProjectVersionCommandRunner interface {
	// Version runs terraform version for the project described by ctx.
	Version(ctx command.ProjectContext) command.ProjectCommandOutput
}

type ProjectImportCommandRunner interface {
	// Import runs terraform import for the project described by ctx.
	Import(ctx command.ProjectContext) command.ProjectCommandOutput
}

type ProjectStateCommandRunner interface {
	// StateRm runs terraform state rm for the project described by ctx.
	StateRm(ctx command.ProjectContext) command.ProjectCommandOutput
}

type ProjectOutputCommandRunner interface {
	Output(ctx command.ProjectContext) command.ProjectCommandOutput
}

type ProjectStateListCommandRunner interface {
	StateList(ctx command.ProjectContext) command.ProjectCommandOutput
}

type ProjectStateShowCommandRunner interface {
	StateShow(ctx command.ProjectContext) command.ProjectCommandOutput
}

// ProjectCommandRunner runs commands for a specific Terraform project.
type ProjectCommandRunner interface {
	ProjectOutputCommandRunner
	ProjectStateListCommandRunner
	ProjectStateShowCommandRunner
	ProjectPlanCommandRunner
	ProjectApplyCommandRunner
	ProjectPolicyCheckCommandRunner
	ProjectApprovePoliciesCommandRunner
	ProjectVersionCommandRunner
	ProjectImportCommandRunner
	ProjectStateCommandRunner
}

//go:generate go tool pegomock generate --package mocks -o mocks/mock_job_url_setter.go JobURLSetter

type JobURLSetter interface {
	// SetJobURLWithStatus sets the commit status for the project represented by
	// ctx and updates the status with and url to a job.
	SetJobURLWithStatus(ctx command.ProjectContext, cmdName command.Name, status models.CommitStatus, res *command.ProjectCommandOutput) error
}

type DeferredPlanStatusPublisher interface {
	PublishDeferredPlanStatuses([]command.ProjectContext, command.Result, models.CommitStatus)
}

type DeferredApplyStatusPublisher interface {
	PublishDeferredApplyStatuses(projectCmds []command.ProjectContext, result command.Result, status models.CommitStatus)
}

//go:generate go tool pegomock generate --package mocks -o mocks/mock_job_message_sender.go JobMessageSender

type JobMessageSender interface {
	Send(ctx command.ProjectContext, msg string, operationComplete bool)
}

// ProjectOutputWrapper is a decorator that creates a new PR status check per project.
// The status contains a url that outputs current progress of the terraform plan/apply command.
type ProjectOutputWrapper struct {
	ProjectCommandRunner
	JobMessageSender JobMessageSender
	JobURLSetter     JobURLSetter
}

func (p *ProjectOutputWrapper) Plan(ctx command.ProjectContext) command.ProjectCommandOutput {
	result := p.updateProjectPRStatus(command.Plan, ctx, p.ProjectCommandRunner.Plan)
	if !ctx.SuppressJobOutput {
		p.JobMessageSender.Send(ctx, "", OperationComplete)
	}
	return result
}

func (p *ProjectOutputWrapper) Apply(ctx command.ProjectContext) command.ProjectCommandOutput {
	result := p.updateProjectPRStatus(command.Apply, ctx, p.ProjectCommandRunner.Apply)
	if !ctx.SuppressJobOutput {
		p.JobMessageSender.Send(ctx, "", OperationComplete)
	}
	return result
}

func (p *ProjectOutputWrapper) updateProjectPRStatus(commandName command.Name, ctx command.ProjectContext, execute func(ctx command.ProjectContext) command.ProjectCommandOutput) command.ProjectCommandOutput {
	if ctx.SuppressVCSStatus {
		return execute(ctx)
	}

	// Create a PR status to track project's plan status. The status will
	// include a link to view the progress of atlantis plan command in real
	// time
	if err := p.JobURLSetter.SetJobURLWithStatus(ctx, commandName, models.PendingCommitStatus, nil); err != nil {
		ctx.Log.Err("updating project PR status: %s", err)
	}

	// ensures we are differentiating between project level command and overall command
	result := execute(ctx)

	if result.Error != nil || result.Failure != "" {
		if err := p.JobURLSetter.SetJobURLWithStatus(ctx, commandName, models.FailedCommitStatus, &result); err != nil {
			ctx.Log.Err("updating project PR status: %s", err)
		}

		// A durable job is complete once it returns, so it has already saved its failure.
		if result.JobID == "" {
			streamFailureToJob(result, func(banner string) { p.JobMessageSender.Send(ctx, banner, false) })
		}

		return result
	}

	if commandName == command.Apply || (commandName == command.Plan && !ctx.API) {
		return result
	}

	if err := p.JobURLSetter.SetJobURLWithStatus(ctx, commandName, models.SuccessCommitStatus, &result); err != nil {
		ctx.Log.Err("updating project PR status: %s", err)
	}

	return result
}

func (p *ProjectOutputWrapper) PublishDeferredApplyStatuses(projectCmds []command.ProjectContext, result command.Result, status models.CommitStatus) {
	for _, projectResult := range result.ProjectResults {
		if projectResult.Command != command.Apply || projectResult.ApplySuccess == "" || projectResult.Error != nil || projectResult.Failure != "" {
			continue
		}
		ctx, ok := deferredApplyProjectContext(projectCmds, projectResult)
		if !ok || ctx.SuppressVCSStatus {
			continue
		}
		projectOutput := projectResult.ProjectCommandOutput
		if err := p.JobURLSetter.SetJobURLWithStatus(ctx, command.Apply, status, &projectOutput); err != nil {
			ctx.Log.Err("updating project PR status: %s", err)
		}
	}
}

func deferredApplyProjectContext(projectCmds []command.ProjectContext, result command.ProjectResult) (command.ProjectContext, bool) {
	for _, ctx := range projectCmds {
		if ctx.CommandName == command.Apply &&
			ctx.RepoRelDir == result.RepoRelDir &&
			ctx.Workspace == result.Workspace &&
			ctx.ProjectName == result.ProjectName {
			return ctx, true
		}
	}
	return command.ProjectContext{}, false
}

// streamFailureToJob emits the project's error and/or failure text to the job
// output stream so the per-project job page linked from the VCS commit status
// has a visible final status when plan or apply fails before producing any
// terraform output (e.g. lock contention, depends_on, requirement checks).
// Uses \r\n so the xterm-based job page renders the banner on its own lines.
func streamFailureToJob(result command.ProjectCommandOutput, send func(banner string)) {
	if result.Error != nil {
		send(jobFailureBanner("Error", jobErrorMessage(result.Error)))
	}
	if result.Failure != "" {
		send(jobFailureBanner("Failure", result.Failure))
	}
}

func jobFailureBanner(label string, message string) string {
	return fmt.Sprintf("\r\n%s:\r\n%s\r\n", label, normalizeJobLineEndings(message))
}

func normalizeJobLineEndings(message string) string {
	message = strings.ReplaceAll(message, "\r\n", "\n")
	message = strings.ReplaceAll(message, "\r", "\n")
	return strings.ReplaceAll(message, "\n", "\r\n")
}

func jobErrorMessage(err error) string {
	if errWithOutput, ok := err.(interface{ JobMessage() string }); ok {
		return errWithOutput.JobMessage()
	}
	return err.Error()
}

type errWithStepOutput struct {
	err    error
	output string
}

func (e errWithStepOutput) Error() string {
	if e.output == "" {
		return e.err.Error()
	}
	return fmt.Sprintf("%s\n%s", e.err, e.output)
}

func (e errWithStepOutput) Unwrap() error {
	return e.err
}

func (e errWithStepOutput) JobMessage() string {
	return jobErrorMessage(e.err)
}

func errorWithStepOutput(err error, outputs []string) error {
	return errWithStepOutput{
		err:    err,
		output: strings.Join(outputs, "\n"),
	}
}

// DefaultProjectCommandRunner implements ProjectCommandRunner.
type DefaultProjectCommandRunner struct {
	VcsClient                 vcs.Client
	Locker                    ProjectLocker
	LockURLGenerator          LockURLGenerator
	Logger                    logging.SimpleLogging
	InitStepRunner            StepRunner
	PlanStepRunner            StepRunner
	ShowStepRunner            StepRunner
	ApplyStepRunner           StepRunner
	CancelStepRunner          StepRunner
	PolicyCheckStepRunner     StepRunner
	VersionStepRunner         StepRunner
	ImportStepRunner          StepRunner
	OutputStepRunner          StepRunner
	StateListStepRunner       StepRunner
	StateShowStepRunner       StepRunner
	StateRmStepRunner         StepRunner
	RunStepRunner             CustomStepRunner
	EnvStepRunner             EnvStepRunner
	MultiEnvStepRunner        MultiEnvStepRunner
	PullApprovedChecker       runtime.PullApprovedChecker
	WorkingDir                WorkingDir
	Webhooks                  WebhooksSender
	WorkingDirLocker          WorkingDirLocker
	ProjectJobURLGenerator    jobs.ProjectJobURLGenerator
	CommandRequirementHandler CommandRequirementHandler
	CancellationTracker       CancellationTracker
	ApplyPlanValidator        ApplyPlanValidator
	PlanStore                 runtime.PlanStore
	// DurablePlans is set only with durable storage.
	DurablePlans *artifacts.PlanService
	// VarFileAllowlistChecker re-checks comment var-file arguments once the
	// repository is cloned, so that a committed symlink cannot point a
	// repository-relative path at a file outside the clone.
	VarFileAllowlistChecker *VarFileAllowlistChecker
	Execution               *ExecutionCoordinator
	Jobs                    *jobs.Service
}

// checkVarFilesResolved rejects comment var-file arguments that resolve, with
// symlinks in the cloned repository followed, to a file outside both the
// repository and the allowlist. The comment parser already checked the paths
// as written; this is the half of the check that needs the clone on disk.
func (p *DefaultProjectCommandRunner) checkVarFilesResolved(ctx command.ProjectContext, repoDir, projAbsPath string) error {
	if p.VarFileAllowlistChecker == nil || len(ctx.CommentArgs) == 0 {
		return nil
	}
	return p.VarFileAllowlistChecker.CheckResolved(repoDir, projAbsPath, ctx.CommentArgs)
}

func (p *DefaultProjectCommandRunner) workingDirLockMetadata(ctx command.ProjectContext) WorkingDirLockMetadata {
	if p.ProjectJobURLGenerator == nil {
		return WorkingDirLockMetadataForProject(ctx, "")
	}
	jobURL, err := p.ProjectJobURLGenerator.GenerateProjectJobURL(ctx)
	if err != nil {
		ctx.Log.Warn("generating project job URL: %v", err)
		jobURL = ""
	}
	return WorkingDirLockMetadataForProject(ctx, jobURL)
}

// Plan runs terraform plan for the project described by ctx.
func (p *DefaultProjectCommandRunner) Plan(ctx command.ProjectContext) command.ProjectCommandOutput {
	return p.withDurableJob(ctx, command.Plan, func(ctx command.ProjectContext) command.ProjectCommandOutput {
		planSuccess, failure, err := p.doPlan(ctx)
		return command.ProjectCommandOutput{
			PlanSuccess: planSuccess,
			Error:       err,
			Failure:     failure,
		}
	})
}

// PolicyCheck evaluates policies defined with Rego for the project described by ctx.
func (p *DefaultProjectCommandRunner) PolicyCheck(ctx command.ProjectContext) command.ProjectCommandOutput {
	return p.withDurableJob(ctx, command.PolicyCheck, func(ctx command.ProjectContext) command.ProjectCommandOutput {
		policySuccess, failure, err := p.doPolicyCheck(ctx)
		return command.ProjectCommandOutput{
			PolicyCheckResults: policySuccess,
			Error:              err,
			Failure:            failure,
		}
	})
}

// Apply runs terraform apply for the project described by ctx.
func (p *DefaultProjectCommandRunner) Apply(ctx command.ProjectContext) command.ProjectCommandOutput {
	return p.withDurableJob(ctx, command.Apply, func(ctx command.ProjectContext) command.ProjectCommandOutput {
		applyOut, applyURL, failure, err := p.doApply(ctx)
		return command.ProjectCommandOutput{
			Failure:         failure,
			Error:           err,
			ApplySuccess:    applyOut,
			ApplySuccessURL: applyURL,
		}
	})
}

func (p *DefaultProjectCommandRunner) ApprovePolicies(ctx command.ProjectContext) command.ProjectCommandOutput {
	return p.withDurableJob(ctx, command.ApprovePolicies, func(ctx command.ProjectContext) command.ProjectCommandOutput {
		approvedOut, failure, err := p.doApprovePolicies(ctx)
		return command.ProjectCommandOutput{
			Failure:            failure,
			Error:              err,
			PolicyCheckResults: approvedOut,
		}
	})
}

func (p *DefaultProjectCommandRunner) Version(ctx command.ProjectContext) command.ProjectCommandOutput {
	return p.withDurableJob(ctx, command.Version, func(ctx command.ProjectContext) command.ProjectCommandOutput {
		versionOut, failure, err := p.doVersion(ctx)
		return command.ProjectCommandOutput{
			Failure:        failure,
			Error:          err,
			VersionSuccess: versionOut,
		}
	})
}

// Import runs terraform import for the project described by ctx.
func (p *DefaultProjectCommandRunner) Import(ctx command.ProjectContext) command.ProjectCommandOutput {
	return p.withDurableJob(ctx, command.Import, func(ctx command.ProjectContext) command.ProjectCommandOutput {
		importSuccess, failure, err := p.doImport(ctx)
		return command.ProjectCommandOutput{
			ImportSuccess: importSuccess,
			Error:         err,
			Failure:       failure,
		}
	})
}

// StateRm runs terraform state rm for the project described by ctx.
func (p *DefaultProjectCommandRunner) StateRm(ctx command.ProjectContext) command.ProjectCommandOutput {
	return p.withDurableJob(ctx, command.State, func(ctx command.ProjectContext) command.ProjectCommandOutput {
		stateRmSuccess, failure, err := p.doStateRm(ctx)
		return command.ProjectCommandOutput{
			StateRmSuccess: stateRmSuccess,
			Error:          err,
			Failure:        failure,
		}
	})
}

func (p *DefaultProjectCommandRunner) doApprovePolicies(ctx command.ProjectContext) (*models.PolicyCheckResults, string, error) {
	// Acquire Atlantis lock for this repo/dir/workspace.
	lockAttempt, err := p.Locker.TryLock(ctx.Log, ctx.Pull, ctx.User, ctx.Workspace, models.NewProject(ctx.Pull.BaseRepo.FullName, ctx.RepoRelDir, ctx.ProjectName), ctx.RepoLocksMode == valid.RepoLocksOnPlanMode)
	if err != nil {
		return nil, "", fmt.Errorf("acquiring lock: %w", err)
	}
	if !lockAttempt.LockAcquired {
		return nil, lockAttempt.LockFailureReason, nil
	}
	ctx.Log.Debug("acquired lock for project")

	// Acquire internal lock for the directory we're going to operate in.
	unlockFn, err := p.WorkingDirLocker.TryLock(WorkingDirectoryRepoKey(ctx.Pull.BaseRepo), ctx.Pull.Num, ctx.Workspace, ctx.RepoRelDir, ctx.ProjectName, command.ApprovePolicies, p.workingDirLockMetadata(ctx))
	if err != nil {
		return nil, "", err
	}
	defer unlockFn()

	teams := []string{}

	policySetCfg := ctx.PolicySets

	// Only query the users team membership if any teams have been configured as owners on any policy set(s).
	if policySetCfg.HasTeamOwners() {
		// A convenient way to access vcsClient. Not sure if best way.
		userTeams, err := p.VcsClient.GetTeamNamesForUser(p.Logger, ctx.Pull.BaseRepo, ctx.User)
		if err != nil {
			ctx.Log.Err("unable to get team membership for user: %s", err)
			return nil, "", err
		}
		teams = append(teams, userTeams...)
	}
	isAdmin := policySetCfg.Owners.IsOwner(ctx.User.Username, teams)

	var failure string

	// Run over each policy set for the project and perform appropriate approval.
	var prjPolicySetResults []models.PolicySetResult
	var prjErr error
	allPassed := true
	for _, policySet := range policySetCfg.PolicySets {
		isOwner := policySet.Owners.IsOwner(ctx.User.Username, teams) || isAdmin
		prjPolicyStatus := ctx.ProjectPolicyStatus
		for i, policyStatus := range prjPolicyStatus {
			ignorePolicy := false
			if policySet.Name == policyStatus.PolicySetName {
				// Policy set either passed or has sufficient approvals. Move on.
				if policyStatus.Passed || (policyStatus.GetCurApprovals() >= policySet.ApproveCount) {
					if !ctx.ClearPolicyApproval {
						ignorePolicy = true
					}
				}
				// Set ignore flag if targeted policy does not match.
				if ctx.PolicySetTarget != "" && (ctx.PolicySetTarget != policySet.Name) {
					ignorePolicy = true
				}
				// Increment approval if user is owner.
				if isOwner && !ignorePolicy && (ctx.User.Username != ctx.Pull.Author || !policySet.PreventSelfApprove) {
					alreadyFullyApproved := policyStatus.OwnerHasFullyApproved(ctx.User.Username) && policyStatus.GetCurApprovals() < policySet.ApproveCount
					if alreadyFullyApproved {
						remaining := policySet.ApproveCount - policyStatus.GetCurApprovals()
						prjErr = errors.Join(prjErr, fmt.Errorf("policy set: already approved by %s; need %d more approval(s) from a different policy owner", ctx.User.Username, remaining))
					}
					if !alreadyFullyApproved {
						if !ctx.ClearPolicyApproval {
							prjPolicyStatus[i].Approvals = append(prjPolicyStatus[i].Approvals, models.PolicySetApproval{
								Approver: ctx.User.Username,
								Hashes:   policyStatus.Hashes,
							})
						} else {
							prjPolicyStatus[i].Approvals = []models.PolicySetApproval{}
						}
					}
					// User matches the author and prevent self approve is set to true
				} else if isOwner && !ignorePolicy && ctx.User.Username == ctx.Pull.Author && policySet.PreventSelfApprove {
					prjErr = errors.Join(prjErr, fmt.Errorf("policy set: %s the author of pr %s matches the command commenter user %s - please contact another policy owners to approve failing policies", policySet.Name, ctx.Pull.Author, ctx.User.Username))
					// User is not authorized to approve policy set.
				} else if !ignorePolicy {
					prjErr = errors.Join(prjErr, fmt.Errorf("policy set: %s user %s is not a policy owner - please contact policy owners to approve failing policies", policySet.Name, ctx.User.Username))
				}
				// Still bubble up this failure, even if policy set is not targeted.
				if !policyStatus.Passed && (prjPolicyStatus[i].GetCurApprovals() < policySet.ApproveCount) {
					allPassed = false
				}

				prjPolicySetResults = append(prjPolicySetResults, models.PolicySetResult{
					PolicySetName:    policySet.Name,
					Passed:           policyStatus.Passed,
					Approvals:        prjPolicyStatus[i].Approvals,
					ReqApprovalCount: policySet.ApproveCount,
					Hashes:           policyStatus.Hashes,
					PolicyItemRegex:  policySet.PolicyItemRegex,
				})
				break
			}
		}
	}
	if !allPassed {
		failure = `One or more policy sets require additional approval.`
	}
	return &models.PolicyCheckResults{
		LockURL:            p.LockURLGenerator.GenerateLockURL(lockAttempt.LockKey),
		PolicySetResults:   prjPolicySetResults,
		ApplyCmd:           ctx.ApplyCmd,
		RePlanCmd:          ctx.RePlanCmd,
		ApprovePoliciesCmd: ctx.ApprovePoliciesCmd,
	}, failure, prjErr
}

func (p *DefaultProjectCommandRunner) doPolicyCheck(ctx command.ProjectContext) (*models.PolicyCheckResults, string, error) {
	// Acquire Atlantis lock for this repo/dir/workspace.
	// This should already be acquired from the prior plan operation.
	// if for some reason an unlock happens between the plan and policy check step
	// we will attempt to capture the lock here but fail to get the working directory
	// at which point we will unlock again to preserve functionality
	// If we fail to capture the lock here (super unlikely) then we error out and the user is forced to replan
	lockAttempt, err := p.Locker.TryLock(ctx.Log, ctx.Pull, ctx.User, ctx.Workspace, models.NewProject(ctx.Pull.BaseRepo.FullName, ctx.RepoRelDir, ctx.ProjectName), ctx.RepoLocksMode == valid.RepoLocksOnPlanMode)

	if err != nil {
		return nil, "", fmt.Errorf("acquiring lock: %w", err)
	}
	if !lockAttempt.LockAcquired {
		return nil, lockAttempt.LockFailureReason, nil
	}
	ctx.Log.Debug("acquired lock for project.")

	// Acquire internal lock for the directory we're going to operate in.
	// We should refactor this to keep the lock for the duration of plan and policy check since as of now
	// there is a small gap where we don't have the lock and if we can't get this here, we should just unlock the PR.
	unlockFn, err := p.WorkingDirLocker.TryLock(WorkingDirectoryRepoKey(ctx.Pull.BaseRepo), ctx.Pull.Num, ctx.Workspace, ctx.RepoRelDir, ctx.ProjectName, command.PolicyCheck, p.workingDirLockMetadata(ctx))
	if err != nil {
		return nil, "", err
	}
	defer unlockFn()

	// we shouldn't attempt to clone this again. If changes occur to the pull request while the plan is happening
	// that shouldn't affect this particular operation.
	repoDir, err := p.WorkingDir.GetWorkingDir(ctx.Pull.BaseRepo, ctx.Pull, ctx.Workspace)
	if err != nil {

		// let's unlock here since something probably nuked our directory between the plan and policy check phase
		if unlockErr := lockAttempt.UnlockFn(); unlockErr != nil {
			ctx.Log.Err("error unlocking state after plan error: %v", unlockErr)
		}

		if os.IsNotExist(err) {
			return nil, "", errors.New("project has not been cloned–did you run plan?")
		}
		return nil, "", err
	}
	absPath := filepath.Join(repoDir, ctx.RepoRelDir)
	if err := checkProjectDir(ctx, repoDir, absPath); err != nil {

		// let's unlock here since something probably nuked our directory between the plan and policy check phase
		if unlockErr := lockAttempt.UnlockFn(); unlockErr != nil {
			ctx.Log.Err("error unlocking state after plan error: %v", unlockErr)
		}

		return nil, "", err
	}

	if p.DurablePlans != nil {
		ctx.ArtifactsDir = runtime.ArtifactDir(absPath, ctx.Workspace, ctx.ProjectName)
	}
	var failure string
	outputs, err := p.runSteps(ctx.Steps, ctx, absPath)
	var errs error
	if err != nil {
		for {
			err = errors.Unwrap(err)
			if err == nil {
				break
			}
			// Exclude errors for failed policies
			if !strings.Contains(err.Error(), "some policies failed") {
				errs = errors.Join(errs, err)
			}
		}

		if errs != nil {
			// Note: we are explicitly not unlocking the pr here since a failing policy check will require
			// approval
			return nil, "", errs
		}
	}

	// Separate output from custom run steps
	var index int
	var preConftestOutput []string
	var postConftestOutput []string
	// Initialize policySetResults as empty slice instead of nil to prevent
	// "unable to unmarshal conftest output" error when outputs array is empty
	policySetResults := []models.PolicySetResult{}

	inputPolicySets := ctx.PolicySets.PolicySets
	for index, output := range outputs {
		if !ctx.CustomPolicyCheck {
			err = json.Unmarshal([]byte(strings.Join([]string{output}, "\n")), &policySetResults)
			if err == nil {
				break
			}
			preConftestOutput = append(preConftestOutput, output)
		} else {
			// Using a policy tool other than Conftest, manually building result struct.
			// Excess outputs (no matching configured policy set) fall back to the
			// top-level policies block for both regex and approve count.
			policySetName := "Custom"
			policyItemRegex := ctx.PolicySets.PolicyItemRegex
			approveCount := ctx.PolicySets.ApproveCount
			if approveCount <= 0 {
				approveCount = 1
			}
			if index < len(inputPolicySets) {
				policySetName = inputPolicySets[index].Name
				policyItemRegex = inputPolicySets[index].PolicyItemRegex
				approveCount = inputPolicySets[index].ApproveCount
			}

			// Handle empty output: treat as failure since it likely indicates misconfiguration
			// Non-empty output: parse conftest-style output to determine pass/fail
			// Check for actual failures (> 0), not just the word "fail"
			var passed bool
			var policyOutput string
			if output == "" {
				passed = false
				policyOutput = "WARNING: Policy check produced no output. This may indicate a misconfiguration."
			} else {
				// Use regex to check for actual failures (> 0), not just the word "fail"
				// Matches patterns like "1 failure", "2 failures", "10 failures", or JSON "failures": [...]
				failureRegex := regexp.MustCompile(`([1-9][0-9]* failure|failures": \[)`)
				hasFailures := failureRegex.MatchString(output)
				// Also check for FAIL prefix (conftest error output)
				hasFailPrefix := strings.HasPrefix(strings.TrimSpace(output), "FAIL")
				passed = !hasFailures && !hasFailPrefix
				policyOutput = output
			}

			result, regexErr := models.NewPolicySetResult(
				policySetName,
				policyOutput,
				passed,
				approveCount,
				policyItemRegex,
			)
			if regexErr != nil {
				// RegexValidator runs at config-parse time so this is in
				// theory unreachable. Fail closed with a synthetic failing
				// result so the project surfaces the misconfiguration rather
				// than silently passing without this policy set.
				ctx.Log.Err("invalid policy_item_regex for policy set %q: %v", policySetName, regexErr)
				policySetResults = append(policySetResults, models.PolicySetResult{
					PolicySetName:    policySetName,
					PolicyOutput:     fmt.Sprintf("invalid policy_item_regex %q: %v", policyItemRegex, regexErr),
					ReqApprovalCount: approveCount,
					PolicyItemRegex:  policyItemRegex,
				})
				continue
			}
			policySetResults = append(policySetResults, *result)
		}
	}

	// Warn if custom policy check has mismatch between configured policy sets and outputs.
	// Note: With empty output preservation, this warning now only triggers when workflow steps
	// are completely missing, not when a step returns empty output.
	if ctx.CustomPolicyCheck {
		if len(policySetResults) < len(inputPolicySets) {
			ctx.Log.Warn("Configured %d policy sets but only received %d outputs. Policy sets without outputs: %v. Check your workflow configuration.",
				len(inputPolicySets),
				len(policySetResults),
				getMissingPolicySetNames(inputPolicySets, len(policySetResults)))
		} else if len(policySetResults) > len(inputPolicySets) {
			ctx.Log.Warn("Received %d outputs but only %d policy sets configured. Excess outputs will use 'Custom' as name.",
				len(policySetResults),
				len(inputPolicySets))
		}
	}

	// For policy sets with sticky approvals, see if we can carry over previous approvals.
	stickyPolicySetNames := make(map[string]bool)
	currentPolicyItemRegex := make(map[string]string, len(ctx.PolicySets.PolicySets))
	for _, ps := range ctx.PolicySets.PolicySets {
		currentPolicyItemRegex[ps.Name] = ps.PolicyItemRegex
		if ps.StickyApprovals {
			stickyPolicySetNames[ps.Name] = true
		}
	}
	resultByName := make(map[string]*models.PolicySetResult)
	for i := range policySetResults {
		resultByName[policySetResults[i].PolicySetName] = &policySetResults[i]
	}
	for _, status := range ctx.ProjectPolicyStatus {
		if !stickyPolicySetNames[status.PolicySetName] {
			continue
		}
		// Skip if the policy set is no longer in the current config; the
		// resultByName lookup below would also miss, but doing this explicitly
		// makes the intent unambiguous against empty-string regex values.
		currentRegex, inConfig := currentPolicyItemRegex[status.PolicySetName]
		if !inConfig {
			continue
		}
		// If policy_item_regex changed since approvals were stored, hashes are
		// not comparable; do not carry over.
		if status.PolicyItemRegex != "" && currentRegex != status.PolicyItemRegex {
			continue
		}
		result := resultByName[status.PolicySetName]
		if result == nil {
			continue
		}
		// Carry over all previous approvals; GetCurApprovals filters
		// stale ones at read time.
		result.Approvals = status.Approvals
	}

	// Check if we have any policy check results
	// For non-custom policy checks (conftest), empty results means JSON parsing failed
	// For custom policy checks, empty results when policy sets are configured means the check failed
	if len(policySetResults) == 0 {
		if !ctx.CustomPolicyCheck {
			// Conftest should have produced JSON output
			return nil, "", errors.New("unable to unmarshal conftest output")
		} else if len(inputPolicySets) > 0 {
			// Custom policy check with configured policy sets but no results - this is a failure
			return nil, "", errors.New("custom policy check produced no results despite configured policy sets")
		}
		// Custom policy check with no configured policy sets and no results - this is OK
	}

	// For custom policy checks, all outputs are mapped to policy sets, so there's no post-conftest output.
	// For non-custom (conftest) policy checks, capture any outputs after the JSON result.
	if len(outputs) > 0 && !ctx.CustomPolicyCheck {
		postConftestOutput = outputs[(index + 1):]
	}

	result := &models.PolicyCheckResults{
		LockURL:            p.LockURLGenerator.GenerateLockURL(lockAttempt.LockKey),
		PreConftestOutput:  strings.Join(preConftestOutput, "\n"),
		PostConftestOutput: strings.Join(postConftestOutput, "\n"),
		PolicySetResults:   policySetResults,
		RePlanCmd:          ctx.RePlanCmd,
		ApplyCmd:           ctx.ApplyCmd,
		ApprovePoliciesCmd: ctx.ApprovePoliciesCmd,
	}

	// Using this function instead of catching failed policy runs with errors, for cases when '--no-fail' is passed to conftest.
	// One reason to pass such an arg to conftest would be to prevent workflow termination so custom run scripts
	// can be run after the conftest step.
	// Only log outputs as errors if policies did not pass, otherwise log at debug level
	if !result.PolicyCleared() {
		ctx.Log.Err("%s", strings.Join(outputs, "\n"))
		failure = "Some policy sets did not pass."
	} else {
		ctx.Log.Debug("policy check outputs %s", strings.Join(outputs, "\n"))
	}

	return result, failure, nil
}

func (p *DefaultProjectCommandRunner) doPlan(ctx command.ProjectContext) (*models.PlanSuccess, string, error) {
	// Acquire Atlantis lock for this repo/dir/workspace.
	lockAttempt, err := p.Locker.TryLock(ctx.Log, ctx.Pull, ctx.User, ctx.Workspace, models.NewProject(ctx.Pull.BaseRepo.FullName, ctx.RepoRelDir, ctx.ProjectName), ctx.RepoLocksMode == valid.RepoLocksOnPlanMode)
	if err != nil {
		return nil, "", fmt.Errorf("acquiring lock: %w", err)
	}
	if !lockAttempt.LockAcquired {
		return nil, lockAttempt.LockFailureReason, nil
	}
	ctx.Log.Debug("acquired lock for project")

	// Acquire internal lock for the directory we're going to operate in.
	unlockFn, err := p.WorkingDirLocker.TryLock(WorkingDirectoryRepoKey(ctx.Pull.BaseRepo), ctx.Pull.Num, ctx.Workspace, ctx.RepoRelDir, ctx.ProjectName, command.Plan, p.workingDirLockMetadata(ctx))
	if err != nil {
		if unlockErr := lockAttempt.UnlockFn(); unlockErr != nil {
			ctx.Log.Err("error unlocking state after plan error: %v", unlockErr)
		}
		return nil, "", err
	}
	defer unlockFn()

	// Clone is idempotent so okay to run even if the repo was already cloned.
	repoDir, err := p.WorkingDir.Clone(ctx.Log, ctx.HeadRepo, ctx.Pull, ctx.Workspace)
	if err != nil {
		if unlockErr := lockAttempt.UnlockFn(); unlockErr != nil {
			ctx.Log.Err("error unlocking state after plan error: %v", unlockErr)
		}
		return nil, "", err
	}

	mergedAgain, err := p.WorkingDir.MergeAgain(ctx.Log, ctx.HeadRepo, ctx.Pull, ctx.Workspace)
	if err != nil {
		if unlockErr := lockAttempt.UnlockFn(); unlockErr != nil {
			ctx.Log.Err("error unlocking state after plan error: %v", unlockErr)
		}
		return nil, "", err
	}

	projAbsPath := filepath.Join(repoDir, ctx.RepoRelDir)
	if err := checkProjectDir(ctx, repoDir, projAbsPath); err != nil {
		if unlockErr := lockAttempt.UnlockFn(); unlockErr != nil {
			ctx.Log.Err("error unlocking state after plan error: %v", unlockErr)
		}
		return nil, "", err
	}
	durable := p.DurablePlans != nil
	if durable {
		ctx.ArtifactsDir = runtime.ArtifactDir(projAbsPath, ctx.Workspace, ctx.ProjectName)
		if err := p.discardProjectPlan(ctx); err != nil {
			if unlockErr := lockAttempt.UnlockFn(); unlockErr != nil {
				ctx.Log.Err("error unlocking state after plan error: %v", unlockErr)
			}
			return nil, "", fmt.Errorf("discarding previous plan: %w", err)
		}
	}

	if err := p.checkVarFilesResolved(ctx, repoDir, projAbsPath); err != nil {
		if unlockErr := lockAttempt.UnlockFn(); unlockErr != nil {
			ctx.Log.Err("error unlocking state after plan error: %v", unlockErr)
		}
		return nil, "", err
	}

	// Validate requirements after refreshing the merge checkout so project path
	// checks and plan execution use the same tree.
	failure, err := p.CommandRequirementHandler.ValidatePlanProject(repoDir, ctx)
	if failure != "" || err != nil {
		if !durable {
			if deleteErr := p.WorkingDir.DeletePlan(ctx.Log, ctx.Pull.BaseRepo, ctx.Pull, ctx.Workspace, ctx.RepoRelDir, ctx.ProjectName); deleteErr != nil {
				ctx.Log.Err("error deleting stale plan after plan validation failure: %v", deleteErr)
				return nil, failure, fmt.Errorf("deleting stale plan after plan validation failure: %w", deleteErr)
			}
		}
		if unlockErr := lockAttempt.UnlockFn(); unlockErr != nil {
			ctx.Log.Err("error unlocking state after plan error: %v", unlockErr)
		}
		return nil, failure, err
	}

	keepArtifacts := false
	if durable {
		if err := os.Mkdir(ctx.ArtifactsDir, 0700); err != nil {
			if unlockErr := lockAttempt.UnlockFn(); unlockErr != nil {
				ctx.Log.Err("error unlocking state after plan error: %v", unlockErr)
			}
			return nil, "", fmt.Errorf("creating plan artifact directory: %w", err)
		}
		defer func() {
			if !keepArtifacts {
				removeArtifactDir(ctx)
			}
		}()
	}
	// Read the merge parent under the same checkout lock as the plan.
	unlockGit := p.WorkingDir.GitReadLock(ctx.Pull.BaseRepo, ctx.Pull, ctx.Workspace)
	defer unlockGit()
	if durable && ctx.Pull.Num > 0 && workingDirUsesMergeCheckout(p.WorkingDir) {
		ctx.PlanBaseCommit, err = checkedOutCommit(repoDir, "HEAD^1")
		if err != nil {
			if unlockErr := lockAttempt.UnlockFn(); unlockErr != nil {
				ctx.Log.Err("error unlocking state after plan error: %v", unlockErr)
			}
			return nil, "", err
		}
	}
	outputs, err := p.runStepsLocked(ctx.Steps, ctx, projAbsPath)

	if err != nil {
		if unlockErr := lockAttempt.UnlockFn(); unlockErr != nil {
			ctx.Log.Err("error unlocking state after plan error: %v", unlockErr)
		}
		return nil, "", errorWithStepOutput(err, outputs)
	}

	planHash, err := planStagePlanHash(ctx, projAbsPath, durable)
	if err != nil {
		if unlockErr := lockAttempt.UnlockFn(); unlockErr != nil {
			ctx.Log.Err("error unlocking state after plan error: %v", unlockErr)
		}
		return nil, "", errorWithStepOutput(err, outputs)
	}

	// A workflow that writes no plan file still saves $ARTIFACTS_DIR and the
	// plan's base commit, so a bare apply finds the project.
	if durable {
		ctx.BuiltInPlan = hasAtlantisManagedPlanStep(ctx.Steps)
		err = p.DurablePlans.Save(ctx, runtime.GetPlanFilePath(ctx, projAbsPath), planHash)
		if err != nil {
			if unlockErr := lockAttempt.UnlockFn(); unlockErr != nil {
				ctx.Log.Err("error unlocking state after plan error: %v", unlockErr)
			}
			return nil, "", errorWithStepOutput(fmt.Errorf("saving completed plan: %w", err), outputs)
		}
	}

	// Policy check steps can write here even when no plan was saved.
	keepArtifacts = true
	return &models.PlanSuccess{
		LockURL:         p.LockURLGenerator.GenerateLockURL(lockAttempt.LockKey),
		TerraformOutput: strings.Join(outputs, "\n"),
		RePlanCmd:       ctx.RePlanCmd,
		ApplyCmd:        ctx.ApplyCmd,
		MergedAgain:     mergedAgain,
		PlanHash:        planHash,
	}, "", nil
}

// planStagePlanHash hashes the convention plan file the built-in plan step
// wrote so that apply can verify the file it is handed is the one produced
// here. The hash is recorded with the project's plan status. A plan stage
// without a built-in plan step manages its own plan file, so there is nothing
// for Atlantis to bind and the hash is empty. With durable storage, a plan
// such a stage writes to $PLANFILE is hashed so the database can record it,
// and the hash stays empty when it writes none.
func planStagePlanHash(ctx command.ProjectContext, absPath string, durable bool) (string, error) {
	builtInPlan := hasAtlantisManagedPlanStep(ctx.Steps)
	if !builtInPlan && !durable {
		return "", nil
	}
	planPath, err := safePlanFilePath(ctx, absPath)
	if err != nil {
		return "", err
	}
	planHash, err := hashFile(runtime.GetPlanFileDir(ctx, absPath), planPath)
	if err != nil {
		if os.IsNotExist(err) {
			if !builtInPlan {
				return "", nil
			}
			return "", fmt.Errorf("plan step did not write a plan file for dir %q workspace %q project %q", ctx.RepoRelDir, ctx.Workspace, ctx.ProjectName)
		}
		return "", fmt.Errorf("hashing plan file for dir %q workspace %q project %q: %w", ctx.RepoRelDir, ctx.Workspace, ctx.ProjectName, err)
	}
	return planHash, nil
}

func (p *DefaultProjectCommandRunner) doApply(ctx command.ProjectContext) (applyOut string, applyURL string, failure string, err error) {
	var remoteApplyRunURL string
	if validator, ok := p.ApplyPlanValidator.(ApplyCommandStartValidator); ok {
		if err := validator.ValidateCommandStartHead(ctx); err != nil {
			return "", "", "", err
		}
	}

	repoDir, err := p.WorkingDir.GetWorkingDir(ctx.Pull.BaseRepo, ctx.Pull, ctx.Workspace)
	if err != nil {
		if os.IsNotExist(err) {
			return "", "", "", errors.New("project has not been cloned–did you run plan?")
		}
		return "", "", "", err
	}
	absPath := filepath.Join(repoDir, ctx.RepoRelDir)
	if err := checkProjectDir(ctx, repoDir, absPath); err != nil {
		return "", "", "", err
	}
	if err := p.checkVarFilesResolved(ctx, repoDir, absPath); err != nil {
		return "", "", "", err
	}

	var artifact *artifacts.PlanArtifact
	durable := p.DurablePlans != nil
	if durable {
		ctx.ArtifactsDir = runtime.ArtifactDir(absPath, ctx.Workspace, ctx.ProjectName)
		project := models.NewProject(ctx.Pull.BaseRepo.FullName, ctx.RepoRelDir, ctx.ProjectName)
		artifact, err = p.DurablePlans.Records.PlanArtifact(ctx.Pull, project, ctx.Workspace)
		if err != nil {
			return "", "", "", err
		}
		if artifact != nil {
			ctx.PlanBaseCommit = artifact.BaseCommit
			ctx.BuiltInPlan = artifact.BuiltInPlan
		}
	}

	failure, err = p.CommandRequirementHandler.ValidateApplyProject(repoDir, ctx)
	if failure != "" || err != nil {
		return "", "", failure, err
	}

	failure, err = p.CommandRequirementHandler.ValidateProjectDependencies(ctx)
	if failure != "" || err != nil {
		return "", "", failure, err
	}

	// Acquire Atlantis lock for this repo/dir/workspace.
	lockAttempt, err := p.Locker.TryLock(ctx.Log, ctx.Pull, ctx.User, ctx.Workspace, models.NewProject(ctx.Pull.BaseRepo.FullName, ctx.RepoRelDir, ctx.ProjectName), ctx.RepoLocksMode == valid.RepoLocksOnApplyMode)
	if err != nil {
		return "", "", "", fmt.Errorf("acquiring lock: %w", err)
	}
	if !lockAttempt.LockAcquired {
		return "", "", lockAttempt.LockFailureReason, nil
	}
	ctx.Log.Debug("acquired lock for project")

	// Acquire internal lock for the directory we're going to operate in.
	unlockFn, err := p.WorkingDirLocker.TryLock(WorkingDirectoryRepoKey(ctx.Pull.BaseRepo), ctx.Pull.Num, ctx.Workspace, ctx.RepoRelDir, ctx.ProjectName, command.Apply, p.workingDirLockMetadata(ctx))
	if err != nil {
		return "", "", "", err
	}
	defer unlockFn()

	// Restore before validating the plan and before any custom apply steps.
	if err := p.ensurePlanLoaded(ctx, absPath, artifact); err != nil {
		return "", "", "", err
	}

	// A custom workflow can manage its own file or save one in the archive.
	managedPlanFile := requiresManagedPlanFileForApply(ctx) || (artifact != nil && artifact.PlanHash != "")
	defaultApplyPlanValidator, usingDefaultApplyPlanValidator := p.ApplyPlanValidator.(*DefaultApplyPlanValidator)
	if ctx.CommandName == command.Apply && (managedPlanFile || durable) && usingDefaultApplyPlanValidator {
		recordedHash, err := defaultApplyPlanValidator.RecordedPlanHash(ctx)
		if err != nil {
			return "", "", "", err
		}
		if durable && artifact == nil && recordedHash != "" {
			return "", "", "", errors.New("saved plan is missing; run `atlantis plan` again")
		}
		if recordedHash != "" {
			// The plan step recorded this hash when it wrote the file. Bind
			// the apply step to it rather than to whatever is on disk now, so
			// a file replaced after planning fails the apply step's final
			// check as well as the validation below.
			ctx.ExpectedPlanHash = recordedHash
		} else if !durable {
			planPath, err := safePlanFilePath(ctx, absPath)
			if err != nil {
				return "", "", "", err
			}
			planHash, err := hashFile(runtime.GetPlanFileDir(ctx, absPath), planPath)
			if err != nil {
				if !os.IsNotExist(err) {
					return "", "", "", fmt.Errorf("hashing plan file for dir %q workspace %q project %q: %w", ctx.RepoRelDir, ctx.Workspace, ctx.ProjectName, err)
				}
			} else {
				// No hash was recorded at plan time (status written by an
				// older version, or a custom plan stage). Overwrite builder
				// hash. Load may have replaced leftover disk.
				ctx.ExpectedPlanHash = planHash
			}
		}
	}

	if p.ApplyPlanValidator != nil {
		if managedPlanFile {
			if err := p.discardRejectedPlan(ctx, p.ApplyPlanValidator.ValidateProjectPlan(ctx, absPath)); err != nil {
				return "", "", "", err
			}
		} else if err := p.ApplyPlanValidator.ValidateProjectPlanStatus(ctx); err != nil {
			return "", "", "", err
		}
	}

	if err := ValidateNonPRAPIRefUnchanged(ctx, repoDir); err != nil {
		return "", "", "", err
	}

	if _, ok := p.ApplyStepRunner.(*runtime.ApplyStepRunner); ok {
		ctx.RemoteApplyRunURL = &remoteApplyRunURL
	}
	outputs, err := p.runSteps(ctx.Steps, ctx, absPath)
	if err == nil {
		err = ValidateNonPRAPIRefUnchanged(ctx, repoDir)
	}
	if err == nil {
		if validator, ok := p.ApplyPlanValidator.(ApplyCommandStartValidator); ok {
			err = validator.ValidateCommandStartHead(ctx)
		}
	}

	if !ctx.SuppressApplyWebhooks && p.Webhooks != nil {
		p.Webhooks.Send(ctx.Log, webhooks.ApplyResult{ // nolint: errcheck
			Workspace:   ctx.Workspace,
			User:        ctx.User,
			Repo:        ctx.Pull.BaseRepo,
			Success:     err == nil,
			Pull:        ctx.Pull,
			Directory:   ctx.RepoRelDir,
			ProjectName: ctx.ProjectName,
		})
	}

	if err != nil {
		return "", remoteApplyRunURL, "", errorWithStepOutput(err, outputs)
	}

	if durable {
		if err := p.discardProjectPlan(ctx); err != nil {
			ctx.Log.Warn("discarding applied plan: %s", err)
		}
	}
	return strings.Join(outputs, "\n"), remoteApplyRunURL, "", nil
}

func (p *DefaultProjectCommandRunner) Output(ctx command.ProjectContext) command.ProjectCommandOutput {
	output, failure, err := p.runInspectionWorkflow(ctx, command.Output)
	if err != nil || failure != "" {
		return command.ProjectCommandOutput{Error: err, Failure: failure}
	}
	return command.ProjectCommandOutput{OutputSuccess: &models.OutputSuccess{Output: output}}
}

func (p *DefaultProjectCommandRunner) StateList(ctx command.ProjectContext) command.ProjectCommandOutput {
	output, failure, err := p.runInspectionWorkflow(ctx, command.StateList)
	if err != nil || failure != "" {
		return command.ProjectCommandOutput{Error: err, Failure: failure}
	}
	return command.ProjectCommandOutput{StateListSuccess: &models.StateListSuccess{Output: output}}
}

func (p *DefaultProjectCommandRunner) StateShow(ctx command.ProjectContext) command.ProjectCommandOutput {
	output, failure, err := p.runInspectionWorkflow(ctx, command.StateShow)
	if err != nil || failure != "" {
		return command.ProjectCommandOutput{Error: err, Failure: failure}
	}
	return command.ProjectCommandOutput{StateShowSuccess: &models.StateShowSuccess{Output: output}}
}

func (p *DefaultProjectCommandRunner) runInspectionWorkflow(ctx command.ProjectContext, name command.Name) (string, string, error) {
	unlock, err := p.WorkingDirLocker.TryLockCheckout(WorkingDirectoryRepoKey(ctx.Pull.BaseRepo), ctx.Pull.Num, ctx.Workspace, name, p.workingDirLockMetadata(ctx))
	if err != nil {
		return "", "", err
	}
	defer unlock()
	repoDir, err := p.WorkingDir.Clone(ctx.Log, ctx.HeadRepo, ctx.Pull, ctx.Workspace)
	if err != nil {
		return "", "", err
	}
	absPath := filepath.Join(repoDir, ctx.RepoRelDir)
	if err := checkProjectDir(ctx, repoDir, absPath); err != nil {
		return "", "", err
	}
	failure, err := p.CommandRequirementHandler.ValidatePlanProject(repoDir, ctx)
	if err != nil || failure != "" {
		return "", failure, err
	}
	outputs, err := p.runSteps(ctx.Steps, ctx, absPath)
	if err != nil {
		return "", "", errorWithStepOutput(err, outputs)
	}
	return strings.Join(outputs, "\n"), "", nil
}

func (p *DefaultProjectCommandRunner) doVersion(ctx command.ProjectContext) (versionOut string, failure string, err error) {
	repoDir, err := p.WorkingDir.GetWorkingDir(ctx.Pull.BaseRepo, ctx.Pull, ctx.Workspace)
	if err != nil {
		if os.IsNotExist(err) {
			return "", "", errors.New("project has not been cloned–did you run plan?")
		}
		return "", "", err
	}
	absPath := filepath.Join(repoDir, ctx.RepoRelDir)
	if err := checkProjectDir(ctx, repoDir, absPath); err != nil {
		return "", "", err
	}

	// Acquire internal lock for the directory we're going to operate in.
	unlockFn, err := p.WorkingDirLocker.TryLock(WorkingDirectoryRepoKey(ctx.Pull.BaseRepo), ctx.Pull.Num, ctx.Workspace, ctx.RepoRelDir, ctx.ProjectName, command.Version, p.workingDirLockMetadata(ctx))
	if err != nil {
		return "", "", err
	}
	defer unlockFn()

	outputs, err := p.runSteps(ctx.Steps, ctx, absPath)
	if err != nil {
		return "", "", fmt.Errorf("%s\n%s", err, strings.Join(outputs, "\n"))
	}

	return strings.Join(outputs, "\n"), "", nil
}

func (p *DefaultProjectCommandRunner) doImport(ctx command.ProjectContext) (out *models.ImportSuccess, failure string, err error) {
	// Clone is idempotent so okay to run even if the repo was already cloned.
	repoDir, cloneErr := p.WorkingDir.Clone(ctx.Log, ctx.HeadRepo, ctx.Pull, ctx.Workspace)
	if cloneErr != nil {
		return nil, "", cloneErr
	}
	projAbsPath := filepath.Join(repoDir, ctx.RepoRelDir)
	if err = checkProjectDir(ctx, repoDir, projAbsPath); err != nil {
		return nil, "", err
	}
	if err := p.checkVarFilesResolved(ctx, repoDir, projAbsPath); err != nil {
		return nil, "", err
	}

	failure, err = p.CommandRequirementHandler.ValidateImportProject(repoDir, ctx)
	if failure != "" || err != nil {
		return nil, failure, err
	}

	// Acquire Atlantis lock for this repo/dir/workspace.
	lockAttempt, err := p.Locker.TryLock(ctx.Log, ctx.Pull, ctx.User, ctx.Workspace, models.NewProject(ctx.Pull.BaseRepo.FullName, ctx.RepoRelDir, ctx.ProjectName), ctx.RepoLocksMode != valid.RepoLocksDisabledMode)
	if err != nil {
		return nil, "", fmt.Errorf("acquiring lock: %w", err)
	}
	if !lockAttempt.LockAcquired {
		return nil, lockAttempt.LockFailureReason, nil
	}
	ctx.Log.Debug("acquired lock for project")

	// Acquire internal lock for the directory we're going to operate in.
	unlockFn, err := p.WorkingDirLocker.TryLock(WorkingDirectoryRepoKey(ctx.Pull.BaseRepo), ctx.Pull.Num, ctx.Workspace, ctx.RepoRelDir, ctx.ProjectName, command.Import, p.workingDirLockMetadata(ctx))
	if err != nil {
		return nil, "", err
	}
	defer unlockFn()

	outputs, err := p.runSteps(ctx.Steps, ctx, projAbsPath)
	if err != nil {
		return nil, "", fmt.Errorf("%s\n%s", err, strings.Join(outputs, "\n"))
	}

	p.discardStateChangePlan(ctx, projAbsPath)
	// after import, re-plan command is required without import args
	rePlanCmd := strings.TrimSpace(strings.Split(ctx.RePlanCmd, "--")[0])
	return &models.ImportSuccess{
		Output:    strings.Join(outputs, "\n"),
		RePlanCmd: rePlanCmd,
	}, "", nil
}

func (p *DefaultProjectCommandRunner) doStateRm(ctx command.ProjectContext) (out *models.StateRmSuccess, failure string, err error) {
	// Clone is idempotent so okay to run even if the repo was already cloned.
	repoDir, cloneErr := p.WorkingDir.Clone(ctx.Log, ctx.HeadRepo, ctx.Pull, ctx.Workspace)
	if cloneErr != nil {
		return nil, "", cloneErr
	}
	projAbsPath := filepath.Join(repoDir, ctx.RepoRelDir)
	if err = checkProjectDir(ctx, repoDir, projAbsPath); err != nil {
		return nil, "", err
	}

	failure, err = p.CommandRequirementHandler.ValidateStateRmProject(repoDir, ctx)
	if failure != "" || err != nil {
		return nil, failure, err
	}
	if err := p.checkVarFilesResolved(ctx, repoDir, projAbsPath); err != nil {
		return nil, "", err
	}

	// Acquire Atlantis lock for this repo/dir/workspace.
	lockAttempt, err := p.Locker.TryLock(ctx.Log, ctx.Pull, ctx.User, ctx.Workspace, models.NewProject(ctx.Pull.BaseRepo.FullName, ctx.RepoRelDir, ctx.ProjectName), ctx.RepoLocksMode != valid.RepoLocksDisabledMode)
	if err != nil {
		return nil, "", fmt.Errorf("acquiring lock: %w", err)
	}
	if !lockAttempt.LockAcquired {
		return nil, lockAttempt.LockFailureReason, nil
	}
	ctx.Log.Debug("acquired lock for project")

	// Acquire internal lock for the directory we're going to operate in.
	unlockFn, err := p.WorkingDirLocker.TryLock(WorkingDirectoryRepoKey(ctx.Pull.BaseRepo), ctx.Pull.Num, ctx.Workspace, ctx.RepoRelDir, ctx.ProjectName, command.State, p.workingDirLockMetadata(ctx))
	if err != nil {
		return nil, "", err
	}
	defer unlockFn()

	outputs, err := p.runSteps(ctx.Steps, ctx, projAbsPath)
	if err != nil {
		return nil, "", fmt.Errorf("%s\n%s", err, strings.Join(outputs, "\n"))
	}

	p.discardStateChangePlan(ctx, projAbsPath)
	// after state rm, re-plan command is required without state rm args
	rePlanCmd := strings.TrimSpace(strings.Split(ctx.RePlanCmd, "--")[0])
	return &models.StateRmSuccess{
		Output:    strings.Join(outputs, "\n"),
		RePlanCmd: rePlanCmd,
	}, "", nil
}

func (p *DefaultProjectCommandRunner) discardStateChangePlan(ctx command.ProjectContext, project string) {
	if p.DurablePlans == nil {
		return
	}
	ctx.ArtifactsDir = runtime.ArtifactDir(project, ctx.Workspace, ctx.ProjectName)
	if err := p.discardProjectPlan(ctx); err != nil {
		ctx.Log.Warn("discarding saved plan after state change: %s", err)
	}
}

func (p *DefaultProjectCommandRunner) discardProjectPlan(ctx command.ProjectContext) error {
	if err := p.DurablePlans.Discard(ctx); err != nil {
		return err
	}
	return removeAllSubPath(filepath.Dir(ctx.ArtifactsDir), ctx.ArtifactsDir)
}

func removeArtifactDir(ctx command.ProjectContext) {
	if err := removeAllSubPath(filepath.Dir(ctx.ArtifactsDir), ctx.ArtifactsDir); err != nil {
		ctx.Log.Warn("removing plan artifact directory: %s", err)
	}
}

func (p *DefaultProjectCommandRunner) discardRejectedPlan(ctx command.ProjectContext, err error) error {
	if p.DurablePlans != nil {
		if _, discarded := errors.AsType[planRejectionError](err); discarded {
			if deleteErr := p.discardProjectPlan(ctx); deleteErr != nil {
				return errors.Join(err, fmt.Errorf("discarding rejected saved plan: %w", deleteErr))
			}
		}
	}
	return err
}

// Restore once so the final validation catches changes made by apply steps.
func (p *DefaultProjectCommandRunner) ensurePlanLoaded(ctx command.ProjectContext, absPath string, artifact *artifacts.PlanArtifact) error {
	store := p.PlanStore
	if store == nil {
		store = &runtime.LocalPlanStore{}
	}
	planPath, err := safePlanFilePath(ctx, absPath)
	if err != nil {
		return err
	}
	if ctx.ArtifactsDir != "" {
		return artifacts.RestorePlan(ctx, artifact, planPath)
	}
	if err := store.Load(ctx, planPath); err != nil {
		return fmt.Errorf("loading plan: %w", err)
	}
	return nil
}

func (p *DefaultProjectCommandRunner) runSteps(steps []valid.Step, ctx command.ProjectContext, absPath string) ([]string, error) {
	// Hold a read lock for the whole step run so clone/reset/merge cannot run in this dir until we're done.
	unlock := p.WorkingDir.GitReadLock(ctx.Pull.BaseRepo, ctx.Pull, ctx.Workspace)
	defer unlock()
	return p.runStepsLocked(steps, ctx, absPath)
}

func (p *DefaultProjectCommandRunner) runStepsLocked(steps []valid.Step, ctx command.ProjectContext, absPath string) ([]string, error) {
	var outputs []string
	envs := make(map[string]string)
	for _, step := range steps {
		if p.Execution != nil {
			if err := p.Execution.Store.CheckClaim(ctx.Pull); err != nil {
				return outputs, err
			}
		}
		var out string
		var err error
		switch step.StepName {
		case "init":
			out, err = p.InitStepRunner.Run(ctx, step.ExtraArgs, absPath, envs)
		case "plan":
			out, err = p.PlanStepRunner.Run(ctx, step.ExtraArgs, absPath, envs)
		case "show":
			_, err = p.ShowStepRunner.Run(ctx, step.ExtraArgs, absPath, envs)
		case "policy_check":
			out, err = p.PolicyCheckStepRunner.Run(ctx, step.ExtraArgs, absPath, envs)
		case "apply":
			if err = ValidateNonPRAPIRefUnchanged(ctx, absPath); err != nil {
				return outputs, err
			}
			if ctx.CommandName == command.Apply && p.ApplyPlanValidator != nil {
				if err = p.discardRejectedPlan(ctx, p.ApplyPlanValidator.ValidateProjectPlan(ctx, absPath)); err != nil {
					return outputs, err
				}
			}
			out, err = p.ApplyStepRunner.Run(ctx, step.ExtraArgs, absPath, envs)
		case "version":
			out, err = p.VersionStepRunner.Run(ctx, step.ExtraArgs, absPath, envs)
		case "import":
			out, err = p.ImportStepRunner.Run(ctx, step.ExtraArgs, absPath, envs)
		case "output":
			out, err = p.OutputStepRunner.Run(ctx, step.ExtraArgs, absPath, envs)
		case "state_list":
			out, err = p.StateListStepRunner.Run(ctx, step.ExtraArgs, absPath, envs)
		case "state_show":
			out, err = p.StateShowStepRunner.Run(ctx, step.ExtraArgs, absPath, envs)
		case "state_rm":
			out, err = p.StateRmStepRunner.Run(ctx, step.ExtraArgs, absPath, envs)
		case "run":
			out, err = p.RunStepRunner.Run(ctx, step.RunShell, step.RunCommand, absPath, envs, !ctx.SuppressJobOutput, step.Output, step.FilterRegexes)
		case "env":
			out, err = p.EnvStepRunner.Run(ctx, step.RunShell, step.RunCommand, step.EnvVarValue, absPath, envs)
			envs[step.EnvVarName] = out
			// We reset out to the empty string because we don't want it to
			// be printed to the PR, it's solely to set the environment variable.
			out = ""
		case "multienv":
			out, err = p.MultiEnvStepRunner.Run(ctx, step.RunShell, step.RunCommand, absPath, envs, step.Output)
		}

		// Keep all policy_check outputs for custom policy checks to maintain positional alignment with policy sets
		// Empty outputs are still appended to prevent index mismatches
		if out != "" || (step.StepName == "policy_check" && ctx.CustomPolicyCheck) {
			outputs = append(outputs, out)
		}
		if err != nil {
			return outputs, err
		}
		if p.DurablePlans != nil {
			switch step.StepName {
			case "apply", "import", "state_rm":
				// The plan is used or stale now, even if a later step fails.
				if err := p.DurablePlans.Discard(ctx); err != nil {
					ctx.Log.Warn("discarding saved plan after %s: %s", step.StepName, err)
				}
			}
		}
	}
	return outputs, nil
}

// getMissingPolicySetNames returns the names of policy sets that don't have corresponding outputs
func getMissingPolicySetNames(policySets []valid.PolicySet, receivedCount int) []string {
	var missing []string
	for i := receivedCount; i < len(policySets); i++ {
		missing = append(missing, policySets[i].Name)
	}
	return missing
}

// requiresManagedPlanFileForApply reports whether this apply must consume the
// Atlantis convention plan artifact. It fails closed: the steps being executed
// are authoritative, so a context that never had
// RequiresAtlantisManagedPlanFile populated still validates the plan file when a
// built-in apply step will read it.
func requiresManagedPlanFileForApply(ctx command.ProjectContext) bool {
	return ctx.RequiresAtlantisManagedPlanFile || hasAtlantisManagedApplyStep(ctx.Steps)
}

func (p *ProjectOutputWrapper) PublishDeferredPlanStatuses(projectCmds []command.ProjectContext, result command.Result, status models.CommitStatus) {
	for _, res := range result.ProjectResults {
		if res.Command != command.Plan || res.PlanSuccess == nil || res.Error != nil || res.Failure != "" {
			continue
		}
		for _, ctx := range projectCmds {
			if ctx.CommandName != command.Plan || ctx.RepoRelDir != res.RepoRelDir || ctx.Workspace != res.Workspace || ctx.ProjectName != res.ProjectName || ctx.SuppressVCSStatus {
				continue
			}
			output := res.ProjectCommandOutput
			if result.Error != nil {
				output = command.ProjectCommandOutput{Error: result.Error}
			}
			if err := p.JobURLSetter.SetJobURLWithStatus(ctx, command.Plan, status, &output); err != nil {
				ctx.Log.Err("updating project PR status: %s", err)
			}
			break
		}
	}
}

func (p *DefaultProjectCommandRunner) withDurableJob(ctx command.ProjectContext, name command.Name, execute func(command.ProjectContext) command.ProjectCommandOutput) (result command.ProjectCommandOutput) {
	if p.Jobs == nil {
		return execute(ctx)
	}
	ctx.CommandName = name
	if ctx.JobID == "" {
		ctx.JobID = uuid.NewString()
	}
	if err := p.Jobs.Begin(ctx); err != nil {
		return command.ProjectCommandOutput{Error: fmt.Errorf("starting durable job: %w", err)}
	}
	defer func() {
		result.JobID = ctx.JobID
		crashed := recover()
		if crashed != nil {
			result.Error = fmt.Errorf("command panicked: %v", crashed)
		}
		if !ctx.SuppressJobOutput {
			// Finish returns any failed write.
			streamFailureToJob(result, func(banner string) { _ = p.Jobs.AppendLog(ctx.JobID, banner) })
		}
		if err := p.Jobs.Finish(ctx, result); err != nil {
			result.Error = errors.Join(result.Error, fmt.Errorf("finishing durable job %s: %w", ctx.JobID, err))
		}
		if crashed != nil {
			panic(crashed)
		}
	}()
	return execute(ctx)
}
