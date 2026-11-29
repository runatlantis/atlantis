# Terragrunt

Atlantis can run [Terragrunt](https://terragrunt.gruntwork.io) units with one server flag, without a
custom workflow, a generated `atlantis.yaml` or a pre-workflow hook.

```bash
atlantis server --enable-terragrunt --terragrunt-version="1.2.2"
# or
ATLANTIS_ENABLE_TERRAGRUNT=true
ATLANTIS_TERRAGRUNT_VERSION=1.2.2
```

With the Helm chart, set both as `environment` values.

## What it does

A project directory that contains a `terragrunt.hcl` is a Terragrunt unit. In a unit, the built-in
`init`, `plan`, `apply`, `import`, `state_rm` and `show` steps run as `terragrunt run -- <command>`
with the same arguments Atlantis would pass to Terraform. Everything that builds on those steps keeps
working: plan comments, `-target` and other arguments after `--` in a comment, saved plan files,
policy checks, locks and automerge.

Directories without a `terragrunt.hcl` keep running Terraform or OpenTofu directly, so one repository
can hold both.

Atlantis finds units the same way it finds Terraform projects: with
[autodiscover](repo-level-atlantis-yaml.md#autodiscovery-config), or listed under `projects` in `atlantis.yaml`.
Each unit is one project, with its own plan, lock and status.

### Terraform and OpenTofu versions

Atlantis still selects the Terraform or OpenTofu binary for each unit, from the server defaults,
`terraform_version` and `terraform_distribution` in `atlantis.yaml`, or `required_version` in the
unit's `.tf` files. It passes that binary to Terragrunt as `TG_TF_PATH`. A unit with no `.tf` files of
its own uses the server default; Terragrunt's `terraform_version_constraint` is checked by Terragrunt,
not used by Atlantis to pick a version.

### Environment

Terragrunt runs with these variables. Set any of them in the Atlantis environment to override it,
except `TG_TF_PATH`:

| Variable | Value | Why |
| --- | --- | --- |
| `TG_TF_PATH` | the binary Atlantis selected | the unit uses the same version Atlantis reports |
| `TG_NON_INTERACTIVE` | `true` | no prompts |
| `TG_TF_FORWARD_STDOUT` | `true` | comments show Terraform's own output |
| `TG_LOG_LEVEL` | `error` | Terragrunt log lines would break the JSON that `show` writes for policy checks |

With [`--use-tf-plugin-cache`](server-configuration.md#use-tf-plugin-cache) (the default), Terraform
inside `.terragrunt-cache` uses the shared provider cache, so each unit does not download its
providers again.

## Getting the terragrunt binary

* With [`--terragrunt-version`](server-configuration.md#terragrunt-version), Atlantis downloads that
  release once into its data directory and checks it against the release's `SHA256SUMS`. Use
  [`--terragrunt-download-url`](server-configuration.md#terragrunt-download-url) for a mirror.
* Without it, Atlantis runs the `terragrunt` binary on its `PATH`, for example one added to a
  [custom image](deployment.md#customization).

## Custom workflows

`--enable-terragrunt` changes only the built-in steps. A workflow made of `run` steps that call
`terragrunt` itself, such as the [custom workflow](custom-workflows.md#terragrunt) example, keeps
working as before. Since built-in steps now handle units, such a workflow is no longer needed for
the common case.

## Not supported

* `terragrunt run --all` and [Terragrunt stacks](https://docs.terragrunt.com/features/stacks/)
  (`terragrunt.stack.hcl`). Atlantis plans and applies one unit per project.
* Ordering between units through `dependency` blocks. Use
  [`execution_order_group` or `depends_on`](repo-level-atlantis-yaml.md#order-of-planning-applying) in
  `atlantis.yaml`, or apply the dependency in an earlier pull request.
