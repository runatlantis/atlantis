// Copyright 2017 HootSuite Media Inc.
// SPDX-License-Identifier: Apache-2.0
// Modified hereafter by contributors to runatlantis/atlantis.

package events

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/moby/patternmatcher"
	"github.com/runatlantis/atlantis/server/core/runtime"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/logging"
	"github.com/runatlantis/atlantis/server/utils"
)

const workingDirPrefix = "repos"

const prSourceRemote = "source"

var errInvalidManagedPath = errors.New("invalid managed path")

// gitLocks holds per-clone-dir locks: "repo-lock/<cloneDir>" -> *sync.RWMutex (read for steps, write for clone/reset/merge), "ref-lock/<cloneDir>" -> *sync.Mutex (serialize fetch).
var gitLocks sync.Map

// pendingMerge coordinates parallel goroutines that all detect divergence at
// the same time. The leader performs the actual merge while followers wait on
// the done channel for the result — no write-lock contention between them.
type pendingMerge struct {
	done   chan struct{} // closed when the merge completes
	merged bool          // whether a merge was actually performed
	err    error         // error from the merge, if any
}

var pendingMerges sync.Map

//go:generate go tool pegomock generate github.com/runatlantis/atlantis/server/events --package mocks -o mocks/mock_working_dir.go WorkingDir
//go:generate go tool pegomock generate github.com/runatlantis/atlantis/server/events --package events WorkingDir

// WorkingDir handles the workspace on disk for running commands.
type WorkingDir interface {
	// Clone git clones headRepo, checks out the branch and then returns the
	// absolute path to the root of the cloned repo.
	Clone(logger logging.SimpleLogging, headRepo models.Repo, p models.PullRequest, workspace string) (string, error)
	// MergeAgain refreshes the working tree if the base branch has advanced since
	// the last clone/merge. Returns true if the working tree was updated — either
	// because this goroutine performed the merge or because a concurrent goroutine
	// did so and the result was shared.
	MergeAgain(logger logging.SimpleLogging, headRepo models.Repo, p models.PullRequest, workspace string) (bool, error)
	// GetWorkingDir returns the path to the workspace for this repo and pull.
	// If workspace does not exist on disk, error will be of type os.IsNotExist.
	GetWorkingDir(r models.Repo, p models.PullRequest, workspace string) (string, error)
	// HasDiverged checks if the checkout has diverged from the base branch.
	// When autoplanWhenModified patterns are provided, only divergence affecting
	// files matching those patterns is considered. When patterns are empty,
	// any divergence is reported.
	HasDiverged(logger logging.SimpleLogging, cloneDir string, projectPath string, autoplanWhenModified []string, pullRequest models.PullRequest, planBaseCommit string) bool
	// HasDivergedFromPullHead checks if the pull request head has diverged from
	// the base branch.
	HasDivergedFromPullHead(logger logging.SimpleLogging, cloneDir string, projectPath string, autoplanWhenModified []string, pullRequest models.PullRequest) bool
	// GetDivergedFiles compares the base branch with the saved merge parents
	// or the current checkout. When merge checkout is disabled there is no divergence
	// check, so this returns no files and no error.
	GetDivergedFiles(logger logging.SimpleLogging, cloneDir string, pullRequest models.PullRequest, planBaseCommit string) ([]string, error)
	// GetDivergedFilesFromPullHead returns the files changed on the base branch
	// since the pull request head.
	GetDivergedFilesFromPullHead(logger logging.SimpleLogging, cloneDir string, pullRequest models.PullRequest) ([]string, error)
	GetPullDir(r models.Repo, p models.PullRequest) (string, error)
	// Delete deletes the workspace for this repo and pull.
	Delete(logger logging.SimpleLogging, r models.Repo, p models.PullRequest) error
	DeleteForWorkspace(logger logging.SimpleLogging, r models.Repo, p models.PullRequest, workspace string) error
	// DeletePlan deletes the plan for this repo, pull, workspace path and project name
	DeletePlan(logger logging.SimpleLogging, r models.Repo, p models.PullRequest, workspace string, path string, projectName string) error
	// GetGitUntrackedFiles returns a list of Git untracked files in the working dir.
	GetGitUntrackedFiles(logger logging.SimpleLogging, r models.Repo, p models.PullRequest, workspace string) ([]string, error)
	// GitReadLock acquires a shared lock so clone/reset/merge cannot run while the caller is using the working dir (e.g. running plan/apply). Call the returned function when done.
	GitReadLock(r models.Repo, p models.PullRequest, workspace string) func()
}

// FileWorkspace implements WorkingDir with the file system.
type FileWorkspace struct {
	InstanceScoped bool
	DataDir        string
	// LocalSharePlanDir is the root directory for local Terraform plan files.
	// If empty, DataDir is used for backward compatibility.
	LocalSharePlanDir string
	// CheckoutMerge is true if we should check out the branch that corresponds
	// to what the base branch will look like *after* the pull request is merged.
	// If this is false, then we will check out the head branch from the pull
	// request.
	CheckoutMerge bool
	// CheckoutDepth is how many commits of feature branch and main branch we'll
	// retrieve by default. If their merge base is not retrieved with this depth,
	// full fetch will be performed. Only matters if CheckoutMerge=true.
	CheckoutDepth int
	// TestingOverrideHeadCloneURL can be used during testing to override the
	// URL of the head repo to be cloned. If it's empty then we clone normally.
	TestingOverrideHeadCloneURL string
	// TestingOverrideBaseCloneURL can be used during testing to override the
	// URL of the base repo to be cloned. If it's empty then we clone normally.
	TestingOverrideBaseCloneURL string
	// GithubAppEnabled enables GitHub App-specific PR fetching for GitHub repos.
	// When this is true for a GitHub PR with a pull number, merge checkouts fetch
	// "pull/PR_NUMBER/head" from "origin". Other VCS hosts still fetch
	// "+refs/heads/$HEAD_BRANCH" from the "<prSourceRemote>" remote.
	GithubAppEnabled bool
	// use the global setting without overriding
	GpgNoSigningEnabled bool
	// flag indicating if we have to merge with potential new changes upstream (directly after grabbing project lock)
	CheckForUpstreamChanges bool
}

func (w *FileWorkspace) CheckoutMergeEnabled() bool {
	return w.CheckoutMerge
}

