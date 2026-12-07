---
title: Luna GKE Configuration
sidebar_label: Google GKE
sidebar_position: 3
description: Configure Elotl Luna autoscaler with GKE
---

# Google GKE

This section details GCP-specific configuration options.

## Project ID

Luna needs to know the GCP project ID that contains your cluster. By default, Luna auto-discovers the project by searching all accessible projects for the cluster.

Auto-discovery requires the `resourcemanager.projects.list` (Cloud Resource Manager API) permission on the service account.

If Luna's service account does not have this permission, Luna will fail on startup with an error like:

    cluster "my-cluster" not found at location "us-east2": no projects accessible via Resource Manager API. Set gcp.projectId in config to specify it directly

In that case, set `gcp.projectId` to the project ID that contains your cluster:

    --set gcp.projectId=my-gcp-project-id

Setting `gcp.projectId` also speeds up startup by skipping the project search.

## Image Type

By default, Luna allows GCP to select the image type for nodes Luna adds to the cluster.  The option gcp.imageType can be used to instead have Luna specify the image type for its added nodes.  GCP's default image type and its valid image type values are available via the following command:

    gcloud container get-server-config

For example, if you would like to set the image type for Luna nodes to UBUNTU_CONTAINERD, do this:

    --set gcp.imageType=UBUNTU_CONTAINERD

## Disk Type and size

The `gcp.diskType` parameter specifies the type of disk to use on the nodes.
The available options are `pd-standard`, `pd-ssd`, `pd-balanced`, `pd-extreme`, `hyperdisk-balanced`, `hyperdisk-extreme`, `hyperdisk-ml`, and `hyperdisk-throughput`.
By default `pd-balanced` is used for all instance types, except for the `c4a-/c4-/n4-/a3-` instance types, for which `hyperdisk-balanced` is used.

To set a specific disk type, use the following Helm parameter:

	--set gcp.diskType=pd-ssd

It’s important to note that not all instance types are compatible with all disk types. For example, if Luna selects C3 or G2 machine series and `gcp.diskType` is set to `pd-standard`, the node creation process will fail.

The `gcp.diskSizeGb` parameter defines the disk size in gigabytes. If the disk size is too small to accommodate the system, the node may fail to start or may not be functional after starting. The [minimum disk size][diskSize] is 10 GB, and the [default size][diskSize] is 100 GB.

[diskSize]: https://cloud.google.com/kubernetes-engine/docs/reference/rest/v1/NodeConfig#FIELDS.disk_size_gb

To set a specific disk size, use the following Helm parameter:

	--set gcp.diskSizeGb=200

## Additional local SSD-backed raw block storage

Luna supports attaching additional raw block devices to its GKE nodes, allowing you to build node-level caches for the pods running on the nodes.

There are three mutually exclusive options for adding raw block devices:

1. Legacy local SSD count
2. Modern NVMe SSD count
3. Ephemeral storage

Refer to the [GKE documentation on local SSDs][gke-local-ssd] to learn about the differences between these options.

[gke-local-ssd]: https://cloud.google.com/kubernetes-engine/docs/how-to/persistent-volumes/local-ssd

For modern node types, the following options are equivalent:

```
--set gcp.localSsdCount=4                           # Legacy option (SCSI and NVMe)
--set gcp.localNvmeSsdBlockConfig.localSsdCount=4   # New option (NVMe only)
```

For [ephemeral storage][ephemeral-storage], use:

```
--set gcp.ephemeralStorageLocalSsdConfig.localSsdCount=4
```

All options are mutually exclusive. If you specify more than one, the node creation will fail.

[ephemeral-storage]: https://kubernetes.io/docs/concepts/configuration/manage-resources-containers/#local-ephemeral-storage

You can also use the following annotations to configure the raw storage devices attached to your bin-selected nodes:

```yaml
annotations:
    node.elotl.co/gcp.localSsdCount: "4"
    node.elotl.co/gcp.localNvmeSsdBlockConfig.localSsdCount: "4"
    node.elotl.co/gcp.ephemeralStorageLocalSsdConfig.localSsdCount: "4"
```

Bin-packed nodes don't support this annotations-based configuration. Annotations override the default Luna configuration.

### Important considerations

In all cases, ensure the number of attached local storage media is [compatible with the instance types][local-ssd].

[local-ssd]: https://cloud.google.com/compute/docs/disks/local-ssd#choose_number_local_ssds

To disable these options, set the local number of raw block devices to 0.

## Minimum CPU Platform

GKE machine types feature different CPU processors generations. Newer CPUs include advanced capabilities like AVX2 and AVX-512, which can boost performance for specific workloads. Performance characteristics such as clock speed and memory access times also vary between platforms.

Each machine series supports specific CPU platforms. For example, N2 machine types can run on either Ice Lake or Cascade Lake CPUs. Your choice of minimum CPU platform depends on the [availability][minCpuPlatform] of machine family, series, region, and zones.

[minCpuPlatform]: https://cloud.google.com/compute/docs/cpu-platforms

