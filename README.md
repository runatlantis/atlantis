# Atlantis <!-- omit in toc -->

[![Latest Release](https://img.shields.io/github/release/runatlantis/atlantis.svg)](https://github.com/runatlantis/atlantis/releases/latest)
[![SuperDopeBadge](./runatlantis.io/public/hightower-super-dope.svg)](https://twitter.com/kelseyhightower/status/893260922222813184)
[![Lint](https://github.com/runatlantis/atlantis/actions/workflows/go-lint.yml/badge.svg?branch=main&event=push)](https://github.com/runatlantis/atlantis/actions/workflows/go-lint.yml)
[![Unit Test Coverage](https://img.shields.io/endpoint?url=https%3A%2F%2Fraw.githubusercontent.com%2Frunatlantis%2Fatlantis%2Fbadges%2Fcoverage.json)](https://github.com/runatlantis/atlantis/actions/workflows/code-coverage.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/runatlantis/atlantis.svg)](https://pkg.go.dev/github.com/runatlantis/atlantis)
[![Slack](https://img.shields.io/badge/Join-Atlantis%20Community%20Slack-red)](https://slack.cncf.io/)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/runatlantis/atlantis/badge)](https://scorecard.dev/viewer/?uri=github.com/runatlantis/atlantis)
[![OpenSSF Best Practices](https://www.bestpractices.dev/projects/9428/badge)](https://www.bestpractices.dev/projects/9428)

<p align="center">
  <img src="./runatlantis.io/public/hero.png" alt="Atlantis Logo"/><br><br>
  <b>Terraform Pull Request Automation</b>
</p>

- [Get involved](#get-involved)
- [Resources](#resources)
- [What is Atlantis?](#what-is-atlantis)
- [What does it do?](#what-does-it-do)
- [Why should you use it?](#why-should-you-use-it)
- [Stargazers over time](#stargazers-over-time)

## Get involved

Help shape Atlantis! Share feedback, discuss ideas, report issues, or contribute code and documentation.

- **Community meetings:** Join the conversation at an [Atlantis community meeting](https://zoom-lfx.platform.linuxfoundation.org/meetings/atlantis).
- **Slack:** Join [CNCF Slack](https://slack.cncf.io/) and find **#atlantis** for questions and feedback, or **#atlantis-contributors** to discuss ideas and contributions.
- **Issues:** [Report a bug or suggest an improvement](https://github.com/runatlantis/atlantis/issues).
- **Contributing:** See [CONTRIBUTING.md](CONTRIBUTING.md) to get started.

## Resources
* How to get started: [www.runatlantis.io/guide](https://www.runatlantis.io/guide)
* Full documentation: [www.runatlantis.io/docs](https://www.runatlantis.io/docs)
* Download the latest release: [github.com/runatlantis/atlantis/releases/latest](https://github.com/runatlantis/atlantis/releases/latest)

## What is Atlantis?
A self-hosted golang application that listens for Terraform pull request events via webhooks.

## What does it do?
Runs `terraform plan`, `import`, `apply` remotely and comments back on the pull request with the output.

## Why should you use it?
* Make Terraform changes visible to your whole team.
* Enable non-operations engineers to collaborate on Terraform.
* Standardize your Terraform workflows.

## Stargazers over time

[![Stargazers over time](https://starchart.cc/runatlantis/atlantis.svg)](https://starchart.cc/runatlantis/atlantis)
