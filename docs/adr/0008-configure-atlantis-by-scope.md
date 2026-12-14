# 8. Configure Atlantis by scope

Date: 2026-12-09

## Status

Proposed

Related issue: [#7221](https://github.com/runatlantis/atlantis/issues/7221).

## Context

Atlantis's server config mirrors its flags. Some features can only be configured once, even when a deployment needs several instances. Other settings are server-wide, even when operators need a default they can override for a repository, project group, or project. It's also hard to trace which settings governed a run.

## Decision

Put each setting where the people responsible for it manage it.

| Configuration | What belongs there |
| --- | --- |
| Server config | Deployment-wide settings, such as storage, named VCS connections, and command limits |
| Server-side repo config (`repos.yaml`) | Rules per repository, shared workflows, grants, and what each repository may override |
| Repo-side `atlantis.yaml` | Projects, and the settings the operator delegates to the repository |

VCS connections are named, so one server can reach several hosts and other settings can refer to a connection by name. Each configured VCS host has one connection, which holds its automation credentials, team lookup, and optional sign-in settings. Each connection has one automation credential, either an app or a token, and each secret comes from one source. Repositories use the connection for their host. During migration, the connection takes its automation credentials from the existing provider flags.

### Configuration for a run

For each run, Atlantis takes the active operator configuration, applies the matching repo rules, and reads repo-side settings from the revision being run. Settings that decide who can act, such as repo-side grants and policy owners, come from the target branch unless the PR's change is approved (see below).

Each layer applies only within its scope. A `repos.yaml` entry can replace a server default for the repositories it matches, and later matching entries win. `atlantis.yaml` can replace a setting only for its own repository and only when `allowed_overrides` delegates it. Atlantis rejects any other repo-side setting, as it does today. Neither layer changes deployment-wide settings such as storage or VCS connections.

Atlantis builds the baseline from the target branch without running PR hooks and stores the resulting projects and settings in [durable storage](0005-use-durable-storage-with-one-data-model.md). A repository that generates its configuration needs a way to build that baseline without a PR or caller. If Atlantis can't build the baseline, it denies actions that depend on it. The same project list serves the UI and API outside a PR. Atlantis rebuilds it when first needed after the target branch moves.

Atlantis records the operator and repository configuration each run used.

The examples show intended behavior. Field names and layout may change.

```yaml
# Server config, credentials omitted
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
    allowed_overrides: [workflow]
    allowed_workflows: [reviewed]
```

Atlantis reaches `acme/payments` through the `github.com` connection, `public_github`, and the repository may choose the `reviewed` workflow.

### Approve access changes

Repo-side grants and policy owner overrides require shared grant enforcement and configuration approval. The operator must grant `admin` over the repository before delegating either. The grant can come from a server-side repo rule or a server-wide grant on the repository's VCS connection.

A PR that changes who can act needs configuration approval before Atlantis uses the change. That covers repo-side grants, policy owners, and the project definitions and group membership those rules depend on. Atlantis compares the PR with the stored target-branch rendering. The approver holds `admin` over every affected scope under the target branch's rules and isn't the PR author.

Once approved, the new rules govern that PR, so an apply can run under rules that never merge, and the audit record names the approved revision. Other PRs keep the target branch's rules until merge. A push or target-branch change that alters the result needs fresh approval.

Configuration approval is a built-in check in the [policy framework](0011-check-policy-at-workflow-boundaries.md). Each affected scope is a finding, an approval counts when the approver holds `admin` on that scope, and the result reports through `policy_check`. Operators who want approval to gate merges require `policy_check` in their VCS.

### Startup and runtime settings

Settings Atlantis needs to read managed config, or to recover from a bad managed change, are supplied at startup and never managed. These include the configuration source, the database connection, access to encryption keys, the listen address, and TLS settings. Managed mode requires startup config to name at least one server admin as a VCS user, along with the VCS connection and sign-in settings that user needs. Managed changes can add admins but can't remove or change these.

The remaining operator settings come from one source: files, or later [durable storage](0005-use-durable-storage-with-one-data-model.md) ("managed mode"). Both use the same schema, validation, and [secret handling](0009-handle-secrets-separately-from-configuration.md). To switch to managed mode, the operator imports the settings from the files once. After that, Atlantis validates each change and activates it on every replica, and new runs use the active revision. Managed edits require the `admin` grant and produce an audit record.

## Transition

Structured config becomes the primary way to configure the server. Existing flag and environment precedence stays the same during migration. Each flag is deprecated under [ADR 0004](0004-govern-feature-lifecycles.md) once structured config covers its uses and the migration is documented. Named VCS connections come first, because [web sign-in](0013-sign-in-and-manage-work-in-the-web-ui.md) and [permissions](0010-use-one-permission-model-across-interfaces.md) refer to them.

Configuration approval ships with the policy experiment in [ADR 0011](0011-check-policy-at-workflow-boundaries.md) and requires durable storage.

Managed mode ships as its own experiment and requires durable storage. Turning it off returns Atlantis to its files.

## Consequences

Operators can tell who owns a setting and trace the configuration a run used. Managed mode adds the work of activating changes across replicas.

## Alternatives considered

- Layer database edits over the operator's files. A setting would have 2 possible sources, and it would be harder to predict which value a restart or a run uses.
