// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package events

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	tally "github.com/uber-go/tally/v4"

	"github.com/runatlantis/atlantis/server/core/config/raw"
	"github.com/runatlantis/atlantis/server/core/config/valid"
	"github.com/runatlantis/atlantis/server/core/planstore"
	"github.com/runatlantis/atlantis/server/core/runtime"
	"github.com/runatlantis/atlantis/server/core/terraform/tfclient"
	"github.com/runatlantis/atlantis/server/logging"
	"github.com/runatlantis/atlantis/server/metrics"
	"github.com/runatlantis/atlantis/server/utils"

	"github.com/runatlantis/atlantis/server/core/artifacts"
	"github.com/runatlantis/atlantis/server/core/config"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/events/vcs"
)

// ErrTeamAllowlistDenied indicates project selection was denied by team allowlist rules.
var ErrTeamAllowlistDenied = errors.New("team allowlist denied command")

const (
	// DefaultRepoRelDir is the default directory we run commands in, relative
	// to the root of the repo.
	DefaultRepoRelDir = "."
	// DefaultWorkspace is the default Terraform workspace we run commands in.
	// This is also Terraform's default workspace.
	DefaultWorkspace = "default"
	// DefaultDeleteSourceBranchOnMerge being false is the default setting whether or not to remove a source branch on merge
	DefaultDeleteSourceBranchOnMerge = false
	// DefaultAbortOnExecutionOrderFail being false is the default setting for abort on execution group failures
	DefaultAbortOnExecutionOrderFail = false
)

var ErrIgnoredTargetedDir = errors.New("targeted dir ignored by autodiscover.ignore_paths")

func IsIgnoredTargetedDir(err error) bool {
	return errors.Is(err, ErrIgnoredTargetedDir)
}

func MarkCommandSkippedIfIgnoredTargetedDir(ctx *command.Context, commandName command.Name, err error) bool {
	if !IsIgnoredTargetedDir(err) {
		return false
	}
	ctx.Log.Debug("ignoring targeted %s because the directory matches autodiscover.ignore_paths", commandName.String())
	ctx.CommandSkipped = true
	return true
}

func MarkCommandSkippedIfIgnoredTarget(ctx *command.Context, commandName command.Name, cmd *CommentCommand, ignorer ProjectTargetedDirIgnorer) bool {
	if cmd.ProjectName != "" || cmd.RepoRelDir == "" || !ignorer.ShouldIgnoreTargetedDir(ctx, cmd) {
		return false
	}
	ctx.Log.Debug("ignoring targeted %s because the directory matches autodiscover.ignore_paths", commandName.String())
	ctx.CommandSkipped = true
	return true
}

func NewInstrumentedProjectCommandBuilder(
	logger logging.SimpleLogging,
	policyChecksSupported bool,
	parserValidator *config.ParserValidator,
	projectFinder ProjectFinder,
	vcsClient vcs.Client,
	workingDir WorkingDir,
	workingDirLocker WorkingDirLocker,
	globalCfg valid.GlobalCfg,
	pendingPlanFinder *DefaultPendingPlanFinder,
	commentBuilder CommentBuilder,
	skipCloneNoChanges bool,
	EnableRegExpCmd bool,
	EnableAutoMerge bool,
	EnableParallelPlan bool,
	EnableParallelApply bool,
	AutoDetectModuleFiles string,
	AutoplanFileList string,
	RestrictFileList bool,
	DefaultTFDistribution string,
	SilenceNoProjects bool,
	IncludeGitUntrackedFiles bool,
	AutoDiscoverMode string,
	scope tally.Scope,
	terraformClient tfclient.Client,
	planStore runtime.PlanStore,
	durablePlans *artifacts.PlanService,
	localSharePlanDir string,
) *InstrumentedProjectCommandBuilder {
	scope = scope.SubScope("builder")

	for _, m := range []string{metrics.ExecutionSuccessMetric, metrics.ExecutionErrorMetric} {
		metrics.InitCounter(scope, m)
	}

	builder := NewProjectCommandBuilder(
		policyChecksSupported,
		parserValidator,
		projectFinder,
		vcsClient,
		workingDir,
		workingDirLocker,
		globalCfg,
		pendingPlanFinder,
		commentBuilder,
		skipCloneNoChanges,
		EnableRegExpCmd,
		EnableAutoMerge,
		EnableParallelPlan,
		EnableParallelApply,
		AutoDetectModuleFiles,
		AutoplanFileList,
		RestrictFileList,
		DefaultTFDistribution,
		SilenceNoProjects,
		IncludeGitUntrackedFiles,
		AutoDiscoverMode,
		scope,
		terraformClient,
		planStore,
	)
	builder.DurablePlans = durablePlans
	builder.LocalSharePlanDir = localSharePlanDir

	return &InstrumentedProjectCommandBuilder{
		ProjectCommandBuilder: builder,
		Logger:                logger,
		scope:                 scope,
	}
}

func NewProjectCommandBuilder(
	policyChecksSupported bool,
	parserValidator *config.ParserValidator,
	projectFinder ProjectFinder,
	vcsClient vcs.Client,
	workingDir WorkingDir,
	workingDirLocker WorkingDirLocker,
	globalCfg valid.GlobalCfg,
	pendingPlanFinder *DefaultPendingPlanFinder,
	commentBuilder CommentBuilder,
	skipCloneNoChanges bool,
	EnableRegExpCmd bool,
	EnableAutoMerge bool,
	EnableParallelPlan bool,
	EnableParallelApply bool,
	AutoDetectModuleFiles string,
	AutoplanFileList string,
	RestrictFileList bool,
	DefaultTFDistribution string,
	SilenceNoProjects bool,
	IncludeGitUntrackedFiles bool,
	AutoDiscoverMode string,
	scope tally.Scope,
	terraformClient tfclient.Client,
	planStore runtime.PlanStore,
) *DefaultProjectCommandBuilder {
	return &DefaultProjectCommandBuilder{
		ParserValidator:          parserValidator,
		ProjectFinder:            projectFinder,
		VCSClient:                vcsClient,
		WorkingDir:               workingDir,
		WorkingDirLocker:         workingDirLocker,
		GlobalCfg:                globalCfg,
		PendingPlanFinder:        pendingPlanFinder,
		PlanStore:                planStore,
		SkipCloneNoChanges:       skipCloneNoChanges,
		EnableRegExpCmd:          EnableRegExpCmd,
		EnableAutoMerge:          EnableAutoMerge,
		EnableParallelPlan:       EnableParallelPlan,
		EnableParallelApply:      EnableParallelApply,
		AutoDetectModuleFiles:    AutoDetectModuleFiles,
		AutoplanFileList:         AutoplanFileList,
		RestrictFileList:         RestrictFileList,
		DefaultTFDistribution:    DefaultTFDistribution,
		SilenceNoProjects:        SilenceNoProjects,
		IncludeGitUntrackedFiles: IncludeGitUntrackedFiles,
		AutoDiscoverMode:         AutoDiscoverMode,
		ProjectCommandContextBuilder: NewProjectCommandContextBuilder(
			policyChecksSupported,
			commentBuilder,
			scope,
		),
		TerraformExecutor: terraformClient,
	}
}

type ProjectPlanCommandBuilder interface {
	ProjectTargetedDirIgnorer
	// BuildAutoplanCommands builds project commands that will run plan on
	// the projects determined to be modified.
	BuildAutoplanCommands(ctx *command.Context) ([]command.ProjectContext, error)
	// BuildPlanCommands builds project plan commands for this ctx and comment. If
	// comment doesn't specify one project then there may be multiple commands
	// to be run.
	BuildPlanCommands(ctx *command.Context, comment *CommentCommand) ([]command.ProjectContext, error)
}

type ProjectApplyCommandBuilder interface {
	ProjectTargetedDirIgnorer
	// BuildApplyCommands builds project Apply commands for this ctx and comment. If
	// comment doesn't specify one project then there may be multiple commands
	// to be run.
	BuildApplyCommands(ctx *command.Context, comment *CommentCommand) ([]command.ProjectContext, error)
	// CheckAutomergeCoverage returns nil only if every affected project with autoplan enabled has applied.
	CheckAutomergeCoverage(ctx *command.Context, status models.PullStatus) error
}

type ProjectApprovePoliciesCommandBuilder interface {
	ProjectTargetedDirIgnorer
	// BuildApprovePoliciesCommands builds project PolicyCheck commands for this ctx and comment.
	BuildApprovePoliciesCommands(ctx *command.Context, comment *CommentCommand) ([]command.ProjectContext, error)
}

type ProjectVersionCommandBuilder interface {
	ProjectTargetedDirIgnorer
	// BuildVersionCommands builds project Version commands for this ctx and comment. If
	// comment doesn't specify one project then there may be multiple commands
	// to be run.
	BuildVersionCommands(ctx *command.Context, comment *CommentCommand) ([]command.ProjectContext, error)
}

type ProjectImportCommandBuilder interface {
	ProjectTargetedDirIgnorer
	// BuildImportCommands builds project Import commands for this ctx and comment. If
	// comment doesn't specify one project then there may be multiple commands
	// to be run.
	BuildImportCommands(ctx *command.Context, comment *CommentCommand) ([]command.ProjectContext, error)
}

type ProjectStateCommandBuilder interface {
	ProjectTargetedDirIgnorer
	// BuildStateRmCommands builds project state rm commands for this ctx and comment. If
	// comment doesn't specify one project then there may be multiple commands
	// to be run.
	BuildStateRmCommands(ctx *command.Context, comment *CommentCommand) ([]command.ProjectContext, error)
}

type ProjectTargetedDirIgnorer interface {
	ShouldIgnoreTargetedDir(ctx *command.Context, comment *CommentCommand) bool
}

//go:generate go tool pegomock generate github.com/runatlantis/atlantis/server/events --package mocks -o mocks/mock_project_command_builder.go ProjectCommandBuilder

type ProjectOutputCommandBuilder interface {
	ProjectTargetedDirIgnorer
	BuildOutputCommands(ctx *command.Context, comment *CommentCommand) ([]command.ProjectContext, error)
}

type ProjectStateListCommandBuilder interface {
	ProjectTargetedDirIgnorer
	BuildStateListCommands(ctx *command.Context, comment *CommentCommand) ([]command.ProjectContext, error)
}

type ProjectStateShowCommandBuilder interface {
	ProjectTargetedDirIgnorer
	BuildStateShowCommands(ctx *command.Context, comment *CommentCommand) ([]command.ProjectContext, error)
}

// ProjectCommandBuilder builds commands that run on individual projects.
type ProjectCommandBuilder interface {
	ProjectOutputCommandBuilder
	ProjectStateListCommandBuilder
	ProjectStateShowCommandBuilder
	ProjectPlanCommandBuilder
	ProjectApplyCommandBuilder
	ProjectApprovePoliciesCommandBuilder
	ProjectVersionCommandBuilder
	ProjectImportCommandBuilder
	ProjectStateCommandBuilder
}

