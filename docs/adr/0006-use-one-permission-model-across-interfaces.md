# 6. Use one permission model across interfaces

Date: 2026-11-24

## Status

Proposed

Related issue: [#7205](https://github.com/runatlantis/atlantis/issues/7205).

## Context

Atlantis knows who wrote a PR comment and can check the commenter's teams or ask an external authorization service. The web UI's optional basic auth uses a shared password. Anyone who gets in can see plans and discard them across repositories, even if Atlantis would refuse the same person's unlock comment. The experimental API also uses a shared secret with broad authority to operate.

## Decision

Operators use one permission model to describe who can perform an action on a repository, group, or project. Atlantis checks the same grants whether the request comes from a PR comment, the web UI, or the API.

[API tokens](https://github.com/runatlantis/atlantis/issues/7206) let people and automation use those grants through the API. A token’s scope can narrow what its caller can do. [Project groups](https://github.com/runatlantis/atlantis/pull/7139) let a rule cover a set of projects, such as production. Permissions decide who can request an action. [Workflow policy](https://github.com/runatlantis/atlantis/issues/7207) decides whether it can proceed, for example during a deploy freeze. The configuration ADR defines how changes to these rules are approved.

### Caller identity

A VCS account is identified by its stable provider ID and the configured VCS connection. PR comments already carry a VCS identity. The UI gets one from [web sign-in](https://github.com/runatlantis/atlantis/issues/7101). On repositories that enforce shared permissions, autoplan uses the verified VCS account that triggered it. If Atlantis can't verify the account or the account lacks the `plan` grant, Atlantis skips autoplan and reports it on the PR. Scheduled jobs use their configured automation identity.

For each request to read protected repository data or run a repository action, Atlantis checks the caller's current repository access with the VCS. It also checks team membership when a grant depends on it. For a [team token](https://github.com/runatlantis/atlantis/pull/7215), it checks the team's repository access.

### Grants and enforcement

Operators grant actions individually, including viewing, planning, applying, unlocking, canceling, state operations, policy approval, and administration. A person qualifies by matching a listed VCS user or belonging to a listed VCS team.

Atlantis rejects team grants at configuration validation when the VCS connection lacks team lookup support. If a lookup fails, Atlantis logs the failure and can still authorize the action through another verified grant. Operators can grant access directly to VCS users when the connection can't resolve a team's membership.

The VCS controls who can read PR comments. Atlantis checks `view` for the plans, logs, and run history it serves, even when a comment contains the same output. Direct links use the same check. Lists and counts show only what the person can view. Managing a [team API token](https://github.com/runatlantis/atlantis/issues/7206) requires admin authority over the entire token scope. Approving a policy exception also requires ownership of the policy. Repository access, workflow restrictions, and apply requirements still apply.

With the permission experiment enabled, operators choose which repositories enforce shared grants in server configuration. Enforcing repositories require a verified caller and the relevant grant for data and actions, including in the existing UI. Before cloning or running hooks, it checks for a repository grant or an applicable project grant under the rules in force for that PR. Once Atlantis knows which projects the command targets, it skips and reports projects the caller can't act on. Atlantis checks VCS access and grants again when queued work starts.

For an action that changes shared state across repositories, Atlantis checks every affected repository first. The audit record names the account, action, and interface.

### Configuration

Operators enable grant enforcement in `repos.yaml`. A separate opt-in, `allow_repo_access: true`, lets the repository define repository, group, and project grants in `atlantis.yaml`. This requires the configuration approval check, which ships with the policy experiment. Server-wide grants stay in server configuration. When a grant depends on repo-controlled project definitions or group membership, changes that determine which grant applies also need the configuration approval check, including for server-defined grants.

In this example, members of the VCS team `acme/payments-auditors` who have repository access can read plans and logs. Separate grants control plan and apply. The `source` field selects the server’s named `public_github` connection for resolving users and teams.

The YAML examples illustrate the intended behavior. Field names and layout may change during implementation.

```yaml
# Server-side repos.yaml
repos:
  - id: github.com/acme/payments-infra
    source: public_github
    enforce_access: true
    allow_repo_access: true
    access:
      view:
        teams: [acme/payments-auditors]
      plan:
        teams: [acme/engineering]
      apply:
        teams: [acme/platform-ops]
      admin:
        teams: [acme/payments-admins]
```

Grants carry through from the server to the repository and then to projects, with a group in between where one is configured. Each operation grant adds to the inherited list unless it sets `inherit: false`. An empty replacement denies that action. A server-wide grant identifies the VCS connection for any user or team it names. Presets such as `viewer` and `operator` can expand to ordinary operation grants and follow the same inheritance rules.

An `admin` grant lets someone manage permissions at its scope and below. Administrative authority from a broader scope continues to apply. Server admins also handle deployment-wide operations such as revoking sessions. Admins still need the applicable grant to plan, apply, or run other repository operations. An operator with access to server configuration can disable `allow_repo_access` and restore grants from the server.

The server grants apply to `acme/platform-ops` for `payments-infra`. The repository file below replaces that team with `acme/deployers` across the repository and uses `acme/database-ops` for `prod-database`. The plan and view grants keep their original scopes.

```yaml
# Repository atlantis.yaml
version: 3
access:
  apply:
    inherit: false
    teams: [acme/deployers]

projects:
  - name: prod-database
    dir: terraform/prod/database
    access:
      apply:
        inherit: false
        teams: [acme/database-ops]
```

## Transition

Shared grants ship behind a server-side experiment. Atlantis rejects legacy team and group allowlists and external `team_authz` configuration at startup when the experiment is enabled. Before enabling it, operators migrate their legacy rules to shared grants or an applicable workflow policy and opt every previously protected repository into the replacement checks. The server command allowlist and existing argument, workflow, and policy checks still apply.

Start with server-managed grants. PR comments can use them on their own. The web UI uses the same grants and requires a verified VCS identity for enforcing repositories. The new web UI rolls out behind a server-side experiment under [ADR 0004](0004-govern-feature-lifecycles.md). Until API tokens ship, shared-secret requests are denied for repositories that enforce the new grants. The [API token proposal](https://github.com/runatlantis/atlantis/issues/7206) covers the shared-secret transition.

## Consequences

A team can manage command access through the VCS groups it already uses, and an auditor can read plans for one repository without infrastructure permissions. With repo-side grants enabled, the repository's merge process controls which changes become the baseline.

## Alternatives considered

- Define separate permission rules for each interface. This lets operators tailor each interface and requires them to keep access rules in sync.
- Server-only grants simplify operation but every delegated change requires a server configuration edit.
