# 11. Check policy at workflow boundaries

Date: 2026-11-24

## Status

Proposed

Related issue: [#7207](https://github.com/runatlantis/atlantis/issues/7207).

## Context

A team may allow targeted plans only during incident recovery, or freeze deploys while a plan waits for apply. Today's policy check runs only after plan, when the plan arguments have already taken effect and apply may be hours away. It also expects Conftest output, so rewording a finding can invalidate an approval.

## Decision

Operators define policy sets on the server and choose the checkpoints where each one runs.

| Checkpoint | When it runs | What it can see |
| --- | --- | --- |
| `before_command` | Once per request, before clone or hooks | The command, its arguments, the caller, and VCS metadata such as changed paths |
| `before_project` | For each selected project, after pre-workflow hooks and before the first step | The request, project files and settings, and saved artifacts |
| `after_plan` | After each successful plan | The project and its plan showfile |

A warning is informational. A denial blocks the work until it clears or is approved. A denial after plan keeps the plan for review and blocks apply. If a check can't run or finish, Atlantis reports the error and blocks the operation. The operator can fix the dependency, or narrow or disable the check in server config, and retry.

Policies can target projects by name or by [project group](0007-group-related-projects.md). A group-targeted policy uses the [target branch's membership](0008-configure-atlantis-by-scope.md#configuration-for-a-run) unless the PR's change is approved. A policy that must cover every project targets the repository.

### Example

The examples show intended behavior. Field names and layout may change.

```yaml
# Server-side repos.yaml
policy_framework:
  policy_sets:
    - name: targeted-plan
      command: [/etc/atlantis/policies/check-plan-args]
      run_at:
        - at: before_command
          commands: [plan]
    - name: infrastructure
      conftest:
        path: /etc/atlantis/policies/infrastructure
      owners:
        teams: [acme/platform]
      approve_count: 1
      run_at:
        - at: after_plan
    - name: change-window
      command: [/etc/atlantis/policies/change-window]
      groups: [prod]
      run_at:
        - at: before_project
          commands: [apply]

repos:
  - id: github.com/acme/payments-infra
    allowed_overrides: [policy_owners.infrastructure]
    policy_framework:
      enabled: true
```

`targeted-plan` denies `-target` on plan unless the change-request system shows an open incident. `infrastructure` checks each finished plan, and one owner other than the PR author can approve a denial. `change-window` has no owners, so nobody can approve an exception to it.

Operators delegate owner overrides by policy set. Here `policy_owners.infrastructure` lets the repository name owners for `infrastructure`. Changes to delegated owners need [configuration approval](0008-configure-atlantis-by-scope.md#approve-access-changes).

```yaml
# Repository atlantis.yaml
version: 3
policy_framework:
  policy_sets:
    - name: infrastructure
      owners:
        teams: [acme/payments-leads]
```

### Policy results

Atlantis runs the configured executable and passes versioned JSON on stdin with the inputs, or paths to them. It limits run time and output size. A policy that needs approval evidence, such as a change request, fetches it from the system that owns it and doesn't trust files in the PR. Which credentials policy commands receive is a separate decision.

A script can report pass or deny through its exit code, or return versioned JSON findings so reviewers can approve violations one at a time. Invalid output, a timeout, or too much output counts as an evaluator error. Atlantis includes a Conftest adapter, and operators can add adapters for tools such as Checkov or Trivy.

A finding names the rule, the resource, and the offending value. Display details go in `additional`.

```json
{
  "effect": "deny",
  "rule_id": "data.network.deny_ssh",
  "subject": "aws_vpc_security_group_ingress_rule.ssh",
  "message": "SSH ingress allows any IPv4 address.",
  "evidence": { "cidr_ipv4": "0.0.0.0/0", "port": 22 },
  "additional": {}
}
```

### Approvals

An approval carries over to later evaluations, including after a push, when the same resource fails the same rule with the same evidence under the same policy, command, and checkpoint. A policy set can turn this off with `sticky_approvals: false`, so each evaluation needs its own approvals. In the example, rewording the message keeps the approval. A different CIDR needs a new one. A denial with too little detail to match can be approved only for that evaluation.

Each current owner counts once, and the PR author can't approve their own PR. With the [grants](0010-use-one-permission-model-across-interfaces.md) experiment on, an owner also needs the policy approval grant. Atlantis stores evaluations with the PR, project, or job in [durable storage](0005-use-durable-storage-with-one-data-model.md), and replaces an evaluation when the PR head changes or its plan becomes invalid. Matching approvals move to the new evaluation unless the policy set turns that off.

[Configuration approval](0008-configure-atlantis-by-scope.md#approve-access-changes) is a built-in check that uses these records. Its approvers need `admin` on each affected scope, and don't need the policy approval grant. It runs on every PR, including PRs that only change configuration.

## Transition

The evaluator ships as a server-side experiment and requires durable storage. Atlantis rejects server config that enables it alongside `policies:` or `--enable-policy-checks`. Deprecate those settings and the legacy approval flow (`approve_policies` and `--clear-policy-approval`) once the replacement covers their uses. Keep them available with the experiment off until the replacement graduates and the [ADR 0004](0004-govern-feature-lifecycles.md) notice period has passed.

Server-managed policy can run before shared grants. Repo-side owner overrides follow once shared grant enforcement and configuration approval are active.

Operators move policy sets, owners, and thresholds to the new config before switching, and replan open PRs. The `policy_check` status keeps its name so existing branch rules still work.

## Consequences

Operators can check requests before anything runs, check finished plans, and use any evaluator that emits findings. A required check that's down blocks the work it guards until the operator fixes or disables it.

## Alternatives considered

- Require Conftest JSON. Every other evaluator would have to imitate it.
- Put checks in workflow steps. An earlier step could already have changed state.
- Approve the whole plan. An unrelated change would invalidate every approval.

## References

- [Atlantis policy checking](https://www.runatlantis.io/docs/policy-checking)
- [Atlantis custom policy checks](https://www.runatlantis.io/docs/custom-policy-checks)
- [Conftest result metadata](https://www.conftest.dev/#metadata)
