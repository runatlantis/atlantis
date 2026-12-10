# 6. Issue API tokens for VCS users and teams

Date: 2026-11-24

## Status

Proposed

Related issue: [#7206](https://github.com/runatlantis/atlantis/issues/7206).

## Context

Today every API integration uses the same secret. If one integration leaks its credential, the operator has to rotate it for every caller. Atlantis also has no way to say which integration made a request.

## Decision

Atlantis issues an expiring token to a VCS user or to a named integration acting for a VCS team. Each request must fit the token's scope and the current grants of the user or team it represents. Atlantis authorizes a token request only if it can verify the user’s or team’s current access to the repository through the VCS. Team tokens can outlive their issuer as long as the team retains access. Human review and approval still require a person. See [shared permissions proposal](https://github.com/runatlantis/atlantis/issues/7205).

### Issuance and scope

People can issue personal tokens for their own VCS accounts. An admin can list, issue, and revoke team tokens if their authority covers the token’s entire scope. The issuer can use the token to exercise the team’s existing grants within that scope.

Operators set the default and maximum token lifetime. To rotate a token, issue a replacement and switch callers to it while both tokens are valid, then revoke the old one.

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

Atlantis generates a high-entropy secret with a recognizable prefix so secret scanners can detect leaked tokens. It shows the secret once and stores its hash alongside a public token ID in [durable storage](0005-use-durable-storage-with-one-data-model.md). Every replica reads the same revocation records. The audit log identifies the token, the user or team behind it, and who issued it.

## Transition

API tokens roll out under the existing `api` experiment and require shared permissions and durable storage to be enabled.

Deprecate `--api-secret` when API tokens ship. Existing endpoints can still accept it for repositories that haven’t enabled shared permissions. Repositories that enforce shared permissions require scoped tokens for API requests, including drift detection and remediation. Drift on other repositories can migrate on its own schedule. See [ADR 0004](0004-govern-feature-lifecycles.md).

## Consequences

Operators can rotate a single integration's credential and see which integration made a request. They have to choose the access each token needs, and Atlantis has to manage issuance, expiry, and revocation.

## Alternatives considered

- Giving a token all of the account's permissions makes issuance simpler but exposes every current grant if it leaks.
- Workload identity avoids stored secrets but depends on the caller's platform and a separate trust mapping.
- Self-contained tokens can be checked locally, but revoking one immediately still needs shared state.

## References

- [shared permissions proposal](https://github.com/runatlantis/atlantis/issues/7205)
- [Atlantis API endpoints](https://www.runatlantis.io/docs/api-endpoints)
