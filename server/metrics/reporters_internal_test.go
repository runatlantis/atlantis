// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"errors"
	"testing"
	"time"

	statsd5 "github.com/cactus/go-statsd-client/v5/statsd"
	statsd6 "github.com/cactus/go-statsd-client/v6/statsd"
	"github.com/runatlantis/atlantis/server/logging"
	"github.com/stretchr/testify/require"
	tally "github.com/uber-go/tally/v4"
)

type capturedLog struct {
	logging.SimpleLogging
	fields  []any
	message string
}

func (l *capturedLog) With(fields ...any) logging.SimpleLogging {
	l.fields = fields
	return l
}

func (l *capturedLog) Debug(message string, _ ...any) { l.message = message }

func TestLoggingReporter(t *testing.T) {
	log := &capturedLog{SimpleLogging: logging.NewNoopLogger(t)}
	reporter := newLoggingReporter(log)
	require.True(t, reporter.Capabilities().Reporting())
	require.True(t, reporter.Capabilities().Tagging())
	reporter.Flush()
	tags := map[string]string{"repo": "example"}
	reporter.ReportCounter("count", tags, 2)
	require.Equal(t, "counter", log.message)
	require.Equal(t, []any{"name", "count", "value", int64(2), "tags", tags, "type", "counter"}, log.fields)
	reporter.ReportGauge("gauge", tags, 1.5)
	require.Equal(t, "gauge", log.message)
	require.Equal(t, []any{"name", "gauge", "value", 1.5, "tags", tags, "type", "gauge"}, log.fields)
	reporter.ReportTimer("timer", tags, time.Second)
	require.Equal(t, "timer", log.message)
	require.Equal(t, []any{"name", "timer", "value", time.Second, "tags", tags, "type", "timer"}, log.fields)
	buckets := tally.ValueBuckets{1, 2}
	reporter.ReportHistogramValueSamples("hist", tags, buckets, 1, 2, 3)
	require.Equal(t, "histogram", log.message)
	require.Equal(t, []any{"name", "hist", "buckets", []float64{1, 2}, "bucketLowerBound", float64(1), "bucketUpperBound", float64(2), "samples", int64(3), "tags", tags, "type", "valueHistogram"}, log.fields)
	durations := tally.DurationBuckets{time.Second, 2 * time.Second}
	reporter.ReportHistogramDurationSamples("duration", tags, durations, time.Second, 2*time.Second, 4)
	require.Equal(t, "histogram", log.message)
	require.Equal(t, []any{"name", "duration", "buckets", durations.AsValues(), "bucketLowerBound", time.Second, "bucketUpperBound", 2 * time.Second, "samples", int64(4), "tags", tags, "type", "durationHistogram"}, log.fields)
}

type statsdCall struct {
	method string
	name   string
	value  any
	rate   float32
	tags   []statsd6.Tag
}

type recordingStatter struct {
	call    statsdCall
	err     error
	prefix  string
	child   *recordingStatter
	sampler statsd6.SamplerFunc
}

func (s *recordingStatter) record(method, name string, value any, rate float32, tags []statsd6.Tag) error {
	s.call = statsdCall{method, name, value, rate, tags}
	return s.err
}
func (s *recordingStatter) Inc(n string, v int64, r float32, tags ...statsd6.Tag) error {
	return s.record("inc", n, v, r, tags)
}
func (s *recordingStatter) Dec(n string, v int64, r float32, tags ...statsd6.Tag) error {
	return s.record("dec", n, v, r, tags)
}
func (s *recordingStatter) Gauge(n string, v int64, r float32, tags ...statsd6.Tag) error {
	return s.record("gauge", n, v, r, tags)
}
func (s *recordingStatter) GaugeDelta(n string, v int64, r float32, tags ...statsd6.Tag) error {
	return s.record("gaugeDelta", n, v, r, tags)
}
func (s *recordingStatter) Timing(n string, v int64, r float32, tags ...statsd6.Tag) error {
	return s.record("timing", n, v, r, tags)
}
func (s *recordingStatter) TimingDuration(n string, v time.Duration, r float32, tags ...statsd6.Tag) error {
	return s.record("timingDuration", n, v, r, tags)
}
func (s *recordingStatter) Set(n string, v string, r float32, tags ...statsd6.Tag) error {
	return s.record("set", n, v, r, tags)
}
func (s *recordingStatter) SetInt(n string, v int64, r float32, tags ...statsd6.Tag) error {
	return s.record("setInt", n, v, r, tags)
}
func (s *recordingStatter) Raw(n string, v string, r float32, tags ...statsd6.Tag) error {
	return s.record("raw", n, v, r, tags)
}
func (s *recordingStatter) NewSubStatter(prefix string) statsd6.SubStatter {
	s.prefix = prefix
	s.child = &recordingStatter{err: s.err}
	return s.child
}
func (s *recordingStatter) SetPrefix(prefix string)               { s.prefix = prefix }
func (s *recordingStatter) Close() error                          { return s.err }
func (s *recordingStatter) SetSamplerFunc(fn statsd6.SamplerFunc) { s.sampler = fn }

func TestStatsdV6Adapter(t *testing.T) {
	failure := errors.New("send failed")
	target := &recordingStatter{err: failure}
	adapter := newStatsdV6StatterAdapter(target)
	tags := []statsd5.Tag{{"env", "test"}, {"repo", "example"}}
	wantTags := []statsd6.Tag{{"env", "test"}, {"repo", "example"}}
	tests := []struct {
		name  string
		value any
		call  func() error
	}{
		{"inc", int64(3), func() error { return adapter.Inc("metric", 3, 0.5, tags...) }},
		{"dec", int64(3), func() error { return adapter.Dec("metric", 3, 0.5, tags...) }},
		{"gauge", int64(3), func() error { return adapter.Gauge("metric", 3, 0.5, tags...) }},
		{"gaugeDelta", int64(3), func() error { return adapter.GaugeDelta("metric", 3, 0.5, tags...) }},
		{"timing", int64(3), func() error { return adapter.Timing("metric", 3, 0.5, tags...) }},
		{"timingDuration", time.Second, func() error { return adapter.TimingDuration("metric", time.Second, 0.5, tags...) }},
		{"set", "value", func() error { return adapter.Set("metric", "value", 0.5, tags...) }},
		{"setInt", int64(3), func() error { return adapter.SetInt("metric", 3, 0.5, tags...) }},
		{"raw", "value", func() error { return adapter.Raw("metric", "value", 0.5, tags...) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.ErrorIs(t, tc.call(), failure)
			require.Equal(t, statsdCall{tc.name, "metric", tc.value, 0.5, wantTags}, target.call)
		})
	}
	require.Nil(t, convertStatsdTags(nil))
	adapter.SetPrefix("prefix")
	require.Equal(t, "prefix", target.prefix)
	require.ErrorIs(t, adapter.Close(), failure)
	child := adapter.NewSubStatter("child")
	require.Equal(t, "child", target.prefix)
	child.SetSamplerFunc(func(rate float32) bool { return rate == 0.5 })
	require.True(t, target.child.sampler(0.5))
	require.False(t, target.child.sampler(0.2))
	grandchild := child.NewSubStatter("grandchild")
	require.Equal(t, "grandchild", target.child.prefix)
	require.ErrorIs(t, grandchild.Inc("nested", 1, 1), failure)
	require.Equal(t, statsdCall{"inc", "nested", int64(1), 1, nil}, target.child.child.call)
}