// Clone git clones headRepo, checks out the branch and then returns the absolute
// path to the root of the cloned repo.
// If the repo already exists and is at
// the right commit it does nothing. This is to support running commands in
// multiple dirs of the same repo without deleting existing plans.
func (w *FileWorkspace) Clone(logger logging.SimpleLogging, headRepo models.Repo, p models.PullRequest, workspace string) (string, error) {
	cloneDir, err := w.validateCloneDir(p.BaseRepo, p, workspace)
	if err != nil {
		return "", err
	}
	c := wrappedGitContext{cloneDir, headRepo, p}

	// Fast path: if the directory already exists and is at the right commit,
	// verify under a READ lock so we don't block concurrent plan operations.
	// isBranchAtTargetRef only runs "git rev-parse" which is read-only.
	if _, err := os.Stat(cloneDir); err == nil {
		gitReadUnlockFn := w.gitReadLock(cloneDir)
		isUpToDate, err := isBranchAtTargetRef(logger, c.dir, p.HeadCommit, w.CheckoutMerge && p.Num > 0)
		gitReadUnlockFn()
		if err == nil && isUpToDate {
			logger.Info("repo is at correct commit %q so will not re-clone (fast path)", p.HeadCommit)
			return cloneDir, nil
		}
	}

	// Slow path: directory doesn't exist, is at wrong commit, or check failed.
	// Acquire write lock for clone/update operations.
	gitWriteUnlockFn := w.gitWriteLock(cloneDir)
	defer gitWriteUnlockFn()

	ok, err := w.attemptReuseCloneDir(logger, c, cloneDir)
	if ok && err == nil {
		return cloneDir, nil
	}
	if err != nil {
		logger.Err("An error occurred attempting to reuse the clone dir, falling back to forced clone. This is likely a bug please report: %v", err)
	}
	return cloneDir, w.forceClone(logger, c)
}

// attemptReuseCloneDir tries to reuse an existing cloneDir.
//
// It returns:
// - (true, nil) → reuse succeeded; caller should use this cloneDir directly
// - (false, nil) → reuse was not possible for an expected reason; caller should force clone
// - (false, err) → an unexpected error occurred; caller should log the error and force clone
// Locks are acquired by the caller.
func (w *FileWorkspace) attemptReuseCloneDir(logger logging.SimpleLogging, c wrappedGitContext, cloneDir string) (bool, error) {
	// If the directory doesn't exist yet, surely we can't reuse it
	if _, err := os.Stat(cloneDir); err != nil {
		return false, nil
	}
	logger.Debug("clone directory '%s' already exists, checking if it's at the right commit", cloneDir)

	isUpToDate, err := isBranchAtTargetRef(logger, c.dir, c.pr.HeadCommit, w.CheckoutMerge && c.pr.Num > 0)
	if err != nil {
		return false, err
	}
	if isUpToDate {
		logger.Info("repo is at correct commit %q so will not re-clone", c.pr.HeadCommit)
		return true, nil
	}
	if w.CheckoutMerge && !w.remoteHasBranch(logger, c, c.pr.BaseBranch) {
		logger.Info("repo appears to have changed base branch, must reclone")
		return false, nil
	}
	logger.Info("repo was already cloned but branch is not at correct commit, updating to %q", c.pr.HeadCommit)
	err = w.updateToRef(logger, c, c.pr.HeadCommit)
	if err != nil {
		return false, err
	}
	return true, nil
}

// MergeAgain refreshes the working tree with upstream changes if we are using
// the merge checkout strategy and the base branch has advanced since the last
// clone/merge. Returns true if the working tree was updated (whether by this
// goroutine or a concurrent one that shared its result).
//
// Locking strategy: recheckDiverged runs under the read and ref locks so it
// can run concurrently with runSteps. The write lock is only acquired by the
// elected merge leader; concurrent goroutines wait on a done channel instead
// of queuing on the write lock (which would serialize behind runSteps readers).
func (w *FileWorkspace) MergeAgain(
	logger logging.SimpleLogging,
	headRepo models.Repo,
	p models.PullRequest,
	workspace string) (bool, error) {

	// Synthetic API requests use negative pull numbers and can target branch,
	// tag, or raw commit refs. They are checked out directly, not merged into a
	// PR base branch.
	if !w.CheckoutMerge || p.Num < 0 {
		return false, nil
	}

	cloneDir, err := w.validateCloneDir(p.BaseRepo, p, workspace)
	if err != nil {
		return false, err
	}
	c := wrappedGitContext{cloneDir, headRepo, p}

	if !w.recheckDiverged(logger, p, headRepo, cloneDir) {
		return false, nil
	}

	// Coordinate parallel goroutines: only the first to detect divergence acquires
	// the write lock and performs the merge. Others wait on a done channel instead
	// of queuing on the write lock (which would serialize behind runSteps read locks).
	pm := &pendingMerge{done: make(chan struct{})}
	if actual, loaded := pendingMerges.LoadOrStore(cloneDir, pm); loaded {
		leader := actual.(*pendingMerge)
		logger.Debug("Another goroutine is already merging, waiting for it to finish")
		<-leader.done
		return leader.merged, leader.err
	}
	// Leader: acquire the write lock, then register the broadcast defer.
	// Defers run LIFO: pending entry closed/deleted first (while the write lock
	// is still held), then write lock released. This prevents a new caller from
	// observing and joining a stale completed merge in the window after unlock.
	gitWriteUnlockFn := w.gitWriteLock(cloneDir)
	defer gitWriteUnlockFn()

	defer func() {
		close(pm.done)
		pendingMerges.Delete(cloneDir)
	}()

	logger.Info("base branch may have been updated, using merge strategy and will merge again")
	pm.merged, pm.err = true, w.mergeAgain(logger, c)
	return pm.merged, pm.err
}

// recheckDiverged returns true if the branch we're merging into has diverged
// from what we currently have checked out.
// This matters in the case of the merge checkout strategy because after
// cloning the repo and doing the merge, it's possible main was updated
// and we have to perform a new merge.
// If there are any errors we return true since we prefer to assume divergence
// for safety.
// Acquires gitRefLock and gitReadLock internally to serialize git metadata operations.
// Does NOT require the caller to hold the repo read or write lock.
func (w *FileWorkspace) recheckDiverged(logger logging.SimpleLogging, p models.PullRequest, headRepo models.Repo, cloneDir string) bool {
	if !w.CheckoutMerge {
		// It only makes sense to warn that main has diverged if we're using
		// the checkout merge strategy. If we're just checking out the branch,
		// then it doesn't matter what's going on with main because we've
		// decided to always run off the branch.
		return false
	}

	// Hold the read and ref locks for the entire sequence: URL updates write .git/config,
	// remote update writes .git/refs/remotes/, and hasDiverged does fetch+status.
	// All of these touch shared git metadata and must be serialized with concurrent HasDiverged callers.
	// Read lock is acquired before ref lock to avoid deadlock (#6409).
	gitReadUnlockFn := w.gitReadLock(cloneDir)
	defer gitReadUnlockFn()
	unlockRef := w.gitRefLock(cloneDir)
	defer unlockRef()

	// Bring our remote refs up to date.
	// Reset the URL in case we are using github app credentials since these might have
	// expired and refreshed and the URL would now be different.
	// In this case, we should be using a proxy URL which substitutes the credentials in
	// as a long term fix, but something like that requires more e2e testing/time
	cmds := [][]string{
		{
			"git", "remote", "set-url", "origin", p.BaseRepo.CloneURL,
		},
	}
	if w.usesPRSourceRemote(headRepo, p) {
		cmds = append(cmds,
			[]string{"git", "remote", "set-url", prSourceRemote, headRepo.CloneURL},
			[]string{"git", "remote", "update"},
		)
	} else {
		// On the GitHub App path the source (fork) remote isn't used to fetch the
		// PR head, so only refresh origin. This avoids fetching a possibly
		// inaccessible fork, which would fail and make us assume divergence.
		cmds = append(cmds, []string{"git", "remote", "update", "origin"})
	}

	for _, args := range cmds {
		cmd := exec.Command(args[0], args[1:]...) // nolint: gosec
		cmd.Dir = cloneDir

		output, err := cmd.CombinedOutput()
		if err != nil {
			logger.Warn("getting remote update failed: %s", string(output))
			return true
		}
	}

	return w.hasDiverged(logger, cloneDir)
}

