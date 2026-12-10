# 7. Group related projects

Date: 2026-11-24

## Status

Proposed

Related issue: [#7138](https://github.com/runatlantis/atlantis/issues/7138). See also the [earlier ordering proposal in #6052](https://github.com/runatlantis/atlantis/issues/6052).

## Context

Planning or applying a production database and its services together takes one command per project or a run across the repository. Projects that share a workflow each have to name it.

Numeric execution groups can put staging before production, but you have to look up which projects share each number. `depends_on` checks apply prerequisites even when you target a single project.

## Decision

A named group lets you plan or apply related projects together and give them shared defaults. A project can join at most one group and override its defaults, subject to the same workflow restrictions as a project configured on its own. Unnamed projects can join a group. Give a project a name to reference it directly in `run_after` or `depends_on`. Autoplan evaluates each project.

Repositories define groups in `atlantis.yaml` and can use groups made available through `allowed_project_groups` in `repos.yaml`. Group names must be unique in each file. As with workflows, a repo definition takes precedence over a server definition with the same name. Resolved group names must also be distinct from named projects on the PR's target branch. A collision error identifies both definitions. Changes to group membership or definitions require [config approval](0008-configure-atlantis-by-scope.md#approve-protected-repository-changes) when they affect which grants or policies apply.

### Order and dependencies

Use `run_after` to put staging first when both environments are selected and still allow a production-only apply. Use `depends_on` when an API needs its database changes applied first.

| Setting | What it does |
| --- | --- |
| `run_after` | Waits for selected targets to finish. A bare name applies to `plan` and `apply`. A rule can specify which commands it orders. |
| `depends_on` | Checks apply prerequisites, including those outside the selection. After the transition, it also orders selected applies under named ordering. |

Projects and groups can reference either by exact name. Atlantis expands groups to their members, rejects unknown ordering targets, and checks all projects on the target branch for cycles, including self-references. See Transition for when a cycle is a warning or an error. Diagnostics name the projects involved.

Atlantis runs only the selected projects and reports unmet prerequisites. When `parallel_plan` or `parallel_apply` is enabled, ready projects can run concurrently. The batch continues after a failure by default. With repo-level `abort_on_failure`, Atlantis stops starting new work and lets running work finish.

### Configuration

The examples show the intended behavior. Field names and layout may change during implementation.

```yaml
# Server-side repos.yaml
repos:
  - id: github.com/acme/payments-infra
    allowed_project_groups: [staging]
    allowed_overrides: [workflow]
    allowed_workflows: [guarded]

workflows:
  guarded:
    plan:
      steps: [init, plan]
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
project_groups:
  - name: prod
    workflow: guarded
    depends_on: [staging]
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
```

Both `prod` projects inherit `guarded`. `atlantis plan --group prod` selects both. `atlantis apply --group prod` selects their pending plans on the PR, skips members without one, and checks the usual apply requirements. `--group` is mutually exclusive with `-p`, `-d`, and `-w`.

Staging runs first when both groups are selected for apply. `run_after` sets that order during the notice period, then `depends_on` can set it on its own. The groups can plan in parallel. Within production, the API waits for the database when both are selected for plan or apply. A production-only apply still checks that each staging project with a result on the PR has applied or has a no-change plan.

## Transition

When `run_after` ships, deprecate `execution_order_group` and cyclic project-to-project `depends_on` configs. The notice period in [ADR 0004](0004-govern-feature-lifecycles.md) gives teams time to fix cycles and move off numeric ordering. A repo chooses either `execution_order_group` or `run_after`. Atlantis rejects configs that use both. Groups and apply prerequisite checks work with either.

During the notice period, Atlantis warns about deprecated configurations and cycles that would arise from combining `run_after` and `depends_on` for apply. It rejects cycles within `run_after` or group dependencies from the start.

After the notice period, Atlantis rejects dependency cycles. In repos using named ordering, `depends_on` then also orders selected applies as proposed in #6052. Atlantis checks the combined apply order for cycles. Numeric groups keep their scheduling and `abort_on_execution_order_fail` until removal. `abort_on_failure` serves the same purpose for named ordering.

## Consequences

Locks and results stay per project.

## Alternatives considered

- Keep numeric ordering and use groups for selection and defaults. This avoids a migration and keeps numeric stages.
- Use `depends_on` for all ordering. Teams would need another way to order a batch and still apply a project independently.
- Let projects join several groups. A database could join both `prod` and `database`, so Atlantis would need rules for competing defaults. Leave labels for a separate decision.

## References

- [Atlantis repository configuration](https://www.runatlantis.io/docs/repo-level-atlantis-yaml)
- [Add project `depends_on` (#3292)](https://github.com/runatlantis/atlantis/pull/3292)
- [Global apply with `depends_on` and numeric groups (#5791)](https://github.com/runatlantis/atlantis/issues/5791)
- [Apply failure with a no-change dependency (#4982)](https://github.com/runatlantis/atlantis/issues/4982)
- [Refresh pull status between execution groups (#6102)](https://github.com/runatlantis/atlantis/pull/6102)
- [Deprecate numeric execution groups in favor of `depends_on` (#6052)](https://github.com/runatlantis/atlantis/issues/6052)
