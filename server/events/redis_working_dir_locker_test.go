// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package events_test

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/runatlantis/atlantis/server/events"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/logging"
	. "github.com/runatlantis/atlantis/testing"
)

// fakeClock is a manually advanced clock for lease expiry tests.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Unix(1_700_000_000, 0)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func newRedisClient(t *testing.T) (*miniredis.Miniredis, redis.UniversalClient) {
	t.Helper()
	s := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: s.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return s, client
}

func newRedisLocker(t *testing.T, client redis.UniversalClient, opts events.RedisWorkingDirLockerOptions) *events.RedisWorkingDirLocker {
	t.Helper()
	return events.NewRedisWorkingDirLockerWithOptions(client, logging.NewNoopLogger(t), opts)
}

// TestWorkingDirLockerContract runs the same scenarios against every
// WorkingDirLocker implementation, so the Redis-backed locker behaves exactly
// like the in-memory one inside a single instance.
func TestWorkingDirLockerContract(t *testing.T) {
	impls := map[string]func(t *testing.T) events.WorkingDirLocker{
		"default": func(_ *testing.T) events.WorkingDirLocker {
			return events.NewDefaultWorkingDirLocker()
		},
		"redis": func(t *testing.T) events.WorkingDirLocker {
			_, client := newRedisClient(t)
			return events.NewRedisWorkingDirLocker(client, logging.NewNoopLogger(t))
		},
	}

	for name, newLocker := range impls {
		t.Run(name, func(t *testing.T) {
			t.Run("same workspace conflicts and unlock frees it", func(t *testing.T) {
				locker := newLocker(t)
				unlock, err := locker.TryLock(repo, 1, workspace, path, projectName, command.Plan, events.WorkingDirLockMetadata{})
				Ok(t, err)
				_, err = locker.TryLock(repo, 1, workspace, path, projectName, command.Apply, events.WorkingDirLockMetadata{})
				ErrEquals(t, "cannot run \"apply\": the default workspace at path . is currently locked for this pull request by \"plan\".\n"+
					"Wait until the previous command is complete and try again", err)
				unlock()
				unlock() // unlocking twice is harmless
				_, err = locker.TryLock(repo, 1, workspace, path, projectName, command.Apply, events.WorkingDirLockMetadata{})
				Ok(t, err)
			})

			t.Run("different workspace, path, project, pull and repo do not conflict", func(t *testing.T) {
				locker := newLocker(t)
				_, err := locker.TryLock(repo, 1, workspace, path, projectName, command.Plan, events.WorkingDirLockMetadata{})
				Ok(t, err)
				_, err = locker.TryLock(repo, 1, "other-workspace", path, projectName, command.Plan, events.WorkingDirLockMetadata{})
				Ok(t, err)
				_, err = locker.TryLock(repo, 1, workspace, "other/path", projectName, command.Plan, events.WorkingDirLockMetadata{})
				Ok(t, err)
				_, err = locker.TryLock(repo, 1, workspace, path, "other-project", command.Plan, events.WorkingDirLockMetadata{})
				Ok(t, err)
				_, err = locker.TryLock(repo, 2, workspace, path, projectName, command.Plan, events.WorkingDirLockMetadata{})
				Ok(t, err)
				_, err = locker.TryLock("other/repo", 1, workspace, path, projectName, command.Plan, events.WorkingDirLockMetadata{})
				Ok(t, err)
			})

			t.Run("commit metadata is reported", func(t *testing.T) {
				locker := newLocker(t)
				_, err := locker.TryLock(repo, 1, workspace, path, projectName, command.Plan, events.WorkingDirLockMetadata{HeadCommit: "0123456789abcdef"})
				Ok(t, err)
				_, err = locker.TryLock(repo, 1, workspace, path, projectName, command.Apply, events.WorkingDirLockMetadata{})
				ErrContains(t, "by \"plan\" for commit 0123456.", err)
			})

			t.Run("pull lock is blocked by a running plan and blocks a second pull lock", func(t *testing.T) {
				locker := newLocker(t)
				unlockPlan, err := locker.TryLock(repo, 1, workspace, path, projectName, command.Plan, events.WorkingDirLockMetadata{})
				Ok(t, err)
				Assert(t, locker.HasCommandLock(repo, 1, command.Plan), "expected an active plan lock")
				Assert(t, !locker.HasCommandLock(repo, 1, command.Apply), "did not expect an apply lock")
				_, err = locker.TryLockPull(repo, 1, command.Apply, events.WorkingDirLockMetadata{})
				ErrContains(t, "pull request 1 is currently locked by \"plan\"", err)

				unlockPlan()
				unlockApply, err := locker.TryLockPull(repo, 1, command.Apply, events.WorkingDirLockMetadata{})
				Ok(t, err)
				_, err = locker.TryLockPull(repo, 1, command.Apply, events.WorkingDirLockMetadata{})
				ErrContains(t, "pull request 1 is currently locked by \"apply\"", err)
				unlockApply()
				_, err = locker.TryLockPull(repo, 1, command.Apply, events.WorkingDirLockMetadata{})
				Ok(t, err)
			})

			t.Run("nested repo names do not cross-match", func(t *testing.T) {
				locker := newLocker(t)
				_, err := locker.TryLockPull("group/repo/1", 2, command.Plan, events.WorkingDirLockMetadata{})
				Ok(t, err)
				Assert(t, !locker.HasCommandLock("group/repo", 1, command.Plan), "did not expect parent repo/pull prefix to match")
				_, err = locker.TryLockPull("group/repo", 1, command.Apply, events.WorkingDirLockMetadata{})
				Ok(t, err)
			})

			t.Run("UnlockByPull frees every lock of that pull only", func(t *testing.T) {
				locker := newLocker(t)
				_, err := locker.TryLock(repo, 1, workspace, path, projectName, command.Plan, events.WorkingDirLockMetadata{})
				Ok(t, err)
				_, err = locker.TryLock(repo, 2, workspace, path, projectName, command.Plan, events.WorkingDirLockMetadata{})
				Ok(t, err)
				locker.UnlockByPull(repo, 1)
				_, err = locker.TryLock(repo, 1, workspace, path, projectName, command.Apply, events.WorkingDirLockMetadata{})
				Ok(t, err)
				_, err = locker.TryLock(repo, 2, workspace, path, projectName, command.Apply, events.WorkingDirLockMetadata{})
				ErrContains(t, "currently locked", err)
			})
		})
	}
}

