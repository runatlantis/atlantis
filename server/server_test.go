// Copyright 2017 HootSuite Media Inc.
// SPDX-License-Identifier: Apache-2.0
// Modified hereafter by contributors to runatlantis/atlantis.

package server_test

import (
	"bytes"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/gorilla/mux"
	. "github.com/petergtz/pegomock/v4"
	"github.com/runatlantis/atlantis/cmd"
	"github.com/runatlantis/atlantis/server"
	"github.com/runatlantis/atlantis/server/controllers"
	events_controllers "github.com/runatlantis/atlantis/server/controllers/events"
	"github.com/runatlantis/atlantis/server/controllers/web_templates"
	tMocks "github.com/runatlantis/atlantis/server/controllers/web_templates/mocks"
	"github.com/runatlantis/atlantis/server/core/locking"
	lockMocks "github.com/runatlantis/atlantis/server/core/locking/mocks"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/jobs"
	"github.com/runatlantis/atlantis/server/logging"
	. "github.com/runatlantis/atlantis/testing"
	"go.uber.org/mock/gomock"
)

const (
	testAtlantisVersion = "1.0.0"
	testAtlantisUrl     = "http://example.com"
	testLockingDBType   = cmd.DefaultLockingDBType
	testGitHubHostName  = cmd.DefaultGHHostname
	testGitHubUser      = "user"
)

func TestNewServer_GitHubUser(t *testing.T) {
	t.Log("Run through NewServer constructor")
	tmpDir := t.TempDir()
	_, err := server.NewServer(
		server.UserConfig{
			DataDir:        tmpDir,
			AtlantisURL:    testAtlantisUrl,
			LockingDBType:  testLockingDBType,
			GithubHostname: testGitHubHostName,
			GithubUser:     testGitHubUser,
		}, server.Config{
			AtlantisVersion: testAtlantisVersion,
		},
	)
	Ok(t, err)
}

func TestNewServer_EnableDriftDetectionWiresServices(t *testing.T) {
	tmpDir := t.TempDir()
	s, err := server.NewServer(
		server.UserConfig{
			DataDir:              tmpDir,
			AtlantisURL:          testAtlantisUrl,
			LockingDBType:        testLockingDBType,
			GithubHostname:       testGitHubHostName,
			GithubUser:           testGitHubUser,
			APISecret:            "token",
			EnableDriftDetection: true,
			Experiments:          []string{"drift-detection"},
		}, server.Config{
			AtlantisVersion: testAtlantisVersion,
		},
	)
	Ok(t, err)

	Assert(t, s.APIController.DriftStorage != nil, "expected drift storage to be configured")
	Assert(t, s.APIController.RemediationService != nil, "expected remediation service to be configured")
	Assert(t, !s.APIController.EnableDriftRemediation, "expected drift remediation apply to require explicit opt-in")
	Assert(t, s.APIController.DriftWebhookSender != nil, "expected drift webhook sender to be configured")
	Equals(t, []string{"drift-detection"}, s.Experiments)
}

func TestNewServer_EnableDriftRemediationWiresApplyOptIn(t *testing.T) {
	tmpDir := t.TempDir()
	s, err := server.NewServer(
		server.UserConfig{
			DataDir:                tmpDir,
			AtlantisURL:            testAtlantisUrl,
			LockingDBType:          testLockingDBType,
			GithubHostname:         testGitHubHostName,
			GithubUser:             testGitHubUser,
			APISecret:              "token",
			EnableDriftDetection:   true,
			EnableDriftRemediation: true,
			Experiments:            []string{"drift-detection"},
		}, server.Config{
			AtlantisVersion: testAtlantisVersion,
		},
	)
	Ok(t, err)

	Assert(t, s.APIController.DriftStorage != nil, "expected drift storage to be configured")
	Assert(t, s.APIController.RemediationService != nil, "expected remediation service to be configured")
	Assert(t, s.APIController.EnableDriftRemediation, "expected drift remediation apply opt-in to be configured")
}

func TestNewServer_EnableDriftRemediationRequiresDriftDetection(t *testing.T) {
	tmpDir := t.TempDir()
	_, err := server.NewServer(
		server.UserConfig{
			DataDir:                tmpDir,
			AtlantisURL:            testAtlantisUrl,
			LockingDBType:          testLockingDBType,
			GithubHostname:         testGitHubHostName,
			GithubUser:             testGitHubUser,
			APISecret:              "token",
			EnableDriftRemediation: true,
			Experiments:            []string{"drift-detection"},
		}, server.Config{
			AtlantisVersion: testAtlantisVersion,
		},
	)
	ErrContains(t, "--enable-drift-remediation requires --enable-drift-detection", err)
}

