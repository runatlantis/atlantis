# 6. Offer the same operations across interfaces

Date: 2026-12-09

## Status

Proposed

Related issue: [#7218](https://github.com/runatlantis/atlantis/issues/7218).

## Context

Atlantis has 3 interfaces, and each grew its own set of operations. PR comments can plan, apply, unlock, and approve policies. The web UI can discard locks. The API can plan and apply, but its apply runs projects in its own loop instead of the executor PR comments use ([ADR 0002](0002-api-enhancement-drift-detection.md)). The same action can behave differently depending on where someone asks for it, and someone may have to switch interfaces to finish a task.

## Decision

Validate and run each operation through the same server code, whichever interface it comes from. Applying a saved plan uses the same plan, workflow, and locks from a comment, the UI's Apply button, or the API. The same [policy checks](0011-check-policy-at-workflow-boundaries.md) apply. Requests covered by [shared grants](0010-use-one-permission-model-across-interfaces.md) use the same permissions. PR requirements such as `approved` apply when the request belongs to a PR.

This covers every operation Atlantis offers: today's commands such as plan, apply, unlock, import, and state operations, and later ones such as listing locks or showing outputs. By default, every interface offers every operation, and each presents results in its own way. An interface leaves one out only when it doesn't fit there, and its documentation says why. For example, drift results belong in the UI and the API, and PR comments don't show them because a drift run has no PR. Under shared grant enforcement, operators can narrow what each interface accepts within the [server command ceiling](0010-use-one-permission-model-across-interfaces.md#enforcement). For example, an operator can keep policy approval out of the API. The UI identifies people through [VCS sign-in](0013-sign-in-and-manage-work-in-the-web-ui.md), and the API through [tokens](0012-issue-api-tokens-for-vcs-users-and-teams.md).

## Consequences

A change to a shared operation, such as a new apply requirement, takes effect in every interface that offers it. An interface can't add a shortcut around the checks that apply to a shared operation.

## Alternatives considered

- Implement operations separately in each interface. Each could evolve on its own, and every change to validation would have to be repeated.