func (w *FileWorkspace) HasDiverged(logger logging.SimpleLogging, cloneDir string, projectPath string, autoplanWhenModified []string, pullRequest models.PullRequest, planBaseCommit string) bool {
	logger.Debug("HasDiverged: starting divergence check in %s", cloneDir)
	if !w.CheckoutMerge {
		logger.Debug("HasDiverged: CheckoutMerge is false, skipping divergence check")
		return false
	}

	// Hold repo read lock and ref lock for the full duration (fetch + status) so we don't race with
	// clone/reset/merge. Read lock is acquired before ref lock to avoid deadlock (#6409).
	unlockGitReadLock := w.gitReadLock(cloneDir)
	defer unlockGitReadLock()

	unlockGitRefLock := w.gitRefLock(cloneDir)
	defer unlockGitRefLock()

	if len(autoplanWhenModified) > 0 {
		return w.hasDivergedForPatterns(logger, cloneDir, projectPath, autoplanWhenModified, pullRequest, "HEAD", planBaseCommit)
	}
	// No patterns, so any new base commit counts. Compare with the plan's own base.
	if planBaseCommit != "" {
		return w.hasDivergedFromPlanBase(logger, cloneDir, pullRequest, planBaseCommit)
	}
	return w.hasDiverged(logger, cloneDir)
}

func (w *FileWorkspace) HasDivergedFromPullHead(logger logging.SimpleLogging, cloneDir string, projectPath string, autoplanWhenModified []string, pullRequest models.PullRequest) bool {
	logger.Debug("HasDivergedFromPullHead: starting divergence check in %s", cloneDir)
	if !w.CheckoutMerge {
		logger.Debug("HasDivergedFromPullHead: CheckoutMerge is false, skipping divergence check")
		return false
	}

	unlockGitReadLock := w.gitReadLock(cloneDir)
	defer unlockGitReadLock()

	unlockGitRefLock := w.gitRefLock(cloneDir)
	defer unlockGitRefLock()

	if len(autoplanWhenModified) > 0 {
		return w.hasDivergedForPatterns(logger, cloneDir, projectPath, autoplanWhenModified, pullRequest, w.pullHeadRef(logger, cloneDir), "")
	}
	return w.hasDivergedFromPullHead(logger, cloneDir, pullRequest)
}

func (w *FileWorkspace) GetDivergedFiles(logger logging.SimpleLogging, cloneDir string, pullRequest models.PullRequest, planBaseCommit string) ([]string, error) {
	logger.Debug("GetDivergedFiles: getting diverged files in %s", cloneDir)
	if !w.CheckoutMerge {
		logger.Debug("GetDivergedFiles: CheckoutMerge is false, skipping diverged file lookup")
		return nil, nil
	}

	unlockGitReadLock := w.gitReadLock(cloneDir)
	defer unlockGitReadLock()

	unlockGitRefLock := w.gitRefLock(cloneDir)
	defer unlockGitRefLock()

	return w.getDivergedFilesFromRef(logger, cloneDir, pullRequest, "HEAD", planBaseCommit)
}

func (w *FileWorkspace) GetDivergedFilesFromPullHead(logger logging.SimpleLogging, cloneDir string, pullRequest models.PullRequest) ([]string, error) {
	logger.Debug("GetDivergedFilesFromPullHead: getting diverged files in %s", cloneDir)
	if !w.CheckoutMerge {
		logger.Debug("GetDivergedFilesFromPullHead: CheckoutMerge is false, skipping diverged file lookup")
		return nil, nil
	}

	unlockGitReadLock := w.gitReadLock(cloneDir)
	defer unlockGitReadLock()

	unlockGitRefLock := w.gitRefLock(cloneDir)
	defer unlockGitRefLock()

	return w.getDivergedFilesFromPullHead(logger, cloneDir, pullRequest)
}

// hasDiverged runs fetch and git status to detect divergence. Caller must hold
// gitRefLock(cloneDir) and gitReadLock(cloneDir) (or the write lock).
func (w *FileWorkspace) hasDiverged(logger logging.SimpleLogging, cloneDir string) bool {
	logger.Debug("HasDiverged: running git fetch in %s", cloneDir)
	cmd := exec.Command("git", "fetch")
	cmd.Dir = cloneDir
	output, err := cmd.CombinedOutput()
	if err != nil {
		logger.Warn("HasDiverged: fetching repo has failed: %s", string(output))
		return true
	}
	logger.Debug("HasDiverged: git fetch completed successfully")

	logger.Debug("HasDiverged: running git status --untracked-files=no")
	statusUnoCmd := exec.Command("git", "status", "--untracked-files=no")
	statusUnoCmd.Dir = cloneDir
	outputStatusUno, err := statusUnoCmd.CombinedOutput()
	if err != nil {
		logger.Warn("getting repo status has failed: %s", string(outputStatusUno))
		return true
	}
	logger.Debug("HasDiverged: git status output: %s", string(outputStatusUno))
	hasDiverged := strings.Contains(string(outputStatusUno), "have diverged")
	logger.Debug("HasDiverged: result=%t", hasDiverged)
	return hasDiverged
}

// hasDivergedFromPlanBase checks if the base branch has commits the plan did not
// include. It counts commits because git log omits files changed only in a merge
// commit. Caller must hold gitRefLock and gitReadLock.
func (w *FileWorkspace) hasDivergedFromPlanBase(logger logging.SimpleLogging, cloneDir string, pullRequest models.PullRequest, planBaseCommit string) bool {
	fetchCmd := exec.Command("git", "fetch")
	fetchCmd.Dir = cloneDir
	if output, err := fetchCmd.CombinedOutput(); err != nil {
		logger.Warn("HasDiverged: fetching repo has failed: %s", string(output))
		return true
	}

	countCmd := exec.Command("git", "rev-list", "--count", "origin/"+pullRequest.BaseBranch, "--not", planBaseCommit, pullRequest.HeadCommit, "--") //nolint:gosec // revisions come from the checkout and PR.
	countCmd.Dir = cloneDir
	output, err := countCmd.CombinedOutput()
	if err != nil {
		logger.Warn("HasDiverged: counting base branch commits has failed: %s", string(output))
		return true
	}
	hasDiverged := strings.TrimSpace(string(output)) != "0"
	logger.Debug("HasDiverged: result=%t", hasDiverged)
	return hasDiverged
}

