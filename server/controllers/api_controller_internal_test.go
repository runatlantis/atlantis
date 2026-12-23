// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package controllers

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/mux"

	"github.com/runatlantis/atlantis/server/core/locking"
	"github.com/runatlantis/atlantis/server/core/sqlstore"
	"github.com/runatlantis/atlantis/server/events"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/logging"
	. "github.com/runatlantis/atlantis/testing"
)

func TestVerifyNonPRBaseBranchReachabilityUnshallowsReachableCommit(t *testing.T) {
	origin := initReachabilityRepo(t)
	oldCommit := strings.TrimSpace(runControllerGit(t, origin, "rev-parse", "old"))
	cloneDir := cloneShallowRef(t, origin, "main")
	runControllerGit(t, cloneDir, "fetch", "--depth=1", "origin", "tag", "old")
	runControllerGit(t, cloneDir, "checkout", "--detach", oldCommit)

	_, err := runControllerGitAllowError(cloneDir, "merge-base", "--is-ancestor", oldCommit, "refs/remotes/origin/main")
	Assert(t, err != nil, "expected shallow merge-base check to fail before unshallowing")

	ctx := &command.Context{
		Log: logging.NewNoopLogger(t),
		Pull: models.PullRequest{
			Num:        -1,
			BaseBranch: "main",
			HeadBranch: "refs/tags/old",
			HeadCommit: oldCommit,
		},
	}
	Ok(t, verifyNonPRBaseBranchReachability(ctx, cloneDir))
	_, err = os.Stat(filepath.Join(cloneDir, ".git", "shallow"))
	Assert(t, os.IsNotExist(err), "expected verification to unshallow the checkout")
}

func TestVerifyNonPRBaseBranchReachabilityRejectsUnreachableCommitAfterUnshallow(t *testing.T) {
	origin := initReachabilityRepo(t)
	runControllerGit(t, origin, "checkout", "--orphan", "unrelated")
	runControllerGit(t, origin, "commit", "--allow-empty", "-m", "unrelated")
	unrelatedCommit := strings.TrimSpace(runControllerGit(t, origin, "rev-parse", "HEAD"))
	runControllerGit(t, origin, "tag", "unrelated")
	cloneDir := cloneShallowRef(t, origin, "unrelated")

	ctx := &command.Context{
		Log: logging.NewNoopLogger(t),
		Pull: models.PullRequest{
			Num:        -1,
			BaseBranch: "main",
			HeadBranch: "refs/tags/unrelated",
			HeadCommit: unrelatedCommit,
		},
	}
	err := verifyNonPRBaseBranchReachability(ctx, cloneDir)
	ErrContains(t, "is not reachable from base_branch", err)
}

func TestResolveNonPRHeadCommitSkipsNonSyntheticPull(t *testing.T) {
	repoDir := initReachabilityRepo(t)
	ctx := &command.Context{
		Pull: models.PullRequest{
			Num:        0,
			HeadCommit: "main",
		},
	}

	Ok(t, resolveNonPRHeadCommit(ctx, repoDir))
	Equals(t, "main", ctx.Pull.HeadCommit)
}

func TestResolveNonPRHeadCommitUpdatesSyntheticNegativePull(t *testing.T) {
	repoDir := initReachabilityRepo(t)
	headCommit := strings.TrimSpace(runControllerGit(t, repoDir, "rev-parse", "HEAD"))
	ctx := &command.Context{
		Pull: models.PullRequest{
			Num:        -1,
			HeadCommit: "main",
		},
	}

	Ok(t, resolveNonPRHeadCommit(ctx, repoDir))
	Equals(t, headCommit, ctx.Pull.HeadCommit)
}

func TestResolveAPIHeadCommitUpdatesPRBranchRef(t *testing.T) {
	repoDir := initReachabilityRepo(t)
	headCommit := strings.TrimSpace(runControllerGit(t, repoDir, "rev-parse", "HEAD"))
	ctx := &command.Context{
		Pull: models.PullRequest{
			Num:        123,
			HeadCommit: "main",
		},
	}

	Ok(t, resolveAPIHeadCommit(ctx, repoDir, false))
	Equals(t, headCommit, ctx.Pull.HeadCommit)
}

