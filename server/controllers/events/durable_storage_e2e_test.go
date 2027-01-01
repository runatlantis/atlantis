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
	"github.com/runatlantis/atlantis/server/core/runtime"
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
	// Apply uses the persisted inventory, not plan files found on disk.
	pull := models.PullRequest{Num: 2, BaseRepo: models.Repo{FullName: "runatlantis/atlantis-tests", VCSHost: models.VCSHost{Hostname: "github.com", Type: models.Github}}}
	clone, err := first.workspace.GetWorkingDir(pull.BaseRepo, pull, "default")
	Ok(t, err)
	Ok(t, os.WriteFile(filepath.Join(clone, "unrelated.tfplan"), []byte("unregistered plan"), 0o600))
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

func durablePlanPath(t *testing.T, s durableServer, pull models.PullRequest, dir string) string {
	t.Helper()
	plans, err := s.storage.Store.PendingPlanArtifacts(pull.BaseRepo, pull.Num, nil)
	Ok(t, err)
	Equals(t, 1, len(plans))
	return filepath.Join(runtime.ArtifactDir(dir, "default", ""), "default.tfplan")
}

func TestDurableStorageRestoresAlteredPlanFile(t *testing.T) {
	skipUnlessDurableE2E(t)
	repoDir, headSHA := initializeRepo(t, "simple")
	s := startDurableServer(t, repoDir, headSHA, &durableE2E{})
	s.open(t, headSHA)
	lastReplyContains(t, s, "Plan: 3 to add")
	pull := models.PullRequest{Num: 2, BaseRepo: models.Repo{FullName: "runatlantis/atlantis-tests", VCSHost: models.VCSHost{Hostname: "github.com", Type: models.Github}}}
	clone, err := s.workspace.GetWorkingDir(pull.BaseRepo, pull, "default")
	Ok(t, err)
	Ok(t, os.WriteFile(durablePlanPath(t, s, pull, clone), []byte("altered"), 0o600))
	s.comment(t, "atlantis apply")
	lastReplyContains(t, s, "Apply complete!")
}

// Plans live in the database, so apply works after the restarted server
// lost its working directories.
func TestDurableStoragePlanSurvivesLostCheckout(t *testing.T) {
	const staging = "version: 3\nprojects:\n  - dir: .\n    workspace: staging\n"
	for name, tc := range map[string]struct{ config, apply string }{
		"apply":             {apply: "atlantis apply"},
		"apply -d":          {apply: "atlantis apply -d ."},
		"named workspace":   {config: staging, apply: "atlantis apply"},
		"deleted workspace": {config: staging, apply: "atlantis apply"},
	} {
		t.Run(name, func(t *testing.T) {
			skipUnlessDurableE2E(t)
			repoDir, headSHA := initializeRepo(t, "simple")
			workspaceDir := t.TempDir()
			if tc.config != "" {
				// Keep the workspace in a backend that outlives the checkout.
				backend := fmt.Sprintf("terraform {\n  backend \"local\" {\n    workspace_dir = %q\n  }\n}\n", workspaceDir)
				Ok(t, os.WriteFile(filepath.Join(repoDir, "backend.tf"), []byte(backend), 0600))
				Ok(t, os.WriteFile(filepath.Join(repoDir, "atlantis.yaml"), []byte(tc.config), 0o600))
				runCmd(t, repoDir, "git", "add", "-A")
				runCmd(t, repoDir, "git", "commit", "-m", "configure workspace")
				headSHA = strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))
			}
			storage := &durableE2E{}
			first := startDurableServer(t, repoDir, headSHA, storage)
			first.open(t, headSHA)
			lastReplyContains(t, first, "Plan: 3 to add")
			first.storage.stop(t)
			Ok(t, os.RemoveAll(filepath.Join(storage.DataDir, "repos")))

			restarted := startDurableServer(t, repoDir, headSHA, &durableE2E{DataDir: storage.DataDir})
			if name == "deleted workspace" {
				Ok(t, os.RemoveAll(filepath.Join(workspaceDir, "staging")))
			}
			restarted.comment(t, tc.apply)
			if name == "deleted workspace" {
				lastReplyContains(t, restarted, "workspace \"staging\" does not exist")
				_, err := os.Stat(filepath.Join(workspaceDir, "staging"))
				Assert(t, os.IsNotExist(err), "apply created a workspace")
			} else {
				lastReplyContains(t, restarted, "Apply complete!")
			}
		})
	}
}

