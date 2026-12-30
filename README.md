# configuration-gcp-ctp

Provisions a GKE cluster configured as an Upbound control plane, with UXP
installed, and optionally wires backup (GCS), enterprise license, provider VPA,
Knative, k8gb global failover, and ArgoCD. cert-manager is always installed.

It has one API, `ControlPlane` (`gcp.platform.upbound.io/v1alpha1`), implemented
with a Go composition function ([`functions/ctp`](functions/ctp)). It is the GCP
analog of `configuration-azure-ctp`, from which it was ported.

> **cert-manager** is installed unconditionally on every control plane: Knative
> needs it, and ArgoCD for the certificate of its UI. An **Envoy Gateway**
> (Gateway API) data plane is installed only when k8gb or argocd is enabled; it
> provisions no cloud load balancer until a Gateway exists.

Translation of Azure → GCP concepts:

| Azure                                                       | GCP                                                         |
| ----------------------------------------------------------- | ----------------------------------------------------------- |
| ResourceGroup                                               | *(none — resources are scoped to a project)*                |
| VirtualNetwork + Subnet                                     | compute Network + Subnetwork (VPC-native, secondary ranges) |
| AKS KubernetesCluster + inline defaultNodePool              | GKE container Cluster + separate container NodePool         |
| `location`                                                  | `location` (a region: the GKE cluster is regional)          |
| `vmSize` (Standard_D2s_v3)                                  | `machineType` (e2-standard-2)                               |
| Workload Identity (UserAssignedIdentity + FederatedIdentityCredential + RoleAssignment) | GKE Workload Identity (IAM ServiceAccount + ServiceAccountIAMMember + BucketIAMMember) |
| `azure.workload.identity/client-id` SA anno                 | `iam.gke.io/gcp-service-account` SA anno                    |
| StorageAccount + Container (Blob)                           | GCS Bucket                                                  |
| backup.location `<account>/<container>`                     | backup.location `<bucket>` (single global name)             |
| OIDC issuer URL read from cluster status                    | *(none — workload pool is the deterministic `<project>.svc.id.goog`)* |

## What a ControlPlane composes

* **The network and the GKE cluster**, as the XRs `Network` and `GKE`
  (`gcp.platform.upbound.io/v1alpha1`) of `configuration-gcp-network` and
  `configuration-gcp-gke`. Those own the compute and container resources, the
  nodes' Google ServiceAccount, and the Helm and Kubernetes `ProviderConfig`s
  through which everything else is installed in the cluster.
* **What runs in the cluster**, as Helm `Release`s and provider-kubernetes
  `Object`s.
* **GCP resources of its own**: for a backup the `Bucket`, a `ServiceAccount`, a
  `ServiceAccountIAMMember` and the `BucketIAMMember`s, for k8gb an `Address`.
* **`Usage`s** that order the deletion: what runs in the cluster goes before the
  cluster, and the cluster before the network.

## Key GCP differences from the Azure sibling

* **`project` is a required parameter, and has to be the project of the
  `ProviderConfig`.** GCP has no ResourceGroup; every resource is scoped to a
  project. The Network, Subnetwork, Cluster, NodePool, the nodes' ServiceAccount
  and the reserved address of k8gb are created in the `spec.projectID` of the
  `ProviderConfig`. `spec.parameters.project` is set on the backup's Bucket and
  ServiceAccount and on the IAM role binding of the nodes' ServiceAccount, and it
  names the Workload Identity pool.
* **Workload Identity needs no OIDC-issuer read.** The GKE workload pool is
  deterministic (`<project>.svc.id.goog`), so there is no
  `FederatedIdentityCredential`. The KSA→GSA binding is a
  `ServiceAccountIAMMember` with `roles/iam.workloadIdentityUser`; the GSA gets
  `roles/storage.objectAdmin` on the backup bucket via a `BucketIAMMember`.
* **The workers are in a node pool of their own.** It has `nodes.count` nodes of
  `nodes.machineType` in each zone of the region, and they are preemptible VMs,
  which Google can stop at any time. The cluster also keeps GKE's default node
  pool, with one more node per zone.
* **`deletionProtection: false`** is set on the cluster, so that deleting the
  `ControlPlane` can delete it.