func TestAPIResolvePRHead_BranchCheckoutUsesHEADWhenHEADIsMergeCommit(t *testing.T) {
	repoDir := initReachabilityRepo(t)
	runControllerGit(t, repoDir, "checkout", "-b", "feature", "old")
	runControllerGit(t, repoDir, "commit", "--allow-empty", "-m", "feature")
	runControllerGit(t, repoDir, "checkout", "main")
	runControllerGit(t, repoDir, "merge", "--no-ff", "feature", "-m", "merge feature")
	mergeHead := strings.TrimSpace(runControllerGit(t, repoDir, "rev-parse", "HEAD"))
	secondParent := strings.TrimSpace(runControllerGit(t, repoDir, "rev-parse", "HEAD^2"))
	ctx := &command.Context{
		Pull: models.PullRequest{
			Num:        123,
			HeadCommit: "main",
		},
	}

	Ok(t, resolveAPIHeadCommit(ctx, repoDir, false))
	Equals(t, mergeHead, ctx.Pull.HeadCommit)
	Assert(t, ctx.Pull.HeadCommit != secondParent, "expected branch checkout to use HEAD, not HEAD^2")
}

func TestAPIResolvePRHead_MergeCheckoutUsesHEADSecondParent(t *testing.T) {
	repoDir := initReachabilityRepo(t)
	runControllerGit(t, repoDir, "checkout", "-b", "feature", "old")
	runControllerGit(t, repoDir, "commit", "--allow-empty", "-m", "feature")
	featureHead := strings.TrimSpace(runControllerGit(t, repoDir, "rev-parse", "HEAD"))
	runControllerGit(t, repoDir, "checkout", "main")
	runControllerGit(t, repoDir, "merge", "--no-ff", "feature", "-m", "merge feature")
	mergeHead := strings.TrimSpace(runControllerGit(t, repoDir, "rev-parse", "HEAD"))
	ctx := &command.Context{
		Pull: models.PullRequest{
			Num:        123,
			HeadCommit: "main",
		},
	}

	Ok(t, resolveAPIHeadCommit(ctx, repoDir, true))
	Equals(t, featureHead, ctx.Pull.HeadCommit)
	Assert(t, ctx.Pull.HeadCommit != mergeHead, "expected PR head, not merge commit")
}

func initReachabilityRepo(t *testing.T) string {
	t.Helper()
	repoDir := newReachabilityGitTempDir(t, "reachability-origin-*")
	runControllerGit(t, repoDir, "init", "--initial-branch=main")
	disableReachabilityGitMaintenance(t, repoDir)
	runControllerGit(t, repoDir, "config", "user.email", "atlantisbot@runatlantis.io")
	runControllerGit(t, repoDir, "config", "user.name", "atlantisbot")
	runControllerGit(t, repoDir, "config", "commit.gpgsign", "false")
	runControllerGit(t, repoDir, "commit", "--allow-empty", "-m", "old")
	runControllerGit(t, repoDir, "tag", "old")
	runControllerGit(t, repoDir, "commit", "--allow-empty", "-m", "new")
	return repoDir
}

func cloneShallowRef(t *testing.T, origin string, ref string) string {
	t.Helper()
	cloneDir := filepath.Join(newReachabilityGitTempDir(t, "reachability-clone-*"), "clone")
	cmd := exec.Command("git", "clone", "--depth=1", "--branch", ref, "file://"+origin, cloneDir) //nolint:gosec
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("running git clone: %s: %v", output, err)
	}
	disableReachabilityGitMaintenance(t, cloneDir)
	return cloneDir
}

