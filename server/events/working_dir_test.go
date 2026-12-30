// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package events_test

import (
	"crypto/tls"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/runatlantis/atlantis/server/events"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/logging"
	. "github.com/runatlantis/atlantis/testing"
)

// disableSSLVerification disables ssl verification for the global http client
// and returns a function to be called in a defer that will re-enable it.
func disableSSLVerification() func() {
	orig := http.DefaultTransport.(*http.Transport).TLSClientConfig
	// nolint: gosec
	http.DefaultTransport.(*http.Transport).TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	return func() {
		http.DefaultTransport.(*http.Transport).TLSClientConfig = orig
	}
}

// Test that if we don't have any existing files, we check out the repo.
func TestClone_NoneExisting(t *testing.T) {
	// Initialize the git repo.
	repoDir := initRepo(t)
	expCommit := runCmd(t, repoDir, "git", "rev-parse", "HEAD")

	dataDir := t.TempDir()

	logger := logging.NewNoopLogger(t)

	wd := &events.FileWorkspace{
		DataDir:                     dataDir,
		CheckoutMerge:               false,
		TestingOverrideHeadCloneURL: fmt.Sprintf("file://%s", repoDir),
		GpgNoSigningEnabled:         true,
	}

	cloneDir, err := wd.Clone(logger, models.Repo{}, models.PullRequest{
		BaseRepo:   models.Repo{},
		HeadBranch: "branch",
	}, "default")
	Ok(t, err)

	// Use rev-parse to verify at correct commit.
	actCommit := runCmd(t, cloneDir, "git", "rev-parse", "HEAD")
	Equals(t, expCommit, actCommit)
}

// Test running on main branch with merge strategy
func TestClone_MainBranchWithMergeStrategy(t *testing.T) {
	// Initialize the git repo.
	repoDir := initRepo(t)
	expCommit := runCmd(t, repoDir, "git", "rev-parse", "main")

	dataDir := t.TempDir()

	logger := logging.NewNoopLogger(t)

	overrideURL := fmt.Sprintf("file://%s", repoDir)
	wd := &events.FileWorkspace{
		DataDir:                     dataDir,
		CheckoutMerge:               true,
		TestingOverrideHeadCloneURL: overrideURL,
		TestingOverrideBaseCloneURL: overrideURL,
		GpgNoSigningEnabled:         true,
	}

	_, err := wd.Clone(logger, models.Repo{}, models.PullRequest{
		Num:        0,
		BaseRepo:   models.Repo{},
		HeadBranch: "branch",
		BaseBranch: "main",
	}, "default")
	Ok(t, err)

	// Create a file that we can use to check if the repo was recloned.
	runCmd(t, dataDir, "touch", "repos/0/default/proof")

	// re-clone to make sure we don't try to merge main into itself
	cloneDir, err := wd.Clone(logger, models.Repo{}, models.PullRequest{
		BaseRepo:   models.Repo{},
		HeadBranch: "branch",
		BaseBranch: "main",
	}, "default")
	Ok(t, err)

	// Use rev-parse to verify at correct commit.
	actCommit := runCmd(t, cloneDir, "git", "rev-parse", "HEAD")
	Equals(t, expCommit, actCommit)

	// Check that our proof file is still there, proving that we didn't reclone.
	_, err = os.Stat(filepath.Join(cloneDir, "proof"))
	Ok(t, err)
}

func TestClone_SyntheticNonPRRefsCheckoutDirectly(t *testing.T) {
	repoDir := initRepo(t)
	mainCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "main"))
	runCmd(t, repoDir, "git", "checkout", "branch")
	runCmd(t, repoDir, "touch", "branch-file")
	runCmd(t, repoDir, "git", "add", "branch-file")
	runCmd(t, repoDir, "git", "commit", "-m", "branch file")
	branchCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))
	runCmd(t, repoDir, "git", "tag", "drift-tag")
	runCmd(t, repoDir, "git", "tag", "branch", mainCommit)
	runCmd(t, repoDir, "git", "tag", "main", branchCommit)
	runCmd(t, repoDir, "git", "checkout", "-b", "feature/foo", "refs/heads/main")
	runCmd(t, repoDir, "touch", "slash-branch-file")
	runCmd(t, repoDir, "git", "add", "slash-branch-file")
	runCmd(t, repoDir, "git", "commit", "-m", "slash branch file")
	slashBranchCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))
	runCmd(t, repoDir, "git", "tag", "feature/foo", mainCommit)
	runCmd(t, repoDir, "git", "checkout", "-b", "prod", "refs/heads/main")
	runCmd(t, repoDir, "touch", "prod-branch-file")
	runCmd(t, repoDir, "git", "add", "prod-branch-file")
	runCmd(t, repoDir, "git", "commit", "-m", "prod branch file")
	prodBranchCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))
	runCmd(t, repoDir, "git", "tag", "prod", mainCommit)
	runCmd(t, repoDir, "git", "checkout", "-b", "v1.2.3", "refs/heads/main")
	runCmd(t, repoDir, "touch", "semver-branch-file")
	runCmd(t, repoDir, "git", "add", "semver-branch-file")
	runCmd(t, repoDir, "git", "commit", "-m", "semver branch file")
	semverBranchCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))
	runCmd(t, repoDir, "git", "tag", "v1.2.3", mainCommit)

	for _, tt := range []struct {
		name           string
		ref            string
		expectedCommit string
	}{
		{
			name:           "main branch with same-named tag",
			ref:            "main",
			expectedCommit: mainCommit,
		},
		{
			name:           "branch with same-named tag",
			ref:            "branch",
			expectedCommit: branchCommit,
		},
		{
			name:           "slash branch with same-named tag",
			ref:            "feature/foo",
			expectedCommit: slashBranchCommit,
		},
		{
			name:           "ambiguous branch with same-named tag",
			ref:            "prod",
			expectedCommit: prodBranchCommit,
		},
		{
			name:           "semver-like branch with same-named tag",
			ref:            "v1.2.3",
			expectedCommit: semverBranchCommit,
		},
		{
			name:           "explicit branch ref",
			ref:            "refs/heads/feature/foo",
			expectedCommit: slashBranchCommit,
		},
		{
			name:           "raw commit",
			ref:            branchCommit,
			expectedCommit: branchCommit,
		},
		{
			name:           "explicit tag ref",
			ref:            "refs/tags/drift-tag",
			expectedCommit: branchCommit,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			logger := logging.NewNoopLogger(t)
			overrideURL := fmt.Sprintf("file://%s", repoDir)
			wd := &events.FileWorkspace{
				DataDir:                     t.TempDir(),
				CheckoutMerge:               true,
				TestingOverrideHeadCloneURL: overrideURL,
				TestingOverrideBaseCloneURL: overrideURL,
				GpgNoSigningEnabled:         true,
			}
			pull := models.PullRequest{
				Num:                      -1,
				BaseRepo:                 models.Repo{},
				BaseBranch:               tt.ref,
				HeadBranch:               tt.ref,
				HeadCommit:               tt.ref,
				HardenedNonPRRefCheckout: true,
			}

			cloneDir, err := wd.Clone(logger, models.Repo{}, pull, "default")
			Ok(t, err)
			actCommit := strings.TrimSpace(runCmd(t, cloneDir, "git", "rev-parse", "HEAD"))
			Equals(t, tt.expectedCommit, actCommit)

			merged, err := wd.MergeAgain(logger, models.Repo{}, pull, "default")
			Ok(t, err)
			Equals(t, false, merged)
		})
	}
}

func TestClone_SyntheticNonPRRefsRejectPRNamespaces(t *testing.T) {
	repoDir := initRepo(t)
	logger := logging.NewNoopLogger(t)
	overrideURL := fmt.Sprintf("file://%s", repoDir)

	for _, ref := range []string{
		"--upload-pack=/tmp/x",
		"--depth=1",
		"-c",
		"+main",
		"+pull/1/head",
		"pull/1/head",
		"pull/1/merge",
		"+refs/pull/1/head",
		"+refs/pull/1/merge",
		"refs/pull/1/head",
		"refs/pull/1/merge",
		"merge-requests/1/head",
		"merge-requests/1/merge",
		"+refs/merge-requests/1/head",
		"+refs/merge-requests/1/merge",
		"refs/merge-requests/1/head",
		"refs/merge-requests/1/merge",
		"pull-requests/1/from",
		"refs/pull-requests/1/merge",
	} {
		t.Run(ref, func(t *testing.T) {
			wd := &events.FileWorkspace{
				DataDir:                     t.TempDir(),
				CheckoutMerge:               true,
				TestingOverrideHeadCloneURL: overrideURL,
				TestingOverrideBaseCloneURL: overrideURL,
				GpgNoSigningEnabled:         true,
			}
			pull := models.PullRequest{
				Num:                      -1,
				BaseRepo:                 models.Repo{},
				BaseBranch:               ref,
				HeadBranch:               ref,
				HeadCommit:               ref,
				HardenedNonPRRefCheckout: true,
			}

			_, err := wd.Clone(logger, models.Repo{}, pull, "default")
			ErrContains(t, "unsafe refs are not allowed", err)
		})
	}
}

func TestClone_LegacySyntheticNonPRBranchKeepsBranchCheckout(t *testing.T) {
	repoDir := initRepo(t)
	runCmd(t, repoDir, "git", "checkout", "branch")
	runCmd(t, repoDir, "touch", "branch-file")
	runCmd(t, repoDir, "git", "add", "branch-file")
	runCmd(t, repoDir, "git", "commit", "-m", "branch file")
	branchCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))

	logger := logging.NewNoopLogger(t)
	overrideURL := fmt.Sprintf("file://%s", repoDir)
	wd := &events.FileWorkspace{
		DataDir:                     t.TempDir(),
		CheckoutMerge:               false,
		TestingOverrideHeadCloneURL: overrideURL,
		GpgNoSigningEnabled:         true,
	}
	pull := models.PullRequest{
		Num:        -1,
		BaseRepo:   models.Repo{},
		BaseBranch: "branch",
		HeadBranch: "branch",
		HeadCommit: "branch",
	}

	cloneDir, err := wd.Clone(logger, models.Repo{}, pull, "default")
	Ok(t, err)
	actCommit := strings.TrimSpace(runCmd(t, cloneDir, "git", "rev-parse", "HEAD"))
	Equals(t, branchCommit, actCommit)
	actBranch := strings.TrimSpace(runCmd(t, cloneDir, "git", "symbolic-ref", "--short", "HEAD"))
	Equals(t, "branch", actBranch)
}

// Test that if we don't have any existing files, we check out the repo
// successfully when we're using the merge method.
func TestClone_CheckoutMergeNoneExisting(t *testing.T) {
	// Initialize the git repo.
	repoDir := initRepo(t)

	// Add a commit to branch 'branch' that's not on main.
	runCmd(t, repoDir, "git", "checkout", "branch")
	runCmd(t, repoDir, "touch", "branch-file")
	runCmd(t, repoDir, "git", "add", "branch-file")
	runCmd(t, repoDir, "git", "commit", "-m", "branch-commit")
	branchCommit := runCmd(t, repoDir, "git", "rev-parse", "HEAD")

	// Now switch back to main and advance the main branch by another
	// commit.
	runCmd(t, repoDir, "git", "checkout", "main")
	runCmd(t, repoDir, "touch", "main-file")
	runCmd(t, repoDir, "git", "add", "main-file")
	runCmd(t, repoDir, "git", "commit", "-m", "main-commit")
	mainCommit := runCmd(t, repoDir, "git", "rev-parse", "HEAD")

	// Finally, perform a merge in another branch ourselves, just so we know
	// what the final state of the repo should be.
	runCmd(t, repoDir, "git", "checkout", "-b", "mergetest")
	runCmd(t, repoDir, "git", "merge", "-m", "atlantis-merge", "branch")
	expLsOutput := runCmd(t, repoDir, "ls")

	logger := logging.NewNoopLogger(t)

	dataDir := t.TempDir()

	overrideURL := fmt.Sprintf("file://%s", repoDir)
	wd := &events.FileWorkspace{
		DataDir:                     dataDir,
		CheckoutMerge:               true,
		CheckoutDepth:               50,
		TestingOverrideHeadCloneURL: overrideURL,
		TestingOverrideBaseCloneURL: overrideURL,
		GpgNoSigningEnabled:         true,
	}

	cloneDir, err := wd.Clone(logger, models.Repo{}, models.PullRequest{
		BaseRepo:   models.Repo{},
		HeadBranch: "branch",
		BaseBranch: "main",
	}, "default")
	Ok(t, err)

	// Check the commits.
	actBaseCommit := runCmd(t, cloneDir, "git", "rev-parse", "HEAD~1")
	actHeadCommit := runCmd(t, cloneDir, "git", "rev-parse", "HEAD^2")
	Equals(t, mainCommit, actBaseCommit)
	Equals(t, branchCommit, actHeadCommit)

	// Use ls to verify the repo looks good.
	actLsOutput := runCmd(t, cloneDir, "ls")
	Equals(t, expLsOutput, actLsOutput)
}

// Test that on the GitHub App path (GithubAppEnabled && pr.Num > 0) the merge
// is performed by fetching pull/<n>/head from origin and the "source" (fork)
// remote is never created, since it isn't used to fetch the PR head.
func TestClone_CheckoutMergeGithubAppNoSourceRemote(t *testing.T) {
	// Initialize the git repo.
	repoDir := initRepo(t)

	// Add a commit to branch 'branch' that's not on main.
	runCmd(t, repoDir, "git", "checkout", "branch")
	runCmd(t, repoDir, "touch", "branch-file")
	runCmd(t, repoDir, "git", "add", "branch-file")
	runCmd(t, repoDir, "git", "commit", "-m", "branch-commit")
	branchCommit := runCmd(t, repoDir, "git", "rev-parse", "HEAD")

	// Now switch back to main and advance the main branch by another commit.
	runCmd(t, repoDir, "git", "checkout", "main")
	runCmd(t, repoDir, "touch", "main-file")
	runCmd(t, repoDir, "git", "add", "main-file")
	runCmd(t, repoDir, "git", "commit", "-m", "main-commit")
	mainCommit := runCmd(t, repoDir, "git", "rev-parse", "HEAD")

	// On the GitHub App path the head is fetched as pull/<n>/head from origin,
	// so expose the branch commit under that ref in the origin repo.
	runCmd(t, repoDir, "git", "update-ref", "refs/pull/1/head", strings.TrimSpace(branchCommit))

	logger := logging.NewNoopLogger(t)
	dataDir := t.TempDir()

	overrideURL := fmt.Sprintf("file://%s", repoDir)
	wd := &events.FileWorkspace{
		DataDir:                     dataDir,
		CheckoutMerge:               true,
		CheckoutDepth:               50,
		TestingOverrideHeadCloneURL: overrideURL,
		TestingOverrideBaseCloneURL: overrideURL,
		GpgNoSigningEnabled:         true,
		GithubAppEnabled:            true,
	}

	cloneDir, err := wd.Clone(logger, models.Repo{}, models.PullRequest{
		BaseRepo:   models.Repo{},
		HeadBranch: "branch",
		BaseBranch: "main",
		Num:        1,
	}, "default")
	Ok(t, err)

	// The merge should still produce a merge commit whose parents are the base
	// (main) and the head (branch) commits.
	actBaseCommit := runCmd(t, cloneDir, "git", "rev-parse", "HEAD~1")
	actHeadCommit := runCmd(t, cloneDir, "git", "rev-parse", "HEAD^2")
	Equals(t, mainCommit, actBaseCommit)
	Equals(t, branchCommit, actHeadCommit)

	// The "source" remote must not have been created on the GitHub App path.
	remotes := runCmd(t, cloneDir, "git", "remote")
	Assert(t, !strings.Contains(remotes, "source"), "expected no \"source\" remote on the GitHub App path, got remotes: %q", remotes)
	Assert(t, strings.Contains(remotes, "origin"), "expected \"origin\" remote, got remotes: %q", remotes)
}

