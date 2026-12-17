// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package common_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/events/vcs"
	"github.com/runatlantis/atlantis/server/events/vcs/common"
	"github.com/runatlantis/atlantis/server/logging"
	. "github.com/runatlantis/atlantis/testing"
	tally "github.com/uber-go/tally/v4"
)

type updateStatusErrorClient struct {
	*vcs.NotConfiguredVCSClient
	err error
}

func (c *updateStatusErrorClient) UpdateStatus(_ logging.SimpleLogging, _ models.Repo, _ models.PullRequest, _ models.CommitStatus, _ string, _ string, _ string) error {
	return c.err
}

func TestInstrumentedClient_UpdateStatusLogsErrorContext(t *testing.T) {
	tests := []struct {
		name        string
		src         string
		url         string
		wantLog     string
		notWantLogs []string
	}{
		{
			name:    "source without URL",
			src:     "atlantis/plan",
			wantLog: "Unable to update status (from 'atlantis/plan'), error: status denied",
			notWantLogs: []string{
				"at url:",
			},
		},
		{
			name:    "URL present",
			src:     "atlantis/plan",
			url:     "https://example.com/status",
			wantLog: "Unable to update status at url: https://example.com/status, error: status denied",
		},
		{
			name:    "no source or URL",
			wantLog: "Unable to update status, error: status denied",
			notWantLogs: []string{
				"at url:",
				"(from",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logger := logging.NewNoopLogger(t).WithHistory()
			client := &common.InstrumentedClient{
				Client: &updateStatusErrorClient{
					NotConfiguredVCSClient: &vcs.NotConfiguredVCSClient{},
					err:                    errors.New("status denied"),
				},
				StatsScope: tally.NoopScope,
			}

			err := client.UpdateStatus(
				logger,
				models.Repo{FullName: "owner/repo"},
				models.PullRequest{Num: 1},
				models.FailedCommitStatus,
				tt.src,
				"description",
				tt.url,
			)

			ErrContains(t, "status denied", err)
			history := logger.GetHistory()
			Assert(t, strings.Contains(history, tt.wantLog), "expected log history %q to contain %q", history, tt.wantLog)
			for _, notWantLog := range tt.notWantLogs {
				Assert(t, !strings.Contains(history, notWantLog), "expected log history %q not to contain %q", history, notWantLog)
			}
		})
	}
}

type fakeAllClient struct {
	*vcs.NotConfiguredVCSClient
	err   error
	calls int
}

func (c *fakeAllClient) GetModifiedFiles(logging.SimpleLogging, models.Repo, models.PullRequest) ([]string, error) {
	c.calls++
	return []string{"a.tf"}, c.err
}

func (c *fakeAllClient) CreateComment(logging.SimpleLogging, models.Repo, int, string, string) error {
	c.calls++
	return c.err
}

func (c *fakeAllClient) ReactToComment(logging.SimpleLogging, models.Repo, int, int64, string) error {
	c.calls++
	return c.err
}

func (c *fakeAllClient) HidePrevCommandComments(logging.SimpleLogging, models.Repo, int, string, string) error {
	c.calls++
	return c.err
}

func (c *fakeAllClient) PullIsApproved(logging.SimpleLogging, models.Repo, models.PullRequest) (models.ApprovalStatus, error) {
	c.calls++
	return models.ApprovalStatus{IsApproved: true}, c.err
}

func (c *fakeAllClient) PullIsMergeable(logging.SimpleLogging, models.Repo, models.PullRequest, string, []string) (models.MergeableStatus, error) {
	c.calls++
	return models.MergeableStatus{IsMergeable: true}, c.err
}

func (c *fakeAllClient) UpdateStatus(logging.SimpleLogging, models.Repo, models.PullRequest, models.CommitStatus, string, string, string) error {
	c.calls++
	return c.err
}

func (c *fakeAllClient) MergePull(logging.SimpleLogging, models.PullRequest, models.PullRequestOptions) error {
	c.calls++
	return c.err
}

