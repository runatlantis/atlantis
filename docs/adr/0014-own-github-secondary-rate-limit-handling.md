# 14. Own GitHub secondary rate-limit handling

Date: 2026-12-17

## Status

Proposed

Related issue: [#7262](https://github.com/runatlantis/atlantis/issues/7262).

## Context

Atlantis uses `github.com/gofri/go-github-ratelimit/v2` to wait and retry when GitHub returns a secondary rate limit. Its HTTP transport is shared by the REST and GraphQL clients. The library already coordinates requests through a shared cooldown.

The version Atlantis currently uses, v2.0.2, does not cover several cases in GitHub's documented handling. It excludes responses with `x-ratelimit-remaining: 0` from secondary-limit handling even when the body identifies a secondary limit, and returns secondary-limit responses without retrying when neither retry nor reset headers are available. Related fixes have been proposed upstream in [#51](https://github.com/gofri/go-github-ratelimit/pull/51) and [#53](https://github.com/gofri/go-github-ratelimit/pull/53), but are not available in a release at the time of this proposal. Atlantis needs a way to address these cases independently of the dependency's release schedule.

Atlantis also needs an explicit retry policy. After [#5591](https://github.com/runatlantis/atlantis/pull/5591) removed Atlantis's configured accumulated sleep limit, the limiter has no per-request retry cap. Cancellation interrupts the library's sleep, but the limiter discards the cancellation error and still invokes its underlying transport. That transport may reject the cancelled request without sending it over the network. Retrying requests with bodies also requires reconstructing the body, as discussed in upstream [#54](https://github.com/gofri/go-github-ratelimit/pull/54).

## Decision

Atlantis will own a small, unexported `http.RoundTripper` for reactive GitHub secondary rate-limit handling and remove the `go-github-ratelimit` dependency. The REST and GraphQL clients will continue to share this transport, without changing their authentication or endpoint configuration.

### Detection and waiting

The transport handles HTTP 403 and 429 responses that identify a secondary rate limit through GitHub's error message, documentation URL, or `retry-after` header. A secondary-limit indication takes precedence over `x-ratelimit-remaining: 0`. Primary limits and unrelated errors pass through to the API client without transport-level retries.

The retry delay uses GitHub's documented header precedence and fallback guidance:

1. Honor a valid positive `retry-after` value in seconds.
2. Otherwise, when `x-ratelimit-remaining` is zero and a valid `x-ratelimit-reset` is present, wait until that time. A reset time already in the past receives a minimum one-second delay to avoid immediate retry loops.
3. Otherwise, wait at least one minute, doubling the fallback delay for each subsequent retry: 60, 120, then 240 seconds.

The transport preserves response bodies for the API client when it does not retry. It inspects error bodies with bounded buffering and does not inspect successful responses.

### Retry limits and cancellation

The transport makes at most three secondary-limit retries per request after its initial attempt. If the next retry delay exceeds five minutes, it stops retrying rather than shortening GitHub's requested delay. GitHub recommends a finite retry count and exponential backoff but does not prescribe the retry count, maximum delay, or exponential factor. Three retries, the five-minute threshold, doubling the fallback delay, and the one-second minimum for past reset times are Atlantis policy choices. They are fixed values, not new server flags.

When retries are exhausted, the delay is too long, or the request body cannot be reconstructed, the transport returns the last rate-limited response intact. The REST or GraphQL client remains responsible for turning it into an API error; this ADR does not require a particular client error type. Cancellation during a wait returns the context error without sending another attempt. A retry must send the same body as the original request.

### Shared cooldown

Requests reaching the same transport observe one cooldown, including requests for different repositories and requests made through either API client. A newly detected limit can extend this cooldown but cannot shorten it. Requests recheck the cooldown before sending, including after a wait, so an extension is respected. Requests already in flight or concurrently being dispatched may still reach GitHub before a new cooldown takes effect; they are not cancelled.

The cooldown is recorded even when the detecting request cannot retry or has exhausted its retries. Giving up on one request must not let other requests ignore a known rate limit. The five-minute retry-delay limit does not truncate this shared cooldown. Other requests can therefore wait longer, and concurrent responses can extend their wait; the policy is not an end-to-end operation timeout. All waits remain cancellable.

Coordination is local to that transport instance. Separate clients, such as GitHub App identity-discovery clients, do not share it. The REST client's existing rate-limit checks can also reject a call before it reaches the transport. This decision adds no cross-process coordination, request serialization, or proactive throttling. Logs identify detected limits, retry delays, and reasons for giving up, without recording credentials or request or response bodies.

### Scope and compatibility

This replaces the existing built-in handler; it adds no operator configuration or data migration. The implementation pull request must identify the first affected release and document the old and new retry behavior. In particular, requests that previously kept retrying may now return an error, and there is no setting to retain unbounded retries. Not retaining the old retry policy is an intentional exception to [ADR 0004's default-change guidance](0004-govern-feature-lifecycles.md#defaults), which asks default-change pull requests to explain how to keep the old behavior. A compatibility setting would preserve unlimited retries as a supported policy, contrary to the finite-retry decision here.

GitHub documents GraphQL secondary limits as HTTP 200 or 403 responses. For HTTP 200 responses, the existing GraphQL client reports errors from the response body but does not automatically wait or retry. That remains unchanged. Automatic retries for those responses, proactive request pacing, metrics, and configurable retry settings are separate follow-ups. This decision does not establish a rate-limit policy for other VCS providers.

## Consequences

Atlantis can test and correct its GitHub retry behavior without waiting for a dependency release. Both API clients use the same policy for the covered HTTP responses. Cancelling a request's context stops pending transport-level retries. This does not add command-level cancellation or deadlines; most existing GitHub calls use a background context. Repeated rate limits have an explicit retry limit.

Atlantis takes responsibility for maintaining detection and retry logic as GitHub changes. Detection still depends partly on GitHub's response text and documentation URLs. Regression tests must cover classification, wait ordering, retry exhaustion, body preservation and replay, cancellation, and concurrent cooldown extensions.

A cooldown can delay unrelated repositories sharing the client. This coordination already exists, but respecting later extensions and detecting more secondary-limit responses can increase waiting. Bounded retries can also turn a long-running operation into a failure, including when posting a comment or status. The transport does not schedule a later retry after returning an error; users may need to retry the operation once GitHub accepts requests again.

No existing ADR is superseded. Publication as Proposed does not authorize implementation to merge; acceptance follows [ADR 0003](0003-govern-architecture-proposals.md).

## Alternatives considered

- Keep the released dependency and wait for upstream fixes. This leaves the identified gaps in place until a release contains them.
- Fork or vendor the library. Atlantis would still own the fixes and release integration, while retaining the library's broader API and functionality it does not use. A focused internal transport limits that maintenance scope.
- Rely on `go-github` alone. It reports rate-limit errors and can reject later calls during a known cooldown, but does not provide the shared wait-and-retry policy needed by both REST and GraphQL.
- Use a general retry library. GitHub-specific classification, wait ordering, and shared cooldown coordination would still need Atlantis-owned code.
- Keep unlimited retries. A persistent secondary limit can keep an operation retrying indefinitely; GitHub recommends stopping after a specified number of retries.

## References

- [GitHub REST rate limits: exceeding the rate limit](https://docs.github.com/en/rest/using-the-rest-api/rate-limits-for-the-rest-api#exceeding-the-rate-limit)
- [GitHub GraphQL rate limits: exceeding the rate limit](https://docs.github.com/en/graphql/overview/rate-limits-and-query-limits-for-the-graphql-api#exceeding-the-rate-limit)
- [go-github-ratelimit v2.0.2](https://github.com/gofri/go-github-ratelimit/releases/tag/v2.0.2): [detection](https://github.com/gofri/go-github-ratelimit/blob/dc374cfd8c0bb612686400cbba8c3f88f4e06c1c/github_ratelimit/github_secondary_ratelimit/detect.go) and [retry and cooldown handling](https://github.com/gofri/go-github-ratelimit/blob/dc374cfd8c0bb612686400cbba8c3f88f4e06c1c/github_ratelimit/github_secondary_ratelimit/secondary_rate_limit.go).
- [Atlantis GitHub client at the time of this proposal](https://github.com/runatlantis/atlantis/blob/50c9030f0dbe9358d2f0c016fa3d2fd6557d9fc8/server/events/vcs/github/client.go).
- [go-github v93 rate-limit handling](https://github.com/google/go-github/blob/v93.0.0/github/github.go) and [the GraphQL client's response handling](https://github.com/shurcooL/graphql/blob/3cf50f8a0a29/graphql.go).
