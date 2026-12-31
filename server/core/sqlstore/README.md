# Relational storage

The SQLite implementation runs embedded Goose SQL migrations. GORM does not
create or alter the schema. Migrations can transform data with statements such
as `INSERT INTO ... SELECT ...`; Goose runs each transactionally unless it opts out.

Keep schema definitions portable for a future PostgreSQL backend: UUIDs use
`TEXT`, counters use `BIGINT`, binary payloads use `BYTEA`, and booleans use
`TRUE`/`FALSE`. SQLite accepts these declarations without `STRICT` tables.
Store timestamps in UTC, normalized to microseconds. Storage-generated timestamps
use `databaseNow`; explicitly supplied event timestamps retain their instant.
SQLite's clock has millisecond resolution.

`OpenServer` holds a process lock before opening or migrating SQLite. Run one
server on local or block-backed storage; network filesystems are unsupported.
The store holds project locks, global command locks, pull request status, jobs,
job logs, execution claims and saved plans.

`plan_artifacts` uses the producing job ID as its primary key. A unique index
limits each project and pull to one pending ZIP. The plan and archive have
separate checksums. Discovery reads only metadata from successful plan jobs.
Merge plans record the base parent for per-project `undiverged` checks.
Writes and discards require the pull's execution claim. Policy check and apply jobs
record the producer in `jobs.plan_job_id` when they start. This link survives
archive replacement and deletion.

The `jobs` row tracks log length, sealing, and deletion. Output lives in
`job_log_chunks`, keyed by job ID and byte offset. Appends require the job's
live claim. `FinishJob` seals the log in the transaction that records the
outcome. Startup and stopped-work recovery seal unfinished logs at their last
committed byte. SQLite reads log metadata and chunks in a single transaction so
readers see a consistent snapshot. Retention starts at `pulls.closed_at`, or at
`jobs.finished_at` for API invocations, whose synthetic pulls never close.
Workflow hook jobs have no project.

Commands own persisted execution claims until completion, and lock, status and
job writes require the live claim. Startup marks leftover claims uncertain,
preventing new commands and destructive cleanup for those PRs or API
invocations: a dead parent does not prove Terraform children stopped. There are
no heartbeats, expiring leases, or automatic retries. Authorized unlock recovery
requires an explicit stopped-work attestation. It interrupts unfinished jobs
and acquires the claim in one transaction. The server logs the actor. Close
cleanup holds the same claim as command execution. If the claim is busy, the
close is recorded on the pull and the holder runs the cleanup when it releases
the claim. A subsequent command uses VCS state to decide whether the PR is open.

Run storage tests with `go test -race ./server/core/sqlstore`. PostgreSQL and
distributed leases are separate follow-up work.

Each schema change adds a new numbered file under `migrations/`, and released
migrations are never edited. An existing database upgrades by applying the newer
files in order. SQLite cannot add a table constraint in place, so a change to an
existing table adds columns with defaults, puts new checks on the added columns,
or adds a table keyed by the parent row.

SQLite serializes writers with `_txlock=immediate` and one connection, but
correctness does not depend on that. A transaction that reads pull-scoped state
and writes based on it first locks the governing `pulls` row with `lockPull`
(then the execution claim, when it has one). Every claim, job, lock and status row belongs to a pull, so the lock also fences inserts that a
missing-row check cannot. Other writes are single conditional `UPDATE` or
`DELETE` statements whose affected row count is checked. The SQLite dialector
omits `FOR UPDATE`; a backend with row locks under `READ COMMITTED` must honor it.

Native database dumps are not a cross-backend migration format; a future transfer
must copy typed rows into a schema initialized by Goose.

The experiment requires a 64-bit server. Repositories are identified by VCS
instance (host, port and installation path) plus full name, so two instances
with the same repository name never share locks or status. Lock keys encode that
identity and never contain credentials. Synthetic non-PR pull numbers are
insert-only identities reserved before checkout; collisions never upsert an old
invocation. Jobs and claims reference `pulls.id`. Negative rows represent
existing synchronous API
invocations; only the execution holding the claim can revisit one. Credential-bearing
clone URLs are never persisted.

Store one credential-free clone URL and populate both repository model URL fields
when loading it. Repository owner/name/hostname derive on load. Status rows
reference their pull; project status constraints separately enforce repository
matching and deletion with the parent status.