func newReachabilityGitTempDir(t *testing.T, pattern string) string {
	t.Helper()
	dir, err := os.MkdirTemp("", pattern)
	Ok(t, err)
	t.Cleanup(func() {
		for range 5 {
			if err := os.RemoveAll(dir); err == nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	return dir
}

func disableReachabilityGitMaintenance(t *testing.T, repoDir string) {
	t.Helper()
	runControllerGit(t, repoDir, "config", "--local", "gc.auto", "0")
	runControllerGit(t, repoDir, "config", "--local", "maintenance.auto", "false")
}

func runControllerGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	output, err := runControllerGitAllowError(dir, args...)
	if err != nil {
		t.Fatalf("running git %s: %s: %v", strings.Join(args, " "), output, err)
	}
	return output
}

func runControllerGitAllowError(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...) //nolint:gosec
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	return string(output), err
}

type reservationRecorder struct {
	locking.Locker
	calls int
	repo  models.Repo
}

func (r *reservationRecorder) UnlockByPull(repo models.Repo, _ int) ([]models.ProjectLock, error) {
	r.calls++
	r.repo = repo
	return nil, nil
}

func TestAPICleanupPreservesPRReservations(t *testing.T) {
	store, err := sqlstore.OpenServer(t.TempDir())
	Ok(t, err)
	defer store.Close()
	locker := &reservationRecorder{}
	controller := &APIController{Locker: locker, Execution: &events.ExecutionCoordinator{Store: store}}
	controller.cleanupProjectLocks(&command.Context{Pull: models.PullRequest{Num: 42}, Log: logging.NewNoopLogger(t)})
	Equals(t, 0, locker.calls)
}

func TestAPICleanupRequiresPersistedCompletion(t *testing.T) {
	store, err := sqlstore.OpenServer(t.TempDir())
	Ok(t, err)
	defer store.Close()
	locker := &reservationRecorder{}
	controller := &APIController{Locker: locker, Execution: &events.ExecutionCoordinator{Store: store}}
	pull := models.PullRequest{Num: -1, BaseRepo: models.Repo{FullName: "org/repo"}, Execution: &models.Execution{ID: "owner"}}
	Ok(t, store.AcquireClaim(pull, "owner", "plan"))
	pull.BaseRepo.Execution = pull.Execution
	job := models.Job{ID: "apply", Pull: pull, Project: models.NewProject("org/repo", ".", ""), Workspace: "default", Command: "apply"}
	Ok(t, store.StartJob(job))
	ctx := &command.Context{Pull: pull, HeadRepo: models.Repo{FullName: "fork/repo"}, Log: logging.NewNoopLogger(t)}
	controller.cleanupProjectLocks(ctx)
	Equals(t, 0, locker.calls)
	Ok(t, store.FinishJob(job.ID, job.Pull.ExecutionID(), "succeeded", ""))
	controller.cleanupProjectLocks(ctx)
	Equals(t, 1, locker.calls)
	Equals(t, "org/repo", locker.repo.FullName)
	Ok(t, store.MarkUncertain(pull))
	controller.cleanupProjectLocks(ctx)
	Equals(t, 1, locker.calls)
}

// Legacy cleanup keeps the head repository unlock it had before durable storage.
func TestLegacyAPICleanupUsesHeadRepository(t *testing.T) {
	locker := &reservationRecorder{}
	controller := &APIController{Locker: locker}
	controller.cleanupProjectLocks(&command.Context{Pull: models.PullRequest{Num: 42, BaseRepo: models.Repo{FullName: "base/repo"}}, HeadRepo: models.Repo{FullName: "fork/repo"}, Log: logging.NewNoopLogger(t)})
	Equals(t, 1, locker.calls)
	Equals(t, "fork/repo", locker.repo.FullName)
}

// Without durable storage, synthetic pull numbers keep the legacy clock and
// counter derivation.
func TestLegacyNextNonPRPullNumUsesClockRange(t *testing.T) {
	controller := &APIController{}
	for range 128 {
		n := controller.nextNonPRPullNum()
		if n >= 0 || int64(-n) > 0x3fffffff+nonPRPullCounter.Load() {
			t.Fatalf("legacy synthetic pull number %d is outside the clock range", n)
		}
	}
}

func TestDurableSyntheticPullNumStaysNegative(t *testing.T) {
	controller := &APIController{Execution: &events.ExecutionCoordinator{}}
	n := controller.nextNonPRPullNum()
	Assert(t, n < 0, "synthetic pull number %d is not negative", n)
}

func TestDurableAPISetupFailureCleansCheckoutOnce(t *testing.T) {
	for _, tc := range []struct {
		name       string
		preclaimed bool
	}{
		{name: "setup acquires claim"},
		{name: "caller already owns claim", preclaimed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, err := sqlstore.OpenServer(t.TempDir())
			Ok(t, err)
			t.Cleanup(func() { Ok(t, store.Close()) })
			drainer := &events.Drainer{}
			execution := &events.ExecutionCoordinator{Store: store, Drainer: drainer}
			locker := events.NewDefaultWorkingDirLocker()
			repo := models.Repo{FullName: "org/infra"}
			pull := models.PullRequest{Num: -7, BaseRepo: repo}
			scopedRepo := repo
			scopedRepo.Execution = &models.Execution{ID: "workspace-holder"}
			unlock, err := locker.TryLock(events.WorkingDirectoryRepoKey(scopedRepo), pull.Num, events.DefaultWorkspace, events.DefaultRepoRelDir, "", command.Plan, events.WorkingDirLockMetadata{})
			Ok(t, err)
			defer unlock()
			dir := &recoveryWorkingDir{}
			controller := &APIController{Execution: execution, WorkingDirLocker: locker, WorkingDir: dir}
			ctx := &command.Context{API: true, Pull: pull, Log: logging.NewNoopLogger(t)}
			if tc.preclaimed {
				release, err := execution.Acquire(ctx, command.Plan)
				Ok(t, err)
				defer release()
				Equals(t, 1, drainer.GetStatus().InProgressOps)
			}

			ErrContains(t, "currently locked", controller.apiSetup(ctx, command.Plan))
			Equals(t, 1, dir.calls)
			ErrContains(t, "claim is missing", store.CheckClaim(ctx.Pull))
			Equals(t, 0, drainer.GetStatus().InProgressOps)
		})
	}
}

