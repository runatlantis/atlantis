// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package sqlstore

import (
	"errors"
	"fmt"
	"time"

	"github.com/runatlantis/atlantis/server/core/db"
	"github.com/runatlantis/atlantis/server/events/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type executionClaim struct {
	PullID                string `gorm:"primaryKey;autoIncrement:false"`
	ExecutionID, State    string
	AcquiredAt            time.Time
	CommandName, Revision string
}

// Recovery and close cleanup record these names in the claim.
const (
	unlockCommand = "unlock"
	closeCommand  = "close"
)

// AcquireClaim rejects existing ownership, including unfinished work from a prior server.
// commandName is recorded so a refused command can name the holder.
func (s *Store) AcquireClaim(p models.PullRequest, executionID, commandName string) error {
	return s.acquireClaim(p, executionID, commandName, false)
}

// AcquireCloseClaim records the close in the same transaction as the claim
// attempt. When the claim is busy, the flag still commits, so the holder's release
// runs the cleanup.
func (s *Store) AcquireCloseClaim(p models.PullRequest, executionID string) error {
	return s.acquireClaim(p, executionID, closeCommand, true)
}

func (s *Store) acquireClaim(p models.PullRequest, executionID, commandName string, closing bool) error {
	if executionID == "" || commandName == "" {
		return fmt.Errorf("invalid execution claim")
	}
	var busy error
	err := s.db.Transaction(func(tx *gorm.DB) error {
		row, err := savePull(tx, p)
		if err != nil {
			return err
		}
		if _, err := lockPull(tx, row.ID); err != nil {
			return err
		}
		if closing {
			if err := tx.Model(&pull{}).Where("id = ?", row.ID).Update("close_pending", true).Error; err != nil {
				return err
			}
		}
		now, err := databaseNow(tx)
		if err != nil {
			return err
		}
		claim := executionClaim{PullID: row.ID, ExecutionID: executionID, State: "active", AcquiredAt: now, CommandName: commandName, Revision: p.HeadCommit}
		result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&claim)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			var held executionClaim
			if err := tx.Where("pull_id = ?", row.ID).Take(&held).Error; err != nil {
				return err
			}
			busy = &db.ExecutionBusyError{Requested: commandName, Pull: p.Num, Holder: held.CommandName, Revision: held.Revision, Uncertain: held.State == "uncertain"}
			if closing {
				return nil
			}
			return busy
		}
		updates := map[string]any{"cancelled": false}
		if !closing && commandName != unlockCommand {
			updates["closed_at"] = nil
		}
		return tx.Model(&pull{}).Where("id = ?", row.ID).Updates(updates).Error
	})
	if err == nil && busy != nil {
		return busy
	}
	return err
}

// Locking rule: a transaction that reads pull-scoped state and writes based on it
// first locks the governing pulls row with lockPull, then the execution claim.
// The pull row exists before any claim, job, lock or status row for it,
// so the lock also fences inserts that a missing-row check cannot. Writes that do
// not run under that lock are single conditional statements whose RowsAffected is
// checked. SQLite serializes writers with _txlock=immediate and the glebarez
// dialector omits FOR UPDATE; a backend with row locking under READ COMMITTED
// relies on this rule instead. Transactions locking several pulls take them in a
// deterministic order.
var rowLock = clause.Locking{Strength: clause.LockingStrengthUpdate}

// lockPull locks and returns the pull row selected by an ID or an ID subquery.
func lockPull(tx *gorm.DB, ids any) (pull, error) {
	var row pull
	err := tx.Clauses(rowLock).Where("id IN (?)", ids).Take(&row).Error
	return row, err
}

// lockClaim locks the governing pull and then its claim, in that order.
func lockClaim(tx *gorm.DB, ids any) (executionClaim, error) {
	var claim executionClaim
	if _, err := lockPull(tx, ids); err != nil {
		return claim, err
	}
	err := tx.Clauses(rowLock).Where("pull_id IN (?)", ids).Take(&claim).Error
	return claim, err
}

func (s *Store) guard(tx *gorm.DB, p models.PullRequest) error {
	claim, err := lockClaim(tx, pullIDs(tx, p.BaseRepo, p.Num))
	return checkExecutionClaim(claim, p.ExecutionID(), err)
}

func checkExecutionClaim(claim executionClaim, executionID string, err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return fmt.Errorf("%w: claim is missing", db.ErrExecutionClaimLost)
	}
	if err != nil {
		return fmt.Errorf("reading execution claim: %w", err)
	}
	if executionID == "" || claim.ExecutionID != executionID || claim.State != "active" {
		return fmt.Errorf("%w: claim is inactive or belongs to another execution", db.ErrExecutionClaimLost)
	}
	return nil
}

func (s *Store) CheckClaim(p models.PullRequest) error {
	return s.db.Transaction(func(tx *gorm.DB) error { return s.guard(tx, p) })
}

