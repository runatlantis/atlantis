// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/runatlantis/atlantis/e2e/fixtures"
	"github.com/runatlantis/atlantis/e2e/mockgh"
)

// E2E modes, selected with the E2E_MODE environment variable.
const (
	// modeLive runs against the real VCS provider and repository.
	modeLive = "live"
	// modeMock runs against an in-process fake GitHub, with no network access
	// beyond localhost.
	modeMock = "mock"
)

const (
	mockOwner = "runatlantis"
	mockRepo  = "atlantis-tests"
)

func e2eMode() string {
	if m := os.Getenv("E2E_MODE"); m != "" {
		return m
	}
	return modeLive
}

func isMock() bool { return e2eMode() == modeMock }

// configureMockTimings shortens polling: everything is local, so there is no
// webhook delivery latency to wait out, only Terraform's own run time.
func configureMockTimings() {
	initialWait = 250 * time.Millisecond
	pollInterval = 250 * time.Millisecond
	maxPolls = 240
}

// mockEnvironment owns the mock GitHub and the Atlantis server pointed at it.
type mockEnvironment struct {
	srv         *mockgh.Server
	client      *mockClient
	atlantisURL string
	atlantisCmd *exec.Cmd
	workDir     string
	logPath     string
	exited      chan struct{}
}

// startMockEnvironment starts the mock GitHub and an Atlantis server that
// uses it. The Atlantis binary comes from ATLANTIS_BIN (default ../atlantis).
func startMockEnvironment() (_ *mockEnvironment, err error) {
	atlantisBin := os.Getenv("ATLANTIS_BIN")
	if atlantisBin == "" {
		atlantisBin = filepath.Join("..", "atlantis")
	}
	atlantisBin, err = filepath.Abs(atlantisBin)
	if err != nil {
		return nil, fmt.Errorf("resolving atlantis binary path: %w", err)
	}
	if _, err = os.Stat(atlantisBin); err != nil {
		return nil, fmt.Errorf("atlantis binary (set ATLANTIS_BIN or run make build-service): %w", err)
	}

	workDir, err := os.MkdirTemp("", "atlantis-e2e-mock-")
	if err != nil {
		return nil, fmt.Errorf("creating work dir: %w", err)
	}
	env := &mockEnvironment{workDir: workDir, logPath: filepath.Join(workDir, "atlantis.log")}
	defer func() {
		if err != nil {
			env.Stop()
		}
	}()

	seed, err := fixtures.Seed()
	if err != nil {
		return nil, fmt.Errorf("loading fixtures: %w", err)
	}
	env.srv, err = mockgh.NewServer(filepath.Join(workDir, "github"), mockOwner, mockRepo, seed)
	if err != nil {
		return nil, fmt.Errorf("creating mock github: %w", err)
	}
	if err = env.srv.Start(); err != nil {
		return nil, fmt.Errorf("starting mock github: %w", err)
	}
	env.client = &mockClient{srv: env.srv}
	log.Printf("mock github listening on %s", env.srv.Addr())

	certPath := filepath.Join(workDir, "mock-github.crt")
	if err = os.WriteFile(certPath, env.srv.CertPEM(), 0o600); err != nil {
		return nil, fmt.Errorf("writing certificate: %w", err)
	}
	home := filepath.Join(workDir, "home")
	if err = os.MkdirAll(home, 0o700); err != nil {
		return nil, fmt.Errorf("creating home dir: %w", err)
	}

	// The runner's own git commands and the Atlantis server both inherit this.
	for k, v := range map[string]string{
		"HOME":                home,
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_SSL_CAINFO":      certPath,
		"GIT_TERMINAL_PROMPT": "0",
		"GIT_AUTHOR_NAME":     "atlantis e2e",
		"GIT_AUTHOR_EMAIL":    "e2e@example.com",
		"GIT_COMMITTER_NAME":  "atlantis e2e",
		"GIT_COMMITTER_EMAIL": "e2e@example.com",
		// Throwaway repos must never be signed, even if the developer signs globally.
		"GIT_CONFIG_COUNT":   "1",
		"GIT_CONFIG_KEY_0":   "commit.gpgsign",
		"GIT_CONFIG_VALUE_0": "false",
		"CHECKPOINT_DISABLE": "1",
	} {
		if err = os.Setenv(k, v); err != nil {
			return nil, fmt.Errorf("setting %s: %w", k, err)
		}
	}

	port, err := freePort()
	if err != nil {
		return nil, err
	}
	env.atlantisURL = fmt.Sprintf("http://localhost:%d", port)

	logFile, err := os.Create(env.logPath)
	if err != nil {
		return nil, fmt.Errorf("creating atlantis log: %w", err)
	}
	defer logFile.Close()

	repoConfig := `{"repos":[{"id":"/.*/", "allowed_overrides":["apply_requirements","workflow","repo_locks"], "allow_custom_workflows":true}]}`
	env.atlantisCmd = exec.Command(atlantisBin, "server", // #nosec G204 -- binary path comes from the developer's environment
		"--port="+strconv.Itoa(port),
		"--atlantis-url="+env.atlantisURL,
		"--data-dir="+filepath.Join(workDir, "data"),
		"--log-level=debug",
		"--gh-hostname="+env.srv.Addr(),
		"--gh-user="+env.srv.BotLogin,
		"--gh-token=mock-token",
		"--repo-allowlist=localhost/"+mockOwner+"/"+mockRepo,
		"--repo-config-json="+repoConfig,
	)
	env.atlantisCmd.Env = append(os.Environ(), "SSL_CERT_FILE="+certPath)
	env.atlantisCmd.Stdout = logFile
	env.atlantisCmd.Stderr = logFile
	if err = env.atlantisCmd.Start(); err != nil {
		return nil, fmt.Errorf("starting atlantis: %w", err)
	}
	env.exited = make(chan struct{})
	go func() {
		_ = env.atlantisCmd.Wait()
		close(env.exited)
	}()

	if err = env.waitHealthy(); err != nil {
		return nil, err
	}
	log.Printf("atlantis is running at %s (log: %s)", env.atlantisURL, env.logPath)
	return env, nil
}

