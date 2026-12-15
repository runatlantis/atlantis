# 6. Support GitLab webhook signing tokens

Date: 2026-12-11

## Status

Proposed

## Context

Atlantis authenticates GitLab webhooks by comparing the `X-Gitlab-Token` header with `--gitlab-webhook-secret`. The header is a static value that is not tied to the payload, and the request carries no timestamp. Anyone who observes one request can replay it or forge a different payload.

GitLab 19.0 introduced webhook signing tokens, and they became generally available in 19.1. Deliveries follow the [Standard Webhooks](https://www.standardwebhooks.com/) specification: `webhook-id`, `webhook-timestamp` and `webhook-signature` headers carry an HMAC-SHA256 signature over `{webhook-id}.{webhook-timestamp}.{body}`. GitLab now describes secret tokens as "not recommended" for new webhooks. It generates the signing token itself, so each webhook gets its own token, and a hook may carry both a secret token and a signing token.

This ADR is needed because the change alters webhook validation and secret handling. The feature is opt-in. See issue #7226.

### Webhook authentication across providers

Every provider is configured through server flags, and each flag can also be set as `ATLANTIS_<FLAG>`. The table compares what Atlantis supports today with what this ADR proposes for GitLab.

| | GitHub | GitLab today | GitLab proposed | Bitbucket Cloud and Server | Gitea | Azure DevOps |
| --- | --- | --- | --- | --- | --- | --- |
| Flags | `--gh-webhook-secret` | `--gitlab-webhook-secret` | `--gitlab-webhook-signing-tokens`, plus the secret as a fallback | `--bitbucket-webhook-secret`, shared by both | `--gitea-webhook-secret` | `--azuredevops-webhook-user` and `--azuredevops-webhook-password` |
| Mechanism | HMAC of the body | Static token header | HMAC over `id.timestamp.body` | HMAC of the body | HMAC of the body | HTTP Basic auth |
| Header | `X-Hub-Signature-256`, falling back to the legacy SHA-1 `X-Hub-Signature` | `X-Gitlab-Token` | `webhook-signature`, with `webhook-id` and `webhook-timestamp` | `X-Hub-Signature` (`sha1=`, `sha256=` or `sha512=`, hex) | `X-Gitea-Signature` (HMAC-SHA256, hex) | `Authorization` |
| Bound to the payload | Yes | No | Yes | Yes | Yes | No |
| Timestamp and replay protection | No | No | Yes, five minutes | No | No | No |
| Constant-time comparison | Yes | Yes | Yes | Yes | Yes | Yes |
| Several credentials at once | No | No | Yes, a list | No | No | No |
| Authentication is skipped when | Secret is empty | Secret is empty | No tokens and no secret | Secret is empty | Secret is empty | User or password is empty |
| Response to a failed check | 400 | 400 | 400 | 400 | 400 | 401 |
| Startup warning when unset | `--gh-user` is set | `--gitlab-user` is set | `--gitlab-user` is set and neither option is | `--bitbucket-user` is set and the base URL is not Bitbucket Cloud | `--gitea-user` is set | Only when a webhook user is set without a password |
| Credential format checked at startup | No | No | Yes, `whsec_` and base64 | No | No | No |
| Warns if the value contains a newline | Yes | Yes | Yes | Yes | Yes | No |

Bitbucket Server skips the signature check for `diagnostics:ping` events, because it does not sign them.

Today Atlantis has one credential per provider, and none of them carry a timestamp. GitLab signing tokens would be the first scheme with replay protection and the first to accept several credentials.

## Decision

Atlantis will verify GitLab signing tokens in addition to the existing secret token.

- A new optional flag, `--gitlab-webhook-signing-tokens`, takes a comma-separated list of `whsec_` tokens. A list is needed because GitLab issues one token per webhook. It also allows rotation without downtime.
- When the flag is set, a request carrying `webhook-signature` must verify against at least one configured token and have a `webhook-timestamp` within five minutes of the server clock. Verification uses constant-time comparison.
- `--gitlab-webhook-secret` keeps working unchanged. When both are set, requests without `webhook-signature` fall back to the secret token check, as GitLab's migration guidance describes. When only signing tokens are set, unsigned requests are rejected.
- When no signing tokens are configured, behaviour is identical to today.
- Atlantis fails at startup if a configured token is not a valid `whsec_` value.

Consistency with the other providers:

- **Aligned.** The flag follows the `<provider>-webhook-<credential>` naming and has an `ATLANTIS_` environment variable. Its description recommends the environment variable and carries the same spoofing warning as the other flags. Verification is constant-time. A failed check returns 400, as GitHub, Bitbucket and Gitea do. The startup warning for a missing credential stays tied to the provider's user flag, and it counts either GitLab option as configured.
- **Deliberately different.** Atlantis accepts a list because GitLab generates a token for each webhook. GitHub, Gitea and Bitbucket let the operator choose one secret for every repository, so they have no need for a list. The timestamp check exists because the Standard Webhooks scheme provides one, and the other schemes carry no timestamp to check. Tokens are validated at startup because they have a defined format, whereas the other secrets are opaque strings.
- **Not changed here.** The table shows inconsistencies that already exist: Azure DevOps returns 401 where the rest return 400; its startup warning only fires for a user without a password; it silently skips authentication when only one of the two values is set; and its password is missing from the newline warning. Bitbucket warns only for non-Cloud base URLs. No provider other than GitLab supports rotation or replay protection. This ADR does not touch them, because each would change behaviour for existing deployments. They fit better under #6473 or follow-up issues.

Alternatives considered:

- **Keep only the secret token.** This leaves Atlantis on the mechanism GitLab discourages.
- **Add the `standard-webhooks` library.** The verification is small and testable in-tree, so a new dependency is not justified.
- **Reuse `--gitlab-webhook-secret` for both, detecting the `whsec_` prefix.** This is ambiguous, because a legacy secret may start with `whsec_`, and it prevents running both during migration.

## Consequences

- Operators on GitLab 19.0 or later can get payload-bound signatures and replay protection.
- Existing deployments are unaffected.
- Operators with many project-level hooks must list every hook's token, and adding or removing a hook means a config change and restart. A group-level hook avoids this.
- Verification depends on reasonable clock sync between GitLab and Atlantis.
- Atlantis gains a second GitLab validation path to maintain, and the docs must explain migration and rotation.
- This does not make webhook authentication mandatory. That remains the subject of #6473.
- Accepting several secrets for GitHub, Gitea, Bitbucket and Azure DevOps, mainly to allow rotation without updating every webhook at once, is out of scope and should be proposed separately. It would need new flags, because their secrets can be any string and an existing secret containing a comma would break if the current flags became lists. Azure DevOps would need a list of user and password pairs. The plural name of `--gitlab-webhook-signing-tokens` reflects GitLab generating one token per webhook and does not set a naming convention for those providers.
