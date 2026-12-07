// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package vcs

import (
	"errors"
	"testing"

	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/logging"
	"github.com/stretchr/testify/require"
)

type statusClient struct {
	Client
	approval     models.ApprovalStatus
	mergeable    models.MergeableStatus
	approvalErr  error
	mergeableErr error
	mergeCalls   int
	statusName   string
	ignored      []string
}

func (c *statusClient) PullIsApproved(_ logging.SimpleLogging, _ models.Repo, _ models.PullRequest) (models.ApprovalStatus, error) {
	return c.approval, c.approvalErr
}

func (c *statusClient) PullIsMergeable(_ logging.SimpleLogging, _ models.Repo, _ models.PullRequest, name string, ignored []string) (models.MergeableStatus, error) {
	c.mergeCalls++
	c.statusName, c.ignored = name, ignored
	return c.mergeable, c.mergeableErr
}

func TestPullReqStatusFetcher(t *testing.T) {
	failure := errors.New("provider error")
	pull := models.PullRequest{BaseRepo: models.Repo{FullName: "owner/repo"}, Num: 42}
	for _, tc := range []struct {
		name        string
		approvalErr error
		mergeErr    error
		mergeCalls  int
	}{
		{"success", nil, nil, 1},
		{"approval error", failure, nil, 0},
		{"mergeability error", nil, failure, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &statusClient{
				approval:    models.ApprovalStatus{IsApproved: true},
				mergeable:   models.MergeableStatus{IsMergeable: true},
				approvalErr: tc.approvalErr, mergeableErr: tc.mergeErr,
			}
			got, err := NewPullReqStatusFetcher(client, "atlantis", []string{"ignored"}).FetchPullStatus(logging.NewNoopLogger(t), pull)
			require.Equal(t, tc.mergeCalls, client.mergeCalls)
			if tc.approvalErr != nil || tc.mergeErr != nil {
				require.ErrorIs(t, err, failure)
				require.Contains(t, err.Error(), "owner/repo")
				require.Contains(t, err.Error(), "42")
				require.Equal(t, models.PullReqStatus{}, got)
			} else {
				require.NoError(t, err)
				require.Equal(t, client.approval, got.ApprovalStatus)
				require.Equal(t, client.mergeable, got.MergeableStatus)
			}
			if tc.mergeCalls > 0 {
				require.Equal(t, "atlantis", client.statusName)
				require.Equal(t, []string{"ignored"}, client.ignored)
			}
		})
	}
}

func TestClientProxy(t *testing.T) {
	client := &statusClient{approval: models.ApprovalStatus{IsApproved: true}, mergeable: models.MergeableStatus{IsMergeable: true}}
	proxy := NewClientProxy(client, nil, nil, nil, nil, nil)
	logger := logging.NewNoopLogger(t)
	repo := models.Repo{VCSHost: models.VCSHost{Type: models.Github}}
	pull := models.PullRequest{BaseRepo: repo}
	unconfigured := NewClientProxy(nil, nil, nil, nil, nil, nil)
	_, err := unconfigured.PullIsApproved(logger, repo, pull)
	require.ErrorContains(t, err, "not configured")
	approval, err := proxy.PullIsApproved(logger, repo, pull)
	require.NoError(t, err)
	require.True(t, approval.IsApproved)
	mergeable, err := proxy.PullIsMergeable(logger, repo, pull, "status", []string{"ignore"})
	require.NoError(t, err)
	require.True(t, mergeable.IsMergeable)
	require.Equal(t, "status", client.statusName)
	require.Equal(t, []string{"ignore"}, client.ignored)

	for _, tc := range []struct {
		name        string
		host        models.VCSHostType
		clientIndex int
	}{
		{"GitHub", models.Github, 0},
		{"GitLab", models.Gitlab, 1},
		{"Bitbucket Cloud", models.BitbucketCloud, 2},
		{"Bitbucket Server", models.BitbucketServer, 3},
		{"Azure DevOps", models.AzureDevops, 4},
		{"Gitea", models.Gitea, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clients := [6]Client{}
			clients[tc.clientIndex] = client
			configured := NewClientProxy(clients[0], clients[1], clients[2], clients[3], clients[4], clients[5])
			repo.VCSHost.Type = tc.host
			got, err := configured.PullIsApproved(logger, repo, pull)
			require.NoError(t, err)
			require.True(t, got.IsApproved)
		})
	}
	for _, host := range []models.VCSHostType{models.Gitlab, models.BitbucketCloud, models.BitbucketServer, models.AzureDevops, models.Gitea} {
		repo.VCSHost.Type = host
		_, err := proxy.GetModifiedFiles(logger, repo, pull)
		require.ErrorContains(t, err, "not configured")
	}
	repo.VCSHost.Type = models.Gitlab
	pull.BaseRepo = repo
	_, err = proxy.IsAtlantisUser(repo, models.User{})
	require.Error(t, err)
	require.Error(t, proxy.CreateComment(logger, repo, 1, "comment", "plan"))
	require.NoError(t, proxy.HidePrevCommandComments(logger, repo, 1, "plan", "."))
	require.NoError(t, proxy.ReactToComment(logger, repo, 1, 2, "reaction"))
	_, err = proxy.PullIsApproved(logger, repo, pull)
	require.Error(t, err)
	require.NoError(t, proxy.DiscardReviews(logger, repo, pull))
	_, err = proxy.PullIsMergeable(logger, repo, pull, "", nil)
	require.Error(t, err)
	require.Error(t, proxy.UpdateStatus(logger, repo, pull, models.PendingCommitStatus, "", "", ""))
	require.Error(t, proxy.MergePull(logger, pull, models.PullRequestOptions{}))
	_, err = proxy.MarkdownPullLink(pull)
	require.Error(t, err)
	_, err = proxy.GetTeamNamesForUser(logger, repo, models.User{})
	require.Error(t, err)
	found, content, err := proxy.GetFileContent(logger, repo, "main", "atlantis.yaml")
	require.Error(t, err)
	require.True(t, found)
	require.Empty(t, content)
	require.False(t, proxy.SupportsSingleFileDownload(repo))
	_, err = proxy.GetCloneURL(logger, models.Gitlab, repo.FullName)
	require.Error(t, err)
	_, err = proxy.GetPullLabels(logger, repo, pull)
	require.Error(t, err)
	children, err := proxy.GetChildTeams(logger, repo, "team")
	require.NoError(t, err)
	require.Nil(t, children)
}

func TestNotConfiguredVCSClientErrorIdentifiesHost(t *testing.T) {
	client := NotConfiguredVCSClient{Host: models.Github}
	_, err := client.IsAtlantisUser(models.Repo{}, models.User{})
	require.ErrorContains(t, err, "Github")
}
