// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package sqlstore

import (
	"context"
	"io/fs"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/pressly/goose/v3"
	"github.com/runatlantis/atlantis/server/events/models"
	. "github.com/runatlantis/atlantis/testing"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// databaseAt creates the SQLite file in dir at an earlier schema version, as an
// older release would have left it, and runs fill against it before closing.
func databaseAt(t *testing.T, dir string, version int64, fill func(*gorm.DB)) {
	t.Helper()
	u := url.URL{Scheme: "file", Path: filepath.Join(dir, "atlantis.sqlite")}
	u.RawQuery = url.Values{"_pragma": {"foreign_keys(1)"}}.Encode()
	orm, err := gorm.Open(sqlite.Open(u.String()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	Ok(t, err)
	conn, err := orm.DB()
	Ok(t, err)
	defer conn.Close()
	conn.SetMaxOpenConns(1)
	files, err := fs.Sub(migrationFiles, "migrations")
	Ok(t, err)
	provider, err := goose.NewProvider(goose.DialectSQLite3, conn, files)
	Ok(t, err)
	_, err = provider.UpTo(context.Background(), version)
	Ok(t, err)
	current, err := provider.GetDBVersion(context.Background())
	Ok(t, err)
	Equals(t, version, current)
	fill(orm)
}

// upgradePull is the pull every upgrade test writes with the older schema.
func upgradePull() models.PullRequest {
	p := claimPull()
	p.URL, p.Author = "https://git.example/team/infra/-/merge_requests/17", "author"
	return p
}

// writeLocksAndStatus inserts the rows version 1 stores for a locked project
// with a plan status: identity rows, a project lock, pull and project status,
// and a global command lock.
func writeLocksAndStatus(t *testing.T, db *gorm.DB, p models.PullRequest, lockedAt time.Time) {
	t.Helper()
	i := p.BaseRepo.StorageIdentity()
	Ok(t, db.Exec("INSERT INTO vcs_instances(id, host, port, base_path, provider) VALUES ('instance', ?, ?, ?, ?)", i.Host, i.Port, i.BasePath, p.BaseRepo.VCSHost.Type).Error)
	Ok(t, db.Exec("INSERT INTO repositories(id, instance_id, full_name, clone_url) VALUES ('repository', 'instance', ?, ?)", p.BaseRepo.FullName, p.BaseRepo.CloneURL).Error)
	Ok(t, db.Exec("INSERT INTO pulls(id, repository_id, number, head_commit, url, head_branch, base_branch, author, state) VALUES ('pull', 'repository', ?, ?, ?, ?, ?, ?, ?)",
		p.Num, p.HeadCommit, p.URL, p.HeadBranch, p.BaseBranch, p.Author, models.OpenPullState).Error)
	Ok(t, db.Exec("INSERT INTO projects(id, repository_id, directory, name, workspace) VALUES ('project', 'repository', '.', '', 'default')").Error)
	Ok(t, db.Exec("INSERT INTO locks(project_id, repository_id, pull_id, revision, username, teams, created_at) VALUES ('project', 'repository', 'pull', ?, 'locker', '[\"admins\"]', ?)", p.HeadCommit, databaseTime(lockedAt)).Error)
	Ok(t, db.Exec("INSERT INTO pull_statuses(pull_id, revision, base_branch) VALUES ('pull', ?, ?)", p.HeadCommit, p.BaseBranch).Error)
	Ok(t, db.Exec("INSERT INTO project_statuses(pull_id, project_id, repository_id, position, status, policies, plan_hash) VALUES ('pull', 'project', 'repository', 0, ?, 'null', 'hash')", models.PlannedPlanStatus).Error)
	Ok(t, db.Exec("INSERT INTO command_locks(command, unix_time) VALUES (1, 123)").Error)
}

func TestUpgradeFromLocksAndStatus(t *testing.T) {
	dir := t.TempDir()
	p := upgradePull()
	lockedAt := time.Date(2026, 1, 2, 3, 4, 5, 6000, time.UTC)
	databaseAt(t, dir, 1, func(db *gorm.DB) { writeLocksAndStatus(t, db, p, lockedAt) })

	s, err := OpenServer(dir)
	Ok(t, err)
	defer s.Close()

	locks, err := s.List()
	Ok(t, err)
	Equals(t, 1, len(locks))
	Equals(t, p.Num, locks[0].Pull.Num)
	Equals(t, models.User{Username: "locker", Teams: []string{"admins"}}, locks[0].User)
	Assert(t, locks[0].Time.Equal(lockedAt), "lock time changed to %s", locks[0].Time)
	status, err := s.GetPullStatus(p)
	Ok(t, err)
	Equals(t, 1, len(status.Projects))
	Equals(t, models.PlannedPlanStatus, status.Projects[0].Status)
	Equals(t, "hash", status.Projects[0].PlanHash)

	cancelled, err := s.IsCancelled(p)
	Ok(t, err)
	Assert(t, !cancelled, "existing pull is marked cancelled")
	p = claimed(t, s, p)
	j := claimJob(p, "job")
	Ok(t, s.StartJob(j))
	Ok(t, s.FinishJob(j.ID, j.Pull.ExecutionID(), "succeeded", ""))
	ErrContains(t, "CHECK constraint failed", s.db.Exec("UPDATE jobs SET project_id = NULL WHERE id = 'job'").Error)
	ErrContains(t, "CHECK constraint failed", s.db.Exec("UPDATE jobs SET kind = 'other' WHERE id = 'job'").Error)
	Ok(t, s.ReleaseClaim(p))
	p.Execution = &models.Execution{ID: "next"}
	p.BaseRepo.Execution = p.Execution
	Ok(t, s.AcquireClaim(p, p.ExecutionID(), "plan"))
	released, err := s.UnlockByPullInRepo(p.BaseRepo, p.Num)
	Ok(t, err)
	Equals(t, 1, len(released))
	Ok(t, s.DeletePullStatus(p))
	Ok(t, s.ReleaseClaim(p))
}

// A job recorded before version 4 has no journal. It reads as a job without
// output, and jobs started after the upgrade journal theirs. Saved plans survive,
// and PRs that were already closed stay off the home page.
func TestUpgradeFromPlanArtifacts(t *testing.T) {
	dir := t.TempDir()
	p := upgradePull()
	startedAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	databaseAt(t, dir, 3, func(db *gorm.DB) {
		writeLocksAndStatus(t, db, p, startedAt)
		Ok(t, db.Exec(`INSERT INTO jobs(id, repository_id, pull_id, project_id, command, sub_command, arguments, steps, issuer, trigger, revision, state, error, private, started_at, finished_at, execution_id)
			VALUES ('old-plan', 'repository', 'pull', 'project', 'plan', '', '[]', '[]', 'alice', 'comment', ?, 'succeeded', '', FALSE, ?, ?, 'old-execution')`, p.HeadCommit, databaseTime(startedAt), databaseTime(startedAt)).Error)
		Ok(t, db.Exec(`INSERT INTO plan_artifacts(pull_id, project_id, repository_id, revision, base_branch, base_commit, built_in_plan, plan_hash, job_id, archive_hash, content)
			VALUES ('pull', 'project', 'repository', ?, ?, '', TRUE, 'hash', 'old-plan', 'archive', ?)`, p.HeadCommit, p.BaseBranch, []byte("plan")).Error)
		Ok(t, db.Exec(`INSERT INTO pulls(id, repository_id, number, head_commit, url, head_branch, base_branch, author, state)
			VALUES ('closed', 'repository', 18, 'head', '', '', '', '', ?)`, models.ClosedPullState).Error)
		Ok(t, db.Exec(`INSERT INTO jobs(id, repository_id, pull_id, project_id, command, sub_command, arguments, steps, issuer, trigger, revision, state, error, private, started_at, finished_at, execution_id)
			VALUES ('closed-plan', 'repository', 'closed', 'project', 'plan', '', '[]', '[]', 'alice', 'comment', 'head', 'succeeded', '', FALSE, ?, ?, 'closed-execution')`, databaseTime(startedAt), databaseTime(startedAt)).Error)
	})

	s, err := OpenServer(dir)
	Ok(t, err)
	defer s.Close()

	stream, data, err := s.ReadLogJournal("old-plan", 0, 10)
	Ok(t, err)
	Assert(t, stream == nil && data == nil, "old job returned log content")
	Ok(t, s.deleteExpiredLogs(startedAt.Add(24*time.Hour), time.Hour))
	rows, err := s.OpenPullJobs()
	Ok(t, err)
	Equals(t, 1, len(rows))
	Equals(t, "old-plan", rows[0].ID)
	saved, err := s.PlanArtifact(p, models.NewProject(p.BaseRepo.FullName, ".", ""), "default")
	Ok(t, err)
	Assert(t, saved != nil, "saved plan is missing")
	Equals(t, "plan", string(saved.Content))

	p = claimed(t, s, p)
	consumer := claimJob(p, "apply")
	consumer.Command = "apply"
	Ok(t, s.StartJob(consumer))
	var row job
	Ok(t, s.db.Where("id = ?", consumer.ID).Take(&row).Error)
	Assert(t, row.PlanJobID != nil && *row.PlanJobID == "old-plan", "apply did not link to the saved plan")
	Ok(t, s.AppendLogChunk(consumer.ID, []byte("applied")))
	Ok(t, s.FinishJob(consumer.ID, consumer.Pull.ExecutionID(), "succeeded", ""))
	stream, data, err = s.ReadLogJournal(consumer.ID, 0, 100)
	Ok(t, err)
	Assert(t, stream != nil && stream.SealedAt != nil, "consumer log was not sealed")
	Equals(t, "applied", string(data))
}
