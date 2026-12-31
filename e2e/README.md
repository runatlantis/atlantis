# End to end tests

Tests run in one of two modes, selected with `E2E_MODE`:

| Mode | How | Uses |
| --- | --- | --- |
| `live` (default) | `scripts/e2e.sh` | Real GitHub/GitLab repos, ngrok, secrets |
| `mock` | `make e2e-mock` | In-process fake GitHub (`mockgh/`), seed repo in `fixtures/`; no network or credentials |

Mock mode starts a TLS fake GitHub (REST, git smart HTTP, webhooks) and an
Atlantis server pointed at it with `--gh-hostname`. It needs `terraform` on
`PATH` and a built `./atlantis`. Fixtures only use the built-in
`terraform_data` resource, so no providers are downloaded. GitHub cases only;
cases marked `LiveOnly` (apply flows needing GraphQL) are skipped. If Atlantis
calls an endpoint the mock lacks, the run fails and lists it.

## Configuration

### Gitlab

User: https://gitlab.com/atlantis-tests
Email: maintainers@runatlantis.io

To rotate token:
1. Login to account
2. Select avatar -> Edit Profile -> Access tokens -> Add new token
3. Create a new token, and upload it to Github Action as environment secret `ATLANTIS_GITLAB_TOKEN`.
