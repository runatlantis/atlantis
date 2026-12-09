# 6. Offer the same core operations across interfaces

Date: 2026-12-09

## Status

Proposed

Related issue: [#7218](https://github.com/runatlantis/atlantis/issues/7218).

## Context

People use PR comments, the web UI, and the API to work with Atlantis. As those interfaces add operations, a change to apply requirements can affect them differently if each has its own implementation.

## Decision

Use shared server code to validate and run operations from PR comments, the web UI, and the API. For example, applying a saved PR plan uses the same plan, workflow, and locks whether it starts from a comment, the Apply button, or an API call. The same permissions, approval requirements, and policy checks apply.

Work toward making the same core operations available across all three interfaces. Each can add support incrementally and present results in a form that fits how people use it.

## Consequences

A fix to a shared operation applies wherever that operation is available. As coverage grows, users can work from the interface they prefer and expect the same checks and behavior.

## Alternatives considered

- Implement operations separately in each interface. Each could evolve on its own, and changes to requirements or execution would have to be made in each implementation.