func TestInstrumentedClient_DelegatesAndRecordsMetrics(t *testing.T) {
	repo := models.Repo{FullName: "owner/repo"}
	pull := models.PullRequest{Num: 1, BaseRepo: repo}
	ops := map[string]func(c *common.InstrumentedClient, l logging.SimpleLogging) error{
		"get_modified_files": func(c *common.InstrumentedClient, l logging.SimpleLogging) error {
			_, err := c.GetModifiedFiles(l, repo, pull)
			return err
		},
		"create_comment": func(c *common.InstrumentedClient, l logging.SimpleLogging) error {
			return c.CreateComment(l, repo, 1, "hi", "plan")
		},
		"react_to_comment": func(c *common.InstrumentedClient, l logging.SimpleLogging) error {
			return c.ReactToComment(l, repo, 1, 2, "eyes")
		},
		"hide_prev_plan_comments": func(c *common.InstrumentedClient, l logging.SimpleLogging) error {
			return c.HidePrevCommandComments(l, repo, 1, "plan", "")
		},
		"pull_is_approved": func(c *common.InstrumentedClient, l logging.SimpleLogging) error {
			_, err := c.PullIsApproved(l, repo, pull)
			return err
		},
		"pull_is_mergeable": func(c *common.InstrumentedClient, l logging.SimpleLogging) error {
			_, err := c.PullIsMergeable(l, repo, pull, "atlantis", nil)
			return err
		},
		"update_status": func(c *common.InstrumentedClient, l logging.SimpleLogging) error {
			return c.UpdateStatus(l, repo, pull, models.SuccessCommitStatus, "src", "d", "")
		},
		"merge_pull": func(c *common.InstrumentedClient, l logging.SimpleLogging) error {
			return c.MergePull(l, pull, models.PullRequestOptions{})
		},
	}
	for name, op := range ops {
		for _, fail := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				var wantErr error
				if fail {
					wantErr = errors.New("vcs down")
				}
				inner := &fakeAllClient{NotConfiguredVCSClient: &vcs.NotConfiguredVCSClient{}, err: wantErr}
				scope := tally.NewTestScope("", nil)
				c := &common.InstrumentedClient{Client: inner, StatsScope: scope}
				logger := logging.NewNoopLogger(t).WithHistory()

				err := op(c, logger)

				Equals(t, wantErr, err)
				Equals(t, 1, inner.calls)
				var success, errCount int64
				for _, ctr := range scope.Snapshot().Counters() {
					switch {
					case strings.HasSuffix(ctr.Name(), "execution_success"):
						success += ctr.Value()
					case strings.HasSuffix(ctr.Name(), "execution_error"):
						errCount += ctr.Value()
					}
				}
				if fail {
					Equals(t, int64(1), errCount)
					Equals(t, int64(0), success)
					Assert(t, strings.Contains(logger.GetHistory(), "vcs down"), "expected error to be logged")
				} else {
					Equals(t, int64(0), errCount)
					Equals(t, int64(1), success)
				}
			})
		}
	}
}

func TestInstrumentedClient_UpdateStatusSkipsNonPR(t *testing.T) {
	inner := &fakeAllClient{NotConfiguredVCSClient: &vcs.NotConfiguredVCSClient{}, err: errors.New("x")}
	c := &common.InstrumentedClient{Client: inner, StatsScope: tally.NoopScope}
	err := c.UpdateStatus(logging.NewNoopLogger(t), models.Repo{}, models.PullRequest{Num: 0}, models.SuccessCommitStatus, "", "", "")
	Ok(t, err)
	Equals(t, 0, inner.calls)
}

func TestInstrumentedClient_ReactToCommentTagsMetrics(t *testing.T) {
	scope := tally.NewTestScope("", nil)
	c := &common.InstrumentedClient{
		Client:     &fakeAllClient{NotConfiguredVCSClient: &vcs.NotConfiguredVCSClient{}},
		StatsScope: scope,
	}
	Ok(t, c.ReactToComment(logging.NewNoopLogger(t), models.Repo{FullName: "owner/repo"}, 7, 1, "eyes"))
	counters := scope.Snapshot().Counters()
	Assert(t, len(counters) > 0, "expected counters")
	for _, ctr := range counters {
		Equals(t, "owner/repo", ctr.Tags()["base_repo"])
		Equals(t, "7", ctr.Tags()["pr_number"])
	}
}
