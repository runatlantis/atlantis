// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package scheduled

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/runatlantis/atlantis/server/logging"
)

type blockingJob struct {
	calls   atomic.Int32
	release chan struct{}
}

func (j *blockingJob) Run() {
	j.calls.Add(1)
	<-j.release
}

func TestExecutorService_Run(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		job := &blockingJob{release: make(chan struct{})}
		s := &ExecutorService{log: logging.NewNoopLogger(t)}
		s.AddJob(JobDefinition{Job: job, Period: time.Second})
		done := make(chan struct{})
		go func() {
			s.run(ctx)
			close(done)
		}()

		synctest.Wait()
		if job.calls.Load() != 0 {
			t.Error("job ran before the first tick")
		}
		// Advance past two ticks while the first invocation is still blocked.
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if calls := job.calls.Load(); calls != 1 {
			t.Errorf("expected one in-flight job, got %d", calls)
		}
		cancel()
		synctest.Wait()
		select {
		case <-done:
			t.Error("scheduler returned before the active job finished")
		default:
		}
		close(job.release)
		<-done
		if calls := job.calls.Load(); calls != 1 {
			t.Errorf("a pending tick restarted the cancelled job: %d calls", calls)
		}
	})
}
