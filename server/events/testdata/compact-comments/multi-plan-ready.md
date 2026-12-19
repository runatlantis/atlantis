## ✅ Plan ready to apply

All 2 projects planned successfully.

| Project | Directory | Workspace | Result | Changes |
|---|---|---|---|---:|
| `monitoring` | `infra/monitoring` | `production` | ✅ Ready | `+2 ~1 -0` |
| `dns` | `infra/dns` | `production` | ✅ No changes | — |

<details>
<summary>✅ <code>monitoring</code> · <code>infra/monitoring</code> · <code>production</code> · Review the plan</summary>

| Import | Add | Change | Destroy | Forget |
|---:|---:|---:|---:|---:|
| 0 | 2 | 1 | 0 | 0 |

<details>
<summary>➕ Create (1)</summary>

- `aws_sns_topic.alerts`

</details>

```diff
Terraform will perform the following actions:

  # aws_sns_topic.alerts will be created
  + resource "aws_sns_topic" "alerts" {
      + name = "alerts"
    }

Plan: 2 to add, 1 to change, 0 to destroy.
```

#### Next step

To apply this plan, comment:

```shell
atlantis apply -p monitoring
```

<details>
<summary>🛠️ Other actions</summary>

* To **plan** this project again, comment:
  ```shell
  atlantis plan -p monitoring
  ```
* To **delete** this plan and lock, click [here](https://atlantis.example.com/lock?id=monitoring)

</details>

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

To apply all plans in this Pull Request, comment:

```shell
atlantis apply
```

<details>
<summary>🛠️ Other actions</summary>

* To **delete** all plans and locks from this Pull Request, comment:
  ```shell
  atlantis unlock
  ```

</details>
