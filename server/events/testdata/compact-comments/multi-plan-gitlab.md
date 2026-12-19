## ⚠️ Plan completed: 1 project needs attention

> **⚠️ Warning**
>
> - **1 project** contains destructive changes or drift. Review them before applying.

| Project | Directory | Workspace | Result | Changes |
|---|---|---|---|---:|
| `network` | `infra/network` | `production` | ⚠️ Review | `+3 ~4 -2 forget 1` |
| `dns` | `infra/dns` | `production` | ✅ No changes | — |

---

### ⚠️ Review · `network` · `infra/network` · `production`

> **⚠️ Warning**
>
> Review these changes before applying:
> - **2 resources** will be destroyed or replaced.
> - **1 resource** will be removed from Terraform state.
> - Terraform detected infrastructure changes made outside Terraform.

| Import | Add | Change | Destroy | Forget |
|---:|---:|---:|---:|---:|
| 0 | 3 | 4 | **2** | **1** |

<details>
<summary>🗑️ Destroy (1)</summary>

- `aws_security_group.legacy`

</details>

<details>
<summary>➕ Create (1)</summary>

- `aws_subnet.private[0]`

</details>

<details>
<summary>📄 Review the Terraform plan</summary>

```diff
Note: Objects have changed outside of Terraform

Terraform detected the following changes made outside of Terraform since the
last "terraform apply":

  # aws_security_group.legacy has changed
  ~ resource "aws_security_group" "legacy" {
      ~ description = "managed by terraform" -> "edited in console"
        id          = "sg-0a1b2c3d"
    }

Terraform will perform the following actions:

  # aws_security_group.legacy will be destroyed
  - resource "aws_security_group" "legacy" {
      - name = "legacy-security-group" -> null
    }

  # aws_subnet.private[0] will be created
  + resource "aws_subnet" "private" {
      + cidr_block = "10.0.1.0/24"
    }

Plan: 3 to add, 4 to change, 2 to destroy, 1 to forget.
```

</details>

#### Next step

If these changes are expected, comment:

```shell
atlantis apply -p network
```

<details>
<summary>🛠️ Other actions</summary>

* To **plan** this project again, comment:
  ```shell
  atlantis plan -p network
  ```
* To **delete** this plan and lock, click [here](https://atlantis.example.com/lock?id=network)

</details>

<details>
<summary>✅ <code>dns</code> · <code>infra/dns</code> · <code>production</code> · No changes</summary>

Terraform found no differences between the configuration and the infrastructure.

```diff
No changes. Your infrastructure matches the configuration.
```

<details>
<summary>🛠️ Other actions</summary>

* To **plan** this project again, comment:
  ```shell
  atlantis plan -p dns
  ```
* To **delete** this plan and lock, click [here](https://atlantis.example.com/lock?id=dns)

</details>

</details>

---

### Next step

To apply all plans in this Merge Request, comment:

```shell
atlantis apply
```

<details>
<summary>🛠️ Other actions</summary>

* To **delete** all plans and locks from this Merge Request, comment:
  ```shell
  atlantis unlock
  ```

</details>