// DefaultProjectCommandBuilder implements ProjectCommandBuilder.
// This class combines the data from the comment and any atlantis.yaml file or
// Atlantis server config and then generates a set of contexts.
type DefaultProjectCommandBuilder struct {
	// Parses and validates server-side repo config files and repo-level atlantis.yaml files.
	ParserValidator *config.ParserValidator
	// Determines which projects were modified in a given pull request.
	ProjectFinder ProjectFinder
	// Used to make API calls to a VCS host like GitHub or GitLab.
	VCSClient vcs.Client
	// Handles the workspace on disk for running commands.
	WorkingDir WorkingDir
	// Used to prevent multiple commands from executing at the same time for a single repo, pull, and workspace.
	WorkingDirLocker WorkingDirLocker
	// The final parsed version of the server-side repo config.
	GlobalCfg valid.GlobalCfg
	// Finds unapplied plans.
	PendingPlanFinder *DefaultPendingPlanFinder
	// Persists plan files to external storage (S3) so they survive container restarts.
	PlanStore runtime.PlanStore
	// Finds saved plans. Set only with durable storage.
	DurablePlans *artifacts.PlanService
	// Builds project command contexts for Atlantis commands.
	ProjectCommandContextBuilder ProjectCommandContextBuilder
	// User config option: Skip cloning the repo during autoplan if there are no changes to Terraform projects.
	SkipCloneNoChanges bool
	// User config option: Enable the use of regular expressions to run plan/apply commands against defined project names.
	EnableRegExpCmd bool
	// User config option: Automatically merge pull requests after all plans have been successfully applied.
	EnableAutoMerge bool
	// User config option: Whether to run plan operations in parallel.
	EnableParallelPlan bool
	// User config option: Whether to run apply operations in parallel.
	EnableParallelApply bool
	// User config option: Enables auto-planning of projects when a module dependency in the same repository has changed.
	AutoDetectModuleFiles string
	// User config option: List of file patterns to to to check if a directory contains modified files.
	AutoplanFileList string
	// User config option: Format Terraform plan output into a markdown-diff friendly format for color-coding purposes.
	EnableDiffMarkdownFormat bool
	// User config option: Block plan requests from projects outside the files modified in the pull request.
	RestrictFileList bool
	// User config option: The default Terraform/OpenTofu distribution for projects without explicit config.
	DefaultTFDistribution string
	// User config option: Ignore PR if none of the modified files are part of a project.
	SilenceNoProjects bool
	// User config option: Include git untracked files in the modified file list.
	IncludeGitUntrackedFiles bool
	// User config option: Controls auto-discovery of projects in a repository.
	AutoDiscoverMode string
	// Handles the actual running of Terraform commands.
	TerraformExecutor tfclient.Client
	// Root directory for local Terraform plan files.
	LocalSharePlanDir string
}

func (p *DefaultProjectCommandBuilder) withLocalSharePlanDir(projCtxs []command.ProjectContext) []command.ProjectContext {
	for i := range projCtxs {
		projCtxs[i].LocalSharePlanDir = p.LocalSharePlanDir
	}
	return projCtxs
}

// restorePullDir returns the directory an external plan store must restore into.
// Restored plans are read back by PendingPlanFinder, which looks under
// LocalSharePlanDir, so restoring into the clone pull dir would leave them
// undiscoverable. When LocalSharePlanDir resolves to the data dir this is the
// clone pull dir, so the default on-disk layout is unchanged.
func (p *DefaultProjectCommandBuilder) restorePullDir(pullDir string, r models.Repo, pull models.PullRequest) (string, error) {
	if p.LocalSharePlanDir == "" {
		return pullDir, nil
	}
	planPullDir := runtime.GetPlanPullDir(p.LocalSharePlanDir, r, pull)
	if err := utils.EnsureSubPath(filepath.Join(p.LocalSharePlanDir, workingDirPrefix), planPullDir); err != nil {
		return "", fmt.Errorf("plan path traversal detected: %w", err)
	}
	return planPullDir, nil
}

// restorePlansFromStore re-clones the workspaces that have plans in the
// external store and restores those plans into the pull directory, returning
// that directory. It returns os.ErrNotExist when the store cannot restore or
// holds nothing for this pull.
func (p *DefaultProjectCommandBuilder) restorePlansFromStore(ctx *command.Context) (string, error) {
	// Probe capability first to avoid pointless I/O on stores that don't
	// support restore (e.g. LocalPlanStore).
	if errors.Is(p.PlanStore.RestorePlans("", "", "", 0), runtime.ErrRestoreNotSupported) {
		return "", os.ErrNotExist
	}
	workspaces, err := planstore.ListWorkspacesInRepo(p.PlanStore, ctx.Pull.BaseRepo, ctx.Pull.Num)
	if err != nil {
		return "", fmt.Errorf("listing workspaces from external store: %w", err)
	}
	// No workspaces in the store means there's nothing to restore.
	if len(workspaces) == 0 {
		return "", os.ErrNotExist
	}
	// Clone every workspace before restoring; this ensures each workspace
	// dir has a .git so PendingPlanFinder's `git ls-files --others` works,
	// and that Clone does not fall through to forceClone (os.RemoveAll) and
	// wipe the just-restored plans. The default workspace is always cloned
	// because it is read as the source of truth for atlantis.yaml, even when
	// it holds no plans.
	for _, workspace := range withDefaultWorkspace(workspaces) {
		if _, cloneErr := p.WorkingDir.Clone(ctx.Log, ctx.HeadRepo, ctx.Pull, workspace); cloneErr != nil {
			return "", fmt.Errorf("cloning workspace %q for apply: %w", workspace, cloneErr)
		}
	}
	pullDir, err := p.WorkingDir.GetPullDir(ctx.Pull.BaseRepo, ctx.Pull)
	if err != nil {
		return "", err
	}
	restoreDir, err := p.restorePullDir(pullDir, ctx.Pull.BaseRepo, ctx.Pull)
	if err != nil {
		return "", err
	}
	if err := planstore.RestorePlansInRepo(p.PlanStore, restoreDir, ctx.Pull.BaseRepo, ctx.Pull.Num); err != nil {
		return "", fmt.Errorf("restoring plans from external store: %w", err)
	}
	return pullDir, nil
}

// withDefaultWorkspace appends DefaultWorkspace to workspaces if it isn't
// already present, preserving the original order.
func withDefaultWorkspace(workspaces []string) []string {
	if slices.Contains(workspaces, DefaultWorkspace) {
		return workspaces
	}
	return append(slices.Clone(workspaces), DefaultWorkspace)
}

// See ProjectCommandBuilder.BuildAutoplanCommands.
func (p *DefaultProjectCommandBuilder) BuildAutoplanCommands(ctx *command.Context) ([]command.ProjectContext, error) {
	projCtxs, err := p.buildAllCommandsByCfg(ctx, command.Plan, "", nil, false)
	if err != nil {
		return nil, err
	}
	var autoplanEnabled []command.ProjectContext
	for _, projCtx := range projCtxs {
		if !projCtx.AutoplanEnabled {
			ctx.Log.Debug("ignoring project at dir '%s', workspace: '%s' because autoplan is disabled", projCtx.RepoRelDir, projCtx.Workspace)
			continue
		}
		autoplanEnabled = append(autoplanEnabled, projCtx)
	}
	return autoplanEnabled, nil
}

// CheckAutomergeCoverage fails unless every affected project with autoplan
// enabled has applied. It selects projects as autoplan does.
func (p *DefaultProjectCommandBuilder) CheckAutomergeCoverage(ctx *command.Context, status models.PullStatus) error {
	if ctx.Pull.HeadCommit == "" {
		return errors.New("cannot verify the checkout for affected project discovery")
	}
	repoDir, err := p.WorkingDir.GetWorkingDir(ctx.Pull.BaseRepo, ctx.Pull, DefaultWorkspace)
	if err != nil {
		return err
	}
	unlock := p.WorkingDir.GitReadLock(ctx.Pull.BaseRepo, ctx.Pull, DefaultWorkspace)
	defer unlock()
	current, err := isBranchAtTargetRef(ctx.Log, repoDir, ctx.Pull.HeadCommit, workingDirUsesMergeCheckout(p.WorkingDir))
	if err != nil {
		return fmt.Errorf("checking checkout revision for automerge: %w", err)
	}
	if !current {
		return errors.New("checkout revision changed before affected project discovery")
	}

	modifiedFiles, err := p.VCSClient.GetModifiedFiles(ctx.Log, ctx.Pull.BaseRepo, ctx.Pull)
	if err != nil {
		return err
	}
	modifiedFiles, err = p.includeUntrackedProjectFiles(ctx, modifiedFiles)
	if err != nil {
		return err
	}
	repoCfg, _, err := p.parseRepoCfg(ctx, repoDir)
	if err != nil {
		return err
	}
	projects, err := p.getMergedProjectCfgs(ctx, repoDir, modifiedFiles, repoCfg, true)
	if err != nil {
		return err
	}
	for _, project := range projects {
		if !project.AutoplanEnabled {
			continue
		}
		applied := findProjectInPullStatus(&status, project.Workspace, project.RepoRelDir, project.Name)
		if applied == nil || applied.Status != models.AppliedPlanStatus {
			return fmt.Errorf("affected project %q at dir %q, workspace %q has not applied", project.Name, project.RepoRelDir, project.Workspace)
		}
	}
	return nil
}

// See ProjectCommandBuilder.BuildPlanCommands.
func (p *DefaultProjectCommandBuilder) BuildPlanCommands(ctx *command.Context, cmd *CommentCommand) ([]command.ProjectContext, error) {
	if cmd.DiscoverAllProjects {
		ctx.Log.Debug("Building plan command for all configured and auto-discovered projects")
		return p.buildAllProjectsByCfg(ctx, cmd.CommandName(), cmd.SubName, cmd.Flags, cmd.Verbose)
	}
	if !cmd.IsForSpecificProject() {
		ctx.Log.Debug("Building plan command for all affected projects")
		return p.buildAllCommandsByCfg(ctx, cmd.CommandName(), cmd.SubName, cmd.Flags, cmd.Verbose)
	}
	ctx.Log.Debug("Building plan command for specific project with directory: '%v', workspace: '%v', project: '%v'",
		cmd.RepoRelDir, cmd.Workspace, cmd.ProjectName)
	return p.buildProjectPlanCommand(ctx, cmd)
}

// See ProjectCommandBuilder.BuildApplyCommands.
func (p *DefaultProjectCommandBuilder) BuildApplyCommands(ctx *command.Context, cmd *CommentCommand) ([]command.ProjectContext, error) {
	if !cmd.IsForSpecificProject() {
		return p.buildAllProjectCommandsByPlan(ctx, cmd)
	}
	return p.buildProjectCommand(ctx, cmd)
}

func (p *DefaultProjectCommandBuilder) BuildApprovePoliciesCommands(ctx *command.Context, cmd *CommentCommand) ([]command.ProjectContext, error) {
	if !cmd.IsForSpecificProject() {
		return p.buildAllProjectCommandsByPlan(ctx, cmd)
	}
	return p.buildProjectCommand(ctx, cmd)
}

func (p *DefaultProjectCommandBuilder) BuildVersionCommands(ctx *command.Context, cmd *CommentCommand) ([]command.ProjectContext, error) {
	if !cmd.IsForSpecificProject() {
		return p.buildAllProjectCommandsByPlan(ctx, cmd)
	}
	return p.buildProjectCommand(ctx, cmd)
}

func (p *DefaultProjectCommandBuilder) BuildOutputCommands(ctx *command.Context, cmd *CommentCommand) ([]command.ProjectContext, error) {
	if !cmd.IsForSpecificProject() {
		return p.buildAllProjectsByCfg(ctx, command.Output, cmd.SubName, cmd.Flags, cmd.Verbose)
	}
	return p.buildProjectCommand(ctx, cmd)
}

func (p *DefaultProjectCommandBuilder) BuildStateListCommands(ctx *command.Context, cmd *CommentCommand) ([]command.ProjectContext, error) {
	if !cmd.IsForSpecificProject() {
		return p.buildAllProjectsByCfg(ctx, command.StateList, cmd.SubName, cmd.Flags, cmd.Verbose)
	}
	return p.buildProjectCommand(ctx, cmd)
}