type recoveryWorkingDir struct {
	events.WorkingDir
	err   error
	calls int
}

func (d *recoveryWorkingDir) Delete(logging.SimpleLogging, models.Repo, models.PullRequest) error {
	d.calls++
	return d.err
}

func recoveryAPI(t *testing.T) (*APIController, *sqlstore.Store, models.PullRequest, []models.Job, *recoveryWorkingDir) {
	t.Helper()
	store, err := sqlstore.OpenServer(t.TempDir())
	Ok(t, err)
	t.Cleanup(func() { _ = store.Close() })
	pull := models.PullRequest{Num: -1, BaseRepo: models.Repo{FullName: "org/repo", VCSHost: models.VCSHost{Hostname: "git.example"}}, Execution: &models.Execution{ID: "old-owner"}}
	Ok(t, store.AcquireClaim(pull, pull.ExecutionID(), "plan"))
	pull.BaseRepo.Execution = pull.Execution
	var jobs []models.Job
	for _, name := range []string{"first", "second"} {
		job := models.Job{ID: uuid.NewString(), Pull: pull, Project: models.NewProject("org/repo", name, name), Workspace: "default", Command: "apply"}
		Ok(t, store.StartJob(job))
		acquired, _, err := store.TryLock(models.ProjectLock{Pull: pull, Project: job.Project, Workspace: job.Workspace})
		Ok(t, err)
		Assert(t, acquired, "project reservation was not acquired")
		jobs = append(jobs, job)
	}
	allowed, err := events.NewRepoAllowlistChecker("*")
	Ok(t, err)
	directory := &recoveryWorkingDir{}
	controller := &APIController{APISecret: []byte("secret"), Logger: logging.NewNoopLogger(t), Execution: &events.ExecutionCoordinator{Store: store, Drainer: &events.Drainer{}}, Locker: locking.NewClient(store), WorkingDir: directory, RepoAllowlistChecker: allowed}
	return controller, store, pull, jobs, directory
}

func unlockAPIRequest(t *testing.T, controller *APIController, id, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/api/jobs/"+id+"/unlock", strings.NewReader(body))
	r.Header.Set(atlantisTokenHeader, token)
	r = mux.SetURLVars(r, map[string]string{"job-id": id})
	w := httptest.NewRecorder()
	controller.UnlockJob(w, r)
	return w
}

func TestAPIJobUnlockReconcilesWholeInvocation(t *testing.T) {
	controller, store, pull, jobs, directory := recoveryAPI(t)
	Equals(t, http.StatusUnauthorized, unlockAPIRequest(t, controller, jobs[0].ID, "", `{"confirm_stopped":true}`).Code)
	Equals(t, http.StatusBadRequest, unlockAPIRequest(t, controller, jobs[0].ID, "secret", `{}`).Code)
	Equals(t, http.StatusConflict, unlockAPIRequest(t, controller, jobs[0].ID, "secret", `{"confirm_stopped":true}`).Code)
	Equals(t, 0, directory.calls)
	Ok(t, store.MarkUncertain(pull))
	response := unlockAPIRequest(t, controller, jobs[0].ID, "secret", `{"confirm_stopped":true}`)
	Assert(t, response.Code == http.StatusOK, "recovery failed: %s", response.Body.String())
	for _, old := range jobs {
		job, err := store.Job(old.ID)
		Ok(t, err)
		Equals(t, "interrupted", job.State)
		Equals(t, pull.Num, job.Pull.Num)
		Equals(t, pull.ExecutionID(), job.ExecutionID)
	}
	locks, err := store.List()
	Ok(t, err)
	Equals(t, 0, len(locks))
	ErrContains(t, "claim is missing", store.CheckClaim(pull))
	Equals(t, http.StatusOK, unlockAPIRequest(t, controller, jobs[0].ID, "secret", `{"confirm_stopped":true}`).Code)
}

