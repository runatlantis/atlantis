// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package sqlstore

import (
	"testing"
	"time"

	"github.com/runatlantis/atlantis/server/events/models"
	. "github.com/runatlantis/atlantis/testing"
	"gorm.io/gorm"
)

func TestDatabaseClock(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		s := conformanceStore(t)
		Ok(t, s.db.Transaction(func(tx *gorm.DB) error {
			before := time.Now()
			first, err := databaseNow(tx)
			after := time.Now()
			Ok(t, err)
			Equals(t, time.UTC, first.Location())
			Equals(t, 0, first.Nanosecond()%1000)
			Assert(t, !first.Before(before.Add(-time.Second)) && !first.After(after.Add(time.Second)), "database clock changed the current instant")
			time.Sleep(10 * time.Millisecond)
			second, err := databaseNow(tx)
			Ok(t, err)
			Assert(t, second.After(first), "database clock was frozen at transaction start")
			return nil
		}))
		tx := s.db.Begin()
		Ok(t, tx.Error)
		Ok(t, tx.Rollback().Error)
		_, err := databaseNow(tx)
		Assert(t, err != nil, "failed database clock silently used an application timestamp")
	})
}

func TestGeneratedStorageTimestamps(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		s := conformanceStore(t)
		// Missing timestamps must not fall through to GORM's application clock.
		s.db.NowFunc = func() time.Time { return time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC) }
		before, err := databaseNow(s.db)
		Ok(t, err)
		p := claimPull()
		Ok(t, s.AcquireClaim(p, "owner", "plan"))
		p.Execution = &models.Execution{ID: "owner"}
		j := claimJob(p, "generated-times")
		j.StartedAt = time.Time{}
		Ok(t, s.StartJob(j))
		// Direct callers can omit lock time; the shared locking client supplies an event time.
		acquired, projectLock, err := s.TryLock(models.ProjectLock{Pull: p, Project: j.Project, Workspace: j.Workspace})
		Ok(t, err)
		Assert(t, acquired, "project lock unavailable")
		Ok(t, s.FinishJob(j.ID, j.Pull.ExecutionID(), "succeeded", ""))
		job, err := s.Job(j.ID)
		Ok(t, err)
		Assert(t, job.FinishedAt != nil, "job did not finish")
		after, err := databaseNow(s.db)
		Ok(t, err)
		for name, instant := range map[string]time.Time{
			"job start": job.StartedAt, "job finish": *job.FinishedAt, "lock": projectLock.Time,
		} {
			Assert(t, !instant.Before(before) && !instant.After(after), "%s timestamp did not come from the database clock", name)
			Equals(t, 0, instant.Nanosecond()%1000)
		}
	})
}

func TestRecoveryJobBreaksTimestampTiesByID(t *testing.T) {
	s := conformanceStore(t)
	p := claimPull()
	p.Num = -7
	Ok(t, s.AcquireClaim(p, "owner", "plan"))
	p.Execution = &models.Execution{ID: "owner"}
	for _, id := range []string{"b", "a"} {
		j := claimJob(p, id)
		j.StartedAt = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		j.Project = models.NewProject(p.BaseRepo.FullName, ".", id)
		Ok(t, s.StartJob(j))
		Ok(t, s.FinishJob(id, p.ExecutionID(), "succeeded", ""))
	}
	id, err := s.RecoveryJob(p.BaseRepo, p.Num)
	Ok(t, err)
	Equals(t, "b", id)
}
