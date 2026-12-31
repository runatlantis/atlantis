// SPDX-License-Identifier: Apache-2.0

// Package mockgh is an in-process fake of the parts of GitHub (REST API,
// GraphQL API, git smart HTTP and webhook delivery) that Atlantis and the e2e
// runner use. It lets the e2e suite run hermetically, without the GitHub API,
// ngrok or shared repositories.
package mockgh

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/cgi"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Server is a fake GitHub serving a single repository.
type Server struct {
	Owner string
	Repo  string
	// BotLogin is the user Atlantis authenticates as.
	BotLogin string
	// UserLogin is the user the e2e runner acts as.
	UserLogin string

	dir     string
	repoDir string
	certPEM []byte
	httpSrv *http.Server
	addr    string
	gitPath string

	webhookClient *http.Client

	mu       sync.Mutex
	nextID   int64
	pulls    map[int]*pull
	nextPull int
	comments map[int][]*comment
	statuses map[string][]*status
	hooks    map[int64]string
	// unhandled records requests no route served, to make test failures easy
	// to diagnose.
	unhandled []string
}

// NewServer creates the bare repository seeded with the files in seed and
// returns a server that is not yet listening. dir is a scratch directory the
// server owns.
func NewServer(dir, owner, repo string, seed map[string][]byte) (*Server, error) {
	gitPath, err := exec.LookPath("git")
	if err != nil {
		return nil, fmt.Errorf("finding git: %w", err)
	}
	s := &Server{
		Owner:         owner,
		Repo:          repo,
		BotLogin:      "atlantis-e2e-bot",
		UserLogin:     "e2e-user",
		dir:           dir,
		repoDir:       filepath.Join(dir, "git", owner, repo+".git"),
		gitPath:       gitPath,
		webhookClient: &http.Client{Timeout: 10 * time.Second},
		nextID:        1000,
		nextPull:      1,
		pulls:         map[int]*pull{},
		comments:      map[int][]*comment{},
		statuses:      map[string][]*status{},
		hooks:         map[int64]string{},
	}
	if err := s.initRepo(seed); err != nil {
		return nil, err
	}
	return s, nil
}

// Start listens on a free localhost port using a freshly generated
// self-signed certificate. Atlantis only speaks https to GitHub Enterprise
// hosts, so the server is always TLS.
func (s *Server) Start() error {
	cert, certPEM, err := selfSignedCert()
	if err != nil {
		return err
	}
	s.certPEM = certPEM

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("listening: %w", err)
	}
	s.addr = ln.Addr().String()

	s.httpSrv = &http.Server{
		Handler:           s.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		TLSConfig:         &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12},
	}
	go func() {
		if err := s.httpSrv.ServeTLS(ln, "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("mock github: serving: %v", err)
		}
	}()
	return nil
}

// Close stops the server.
func (s *Server) Close() error {
	if s.httpSrv == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return s.httpSrv.Shutdown(ctx)
}

// Addr returns host:port the server listens on. The host is "localhost" so it
// matches the certificate and Atlantis' hostname checks.
func (s *Server) Addr() string {
	_, port, _ := net.SplitHostPort(s.addr)
	return "localhost:" + port
}

// CertPEM returns the PEM certificate clients must trust.
func (s *Server) CertPEM() []byte { return s.certPEM }

// CloneURL returns the https clone URL of the repository.
func (s *Server) CloneURL() string {
	return fmt.Sprintf("https://%s/%s/%s.git", s.Addr(), s.Owner, s.Repo)
}

// Unhandled returns requests that no route served.
func (s *Server) Unhandled() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.unhandled...)
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	repoPath := fmt.Sprintf("/repos/%s/%s", s.Owner, s.Repo)

	// REST API, served under the GitHub Enterprise Server prefix.
	api := http.NewServeMux()
	api.HandleFunc("GET "+repoPath+"/pulls/{number}", s.handleGetPull)
	api.HandleFunc("PATCH "+repoPath+"/pulls/{number}", s.handleEditPull)
	api.HandleFunc("GET "+repoPath+"/pulls/{number}/files", s.handleListPullFiles)
	api.HandleFunc("GET "+repoPath+"/pulls/{number}/reviews", s.handleEmptyList)
	api.HandleFunc("GET "+repoPath+"/pulls/{number}/commits", s.handleEmptyList)
	api.HandleFunc("POST "+repoPath+"/statuses/{sha}", s.handleCreateStatus)
	api.HandleFunc("GET "+repoPath+"/commits/{ref}/status", s.handleCombinedStatus)
	api.HandleFunc("GET "+repoPath+"/issues/{number}/comments", s.handleListComments)
	api.HandleFunc("POST "+repoPath+"/issues/{number}/comments", s.handleCreateComment)
	api.HandleFunc("POST "+repoPath+"/issues/comments/{id}/reactions", s.handleReaction)
	api.HandleFunc("GET "+repoPath+"/contents/{path...}", s.handleGetContents)
	api.HandleFunc("GET "+repoPath, s.handleGetRepo)
	api.HandleFunc("GET /rate_limit", s.handleRateLimit)
	api.HandleFunc("GET /user", s.handleGetUser)
	mux.Handle("/api/v3/", http.StripPrefix("/api/v3", s.logUnhandled(api)))

	mux.HandleFunc("POST /api/graphql", s.handleGraphQL)

	// Git smart HTTP, served by git itself.
	gitHandler := &cgi.Handler{
		Path: s.gitPath,
		Args: []string{"http-backend"},
		Env: []string{
			"GIT_PROJECT_ROOT=" + filepath.Join(s.dir, "git"),
			"GIT_HTTP_EXPORT_ALL=1",
		},
		InheritEnv: []string{"PATH", "HOME", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_NOSYSTEM"},
	}
	mux.Handle("/"+s.Owner+"/", gitHandler)

	return mux
}

// logUnhandled records requests the mux has no route for, instead of failing
// silently, so a new Atlantis API call shows up in the e2e output.
func (s *Server) logUnhandled(next *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := next.Handler(r); pattern == "" {
			entry := r.Method + " " + r.URL.Path
			s.mu.Lock()
			s.unhandled = append(s.unhandled, entry)
			s.mu.Unlock()
			log.Printf("mock github: unhandled request %s", entry)
			writeJSON(w, http.StatusNotFound, map[string]string{"message": "mock github: not implemented"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) newIDLocked() int64 {
	s.nextID++
	return s.nextID
}

func (s *Server) htmlURL(path string) string {
	return fmt.Sprintf("https://%s/%s", s.Addr(), strings.TrimPrefix(path, "/"))
}
