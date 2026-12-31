// SPDX-License-Identifier: Apache-2.0

package mockgh_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-github/v93/github"
	"github.com/runatlantis/atlantis/e2e/mockgh"
)

func run(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command(args[0], args[1:]...) // #nosec G204 -- test helper with fixed commands
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v: %s", strings.Join(args, " "), err, out)
	}
}

type recordedHook struct {
	event string
	body  []byte
}

func TestServerPullRequestLifecycle(t *testing.T) {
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

	// Receiver standing in for Atlantis.
	var mu sync.Mutex
	var hooks []recordedHook
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw json.RawMessage
		_ = json.NewDecoder(r.Body).Decode(&raw)
		mu.Lock()
		hooks = append(hooks, recordedHook{event: r.Header.Get("X-GitHub-Event"), body: raw})
		mu.Unlock()
	}))
	t.Cleanup(receiver.Close)
	srv.AddHook(receiver.URL)

	// Clone, branch and push through the git smart HTTP endpoint.
	work := filepath.Join(tmp, "work")
	run(t, tmp, "git", "clone", srv.CloneURL(), work)
	run(t, work, "git", "checkout", "-b", "feature")
	if err := os.WriteFile(filepath.Join(work, "app", "extra.tf"), []byte("# extra\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run(t, work, "git", "add", ".")
	run(t, work, "git", "-c", "commit.gpgsign=false", "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-m", "extra")
	run(t, work, "git", "push", "origin", "feature")

	_, number, err := srv.CreatePull("title", "feature")
	if err != nil {
		t.Fatalf("creating pull: %v", err)
	}

	// REST API as Atlantis uses it, through go-github against the GHES prefix.
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(srv.CertPEM())
	httpClient := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}
	gh, err := github.NewClient(github.WithHTTPClient(httpClient), github.WithEnterpriseURLs("https://"+srv.Addr()+"/api/v3/", "https://"+srv.Addr()+"/api/v3/"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	files, _, err := gh.PullRequests.ListFiles(ctx, "acme", "infra", number, nil)
	if err != nil {
		t.Fatalf("listing files: %v", err)
	}
	if len(files) != 1 || files[0].GetFilename() != "app/extra.tf" || files[0].GetStatus() != "added" {
		t.Fatalf("unexpected changed files: %+v", files)
	}

	pull, _, err := gh.PullRequests.Get(ctx, "acme", "infra", number)
	if err != nil {
		t.Fatalf("getting pull: %v", err)
	}
	for _, st := range []struct{ state, context string }{
		{"pending", "atlantis/plan"},
		{"success", "atlantis/plan"},
		{"success", "atlantis/plan: app"},
	} {
		if _, _, err := gh.Repositories.CreateStatus(ctx, "acme", "infra", pull.GetHead().GetSHA(), github.RepoStatus{State: new(st.state), Context: new(st.context)}); err != nil {
			t.Fatalf("creating status: %v", err)
		}
	}
	combined, _, err := gh.Repositories.GetCombinedStatus(ctx, "acme", "infra", "feature", nil)
	if err != nil {
		t.Fatalf("getting combined status: %v", err)
	}
	got := map[string]string{}
	for _, st := range combined.Statuses {
		got[st.GetContext()] = st.GetState()
	}
	if len(got) != 2 || got["atlantis/plan"] != "success" || got["atlantis/plan: app"] != "success" {
		t.Fatalf("expected the newest status per context, got %v", got)
	}

	if _, _, err := gh.Issues.CreateComment(ctx, "acme", "infra", number, github.IssueCommentRequest{Body: "plan output"}); err != nil {
		t.Fatalf("creating comment: %v", err)
	}
	if err := srv.PostComment(number, "atlantis plan"); err != nil {
		t.Fatalf("posting comment: %v", err)
	}
	if comments := srv.Comments(number); !slices.Equal(comments, []string{"plan output", "atlantis plan"}) {
		t.Fatalf("unexpected comments: %v", comments)
	}

	if err := srv.ClosePull(number); err != nil {
		t.Fatalf("closing pull: %v", err)
	}

	// pull_request opened, issue_comment created and pull_request closed.
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		n := len(hooks)
		mu.Unlock()
		if n >= 3 || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	var events []string
	for _, h := range hooks {
		events = append(events, h.event)
	}
	slices.Sort(events)
	if !slices.Equal(events, []string{"issue_comment", "pull_request", "pull_request"}) {
		t.Fatalf("unexpected webhook events: %v", events)
	}
	if unhandled := srv.Unhandled(); len(unhandled) != 0 {
		t.Fatalf("unexpected unhandled requests: %v", unhandled)
	}
}