func TestAPIJobUnlockRetainsReservationsOnCleanupFailure(t *testing.T) {
	controller, store, pull, jobs, directory := recoveryAPI(t)
	Ok(t, store.MarkUncertain(pull))
	directory.err = errors.New("filesystem unavailable")
	Equals(t, http.StatusInternalServerError, unlockAPIRequest(t, controller, jobs[0].ID, "secret", `{"confirm_stopped":true}`).Code)
	locks, err := store.List()
	Ok(t, err)
	Equals(t, 2, len(locks))
	directory.err = nil
	Equals(t, http.StatusOK, unlockAPIRequest(t, controller, jobs[0].ID, "secret", `{"confirm_stopped":true}`).Code)
}

func TestAPIJobUnlockRejectsMalformedAndDisallowedRequests(t *testing.T) {
	controller, store, pull, jobs, _ := recoveryAPI(t)
	Ok(t, store.MarkUncertain(pull))
	for _, body := range []string{`{"confirm_stopped":false}`, `{"confirm_stopped":true,"actor":"spoofed"}`, `{"confirm_stopped":true} {}`, strings.Repeat(" ", 1025)} {
		Equals(t, http.StatusBadRequest, unlockAPIRequest(t, controller, jobs[0].ID, "secret", body).Code)
	}
	Equals(t, http.StatusNotFound, unlockAPIRequest(t, controller, uuid.NewString(), "secret", `{"confirm_stopped":true}`).Code)
	allowed, err := events.NewRepoAllowlistChecker("git.example/other/*")
	Ok(t, err)
	controller.RepoAllowlistChecker = allowed
	Equals(t, http.StatusForbidden, unlockAPIRequest(t, controller, jobs[0].ID, "secret", `{"confirm_stopped":true}`).Code)
	locks, err := store.List()
	Ok(t, err)
	Equals(t, 2, len(locks))
}

func TestAPIJobUnlockDoesNotRecoverAnotherInvocation(t *testing.T) {
	controller, store, pull, jobs, _ := recoveryAPI(t)
	for _, job := range jobs {
		Ok(t, store.FinishJob(job.ID, job.Pull.ExecutionID(), "failed", "failed"))
	}
	Ok(t, store.ReleaseClaim(pull))
	other := pull
	other.Num--
	other.Execution = &models.Execution{ID: "another-invocation"}
	other.BaseRepo.Execution = other.Execution
	Ok(t, store.AcquireClaim(other, other.ExecutionID(), "plan"))
	project := models.NewProject(other.BaseRepo.FullName, "another-project", "")
	acquired, _, err := store.TryLock(models.ProjectLock{Pull: other, Project: project, Workspace: "default"})
	Ok(t, err)
	Assert(t, acquired, "another invocation's reservation missing")
	otherJob := models.Job{ID: uuid.NewString(), Pull: other, Project: project, Workspace: "default", Command: "apply"}
	Ok(t, store.StartJob(otherJob))
	Ok(t, store.MarkUncertain(other))
	Equals(t, http.StatusOK, unlockAPIRequest(t, controller, jobs[0].ID, "secret", `{"confirm_stopped":true}`).Code)
	locks, err := store.List()
	Ok(t, err)
	Equals(t, 1, len(locks))
	Equals(t, other.Num, locks[0].Pull.Num)
	ErrContains(t, "claim is inactive", store.CheckClaim(other))
	unchanged, err := store.Job(otherJob.ID)
	Ok(t, err)
	Equals(t, "running", unchanged.State)
	Equals(t, other.ExecutionID(), unchanged.ExecutionID)
}
