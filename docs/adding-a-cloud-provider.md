# Adding a cloud provider

This page lists the work needed to add support for a new cloud's managed
Kubernetes service to Luna. It is a checklist, not a design spec. Use the
existing providers as working references, and expect to read one of them
closely before you start.

Throughout this page, `xyz` stands for the new cloud's short provider name
(as used in `--cloud-provider=xyz`), and `xke` for its Kubernetes service.

## Before you start

### Pick a reference provider

Luna's providers follow one of two provisioning models. Work out which one
the new cloud fits before you write any code. The answer decides the shape
and most of the size of the work.

| Model | How Luna adds nodes | Providers | Size (source / test lines) |
|---|---|---|---|
| Node-pool based | Creates or resizes a node pool through the managed Kubernetes API; the cloud bootstraps the nodes | OCI (`pkg/cloudprovider/oci`), Azure (`pkg/cloudprovider/azure`), GCP (`pkg/cloudprovider/gcp`) | ~1,700–3,800 / ~550–1,550 |
| Instance based | Launches VMs directly and supplies its own bootstrap user data so they join the cluster | AWS (`pkg/cloudprovider/aws`) | ~3,400 / ~1,900 |

If the cloud's Kubernetes service can create node pools with labels, taints,
an instance type and a target size, use the node-pool model and start from
OCI (smallest) or Azure. Use the instance model only when node pools are too
slow, too limited, or missing.

### Answer these questions about the cloud

Write the answers down; most of them map directly onto a section below.

- **Auth:** How does a pod in the cluster authenticate (workload identity,
  instance principal, static keys)? What is the least-privilege role?
- **Node pools:** Name length and character limits? Max pools per cluster?
  Can labels and taints be set at creation, and changed later? Can one pool
  span zones?
- **Async operations:** Do create and resize return an operation or work
  request ID that can be polled? How are failures reported?
- **Errors:** How do you recognise quota exceeded, out of capacity, subnet
  out of addresses, and "too many concurrent operations" errors?
- **Instance catalog:** Is there an API that lists instance types per region
  or zone, with vCPU, memory, GPU count and GPU model? Which architectures?
- **Pricing:** Is there a public pricing API, or does pricing need to be
  scraped and committed as data?
- **Spot:** Is there a spot or preemptible offering? Is there an
  interruption notice, and how is it delivered?
- **Node identity:** What does `node.Spec.ProviderID` look like, and how
  does it map to an instance you can terminate?
- **Images:** Does the node pool pick the image, or must Luna look one up
  per Kubernetes version and architecture?

## 1. Provider package

Create `pkg/cloudprovider/xyz/`. A typical layout, modelled on OCI and Azure:

| File | Contents |
|---|---|
| `xyz.go` | `CloudProviderXyz` struct, constructor, and the `CloudProvider` interface methods |
| `client.go` | A narrow interface over the cloud SDK calls you use, plus its real implementation. Keep it an interface so tests can fake it |
| `options.go` | `Options` struct with the provider's `yaml` config fields |
| `vmshapes.go` / `instance_types.go` | Building `[]cloudprovider.NodeType` from the instance catalog and pricing |
| `pricing.go` | Pricing lookup, if not folded into the catalog code |
| `xyz_gc.go` | Garbage collector for node pools Luna created and no longer needs (node-pool model) |
| `*_test.go` | Unit tests against the fake client |

### The `CloudProvider` interface

Defined in `pkg/cloudprovider/types.go`. All ten methods must be implemented.

| Method | What it must do |
|---|---|
| `FindNodeTypesWithSpec` | Return node types that satisfy an explicit CPU, memory, GPU and pod-count spec (bin packing). Respect `spotRequired` |
| `FindNodeTypesWithCapacity` | Return node types that satisfy pod requirements and pricing (bin select). Fill in `OnDemandPrice` and, if known, `SpotPrice` so Luna can pick the cheapest |
| `ScaleUpNodePool` | Create or grow the node pool for a `ScaleRequest`: apply `NodeLabels`, `NodeTaints`, `MaxPods`, `Pricing`, `ZoneAffinity` and `NodeType`. Return a provider request ID that `GetScaleUpRequestStatus` can poll |
| `ScaleDownNodePool` | Shrink or delete a pool, including after a failed scale-up (`scaleUpError` is non-nil then) |
| `GetScaleUpRequestStatus` | Map the cloud's operation state to a `RequestStatus`. On failure, return a `ScaleUpError` with the right `ErrorCode` (see below) |
| `TerminateNode` | Remove the instance behind a Kubernetes node. Parse `ProviderID` |
| `IsCloudInstanceTerminated` | Report whether the instance behind a node no longer exists or is terminating |
| `IsNodeNeededForZoneSpread` | Whether removing this node would leave a zone below `minNodeCountPerZone`. Node-pool providers can often return a simple answer; see OCI and Azure |
| `MaintainMinNodesForZoneSpread` | Keep at least `minNodeCountPerZone` nodes per zone. Can be a no-op at first if zone spread is out of scope; say so in the docs |
| `IsFamily` | Whether an instance type name belongs to a family, for `nodeTypeFamilyInclusions` and `nodeTypeFamilyExclusions` |