To use this feature you must select a specific machine type using either [`binPackingNodeTypeRegexp`](./index.md#bin-packing) or the annotations `node.elotl.co/instance-family-inclusions` or `node.elotl.co/instance-type-regexp` for [bin-selected nodes](./index.md#bin-selection). If any of these settings is missing, Luna will ignore the minCpuPlatform configuration.

Configure minimum CPU platform for nodes with the `gcp.minCpuPlatform` option. For example, to use the AMD Milan processors with N2D instances:

```
--set binPackingNodeTypeRegexp="^n2d-.*$"
--set gcp.minCpuPlatform="AMD Milan"
```

For bin-selected nodes to override the default minCpuPlatform, add the annotation `node.elotl.co/gcp.minCpuPlatform` to the pod:

```
annotations:
  node.elotl.co/gcp.minCpuPlatform: "AMD Milan"
  node.elotl.co/instance-family-inclusions: n2d
```

## Node Service Account

By default, Node VMs access the google cloud platform using the default service account.  The option gcp.nodeServiceAccount can be set to the email address of an alternative service account to be used by the Luna-allocated Node VMs.

For example, if you would like to set an alternative google cloud platform service account to be used by the Luna-allocated Node VMs, do this:

    --set gcp.nodeServiceAccount=myemail@myproject.iam.gserviceaccount.com

One reason to set gcp.nodeServiceAccount is to specify an account that includes the role `artifactregistry.reader`, so that workloads
running on nodes managed by Luna can access the GCP Artifact Registry.  Note that the service account Luna creates for its use (typically
CLUSTER_NAME-elotl@PROJECT_ID.iam.gserviceaccount.com) includes that role and can be used as the argument to gcp.nodeServiceAccount.
And if [Image Streaming][image-streaming] is enabled on the cluster, GCP uses a multi-level caching system to accelerate image fetch from the Artifact
Registry, which can reduce fetch latency after the first use of the image.

[image-streaming]: https://cloud.google.com/kubernetes-engine/docs/how-to/image-streaming

## Network Tags

`gcp.networkTags` specifies the [Network tags](https://cloud.google.com/vpc/docs/add-remove-network-tags) to add to the nodes. `gcp.networkTags` is a list of strings.

    --set gcp.networkTags[0]=tag-value
    --set gcp.networkTags[1]=other-tag-value

Empty by default.

## GCE Instance Metadata

`gcp.gceInstanceMetadata` specifies the metadata to add to the GCE instance backing the Kubernetes node. `gcp.gceInstanceMetadata` is a dictionary.

    --set gcp.gceInstanceMetadata.key1=value1
    --set gcp.gceInstanceMetadata.key2=value2

Empty by default.

## Bin Packing Zone Spread

When gcp.binPackingZoneSpread is true (default is false) on a regional GKE cluster, Luna supports placement of bin packing pods that specify zone spread.  When this feature is enabled, Luna ensures there is a minimum of one bin packing node in each zone as long as there are bin packing pods running, giving kube-scheduler visibility into all zones.

## Bin Packing Zone Affinity

When gcp.binPackingZoneAffinity is true (default is false) on a regional GKE cluster, Luna supports placement of bin packing pods that specify zone affinity.  When this feature is enabled, Luna ensures that scale-up of bin packing nodes can operate in all cluster zones.

## Node Management: auto-upgrade and auto-repair

`gcp.autoUpgrade` and `gcp.autoRepair` define the node management services for the node pools. Both are true by default.

 See the [GKE documentation for NodeManagement][GKE_node_management] for more information.

[GKE_node_management]: https://cloud.google.com/kubernetes-engine/docs/reference/rest/v1/NodeManagement

To disable auto-upgrade and auto-repair pass the following Helm values:

```
--set gcp.autoUpgrade=false
--set gcp.autoRepair=false
```

Note that to disable node auto-upgrade on node pools, the cluster must be configured to use [static version][GKE_static_version] instead of release channels. Otherwise node creation will fail.

[GKE_static_version]: https://cloud.google.com/kubernetes-engine/upgrades?hl=en#automatic_node_upgrades_for_security_and_compatibility

## Shielded Instance Configuration: secure boot and integrity monitoring

`gcp.enableSecureBoot` and `gcp.enableIntegrityMonitoring` configure the options controlling secure boot and integrity monitoring on the node pools. Both are false by default.

See the [GKE documentation for ShieldedInstanceConfig][GKE_shielded_instance_config] for more information.

[GKE_shielded_instance_config]: https://cloud.google.com/kubernetes-engine/docs/reference/rest/v1/ShieldedInstanceConfig

To enable secure boot and integrity monitoring pass the following Helm values:

```
--set gcp.enableSecureBoot=true
--set gcp.enableIntegrityMonitoring=true
```

## Node Version

`gcp.version` specifies the [version of Kubernetes][] to run on the Luna managed nodes. It is empty by default. When the version is not specified each node will be started with the same version of Kubernetes running on the control plane.

[version of Kubernetes]: https://cloud.google.com/kubernetes-engine/versioning#specifying_node_version

To get the list of available versions you can run the following command:

```
gcloud container get-server-config --format="yaml(validNodeVersions)"
```

When the `gcp.version` is not specified, the node will default to using the same version as the control plane. Consequently, if the control plane is updated, any existing node pools running older versions will no longer scale up. Instead, new node pools with the updated version will be created.

Ensure that the `gcp.version` you select is compatible with your cluster. Incompatibility will prevent Luna from successfully provisioning the nodes.

## OAuth Scopes

`gcp.oauthScopes` specifies the set of Google API scopes to be made available on all of the node VMs under the "default" service account. It’s an array of strings. It is empty by default.

The specified scopes will be added to the built-in scopes. Built-in scopes are cluster type dependent. See the Google Kubernetes Engine documentation about [OAuth Scopes][gcloud_oauthscopes] to learn more.

[gcloud_oauthscopes]: https://cloud.google.com/kubernetes-engine/docs/how-to/access-scopes#standard-scopes

For example to allow nodes to mount persistent storage and communicate with gcr.io add the following Helm values:

```
--set gcp.oauthScopes[0]=https://www.googleapis.com/auth/compute
--set gcp.oauthScopes[1]=https://www.googleapis.com/auth/devstorage.read_only
```

If you want to reset the `gcp.oauthScopes` parameter after it has been set, you have a few options:
- Use `--set gcp.oauthScopes=null` during upgrades
- Use `--set-json=[]` during upgrades
- Set the parameter to an empty array in the values file

## Resource Labels

`gcp.resourceLabels` are resource labels added to nodes in the form of key-value pairs. By default, this mapping is empty.

To add a resource label `foo=bar` to your nodes, use the following command:

    --set gcp.resourceLabels.foo=bar

If your label key includes dots, you must escape them using a backslash `\`. For example:

    --set gcp.resourceLabels.my\.label\.example=value

For more detailed information, refer to the Google Cloud documentation on [Labeling Resources].

[Labeling Resources]: https://cloud.google.com/compute/docs/labeling-resources

## Linux Node Config

The `gcp.linuxNodeConfig` object allows you to customize settings for Linux nodes in your Google Kubernetes Engine (GKE) cluster. This includes configuring sysctl options, cgroup modes, hugepages, and transparent hugepage behaviors.

For detailed information, refer to the [Google Cloud reference on LinuxNodeConfig][LinuxNodeConfig].

[LinxNodeConfig]: https://cloud.google.com/kubernetes-engine/docs/reference/rest/v1/LinuxNodeConfig

Available Parameters:

`sysctls`: A map of string key-value pairs representing Linux kernel parameters applied to nodes and all pods running on them. For a list of supported parameters, see the [Google Cloud reference on LinuxNodeConfig][LinuxNodeConfig].

`cgroupMode`: A string specifying the cgroup mode. Valid values are `CGROUP_MODE_UNSPECIFIED`, `CGROUP_MODE_V1`, or `CGROUP_MODE_V2`. If omitted, it defaults to `CGROUP_MODE_UNSPECIFIED`.

`hugepagesConfig`: A map of strings to integers for configuring hugepages. Supported keys are `hugepageSize2m` and/or `hugepageSize1g`. Note that `hugepageSize1g` is supported only on machine types with substantial memory.

`transparentHugepageEnabled`: A string controlling transparent hugepage enablement. Valid values are `TRANSPARENT_HUGEPAGE_ENABLED_UNSPECIFIED`, `TRANSPARENT_HUGEPAGE_ENABLED_ALWAYS`, `TRANSPARENT_HUGEPAGE_ENABLED_MADVISE`, or `TRANSPARENT_HUGEPAGE_ENABLED_NEVER`. If omitted, it defaults to `TRANSPARENT_HUGEPAGE_ENABLED_UNSPECIFIED`.

`transparentHugepageDefrag`: A string controlling transparent hugepage defragmentation. Valid values are `TRANSPARENT_HUGEPAGE_DEFRAG_UNSPECIFIED`, `TRANSPARENT_HUGEPAGE_DEFRAG_ALWAYS`, `TRANSPARENT_HUGEPAGE_DEFRAG_DEFER`, `TRANSPARENT_HUGEPAGE_DEFRAG_DEFER_WITH_MADVISE`, `TRANSPARENT_HUGEPAGE_DEFRAG_MADVISE`, or `TRANSPARENT_HUGEPAGE_DEFRAG_NEVER`. If omitted, it defaults to `TRANSPARENT_HUGEPAGE_DEFRAG_UNSPECIFIED`.

Example:

```yaml
gcp:
    linuxNodeConfig:
        cgroupMode: CGROUP_MODE_V2
        sysctls:
            vm.swappiness: "10"
        hugepages:
            hugepageSize2m: 100
            hugepageSize1g: 1
        transparentHugepageEnabled: TRANSPARENT_HUGEPAGE_ENABLED_ALWAYS
        transparentHugepageDefrag: TRANSPARENT_HUGEPAGE_DEFRAG_ALWAYS
```