func TestDurableStorageApplyInitialization(t *testing.T) {
	const withoutInit = `
    apply:
      steps:
        - apply`
	for name, workflow := range map[string]string{
		"custom plan stage": `
    plan:
      steps:
        - run: 'mkdir "$ARTIFACTS_DIR/build" && echo payload > "$ARTIFACTS_DIR/build/lambda.zip"'
        - init
        - plan
        - show
    apply:
      steps:
        - init
        - run: 'test "$(cat "$ARTIFACTS_DIR/build/lambda.zip")" = payload && test -f "$PLANFILE" && test -s "$SHOWFILE"'
        - apply`,
		"without init in new checkout":      withoutInit,
		"without init in original checkout": withoutInit,
	} {
		t.Run(name, func(t *testing.T) {
			skipUnlessDurableE2E(t)
			repoDir, _ := initializeRepo(t, "simple")
			config := "version: 3\nprojects:\n  - dir: .\n    workflow: custom\nworkflows:\n  custom:" + workflow + "\n"
			Ok(t, os.WriteFile(filepath.Join(repoDir, "atlantis.yaml"), []byte(config), 0o600))
			runCmd(t, repoDir, "git", "add", "-A")
			runCmd(t, repoDir, "git", "commit", "-m", "configure workflow")
			headSHA := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))

			storage := &durableE2E{}
			first := startDurableServer(t, repoDir, headSHA, storage)
			first.open(t, headSHA)
			lastReplyContains(t, first, "Plan: 3 to add")
			first.storage.stop(t)
			if name != "without init in original checkout" {
				Ok(t, os.RemoveAll(filepath.Join(storage.DataDir, "repos")))
			}
			restarted := startDurableServer(t, repoDir, headSHA, &durableE2E{DataDir: storage.DataDir})
			restarted.comment(t, "atlantis apply")
			if name != "without init in new checkout" {
				lastReplyContains(t, restarted, "Apply complete!")
			} else {
				lastReplyContains(t, restarted, "Error:")
				Assert(t, !strings.Contains(strings.Join(restarted.replies(), ""), "Apply complete!"), "uninitialized apply succeeded")
			}
		})
	}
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
	_, err = os.Stat(durablePlanPath(t, s, pull, dir))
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
	_, err = os.Stat(durablePlanPath(t, s, pull, dir))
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
	plan := durablePlanPath(t, first, pull, workingDir)
	_, err = os.Stat(plan)
	Ok(t, err)
	Ok(t, storage.Store.AcquireClaim(pull, "interrupted-owner", "plan"))
	storage.stop(t)

	restarted := startDurableServer(t, repoDir, headSHA, &durableE2E{DataDir: storage.DataDir})
	restarted.comment(t, "atlantis unlock --confirm-stopped")
	lastReplyContains(t, restarted, "plans discarded")
	_, err = os.Stat(filepath.Dir(plan))
	Assert(t, os.IsNotExist(err), "expected artifact directory to be removed, got %v", err)
	status, err := restarted.storage.Store.GetPullStatus(pull)
	Ok(t, err)
	Equals(t, models.DiscardedPlanStatus, status.Projects[0].Status)
	Equals(t, "", status.Projects[0].PlanHash)
	_, err = os.Stat(filepath.Join(workingDir, ".git"))
	Ok(t, err)
}