* **`version`** is the minimum version of GKE's control plane, which GKE upgrades
  by itself. The `ControlPlane` accepts 1.32 to 1.35, but what GKE offers varies by
  region and over time. Check before you set it:

  ```bash
  gcloud container get-server-config --region us-central1
  ```

## Installation

Add it as a dependency of an existing project:

```bash
up dependency add xpkg.upbound.io/upbound/configuration-gcp-ctp
```

Or install it directly onto a control plane that runs Crossplane v2.0.3 or later,
with a version from the [releases](https://github.com/upbound/configuration-gcp-ctp/releases):

```yaml
apiVersion: pkg.crossplane.io/v1
kind: Configuration
metadata:
  name: configuration-gcp-ctp
spec:
  package: xpkg.upbound.io/upbound/configuration-gcp-ctp:<version>
```

Its dependencies are installed with it; [`upbound.yaml`](upbound.yaml) lists them
with their versions.

### The ControlPlane is namespaced

The `ControlPlane` XR is **namespaced**, and everything it composes on the
management cluster lives in its namespace, including the connection secrets (GKE
kubeconfig `<id>-gkecluster`, SA key `<id>-sakey`, `<id>-connection`). The GCP
`ProviderConfig` and its credentials Secret have to be there too. Choose an
operator-managed, RBAC-restricted namespace to keep cluster-admin kubeconfigs and
cloud credentials out of `default`, and create it first (Crossplane does not
create it):

```bash
kubectl apply -f examples/install/namespace.yaml   # namespace: platform
```

Applying a `ControlPlane` with no namespace falls back to `default`. Resources
installed on the inner GKE cluster (UXP in `crossplane-system`, cert-manager,
add-ons, etc.) keep their own fixed namespaces regardless of the XR's namespace.

### Upper (management) cluster: configure the GCP provider

The providers authenticate with a GCP `ProviderConfig` that must live in the
**same namespace as the ControlPlane XR** (a namespaced ProviderConfig reads its
Secret from its own namespace, and the composed managed resources resolve the
ProviderConfig by name within their own namespace).
[`examples/install/`](examples/install/README.md) has three flavors, and the steps
for each:

* `gcp-providerconfig-secret.yaml` — service-account key in a Secret (use this
  on local KIND / any cluster without a trusted OIDC issuer).
* `gcp-providerconfig-upbound.yaml` — Upbound's federated OIDC broker (use this
  when the management plane runs on Upbound Cloud Spaces).
* `gcp-providerconfig-oidc.yaml` — `InjectedIdentity` (use this when the
  management plane is self-hosted UXP on GKE with Workload Identity wired).

In each, set `spec.projectID` to the project that `spec.parameters.project` of the
`ControlPlane` names.

For the Secret flavor, create a service account and a key (long-lived, dev-only):

```bash
PROJECT=<your-project-id>
gcloud iam service-accounts create upbound-gcp-ctp \
  --project "$PROJECT" --display-name "Upbound GCP CTP"
gcloud projects add-iam-policy-binding "$PROJECT" \
  --member "serviceAccount:upbound-gcp-ctp@${PROJECT}.iam.gserviceaccount.com" \
  --role roles/owner
gcloud iam service-accounts keys create key.json \
  --iam-account "upbound-gcp-ctp@${PROJECT}.iam.gserviceaccount.com"
```

Copy `examples/install/gcp-credentials.yaml.example` to `gcp-credentials.yaml` and
put the content of `key.json` under `stringData.credentials`. Commit neither
file.

Apply the namespace, then the chosen ProviderConfig (and the credentials secret
if you used the Secret flavor) into that same namespace, then proceed to applying
`ControlPlane` XRs into it.

### Required GCP permissions

