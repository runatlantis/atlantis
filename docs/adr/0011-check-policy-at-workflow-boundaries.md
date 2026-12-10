# 11. Check policy at workflow boundaries

Date: 2026-11-24

## Status

Proposed

Related issue: [#7207](https://github.com/runatlantis/atlantis/issues/7207).

## Context

A team may allow targeted plans only during incident recovery, or freeze deploys while a plan is waiting for apply. The current check runs after plan, when the plan arguments have already taken effect and apply may be hours away. It also expects Conftest output, so rewording a finding can invalidate an approval.

## Decision

Operators define policy sets on the server and choose when they run. Atlantis defines when built-in checks apply and where they run. Those checks are mandatory whenever they apply, including when no custom policies are configured.

| Checkpoint | When it runs | What it can see |
| --- | --- | --- |
| `before_command` | Once per request, before clone or hooks | The command, its arguments, the caller, and VCS metadata such as changed paths |
| `before_project` | For each selected project, after pre-workflow hooks and before the project's first step | The request, project files and settings, and saved artifacts |
| `after_plan` | After each successful project plan | The project and its plan showfile |

The pre-run checks can select commands and inputs. Atlantis rejects inputs a checkpoint can't provide and blocks if a required input is missing. Checks can read PR files. Approval evidence comes from a trusted system such as the VCS or a ticket system.

Warnings are informational. A denial blocks work until it clears or gets the required approval. A post-plan denial leaves the plan available for review and blocks apply. If a required check can't run or finish, Atlantis reports the error and blocks the operation. Operators can restore the dependency or narrow or disable the affected custom check in server config, then retry. Approval applies to findings from a completed evaluation.

### Configuration

The example allows `-target` on plan only during incident recovery. It also checks the finished plan and checks it again with the change request before apply. The production change window allows no exceptions.

All examples in this ADR are non-binding. Field names and layout may change during implementation.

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
      prevent_self_approve: true
      allow_owner_replacement: true
      run_at:
        - at: after_plan
        - at: before_project
          commands: [apply]
          inputs: [$SHOWFILE, change-request.json]
    - name: change-window
      command: [/etc/atlantis/policies/change-window]
      groups: [prod]
      run_at:
        - at: before_project
          commands: [apply]

repos:
  - id: github.com/acme/payments-infra
    allowed_overrides: [policy_owners]
    policy_framework:
      enabled: true
```

The repository below adds payments leads as owners and replaces both teams with database leads for one project. One owner other than the PR author can approve an infrastructure denial. Policies can target projects by name or by [project group](0007-group-related-projects.md). Changes to policy owners or coverage require configuration approval, including changes to group membership that affect which policies apply.

```yaml
# Repository atlantis.yaml
version: 3
policy_framework:
  policy_sets:
    - name: infrastructure
      owners:
        teams: [acme/payments-leads]
projects:
  - name: prod-database
    dir: terraform/prod/database
    group: prod
    policy_framework:
      policy_sets:
        - name: infrastructure
          owners:
            inherit: false
            teams: [acme/database-leads]
```

### Policy results

Atlantis runs the server-configured executable with its configured arguments. Policy commands inherit the server environment and read versioned JSON on stdin with inputs or paths to them. Atlantis limits run time and output size. Credential scoping for policy, plan, and apply commands is a separate decision.

A custom script can print a message and report one pass or deny by exit code. Operators can configure a script to return versioned JSON findings so reviewers can approve violations separately. Invalid output, a timeout, or exceeding the output limit is an evaluator error.

Atlantis includes a Conftest adapter. Conftest rules can return strings or include `subject` and `evidence` as metadata. The same contract can support Checkov, cnspec, Trivy, tfsec, Terrascan, terraform-compliance, TFLint, and Infracost-based checks. The same server-side field mappings work for Conftest and structured scripts. Operators can supply an adapter for other report formats.

A finding can include the rule, resource, and offending value. Display details go in the optional `additional` field.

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

Atlantis can reuse an approval when the same target fails the same rule for the same reason under the same effective policy, adapter settings, command, and checkpoint. In the example, a wording change leaves the approval in place. A different CIDR or another occurrence needs fresh approval. A denial with too little detail to match can be approved for that evaluation.

Each current, verified owner counts once. On repositories that enforce shared permissions, an owner also needs the policy approval grant. Owners approve a recorded evaluation and identify which one they reviewed if more than one matches. The pre-run checks run again on every attempt. Atlantis keeps evaluations with the PR, project, or job in [durable storage](0005-use-durable-storage-with-one-data-model.md). It retires an evaluation when the PR head changes or the plan becomes invalid.

### Configuration approval

[Configuration approval](0008-configure-atlantis-by-scope.md#approve-protected-repository-changes) is a built-in check and applies even on PRs that only change protected configuration. The check uses the same finding and approval records and reports through `policy_check`. Configuration approval uses scoped admin authority from shared permissions. Atlantis rejects settings such as repo-side policy owner overrides when that check is unavailable.

## Transition

The evaluator and configuration approval roll out under the same server-side experiment, which requires durable storage for evaluations and approvals. Atlantis rejects server configuration that enables the experiment alongside `policies:` or `--enable-policy-checks`. Deprecate those settings and the legacy approval flow, including `approve_policies` and its `--clear-policy-approval` flag. The legacy flow remains available with the experiment off.

Operators move their policy sets, owners, and approval thresholds to the new configuration before switching. Existing plans need to be reevaluated, and their legacy approvals stay with the old evaluations. Keep `policy_check` so existing branch rules continue to work.

## Consequences

Operators can run their own checks before commands and on finished plans. Built-in checks use the same gates.

## Alternatives considered

- Require Conftest JSON. Every other evaluator would have to produce the same output.
- Put checks in workflow steps. An earlier step could already have changed state.
- Approve the whole plan. An unrelated change could invalidate every approval.

## References

- [Atlantis policy checking](https://www.runatlantis.io/docs/policy-checking)
- [Atlantis custom policy checks](https://www.runatlantis.io/docs/custom-policy-checks)
- [Conftest result metadata](https://www.conftest.dev/#metadata)
