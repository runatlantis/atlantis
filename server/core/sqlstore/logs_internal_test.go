// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package sqlstore

import (
	"bytes"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/runatlantis/atlantis/server/events/models"
	. "github.com/runatlantis/atlantis/testing"
)

func logJob(t *testing.T, s *Store) models.Job {
	t.Helper()
	pull := claimPull()
	pull.Execution = &models.Execution{ID: "log-owner"}
	Ok(t, s.AcquireClaim(pull, pull.ExecutionID(), "plan"))
	job := claimJob(pull, uuid.NewString())
	job.Command = "version"
	Ok(t, s.StartJob(job))
	return job
}

func TestLogForeignKeysAndOffsets(t *testing.T) {
	s := conformanceStore(t)
	ErrContains(t, "FOREIGN KEY constraint failed", s.db.Exec("INSERT INTO job_log_chunks(job_id,start_offset,content) VALUES ('missing',0,?)", []byte("orphan")).Error)
	job := logJob(t, s)
	Ok(t, s.AppendLogChunk(job.ID, []byte("first")))
	ErrContains(t, "UNIQUE constraint failed", s.db.Exec("INSERT INTO job_log_chunks(job_id,start_offset,content) VALUES (?,0,?)", job.ID, []byte("duplicate")).Error)
	ErrContains(t, "CHECK constraint failed", s.db.Exec("INSERT INTO job_log_chunks(job_id,start_offset,content) VALUES (?,-1,?)", job.ID, []byte("negative")).Error)
	ErrContains(t, "CHECK constraint failed", s.db.Create(&logChunk{JobID: job.ID, StartOffset: 5, Content: []byte{}}).Error)
	Ok(t, s.MarkUncertain(job.Pull))
	Assert(t, s.AppendLogChunk(job.ID, []byte("stale")) != nil, "uncertain owner appended output")
	stream, data, err := s.ReadLogJournal(job.ID, 0, 1024)
	Ok(t, err)
	Equals(t, int64(5), stream.ByteLength)
	Equals(t, "first", string(data))
}

func TestLogAppendAndExpiryAreAtomic(t *testing.T) {
	s := conformanceStore(t)
	job := logJob(t, s)
	Ok(t, s.AppendLogChunk(job.ID, []byte("first")))
	Ok(t, s.db.Exec("CREATE TRIGGER reject_log_write BEFORE INSERT ON job_log_chunks BEGIN SELECT RAISE(ABORT, 'journal unavailable'); END").Error)
	ErrContains(t, "journal unavailable", s.AppendLogChunk(job.ID, []byte("second")))
	stream, data, err := s.ReadLogJournal(job.ID, 0, 1024)
	Ok(t, err)
	Equals(t, int64(5), stream.ByteLength)
	Equals(t, "first", string(data))
	Ok(t, s.db.Exec("DROP TRIGGER reject_log_write").Error)
	Ok(t, s.FinishJob(job.ID, job.Pull.ExecutionID(), "succeeded", ""))
	Ok(t, s.PruneJobLogs(0))
	Ok(t, s.FinishCloseCleanup(job.Pull))
	Ok(t, s.db.Exec("CREATE TRIGGER reject_log_delete BEFORE DELETE ON job_log_chunks BEGIN SELECT RAISE(ABORT, 'journal deletion unavailable'); END").Error)
	Ok(t, s.PruneJobLogs(time.Hour))
	stream, data, err = s.ReadLogJournal(job.ID, 0, 1024)
	Ok(t, err)
	Assert(t, stream.DeletedAt == nil, "closed log expired early")
	Equals(t, "first", string(data))
	expiry := time.Now().Add(24 * time.Hour)
	ErrContains(t, "journal deletion unavailable", s.deleteExpiredLogs(expiry, time.Hour))
	stream, data, err = s.ReadLogJournal(job.ID, 0, 1024)
	Ok(t, err)
	Assert(t, stream.DeletedAt == nil, "deletion marker committed without deleting the journal")
	Equals(t, "first", string(data))
	Ok(t, s.db.Exec("DROP TRIGGER reject_log_delete").Error)
	Ok(t, s.PruneJobLogs(0))
	stream, data, err = s.ReadLogJournal(job.ID, 0, 1024)
	Ok(t, err)
	Assert(t, stream.DeletedAt != nil, "deletion marker missing")
	Equals(t, 0, len(data))
}