func TestDurableStoragePlanInvalidationScope(t *testing.T) {
	skipUnlessDurableE2E(t)
	repo, _ := initializeRepo(t, "simple")
	for _, dir := range []string{"a", "b"} {
		Ok(t, os.Mkdir(filepath.Join(repo, dir), 0700))
		Ok(t, os.WriteFile(filepath.Join(repo, dir, "main.tf"), []byte("resource \"terraform_data\" \"example\" { input = \""+dir+"\" }\n"), 0600))
	}
	cfg := "version: 3\nprojects:\n- dir: a\n  name: a\n- dir: b\n  name: b\n"
	Ok(t, os.WriteFile(filepath.Join(repo, "atlantis.yaml"), []byte(cfg), 0600))
	runCmd(t, repo, "git", "add", ".")
	runCmd(t, repo, "git", "commit", "-m", "configure two projects")
	head := strings.TrimSpace(runCmd(t, repo, "git", "rev-parse", "HEAD"))
	storage := &durableE2E{}
	s := startDurableServer(t, repo, head, storage)
	When(s.vcs.GetModifiedFiles(Any[logging.SimpleLogging](), Any[models.Repo](), Any[models.PullRequest]())).ThenReturn([]string{"a/main.tf", "b/main.tf"}, nil)
	s.open(t, head)
	lastReplyContains(t, s, "Plan: 1 to add")
	storedPull := models.PullRequest{Num: 2, BaseRepo: models.Repo{FullName: "runatlantis/atlantis-tests", VCSHost: models.VCSHost{Hostname: "github.com", Type: models.Github}}}
	lookup := func(name string) []byte {
		artifact, err := storage.Store.PlanArtifact(storedPull, models.NewProject(storedPull.BaseRepo.FullName, name, name), "default")
		Ok(t, err)
		if artifact == nil {
			return nil
		}
		return artifact.Content
	}
	clone, err := s.workspace.GetWorkingDir(storedPull.BaseRepo, storedPull, "default")
	Ok(t, err)
	original, err := storage.Store.PendingPlanArtifacts(storedPull.BaseRepo, storedPull.Num, nil)
	Ok(t, err)
	Equals(t, 2, len(original))
	stale := filepath.Join(runtime.ArtifactDir(filepath.Join(clone, "a"), "default", "a"), "old.zip")
	Ok(t, os.WriteFile(stale, []byte("old"), 0600))
	originalB := lookup("b")
	Assert(t, len(originalB) > 0, "initial plan for B missing")
	s.comment(t, "atlantis plan -p a")
	lastReplyContains(t, s, "Plan: 1 to add")
	_, err = os.Stat(stale)
	Assert(t, os.IsNotExist(err), "targeted replan left old files")
	Assert(t, !bytes.Contains(lookup("a"), []byte("old.zip")), "replan archived stale files")
	_, err = os.Stat(runtime.ArtifactDir(filepath.Join(clone, "b"), "default", "b"))
	Ok(t, err)
	Assert(t, bytes.Equal(originalB, lookup("b")), "targeted plan of A changed B's plan")
	When(s.vcs.GetModifiedFiles(Any[logging.SimpleLogging](), Any[models.Repo](), Any[models.PullRequest]())).ThenReturn([]string{"a/main.tf"}, nil)
	s.comment(t, "atlantis plan")
	lastReplyContains(t, s, "Plan: 1 to add")
	Assert(t, lookup("b") == nil, "global replan left unselected B's old artifact")
	s.comment(t, "atlantis apply")
	lastReplyContains(t, s, "Apply complete!")
}

