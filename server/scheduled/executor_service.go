// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package scheduled

import (
	"context"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/runatlantis/atlantis/server/logging"
	tally "github.com/uber-go/tally/v4"
)

type ExecutorService struct {
	log logging.SimpleLogging

	// jobs
	jobs []JobDefinition
}

func NewExecutorService(
	statsScope tally.Scope,
	log logging.SimpleLogging,
) *ExecutorService {

	scheduledScope := statsScope.SubScope("scheduled")
	runtimeStatsPublisher := NewRuntimeStats(scheduledScope)

	runtimeStatsPublisherJob := JobDefinition{
		Job:    runtimeStatsPublisher,
		Period: 10 * time.Second,
	}

	return &ExecutorService{
		log:  log,
		jobs: []JobDefinition{runtimeStatsPublisherJob},
	}
}

func (s *ExecutorService) AddJob(jd JobDefinition) {
	s.jobs = append(s.jobs, jd)
}

type JobDefinition struct {
	Job    Job
	Period time.Duration
}

func (s *ExecutorService) Run() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	s.run(ctx)
}

func (s *ExecutorService) run(ctx context.Context) {
	s.log.Info("Scheduled Executor Service started")

	var wg sync.WaitGroup

	for _, jd := range s.jobs {
		s.runScheduledJob(ctx, &wg, jd)
	}

	<-ctx.Done()
	s.log.Info("waiting for scheduled jobs to finish")
	wg.Wait()

	s.log.Warn("All jobs completed, exiting.")
}

func (s *ExecutorService) runScheduledJob(ctx context.Context, wg *sync.WaitGroup, jd JobDefinition) {
	ticker := time.NewTicker(jd.Period)

	wg.Go(func() {
		defer ticker.Stop()

		// Ensure we recover from any panics to keep the jobs isolated.
		// Keep the recovery outside the select to ensure that we don't infinitely panic.
		defer func() {
			if r := recover(); r != nil {
				s.log.Err("Recovered from panic: %v", r)
			}
		}()

		for {
			select {
			case <-ctx.Done():
				s.log.Warn("Received interrupt, cancelling job")
				return
			case <-ticker.C:
				// A tick may already be due when an in-flight job returns.
				if ctx.Err() != nil {
					return
				}
				jd.Job.Run()
			}
		}
	})

}

//go:generate go tool pegomock generate --package mocks -o mocks/mock_executor_service_job.go Job
type Job interface {
	Run()
}
