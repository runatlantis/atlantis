// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package events_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	. "github.com/petergtz/pegomock/v4"
	"github.com/runatlantis/atlantis/server"
	events_controllers "github.com/runatlantis/atlantis/server/controllers/events"
	"github.com/runatlantis/atlantis/server/core/sqlstore"
	"github.com/runatlantis/atlantis/server/events"
	"github.com/runatlantis/atlantis/server/events/models"
	vcsmocks "github.com/runatlantis/atlantis/server/events/vcs/mocks"
	"github.com/runatlantis/atlantis/server/jobs"
	"github.com/runatlantis/atlantis/server/logging"
	. "github.com/runatlantis/atlantis/testing"
)

// durableE2E holds one server's durable-storage runtime. Reusing DataDir in a
// second setup restarts the server against the same database.
type durableE2E struct {
	DataDir   string
	Store     *sqlstore.Store
	Jobs      *jobs.Service
	Execution *events.ExecutionCoordinator
	closed    bool
}

func (d *durableE2E) open(t *testing.T) {
	t.Helper()
	store, err := sqlstore.OpenServer(d.DataDir)
	Ok(t, err)
	// Startup marks work left by a previous process uncertain, as the server does.
	Ok(t, store.MarkPreviousExecutionsUncertain())
	d.Store = store
	d.Jobs = &jobs.Service{Store: store}
	d.Execution = &events.ExecutionCoordinator{Store: store}
	t.Cleanup(func() { d.stop(t) })
}

// stop ends this server's use of storage without touching rows, which is what
// a crash or restart leaves behind.
func (d *durableE2E) stop(t *testing.T) {
	t.Helper()
	if d.closed {
		return
	}
	d.closed = true
	Ok(t, d.Store.Close())
}

type durableServer struct {
	ctrl      events_controllers.VCSEventsController
	vcs       *vcsmocks.MockClient
	workspace *events.FileWorkspace
	storage   *durableE2E
}

func startDurableServer(t *testing.T, repoDir, headSHA string, storage *durableE2E) durableServer {
	t.Helper()
	userConfig.EnablePolicyChecksFlag = false
	ctrl, vcsClient, githubGetter, workspace := setupE2E(t, "simple", setupOption{durable: storage})
	workspace.TestingOverrideHeadCloneURL = fmt.Sprintf("file://%s", repoDir)
	When(githubGetter.GetPullRequest(Any[logging.SimpleLogging](), Any[models.Repo](), Any[int]())).ThenReturn(GitHubPullRequestParsed(headSHA), nil)
	When(vcsClient.GetModifiedFiles(Any[logging.SimpleLogging](), Any[models.Repo](), Any[models.PullRequest]())).ThenReturn([]string{"main.tf"}, nil)
	return durableServer{ctrl: ctrl, vcs: vcsClient, workspace: workspace, storage: storage}
}

func (s durableServer) comment(t *testing.T, body string) {
	t.Helper()
	w := httptest.NewRecorder()
	s.ctrl.Post(w, GitHubCommentEvent(t, body))
	ResponseContains(t, w, 200, "Processing...")
}

func (s durableServer) open(t *testing.T, headSHA string) {
	t.Helper()
	w := httptest.NewRecorder()
	s.ctrl.Post(w, GitHubPullRequestOpenedEvent(t, headSHA))
	ResponseContains(t, w, 200, "Processing...")
}

func (s durableServer) close(t *testing.T) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	s.ctrl.Post(w, GitHubPullRequestClosedEvent(t))
	return w
}

// replies returns every comment the server posted, in order.
func (s durableServer) replies() []string {
	_, _, _, comments, _ := s.vcs.VerifyWasCalled(AtLeast(0)).CreateComment(
		Any[logging.SimpleLogging](), Any[models.Repo](), Any[int](), Any[string](), Any[string]()).GetAllCapturedArguments()
	return comments
}

