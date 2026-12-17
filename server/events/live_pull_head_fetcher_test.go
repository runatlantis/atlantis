// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package events_test

import (
	"errors"
	"testing"

	"github.com/drmaxgit/go-azuredevops/azuredevops"
	"github.com/google/go-github/v93/github"
	"github.com/runatlantis/atlantis/server/events"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/logging"
	. "github.com/runatlantis/atlantis/testing"
	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

type fakeLiveParser struct {
	events.EventParsing
	pull models.PullRequest
	err  error
}

func (p *fakeLiveParser) ParseGithubPull(_ logging.SimpleLogging, _ *github.PullRequest) (models.PullRequest, models.Repo, models.Repo, error) {
	return p.pull, models.Repo{}, models.Repo{}, p.err
}

func (p *fakeLiveParser) ParseGitlabMergeRequest(_ *gitlab.MergeRequest, _ models.Repo) models.PullRequest {
	return p.pull
}

func (p *fakeLiveParser) ParseAzureDevopsPull(_ *azuredevops.GitPullRequest) (models.PullRequest, models.Repo, models.Repo, error) {
	return p.pull, models.Repo{}, models.Repo{}, p.err
}

type fakeGithubGetter struct{ err error }

func (g *fakeGithubGetter) GetPullRequest(_ logging.SimpleLogging, _ models.Repo, _ int) (*github.PullRequest, error) {
	return &github.PullRequest{}, g.err
}

type fakeGitlabGetter struct{ err error }

func (g *fakeGitlabGetter) GetMergeRequest(_ logging.SimpleLogging, _ string, _ int) (*gitlab.MergeRequest, error) {
	return &gitlab.MergeRequest{}, g.err
}

type fakeAzureGetter struct{ err error }

func (g *fakeAzureGetter) GetPullRequest(_ logging.SimpleLogging, _ models.Repo, _ int) (*azuredevops.GitPullRequest, error) {
	return &azuredevops.GitPullRequest{}, g.err
}

type fakeIdentityGetter struct {
	pull models.PullRequest
	err  error
}

func (g *fakeIdentityGetter) GetPullRequestIdentity(_ logging.SimpleLogging, _ models.Repo, _ models.PullRequest) (models.PullRequest, error) {
	return g.pull, g.err
}

func liveCtx(t *testing.T, host models.VCSHostType) command.ProjectContext {
	return command.ProjectContext{
		Log: logging.NewNoopLogger(t),
		Pull: models.PullRequest{
			Num:      1,
			BaseRepo: models.Repo{FullName: "owner/repo", VCSHost: models.VCSHost{Type: host}},
		},
	}
}

func TestDefaultLivePullHeadFetcher_Success(t *testing.T) {
	want := models.PullRequest{Num: 1, HeadCommit: "abc123"}
	bb := &fakeIdentityGetter{pull: want}
	f := &events.DefaultLivePullHeadFetcher{
		EventParser:               &fakeLiveParser{pull: want},
		GithubPullGetter:          &fakeGithubGetter{},
		GitlabMergeRequestGetter:  &fakeGitlabGetter{},
		AzureDevopsPullGetter:     &fakeAzureGetter{},
		BitbucketCloudPullGetter:  bb,
		BitbucketServerPullGetter: bb,
	}
	for _, host := range []models.VCSHostType{models.Github, models.Gitlab, models.AzureDevops, models.BitbucketCloud, models.BitbucketServer} {
		t.Run(host.String(), func(t *testing.T) {
			got, err := f.GetLivePullIdentity(liveCtx(t, host))
			Ok(t, err)
			Equals(t, want, got)
		})
	}
}

func TestDefaultLivePullHeadFetcher_NotConfigured(t *testing.T) {
	f := &events.DefaultLivePullHeadFetcher{}
	for _, host := range []models.VCSHostType{models.Github, models.Gitlab, models.AzureDevops, models.Gitea, models.BitbucketCloud, models.BitbucketServer} {
		t.Run(host.String(), func(t *testing.T) {
			_, err := f.GetLivePullIdentity(liveCtx(t, host))
			ErrContains(t, "not configured", err)
		})
	}
}

func TestDefaultLivePullHeadFetcher_NilParser(t *testing.T) {
	f := &events.DefaultLivePullHeadFetcher{GithubPullGetter: &fakeGithubGetter{}}
	_, err := f.GetLivePullIdentity(liveCtx(t, models.Github))
	ErrContains(t, "not configured", err)
}

func TestDefaultLivePullHeadFetcher_GetterErrors(t *testing.T) {
	boom := errors.New("boom")
	f := &events.DefaultLivePullHeadFetcher{
		EventParser:               &fakeLiveParser{},
		GithubPullGetter:          &fakeGithubGetter{err: boom},
		GitlabMergeRequestGetter:  &fakeGitlabGetter{err: boom},
		AzureDevopsPullGetter:     &fakeAzureGetter{err: boom},
		BitbucketCloudPullGetter:  &fakeIdentityGetter{err: boom},
		BitbucketServerPullGetter: &fakeIdentityGetter{err: boom},
	}
	for _, host := range []models.VCSHostType{models.Github, models.Gitlab, models.AzureDevops, models.BitbucketCloud, models.BitbucketServer} {
		t.Run(host.String(), func(t *testing.T) {
			_, err := f.GetLivePullIdentity(liveCtx(t, host))
			ErrContains(t, "boom", err)
		})
	}
}

func TestDefaultLivePullHeadFetcher_ParserErrors(t *testing.T) {
	f := &events.DefaultLivePullHeadFetcher{
		EventParser:           &fakeLiveParser{err: errors.New("bad parse")},
		GithubPullGetter:      &fakeGithubGetter{},
		AzureDevopsPullGetter: &fakeAzureGetter{},
	}
	for _, host := range []models.VCSHostType{models.Github, models.AzureDevops} {
		t.Run(host.String(), func(t *testing.T) {
			_, err := f.GetLivePullIdentity(liveCtx(t, host))
			ErrContains(t, "extracting", err)
			ErrContains(t, "bad parse", err)
		})
	}
}

func TestDefaultLivePullHeadFetcher_UnsupportedHost(t *testing.T) {
	f := &events.DefaultLivePullHeadFetcher{}
	_, err := f.GetLivePullIdentity(liveCtx(t, models.VCSHostType(99)))
	ErrContains(t, "unsupported vcs host type", err)
}
