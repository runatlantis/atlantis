# 13. Sign in and manage work in the web UI

Date: 2026-11-24

## Status

Proposed

Related issue: [#7101](https://github.com/runatlantis/atlantis/issues/7101).

## Context

The web UI uses one shared password when basic auth is on, and is open to anyone who can reach it when basic auth is off. To offer the [same operations as PR comments and the API](0006-offer-the-same-operations-across-interfaces.md), it needs to know who is asking.

## Decision

People can follow a PR in the web UI: see project status and earlier runs, open plans and logs, and apply from the plan page if they have the grant. A link to a plan returns there after sign-in. Every operation goes through the same [permission checks](0010-use-one-permission-model-across-interfaces.md) and execution path as a PR comment or API request.

### Sign-in

People sign in with their VCS account, and Atlantis ties the account to the VCS connection that verified it. Operators can restrict sign-in to particular organizations, and can still put basic auth or an SSO proxy in front of the UI. The VCS owns identity mapping and SSO policy.

Before showing protected data or running an action, Atlantis checks the user's current repository access with the VCS and their grants. A change at the identity provider takes effect once the VCS enforces it.

Some VCS installs can't sign users in through OAuth, such as Azure DevOps Server with Windows authentication. A VCS connection can use a trusted sign-in broker instead. The broker authenticates the user against the VCS and reports the verified account. Atlantis checks that the response came from the configured broker for that connection and sign-in attempt. Each broker integration is tested end to end before it is offered.

OAuth uses PKCE and state, and OIDC also checks the nonce. Browser actions use CSRF protection, and sign-in redirects stay within the UI.

### Sessions

Sessions live in [durable storage](0005-use-durable-storage-with-one-data-model.md), so any replica can serve a request and revoking a session applies everywhere. Sessions expire. Server admins can revoke one session or all of them from the UI.

If repository checks need the user's VCS access token, Atlantis stores it [encrypted](0009-handle-secrets-separately-from-configuration.md) with the session and deletes it when the token expires or the session ends. The first rollout keeps only access tokens. When one expires, the user signs in again.

### Configuration

Enable sign-in explicitly on each named VCS connection that offers it. See [ADR 0008](0008-configure-atlantis-by-scope.md). When the connection's automation credential is an app that also supports user sign-in, such as a GitHub App, sign-in uses that app. Otherwise `sign_in` names a separate OAuth client.

The example shows intended behavior. Field names and layout may change.

```yaml
# Server config
vcs:
  public_github:
    type: github
    hostname: github.com
    app:
      id: 123456
      private_key_file: /etc/atlantis/github-app.pem
      client_id_env: GITHUB_APP_CLIENT_ID
      client_secret_env: GITHUB_APP_CLIENT_SECRET
    sign_in:
      enabled: true        # uses the app above
  corporate_gitlab:
    type: gitlab
    hostname: gitlab.acme.example
    token_env: GITLAB_BOT_TOKEN
    sign_in:               # GitLab needs its own OAuth application
      enabled: true
      client_id_env: GITLAB_SIGN_IN_CLIENT_ID
      client_secret_env: GITLAB_SIGN_IN_CLIENT_SECRET
```

## Transition

The new UI ships as a server-side experiment under [ADR 0004](0004-govern-feature-lifecycles.md) and requires durable storage. It starts with VCS sign-in and grants for the existing pages and actions, and adds views and operations over time. When [shared grants](0010-use-one-permission-model-across-interfaces.md) are enforced, the new UI requires a verified VCS account and the relevant grant for repository data and actions. The existing UI, including the lock pages, keeps its current authorization while it is available. Basic auth can still gate who reaches the new UI.

## Consequences

Operators can see who did what in the UI and revoke sessions across replicas, at the cost of running durable storage. Deployments that keep user tokens also need an encryption key they can rotate.

## Alternatives considered

- Use proxy or identity-provider accounts for actions. Atlantis would have to keep those accounts linked to VCS users, and a stale link could change what someone can do depending on where they ask.
- Store sessions in encrypted browser cookies. No shared session store, and revoking one session early would need shared revocation state or a key reset that signs everyone out. See [PR #7102](https://github.com/runatlantis/atlantis/pull/7102).

## References

- [Web UI refactor request (#6158)](https://github.com/runatlantis/atlantis/issues/6158)
- [Existing web UI work (#6176)](https://github.com/runatlantis/atlantis/pull/6176)
