# 7. Group related projects

Date: 2026-11-24

## Status

Proposed

Related issue: [#7138](https://github.com/runatlantis/atlantis/issues/7138). See also the [earlier ordering proposal in #6052](https://github.com/runatlantis/atlantis/issues/6052).

## Context

Planning or applying a production database and its services together takes one command per project, a run across the whole repository, or a name pattern with `--enable-regexp-cmd`, which depends on naming conventions. A workflow can be set for every project in a repository, but a set of projects that differs from the rest has to name its workflow on each project. Groups add a named set that's defined once and carries shared defaults. Regex targeting stays available.

Numeric execution groups can put staging before production, but you have to look up which projects share each number. `depends_on` checks apply prerequisites even when you target a single project, so it can't express "staging first, but production may apply on its own".

## Decision

A named group lets you plan or apply related projects together and gives them shared defaults, such as a workflow. A project joins at most one group and can override its defaults, within the same workflow restrictions as any project.

Repositories define groups in `atlantis.yaml`, and can use server-defined groups listed in `allowed_project_groups`. A repo group overrides a server group with the same name, as workflows do. Groups and projects share one namespace, and Atlantis rejects a collision.

Group membership is repo configuration. Grants and policies that target a group use the [target branch's membership](0008-configure-atlantis-by-scope.md#configuration-for-a-run) unless the PR's change is approved. See [ADR 0010](0010-use-one-permission-model-across-interfaces.md).

### Order and dependencies

| Setting | What it does |
| --- | --- |
| `run_after` | Waits for selected targets to finish. A bare name orders `plan` and `apply`. A rule can name the commands it orders. |
| `depends_on` | Checks apply prerequisites, including projects outside the selection. After the transition, it also orders selected applies. |

Both accept project or group names. Atlantis expands groups to their members, rejects unknown targets, and reports cycles with the projects involved. It runs only selected projects and reports unmet prerequisites. With `parallel_plan` or `parallel_apply`, ready projects run concurrently. A failure doesn't stop the batch unless the repo sets `abort_on_failure`, which stops new work and lets running work finish.

### Example

The examples show intended behavior. Field names and layout may change.

```yaml
# Server-side repos.yaml
repos:
  - id: github.com/acme/payments-infra
    allowed_project_groups: [staging]
    allowed_overrides: [workflow]
    allowed_workflows: [guarded]

workflows:
  guarded:
    apply:
      steps:
        - run: /etc/atlantis/check-change-window
        - apply

project_groups:
  - name: staging
```

```yaml
# Repository atlantis.yaml
version: 3
parallel_plan: true
project_groups:
  - name: prod
    workflow: guarded
    run_after:
      - target: staging
        commands: [apply]

projects:
  - name: staging-api
    dir: terraform/staging/api
    group: staging
  - name: prod-database
    dir: terraform/prod/database
    group: prod
  - name: prod-api
    dir: terraform/prod/api
    group: prod
    run_after: [prod-database]
    depends_on: [prod-database]
```

Both `prod` projects use `guarded`. `atlantis plan --group prod` plans both. `atlantis apply --group prod` applies their pending plans and skips members without one. `--group` can't be combined with `-p`, `-d`, or `-w`.

Staging applies first when both groups are selected, and the groups can plan in parallel. Production can also apply on its own while staging is pending. Within production, the API waits for the database when both are selected. If the database has a result on the PR, the API can apply once the database has applied or has no changes.

## Transition

When `run_after` ships, deprecate `execution_order_group` under the notice period in [ADR 0004](0004-govern-feature-lifecycles.md). A repo uses either `execution_order_group` or `run_after`, never both. Groups and prerequisite checks work with either.

During the notice period, Atlantis warns about cyclic `depends_on` configs and rejects cycles in `run_after` or group dependencies. After it, Atlantis rejects all dependency cycles, and in repos using `run_after`, `depends_on` also orders selected applies, as proposed in #6052. Numeric groups keep their scheduling and `abort_on_execution_order_fail` until they're removed.

## Consequences

Locks and results stay per project, so a group apply can finish with some projects applied and others failed. Teams move off numeric ordering during the notice period.

## Alternatives considered

- Keep numeric ordering and use groups only for selection and defaults. No migration, but the ordering stays hard to read.
- Use `depends_on` for all ordering. A project could no longer apply on its own while its prerequisites are unselected.
- Let projects join several groups. Atlantis would need rules for competing defaults.

## References

- [Atlantis repository configuration](https://www.runatlantis.io/docs/repo-level-atlantis-yaml)
- [Add project `depends_on` (#3292)](https://github.com/runatlantis/atlantis/pull/3292)
- [Global apply with `depends_on` and numeric groups (#5791)](https://github.com/runatlantis/atlantis/issues/5791)
- [Apply failure with a no-change dependency (#4982)](https://github.com/runatlantis/atlantis/issues/4982)
- [Refresh pull status between execution groups (#6102)](https://github.com/runatlantis/atlantis/pull/6102)
- [Deprecate numeric execution groups in favor of `depends_on` (#6052)](https://github.com/runatlantis/atlantis/issues/6052)