func (p *DefaultProjectCommandBuilder) BuildStateShowCommands(ctx *command.Context, cmd *CommentCommand) ([]command.ProjectContext, error) {
	if !cmd.IsForSpecificProject() {
		return p.buildAllProjectsByCfg(ctx, command.StateShow, cmd.SubName, cmd.Flags, cmd.Verbose)
	}
	return p.buildProjectCommand(ctx, cmd)
}

func (p *DefaultProjectCommandBuilder) BuildImportCommands(ctx *command.Context, cmd *CommentCommand) ([]command.ProjectContext, error) {
	if !cmd.IsForSpecificProject() {
		// import discard a plan file, so use buildAllCommandsByCfg instead buildAllProjectCommandsByPlan.
		return p.buildAllCommandsByCfg(ctx, cmd.CommandName(), cmd.SubName, cmd.Flags, cmd.Verbose)
	}
	return p.buildProjectCommand(ctx, cmd)
}

func (p *DefaultProjectCommandBuilder) BuildStateRmCommands(ctx *command.Context, cmd *CommentCommand) ([]command.ProjectContext, error) {
	if !cmd.IsForSpecificProject() {
		// state rm discard a plan file, so use buildAllCommandsByCfg instead buildAllProjectCommandsByPlan.
		return p.buildAllCommandsByCfg(ctx, cmd.CommandName(), cmd.SubName, cmd.Flags, cmd.Verbose)
	}
	return p.buildProjectCommand(ctx, cmd)
}

// shouldSkipClone determines whether we should skip cloning for a given context
func (p *DefaultProjectCommandBuilder) shouldSkipClone(ctx *command.Context, modifiedFiles []string) (bool, error) {
	// NOTE: We discard this work here and end up doing it again after
	// cloning to ensure all the return values are set properly with
	// the actual clone directory.

	if !p.SkipCloneNoChanges || !p.VCSClient.SupportsSingleFileDownload(ctx.Pull.BaseRepo) {
		return false, nil
	}
	repoCfgFile := p.GlobalCfg.RepoConfigFile(ctx.Pull.BaseRepo.ID())
	hasRepoCfg, repoCfgData, err := p.VCSClient.GetFileContent(ctx.Log, ctx.HeadRepo, ctx.Pull.HeadBranch, repoCfgFile)

	if err != nil {
		return false, fmt.Errorf("downloading %s: %w", repoCfgFile, err)
	}
	// We can only skip if we determine that none of the modified files belong to projects configured in a repo config
	if !hasRepoCfg {
		return false, nil
	}
	repoCfg, err := p.ParserValidator.ParseRepoCfgData(repoCfgData, p.GlobalCfg, ctx.Pull.BaseRepo.ID(), ctx.Pull.BaseBranch)
	if err != nil {
		return false, fmt.Errorf("parsing %s: %w", repoCfgFile, err)
	}
	ctx.Log.Info("successfully parsed remote %s file", repoCfgFile)

	// If auto discover is enabled, we never want to skip cloning
	if p.autoDiscoverModeEnabled(ctx, repoCfg) {
		ctx.Log.Info("automatic project discovery enabled. Will resume automatic detection")
		return false, nil
	}

	if len(repoCfg.Projects) == 0 {
		ctx.Log.Info("no projects are defined in %s. Will resume automatic detection", repoCfgFile)
		return false, nil
	}

	matchingProjects, err := p.ProjectFinder.DetermineProjectsViaConfig(ctx.Log, modifiedFiles, repoCfg, "", nil)
	if err != nil {
		return false, err
	}

	ctx.Log.Info("%d projects are changed on MR %d based on their when_modified config", len(matchingProjects), ctx.Pull.Num)
	if len(matchingProjects) == 0 {
		ctx.Log.Info("skipping repo clone since no project was modified")
		return true, nil
	}

	return false, nil

}

// autoDiscoverModeEnabled determines whether to use autodiscover
func (p *DefaultProjectCommandBuilder) autoDiscoverModeEnabled(ctx *command.Context, repoCfg valid.RepoCfg) bool {
	// 1. If global defines autodiscover, evaluate it directly
	if global := p.GlobalCfg.RepoAutoDiscoverCfg(ctx.Pull.BaseRepo.ID()); global != nil {
		return repoCfg.AutoDiscoverEnabled(global.Mode)
	}

	// 2. Otherwise if repo defines it, evaluate that
	if repoCfg.AutoDiscover != nil {
		return repoCfg.AutoDiscoverEnabled(repoCfg.AutoDiscover.Mode)
	}

	// 3. Otherwise use CLI/default
	defaultAutoDiscoverMode := valid.AutoDiscoverMode(p.AutoDiscoverMode)
	if defaultAutoDiscoverMode == "" {
		defaultAutoDiscoverMode = valid.AutoDiscoverAutoMode
	}
	return repoCfg.AutoDiscoverEnabled(defaultAutoDiscoverMode)
}

// parseRepoCfg parses the repo config file from repoDir if it exists. Returns the
// parsed config (or a zero-valued RepoCfg if absent), a bool indicating whether the
// file was found, and any parse error. Logs at Info level for both outcomes.
func (p *DefaultProjectCommandBuilder) parseRepoCfg(ctx *command.Context, repoDir string) (valid.RepoCfg, bool, error) {
	repoCfgFile := p.GlobalCfg.RepoConfigFile(ctx.Pull.BaseRepo.ID())
	hasRepoCfg, err := p.ParserValidator.HasRepoCfg(repoDir, repoCfgFile)
	if err != nil {
		return valid.RepoCfg{}, false, fmt.Errorf("looking for '%s' file in '%s': %w", repoCfgFile, repoDir, err)
	}
	if !hasRepoCfg {
		ctx.Log.Info("repo config file %s is absent, using global defaults", repoCfgFile)
		return valid.RepoCfg{}, false, nil
	}
	repoCfg, err := p.ParserValidator.ParseRepoCfg(repoDir, p.GlobalCfg, ctx.Pull.BaseRepo.ID(), ctx.Pull.BaseBranch)
	if err != nil {
		return valid.RepoCfg{}, false, fmt.Errorf("parsing %s: %w", repoCfgFile, err)
	}
	ctx.Log.Info("successfully parsed %s file", repoCfgFile)
	return repoCfg, true, nil
}

// shouldIgnoreTargetedDir checks whether a targeted -d command should be
// silently skipped because the path matches autodiscover.ignore_paths. It only
// applies when autodiscovery is active and the directory has no explicit project
// config in the repo config file.
func (p *DefaultProjectCommandBuilder) shouldIgnoreTargetedDir(ctx *command.Context, repoDir string, repoRelDir string) bool {
	if valid.ContainsDirGlobPattern(repoRelDir) {
		return false
	}
	repoCfg, _, err := p.parseRepoCfg(ctx, repoDir)
	if err != nil {
		return false
	}
	return p.shouldIgnoreTargetedDirFromCfg(ctx, repoCfg, repoRelDir)
}

func (p *DefaultProjectCommandBuilder) ShouldIgnoreTargetedDir(ctx *command.Context, cmd *CommentCommand) bool {
	if cmd.ProjectName != "" || cmd.RepoRelDir == "" || valid.ContainsDirGlobPattern(cmd.RepoRelDir) {
		return false
	}
	repoCfg, ok := p.repoCfgForTargetedIgnore(ctx, cmd)
	if !ok {
		return false
	}
	return p.shouldIgnoreTargetedDirFromCfg(ctx, repoCfg, cmd.RepoRelDir)
}

func (p *DefaultProjectCommandBuilder) repoCfgForTargetedIgnore(ctx *command.Context, cmd *CommentCommand) (valid.RepoCfg, bool) {
	repoRelDir := cmd.RepoRelDir
	if ctx.PreferLocalRepoCfgForTargetedIgnore {
		if repoCfg, ok, _ := p.repoCfgFromWorkingDir(ctx); ok {
			return repoCfg, true
		}
	}

	if p.needsLocalRepoCfgForTargetedIgnore(ctx) {
		ctx.Log.Debug("not checking remote repo config for targeted ignore because merge checkout needs the merged local config")
		return valid.RepoCfg{}, false
	}

	if p.VCSClient != nil {
		repoCfgFile := p.GlobalCfg.RepoConfigFile(ctx.Pull.BaseRepo.ID())
		hasRepoCfg, repoCfgData, err := p.VCSClient.GetFileContent(ctx.Log, ctx.HeadRepo, targetedIgnoreConfigRef(ctx.Pull), repoCfgFile)
		if err != nil {
			ctx.Log.Debug("unable to fetch %s while checking autodiscover.ignore_paths: %s", repoCfgFile, err)
			if !p.VCSClient.SupportsSingleFileDownload(ctx.HeadRepo) && p.shouldIgnoreTargetedDirFromGlobalCfg(ctx, repoRelDir) {
				// Do not let global ignore_paths hide an explicit project that only the
				// cloned repo config can prove.
				if cmd.Name == command.Plan {
					return valid.RepoCfg{}, false
				}
				if repoCfg, ok, missing := p.repoCfgFromWorkingDir(ctx); ok {
					return repoCfg, true
				} else if !missing {
					return valid.RepoCfg{}, false
				}
				return valid.RepoCfg{}, true
			}
			return valid.RepoCfg{}, false
		} else if hasRepoCfg {
			repoCfg, err := p.ParserValidator.ParseRepoCfgData(repoCfgData, p.GlobalCfg, ctx.Pull.BaseRepo.ID(), ctx.Pull.BaseBranch)
			if err != nil {
				ctx.Log.Debug("unable to parse %s while checking autodiscover.ignore_paths: %s", repoCfgFile, err)
				return valid.RepoCfg{}, false
			} else {
				return repoCfg, true
			}
		}
		return valid.RepoCfg{}, true
	}

	return valid.RepoCfg{}, false
}

func (p *DefaultProjectCommandBuilder) shouldIgnoreTargetedDirFromGlobalCfg(ctx *command.Context, repoRelDir string) bool {
	repoCfg := valid.RepoCfg{}
	return p.autoDiscoverModeEnabled(ctx, repoCfg) &&
		p.isAutoDiscoverPathIgnored(ctx, repoCfg, filepath.Clean(repoRelDir))
}

func targetedIgnoreConfigRef(pull models.PullRequest) string {
	if pull.HeadCommit != "" {
		return pull.HeadCommit
	}
	return pull.HeadBranch
}

func (p *DefaultProjectCommandBuilder) repoCfgFromWorkingDir(ctx *command.Context) (valid.RepoCfg, bool, bool) {
	repoDir, err := p.WorkingDir.GetWorkingDir(ctx.Pull.BaseRepo, ctx.Pull, DefaultWorkspace)
	if err != nil {
		return valid.RepoCfg{}, false, errors.Is(err, os.ErrNotExist)
	}
	repoCfg, _, err := p.parseRepoCfg(ctx, repoDir)
	if err != nil {
		return valid.RepoCfg{}, false, false
	}
	return repoCfg, true, false
}

func (p *DefaultProjectCommandBuilder) needsLocalRepoCfgForTargetedIgnore(ctx *command.Context) bool {
	return ctx.Pull.Num > 0 && workingDirUsesMergeCheckout(p.WorkingDir)
}

func workingDirUsesMergeCheckout(workingDir WorkingDir) bool {
	checkoutMerge, ok := workingDir.(interface {
		CheckoutMergeEnabled() bool
	})
	return ok && checkoutMerge.CheckoutMergeEnabled()
}

