// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package metrics_test

import (
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/common/expfmt"
	"github.com/runatlantis/atlantis/server/core/config/valid"
	"github.com/runatlantis/atlantis/server/metrics"
	"github.com/runatlantis/atlantis/server/metrics/metricstest"
	. "github.com/runatlantis/atlantis/testing"
	tally "github.com/uber-go/tally/v4"
	tallyprom "github.com/uber-go/tally/v4/prometheus"
)

func TestNewScope_PrometheusScrape(t *testing.T) {
	metricstest.IsolatePrometheusRegistry(t)
	cfg := valid.Metrics{Prometheus: &valid.Prometheus{Endpoint: "/metrics"}}
	scope, reporter, closer, err := metrics.NewScope(cfg, nil, "atlantis")
	Ok(t, err)
	Assert(t, scope.Capabilities().Tagging(), "Prometheus scope must support tagging")

	plan := scope.Tagged(map[string]string{
		"base_repo": "runatlantis/atlantis",
		"pr_number": "2687",
	}).SubScope("plan")
	success := plan.Counter(metrics.ExecutionSuccessMetric)
	success.Inc(2)
	success.Inc(1)
	plan.Timer(metrics.ExecutionTimeMetric).Record(1250 * time.Millisecond)
	projects := plan.Histogram("projects", tally.ValueBuckets{1, 5})
	projects.RecordValue(1)
	projects.RecordValue(5)
	// Closing the root scope flushes pending samples without waiting for a tick.
	Ok(t, closer.Close())

	handler := reporter.(tallyprom.Reporter).HTTPHandler()
	const protobuf = "application/vnd.google.protobuf; proto=io.prometheus.client.MetricFamily; encoding=delimited"
	for _, tc := range []struct {
		name   string
		accept string
		want   string
	}{
		{"default", "", "text/plain; version=0.0.4; charset=utf-8"},
		{"protobuf", protobuf, protobuf},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, cfg.Prometheus.Endpoint, nil)
			if tc.accept != "" {
				req.Header.Set("Accept", tc.accept)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			Equals(t, http.StatusOK, w.Code)

			// Newer clients also advertise a label escaping scheme.
			mediaType, params, err := mime.ParseMediaType(w.Header().Get("Content-Type"))
			Ok(t, err)
			wantType, wantParams, err := mime.ParseMediaType(tc.want)
			Ok(t, err)
			Equals(t, wantType, mediaType)
			for key, value := range wantParams {
				Equals(t, value, params[key])
			}

			decoder := expfmt.NewDecoder(w.Body, expfmt.ResponseFormat(w.Header()))
			got := make(map[string]*dto.Metric)
			for {
				var family dto.MetricFamily
				err := decoder.Decode(&family)
				if errors.Is(err, io.EOF) {
					break
				}
				Ok(t, err)
				if !strings.HasPrefix(family.GetName(), "atlantis_") {
					continue
				}
				Equals(t, 1, len(family.GetMetric()))
				metric := family.GetMetric()[0]
				labels := make(map[string]string)
				for _, label := range metric.GetLabel() {
					labels[label.GetName()] = label.GetValue()
				}
				Equals(t, map[string]string{"base_repo": "runatlantis_atlantis", "pr_number": "2687"}, labels)
				got[family.GetName()] = metric
			}

			Equals(t, 3.0, got["atlantis_plan_execution_success"].GetCounter().GetValue())
			timer := got["atlantis_plan_execution_time"].GetSummary()
			Equals(t, uint64(1), timer.GetSampleCount())
			Equals(t, 1.25, timer.GetSampleSum())
			histogram := got["atlantis_plan_projects"].GetHistogram()
			Equals(t, uint64(2), histogram.GetSampleCount())
			Equals(t, 6.0, histogram.GetSampleSum())
			buckets := make(map[float64]uint64)
			for _, bucket := range histogram.GetBucket() {
				buckets[bucket.GetUpperBound()] = bucket.GetCumulativeCount()
			}
			Equals(t, uint64(1), buckets[1])
			Equals(t, uint64(2), buckets[5])
		})
	}
}

func TestNewScope_StatsdReporterEmitsCounter(t *testing.T) {
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listening for statsd packet: %s", err)
	}
	defer conn.Close() // nolint: errcheck

	udpAddr, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok {
		t.Fatalf("expected UDP listener address, got %T", conn.LocalAddr())
	}

	scope, reporter, closer, err := metrics.NewScope(valid.Metrics{
		Statsd: &valid.Statsd{
			Host: udpAddr.IP.String(),
			Port: strconv.Itoa(udpAddr.Port),
		},
	}, nil, "test")
	if err != nil {
		t.Fatalf("got an error: %s", err.Error())
	}
	defer closer.Close() // nolint: errcheck
	if reporter == nil {
		t.Fatal("expected statsd reporter")
	}

	scope.Counter("events").Inc(1)

	buf := make([]byte, 1024)
	deadline := time.Now().Add(3 * time.Second)
	var packets []string
	for {
		if err := conn.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
			t.Fatalf("setting read deadline: %s", err)
		}
		n, _, err := conn.ReadFrom(buf)
		if err == nil {
			got := string(buf[:n])
			packets = append(packets, got)
			if strings.Contains(got, "test_events:1|c") {
				return
			}
			continue
		}
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() && time.Now().Before(deadline) {
			continue
		}
		t.Fatalf("reading statsd packet: %s; packets: %q", err, packets)
	}
}