func lastReplyContains(t *testing.T, s durableServer, want string) {
	t.Helper()
	replies := s.replies()
	Assert(t, len(replies) > 0, "server posted no comments")
	last := replies[len(replies)-1]
	Assert(t, strings.Contains(last, want), "last comment does not contain %q:\n%s", want, last)
}

func skipUnlessDurableE2E(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.SkipNow()
	}
	ensureRunning014(t)
	RegisterMockTestingT(t)
	userConfig = server.UserConfig{}
}

// Locks and pull status live in SQLite, so a restarted server applies the plan
// that the first server recorded.
func TestDurableStoragePlanSurvivesRestart(t *testing.T) {
	skipUnlessDurableE2E(t)
	repoDir, headSHA := initializeRepo(t, "simple")
	storage := &durableE2E{}
	first := startDurableServer(t, repoDir, headSHA, storage)
	first.open(t, headSHA)
	lastReplyContains(t, first, "Plan: 3 to add")
	locks, err := storage.Store.List()
	Ok(t, err)
	Equals(t, 1, len(locks))
	first.storage.stop(t)

	restarted := startDurableServer(t, repoDir, headSHA, &durableE2E{DataDir: storage.DataDir})
	locks, err = restarted.storage.Store.List()
	Ok(t, err)
	Equals(t, 1, len(locks))
	restarted.comment(t, "atlantis apply")
	lastReplyContains(t, restarted, "Apply complete!")
	locks, err = restarted.storage.Store.List()
	Ok(t, err)
	Equals(t, 1, len(locks))
}

func TestDurableStorageIgnoresReopenAndAcceptsNextCommand(t *testing.T) {
	skipUnlessDurableE2E(t)
	repoDir, headSHA := initializeRepo(t, "simple")
	s := startDurableServer(t, repoDir, headSHA, &durableE2E{})
	s.open(t, headSHA)
	lastReplyContains(t, s, "Plan: 3 to add")
	ResponseContains(t, s.close(t), 200, "Pull request cleaned successfully")
	before := len(s.replies())

	request := GitHubPullRequestOpenedEvent(t, headSHA)
	body, err := io.ReadAll(request.Body)
	Ok(t, err)
	request.Body = io.NopCloser(bytes.NewReader(bytes.Replace(body, []byte(`"action": "opened"`), []byte(`"action": "reopened"`), 1)))
	response := httptest.NewRecorder()
	s.ctrl.Post(response, request)
	ResponseContains(t, response, 200, "Ignoring non-actionable pull request event")
	Equals(t, before, len(s.replies()))
	s.comment(t, "atlantis plan")
	lastReplyContains(t, s, "Plan: 3 to add")
}

// Automerge closes the PR while the apply still holds its claim for
// post-workflow hooks. The close must wait for the hooks, then clean up.
func TestDurableStorageCloseDefersCleanupUntilClaimReleases(t *testing.T) {
	skipUnlessDurableE2E(t)
	repoDir, headSHA := initializeRepo(t, "simple")
	s := startDurableServer(t, repoDir, headSHA, &durableE2E{})
	s.open(t, headSHA)
	lastReplyContains(t, s, "Plan: 3 to add")

	parser := &events.EventParser{GithubUser: "github-user", GithubToken: "github-token"}
	pull, _, _, err := parser.ParseGithubPull(logging.NewNoopLogger(t), GitHubPullRequestParsed(headSHA))
	Ok(t, err)
	dir, err := s.workspace.GetWorkingDir(pull.BaseRepo, pull, "default")
	Ok(t, err)
	planPath := filepath.Join(dir, "default.tfplan")

	entered, release := make(chan struct{}), make(chan struct{})
	var unblock sync.Once
	defer unblock.Do(func() { close(release) })
	When(mockPostWorkflowHookRunner.Run(Any[models.WorkflowHookCommandContext](), Any[string](), Any[string](), Any[string](), Any[string]())).Then(func([]Param) ReturnValues {
		close(entered)
		<-release
		return ReturnValues{"", "", nil}
	})
	done := make(chan struct{})
	go func() { defer close(done); s.comment(t, "atlantis plan") }()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("command did not enter its post-workflow hook")
	}

	ResponseContains(t, s.close(t), 200, "Pull request cleaned successfully")
	_, err = os.Stat(planPath)
	Ok(t, err)
	locks, err := s.storage.Store.List()
	Ok(t, err)
	Equals(t, 1, len(locks))
	status, err := s.storage.Store.GetPullStatus(pull)
	Ok(t, err)
	Assert(t, status != nil, "close removed pull status while the claim was held")

	unblock.Do(func() { close(release) })
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("command did not finish")
	}
	_, err = os.Stat(dir)
	Assert(t, os.IsNotExist(err), "deferred close kept the checkout: %v", err)
	locks, err = s.storage.Store.List()
	Ok(t, err)
	Equals(t, 0, len(locks))
	status, err = s.storage.Store.GetPullStatus(pull)
	Ok(t, err)
	Assert(t, status == nil, "deferred close kept pull status")
	ErrContains(t, "claim is missing", s.storage.Store.CheckClaim(pull))
	lastReplyContains(t, s, "Locks and plans deleted")
}