func (p *DefaultProjectCommandBuilder) shouldIgnoreTargetedDirFromCfg(ctx *command.Context, repoCfg valid.RepoCfg, repoRelDir string) bool {
	if !p.autoDiscoverModeEnabled(ctx, repoCfg) {
		return false
	}
	cleanDir := filepath.Clean(repoRelDir)
	for _, proj := range repoCfg.Projects {
		if projectDirMatchesTargetedDir(proj.Dir, cleanDir) {
			return false
		}
	}
	return p.isAutoDiscoverPathIgnored(ctx, repoCfg, cleanDir)
}

func projectDirMatchesTargetedDir(projectDir string, cleanTargetDir string) bool {
	cleanProjectDir := filepath.Clean(projectDir)
	if cleanProjectDir == cleanTargetDir {
		return true
	}
	if !valid.ContainsDirGlobPattern(cleanProjectDir) {
		return false
	}
	return doublestar.MatchUnvalidated(filepath.ToSlash(cleanProjectDir), filepath.ToSlash(cleanTargetDir))
}

// isAutoDiscoverPathIgnored determines whether this particular path is ignored for the purposes of auto discovery.
// Global config ignore_paths takes precedence when explicitly set; otherwise falls through to repo config.
func (p *DefaultProjectCommandBuilder) isAutoDiscoverPathIgnored(ctx *command.Context, repoCfg valid.RepoCfg, path string) bool {
	// 1. If global defines autodiscover, evaluate that
	fromGlobalAutoDiscover := p.GlobalCfg.RepoAutoDiscoverCfg(ctx.Pull.BaseRepo.ID())
	if fromGlobalAutoDiscover != nil && fromGlobalAutoDiscover.IgnorePaths != nil {
		return fromGlobalAutoDiscover.IsPathIgnored(path)
	}
	// 2. Otherwise, if repo defines, evaluate that
	if repoCfg.AutoDiscover != nil {
		return repoCfg.AutoDiscover.IsPathIgnored(path)
	}
	// The CLI default for auto discover is to not ignore any paths
	return false
}

func pendingPlanInPullStatus(ctx *command.Context, plan PendingPlan) bool {
	if ctx.PullStatus == nil {
		return false
	}

	path := filepath.Clean(plan.RepoRelDir)
	for _, project := range ctx.PullStatus.Projects {
		if project.Workspace != plan.Workspace || filepath.Clean(project.RepoRelDir) != path {
			continue
		}
		if plan.ProjectName != "" {
			return project.ProjectName == plan.ProjectName
		}
		if project.ProjectName == "" {
			return true
		}
	}
	return false
}

// getMergedProjectCfgs gets all merged project configs for building commands given a context and a clone repo
func (p *DefaultProjectCommandBuilder) getMergedProjectCfgs(ctx *command.Context, repoDir string, modifiedFiles []string, repoCfg valid.RepoCfg, requireComplete bool) ([]valid.MergedProjectCfg, error) {
	mergedCfgs := make([]valid.MergedProjectCfg, 0)

	moduleInfo, err := FindModuleProjects(repoDir, p.AutoDetectModuleFiles)
	if err != nil {
		if requireComplete {
			return nil, fmt.Errorf("loading project module dependencies: %w", err)
		}
		ctx.Log.Warn("error(s) loading project module dependencies: %s", err)
	}
	ctx.Log.Debug("moduleInfo for '%s' (matching '%s') = %v", repoDir, p.AutoDetectModuleFiles, moduleInfo)

	if len(repoCfg.Projects) > 0 {
		matchingProjects, err := p.ProjectFinder.DetermineProjectsViaConfig(ctx.Log, modifiedFiles, repoCfg, repoDir, moduleInfo)
		if err != nil {
			return nil, err
		}
		ctx.Log.Info("%d projects are to be planned based on their when_modified config", len(matchingProjects))

		for _, mp := range matchingProjects {
			ctx.Log.Debug("determining config for project at dir: '%s' workspace: '%s'", mp.Dir, mp.Workspace)
			mergedCfg := p.GlobalCfg.MergeProjectCfg(ctx.Log, ctx.Pull.BaseRepo.ID(), mp, repoCfg)
			mergedCfgs = append(mergedCfgs, mergedCfg)
		}
	}

	if p.autoDiscoverModeEnabled(ctx, repoCfg) {
		ctx.Log.Info("automatic project discovery enabled. Will run automatic detection")

		// build a module index for projects that are explicitly included
		allModifiedProjects := p.ProjectFinder.DetermineProjects(
			ctx.Log, modifiedFiles, ctx.Pull.BaseRepo.FullName, repoDir, p.AutoplanFileList, moduleInfo)
		// If a project is already manually configured with the same dir as a discovered project, the manually configured
		// project should take precedence
		modifiedProjects := make([]models.Project, 0)
		configuredProjDirs := make(map[string]bool)
		// We compare against all configured projects instead of projects which match the modified files in case a
		// project is being specifically excluded (ex: when_modified doesn't match). We don't want to accidentally
		// "discover" it again.
		for _, configProj := range repoCfg.Projects {
			// Clean the path to make sure ./rel_path is equivalent to rel_path, etc
			configuredProjDirs[filepath.Clean(configProj.Dir)] = true
		}
		for _, mp := range allModifiedProjects {
			path := filepath.Clean(mp.Path)
			if p.isAutoDiscoverPathIgnored(ctx, repoCfg, path) {
				continue
			}
			_, dirExists := configuredProjDirs[path]
			if !dirExists {
				modifiedProjects = append(modifiedProjects, mp)
			}
		}
		ctx.Log.Info("automatically determined that there were %d additional projects modified in this pull request: %s",
			len(modifiedProjects), modifiedProjects)
		for _, mp := range modifiedProjects {
			ctx.Log.Debug("determining config for project at dir: '%s'", mp.Path)
			absProjectDir := filepath.Join(repoDir, mp.Path)
			pWorkspace, err := p.ProjectFinder.DetermineWorkspaceFromHCL(ctx.Log, absProjectDir, p.DefaultTFDistribution)
			if err != nil {
				return nil, fmt.Errorf("looking for Terraform Cloud workspace from configuration in '%s': %w", absProjectDir, err)
			}

			pCfg := p.GlobalCfg.DefaultProjCfg(ctx.Log, ctx.Pull.BaseRepo.ID(), mp.Path, pWorkspace)
			mergedCfgs = append(mergedCfgs, pCfg)
		}
	}
	return mergedCfgs, nil
}

func (p *DefaultProjectCommandBuilder) getAllMergedProjectCfgs(ctx *command.Context, repoDir string, repoCfg valid.RepoCfg) ([]valid.MergedProjectCfg, error) {
	mergedCfgs := make([]valid.MergedProjectCfg, 0)
	configuredProjDirs := make(map[string]bool)

	for _, project := range repoCfg.Projects {
		ctx.Log.Debug("determining config for project at dir: '%s' workspace: '%s'", project.Dir, project.Workspace)
		mergedCfgs = append(mergedCfgs, p.GlobalCfg.MergeProjectCfg(ctx.Log, ctx.Pull.BaseRepo.ID(), project, repoCfg))
		configuredProjDirs[filepath.Clean(project.Dir)] = true
	}

	if !p.autoDiscoverModeEnabled(ctx, repoCfg) {
		return mergedCfgs, nil
	}

	projectDirs, err := p.discoverAllProjectDirs(ctx, repoDir, repoCfg, configuredProjDirs)
	if err != nil {
		return nil, err
	}
	ctx.Log.Info("automatically discovered %d additional project(s): %v", len(projectDirs), projectDirs)
	for _, projectDir := range projectDirs {
		absProjectDir := filepath.Join(repoDir, projectDir)
		workspace, err := p.ProjectFinder.DetermineWorkspaceFromHCL(ctx.Log, absProjectDir, p.DefaultTFDistribution)
		if err != nil {
			return nil, fmt.Errorf("looking for Terraform Cloud workspace from configuration in '%s': %w", absProjectDir, err)
		}

		mergedCfgs = append(mergedCfgs, p.GlobalCfg.DefaultProjCfg(ctx.Log, ctx.Pull.BaseRepo.ID(), projectDir, workspace))
	}
	return mergedCfgs, nil
}