func TestDurableStorageSharedProjectDirectory(t *testing.T) {
	skipUnlessDurableE2E(t)
	repo, _ := initializeRepo(t, "simple")
	Ok(t, os.Remove(filepath.Join(repo, "versions.tf")))
	Ok(t, os.WriteFile(filepath.Join(repo, "main.tf"), []byte("resource \"terraform_data\" \"example\" { input = true }\n"), 0600))
	target := t.TempDir()
	Ok(t, os.WriteFile(filepath.Join(target, "sentinel"), []byte("keep"), 0600))
	Ok(t, os.Symlink(target, filepath.Join(repo, ".atlantis-a-default")))
	cfg := `version: 3
projects:
- dir: .
  name: a
  workflow: guarded
- dir: .
  name: b
workflows:
  guarded:
    plan:
      steps:
      - run: test ! -f fail-replan
      - init
      - plan
`
	Ok(t, os.WriteFile(filepath.Join(repo, "atlantis.yaml"), []byte(cfg), 0600))
	runCmd(t, repo, "git", "add", "-A")
	runCmd(t, repo, "git", "commit", "-m", "share project directory")
	head := strings.TrimSpace(runCmd(t, repo, "git", "rev-parse", "HEAD"))
	s := startDurableServer(t, repo, head, &durableE2E{})
	s.open(t, head)
	lastReplyContains(t, s, "Plan: 1 to add")
	pull := models.PullRequest{Num: 2, BaseRepo: models.Repo{FullName: "runatlantis/atlantis-tests", VCSHost: models.VCSHost{Hostname: "github.com", Type: models.Github}}}
	clone, err := s.workspace.GetWorkingDir(pull.BaseRepo, pull, "default")
	Ok(t, err)
	a := runtime.ArtifactDir(clone, "default", "a")
	info, err := os.Lstat(a)
	Ok(t, err)
	Assert(t, info.IsDir(), "plan did not replace symlink")
	entries, err := os.ReadDir(target)
	Ok(t, err)
	Equals(t, 1, len(entries))
	Equals(t, "sentinel", entries[0].Name())
	b := filepath.Join(runtime.ArtifactDir(clone, "default", "b"), "b-default.tfplan")
	before, err := os.ReadFile(b)
	Ok(t, err)
	Ok(t, os.WriteFile(filepath.Join(clone, "fail-replan"), nil, 0600))
	s.comment(t, "atlantis plan -p a")
	lastReplyContains(t, s, "exit status 1")
	Ok(t, os.Mkdir(a, 0700))
	Ok(t, os.WriteFile(filepath.Join(a, "a-default.tfplan"), before, 0600)) //nolint:gosec // G703: the path is inside the test checkout
	s.comment(t, "atlantis apply -p a")
	lastReplyContains(t, s, "run `atlantis plan`")
	_, err = os.Stat(a)
	Assert(t, os.IsNotExist(err), "apply left a stale directory")
	after, err := os.ReadFile(b)
	Ok(t, err)
	Assert(t, bytes.Equal(before, after), "replanning a changed b")
	plans, err := s.storage.Store.PendingPlanArtifacts(pull.BaseRepo, pull.Num, nil)
	Ok(t, err)
	Equals(t, 1, len(plans))
	Equals(t, "b", plans[0].ProjectName)
	s.comment(t, "atlantis apply -p b")
	lastReplyContains(t, s, "Apply complete!")
}