// todo: test what happens if we set different flags. The generated config should be different.

func TestNewServer_ValidateTFDownloadMirror(t *testing.T) {
	_, err := server.NewServer(server.UserConfig{TFDownloadToken: "mirror-token"}, server.Config{})
	ErrEquals(t, "a custom --tf-download-url is required when Terraform mirror credentials are set", err)
}

func TestNewServer_InvalidAtlantisURL(t *testing.T) {
	tmpDir := t.TempDir()
	_, err := server.NewServer(server.UserConfig{
		DataDir:     tmpDir,
		AtlantisURL: "example.com",
	}, server.Config{
		AtlantisURLFlag: "atlantis-url",
	})
	ErrEquals(t, "parsing --atlantis-url flag \"example.com\": http or https must be specified", err)
}

func TestIndex_LockErr(t *testing.T) {
	t.Log("index should return a 503 if unable to list locks")
	ctrl := gomock.NewController(t)
	l := lockMocks.NewMockLocker(ctrl)
	l.EXPECT().List().Return(nil, errors.New("err"))
	s := server.Server{
		Locker: l,
	}
	req, _ := http.NewRequest("GET", "", bytes.NewBuffer(nil))
	w := httptest.NewRecorder()
	s.Index(w, req)
	ResponseContains(t, w, 503, "Could not retrieve locks: err")
}

func TestIndex_Success(t *testing.T) {
	t.Log("Index should render the index template successfully.")
	RegisterMockTestingT(t) // needed for pegomock TemplateWriter mock
	ctrl := gomock.NewController(t)
	l := lockMocks.NewMockLocker(ctrl)
	al := lockMocks.NewMockApplyLocker(ctrl)
	// These are the locks that we expect to be rendered.
	now := time.Now()
	locks := map[string]models.ProjectLock{
		"lkysow/atlantis-example/./default": {
			Pull: models.PullRequest{
				Num: 9,
			},
			Project: models.Project{
				RepoFullName: "lkysow/atlantis-example",
			},
			Time: now,
		},
	}
	l.EXPECT().List().Return(locks, nil)
	al.EXPECT().CheckApplyLock().Return(locking.ApplyCommandLock{}, nil)
	it := tMocks.NewMockTemplateWriter()
	r := mux.NewRouter()
	atlantisVersion := "0.3.1"
	// Need to create a lock route since the server expects this route to exist.
	r.NewRoute().Path("/lock").
		Queries("id", "{id}").Name(server.LockViewRouteName)
	u, err := url.Parse("https://example.com")
	Ok(t, err)
	s := server.Server{
		Locker:                  l,
		ApplyLocker:             al,
		IndexTemplate:           it,
		Router:                  r,
		AtlantisVersion:         atlantisVersion,
		AtlantisURL:             u,
		Logger:                  logging.NewNoopLogger(t),
		ProjectCmdOutputHandler: &jobs.NoopProjectOutputHandler{},
	}
	req, _ := http.NewRequest("GET", "", bytes.NewBuffer(nil))
	w := httptest.NewRecorder()
	s.Index(w, req)
	it.VerifyWasCalledOnce().Execute(w, web_templates.IndexData{
		ApplyLock: web_templates.ApplyLockData{
			Locked:        false,
			Time:          time.Time{},
			TimeFormatted: "0001-01-01 00:00:00",
		},
		Locks: []web_templates.LockIndexData{
			{
				LockPath:      "/lock?id=lkysow%252Fatlantis-example%252F.%252Fdefault",
				RepoFullName:  "lkysow/atlantis-example",
				PullNum:       9,
				Time:          now,
				TimeFormatted: now.Format("2006-01-02 15:04:05"),
			},
		},
		PullToJobMapping: []jobs.PullInfoWithJobIDs{},
		AtlantisVersion:  atlantisVersion,
	})
	ResponseContains(t, w, http.StatusOK, "")
}

