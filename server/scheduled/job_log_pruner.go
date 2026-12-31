// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package scheduled

import (
	"time"

	"github.com/runatlantis/atlantis/server/logging"
)

// JobLogStore deletes job logs that are past their retention.
type JobLogStore interface {
	PruneJobLogs(retention time.Duration) error
}

// JobLogPruner deletes expired job logs each time it runs.
type JobLogPruner struct {
	Store     JobLogStore
	Retention time.Duration
	Logger    logging.SimpleLogging
}

func (p *JobLogPruner) Run() {
	if err := p.Store.PruneJobLogs(p.Retention); err != nil {
		p.Logger.Err("deleting expired job output: %v", err)
	}
}
