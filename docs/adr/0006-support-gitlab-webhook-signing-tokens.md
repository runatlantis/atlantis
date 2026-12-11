# 6. Support GitLab webhook signing tokens

Date: 2026-12-11

## Status

Proposed

## Context

Atlantis authenticates GitLab webhooks by comparing the `X-Gitlab-Token` header with `--gitlab-webhook-secret`. The header is a static value that is not tied to the payload, and the request carries no timestamp. Anyone who observes one request can replay it or forge a different payload.

GitLab 19.0 introduced webhook signing tokens, and they became generally available in 19.1. Deliveries follow the [Standard Webhooks](https://www.standardwebhooks.com/) specification: `webhook-id`, `webhook-timestamp` and `webhook-signature` headers carry an HMAC-SHA256 signature over `{webhook-id}.{webhook-timestamp}.{body}`. GitLab now describes secret tokens as "not recommended" for new webhooks. It generates the signing token itself, so each webhook gets its own token, and a hook may carry both a secret token and a signing token.

This ADR is needed because the change alters webhook validation and secret handling. The feature is opt-in. See issue #7226.

## Decision

Atlantis will verify GitLab signing tokens in addition to the existing secret token.

- A new optional flag, `--gitlab-webhook-signing-tokens`, takes a comma-separated list of `whsec_` tokens. A list is needed because GitLab issues one token per webhook. It also allows rotation without downtime.
- When the flag is set, a request carrying `webhook-signature` must verify against at least one configured token and have a `webhook-timestamp` within five minutes of the server clock. Verification uses constant-time comparison.
- `--gitlab-webhook-secret` keeps working unchanged. When both are set, requests without `webhook-signature` fall back to the secret token check, as GitLab's migration guidance describes. When only signing tokens are set, unsigned requests are rejected.
- When no signing tokens are configured, behaviour is identical to today.
- Atlantis fails at startup if a configured token is not a valid `whsec_` value.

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
