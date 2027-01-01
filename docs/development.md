# Developing Luna

Start with [CONTRIBUTING.md](../CONTRIBUTING.md) for the tools you need and
the checks to run before you push. This page covers running a development
build of Luna in a real cluster. To add support for another cloud, see
[adding-a-cloud-provider.md](adding-a-cloud-provider.md).

## Build and push development images

The development images go to `ghcr.io/elotl-luna/luna-dev` and
`ghcr.io/elotl-luna/luna-admission-webhook-dev`. Log in with a GitHub token
that can write packages (`docker login ghcr.io -u <github-user>`, then paste
the token), then build and push. To use another registry, set
`LUNA_MANAGER_REPO` and `LUNA_WEBHOOK_REPO` on the `make` command line.

```shell
make luna-images
make push-luna-images
```

`make scan-luna-images` builds the images and scans them for known
vulnerabilities. It needs [grype](https://github.com/anchore/grype#installation)
and `jq`. The release workflow runs the same scan before it pushes images, and
a weekly workflow scans the images of the latest release.

## Deploy a development build

### From a package

Build a package that points at your images. `LUNA_VERSION` is the version
your image build printed, for example `v1.2.16-rc1-5-g24af1786`:

```shell
export LUNA_VERSION=<version>
make clean
make manifests/luna/Chart.yaml
make package-luna
```

Unpack the `.tar.gz`, `cd` into the directory for your cloud, and run
`deploy.sh`. The release images are public and need no credentials. The GHCR
development images are private: set `DOCKER_USERNAME` to your GitHub username
and `DOCKER_PASSWORD` to a GitHub token that can read packages, and
`deploy.sh` creates a pull secret from them.

GKE zonal cluster:

```shell
./deploy.sh --name $CLUSTER_NAME --zone $CLUSTER_ZONE --project $GCP_PROJECT_ID --node-pool default-pool \
  --additional-helm-values "--set loggingVerbosity=4 --set imageRepo=ghcr.io/elotl-luna/luna-dev --set webhookRepo=ghcr.io/elotl-luna/luna-admission-webhook-dev --set telemetry=false --debug"
```

EKS:

```shell
./deploy.sh --name $CLUSTER_NAME --region $CLUSTER_REGION \
  --additional-helm-values "--set loggingVerbosity=5 --set imageRepo=ghcr.io/elotl-luna/luna-dev --set webhookRepo=ghcr.io/elotl-luna/luna-admission-webhook-dev --set telemetry=false --debug"
```

### Without a package

The deploy scripts in [`deploy/`](../deploy/) can install the chart straight
from your checkout:

```shell
make clean luna-images push-luna-images manifests/luna/Chart.yaml
cd deploy/gke
env \
    DOCKER_SERVER=ghcr.io \
    DOCKER_USERNAME=<your-github-username> \
    DOCKER_PASSWORD=<github-token-with-read:packages> \
    CHART_PATH=$(git rev-parse --show-toplevel)/manifests/luna/ \
  bash -ex ./deploy.sh \
    --project $GCP_PROJECT_ID \
    --name $CLUSTER_NAME \
    --region $REGION \
    --node-pool default-pool \
    --additional-helm-values '
      --set imageRepo=ghcr.io/elotl-luna/luna-dev
      --set webhookRepo=ghcr.io/elotl-luna/luna-admission-webhook-dev
      --set loggingVerbosity=5
      --set telemetry=false
      --wait
      --timeout 5m
    '
```

[`cmd/luna/manager/README.md`](../cmd/luna/manager/README.md) shows how to run
`luna-manager` on your machine against a cluster.

## End-to-end tests

See [systest/README.md](../systest/README.md). On a pull request, a
maintainer can start them by commenting `test luna <sha>`, naming the full
head commit they reviewed (see [CONTRIBUTING.md](../CONTRIBUTING.md#end-to-end-tests));
a rocket reaction confirms the run started, and the results are posted back
on the pull request.

## Logging levels

Luna logs with klog. Use these verbosity levels (`loggingVerbosity` in the
Helm values) when adding log lines:

- **0, critical** (the default): errors, warnings and the critical
  information you expect to find during normal operation.
- **1, important**: information advanced operators may want during normal
  operation, to get better insight into the health of the service.
- **2, informational**: the inner workings of the service and its
  communication with other services. Meant for troubleshooting over a long
  period, so the volume must stay manageable.
- **3 and up, extra**: debugging information. The volume can be large.