func (w *FileWorkspace) hasDivergedFromPullHead(logger logging.SimpleLogging, cloneDir string, pullRequest models.PullRequest) bool {
	if pullRequest.BaseBranch == "" {
		logger.Debug("HasDiverged: pull request base branch is empty, using git status divergence check")
		return w.hasDiverged(logger, cloneDir)
	}

	divergedFiles, err := w.getDivergedFilesFromPullHead(logger, cloneDir, pullRequest)
	if err != nil {
		logger.Warn("HasDiverged: getting changed files has failed: %s", err)
		return true
	}

	hasDiverged := len(divergedFiles) > 0
	logger.Debug("HasDiverged: result=%t", hasDiverged)
	return hasDiverged
}

// hasDivergedForPatterns checks if the base branch has new commits that affect files
// matching the given when_modified patterns. Caller must hold gitRefLock and gitReadLock.
func (w *FileWorkspace) hasDivergedForPatterns(logger logging.SimpleLogging, cloneDir string, projectPath string, autoplanWhenModified []string, pullRequest models.PullRequest, startRef, planBaseCommit string) bool {
	logger.Debug("HasDiverged: running targeted divergence check for project %s with %d patterns",
		projectPath, len(autoplanWhenModified))

	nonEmptyChangedFiles, err := w.getDivergedFilesFromRef(logger, cloneDir, pullRequest, startRef, planBaseCommit)
	if err != nil {
		logger.Warn("HasDiverged: getting changed files has failed: %s", err)
		return true
	}

	if len(nonEmptyChangedFiles) == 0 {
		logger.Debug("HasDiverged: no changed files found in divergent commits")
		return false
	}

	logger.Debug("HasDiverged: found %d changed files in divergent commits", len(nonEmptyChangedFiles))

	var whenModifiedRelToRepoRoot []string
	for _, wm := range autoplanWhenModified {
		wm = strings.TrimSpace(wm)
		exclusion := false
		if wm != "" && wm[0] == '!' {
			wm = wm[1:]
			exclusion = true
		}

		wmRelPath := filepath.Clean(filepath.Join(projectPath, wm))
		if exclusion {
			wmRelPath = "!" + wmRelPath
		}
		whenModifiedRelToRepoRoot = append(whenModifiedRelToRepoRoot, wmRelPath)
	}
	logger.Debug("HasDiverged: adjusted patterns to repo root: %v", whenModifiedRelToRepoRoot)

	pm, err := patternmatcher.New(whenModifiedRelToRepoRoot)
	if err != nil {
		logger.Warn("HasDiverged: creating pattern matcher has failed: %s", err)
		return true
	}

	for _, file := range nonEmptyChangedFiles {
		match, err := pm.MatchesOrParentMatches(file)
		if err != nil {
			logger.Debug("HasDiverged: match error for file %q: %s", file, err)
			continue
		}
		if match {
			logger.Debug("HasDiverged: file %q matched patterns - branch has diverged", file)
			return true
		}
	}

	logger.Debug("HasDiverged: no changed files matched the patterns - no divergence")
	return false
}

func divergedFilesCommandError(action string, err error, output []byte) error {
	trimmedOutput := strings.TrimSpace(string(output))
	if trimmedOutput == "" {
		return fmt.Errorf("%s: %w", action, err)
	}
	return fmt.Errorf("%s: %w: %s", action, err, trimmedOutput)
}

func (w *FileWorkspace) getDivergedFilesFromPullHead(logger logging.SimpleLogging, cloneDir string, pullRequest models.PullRequest) ([]string, error) {
	pullHeadRef := w.pullHeadRef(logger, cloneDir)
	return w.getDivergedFilesFromRef(logger, cloneDir, pullRequest, pullHeadRef, "")
}

func (w *FileWorkspace) getDivergedFilesFromRef(logger logging.SimpleLogging, cloneDir string, pullRequest models.PullRequest, startRef, planBaseCommit string) ([]string, error) {
	logger.Debug("GetDivergedFiles: running git fetch")
	fetchCmd := exec.Command("git", "fetch")
	fetchCmd.Dir = cloneDir
	outputFetch, err := fetchCmd.CombinedOutput()
	if err != nil {
		return nil, divergedFilesCommandError("fetching repo", err, outputFetch)
	}

	remoteRef := fmt.Sprintf("origin/%s", pullRequest.BaseBranch)
	args := []string{"log", "--name-only", "--format=", startRef + ".." + remoteRef}
	if planBaseCommit != "" {
		// A new checkout may already contain later base commits. Exclude both
		// parents of the merge used by this plan, even if that merge is gone.
		args = []string{"log", "--name-only", "--format=", remoteRef, "--not", planBaseCommit, pullRequest.HeadCommit, "--"}
	}
	logger.Debug("GetDivergedFiles: git %s", strings.Join(args, " "))
	changedFilesCmd := exec.Command("git", args...) //nolint:gosec // revisions come from the checkout and PR.
	changedFilesCmd.Dir = cloneDir
	outputChangedFiles, err := changedFilesCmd.CombinedOutput()
	if err != nil {
		return nil, divergedFilesCommandError("getting changed files", err, outputChangedFiles)
	}

	changedFiles := strings.Split(strings.TrimSpace(string(outputChangedFiles)), "\n")
	var nonEmptyChangedFiles []string
	for _, file := range changedFiles {
		if strings.TrimSpace(file) != "" {
			nonEmptyChangedFiles = append(nonEmptyChangedFiles, file)
		}
	}

	return nonEmptyChangedFiles, nil
}

func (w *FileWorkspace) pullHeadRef(logger logging.SimpleLogging, cloneDir string) string {
	headParentCmd := exec.Command("git", "rev-parse", "--verify", "HEAD^2")
	headParentCmd.Dir = cloneDir
	output, err := headParentCmd.CombinedOutput()
	if err == nil {
		logger.Debug("GetDivergedFiles: using pull request head ref %q", strings.TrimSpace(string(output)))
		return "HEAD^2"
	}

	logger.Debug("GetDivergedFiles: HEAD^2 unavailable, using HEAD")
	return "HEAD"
}

func (w *FileWorkspace) remoteHasBranch(logger logging.SimpleLogging, c wrappedGitContext, branch string) bool {
	ref := "refs/remotes/origin/" + branch

	err := w.wrappedGit(logger, c, "show-ref", "--verify", ref)
	if err != nil {
		logger.Warn("remote-tracking branch %s not found locally", ref)
		return false
	}

	return true
}

// Locks are acquired by the caller.
func (w *FileWorkspace) updateToRef(logger logging.SimpleLogging, c wrappedGitContext, targetRef string) error {
	// A reused checkout keeps untracked files when git moves to the new commit,
	// so a directory deleted by the PR can survive with only .terraform/ or
	// hook output inside it. Remember the old directories so we can clear those
	// leftovers and give discovery the same starting point as a fresh clone.
	oldDirs, oldDirsErr := w.treeDirs(c)
	if err := w.updateToRefNoCleanup(logger, c, targetRef); err != nil {
		return err
	}
	if oldDirsErr != nil {
		logger.Debug("skipping removal of deleted directories, couldn't list the old tree: %s", oldDirsErr)
		return nil
	}
	newDirs, err := w.treeDirs(c)
	if err != nil {
		logger.Debug("skipping removal of deleted directories, couldn't list the new tree: %s", err)
		return nil
	}
	w.removeDeletedDirs(logger, c, oldDirs, newDirs)
	return nil
}

