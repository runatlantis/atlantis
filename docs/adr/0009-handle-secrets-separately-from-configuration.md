# 9. Handle secrets separately from configuration

Date: 2026-12-09

## Status

Proposed

Related issue: [#7222](https://github.com/runatlantis/atlantis/issues/7222).

## Context

Atlantis uses credentials that operators supply, such as a VCS client secret, and credentials it obtains while running, such as a signed-in user's VCS token. Operators need to review, diff, and export configuration without exposing either kind.

## Decision

### Secret references

Configuration names the secret a setting needs and never holds its value. The same reference works in files and in [managed configuration](0008-configure-atlantis-by-scope.md). The operator supplies the value separately, for example as an environment variable or a mounted file.

The example shows intended behavior. Field names may change.

```yaml
vcs:
  public_github:
    type: github
    hostname: github.com
    app:
      client_secret_env: GITHUB_APP_CLIENT_SECRET
```

Reads, exports, diffs, and logs show the reference. Audit records name who changed a reference and which setting it belongs to.

Open question: whether managed mode should also let Atlantis store operator-supplied secret values itself.

### Secrets Atlantis stores

When Atlantis needs a credential again, it encrypts the credential before writing it to durable storage. The operator supplies the encryption keys separately from the database. A VCS user token lives with the [web session](0013-sign-in-and-manage-work-in-the-web-ui.md) that uses it and is deleted when the session ends.

When Atlantis only needs to verify a credential, it stores a one-way hash. [API tokens](0012-issue-api-tokens-for-vcs-users-and-teams.md) work this way.

Stored credentials can be rotated and are removed when no longer needed. Plans, logs, and other artifacts follow the rules in [ADR 0005](0005-use-durable-storage-with-one-data-model.md).

## Transition

References ship alongside the existing credential settings. Each existing setting is deprecated once its migration is documented.

## Consequences

Operators can review configuration and rotate credentials independently. Deployments that store credentials need their encryption keys, including after a restore.

## Alternatives considered

- Put encrypted secret values in configuration. Credentials would end up in configuration history and exports, and each copy would be tied to the key that encrypted it.
