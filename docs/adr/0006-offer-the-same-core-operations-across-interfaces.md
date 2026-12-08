# 6. Offer the same core operations across interfaces

Date: 2026-11-24

## Status

Proposed

Related issue: [#7101](https://github.com/runatlantis/atlantis/issues/7101).

The new web UI is the first rollout of this proposal and an alternative to the UI design in [PR #7102](https://github.com/runatlantis/atlantis/pull/7102). See the [shared permissions proposal](https://github.com/runatlantis/atlantis/issues/7205) for who can take each action.

## Context

PR comments, the web UI, and the API expose different sets of Atlantis actions. Someone can open a pending plan in the UI and still have to go back to the PR to apply it. The UI’s shared password also gives Atlantis no way to tell people apart.

## Decision

### Shared operations

Use shared server code to validate and run actions from PR comments, the web UI, and the API. For example, a request to apply a saved PR plan uses the same plan, workflow, and locks whether it comes from a comment, the Apply button, or the API. The same approval and policy checks apply. Each interface presents the result in a form that fits it.

Add core operations to each interface where it can support them. Build up coverage as each interface evolves.

### Web UI rollout

Let people follow a PR from plan through apply, see project status and earlier runs, and open plans and logs. A plan link returns them to that plan after sign-in. A user with permission to apply can request it from the plan page.

#### Sign-in

People sign in with their VCS account on a supported host. Operators can limit sign-in to particular organizations. Atlantis ties each identity to the VCS connection that verified it. Basic auth and proxies can still control who reaches the UI.

Azure DevOps Server sign-in needs a trusted way to match a Windows account to the Azure DevOps identity used for PR access. That includes local accounts wherever the server allows them to access PRs. A server URL and an automation PAT can set up the VCS connection. Browser sign-in still has to verify each person. See [Microsoft's Azure DevOps Server authentication notes](https://learn.microsoft.com/en-us/azure/devops/server/architecture/key-concepts?view=azure-devops).

#### Sessions

Store sessions in [durable storage](0005-use-durable-storage-with-one-data-model.md). Any replica can handle a request, and an operator can end one person's session. Sessions expire. Atlantis protects stored credentials and supports key rotation while active sessions continue.

OAuth uses PKCE and state, and OIDC also checks the nonce. Browser actions need CSRF protection, and sign-in redirects stay within the UI. Provider documentation explains how quickly a credential revocation takes effect. Atlantis checks permissions separately on each request to read data or run an action.

#### Configuration

A named VCS connection supplies Atlantis's automation credentials and can also enable sign-in on the same host. The two use separate credentials and tokens. In this example, GitHub uses one app registration for both. GitLab keeps its automation token and adds a sign-in client. The shared permissions configuration can refer to a connection by name, such as `public_github`.

The YAML examples illustrate the intended behavior. Field names and layout may change during implementation.

```yaml
# Server configuration
vcs:
  public_github:
    type: github
    hostname: github.com
    app:
      id_env: GITHUB_APP_ID
      private_key_file: /secrets/github-app.pem
      client_id_env: GITHUB_CLIENT_ID
      client_secret_env: GITHUB_CLIENT_SECRET
    sign_in:
      enabled: true

  corporate_gitlab:
    type: gitlab
    hostname: gitlab.acme.com
    automation:
      token_env: GITLAB_TOKEN
    sign_in:
      client_id_env: GITLAB_CLIENT_ID
      client_secret_env: GITLAB_CLIENT_SECRET
```

## Transition

Roll out the new web UI behind a server-side experiment under [ADR 0004](0004-govern-feature-lifecycles.md). Start with VCS sign-in and shared permissions for existing pages and actions, then add views and operations incrementally. Operators could opt in with a flag such as `--experiments=web-ui` and configure VCS sign-in. Existing UI entry controls still govern admission. For repositories that enforce shared grants, any UI must verify the person’s VCS identity and check the grant before showing data or taking an action. A later proposal can cover identities outside the VCS.

## Consequences

A fix to a shared operation applies across every interface that exposes it. The new UI lets people review a plan and act on it from the same page. Sign-in requires durable session storage, provider integration, and session revocation.

## Alternatives considered

- Implement operations separately in each interface. Each interface could evolve on its own, and a change to apply requirements would have to be made in each implementation.
- Require a corporate identity provider. This gives operators one sign-in integration, and Atlantis would still need to map those identities to VCS accounts for repository commands.
- Keep encrypted cookie sessions, as in #7102. Each replica can serve requests without a shared store, but revoking one session before expiry requires shared revocation state or a secret reset that affects everyone.

## References

- [Web UI refactor request (#6158)](https://github.com/runatlantis/atlantis/issues/6158)
- [Existing web UI work (#6176)](https://github.com/runatlantis/atlantis/pull/6176)
