package main

import (
	"cmp"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/crossplane/crossplane-runtime/v2/pkg/fieldpath"
	"github.com/crossplane/function-sdk-go/errors"
	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/request"
	"github.com/crossplane/function-sdk-go/resource"

	gcpv1alpha1 "dev.upbound.io/models/io/upbound/platform/gcp/v1alpha1"
)

const defaultNamespace = "default"

// lookupControlPlanes is the name of the lookup for the ControlPlanes of the
// management cluster.
const lookupControlPlanes = "allControlPlanes"

// input is everything a run needs, read once from the request and never
// changed.
type input struct {
	*parameters

	namespace string // the XR's
	created   string // the XR's creationTimestamp, empty while it has none
	observed  map[resource.Name]resource.ObservedComposed

	deployed map[resource.Name]bool // the Releases whose chart is deployed
	ready    map[resource.Name]bool // the resources with the condition Ready

	// runningMachineType is what the GKE reports, empty until it does.
	runningMachineType string
	// createdAccountEmail is what the service account of the backups reports,
	// empty until it does.
	createdAccountEmail string

	// reportedBucket is the bucket that the provider reports for backup-bucket, empty
	// until it has found or created one. The external name can be another already.
	reportedBucket string
	// roleBucket is the bucket that backup-bucket-role is for, empty until that is
	// there.
	roleBucket string
	// sourceRoleBucket is the bucket that the provider reports for backup-source-role,
	// empty until it has created that. The spec can name another already.
	sourceRoleBucket string

	// restorable is true once UXP's controller can read the backup to restore.
	restorable bool
	// restored is true once there is a Restore, whatever became of it.
	restored bool

	// Knative Serving can be installed once cert-manager and the operator, which
	// bring its CRDs, are deployed.
	knativeInstallable bool
	knativeServes      bool

	// licenseHolder is the other ControlPlane that has the requested license, as
	// namespace/name, or empty.
	licenseHolder string
	// installedLicense is the Secret to install the license from, or nil.
	installedLicense *secretRef
	// licensed is false while a requested license isn't applied: the features
	// that need one wait for it.
	licensed bool

	k8gbPeerGeoTags string // comma-separated
	// k8gbAddress is the reserved IP address of k8gb's CoreDNS, empty until it is
	// reserved. It stays while a load balancer has it, also when k8gb-address
	// doesn't report it, which is what k8gbAddressReported says.
	k8gbAddress         string
	k8gbAddressReported bool
	coreDNSEndpoint     string

	lookups map[string]*fnv1.ResourceSelector
}

func newInput(req *fnv1.RunFunctionRequest) (*input, error) {
	oxr, err := request.GetObservedCompositeResource(req)
	if err != nil {
		return nil, errors.Wrap(err, "cannot get observed composite resource")
	}
	p, err := readParameters(oxr)
	if err != nil {
		return nil, err
	}
	observed, err := request.GetObservedComposedResources(req)
	if err != nil {
		return nil, errors.Wrap(err, "cannot get observed composed resources")
	}
	required, err := request.GetRequiredResources(req)
	if err != nil {
		return nil, errors.Wrap(err, "cannot get required resources")
	}

	in := &input{
		parameters: p,
		namespace:  cmp.Or(oxr.Resource.GetNamespace(), defaultNamespace),
		created:    stringAt(oxr.Resource.Object, "metadata.creationTimestamp"),
		observed:   observed,
		deployed:   map[resource.Name]bool{},
		ready:      map[resource.Name]bool{},
	}
	for name, o := range observed {
		in.deployed[name] = in.observedString(name, "status.atProvider.state") == "deployed"
		in.ready[name] = hasTrueCondition(o.Resource.Object, "status.conditions", "Ready")
	}
	in.runningMachineType = in.observedString(keyCluster, "status.gke.nodePool.instanceType")
	in.createdAccountEmail = in.observedString(keyBackupIdentity, "status.atProvider.email")
	in.knativeInstallable = in.deployed[keyCertManagerRelease] && in.deployed[keyKnativeOperatorRelease]
	in.knativeServes = in.knativeInstallable && in.exists(keyKnativeServing) &&
		hasTrueCondition(observed[keyKnativeServing].Resource.Object, "status.atProvider.manifest.status.conditions", "Ready")

	if p.license != nil || p.k8gb.enabled {
		// Every ControlPlane in every namespace. The empty set of labels is
		// explicit: a selector without any criterion is invalid.
		in.lookups = map[string]*fnv1.ResourceSelector{lookupControlPlanes: {
			ApiVersion: oxr.Resource.GetAPIVersion(),
			Kind:       oxr.Resource.GetKind(),
			Match:      &fnv1.ResourceSelector_MatchLabels{MatchLabels: &fnv1.MatchLabels{}},
		}}
	}
	var controlPlanes []*unstructured.Unstructured
	for _, r := range required[lookupControlPlanes] {
		controlPlanes = append(controlPlanes, r.Resource)
	}
	in.readLicense(&oxr.Resource.Unstructured, controlPlanes)
	in.readK8gb(controlPlanes)
	in.readBucket()
	in.readRestore()
	return in, nil
}