// treeDirs returns every directory in the tree at HEAD, as slash separated
// paths relative to the clone dir.
func (w *FileWorkspace) treeDirs(c wrappedGitContext) (map[string]struct{}, error) {
	cmd := exec.Command("git", "ls-tree", "-r", "-d", "-z", "--name-only", "HEAD") // nolint: gosec
	cmd.Dir = c.dir
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	dirs := map[string]struct{}{}
	for d := range strings.SplitSeq(string(out), "\x00") {
		if d != "" {
			dirs[d] = struct{}{}
		}
	}
	return dirs, nil
}

// removeDeletedDirs removes directories that were in the old tree but are not
// in the new one. Directories that still exist in the new tree are kept, and
// so is a path that is now a file or symlink.
func (w *FileWorkspace) removeDeletedDirs(logger logging.SimpleLogging, c wrappedGitContext, oldDirs, newDirs map[string]struct{}) {
	for d := range oldDirs {
		if _, ok := newDirs[d]; ok {
			continue
		}
		path := filepath.Join(c.dir, filepath.FromSlash(d))
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() {
			continue
		}
		logger.Debug("removing %q, it was deleted by the new commit", d)
		if err := os.RemoveAll(path); err != nil {
			logger.Warn("removing deleted directory %q: %s", d, err)
		}
	}
}

func (w *FileWorkspace) updateToRefNoCleanup(logger logging.SimpleLogging, c wrappedGitContext, targetRef string) error {

	if c.pr.Num < 0 && c.pr.HardenedNonPRRefCheckout {
		return w.checkoutNonPRRef(logger, c, targetRef)
	}

	// We use both `<prSourceRemote>` and `origin` remotes, update them both.
	// On the GitHub App path the source (fork) remote isn't used to fetch the PR
	// head (mergeToBaseBranch fetches pull/<n>/head from origin), so only update
	// origin and avoid fetching a possibly inaccessible fork.
	fetchArgs := []string{"fetch", "--all"}
	if !w.usesPRSourceRemote(c.head, c.pr) {
		fetchArgs = []string{"fetch", "origin"}
	}
	if err := w.wrappedGit(logger, c, fetchArgs...); err != nil {
		return err
	}

	// For branch strategy it's easy: just *go to* the ref we're supposed to be at.
	if !w.CheckoutMerge {
		if err := w.wrappedGit(logger, c, "reset", "--hard", targetRef); err != nil {
			return err
		}
		return w.cleanStalePlanFiles(logger, c)
	}

	// For merge strategy, we have to "redo" the merge

	// First go back to origin/main as if we just checked out
	if err := w.wrappedGit(logger, c, "reset", "--hard", fmt.Sprintf("origin/%s", c.pr.BaseBranch)); err != nil {
		return err
	}

	// Next perform the merge
	if err := w.mergeToBaseBranch(logger, c); err != nil {
		return err
	}

	// Now just as a final check make sure we got ourselves to the right commit
	isUpToDate, err := isBranchAtTargetRef(logger, c.dir, targetRef, w.CheckoutMerge && c.pr.Num > 0)
	if err != nil {
		return err
	}

	if !isUpToDate {
		return fmt.Errorf("post-merge verification failed: HEAD^2 != %s", targetRef)
	}

	return w.cleanStalePlanFiles(logger, c)
}

func (w *FileWorkspace) cleanStalePlanFiles(logger logging.SimpleLogging, c wrappedGitContext) error {
	if filepath.Clean(w.localSharePlanDir()) != filepath.Clean(w.DataDir) {
		workspace, err := w.workspaceFromCloneDir(c.pr.BaseRepo, c.pr, c.dir)
		if err != nil {
			return err
		}
		planWorkspaceDir, err := w.planWorkspaceDir(c.pr.BaseRepo, c.pr, workspace)
		if err != nil {
			return err
		}
		return removeTfPlanFiles(planWorkspaceDir)
	}

	// Plan files are untracked, so git reset --hard does not remove them.
	// Use -x because Terraform plan files are commonly ignored by repos.
	return w.wrappedGit(logger, c, "clean", "-f", "-x", "-e", ".terragrunt-cache", "--", ":(glob)**/*.tfplan")
}

// isBranchAtTargetRef confirm
func isBranchAtTargetRef(logger logging.SimpleLogging, dir, targetRef string, merge bool) (bool, error) {
	// We use git rev-parse to see if our repo is at the right commit.
	// If just checking out the pull request branch or if there is no
	// pull request (API triggered with a custom git ref), we can use HEAD.
	// If doing a merge, then HEAD won't be at the pull request's HEAD
	// because we'll already have performed a merge. Instead, we'll check
	// HEAD^2 since that will be the commit before our merge.
	pullHead := "HEAD"
	if merge {
		pullHead = "HEAD^2"
	}
	revParseCmd := exec.Command("git", "rev-parse", pullHead) // #nosec
	revParseCmd.Dir = dir
	outputRevParseCmd, err := revParseCmd.CombinedOutput()
	if err != nil {
		return false, err
	}
	currCommit := strings.Trim(string(outputRevParseCmd), "\n")

	logger.Debug("Comparing PR ref %q to local ref %q", targetRef, currCommit)

	// We're prefix matching here because BitBucket doesn't give us the full
	// commit, only a 12 character prefix.
	return strings.HasPrefix(currCommit, targetRef), nil
}

// usesPRSourceRemote reports whether the "source" remote (the PR's head repo,
// e.g. a fork) is actually used to fetch the PR head. On the GitHub App path
// mergeToBaseBranch fetches "pull/<n>/head" from origin instead (see
// GithubAppEnabled handling there), so the source remote is never used and we
// skip creating/updating it. Fetching the head repo otherwise only slows down
// "git remote update"/"git fetch --all" and, when the App installation can't
// read the fork, fails and makes recheckDiverged spuriously assume divergence.
func (w *FileWorkspace) usesPRSourceRemote(head models.Repo, p models.PullRequest) bool {
	return head.VCSHost.Type != models.Github || !w.GithubAppEnabled || p.Num <= 0
}