func TestLogSealingAndJobCompletionAreAtomic(t *testing.T) {
	s := conformanceStore(t)
	job := logJob(t, s)
	Ok(t, s.AppendLogChunk(job.ID, []byte("output")))
	Ok(t, s.db.Exec("CREATE TRIGGER reject_log_seal BEFORE UPDATE OF log_sealed_at ON jobs BEGIN SELECT RAISE(ABORT, 'sealing unavailable'); END").Error)
	ErrContains(t, "sealing unavailable", s.FinishJob(job.ID, job.Pull.ExecutionID(), "succeeded", ""))
	recorded, err := s.Job(job.ID)
	Ok(t, err)
	Equals(t, "running", recorded.State)
	stream, _, err := s.ReadLogJournal(job.ID, 0, 1)
	Ok(t, err)
	Assert(t, stream.SealedAt == nil, "failed completion sealed output")
	Assert(t, s.ReleaseClaim(job.Pull) != nil, "failed completion released ownership")
	Ok(t, s.db.Exec("DROP TRIGGER reject_log_seal").Error)
	Ok(t, s.FinishJob(job.ID, job.Pull.ExecutionID(), "succeeded", ""))
}

func TestLogReadSpansChunkBoundaries(t *testing.T) {
	s := conformanceStore(t)
	job := logJob(t, s)
	first := bytes.Repeat([]byte("x"), 700*1024)
	second := bytes.Repeat([]byte("y"), 700*1024)
	Ok(t, s.AppendLogChunk(job.ID, first))
	Ok(t, s.AppendLogChunk(job.ID, second))
	_, prefix, err := s.ReadLogJournal(job.ID, 0, 1<<20)
	Ok(t, err)
	Equals(t, 1<<20, len(prefix))
	_, suffix, err := s.ReadLogJournal(job.ID, int64(len(prefix)), 1<<20)
	Ok(t, err)
	Equals(t, append(first, second...), append(prefix, suffix...))
}

func TestRestartSealsCapturedOutput(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenServer(dir)
	Ok(t, err)
	job := logJob(t, s)
	Ok(t, s.AppendLogChunk(job.ID, []byte("captured prefix")))
	Ok(t, s.Close())
	s, err = OpenServer(dir)
	Ok(t, err)
	defer s.Close()
	Ok(t, s.MarkPreviousExecutionsUncertain())
	Ok(t, s.deleteExpiredLogs(time.Now().Add(24*time.Hour), time.Hour))
	stream, data, err := s.ReadLogJournal(job.ID, 0, 1024)
	Ok(t, err)
	Assert(t, stream.SealedAt != nil, "restart left the journal open")
	Equals(t, "captured prefix", string(data))
	Assert(t, s.CheckClaim(job.Pull) != nil, "restart restored execution ownership")
}

func TestReopenedPullKeepsJobOutput(t *testing.T) {
	store := conformanceStore(t)
	job := logJob(t, store)
	Ok(t, store.AppendLogChunk(job.ID, []byte("first run")))
	Ok(t, store.FinishJob(job.ID, job.Pull.ExecutionID(), "succeeded", ""))
	Ok(t, store.FinishCloseCleanup(job.Pull))
	reopened := claimed(t, store, job.Pull)
	Ok(t, store.ReleaseClaim(reopened))
	Ok(t, store.deleteExpiredLogs(time.Now().Add(8*24*time.Hour), 7*24*time.Hour))
	_, data, err := store.ReadLogJournal(job.ID, 0, 1024)
	Ok(t, err)
	Equals(t, "first run", string(data))
}

