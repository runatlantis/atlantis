// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package websocket

import (
	"testing"
	"time"

	. "github.com/runatlantis/atlantis/testing"
)

// SetPongWait shortens the keepalive timing so tests do not wait a minute.
// The ping period keeps the production ratio of at most half the pong wait.
func (w *Writer) SetPongWait(d time.Duration) {
	w.pongWait = d
	w.pingPeriod = d / 2
}

// CheckOriginFunc exposes checkOriginFunc to the external Multiplexor tests.
var CheckOriginFunc = checkOriginFunc

// A ping must leave the pong plenty of time to come back, and must be
// frequent enough for the common 60s idle timeouts of ALB and nginx.
func TestKeepaliveTimingDefaults(t *testing.T) {
	Assert(t, defaultPingPeriod*2 <= defaultPongWait,
		"ping period %s leaves less than half of pong wait %s for the pong", defaultPingPeriod, defaultPongWait)
	Assert(t, defaultPingPeriod <= 30*time.Second,
		"ping period %s is too close to 60s proxy idle timeouts", defaultPingPeriod)
}