func TestDurableStorageMergePlanDivergence(t *testing.T) {
	for _, tc := range []struct {
		name, change                        string
		reclone, separateWorkspace, blocked bool
	}{
		{"related", "a/new.tf", false, false, true},
		{"unrelated", "b/new.tf", false, false, false},
		{"related after hook reclones", "a/new.tf", true, false, true},
		{"unrelated after hook reclones", "b/new.tf", true, false, false},
		{"different workspace bases", "a/new.tf", false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			skipUnlessDurableE2E(t)
			repo, _ := initializeRepo(t, "simple")
			base := strings.TrimSpace(runCmd(t, repo, "git", "rev-parse", "HEAD^"))
			runCmd(t, repo, "git", "branch", "-f", "main", base)
			cfg := "version: 3\nprojects:\n"
			for _, name := range []string{"a", "b"} {
				Ok(t, os.Mkdir(filepath.Join(repo, name), 0700))
				Ok(t, os.WriteFile(filepath.Join(repo, name, "main.tf"), []byte("resource \"terraform_data\" \"test\" { input = true }\n"), 0600))
				cfg += fmt.Sprintf("- name: %s\n  dir: %s\n  apply_requirements: [undiverged]\n  autoplan:\n    when_modified: ['*.tf']\n", name, name)
				if name == "b" && tc.separateWorkspace {
					cfg += "  workspace: staging\n"
				}
			}
			Ok(t, os.WriteFile(filepath.Join(repo, "atlantis.yaml"), []byte(cfg), 0600))
			runCmd(t, repo, "git", "add", ".")
			runCmd(t, repo, "git", "commit", "-m", "configure projects")
			head := strings.TrimSpace(runCmd(t, repo, "git", "rev-parse", "HEAD"))
			storage := &durableE2E{}
			s := startDurableServer(t, repo, head, storage)
			s.workspace.CheckoutMerge = true
			s.workspace.TestingOverrideBaseCloneURL = s.workspace.TestingOverrideHeadCloneURL
			// MergeAgain resets the remote URLs to the ones from the PR.
			parser := &events.EventParser{GithubUser: "github-user", GithubToken: "github-token"}
			pull, _, _, err := parser.ParseGithubPull(logging.NewNoopLogger(t), GitHubPullRequestParsed(head))
			Ok(t, err)
			config := filepath.Join(t.TempDir(), "gitconfig")
			runCmd(t, repo, "git", "config", "--file", config, "url.file://"+repo+".insteadOf", pull.BaseRepo.CloneURL)
			t.Setenv("GIT_CONFIG_GLOBAL", config)
			t.Setenv("GIT_ALLOW_PROTOCOL", "file")
			When(s.vcs.GetModifiedFiles(Any[logging.SimpleLogging](), Any[models.Repo](), Any[models.PullRequest]())).ThenReturn([]string{"a/main.tf", "b/main.tf"}, nil)
			s.comment(t, "atlantis plan")
			lastReplyContains(t, s, "Plan: 1 to add")
			runCmd(t, repo, "git", "checkout", "main")
			Ok(t, os.MkdirAll(filepath.Join(repo, filepath.Dir(tc.change)), 0700))
			Ok(t, os.WriteFile(filepath.Join(repo, tc.change), []byte("# base change\n"), 0600))
			runCmd(t, repo, "git", "add", ".")
			runCmd(t, repo, "git", "commit", "-m", "advance base")
			latest := strings.TrimSpace(runCmd(t, repo, "git", "rev-parse", "HEAD"))
			s.comment(t, "atlantis plan -p b")
			lastReplyContains(t, s, "Plan: 1 to add")
			for _, name := range []string{"a", "b"} {
				workspace, want := "default", base
				if name == "b" {
					want = latest
					if tc.separateWorkspace {
						workspace = "staging"
					}
				}
				plan, err := storage.Store.PlanArtifact(pull, models.NewProject(pull.BaseRepo.FullName, name, name), workspace)
				Ok(t, err)
				Assert(t, plan != nil, "missing plan for %s", name)
				Equals(t, want, plan.BaseCommit)
			}
			if tc.reclone {
				Ok(t, os.RemoveAll(filepath.Join(storage.DataDir, "repos")))
			}
			s.comment(t, "atlantis apply -p a")
			if tc.blocked {
				lastReplyContains(t, s, "Default branch must be rebased")
			} else {
				lastReplyContains(t, s, "Apply complete!")
			}
			if tc.separateWorkspace {
				s.comment(t, "atlantis apply -p b")
				lastReplyContains(t, s, "Apply complete!")
			}
		})
	}
}

func TestDurableStorageStaleApplyPreservesStickyApproval(t *testing.T) {
	skipUnlessDurableE2E(t)
	ensureRunningConftest(t)
	const fixture = "policy-checks-sticky-approvals"
	userConfig.EnablePolicyChecksFlag = true
	repo, head := initializeRepo(t, fixture)
	storage := &durableE2E{}
	ctrl, vcs, getter, workspace := setupE2E(t, fixture, setupOption{durable: storage, userConfig: userConfig})
	workspace.TestingOverrideHeadCloneURL = fmt.Sprintf("file://%s", repo)
	setHead := func(revision string) {
		When(getter.GetPullRequest(Any[logging.SimpleLogging](), Any[models.Repo](), Any[int]())).
			ThenReturn(GitHubPullRequestParsed(revision), nil)
	}
	setHead(head)
	When(vcs.GetModifiedFiles(Any[logging.SimpleLogging](), Any[models.Repo](), Any[models.PullRequest]())).ThenReturn([]string{"main.tf"}, nil)
	s := durableServer{ctrl: ctrl, vcs: vcs, workspace: workspace, storage: storage}
	s.open(t, head)
	s.comment(t, "atlantis approve_policies")
	lastReplyContains(t, s, "Approved Policies")

	runCmd(t, repo, "git", "commit", "--allow-empty", "-m", "advance pull request head")
	setHead(strings.TrimSpace(runCmd(t, repo, "git", "rev-parse", "HEAD")))
	s.comment(t, "atlantis apply -d .")
	lastReplyContains(t, s, "run `atlantis plan`")

	s.comment(t, "atlantis plan")
	lastReplyContains(t, s, "1 previously approved item")
}

