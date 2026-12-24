-- Copyright 2026 The Atlantis Authors
-- SPDX-License-Identifier: Apache-2.0

-- +goose Up

ALTER TABLE pulls ADD COLUMN cancelled BOOLEAN NOT NULL DEFAULT FALSE;
-- Set when a close arrives while another execution owns the claim.
ALTER TABLE pulls ADD COLUMN close_pending BOOLEAN NOT NULL DEFAULT FALSE;

CREATE TABLE execution_claims (
    pull_id TEXT PRIMARY KEY NOT NULL REFERENCES pulls(id),
    execution_id TEXT NOT NULL UNIQUE CHECK (execution_id <> ''),
    state TEXT NOT NULL,
    acquired_at TIMESTAMP NOT NULL,
    -- The holder's command and commit, named when another command is refused.
    command_name TEXT NOT NULL,
    revision TEXT NOT NULL
);

CREATE TABLE jobs (
    id TEXT PRIMARY KEY NOT NULL,
    repository_id TEXT NOT NULL,
    pull_id TEXT NOT NULL,
    project_id TEXT,
    command TEXT NOT NULL,
    sub_command TEXT NOT NULL,
    arguments TEXT,
    steps TEXT NOT NULL,
    issuer TEXT NOT NULL,
    issuer_teams TEXT,
    trigger TEXT NOT NULL,
    revision TEXT NOT NULL,
    state TEXT NOT NULL,
    error TEXT NOT NULL,
    private BOOLEAN NOT NULL,
    started_at TIMESTAMP NOT NULL,
    finished_at TIMESTAMP,
    execution_id TEXT NOT NULL CHECK (execution_id <> ''),
    kind TEXT NOT NULL DEFAULT 'command',
    -- Command jobs belong to a project; every other kind is pull-scoped.
    CHECK ((kind = 'command') = (project_id IS NOT NULL)),
    FOREIGN KEY (pull_id, repository_id) REFERENCES pulls(id, repository_id),
    FOREIGN KEY (project_id, repository_id) REFERENCES projects(id, repository_id)
);
CREATE INDEX jobs_pull ON jobs(pull_id);