The principal that authenticates the providers needs more than `roles/editor`, also
without a backup: every `ControlPlane` grants its nodes' Google ServiceAccount
`roles/container.admin` on the project, which takes
`roles/resourcemanager.projectIamAdmin`. A backup also needs
`roles/iam.serviceAccountAdmin` for the Workload Identity binding, and the right to
change the IAM policy of its buckets. The simplest setup grants `roles/owner`.
[The table in `examples/install/README.md`](examples/install/README.md#required-gcp-permissions)
has the role for each operation.

**Symptom if IAM is insufficient:** the `ProjectIAMMember`, or with a backup the
`ServiceAccountIAMMember` or a `BucketIAMMember`, sits at `Synced=False` with a
permission error. Without the `ProjectIAMMember` nothing can be installed in the
new cluster.

### UXP enterprise license: apply ONLY as a Secret on the management cluster

When `spec.parameters.license.secretRef` is set, the composition copies the
license payload from a Secret on the management (upper) cluster into a Secret
on the newly-created downstream (inner) GKE cluster, then creates a `License`
CR there. Apply the license JSON ONLY as a Kubernetes Secret on the management
cluster.

**Use a separate license key for every downstream control plane.** The
[UXP license management docs](https://docs.upbound.io/manuals/uxp/howtos/license-management/#add-a-license)
state: "You may not re-use licenses across multiple Upbound Crossplane
clusters." Each `ControlPlane` XR creates its own downstream UXP cluster, so
do not point two `ControlPlane` XRs at the same license Secret, and do not
re-use the management cluster's own license. Store one Secret per downstream
control plane on the management cluster, each holding a distinct license:

```bash
kubectl create secret generic uxp-license-<controlplane-name> \
  --from-file=license.json=./license-<controlplane-name>.json \
  -n crossplane-system \
  --dry-run=client -o yaml | kubectl apply -f -
```

Then each `ControlPlane` XR references its own Secret:

```yaml
spec:
  parameters:
    license:
      secretRef:
        name: uxp-license-<controlplane-name>
        namespace: crossplane-system
```

A `ControlPlane` whose license Secret another `ControlPlane` owns reports a
`LicenseConflict` condition and gets no license. A license it already has installed is
kept, from the Secret it was installed from, until the conflict is resolved.

- The condition is in `status.controlplane.conditions`, not `status.conditions`. Its
  message names the owner as `namespace/name`.
- The owner is the `ControlPlane` holding the license, recorded in
  `status.controlplane.license`. Among several holders, or with none, the oldest by
  `metadata.creationTimestamp` owns it, with `namespace/name` breaking ties. A `ControlPlane`
  being deleted holds no claim.
- Two `ControlPlane`s created or re-pointed at the same moment can both install the
  license before either records its claim. The one that does not own the Secret then
  reports `LicenseConflict` and keeps its license.
- Recreating XRs without their status (e.g. a restore that skips status) resets
  `creationTimestamp` and drops the holder claim, so another sharer can install it too.
- To resolve it, point the `ControlPlane` reporting the conflict at its own Secret.
- Only references to the same Secret are detected: two Secrets holding the same license
  JSON are not, and neither are AWS or Azure `ControlPlane`s on the same management
  cluster, since only `gcp.platform.upbound.io` `ControlPlane`s are compared.
- `ControlPlane`s are compared across all namespaces, so the message can name one in
  another namespace, and k8gb peers on the same `dnsZone` get each other's geo tags
  across namespaces. This assumes a single-tenant management cluster.

**Upgrading with `ControlPlane`s that share a Secret:** earlier releases never ran this
check. Within a reconcile or two after the upgrade, every sharer but the oldest reports
`LicenseConflict` (the oldest may report it for one reconcile until its own claim is
recorded) and keeps its installed license; give each its own Secret and license to
clear it.

Do not run `up uxp license apply` on the management cluster: it also installs the license
there as a `License` CR, re-using it across two UXP clusters.

#### License-validity gating

The license's embedded `restrictions.clusterType` (e.g. `SingleNodeKind` for
dev licenses) is checked on the **downstream cluster** during validation. A
dev license restricted to single-node Kind clusters will fail validation on a
multi-node GKE regardless of `nodes.count`. Inspect the embedded claims:

```bash
kubectl get secret -n crossplane-system uxp-license-<controlplane-name> \
  -o jsonpath='{.data.license\.json}' | base64 -d | python3 -m json.tool
```

Look for `plan` and `restrictions.clusterType`.

## Inner (GKE) cluster: what you get out of the box

When this composition provisions a GKE cluster, the cluster is configured with:

* `workloadIdentityConfig.workloadPool: <project>.svc.id.goog` and a node pool
  running `workloadMetadataConfig.mode: GKE_METADATA` — so a pod there whose KSA
  is annotated with `iam.gke.io/gcp-service-account` impersonates the bound GSA.
* UXP installed in `crossplane-system`. With `spec.parameters.backup.enabled:
  "yes"` its controller already uses Workload Identity to reach the backups: the
  UXP chart annotates its KSA (`functions/ctp/uxp.go`), and
  `functions/ctp/backupaccess.go` composes the GSA with its bindings.

This composition deliberately does **not** install GCP providers or a generic
GCP `ProviderConfig` inside the inner cluster: a control plane created with
this package may manage resources in GCP, AWS, Azure, on-prem, or any mix.
Everything needed to wire Workload Identity for any future provider — the
workload pool, the metadata server, the IAM primitives — is already present.

To wire a follow-on provider's KSA to a GSA on the inner cluster (UXP runs its
providers in `crossplane-system`):

