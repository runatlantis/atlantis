# 8. Configure Atlantis by scope

Date: 2026-12-09

## Status

Proposed

Related issue: [#7221](https://github.com/runatlantis/atlantis/issues/7221).

## Context

Atlantis has accumulated a long list of server flags, and its config file mirrors them. Operators need a clearer way to group related settings, control who changes them, and see which values govern a run.

## Decision

Put settings where the people responsible for them can manage them.

| Configuration | What belongs there |
| --- | --- |
| Server config | Deployment-wide settings such as storage, VCS connections, and command limits. |
| Server-side repo config | Operator-managed repository rules, shared workflows, and defaults for repos, groups, and projects. This is where operators decide what a repository can override. |
| Repo-side `atlantis.yaml` | Project definitions and selection, along with the settings the operator has delegated to the repository. |

Use scalars for individual settings and maps for related fields. Use a named map when operators may need several instances and must be able to refer to each one, such as two connections to different GitHub hosts. Use lists for collections such as allowed workflows and for entries that run or match in order, such as workflow steps and repository rules.

### Configuration for a run

For each run, take the current operator configuration, apply the matching server-side repo rules, and resolve the settings from the repository revision used for the run. Each setting defines how it inherits and what an explicit empty value means. Repository overrides require permission from the server. See the [permissions](0010-use-one-permission-model-across-interfaces.md), [policy](0011-check-policy-at-workflow-boundaries.md), and [project groups](0007-group-related-projects.md) proposals.

In this example, the server names two connections. The matching repo rule chooses one and lets the repository select an approved workflow and manage its grants. Field names and layout are illustrative.

```yaml
# Server config, with credentials omitted
vcs:
  public_github:
    type: github
    hostname: github.com
  corporate_github:
    type: github
    hostname: git.acme.example
```

```yaml
# Server-side repos.yaml
repos:
  - id: github.com/acme/payments
    source: public_github
    allowed_overrides: [workflow]
    allowed_workflows: [reviewed]
    enforce_access: true
    allow_repo_access: true
    config_approval:
      activation: after_merge
      files: [scripts/atlantis/**]

workflows:
  reviewed:
    plan:
      steps: [init, plan]
    apply:
      steps: [apply]
```

```yaml
# Repository atlantis.yaml
version: 3
projects:
  - name: payments
    dir: infra/payments
    workflow: reviewed
    access:
      apply:
        teams: [acme/payments-deployers]
```

The `payments` project runs the `reviewed` workflow on `public_github`. Changes to its repo-side `apply` grant or files under `scripts/atlantis/` require approval.

### Approve protected repository changes

Configuration approval ships with the [policy experiment](0011-check-policy-at-workflow-boundaries.md#configuration-approval). Atlantis compares what the PR would merge with the current target branch. Changes to grants or policy owners require approval, as do changes to project selection, group membership, or dependencies that alter which protections apply. Moving a project out of a group covered by a server policy requires approval even though the policy itself is unchanged. Operators can protect workflows and files too.

The approver must be someone other than the PR author and have `admin` authority over every affected scope under the current target-branch rules. Moving a project between groups requires authority over both groups. Atlantis checks protected files before running hooks and checks generated configuration before using its protected settings.

The operator controls when approved changes take effect.

- With `after_merge` (the default), the PR runs under the current target-branch rules after approval. The changes take effect when the PR merges.
- With `after_approval`, the approved rules can govern that PR. Other PRs continue using their target-branch rules.

Atlantis records who approved the change and what they approved. If an update to the PR or target branch changes the protected result, it needs fresh approval. A change that reaches the target branch becomes part of the baseline. Operators can require the shared `policy_check` status in the VCS and restrict direct pushes to enforce approval for merges outside Atlantis.

### Startup and runtime settings

The operator supplies the configuration source, database connection, access to encryption keys, and all other restart-only settings at startup.

Choose one source for the remaining operator settings. Use files or, later, [durable storage](0005-use-durable-storage-with-one-data-model.md) for settings Atlantis can activate while running. Both use the same schema, validation, and override rules. Both modes use the same [secret handling rules](0009-handle-secrets-separately-from-configuration.md).

To switch to managed mode, explicitly import the runtime settings from the files. After that, Atlantis reads the active revision on startup. It validates changes before activating a new revision across replicas. New runs use the active revision, and Atlantis records the operator and repository configuration each run used. Managed edits require administrative authority under the active rules and produce an audit record.

## Transition

Make structured config the primary way to configure the server. Preserve existing flag and environment precedence during migration. Deprecate each flag once structured config covers its uses and operators have a documented migration path.

## Consequences

Operators can tell who owns a setting and trace the configuration a run used. Managed config adds the work of coordinating activation across replicas.

## Alternatives considered

- Layer database edits over the operator's files. That would give a setting two possible sources and make it harder to predict which value a restart or a run would use.