### Error mapping

Luna's backoff behaviour depends on `GetScaleUpRequestStatus` returning the
right `cloudprovider.ErrorCode`. Each one has its own backoff setting in
`BackoffDurations` (`pkg/luna/config.go`):

| `ErrorCode` | Meaning |
|---|---|
| `NodeCreationErrorLimitExceeded` | Quota or service limit hit |
| `NodeCreationErrorOutOfCapacity` | The zone has no capacity for that type right now |
| `NodeCreationErrorInsufficientFreeAddresses` | The subnet is out of IPs |
| `NodeCreationErrorScaleUpTimeoutExceeded` | Nodes did not appear in time |
| `NodeCreationErrorIncompatibleOperation` | The pool is busy with a conflicting operation |
| `NodeCreationErrorTooManyConcurrentOps` | The API is rate-limiting operations |

Set `Subnet` (or location) and `Spot` on the `ScaleUpError` so Luna backs
off the right subnet and pricing type rather than the whole node type.
Collect real error messages from the cloud while testing and add them to
unit tests; this mapping is where most production bugs show up.

### Labels and tags

The constructor receives the label keys Luna uses to find its own nodes and
pools (`luna.NodeManagedByKey`, `luna.NodeSelectorKey`,
`luna.NodePoolBPGroupKey`, and so on) and the user's `NodeTags`. Apply the
labels to nodes and the tags to cloud resources, so that the garbage
collector and scale down can tell Luna's resources from everyone else's.
Tag keys come from `pkg/labelkeys`.

## 2. Wire the provider into Luna

| File | Change |
|---|---|
| `pkg/luna/config.go` | Add `CloudProviderXyz = "xyz"` and an `XYZ xyz.Options \`yaml:"xyz"\`` field on `LunaOptions` |
| `pkg/luna/flags.go` | Add the constant to `cloudProviderFlags` |
| `pkg/luna/nodepool_name_util.go` | Add a `case` to `NodePoolName` that respects the cloud's pool name limits. The function panics on unknown providers, and the admission webhook (`pkg/luna/webhook/handler.go`) calls it as well as the manager |
| `pkg/luna/manager/factory.go` | Add `NewXyzNodeManager`, which builds the provider and calls `setupNodeManager` |
| `pkg/luna/manager/dual_mode.go` | Add a `case` to the provider switch, a `getXYZNodeManagers` function, and start the node-pool GC if there is one. Update the `panic` message |
| `pkg/cloudprovider/types.go` | Only if unavoidable. `ScaleRequest` already has one provider-specific field (`AKSPodSubnet`); avoid adding more |

Search for the existing providers to make sure nothing is missed:

```shell
grep -rn 'CloudProviderOCI\|CloudProviderAzure' --include=*.go pkg cmd
```

## 3. Instance catalog and pricing

- Decide between calling the catalog and pricing APIs at runtime and
  committing generated data. AWS commits per-region JSON in
  `pkg/cloudprovider/aws/data/`, refreshed by `hack/update_aws_pricing.sh`;
  GCP has `hack/update_gcp_pricing.sh` and the `generate-gke-gpu-pricing`
  Makefile target. Runtime APIs avoid stale data; committed data avoids a
  hard runtime dependency and keeps unit tests deterministic.
- If you commit data, add a `hack/update_xyz_pricing.sh` script and document
  it in `hack/README.md`.
- Populate `GpuType` so GPU-model selection works, and `Architecture` so
  `includeArmInstance` and `nodeArchitecture` work.
- Compute `AvailableMilliCpu` and `AvailableMemoryGB` after the cloud's
  kubelet and system reservations, or bin packing will overcommit nodes.
- Add a line for the cloud to the `spotPriceRatioEstimate` comment in
  `manifests/luna/values.yaml`.