func (p *DefaultProjectCommandBuilder) discoverAllProjectDirs(ctx *command.Context, repoDir string, repoCfg valid.RepoCfg, configuredProjDirs map[string]bool) ([]string, error) {
	projectDirs := make([]string, 0)
	err := filepath.WalkDir(repoDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			return nil
		}
		if entry.Name() == ".git" || entry.Name() == ".terraform" || entry.Name() == ".terragrunt-cache" {
			return filepath.SkipDir
		}

		relPath, err := filepath.Rel(repoDir, path)
		if err != nil {
			return err
		}
		if relPath == "." {
			relPath = DefaultRepoRelDir
		}
		cleanPath := filepath.Clean(relPath)
		if configuredProjDirs[cleanPath] || p.isAutoDiscoverPathIgnored(ctx, repoCfg, cleanPath) || isModule(filepath.ToSlash(cleanPath)) {
			return nil
		}

		isProject, err := raw.IsTerraformProjectDir(path)
		if err != nil {
			return err
		}
		if isProject {
			projectDirs = append(projectDirs, cleanPath)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(projectDirs)
	return projectDirs, nil
}

func (p *DefaultProjectCommandBuilder) buildAllProjectsByCfg(ctx *command.Context, cmdName command.Name, subCmdName string, commentFlags []string, verbose bool) ([]command.ProjectContext, error) {
	workspace := DefaultWorkspace

	metadata := WorkingDirLockMetadataForPull(ctx.Pull)
	var unlockFn func()
	var err error
	if cmdName.IsInspection() {
		unlockFn, err = p.WorkingDirLocker.TryLockCheckout(WorkingDirectoryRepoKey(ctx.Pull.BaseRepo), ctx.Pull.Num, workspace, cmdName, metadata)
	} else {
		unlockFn, err = p.WorkingDirLocker.TryLock(WorkingDirectoryRepoKey(ctx.Pull.BaseRepo), ctx.Pull.Num, workspace, DefaultRepoRelDir, "", cmdName, metadata)
	}
	if err != nil {
		ctx.Log.Warn("workspace was locked")
		return nil, err
	}
	ctx.Log.Debug("got workspace lock")
	defer unlockFn()

	repoDir, err := p.WorkingDir.Clone(ctx.Log, ctx.HeadRepo, ctx.Pull, workspace)
	if err != nil {
		return nil, err
	}

	repoCfg, hasRepoCfg, err := p.parseRepoCfg(ctx, repoDir)
	if err != nil {
		return nil, err
	}

	mergedProjectCfgs, err := p.getAllMergedProjectCfgs(ctx, repoDir, repoCfg)
	if err != nil {
		return nil, err
	}

	automerge := p.EnableAutoMerge
	parallelApply := p.EnableParallelApply
	parallelPlan := p.EnableParallelPlan
	abortOnExecutionOrderFail := DefaultAbortOnExecutionOrderFail
	if hasRepoCfg {
		if repoCfg.Automerge != nil {
			automerge = *repoCfg.Automerge
		}
		if repoCfg.ParallelApply != nil {
			parallelApply = *repoCfg.ParallelApply
		}
		if repoCfg.ParallelPlan != nil {
			parallelPlan = *repoCfg.ParallelPlan
		}
		abortOnExecutionOrderFail = repoCfg.AbortOnExecutionOrderFail
	}

	projCtxs := make([]command.ProjectContext, 0)
	for _, mergedProjectCfg := range mergedProjectCfgs {
		projCtxs = append(projCtxs,
			p.ProjectCommandContextBuilder.BuildProjectContext(
				ctx,
				cmdName,
				subCmdName,
				mergedProjectCfg,
				commentFlags,
				repoDir,
				automerge,
				parallelApply,
				parallelPlan,
				verbose,
				abortOnExecutionOrderFail,
				p.TerraformExecutor,
			)...)
	}

	sort.Slice(projCtxs, func(i, j int) bool {
		return projCtxs[i].ExecutionOrderGroup < projCtxs[j].ExecutionOrderGroup
	})

	return filterProjectContextsByTeamAllowlist(p.withLocalSharePlanDir(projCtxs), repoDir, ctx.FailOnTeamAllowlistDenied)
}

// includeUntrackedProjectFiles adds untracked files when
// include-git-untracked-files is set.
func (p *DefaultProjectCommandBuilder) includeUntrackedProjectFiles(ctx *command.Context, modifiedFiles []string) ([]string, error) {
	if !p.IncludeGitUntrackedFiles {
		return modifiedFiles, nil
	}
	ctx.Log.Debug("'include-git-untracked-files' option is set, getting untracked files")
	untrackedFiles, err := p.WorkingDir.GetGitUntrackedFiles(ctx.Log, ctx.HeadRepo, ctx.Pull, DefaultWorkspace)
	if err != nil {
		return nil, err
	}
	return append(modifiedFiles, untrackedFiles...), nil
}

// buildAllCommandsByCfg builds init contexts for all projects we determine were
// modified in this ctx.
func (p *DefaultProjectCommandBuilder) buildAllCommandsByCfg(ctx *command.Context, cmdName command.Name, subCmdName string, commentFlags []string, verbose bool) ([]command.ProjectContext, error) {
	// We'll need the list of modified files.
	modifiedFiles, err := p.VCSClient.GetModifiedFiles(ctx.Log, ctx.Pull.BaseRepo, ctx.Pull)
	if err != nil {
		return nil, err
	}

	ctx.Log.Debug("%d files were modified in this pull request. Modified files: %v", len(modifiedFiles), modifiedFiles)

	// If we're not including git untracked files, we can skip the clone if there are no modified files.
	if !p.IncludeGitUntrackedFiles {
		shouldSkipClone, err := p.shouldSkipClone(ctx, modifiedFiles)
		if err != nil {
			return nil, err
		}
		if shouldSkipClone {
			return []command.ProjectContext{}, nil
		}
	}

	// Need to lock the workspace we're about to clone to.
	workspace := DefaultWorkspace

	unlockFn, err := p.WorkingDirLocker.TryLock(WorkingDirectoryRepoKey(ctx.Pull.BaseRepo), ctx.Pull.Num, workspace, DefaultRepoRelDir, "", cmdName, WorkingDirLockMetadataForPull(ctx.Pull))
	if err != nil {
		ctx.Log.Warn("workspace was locked")
		return nil, err
	}
	ctx.Log.Debug("got workspace lock")
	defer unlockFn()

	repoDir, err := p.WorkingDir.Clone(ctx.Log, ctx.HeadRepo, ctx.Pull, workspace)
	if err != nil {
		return nil, err
	}

	modifiedFiles, err = p.includeUntrackedProjectFiles(ctx, modifiedFiles)
	if err != nil {
		return nil, err
	}

	repoCfg, hasRepoCfg, err := p.parseRepoCfg(ctx, repoDir)
	if err != nil {
		return nil, err
	}

	var projCtxs []command.ProjectContext

	mergedProjectCfgs, err := p.getMergedProjectCfgs(ctx, repoDir, modifiedFiles, repoCfg, false)
	if err != nil {
		return nil, err
	}

	automerge := p.EnableAutoMerge
	parallelApply := p.EnableParallelApply
	parallelPlan := p.EnableParallelPlan
	abortOnExecutionOrderFail := DefaultAbortOnExecutionOrderFail
	if hasRepoCfg {
		if repoCfg.Automerge != nil {
			automerge = *repoCfg.Automerge
		}
		if repoCfg.ParallelApply != nil {
			parallelApply = *repoCfg.ParallelApply
		}
		if repoCfg.ParallelPlan != nil {
			parallelPlan = *repoCfg.ParallelPlan
		}
		abortOnExecutionOrderFail = repoCfg.AbortOnExecutionOrderFail
	}

	for _, mergedProjectCfg := range mergedProjectCfgs {
		projCtxs = append(projCtxs,
			p.ProjectCommandContextBuilder.BuildProjectContext(
				ctx,
				cmdName,
				subCmdName,
				mergedProjectCfg,
				commentFlags,
				repoDir,
				automerge,
				parallelApply,
				parallelPlan,
				verbose,
				abortOnExecutionOrderFail,
				p.TerraformExecutor,
			)...)
	}

	sort.Slice(projCtxs, func(i, j int) bool {
		return projCtxs[i].ExecutionOrderGroup < projCtxs[j].ExecutionOrderGroup
	})

	// Filter projects to only include ones the user is authorized for
	return filterProjectContextsByTeamAllowlist(p.withLocalSharePlanDir(projCtxs), repoDir, ctx.FailOnTeamAllowlistDenied)
}

// buildProjectPlanCommand builds a plan context for a single project.
// cmd must be for only one project.
func (p *DefaultProjectCommandBuilder) buildProjectPlanCommand(ctx *command.Context, cmd *CommentCommand) ([]command.ProjectContext, error) {
	workspace := DefaultWorkspace
	if cmd.Workspace != "" {
		workspace = cmd.Workspace
	}

	var pcc []command.ProjectContext

	ctx.Log.Debug("building plan command")
	unlockFn, err := p.WorkingDirLocker.TryLock(WorkingDirectoryRepoKey(ctx.Pull.BaseRepo), ctx.Pull.Num, workspace, DefaultRepoRelDir, cmd.ProjectName, cmd.Name, WorkingDirLockMetadataForPull(ctx.Pull))
	if err != nil {
		return pcc, err
	}
	defer unlockFn()

	ctx.Log.Debug("cloning repository")
	_, err = p.WorkingDir.Clone(ctx.Log, ctx.HeadRepo, ctx.Pull, DefaultWorkspace)
	if err != nil {
		return pcc, err
	}

	// use the default repository workspace because it is the only one guaranteed to have an atlantis.yaml,
	// other workspaces will not have the file if they are using pre_workflow_hooks to generate it dynamically
	defaultRepoDir, err := p.WorkingDir.GetWorkingDir(ctx.Pull.BaseRepo, ctx.Pull, DefaultWorkspace)
	if err != nil {
		return pcc, err
	}

	repoRelDir := DefaultRepoRelDir
	if cmd.RepoRelDir != "" {
		repoRelDir = cmd.RepoRelDir
	}

	if cmd.ProjectName == "" && cmd.RepoRelDir != "" && p.shouldIgnoreTargetedDir(ctx, defaultRepoDir, repoRelDir) {
		ctx.Log.Debug("ignoring targeted plan for dir '%s' due to autodiscover.ignore_paths", repoRelDir)
		return pcc, ErrIgnoredTargetedDir
	}

	var restrictedRegexProjects []valid.Project
	var restrictedRegexRepoCfg *valid.RepoCfg
	if p.RestrictFileList && !ctx.SkipPRModifiedFiles {
		ctx.Log.Debug("'restrict-file-list' option is set, checking modified files")
		modifiedFiles, err := p.VCSClient.GetModifiedFiles(ctx.Log, ctx.Pull.BaseRepo, ctx.Pull)
		if err != nil {
			return nil, err
		}

		if p.IncludeGitUntrackedFiles {
			ctx.Log.Debug(("'include-git-untracked-files' option is set, getting untracked files"))
			untrackedFiles, err := p.WorkingDir.GetGitUntrackedFiles(ctx.Log, ctx.HeadRepo, ctx.Pull, workspace)
			if err != nil {
				return nil, err
			}
			modifiedFiles = append(modifiedFiles, untrackedFiles...)
		}

		ctx.Log.Debug("%d files were modified in this pull request. Modified files: %v", len(modifiedFiles), modifiedFiles)

		if cmd.RepoRelDir != "" {
			ctx.Log.Debug("Command directory specified: %s", cmd.RepoRelDir)
			foundDir := false

			for _, f := range modifiedFiles {
				if filepath.Dir(f) == cmd.RepoRelDir {
					foundDir = true
				}
			}

			if !foundDir {
				return pcc, fmt.Errorf("the dir \"%s\" is not in the plan list of this pull request", cmd.RepoRelDir)
			}
		}

		if cmd.ProjectName != "" {
			ctx.Log.Debug("Command project name specified: %s", cmd.ProjectName)
			var repoConfig valid.RepoCfg

			repoConfig, err = p.ParserValidator.ParseRepoCfg(defaultRepoDir, p.GlobalCfg, ctx.Pull.BaseRepo.ID(), ctx.Pull.BaseBranch)
			if err != nil {
				return pcc, err
			}
			exactAPIProjectIdentity := ctx.API && (cmd.RepoRelDir != "" || cmd.Workspace != "")
			repoCfgProjects := repoConfig.FindProjectsByName(cmd.ProjectName)
			if exactAPIProjectIdentity {
				repoCfgProjects = repoConfig.FindProjectsByExactName(cmd.ProjectName)
			}
			notFoundFiles := modifiedFilesOutsideProjects(modifiedFiles, repoCfgProjects)

			if len(notFoundFiles) > 0 {
				return pcc, fmt.Errorf("the following directories are present in the pull request but not in the requested project:\n%s", strings.Join(notFoundFiles, "\n"))
			}
			if p.EnableRegExpCmd && !exactAPIProjectIdentity && len(repoCfgProjects) > 1 {
				restrictedRegexProjects = filterProjectsByModifiedFiles(repoCfgProjects, modifiedFiles)
				if len(restrictedRegexProjects) == 0 {
					return pcc, fmt.Errorf("no modified files match requested project %q", cmd.ProjectName)
				}
				restrictedRegexRepoCfg = &repoConfig
			}
		}
	}

	if DefaultWorkspace != workspace {
		ctx.Log.Debug("cloning repository with workspace %s", workspace)
		_, err = p.WorkingDir.Clone(ctx.Log, ctx.HeadRepo, ctx.Pull, workspace)
		if err != nil {
			return pcc, err
		}
	}
	if restrictedRegexRepoCfg != nil {
		return p.buildProjectCommandCtxWithCfg(
			ctx,
			command.Plan,
			"",
			cmd.Flags,
			defaultRepoDir,
			repoRelDir,
			workspace,
			cmd.Verbose,
			restrictedRegexProjects,
			restrictedRegexRepoCfg,
		)
	}

	return p.buildProjectCommandCtx(
		ctx,
		command.Plan,
		"",
		cmd.ProjectName,
		cmd.Flags,
		defaultRepoDir,
		repoRelDir,
		workspace,
		ctx.API && cmd.RepoRelDir != "",
		ctx.API && cmd.Workspace != "",
		cmd.Verbose,
	)
}

// getCfg returns the atlantis.yaml config (if it exists) for this project. If
// there is no config, then projectCfg and repoCfg will be nil.
func (p *DefaultProjectCommandBuilder) getCfg(ctx *command.Context, projectName string, dir string, workspace string, repoDir string, filterProjectDir bool, filterProjectWorkspace bool) (projectsCfg []valid.Project, repoCfg *valid.RepoCfg, err error) {
	repoCfgFile := p.GlobalCfg.RepoConfigFile(ctx.Pull.BaseRepo.ID())
	hasRepoCfg, err := p.ParserValidator.HasRepoCfg(repoDir, repoCfgFile)
	if err != nil {
		err = fmt.Errorf("looking for '%s' file in '%s': %w", repoCfgFile, repoDir, err)
		return
	}
	if !hasRepoCfg {
		if projectName != "" {
			err = fmt.Errorf("cannot specify a project name unless an %s file exists to configure projects", repoCfgFile)
			return
		}
		return
	}

	var repoConfig valid.RepoCfg
	repoConfig, err = p.ParserValidator.ParseRepoCfg(repoDir, p.GlobalCfg, ctx.Pull.BaseRepo.ID(), ctx.Pull.BaseBranch)
	if err != nil {
		return
	}
	repoCfg = &repoConfig

	// If they've specified a project by name we look it up. Otherwise we
	// use the dir and workspace.
	if projectName != "" {
		if filterProjectDir || filterProjectWorkspace || ctx.ExactProjectNameMatching {
			projectsCfg = repoCfg.FindProjectsByExactName(projectName)
		} else if p.EnableRegExpCmd {
			projectsCfg = repoCfg.FindProjectsByName(projectName)
		} else {
			if p := repoCfg.FindProjectByName(projectName); p != nil {
				projectsCfg = append(projectsCfg, *p)
			}
		}
		projectsWithName := len(projectsCfg)
		if filterProjectDir {
			cleanDir := filepath.Clean(dir)
			projectsCfg = slices.DeleteFunc(projectsCfg, func(p valid.Project) bool {
				return filepath.Clean(p.Dir) != cleanDir
			})
		}
		if filterProjectWorkspace {
			projectsCfg = slices.DeleteFunc(projectsCfg, func(p valid.Project) bool {
				return p.Workspace != workspace
			})
		}
		if len(projectsCfg) == 0 {
			if p.SilenceNoProjects && len(repoConfig.Projects) > 0 {
				ctx.Log.Debug("no project with name '%s' found but silencing the error", projectName)
			} else if projectsWithName > 0 && (filterProjectDir || filterProjectWorkspace) {
				err = fmt.Errorf("no project with name '%s' is defined in '%s' for dir: '%s' workspace: '%s'", projectName, repoCfgFile, dir, workspace)
			} else {
				err = fmt.Errorf("no project with name '%s' is defined in '%s'", projectName, repoCfgFile)
			}
			return
		}
		return
	}

	// Check if dir contains glob pattern characters for pattern matching
	if valid.ContainsDirGlobPattern(dir) {
		// Use glob pattern matching
		projCfgs := repoCfg.FindProjectsByDirPatternWorkspace(dir, workspace)
		if len(projCfgs) == 0 {
			return
		}
		// For glob patterns, multiple matches are expected and allowed
		projectsCfg = projCfgs
		return
	}

	// Exact directory matching
	projCfgs := repoCfg.FindProjectsByDirWorkspace(dir, workspace)
	if len(projCfgs) == 0 {
		if filterProjectDir {
			configuredOnAnotherBranch, branchErr := p.pathConfiguredOnlyOnAnotherBranch(ctx, repoDir, repoConfig, dir)
			if branchErr != nil {
				err = branchErr
				return
			}
			if configuredOnAnotherBranch {
				err = fmt.Errorf("no project is defined in '%s' for dir: '%s' on branch: '%s'", repoCfgFile, dir, ctx.Pull.BaseBranch)
				return
			}
		}
		return
	}
	if len(projCfgs) > 1 {
		err = fmt.Errorf("must specify project name: more than one project defined in '%s' matched dir: '%s' workspace: '%s'", repoCfgFile, dir, workspace)
		return
	}
	projectsCfg = projCfgs
	return
}

func (p *DefaultProjectCommandBuilder) pathConfiguredOnlyOnAnotherBranch(ctx *command.Context, repoDir string, repoConfig valid.RepoCfg, dir string) (bool, error) {
	cleanDir := filepath.Clean(dir)
	if len(repoConfig.FindProjectsByDir(cleanDir)) > 0 {
		return false, nil
	}
	unfilteredRepoConfig, err := p.ParserValidator.ParseRepoCfg(repoDir, p.GlobalCfg, ctx.Pull.BaseRepo.ID(), "")
	if err != nil {
		return false, err
	}
	return len(unfilteredRepoConfig.FindProjectsByDir(cleanDir)) > 0, nil
}

func (p *DefaultProjectCommandBuilder) findPendingPlans(ctx *command.Context, name command.Name) ([]PendingPlan, error) {
	if p.DurablePlans != nil {
		return p.findDurablePlans(ctx, name)
	}
	pullDir, err := p.WorkingDir.GetPullDir(ctx.Pull.BaseRepo, ctx.Pull)
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, err
		}
		// Working dir is gone (e.g. container restart with emptyDir). Try to
		// recover via the plan store.
		ctx.Log.Info("pull directory missing, attempting to restore plans")
		pullDir, err = p.restorePlansFromStore(ctx)
		if err != nil {
			return nil, err
		}
	}

	return p.PendingPlanFinder.Find(pullDir)
}

