// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package metricstest

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/runatlantis/atlantis/server/logging"
	"github.com/runatlantis/atlantis/server/metrics"
	tally "github.com/uber-go/tally/v4"
)

// IsolatePrometheusRegistry gives Tally a fresh default registry for a non-parallel test.
func IsolatePrometheusRegistry(t *testing.T) *prometheus.Registry {
	t.Helper()
	registerer, gatherer := prometheus.DefaultRegisterer, prometheus.DefaultGatherer
	t.Cleanup(func() {
		prometheus.DefaultRegisterer, prometheus.DefaultGatherer = registerer, gatherer
	})
	registry := prometheus.NewRegistry()
	prometheus.DefaultRegisterer, prometheus.DefaultGatherer = registry, registry
	return registry
}

func NewLoggingScope(t *testing.T, logger logging.SimpleLogging, statsNamespace string) tally.Scope {
	t.Helper()
	scope, closer, err := metrics.NewLoggingScope(logger, "atlantis")
	if err != nil {
		t.Fatalf("failed to create metrics logging scope: %v", err)
	}
	t.Cleanup(func() {
		closer.Close()
	})
	return scope
}