## 4. Spot or preemptible instances

- Map `Pricing` (`on-demand`, `spot,on-demand`, `spot`) onto the cloud's
  capacity types in `ScaleUpNodePool` and in the node-type filters.
- If the cloud sends interruption notices and the managed node pool does not
  already drain nodes, add a termination handler. AWS's
  `spot_termination_handler.go`, started from `dual_mode.go`, is the
  reference.

## 5. Helm chart

In `manifests/luna/`:

- `values.yaml`: add an `xyz:` block with documented defaults for every
  field in `xyz.Options`.
- `templates/configmap.yaml`: render `.Values.xyz` into the config, next to
  the other clouds. Use `omit` to keep secrets out of the ConfigMap, as the
  Azure line does with `clientSecret`.
- `templates/deployment.yaml`: add any environment variables, pod labels or
  service-account annotations the cloud's workload identity needs.
- If static credentials are supported, add a Secret template, modelled on
  `templates/azure-client-secret.yaml`.

## 6. Deploy scripts and packaging

- Add `deploy/xke/` with `create_resources.sh` (role, policy and identity
  setup), `deploy.sh`, `debug.sh`, an uninstall script and `README.md`,
  following the existing directories.
- Add the tutorial as `public-docs/luna/Tutorials/xke-poc-testing.md`;
  `package_luna.sh` ships it in the release package as `POC-TESTING.md`.
- Add the directory and its file list to `package_luna.sh`, which hardcodes
  the per-cloud directories in several places.

## 7. Tests

- **Unit tests:** cover node-type filtering, pricing, pool-name generation,
  pool matching and reuse, `ProviderID` parsing, and the error mapping,
  using the fake client.
- **End-to-end tests:** `pkg/e2etest/luna` runs against a real cluster. Get
  the existing suite passing on `xke`, and gate any provider-specific cases
  on the cloud.
- **System tests:** add `systest/luna/setup/xke.sh`, `test/xke.sh` and
  `teardown/xke.sh`, and a case in `systest/luna/run.sh`.
- **CI:** add a job to `.github/workflows/luna_e2e.yaml` (and
  `luna_tutorials.yml` if tutorials are supported), with a `cloud` input
  value, cluster variables, and workload identity federation instead of
  long-lived keys. Clusters cost money, so decide who owns the test cluster
  and its budget before adding the job.

## 8. Documentation

- `public-docs/luna/Install/xke.md` and `public-docs/luna/Configuration/xke.md`,
  following the existing pages for AKS, EKS, GKE and OKE.
- Update the lists of supported clouds in `README.md` and
  `public-docs/luna/intro.md`. The `--cloud-provider` flag's valid values
  come from `pkg/luna/flags.go`, so they need no separate update.
- Add a `CHANGELOG.md` entry.

## Hardening checklist

Test each of these against a real cluster before calling support complete:

- [ ] Scale-up for a single pod, a bin-packing burst, and a GPU pod
- [ ] Scale-down after `nodeUnneededDuration`, including pool deletion
- [ ] Quota exceeded and out-of-capacity errors trigger the right backoff
      and fall back to another type or zone
- [ ] Spot unavailable falls back to on-demand with `spot,on-demand`
- [ ] Zone affinity and zone spread, or documented as unsupported
- [ ] `nodeTTL` and `managedNodeDelete`
- [ ] Luna restart mid-scale-up does not leak pools or instances
- [ ] Garbage collector removes orphaned pools and nothing else
- [ ] Concurrent scale-ups do not hit API rate limits, or back off when they do
- [ ] Uninstall leaves no Luna-created cloud resources behind

## Effort

Rough figures for one engineer familiar with Luna and the target cloud.
Add time for unfamiliarity with either.  Reduce time for high-quality AI help.

| Work | Node-pool model | Instance model |
|---|---|---|
| Provider package and wiring (sections 1–2) | 2–3 weeks | 3–5 weeks |
| Instance catalog and pricing (3) | ~1 week | 1–2 weeks |
| Spot support (4) | 0–1 week | ~1 week |
| Helm, deploy scripts, docs (5, 6, 8) | ~1 week | ~1 week |
| Tests, CI and hardening (7) | 2–4 weeks | 3–5 weeks |
| **Total** | **~1.5–2.5 months** | **~2–3.5 months** |

A prototype that scales a node pool up and down on demand usually takes
2–3 weeks. Most of the remaining time goes into error mapping and the
hardening checklist.