// Two Atlantis instances sharing one Redis must serialize commands on the same
// pull request.
func TestRedisWorkingDirLocker_SerializesAcrossInstances(t *testing.T) {
	_, client := newRedisClient(t)
	instanceA := newRedisLocker(t, client, events.RedisWorkingDirLockerOptions{})
	instanceB := newRedisLocker(t, client, events.RedisWorkingDirLockerOptions{})

	unlockA, err := instanceA.TryLock(repo, 1, workspace, path, projectName, command.Plan, events.WorkingDirLockMetadata{})
	Ok(t, err)
	_, err = instanceB.TryLock(repo, 1, workspace, path, projectName, command.Apply, events.WorkingDirLockMetadata{})
	ErrContains(t, "currently locked for this pull request by \"plan\"", err)
	Assert(t, instanceB.HasCommandLock(repo, 1, command.Plan), "instance B should see instance A's plan")

	unlockA()
	_, err = instanceB.TryLock(repo, 1, workspace, path, projectName, command.Apply, events.WorkingDirLockMetadata{})
	Ok(t, err)
}

// Many instances racing for the same lock: exactly one wins.
func TestRedisWorkingDirLocker_ConcurrentAcquireHasOneWinner(t *testing.T) {
	_, client := newRedisClient(t)
	const instances = 10
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range instances {
		wg.Go(func() {
			locker := newRedisLocker(t, client, events.RedisWorkingDirLockerOptions{})
			if _, err := locker.TryLock(repo, 1, workspace, path, projectName, command.Plan, events.WorkingDirLockMetadata{}); err == nil {
				wins.Add(1)
			}
		})
	}
	wg.Wait()
	Equals(t, int32(1), wins.Load())
}

// A lock held by an instance that died (and so stopped renewing) expires after
// the lease instead of blocking the pull request forever.
func TestRedisWorkingDirLocker_ExpiresWhenHolderStopsRenewing(t *testing.T) {
	_, client := newRedisClient(t)
	clock := newFakeClock()
	opts := events.RedisWorkingDirLockerOptions{Lease: time.Hour, Now: clock.Now}
	crashed := newRedisLocker(t, client, opts)
	survivor := newRedisLocker(t, client, opts)

	_, err := crashed.TryLock(repo, 1, workspace, path, projectName, command.Apply, events.WorkingDirLockMetadata{})
	Ok(t, err)

	clock.Advance(59 * time.Minute)
	_, err = survivor.TryLock(repo, 1, workspace, path, projectName, command.Plan, events.WorkingDirLockMetadata{})
	ErrContains(t, "currently locked", err)

	clock.Advance(2 * time.Minute)
	Assert(t, !survivor.HasCommandLock(repo, 1, command.Apply), "expired lock should not count")
	_, err = survivor.TryLock(repo, 1, workspace, path, projectName, command.Plan, events.WorkingDirLockMetadata{})
	Ok(t, err)
}

