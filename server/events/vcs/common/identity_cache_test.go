// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package common_test

import (
	"errors"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/runatlantis/atlantis/server/events/vcs/common"
	"github.com/stretchr/testify/require"
)

func TestIdentityCache(t *testing.T) {
	var cache common.IdentityCache
	failure := errors.New("lookup failed")
	calls := 0
	lookup := func() (string, error) {
		calls++
		switch calls {
		case 1:
			return "", failure
		case 2:
			return "", nil
		default:
			return "identity", nil
		}
	}
	got, err := cache.Get("key", lookup)
	require.ErrorIs(t, err, failure)
	require.Empty(t, got)
	got, err = cache.Get("key", lookup)
	require.NoError(t, err)
	require.Empty(t, got)
	for range 2 {
		got, err = cache.Get("key", lookup)
		require.NoError(t, err)
		require.Equal(t, "identity", got)
	}
	require.Equal(t, 3, calls)
	got, err = cache.Get("other", func() (string, error) { return "other identity", nil })
	require.NoError(t, err)
	require.Equal(t, "other identity", got)
}

func TestIdentityCacheSharesInFlightLookup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var cache common.IdentityCache
		started := make(chan struct{})
		release := make(chan struct{})
		var wg sync.WaitGroup
		var results [2]string
		var errs [2]error
		calls := 0
		lookup := func() (string, error) {
			calls++
			close(started)
			<-release
			return "identity", nil
		}
		wg.Go(func() { results[0], errs[0] = cache.Get("key", lookup) })
		<-started
		wg.Go(func() { results[1], errs[1] = cache.Get("key", lookup) })
		synctest.Wait()
		other, err := cache.Get("other", func() (string, error) { return "other", nil })
		require.NoError(t, err)
		require.Equal(t, "other", other)
		close(release)
		wg.Wait()
		require.Equal(t, 1, calls)
		require.Equal(t, [2]string{"identity", "identity"}, results)
		require.NoError(t, errs[0])
		require.NoError(t, errs[1])
	})
}
