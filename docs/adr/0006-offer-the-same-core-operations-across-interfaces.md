# 6. Offer the same core operations across interfaces

Date: 2026-12-09

## Status

Proposed

Related issue: [#7218](https://github.com/runatlantis/atlantis/issues/7218).

## Context

People use PR comments, the web UI, and the API to work with Atlantis. They may have to switch interfaces to finish a task. As each interface adds operations, separate implementations would let the rules for the same action drift.

## Decision

Use the same server code to validate and run an operation wherever it is offered. For example, a request to apply a saved PR plan uses the same plan, workflow, and locks whether it comes from a comment, the Apply button, or the API. The same Atlantis permissions, approval requirements, and policy checks apply.

Work toward offering the same core operations through PR comments, the UI, and the API. Each interface can add them incrementally and present results in a form that fits how people use it.

## Consequences

A change to a shared operation, such as a new apply requirement, takes effect in every interface that offers it.

## Alternatives considered

- Implement operations separately in each interface. Each interface could evolve on its own, and changes to validation or execution would have to be made in every implementation.
