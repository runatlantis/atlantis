// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/logging"
)

const (
	// DefaultRedisWorkingDirLockLease is how long a working dir lock stays
	// valid without being renewed. A holder renews it every third of the
	// lease, so a crashed or killed Atlantis instance blocks the pull request
	// for at most this long.
	DefaultRedisWorkingDirLockLease = 60 * time.Second

	redisWorkingDirLockKeyPrefix = "atlantis:workingdirlock:"
	// redisWorkingDirLockTxRetries bounds the optimistic transaction retries
	// when another instance modifies the same pull request's locks.
	redisWorkingDirLockTxRetries = 20
	redisWorkingDirLockOpTimeout = 5 * time.Second
)

// RedisWorkingDirLockerOptions tunes a RedisWorkingDirLocker. Zero values use
// the defaults.
type RedisWorkingDirLockerOptions struct {
	// Lease is how long a lock stays valid without being renewed.
	Lease time.Duration
	// Now returns the current time. It is used for lease expiry so tests can
	// control the clock.
	Now func() time.Time
}

// RedisWorkingDirLocker implements WorkingDirLocker on top of Redis so that
// several Atlantis instances sharing one data dir (and one Redis locking
// database) serialize commands on the same pull request, exactly like
// DefaultWorkingDirLocker does inside a single instance.
//
// All locks of one pull request live in a single Redis hash whose key carries
// a hash tag, so every operation touches one key and works with Redis Cluster.
// Each lock is a lease: it records its owner and an expiry time, the holder
// renews it in the background, and readers ignore expired entries. A lock held
// by an instance that dies is therefore released after the lease runs out
// instead of blocking the pull request forever.
type RedisWorkingDirLocker struct {
	client redis.UniversalClient
	logger logging.SimpleLogging
	lease  time.Duration
	now    func() time.Time
}

// redisWorkingDirLockEntry is the JSON value stored for one lock.
type redisWorkingDirLockEntry struct {
	Command   command.Name           `json:"command"`
	Metadata  WorkingDirLockMetadata `json:"metadata"`
	Owner     string                 `json:"owner"`
	ExpiresAt int64                  `json:"expires_at_unix_ms"`
}

// NewRedisWorkingDirLocker returns a RedisWorkingDirLocker with the default
// lease.
func NewRedisWorkingDirLocker(client redis.UniversalClient, logger logging.SimpleLogging) *RedisWorkingDirLocker {
	return NewRedisWorkingDirLockerWithOptions(client, logger, RedisWorkingDirLockerOptions{})
}

