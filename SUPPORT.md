# Support

Luna is a community project. Its maintainers and contributors help on a
best-effort basis: there is no commercial support and no response-time
commitment.

## Getting help

- **Questions and problems:** search the
  [issues](https://github.com/elotl-luna/elotl-luna/issues) first, then open
  one. For a bug, use the bug report form and include the Luna version, the
  cloud, the Kubernetes version, the Helm values you changed and what you
  expected to happen.
- **Logs:** the `debug.sh` script in your cloud's directory of the release
  package collects the Luna pods' logs, events and descriptions. Review its
  output and remove anything you don't want to share before attaching it to
  a public issue.
- **Feature ideas:** open a feature request, or add a comment or a thumbs-up
  to an existing one. Planned work is listed in [ROADMAP.md](ROADMAP.md).
- **Security vulnerabilities:** don't open a public issue. Follow
  [SECURITY.md](SECURITY.md).

## Supported versions

Fixes are made on `main` and ship in the next release. Only the latest
release is supported, so please check whether a problem still happens on it
before reporting.

## Documentation

- [Install guides and configuration](public-docs/luna/)
- [Troubleshooting](public-docs/luna/troubleshooting.md)
- [Release notes](CHANGELOG.md)
