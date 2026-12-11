# 6. Serialize pull request commands across instances that share Redis

Date: 2026-12-02

## Status

Proposed

Related issues: [#7160](https://github.com/runatlantis/atlantis/issues/7160), [#1571](https://github.com/runatlantis/atlantis/issues/1571).

## Context

Atlantis stops two commands from running on the same pull request at once, for example an autoplan triggered by a push and an `apply` comment. Both would reset, clone, plan or apply in the same working directory. The working dir locker enforces this, and it is an in-memory map in each process.

The FAQ tells operators they can run several Atlantis hosts with `--locking-db-type=redis` and a shared `--data-dir`. Project locks and the apply lock are then shared, but the working dir locks are not. If a load balancer sends two events for one pull request to two hosts, both commands run in the same directory on the shared filesystem. Users hit this in [#1571](https://github.com/runatlantis/atlantis/issues/1571).

[ADR 0005](0005-use-durable-storage-with-one-data-model.md) makes PostgreSQL the long-term store for shared deployments. It requires that "commands on the same PR don't overlap", and that execution claims check their owner atomically. That work ships behind the `durable-storage` experiment and is not available yet. Today, Redis installs are the only multi-instance setup Atlantis documents.

## Decision

When `--locking-db-type=redis`, Atlantis keeps working dir locks in the same Redis database instead of in memory.

- All locks of one pull request live in one Redis hash, whose key carries a hash tag. Every operation touches a single key, so Redis Cluster works.
- Each lock is a lease with a random owner token and an expiry time. The holder renews the lease while the command runs, and readers ignore expired entries. A host that dies blocks the pull request for at most one lease (60 seconds) instead of forever.
- Acquire, renew and release run in `WATCH`/`MULTI` transactions. Renew and release only touch a lock whose owner token still matches. An instance that lost its lock can't extend or delete the lock of the instance that took it over.
- The conflict rules, and the messages posted to the pull request, are shared with the in-memory locker. One instance behaves exactly as before.

BoltDB installs keep the in-memory locker. BoltDB already limits them to one process.

Alternatives considered:

- A new flag to opt in. Redis is already the documented multi-instance setup, and without this change that setup is unsafe. An opt-in would leave the documented setup broken by default.
- Locking inside a pre-workflow hook. The hook runner clones the repository before hooks run, so the clone itself would not be protected.
- Routing all events of a pull request to one host. That needs a proxy that parses webhook bodies, and it does nothing for UI and API actions.
- Waiting for durable storage. Existing Redis deployments stay unsafe until then.

## Consequences

Redis deployments that share a data dir no longer run competing commands on the same pull request. Single-instance Redis installs make a few more Redis calls per command, plus one renewal for each held lock every 20 seconds.

If Redis is unreachable, commands fail to take their lock and report the error instead of running unprotected. That matches the project locks, which already depend on Redis.

The decision is interim. When durable storage covers shared deployments, PostgreSQL execution claims replace these locks, following the deprecation path in ADR 0005. There is no data to migrate: locks are short-lived leases.

## References

- [ADR 0005: Use durable storage with one data model](0005-use-durable-storage-with-one-data-model.md)
- [Highly available cluster with multiple nodes (#1571)](https://github.com/runatlantis/atlantis/issues/1571)