// ReleaseClaim deletes the claim. It keeps the claim and returns
// db.ErrClosePending when a close arrived during the execution.
func (s *Store) ReleaseClaim(p models.PullRequest) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := s.checkExecutionStopped(tx, p); err != nil {
			return err
		}
		var row struct{ ClosePending bool }
		if err := tx.Model(&pull{}).Select("close_pending").Where("id IN (?)", pullIDs(tx, p.BaseRepo, p.Num)).Take(&row).Error; err != nil {
			return err
		}
		if row.ClosePending {
			return db.ErrClosePending
		}
		return deleteClaim(tx, p)
	})
}

// FinishCloseCleanup clears the pending close and releases the claim after the
// cleanup attempt, whether or not it succeeded. A kept flag would run the old
// close against a later command's work.
func (s *Store) FinishCloseCleanup(p models.PullRequest) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := s.checkExecutionStopped(tx, p); err != nil {
			return err
		}
		row, err := lockPull(tx, pullIDs(tx, p.BaseRepo, p.Num))
		if err != nil {
			return err
		}
		now, err := databaseNow(tx)
		if err != nil {
			return err
		}
		// Close cleanup allows expired logs to be pruned and hides the jobs from the home page.
		if err := tx.Model(&pull{}).Where("id = ?", row.ID).Updates(map[string]any{"close_pending": false, "closed_at": gorm.Expr("COALESCE(closed_at, ?)", now)}).Error; err != nil {
			return err
		}
		return deleteClaim(tx, p)
	})
}

func deleteClaim(tx *gorm.DB, p models.PullRequest) error {
	result := tx.Where("execution_id = ? AND state = ? AND pull_id IN (?)", p.ExecutionID(), "active", pullIDs(tx, p.BaseRepo, p.Num)).Delete(&executionClaim{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("%w: claim changed during release", db.ErrExecutionClaimLost)
	}
	return nil
}

func (s *Store) CancelPull(p models.PullRequest) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		row, err := savePull(tx, p)
		if err != nil {
			return err
		}
		return tx.Model(&pull{}).Where("id = ?", row.ID).Update("cancelled", true).Error
	})
}

func (s *Store) IsCancelled(p models.PullRequest) (bool, error) {
	var row struct {
		Cancelled bool
	}
	err := s.db.Model(&pull{}).Select("cancelled").Where("id IN (?)", pullIDs(s.db, p.BaseRepo, p.Num)).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return row.Cancelled, err
}

func (s *Store) MarkUncertain(p models.PullRequest) error {
	if p.ExecutionID() == "" {
		return fmt.Errorf("%w: missing execution ID", db.ErrExecutionClaimLost)
	}
	result := s.db.Model(&executionClaim{}).Where("execution_id = ?", p.ExecutionID()).Update("state", "uncertain")
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("%w: could not mark execution uncertain", db.ErrExecutionClaimLost)
	}
	return nil
}

// MarkPreviousExecutionsUncertain blocks work left by the prior server.
// The SQLite process lock proves the server exited, not that Terraform children stopped.
func (s *Store) MarkPreviousExecutionsUncertain() error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&executionClaim{}).Where("state = ?", "active").Update("state", "uncertain").Error; err != nil {
			return err
		}
		now, err := databaseNow(tx)
		if err != nil {
			return err
		}
		return tx.Model(&job{}).Where("log_byte_length IS NOT NULL AND log_sealed_at IS NULL").Update("log_sealed_at", now).Error
	})
}

// CheckExecutionStopped requires a recorded terminal outcome for every owned job.
func (s *Store) CheckExecutionStopped(p models.PullRequest) error {
	return s.db.Transaction(func(tx *gorm.DB) error { return s.checkExecutionStopped(tx, p) })
}

func (s *Store) checkExecutionStopped(tx *gorm.DB, p models.PullRequest) error {
	if err := s.guard(tx, p); err != nil {
		return err
	}
	var running int64
	if err := tx.Model(&job{}).Where("pull_id IN (?) AND execution_id = ? AND state = ?", pullIDs(tx, p.BaseRepo, p.Num), p.ExecutionID(), "running").Count(&running).Error; err != nil {
		return err
	}
	if running != 0 {
		return fmt.Errorf("execution has jobs without a persisted completion; reconcile stopped work before unlocking")
	}
	return nil
}

// AcquireUnlockClaim reconciles explicitly attested uncertain PR work. Active
// commands must finish; a database claim cannot terminate their child processes.
func (s *Store) AcquireUnlockClaim(p models.PullRequest, executionID, actor string, confirmedStopped bool) error {
	if p.Num <= 0 || executionID == "" {
		return fmt.Errorf("PR unlock recovery requires a real pull request and execution ID")
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		row, err := savePull(tx, p)
		if err != nil {
			return err
		}
		return acquireRecovery(tx, row.ID, executionID, p.HeadCommit, actor, confirmedStopped, nil)
	})
}