// readBucket reads which bucket backup-bucket is for and which one UXP has access
// to, and finds the bucket of a backup that no longer has a location. What is there
// of the backup stays, and needs its name.
func (in *input) readBucket() {
	// The id is the name, or <project>/<name>, which is what the provider asks for.
	id := in.observedString(keyBackupBucket, "status.atProvider.id")
	in.reportedBucket = id[strings.LastIndex(id, "/")+1:]
	in.roleBucket = in.observedString(keyBackupBucketRole, "spec.forProvider.bucket")
	in.sourceRoleBucket = in.reportedRoleBucket(keyBackupSourceRole)
	if in.backup.located() {
		return
	}
	in.backup.bucket = cmp.Or(
		in.reportedBucket,
		in.observedString(keyBackupBucket, "metadata.annotations["+externalNameAnnotation+"]"),
		in.observedString(keyBackupBucket, "metadata.name"),
		in.observedString(keyBackupConfig, "spec.forProvider.manifest.spec.objectStorage.bucket"),
		in.roleBucket,
		// Earlier versions composed a reference, which the provider resolves.
		in.observedString(keyBackupBucketRole, "spec.forProvider.bucketRef.name"),
	)
}

// reportedRoleBucket is the bucket that the provider reports for a role, as
// b/<name>. It is empty while there is no such role.
func (in *input) reportedRoleBucket(role resource.Name) string {
	return strings.TrimPrefix(in.observedString(role, "status.atProvider.bucket"), "b/")
}

// readRestore reads how far the restore of backup.installFrom is. It comes after
// readLicense, as UXP restores only with a license, and after readBucket, as the
// backup can be in the control plane's own bucket.
func (in *input) readRestore() {
	if !in.backup.restores() {
		return
	}
	in.restorable = in.deployed[keyUXPRelease] && in.licensed &&
		in.observedString(keyUXPRelease, uxpAccountPath) == in.backupAccountEmail()
	for _, key := range restoreNeeds(in) {
		in.restorable = in.restorable && in.ready[key] && in.observedString(key, "metadata.deletionTimestamp") == ""
	}
	// Either can be ready for the bucket of an earlier location. What the providers
	// report tells, not the spec, which is ahead of them after a change.
	role, config := restoreAccess(in)
	in.restorable = in.restorable && in.reportedRoleBucket(role) == in.backup.restoreBucket &&
		in.observedString(config, "status.atProvider.manifest.spec.objectStorage.bucket") == in.backup.restoreBucket

	// The Object loses the manifest when the Restore is deleted in the cluster. Then
	// its policies tell: they have no Create once there was one.
	in.restored = in.forbids(keyBackupRestore, "Create") || in.observedObject(keyBackupRestore, "status.atProvider.manifest") != nil
}

func readParameters(oxr *resource.Composite) (*parameters, error) {
	var xr struct {
		Spec struct {
			Parameters gcpv1alpha1.ControlPlaneSpecParameters `json:"parameters"`
		} `json:"spec"`
	}
	if err := convertViaJSON(&xr, oxr.Resource); err != nil {
		return nil, errors.Wrap(err, "cannot convert composite resource")
	}
	return parseParameters(&xr.Spec.Parameters), nil
}

func (in *input) exists(name resource.Name) bool {
	_, ok := in.observed[name]
	return ok
}

// observedString is empty when the resource or the field isn't there.
func (in *input) observedString(name resource.Name, path string) string {
	if !in.exists(name) {
		return ""
	}
	return stringAt(in.observed[name].Resource.Object, path)
}

// observedStrings is nil when the resource or the list isn't there.
func (in *input) observedStrings(name resource.Name, path string) []string {
	if !in.exists(name) {
		return nil
	}
	list, _ := fieldpath.Pave(in.observed[name].Resource.Object).GetStringArray(path)
	return list
}

// forbids reports whether the management policies of an observed resource leave out
// this action. Without any the provider may do everything.
func (in *input) forbids(name resource.Name, action string) bool {
	policies := in.observedStrings(name, "spec.managementPolicies")
	return len(policies) > 0 && !slices.Contains(policies, action) && !slices.Contains(policies, "*")
}

// observedObject is nil when the resource or the field isn't there.
func (in *input) observedObject(name resource.Name, path string) map[string]any {
	if !in.exists(name) {
		return nil
	}
	v, _ := fieldpath.Pave(in.observed[name].Resource.Object).GetValue(path)
	m, _ := v.(map[string]any)
	return m
}

// stringAt is empty when the field isn't there.
func stringAt(object map[string]any, path string) string {
	s, _ := fieldpath.Pave(object).GetString(path)
	return s
}

func hasTrueCondition(object map[string]any, path, conditionType string) bool {
	v, _ := fieldpath.Pave(object).GetValue(path)
	conditions, _ := v.([]any)
	for _, c := range conditions {
		if m, _ := c.(map[string]any); m["type"] == conditionType && m["status"] == "True" {
			return true
		}
	}
	return false
}
