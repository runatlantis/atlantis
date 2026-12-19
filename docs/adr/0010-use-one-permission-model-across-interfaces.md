# 10. Use one permission model across interfaces

Date: 2026-11-24

## Status

Proposed

Related issue: [#7205](https://github.com/runatlantis/atlantis/issues/7205).

## Context

Atlantis checks PR comments against team allowlists such as `--gh-team-allowlist`, or asks an external `team_authz` service. The web UI's optional basic auth uses one shared password, and anyone who gets in can discard locks in any repository, even if Atlantis would refuse the same person's unlock comment. The API uses one shared secret with full authority. Each interface has its own rules for the same action.

## Decision

Operators use one set of grants to say who can do what. Atlantis checks those grants for PR comments, the new web UI, and API requests using identity-bound tokens.

### Grants

List the actions each VCS user or team can take. Atlantis evaluates grants for each action, such as `plan`, `apply`, `unlock`, state operations, policy approval, and `admin`.

Grants flow from the server to repositories, [project groups](0007-group-related-projects.md), and projects. Each scope adds assignees by default. Set an action's `inherit` entry to `false` to use only the assignees at that scope. If there are none, Atlantis denies the action. Where grants are enforced, Atlantis denies any action for which the caller has no effective grant.

An operation grant includes access to the data needed to perform the operation and review its results within its effective scope. For example, `plan` lets the caller read the resulting plan and logs, and `apply` lets them read the saved plan they can apply. A standalone `view` grant gives read access to plans, logs, and run history.

`admin` lets someone manage grants at its scope and below. Narrower scopes can add admins. Atlantis rejects `inherit: {admin: false}`. Admins need the usual grants to plan or apply.

Server-wide grants identify the VCS connection for each user or team. Repositories inherit grants for their own connection, subject to the usual repository access and team membership checks. Server-wide `admin` also covers deployment-wide operations such as issuing team tokens and revoking sessions.

Server-side repo config holds grants by default. With `allowed_overrides: [access]`, a repository can also define grants in `atlantis.yaml`. Allowing `access` overrides requires the [policy experiment](0011-check-policy-at-workflow-boundaries.md). A PR that changes them needs [configuration approval](0008-configure-atlantis-by-scope.md#approve-access-changes).

Group and project grants prevent mistakes, such as one team applying another team's project by accident. They don't isolate projects from each other. Projects in a repository share the server's credentials, and a PR controls each project's backend and provider configuration. A project that needs isolation belongs in its own repository.

### Identity

Atlantis identifies a VCS account by its provider ID and VCS connection. PR comments carry that identity, the UI gets it from [web sign-in](0013-sign-in-and-manage-work-in-the-web-ui.md), and the API from [tokens](0012-issue-api-tokens-for-vcs-users-and-teams.md). Autoplan runs as the account that triggered it. If that account can't be verified or lacks `plan`, Atlantis skips autoplan and says so on the PR.

For each request, Atlantis verifies the caller's current repository access with the VCS. Team grants require a connection that supports team lookup, and Atlantis verifies membership when the caller is a user. If a team lookup fails, another verified grant can still authorize the action.

For example, `users: {'*': [view]}` grants `view` to every verified VCS collaborator on the repository, including those using personal tokens. Atlantis uses the same VCS access checks. Public visibility alone is insufficient, and team tokens need a grant for their team.

### Enforcement

The server flag `--allow-commands` sets the ceiling across interfaces that enforce shared grants. Operators can narrow it for an interface or set `allowed_commands` alongside `access` in server-side repository config. Atlantis runs a command only when every applicable list allows it and the caller has a grant. An omitted list inherits, and `[]` disables all commands at that scope. The same rule can extend to group and project limits.

Before checking out the PR or running its hooks, Atlantis checks that the caller holds the requested action somewhere in the repository, as the allowlist check does today. After discovery, it skips and reports each project the caller can't act on. It checks again when queued work starts.

Atlantis checks read access to plans, logs, and run history on lists and direct links. PR comments stay visible to anyone the VCS lets read the PR. The audit log names the account, action, and interface for each request.

### Example

The examples show intended behavior. Field names and layout may change.

With `--allow-commands=plan,apply,unlock,import`, this server config limits identity-bound API requests to `plan`. PR comments and the UI inherit the server list.

```yaml
# Server config
interfaces:
  api:
    allowed_commands: [plan]
```

```yaml
# Server-side repos.yaml
repos:
  - id: github.com/acme/payments-infra
    allowed_overrides: [access]
    allowed_commands: [plan, apply, unlock, import]
    access:
      users:
        maya: [view]
      teams:
        acme/payments-auditors: [view]
        acme/engineering: [plan]
        acme/platform-ops: [apply, unlock]
        acme/payments-admins: [admin]
```

```yaml
# Repository atlantis.yaml
version: 3
projects:
  - name: prod-database
    dir: terraform/prod/database
    access:
      inherit:
        apply: false
      teams:
        acme/database-ops: [apply]
```

Maya and the auditors can browse plans, logs, and run history. Engineering can plan and see its results. Platform ops can apply and unlock, and can open the saved plans it can apply. On `prod-database`, only database ops can apply and read the saved plan through that grant. Even an allowed command such as `import` needs a grant.

## Transition

Grant enforcement ships as a server-side experiment. As an exception to the separate activation rule in [ADR 0004](0004-govern-feature-lifecycles.md), opting in switches PR comments to shared grants for every repository. Deployments outside the experiment keep their legacy checks.

Before opting in, migrate the legacy settings to server-wide grants or to a [workflow policy](0011-check-policy-at-workflow-boundaries.md) for rules that grants can't express. For example, `*:plan` becomes a user wildcard grant for `plan` on the corresponding VCS connection. A rule such as `engineering:*` expands into explicit grants for the commands it allows at migration.

Deprecate the legacy settings once the replacement covers their uses. Keep them available in legacy mode until the replacement graduates and the ADR 0004 notice period has passed. Graduation removes the experiment opt-in. Make shared grants the default in the same release through a separate reviewed change under ADR 0004. Announce the new default and migration steps in advance.

PR comments can enforce grants on their own. The new web UI uses verified [VCS sign-in](0013-sign-in-and-manage-work-in-the-web-ui.md), and identity-bound [API tokens](0012-issue-api-tokens-for-vcs-users-and-teams.md) use the caller's grants. The legacy UI and `--api-secret` keep their existing authorization during the transition. Moving `team_authz` rules to workflow policies also needs the [policy experiment](0011-check-policy-at-workflow-boundaries.md).

## Consequences

Teams manage access through the VCS teams they already have. An auditor can read one repository's plans without permission to change infrastructure. Operators can migrate their allowlists to server-wide grants.

## Alternatives considered

- Separate rules for each interface. Operators could tailor each one, and would have to keep them in sync.
- Server-only grants. Simpler, and every delegated change needs a server config edit.
