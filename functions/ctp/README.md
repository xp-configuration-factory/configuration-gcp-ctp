# ctp

The composition function of `ControlPlane`, the first step of `apis/ctp/composition.yaml`. It builds the resources of the control
plane and the XR's status.

## Where things are

| File | What it does |
|---|---|
| `fn.go` | reads the request, composes, writes the response; the only file that knows the response |
| `input.go`, `params.go` | everything a run needs, read once: the parameters and what the observed resources report |
| `compose.go` | the components, and how they are run |
| `names.go` | composition resource name, kind and `metadata.name` of every resource |
| `models.go` | what the components share: a Helm release, an object in the cluster, the ProviderConfigs |
| `network.go`, `cluster.go`, `uxp.go`, `certmanager.go` | what every control plane has |
| `backup.go`, `backupaccess.go`, `restore.go`, `license.go`, `licenseguard.go`, `podautoscaler.go`, `knative.go`, `runtimeconfig.go` | the options of UXP |
| `envoygateway.go`, `k8gb.go`, `argocd.go` | the add-ons that serve traffic, and what they share |
| `usages.go` | the order of deletion |
| `charts.go` | the versions of the Helm charts |
| `status.go` | the XR's status |

A component depends only on the input, never on another component, so the order they are listed in doesn't matter.

## Changing it

- A new resource needs an entry in `names.go`. Another composition resource name or `metadata.name` for an existing one deletes
  the live resource and creates a new one.
- A resource that waits for something goes through `gate` (`compose.go`), which holds back only its first creation. One that is
  there stays when the gate closes again, because Crossplane deletes what the function leaves out. What it needs from a status
  that is gone, it takes from its own observed spec. Only the user's switch removes it.
- An `Object` that patches what a Helm release installed is `patched` (`models.go`): without `Delete` in its policies, or it would
  delete that when it goes.
- The provider can't change the bucket of a `BucketIAMMember`, nor the one of a `Bucket`. When `backup.location` changes,
  `backup-bucket-role` and `backup-bucket` are left out, so that Crossplane deletes them, and then composed again for the new
  bucket (`backupaccess.go`, `backup.go`).
- A change of `backup.location` never deletes the old bucket, which has backups, also not with `retainOnDelete: "no"`:
  `backup-bucket` is left out only once it has no `Delete` in its policies. From then on nothing manages the old bucket.
- A restore overwrites what is in the cluster, so it happens once. The `Object` of the `Restore` may create it, and only observes
  once there was one (`restore.go`).
- The id of the backup's Google service account (`backupAccountID` in `params.go`) has to stay the same for the same
  `spec.parameters.id`. Another id is another account, and the backups lose their access.
- `status.controlplane.license` is also an input: the other `ControlPlane`s read it to decide whose license a Secret is.
- Nothing may change from one run to the next while nothing else does. Crossplane runs the function again when a composed resource
  changes, so a timestamp would keep it running for ever.

## Testing

`up project build` in the root of the project writes the Go models that the function imports. Then:

```bash
go test ./...                      # here
up test run "tests/test-*"         # in the root: the rendered composition
```
