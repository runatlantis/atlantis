# 6. Issue API tokens for VCS users and teams

Date: 2026-11-24

## Status

Proposed

Related issue: [#7206](https://github.com/runatlantis/atlantis/issues/7206).

## Context

Today every API integration uses the same secret. If one integration leaks its credential, the operator has to rotate it for every caller. Atlantis also has no way to say which integration made a request.

## Decision

Atlantis issues an expiring token to a VCS user or to a named integration acting for a VCS team. Each request must fit the token's scope and the current grants of the user or team it represents. Atlantis verifies that user’s or team’s VCS access to the repository. Team tokens require an integration that can verify the team’s access. They keep working after their issuer leaves as long as the team retains access, subject to the same freshness window as other permission checks. Human review and approval still require a person. See [shared permissions proposal](https://github.com/runatlantis/atlantis/issues/7205).

### Issuance and scope

People can issue personal tokens for their own VCS accounts. Issuing a team token requires membership in that team and the `issue_team_tokens` grant for every repository in scope. An operator with the server’s token revocation grant can revoke a token after its issuer leaves.

The nightly job below can plan `prod-database` while `acme/engineering` keeps its plan grant. The same token cannot apply the plan or run against another project.

The YAML examples illustrate the intended behavior. Field names and layout may change during implementation.

```yaml
# Illustrative team token issuance record
name: nightly-drift
team: acme/engineering
scope:
  repository: github.com/acme/payments-infra
  projects: [prod-database]
  actions: [plan]
expires_in: 30d
```

Atlantis shows the secret once. The token record in [durable storage](0005-use-durable-storage-with-one-data-model.md) contains a public ID and a hash of the secret. Every replica reads the same revocation records. The audit log identifies the token, the user or team behind it, and who issued it.

## Transition

Replace `--api-secret` when tokens ship. The API is experimental, so integrations switch credentials when they upgrade. The upgrade instructions explain how to issue tokens, update callers, and remove the old setting and credential. See [ADR 0004](0004-govern-feature-lifecycles.md).

## Consequences

Operators can rotate a single integration's credential and see which integration made a request. They have to choose the access each token needs, and Atlantis has to manage issuance, expiry, and revocation.

## Alternatives considered

- Giving a token all of the account's permissions makes issuance simpler but exposes every current grant if it leaks.
- Workload identity avoids stored secrets but depends on the caller's platform and a separate trust mapping.
- Self-contained tokens can be checked locally, but revoking one immediately still needs shared state.

## References

- [shared permissions proposal](https://github.com/runatlantis/atlantis/issues/7205)
- [Atlantis API endpoints](https://www.runatlantis.io/docs/api-endpoints)
