# Releasing Luna

These steps are for maintainers with write access to the repository and the
release secrets.

## Before you tag

1. Make sure the commit you want to release has passed the end-to-end tests.
   Comment `test luna` on its pull request, or check the `Luna E2E tests` run
   on `main` after it merged.
2. Add the release's notes to
   [`public-docs/luna/release-notes.md`](../public-docs/luna/release-notes.md),
   then run `make changelog` to regenerate [`CHANGELOG.md`](../CHANGELOG.md).
   CI fails if `CHANGELOG.md` is out of date.

## Tag the release

Tag the release commit `luna-vX.Y.Z` (or `luna-vX.Y.Z-rcN` for a release
candidate) and push the tag:

```shell
git tag luna-vX.Y.Z <commit>
git push origin luna-vX.Y.Z
```

The tag starts the
[release workflow](https://github.com/elotl-luna/elotl-luna/actions/workflows/luna_release.yml),
which:

1. builds the `luna-manager` and `luna-webhook` images and pushes them to
   `docker.io/elotl/luna` and `docker.io/elotl/luna-admission-webhook`
   (`make release-luna-images`);
2. builds the release package `luna-vX.Y.Z.tar.gz` (`make package-luna`),
   which holds the Helm chart, the deploy scripts for each cloud, `LICENSE`
   and `NOTICE`;
3. creates a GitHub release with generated notes since the previous release
   and attaches the package.

## Pull credentials in the package

The release workflow bakes read-only Docker Hub pull credentials into each
cloud's `create_resources.sh` from the `DOCKER_PULL_USERNAME` and
`DOCKER_PULL_PASSWORD` repository secrets, and fails if they are not set.

A package you build locally has no default credentials. Either set
`DOCKER_PULL_USERNAME` and `DOCKER_PULL_PASSWORD` when you run
`make package-luna`, or set `DOCKER_USERNAME` and `DOCKER_PASSWORD` when you
run `deploy.sh`.
