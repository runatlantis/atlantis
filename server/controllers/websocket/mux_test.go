// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package websocket_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	ws "github.com/runatlantis/atlantis/server/controllers/websocket"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/jobs"
	"github.com/runatlantis/atlantis/server/logging"
	. "github.com/runatlantis/atlantis/testing"
)

func wsHandler(t *testing.T, checkOrigin bool) http.HandlerFunc {
	upgrader := websocket.Upgrader{
		CheckOrigin: ws.CheckOriginFunc(checkOrigin),
	}
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Log("upgrade:", err)
			return
		}
		defer c.Close()
	}
}

func TestCheckOriginFunc(t *testing.T) {

	tests := []struct {
		name        string
		checkOrigin bool
		origin      string
		host        string
		wantErr     bool
	}{
		{"same origin", true, "http://example.com/", "example.com", false},
		{"same origin with port", true, "http://example.com:8080/", "example.com:8080", false},
		{"fail with different origin", true, "http://example.net/", "example.com", true},
		{"success with same origin without check", false, "http://example.com/", "example.com", false},
		{"success with different origin without check", false, "http://example.net/", "example.com", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := httptest.NewServer(wsHandler(t, tt.checkOrigin))
			u, _ := url.Parse(s.URL)
			u.Path = "/"
			u.Scheme = "ws"
			header := http.Header{
				"Origin": []string{tt.origin},
				"Host":   []string{tt.host},
			}
			c, _, err := websocket.DefaultDialer.Dial(u.String(), header)
			if err == nil {
				defer c.Close()
			}
			if (err != nil) != tt.wantErr {
				t.Errorf("websocket dial error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}

}

type jobKey struct{ err error }

func (k jobKey) Generate(*http.Request) (string, error) { return "job", k.err }

type completedJob struct {
	exists       bool
	deregistered chan struct{}
}

func (j completedJob) IsKeyExists(string) bool { return j.exists }

func (j completedJob) Register(_ string, output chan string, _ <-chan struct{}) {
	output <- "hook output"
	close(output)
}

func (j completedJob) Deregister(_ string, _ chan string) { close(j.deregistered) }

func TestMultiplexorCompletedJobClose(t *testing.T) {
	registry := completedJob{exists: true, deregistered: make(chan struct{})}
	mux := ws.NewMultiplexor(logging.NewNoopLogger(t), jobKey{}, registry, false)
	done := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		done <- mux.Handle(rw, r)
	}))
	defer server.Close()
	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	Ok(t, err)
	defer client.Close()
	Ok(t, client.SetReadDeadline(time.Now().Add(5*time.Second)))
	kind, msg, err := client.ReadMessage()
	Ok(t, err)
	Equals(t, websocket.BinaryMessage, kind)
	Equals(t, "\rhook output\n", string(msg))
	_, _, err = client.ReadMessage()
	Assert(t, websocket.IsCloseError(err, 1000), "expected Close(1000), got %v", err)
	select {
	case err := <-done:
		Ok(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("multiplexor did not finish")
	}
	select {
	case <-registry.deregistered:
	default:
		t.Fatal("receiver was not deregistered")
	}
}

func TestMultiplexorInvalidJob(t *testing.T) {
	for _, tc := range []struct {
		name   string
		keyErr error
		want   string
	}{
		{"unknown job", nil, "invalid key"},
		{"invalid key", errors.New("missing job id"), "generating partition key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mux := ws.NewMultiplexor(logging.NewNoopLogger(t), jobKey{tc.keyErr}, completedJob{}, false)
			err := mux.Handle(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
			ErrContains(t, tc.want, err)
			Assert(t, !ws.IsResponseCommitted(err), "pre-upgrade errors leave the response to the caller")
		})
	}
}

// gatedRegistry delays the backfill until the test opens the gate, so the
// client can leave before the backfill fills the multiplexor's buffer.
type gatedRegistry struct {
	*jobs.AsyncProjectCommandOutputHandler
	gate     chan struct{}
	returned chan struct{}
}

func (r gatedRegistry) Register(key string, ch chan string, done <-chan struct{}) {
	defer close(r.returned)
	<-r.gate
	r.AsyncProjectCommandOutputHandler.Register(key, ch, done)
}

// A tab closed mid-backfill must not leave Register blocked on a buffer
// that nobody reads any more.
func TestMultiplexorClientLeavesDuringBackfill(t *testing.T) {
	output := make(chan *jobs.ProjectCmdOutputLine)
	handler := jobs.NewAsyncProjectCommandOutputHandler(output, logging.NewNoopLogger(t)).(*jobs.AsyncProjectCommandOutputHandler)
	go handler.Handle()
	defer close(output)
	const lines = 1500 // more than the multiplexor's 1000-slot buffer
	for range lines {
		handler.Send(command.ProjectContext{JobID: "job"}, "line", false)
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(handler.GetProjectOutputBuffer("job").Buffer) < lines {
		if time.Now().After(deadline) {
			t.Fatalf("buffer never reached %d lines", lines)
		}
		time.Sleep(time.Millisecond)
	}

	registry := gatedRegistry{handler, make(chan struct{}), make(chan struct{})}
	mux := ws.NewMultiplexor(logging.NewNoopLogger(t), jobKey{}, registry, false)
	handled := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		handled <- mux.Handle(rw, r)
	}))
	defer server.Close()
	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	Ok(t, err)
	defer client.Close()
	Ok(t, client.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(1001, ""), time.Now().Add(time.Second)))
	select {
	case err := <-handled:
		Ok(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("multiplexor did not finish after the client left")
	}

	close(registry.gate)
	select {
	case <-registry.returned:
	case <-time.After(5 * time.Second):
		t.Fatal("Register leaked: blocked on backfill after the client left")
	}
}

func TestMultiplexorUpgradeFailureCommitsResponse(t *testing.T) {
	registry := completedJob{exists: true, deregistered: make(chan struct{})}
	mux := ws.NewMultiplexor(logging.NewNoopLogger(t), jobKey{}, registry, false)
	rec := httptest.NewRecorder()
	err := mux.Handle(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	ErrContains(t, "upgrading websocket connection", err)
	Assert(t, ws.IsResponseCommitted(err), "the upgrader already wrote the response")
	Equals(t, http.StatusBadRequest, rec.Code)
}
