// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"fmt"
	"time"
)

// defaultLogRetention is how long job logs are kept when storage.retention.logs is unset.
const defaultLogRetention = 7 * 24 * time.Hour

// StorageConfig is the structured storage section of the server config file.
type StorageConfig struct {
	Database  StorageDatabaseConfig  `mapstructure:"database"`
	Retention StorageRetentionConfig `mapstructure:"retention"`
}

// StorageDatabaseConfig selects the database that owns application records.
type StorageDatabaseConfig struct {
	Type string `mapstructure:"type"`
}

// StorageRetentionConfig controls automatic cleanup of job logs.
type StorageRetentionConfig struct {
	// Logs is measured from PR close cleanup, or completion for jobs without a PR.
	Logs string `mapstructure:"logs"`
}

// Validate rejects unsupported or conflicting storage settings.
func (c StorageConfig) Validate() error {
	if c.Database.Type != "sqlite" {
		return fmt.Errorf("storage.database.type must be sqlite")
	}
	_, err := c.LogRetention()
	return err
}

// LogRetention returns nil for indefinite retention and a duration otherwise.
func (c StorageConfig) LogRetention() (*time.Duration, error) {
	switch c.Retention.Logs {
	case "forever":
		return nil, nil
	case "":
		retention := defaultLogRetention
		return &retention, nil
	}
	retention, err := time.ParseDuration(c.Retention.Logs)
	if err != nil || retention < 0 {
		return nil, fmt.Errorf("storage.retention.logs must be a non-negative duration or forever")
	}
	return &retention, nil
}
