# 9. Handle secrets separately from configuration

Date: 2026-12-09

## Status

Proposed

Related issue: [#7222](https://github.com/runatlantis/atlantis/issues/7222).

## Context

Atlantis uses credentials supplied by operators and obtains others while it runs. A VCS connection might need a client secret, while a signed-in user might leave Atlantis with a token to check repository access later. Operators need to be able to review and export configuration without exposing those credentials.

## Decision

### Secret references

Configuration names the secret a setting needs. The same reference works whether the setting comes from a file or a managed configuration revision. File-based deployments supply the value separately, for example through an environment variable or a mounted secret. Managed configuration can use operator-supplied secrets too. Whether Atlantis can also provision and store those values in durable storage remains open. See the [configuration model](0008-configure-atlantis-by-scope.md).

For example, this VCS connection reads its sign-in secret from the environment variable the operator provides. The field name is illustrative.

```yaml
vcs:
  public_github:
    type: github
    hostname: github.com
    sign_in:
      client_secret_env: GITHUB_APP_CLIENT_SECRET
```

Use references in configuration reads, exports, diffs, and logs. Audit records identify who changed a reference and which setting changed. The operator controls which secrets a setting can use.

### Secrets Atlantis stores

When Atlantis needs a credential again, encrypt it before writing it to durable storage. The operator supplies access to the encryption keys separately from the database. For example, a VCS user token needed for later repository checks belongs with the session that uses it and is deleted when that session ends. See the [web sign-in proposal](0013-sign-in-and-manage-work-in-the-web-ui.md).

When Atlantis only needs to verify a credential, store a one-way verifier. For example, an Atlantis API token can be checked against a hash. See the [API tokens proposal](0012-issue-api-tokens-for-vcs-users-and-teams.md).

Keep stored credentials with the record that uses them, such as a session or connection. Support rotation and remove credentials when they are no longer needed. Plans, logs, and other workflow artifacts follow the storage and retention rules in [ADR 0005](0005-use-durable-storage-with-one-data-model.md).

## Transition

Introduce references alongside existing credential settings and document how to migrate them before deprecation.

## Consequences

Operators can review configuration and rotate credentials separately. Deployments that retain credentials need access to the keys used to encrypt them, including after a restore.

## Alternatives considered

- Put encrypted secret values directly in configuration. That would carry credentials into configuration history and exports, and tie each copy to the key used to encrypt it.
