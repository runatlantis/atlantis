// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"testing"
	"time"

	"github.com/runatlantis/atlantis/server"

	. "github.com/runatlantis/atlantis/testing"
)

func TestStorageConfig(t *testing.T) {
	valid := server.StorageConfig{Database: server.StorageDatabaseConfig{Type: "sqlite"}}
	Ok(t, valid.Validate())
	logs, err := valid.LogRetention()
	Ok(t, err)
	Equals(t, 7*24*time.Hour, *logs)
	valid.Retention.Logs = "0s"
	logs, err = valid.LogRetention()
	Ok(t, err)
	Equals(t, time.Duration(0), *logs)
	valid.Retention.Logs = "48h"
	Ok(t, valid.Validate())
	logs, err = valid.LogRetention()
	Ok(t, err)
	Equals(t, 48*time.Hour, *logs)
	valid.Retention.Logs = "forever"
	Ok(t, valid.Validate())
	logs, err = valid.LogRetention()
	Ok(t, err)
	Assert(t, logs == nil, "forever must disable log expiry")
	for _, bad := range []server.StorageConfig{
		{}, {Database: server.StorageDatabaseConfig{Type: "redis"}},
		{Database: server.StorageDatabaseConfig{Type: "postgres"}},
		{Database: valid.Database, Retention: server.StorageRetentionConfig{Logs: "-1s"}},
		{Database: valid.Database, Retention: server.StorageRetentionConfig{Logs: "soon"}},
	} {
		Assert(t, bad.Validate() != nil, "invalid storage configuration accepted")
	}
}