func TestDurableApplyDiscardsRejectedPlan(t *testing.T) {
	skipUnlessDurableE2E(t)
	repo, head := initializeRepo(t, "simple")
	storage := &durableE2E{}
	s := startDurableServer(t, repo, head, storage)
	s.open(t, head)
	lastReplyContains(t, s, "Plan: 3 to add")

	parser := &events.EventParser{GithubUser: "github-user", GithubToken: "github-token"}
	pull, _, _, err := parser.ParseGithubPull(logging.NewNoopLogger(t), GitHubPullRequestParsed(head))
	Ok(t, err)
	pull.Execution = &models.Execution{ID: "policy-check"}
	Ok(t, storage.Store.AcquireClaim(pull, pull.ExecutionID(), "policy_check"))
	Ok(t, storage.Store.UpdateProjectStatus(pull, "default", ".", models.ErroredPolicyCheckStatus))
	Ok(t, storage.Store.ReleaseClaim(pull))
	plans, err := storage.Store.PendingPlanArtifacts(pull.BaseRepo, pull.Num, nil)
	Ok(t, err)
	Equals(t, 1, len(plans))

	s.comment(t, "atlantis apply -d .")
	lastReplyContains(t, s, "policy checks have errored")
	plans, err = storage.Store.PendingPlanArtifacts(pull.BaseRepo, pull.Num, nil)
	Ok(t, err)
	Equals(t, 0, len(plans))
}

func TestDurableAutomergeRequiresAllAffectedAutoplanProjects(t *testing.T) {
	skipUnlessDurableE2E(t)
	repo, _ := initializeRepo(t, "simple")
	for _, dir := range []string{"a", "b", "manual"} {
		Ok(t, os.Mkdir(filepath.Join(repo, dir), 0700))
		Ok(t, os.WriteFile(filepath.Join(repo, dir, "main.tf"), []byte("resource \"terraform_data\" \"example\" { input = true }\n"), 0600))
	}
	config := `version: 3
automerge: true
projects:
  - dir: a
    name: a
  - dir: b
    name: b
  - dir: manual
    name: manual
    autoplan:
      enabled: false
`
	Ok(t, os.WriteFile(filepath.Join(repo, "atlantis.yaml"), []byte(config), 0600))
	runCmd(t, repo, "git", "add", ".")
	runCmd(t, repo, "git", "commit", "-m", "configure automerge projects")
	head := strings.TrimSpace(runCmd(t, repo, "git", "rev-parse", "HEAD"))
	s := startDurableServer(t, repo, head, &durableE2E{})
	When(s.vcs.GetModifiedFiles(Any[logging.SimpleLogging](), Any[models.Repo](), Any[models.PullRequest]())).
		ThenReturn([]string{"a/main.tf", "b/main.tf", "manual/main.tf"}, nil)

	s.comment(t, "atlantis plan -p a")
	lastReplyContains(t, s, "Plan: 1 to add")
	s.comment(t, "atlantis apply -p a")
	lastReplyContains(t, s, "Apply complete!")
	s.vcs.VerifyWasCalled(Never()).MergePull(Any[logging.SimpleLogging](), Any[models.PullRequest](), Any[models.PullRequestOptions]())

	s.comment(t, "atlantis plan -p b")
	lastReplyContains(t, s, "Plan: 1 to add")
	s.comment(t, "atlantis apply -p b")
	s.vcs.VerifyWasCalledOnce().MergePull(Any[logging.SimpleLogging](), Any[models.PullRequest](), Any[models.PullRequestOptions]())
}

