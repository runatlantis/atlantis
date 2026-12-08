# 6. Group related projects

Date: 2026-11-24

## Status

Proposed

Related issue: [#7138](https://github.com/runatlantis/atlantis/issues/7138). See also the [earlier ordering proposal in #6052](https://github.com/runatlantis/atlantis/issues/6052).

## Context

A team may want to plan or apply its production database and services together. Today that takes one command per project or a run across the whole repository. Teams also repeat the workflow setting on each project that uses it.

Numeric execution groups can put staging before production in a batch. To see what runs in each stage, you have to look up which projects share its number. `depends_on` checks prerequisites before apply, including when you target a single project.

## Decision

Give related projects a named group so operators can plan or apply them together. A project can belong to at most one group and override its defaults. The same workflow restrictions apply whether a repo chooses a workflow on a project or on a group. Atlantis still evaluates autoplan per project.

Operators can share groups through `repos.yaml`. A repo can define groups in `atlantis.yaml` and use server groups listed in `allowed_project_groups`. As with workflows, the repo definition wins when both use the same name. Each config must have unique group names. After resolving groups, Atlantis requires unique names across those groups and the named projects on the PR's target branch.

### Order and dependencies

| Setting | What it does |
| --- | --- |
| `run_after` | Orders work selected in the same invocation. A bare target name applies to `plan` and `apply`. A rule can limit ordering to specific commands. Later work can still run after a failure. |
| `depends_on` | Uses the existing apply check, including for prerequisites outside the selection. A group name is shorthand for listing its member projects. |

Projects and groups can name other projects or groups. Atlantis resolves names exactly and expands groups before validation. It rejects unknown ordering targets and cycles, including self-references. Cycle checks cover all projects on the target branch and run separately for `depends_on` and for each command's `run_after`. Cycle errors name the projects involved.

Atlantis schedules only selected projects and reports unmet prerequisites. Independent projects can run in parallel. With `abort_on_failure`, a failure skips work that hasn't started.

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

Both projects in `prod` inherit the server's `guarded` workflow. `atlantis plan --group prod` selects both projects, and `atlantis apply --group prod` selects their pending plans.

Staging runs before production when both groups are selected for apply. Plans for the two groups can run in parallel. Within production, the API waits for the database on both plan and apply when both projects are selected. A production-only apply still checks `depends_on`. Each staging project with a recorded result on the PR must have applied or have a plan with no changes.

## Transition

Mark `execution_order_group` as deprecated in the release that introduces `run_after`. Atlantis warns on use. A repo uses one ordering model at a time. Numeric ordering and `abort_on_execution_order_fail` stay available during deprecation. Groups and `depends_on` work with either. Removal follows Atlantis's deprecation policy.

## Consequences

Locks and results stay per project. Repositories with existing `depends_on` cycles must fix them before upgrading.

## Alternatives considered

- Keep numeric ordering and use groups for selection and defaults. This avoids an ordering migration and leaves operators using numbers to specify order.
- Use `depends_on` for all ordering, as proposed in #6052. A team can use `run_after` to put staging first in a batch and still apply production on its own while staging has a pending plan. A `depends_on` rule would block that apply, so using it for ordering alone would require an option.

## References

- [Atlantis repository configuration](https://www.runatlantis.io/docs/repo-level-atlantis-yaml)
- [Add project `depends_on` (#3292)](https://github.com/runatlantis/atlantis/pull/3292)
- [Global apply with `depends_on` and numeric groups (#5791)](https://github.com/runatlantis/atlantis/issues/5791)
- [Apply failure with a no-change dependency (#4982)](https://github.com/runatlantis/atlantis/issues/4982)
- [Refresh pull status between execution groups (#6102)](https://github.com/runatlantis/atlantis/pull/6102)
- [Deprecate numeric execution groups in favor of `depends_on` (#6052)](https://github.com/runatlantis/atlantis/issues/6052)