func TestClone_CheckoutMergeGithubAppNonGithubUsesSourceRemote(t *testing.T) {
	// Initialize the git repo.
	repoDir := initRepo(t)

	// Add a commit to branch 'branch' that's not on main.
	runCmd(t, repoDir, "git", "checkout", "branch")
	runCmd(t, repoDir, "touch", "branch-file")
	runCmd(t, repoDir, "git", "add", "branch-file")
	runCmd(t, repoDir, "git", "commit", "-m", "branch-commit")
	branchCommit := runCmd(t, repoDir, "git", "rev-parse", "HEAD")

	// Now switch back to main and advance the main branch by another commit.
	runCmd(t, repoDir, "git", "checkout", "main")
	runCmd(t, repoDir, "touch", "main-file")
	runCmd(t, repoDir, "git", "add", "main-file")
	runCmd(t, repoDir, "git", "commit", "-m", "main-commit")
	mainCommit := runCmd(t, repoDir, "git", "rev-parse", "HEAD")

	logger := logging.NewNoopLogger(t)
	dataDir := t.TempDir()

	overrideURL := fmt.Sprintf("file://%s", repoDir)
	wd := &events.FileWorkspace{
		DataDir:                     dataDir,
		CheckoutMerge:               true,
		CheckoutDepth:               50,
		TestingOverrideHeadCloneURL: overrideURL,
		TestingOverrideBaseCloneURL: overrideURL,
		GpgNoSigningEnabled:         true,
		GithubAppEnabled:            true,
	}

	cloneDir, err := wd.Clone(logger, models.Repo{
		VCSHost: models.VCSHost{Type: models.Gitlab},
	}, models.PullRequest{
		BaseRepo:   models.Repo{},
		HeadBranch: "branch",
		BaseBranch: "main",
		Num:        1,
	}, "default")
	Ok(t, err)

	// Non-GitHub repos do not have GitHub's pull/<n>/head ref, so the merge must
	// still fetch the head branch from the source remote.
	actBaseCommit := runCmd(t, cloneDir, "git", "rev-parse", "HEAD~1")
	actHeadCommit := runCmd(t, cloneDir, "git", "rev-parse", "HEAD^2")
	Equals(t, mainCommit, actBaseCommit)
	Equals(t, branchCommit, actHeadCommit)

	remotes := runCmd(t, cloneDir, "git", "remote")
	Assert(t, strings.Contains(remotes, "source"), "expected \"source\" remote for non-GitHub repo, got remotes: %q", remotes)
	Assert(t, strings.Contains(remotes, "origin"), "expected \"origin\" remote, got remotes: %q", remotes)
}

// Test that if we're using the merge method and the repo is already cloned at
// the right commit, then we don't reclone.
func TestClone_CheckoutMergeNoReclone(t *testing.T) {
	// Initialize the git repo.
	repoDir := initRepo(t)

	// Add a commit to branch 'branch' that's not on main.
	runCmd(t, repoDir, "git", "checkout", "branch")
	runCmd(t, repoDir, "touch", "branch-file")
	runCmd(t, repoDir, "git", "add", "branch-file")
	runCmd(t, repoDir, "git", "commit", "-m", "branch-commit")

	// Now switch back to main and advance the main branch by another commit.
	runCmd(t, repoDir, "git", "checkout", "main")
	runCmd(t, repoDir, "touch", "main-file")
	runCmd(t, repoDir, "git", "add", "main-file")
	runCmd(t, repoDir, "git", "commit", "-m", "main-commit")

	logger := logging.NewNoopLogger(t)

	// Run the clone for the first time.
	dataDir := t.TempDir()
	overrideURL := fmt.Sprintf("file://%s", repoDir)
	wd := &events.FileWorkspace{
		DataDir:                     dataDir,
		CheckoutMerge:               true,
		CheckoutDepth:               50,
		TestingOverrideHeadCloneURL: overrideURL,
		TestingOverrideBaseCloneURL: overrideURL,
		GpgNoSigningEnabled:         true,
	}

	_, err := wd.Clone(logger, models.Repo{}, models.PullRequest{
		BaseRepo:   models.Repo{},
		HeadBranch: "branch",
		BaseBranch: "main",
	}, "default")
	Ok(t, err)

	// Create a file that we can use to check if the repo was recloned.
	runCmd(t, dataDir, "touch", "repos/0/default/proof")

	// Now run the clone again.
	cloneDir, err := wd.Clone(logger, models.Repo{}, models.PullRequest{
		BaseRepo:   models.Repo{},
		HeadBranch: "branch",
		BaseBranch: "main",
	}, "default")
	Ok(t, err)

	// Check that our proof file is still there, proving that we didn't reclone.
	_, err = os.Stat(filepath.Join(cloneDir, "proof"))
	Ok(t, err)
}

// Same as TestClone_CheckoutMergeNoReclone however the branch that gets
// merged is a fast-forward merge. See #584.
func TestClone_CheckoutMergeNoRecloneFastForward(t *testing.T) {
	// Initialize the git repo.
	repoDir := initRepo(t)

	// Add a commit to branch 'branch' that's not on main.
	// This will result in a fast-forwardable merge.
	runCmd(t, repoDir, "git", "checkout", "branch")
	runCmd(t, repoDir, "touch", "branch-file")
	runCmd(t, repoDir, "git", "add", "branch-file")
	runCmd(t, repoDir, "git", "commit", "-m", "branch-commit")

	logger := logging.NewNoopLogger(t)

	// Run the clone for the first time.
	dataDir := t.TempDir()
	overrideURL := fmt.Sprintf("file://%s", repoDir)
	wd := &events.FileWorkspace{
		DataDir:                     dataDir,
		CheckoutMerge:               true,
		CheckoutDepth:               50,
		TestingOverrideHeadCloneURL: overrideURL,
		TestingOverrideBaseCloneURL: overrideURL,
		GpgNoSigningEnabled:         true,
	}

	_, err := wd.Clone(logger, models.Repo{}, models.PullRequest{
		BaseRepo:   models.Repo{},
		HeadBranch: "branch",
		BaseBranch: "main",
	}, "default")
	Ok(t, err)

	// Create a file that we can use to check if the repo was recloned.
	runCmd(t, dataDir, "touch", "repos/0/default/proof")

	// Now run the clone again.
	cloneDir, err := wd.Clone(logger, models.Repo{}, models.PullRequest{
		BaseRepo:   models.Repo{},
		HeadBranch: "branch",
		BaseBranch: "main",
	}, "default")
	Ok(t, err)

	// Check that our proof file is still there, proving that we didn't reclone.
	_, err = os.Stat(filepath.Join(cloneDir, "proof"))
	Ok(t, err)
}

// Test that if there's a conflict when merging we return a good error.
func TestClone_CheckoutMergeConflict(t *testing.T) {
	// Initialize the git repo.
	repoDir := initRepo(t)

	// Add a commit to branch 'branch' that's not on main.
	runCmd(t, repoDir, "git", "checkout", "branch")
	runCmd(t, repoDir, "sh", "-c", "echo hi >> file")
	runCmd(t, repoDir, "git", "add", "file")
	runCmd(t, repoDir, "git", "commit", "-m", "branch-commit")

	// Add a new commit to main that will cause a conflict if branch was
	// merged.
	runCmd(t, repoDir, "git", "checkout", "main")
	runCmd(t, repoDir, "sh", "-c", "echo conflict >> file")
	runCmd(t, repoDir, "git", "add", "file")
	runCmd(t, repoDir, "git", "commit", "-m", "commit")

	logger := logging.NewNoopLogger(t)

	// We're set up, now trigger the Atlantis clone.
	dataDir := t.TempDir()
	overrideURL := fmt.Sprintf("file://%s", repoDir)
	wd := &events.FileWorkspace{
		DataDir:                     dataDir,
		CheckoutMerge:               true,
		CheckoutDepth:               50,
		TestingOverrideHeadCloneURL: overrideURL,
		TestingOverrideBaseCloneURL: overrideURL,
		GpgNoSigningEnabled:         true,
	}

	_, err := wd.Clone(logger, models.Repo{}, models.PullRequest{
		BaseRepo:   models.Repo{},
		HeadBranch: "branch",
		BaseBranch: "main",
	}, "default")

	ErrContains(t, "running git merge -q --no-ff -m atlantis-merge FETCH_HEAD", err)
	ErrContains(t, "Auto-merging file", err)
	ErrContains(t, "CONFLICT (add/add)", err)
	ErrContains(t, "Merge conflict in file", err)
	ErrContains(t, "Automatic merge failed; fix conflicts and then commit the result.", err)
	ErrContains(t, "exit status 1", err)
}

func TestClone_CheckoutMergeShallow(t *testing.T) {
	// Initialize the git repo.
	repoDir := initRepo(t)

	runCmd(t, repoDir, "git", "commit", "--allow-empty", "-m", "should not be cloned")
	oldCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))

	runCmd(t, repoDir, "git", "commit", "--allow-empty", "-m", "merge-base")
	baseCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))

	runCmd(t, repoDir, "git", "branch", "-f", "branch", "HEAD")

	// Add a commit to branch 'branch' that's not on master.
	runCmd(t, repoDir, "git", "checkout", "branch")
	runCmd(t, repoDir, "touch", "branch-file")
	runCmd(t, repoDir, "git", "add", "branch-file")
	runCmd(t, repoDir, "git", "commit", "-m", "branch-commit")

	// Now switch back to master and advance the master branch by another
	// commit.
	runCmd(t, repoDir, "git", "checkout", "main")
	runCmd(t, repoDir, "touch", "main-file")
	runCmd(t, repoDir, "git", "add", "main-file")
	runCmd(t, repoDir, "git", "commit", "-m", "main-commit")

	overrideURL := fmt.Sprintf("file://%s", repoDir)

	// Test that we don't check out full repo if using CheckoutMerge strategy
	t.Run("Shallow", func(t *testing.T) {
		logger := logging.NewNoopLogger(t)

		dataDir := t.TempDir()

		wd := &events.FileWorkspace{
			DataDir:       dataDir,
			CheckoutMerge: true,
			// retrieve two commits in each branch:
			// master: master-commit, merge-base
			// branch: branch-commit, merge-base
			CheckoutDepth:               2,
			TestingOverrideHeadCloneURL: overrideURL,
			TestingOverrideBaseCloneURL: overrideURL,
			GpgNoSigningEnabled:         true,
		}

		cloneDir, err := wd.Clone(logger, models.Repo{}, models.PullRequest{
			BaseRepo:   models.Repo{},
			HeadBranch: "branch",
			BaseBranch: "main",
		}, "default")
		Ok(t, err)

		gotBaseCommitType := runCmd(t, cloneDir, "git", "cat-file", "-t", baseCommit)
		Assert(t, gotBaseCommitType == "commit\n", "should have merge-base in shallow repo")
		gotOldCommitType := runCmdErrCode(t, cloneDir, 128, "git", "cat-file", "-t", oldCommit)
		Assert(t, strings.Contains(gotOldCommitType, "could not get object info"), "should not have old commit in shallow repo")
	})

	// Test that we will check out full repo if CheckoutDepth is too small
	t.Run("FullClone", func(t *testing.T) {
		logger := logging.NewNoopLogger(t)

		dataDir := t.TempDir()

		wd := &events.FileWorkspace{
			DataDir:       dataDir,
			CheckoutMerge: true,
			// 1 is not enough to retrieve merge-base, so full clone should be performed
			CheckoutDepth:               1,
			TestingOverrideHeadCloneURL: overrideURL,
			TestingOverrideBaseCloneURL: overrideURL,
			GpgNoSigningEnabled:         true,
		}

		cloneDir, err := wd.Clone(logger, models.Repo{}, models.PullRequest{
			BaseRepo:   models.Repo{},
			HeadBranch: "branch",
			BaseBranch: "main",
		}, "default")
		Ok(t, err)

		gotBaseCommitType := runCmd(t, cloneDir, "git", "cat-file", "-t", baseCommit)
		Assert(t, gotBaseCommitType == "commit\n", "should have merge-base in full repo")
		gotOldCommitType := runCmd(t, cloneDir, "git", "cat-file", "-t", oldCommit)
		Assert(t, gotOldCommitType == "commit\n", "should have old commit in full repo")
	})

}

// Test that if the repo is already cloned and is at the right commit, we
// don't reclone.
func TestClone_NoReclone(t *testing.T) {
	repoDir := initRepo(t)
	head := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))
	dataDir := t.TempDir()

	runCmd(t, dataDir, "mkdir", "-p", "repos/0/")
	runCmd(t, dataDir, "mv", repoDir, "repos/0/default")
	planPath := filepath.Join(dataDir, "repos", "0", "default", "default.tfplan")
	Ok(t, os.WriteFile(planPath, []byte("saved plan"), 0600))

	logger := logging.NewNoopLogger(t)

	wd := &events.FileWorkspace{
		DataDir:                     dataDir,
		CheckoutMerge:               false,
		TestingOverrideHeadCloneURL: fmt.Sprintf("file://%s", repoDir),
		GpgNoSigningEnabled:         true,
	}
	_, err := wd.Clone(logger, models.Repo{}, models.PullRequest{
		BaseRepo:   models.Repo{},
		HeadBranch: "branch",
		HeadCommit: head,
	}, "default")
	Ok(t, err)

	plan, err := os.ReadFile(planPath)
	Ok(t, err)
	Equals(t, "saved plan", string(plan))
}

// Test that if the repo is already cloned but is at the wrong commit, we
// fetch and reset
func TestClone_ResetOnWrongCommit(t *testing.T) {
	repoDir := initRepo(t)
	dataDir := t.TempDir()

	// Copy the repo to our data dir.
	runCmd(t, dataDir, "mkdir", "-p", "repos/0/")
	runCmd(t, dataDir, "git", "clone", repoDir, "repos/0/default")

	// Now add a commit to the repo, so the one in the data dir is out of date.
	runCmd(t, repoDir, "git", "checkout", "branch")
	runCmd(t, repoDir, "touch", "newfile")
	runCmd(t, repoDir, "git", "add", "newfile")
	runCmd(t, repoDir, "git", "commit", "-m", "newfile")
	expCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))

	// Pretend that terraform has created plan files, we'll check for them later.
	worktreeDir := filepath.Join(dataDir, "repos/0/default")
	ignorePlanFiles(t, worktreeDir)
	planFile := filepath.Join(worktreeDir, "default.tfplan")
	assert.NoFileExists(t, planFile)
	createPlanFile(t, planFile)
	assert.FileExists(t, planFile)
	nestedPlanFile := filepath.Join(worktreeDir, "project1/default.tfplan")
	createPlanFile(t, nestedPlanFile)
	assert.FileExists(t, nestedPlanFile)
	terragruntCachePlanFile := filepath.Join(worktreeDir, ".terragrunt-cache/project1/default.tfplan")
	createPlanFile(t, terragruntCachePlanFile)
	assert.FileExists(t, terragruntCachePlanFile)

	logger := logging.NewNoopLogger(t)

	wd := &events.FileWorkspace{
		DataDir:                     dataDir,
		CheckoutMerge:               false,
		TestingOverrideHeadCloneURL: fmt.Sprintf("file://%s", repoDir),
		GpgNoSigningEnabled:         true,
	}
	cloneDir, err := wd.Clone(logger, models.Repo{}, models.PullRequest{
		BaseRepo:   models.Repo{},
		HeadBranch: "branch",
		HeadCommit: expCommit,
		BaseBranch: "main",
	}, "default")
	Ok(t, err)
	assert.NoFileExists(t, planFile, "Stale plan file should be deleted after updating to new commit")
	assert.NoFileExists(t, nestedPlanFile, "Nested stale plan file should be deleted after updating to new commit")
	assert.FileExists(t, terragruntCachePlanFile, "Plan files in .terragrunt-cache should be preserved")

	// Use rev-parse to verify at correct commit.
	actCommit := strings.TrimSpace(runCmd(t, cloneDir, "git", "rev-parse", "HEAD"))
	Equals(t, expCommit, actCommit)
}