func TestDurableStorageStateChangesDiscardArtifacts(t *testing.T) {
	skipUnlessDurableE2E(t)
	repo, head := initializeRepo(t, "import-single-project")
	s := startDurableServer(t, repo, head, &durableE2E{})
	s.open(t, head)
	pull := models.PullRequest{Num: 2, BaseRepo: models.Repo{FullName: "runatlantis/atlantis-tests", VCSHost: models.VCSHost{Hostname: "github.com", Type: models.Github}}}
	clone, err := s.workspace.GetWorkingDir(pull.BaseRepo, pull, "default")
	Ok(t, err)
	for i, cmd := range []string{"atlantis import random_id.dummy1 AA", "atlantis state rm random_id.dummy1"} {
		if i > 0 {
			s.comment(t, "atlantis plan")
		}
		lastReplyContains(t, s, "Plan:")
		dir := filepath.Dir(durablePlanPath(t, s, pull, clone))
		_, err := os.Stat(dir)
		Ok(t, err)
		s.comment(t, cmd)
		_, err = os.Stat(dir)
		Assert(t, os.IsNotExist(err), "%s left artifacts on disk: %v", cmd, s.replies())
		plans, err := s.storage.Store.PendingPlanArtifacts(pull.BaseRepo, pull.Num, nil)
		Ok(t, err)
		Equals(t, 0, len(plans))
		Ok(t, os.Mkdir(dir, 0700))
		Ok(t, os.WriteFile(filepath.Join(dir, "default.tfplan"), []byte("stale"), 0600))
		s.comment(t, "atlantis apply -d .")
		lastReplyContains(t, s, "run `atlantis plan`")
		_, err = os.Stat(dir)
		Assert(t, os.IsNotExist(err), "apply retained orphaned files")
	}
}

// A built-in step that uses the plan or changes state makes the saved plan
// stale, even when a later step fails.
func TestDurableStorageDiscardsPlanBeforeLaterStepFails(t *testing.T) {
	for stage, comment := range map[string]string{
		"apply":  "atlantis apply -d .",
		"import": "atlantis import random_id.dummy1 AA",
	} {
		t.Run(stage, func(t *testing.T) {
			skipUnlessDurableE2E(t)
			repo, _ := initializeRepo(t, "import-single-project")
			config := fmt.Sprintf("version: 3\nprojects:\n- dir: .\n  workflow: custom\nworkflows:\n  custom:\n    %s:\n      steps: [init, %s, run: echo later step failed && exit 1]\n", stage, stage)
			Ok(t, os.WriteFile(filepath.Join(repo, "atlantis.yaml"), []byte(config), 0600))
			runCmd(t, repo, "git", "add", "atlantis.yaml")
			runCmd(t, repo, "git", "commit", "-m", "add failing step")
			head := strings.TrimSpace(runCmd(t, repo, "git", "rev-parse", "HEAD"))
			s := startDurableServer(t, repo, head, &durableE2E{})
			s.open(t, head)
			lastReplyContains(t, s, "Plan: 2 to add")
			s.comment(t, comment)
			lastReplyContains(t, s, "later step failed")
			repoID := models.Repo{FullName: "runatlantis/atlantis-tests", VCSHost: models.VCSHost{Hostname: "github.com", Type: models.Github}}
			plans, err := s.storage.Store.PendingPlanArtifacts(repoID, 2, nil)
			Ok(t, err)
			Equals(t, 0, len(plans))
		})
	}
}

func TestDurableStorageCustomPlanFile(t *testing.T) {
	for _, planPath := range []string{"$PLANFILE", "own.plan", "$ARTIFACTS_DIR/own.plan"} {
		t.Run(planPath, func(t *testing.T) {
			testDurableStorageCustomPlanFile(t, planPath)
		})
	}
}

