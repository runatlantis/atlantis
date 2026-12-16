// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/cactus/go-statsd-client/v6/statsd"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	dto "github.com/prometheus/client_model/go"
	"github.com/runatlantis/atlantis/server/core/config/valid"
	"github.com/runatlantis/atlantis/server/logging"
	tally "github.com/uber-go/tally/v4"
	tallyprom "github.com/uber-go/tally/v4/prometheus"
	tallystatsd "github.com/uber-go/tally/v4/statsd"
)

func NewLoggingScope(logger logging.SimpleLogging, statsNamespace string) (tally.Scope, io.Closer, error) {
	scope, _, closer, err := NewScope(valid.Metrics{}, logger, statsNamespace)
	return scope, closer, err
}

func NewScope(cfg valid.Metrics, logger logging.SimpleLogging, statsNamespace string) (tally.Scope, tally.BaseStatsReporter, io.Closer, error) {
	reporter, err := newReporter(cfg, logger)

	if err != nil {
		return nil, nil, nil, fmt.Errorf("initializing stats reporter: %w", err)
	}

	scopeOpts := tally.ScopeOptions{
		Prefix:          statsNamespace,
		SanitizeOptions: &tallyprom.DefaultSanitizerOpts,
	}

	if r, ok := reporter.(tally.StatsReporter); ok {
		scopeOpts.Reporter = r
	} else if r, ok := reporter.(tally.CachedStatsReporter); ok {
		scopeOpts.CachedReporter = r
		scopeOpts.Separator = tallyprom.DefaultSeparator
	}

	scope, closer := tally.NewRootScope(scopeOpts, time.Second)
	return scope, reporter, closer, nil
}

func newReporter(cfg valid.Metrics, logger logging.SimpleLogging) (tally.BaseStatsReporter, error) {

	// return statsd metrics if configured
	if cfg.Statsd != nil {
		return newStatsReporter(cfg)
	}

	// return prometheus metrics if configured
	if cfg.Prometheus != nil {
		return tallyprom.NewReporter(tallyprom.Options{
			Gatherer: withRuntimeMetrics(prometheus.DefaultGatherer),
		}), nil
	}

	// return logging reporter and proceed
	return newLoggingReporter(logger), nil

}

// withRuntimeMetrics keeps the full runtime/metrics set exposed by client_golang
// v1.12 without replacing the process-wide Go collector or other registrations.
func withRuntimeMetrics(defaults prometheus.Gatherer) prometheus.Gatherer {
	runtime := prometheus.NewRegistry()
	runtime.MustRegister(collectors.NewGoCollector(
		collectors.WithGoCollectorRuntimeMetrics(collectors.MetricsAll),
		collectors.WithGoCollectorMemStatsMetricsDisabled(),
	))
	return prometheus.GathererFunc(func() ([]*dto.MetricFamily, error) {
		registered, err := defaults.Gather()
		if err != nil {
			return registered, err
		}
		extra, err := runtime.Gather()
		if err != nil {
			return registered, err
		}

		// Gather returns sorted families. Keep the registered version on overlap.
		out := make([]*dto.MetricFamily, 0, len(registered)+len(extra))
		for _, family := range extra {
			for len(registered) > 0 && registered[0].GetName() < family.GetName() {
				out = append(out, registered[0])
				registered = registered[1:]
			}
			if len(registered) == 0 || registered[0].GetName() != family.GetName() {
				out = append(out, family)
			}
		}
		return append(out, registered...), nil
	})
}

func newStatsReporter(cfg valid.Metrics) (tally.StatsReporter, error) {

	statsdCfg := cfg.Statsd

	client, err := statsd.NewClientWithConfig(&statsd.ClientConfig{
		Address: strings.Join([]string{statsdCfg.Host, statsdCfg.Port}, ":"),
	})

	if err != nil {
		return nil, fmt.Errorf("initializing statsd client: %w", err)
	}

	return tallystatsd.NewReporter(newStatsdV6StatterAdapter(client), tallystatsd.Options{}), nil
}
