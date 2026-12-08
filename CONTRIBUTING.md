# Contributing to Luna

Thank you for your interest in contributing! This guide covers how to set up
a development environment, run the checks, and get a change merged.

By participating you agree to follow our [Code of Conduct](CODE_OF_CONDUCT.md).
To report a security vulnerability, follow [SECURITY.md](SECURITY.md) instead
of opening an issue.

## Ways to contribute

- **Report a bug or request a feature** by opening a GitHub issue. Include
  your Luna version, cloud provider, Kubernetes version, and the steps or
  configuration that show the problem.
- **Fix a bug or improve the docs** with a pull request.
- **Propose a larger change** (a new feature, a new cloud provider, a change
  to labels, annotations or Helm values) by opening an issue first, so we can
  agree on the approach before you write the code.

## Development setup

You need:

- [Go](https://go.dev/dl/), the version in [`go.mod`](go.mod) (currently 1.26).
- [goimports](https://pkg.go.dev/golang.org/x/tools/cmd/goimports):
  `go install golang.org/x/tools/cmd/goimports@latest`
- [golangci-lint](https://golangci-lint.run/welcome/install/)
- [Docker](https://docs.docker.com/get-docker/) with
  [buildx](https://github.com/docker/buildx#installing), only if you build
  container images.

The license and secret checks that CI runs use these tools (pinned to the
versions CI uses):

```shell
go install github.com/google/addlicense@v1.1.1
go install github.com/google/go-licenses/v2@v2.0.1
go install github.com/zricethezav/gitleaks/v8@v8.18.3
```

Run `make help` to list all Makefile targets.

## Build and test

```shell
make all      # build all binaries
make test     # unit tests
make check    # format (goimports), lint (go vet, golangci-lint) and unit tests
```

Unit tests need no cloud account or credentials.

CI also runs these, so run them before you push:

```shell
make license-check               # every source file has a license header
make third-party-licenses-check  # dependencies use allowed licenses
make secret-scan                 # no credentials committed
```

New source files need the Apache-2.0 license header. `make license` adds it
to any file that is missing one.

To catch credentials before they are committed, install the optional
[pre-commit](https://pre-commit.com/) hook. It runs the same gitleaks scan on
your staged changes each time you commit:

```shell
pip install pre-commit
pre-commit install
```

### End-to-end tests

The end-to-end tests deploy Luna to real GKE and AKS clusters, so they need
cloud accounts. See [systest/README.md](systest/README.md) to run them
yourself.

On pull requests, a maintainer starts them by commenting `test luna` (or
`test luna with gcp` or `test luna with azure` for one cloud). Only people
with write access to the repository can start them, and the results are
posted back on the pull request.

The run uses the pull request's code, including its Makefile, scripts and
tests, with the project's cloud credentials. Before commenting, a maintainer
reads the whole diff, not only the Go code, and names the full 40-character
head commit they reviewed: `test luna <sha>` or `test luna <sha> with gcp`
(copy it from the pull request's Commits tab). The run is refused if the
pull request's head is any other commit. For pull requests from forks the
commit is required. The tutorial tests work the same way with
`tutorials luna <sha>`. The comment must start with the command; a comment
that only mentions it, such as a review reply, doesn't start a run.

## Submitting a pull request

1. Fork the repository and create a branch from `main`.
2. Make your change. Keep each pull request focused on one thing; several
   small pull requests are easier to review than one large one.
3. Add or update tests for code changes, and update the docs if behavior
   changes.
4. Run `make check` and the checks above.
5. Commit with a sign-off (see [DCO](#developer-certificate-of-origin-dco)
   below) and a clear message: a short summary
   line, a blank line, then what changed and why.
6. Open a pull request against `main` and fill in the template: why the
   change is needed, what changed, and how you tested it.

A maintainer (see [MAINTAINERS.md](MAINTAINERS.md)) will review your pull
request. CI must pass and at least one maintainer must approve before it is
merged. Pull requests are squash-merged, so the pull request title and
description become the commit message.

## Developer Certificate of Origin (DCO)

Luna uses the [Developer Certificate of Origin](https://developercertificate.org/)
instead of a contributor license agreement. By signing off a commit you
certify that you wrote the change or otherwise have the right to submit it
under the project's open-source license.

Sign-off will be required on every commit once the project's public
repository is set up, and a check will enforce it. Please start signing off
now. Add a `Signed-off-by` line with your real name and email:

```shell
git commit -s -m "Fix node pool selection for spot instances"
```

This adds a line like:

```
Signed-off-by: Jane Doe <jane@example.com>
```

To add a missing sign-off to the commits on your branch:

```shell
git commit --amend -s --no-edit       # the last commit
git rebase --signoff main           # every commit on the branch
git push --force-with-lease
```

## License

Luna is licensed under the [Apache License 2.0](LICENSE). By contributing,
you agree that your contributions are licensed under the same license.
