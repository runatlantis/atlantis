## ❌ Apply incomplete: 2 projects need attention

> [!CAUTION]
> - **1 project** failed. Terraform may have changed some resources before it stopped.
> - **1 project** is blocked. Atlantis did not start the apply.

| Project | Directory | Workspace | Result | Changes |
|---|---|---|---|---:|
| `network` | `infra/network` | `production` | ✅ Applied | `+3 ~4 -0` |
| `database` | `infra/database` | `production` | ⛔ Blocked | — |
| `monitoring` | `infra/monitoring` | `production` | ❌ Failed | — |

<details>
<summary>✅ <code>network</code> · <code>infra/network</code> · <code>production</code> · Applied</summary>

The infrastructure changes completed successfully.

| Import | Add | Change | Destroy | Forget |
|---:|---:|---:|---:|---:|
| 0 | 3 | 4 | 0 | 0 |

```diff
aws_subnet.private[0]: Creating...
aws_subnet.private[0]: Creation complete after 3s [id=subnet-0a1b2c3d]

Apply complete! Resources: 3 added, 4 changed, 0 destroyed.
```

</details>

---

### ⛔ Blocked · `database` · `infra/database` · `production`

> [!IMPORTANT]
> Atlantis did not start the apply: Pull request must be approved according to the project's approval rules before running apply.

#### Next step

Resolve the issue above, then comment:

```shell
atlantis apply -p database
```

---

### ❌ Failed · `monitoring` · `infra/monitoring` · `production`

> [!CAUTION]
> Terraform may have changed some resources before it stopped.
> Review the current state and create a new plan before you apply again.

#### Error

```text
running "terraform apply" in "/atlantis/repos/acme/infra/42/default/infra/network": exit status 1
aws_vpc.main: Modifying... [id=vpc-0a1b2c3d]

Error: updating aws_vpc.main: the session token expired
```

#### Next step

Correct the error, then comment:

```shell
atlantis plan -p monitoring
```