// NewRedisWorkingDirLockerWithOptions returns a RedisWorkingDirLocker tuned by
// opts.
func NewRedisWorkingDirLockerWithOptions(client redis.UniversalClient, logger logging.SimpleLogging, opts RedisWorkingDirLockerOptions) *RedisWorkingDirLocker {
	if opts.Lease <= 0 {
		opts.Lease = DefaultRedisWorkingDirLockLease
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &RedisWorkingDirLocker{
		client: client,
		logger: logger,
		lease:  opts.Lease,
		now:    opts.Now,
	}
}

func (r *RedisWorkingDirLocker) TryLock(repoFullName string, pullNum int, workspace string, path string, projectName string, cmdName command.Name, metadata WorkingDirLockMetadata) (func(), error) {
	field := workingDirWorkspaceKey(repoFullName, pullNum, workspace, path, projectName)
	return r.acquire(repoFullName, pullNum, field, cmdName, metadata, func(locks lockTable) error {
		return locks.workspaceConflict(field, workspace, path, cmdName)
	})
}

func (r *RedisWorkingDirLocker) TryLockPull(repoFullName string, pullNum int, cmdName command.Name, metadata WorkingDirLockMetadata) (func(), error) {
	field := workingDirPullKey(repoFullName, pullNum)
	return r.acquire(repoFullName, pullNum, field, cmdName, metadata, func(locks lockTable) error {
		return locks.pullConflict(repoFullName, pullNum, cmdName, metadata)
	})
}

// HasCommandLock reports whether the pull request has an active lock for
// cmdName. If Redis cannot be read it logs the error and returns false; the
// TryLock that callers run next fails with the same error.
func (r *RedisWorkingDirLocker) HasCommandLock(repoFullName string, pullNum int, cmdName command.Name) bool {
	ctx, cancel := context.WithTimeout(context.Background(), redisWorkingDirLockOpTimeout)
	defer cancel()
	locks, _, err := r.load(ctx, r.client, redisWorkingDirLockKey(repoFullName, pullNum))
	if err != nil {
		r.logger.Err("reading working dir locks for %s#%d from redis: %s", repoFullName, pullNum, err)
		return false
	}
	_, exists := locks.findCommandLock(repoFullName, pullNum, cmdName, "")
	return exists
}

// UnlockByPull removes every lock of the pull request, including locks held by
// other instances. Their holders notice on their next renewal.
func (r *RedisWorkingDirLocker) UnlockByPull(repoFullName string, pullNum int) {
	ctx, cancel := context.WithTimeout(context.Background(), redisWorkingDirLockOpTimeout)
	defer cancel()
	if err := r.client.Del(ctx, redisWorkingDirLockKey(repoFullName, pullNum)).Err(); err != nil {
		r.logger.Err("removing working dir locks for %s#%d from redis: %s", repoFullName, pullNum, err)
	}
}

// acquire takes the lock stored under field when conflict reports no
// conflict, and starts renewing it. The check and the write run in one
// optimistic transaction on the pull request's key.
func (r *RedisWorkingDirLocker) acquire(repoFullName string, pullNum int, field string, cmdName command.Name, metadata WorkingDirLockMetadata, conflict func(lockTable) error) (func(), error) {
	key := redisWorkingDirLockKey(repoFullName, pullNum)
	entry := redisWorkingDirLockEntry{
		Command:  cmdName,
		Metadata: metadata,
		Owner:    uuid.NewString(),
	}

	ctx, cancel := context.WithTimeout(context.Background(), redisWorkingDirLockOpTimeout)
	defer cancel()

	var lockErr error
	err := r.transact(ctx, key, func(tx *redis.Tx) ([]func(redis.Pipeliner), error) {
		lockErr = nil
		locks, expired, err := r.load(ctx, tx, key)
		if err != nil {
			return nil, err
		}
		if lockErr = conflict(locks); lockErr != nil {
			if len(expired) == 0 {
				return nil, nil
			}
			return []func(redis.Pipeliner){func(p redis.Pipeliner) { p.HDel(ctx, key, expired...) }}, nil
		}
		entry.ExpiresAt = r.now().Add(r.lease).UnixMilli()
		value, err := json.Marshal(entry)
		if err != nil {
			return nil, err
		}
		// Clean up expired locks first: field itself may be one of them.
		return []func(redis.Pipeliner){func(p redis.Pipeliner) {
			if len(expired) > 0 {
				p.HDel(ctx, key, expired...)
			}
			p.HSet(ctx, key, field, value)
			p.PExpire(ctx, key, r.keyTTL())
		}}, nil
	})
	if err != nil {
		return func() {}, fmt.Errorf("acquiring working dir lock for %s#%d in redis: %w", repoFullName, pullNum, err)
	}
	if lockErr != nil {
		return func() {}, lockErr
	}

	stop := make(chan struct{})
	done := make(chan struct{})
	go r.renew(key, field, entry, stop, done)

	var once sync.Once
	return func() {
		once.Do(func() {
			close(stop)
			<-done
			r.release(key, field, entry.Owner)
		})
	}, nil
}

// renew extends the lease every third of its length until stop is closed or
// the lock is found to belong to someone else.
func (r *RedisWorkingDirLocker) renew(key string, field string, entry redisWorkingDirLockEntry, stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	ticker := time.NewTicker(r.lease / 3)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}

		ctx, cancel := context.WithTimeout(context.Background(), redisWorkingDirLockOpTimeout)
		lost := false
		err := r.transact(ctx, key, func(tx *redis.Tx) ([]func(redis.Pipeliner), error) {
			current, err := r.get(ctx, tx, key, field)
			if err != nil {
				return nil, err
			}
			if current == nil || current.Owner != entry.Owner {
				lost = true
				return nil, nil
			}
			entry.ExpiresAt = r.now().Add(r.lease).UnixMilli()
			value, err := json.Marshal(entry)
			if err != nil {
				return nil, err
			}
			return []func(redis.Pipeliner){func(p redis.Pipeliner) {
				p.HSet(ctx, key, field, value)
				p.PExpire(ctx, key, r.keyTTL())
			}}, nil
		})
		cancel()
		switch {
		case err != nil:
			r.logger.Warn("renewing working dir lock %q in redis failed, will retry: %s", field, err)
		case lost:
			r.logger.Warn("working dir lock %q was released or taken over while its command was still running", field)
			return
		}
	}
}