func testDurableStorageCustomPlanFile(t *testing.T, planPath string) {
	t.Helper()
	skipUnlessDurableE2E(t)
	repo, _ := initializeRepo(t, "simple")
	Ok(t, os.Remove(filepath.Join(repo, "versions.tf")))
	Ok(t, os.WriteFile(filepath.Join(repo, "main.tf"), []byte("resource \"terraform_data\" \"example\" { input = true }\n"), 0o600))
	config := strings.ReplaceAll(`version: 3
projects:
  - dir: .
    workflow: wrapper
workflows:
  wrapper:
    plan:
      steps:
        - run: terraform init -input=false
        - run: terraform plan -input=false -out="PLAN_PATH"
    apply:
      steps:
        - run: terraform show -json "PLAN_PATH" > "$SHOWFILE"
        - run: terraform apply -input=false "PLAN_PATH"
`, "PLAN_PATH", planPath)
	Ok(t, os.WriteFile(filepath.Join(repo, "atlantis.yaml"), []byte(config), 0o600))
	runCmd(t, repo, "git", "add", "-A")
	runCmd(t, repo, "git", "commit", "-m", "configure custom plan workflow")
	head := strings.TrimSpace(runCmd(t, repo, "git", "rev-parse", "HEAD"))

	storage := &durableE2E{}
	s := startDurableServer(t, repo, head, storage)
	s.open(t, head)
	lastReplyContains(t, s, "Plan: 1 to add")
	// Every plan saves a row, so a bare apply finds the project. Only a plan
	// written to $PLANFILE has a hash.
	repoID := models.Repo{FullName: "runatlantis/atlantis-tests", VCSHost: models.VCSHost{Hostname: "github.com", Type: models.Github}}
	plans, err := storage.Store.PendingPlanArtifacts(repoID, 2, nil)
	Ok(t, err)
	Equals(t, 1, len(plans))
	Equals(t, planPath == "$PLANFILE", plans[0].PlanHash != "")
	s.comment(t, "atlantis apply")
	lastReplyContains(t, s, "Apply complete!")
	plans, err = storage.Store.PendingPlanArtifacts(repoID, 2, nil)
	Ok(t, err)
	Equals(t, 0, len(plans))
}

// A policy check can write $SHOWFILE from a plan that Atlantis did not save.
func TestDurableStorageCustomPlanPolicyCheck(t *testing.T) {
	skipUnlessDurableE2E(t)
	ensureRunningConftest(t)
	const fixture = "policy-checks-custom-policy-check"
	userConfig.EnablePolicyChecksFlag = true
	repo, _ := initializeRepo(t, fixture)
	Ok(t, os.WriteFile(filepath.Join(repo, "main.tf"), []byte("resource \"terraform_data\" \"example\" { input = true }\n"), 0o600))
	config := `version: 3
projects:
  - dir: .
    workflow: wrapper
workflows:
  wrapper:
    plan:
      steps:
        - run: terraform init -input=false
        - run: terraform plan -input=false -out=own.plan
    policy_check:
      steps:
        - run: terraform show -json own.plan > "$SHOWFILE" && test -s "$SHOWFILE" && echo "custom policy passed"
`
	Ok(t, os.WriteFile(filepath.Join(repo, "atlantis.yaml"), []byte(config), 0o600))
	runCmd(t, repo, "git", "add", "-A")
	runCmd(t, repo, "git", "commit", "-m", "configure custom policy check")
	head := strings.TrimSpace(runCmd(t, repo, "git", "rev-parse", "HEAD"))

	storage := &durableE2E{}
	ctrl, vcs, getter, workspace := setupE2E(t, fixture, setupOption{durable: storage, userConfig: userConfig})
	workspace.TestingOverrideHeadCloneURL = fmt.Sprintf("file://%s", repo)
	When(getter.GetPullRequest(Any[logging.SimpleLogging](), Any[models.Repo](), Any[int]())).ThenReturn(GitHubPullRequestParsed(head), nil)
	When(vcs.GetModifiedFiles(Any[logging.SimpleLogging](), Any[models.Repo](), Any[models.PullRequest]())).ThenReturn([]string{"main.tf"}, nil)
	s := durableServer{ctrl: ctrl, vcs: vcs, workspace: workspace, storage: storage}
	s.open(t, head)
	lastReplyContains(t, s, "custom policy passed")
}