func TestPullLogRetentionStartsAtCloseCleanup(t *testing.T) {
	store := conformanceStore(t)
	job := logJob(t, store)
	day := 24 * time.Hour
	Ok(t, store.AppendLogChunk(job.ID, []byte("output")))
	Ok(t, store.FinishJob(job.ID, job.Pull.ExecutionID(), "succeeded", ""))
	Ok(t, store.ReleaseClaim(job.Pull))
	now, err := databaseNow(store.db)
	Ok(t, err)
	Ok(t, store.deleteExpiredLogs(now.Add(8*day), 7*day))
	_, data, err := store.ReadLogJournal(job.ID, 0, 16)
	Ok(t, err)
	Equals(t, "output", string(data))

	Ok(t, store.AcquireCloseClaim(job.Pull, job.Pull.ExecutionID()))
	Ok(t, store.FinishCloseCleanup(job.Pull))
	closedAt := now.Add(8 * day)
	Ok(t, store.db.Model(&pull{}).Where("id IN (?)", pullIDs(store.db, job.Pull.BaseRepo, job.Pull.Num)).Update("closed_at", closedAt).Error)
	expires := closedAt.Add(7 * day)
	Ok(t, store.deleteExpiredLogs(expires.Add(-time.Second), 7*day))
	_, data, err = store.ReadLogJournal(job.ID, 0, 16)
	Ok(t, err)
	Equals(t, "output", string(data))
	Ok(t, store.deleteExpiredLogs(expires, 7*day))
	stream, _, err := store.ReadLogJournal(job.ID, 0, 16)
	Ok(t, err)
	Assert(t, stream.DeletedAt != nil, "log survived its retention period")
}

func TestStandaloneAPILogRetentionStartsAtCompletion(t *testing.T) {
	store := conformanceStore(t)
	pull := claimPull()
	pull.Num = -7
	pull = claimed(t, store, pull)
	job := claimJob(pull, uuid.NewString())
	Ok(t, store.StartJob(job))
	Ok(t, store.AppendLogChunk(job.ID, []byte("API output")))
	Ok(t, store.FinishJob(job.ID, pull.ExecutionID(), "succeeded", ""))
	now, err := databaseNow(store.db)
	Ok(t, err)
	assertOutput := func(want string) {
		t.Helper()
		_, data, err := store.ReadLogJournal(job.ID, 0, 1024)
		Ok(t, err)
		Equals(t, want, string(data))
	}

	// The invocation can still run other projects while it holds its claim.
	Ok(t, store.deleteExpiredLogs(now.Add(2*time.Hour), time.Hour))
	assertOutput("API output")
	Ok(t, store.ReleaseClaim(pull))
	Ok(t, store.deleteExpiredLogs(now.Add(30*time.Minute), time.Hour))
	assertOutput("API output")
	Ok(t, store.deleteExpiredLogs(now.Add(2*time.Hour), time.Hour))
	assertOutput("")
}

func TestDuplicateCloseKeepsRetentionStart(t *testing.T) {
	store := conformanceStore(t)
	pull := claimed(t, store, claimPull())
	Ok(t, store.FinishCloseCleanup(pull))
	closedAt := databaseTime(time.Now().Add(-24 * time.Hour))
	Ok(t, store.db.Exec("UPDATE pulls SET closed_at = ?", closedAt).Error)
	Ok(t, store.AcquireCloseClaim(pull, pull.ExecutionID()))
	Ok(t, store.FinishCloseCleanup(pull))
	var row struct{ ClosedAt time.Time }
	Ok(t, store.db.Table("pulls").Take(&row).Error)
	Assert(t, row.ClosedAt.Equal(closedAt), "second close moved the retention start to %s", row.ClosedAt)
}

func TestConfirmedRecoverySealsOutput(t *testing.T) {
	store := conformanceStore(t)
	job := logJob(t, store)
	Ok(t, store.AppendLogChunk(job.ID, []byte("captured")))
	Ok(t, store.MarkUncertain(job.Pull))
	Ok(t, store.AcquireUnlockClaim(job.Pull, "recovery", "alice", true))
	stream, data, err := store.ReadLogJournal(job.ID, 0, 1024)
	Ok(t, err)
	Assert(t, stream.SealedAt != nil, "recovery left the journal open")
	Equals(t, "captured", string(data))
}

func TestReopenedPullDoesNotListExpiredJobs(t *testing.T) {
	store := conformanceStore(t)
	job := logJob(t, store)
	Ok(t, store.FinishJob(job.ID, job.Pull.ExecutionID(), "succeeded", ""))
	Ok(t, store.FinishCloseCleanup(job.Pull))
	Ok(t, store.PruneJobLogs(0))
	claimed(t, store, job.Pull)
	rows, err := store.OpenPullJobs()
	Ok(t, err)
	Equals(t, 0, len(rows))
}