// release deletes the lock if this holder still owns it.
func (r *RedisWorkingDirLocker) release(key string, field string, owner string) {
	ctx, cancel := context.WithTimeout(context.Background(), redisWorkingDirLockOpTimeout)
	defer cancel()
	err := r.transact(ctx, key, func(tx *redis.Tx) ([]func(redis.Pipeliner), error) {
		current, err := r.get(ctx, tx, key, field)
		if err != nil {
			return nil, err
		}
		if current == nil || current.Owner != owner {
			return nil, nil
		}
		return []func(redis.Pipeliner){func(p redis.Pipeliner) { p.HDel(ctx, key, field) }}, nil
	})
	if err != nil {
		r.logger.Err("releasing working dir lock %q in redis: %s; it expires on its own within %s", field, err, r.lease)
	}
}

// transact runs fn under WATCH on key and applies the writes it returns in a
// MULTI/EXEC block, retrying when another client changed the key meanwhile.
func (r *RedisWorkingDirLocker) transact(ctx context.Context, key string, fn func(tx *redis.Tx) ([]func(redis.Pipeliner), error)) error {
	for range redisWorkingDirLockTxRetries {
		err := r.client.Watch(ctx, func(tx *redis.Tx) error {
			writes, err := fn(tx)
			if err != nil || len(writes) == 0 {
				return err
			}
			_, err = tx.TxPipelined(ctx, func(p redis.Pipeliner) error {
				for _, write := range writes {
					write(p)
				}
				return nil
			})
			return err
		}, key)
		if !errors.Is(err, redis.TxFailedErr) {
			return err
		}
	}
	return fmt.Errorf("too much contention on %s", key)
}

// load reads every unexpired lock of a pull request. It also returns the
// fields of expired locks so writers can clean them up.
func (r *RedisWorkingDirLocker) load(ctx context.Context, client redis.Cmdable, key string) (lockTable, []string, error) {
	raw, err := client.HGetAll(ctx, key).Result()
	if err != nil {
		return nil, nil, err
	}
	now := r.now().UnixMilli()
	locks := make(lockTable, len(raw))
	var expired []string
	for field, value := range raw {
		var entry redisWorkingDirLockEntry
		if err := json.Unmarshal([]byte(value), &entry); err != nil {
			return nil, nil, fmt.Errorf("decoding working dir lock %q: %w", field, err)
		}
		if entry.ExpiresAt <= now {
			expired = append(expired, field)
			continue
		}
		locks[field] = workingDirLock{Command: entry.Command, WorkingDirLockMetadata: entry.Metadata}
	}
	return locks, expired, nil
}

// get reads one lock, or returns nil when it does not exist.
func (r *RedisWorkingDirLocker) get(ctx context.Context, client redis.Cmdable, key string, field string) (*redisWorkingDirLockEntry, error) {
	value, err := client.HGet(ctx, key, field).Result()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var entry redisWorkingDirLockEntry
	if err := json.Unmarshal([]byte(value), &entry); err != nil {
		return nil, fmt.Errorf("decoding working dir lock %q: %w", field, err)
	}
	return &entry, nil
}

// keyTTL lets Redis drop a pull request's hash once no holder renews any of
// its locks.
func (r *RedisWorkingDirLocker) keyTTL() time.Duration {
	return 2 * r.lease
}

// redisWorkingDirLockKey returns the hash holding all locks of a pull request.
// The braces are a Redis Cluster hash tag.
func redisWorkingDirLockKey(repoFullName string, pullNum int) string {
	return fmt.Sprintf("%s{%s}", redisWorkingDirLockKeyPrefix, workingDirPullLockPrefix(repoFullName, pullNum))
}
