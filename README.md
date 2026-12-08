[![Lint and Unit Test](https://github.com/elotl-luna/elotl-luna/actions/workflows/unit_test.yml/badge.svg)](https://github.com/elotl-luna/elotl-luna/actions/workflows/unit_test.yml)
[![Luna E2E tests](https://github.com/elotl-luna/elotl-luna/actions/workflows/luna_e2e_push.yaml/badge.svg?branch=main)](https://github.com/elotl-luna/elotl-luna/actions/workflows/luna_e2e_push.yaml?query=branch%3Amain)

# Luna

Luna is an intelligent cluster autoscaler for Kubernetes clusters in the
public cloud: Amazon EKS, Google GKE, Microsoft AKS and Oracle OKE.

Luna watches the pods you mark for it, works out how much and what kind of
compute they need, and adds right-sized nodes to the cluster. When the pods
finish, it removes the nodes it no longer needs. You don't configure node
groups or autoscaling parameters ahead of time; Luna picks the most
cost-effective instance type that meets each workload's requirements.

* **[Bin-packing and bin-selection](https://docs.elotl.co/luna/intro/):**
  small pods share bin-pack nodes; large, GPU or isolated pods get dedicated
  bin-select nodes sized for them.
* **[Unmodified workloads](https://docs.elotl.co/luna/intro/):** label pods
  `elotl-luna=true`, or point Luna at labels or annotations you already use.
* **[Instance family and GPU control](https://docs.elotl.co/luna/Configuration/):**
  include or exclude instance families, and request GPU types per pod.
* **[Spot capacity](https://docs.elotl.co/luna/intro/):** Spot Instances on
  EKS and AKS, Spot VMs on GKE, and preemptible instances on OKE.
* **[arm64 and mixed architectures](https://docs.elotl.co/luna/Configuration/architecture/):**
  amd64 by default, with arm64 or mixed clusters when you enable them.
* **Coexists with what you have:** Luna only scales down nodes it created and
  never changes the rest of the cluster.

## Quick start

You need an existing EKS, GKE, AKS or OKE cluster with at least two nodes
(on GKE, a Standard cluster, not Autopilot; on AKS and OKE, with the cloud's
own cluster autoscaling disabled), the cloud's CLI, `kubectl` pointing at the cluster, [Helm](https://helm.sh/docs/intro/install/)
and [cmctl](https://github.com/cert-manager/cmctl). The deploy script installs
cert-manager if the cluster doesn't have it.

1. Download the release package for the latest
   [release](https://github.com/elotl-luna/elotl-luna/releases), unpack it,
   and `cd` into the directory for your cloud (`eks`, `gke`, `aks` or `oke`):

   ```shell
   curl -LO https://github.com/elotl-luna/elotl-luna/releases/download/luna-vX.Y.Z/luna-vX.Y.Z.tar.gz
   tar xzf luna-vX.Y.Z.tar.gz
   cd luna-vX.Y.Z/gke
   ```

   The package's chart pulls the images from `ghcr.io/elotl-luna`; no
   registry credentials are needed.
2. Run `deploy.sh` with your cluster's details. For example, on GKE:

   ```shell
   ./deploy.sh --name <cluster-name> --project <project-id> \
     --zone <zone> --node-pool <node-pool>
   ```

   Each cloud takes different options; see the install guide for
   [EKS](https://docs.elotl.co/luna/Install/eks/),
   [GKE](https://docs.elotl.co/luna/Install/gke/),
   [AKS](https://docs.elotl.co/luna/Install/aks/) or
   [OKE](https://docs.elotl.co/luna/Install/oke/).
3. Check that Luna is running:

   ```shell
   kubectl get pods -n elotl
   ```

4. Label a workload's pods `elotl-luna=true` and watch Luna add a node for
   them with `kubectl get nodes -l node.elotl.co/managed-by`. The
   proof-of-concept tutorial for your cloud
   ([EKS](https://docs.elotl.co/luna/Tutorials/eks-poc-testing/),
   [GKE](https://docs.elotl.co/luna/Tutorials/gke-poc-testing/),
   [AKS](https://docs.elotl.co/luna/Tutorials/aks-poc-testing/),
   [OKE](https://docs.elotl.co/luna/Tutorials/oke-poc-testing/)) walks
   through bin-packing, bin-selection and scale-down.

## Architecture

```mermaid
flowchart LR
  user(["kubectl / CI / GitOps"]) -->|"create pods"| api
  subgraph cluster["Kubernetes cluster"]
    api["Kubernetes API server"]
    webhook["luna-webhook<br/>(mutating admission webhook)"]
    manager["luna-manager"]
    nodes["Luna-managed nodes"]
    api -->|"admission review"| webhook
    manager <-->|"watch pending pods and nodes"| api
  end
  manager -->|"create and delete nodes"| cloud["Cloud provider API<br/>(EC2, GKE, AKS or OKE node pools)"]
  cloud --> nodes
```

* **luna-webhook** sees each new pod. For pods Luna manages, it adds a node
  selector for a bin-pack node or a bin-select node sized for that pod. Other
  pods get a constraint that keeps them off Luna's nodes.
* **luna-manager** watches pods that are waiting for capacity, picks the
  cheapest instance type that fits them, and creates nodes through the cloud
  provider's API: EC2 instances on EKS and node pools on GKE, AKS and OKE. It
  removes nodes it created once they are no longer needed.

Both run in the cluster they scale, installed by one Helm chart
([`manifests/luna`](manifests/luna/)).

## Documentation

The documentation source lives in [`public-docs/luna/`](public-docs/luna/)
and is published at [docs.elotl.co](https://docs.elotl.co/luna/intro/):

| Topic | In this repo | Published |
| --- | --- | --- |
| Introduction | [intro.md](public-docs/luna/intro.md) | [docs.elotl.co](https://docs.elotl.co/luna/intro/) |
| Installation | [Install/](public-docs/luna/Install/) | [docs.elotl.co](https://docs.elotl.co/luna/Install/gke/) |
| Configuration | [Configuration/](public-docs/luna/Configuration/) | [docs.elotl.co](https://docs.elotl.co/luna/Configuration/) |
| Tutorials | [Tutorials/](public-docs/luna/Tutorials/) | [docs.elotl.co](https://docs.elotl.co/luna/Tutorials/gke-poc-testing/) |
| Metrics | [metrics.md](public-docs/luna/metrics.md) | [docs.elotl.co](https://docs.elotl.co/luna/metrics/) |
| Troubleshooting | [troubleshooting.md](public-docs/luna/troubleshooting.md) | [docs.elotl.co](https://docs.elotl.co/luna/troubleshooting/) |
| Release notes | [CHANGELOG.md](CHANGELOG.md) | [docs.elotl.co](https://docs.elotl.co/luna/release-notes/) |

## Repository layout

| Path | Contents |
| --- | --- |
| [`cmd/`](cmd/) | Entry points: [`luna/manager`](cmd/luna/manager), [`luna/webhook`](cmd/luna/webhook) and [`luna/gpu-pricing`](cmd/luna/gpu-pricing) |
| [`pkg/`](pkg/) | Libraries, including the cloud providers in [`pkg/cloudprovider`](pkg/cloudprovider/) |
| [`manifests/luna/`](manifests/luna/) | The Luna Helm chart |
| [`deploy/`](deploy/) | Deploy scripts for each cloud, shipped in the release package |
| [`systest/`](systest/) | End-to-end tests |
| [`public-docs/`](public-docs/) | Documentation published at docs.elotl.co |
| [`docs/`](docs/) | Developer docs: [development](docs/development.md) and [releasing](docs/releasing.md) |

## Contributing

Contributions are welcome. Start with [CONTRIBUTING.md](CONTRIBUTING.md),
which covers the development setup, the checks CI runs and how end-to-end
tests are started. [docs/development.md](docs/development.md) shows how to run
a development build in a cluster. See also the
[Code of Conduct](CODE_OF_CONDUCT.md) and, for reporting vulnerabilities,
[SECURITY.md](SECURITY.md). The maintainers are listed in
[MAINTAINERS.md](MAINTAINERS.md).

For help, see [SUPPORT.md](SUPPORT.md); support is community best-effort.
Planned work is in [ROADMAP.md](ROADMAP.md).

## License

Copyright The Luna Authors

Licensed under the Apache License, Version 2.0. See [LICENSE](LICENSE) and
[NOTICE](NOTICE).