// Test that if the repo is already cloned, is at the wrong commit, and the base has changed
// but for the branch checkout strategy do not need to check remote
func TestClone_DoNotReCloneOnBaseChangeForBranchStrategy(t *testing.T) {
	repoDir := initRepo(t)
	dataDir := t.TempDir()

	// Copy the repo to our data dir.
	runCmd(t, dataDir, "mkdir", "-p", "repos/0/")
	runCmd(t, dataDir, "git", "clone", repoDir, "repos/0/default")

	// Now add a commit to the repo, so the one in the data dir is out of date.
	runCmd(t, repoDir, "git", "checkout", "branch")
	runCmd(t, repoDir, "touch", "newfile")
	runCmd(t, repoDir, "git", "add", "newfile")
	runCmd(t, repoDir, "git", "commit", "-m", "newfile")
	expCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))

	// Pretend that terraform has created a plan file, we'll check it is removed
	// after updating the existing branch-strategy clone.
	planFile := filepath.Join(dataDir, "repos/0/default/default.tfplan")
	assert.NoFileExists(t, planFile)
	createPlanFile(t, planFile)
	assert.FileExists(t, planFile)

	logger := logging.NewNoopLogger(t)

	wd := &events.FileWorkspace{
		DataDir:                     dataDir,
		CheckoutMerge:               false,
		TestingOverrideHeadCloneURL: fmt.Sprintf("file://%s", repoDir),
		GpgNoSigningEnabled:         true,
	}
	cloneDir, err := wd.Clone(logger, models.Repo{}, models.PullRequest{
		BaseRepo:   models.Repo{},
		HeadBranch: "branch",
		HeadCommit: expCommit,
		BaseBranch: "some-other-base-branch",
	}, "default")
	Ok(t, err)
	assert.NoFileExists(t, planFile, "Stale plan file should be deleted after updating to new commit")

	// Use rev-parse to verify at correct commit.
	actCommit := strings.TrimSpace(runCmd(t, cloneDir, "git", "rev-parse", "HEAD"))
	Equals(t, expCommit, actCommit)
}

// Test that if the repo is already cloned but is at the wrong commit, but the base has changed
// we need to reclone
func TestClone_ReCloneOnBaseChangeForMergeStrategy(t *testing.T) {
	remoteRepoDir := initRepo(t)
	dataDir := t.TempDir()
	repoDir := filepath.Join(dataDir, "repos", "0", "default")

	// Copy the repo to our data dir.
	runCmd(t, dataDir, "mkdir", "-p", "repos/0/")
	runCmd(t, dataDir, "git", "clone", remoteRepoDir, repoDir)
	t.Log("Remote dir", remoteRepoDir)
	t.Log("Cloned dir", repoDir)

	// Now add a commit to the repo, so the one in the data dir is out of date.
	runCmd(t, remoteRepoDir, "git", "checkout", "branch")
	runCmd(t, remoteRepoDir, "touch", "newfile")
	runCmd(t, remoteRepoDir, "git", "add", "newfile")
	runCmd(t, remoteRepoDir, "git", "commit", "-m", "newfile")
	expCommit := strings.TrimSpace(runCmd(t, remoteRepoDir, "git", "rev-parse", "HEAD"))

	// In addition create the new branch so we can pull that
	newBaseBranch := "some-other-base-branch"
	runCmd(t, remoteRepoDir, "git", "branch", newBaseBranch)

	// Pretend that terraform has created a plan file, we'll check for it later
	planFile := filepath.Join(repoDir, "default.tfplan")
	assert.NoFileExists(t, planFile)
	_, err := os.Create(planFile)
	Assert(t, err == nil, "creating plan file: %v", err)
	assert.FileExists(t, planFile)

	logger := logging.NewNoopLogger(t)

	wd := &events.FileWorkspace{
		DataDir:                     dataDir,
		CheckoutMerge:               true,
		TestingOverrideHeadCloneURL: fmt.Sprintf("file://%s", remoteRepoDir),
		TestingOverrideBaseCloneURL: fmt.Sprintf("file://%s", remoteRepoDir),
		GpgNoSigningEnabled:         true,
	}
	cloneDir, err := wd.Clone(logger, models.Repo{}, models.PullRequest{
		BaseRepo:   models.Repo{},
		HeadBranch: "branch",
		HeadCommit: expCommit,
		BaseBranch: "some-other-base-branch",
	}, "default")
	Ok(t, err)
	assert.NoFileExists(t, planFile, "Plan file should been wiped out by the reclone")

	// Use rev-parse to verify at correct commit.
	actCommit := strings.TrimSpace(runCmd(t, cloneDir, "git", "rev-parse", "HEAD"))
	Equals(t, expCommit, actCommit)
}

// Test that if the repo is already cloned but is at the wrong commit, but the base has changed
// we need to reclone
func TestClone_ReCloneOnErrorAttemptingReuse(t *testing.T) {
	repoDir := initRepo(t)
	dataDir := t.TempDir()

	// Copy the repo to our data dir.
	runCmd(t, dataDir, "mkdir", "-p", "repos/0/")
	runCmd(t, dataDir, "git", "clone", repoDir, "repos/0/default")

	// Now add a commit to the repo, so the one in the data dir is out of date.
	runCmd(t, repoDir, "git", "checkout", "branch")
	runCmd(t, repoDir, "touch", "newfile")
	runCmd(t, repoDir, "git", "add", "newfile")
	runCmd(t, repoDir, "git", "commit", "-m", "newfile")
	expCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))

	// Now intentionally break the remote so it's unable to fetch
	runCmd(t, dataDir, "rm", "repos/0/default/.git/HEAD")

	// Pretend that terraform has created a plan file, we'll check for it later
	planFile := filepath.Join(dataDir, "repos/0/default/default.tfplan")
	assert.NoFileExists(t, planFile)
	createPlanFile(t, planFile)
	assert.FileExists(t, planFile)

	logger := logging.NewNoopLogger(t)

	wd := &events.FileWorkspace{
		DataDir:                     dataDir,
		CheckoutMerge:               false,
		TestingOverrideHeadCloneURL: fmt.Sprintf("file://%s", repoDir),
		GpgNoSigningEnabled:         true,
	}
	cloneDir, err := wd.Clone(logger, models.Repo{}, models.PullRequest{
		BaseRepo:   models.Repo{},
		HeadBranch: "branch",
		HeadCommit: expCommit,
		BaseBranch: "main",
	}, "default")
	Ok(t, err)
	assert.NoFileExists(t, planFile, "Plan file should been wiped out by the reclone")

	// Use rev-parse to verify at correct commit.
	actCommit := strings.TrimSpace(runCmd(t, cloneDir, "git", "rev-parse", "HEAD"))
	Equals(t, expCommit, actCommit)
}

func TestClone_ResetOnWrongCommitWithMergeStrategy(t *testing.T) {
	repoDir := initRepo(t)
	dataDir := t.TempDir()

	// In the repo, make sure there's a commit on the branch and main so we have something to merge
	runCmd(t, repoDir, "touch", "newfile")
	runCmd(t, repoDir, "git", "add", "newfile")
	runCmd(t, repoDir, "git", "commit", "-m", "newfile")

	runCmd(t, repoDir, "git", "checkout", "branch")
	runCmd(t, repoDir, "touch", "branchfile")
	runCmd(t, repoDir, "git", "add", "branchfile")
	runCmd(t, repoDir, "git", "commit", "-m", "branchfile")

	// Copy the repo to our data dir.
	checkoutDir := filepath.Join(dataDir, "repos/1/default")

	// "clone" the repoDir, instead of just copying it, because we're going to track it
	runCmd(t, dataDir, "mkdir", "-p", "repos/1/")
	runCmd(t, dataDir, "git", "clone", repoDir, checkoutDir)
	runCmd(t, checkoutDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, checkoutDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, checkoutDir, "git", "config", "--local", "commit.gpgsign", "false")

	runCmd(t, checkoutDir, "git", "checkout", "main")
	runCmd(t, checkoutDir, "git", "remote", "add", "source", repoDir)

	// Simulate the merge strategy
	runCmd(t, checkoutDir, "git", "checkout", "branch")
	runCmd(t, checkoutDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, checkoutDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, checkoutDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "origin/main")

	// Now add a commit to the repo, so the one in the data dir is out of date.
	runCmd(t, repoDir, "touch", "anotherfile")
	runCmd(t, repoDir, "git", "add", "anotherfile")
	runCmd(t, repoDir, "git", "commit", "-m", "anotherfile")
	expCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))

	// Pretend that terraform has created plan files, we'll check for them later.
	worktreeDir := filepath.Join(dataDir, "repos/1/default")
	ignorePlanFiles(t, worktreeDir)
	planFile := filepath.Join(worktreeDir, "default.tfplan")
	assert.NoFileExists(t, planFile)
	createPlanFile(t, planFile)
	assert.FileExists(t, planFile)
	nestedPlanFile := filepath.Join(worktreeDir, "project1/default.tfplan")
	createPlanFile(t, nestedPlanFile)
	assert.FileExists(t, nestedPlanFile)
	terragruntCachePlanFile := filepath.Join(worktreeDir, ".terragrunt-cache/project1/default.tfplan")
	createPlanFile(t, terragruntCachePlanFile)
	assert.FileExists(t, terragruntCachePlanFile)

	logger := logging.NewNoopLogger(t)

	wd := &events.FileWorkspace{
		DataDir:                     dataDir,
		CheckoutMerge:               true,
		TestingOverrideHeadCloneURL: fmt.Sprintf("file://%s", repoDir),
		GpgNoSigningEnabled:         true,
	}
	fmt.Println(repoDir)
	cloneDir, err := wd.Clone(logger, models.Repo{}, models.PullRequest{
		BaseRepo:   models.Repo{},
		HeadBranch: "branch",
		HeadCommit: expCommit,
		BaseBranch: "main",
		Num:        1,
	}, "default")
	Ok(t, err)
	assert.NoFileExists(t, planFile, "Stale plan file should be deleted after updating to new commit")
	assert.NoFileExists(t, nestedPlanFile, "Nested stale plan file should be deleted after updating to new commit")
	assert.FileExists(t, terragruntCachePlanFile, "Plan files in .terragrunt-cache should be preserved")

	// Use rev-parse to verify at correct commit.
	actCommit := strings.TrimSpace(runCmd(t, cloneDir, "git", "rev-parse", "HEAD^2"))
	Equals(t, expCommit, actCommit)
}