// findDurablePlans selects projects from saved plan metadata. Checkouts
// supply project configuration and execution directories.
func (p *DefaultProjectCommandBuilder) findDurablePlans(ctx *command.Context, name command.Name) ([]PendingPlan, error) {
	saved, err := p.DurablePlans.Records.PendingPlanArtifacts(ctx.Pull.BaseRepo, ctx.Pull.Num, &ctx.Pull)
	if err != nil {
		return nil, fmt.Errorf("listing saved plans: %w", err)
	}
	var plans []PendingPlan
	for _, artifact := range saved {
		if name == command.Apply {
			if ctx.PullStatus == nil {
				continue
			}
			status := findProjectInPullStatus(ctx.PullStatus, artifact.Workspace, artifact.Directory, artifact.ProjectName)
			// Both hashes are empty when the workflow wrote no plan file.
			if status == nil || status.PlanHash != artifact.PlanHash || !statusAllowedForDiscoveredPlan(status.Status) {
				continue
			}
		}
		if _, err := p.getOrCloneRecoveryWorkspace(ctx, DefaultWorkspace); err != nil {
			return nil, err
		}
		if _, err := p.getOrCloneRecoveryWorkspace(ctx, artifact.Workspace); err != nil {
			return nil, err
		}
		plans = append(plans, PendingPlan{
			RepoRelDir: artifact.Directory, Workspace: artifact.Workspace,
			ProjectName: artifact.ProjectName,
		})
	}
	return plans, nil
}

func (p *DefaultProjectCommandBuilder) getOrCloneRecoveryWorkspace(ctx *command.Context, workspace string) (string, error) {
	dir, err := p.WorkingDir.GetWorkingDir(ctx.Pull.BaseRepo, ctx.Pull, workspace)
	if errors.Is(err, os.ErrNotExist) {
		return p.WorkingDir.Clone(ctx.Log, ctx.HeadRepo, ctx.Pull, workspace)
	}
	return dir, err
}

// buildAllProjectCommandsByPlan builds contexts for a command for every project that has
// pending plans in this ctx.
func (p *DefaultProjectCommandBuilder) buildAllProjectCommandsByPlan(ctx *command.Context, commentCmd *CommentCommand) ([]command.ProjectContext, error) {
	plans, err := p.findPendingPlans(ctx, commentCmd.Name)
	if err != nil {
		return nil, err
	}

	// The pull directory can exist on this replica without holding every plan:
	// an earlier event may have created it, other projects may have been
	// planned on another replica, or the plans may have been removed while the
	// authoritative copy still lives in the external store. That is the common
	// case with more than one replica, where the apply can land on a different
	// replica than the plan did. Restore and look again before giving up,
	// otherwise the apply fails with "plan file is missing" even though the
	// plan is in the store.
	if missingPlanFiles(ctx.PullStatus, plans) {
		ctx.Log.Info("plans in pull status are missing from pull directory, attempting to restore plans")
		restoredDir, restoreErr := p.restorePlansFromStore(ctx)
		if restoreErr != nil {
			// Nothing to restore. Keep the empty plan list so the caller
			// reports the usual "plan file is missing" error.
			if !errors.Is(restoreErr, os.ErrNotExist) {
				return nil, restoreErr
			}
		} else {
			pullDir = restoredDir
			plans, err = p.PendingPlanFinder.Find(pullDir)
			if err != nil {
				return nil, err
			}
		}
	}

	// use the default repository workspace because it is the only one guaranteed to have an atlantis.yaml,
	// other workspaces will not have the file if they are using pre_workflow_hooks to generate it dynamically
	defaultRepoDir, err := p.WorkingDir.GetWorkingDir(ctx.Pull.BaseRepo, ctx.Pull, DefaultWorkspace)
	if err != nil {
		return nil, err
	}

	// Parse config file to check autodiscover.ignore_paths.
	// During plan, getMergedProjectCfgs calls isAutoDiscoverPathIgnored to
	// filter ignored paths, but PendingPlanFinder only filters
	// .terragrunt-cache. Apply the same ignore_paths filtering here so
	// apply doesn't pick up .tfplan files in paths that should be ignored
	// (e.g. .terraform/modules/).
	repoCfg, _, err := p.parseRepoCfg(ctx, defaultRepoDir)
	if err != nil {
		return nil, err
	}

	// Filter out untracked plan files in paths matching autodiscover.ignore_paths,
	// but only when autodiscovery is active, matching the plan-path behavior in
	// getMergedProjectCfgs. Preserve ignored-path plans already present in pull
	// status because Atlantis created those plans through an explicit command.
	if p.autoDiscoverModeEnabled(ctx, repoCfg) {
		configuredProjDirs := make(map[string]bool)
		for _, configProj := range repoCfg.Projects {
			configuredProjDirs[filepath.Clean(configProj.Dir)] = true
		}
		var filteredPlans []PendingPlan
		for _, plan := range plans {
			path := filepath.Clean(plan.RepoRelDir)
			if !configuredProjDirs[path] && p.isAutoDiscoverPathIgnored(ctx, repoCfg, path) && !pendingPlanInPullStatus(ctx, plan) {
				ctx.Log.Debug("ignoring plan in '%s' due to autodiscover.ignore_paths", plan.RepoRelDir)
				continue
			}
			filteredPlans = append(filteredPlans, plan)
		}
		plans = filteredPlans
	}

	if commentCmd.Name == command.Apply {
		hasActivePlan := false
		if p.WorkingDirLocker != nil {
			hasActivePlan = p.WorkingDirLocker.HasCommandLock(WorkingDirectoryRepoKey(ctx.Pull.BaseRepo), ctx.Pull.Num, command.Plan)
		}
		if err := ValidatePlansForApplyWithActivePlan(ctx, plans, hasActivePlan); err != nil {
			return nil, err
		}
	}

	var cmds []command.ProjectContext
	for _, plan := range plans {
		// Lock all the directories we need to run the command in
		unlockFn, err := p.WorkingDirLocker.TryLock(WorkingDirectoryRepoKey(ctx.Pull.BaseRepo), ctx.Pull.Num, plan.Workspace, plan.RepoRelDir, plan.ProjectName, commentCmd.Name, WorkingDirLockMetadataForPull(ctx.Pull))
		if err != nil {
			return nil, err
		}
		defer unlockFn()
		commentCmds, err := p.buildProjectCommandCtx(ctx, commentCmd.CommandName(), commentCmd.SubName, plan.ProjectName, commentCmd.Flags, defaultRepoDir, plan.RepoRelDir, plan.Workspace, false, false, commentCmd.Verbose)
		if err != nil {
			return nil, fmt.Errorf("building command for dir '%s': %w", plan.RepoRelDir, err)
		}
		if commentCmd.Name == command.Apply && p.DurablePlans == nil {
			planBasePath := filepath.Join(plan.planRepoDir(), plan.RepoRelDir)
			planPath, err := pendingPlanFilePath(plan)
			if err != nil {
				return nil, fmt.Errorf("validating plan path for dir %q: %w", plan.RepoRelDir, err)
			}
			planHash, err := hashFile(planBasePath, planPath)
			if err != nil {
				return nil, fmt.Errorf("hashing plan for dir '%s': %w", plan.RepoRelDir, err)
			}
			for i := range commentCmds {
				commentCmds[i].ExpectedPlanHash = planHash
			}
		}
		cmds = append(cmds, commentCmds...)
	}

	sort.Slice(cmds, func(i, j int) bool {
		return cmds[i].ExecutionOrderGroup < cmds[j].ExecutionOrderGroup
	})

	return cmds, nil
}

