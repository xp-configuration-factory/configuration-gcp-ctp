# Install examples

These manifests configure the GCP provider on the upper (management) cluster
where the `configuration-gcp-ctp` package is installed. Apply `namespace.yaml`
first, then one of the three credential flavors, before applying a
`ControlPlane` XR. The commands below run in this directory.

```bash
kubectl apply -f namespace.yaml   # namespace: platform
```

| File                              | Source                  | When to use                                                                 |
| --------------------------------- | ----------------------- | --------------------------------------------------------------------------- |
| `gcp-providerconfig-secret.yaml`    | `Secret`              | Quickest to set up. Long-lived service-account key. Local dev / KIND.       |
| `gcp-providerconfig-upbound.yaml`   | `Upbound` (OIDC)      | **Recommended** for Upbound Cloud Spaces control planes — federated, keyless. |
| `gcp-providerconfig-oidc.yaml`      | `InjectedIdentity`    | Self-hosted UXP on a GKE management cluster with Workload Identity wired.    |

All three install a namespaced `ProviderConfig` named `default` in the
`platform` namespace, so apply only one of them. The name is the default of
`spec.parameters.providerConfigName` on the `ControlPlane` XR; override that to
use a different name. The namespace has to be the one of the XR: the composed
managed resources are created there and look up the `ProviderConfig` in it. The
XRs in `examples/controlplane/` use `platform` too.

In every flavor, replace the `spec.projectID` of the manifest with your GCP
project. It has to be the same project as `spec.parameters.project` on the XR:
the network and the cluster are created in the project of the `ProviderConfig`.

## Secret-based setup

```bash
cp gcp-credentials.yaml.example gcp-credentials.yaml
# edit gcp-credentials.yaml with your service account key JSON
kubectl apply -f gcp-credentials.yaml
# edit gcp-providerconfig-secret.yaml with your projectID
kubectl apply -f gcp-providerconfig-secret.yaml
```

This creates the Secret `gcp-creds` in `platform`. It has to be in the namespace
of the `ProviderConfig`, which reads its Secret from there. Don't commit
`gcp-credentials.yaml`: it holds the key, and git doesn't ignore it.

## Upbound federated OIDC setup

One-time GCP-side setup (per Upbound organization):

1. Create a Workload Identity Pool + OIDC Provider whose issuer is
   `https://proidc.upbound.io`. Limit it to your Upbound organization with an
   attribute condition.
2. Create (or reuse) a Google ServiceAccount and grant it the project roles it
   needs (see "Required GCP permissions" below).
3. Grant the federated principal `roles/iam.workloadIdentityUser` on that
   Google ServiceAccount.

[Upbound's provider authentication docs][upbound-oidc] show these steps in
detail. Then edit `gcp-providerconfig-upbound.yaml`: set `spec.projectID`, and
replace `spec.credentials` with the block below. With the source `Upbound` the
provider needs `upbound.federation` and doesn't read the
`impersonateServiceAccount` that the manifest has.

```yaml
credentials:
  source: Upbound
  upbound:
    federation:
      providerID: projects/<project-number>/locations/global/workloadIdentityPools/<pool>/providers/<provider>
      serviceAccount: <service-account>@<project-id>.iam.gserviceaccount.com
```

```bash
kubectl apply -f gcp-providerconfig-upbound.yaml
```

[upbound-oidc]: https://docs.upbound.io/manuals/packages/providers/authentication/#gcp-upbound-oidc

## InjectedIdentity (GKE Workload Identity) setup

Used for self-hosted UXP on a GKE management cluster. See the comments in
`gcp-providerconfig-oidc.yaml` — you must pre-wire Workload Identity for the
provider pods on the upper cluster yourself. Then set `spec.projectID` and apply
the manifest.

## Required GCP permissions

The principal that authenticates the providers needs these roles on the project.
`roles/editor` alone is never enough, also without a backup: every
`ControlPlane` gives its nodes' Google ServiceAccount a role on the project.

| Operation | When | Role required |
| --- | --- | --- |
| Create the Network, Subnetwork, GKE Cluster and NodePool, and the nodes' ServiceAccount with a key | always | `roles/editor` |
| Grant the nodes' ServiceAccount `roles/container.admin` on the project | always | `roles/resourcemanager.projectIamAdmin` |
| Reserve the IP address of k8gb | `k8gb.enabled: "yes"` | `roles/editor` |
| Create the GCS Bucket and the backup's ServiceAccount | `backup.enabled: "yes"` | `roles/editor` |
| Let UXP's controller act as the backup's ServiceAccount (Workload Identity) | `backup.enabled: "yes"` | `roles/iam.serviceAccountAdmin` |
| Grant the backup's ServiceAccount access to the bucket | `backup.enabled: "yes"` | `roles/editor` for a bucket in the project that has its default access, otherwise `roles/storage.admin` on the bucket |
| Grant it read access to the bucket in `backup.installFrom.location` | `backup.installFrom` names another bucket | the same, for that bucket |

The simplest setup grants `roles/owner` on the project, which covers all of
these for buckets in the project that have their default access.

## Note on the GKE cluster's own Workload Identity

This configuration *creates* GKE clusters with
`workloadIdentityConfig.workloadPool: <project>.svc.id.goog` and node pools
running `workloadMetadataConfig.mode: GKE_METADATA`. With
`backup.enabled: "yes"` it also wires a Google ServiceAccount + IAM bindings for
the UXP controller on the new cluster, which writes the backups (see
`functions/ctp/backupaccess.go`). That is independent of the ProviderConfig
manifests in this directory, which authenticate the *upper* cluster's provider
pods to GCP.