func (w *FileWorkspace) forceClone(logger logging.SimpleLogging, c wrappedGitContext) error {
	// Plans held in a separate store are only invalidated when we are replacing
	// an existing checkout. When the checkout is merely absent — a restart with
	// an ephemeral repo volume — the stored plans still describe the commit
	// they were created at, and apply re-validates them against the recorded
	// pull status and plan hash before using them. Discarding them here would
	// stop a separate plan store from ever outliving the working dir.
	_, statErr := os.Stat(c.dir)
	replacingCheckout := statErr == nil

	err := os.RemoveAll(c.dir)
	if err != nil {
		return fmt.Errorf("deleting dir '%s' before cloning: %w", c.dir, err)
	}
	if replacingCheckout {
		if err := w.deletePlanWorkspaceIfSeparate(c.pr.BaseRepo, c.pr, c.dir); err != nil {
			return err
		}
	}

	// Create the directory and parents if necessary.
	logger.Info("creating dir '%s'", c.dir)
	if err := os.MkdirAll(c.dir, 0700); err != nil {
		return fmt.Errorf("creating new workspace: %w", err)
	}

	// During testing, we mock some of this out.
	headCloneURL := c.head.CloneURL
	if w.TestingOverrideHeadCloneURL != "" {
		headCloneURL = w.TestingOverrideHeadCloneURL
	}
	baseCloneURL := c.pr.BaseRepo.CloneURL
	if w.TestingOverrideBaseCloneURL != "" {
		baseCloneURL = w.TestingOverrideBaseCloneURL
	}

	if c.pr.Num < 0 && c.pr.HardenedNonPRRefCheckout {
		// API refs may be branch names, tags, or raw commit SHAs. Fetch the ref
		// directly instead of assuming it exists under refs/heads.
		return w.cloneNonPRRef(logger, c, headCloneURL)
	}

	// if branch strategy, use depth=1
	if !w.CheckoutMerge {
		return w.wrappedGit(logger, c, "clone", "--depth=1", "--branch", c.pr.HeadBranch, "--single-branch", headCloneURL, c.dir)
	}

	// if merge strategy...

	// if no checkout depth, omit depth arg
	if w.CheckoutDepth == 0 {
		if err := w.wrappedGit(logger, c, "clone", "--branch", c.pr.BaseBranch, "--single-branch", baseCloneURL, c.dir); err != nil {
			return err
		}
	} else {
		if err := w.wrappedGit(logger, c, "clone", "--depth", fmt.Sprint(w.CheckoutDepth), "--branch", c.pr.BaseBranch, "--single-branch", baseCloneURL, c.dir); err != nil {
			return err
		}
	}

	if w.usesPRSourceRemote(c.head, c.pr) {
		if err := w.wrappedGit(logger, c, "remote", "add", prSourceRemote, headCloneURL); err != nil {
			return err
		}
	}
	if w.GpgNoSigningEnabled {
		if err := w.wrappedGit(logger, c, "config", "--local", "commit.gpgsign", "false"); err != nil {
			return err
		}
	}

	return w.mergeToBaseBranch(logger, c)
}

func (w *FileWorkspace) cloneNonPRRef(logger logging.SimpleLogging, c wrappedGitContext, cloneURL string) error {
	if err := w.wrappedGit(logger, c, "init"); err != nil {
		return err
	}
	if err := w.wrappedGit(logger, c, "remote", "add", "origin", cloneURL); err != nil {
		return err
	}
	if w.GpgNoSigningEnabled {
		if err := w.wrappedGit(logger, c, "config", "--local", "commit.gpgsign", "false"); err != nil {
			return err
		}
	}
	return w.checkoutNonPRRef(logger, c, nonPRTargetRef(c.pr))
}

func (w *FileWorkspace) checkoutNonPRRef(logger logging.SimpleLogging, c wrappedGitContext, targetRef string) error {
	if targetRef == "" {
		return fmt.Errorf("checking out API ref: empty ref")
	}
	if models.IsUnsafeAPIRef(targetRef) {
		return fmt.Errorf("checking out API ref: unsafe refs are not allowed")
	}
	fetchRef := nonPRFetchRef(targetRef)
	fetchArgs := []string{"fetch", "--depth=1", "origin", "--", fetchRef}
	if w.CheckoutDepth > 0 {
		fetchArgs = []string{"fetch", "--depth", fmt.Sprint(w.CheckoutDepth), "origin", "--", fetchRef}
	}
	if err := w.wrappedGit(logger, c, fetchArgs...); err != nil {
		return err
	}
	if err := w.wrappedGit(logger, c, "checkout", "--detach", "FETCH_HEAD"); err != nil {
		return err
	}
	return w.cleanStalePlanFiles(logger, c)
}

func nonPRFetchRef(targetRef string) string {
	ref := strings.TrimSpace(targetRef)
	if strings.HasPrefix(ref, "refs/heads/") || strings.HasPrefix(ref, "refs/tags/") || isRawCommitRef(ref) {
		return ref
	}
	return "refs/heads/" + ref
}

func isRawCommitRef(ref string) bool {
	if len(ref) < 7 || len(ref) > 40 {
		return false
	}
	for _, r := range ref {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F') {
			continue
		}
		return false
	}
	return true
}

func nonPRTargetRef(p models.PullRequest) string {
	if p.HeadCommit != "" {
		return p.HeadCommit
	}
	return p.HeadBranch
}

// There is a new upstream update that we need, and we want to update to it
// without deleting any existing plans
func (w *FileWorkspace) mergeAgain(logger logging.SimpleLogging, c wrappedGitContext) error {
	// Reset branch as if it was cloned again
	if err := w.wrappedGit(logger, c, "reset", "--hard", fmt.Sprintf("refs/remotes/origin/%s", c.pr.BaseBranch)); err != nil {
		return err
	}

	return w.mergeToBaseBranch(logger, c)
}

// wrappedGitContext is the configuration for wrappedGit that is typically unchanged
// for a series of calls to wrappedGit
type wrappedGitContext struct {
	dir  string
	head models.Repo
	pr   models.PullRequest
}

// wrappedGit runs git with additional environment settings required for git merge,
// and with sanitized error logging to avoid leaking git credentials
func (w *FileWorkspace) wrappedGit(logger logging.SimpleLogging, c wrappedGitContext, args ...string) error {
	cmd := exec.Command("git", args...) // nolint: gosec
	cmd.Dir = c.dir
	// The git merge command requires these env vars are set.
	cmd.Env = append(os.Environ(), []string{
		"EMAIL=atlantis@runatlantis.io",
		"GIT_AUTHOR_NAME=atlantis",
		"GIT_COMMITTER_NAME=atlantis",
	}...)
	cmdStr := w.sanitizeGitCredentials(strings.Join(cmd.Args, " "), c.pr.BaseRepo, c.head)
	output, err := cmd.CombinedOutput()
	sanitizedOutput := w.sanitizeGitCredentials(string(output), c.pr.BaseRepo, c.head)
	if err != nil {
		sanitizedErrMsg := w.sanitizeGitCredentials(err.Error(), c.pr.BaseRepo, c.head)
		return fmt.Errorf("running %s: %s: %s", cmdStr, sanitizedOutput, sanitizedErrMsg)
	}
	logger.Debug("ran: %s. Output: %s", cmdStr, strings.TrimSuffix(sanitizedOutput, "\n"))
	return nil
}

