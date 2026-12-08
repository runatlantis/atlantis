# 6. Check policy at workflow boundaries

Date: 2026-11-24

## Status

Proposed

Related issue: [#7207](https://github.com/runatlantis/atlantis/issues/7207).

## Context

Atlantis runs Conftest after a plan and uses `policies_passed` to decide whether apply can proceed. That works for checking a finished plan. It's too late to stop a custom step in the plan workflow and too early to catch a change freeze that starts before apply. Other evaluators also have to mimic Conftest output, where a formatting change can invalidate an approval.

## Decision

Operators use `run_at` to choose checkpoints for their policy sets. Atlantis controls which built-in checks run and when. Built-in checks are mandatory whenever their conditions apply.

| Checkpoint | When it runs | What the check can use |
| --- | --- | --- |
| `before_command` | Once per request, before clone or hooks | The command and its arguments, the caller, and VCS metadata such as changed paths |
| `before_project` | For each selected project, after pre-workflow hooks and project selection and before the first project step | The request, project details and files, and any saved artifacts available to the command |
| `after_plan` | For each successful project plan | The project context and the plan's showfile |

Use `commands` to limit either pre-run checkpoint to operations such as `plan`, `apply`, `import`, or `state_rm`. A policy can list `before_project` twice with different commands and inputs. Atlantis rejects inputs that a checkpoint can't provide and blocks the operation if a required input is missing. Atlantis can check a file changed in the PR as part of the proposal. Approval evidence comes from a trusted source such as the VCS or a ticket system.

A denial without sufficient approval stops the command or project. After a plan, Atlantis keeps the plan available for review and blocks apply until the denial clears or receives sufficient approval. An evaluator error always blocks.

### Configuration

Operators define policy sets on the server. Atlantis includes a Conftest adapter for OPA policies. Published Atlantis workflows and integrations use Checkov, cnspec, Trivy, tfsec, Terrascan, and terraform-compliance, as well as tools such as TFLint and Infracost. Operators can report results from these tools or their own scripts through the same command interface.

The example requires a ticket before checkout, checks the saved plan, and enforces a production change window before apply.

The YAML examples illustrate the intended behavior. Field names and layout may change during implementation.

```yaml
# Server-side repos.yaml
policy_framework:
  policy_sets:
    - name: ticket-required
      command:
        argv: [/etc/atlantis/policies/require-ticket]
        protocol: exit-code
      run_at:
        - at: before_command
          commands: [plan, apply]
    - name: infrastructure
      source:
        path: /etc/atlantis/policies/infrastructure
      conftest: {}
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
      command:
        argv: [/etc/atlantis/policies/change-window.sh]
        protocol: exit-code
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

`ticket-required` looks for a ticket in PR metadata once per plan or apply. `infrastructure` reads the showfile after plan, then checks the saved plan with the change request before apply. One eligible owner can approve a denial, and the PR author's approval doesn't count. `change-window` checks each project in `prod` before apply and allows no exceptions. Operators can also select projects by name. See [project groups ADR](https://github.com/runatlantis/atlantis/pull/7139) for project groups.

With `policy_owners` in `allowed_overrides`, a repository can add owners to a server-defined set in `atlantis.yaml`. A set with `allow_owner_replacement: true` also lets the repository replace inherited owners with `inherit: false`. The server defines the checks and when they run.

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

For most projects, payments leads join platform as owners of `infrastructure`. For `prod-database`, database leads replace both teams because the server allows replacement for this set. Changing owners or moving a project into or out of a set needs [configuration approval](https://github.com/runatlantis/atlantis/issues/7205).

### Findings and approvals

An evaluator can report warnings or denials. Warnings are informational. A custom command can report a pass or denial through its exit status, or return structured output for multiple findings. Atlantis identifies findings by stable fields and attaches approval to the denials the owner reviewed, including duplicate occurrences. A change to a field used to identify a denial needs fresh approval.

Use `atlantis approve_policies` to record approval. If several evaluations match, the reviewer must identify which one they reviewed. Each approval counts once per verified person who currently owns the set and has the policy approval grant. Atlantis reruns `before_command` and `before_project` checks on each attempt. It keeps evaluations with the PR, project, or job in [durable storage](0005-use-durable-storage-with-one-data-model.md) and retires them when the PR head changes or the plan becomes invalid. An approval can carry forward if it still covers the current denials.

### Configuration approval

Atlantis checks protected configuration as a built-in policy and uses the same findings and approval records. It schedules the check before protected settings or files can affect a hook, plan, or apply. Repositories that delegate grants or policy ownership require this check even when custom policy evaluation is off. If the check ships behind an experiment, enabling delegation requires that experiment. Atlantis rejects delegation when the check is unavailable.

A person with the server-defined `approve_config` grant approves protected changes, including changes to policy owners or which projects a set covers. See [shared permissions proposal](https://github.com/runatlantis/atlantis/issues/7205) for when approved changes take effect.

Configuration approval contributes to the shared PR-level `policy_check` status, including for PRs that only change configuration. The result tells the author which changes require approval. Operators can use that same status in their VCS to gate merges that happen outside Atlantis.

## Transition

Roll out the new policy evaluator behind an experiment. Related features can share that opt-in. A repository that adopts the evaluator switches from `policies_passed` to the new checks and reevaluates its plans. Keep `policy_check` as the shared PR status so existing branch rules can continue to require it. The tracking issue covers evaluator protocols, output limits, and command syntax.

## Consequences

Operators can enforce their own policies before any supported command runs and continue to check completed plans. Atlantis can run built-in policies through the same gates, using a common model for findings and approvals.

## Alternatives considered

- Conftest JSON as the contract forces other engines to mimic its output.
- Arbitrary workflow steps can run after an earlier step has already changed state.
- Approvals tied to a whole plan expire after changes unrelated to the finding.

## References

- [Atlantis policy checking](https://www.runatlantis.io/docs/policy-checking)
- [Checkov in an Atlantis plan workflow](https://github.com/runatlantis/atlantis/issues/3841)
- [Atlantis custom policy checks with cnspec](https://www.runatlantis.io/docs/custom-policy-checks#server-side-config-example)
- [Trivy in an Atlantis workflow](https://oneuptime.com/blog/post/2026-02-23-how-to-configure-atlantis-with-gitlab-for-terraform/view/)
- [tfsec in an Atlantis workflow](https://www.hams.tech/blog/terraform-gitops-atlantis-kubernetes-2026.html)
- [Terrascan's Atlantis integration](https://hub.docker.com/r/tenable/terrascan_atlantis)
- [TFLint and terraform-compliance in an Atlantis workflow](https://github.com/runatlantis/atlantis/issues/659)
- [Infracost's Atlantis integration](https://www.infracost.io/docs/integrations/atlantis/)
