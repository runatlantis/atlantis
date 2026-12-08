# 6. Use one permission model across interfaces

Date: 2026-11-24

## Status

Proposed

Related issue: [#7205](https://github.com/runatlantis/atlantis/issues/7205).

## Context

Atlantis knows who wrote a PR comment and can check the commenter's teams or ask an external authorization service. The web UI's optional basic auth uses a shared password. Anyone who gets in can see plans and discard them across repositories, even if Atlantis would refuse the same person's unlock comment. The experimental API also uses a shared secret with broad authority to operate.

## Decision

Operators use one permission model to describe who can perform an action on a repository, group, or project. Atlantis checks the same grants whether the request comes from a PR comment, the web UI, or the API.

[API tokens](https://github.com/runatlantis/atlantis/issues/7206) let people and automation use those grants through the API. A token’s scope can narrow what its caller can do. [Project groups](https://github.com/runatlantis/atlantis/pull/7139) let a rule cover a set of projects, such as production. Permissions decide who can request an action. [Workflow policy](https://github.com/runatlantis/atlantis/issues/7207) decides whether it can proceed, for example during a deploy freeze. Configuration approval keeps a PR from changing the rules that govern it.

### Caller identity

A VCS account is identified by its stable provider ID and the configured VCS connection. PR comments already carry a VCS identity. The UI gets one from [web sign-in](https://github.com/runatlantis/atlantis/issues/7101). Atlantis verifies a caller’s VCS repository access before showing repository data or running a command. For a [team token](https://github.com/runatlantis/atlantis/pull/7215), it verifies the team’s access. Autoplan uses the PR author's grants, and scheduled jobs use their configured automation identity.

Atlantis checks repository access and team membership within a documented freshness window. A failed lookup can't extend that window.

### Grants and enforcement

Operators grant actions individually, including viewing, planning, applying, unlocking, canceling, state operations, policy approval, and administration. A person qualifies by matching a listed VCS user or belonging to a listed VCS team. A team grant applies only when Atlantis can verify membership in that team through the configured VCS integration. The VCS controls who can read PR comments. Atlantis checks `view` for the plans, logs, and run history it serves, even when a comment contains the same output. Direct links use the same check. Lists and counts show only what the person can view. Issuing a team API token requires an `issue_team_tokens` grant for each repository in scope. Server-wide administration grants cover actions such as revoking tokens and ending sessions. Approving a policy exception also requires ownership of the policy. Repository access, workflow restrictions, and apply requirements still apply.

An operator enables enforcement for a repository in server config. Enforcing repositories require a verified caller and the relevant grant for data and actions, including in the existing UI. Before cloning or running hooks, it checks for a repository grant or an applicable project grant under the rules in force for that PR. Once Atlantis knows which projects the command targets, it skips and reports projects the caller can't act on. It checks again as queued work starts.

For an action that changes shared state across repositories, Atlantis checks every affected repository first. The audit record names the account, action, and interface.

### Configuration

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
      approve_config:
        teams: [acme/payments-admins]
    config_approval:
      activation: after_merge
      files: [scripts/atlantis/**]
```

Grants carry through from the server to the repository and then to projects, with a group in between where one is configured. Each rule adds to the inherited list for that action unless it sets `inherit: false`. An empty replacement denies the action. A server-wide grant identifies the VCS connection for any user or team it names.

The server grants apply to `acme/platform-ops` for `payments-infra`. The repository file below replaces that team with `acme/deployers` across the repository and uses `acme/database-ops` for `prod-database`. With `after_merge`, those changes govern work once they reach the target branch. The plan and view grants keep their original scopes.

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

### Configuration approval

An operator can enable grant enforcement with `enforce_access: true` in `repos.yaml`. A separate opt-in, `allow_repo_access: true`, lets the repository define its own grants in `atlantis.yaml`. Server-wide grants and the `approve_config` grant stay in server configuration.

Atlantis compares the configuration the PR would merge with the current target branch. A person with the server-defined `approve_config` grant who isn't the PR author must approve protected changes before they can affect a hook, plan, or apply. Protected changes include edits to grants or policy owners and edits to project selection, group membership, or dependencies that change which protections apply. Approval is required for those edits even when the grants and policy owners are managed entirely on the server. Operators can also protect workflows and files. Atlantis checks protected files before running hooks and checks generated configuration before using its protected settings.

The operator can set `config_approval.activation` in `repos.yaml`.

- With `after_merge` (the default), approval lets the PR proceed under the current target-branch rules. The changed rules take effect after merge.
- With `after_approval`, the approved rules can govern work on that PR. Other PRs continue using their own target-branch rules.

Atlantis uses the current target-branch rules to decide who can approve changes. It records the approver and the protected changes they approved. If the PR or target branch changes the protected result, Atlantis requires fresh approval. The result is part of the shared [PR policy status](https://github.com/runatlantis/atlantis/pull/7214).

Any change that reaches the target branch becomes part of the baseline. Document that operators can require the shared policy check in their VCS and restrict direct pushes if they want configuration approval enforced for merges outside Atlantis.

## Transition

Start with server-managed grants. PR comments can use them on their own. The web UI uses the same grants and requires a verified VCS identity for enforcing repositories. Keep existing comment checks during migration, including external authorization with its project context. Document when each interface starts using the shared model. The new web UI rolls out behind a server-side experiment under [ADR 0004](0004-govern-feature-lifecycles.md). Until API tokens ship, shared-secret requests are denied for repositories that enforce the new grants. The experimental API can switch to tokens in one release.

## Consequences

A team can manage command access through the VCS groups it already uses, and an auditor can read plans for one repository without infrastructure permissions. Atlantis has to keep access checks current across replicas. With repo-side grants enabled, the repository's merge process controls which changes become the baseline.

## Alternatives considered

- Use role presets in the UI and separate rules for PR comments. Presets simplify setup, and a person may be able to unlock a project in one interface only.
- Server-only grants simplify operation but every delegated change requires a server configuration edit.