// Merge the PR into the base branch.
// Locks are acquired by the caller.
func (w *FileWorkspace) mergeToBaseBranch(logger logging.SimpleLogging, c wrappedGitContext) error {
	fetchRef := fmt.Sprintf("+refs/heads/%s:", c.pr.HeadBranch)
	fetchRemote := prSourceRemote
	if c.head.VCSHost.Type == models.Github && w.GithubAppEnabled && c.pr.Num > 0 {
		fetchRef = fmt.Sprintf("pull/%d/head:", c.pr.Num)
		fetchRemote = "origin"
	}

	// if no checkout depth, omit depth arg
	if w.CheckoutDepth == 0 {
		if err := w.wrappedGit(logger, c, "fetch", fetchRemote, fetchRef); err != nil {
			return err
		}
	} else {
		if err := w.wrappedGit(logger, c, "fetch", "--depth", fmt.Sprint(w.CheckoutDepth), fetchRemote, fetchRef); err != nil {
			return err
		}
	}

	if err := w.wrappedGit(logger, c, "merge-base", c.pr.BaseBranch, "FETCH_HEAD"); err != nil {
		// git merge-base returning error means that we did not receive enough commits in shallow clone.
		// Fall back to retrieving full repo history.
		if err := w.wrappedGit(logger, c, "fetch", "--unshallow"); err != nil {
			return err
		}

		// fetch once more, otherwise `FETCH_HEAD` was reset to base when we ran
		// fetch --unshallow
		if err := w.wrappedGit(logger, c, "fetch", fetchRemote, fetchRef); err != nil {
			return err
		}
	}

	// We use --no-ff because we always want there to be a merge commit.
	// This way, our branch will look the same regardless if the merge
	// could be fast forwarded. This is useful later when we run
	// git rev-parse HEAD^2 to get the head commit because it will
	// always succeed whereas without --no-ff, if the merge was fast
	// forwarded then git rev-parse HEAD^2 would fail.
	return w.wrappedGit(logger, c, "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")
}

// GetWorkingDir returns the path to the workspace for this repo and pull.
func (w *FileWorkspace) GetWorkingDir(r models.Repo, p models.PullRequest, workspace string) (string, error) {
	repoDir, err := w.cloneDir(r, p, workspace)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(repoDir); err != nil {
		return "", fmt.Errorf("checking if workspace exists: %w", err)
	}
	return repoDir, nil
}

// GetPullDir returns the dir where the workspaces for this pull are cloned.
// If the dir doesn't exist it will return an error.
func (w *FileWorkspace) GetPullDir(r models.Repo, p models.PullRequest) (string, error) {
	dir, err := w.repoPullDir(r, p)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(dir); err != nil {
		return "", err
	}
	return dir, nil
}

// Delete deletes the workspace for this repo and pull.
func (w *FileWorkspace) Delete(logger logging.SimpleLogging, r models.Repo, p models.PullRequest) error {
	repoPullDir, err := w.repoPullDir(r, p)
	if err != nil {
		return err
	}
	logger.Info("Deleting repo pull directory: %s", repoPullDir)
	cloneErr := removeAllSubPath(filepath.Join(w.DataDir, workingDirPrefix), repoPullDir)

	planPullDir, err := w.planPullDir(r, p)
	if err != nil {
		return err
	}
	if filepath.Clean(planPullDir) == filepath.Clean(repoPullDir) {
		return cloneErr
	}
	logger.Info("Deleting plan pull directory: %s", planPullDir)
	planErr := removeAllSubPath(filepath.Join(w.localSharePlanDir(), workingDirPrefix), planPullDir)
	if cloneErr != nil {
		return cloneErr
	}
	return planErr
}

// DeleteForWorkspace deletes the working dir for this workspace.
func (w *FileWorkspace) DeleteForWorkspace(logger logging.SimpleLogging, r models.Repo, p models.PullRequest, workspace string) error {
	workspaceDir, err := w.cloneDir(r, p, workspace)
	if err != nil {
		return err
	}
	logger.Info("Deleting workspace directory: %s", workspaceDir)
	pullDir, err := w.repoPullDir(r, p)
	if err != nil {
		return err
	}
	cloneErr := removeAllSubPath(pullDir, workspaceDir)

	planWorkspaceDir, err := w.planWorkspaceDir(r, p, workspace)
	if err != nil {
		return err
	}
	if filepath.Clean(planWorkspaceDir) == filepath.Clean(workspaceDir) {
		return cloneErr
	}
	planPullDir, err := w.planPullDir(r, p)
	if err != nil {
		return err
	}
	logger.Info("Deleting plan workspace directory: %s", planWorkspaceDir)
	planErr := removeAllSubPath(planPullDir, planWorkspaceDir)
	if cloneErr != nil {
		return cloneErr
	}
	return planErr
}

func removeAllSubPath(baseDir, targetDir string) error {
	baseDir = filepath.Clean(baseDir)
	targetDir = filepath.Clean(targetDir)
	if err := utils.EnsureSubPath(baseDir, targetDir); err != nil {
		return err
	}
	relativeTarget, err := filepath.Rel(baseDir, targetDir)
	if err != nil {
		return errInvalidManagedPath
	}
	if relativeTarget == "." {
		return errInvalidManagedPath
	}
	root, err := os.OpenRoot(baseDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	return root.RemoveAll(relativeTarget)
}

func (w *FileWorkspace) repoPullDir(r models.Repo, p models.PullRequest) (string, error) {
	root := filepath.Join(w.DataDir, workingDirPrefix)
	if w.InstanceScoped {
		root = filepath.Join(root, r.StorageIdentity().Directory())
	}
	dir := filepath.Join(root, r.FullName, strconv.Itoa(p.Num))
	if err := utils.EnsureSubPath(filepath.Join(w.DataDir, workingDirPrefix), dir); err != nil {
		return "", fmt.Errorf("repo path traversal detected: %w", err)
	}
	return dir, nil
}

func (w *FileWorkspace) localSharePlanDir() string {
	if w.LocalSharePlanDir == "" {
		return w.DataDir
	}
	return w.LocalSharePlanDir
}

func (w *FileWorkspace) planPullDir(r models.Repo, p models.PullRequest) (string, error) {
	if w.InstanceScoped {
		return w.repoPullDir(r, p)
	}
	dir := runtime.GetPlanPullDir(w.localSharePlanDir(), r, p)
	if err := utils.EnsureSubPath(filepath.Join(w.localSharePlanDir(), workingDirPrefix), dir); err != nil {
		return "", fmt.Errorf("plan path traversal detected: %w", err)
	}
	return dir, nil
}

func (w *FileWorkspace) planWorkspaceDir(r models.Repo, p models.PullRequest, workspace string) (string, error) {
	pullDir, err := w.planPullDir(r, p)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(pullDir, workspace)
	if err := utils.EnsureSubPath(pullDir, dir); err != nil {
		return "", fmt.Errorf("plan workspace path traversal detected: %w", err)
	}
	return dir, nil
}

func (w *FileWorkspace) planProjectDir(r models.Repo, p models.PullRequest, workspace string, projectPath string) (string, error) {
	workspaceDir, err := w.planWorkspaceDir(r, p, workspace)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(workspaceDir, projectPath)
	if err := utils.EnsureSubPath(workspaceDir, dir); err != nil {
		return "", fmt.Errorf("plan project path traversal detected: %w", err)
	}
	return dir, nil
}

func (w *FileWorkspace) workspaceFromCloneDir(r models.Repo, p models.PullRequest, cloneDir string) (string, error) {
	pullDir, err := w.repoPullDir(r, p)
	if err != nil {
		return "", err
	}
	workspace, err := filepath.Rel(pullDir, cloneDir)
	if err != nil {
		return "", fmt.Errorf("checking clone directory %q: %w", cloneDir, err)
	}
	if workspace == "." || workspace == ".." || filepath.IsAbs(workspace) || strings.HasPrefix(workspace, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("clone directory %q escapes pull directory %q", cloneDir, pullDir)
	}
	return workspace, nil
}

func (w *FileWorkspace) deletePlanWorkspaceIfSeparate(r models.Repo, p models.PullRequest, cloneDir string) error {
	if filepath.Clean(w.localSharePlanDir()) == filepath.Clean(w.DataDir) {
		return nil
	}
	workspace, err := w.workspaceFromCloneDir(r, p, cloneDir)
	if err != nil {
		return err
	}
	planWorkspaceDir, err := w.planWorkspaceDir(r, p, workspace)
	if err != nil {
		return err
	}
	planPullDir, err := w.planPullDir(r, p)
	if err != nil {
		return err
	}
	return removeAllSubPath(planPullDir, planWorkspaceDir)
}

func removeTfPlanFiles(root string) error {
	return filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			if path == root && os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if entry.IsDir() {
			if entry.Name() == ".terragrunt-cache" {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) != ".tfplan" {
			return nil
		}
		return utils.RemoveIgnoreNonExistent(path)
	})
}

