// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package websocket

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/runatlantis/atlantis/server/logging"
	"github.com/stretchr/testify/require"
)

type testWSConn struct {
	bytes.Buffer
	writeCalls int
	failWrite  bool
	closeErr   error
	closed     bool
}

func (c *testWSConn) Read([]byte) (int, error) { return 0, io.EOF }
func (c *testWSConn) Write(p []byte) (int, error) {
	c.writeCalls++
	if c.failWrite && c.writeCalls > 1 {
		return 0, errors.New("write failed")
	}
	return c.Buffer.Write(p)
}
func (c *testWSConn) Close() error                     { c.closed = true; return c.closeErr }
func (c *testWSConn) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (c *testWSConn) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (c *testWSConn) SetDeadline(time.Time) error      { return nil }
func (c *testWSConn) SetReadDeadline(time.Time) error  { return nil }
func (c *testWSConn) SetWriteDeadline(time.Time) error { return nil }

type hijackingResponse struct {
	*httptest.ResponseRecorder
	conn *testWSConn
}

func (r *hijackingResponse) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return r.conn, bufio.NewReadWriter(bufio.NewReader(r.conn), bufio.NewWriter(r.conn)), nil
}

func wsUpgradeRequest() *http.Request {
	r := httptest.NewRequest(http.MethodGet, "http://example.com/", nil)
	r.Header.Set("Connection", "Upgrade")
	r.Header.Set("Upgrade", "websocket")
	r.Header.Set("Sec-WebSocket-Version", "13")
	r.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	return r
}

func TestWriter(t *testing.T) {
	t.Run("upgrade failure", func(t *testing.T) {
		writer := NewWriter(logging.NewNoopLogger(t), false)
		err := writer.Write(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), make(chan string))
		require.ErrorContains(t, err, "upgrading websocket connection")
	})
	for _, tc := range []struct {
		name      string
		failWrite bool
		closeErr  error
	}{
		{"message and close", false, nil},
		{"write error", true, nil},
		{"close error", false, errors.New("close failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := &testWSConn{failWrite: tc.failWrite, closeErr: tc.closeErr}
			response := &hijackingResponse{ResponseRecorder: httptest.NewRecorder(), conn: conn}
			input := make(chan string, 1)
			input <- "output"
			close(input)
			err := NewWriter(logging.NewNoopLogger(t), false).Write(response, wsUpgradeRequest(), input)
			if tc.failWrite {
				require.ErrorContains(t, err, "write failed")
			} else {
				require.NoError(t, err)
				require.True(t, conn.closed)
				require.Contains(t, conn.String(), "\x82\x08\routput\n")
			}
		})
	}
}