// Test that if the branch we're merging into has diverged and we're using
// checkout-strategy=merge, we actually merge the branch.
// Also check that we do not merge if we are not using the merge strategy.
func TestClone_MasterHasDiverged(t *testing.T) {
	// Initialize the git repo.
	repoDir := initRepo(t)

	// Simulate first PR.
	runCmd(t, repoDir, "git", "checkout", "-b", "first-pr")
	runCmd(t, repoDir, "touch", "file1")
	runCmd(t, repoDir, "git", "add", "file1")
	runCmd(t, repoDir, "git", "commit", "-m", "file1")

	// Atlantis checkout first PR.
	firstPRDir := repoDir + "/first-pr"
	runCmd(t, repoDir, "mkdir", "-p", "first-pr")
	runCmd(t, firstPRDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
	runCmd(t, firstPRDir, "git", "remote", "add", "source", repoDir)
	runCmd(t, firstPRDir, "git", "fetch", "source", "+refs/heads/first-pr")
	runCmd(t, firstPRDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, firstPRDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, firstPRDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, firstPRDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

	// Simulate second PR.
	runCmd(t, repoDir, "git", "checkout", "main")
	runCmd(t, repoDir, "git", "checkout", "-b", "second-pr")
	runCmd(t, repoDir, "touch", "file2")
	runCmd(t, repoDir, "git", "add", "file2")
	runCmd(t, repoDir, "git", "commit", "-m", "file2")

	// Atlantis checkout second PR.
	secondPRDir := repoDir + "/second-pr"
	runCmd(t, repoDir, "mkdir", "-p", "second-pr")
	runCmd(t, secondPRDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
	runCmd(t, secondPRDir, "git", "remote", "add", "source", repoDir)
	runCmd(t, secondPRDir, "git", "fetch", "source", "+refs/heads/second-pr")
	runCmd(t, secondPRDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, secondPRDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, secondPRDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, secondPRDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

	// Merge first PR
	runCmd(t, repoDir, "git", "checkout", "main")
	runCmd(t, repoDir, "git", "merge", "first-pr")

	// Copy the second-pr repo to our data dir which has diverged remote main
	runCmd(t, repoDir, "mkdir", "-p", "repos/0/")
	runCmd(t, repoDir, "cp", "-R", secondPRDir, "repos/0/default")

	logger := logging.NewNoopLogger(t)

	// Run the clone.
	wd := &events.FileWorkspace{
		DataDir:             repoDir,
		CheckoutMerge:       false,
		CheckoutDepth:       50,
		GpgNoSigningEnabled: true,
	}

	// Pretend terraform has created a plan file, we'll check for it later
	planFile := filepath.Join(repoDir, "repos/0/default/default.tfplan")
	assert.NoFileExists(t, planFile)
	createPlanFile(t, planFile)
	assert.FileExists(t, planFile)

	// Run MergeAgain without the checkout merge strategy. It should return
	// false for mergedAgain
	_, err := wd.Clone(logger, models.Repo{}, models.PullRequest{
		BaseRepo:   models.Repo{},
		HeadBranch: "second-pr",
		BaseBranch: "main",
	}, "default")
	Ok(t, err)
	mergedAgain, err := wd.MergeAgain(logger, models.Repo{CloneURL: repoDir}, models.PullRequest{
		BaseRepo:   models.Repo{CloneURL: repoDir},
		HeadBranch: "second-pr",
		BaseBranch: "main",
	}, "default")
	Ok(t, err)
	assert.FileExists(t, planFile, "Existing plan file should not be deleted by merging again")
	Assert(t, mergedAgain == false, "MergeAgain with CheckoutMerge=false should not merge")

	wd.CheckoutMerge = true
	// Run the clone twice with the merge strategy, the first run should
	// return true for mergedAgain, subsequent runs should
	// return false since the first call is supposed to merge.
	mergedAgain, err = wd.MergeAgain(logger, models.Repo{CloneURL: repoDir}, models.PullRequest{
		BaseRepo:   models.Repo{CloneURL: repoDir},
		HeadBranch: "second-pr",
		BaseBranch: "main",
	}, "default")
	Ok(t, err)
	assert.FileExists(t, planFile, "Existing plan file should not be deleted by merging again")
	Assert(t, mergedAgain == true, "First clone with CheckoutMerge=true with diverged base should have merged")

	mergedAgain, err = wd.MergeAgain(logger, models.Repo{CloneURL: repoDir}, models.PullRequest{
		BaseRepo:   models.Repo{CloneURL: repoDir},
		HeadBranch: "second-pr",
		BaseBranch: "main",
	}, "default")
	Ok(t, err)
	Assert(t, mergedAgain == false, "Second clone with CheckoutMerge=true and initially diverged base should not merge again")
	assert.FileExists(t, planFile, "Existing plan file should not have been deleted")
}

// TestMergeAgain_ConcurrentDiverged verifies that when multiple goroutines call
// MergeAgain concurrently after the base branch has advanced, only one goroutine
// acquires the write lock and performs the merge while the rest receive the shared
// result — no errors, no serialization behind runSteps read locks.
func TestMergeAgain_ConcurrentDiverged(t *testing.T) {
	// Use the repo dir as both the "remote" and the Atlantis DataDir — same
	// pattern as TestClone_MasterHasDiverged.
	repoDir := initRepo(t)

	// Create a PR branch with a PR-specific commit.
	runCmd(t, repoDir, "git", "checkout", "-b", "pr-branch")
	runCmd(t, repoDir, "touch", "pr-file.txt")
	runCmd(t, repoDir, "git", "add", "pr-file.txt")
	runCmd(t, repoDir, "git", "commit", "-m", "PR change")
	prHeadCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))

	// Build the Atlantis merge-checkout workspace: clone main, fetch the PR
	// branch, and merge — exactly what Atlantis does on first clone.
	runCmd(t, repoDir, "git", "checkout", "main")
	workspaceDir := filepath.Join(repoDir, "repos", "0", "default")
	runCmd(t, repoDir, "mkdir", "-p", filepath.Join("repos", "0", "default"))
	runCmd(t, workspaceDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
	runCmd(t, workspaceDir, "git", "remote", "add", "source", repoDir)
	runCmd(t, workspaceDir, "git", "fetch", "source", "+refs/heads/pr-branch")
	runCmd(t, workspaceDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, workspaceDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, workspaceDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, workspaceDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

	// Advance main after the initial clone so every concurrent MergeAgain
	// goroutine observes divergence.
	runCmd(t, repoDir, "touch", "base-update.txt")
	runCmd(t, repoDir, "git", "add", "base-update.txt")
	runCmd(t, repoDir, "git", "commit", "-m", "base update after clone")

	wd := &events.FileWorkspace{
		DataDir:             repoDir,
		CheckoutMerge:       true,
		CheckoutDepth:       50,
		GpgNoSigningEnabled: true,
	}
	pullRequest := models.PullRequest{
		BaseRepo:   models.Repo{CloneURL: repoDir},
		HeadBranch: "pr-branch",
		BaseBranch: "main",
		HeadCommit: prHeadCommit,
	}

	const n = 5
	errs := make([]error, n)
	mergedFlags := make([]bool, n)
	var wg sync.WaitGroup
	wg.Add(n)
	for i := range n {
		go func(idx int) {
			defer wg.Done()
			logger := logging.NewNoopLogger(t)
			mergedFlags[idx], errs[idx] = wd.MergeAgain(logger, models.Repo{CloneURL: repoDir}, pullRequest, "default")
		}(i)
	}
	wg.Wait()

	for _, err := range errs {
		Ok(t, err)
	}

	// At least one goroutine must report that the working tree was refreshed
	// (the leader that performed the merge or a follower that received the result).
	refreshed := 0
	for _, m := range mergedFlags {
		if m {
			refreshed++
		}
	}
	Assert(t, refreshed >= 1, "expected at least one goroutine to report merged=true, got %d/%d", refreshed, n)

	// The file added to main after the initial clone must be present, confirming
	// the upstream merge was applied to disk.
	assert.FileExists(t, filepath.Join(workspaceDir, "base-update.txt"))
	assert.FileExists(t, filepath.Join(workspaceDir, "pr-file.txt"))
}

// TestMergeAgain_RemoteUpdateFails verifies that when recheckDiverged's "git
// remote update" fails (e.g. the base repo's clone URL is no longer reachable),
// MergeAgain propagates that error instead of swallowing it, so the caller
// aborts the plan rather than running against a working tree it couldn't
// confirm was up to date.
func TestMergeAgain_RemoteUpdateFails(t *testing.T) {
	repoDir := initRepo(t)

	// Create a PR branch with a PR-specific commit.
	runCmd(t, repoDir, "git", "checkout", "-b", "pr-branch")
	runCmd(t, repoDir, "touch", "pr-file.txt")
	runCmd(t, repoDir, "git", "add", "pr-file.txt")
	runCmd(t, repoDir, "git", "commit", "-m", "PR change")
	runCmd(t, repoDir, "git", "checkout", "main")

	// Build the Atlantis merge-checkout workspace: clone main, fetch the PR
	// branch, and merge — exactly what Atlantis does on first clone.
	workspaceDir := filepath.Join(repoDir, "repos", "0", "default")
	runCmd(t, repoDir, "mkdir", "-p", filepath.Join("repos", "0", "default"))
	runCmd(t, workspaceDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
	runCmd(t, workspaceDir, "git", "remote", "add", "source", repoDir)
	runCmd(t, workspaceDir, "git", "fetch", "source", "+refs/heads/pr-branch")
	runCmd(t, workspaceDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, workspaceDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, workspaceDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, workspaceDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

	wd := &events.FileWorkspace{
		DataDir:             repoDir,
		CheckoutMerge:       true,
		CheckoutDepth:       50,
		GpgNoSigningEnabled: true,
	}

	// Point the base repo's clone URL at a path that isn't a git remote at all,
	// so recheckDiverged's "git remote update" fails when it tries to fetch.
	bogusCloneURL := filepath.Join(t.TempDir(), "does-not-exist")
	pullRequest := models.PullRequest{
		BaseRepo:   models.Repo{CloneURL: bogusCloneURL},
		HeadBranch: "pr-branch",
		BaseBranch: "main",
	}

	merged, err := wd.MergeAgain(logging.NewNoopLogger(t), models.Repo{CloneURL: repoDir}, pullRequest, "default")
	ErrContains(t, "getting remote update failed", err)
	Assert(t, merged == true, "MergeAgain should report merged=true when the divergence check fails so callers treat the working tree as stale")
}

// buildMergeCheckoutWorkspace sets up a merge-checkout workspace the way Atlantis
// does on first clone: clone main, fetch the PR branch from "source", and merge.
// Returns the workspace dir. Used by the credential-sanitization tests below.
func buildMergeCheckoutWorkspace(t *testing.T, repoDir string) string {
	t.Helper()

	runCmd(t, repoDir, "git", "checkout", "-b", "pr-branch")
	runCmd(t, repoDir, "touch", "pr-file.txt")
	runCmd(t, repoDir, "git", "add", "pr-file.txt")
	runCmd(t, repoDir, "git", "commit", "-m", "PR change")
	runCmd(t, repoDir, "git", "checkout", "main")

	workspaceDir := filepath.Join(repoDir, "repos", "0", "default")
	runCmd(t, repoDir, "mkdir", "-p", filepath.Join("repos", "0", "default"))
	runCmd(t, workspaceDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
	runCmd(t, workspaceDir, "git", "remote", "add", "source", repoDir)
	runCmd(t, workspaceDir, "git", "fetch", "source", "+refs/heads/pr-branch")
	runCmd(t, workspaceDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, workspaceDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, workspaceDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, workspaceDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

	return workspaceDir
}

// TestMergeAgain_RemoteUpdateFailureSanitizesCredentials verifies that when
// recheckDiverged's "git remote update" fails, the raw command output — which git
// echoes the failing remote's URL into (e.g. "fatal: '<url>' does not appear to be
// a git repository") - is sanitized before it's embedded in the returned error.
// That error is surfaced all the way to the PR's job output, so a credentialed
// clone URL (base or head/fork) must never appear in it verbatim.
func TestMergeAgain_RemoteUpdateFailureSanitizesCredentials(t *testing.T) {
	repoDir := initRepo(t)
	buildMergeCheckoutWorkspace(t, repoDir)

	wd := &events.FileWorkspace{
		DataDir:             repoDir,
		CheckoutMerge:       true,
		CheckoutDepth:       50,
		GpgNoSigningEnabled: true,
	}

	// Bogus clone URLs standing in for credentialed URLs. Each embeds a unique
	// marker so we can assert it's stripped from the returned error, regardless
	// of which remote(s) git's fatal output happens to mention.
	secretBaseURL := filepath.Join(t.TempDir(), "base-secret-token-AKIABASE")
	secretHeadURL := filepath.Join(t.TempDir(), "head-secret-token-AKIAHEAD")
	pullRequest := models.PullRequest{
		BaseRepo:   models.Repo{CloneURL: secretBaseURL, SanitizedCloneURL: "***base-sanitized***"},
		HeadBranch: "pr-branch",
		BaseBranch: "main",
	}
	headRepo := models.Repo{CloneURL: secretHeadURL, SanitizedCloneURL: "***head-sanitized***"}

	_, err := wd.MergeAgain(logging.NewNoopLogger(t), headRepo, pullRequest, "default")
	assert.Error(t, err)
	assert.NotContains(t, err.Error(), secretBaseURL, "returned error must not leak the base repo's credentialed clone URL")
	assert.NotContains(t, err.Error(), secretHeadURL, "returned error must not leak the head repo's credentialed clone URL")
}

// TestHasDiverged_FetchFailureSanitizesCredentials verifies that a "git fetch"
// failure against the "origin" remote, hit via the plain (non-pattern) path in
// both HasDiverged and HasDivergedFromPullHead, never leaks the base repo's
// credentialed clone URL into the returned error — git echoes the failing
// remote's URL verbatim into its fatal output, so hasDiverged's returned error
// must be sanitized by its callers before it escapes this package.
func TestHasDiverged_FetchFailureSanitizesCredentials(t *testing.T) {
	repoDir := initRepo(t)
	workspaceDir := buildMergeCheckoutWorkspace(t, repoDir)

	// The "origin" remote must actually be set to the same value reported as
	// BaseRepo.CloneURL below, since that's what recheckDiverged/production code
	// would have configured — otherwise there'd be nothing for sanitization to match.
	secretBaseURL := filepath.Join(t.TempDir(), "base-secret-token-AKIABASE")
	runCmd(t, workspaceDir, "git", "remote", "set-url", "origin", secretBaseURL)

	wd := &events.FileWorkspace{
		DataDir:             repoDir,
		CheckoutMerge:       true,
		CheckoutDepth:       50,
		GpgNoSigningEnabled: true,
	}
	logger := logging.NewNoopLogger(t)

	t.Run("HasDiverged, no patterns", func(t *testing.T) {
		pullRequest := models.PullRequest{
			BaseRepo:   models.Repo{CloneURL: secretBaseURL, SanitizedCloneURL: "***base-sanitized***"},
			HeadBranch: "pr-branch",
			BaseBranch: "main",
		}
		_, err := wd.HasDiverged(logger, workspaceDir, ".", nil, pullRequest)
		assert.Error(t, err)
		assert.NotContains(t, err.Error(), secretBaseURL, "HasDiverged error must not leak the base repo's credentialed clone URL")
	})

	t.Run("HasDivergedFromPullHead, no patterns, empty BaseBranch", func(t *testing.T) {
		// An empty BaseBranch routes HasDivergedFromPullHead into hasDiverged's
		// plain git-status fallback instead of the getDivergedFilesFromPullHead path.
		pullRequest := models.PullRequest{
			BaseRepo:   models.Repo{CloneURL: secretBaseURL, SanitizedCloneURL: "***base-sanitized***"},
			HeadBranch: "pr-branch",
		}
		_, err := wd.HasDivergedFromPullHead(logger, workspaceDir, ".", nil, pullRequest)
		assert.Error(t, err)
		assert.NotContains(t, err.Error(), secretBaseURL, "HasDivergedFromPullHead error must not leak the base repo's credentialed clone URL")
	})
}

func TestHasDiverged_MasterHasDiverged(t *testing.T) {
	// Initialize the git repo.
	repoDir := initRepo(t)

	// Simulate first PR.
	runCmd(t, repoDir, "git", "checkout", "-b", "first-pr")
	runCmd(t, repoDir, "touch", "file1")
	runCmd(t, repoDir, "git", "add", "file1")
	runCmd(t, repoDir, "git", "commit", "-m", "file1")

	// Atlantis checkout first PR.
	firstPRDir := repoDir + "/first-pr"
	runCmd(t, repoDir, "mkdir", "-p", "first-pr")
	runCmd(t, firstPRDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
	runCmd(t, firstPRDir, "git", "remote", "add", "source", repoDir)
	runCmd(t, firstPRDir, "git", "fetch", "source", "+refs/heads/first-pr")
	runCmd(t, firstPRDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, firstPRDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, firstPRDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, firstPRDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

	// Simulate second PR.
	runCmd(t, repoDir, "git", "checkout", "main")
	runCmd(t, repoDir, "git", "checkout", "-b", "second-pr")
	runCmd(t, repoDir, "touch", "file2")
	runCmd(t, repoDir, "git", "add", "file2")
	runCmd(t, repoDir, "git", "commit", "-m", "file2")

	// Atlantis checkout second PR.
	secondPRDir := repoDir + "/second-pr"
	runCmd(t, repoDir, "mkdir", "-p", "second-pr")
	runCmd(t, secondPRDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
	runCmd(t, secondPRDir, "git", "remote", "add", "source", repoDir)
	runCmd(t, secondPRDir, "git", "fetch", "source", "+refs/heads/second-pr")
	runCmd(t, secondPRDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, secondPRDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, secondPRDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, secondPRDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

	// Merge first PR
	runCmd(t, repoDir, "git", "checkout", "main")
	runCmd(t, repoDir, "git", "merge", "first-pr")

	// Copy the second-pr repo to our data dir which has diverged remote main
	runCmd(t, repoDir, "mkdir", "-p", "repos/0/")
	runCmd(t, repoDir, "cp", "-R", secondPRDir, "repos/0/default")

	// "git", "remote", "set-url", "origin", p.BaseRepo.CloneURL,
	runCmd(t, repoDir+"/repos/0/default", "git", "remote", "update")

	logger := logging.NewNoopLogger(t)

	// Run the clone.
	wd := &events.FileWorkspace{
		DataDir:             repoDir,
		CheckoutMerge:       true,
		CheckoutDepth:       50,
		GpgNoSigningEnabled: true,
	}
	hasDiverged, err := wd.HasDiverged(logger, repoDir+"/repos/0/default", ".", nil, models.PullRequest{})
	assert.NoError(t, err)
	Equals(t, hasDiverged, true)

	// Run it again but without the checkout merge strategy. It should return
	// false.
	wd.CheckoutMerge = false
	hasDiverged, err = wd.HasDiverged(logger, repoDir+"/repos/0/default", ".", nil, models.PullRequest{})
	assert.NoError(t, err)
	Equals(t, hasDiverged, false)
}

func TestHasDiverged_ConcurrentCalls(t *testing.T) {
	remoteRepo := initRepo(t)

	dataDir := t.TempDir()
	clonedRepo := filepath.Join(dataDir, "repos/0/default")

	runCmd(t, dataDir, "mkdir", "-p", "repos/0/")
	runCmd(t, dataDir, "git", "clone", remoteRepo, clonedRepo)

	wd := &events.FileWorkspace{
		DataDir:                     dataDir,
		CheckoutMerge:               true,
		TestingOverrideHeadCloneURL: fmt.Sprintf("file://%s", remoteRepo),
		GpgNoSigningEnabled:         true,
	}

	loops := 100
	hasDivergedPerLoop := 2
	var wg sync.WaitGroup
	wg.Add(loops * hasDivergedPerLoop)

	var sawWarn atomic.Bool

	checkHasDiverged := func() {
		defer wg.Done()
		// Each goroutine gets its own logger to avoid data races on the
		// shared bytes.Buffer backing logger history.
		logger := logging.NewNoopLogger(t).WithHistory()
		wd.HasDiverged(logger, clonedRepo, ".", nil, models.PullRequest{})
		if strings.Contains(logger.GetHistory(), "[WARN]") {
			sawWarn.Store(true)
		}
	}

	runCmd(t, clonedRepo, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, clonedRepo, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, clonedRepo, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, clonedRepo, "touch", "local-file")
	runCmd(t, clonedRepo, "git", "add", "local-file")
	runCmd(t, clonedRepo, "git", "commit", "-m", "Adding local file")

	for i := range loops {
		go checkHasDiverged()
		go checkHasDiverged()
		remoteFile := fmt.Sprintf("remote-file-%d.txt", i)
		runCmd(t, remoteRepo, "touch", remoteFile)
		runCmd(t, remoteRepo, "git", "add", remoteFile)
		runCmd(t, remoteRepo, "git", "commit", "-m", "Adding remote file")
	}

	wg.Wait()
	Assert(t, !sawWarn.Load(), "warning occurred while checking HasDiverged")
}

func TestHasDiverged_WithPatterns_CheckoutMergeDisabled(t *testing.T) {
	// Initialize the git repo.
	repoDir := initRepo(t)

	// Simulate first PR with file changes.
	runCmd(t, repoDir, "git", "checkout", "-b", "first-pr")
	runCmd(t, repoDir, "mkdir", "-p", "project1")
	runCmd(t, repoDir, "touch", "project1/main.tf")
	runCmd(t, repoDir, "git", "add", "project1/main.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "add project1")
	headCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))

	// Atlantis checkout first PR.
	firstPRDir := repoDir + "/first-pr"
	runCmd(t, repoDir, "mkdir", "-p", "first-pr")
	runCmd(t, firstPRDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
	runCmd(t, firstPRDir, "git", "remote", "add", "source", repoDir)
	runCmd(t, firstPRDir, "git", "fetch", "source", "+refs/heads/first-pr")
	runCmd(t, firstPRDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, firstPRDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, firstPRDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, firstPRDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

	logger := logging.NewNoopLogger(t)

	// Create the workspace without CheckoutMerge.
	wd := &events.FileWorkspace{
		DataDir:             repoDir,
		CheckoutMerge:       false,
		CheckoutDepth:       50,
		GpgNoSigningEnabled: true,
	}

	pullRequest := models.PullRequest{
		BaseRepo:   models.Repo{CloneURL: repoDir},
		HeadBranch: "first-pr",
		BaseBranch: "main",
		HeadCommit: headCommit,
	}

	// Should return false when CheckoutMerge is disabled.
	hasDiverged, err := wd.HasDiverged(logger, firstPRDir, ".", []string{"project1/**"}, pullRequest)
	assert.NoError(t, err)
	Equals(t, false, hasDiverged)
}

func TestGetDivergedFiles_CheckoutMergeDisabled(t *testing.T) {
	wd := &events.FileWorkspace{
		DataDir:             t.TempDir(),
		CheckoutMerge:       false,
		CheckoutDepth:       50,
		GpgNoSigningEnabled: true,
	}

	files, err := wd.GetDivergedFiles(logging.NewNoopLogger(t), t.TempDir(), models.PullRequest{
		BaseBranch: "main",
	})

	Ok(t, err)
	Equals(t, []string(nil), files)
}

func TestHasDiverged_WithEmptyPatterns(t *testing.T) {
	// Initialize the git repo.
	repoDir := initRepo(t)

	// Simulate first PR.
	runCmd(t, repoDir, "git", "checkout", "-b", "first-pr")
	runCmd(t, repoDir, "touch", "file1")
	runCmd(t, repoDir, "git", "add", "file1")
	runCmd(t, repoDir, "git", "commit", "-m", "file1")

	// Atlantis checkout first PR.
	firstPRDir := repoDir + "/first-pr"
	runCmd(t, repoDir, "mkdir", "-p", "first-pr")
	runCmd(t, firstPRDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
	runCmd(t, firstPRDir, "git", "remote", "add", "source", repoDir)
	runCmd(t, firstPRDir, "git", "fetch", "source", "+refs/heads/first-pr")
	runCmd(t, firstPRDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, firstPRDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, firstPRDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, firstPRDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

	// Simulate second PR.
	runCmd(t, repoDir, "git", "checkout", "main")
	runCmd(t, repoDir, "git", "checkout", "-b", "second-pr")
	runCmd(t, repoDir, "touch", "file2")
	runCmd(t, repoDir, "git", "add", "file2")
	runCmd(t, repoDir, "git", "commit", "-m", "file2")
	secondHeadCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))

	// Atlantis checkout second PR.
	secondPRDir := repoDir + "/second-pr"
	runCmd(t, repoDir, "mkdir", "-p", "second-pr")
	runCmd(t, secondPRDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
	runCmd(t, secondPRDir, "git", "remote", "add", "source", repoDir)
	runCmd(t, secondPRDir, "git", "fetch", "source", "+refs/heads/second-pr")
	runCmd(t, secondPRDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, secondPRDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, secondPRDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, secondPRDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

	// Merge first PR to make main diverge from second PR.
	runCmd(t, repoDir, "git", "checkout", "main")
	runCmd(t, repoDir, "git", "merge", "first-pr")

	// Copy the second-pr repo to our data dir which has diverged remote main.
	runCmd(t, repoDir, "mkdir", "-p", "repos/0/")
	runCmd(t, repoDir, "cp", "-R", secondPRDir, "repos/0/default")

	runCmd(t, repoDir+"/repos/0/default", "git", "remote", "update")

	logger := logging.NewNoopLogger(t)

	wd := &events.FileWorkspace{
		DataDir:             repoDir,
		CheckoutMerge:       true,
		CheckoutDepth:       50,
		GpgNoSigningEnabled: true,
	}

	pullRequest := models.PullRequest{
		BaseRepo:   models.Repo{CloneURL: repoDir},
		HeadBranch: "second-pr",
		BaseBranch: "main",
		HeadCommit: secondHeadCommit,
	}

	// With empty patterns, should fall back to regular HasDiverged which should return true.
	hasDiverged, err := wd.HasDiverged(logger, repoDir+"/repos/0/default", ".", []string{}, pullRequest)
	assert.NoError(t, err)
	Equals(t, true, hasDiverged)
}

func TestHasDivergedFromPullHead_FreshMergeCheckoutUsesPullHead(t *testing.T) {
	repoDir := initRepo(t)

	Ok(t, os.MkdirAll(filepath.Join(repoDir, "project1"), 0o755))
	Ok(t, os.WriteFile(filepath.Join(repoDir, "project1", "main.tf"), []byte("resource initial\n"), 0o600))
	runCmd(t, repoDir, "git", "add", "project1/main.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "add project1")

	runCmd(t, repoDir, "git", "checkout", "-b", "stale-pr")
	Ok(t, os.MkdirAll(filepath.Join(repoDir, "project2"), 0o755))
	Ok(t, os.WriteFile(filepath.Join(repoDir, "project2", "main.tf"), []byte("resource pr\n"), 0o600))
	runCmd(t, repoDir, "git", "add", "project2/main.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "add project2")
	headCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))

	runCmd(t, repoDir, "git", "checkout", "main")
	Ok(t, os.WriteFile(filepath.Join(repoDir, "project1", "variables.tf"), []byte("variable base\n"), 0o600))
	runCmd(t, repoDir, "git", "add", "project1/variables.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "update project1")

	prDir := filepath.Join(repoDir, "repos", "0", "default")
	Ok(t, os.MkdirAll(prDir, 0o755))
	runCmd(t, prDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
	runCmd(t, prDir, "git", "remote", "add", "source", repoDir)
	runCmd(t, prDir, "git", "fetch", "source", "+refs/heads/stale-pr")
	runCmd(t, prDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, prDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, prDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, prDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

	logger := logging.NewNoopLogger(t)
	wd := &events.FileWorkspace{
		DataDir:             repoDir,
		CheckoutMerge:       true,
		CheckoutDepth:       50,
		GpgNoSigningEnabled: true,
	}
	pullRequest := models.PullRequest{
		BaseRepo:   models.Repo{CloneURL: repoDir},
		HeadBranch: "stale-pr",
		BaseBranch: "main",
		HeadCommit: headCommit,
	}

	hasDiverged, err := wd.HasDiverged(logger, prDir, ".", []string{}, pullRequest)
	assert.NoError(t, err)
	Equals(t, false, hasDiverged)

	hasDiverged, err = wd.HasDiverged(logger, prDir, ".", []string{"project1/**"}, pullRequest)
	assert.NoError(t, err)
	Equals(t, false, hasDiverged)

	hasDiverged, err = wd.HasDivergedFromPullHead(logger, prDir, ".", []string{}, pullRequest)
	assert.NoError(t, err)
	Equals(t, true, hasDiverged)

	hasDiverged, err = wd.HasDivergedFromPullHead(logger, prDir, ".", []string{"project1/**"}, pullRequest)
	assert.NoError(t, err)
	Equals(t, true, hasDiverged)

	hasDiverged, err = wd.HasDivergedFromPullHead(logger, prDir, ".", []string{"project2/**"}, pullRequest)
	assert.NoError(t, err)
	Equals(t, false, hasDiverged)
}

func TestHasDiverged_PatternHasDiverged(t *testing.T) {
	// Initialize the git repo.
	repoDir := initRepo(t)

	// Simulate first PR with changes to project1.
	runCmd(t, repoDir, "git", "checkout", "-b", "first-pr")
	runCmd(t, repoDir, "mkdir", "-p", "project1")
	runCmd(t, repoDir, "touch", "project1/main.tf")
	runCmd(t, repoDir, "git", "add", "project1/main.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "add project1")

	// Atlantis checkout first PR.
	firstPRDir := repoDir + "/first-pr"
	runCmd(t, repoDir, "mkdir", "-p", "first-pr")
	runCmd(t, firstPRDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
	runCmd(t, firstPRDir, "git", "remote", "add", "source", repoDir)
	runCmd(t, firstPRDir, "git", "fetch", "source", "+refs/heads/first-pr")
	runCmd(t, firstPRDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, firstPRDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, firstPRDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, firstPRDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

	// Simulate second PR with changes to project1.
	runCmd(t, repoDir, "git", "checkout", "main")
	runCmd(t, repoDir, "git", "checkout", "-b", "second-pr")
	runCmd(t, repoDir, "mkdir", "-p", "project1")
	runCmd(t, repoDir, "touch", "project1/variables.tf")
	runCmd(t, repoDir, "git", "add", "project1/variables.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "add variables to project1")
	secondHeadCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))

	// Atlantis checkout second PR.
	secondPRDir := repoDir + "/second-pr"
	runCmd(t, repoDir, "mkdir", "-p", "second-pr")
	runCmd(t, secondPRDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
	runCmd(t, secondPRDir, "git", "remote", "add", "source", repoDir)
	runCmd(t, secondPRDir, "git", "fetch", "source", "+refs/heads/second-pr")
	runCmd(t, secondPRDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, secondPRDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, secondPRDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, secondPRDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

	// Merge first PR to create divergence.
	runCmd(t, repoDir, "git", "checkout", "main")
	runCmd(t, repoDir, "git", "merge", "first-pr")

	// Copy the second-pr repo to our data dir which has diverged remote main.
	runCmd(t, repoDir, "mkdir", "-p", "repos/0/")
	runCmd(t, repoDir, "cp", "-R", secondPRDir, "repos/0/default")

	runCmd(t, repoDir+"/repos/0/default", "git", "remote", "update")

	logger := logging.NewNoopLogger(t)

	wd := &events.FileWorkspace{
		DataDir:             repoDir,
		CheckoutMerge:       true,
		CheckoutDepth:       50,
		GpgNoSigningEnabled: true,
	}

	pullRequest := models.PullRequest{
		BaseRepo:   models.Repo{CloneURL: repoDir},
		HeadBranch: "second-pr",
		BaseBranch: "main",
		HeadCommit: secondHeadCommit,
	}

	// Pattern matches files that have diverged (project1 was modified in first-pr and merged to main).
	hasDiverged, err := wd.HasDiverged(logger, repoDir+"/repos/0/default", ".", []string{"project1/**"}, pullRequest)
	assert.NoError(t, err)
	Equals(t, true, hasDiverged)
}

func TestHasDiverged_PatternHasNotDiverged(t *testing.T) {
	// Initialize the git repo.
	repoDir := initRepo(t)

	// Simulate first PR with changes to project1.
	runCmd(t, repoDir, "git", "checkout", "-b", "first-pr")
	runCmd(t, repoDir, "mkdir", "-p", "project1")
	runCmd(t, repoDir, "touch", "project1/main.tf")
	runCmd(t, repoDir, "git", "add", "project1/main.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "add project1")

	// Merge first PR to main.
	runCmd(t, repoDir, "git", "checkout", "main")
	runCmd(t, repoDir, "git", "merge", "first-pr")

	// Simulate second PR with changes to project1 after main already has project1.
	runCmd(t, repoDir, "git", "checkout", "-b", "second-pr")
	runCmd(t, repoDir, "touch", "project1/variables.tf")
	runCmd(t, repoDir, "git", "add", "project1/variables.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "add variables to project1")
	secondHeadCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))

	// Atlantis checkout second PR (which includes main's changes since it branched from main).
	secondPRDir := repoDir + "/second-pr"
	runCmd(t, repoDir, "mkdir", "-p", "second-pr")
	runCmd(t, secondPRDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
	runCmd(t, secondPRDir, "git", "remote", "add", "source", repoDir)
	runCmd(t, secondPRDir, "git", "fetch", "source", "+refs/heads/second-pr")
	runCmd(t, secondPRDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, secondPRDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, secondPRDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, secondPRDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

	// Copy the second-pr repo to our data dir.
	runCmd(t, repoDir, "mkdir", "-p", "repos/0/")
	runCmd(t, repoDir, "cp", "-R", secondPRDir, "repos/0/default")

	runCmd(t, repoDir+"/repos/0/default", "git", "remote", "update")

	logger := logging.NewNoopLogger(t)

	wd := &events.FileWorkspace{
		DataDir:             repoDir,
		CheckoutMerge:       true,
		CheckoutDepth:       50,
		GpgNoSigningEnabled: true,
	}

	pullRequest := models.PullRequest{
		BaseRepo:   models.Repo{CloneURL: repoDir},
		HeadBranch: "second-pr",
		BaseBranch: "main",
		HeadCommit: secondHeadCommit,
	}

	// Pattern matches project1 files. Main's last commit for project1 is in second-pr's history (since it branched from main).
	// So it has not diverged.
	hasDiverged, err := wd.HasDiverged(logger, repoDir+"/repos/0/default", ".", []string{"project1/**"}, pullRequest)
	assert.NoError(t, err)
	Equals(t, false, hasDiverged)
}

func TestHasDiverged_MultiplePatterns(t *testing.T) {
	// Initialize the git repo.
	repoDir := initRepo(t)

	// Add initial files to project2 and project3 on main.
	runCmd(t, repoDir, "mkdir", "-p", "project2")
	runCmd(t, repoDir, "mkdir", "-p", "project3")
	runCmd(t, repoDir, "touch", "project2/main.tf")
	runCmd(t, repoDir, "touch", "project3/main.tf")
	runCmd(t, repoDir, "git", "add", "project2/main.tf")
	runCmd(t, repoDir, "git", "add", "project3/main.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "add project2 and project3")

	// Simulate PR with additional changes to project2 and project3.
	runCmd(t, repoDir, "git", "checkout", "-b", "feature-pr")
	runCmd(t, repoDir, "touch", "project2/variables.tf")
	runCmd(t, repoDir, "touch", "project3/variables.tf")
	runCmd(t, repoDir, "git", "add", "project2/variables.tf")
	runCmd(t, repoDir, "git", "add", "project3/variables.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "add variables to project2 and project3")
	featureHeadCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))

	// Atlantis checkout feature PR.
	featurePRDir := repoDir + "/feature-pr"
	runCmd(t, repoDir, "mkdir", "-p", "feature-pr")
	runCmd(t, featurePRDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
	runCmd(t, featurePRDir, "git", "remote", "add", "source", repoDir)
	runCmd(t, featurePRDir, "git", "fetch", "source", "+refs/heads/feature-pr")
	runCmd(t, featurePRDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, featurePRDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, featurePRDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, featurePRDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

	// Copy the feature-pr repo to our data dir.
	runCmd(t, repoDir, "mkdir", "-p", "repos/0/")
	runCmd(t, repoDir, "cp", "-R", featurePRDir, "repos/0/default")

	runCmd(t, repoDir+"/repos/0/default", "git", "remote", "update")

	logger := logging.NewNoopLogger(t)

	wd := &events.FileWorkspace{
		DataDir:             repoDir,
		CheckoutMerge:       true,
		CheckoutDepth:       50,
		GpgNoSigningEnabled: true,
	}

	pullRequest := models.PullRequest{
		BaseRepo:   models.Repo{CloneURL: repoDir},
		HeadBranch: "feature-pr",
		BaseBranch: "main",
		HeadCommit: featureHeadCommit,
	}

	// Both patterns match files. Main's commits for these patterns are in feature-pr's history.
	// So neither has diverged.
	hasDiverged, err := wd.HasDiverged(logger, repoDir+"/repos/0/default", ".", []string{"project2/**", "project3/**"}, pullRequest)
	assert.NoError(t, err)
	Equals(t, false, hasDiverged)
}

func TestHasDiverged_PatternMatchesNothing(t *testing.T) {
	// Initialize the git repo.
	repoDir := initRepo(t)

	// Simulate first PR with changes to project1.
	runCmd(t, repoDir, "git", "checkout", "-b", "first-pr")
	runCmd(t, repoDir, "mkdir", "-p", "project1")
	runCmd(t, repoDir, "touch", "project1/main.tf")
	runCmd(t, repoDir, "git", "add", "project1/main.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "add project1")
	headCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))

	// Atlantis checkout first PR.
	firstPRDir := repoDir + "/first-pr"
	runCmd(t, repoDir, "mkdir", "-p", "first-pr")
	runCmd(t, firstPRDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
	runCmd(t, firstPRDir, "git", "remote", "add", "source", repoDir)
	runCmd(t, firstPRDir, "git", "fetch", "source", "+refs/heads/first-pr")
	runCmd(t, firstPRDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, firstPRDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, firstPRDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, firstPRDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

	logger := logging.NewNoopLogger(t)

	wd := &events.FileWorkspace{
		DataDir:             repoDir,
		CheckoutMerge:       true,
		CheckoutDepth:       50,
		GpgNoSigningEnabled: true,
	}

	pullRequest := models.PullRequest{
		BaseRepo:   models.Repo{CloneURL: repoDir},
		HeadBranch: "first-pr",
		BaseBranch: "main",
		HeadCommit: headCommit,
	}

	// Pattern matches no files (project2 doesn't exist), should not be considered diverged.
	hasDiverged, err := wd.HasDiverged(logger, firstPRDir, ".", []string{"project2/**"}, pullRequest)
	assert.NoError(t, err)
	Equals(t, false, hasDiverged)
}

func TestHasDiverged_BrandNewFiles(t *testing.T) {
	// When a PR adds brand new files matching a pattern that main has never touched,
	// this should NOT be considered diverged - main hasn't moved, we're just adding new content.

	// Initialize the git repo.
	repoDir := initRepo(t)

	// Simulate PR that adds brand new project1 files (main has never had project1).
	runCmd(t, repoDir, "git", "checkout", "-b", "new-project-pr")
	runCmd(t, repoDir, "mkdir", "-p", "project1")
	runCmd(t, repoDir, "touch", "project1/main.tf")
	runCmd(t, repoDir, "git", "add", "project1/main.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "add brand new project1")
	headCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))

	// Atlantis checkout the PR.
	prDir := repoDir + "/new-project-pr"
	runCmd(t, repoDir, "mkdir", "-p", "new-project-pr")
	runCmd(t, prDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
	runCmd(t, prDir, "git", "remote", "add", "source", repoDir)
	runCmd(t, prDir, "git", "fetch", "source", "+refs/heads/new-project-pr")
	runCmd(t, prDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, prDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, prDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, prDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

	logger := logging.NewNoopLogger(t)

	wd := &events.FileWorkspace{
		DataDir:             repoDir,
		CheckoutMerge:       true,
		CheckoutDepth:       50,
		GpgNoSigningEnabled: true,
	}

	pullRequest := models.PullRequest{
		BaseRepo:   models.Repo{CloneURL: repoDir},
		HeadBranch: "new-project-pr",
		BaseBranch: "main",
		HeadCommit: headCommit,
	}

	// Pattern matches brand new files that main has never touched.
	// Main hasn't "diverged" - we're just adding new content.
	hasDiverged, err := wd.HasDiverged(logger, prDir, ".", []string{"project1/**"}, pullRequest)
	assert.NoError(t, err)
	Equals(t, false, hasDiverged)
}

func TestHasDiverged_FilesDeletedFromMain(t *testing.T) {
	// When files are deleted from main after PR was created, this IS divergence.
	// Even though remoteRefHash == "", this is different from brand new files because
	// the files existed on main when the PR branched off.

	// Initialize the git repo with project1.
	repoDir := initRepo(t)
	runCmd(t, repoDir, "mkdir", "-p", "project1")
	runCmd(t, repoDir, "touch", "project1/main.tf")
	runCmd(t, repoDir, "git", "add", "project1/main.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "add project1 to main")

	// Create PR that modifies project1.
	runCmd(t, repoDir, "git", "checkout", "-b", "feature-pr")
	runCmd(t, repoDir, "touch", "project1/variables.tf")
	runCmd(t, repoDir, "git", "add", "project1/variables.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "add variables to project1")
	featureHeadCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))

	// Atlantis checkout feature PR.
	featurePRDir := repoDir + "/feature-pr"
	runCmd(t, repoDir, "mkdir", "-p", "feature-pr")
	runCmd(t, featurePRDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
	runCmd(t, featurePRDir, "git", "remote", "add", "source", repoDir)
	runCmd(t, featurePRDir, "git", "fetch", "source", "+refs/heads/feature-pr")
	runCmd(t, featurePRDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, featurePRDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, featurePRDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, featurePRDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

	// After PR created, delete project1 from main.
	runCmd(t, repoDir, "git", "checkout", "main")
	runCmd(t, repoDir, "git", "rm", "-r", "project1")
	runCmd(t, repoDir, "git", "commit", "-m", "delete project1")

	// Copy feature-pr repo to our data dir.
	runCmd(t, repoDir, "mkdir", "-p", "repos/0/")
	runCmd(t, repoDir, "cp", "-R", featurePRDir, "repos/0/default")

	runCmd(t, repoDir+"/repos/0/default", "git", "remote", "update")

	logger := logging.NewNoopLogger(t)

	wd := &events.FileWorkspace{
		DataDir:             repoDir,
		CheckoutMerge:       true,
		CheckoutDepth:       50,
		GpgNoSigningEnabled: true,
	}

	pullRequest := models.PullRequest{
		BaseRepo:   models.Repo{CloneURL: repoDir},
		HeadBranch: "feature-pr",
		BaseBranch: "main",
		HeadCommit: featureHeadCommit,
	}

	// Pattern matches project1 which has been deleted from main.
	// This IS divergence - main has moved forward by deleting the files.
	hasDiverged, err := wd.HasDiverged(logger, repoDir+"/repos/0/default", ".", []string{"project1/**"}, pullRequest)
	assert.NoError(t, err)
	Equals(t, true, hasDiverged)
}

func TestHasDiverged_MixedPatternsOneDiverged(t *testing.T) {
	// Test that when multiple patterns are provided and ONE has diverged,
	// the function correctly returns true (diverged).

	// Initialize the git repo.
	repoDir := initRepo(t)

	// Add project1 and project2 to main.
	runCmd(t, repoDir, "mkdir", "-p", "project1")
	runCmd(t, repoDir, "mkdir", "-p", "project2")
	runCmd(t, repoDir, "touch", "project1/main.tf")
	runCmd(t, repoDir, "touch", "project2/main.tf")
	runCmd(t, repoDir, "git", "add", "project1/main.tf")
	runCmd(t, repoDir, "git", "add", "project2/main.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "add project1 and project2")

	// Create PR that modifies both projects.
	runCmd(t, repoDir, "git", "checkout", "-b", "feature-pr")
	runCmd(t, repoDir, "touch", "project1/variables.tf")
	runCmd(t, repoDir, "touch", "project2/variables.tf")
	runCmd(t, repoDir, "git", "add", "project1/variables.tf")
	runCmd(t, repoDir, "git", "add", "project2/variables.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "modify both projects")
	featureHeadCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))

	// Atlantis checkout feature PR.
	featurePRDir := repoDir + "/feature-pr"
	runCmd(t, repoDir, "mkdir", "-p", "feature-pr")
	runCmd(t, featurePRDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
	runCmd(t, featurePRDir, "git", "remote", "add", "source", repoDir)
	runCmd(t, featurePRDir, "git", "fetch", "source", "+refs/heads/feature-pr")
	runCmd(t, featurePRDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, featurePRDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, featurePRDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, featurePRDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

	// After PR created, modify ONLY project1 on main (not project2).
	runCmd(t, repoDir, "git", "checkout", "main")
	runCmd(t, repoDir, "touch", "project1/outputs.tf")
	runCmd(t, repoDir, "git", "add", "project1/outputs.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "modify project1 on main")

	// Copy feature-pr repo to our data dir.
	runCmd(t, repoDir, "mkdir", "-p", "repos/0/")
	runCmd(t, repoDir, "cp", "-R", featurePRDir, "repos/0/default")

	runCmd(t, repoDir+"/repos/0/default", "git", "remote", "update")

	logger := logging.NewNoopLogger(t)

	wd := &events.FileWorkspace{
		DataDir:             repoDir,
		CheckoutMerge:       true,
		CheckoutDepth:       50,
		GpgNoSigningEnabled: true,
	}

	pullRequest := models.PullRequest{
		BaseRepo:   models.Repo{CloneURL: repoDir},
		HeadBranch: "feature-pr",
		BaseBranch: "main",
		HeadCommit: featureHeadCommit,
	}

	// Check with both patterns: project1 (diverged) and project2 (not diverged).
	// Should return true because at least one pattern has diverged.
	hasDiverged, err := wd.HasDiverged(logger, repoDir+"/repos/0/default", ".", []string{"project1/**", "project2/**"}, pullRequest)
	assert.NoError(t, err)
	Equals(t, true, hasDiverged)

	// Check with only project2 pattern (not diverged).
	hasDiverged, err = wd.HasDiverged(logger, repoDir+"/repos/0/default", ".", []string{"project2/**"}, pullRequest)
	assert.NoError(t, err)
	Equals(t, false, hasDiverged)
}

func TestHasDiverged_PRDidNotTouchPattern(t *testing.T) {
	// This test shows the intended behavior: even if the PR didn't modify files matching the pattern,
	// if main did (after PR was created), we consider it diverged. This ensures plans stay current.

	// Initialize the git repo with project1 already existing.
	repoDir := initRepo(t)
	runCmd(t, repoDir, "mkdir", "-p", "project1")
	runCmd(t, repoDir, "touch", "project1/main.tf")
	runCmd(t, repoDir, "git", "add", "project1/main.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "add project1 to main")

	// Create first PR that modifies project2 (not project1).
	runCmd(t, repoDir, "git", "checkout", "-b", "first-pr")
	runCmd(t, repoDir, "mkdir", "-p", "project2")
	runCmd(t, repoDir, "touch", "project2/main.tf")
	runCmd(t, repoDir, "git", "add", "project2/main.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "add project2")
	firstHeadCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))

	// Atlantis checkout first PR.
	firstPRDir := repoDir + "/first-pr"
	runCmd(t, repoDir, "mkdir", "-p", "first-pr")
	runCmd(t, firstPRDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
	runCmd(t, firstPRDir, "git", "remote", "add", "source", repoDir)
	runCmd(t, firstPRDir, "git", "fetch", "source", "+refs/heads/first-pr")
	runCmd(t, firstPRDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, firstPRDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, firstPRDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, firstPRDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

	// Create second PR that modifies project1.
	runCmd(t, repoDir, "git", "checkout", "main")
	runCmd(t, repoDir, "git", "checkout", "-b", "second-pr")
	runCmd(t, repoDir, "touch", "project1/variables.tf")
	runCmd(t, repoDir, "git", "add", "project1/variables.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "modify project1")

	// Merge second PR to main (so main now has new project1 changes).
	runCmd(t, repoDir, "git", "checkout", "main")
	runCmd(t, repoDir, "git", "merge", "second-pr")

	// Copy first-pr repo to our data dir.
	runCmd(t, repoDir, "mkdir", "-p", "repos/0/")
	runCmd(t, repoDir, "cp", "-R", firstPRDir, "repos/0/default")

	runCmd(t, repoDir+"/repos/0/default", "git", "remote", "update")

	logger := logging.NewNoopLogger(t)

	wd := &events.FileWorkspace{
		DataDir:             repoDir,
		CheckoutMerge:       true,
		CheckoutDepth:       50,
		GpgNoSigningEnabled: true,
	}

	pullRequest := models.PullRequest{
		BaseRepo:   models.Repo{CloneURL: repoDir},
		HeadBranch: "first-pr",
		BaseBranch: "main",
		HeadCommit: firstHeadCommit,
	}

	// Check divergence for project1 pattern.
	// first-pr never touched project1, but main has moved forward on it.
	// This IS considered diverged - the pattern is in autoplanWhenModified,
	// and we want to ensure plans stay current with main's changes.
	hasDiverged, err := wd.HasDiverged(logger, repoDir+"/repos/0/default", ".", []string{"project1/**"}, pullRequest)
	assert.NoError(t, err)
	Equals(t, true, hasDiverged)
}

// TestHasDiverged_WithStaleOriginMain tests the actual Atlantis behavior
// where origin/main can become stale and needs to be fetched.
// This simulates:
// 1. Atlantis clones main and merges PR branch (creating merge commit at HEAD)
// 2. Main moves forward with new commits touching the pattern
// 3. HasDiverged should detect this by fetching fresh refs
func TestHasDiverged_WithStaleOriginMain(t *testing.T) {
	// Initialize the git repo.
	repoDir := initRepo(t)

	// Add initial project1 to main.
	runCmd(t, repoDir, "mkdir", "-p", "project1")
	runCmd(t, repoDir, "touch", "project1/main.tf")
	runCmd(t, repoDir, "git", "add", "project1/main.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "add project1 initial")

	// Create a PR branch from main.
	runCmd(t, repoDir, "git", "checkout", "-b", "feature-pr")
	runCmd(t, repoDir, "mkdir", "-p", "project2")
	runCmd(t, repoDir, "touch", "project2/main.tf")
	runCmd(t, repoDir, "git", "add", "project2/main.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "add project2")
	prHeadCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))

	// Simulate Atlantis checkout: clone main and merge PR (mimicking forceClone + mergeToBaseBranch).
	atlantisDir := repoDir + "/atlantis-workspace"
	runCmd(t, repoDir, "mkdir", "-p", "atlantis-workspace")
	runCmd(t, atlantisDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
	runCmd(t, atlantisDir, "git", "remote", "add", "head", repoDir)
	runCmd(t, atlantisDir, "git", "fetch", "head", "+refs/heads/feature-pr:")
	runCmd(t, atlantisDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, atlantisDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, atlantisDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, atlantisDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

	// At this point, atlantisDir has HEAD = merge commit (main + feature-pr).
	// origin/main points to main at the time of clone.

	// Now simulate main moving forward with changes to project1.
	runCmd(t, repoDir, "git", "checkout", "main")
	runCmd(t, repoDir, "touch", "project1/variables.tf")
	runCmd(t, repoDir, "git", "add", "project1/variables.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "update project1 on main")

	// At this point:
	// - atlantisDir's HEAD includes old main + feature-pr
	// - atlantisDir's origin/main is stale (before the "update project1 on main" commit)
	// - repoDir's main has moved forward with a commit touching project1/**
	// - HasDiverged should fetch and detect this divergence

	// Copy atlantis workspace to data dir to test.
	runCmd(t, repoDir, "mkdir", "-p", "repos/0/")
	runCmd(t, repoDir, "cp", "-R", atlantisDir, "repos/0/default")

	logger := logging.NewNoopLogger(t)

	wd := &events.FileWorkspace{
		DataDir:             repoDir,
		CheckoutMerge:       true,
		CheckoutDepth:       50,
		GpgNoSigningEnabled: true,
	}

	pullRequest := models.PullRequest{
		BaseRepo:   models.Repo{CloneURL: repoDir},
		HeadBranch: "feature-pr",
		BaseBranch: "main",
		HeadCommit: prHeadCommit,
	}

	// Test 1: Pattern matching project1 should detect divergence.
	// Even though HEAD has a merge commit, origin/main has a new commit touching project1/**
	// that isn't in HEAD. The fetch should pick this up.
	hasDiverged, err := wd.HasDiverged(logger, repoDir+"/repos/0/default", ".", []string{"project1/**"}, pullRequest)
	assert.NoError(t, err)
	Equals(t, true, hasDiverged)

	// Test 2: Pattern matching project2 should NOT detect divergence.
	// Main has no new commits touching project2/**, so it hasn't diverged for this pattern.
	hasDiverged, err = wd.HasDiverged(logger, repoDir+"/repos/0/default", ".", []string{"project2/**"}, pullRequest)
	assert.NoError(t, err)
	Equals(t, false, hasDiverged)
}

// TestHasDiverged_PatternMatching tests that dockerignore-style patterns
// are correctly handled, including *.tf, **/*.tf, and exclusions.
// TestHasDiverged_ProjectInSubdirectory tests that when a project
// is in a subdirectory, the when_modified patterns are correctly adjusted to be
// relative to the repo root.
func TestHasDiverged_ProjectInSubdirectory(t *testing.T) {
	// Initialize the git repo.
	repoDir := initRepo(t)

	// Simulate first PR with changes to modules directory.
	runCmd(t, repoDir, "git", "checkout", "-b", "first-pr")
	runCmd(t, repoDir, "mkdir", "-p", "modules/database")
	runCmd(t, repoDir, "touch", "modules/database/main.tf")
	runCmd(t, repoDir, "git", "add", "modules/database/main.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "add database module")

	// Atlantis checkout first PR.
	firstPRDir := repoDir + "/first-pr"
	runCmd(t, repoDir, "mkdir", "-p", "first-pr")
	runCmd(t, firstPRDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
	runCmd(t, firstPRDir, "git", "remote", "add", "source", repoDir)
	runCmd(t, firstPRDir, "git", "fetch", "source", "+refs/heads/first-pr")
	runCmd(t, firstPRDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, firstPRDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, firstPRDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, firstPRDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

	// Simulate second PR with project in subdirectory.
	runCmd(t, repoDir, "git", "checkout", "main")
	runCmd(t, repoDir, "git", "checkout", "-b", "second-pr")
	runCmd(t, repoDir, "mkdir", "-p", "deployments/staging/app")
	runCmd(t, repoDir, "touch", "deployments/staging/app/main.tf")
	runCmd(t, repoDir, "git", "add", "deployments/staging/app/main.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "add staging app")
	secondHeadCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))

	// Atlantis checkout second PR.
	secondPRDir := repoDir + "/second-pr"
	runCmd(t, repoDir, "mkdir", "-p", "second-pr")
	runCmd(t, secondPRDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
	runCmd(t, secondPRDir, "git", "remote", "add", "source", repoDir)
	runCmd(t, secondPRDir, "git", "fetch", "source", "+refs/heads/second-pr")
	runCmd(t, secondPRDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, secondPRDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, secondPRDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, secondPRDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

	// Merge first PR to create divergence.
	runCmd(t, repoDir, "git", "checkout", "main")
	runCmd(t, repoDir, "git", "merge", "first-pr")

	// Copy the second-pr repo to our data dir which has diverged remote main.
	runCmd(t, repoDir, "mkdir", "-p", "repos/0/")
	runCmd(t, repoDir, "cp", "-R", secondPRDir, "repos/0/default")

	runCmd(t, repoDir+"/repos/0/default", "git", "remote", "update")

	logger := logging.NewNoopLogger(t)

	wd := &events.FileWorkspace{
		DataDir:             repoDir,
		CheckoutMerge:       true,
		CheckoutDepth:       50,
		GpgNoSigningEnabled: true,
	}

	pullRequest := models.PullRequest{
		BaseRepo:   models.Repo{CloneURL: repoDir},
		HeadBranch: "second-pr",
		BaseBranch: "main",
		HeadCommit: secondHeadCommit,
	}

	// Test 1: Project in subdirectory with pattern that references modules using relative path
	// The pattern "../../../modules/**/*.tf" is relative to the project directory "deployments/staging/app".
	// When adjusted, it should become "modules/**/*.tf" relative to repo root.
	projectPath := "deployments/staging/app"
	pattern := "../../../modules/**/*.tf" // 3 levels up from deployments/staging/app
	hasDiverged, err := wd.HasDiverged(logger, repoDir+"/repos/0/default", projectPath, []string{pattern}, pullRequest)
	assert.NoError(t, err)
	Equals(t, true, hasDiverged) // Should detect that modules/database/main.tf changed

	// Test 2: Pattern that matches files within the project directory itself
	projectPattern := "*.tf"
	hasDiverged, err = wd.HasDiverged(logger, repoDir+"/repos/0/default", projectPath, []string{projectPattern}, pullRequest)
	assert.NoError(t, err)
	Equals(t, false, hasDiverged) // No .tf files changed in the project directory in divergent commits

	// Test 3: Pattern at repo root should also work
	absolutePattern := "modules/**/*.tf"
	hasDiverged, err = wd.HasDiverged(logger, repoDir+"/repos/0/default", ".", []string{absolutePattern}, pullRequest)
	assert.NoError(t, err)
	Equals(t, true, hasDiverged)
}

// TestHasDiverged_DeepProjectPath tests that a project in a very deep
// subdirectory can reference files at the repo root or in other directories using
// relative paths with multiple "../" components.
func TestHasDiverged_DeepProjectPath(t *testing.T) {
	// Initialize the git repo.
	repoDir := initRepo(t)

	// Create a file in a config directory at the repo root.
	runCmd(t, repoDir, "git", "checkout", "-b", "first-pr")
	runCmd(t, repoDir, "mkdir", "-p", "config")
	runCmd(t, repoDir, "touch", "config/settings.yaml")
	runCmd(t, repoDir, "git", "add", "config/settings.yaml")
	runCmd(t, repoDir, "git", "commit", "-m", "add config file")

	// Atlantis checkout first PR.
	firstPRDir := repoDir + "/first-pr"
	runCmd(t, repoDir, "mkdir", "-p", "first-pr")
	runCmd(t, firstPRDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
	runCmd(t, firstPRDir, "git", "remote", "add", "source", repoDir)
	runCmd(t, firstPRDir, "git", "fetch", "source", "+refs/heads/first-pr")
	runCmd(t, firstPRDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, firstPRDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, firstPRDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, firstPRDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

	// Create second PR with a project deeply nested.
	runCmd(t, repoDir, "git", "checkout", "main")
	runCmd(t, repoDir, "git", "checkout", "-b", "second-pr")
	deepPath := "a/b/c/d/e/f/project"
	runCmd(t, repoDir, "mkdir", "-p", deepPath)
	runCmd(t, repoDir, "touch", deepPath+"/main.tf")
	runCmd(t, repoDir, "git", "add", deepPath+"/main.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "add deep project")
	secondHeadCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))

	// Atlantis checkout second PR.
	secondPRDir := repoDir + "/second-pr"
	runCmd(t, repoDir, "mkdir", "-p", "second-pr")
	runCmd(t, secondPRDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
	runCmd(t, secondPRDir, "git", "remote", "add", "source", repoDir)
	runCmd(t, secondPRDir, "git", "fetch", "source", "+refs/heads/second-pr")
	runCmd(t, secondPRDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, secondPRDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, secondPRDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, secondPRDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

	// Merge first PR to create divergence.
	runCmd(t, repoDir, "git", "checkout", "main")
	runCmd(t, repoDir, "git", "merge", "first-pr")

	// Copy the second-pr repo to our data dir which has diverged remote main.
	runCmd(t, repoDir, "mkdir", "-p", "repos/0/")
	runCmd(t, repoDir, "cp", "-R", secondPRDir, "repos/0/default")
	runCmd(t, repoDir+"/repos/0/default", "git", "remote", "update")

	logger := logging.NewNoopLogger(t)
	wd := &events.FileWorkspace{
		DataDir:             repoDir,
		CheckoutMerge:       true,
		CheckoutDepth:       50,
		GpgNoSigningEnabled: true,
	}

	pullRequest := models.PullRequest{
		BaseRepo:   models.Repo{CloneURL: repoDir},
		HeadBranch: "second-pr",
		BaseBranch: "main",
		HeadCommit: secondHeadCommit,
	}

	projectPath := deepPath

	whenModifiedPattern := "../../../../../../../config/**"
	hasDiverged, err := wd.HasDiverged(logger, repoDir+"/repos/0/default", projectPath, []string{whenModifiedPattern}, pullRequest)
	assert.NoError(t, err)
	Equals(t, true, hasDiverged) // Should detect that config/settings.yaml changed
}

func TestHasDiverged_PatternMatching(t *testing.T) {
	tests := []struct {
		name             string
		changedFiles     []string
		patterns         []string
		expectDivergence bool
	}{
		{
			name:             "simple wildcard *.tf matches root level",
			changedFiles:     []string{"main.tf"},
			patterns:         []string{"*.tf"},
			expectDivergence: true,
		},
		{
			name:             "simple wildcard *.tf does not match subdirectory",
			changedFiles:     []string{"project/main.tf"},
			patterns:         []string{"*.tf"},
			expectDivergence: false,
		},
		{
			name:             "recursive **/*.tf matches any level",
			changedFiles:     []string{"project/sub/main.tf"},
			patterns:         []string{"**/*.tf"},
			expectDivergence: true,
		},
		{
			name:             "directory pattern matches files inside",
			changedFiles:     []string{"project/main.tf"},
			patterns:         []string{"project/**"},
			expectDivergence: true,
		},
		{
			name:             "exclusion pattern",
			changedFiles:     []string{"project/excluded.tf"},
			patterns:         []string{"**/*.tf", "!project/excluded.tf"},
			expectDivergence: false,
		},
		{
			name:             "exclusion pattern with directory",
			changedFiles:     []string{"project/excluded/main.tf"},
			patterns:         []string{"**/*.tf", "!project/excluded/**"},
			expectDivergence: false,
		},
		{
			name:             "multiple patterns, one matches",
			changedFiles:     []string{"other/file.hcl"},
			patterns:         []string{"*.tf", "**/*.hcl"},
			expectDivergence: true,
		},
		{
			name:             "exact file match",
			changedFiles:     []string{"terragrunt.hcl"},
			patterns:         []string{"terragrunt.hcl"},
			expectDivergence: true,
		},
		{
			name:             "no pattern match",
			changedFiles:     []string{"README.md"},
			patterns:         []string{"**/*.tf", "**/*.hcl"},
			expectDivergence: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Initialize the git repo.
			repoDir := initRepo(t)

			// Create a PR branch.
			runCmd(t, repoDir, "git", "checkout", "-b", "pr-branch")
			runCmd(t, repoDir, "touch", "pr-file.txt")
			runCmd(t, repoDir, "git", "add", "pr-file.txt")
			runCmd(t, repoDir, "git", "commit", "-m", "pr change")
			prHeadCommit := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))

			// Atlantis checkout PR.
			prDir := repoDir + "/pr-workspace"
			runCmd(t, repoDir, "mkdir", "-p", "pr-workspace")
			runCmd(t, prDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
			runCmd(t, prDir, "git", "remote", "add", "head", repoDir)
			runCmd(t, prDir, "git", "fetch", "head", "+refs/heads/pr-branch:")
			runCmd(t, prDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
			runCmd(t, prDir, "git", "config", "--local", "user.name", "atlantisbot")
			runCmd(t, prDir, "git", "config", "--local", "commit.gpgsign", "false")
			runCmd(t, prDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

			// Now add changed files to main to create divergence.
			runCmd(t, repoDir, "git", "checkout", "main")
			for _, file := range tt.changedFiles {
				dir := filepath.Dir(file)
				if dir != "." {
					runCmd(t, repoDir, "mkdir", "-p", dir)
				}
				runCmd(t, repoDir, "touch", file)
				runCmd(t, repoDir, "git", "add", file)
			}
			runCmd(t, repoDir, "git", "commit", "-m", "add test files")

			// Copy to data dir for testing.
			runCmd(t, repoDir, "mkdir", "-p", "repos/0/")
			runCmd(t, repoDir, "cp", "-R", prDir, "repos/0/default")

			logger := logging.NewNoopLogger(t)
			wd := &events.FileWorkspace{
				DataDir:             repoDir,
				CheckoutMerge:       true,
				CheckoutDepth:       50,
				GpgNoSigningEnabled: true,
			}

			pullRequest := models.PullRequest{
				BaseRepo:   models.Repo{CloneURL: repoDir},
				HeadBranch: "pr-branch",
				BaseBranch: "main",
				HeadCommit: prHeadCommit,
			}

			hasDiverged, err := wd.HasDiverged(logger, repoDir+"/repos/0/default", ".", tt.patterns, pullRequest)
			assert.NoError(t, err)
			if hasDiverged != tt.expectDivergence {
				t.Errorf("expected divergence=%v, got=%v for patterns=%v and changedFiles=%v",
					tt.expectDivergence, hasDiverged, tt.patterns, tt.changedFiles)
			}
		})
	}
}

// TestHasDiverged_WithPatterns_FetchFails verifies that when autoplanWhenModified
// patterns are set, a "git fetch" failure inside the targeted divergence check
// (hasDivergedForPatterns) is propagated as a real error instead of being silently
// converted into an indistinguishable diverged=true result.
func TestHasDiverged_WithPatterns_FetchFails(t *testing.T) {
	repoDir := initRepo(t)

	// Create a PR branch with a PR-specific commit.
	runCmd(t, repoDir, "git", "checkout", "-b", "pr-branch")
	runCmd(t, repoDir, "touch", "pr-file.txt")
	runCmd(t, repoDir, "git", "add", "pr-file.txt")
	runCmd(t, repoDir, "git", "commit", "-m", "PR change")
	runCmd(t, repoDir, "git", "checkout", "main")

	// Build the Atlantis merge-checkout workspace: clone main, fetch the PR
	// branch, and merge — exactly what Atlantis does on first clone.
	workspaceDir := filepath.Join(repoDir, "repos", "0", "default")
	runCmd(t, repoDir, "mkdir", "-p", filepath.Join("repos", "0", "default"))
	runCmd(t, workspaceDir, "git", "clone", "--branch", "main", "--single-branch", repoDir, ".")
	runCmd(t, workspaceDir, "git", "remote", "add", "source", repoDir)
	runCmd(t, workspaceDir, "git", "fetch", "source", "+refs/heads/pr-branch")
	runCmd(t, workspaceDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, workspaceDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, workspaceDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, workspaceDir, "git", "merge", "-q", "--no-ff", "-m", "atlantis-merge", "FETCH_HEAD")

	// Break the origin remote so the "git fetch" inside getDivergedFiles fails.
	bogusRemote := filepath.Join(t.TempDir(), "does-not-exist")
	runCmd(t, workspaceDir, "git", "remote", "set-url", "origin", bogusRemote)

	wd := &events.FileWorkspace{
		DataDir:             repoDir,
		CheckoutMerge:       true,
		CheckoutDepth:       50,
		GpgNoSigningEnabled: true,
	}
	pullRequest := models.PullRequest{
		BaseRepo:   models.Repo{CloneURL: repoDir},
		HeadBranch: "pr-branch",
		BaseBranch: "main",
	}
	logger := logging.NewNoopLogger(t)
	patterns := []string{"*.tf"}

	hasDiverged, err := wd.HasDiverged(logger, workspaceDir, ".", patterns, pullRequest)
	ErrContains(t, "fetching repo", err)
	Assert(t, hasDiverged == true, "HasDiverged should assume divergence when the underlying fetch fails")

	hasDivergedFromPullHead, err := wd.HasDivergedFromPullHead(logger, workspaceDir, ".", patterns, pullRequest)
	ErrContains(t, "fetching repo", err)
	Assert(t, hasDivergedFromPullHead == true, "HasDivergedFromPullHead should assume divergence when the underlying fetch fails")
}

func initRepo(t *testing.T) string {
	repoDir := t.TempDir()
	runCmd(t, repoDir, "git", "init", "--initial-branch=main")
	runCmd(t, repoDir, "touch", ".gitkeep")
	runCmd(t, repoDir, "git", "add", ".gitkeep")
	runCmd(t, repoDir, "git", "config", "--local", "user.email", "atlantisbot@runatlantis.io")
	runCmd(t, repoDir, "git", "config", "--local", "user.name", "atlantisbot")
	runCmd(t, repoDir, "git", "config", "--local", "commit.gpgsign", "false")
	runCmd(t, repoDir, "git", "commit", "-m", "initial commit")
	runCmd(t, repoDir, "git", "branch", "branch")
	return repoDir
}

func TestFileWorkspace_DeleteRemovesOnlyManagedSubPaths(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	dataDir := t.TempDir()
	wd := &events.FileWorkspace{
		DataDir: dataDir,
	}
	repo := models.Repo{FullName: "owner/repo"}
	pull := models.PullRequest{
		Num:      1,
		BaseRepo: repo,
	}

	defaultWorkspaceDir := filepath.Join(dataDir, "repos", "owner", "repo", "1", "default")
	otherWorkspaceDir := filepath.Join(dataDir, "repos", "owner", "repo", "1", "other")
	otherPullDir := filepath.Join(dataDir, "repos", "owner", "repo", "2", "default")
	Ok(t, os.MkdirAll(defaultWorkspaceDir, 0700))
	Ok(t, os.MkdirAll(otherWorkspaceDir, 0700))
	Ok(t, os.MkdirAll(otherPullDir, 0700))

	Ok(t, wd.DeleteForWorkspace(logger, repo, pull, "default"))
	_, err := os.Stat(defaultWorkspaceDir)
	Assert(t, os.IsNotExist(err), "expected default workspace to be deleted")
	_, err = os.Stat(otherWorkspaceDir)
	Ok(t, err)
	_, err = os.Stat(otherPullDir)
	Ok(t, err)

	Ok(t, wd.Delete(logger, repo, pull))
	_, err = os.Stat(filepath.Join(dataDir, "repos", "owner", "repo", "1"))
	Assert(t, os.IsNotExist(err), "expected pull directory to be deleted")
	_, err = os.Stat(otherPullDir)
	Ok(t, err)
}

func TestFileWorkspace_DeleteRemovesSeparatePlanStorePaths(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	dataDir := t.TempDir()
	sharePlanDir := t.TempDir()
	fileWorkspace := &events.FileWorkspace{
		DataDir:           dataDir,
		LocalSharePlanDir: sharePlanDir,
	}
	repo := models.Repo{FullName: "owner/repo"}
	pull := models.PullRequest{
		Num:      1,
		BaseRepo: repo,
	}

	defaultWorkspaceDir := filepath.Join(dataDir, "repos", "owner", "repo", "1", "default")
	otherWorkspaceDir := filepath.Join(dataDir, "repos", "owner", "repo", "1", "other")
	otherPullWorkspaceDir := filepath.Join(dataDir, "repos", "owner", "repo", "2", "default")
	Ok(t, os.MkdirAll(defaultWorkspaceDir, 0700))
	Ok(t, os.MkdirAll(otherWorkspaceDir, 0700))
	Ok(t, os.MkdirAll(otherPullWorkspaceDir, 0700))

	defaultPlanFile := filepath.Join(sharePlanDir, "repos", "owner", "repo", "1", "default", "default.tfplan")
	otherPlanFile := filepath.Join(sharePlanDir, "repos", "owner", "repo", "1", "other", "default.tfplan")
	otherPullPlanFile := filepath.Join(sharePlanDir, "repos", "owner", "repo", "2", "default", "default.tfplan")
	createPlanFile(t, defaultPlanFile)
	createPlanFile(t, otherPlanFile)
	createPlanFile(t, otherPullPlanFile)

	Ok(t, fileWorkspace.DeleteForWorkspace(logger, repo, pull, "default"))
	assertPathMissing(t, defaultWorkspaceDir)
	assertPathMissing(t, defaultPlanFile)
	assertPathExists(t, otherWorkspaceDir)
	assertPathExists(t, otherPlanFile)
	assertPathExists(t, otherPullWorkspaceDir)
	assertPathExists(t, otherPullPlanFile)

	Ok(t, fileWorkspace.Delete(logger, repo, pull))
	assertPathMissing(t, filepath.Join(dataDir, "repos", "owner", "repo", "1"))
	assertPathMissing(t, filepath.Join(sharePlanDir, "repos", "owner", "repo", "1"))
	assertPathExists(t, otherPullWorkspaceDir)
	assertPathExists(t, otherPullPlanFile)
}

// Re-cloning over an existing checkout invalidates any plan made against it,
// so the separate plan store copy has to go too.
func TestClone_ForceCloneDeletesSeparatePlanWorkspaceWhenReplacingCheckout(t *testing.T) {
	repoDir := initRepo(t)
	dataDir := t.TempDir()
	sharePlanDir := t.TempDir()
	logger := logging.NewNoopLogger(t)

	repo := models.Repo{FullName: "owner/repo"}
	pull := models.PullRequest{
		Num:        1,
		BaseRepo:   repo,
		HeadBranch: "branch",
	}
	stalePlanFile := filepath.Join(sharePlanDir, "repos", "owner", "repo", "1", "default", "default.tfplan")
	createPlanFile(t, stalePlanFile)

	// A checkout that exists but isn't a usable git repo can't be reused, so
	// Clone falls through to forceClone.
	existingCloneDir := filepath.Join(dataDir, "repos", "owner", "repo", "1", "default")
	Ok(t, os.MkdirAll(existingCloneDir, 0700))

	fileWorkspace := &events.FileWorkspace{
		DataDir:                     dataDir,
		LocalSharePlanDir:           sharePlanDir,
		CheckoutMerge:               false,
		TestingOverrideHeadCloneURL: fmt.Sprintf("file://%s", repoDir),
		GpgNoSigningEnabled:         true,
	}

	cloneDir, err := fileWorkspace.Clone(logger, repo, pull, "default")
	Ok(t, err)
	assertPathExists(t, cloneDir)
	assertPathMissing(t, stalePlanFile)
}

// A missing checkout is the restart case: the plan store holds the only
// surviving copy of the plans, so cloning must not delete it. Staleness is
// caught later by the recorded pull status and plan hash checks.
func TestClone_ForceClonePreservesSeparatePlanWorkspaceWhenCheckoutMissing(t *testing.T) {
	repoDir := initRepo(t)
	dataDir := t.TempDir()
	sharePlanDir := t.TempDir()
	logger := logging.NewNoopLogger(t)

	repo := models.Repo{FullName: "owner/repo"}
	pull := models.PullRequest{
		Num:        1,
		BaseRepo:   repo,
		HeadBranch: "branch",
	}
	planFile := filepath.Join(sharePlanDir, "repos", "owner", "repo", "1", "default", "default.tfplan")
	createPlanFile(t, planFile)

	fileWorkspace := &events.FileWorkspace{
		DataDir:                     dataDir,
		LocalSharePlanDir:           sharePlanDir,
		CheckoutMerge:               false,
		TestingOverrideHeadCloneURL: fmt.Sprintf("file://%s", repoDir),
		GpgNoSigningEnabled:         true,
	}

	cloneDir, err := fileWorkspace.Clone(logger, repo, pull, "default")
	Ok(t, err)
	assertPathExists(t, cloneDir)
	assertPathExists(t, planFile)
}

func TestClone_UpdateDeletesSeparatePlanStoreStalePlans(t *testing.T) {
	repoDir := initRepo(t)
	dataDir := t.TempDir()
	sharePlanDir := t.TempDir()
	logger := logging.NewNoopLogger(t)

	repo := models.Repo{FullName: "owner/repo"}
	pull := models.PullRequest{
		Num:        1,
		BaseRepo:   repo,
		HeadBranch: "branch",
	}

	cloneDir := filepath.Join(dataDir, "repos", "owner", "repo", "1", "default")
	Ok(t, os.MkdirAll(filepath.Dir(cloneDir), 0700))
	runCmd(t, dataDir, "git", "clone", repoDir, cloneDir)

	runCmd(t, repoDir, "git", "checkout", "branch")
	runCmd(t, repoDir, "touch", "branch-file")
	runCmd(t, repoDir, "git", "add", "branch-file")
	runCmd(t, repoDir, "git", "commit", "-m", "branch file")
	pull.HeadCommit = strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))

	planWorkspaceDir := filepath.Join(sharePlanDir, "repos", "owner", "repo", "1", "default")
	workspacePlanFile := filepath.Join(planWorkspaceDir, "default.tfplan")
	projectPlanFile := filepath.Join(planWorkspaceDir, "project", "default.tfplan")
	terragruntPlanFile := filepath.Join(planWorkspaceDir, ".terragrunt-cache", "project", "default.tfplan")
	createPlanFile(t, workspacePlanFile)
	createPlanFile(t, projectPlanFile)
	createPlanFile(t, terragruntPlanFile)

	fileWorkspace := &events.FileWorkspace{
		DataDir:                     dataDir,
		LocalSharePlanDir:           sharePlanDir,
		CheckoutMerge:               false,
		TestingOverrideHeadCloneURL: fmt.Sprintf("file://%s", repoDir),
		GpgNoSigningEnabled:         true,
	}

	updatedCloneDir, err := fileWorkspace.Clone(logger, repo, pull, "default")
	Ok(t, err)
	Equals(t, cloneDir, updatedCloneDir)
	Equals(t, pull.HeadCommit, strings.TrimSpace(runCmd(t, cloneDir, "git", "rev-parse", "HEAD")))
	assertPathMissing(t, workspacePlanFile)
	assertPathMissing(t, projectPlanFile)
	assertPathExists(t, terragruntPlanFile)
}

func TestFileWorkspace_PathTraversal(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	dataDir := t.TempDir()

	wd := &events.FileWorkspace{
		DataDir:             dataDir,
		GpgNoSigningEnabled: true,
	}

	maliciousRepo := models.Repo{FullName: "../../../etc"}
	pull := models.PullRequest{
		Num:      1,
		BaseRepo: maliciousRepo,
	}

	t.Run("GetWorkingDir rejects traversal in repo name", func(t *testing.T) {
		_, err := wd.GetWorkingDir(maliciousRepo, pull, "default")
		Assert(t, err != nil, "expected error for path traversal in repo name")
		Assert(t, strings.Contains(err.Error(), "traversal"), "expected traversal error, got: %s", err)
	})

	t.Run("GetPullDir rejects traversal in repo name", func(t *testing.T) {
		_, err := wd.GetPullDir(maliciousRepo, pull)
		Assert(t, err != nil, "expected error for path traversal in repo name")
		Assert(t, strings.Contains(err.Error(), "traversal"), "expected traversal error, got: %s", err)
	})

	t.Run("Delete rejects traversal in repo name", func(t *testing.T) {
		err := wd.Delete(logger, maliciousRepo, pull)
		Assert(t, err != nil, "expected error for path traversal in repo name")
		Assert(t, strings.Contains(err.Error(), "traversal"), "expected traversal error, got: %s", err)
	})

	t.Run("DeleteForWorkspace rejects traversal in repo name", func(t *testing.T) {
		err := wd.DeleteForWorkspace(logger, maliciousRepo, pull, "default")
		Assert(t, err != nil, "expected error for path traversal in repo name")
		Assert(t, strings.Contains(err.Error(), "traversal"), "expected traversal error, got: %s", err)
	})

	t.Run("DeleteForWorkspace rejects traversal in workspace name", func(t *testing.T) {
		safeRepo := models.Repo{FullName: "owner/repo"}
		safePull := models.PullRequest{Num: 1, BaseRepo: safeRepo}
		err := wd.DeleteForWorkspace(logger, safeRepo, safePull, "../../etc")
		Assert(t, err != nil, "expected error for path traversal in workspace name")
		Assert(t, strings.Contains(err.Error(), "traversal"), "expected traversal error, got: %s", err)
	})

	t.Run("Clone rejects traversal in repo name", func(t *testing.T) {
		_, err := wd.Clone(logger, maliciousRepo, pull, "default")
		Assert(t, err != nil, "expected error for path traversal in repo name")
		Assert(t, strings.Contains(err.Error(), "traversal"), "expected traversal error, got: %s", err)
	})

	t.Run("DeletePlan rejects traversal in project path", func(t *testing.T) {
		safeRepo := models.Repo{FullName: "owner/repo"}
		safePull := models.PullRequest{Num: 1, BaseRepo: safeRepo}
		cloneDir := filepath.Join(dataDir, "repos", "owner", "repo", "1", "default")
		Ok(t, os.MkdirAll(cloneDir, 0700))

		err := wd.DeletePlan(logger, safeRepo, safePull, "default", "../../../../etc", "")
		Assert(t, err != nil, "expected error for path traversal in project path")
		Assert(t, strings.Contains(err.Error(), "traversal"), "expected traversal error, got: %s", err)
	})

	t.Run("MergeAgain rejects traversal in repo name", func(t *testing.T) {
		wdMerge := &events.FileWorkspace{
			DataDir:             dataDir,
			GpgNoSigningEnabled: true,
			CheckoutMerge:       true,
		}
		_, err := wdMerge.MergeAgain(logger, maliciousRepo, pull, "default")
		Assert(t, err != nil, "expected error for path traversal in repo name")
		Assert(t, strings.Contains(err.Error(), "traversal"), "expected traversal error, got: %s", err)
	})
}

func createPlanFile(t *testing.T, path string) {
	t.Helper()

	Ok(t, os.MkdirAll(filepath.Dir(path), 0700))
	Ok(t, os.WriteFile(path, []byte("plan"), 0600))
}

func assertPathExists(t *testing.T, path string) {
	t.Helper()

	_, err := os.Stat(path)
	Ok(t, err)
}

func assertPathMissing(t *testing.T, path string) {
	t.Helper()

	_, err := os.Stat(path)
	Assert(t, os.IsNotExist(err), "expected %q to be deleted, got %v", path, err)
}

func TestIgnorePlanFiles(t *testing.T) {
	cloneDir := t.TempDir()
	t.Setenv("GIT_TEMPLATE_DIR", t.TempDir())
	runCmd(t, cloneDir, "git", "init")
	_, err := os.Stat(filepath.Join(cloneDir, ".git", "info"))
	Assert(t, os.IsNotExist(err), "expected no .git/info with an empty template, got %v", err)

	ignorePlanFiles(t, cloneDir)

	contents, err := os.ReadFile(filepath.Join(cloneDir, ".git", "info", "exclude"))
	Ok(t, err)
	Equals(t, "*.tfplan\n", string(contents))

	ignorePlanFiles(t, cloneDir)

	contents, err = os.ReadFile(filepath.Join(cloneDir, ".git", "info", "exclude"))
	Ok(t, err)
	Equals(t, "*.tfplan\n", string(contents))
}

func ignorePlanFiles(t *testing.T, cloneDir string) {
	t.Helper()

	excludePath := filepath.Join(cloneDir, ".git", "info", "exclude")
	Ok(t, os.MkdirAll(filepath.Dir(excludePath), 0700))
	Ok(t, os.WriteFile(excludePath, []byte("*.tfplan\n"), 0600))
}
