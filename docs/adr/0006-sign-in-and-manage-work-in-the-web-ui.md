# 6. Sign in and manage work in the web UI

Date: 2026-11-24

## Status

Proposed

Related issue: [#7101](https://github.com/runatlantis/atlantis/issues/7101).

This is an alternative to the UI design in [PR #7102](https://github.com/runatlantis/atlantis/pull/7102). See the [shared permissions proposal](https://github.com/runatlantis/atlantis/issues/7205) for who can take each action.

## Context

Someone can open a pending plan in the web UI and still have to go back to the PR to apply it. The UI’s shared password gives Atlantis no way to tell people apart or decide who can take an action.

## Decision

Let people follow a PR from plan through apply, see project status and earlier runs, and open plans and logs. A plan link returns them to that plan after sign-in. A user with permission to apply can request it from the plan page. The Apply button calls the [same operation](https://github.com/runatlantis/atlantis/issues/7218) as a PR comment or API request.

### Sign-in

People sign in with their VCS account on a supported host. Operators can limit sign-in to particular organizations. Atlantis ties each identity to the VCS connection that verified it. The VCS handles identity mapping and SSO policy. Operators can use basic auth or an SSO proxy to control who reaches the UI. Repository access and actions use the verified VCS account.

Changes at the identity provider affect repository access in Atlantis once the VCS enforces them. Atlantis checks current repository access and the applicable Atlantis permissions before showing protected data or running an action.

Azure DevOps Server sign-in is outside the first rollout. It needs a way to verify the Azure DevOps identity used for repository access, including where the server allows local accounts.

### Sessions

Store sessions in [durable storage](0005-use-durable-storage-with-one-data-model.md) so any replica can handle a request. Sessions expire. Server administrators can end an individual session or all web sessions from the UI, and revocation applies across replicas.

Where a provider requires the user's access token for later repository checks, Atlantis stores it server-side, encrypted with a rotatable key. Atlantis deletes its stored copy when the token expires or the session ends. In the first rollout, users sign in again through the VCS when a token expires or the provider requires reauthorization.

OAuth uses PKCE and state, and OIDC also checks the nonce. Browser actions need CSRF protection, and sign-in redirects stay within the UI. Provider documentation explains how quickly credential revocation takes effect.

### Configuration

Deployments that enable the web UI experiment configure sign-in for each VCS connection they want to use. Existing provider flags continue to configure automation. Operators can use a separate client for sign-in, as in the GitLab example. Shared permissions can refer to a connection by name, such as `public_github`.

The example illustrates the intended behavior. The experimental field names and layout may change.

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

Roll out the new web UI behind a server-side experiment under [ADR 0004](0004-govern-feature-lifecycles.md). Start with VCS sign-in and shared permissions for existing pages and actions, then add views and operations incrementally. If durable storage is still experimental when the UI ships, document that operators need to enable both experiments. Existing UI entry controls still govern admission. For repositories that enforce shared grants, any UI verifies the person's VCS identity and checks the grant before showing protected data or taking an action.

Before the web UI graduates, the structured VCS config must cover the automation settings of the flags it replaces and have a documented migration path. Mark those flags deprecated at graduation and follow the notice period in ADR 0004. The broader server configuration decision can proceed separately.

## Consequences

The new UI lets people review a plan and act on it from the same page. Sign-in requires durable session storage, provider integration, and session revocation.

## Alternatives considered

- Use proxy or identity-provider accounts for repository actions. Atlantis would have to match those users to VCS accounts and keep the links current. Stale links could make the same action succeed in one interface and fail in another.
- Keep encrypted cookie sessions, as in #7102. Each replica can serve requests without a shared store, but revoking one session before expiry requires shared revocation state or a secret reset that affects everyone.

## References

- [Web UI refactor request (#6158)](https://github.com/runatlantis/atlantis/issues/6158)
- [Existing web UI work (#6176)](https://github.com/runatlantis/atlantis/pull/6176)
