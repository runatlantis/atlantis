# 13. Sign in and manage work in the web UI

Date: 2026-11-24

## Status

Proposed

Related issue: [#7101](https://github.com/runatlantis/atlantis/issues/7101).

## Context

The current web UI uses a shared password when basic auth is enabled. Otherwise, anyone who can reach it can use it. As Atlantis brings the same operations to PR comments, the web UI, and the API, it needs to know who's asking and which operations they're allowed to run.

## Decision

Let people follow a PR from the web UI. They can see project status and earlier runs, open plans and logs, and apply from the plan page if they have permission. A plan link takes the user back to that plan after sign-in. Each operation follows the same Atlantis permission checks and execution path as a PR comment or API request. See the [permissions proposal](0010-use-one-permission-model-across-interfaces.md) and the [shared operations proposal](0006-offer-the-same-core-operations-across-interfaces.md).

### Sign-in

People sign in with their VCS account. Atlantis ties the account to the VCS connection that verified it. Operators can restrict sign-in to particular organizations and use basic auth or an SSO proxy to control who reaches the UI. The VCS owns identity mapping and SSO policy.

Before showing protected data or running a repository action, Atlantis checks the user's current repository access and the applicable Atlantis permissions. Changes at the identity provider affect repository access once the VCS enforces them.

Where Atlantis can't sign users in directly, a VCS connection may use a trusted sign-in broker. The broker authenticates the user with the VCS and reports the account that instance verified. Atlantis checks that the response came from the configured broker and belongs to that connection and sign-in attempt. The VCS still decides repository access. Azure DevOps Server's Windows authentication is a candidate. Each broker integration must be verified end to end before it is offered.

### Sessions

Keep sessions in [durable storage](0005-use-durable-storage-with-one-data-model.md) so any replica can handle a request. Sessions expire. Server administrators can revoke one session or all web sessions from the UI, and revocation applies across replicas.

If repository checks require a user access token, Atlantis encrypts it with a rotatable key before writing it to the session database. Atlantis deletes its copy when the token expires or the session ends. The first rollout retains only access tokens. When a token expires or the VCS requires reauthorization, the user signs in again through the VCS. Key rotation keeps active sessions usable.

OAuth uses PKCE and state. OIDC also checks the nonce. Browser actions require CSRF protection, and sign-in redirects stay within the UI. Provider documentation explains when credential revocation takes effect.

### Configuration

Set up sign-in under the named VCS connections used by the experiment. Existing provider flags continue to configure automation. In this example, GitLab gets a sign-in client alongside its existing automation token, and a shared permissions rule can refer to the GitHub connection by name. Field names and layout are illustrative.

```yaml
# Server configuration
vcs:
  public_github:
    type: github
    hostname: github.com
    sign_in:
      client_id_env: GITHUB_APP_CLIENT_ID
      client_secret_env: GITHUB_APP_CLIENT_SECRET

  corporate_gitlab:
    type: gitlab
    hostname: gitlab.acme.com
    sign_in:
      client_id_env: GITLAB_SIGN_IN_CLIENT_ID
      client_secret_env: GITLAB_SIGN_IN_CLIENT_SECRET
```

## Transition

Roll out the new UI as a server-side experiment under [ADR 0004](0004-govern-feature-lifecycles.md). Start with VCS sign-in and shared permissions for existing pages and actions. Add views and operations incrementally. If durable storage is still experimental at rollout, document it as a prerequisite and require operators to enable both experiments. Every UI entry path to a repository that enforces shared grants requires a verified VCS account and the applicable grant.

Before graduation, the structured VCS config must cover the automation settings of the flags it replaces and have a documented migration path. Mark those flags deprecated at graduation and follow the ADR 0004 notice period. The broader server config decision can proceed separately.

## Consequences

Operators need durable storage for the new UI. Deployments that retain user credentials also need a way to supply and rotate an encryption key.

## Alternatives considered

- Use proxy or identity-provider accounts for repository actions. Atlantis would have to link those accounts to VCS users and keep the links current. Stale links could change what users can do depending on where they make the request.
- Store sessions in encrypted browser cookies. Replicas could serve requests without a shared session store. Revoking a single session before it expires would still require shared revocation state or a secret reset that signs everyone out. See [PR #7102](https://github.com/runatlantis/atlantis/pull/7102).

## References

- [Web UI refactor request (#6158)](https://github.com/runatlantis/atlantis/issues/6158)
- [Existing web UI work (#6176)](https://github.com/runatlantis/atlantis/pull/6176)
