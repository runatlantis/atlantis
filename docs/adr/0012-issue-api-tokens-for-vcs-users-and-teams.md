# 12. Issue API tokens for VCS users and teams

Date: 2026-11-24

## Status

Proposed

Related issue: [#7206](https://github.com/runatlantis/atlantis/issues/7206).

## Context

Every API integration uses the same secret. If one integration leaks it, the operator has to rotate it for every caller, and Atlantis can't tell which integration made a request.

## Decision

Atlantis issues expiring tokens to a VCS user, or to a named integration that acts for a VCS team. A token carries an identity and nothing else. A personal token acts as its user, and a team token acts as its team, with that identity's current [grants](0010-use-one-permission-model-across-interfaces.md) and VCS repository access. For a team token, Atlantis checks the team's access to the repository. Which operations the API accepts at all is up to the operator, as described in [ADR 0006](0006-offer-the-same-core-operations-across-interfaces.md).

### Issuance

People issue personal tokens for their own accounts. Only server admins issue and revoke team tokens. A team token keeps working after its issuer leaves, until it expires or is revoked, and works wherever the team has grants. An integration that needs less than its team can do gets its own VCS team with narrower grants.

Operators set the default and maximum lifetime. To rotate, issue a replacement, move callers to it, then revoke the old token.

The example shows intended behavior. Field names and layout may change.

```yaml
# Team token issuance record
name: change-tickets
team: acme/change-bot
expires_in: 90d
```

The change-management system attaches plans and run status to change tickets using `acme/change-bot`'s `view` grant on `payments-infra`. Atlantis denies any action the team lacks a grant for, including unlisted commands such as `import`.

Atlantis generates a high-entropy secret with a recognizable prefix, so secret scanners can catch leaks. It shows the secret once and stores only its [hash](0009-handle-secrets-separately-from-configuration.md) and a public token ID in [durable storage](0005-use-durable-storage-with-one-data-model.md), so revocation applies on every replica. The audit log names the token, the user or team behind it, and its issuer.

## Transition

Tokens ship under the existing `api` experiment and require grants and durable storage.

Deprecate `--api-secret` once tokens cover its uses, including the drift API. Keep it available under legacy authorization until token support graduates and the [ADR 0004](0004-govern-feature-lifecycles.md) notice period has passed. With shared grants enforced, API requests require a token.

When the drift API is enabled, validate its authentication mode at startup. Legacy mode requires `--api-secret`. Grant enforcement requires token support.

## Consequences

Operators can rotate one integration's credential and see which integration made each request. A leaked team token exposes everything its team can do until it's revoked, so teams for integrations should stay narrow. Atlantis has to manage issuance, expiry, and revocation.

## Alternatives considered

- Give each token its own scope of repositories, projects, and actions. A leak would expose less, and every request would be checked against a second permission model on top of grants.
- Workload identity. No stored secrets, and it depends on the caller's platform and a separate trust mapping.
- Self-contained signed tokens. Atlantis could check them locally, and revoking one right away would still need shared state.

## References

- [Atlantis API endpoints](https://www.runatlantis.io/docs/api-endpoints)