// ValidatePlansForApply ensures discovered plans are valid for the current PR head.
// When plans are found, validates each against current-head PullStatus.
// When no plans are found, fails if no current PullStatus exists or if it is stale.
func ValidatePlansForApply(ctx *command.Context, plans []PendingPlan) error {
	return ValidatePlansForApplyWithActivePlan(ctx, plans, false)
}

func ValidatePlansForApplyWithActivePlan(ctx *command.Context, plans []PendingPlan, hasActivePlan bool) error {
	return ValidatePlansForApplyWithCurrentPull(ctx, plans, hasActivePlan, ctx.Pull)
}

// ValidatePlansForApplyWithCurrentHead validates plans against an authoritative
// current head. This lets apply refresh the live PR head under the apply lock
// before generic builder validation instead of trusting the command-start pull
// snapshot.
func ValidatePlansForApplyWithCurrentHead(ctx *command.Context, plans []PendingPlan, hasActivePlan bool, currentHead string) error {
	currentPull := ctx.Pull
	currentPull.HeadCommit = currentHead
	return ValidatePlansForApplyWithCurrentPull(ctx, plans, hasActivePlan, currentPull)
}

// ValidatePlansForApplyWithCurrentPull validates plans against an authoritative
// current pull identity. This lets apply refresh the live PR head/base under the
// apply lock before generic builder validation instead of trusting the
// command-start pull snapshot.
func ValidatePlansForApplyWithCurrentPull(ctx *command.Context, plans []PendingPlan, hasActivePlan bool, currentPull models.PullRequest) error {
	if currentPull.HeadCommit != "" || currentPull.BaseBranch != "" {
		ctxCopy := *ctx
		if currentPull.HeadCommit != "" {
			ctxCopy.Pull.HeadCommit = currentPull.HeadCommit
		}
		if currentPull.BaseBranch != "" {
			ctxCopy.Pull.BaseBranch = currentPull.BaseBranch
		}
		ctx = &ctxCopy
	}
	if hasActivePlan {
		return fmt.Errorf("a plan is currently running for this pull request; wait for it to finish before applying")
	}
	if len(plans) > 0 {
		return validateFoundPlans(ctx, plans)
	}
	return validateNoPlansFound(ctx, hasActivePlan)
}

func validateFoundPlans(ctx *command.Context, plans []PendingPlan) error {
	if ctx.PullStatus == nil {
		return fmt.Errorf("no recorded plan status found; run `atlantis plan` before apply")
	}

	if err := pullStatusApplyEligibilityError(ctx.Pull, ctx.PullStatus.Pull, "plans"); err != nil {
		return err
	}

	planKeys := make(map[applyPlanKey]struct{}, len(plans))
	for _, plan := range plans {
		planKeys[newApplyPlanKey(plan.Workspace, plan.RepoRelDir, plan.ProjectName)] = struct{}{}
		proj := findProjectInPullStatus(ctx.PullStatus, plan.Workspace, plan.RepoRelDir, plan.ProjectName)
		if proj == nil {
			return fmt.Errorf(
				"plan file found for dir %q workspace %q project %q but no matching plan status exists; run `atlantis plan`",
				plan.RepoRelDir, plan.Workspace, plan.ProjectName,
			)
		}
		if !statusAllowedForDiscoveredPlan(proj.Status) {
			return fmt.Errorf(
				"plan for dir %q workspace %q project %q has status %q and cannot be applied; run `atlantis plan`",
				plan.RepoRelDir, plan.Workspace, plan.ProjectName, proj.Status.String(),
			)
		}
	}

	return validatePullStatusHasPlanFiles(ctx.PullStatus, planKeys)
}

func validateNoPlansFound(ctx *command.Context, hasActivePlan bool) error {
	if ctx.PullStatus == nil {
		return fmt.Errorf("no current plan status found; run `atlantis plan` before apply")
	}

	if err := pullStatusApplyEligibilityError(ctx.Pull, ctx.PullStatus.Pull, "recorded plan status"); err != nil {
		return err
	}

	return validatePullStatusHasPlanFiles(ctx.PullStatus, nil)
}

func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// statusAllowedForDiscoveredPlan returns true if a discovered .tfplan file
// with this status is valid to build an apply command for. Includes
// PlannedNoChangesPlanStatus (no-op plan can leave a .tfplan on disk) and
// ErroredPolicyCheckStatus (let apply build the command and fail through
// existing per-project apply-requirement handling).
func statusAllowedForDiscoveredPlan(status models.ProjectPlanStatus) bool {
	switch status {
	case models.PlannedPlanStatus, models.PassedPolicyCheckStatus, models.ErroredApplyStatus,
		models.PlannedNoChangesPlanStatus, models.ErroredPolicyCheckStatus:
		return true
	default:
		return false
	}
}

func statusRequiresPlanFileForGenericApply(status models.ProjectPlanStatus) bool {
	switch status {
	case models.PlannedPlanStatus, models.PassedPolicyCheckStatus, models.ErroredApplyStatus,
		models.ErroredPolicyCheckStatus:
		return true
	default:
		return false
	}
}

func statusBlocksGenericApplyWithoutPlan(status models.ProjectPlanStatus) bool {
	switch status {
	case models.ErroredPlanStatus:
		return true
	default:
		return false
	}
}

func statusIsSafeWithoutPlanFile(status models.ProjectPlanStatus) bool {
	switch status {
	case models.PlannedNoChangesPlanStatus, models.AppliedPlanStatus, models.DiscardedPlanStatus:
		return true
	default:
		return false
	}
}

type applyPlanKey struct {
	workspace   string
	repoRelDir  string
	projectName string
}

func newApplyPlanKey(workspace, repoRelDir, projectName string) applyPlanKey {
	return applyPlanKey{
		workspace:   workspace,
		repoRelDir:  filepath.Clean(repoRelDir),
		projectName: projectName,
	}
}

// missingPlanFiles reports whether a project in the pull status needs a plan
// file that is not among plans. Without a pull status it falls back to
// whether no plans were found at all.
func missingPlanFiles(pullStatus *models.PullStatus, plans []PendingPlan) bool {
	if pullStatus == nil {
		return len(plans) == 0
	}
	planKeys := make(map[applyPlanKey]struct{}, len(plans))
	for _, plan := range plans {
		planKeys[newApplyPlanKey(plan.Workspace, plan.RepoRelDir, plan.ProjectName)] = struct{}{}
	}
	for _, proj := range pullStatus.Projects {
		if _, ok := planKeys[newApplyPlanKey(proj.Workspace, proj.RepoRelDir, proj.ProjectName)]; ok {
			continue
		}
		if statusRequiresPlanFileForGenericApply(proj.Status) {
			return true
		}
	}
	return false
}

func validatePullStatusHasPlanFiles(pullStatus *models.PullStatus, planKeys map[applyPlanKey]struct{}) error {
	for _, proj := range pullStatus.Projects {
		if _, ok := planKeys[newApplyPlanKey(proj.Workspace, proj.RepoRelDir, proj.ProjectName)]; ok {
			continue
		}
		if statusRequiresPlanFileForGenericApply(proj.Status) {
			return fmt.Errorf(
				"plan file is missing for dir %q workspace %q project %q with status %q; run `atlantis plan`",
				proj.RepoRelDir, proj.Workspace, proj.ProjectName, proj.Status.String(),
			)
		}
		if statusBlocksGenericApplyWithoutPlan(proj.Status) {
			return fmt.Errorf(
				"plan for dir %q workspace %q project %q errored and cannot be applied without a plan file; run `atlantis plan`",
				proj.RepoRelDir, proj.Workspace, proj.ProjectName,
			)
		}
		if statusIsSafeWithoutPlanFile(proj.Status) {
			continue
		}
		return fmt.Errorf(
			"plan for dir %q workspace %q project %q has status %q and cannot be applied without a plan file; run `atlantis plan`",
			proj.RepoRelDir, proj.Workspace, proj.ProjectName, proj.Status.String(),
		)
	}
	return nil
}

func findProjectInPullStatus(pullStatus *models.PullStatus, workspace, repoRelDir, projectName string) *models.ProjectStatus {
	cleanDir := filepath.Clean(repoRelDir)
	for i := range pullStatus.Projects {
		proj := &pullStatus.Projects[i]
		if proj.Workspace != workspace || filepath.Clean(proj.RepoRelDir) != cleanDir {
			continue
		}
		if projectName != "" {
			if proj.ProjectName == projectName {
				return proj
			}
			continue
		}
		if proj.ProjectName == "" {
			return proj
		}
	}
	return nil
}

// buildProjectCommand builds an command for the single project
// identified by cmd except plan.
func (p *DefaultProjectCommandBuilder) buildProjectCommand(ctx *command.Context, cmd *CommentCommand) ([]command.ProjectContext, error) {
	workspace := DefaultWorkspace
	if cmd.Workspace != "" {
		workspace = cmd.Workspace
	}

	var projCtx []command.ProjectContext
	repoRelDir := DefaultRepoRelDir
	if cmd.RepoRelDir != "" {
		repoRelDir = cmd.RepoRelDir
	}

	if p.ShouldIgnoreTargetedDir(ctx, cmd) {
		ctx.Log.Debug("ignoring targeted command for dir '%s' due to autodiscover.ignore_paths", repoRelDir)
		return projCtx, ErrIgnoredTargetedDir
	}

	// use the default repository workspace because it is the only one guaranteed to have an atlantis.yaml,
	// other workspaces will not have the file if they are using pre_workflow_hooks to generate it dynamically
	var repoDir string
	var err error
	if cmd.Name.IsInspection() {
		unlock, lockErr := p.WorkingDirLocker.TryLockCheckout(WorkingDirectoryRepoKey(ctx.Pull.BaseRepo), ctx.Pull.Num, DefaultWorkspace, cmd.Name, WorkingDirLockMetadataForPull(ctx.Pull))
		if lockErr != nil {
			return nil, lockErr
		}
		defer unlock()

		repoDir, err = p.WorkingDir.Clone(ctx.Log, ctx.HeadRepo, ctx.Pull, DefaultWorkspace)
		if err != nil {
			return nil, err
		}
	} else {
		repoDir, err = p.WorkingDir.GetWorkingDir(ctx.Pull.BaseRepo, ctx.Pull, DefaultWorkspace)
	}
	recoverDurablePlan := p.DurablePlans != nil && cmd.Name == command.Apply
	recloned := false
	if errors.Is(err, os.ErrNotExist) {
		// Re-clone only if the plan store can recover plans externally.
		// LocalPlanStore signals this via ErrRestoreNotSupported; external
		// stores (S3) return nil and Load restores the plan in doApply before
		// plan validation (this path does not call RestorePlans).
		if !recoverDurablePlan && errors.Is(p.PlanStore.RestorePlans("", "", "", 0), runtime.ErrRestoreNotSupported) {
			return projCtx, errors.New("no working directory found–did you run plan?")
		}
		ctx.Log.Info("working directory missing, re-cloning repo for apply")
		repoDir, err = p.WorkingDir.Clone(ctx.Log, ctx.HeadRepo, ctx.Pull, DefaultWorkspace)
		if err != nil {
			return projCtx, fmt.Errorf("re-cloning repo for apply: %w", err)
		}
		recloned = true
	} else if err != nil {
		return projCtx, err
	}

	if cmd.ProjectName == "" && cmd.RepoRelDir != "" && p.shouldIgnoreTargetedDir(ctx, repoDir, repoRelDir) {
		ctx.Log.Debug("ignoring targeted command for dir '%s' due to autodiscover.ignore_paths", repoRelDir)
		return projCtx, ErrIgnoredTargetedDir
	}

	if !cmd.Name.IsInspection() {
		unlock, lockErr := p.WorkingDirLocker.TryLock(WorkingDirectoryRepoKey(ctx.Pull.BaseRepo), ctx.Pull.Num, workspace, DefaultRepoRelDir, cmd.ProjectName, cmd.Name, WorkingDirLockMetadataForPull(ctx.Pull))
		if lockErr != nil {
			return projCtx, lockErr
		}
		defer unlock()
	}

	projCtx, err = p.buildProjectCommandCtx(
		ctx,
		cmd.Name,
		cmd.SubName,
		cmd.ProjectName,
		cmd.Flags,
		repoDir,
		repoRelDir,
		workspace,
		ctx.API && cmd.RepoRelDir != "",
		ctx.API && cmd.Workspace != "",
		cmd.Verbose,
	)
	if err != nil {
		return projCtx, err
	}
	if recoverDurablePlan {
		for i := range projCtx {
			workspace := projCtx[i].Workspace
			if _, err := p.getOrCloneRecoveryWorkspace(ctx, workspace); err != nil {
				return nil, fmt.Errorf("opening workspace %q for apply: %w", workspace, err)
			}
		}
	} else if recloned {
		if err := p.cloneMissingWorkspaces(ctx, projCtx); err != nil {
			return nil, err
		}
	}
	if cmd.Name == command.Apply && p.DurablePlans == nil {
		if err := p.setExpectedPlanHashes(ctx, projCtx); err != nil {
			return nil, err
		}
	}
	return projCtx, nil
}

