// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package sqlstore

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"testing"
	"testing/fstest"
	"time"

	"github.com/runatlantis/atlantis/server/core/db"

	"github.com/google/uuid"
	"github.com/pressly/goose/v3"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	. "github.com/runatlantis/atlantis/testing"
)

func conformanceStore(t *testing.T) *Store {
	t.Helper()
	s, err := OpenServer(t.TempDir())
	Ok(t, err)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func claimPull() models.PullRequest {
	repo := models.Repo{FullName: "team/infra", Owner: "team", Name: "infra", CloneURL: "https://git.example:8443/gitlab/team/infra.git", VCSHost: models.VCSHost{Type: models.Gitlab, Hostname: "git.example"}}
	return models.PullRequest{Num: 17, BaseRepo: repo, HeadCommit: "revision", HeadBranch: "feature", BaseBranch: "main"}
}

func claimJob(p models.PullRequest, id string) models.Job {
	return models.Job{ID: id, Pull: p, Project: models.NewProject(p.BaseRepo.FullName, ".", ""), Workspace: "default", Command: "plan", State: "running", StartedAt: time.Now().UTC()}
}

// claimed acquires an execution claim for p under a fresh owner.
func claimed(t *testing.T, s *Store, p models.PullRequest) models.PullRequest {
	t.Helper()
	p.Execution = &models.Execution{ID: uuid.NewString()}
	p.BaseRepo.Execution = p.Execution
	Ok(t, s.AcquireClaim(p, p.ExecutionID(), "plan"))
	return p
}

// storedLock acquires a project lock and returns its stored row. Lock writes
// require an execution claim, so an unclaimed pull is claimed first.
func storedLock(t *testing.T, s *Store, p models.PullRequest, directory string) lock {
	t.Helper()
	if p.ExecutionID() == "" {
		p = claimed(t, s, p)
	}
	project := models.NewProject(p.BaseRepo.FullName, directory, "")
	acquired, _, err := s.TryLock(models.ProjectLock{Pull: p, Project: project, Workspace: "default", Time: time.Now().UTC()})
	Ok(t, err)
	Assert(t, acquired, "project lock unavailable")
	var row lock
	Ok(t, s.db.Where("project_id IN (?)", projectIDs(s.db, p.BaseRepo, project, "default")).Take(&row).Error)
	return row
}

func TestExecutionDatabaseConformance(t *testing.T) {
	t.Run("unfinished ownership blocks reuse", func(t *testing.T) {
		dir := t.TempDir()
		s, err := OpenServer(dir)
		Ok(t, err)
		t.Cleanup(func() { _ = s.Close() })
		p := claimPull()
		Ok(t, s.AcquireClaim(p, "owner-a", "plan"))
		p.Execution = &models.Execution{ID: "owner-a"}
		p.BaseRepo.Execution = p.Execution
		Assert(t, s.AcquireClaim(p, "owner-b", "plan") != nil, "duplicate claim acquired")
		j := claimJob(p, uuid.NewString())
		Ok(t, s.StartJob(j))
		projectLock := models.ProjectLock{Pull: p, Project: j.Project, Workspace: j.Workspace, Time: time.Now().UTC()}
		acquired, _, err := s.TryLock(projectLock)
		Ok(t, err)
		Assert(t, acquired, "project lock unavailable")
		Ok(t, s.Close())
		s, err = OpenServer(dir)
		Ok(t, err)
		Ok(t, s.MarkPreviousExecutionsUncertain())
		Assert(t, s.FinishJob(j.ID, j.Pull.ExecutionID(), "succeeded", "") != nil, "uncertain owner published completion")
		Assert(t, s.AcquireClaim(p, "owner-b", "plan") != nil, "unfinished work allowed takeover")
		locked, err := s.GetLockInRepo(p.BaseRepo, j.Project, j.Workspace)
		Ok(t, err)
		Assert(t, locked != nil, "startup removed user project lock")
	})
	t.Run("cancellation preserves active outcomes and blocks queued jobs", func(t *testing.T) {
		s := conformanceStore(t)
		p := claimPull()
		Ok(t, s.AcquireClaim(p, "owner", "plan"))
		p.Execution = &models.Execution{ID: "owner"}
		active := claimJob(p, uuid.NewString())
		Ok(t, s.StartJob(active))
		Ok(t, s.CancelPull(p))
		Assert(t, s.StartJob(claimJob(p, uuid.NewString())) != nil, "queued job started after cancellation")
		Assert(t, s.ReleaseClaim(p) != nil, "cancellation released unfinished work")
		Ok(t, s.CheckClaim(p))
		Ok(t, s.FinishJob(active.ID, active.Pull.ExecutionID(), "succeeded", ""))
		got, err := s.Job(active.ID)
		Ok(t, err)
		Equals(t, "succeeded", got.State)
		Ok(t, s.ReleaseClaim(p))
		Ok(t, s.AcquireClaim(p, "next-owner", "plan"))
		p.Execution = &models.Execution{ID: "next-owner"}
		cancelled, err := s.IsCancelled(p)
		Ok(t, err)
		Assert(t, !cancelled, "new execution inherited prior cancellation")
	})
	t.Run("job writes require live ownership", func(t *testing.T) {
		s := conformanceStore(t)
		p := claimPull()
		Assert(t, s.StartJob(claimJob(p, uuid.NewString())) != nil, "unclaimed job accepted")
		acquired, _, err := s.TryLock(models.ProjectLock{Pull: p, Project: models.NewProject(p.BaseRepo.FullName, ".", ""), Workspace: "default"})
		Assert(t, err != nil && !acquired, "unclaimed project lock accepted")
		_, err = s.UpdatePullWithResults(p, nil)
		Assert(t, err != nil, "unclaimed status write accepted")
		Ok(t, s.AcquireClaim(p, "owner", "plan"))
		p.Execution = &models.Execution{ID: "owner"}
		j := claimJob(p, uuid.NewString())
		Ok(t, s.StartJob(j))
		Ok(t, s.MarkUncertain(p))
		Assert(t, s.FinishJob(j.ID, j.Pull.ExecutionID(), "succeeded", "") != nil, "uncertain owner recorded completion")
		got, err := s.Job(j.ID)
		Ok(t, err)
		Equals(t, "running", got.State)
	})
	t.Run("pull identity and foreign keys", func(t *testing.T) {
		s := conformanceStore(t)
		p := claimPull()
		Ok(t, s.AcquireClaim(p, "owner", "plan"))
		p.Execution = &models.Execution{ID: "owner"}
		other := p
		other.BaseRepo.CloneURL = "https://other.example/gitlab/team/infra.git"
		Assert(t, s.CheckClaim(other) != nil, "claim crossed VCS instances")
		other = p
		other.Num++
		Assert(t, s.CheckClaim(other) != nil, "claim crossed pull requests")
		Assert(t, s.db.Exec("INSERT INTO projects(id,repository_id,directory,name,workspace) VALUES ('project','missing','.','','default')").Error != nil, "missing foreign key accepted")
		var claim executionClaim
		Ok(t, s.db.First(&claim).Error)
		var stored pull
		Ok(t, s.db.First(&stored).Error)
		Equals(t, stored.ID, claim.PullID)
		Ok(t, s.ReleaseClaim(p))
	})
}

func TestSchemaRejectsCrossPullRelationships(t *testing.T) {
	s := conformanceStore(t)
	p := claimed(t, s, claimPull())
	first := storedLock(t, s, p, ".")
	other := claimPull()
	other.BaseRepo.FullName = "team/other"
	other = claimed(t, s, other)
	second := storedLock(t, s, other, ".")
	Assert(t, s.db.Exec("UPDATE locks SET repository_id = ? WHERE project_id = ?", second.RepositoryID, first.ProjectID).Error != nil, "lock accepted another repository")
	Assert(t, s.db.Exec("UPDATE locks SET pull_id = ? WHERE project_id = ?", second.PullID, first.ProjectID).Error != nil, "lock accepted another repository's pull")
	Assert(t, s.db.Exec("UPDATE locks SET project_id = ? WHERE project_id = ?", second.ProjectID, first.ProjectID).Error != nil, "lock accepted another repository's project")
	Assert(t, s.db.Exec("UPDATE pulls SET repository_id = ? WHERE id = ?", "missing", first.PullID).Error != nil, "pull accepted a missing repository")

	j := claimJob(p, uuid.NewString())
	Ok(t, s.StartJob(j))
	var firstJob job
	Ok(t, s.db.Where("id = ?", j.ID).Take(&firstJob).Error)
	otherJob := claimJob(other, uuid.NewString())
	Ok(t, s.StartJob(otherJob))
	var secondJob job
	Ok(t, s.db.Where("id = ?", otherJob.ID).Take(&secondJob).Error)
	Assert(t, s.db.Exec("UPDATE jobs SET repository_id = ? WHERE id = ?", secondJob.RepositoryID, firstJob.ID).Error != nil, "job accepted another repository")
	Assert(t, s.db.Exec("UPDATE execution_claims SET pull_id = ? WHERE pull_id = ?", "missing", firstJob.PullID).Error != nil, "claim accepted a missing pull")
	Assert(t, s.db.Exec("UPDATE jobs SET pull_id = ? WHERE id = ?", secondJob.PullID, firstJob.ID).Error != nil, "job accepted another repository's pull")
	Assert(t, s.FinishJob(firstJob.ID, firstJob.ExecutionID, "running", "") != nil, "running accepted as a terminal state")
	Assert(t, s.FinishJob(firstJob.ID, firstJob.ExecutionID, "typo", "") != nil, "unknown terminal state accepted")
}

func TestPortableSchemaConformance(t *testing.T) {
	t.Run("stable UUID relationships", func(t *testing.T) {
		s := conformanceStore(t)
		p := claimed(t, s, claimPull())
		first := storedLock(t, s, p, ".")
		Ok(t, s.StartJob(claimJob(p, uuid.NewString())))
		_, err := s.UpdatePullWithResults(p, []command.ProjectResult{{RepoRelDir: ".", Workspace: "default"}})
		Ok(t, err)
		for _, table := range []string{"vcs_instances", "repositories", "pulls", "projects"} {
			var ids []string
			Ok(t, s.db.Table(table).Pluck("id", &ids).Error)
			Equals(t, 1, len(ids))
			_, err := uuid.Parse(ids[0])
			Ok(t, err)
		}
		other := claimPull()
		other.BaseRepo.FullName = "team/other"
		second := storedLock(t, s, other, "other")
		Assert(t, s.db.Exec("INSERT INTO locks(project_id,repository_id,pull_id,revision,username,created_at) VALUES (?,?,?,?,?,?)", uuid.NewString(), second.RepositoryID, first.PullID, "revision", "user", time.Now().UTC()).Error != nil, "cross-repository foreign key accepted")
	})
	t.Run("UTC timestamps and nullable completion", func(t *testing.T) {
		s := conformanceStore(t)
		previousLocation := time.Local
		time.Local = time.FixedZone("local-test", -7*60*60)
		t.Cleanup(func() { time.Local = previousLocation })
		p := claimed(t, s, claimPull())
		at := time.Date(2026, 11, 5, 12, 30, 0, 123456789, time.FixedZone("offset", -7*60*60))
		j := claimJob(p, uuid.NewString())
		j.StartedAt = at
		Ok(t, s.StartJob(j))
		got, err := s.Job(j.ID)
		Ok(t, err)
		Assert(t, got.StartedAt.Equal(at.Truncate(time.Microsecond)), "job timestamp changed instant")
		Assert(t, got.FinishedAt == nil, "unfinished job has a completion timestamp")
		var started int64
		Ok(t, s.db.Model(&job{}).Where("id = ? AND started_at = ?", j.ID, at.UTC().Truncate(time.Microsecond)).Count(&started).Error)
		Equals(t, int64(1), started)
		Ok(t, s.FinishJob(j.ID, j.Pull.ExecutionID(), "succeeded", ""))
		got, err = s.Job(j.ID)
		Ok(t, err)
		Assert(t, got.FinishedAt != nil && time.Since(*got.FinishedAt).Abs() < time.Minute, "completion timestamp changed instant")
		project := models.NewProject(p.BaseRepo.FullName, ".", "")
		acquired, _, err := s.TryLock(models.ProjectLock{Pull: p, Project: project, Workspace: "default", Time: at})
		Ok(t, err)
		Assert(t, acquired, "project lock unavailable")
		stored, err := s.GetLockInRepo(p.BaseRepo, project, "default")
		Ok(t, err)
		Assert(t, stored.Time.Equal(at.Truncate(time.Microsecond)), "lock timestamp changed instant")
		var matching int64
		Ok(t, s.db.Model(&lock{}).Where("created_at = ?", at.UTC().Truncate(time.Microsecond)).Count(&matching).Error)
		Equals(t, int64(1), matching)
	})
	t.Run("lock listing follows creation time", func(t *testing.T) {
		s := conformanceStore(t)
		p := claimed(t, s, claimPull())
		at := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
		for i, directory := range []string{"second", "first"} {
			lock := models.ProjectLock{Pull: p, Project: models.NewProject(p.BaseRepo.FullName, directory, ""), Workspace: "default", Time: at.Add(-time.Duration(i) * time.Hour)}
			acquired, _, err := s.TryLock(lock)
			Ok(t, err)
			Assert(t, acquired, "project lock unavailable")
		}
		locks, err := s.List()
		Ok(t, err)
		Equals(t, 2, len(locks))
		Equals(t, "first", locks[0].Project.Path)
		Equals(t, "second", locks[1].Project.Path)
	})
	t.Run("booleans", func(t *testing.T) {
		s := conformanceStore(t)
		p := claimed(t, s, claimPull())
		j := claimJob(p, uuid.NewString())
		j.Private = true
		Ok(t, s.StartJob(j))
		got, err := s.Job(j.ID)
		Ok(t, err)
		Assert(t, got.Private, "boolean true did not round trip")
		Ok(t, s.CancelPull(p))
		cancelled, err := s.IsCancelled(p)
		Ok(t, err)
		Assert(t, cancelled, "cancellation did not round trip")
	})
}

func TestSchemaConstraintsAndAtomicStatus(t *testing.T) {
	s, err := OpenServer(t.TempDir())
	Ok(t, err)
	defer s.Close()
	p := models.PullRequest{Num: 1, HeadCommit: "first", BaseBranch: "main", BaseRepo: models.Repo{FullName: "owner/repo", VCSHost: models.VCSHost{Hostname: "git.example"}}}
	p.Execution = &models.Execution{ID: "schema-test"}
	Ok(t, s.AcquireClaim(p, p.ExecutionID(), "plan"))
	result := command.ProjectResult{RepoRelDir: ".", Workspace: "default", ProjectName: "first"}
	_, err = s.UpdatePullWithResults(p, []command.ProjectResult{result})
	Ok(t, err)
	for _, table := range []string{"vcs_instances", "repositories", "pulls", "projects", "pull_statuses", "project_statuses"} {
		var n int64
		Ok(t, s.db.Table(table).Count(&n).Error)
		Equals(t, int64(1), n)
	}
	Assert(t, s.db.Exec("INSERT INTO projects(id, repository_id, directory, name, workspace) VALUES ('project', 'missing', '.', '', 'default')").Error != nil, "foreign keys not enforced")
	Ok(t, s.db.Exec("CREATE TRIGGER reject_status BEFORE INSERT ON project_statuses BEGIN SELECT RAISE(ABORT, 'injected failure'); END").Error)
	p.HeadCommit = "second"
	result.ProjectName = "second"
	_, err = s.UpdatePullWithResults(p, []command.ProjectResult{result})
	Assert(t, err != nil, "injected failure ignored")
	got, err := s.GetPullStatus(p)
	Ok(t, err)
	Equals(t, "first", got.Pull.HeadCommit)
	Equals(t, "first", got.Projects[0].ProjectName)
	var stored pull
	Ok(t, s.db.First(&stored).Error)
	Equals(t, "first", stored.HeadCommit)
	var count int64
	Ok(t, s.db.Model(&project{}).Count(&count).Error)
	Equals(t, int64(1), count)
}

func TestNewerSchemaRejected(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenServer(dir)
	Ok(t, err)
	Ok(t, s.db.Exec("INSERT INTO goose_db_version(version_id, is_applied) VALUES (999, 1)").Error)
	Ok(t, s.Close())
	_, err = OpenServer(dir)
	Assert(t, err != nil, "accepted unsupported schema")
}

func TestVersionedMigrationPreservesRows(t *testing.T) {
	store, err := OpenServer(t.TempDir())
	Ok(t, err)
	defer store.Close()
	Ok(t, store.db.Exec("INSERT INTO command_locks(command, unix_time) VALUES (?, ?)", int(command.Apply), 123).Error)
	files := fstest.MapFS{}
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	Ok(t, err)
	for _, entry := range entries {
		data, err := migrationFiles.ReadFile("migrations/" + entry.Name())
		Ok(t, err)
		files[entry.Name()] = &fstest.MapFile{Data: data}
	}
	files[fmt.Sprintf("%05d_test.sql", len(entries)+1)] = &fstest.MapFile{Data: []byte("-- +goose Up\nALTER TABLE command_locks ADD COLUMN note TEXT NOT NULL DEFAULT '';\n")}

	provider, err := goose.NewProvider(goose.DialectSQLite3, store.conn, files)
	Ok(t, err)
	applied, err := provider.Up(context.Background())
	Ok(t, err)
	Equals(t, 1, len(applied))
	lock, err := store.CheckCommandLock(command.Apply)
	Ok(t, err)
	Equals(t, int64(123), lock.LockMetadata.UnixTime)
	var note string
	Ok(t, store.db.Raw("SELECT note FROM command_locks WHERE command = ?", int(command.Apply)).Scan(&note).Error)
	Equals(t, "", note)
}

func TestSyntheticCollisionDoesNotOverwriteHistory(t *testing.T) {
	for _, state := range []string{"active", "uncertain", "released"} {
		t.Run(state, func(t *testing.T) {
			s := conformanceStore(t)
			p := claimPull()
			p.Num = -17
			p.Execution = &models.Execution{ID: "first"}
			Ok(t, s.AcquireClaim(p, "first", "plan"))
			switch state {
			case "uncertain":
				Ok(t, s.MarkUncertain(p))
			case "released":
				Ok(t, s.ReleaseClaim(p))
			}
			other := p
			other.HeadCommit = "replacement"
			other.Execution = &models.Execution{ID: "next"}
			Assert(t, errors.Is(s.AcquireClaim(other, "next", "plan"), db.ErrSyntheticPullCollision), "historical API identity was reused")
			var stored pull
			Ok(t, s.db.First(&stored).Error)
			Equals(t, p.HeadCommit, stored.HeadCommit)
			var count int64
			Ok(t, s.db.Table("pulls").Count(&count).Error)
			Equals(t, int64(1), count)
		})
	}
}

func TestCompletionWriteFailureRetainsProjectReservation(t *testing.T) {
	s := conformanceStore(t)
	p := claimPull()
	p.Execution = &models.Execution{ID: "apply-owner"}
	Ok(t, s.AcquireClaim(p, p.ExecutionID(), "plan"))
	j := claimJob(p, uuid.NewString())
	j.Command = "apply"
	Ok(t, s.StartJob(j))
	acquired, _, err := s.TryLock(models.ProjectLock{Pull: p, Project: j.Project, Workspace: j.Workspace})
	Ok(t, err)
	Assert(t, acquired, "apply reservation missing")
	Ok(t, s.db.Exec("CREATE TRIGGER reject_completion BEFORE UPDATE OF state ON jobs BEGIN SELECT RAISE(ABORT, 'database completion unavailable'); END").Error)
	Assert(t, s.FinishJob(j.ID, j.Pull.ExecutionID(), "succeeded", "") != nil, "completion failure was ignored")
	Assert(t, s.ReleaseClaim(p) != nil, "unknown outcome released its claim")
	Ok(t, s.MarkUncertain(p))
	other := p
	other.Num++
	other.Execution = &models.Execution{ID: "other-pr"}
	Ok(t, s.AcquireClaim(other, other.ExecutionID(), "plan"))
	acquired, _, err = s.TryLock(models.ProjectLock{Pull: other, Project: j.Project, Workspace: j.Workspace})
	Ok(t, err)
	Assert(t, !acquired, "another PR applied while the prior outcome was uncertain")
}

func TestUnlockRecoveryRequiresStoppedAttestation(t *testing.T) {
	s := conformanceStore(t)
	p := claimPull()
	p.Execution = &models.Execution{ID: "crashed"}
	Ok(t, s.AcquireClaim(p, "crashed", "plan"))
	finished := claimJob(p, "completed-plan")
	Ok(t, s.StartJob(finished))
	Ok(t, s.FinishJob(finished.ID, p.ExecutionID(), "succeeded", ""))
	j := claimJob(p, "interrupted-apply")
	Ok(t, s.StartJob(j))
	lock := models.ProjectLock{Pull: p, Project: j.Project, Workspace: j.Workspace}
	acquired, _, err := s.TryLock(lock)
	Ok(t, err)
	Assert(t, acquired, "reservation missing")
	ErrContains(t, "execution is active", s.AcquireUnlockClaim(p, "recovery", "operator", true))
	Ok(t, s.MarkUncertain(p))
	ErrContains(t, "--confirm-stopped", s.AcquireUnlockClaim(p, "recovery", "operator", false))
	var old job
	Ok(t, s.db.Where("id = ?", j.ID).Take(&old).Error)
	Equals(t, "running", old.State)
	Ok(t, s.AcquireUnlockClaim(p, "recovery", "operator", true))
	p.Execution = &models.Execution{ID: "recovery"}
	p.BaseRepo.Execution = p.Execution
	Ok(t, s.CheckClaim(p))
	Ok(t, s.db.Where("id = ?", j.ID).Take(&old).Error)
	Equals(t, "interrupted", old.State)
	Assert(t, old.FinishedAt != nil, "interrupted job lacks completion time")
	completed, err := s.Job(finished.ID)
	Ok(t, err)
	Equals(t, "succeeded", completed.State)
	var claim executionClaim
	Ok(t, s.db.First(&claim).Error)
	Equals(t, "recovery", claim.ExecutionID)
	Equals(t, "unlock", claim.CommandName)
	reservation, err := s.GetLockInRepo(p.BaseRepo, j.Project, j.Workspace)
	Ok(t, err)
	Assert(t, reservation != nil, "reconciliation released reservation before unlock")
	_, err = s.UnlockByPullInRepo(p.BaseRepo, p.Num)
	Ok(t, err)
	Ok(t, s.ReleaseClaim(p))
	Ok(t, s.AcquireClaim(p, "fresh-plan", "plan"))
}

func TestFailedRecoveryIsAtomic(t *testing.T) {
	s := conformanceStore(t)
	p := claimPull()
	p.Execution = &models.Execution{ID: "crashed"}
	Ok(t, s.AcquireClaim(p, "crashed", "plan"))
	j := claimJob(p, uuid.NewString())
	Ok(t, s.StartJob(j))
	Ok(t, s.MarkUncertain(p))
	Ok(t, s.db.Exec("CREATE TRIGGER reject_recovery BEFORE UPDATE OF execution_id ON execution_claims BEGIN SELECT RAISE(ABORT, 'claim update unavailable'); END").Error)
	Assert(t, s.AcquireUnlockClaim(p, "recovery", "operator", true) != nil, "failed claim update accepted")
	var existing executionClaim
	Ok(t, s.db.First(&existing).Error)
	Equals(t, "crashed", existing.ExecutionID)
	Equals(t, "uncertain", existing.State)
	var stored job
	Ok(t, s.db.Where("id = ?", j.ID).Take(&stored).Error)
	Equals(t, "running", stored.State)
}

func TestAPIRecoveryRetriesByOriginalInvocation(t *testing.T) {
	s := conformanceStore(t)
	p := claimPull()
	p.Num = -7
	p.Execution = &models.Execution{ID: "original"}
	Ok(t, s.AcquireClaim(p, "original", "plan"))
	first, second := claimJob(p, uuid.NewString()), claimJob(p, uuid.NewString())
	Ok(t, s.StartJob(first))
	Ok(t, s.StartJob(second))
	_, err := s.AcquireAPIJobUnlock(first.ID, "r1", "api-token", true)
	ErrContains(t, "active", err)
	Ok(t, s.MarkUncertain(p))
	recovered, err := s.AcquireAPIJobUnlock(first.ID, "r1", "api-token", true)
	Ok(t, err)
	Ok(t, s.MarkUncertain(recovered))
	recovered, err = s.AcquireAPIJobUnlock(second.ID, "r2", "api-token", true)
	Ok(t, err)
	Ok(t, s.ReleaseClaim(recovered))
	recovered, err = s.AcquireAPIJobUnlock(first.ID, "r3", "api-token", true)
	Ok(t, err)
	Ok(t, s.ReleaseClaim(recovered))
	for _, original := range []models.Job{first, second} {
		stored, err := s.Job(original.ID)
		Ok(t, err)
		Equals(t, "interrupted", stored.State)
	}
}

// A refused claim names the holder's command and commit, and says when the
// holder needs stopped-work recovery instead of a wait.
func TestBusyClaimNamesHolder(t *testing.T) {
	s := conformanceStore(t)
	p := claimPull()
	p.HeadCommit = "0123456789abcdef"
	holder := claimed(t, s, p)

	err := s.AcquireClaim(p, "second", "apply")
	var busy *db.ExecutionBusyError
	Assert(t, errors.As(err, &busy), "got %v", err)
	Assert(t, errors.Is(err, db.ErrExecutionBusy), "busy error does not match ErrExecutionBusy")
	Equals(t, "cannot run \"apply\": pull request 17 is currently locked by \"plan\" for commit 0123456.\nWait until the previous command is complete and try again", err.Error())

	Ok(t, s.MarkUncertain(holder))
	ErrContains(t, "did not finish cleanly", s.AcquireClaim(p, "third", "apply"))
	ErrContains(t, "atlantis unlock --confirm-stopped", s.AcquireClaim(p, "third", "apply"))
}

func TestClosePendingClearsAfterCleanupAttempt(t *testing.T) {
	s := conformanceStore(t)
	active := claimed(t, s, claimPull())

	closing := claimPull()
	closing.Execution = &models.Execution{ID: "close"}
	Assert(t, errors.Is(s.AcquireCloseClaim(closing, "close"), db.ErrExecutionBusy), "claim was not busy")

	// The busy holder's release must hand it the cleanup without freeing the claim.
	Equals(t, db.ErrClosePending, s.ReleaseClaim(active))
	Ok(t, s.CheckClaim(active))

	// The attempt clears the flag and frees the claim, so a later command's
	// release does not run the old close.
	Ok(t, s.FinishCloseCleanup(active))
	ErrContains(t, "claim is missing", s.CheckClaim(active))
	Ok(t, s.ReleaseClaim(claimed(t, s, claimPull())))
}

func TestCloseClaimWithoutContentionRunsCleanupAtRelease(t *testing.T) {
	s := conformanceStore(t)
	p := claimPull()
	p.Execution = &models.Execution{ID: "close"}
	p.BaseRepo.Execution = p.Execution
	Ok(t, s.AcquireCloseClaim(p, "close"))
	Equals(t, db.ErrClosePending, s.ReleaseClaim(p))
	Ok(t, s.FinishCloseCleanup(p))
	ErrContains(t, "claim is missing", s.CheckClaim(p))
}

func TestOpenPullJobsListsVisibleJobsAndHooks(t *testing.T) {
	store := conformanceStore(t)
	open := claimed(t, store, claimPull())
	plan := claimJob(open, uuid.NewString())
	hook := claimJob(open, uuid.NewString())
	hook.Kind = models.WorkflowHookJob
	hook.Steps = "Publish plan summary"
	private := claimJob(open, uuid.NewString())
	private.Private = true

	closed := claimPull()
	closed.Num++
	closed = claimed(t, store, closed)
	closedJob := claimJob(closed, uuid.NewString())
	for _, job := range []models.Job{plan, hook, private, closedJob} {
		Ok(t, store.StartJob(job))
		Ok(t, store.FinishJob(job.ID, job.Pull.ExecutionID(), "succeeded", ""))
	}
	Ok(t, store.FinishCloseCleanup(closed))
	Ok(t, store.AcquireClaim(closed, closed.ExecutionID(), "unlock"))
	Ok(t, store.ReleaseClaim(closed))

	rows, err := store.OpenPullJobs()
	Ok(t, err)
	byID := make(map[string]models.JobSummary, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}
	Equals(t, 2, len(byID))
	Equals(t, open.Num, byID[plan.ID].PullNumber)
	Equals(t, open.BaseRepo.FullName, byID[plan.ID].RepoFullName)
	Equals(t, plan.Workspace, byID[plan.ID].Workspace)
	Equals(t, open.Num, byID[hook.ID].PullNumber)
	Equals(t, "", byID[hook.ID].Path)
	Equals(t, hook.Steps, byID[hook.ID].Description)
	history, err := store.Job(closedJob.ID)
	Ok(t, err)
	Assert(t, history != nil, "closed PR job should still be available by ID")

	// A new command on the closed PR lists its jobs again.
	_ = claimed(t, store, closed)
	rows, err = store.OpenPullJobs()
	Ok(t, err)
	Equals(t, 3, len(rows))
}

func TestWorkflowHooksHaveNoProject(t *testing.T) {
	s := conformanceStore(t)
	p := claimed(t, s, claimPull())
	hook := claimJob(p, uuid.NewString())
	hook.Kind, hook.Command = models.WorkflowHookJob, "pre_workflow_hook"
	Ok(t, s.StartJob(hook))
	var count int64
	Ok(t, s.db.Model(&project{}).Count(&count).Error)
	Equals(t, int64(0), count)
	stored, err := s.Job(hook.ID)
	Ok(t, err)
	Equals(t, models.Project{}, stored.Project)
	Equals(t, "", stored.Workspace)
	command := claimJob(p, uuid.NewString())
	Ok(t, s.StartJob(command))
	var row job
	Ok(t, s.db.Where("id = ?", command.ID).Take(&row).Error)
	Assert(t, row.ProjectID != nil, "project command lost its project")
	ErrContains(t, "CHECK constraint failed", s.db.Exec("UPDATE jobs SET project_id=NULL WHERE id=?", command.ID).Error)
	ErrContains(t, "CHECK constraint failed", s.db.Exec("UPDATE jobs SET project_id=? WHERE id=?", *row.ProjectID, hook.ID).Error)
	Ok(t, s.FinishJob(hook.ID, p.ExecutionID(), "succeeded", ""))
}