func TestHealthz(t *testing.T) {
	s := server.Server{}
	req, _ := http.NewRequest("GET", "/healthz", bytes.NewBuffer(nil))
	w := httptest.NewRecorder()
	s.Healthz(w, req)

	resp := w.Result()
	defer resp.Body.Close()
	Equals(t, http.StatusOK, resp.StatusCode)
	body, _ := io.ReadAll(resp.Body)
	Equals(t, "application/json", resp.Header["Content-Type"][0])
	Equals(t,
		`{
  "status": "ok"
}`, string(body))
}

type mockRW struct{}

var _ http.ResponseWriter = mockRW{}
var mh = http.Header{}

func (w mockRW) WriteHeader(int)           {}
func (w mockRW) Write([]byte) (int, error) { return 0, nil }
func (w mockRW) Header() http.Header       { return mh }

var w = mockRW{}
var s = &server.Server{}

func BenchmarkHealthz(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		s.Healthz(w, nil)
	}
}

func TestGetCertificate(t *testing.T) {
	s := server.Server{}
	clientHelloInfo := &tls.ClientHelloInfo{}

	// Initial certificate load
	s.SSLCertFile = "../testdata/cert.pem"
	s.SSLKeyFile = "../testdata/key.pem"
	cert, err := s.GetSSLCertificate(clientHelloInfo)
	Ok(t, err)

	// Certificate reload
	s.SSLCertFile = "../testdata/cert2.pem"
	s.SSLKeyFile = "../testdata/key2.pem"
	s.CertLastRefreshTime = s.CertLastRefreshTime.Add(-1 * time.Second)
	s.KeyLastRefreshTime = s.KeyLastRefreshTime.Add(-1 * time.Second)
	newCert, err := s.GetSSLCertificate(clientHelloInfo)

	Ok(t, err)
	Assert(
		t,
		!bytes.Equal(bytes.Join(cert.Certificate, nil), bytes.Join(newCert.Certificate, nil)),
		"Certificate expected to rotate")
}

func TestParseAtlantisURL(t *testing.T) {
	cases := []struct {
		In     string
		ExpErr string
		ExpURL string
	}{
		// Valid URLs should work.
		{
			In:     "https://example.com",
			ExpURL: "https://example.com",
		},
		{
			In:     "http://example.com",
			ExpURL: "http://example.com",
		},
		{
			In:     "http://example.com/",
			ExpURL: "http://example.com",
		},
		{
			In:     "http://example.com",
			ExpURL: "http://example.com",
		},
		{
			In:     "http://example.com:4141",
			ExpURL: "http://example.com:4141",
		},
		{
			In:     "http://example.com:4141/",
			ExpURL: "http://example.com:4141",
		},
		{
			In:     "http://example.com/baseurl",
			ExpURL: "http://example.com/baseurl",
		},
		{
			In:     "http://example.com/baseurl/",
			ExpURL: "http://example.com/baseurl",
		},
		{
			In:     "http://example.com/baseurl/test",
			ExpURL: "http://example.com/baseurl/test",
		},

		// Must be valid URL.
		{
			In:     "::",
			ExpErr: "parse \"::\": missing protocol scheme",
		},

		// Must be absolute.
		{
			In:     "/hi",
			ExpErr: "http or https must be specified",
		},

		// Must have http or https scheme..
		{
			In:     "localhost/test",
			ExpErr: "http or https must be specified",
		},
		{
			In:     "http0://localhost/test",
			ExpErr: "http or https must be specified",
		},
	}

	for _, c := range cases {
		t.Run(c.In, func(t *testing.T) {
			act, err := server.ParseAtlantisURL(c.In)
			if c.ExpErr != "" {
				ErrEquals(t, c.ExpErr, err)
			} else {
				Ok(t, err)
				Equals(t, c.ExpURL, act.String())
			}
		})
	}
}

