// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package events

import (
	"errors"
	"fmt"
	"testing"

	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/events/vcs"
	"github.com/runatlantis/atlantis/server/logging"
	"github.com/stretchr/testify/require"
)

type cancelTestClient struct {
	vcs.Client
	repo    models.Repo
	pullNum int
	comment string
	err     error
	calls   int
}

func (c *cancelTestClient) CreateComment(_ logging.SimpleLogging, repo models.Repo, pullNum int, comment, _ string) error {
	c.repo, c.pullNum, c.comment = repo, pullNum, comment
	c.calls++
	return c.err
}

type cancelTestLogger struct {
	logging.SimpleLogging
	errors []string
}

func (l *cancelTestLogger) Err(format string, args ...any) {
	l.errors = append(l.errors, fmt.Sprintf(format, args...))
}

type otherProjectRunner struct{ ProjectCommandRunner }

func TestCancelCommandRunnerEarlyReturns(t *testing.T) {
	for _, tc := range []struct {
		name   string
		runner ProjectCommandRunner
		err    string
	}{
		{"nil project runner", nil, "ProjectCmdRunner is nil"},
		{"wrong project runner", otherProjectRunner{}, "ProjectCmdRunner is not a DefaultProjectCommandRunner"},
		{"nil cancellation tracker", &DefaultProjectCommandRunner{}, "CancellationTracker is nil"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &cancelTestClient{}
			log := &cancelTestLogger{SimpleLogging: logging.NewNoopLogger(t)}
			runner := NewCancelCommandRunner(client, tc.runner, nil, nil, false)
			runner.Run(&command.Context{Log: log}, nil)
			require.Equal(t, []string{tc.err}, log.errors)
			require.Zero(t, client.calls)
		})
	}
}

func TestCancelCommandRunnerCancelsAndUnlocks(t *testing.T) {
	for _, tc := range []struct {
		name       string
		locker     bool
		commentErr error
	}{
		{"success", true, nil},
		{"no locker", false, nil},
		{"comment error", true, errors.New("comment failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pull := models.PullRequest{BaseRepo: models.Repo{FullName: "owner/repo"}, Num: 7}
			tracker := NewCancellationTracker()
			client := &cancelTestClient{err: tc.commentErr}
			log := &cancelTestLogger{SimpleLogging: logging.NewNoopLogger(t)}
			projectRunner := &DefaultProjectCommandRunner{CancellationTracker: tracker}
			if tc.locker {
				locker := NewDefaultWorkingDirLocker()
				_, err := locker.TryLock(pull.BaseRepo.FullName, pull.Num, "default", ".", "", command.Plan, WorkingDirLockMetadata{})
				require.NoError(t, err)
				require.True(t, locker.HasCommandLock(pull.BaseRepo.FullName, pull.Num, command.Plan))
				projectRunner.WorkingDirLocker = locker
			}
			runner := NewCancelCommandRunner(client, projectRunner, nil, nil, false)
			runner.Run(&command.Context{Log: log, Pull: pull}, nil)
			require.True(t, tracker.IsCancelled(pull))
			if tc.locker {
				require.False(t, projectRunner.WorkingDirLocker.HasCommandLock(pull.BaseRepo.FullName, pull.Num, command.Plan))
			}
			require.Equal(t, 1, client.calls)
			require.Equal(t, pull.BaseRepo, client.repo)
			require.Equal(t, pull.Num, client.pullNum)
			require.Equal(t, cancelComment, client.comment)
			if tc.commentErr != nil {
				require.Equal(t, []string{"unable to comment: comment failed"}, log.errors)
			} else {
				require.Empty(t, log.errors)
			}
		})
	}
}
