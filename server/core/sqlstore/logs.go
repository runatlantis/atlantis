// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package sqlstore

import (
	"errors"
	"fmt"
	"time"

	"github.com/runatlantis/atlantis/server/events/models"
	"gorm.io/gorm"
)

type logChunk struct {
	JobID       string `gorm:"primaryKey;autoIncrement:false"`
	StartOffset int64  `gorm:"primaryKey;autoIncrement:false"`
	Content     []byte
}

func (logChunk) TableName() string { return "job_log_chunks" }

// AppendLogChunk stores content at the current end of the stream and advances
// the committed length in the same transaction.
func (s *Store) AppendLogChunk(id string, content []byte) error {
	if len(content) == 0 {
		return nil
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		row, err := s.runningJob(tx, id)
		if err != nil {
			return err
		}
		stream := row.Log
		if stream == nil || stream.SealedAt != nil || stream.DeletedAt != nil {
			return fmt.Errorf("log stream is sealed")
		}
		if err := tx.Create(&logChunk{JobID: id, StartOffset: stream.ByteLength, Content: content}).Error; err != nil {
			return err
		}
		return tx.Model(&job{}).Where("id = ?", id).Update("log_byte_length", stream.ByteLength+int64(len(content))).Error
	})
}

// ReadLogJournal reads the log metadata and chunks in one SQLite transaction.
func (s *Store) ReadLogJournal(id string, offset, limit int64) (*models.LogStream, []byte, error) {
	if offset < 0 || limit <= 0 {
		return nil, nil, fmt.Errorf("invalid log read range")
	}
	var row job
	var data []byte
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Select("log_byte_length", "log_sealed_at", "log_deleted_at").Where("id = ? AND log_byte_length IS NOT NULL", id).Take(&row).Error; err != nil {
			return err
		}
		stream := row.Log
		if offset > stream.ByteLength {
			return fmt.Errorf("log offset exceeds committed output")
		}
		if stream.DeletedAt != nil || offset == stream.ByteLength {
			return nil
		}
		end := stream.ByteLength
		if limit < end-offset {
			end = offset + limit
		}
		var chunks []logChunk
		if err := tx.Raw(`
            SELECT read_start AS start_offset,
                   substr(content, read_start - start_offset + 1, @end - read_start) AS content
            FROM (
                SELECT start_offset, content,
                       CASE WHEN start_offset < @offset THEN @offset ELSE start_offset END AS read_start
                FROM job_log_chunks
                WHERE job_id = @job AND start_offset < @end AND start_offset >= (
                    SELECT COALESCE(MAX(start_offset), 0) FROM job_log_chunks
                    WHERE job_id = @job AND start_offset <= @offset
                )
            ) AS chunks ORDER BY start_offset`, map[string]any{"offset": offset, "end": end, "job": id}).Scan(&chunks).Error; err != nil {
			return err
		}
		position := offset
		for _, chunk := range chunks {
			if chunk.StartOffset != position {
				return fmt.Errorf("log journal offsets are inconsistent")
			}
			data = append(data, chunk.Content...)
			position += int64(len(chunk.Content))
		}
		if position != end {
			return fmt.Errorf("log data differs from committed length")
		}
		return nil
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil, nil
	}
	return row.Log, data, err
}

// expiringLogs selects sealed logs whose retention has passed. Retention starts
// at close cleanup, or at completion for API invocations without a PR.
func expiringLogs(database *gorm.DB, cutoff time.Time) *gorm.DB {
	return database.Model(&job{}).
		Joins("JOIN pulls ON pulls.id = jobs.pull_id").
		Where("log_deleted_at IS NULL AND log_sealed_at IS NOT NULL AND jobs.state <> ?", "running").
		Where("(pulls.closed_at <= ? OR (pulls.number < 0 AND jobs.finished_at <= ?))", cutoff, cutoff).
		Where("NOT EXISTS (SELECT 1 FROM execution_claims WHERE pull_id = jobs.pull_id)")
}

// PruneJobLogs deletes logs past their retention, measured by the database clock.
func (s *Store) PruneJobLogs(retention time.Duration) error {
	now, err := databaseNow(s.db)
	if err != nil {
		return err
	}
	return s.deleteExpiredLogs(now, retention)
}

// deleteExpiredLogs marks logs past their retention deleted and removes their
// chunks, one pull at a time so a failure on one pull does not block the rest.
func (s *Store) deleteExpiredLogs(now time.Time, retention time.Duration) error {
	now = databaseTime(now)
	cutoff := now.Add(-retention)
	var pulls []string
	if err := expiringLogs(s.db, cutoff).Distinct("pull_id").Order("pull_id").Pluck("pull_id", &pulls).Error; err != nil {
		return err
	}
	var failures error
	for _, pullID := range pulls {
		err := s.db.Transaction(func(tx *gorm.DB) error {
			if _, err := lockPull(tx, pullID); err != nil {
				return err
			}
			expired := expiringLogs(tx, cutoff).Select("jobs.id").Where("pull_id = ?", pullID)
			if err := tx.Model(&job{}).Where("id IN (?)", expired).Update("log_deleted_at", now).Error; err != nil {
				return err
			}
			deleted := tx.Model(&job{}).Select("id").Where("pull_id = ? AND log_deleted_at IS NOT NULL", pullID)
			return tx.Where("job_id IN (?)", deleted).Delete(&logChunk{}).Error
		})
		if err != nil {
			failures = errors.Join(failures, fmt.Errorf("expiring logs for pull %q: %w", pullID, err))
		}
	}
	return failures
}
