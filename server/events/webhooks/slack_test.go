// Copyright 2017 HootSuite Media Inc.
// SPDX-License-Identifier: Apache-2.0
// Modified hereafter by contributors to runatlantis/atlantis.

package webhooks_test

import (
	"regexp"
	"testing"

	. "github.com/petergtz/pegomock/v4"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/events/webhooks"
	"github.com/runatlantis/atlantis/server/events/webhooks/mocks"
	"github.com/runatlantis/atlantis/server/logging"
	. "github.com/runatlantis/atlantis/testing"
)

func TestSend_PostMessage(t *testing.T) {
	t.Log("Sending a hook with a matching regex should call PostMessage")
	RegisterMockTestingT(t)
	client := mocks.NewMockSlackClient()
	regex, err := regexp.Compile(".*")
	Ok(t, err)

	channel := "somechannel"
	hook := webhooks.SlackWebhook{
		Client:         client,
		WorkspaceRegex: regex,
		BranchRegex:    regex,
		Channel:        channel,
	}
	result := webhooks.ApplyResult{
		Workspace: "production",
		Pull: models.PullRequest{
			BaseBranch: "main",
		},
	}

	t.Log("PostMessage should be called, doesn't matter if it errors or not")
	_ = hook.Send(logging.NewNoopLogger(t), result)
	client.VerifyWasCalledOnce().PostMessage(channel, result)
}

func TestSend_NoopSuccess(t *testing.T) {
	t.Log("Sending a hook with a non-matching regex should succeed")
	RegisterMockTestingT(t)
	client := mocks.NewMockSlackClient()
	regex, err := regexp.Compile("weirdemv")
	Ok(t, err)

	channel := "somechannel"
	hook := webhooks.SlackWebhook{
		Client:         client,
		WorkspaceRegex: regex,
		BranchRegex:    regex,
		Channel:        channel,
	}
	result := webhooks.ApplyResult{
		Workspace: "production",
		Pull: models.PullRequest{
			BaseBranch: "main",
		},
	}
	err = hook.Send(logging.NewNoopLogger(t), result)
	Ok(t, err)
	client.VerifyWasCalled(Never()).PostMessage(channel, result)
}

// Bool is a helper routine that allocates a new bool value
// to store v and returns a pointer to it.
func Bool(v bool) *bool { return &v }

func TestSend_IncludeBody(t *testing.T) {
	cases := []struct {
		description  string
		includeBody  *bool
		expectedBody string
	}{
		{
			description:  "unset includes the body",
			includeBody:  nil,
			expectedBody: "a pull request description",
		},
		{
			description:  "enabled includes the body",
			includeBody:  Bool(true),
			expectedBody: "a pull request description",
		},
		{
			description:  "disabled clears the body",
			includeBody:  Bool(false),
			expectedBody: "",
		},
	}

	for _, c := range cases {
		t.Run(c.description, func(t *testing.T) {
			RegisterMockTestingT(t)
			client := mocks.NewMockSlackClient()
			regex, err := regexp.Compile(".*")
			Ok(t, err)

			channel := "somechannel"
			hook := webhooks.SlackWebhook{
				Client:         client,
				WorkspaceRegex: regex,
				BranchRegex:    regex,
				Channel:        channel,
				IncludeBody:    c.includeBody,
			}
			result := webhooks.ApplyResult{
				Workspace: "production",
				Pull: models.PullRequest{
					BaseBranch: "main",
					Body:       "a pull request description",
				},
			}

			_ = hook.Send(logging.NewNoopLogger(t), result)

			expected := result
			expected.Pull.Body = c.expectedBody
			client.VerifyWasCalledOnce().PostMessage(channel, expected)
		})
	}
}