// A failed deferred close cleanup is not carried into the next command: a
// fresh plan keeps its plan file, lock and status after its own release.
func TestDurableStorageFailedCloseCleanupSparesNextCommand(t *testing.T) {
	skipUnlessDurableE2E(t)
	repoDir, headSHA := initializeRepo(t, "simple")
	s := startDurableServer(t, repoDir, headSHA, &durableE2E{})
	cleanup := s.storage.Execution.CloseCleanup
	var cleanups atomic.Int32
	s.storage.Execution.CloseCleanup = func(p models.PullRequest, log logging.SimpleLogging) error {
		if cleanups.Add(1) == 1 {
			return errors.New("injected cleanup failure")
		}
		return cleanup(p, log)
	}
	s.open(t, headSHA)
	lastReplyContains(t, s, "Plan: 3 to add")

	parser := &events.EventParser{GithubUser: "github-user", GithubToken: "github-token"}
	pull, _, _, err := parser.ParseGithubPull(logging.NewNoopLogger(t), GitHubPullRequestParsed(headSHA))
	Ok(t, err)
	dir, err := s.workspace.GetWorkingDir(pull.BaseRepo, pull, "default")
	Ok(t, err)
	planPath := filepath.Join(dir, "default.tfplan")

	entered, release := make(chan struct{}), make(chan struct{})
	var unblock sync.Once
	defer unblock.Do(func() { close(release) })
	var hooks atomic.Int32
	When(mockPostWorkflowHookRunner.Run(Any[models.WorkflowHookCommandContext](), Any[string](), Any[string](), Any[string](), Any[string]())).Then(func([]Param) ReturnValues {
		// Only the plan that the close interrupts blocks.
		if hooks.Add(1) == 1 {
			close(entered)
			<-release
		}
		return ReturnValues{"", "", nil}
	})
	done := make(chan struct{})
	go func() { defer close(done); s.comment(t, "atlantis plan") }()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("command did not enter its post-workflow hook")
	}
	ResponseContains(t, s.close(t), 200, "Pull request cleaned successfully")
	unblock.Do(func() { close(release) })
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("command did not finish")
	}
	Equals(t, int32(1), cleanups.Load())

	// The PR is reopened and planned again.
	s.comment(t, "atlantis plan")
	lastReplyContains(t, s, "Plan: 3 to add")
	Equals(t, int32(1), cleanups.Load())
	_, err = os.Stat(planPath)
	Ok(t, err)
	locks, err := s.storage.Store.List()
	Ok(t, err)
	Equals(t, 1, len(locks))
	status, err := s.storage.Store.GetPullStatus(pull)
	Ok(t, err)
	Assert(t, status != nil, "the fresh plan lost its pull status")
}