func (e *mockEnvironment) waitHealthy() error {
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-e.exited:
			return errors.New("atlantis exited during startup:\n" + e.logTail(50))
		default:
		}
		resp, err := http.Get(e.atlantisURL + "/healthz") // #nosec G107 -- local address chosen by this process
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	return errors.New("timed out waiting for atlantis to become healthy:\n" + e.logTail(50))
}

// logTail returns the last n lines of the Atlantis log.
func (e *mockEnvironment) logTail(n int) string {
	data, err := os.ReadFile(e.logPath)
	if err != nil {
		return fmt.Sprintf("reading atlantis log: %v", err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// DumpDiagnostics prints what helps diagnose a failed run.
func (e *mockEnvironment) DumpDiagnostics() {
	if unhandled := e.srv.Unhandled(); len(unhandled) > 0 {
		log.Printf("mock github requests with no implementation: %v", unhandled)
	}
	log.Printf("last atlantis log lines:\n%s", e.logTail(300))
}

// Stop shuts down Atlantis and the mock GitHub and removes the work dir.
func (e *mockEnvironment) Stop() {
	if e.atlantisCmd != nil && e.atlantisCmd.Process != nil {
		_ = e.atlantisCmd.Process.Signal(os.Interrupt)
		select {
		case <-e.exited:
		case <-time.After(10 * time.Second):
			_ = e.atlantisCmd.Process.Kill()
			<-e.exited
		}
	}
	if e.srv != nil {
		_ = e.srv.Close()
	}
	if e.workDir != "" {
		_ = os.RemoveAll(e.workDir)
	}
}

func freePort() (int, error) {
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("finding a free port: %w", err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}
