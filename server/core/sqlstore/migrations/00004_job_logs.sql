-- Copyright 2026 The Atlantis Authors
-- SPDX-License-Identifier: Apache-2.0

-- +goose Up

-- Close cleanup starts log retention. A new command on a reopened PR clears this timestamp.
ALTER TABLE pulls ADD COLUMN closed_at TIMESTAMP;
-- PRs already closed (state 1) get no further close event.
UPDATE pulls SET closed_at = CURRENT_TIMESTAMP WHERE state = 1;

-- A NULL length identifies jobs created before output was recorded.
ALTER TABLE jobs ADD COLUMN log_byte_length BIGINT CHECK (log_byte_length >= 0);
ALTER TABLE jobs ADD COLUMN log_sealed_at TIMESTAMP;
ALTER TABLE jobs ADD COLUMN log_deleted_at TIMESTAMP;

CREATE TABLE job_log_chunks (
    job_id TEXT NOT NULL REFERENCES jobs(id),
    start_offset BIGINT NOT NULL CHECK (start_offset >= 0),
    content BYTEA NOT NULL CHECK (length(content) > 0),
    PRIMARY KEY (job_id, start_offset)
);
