// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package scheduled_test

import (
	"testing"
	"time"

	"github.com/runatlantis/atlantis/server/core/sqlstore"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/logging"
	"github.com/runatlantis/atlantis/server/scheduled"
	. "github.com/runatlantis/atlantis/testing"
)

func TestJobLogPrunerDeletesExpiredOutput(t *testing.T) {
	store, err := sqlstore.OpenServer(t.TempDir())
	Ok(t, err)
	t.Cleanup(func() { Ok(t, store.Close()) })
	pull := models.PullRequest{Num: -1, BaseRepo: models.Repo{FullName: "owner/repo"}, Execution: &models.Execution{ID: "owner"}}
	Ok(t, store.AcquireClaim(pull, pull.ExecutionID(), "plan"))
	Ok(t, store.StartJob(models.Job{ID: "job", Pull: pull, Command: "plan", Project: models.NewProject("owner/repo", ".", ""), Workspace: "default"}))
	Ok(t, store.AppendLogChunk("job", []byte("output")))
	Ok(t, store.FinishJob("job", pull.ExecutionID(), "succeeded", ""))
	Ok(t, store.ReleaseClaim(pull))

	(&scheduled.JobLogPruner{Store: store, Retention: time.Hour, Logger: logging.NewNoopLogger(t)}).Run()
	stream, _, err := store.ReadLogJournal("job", 0, 1024)
	Ok(t, err)
	Assert(t, stream.DeletedAt == nil, "job deleted output before its retention passed")
	(&scheduled.JobLogPruner{Store: store, Logger: logging.NewNoopLogger(t)}).Run()
	stream, _, err = store.ReadLogJournal("job", 0, 1024)
	Ok(t, err)
	Assert(t, stream.DeletedAt != nil, "job kept expired output")
}
