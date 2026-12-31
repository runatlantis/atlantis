// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"log"
	"os/exec"
	"slices"
	"strings"

	"github.com/runatlantis/atlantis/e2e/mockgh"
)

// mockClient is the VCSClient for mock mode. It talks to the in-process
// mockgh server directly for everything GitHub's REST API would do, and uses
// real git over the mock's smart HTTP endpoint for clone and push.
type mockClient struct {
	srv *mockgh.Server
}

func (m *mockClient) Clone(cloneDir string) error {
	cloneCmd := exec.Command("git", "clone", m.srv.CloneURL(), cloneDir) // #nosec G204 -- URL comes from the local mock server
	log.Printf("git cloning into %q", cloneDir)
	if output, err := cloneCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("failed to clone repository: %v: %s", err, string(output))
	}
	return nil
}

func (m *mockClient) CreateAtlantisWebhook(_ context.Context, hookURL string) (int64, error) {
	return m.srv.AddHook(hookURL), nil
}

func (m *mockClient) ListAtlantisHooks(_ context.Context) ([]Webhook, error) {
	var out []Webhook
	for _, h := range m.srv.ListHooks() {
		out = append(out, Webhook{ID: h.ID, URL: h.URL})
	}
	return out, nil
}

func (m *mockClient) DeleteAtlantisHook(_ context.Context, hookID int64) error {
	return m.srv.DeleteHook(hookID)
}

func (m *mockClient) CreatePullRequest(_ context.Context, title, branchName string) (string, int, error) {
	return m.srv.CreatePull(title, branchName)
}

func (m *mockClient) PostPRComment(_ context.Context, pullNumber int, body string) error {
	return m.srv.PostComment(pullNumber, body)
}

func (m *mockClient) GetAtlantisStatus(ctx context.Context, branchName string) (string, error) {
	return m.GetAtlantisCommandStatus(ctx, branchName, "plan")
}

func (m *mockClient) GetAtlantisCommandStatus(ctx context.Context, branchName string, command string) (string, error) {
	status, err := m.GetCommitStatus(ctx, branchName, atlantisCommandStatusContext(command))
	if err != nil {
		return "", err
	}
	return status.State, nil
}

func (m *mockClient) GetCommitStatus(_ context.Context, branchName, statusContext string) (CommitStatus, error) {
	statuses, err := m.srv.Statuses(branchName)
	if err != nil {
		return CommitStatus{}, err
	}
	for _, st := range statuses {
		if st.Context == statusContext {
			return CommitStatus{State: st.State, ID: st.ID, UpdatedAt: st.UpdatedAt}, nil
		}
	}
	return CommitStatus{}, nil
}

func (m *mockClient) GetProjectStatuses(_ context.Context, branchName string) (map[string]string, error) {
	statuses, err := m.srv.Statuses(branchName)
	if err != nil {
		return nil, err
	}
	result := make(map[string]string)
	for _, st := range statuses {
		if strings.HasPrefix(st.Context, projectStatusPrefix) {
			result[st.Context] = st.State
		}
	}
	return result, nil
}

func (m *mockClient) GetPRComments(_ context.Context, pullNumber int) ([]string, error) {
	return m.srv.Comments(pullNumber), nil
}

func (m *mockClient) ClosePullRequest(_ context.Context, pullRequestNumber int) error {
	return m.srv.ClosePull(pullRequestNumber)
}

func (m *mockClient) DeleteBranch(_ context.Context, branchName string) error {
	return m.srv.DeleteBranch(branchName)
}

func (m *mockClient) IsAtlantisInProgress(state string) bool {
	return !slices.Contains([]string{"success", "error", "failure"}, state)
}

func (m *mockClient) DidAtlantisSucceed(state string) bool {
	return state == "success"
}

func (m *mockClient) DidAtlantisFail(state string) bool {
	return state == "failure" || state == "error"
}
