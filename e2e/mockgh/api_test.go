// SPDX-License-Identifier: Apache-2.0

package mockgh_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-github/v93/github"
	"github.com/runatlantis/atlantis/e2e/mockgh"
)

func newTestServer(t *testing.T) (*mockgh.Server, *github.Client, *http.Client) {
	t.Helper()
	tmp := t.TempDir()
	srv, err := mockgh.NewServer(filepath.Join(tmp, "srv"), "acme", "infra", map[string][]byte{
		"app/main.tf": []byte("# seed\n"),
	})
	if err != nil {
		t.Fatalf("creating server: %v", err)
	}
	if err := srv.Start(); err != nil {
		t.Fatalf("starting server: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	certPath := filepath.Join(tmp, "ca.crt")
	if err := os.WriteFile(certPath, srv.CertPEM(), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_SSL_CAINFO", certPath)
	t.Setenv("GIT_TERMINAL_PROMPT", "0")

	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(srv.CertPEM())
	httpClient := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}
	base := "https://" + srv.Addr() + "/api/v3/"
	gh, err := github.NewClient(github.WithHTTPClient(httpClient), github.WithEnterpriseURLs(base, base))
	if err != nil {
		t.Fatal(err)
	}
	return srv, gh, httpClient
}

func TestServerMetadataEndpoints(t *testing.T) {
	srv, gh, _ := newTestServer(t)
	ctx := context.Background()

	repo, _, err := gh.Repositories.Get(ctx, "acme", "infra")
	if err != nil || repo.GetFullName() != "acme/infra" {
		t.Fatalf("getting repo: %v %v", repo.GetFullName(), err)
	}
	if _, _, err := gh.RateLimit.Get(ctx); err != nil {
		t.Fatalf("getting rate limit: %v", err)
	}
	user, _, err := gh.Users.Get(ctx, "")
	if err != nil || user.GetLogin() != srv.BotLogin {
		t.Fatalf("getting user: %v %v", user.GetLogin(), err)
	}

	content, _, _, err := gh.Repositories.GetContents(ctx, "acme", "infra", "app/main.tf", nil)
	if err != nil {
		t.Fatalf("getting contents: %v", err)
	}
	if got, _ := content.GetContent(); got != "# seed\n" {
		t.Fatalf("unexpected contents %q", got)
	}
	if _, _, _, err := gh.Repositories.GetContents(ctx, "acme", "infra", "missing.tf", nil); err == nil {
		t.Fatal("expected a 404 for a missing file")
	}
	if _, _, err := gh.PullRequests.Get(ctx, "acme", "infra", 999); err == nil {
		t.Fatal("expected a 404 for an unknown pull")
	}
	reviews, _, err := gh.PullRequests.ListReviews(ctx, "acme", "infra", 1, nil)
	if err != nil || len(reviews) != 0 {
		t.Fatalf("listing reviews: %v %v", reviews, err)
	}
	if u := srv.Unhandled(); len(u) != 0 {
		t.Fatalf("unexpected unhandled requests: %v", u)
	}
}

func TestServerPullStateHooksAndComments(t *testing.T) {
	srv, gh, httpClient := newTestServer(t)
	ctx := context.Background()

	work := filepath.Join(t.TempDir(), "work")
	run(t, filepath.Dir(work), "git", "clone", srv.CloneURL(), work)
	run(t, work, "git", "checkout", "-b", "feature")
	run(t, work, "git", "-c", "commit.gpgsign=false", "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "--allow-empty", "-m", "empty")
	run(t, work, "git", "push", "origin", "feature")
	_, number, err := srv.CreatePull("t", "feature")
	if err != nil {
		t.Fatal(err)
	}

	pull, _, err := gh.PullRequests.Edit(ctx, "acme", "infra", number, &github.PullRequest{State: new("closed")})
	if err != nil || pull.GetState() != "closed" {
		t.Fatalf("closing pull via API: %v %v", pull.GetState(), err)
	}
	files, _, err := gh.PullRequests.ListFiles(ctx, "acme", "infra", number, nil)
	if err != nil || len(files) != 0 {
		t.Fatalf("expected no changed files for an empty commit: %v %v", files, err)
	}

	if _, _, err := gh.Reactions.CreateIssueCommentReaction(ctx, "acme", "infra", 1, "eyes"); err != nil {
		t.Fatalf("creating reaction: %v", err)
	}
	if err := srv.PostComment(number, "hello"); err != nil {
		t.Fatal(err)
	}
	listed, _, err := gh.Issues.ListComments(ctx, "acme", "infra", number, nil)
	if err != nil || len(listed) != 1 || listed[0].GetBody() != "hello" {
		t.Fatalf("listing comments: %v %v", listed, err)
	}

	id := srv.AddHook("http://127.0.0.1:1/unused")
	if hooks := srv.ListHooks(); len(hooks) != 1 || hooks[0].ID != id {
		t.Fatalf("unexpected hooks: %v", hooks)
	}
	if err := srv.DeleteHook(id); err != nil {
		t.Fatal(err)
	}
	if err := srv.DeleteHook(id); err == nil {
		t.Fatal("expected an error deleting an unknown hook")
	}

	sha := pull.GetHead().GetSHA()
	if _, _, err := gh.Repositories.CreateStatus(ctx, "acme", "infra", sha, github.RepoStatus{State: new("success"), Context: new("atlantis/plan")}); err != nil {
		t.Fatal(err)
	}
	statuses, err := srv.Statuses("feature")
	if err != nil || len(statuses) != 1 || statuses[0].State != "success" {
		t.Fatalf("unexpected statuses: %v %v", statuses, err)
	}
	if _, err := srv.Statuses("no-such-branch"); err == nil {
		t.Fatal("expected an error for an unknown ref")
	}

	if err := srv.DeleteBranch("feature"); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Statuses("feature"); err == nil {
		t.Fatal("expected the deleted branch to no longer resolve")
	}

	// Unsupported endpoints must be recorded so a run fails loudly.
	resp, err := httpClient.Post("https://"+srv.Addr()+"/api/graphql", "application/json", bytes.NewBufferString(`{"query":"query { viewer }"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	resp, err = httpClient.Get("https://" + srv.Addr() + "/api/v3/nope")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", resp.StatusCode)
	}
	unhandled := strings.Join(srv.Unhandled(), "\n")
	if !strings.Contains(unhandled, "graphql") || !strings.Contains(unhandled, "GET /nope") {
		t.Fatalf("expected graphql and unknown route to be recorded, got %q", unhandled)
	}
}
