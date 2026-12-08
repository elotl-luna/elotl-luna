# Roadmap

This is the work the maintainers plan or are considering. None of it has a
committed date. To suggest an item or show that you need one, open a
[feature request](https://github.com/elotl-luna/elotl-luna/issues/new/choose)
or comment on an existing issue; work that more users ask for moves up.

## Features

- **NVIDIA Multi-Instance GPU (MIG):** allocate MIG slices to workloads in
  cloud Kubernetes clusters.

## Releases and distribution

- **Multi-architecture images:** publish `linux/arm64` images alongside
  `linux/amd64`, the only architecture today.
- **Signed images and provenance:** sign the images with cosign and publish
  SBOMs and SLSA provenance for each release.
- **Helm chart in an OCI registry:** publish the chart to `ghcr.io` and list it
  on Artifact Hub, so Luna can be installed with Helm alone.

## Testing and contributor experience

- **Local end-to-end tests:** a test suite that runs on a kind cluster, so
  contributors can test changes without a cloud account.
- **OKE end-to-end tests:** re-enable the Oracle OKE tests, disabled since
  February 2026.
