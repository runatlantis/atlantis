# Experiments

Experimental features may change or be removed before becoming stable. Read the feature's documentation before using it.

## Server opt-in

The `experiments` server setting grants permission to use experimental features. It is empty by default and read at startup. An experiment's HTTP routes are unavailable without its permission. Its own settings still control authentication and activation.

Atlantis refuses to start when an experimental feature's settings are enabled without the required permission or prerequisites. Errors name the setting, explain how to fix it, and link to this page. These checks apply to command-line flags, environment variables, and YAML configuration.

Use a command-line flag:

```sh
atlantis server --experiments=api,drift-detection
```

Or an environment variable:

```sh
ATLANTIS_EXPERIMENTS=api,drift-detection atlantis server
```

Or a YAML list in the [server configuration file](server-configuration.md):

```yaml
experiments:
  - api
  - drift-detection
```

Flags and environment variables accept comma-separated names. Repeating `--experiments` appends names. Flags override environment variables, which override the configuration file. Lists from different sources are not combined. `--experiments=` clears the list.

Names are lowercase and match exactly. Unknown names, wildcard values, `all`, and empty list entries prevent startup. Duplicate names have no additional effect. Repository `atlantis.yaml` files cannot grant experiment permissions.

## Feature status

| Feature | Experiment name | Stage | Releases | Availability | Design | Tracking |
| --- | --- | --- | --- | --- | --- | --- |
| [API](api-endpoints.md#main-endpoints) | `api` | Experimental | Plan/apply: v0.19.8+. Experiment gate: unreleased (Main only). | Requires `api`; authenticated commands also require `api-secret` | [ADR 0002](/contributing/adr/0002-api-enhancement-drift-detection.md) | [API development #6162](https://github.com/runatlantis/atlantis/issues/6162) |
| [Drift detection](api-endpoints.md#drift-detection-and-remediation-alpha) | `drift-detection` | Experimental | Legacy API: v0.45.0+. Experiment gate: unreleased (Main only). | Requires `drift-detection`, `api-secret`, and drift enable flags | [ADR 0002](/contributing/adr/0002-api-enhancement-drift-detection.md) | [Development #7033](https://github.com/runatlantis/atlantis/issues/7033) |
| [Durable storage](#durable-storage) | `durable-storage` | Experimental | Unreleased (Main only). | Requires `durable-storage` and structured `storage` configuration | [ADR 0005](/contributing/adr/0005-use-durable-storage-with-one-data-model.md) | [Development #7031](https://github.com/runatlantis/atlantis/issues/7031) |

The supported names are `api`, `drift-detection`, and `durable-storage`. API and drift detection permit separate route groups. Durable storage permits the structured storage configuration; it grants no API or drift permission. No current release tag contains this setting.

API and drift detection share ADR 0002, but have separate tracking issues and graduation criteria. Graduating either one does not make the other stable.

## Upgrading existing alpha features

::: warning New permissions required
Existing API and drift installations must add the matching experiment names when upgrading to a release containing this gate. An existing `api-secret` or enabled drift flag without permission now prevents startup. Routes without permission return HTTP 404, including the previously public lock-listing route.
:::

For an installation using both API commands and drift detection:

```yaml
experiments:
  - api
  - drift-detection
api-secret: replace-with-your-existing-secret
enable-drift-detection: true
```

Keep `enable-drift-remediation` enabled only if you intend to permit destructive remediation apply. For a drift-only installation, omit `api`; drift routes remain available while command and lock routes stay disabled. The shared `api-secret` is permitted by either experiment.

Before rolling back to a binary that predates `--experiments`, remove the experiments setting from flags, environment variables, and YAML. Older binaries continue to use their legacy API and drift settings; follow that release's recovery guidance.

## API

The `api` experiment covers the command and lock endpoints, including `POST /api/plan`, `POST /api/apply`, and `GET /api/locks`. Drift detection, remediation, and their endpoints belong to the separate [drift detection experiment](#drift-detection).

Add `api` to `experiments` to permit command and lock routes. To use authenticated command endpoints, configure [`api-secret`](server-configuration.md#api-secret) and send its value in `X-Atlantis-Token`. Permission alone does not configure authentication or enable command execution.

Request and response fields, error handling, supported providers, and non-PR execution remain experimental. Command and lock responses currently use legacy top-level bodies; drift endpoints use a different envelope. See the [API documentation](api-endpoints.md) for endpoint-specific behavior and limitations.

To disable all command and lock routes, remove `api` from `experiments` and restart. Remove `api-secret` too unless a permitted drift installation still needs it. These routes return HTTP 404 without permission. When `api` is permitted but no secret is configured, the existing read-only lock listing remains available; command requests require a secret. With durable storage configured, lock listing also requires authentication.

### API graduation checklist

- [x] Require API permission for command and lock routes and reject settings without permission at startup. Evidence: [configuration and route tests in #7030](https://github.com/runatlantis/atlantis/pull/7030/files).
- [ ] Review the request/response contract, error serialization, HTTP statuses, and compatibility of legacy response bodies against the [command response tests](https://github.com/runatlantis/atlantis/blob/main/server/events/command/result_test.go).
- [ ] Verify authentication, repository/team authorization, and plan/apply requirements for PR and non-PR requests against the [API controller tests](https://github.com/runatlantis/atlantis/blob/main/server/controllers/api_controller_test.go).
- [ ] Verify concurrent request isolation, lock cleanup, and shutdown behavior against the [API controller tests](https://github.com/runatlantis/atlantis/blob/main/server/controllers/api_controller_test.go); resolve the contract for [lock cleanup #6956](https://github.com/runatlantis/atlantis/issues/6956) and [shutdown #6934](https://github.com/runatlantis/atlantis/issues/6934).
- [ ] Verify supported-provider documentation and enable, disable, upgrade, and rollback instructions against the [API documentation](api-endpoints.md) and target release.
- [ ] Record the API graduation decision and first stable release in [API tracker #6162](https://github.com/runatlantis/atlantis/issues/6162).

## Drift detection

Add `drift-detection` to `experiments`, configure `api-secret`, and enable `enable-drift-detection`. Missing permission or authentication configuration prevents startup when detection is enabled. Drift remediation apply additionally requires `enable-drift-remediation`. See the [drift API documentation](api-endpoints.md#drift-detection-and-remediation-alpha) for configuration and limitations.

To disable drift detection and remediation, disable both enable flags, remove `drift-detection` from `experiments`, and restart. Keep `api-secret` only if the `api` experiment still needs it. Leaving a drift flag enabled after removing its permission prevents startup.

Results currently use in-memory storage and are lost on restart. Drift detection runs the configured plan lifecycle, including hooks and custom steps. Remediation apply requires its own enable flag and still enforces repository apply requirements. See the [API documentation](api-endpoints.md#drift-detection-and-remediation-alpha) for request formats and limits.

### Drift detection graduation checklist

- [x] Require drift permission for drift routes and reject enabled drift/remediation flags without permission at startup. Evidence: [configuration and route tests in #7030](https://github.com/runatlantis/atlantis/pull/7030/files).
- [ ] Verify drift classification, project/ref/workspace identity, and partial-failure behavior against the [drift controller tests](https://github.com/runatlantis/atlantis/blob/main/server/controllers/api_controller_test.go).
- [ ] Review drift detection/status, remediation/history, and webhook contracts against the [drift controller tests](https://github.com/runatlantis/atlantis/blob/main/server/controllers/api_controller_test.go) and [drift API documentation](api-endpoints.md#drift-detection-and-remediation-alpha).
- [ ] Verify persistence and restart behavior against the [drift storage tests](https://github.com/runatlantis/atlantis/blob/main/server/core/drift/storage_test.go), and document the supported retention policy.
- [ ] Review remediation authorization and execution requirements against the [remediation tests](https://github.com/runatlantis/atlantis/blob/main/server/controllers/api_remediation_executor_internal_test.go).
- [ ] Verify enable, disable, upgrade, and rollback instructions with the target release.
- [ ] Record the graduation decision and first stable release in [development tracker #7033](https://github.com/runatlantis/atlantis/issues/7033).

See the [feature lifecycle ADR](/contributing/adr/0004-govern-feature-lifecycles.md) for the lifecycle policy and graduation requirements.

## Durable storage

::: warning Incomplete implementation
This experiment implements the first SQLite portion of ADR 0005: project locks,
global command locks, PR status, job history, job logs, execution claims,
cancellation, and saved plans. PostgreSQL and multi-instance operation are not
implemented yet.
Use it only for development and testing.
:::

SQLite uses versioned Goose SQL migrations and works in CGO-disabled builds.
The database owns project locks, global command locks, PR status, job records,
job logs, execution claims, cancellation requests, and saved plans.

### Saved plans

After a successful plan, Atlantis saves the files in
[`$ARTIFACTS_DIR`](custom-workflows.md#native-environment-variables), including
`$PLANFILE` when the workflow wrote one, as one
ZIP per project and PR in SQLite. Policy checks and hooks can read the local
files. Before apply, Atlantis verifies the archive and plan hashes and replaces
the directory with the saved contents. Changes made after plan are lost.

Only `$ARTIFACTS_DIR` is restored. Apply must rebuild anything else it needs.
The [durable default](server-side-repo-config.md#workflows) runs `init` before
`apply`. Custom workflows that omit the apply stage default to `apply` alone.
Commit `.terraform.lock.hcl` with checksums for the Atlantis platform. Otherwise
apply in a new checkout can fail and require a new plan. For built-in plans,
built-in apply selects an existing non-default workspace and fails if it was deleted.

Atlantis discovers plans for the current head commit and base branch. With
merge checkouts, [`undiverged`](command-requirements.md#undiverged) checks each
plan against the base commit it used, even after a re-clone. Without this
requirement, a rebuilt checkout can contain newer base branch files.

Replanning discards the previous plan before running the workflow. A successful
apply consumes the archive. A workflow that manages its own plan can skip
`$PLANFILE`. Atlantis still saves `$ARTIFACTS_DIR`, without a plan hash, so
`atlantis apply` finds the project. A plan kept outside `$ARTIFACTS_DIR` exists
only in the original checkout.

With automerge, Atlantis merges only after every affected project with
autoplan enabled has applied at the current PR head. If it can't determine the
affected projects, it leaves the PR open. BoltDB and Redis retain their
existing automerge behavior.

### Job logs

Project commands write their output to SQLite while they run. Output is flushed
every 200 ms, when the buffer reaches 64 KiB, and before the job completes. A
crash can lose a line that was still being written and output that was still in
the flush buffer. A workflow hook's output is saved when the hook exits. A failed log write fails the job. The job page
reads from the database, so it shows saved output after a restart.

A server restart closes the logs of unfinished jobs at their last saved byte. The
jobs stay unfinished until `atlantis unlock --confirm-stopped` marks them
interrupted.

Open PRs keep their logs. Close cleanup removes the PR's jobs from the home page
and starts [log retention](server-configuration.md#durable-storage-configuration).
For API calls without a PR, retention starts when the job completes. A new command
on a reopened PR protects its surviving logs again. Jobs with expired logs stay in
the job history, and their pages say that the output was deleted.

Log size is not capped. Logs are stored in `atlantis.sqlite`, and a PR that stays
open keeps every log it has produced. SQLite reuses the space of deleted logs for
new data but does not shrink the file.

### Enable

Drain the old installation, retain its data, and use a fresh data directory.
Existing BoltDB or Redis data is not imported. Regenerate plans before applying.

```yaml
experiments: [durable-storage]
data-dir: /var/lib/atlantis-durable
storage:
  database:
    type: sqlite
```

Supply the usual VCS credentials and repository allowlist. See
[storage configuration](server-configuration.md#durable-storage-configuration)
for details. Do not combine `storage` with `locking-db-type`, `share-plan-dir`,
or `enable-external-stores`.

Experiment permission alone leaves the selected backend unchanged. Configuring
`storage` without permission rejects startup. Database open or migration errors
stop startup.

### BoltDB deprecation

::: warning Deprecated
BoltDB locking (`--locking-db-type=boltdb`, the current default) is deprecated.
:::

- **Why:** [ADR 0005](/contributing/adr/0005-use-durable-storage-with-one-data-model.md)
  replaces BoltDB with one relational data model. This experiment covers what
  BoltDB does for single-instance installs.
- **Replacement:** the `durable-storage` experiment with `storage.database.type: sqlite`.
- **Migration:** follow [Enable](#enable). Drain commands, start with a fresh
  `data-dir`, and replan open PRs. BoltDB locks, PR status, and plans are not imported.
- **Deprecated in:** the first release that includes this notice. From that
  release, Atlantis logs a warning at startup when BoltDB is the locking backend.
- **Earliest removal:** no sooner than 2 minor releases and 60 days after durable
  storage graduates. Removal is a separate reviewed PR.

Redis and `--enable-external-stores` are not deprecated yet. Their replacements,
PostgreSQL for shared deployments and object storage for artifacts, are not part
of this experiment.

### Behavior and limits

- SQLite requires a 64-bit server and one Atlantis process on local or block-backed storage. NFS/EFS
  and multiple instances are unsupported. Kubernetes deployments must stop the old
  pod before starting its replacement, for example with `strategy: Recreate`.
- VCS instances, repositories, PRs, projects, and jobs share foreign-key relationships.
  Locks and status are keyed by VCS instance, so same-named repositories on
  different instances never share them. Working directories and their in-process
  locks include the VCS instance to prevent same-named repo collisions.
- Keep `data-dir` on persistent storage. Losing `atlantis.sqlite` loses locks,
  PR status, job history, job logs, execution claims, and saved plans. Plans,
  logs, and workflow files can contain plaintext secrets. Restrict access to the directory and
  its backups and encrypt both at rest.
- Every command, autoplan, unlock, and API call holds an execution claim on its
  PR or API invocation for its whole run, including hooks and publication. Each
  project command and workflow hook records a job with its issuer, trigger,
  revision, arguments, outcome, timestamps, and output. Project commands also
  record their workflow step names, and hooks record their description. Step
  commands and environment values are not recorded as job fields, but captured
  output can contain them. Output that Atlantis suppresses, such as drift
  detection output, is not saved.
- `atlantis cancel` prevents queued project commands from starting; running jobs
  continue to completion while their execution claim remains held. The cancelled
  command's post-workflow hooks still run. Active-process interruption
  is deferred. After a crash, prior claims become uncertain and block new commands
  on the affected PR or API invocation. They never permit automatic Terraform
  retries. There are no heartbeats or expiring leases in this single-instance
  implementation.
- `atlantis cancel` skips pre- and post-workflow hooks so it can run while
  another command owns the checkout.
- Close cleanup requires the PR's execution claim. If a command owns the claim,
  for example an apply that automerged and is still running post-workflow hooks,
  the close is recorded and the command runs the cleanup when it finishes. A
  failed cleanup is logged and not retried; use `atlantis unlock` or the locks
  page to release locks and discard plans. GitHub reopen webhooks do not trigger
  autoplan.
- Commands report claim rejection on the PR and name the command and commit
  that hold the claim, as legacy locking does. A rejected autoplan fails the plan
  commit status. Atlantis does not retry that autoplan.
- API calls associated with a PR preserve that PR's project reservations.
  Non-PR API calls remain synchronous. Their temporary negative identifiers are
  reserved before checkout; a collision retries or fails without reusing history.
  This experiment adds no execution-group identifiers, persistent API group
  lifecycle, retries, or group-management UI.
- Project locks survive successful apply until closure, merge, or explicit unlock.
  `disable-repo-locking` disables project locks, while execution claims remain active.

### Unfinished execution after a crash

`atlantis unlock` clears plans and project reservations only after acquiring
execution ownership. It refuses active work. After a restart, unfinished claims
are uncertain: Atlantis cannot prove that Terraform or workflow children stopped.

Independently verify that those processes have stopped, including remote work
started by custom steps, then have an authorized operator comment:

```text
atlantis unlock --confirm-stopped
```

The stopped-work attestation uses the same permission as ordinary `unlock`.
Restrict `unlock` to operators who can verify that execution has stopped.
When team authorization has no rules, any commenter otherwise allowed to run
commands on the PR can attest. A wildcard grant can also give broad access.

Recovery marks unfinished jobs interrupted and acquires recovery ownership in
one transaction. The server logs the attesting actor. After the pre-workflow
hooks, unlock invalidates unapplied plan status, removes saved plan files and
releases project reservations. This also discards plans when project locking is disabled.
Job history and logs remain available. A failed recovery write rolls back, and uncertain
work never permits automatic retry. If apply
may have changed infrastructure, inspect its outcome and create a fresh plan. Do
not retry the old saved plan.

For a non-PR API invocation, use the authenticated recovery endpoint instead:

```text
POST /api/jobs/{job-id}/unlock
X-Atlantis-Token: <api-secret>
Content-Type: application/json

{"confirm_stopped": true}
```

The endpoint is available only with durable storage and API or drift permission.
It resolves the existing invocation by job UUID, refuses active work,
and reconciles all projects in that invocation. Its response contains the job UUID
and released-reservation count. It exposes no execution-group identifier and never
allocates a new synthetic identity or retries Terraform. Durable command results include `job_id`; an
API-enabled authenticated `GET /api/locks` also identifies a job for each held
non-PR reservation if the original client disconnected. The shared API credential
is recorded in the server log as `api-token`. Protect that
credential as an operator recovery capability.

The UI directs non-PR reservation recovery to this endpoint and does not override
uncertain ownership. To abandon a test database instead,
stop Atlantis, verify stopped work, preserve a matching database backup,
then use a fresh data directory and replan all open PRs. This does not recover
history or migrate existing plans.

### Disable, upgrade, and roll back

Stop Atlantis before backing up the database. For SQLite, include WAL sidecars or
use a consistent SQLite backup.

If an earlier experimental build already applied a different migration
`00003`, back up its database and start with a fresh data directory.
Atlantis does not rerun an applied migration.

To disable or roll back, drain commands, independently verify Terraform has stopped,
and retain matching binary, configuration, and database backups. Remove
`storage` and experiment permission when returning to a legacy configuration.
A legacy server started on a data directory that contains durable storage logs a
warning and runs on its legacy backend; it ignores the locks and plans recorded there.
Replan before applying against an empty or restored store. Changing configuration
does not migrate state.

### Durable storage graduation checklist

- [ ] Validate locks, status, jobs, and claims against supported SQLite and PostgreSQL versions. Initial evidence: `server/core/sqlstore/store_test.go` and `store_internal_test.go` cover persistence, concurrency, ownership, constraints, and transaction rollback. `server/jobs/service_test.go` covers job recording and history preservation for uncertain executions.
- [ ] Test competing commands, duplicate webhooks, cancellation, PR close, and instance failure before supporting multiple instances.
- [ ] Verify job logs, log retention, and restoring pending plans across restarts and PR cleanup.
- [ ] Test backup, upgrade, clean cutover, and rollback procedures for released schemas.
- [ ] Review stable configuration and document remaining operational limits.

Graduation, changing defaults, and removing BoltDB are separate reviewed changes. The experiment implements only part of the SQLite portion of ADR 0005 and is not ready for production use. Track remaining work in [#7031](https://github.com/runatlantis/atlantis/issues/7031).