// cloneMissingWorkspaces checks out any workspace a resolved project needs that
// isn't on disk yet. Recovering from a lost clone can only restore the default
// workspace up front, since a project's workspace comes from atlantis.yaml and
// that file is only readable once the default checkout exists. A targeted
// command addressing a project by name (`-p`) supplies no workspace at all, so
// a project pinned to a non-default workspace would otherwise never be cloned.
func (p *DefaultProjectCommandBuilder) cloneMissingWorkspaces(ctx *command.Context, projCtxs []command.ProjectContext) error {
	cloned := map[string]bool{DefaultWorkspace: true}
	for _, projCtx := range projCtxs {
		workspace := projCtx.Workspace
		if workspace == "" || cloned[workspace] {
			continue
		}
		cloned[workspace] = true
		if _, err := p.WorkingDir.Clone(ctx.Log, ctx.HeadRepo, ctx.Pull, workspace); err != nil {
			return fmt.Errorf("re-cloning workspace %q for apply: %w", workspace, err)
		}
	}
	return nil
}

func (p *DefaultProjectCommandBuilder) setExpectedPlanHashes(ctx *command.Context, projCtxs []command.ProjectContext) error {
	for i := range projCtxs {
		repoDir, err := p.WorkingDir.GetWorkingDir(ctx.Pull.BaseRepo, ctx.Pull, projCtxs[i].Workspace)
		if err != nil {
			return fmt.Errorf("getting working directory for workspace %q: %w", projCtxs[i].Workspace, err)
		}
		absPath := filepath.Join(repoDir, projCtxs[i].RepoRelDir)
		planPath, err := safePlanFilePath(projCtxs[i], absPath)
		if err != nil {
			return fmt.Errorf("validating plan path for dir %q: %w", projCtxs[i].RepoRelDir, err)
		}
		planHash, err := hashFile(runtime.GetPlanFileDir(projCtxs[i], absPath), planPath)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return fmt.Errorf("hashing plan for dir '%s': %w", projCtxs[i].RepoRelDir, err)
		}
		projCtxs[i].ExpectedPlanHash = planHash
	}
	return nil
}

// buildProjectCommandCtx builds a context for a single or several projects identified
// by the parameters.
func (p *DefaultProjectCommandBuilder) buildProjectCommandCtx(ctx *command.Context,
	cmd command.Name,
	subCmd string,
	projectName string,
	commentFlags []string,
	repoDir string,
	repoRelDir string,
	workspace string,
	filterProjectDir bool,
	filterProjectWorkspace bool,
	verbose bool) ([]command.ProjectContext, error) {

	matchingProjects, repoCfgPtr, err := p.getCfg(ctx, projectName, repoRelDir, workspace, repoDir, filterProjectDir, filterProjectWorkspace)
	if err != nil {
		return []command.ProjectContext{}, err
	}
	return p.buildProjectCommandCtxWithCfg(ctx, cmd, subCmd, commentFlags, repoDir, repoRelDir, workspace, verbose, matchingProjects, repoCfgPtr)
}

func (p *DefaultProjectCommandBuilder) buildProjectCommandCtxWithCfg(ctx *command.Context,
	cmd command.Name,
	subCmd string,
	commentFlags []string,
	repoDir string,
	repoRelDir string,
	workspace string,
	verbose bool,
	matchingProjects []valid.Project,
	repoCfgPtr *valid.RepoCfg) ([]command.ProjectContext, error) {
	var projCtxs []command.ProjectContext
	var projCfg valid.MergedProjectCfg
	automerge := p.EnableAutoMerge
	parallelApply := p.EnableParallelApply
	parallelPlan := p.EnableParallelPlan
	abortOnExecutionOrderFail := DefaultAbortOnExecutionOrderFail
	if repoCfgPtr != nil {
		if repoCfgPtr.Automerge != nil {
			automerge = *repoCfgPtr.Automerge
		}
		if repoCfgPtr.ParallelApply != nil {
			parallelApply = *repoCfgPtr.ParallelApply
		}
		if repoCfgPtr.ParallelPlan != nil {
			parallelPlan = *repoCfgPtr.ParallelPlan
		}
		abortOnExecutionOrderFail = repoCfgPtr.AbortOnExecutionOrderFail
	}

	if len(matchingProjects) > 0 {
		// Override any dir/workspace defined on the comment with what was
		// defined in config. This shouldn't matter since we don't allow comments
		// with both project name and dir/workspace.
		for _, mp := range matchingProjects {
			ctx.Log.Debug("Merging config for project at dir: '%s' workspace: '%s'", mp.Dir, mp.Workspace)
			projCfg = p.GlobalCfg.MergeProjectCfg(ctx.Log, ctx.Pull.BaseRepo.ID(), mp, *repoCfgPtr)
			repoRelDir = projCfg.RepoRelDir
			workspace = projCfg.Workspace

			projCtxs = append(projCtxs,
				p.ProjectCommandContextBuilder.BuildProjectContext(
					ctx,
					cmd,
					subCmd,
					projCfg,
					commentFlags,
					repoDir,
					automerge,
					parallelApply,
					parallelPlan,
					verbose,
					abortOnExecutionOrderFail,
					p.TerraformExecutor,
				)...)
		}
	} else {
		// Ignore the project if silenced with projects set in the repo config
		if p.SilenceNoProjects && repoCfgPtr != nil && len(repoCfgPtr.Projects) > 0 {
			ctx.Log.Debug("silencing is in effect, project will be ignored")
			return []command.ProjectContext{}, nil
		}

		projCfg = p.GlobalCfg.DefaultProjCfg(ctx.Log, ctx.Pull.BaseRepo.ID(), repoRelDir, workspace)
		projCtxs = append(projCtxs,
			p.ProjectCommandContextBuilder.BuildProjectContext(
				ctx,
				cmd,
				subCmd,
				projCfg,
				commentFlags,
				repoDir,
				automerge,
				parallelApply,
				parallelPlan,
				verbose,
				abortOnExecutionOrderFail,
				p.TerraformExecutor,
			)...)
	}

	if err := p.validateWorkspaceAllowed(repoCfgPtr, repoRelDir, workspace); err != nil {
		return []command.ProjectContext{}, err
	}

	// Filter projects to only include ones the user is authorized for
	return filterProjectContextsByTeamAllowlist(p.withLocalSharePlanDir(projCtxs), repoDir, ctx.FailOnTeamAllowlistDenied)
}

func filterProjectContextsByTeamAllowlist(projCtxs []command.ProjectContext, repoDir string, failOnDenied bool) ([]command.ProjectContext, error) {
	authorized := make([]command.ProjectContext, 0, len(projCtxs))
	for _, projCtx := range projCtxs {
		if projCtx.TeamAllowlistChecker == nil || !projCtx.TeamAllowlistChecker.HasRules() {
			authorized = append(authorized, projCtx)
			continue
		}
		allowlistCtx := models.TeamAllowlistCheckerContext{
			BaseRepo:           projCtx.BaseRepo,
			CommandName:        projCtx.CommandName.String(),
			EscapedCommentArgs: projCtx.EscapedCommentArgs,
			HeadRepo:           projCtx.HeadRepo,
			Log:                projCtx.Log,
			Pull:               projCtx.Pull,
			ProjectName:        projCtx.ProjectName,
			RepoDir:            repoDir,
			RepoRelDir:         projCtx.RepoRelDir,
			User:               projCtx.User,
			Verbose:            projCtx.Verbose,
			Workspace:          projCtx.Workspace,
			API:                projCtx.API,
		}
		if projCtx.TeamAllowlistChecker.IsCommandAllowedForAnyTeam(allowlistCtx, projCtx.User.Teams, projCtx.CommandName.String()) {
			authorized = append(authorized, projCtx)
			continue
		}
		if failOnDenied {
			return nil, fmt.Errorf("%w: %s is not authorized for project %q in %q workspace %q", ErrTeamAllowlistDenied, projCtx.CommandName, projCtx.ProjectName, projCtx.RepoRelDir, projCtx.Workspace)
		}
	}
	return authorized, nil
}

func modifiedFilesOutsideProjects(modifiedFiles []string, projects []valid.Project) []string {
	projectDirs := make(map[string]struct{}, len(projects))
	for _, project := range projects {
		projectDirs[filepath.Clean(project.Dir)] = struct{}{}
	}

	var notFoundFiles []string
	for _, file := range modifiedFiles {
		dir := filepath.Clean(filepath.Dir(file))
		if _, ok := projectDirs[dir]; !ok {
			notFoundFiles = append(notFoundFiles, filepath.Dir(file))
		}
	}
	return notFoundFiles
}

func filterProjectsByModifiedFiles(projects []valid.Project, modifiedFiles []string) []valid.Project {
	modifiedDirs := make(map[string]struct{}, len(modifiedFiles))
	for _, file := range modifiedFiles {
		modifiedDirs[filepath.Clean(filepath.Dir(file))] = struct{}{}
	}

	var filtered []valid.Project
	for _, project := range projects {
		if _, ok := modifiedDirs[filepath.Clean(project.Dir)]; ok {
			filtered = append(filtered, project)
		}
	}
	return filtered
}

// validateWorkspaceAllowed returns an error if repoCfg defines projects in
// repoRelDir but none of them use workspace. We want this to be an error
// because if users have gone to the trouble of defining projects in repoRelDir
// then it's likely that if we're running a command for a workspace that isn't
// defined then they probably just typed the workspace name wrong.
func (p *DefaultProjectCommandBuilder) validateWorkspaceAllowed(repoCfg *valid.RepoCfg, repoRelDir string, workspace string) error {
	if repoCfg == nil {
		return nil
	}

	return repoCfg.ValidateWorkspaceAllowed(repoRelDir, workspace)
}