func TestSetupRoutes_APIRoutesRegistered(t *testing.T) {
	t.Log("All API routes should be registered after SetupRoutes()")

	s := server.Server{
		Router:              mux.NewRouter(),
		Experiments:         []string{"api", "drift-detection"},
		APIController:       &controllers.APIController{},
		StatusController:    &controllers.StatusController{},
		LocksController:     &controllers.LocksController{},
		GithubAppController: &controllers.GithubAppController{},
		JobsController:      &controllers.JobsController{},
		VCSEventsController: &events_controllers.VCSEventsController{},
		Logger:              logging.NewNoopLogger(t),
	}

	s.SetupRoutes()

	cases := []struct {
		method string
		path   string
	}{
		// Core API endpoints
		{"POST", "/api/plan"},
		{"POST", "/api/apply"},
		{"GET", "/api/locks"},
		// Drift detection endpoints
		{"GET", "/api/drift/status"},
		{"POST", "/api/drift/detect"},
		// Remediation endpoints
		{"GET", "/api/drift/remediate/some-id"},
		{"GET", "/api/drift/remediate"},
		{"POST", "/api/drift/remediate"},
	}

	for _, c := range cases {
		t.Run(c.method+" "+c.path, func(t *testing.T) {
			req, err := http.NewRequest(c.method, c.path, nil)
			Ok(t, err)

			var match mux.RouteMatch
			Assert(t, s.Router.Match(req, &match),
				"route %s %s should be registered but was not found", c.method, c.path)
		})
	}
}

func TestSetupRoutes_ProfilingRoutesRegistered(t *testing.T) {
	t.Log("All pprof profile routes should be reachable when EnableProfilingAPI is true")

	s := server.Server{
		Router:              mux.NewRouter(),
		APIController:       &controllers.APIController{},
		StatusController:    &controllers.StatusController{},
		LocksController:     &controllers.LocksController{},
		GithubAppController: &controllers.GithubAppController{},
		JobsController:      &controllers.JobsController{},
		VCSEventsController: &events_controllers.VCSEventsController{},
		Logger:              logging.NewNoopLogger(t),
		EnableProfilingAPI:  true,
	}

	s.SetupRoutes()

	// All 10 standard net/http/pprof profiles must be reachable when the
	// profiling API is enabled. Previously only 5 were registered (index,
	// cmdline, profile, symbol, trace) while the pprof.Index HTML page
	// linked to all 10 -- see issue #6626.
	cases := []struct {
		method string
		path   string
	}{
		{"GET", "/debug/pprof/"},
		{"GET", "/debug/pprof/cmdline"},
		{"GET", "/debug/pprof/profile"},
		{"GET", "/debug/pprof/symbol"},
		{"GET", "/debug/pprof/trace"},
		{"GET", "/debug/pprof/goroutine"},
		{"GET", "/debug/pprof/heap"},
		{"GET", "/debug/pprof/allocs"},
		{"GET", "/debug/pprof/block"},
		{"GET", "/debug/pprof/mutex"},
		{"GET", "/debug/pprof/threadcreate"},
	}

	for _, c := range cases {
		t.Run(c.method+" "+c.path, func(t *testing.T) {
			req, err := http.NewRequest(c.method, c.path, nil)
			Ok(t, err)

			var match mux.RouteMatch
			Assert(t, s.Router.Match(req, &match),
				"route %s %s should be registered but was not found", c.method, c.path)
		})
	}
}

func TestSetupRoutes_ProfilingRoutesDisabled(t *testing.T) {
	t.Log("pprof routes should NOT be reachable when EnableProfilingAPI is false")

	s := server.Server{
		Router:              mux.NewRouter(),
		APIController:       &controllers.APIController{},
		StatusController:    &controllers.StatusController{},
		LocksController:     &controllers.LocksController{},
		GithubAppController: &controllers.GithubAppController{},
		JobsController:      &controllers.JobsController{},
		VCSEventsController: &events_controllers.VCSEventsController{},
		Logger:              logging.NewNoopLogger(t),
		EnableProfilingAPI:  false,
	}

	s.SetupRoutes()

	cases := []struct {
		method string
		path   string
	}{
		{"GET", "/debug/pprof/"},
		{"GET", "/debug/pprof/cmdline"},
		{"GET", "/debug/pprof/profile"},
		{"GET", "/debug/pprof/symbol"},
		{"GET", "/debug/pprof/trace"},
		{"GET", "/debug/pprof/goroutine"},
		{"GET", "/debug/pprof/heap"},
		{"GET", "/debug/pprof/allocs"},
		{"GET", "/debug/pprof/block"},
		{"GET", "/debug/pprof/mutex"},
		{"GET", "/debug/pprof/threadcreate"},
	}

	for _, c := range cases {
		t.Run(c.method+" "+c.path, func(t *testing.T) {
			req, err := http.NewRequest(c.method, c.path, nil)
			Ok(t, err)

			var match mux.RouteMatch
			Assert(t, !s.Router.Match(req, &match),
				"route %s %s should NOT be registered when EnableProfilingAPI=false", c.method, c.path)
		})
	}
}