// A live holder renews its lease, so the lock outlives the original lease.
func TestRedisWorkingDirLocker_RenewsWhileHeld(t *testing.T) {
	_, client := newRedisClient(t)
	const lease = 300 * time.Millisecond
	holder := newRedisLocker(t, client, events.RedisWorkingDirLockerOptions{Lease: lease})
	other := newRedisLocker(t, client, events.RedisWorkingDirLockerOptions{Lease: lease})

	unlock, err := holder.TryLock(repo, 1, workspace, path, projectName, command.Apply, events.WorkingDirLockMetadata{})
	Ok(t, err)
	defer unlock()

	time.Sleep(3 * lease)
	_, err = other.TryLock(repo, 1, workspace, path, projectName, command.Plan, events.WorkingDirLockMetadata{})
	ErrContains(t, "currently locked", err)
}

// After a lock expired and was taken by someone else, the original holder's
// unlock must not delete the new owner's lock.
func TestRedisWorkingDirLocker_UnlockDoesNotReleaseAnotherOwnersLock(t *testing.T) {
	_, client := newRedisClient(t)
	clock := newFakeClock()
	opts := events.RedisWorkingDirLockerOptions{Lease: time.Hour, Now: clock.Now}
	stale := newRedisLocker(t, client, opts)
	current := newRedisLocker(t, client, opts)

	unlockStale, err := stale.TryLock(repo, 1, workspace, path, projectName, command.Plan, events.WorkingDirLockMetadata{})
	Ok(t, err)
	clock.Advance(2 * time.Hour)
	_, err = current.TryLock(repo, 1, workspace, path, projectName, command.Apply, events.WorkingDirLockMetadata{})
	Ok(t, err)

	unlockStale()
	Assert(t, current.HasCommandLock(repo, 1, command.Apply), "the new owner's lock must survive the stale unlock")
}

// Cancelling a pull request on one instance releases locks held by another.
func TestRedisWorkingDirLocker_UnlockByPullAcrossInstances(t *testing.T) {
	_, client := newRedisClient(t)
	instanceA := newRedisLocker(t, client, events.RedisWorkingDirLockerOptions{})
	instanceB := newRedisLocker(t, client, events.RedisWorkingDirLockerOptions{})

	_, err := instanceA.TryLock(repo, 1, workspace, path, projectName, command.Plan, events.WorkingDirLockMetadata{})
	Ok(t, err)
	instanceB.UnlockByPull(repo, 1)
	_, err = instanceB.TryLock(repo, 1, workspace, path, projectName, command.Plan, events.WorkingDirLockMetadata{})
	Ok(t, err)
}

// All locks of a pull request share one hash-tagged key, so every operation is
// single-key and works with Redis Cluster.
func TestRedisWorkingDirLocker_UsesOneHashTaggedKeyPerPull(t *testing.T) {
	s, client := newRedisClient(t)
	locker := newRedisLocker(t, client, events.RedisWorkingDirLockerOptions{})

	_, err := locker.TryLock(repo, 1, workspace, path, projectName, command.Plan, events.WorkingDirLockMetadata{})
	Ok(t, err)
	_, err = locker.TryLock(repo, 1, "other-workspace", path, projectName, command.Plan, events.WorkingDirLockMetadata{})
	Ok(t, err)
	_, err = locker.TryLock(repo, 2, workspace, path, projectName, command.Plan, events.WorkingDirLockMetadata{})
	Ok(t, err)

	Equals(t, []string{
		"atlantis:workingdirlock:{10:repo/owner/1/}",
		"atlantis:workingdirlock:{10:repo/owner/2/}",
	}, s.Keys())
	Assert(t, s.TTL("atlantis:workingdirlock:{10:repo/owner/1/}") > 0, "expected the pull's key to expire if nobody renews it")
}

// When Redis is unreachable the lock is refused with an error instead of being
// silently granted.
func TestRedisWorkingDirLocker_RedisDownFailsClosed(t *testing.T) {
	s := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: s.Addr(), MaxRetries: -1, DialTimeout: 100 * time.Millisecond})
	t.Cleanup(func() { _ = client.Close() })
	locker := newRedisLocker(t, client, events.RedisWorkingDirLockerOptions{})
	s.Close()

	_, err := locker.TryLock(repo, 1, workspace, path, projectName, command.Plan, events.WorkingDirLockMetadata{})
	ErrContains(t, "acquiring working dir lock for repo/owner#1 in redis", err)
	_, err = locker.TryLockPull(repo, 1, command.Apply, events.WorkingDirLockMetadata{})
	ErrContains(t, "acquiring working dir lock", err)
	Assert(t, !locker.HasCommandLock(repo, 1, command.Plan), "unreadable redis reports no lock")
}