func (w *FileWorkspace) cloneDir(r models.Repo, p models.PullRequest, workspace string) (string, error) {
	pullDir, err := w.repoPullDir(r, p)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(pullDir, workspace)
	if err := utils.EnsureSubPath(pullDir, dir); err != nil {
		return "", fmt.Errorf("workspace path traversal detected: %w", err)
	}
	return dir, nil
}

// validateCloneDir computes the clone dir for the given repo/PR/workspace and
// confirms it is contained within the managed data directory. Repo names already
// pass through ATLANTIS_REPO_ALLOWLIST, but this explicit check makes the bound
// provable to static analyzers that taint-track user input into filesystem APIs.
func (w *FileWorkspace) validateCloneDir(r models.Repo, p models.PullRequest, workspace string) (string, error) {
	cloneDir, err := w.cloneDir(r, p, workspace)
	if err != nil {
		return "", err
	}
	cloneDir = filepath.Clean(cloneDir)
	expectedPrefix := filepath.Clean(filepath.Join(w.DataDir, workingDirPrefix)) + string(filepath.Separator)
	if !strings.HasPrefix(cloneDir, expectedPrefix) {
		return "", fmt.Errorf("clone dir %q escapes managed data directory %q", cloneDir, expectedPrefix)
	}
	return cloneDir, nil
}

// sanitizeGitCredentials replaces any git clone urls that contain credentials
// in s with the sanitized versions.
func (w *FileWorkspace) sanitizeGitCredentials(s string, base models.Repo, head models.Repo) string {
	baseReplaced := strings.ReplaceAll(s, base.CloneURL, base.SanitizedCloneURL)
	return strings.ReplaceAll(baseReplaced, head.CloneURL, head.SanitizedCloneURL)
}

// Set the flag that indicates we need to check for upstream changes (if using merge checkout strategy)
func (w *FileWorkspace) SetCheckForUpstreamChanges() {
	w.CheckForUpstreamChanges = true
}

// DeletePlans removes saved plans across the pull's workspaces.
func (w *FileWorkspace) DeletePlans(repo models.Repo, pullNum int) error {
	dir, err := w.planPullDir(repo, models.PullRequest{Num: pullNum})
	if err != nil {
		return err
	}
	if err := utils.EnsureSubPathResolved(filepath.Join(w.localSharePlanDir(), workingDirPrefix), dir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return removeTfPlanFiles(dir)
}

func (w *FileWorkspace) DeletePlan(logger logging.SimpleLogging, r models.Repo, p models.PullRequest, workspace string, projectPath string, projectName string) error {
	planDir, err := w.planProjectDir(r, p, workspace, projectPath)
	if err != nil {
		return err
	}
	if w.InstanceScoped {
		root, err := w.planPullDir(r, p)
		if err != nil {
			return err
		}
		return removeAllSubPath(root, runtime.ArtifactDir(planDir, workspace, projectName))
	}
	planPath := filepath.Join(planDir, runtime.GetPlanFilename(workspace, projectName))
	if err := utils.EnsureSubPath(planDir, planPath); err != nil {
		return fmt.Errorf("plan path traversal detected: %w", err)
	}
	logger.Info("Deleting plan: %s", planPath)
	return utils.RemoveIgnoreNonExistent(planPath)
}

// getGitUntrackedFiles returns a list of Git untracked files in the working dir.
func (w *FileWorkspace) GetGitUntrackedFiles(logger logging.SimpleLogging, r models.Repo, p models.PullRequest, workspace string) ([]string, error) {
	workingDir, err := w.GetWorkingDir(r, p, workspace)
	if err != nil {
		return nil, err
	}

	logger.Debug("Checking for Git untracked files in directory: '%s'", workingDir)
	cmd := exec.Command("git", "ls-files", "--others", "--exclude-standard")
	cmd.Dir = workingDir

	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, err
	}

	untrackedFiles := strings.Split(string(output), "\n")[:]
	logger.Debug("Untracked files: '%s'", strings.Join(untrackedFiles, ","))
	return untrackedFiles, nil
}

// gitWriteLock acquires an exclusive lock for clone/reset/merge in the given clone dir.
// Callers must call the returned function to release the lock.
func (w *FileWorkspace) gitWriteLock(cloneDir string) func() {
	key := fmt.Sprintf("repo-lock/%s", cloneDir)
	value, _ := gitLocks.LoadOrStore(key, new(sync.RWMutex))
	mu := value.(*sync.RWMutex)
	mu.Lock()
	return func() { mu.Unlock() }
}

// GitReadLock acquires a shared lock so that clone/reset/merge (write lock) cannot run
// while steps are using the working dir. Call the returned function when steps are done.
func (w *FileWorkspace) GitReadLock(r models.Repo, p models.PullRequest, workspace string) func() {
	cloneDir, err := w.cloneDir(r, p, workspace)
	if err != nil {
		return func() {}
	}
	return w.gitReadLock(cloneDir)
}

// gitReadLock acquires the same shared lock as GitReadLock but by workspace dir path.
// Used when only the workspace directory path is available.
func (w *FileWorkspace) gitReadLock(workspaceDir string) func() {
	key := fmt.Sprintf("repo-lock/%s", workspaceDir)
	value, _ := gitLocks.LoadOrStore(key, new(sync.RWMutex))
	mu := value.(*sync.RWMutex)
	mu.RLock()
	return func() { mu.RUnlock() }
}

// gitRefLock acquires an exclusive lock for ref update operations.
// It is separate from the repo read lock to allow for concurrent repo read operations
// and not introduce unnecessary latency.
func (w *FileWorkspace) gitRefLock(workspaceDir string) func() {
	key := fmt.Sprintf("ref-lock/%s", workspaceDir)
	value, _ := gitLocks.LoadOrStore(key, new(sync.Mutex))
	mu := value.(*sync.Mutex)
	mu.Lock()
	return func() { mu.Unlock() }
}