```bash
PROJECT=<project>
gcloud iam service-accounts add-iam-policy-binding \
  <gsa>@${PROJECT}.iam.gserviceaccount.com \
  --role roles/iam.workloadIdentityUser \
  --member "serviceAccount:${PROJECT}.svc.id.goog[crossplane-system/<provider-sa>]"
kubectl annotate sa -n crossplane-system <provider-sa> \
  iam.gke.io/gcp-service-account=<gsa>@${PROJECT}.iam.gserviceaccount.com
```

## Examples

See [`examples/controlplane/`](examples/controlplane):

* `basic.yaml` — minimal GKE control plane with UXP
* `with-backup.yaml` — backup with a schedule, VPA with CPU and memory
  bounds, Knative, license
* `uxp-ctp-1.yaml` — opinionated production-style example
* `with-k8gb.yaml` — k8gb global failover (producer role) enabled
* `with-argocd.yaml` — ArgoCD (GitOps app-of-apps) enabled

In all of them, set `spec.parameters.project` to your GCP project ID.

### Restoring a backup

> **Before upgrading:** earlier versions of this package composed a `Restore` that UXP refuses, so
> `backup.installFrom` did nothing. Now it restores. If a `ControlPlane` that is in use has
> `installFrom` set, **remove it before the upgrade**: otherwise the old backup overwrites what is in
> that control plane.

To change the machine type, or after losing a control plane, provision a new `ControlPlane` that
starts from a backup of the old one:

```yaml
backup:
  enabled: "yes"
  location: new-control-plane-backups
  installFrom:
    location: old-control-plane-backups
    name: my-backup--20260504-040000
```

