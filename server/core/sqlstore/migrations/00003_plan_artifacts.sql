-- Copyright 2026 The Atlantis Authors
-- SPDX-License-Identifier: Apache-2.0

-- +goose Up

-- Keep the producer link after the pending archive is consumed.
ALTER TABLE jobs ADD COLUMN plan_job_id TEXT REFERENCES jobs(id);

-- One pending archive per project and pull.
CREATE TABLE plan_artifacts (
    pull_id TEXT NOT NULL,
    project_id TEXT NOT NULL,
    repository_id TEXT NOT NULL,
    revision TEXT NOT NULL,
    base_branch TEXT NOT NULL,
    base_commit TEXT NOT NULL,
    built_in_plan BOOLEAN NOT NULL,
    plan_hash TEXT NOT NULL,
    job_id TEXT PRIMARY KEY NOT NULL REFERENCES jobs(id),
    archive_hash TEXT NOT NULL,
    content BYTEA,
    FOREIGN KEY (pull_id, repository_id) REFERENCES pulls(id, repository_id),
    FOREIGN KEY (project_id, repository_id) REFERENCES projects(id, repository_id)
);

CREATE UNIQUE INDEX plan_artifacts_pending ON plan_artifacts(pull_id, project_id);
