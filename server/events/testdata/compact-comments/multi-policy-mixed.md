## 🛡️ Policy Check needs attention

| Project | Directory | Workspace | Result |
|---|---|---|---|
| `network` | `infra/network` | `production` | ⛔ Blocked |
| `dns` | `infra/dns` | `production` | ✅ Passed |

---

### ⛔ Blocked · `network` · `infra/network` · `production`

> [!IMPORTANT]
> Policy set `production-safety` failed. A policy owner must approve this plan before apply.

| Policy set | Result | Approvals |
|---|---|---:|
| `production-safety` | ❌ Failed | 0/1 |

<details>
<summary>📄 Review policy output</summary>


#### Policy Set: `production-safety`
```diff
FAIL - <redacted plan file> - main - Production resources must not be destroyed

2 tests, 1 passed, 0 warnings, 1 failure, 0 exceptions
```


</details>

#### Next step

If the policy exception is expected, a policy owner can comment:

```shell
atlantis approve_policies -p network
```

<details>
<summary>🛠️ Other actions</summary>

* To run the policy check again, **plan** this project again by commenting:
  ```shell
  atlantis plan -p network
  ```
* To **delete** this plan and lock, click [here](https://atlantis.example.com/lock?id=network)

</details>

---

### ✅ Passed · `dns` · `infra/dns` · `production`

All policy sets passed.

| Policy set | Result | Approvals |
|---|---|---:|
| `production-safety` | ✅ Passed | — |

<details>
<summary>📄 Review policy output</summary>


#### Policy Set: `production-safety`
```diff
FAIL - <redacted plan file> - main - Production resources must not be destroyed

2 tests, 1 passed, 0 warnings, 1 failure, 0 exceptions
```


</details>

#### Next step

To apply this plan, comment:

```shell
atlantis apply -p network
```

<details>
<summary>🛠️ Other actions</summary>

* To run the policy check again, **plan** this project again by commenting:
  ```shell
  atlantis plan -p network
  ```
* To **delete** this plan and lock, click [here](https://atlantis.example.com/lock?id=network)

</details>

---

### Next step

If all policy exceptions are expected, a policy owner can comment:

```shell
atlantis approve_policies
```