- **`name`** is the run to restore: the name of its folder in the bucket, which UXP also reports in
  the old control plane
  (`kubectl get backups.admin.uxp.upbound.io <backup> -o jsonpath='{.status.backupDirectory}'`).
  Without the time UXP takes the latest run of that name, which after an earlier restore
  [can be an incomplete one](https://help.upbound.io/articles/3070632783-how-do-i-back-up-and-restore-a-crossplane-v2-control-plane-with-velero).
- **The old control plane**, if it still runs, has to stop reconciling first. Otherwise both manage
  the same cloud resources.
- **UXP** has to be the same version in both control planes, with a license for
  [backup and restore](https://docs.upbound.io/manuals/uxp/howtos/backup-and-restore/).
- **Access to the old bucket.** The new control plane's service account gets
  `roles/storage.objectViewer` on it: it lists and reads the backups, and can't change them (unless
  the bucket is also its own `backup.location`). For that, the principal of the `ProviderConfig` has
  to be allowed to change the bucket's IAM policy, for example with `roles/storage.admin` on the
  bucket. Mind this when the bucket is in another project.
- **It happens once.** The `Restore` is created when UXP has its service account, the access and a
  requested license, and is never changed or replaced afterwards. A restore overwrites what is in the
  control plane, so don't add `installFrom` to one that is in use.
- **The result** is in the new cluster: `kubectl get restores.admin.uxp.upbound.io`. The
  `ControlPlane` becomes Ready when the `Restore` exists, not when it has completed.
- **What it doesn't bring back.** The schedule from `backup.schedule` leaves UXP's own `Backup`,
  `BackupSchedule` and `Restore` objects out of its backups, because they can run again in the middle
  of a later restore. The new control plane gets a schedule only from its own `backup.schedule`. A
  `BackupSchedule` that you made yourself is missing after the restore: apply it again. A `Backup` that
  you made yourself is missing too, but its snapshot stays in the bucket.
- **Other backups can still have these objects**: those from before this exclusion, and those from a
  `Backup` or `BackupSchedule` of your own, unless it has the same list in its `spec`:

  ```yaml
  excludedResources:
    - backups.admin.uxp.upbound.io
    - backupschedules.admin.uxp.upbound.io
    - restores.admin.uxp.upbound.io
  ```

  [UXP 2.2.7-up.2, 2.3.7-up.2 and 2.4.3-up.2](https://docs.upbound.io/reference/release-notes/uxp/)
  and later leave these objects out of every backup, and skip them when restoring an older one.
- **If it fails at first**, that can be Google's IAM: a new role takes
  [typically 2 minutes, potentially 7 or longer](https://cloud.google.com/iam/docs/access-change-propagation)
  to work, and the `Restore` can be there before that. UXP tries again. If the phase stays `Failed`,
  delete the `Restore` in the new cluster and create it again yourself, with the same name and
  `spec`, while `installFrom` is still set. The `ControlPlane` doesn't create a second one.
- **Once it has completed**, remove `installFrom`: that takes the access to the old bucket away and
  leaves the `Restore` as it is.

### k8gb (global failover)

When `k8gb.enabled: "yes"`, the control plane becomes a **producer** in the fleet
GSLB architecture (see the
[design in `configuration-aws-ctp`](https://github.com/upbound/configuration-aws-ctp/blob/main/docs/gslb-dns-architecture.md)):
it installs the k8gb operator and CoreDNS exposed through native GCP external LBs
serving UDP+TCP:53, and surfaces `coreDNSEndpoint`, `nsName`, `glueAddresses` and
`delegationRecord` in `status.controlplane.k8gb` for the parent-side FleetGslb
aggregator. Parameters: `dnsZone` (load-balanced zone) and `parentZone`, both
required, and `clusterGeoTag` (defaults to `gcp-<location>-<id>`). `strategy` has
no effect: this configuration creates no `Gslb` resources. CoreDNS
is served by two backend-service (RBS) passthrough LB Services on one reserved
static IP: the chart's `k8gb-coredns` (UDP:53) and `k8gb-coredns-tcp` (TCP:53). A
single mixed-protocol Service needs GKE >= 1.34.1-gke.2190000 plus extra LB
settings, and the XRD still offers 1.32 and 1.33. No AWS-style LB controller is
needed - GKE provisions the external LBs natively. See
`examples/controlplane/with-k8gb.yaml`.
GSLB is not yet functional end-to-end - nothing writes the NS delegation until
FleetGslb exists.

### ArgoCD

When `argocd.enabled: "yes"`, ArgoCD is installed with a UI exposed via Envoy
Gateway (a Gateway + HTTPRoute on `argocd.hostname`, TLS terminated with a
self-signed cert-manager Certificate) and a root app-of-apps `Application`
pointing at the public git repo `argocd.url`. See
`examples/controlplane/with-argocd.yaml`.

## Testing

The tests are Go programs that `up` runs on your machine, so they need Go, besides
Docker. The composition tests render the composition and check what it composes,
without a cloud or a control plane:

```bash
up project build
up test run tests/test-controlplane
```

They don't show that GCP accepts it. For that there is an end-to-end test, which
provisions a real control plane with a backup bucket, k8gb and ArgoCD, waits until
it is Ready and deletes it. It has no license, so it covers neither Knative nor the
provider VPA, and takes no backup.

```bash
up test run tests/e2etest-controlplane --e2e
```

It creates its own namespace (`platform`) and GCP `ProviderConfig`, which logs in
through Upbound's OIDC identity, so it runs on an Upbound Space. To run it in your
own organization, put your project, workload identity provider, service account and
a bucket name of your own into `tests/e2etest-controlplane/main.go`. The service
account needs the [permissions above](#required-gcp-permissions).

In CI, e2e runs in the merge queue, and before that on a pull request labeled
`run-e2e-tests` once a reviewer approves the run (see `.github/workflows/e2e.yaml`).