// AcquireAPIJobUnlock resolves an existing API invocation without allocating a new
// synthetic number. One job identifies the whole multi-project invocation.
func (s *Store) AcquireAPIJobUnlock(id, executionID, actor string, confirmedStopped bool) (models.PullRequest, error) {
	var p models.PullRequest
	if executionID == "" || actor == "" || !confirmedStopped {
		return p, fmt.Errorf("API recovery requires an authenticated stopped-work attestation")
	}
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var source job
		if err := tx.Where("id = ?", id).Take(&source).Error; err != nil {
			return err
		}
		var err error
		p, err = loadPull(tx, source.PullID)
		if err != nil {
			return err
		}
		if p.Num >= 0 {
			return fmt.Errorf("use the PR unlock workflow for PR-associated jobs")
		}
		p.Execution = &models.Execution{ID: executionID}
		p.BaseRepo.Execution = p.Execution
		if err := acquireRecovery(tx, source.PullID, executionID, source.Revision, actor, confirmedStopped, &source); err != nil {
			return err
		}
		return discardPlans(tx, source.PullID, true)
	})
	return p, err
}

// DiscardPlans discards the pull's unapplied plans once its owned work has stopped.
func (s *Store) DiscardPlans(p models.PullRequest) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := s.checkExecutionStopped(tx, p); err != nil {
			return err
		}
		return discardPlans(tx, pullIDs(tx, p.BaseRepo, p.Num), true)
	})
}

// discardPlans includes projects without reservation rows. Applied dependencies remain valid.
func discardPlans(tx *gorm.DB, pullID any, clearPolicyApprovals bool) error {
	updates := map[string]any{"status": models.DiscardedPlanStatus, "plan_hash": ""}
	if clearPolicyApprovals {
		updates["policies"] = nil
	}
	if err := tx.Model(&projectStatus{}).Where("pull_id IN (?) AND status <> ?", pullID, models.AppliedPlanStatus).
		Updates(updates).Error; err != nil {
		return fmt.Errorf("discarding pull request plans: %w", err)
	}
	return deletePlanArtifacts(tx, pullID)
}

func acquireRecovery(tx *gorm.DB, pullID, executionID, revision, actor string, confirmed bool, source *job) error {
	// Recovery can create a missing claim, but it requires an existing pull.
	if _, err := lockPull(tx, pullID); err != nil {
		return err
	}
	var existing executionClaim
	err := tx.Clauses(rowLock).Where("pull_id = ?", pullID).Take(&existing).Error
	missing := errors.Is(err, gorm.ErrRecordNotFound)
	if err != nil && !missing {
		return err
	}
	now, err := databaseNow(tx)
	if err != nil {
		return err
	}
	if !missing {
		if existing.State != "uncertain" {
			return fmt.Errorf("execution is active; wait for it to stop before unlocking")
		}
		if !confirmed || actor == "" {
			return fmt.Errorf("execution is uncertain; independently verify that Terraform and workflow processes have stopped, then run atlantis unlock --confirm-stopped")
		}
	}
	if confirmed && (source != nil || !missing) {
		if err := tx.Table("jobs").Where("pull_id = ? AND state = ?", pullID, "running").Updates(map[string]any{"state": "interrupted", "error": "operator reconciled stopped execution", "finished_at": now}).Error; err != nil {
			return err
		}
		if err := tx.Model(&job{}).Where("pull_id = ? AND log_byte_length IS NOT NULL AND log_sealed_at IS NULL", pullID).Update("log_sealed_at", now).Error; err != nil {
			return err
		}
	} else {
		var running int64
		if err := tx.Table("jobs").Where("pull_id = ? AND state = ?", pullID, "running").Count(&running).Error; err != nil {
			return err
		}
		if running != 0 {
			return fmt.Errorf("unfinished jobs require stopped-work reconciliation")
		}
	}
	if missing {
		return tx.Create(&executionClaim{PullID: pullID, ExecutionID: executionID, State: "active", AcquiredAt: now, CommandName: unlockCommand, Revision: revision}).Error
	}
	result := tx.Model(&executionClaim{}).Where("pull_id = ? AND execution_id = ? AND state = ?", pullID, existing.ExecutionID, "uncertain").
		Updates(map[string]any{"execution_id": executionID, "state": "active", "acquired_at": now, "command_name": unlockCommand, "revision": revision})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("execution ownership changed during recovery")
	}
	return nil
}

// RecoveryJob gives authenticated lock listings a stable recovery address even
// when the original request disconnected before receiving its job IDs.
func (s *Store) RecoveryJob(repo models.Repo, number int) (string, error) {
	var row job
	err := s.db.Where("pull_id IN (?) AND kind = ?", pullIDs(s.db, repo, number), models.CommandJob).Order("started_at DESC, id DESC").Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	return row.ID, err
}