func TestDurableStorageCancelKeepsActiveOwnership(t *testing.T) {
	skipUnlessDurableE2E(t)
	repoDir, headSHA := initializeRepo(t, "simple")
	s := startDurableServer(t, repoDir, headSHA, &durableE2E{})
	s.open(t, headSHA)
	lastReplyContains(t, s, "Plan: 3 to add")
	pull, _, _, err := (&events.EventParser{GithubUser: "github-user", GithubToken: "github-token"}).ParseGithubPull(logging.NewNoopLogger(t), GitHubPullRequestParsed(headSHA))
	Ok(t, err)
	before, err := s.storage.Store.RecoveryJob(pull.BaseRepo, pull.Num)
	Ok(t, err)
	Assert(t, before != "", "the initial plan job was not persisted")
	entered, release := make(chan struct{}), make(chan struct{})
	var unblock sync.Once
	defer unblock.Do(func() { close(release) })
	When(mockPreWorkflowHookRunner.Run(Any[models.WorkflowHookCommandContext](), Any[string](), Any[string](), Any[string](), Any[string]())).Then(func([]Param) ReturnValues {
		close(entered)
		<-release
		return ReturnValues{"", "", nil}
	})
	done := make(chan struct{})
	go func() { defer close(done); s.comment(t, "atlantis plan") }()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("command did not enter its hook")
	}
	s.comment(t, "atlantis cancel")
	lastReplyContains(t, s, "Running operations will continue")
	s.comment(t, "atlantis apply")
	lastReplyContains(t, s, `cannot run "apply": pull request 2 is currently locked by "plan" for commit `+headSHA[:7])
	unblock.Do(func() { close(release) })
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("cancelled command did not finish")
	}
	after, err := s.storage.Store.RecoveryJob(pull.BaseRepo, pull.Num)
	Ok(t, err)
	Equals(t, before, after)
	ErrContains(t, "claim is missing", s.storage.Store.CheckClaim(pull))
}

func TestDurableStorageRecoveryDiscardsPlansWithRepoLockingDisabled(t *testing.T) {
	skipUnlessDurableE2E(t)
	userConfig.DisableRepoLocking = true
	t.Cleanup(func() { userConfig.DisableRepoLocking = false })
	repoDir, headSHA := initializeRepo(t, "simple")
	storage := &durableE2E{}
	first := startDurableServer(t, repoDir, headSHA, storage)
	first.open(t, headSHA)
	lastReplyContains(t, first, "Plan: 3 to add")
	locks, err := storage.Store.List()
	Ok(t, err)
	Equals(t, 0, len(locks))
	pull, _, _, err := (&events.EventParser{GithubUser: "github-user", GithubToken: "github-token"}).ParseGithubPull(logging.NewNoopLogger(t), GitHubPullRequestParsed(headSHA))
	Ok(t, err)
	workingDir, err := first.workspace.GetWorkingDir(pull.BaseRepo, pull, "default")
	Ok(t, err)
	plan := filepath.Join(workingDir, "default.tfplan")
	_, err = os.Stat(plan)
	Ok(t, err)
	Ok(t, storage.Store.AcquireClaim(pull, "interrupted-owner", "plan"))
	storage.stop(t)

	restarted := startDurableServer(t, repoDir, headSHA, &durableE2E{DataDir: storage.DataDir})
	restarted.comment(t, "atlantis unlock --confirm-stopped")
	lastReplyContains(t, restarted, "plans discarded")
	_, err = os.Stat(plan)
	Assert(t, os.IsNotExist(err), "expected saved plan to be removed, got %v", err)
	status, err := restarted.storage.Store.GetPullStatus(pull)
	Ok(t, err)
	Equals(t, models.DiscardedPlanStatus, status.Projects[0].Status)
	Equals(t, "", status.Projects[0].PlanHash)
	_, err = os.Stat(filepath.Join(workingDir, ".git"))
	Ok(t, err)
}
