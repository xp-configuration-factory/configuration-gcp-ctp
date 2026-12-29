package main

import (
	"regexp"
	"strings"

	"k8s.io/utils/ptr"

	gcpv1alpha1 "dev.upbound.io/models/io/upbound/platform/gcp/v1alpha1"
)

// parameters are the XR's spec.parameters, defaulted.
type parameters struct {
	id                 string
	location           string // a region
	project            string
	providerConfigName string // of the GCP resources

	// managementPolicies are for the Network and the GKE only.
	managementPolicies []string

	kubernetesVersion string
	nodeCount         int
	machineType       *string

	uxpVersion string
	backup     backupParameters
	license    *secretRef // nil: no license is asked for
	vpa        autoscalingParameters
	knative    feature
	k8gb       k8gbParameters
	argoCD     argoCDParameters
}

// feature is an add-on. The status reports one that is mentioned, also when it
// is off.
type feature struct{ mentioned, enabled bool }

// autoscalingParameters are the autoscaling of UXP's providers. The bounds are
// quantities by resource name, "cpu" and "memory", without those that aren't set.
type autoscalingParameters struct {
	feature
	minAllowed, maxAllowed map[string]any
}

type backupParameters struct {
	enabled  bool
	location string
	// bucket is location when that is the name of a bucket. Otherwise it is the
	// bucket that is there already, which newInput reads, or empty.
	bucket string
	// retain keeps the bucket when the XR is deleted.
	retain   bool
	schedule string

	// Both are empty when nothing is to be restored.
	restoreBucket, restoreName string
}

type k8gbParameters struct {
	feature
	dnsZone, parentZone string
	// geoTag is unique per control plane.
	geoTag string
}

type argoCDParameters struct {
	enabled       bool
	hostname, url string
}

// secretRef names a Secret of the management cluster.
type secretRef struct{ name, namespace string }

// located reports whether location is the name of a bucket. The XRD doesn't ask for
// one.
func (b backupParameters) located() bool { return bucketName(b.location) != "" }

// restores reports whether the control plane starts from an earlier backup.
func (b backupParameters) restores() bool {
	return b.enabled && b.restoreBucket != "" && b.restoreName != ""
}

// foreignSource is the bucket to restore from when it isn't the control plane's
// own, or empty.
func (b backupParameters) foreignSource() string {
	if !b.restores() || b.restoreBucket == b.bucket {
		return ""
	}
	return b.restoreBucket
}

func parseParameters(in *gcpv1alpha1.ControlPlaneSpecParameters) *parameters {
	nodes := ptr.Deref(in.Nodes, gcpv1alpha1.ControlPlaneSpecParametersNodes{})
	p := &parameters{
		id:                 ptr.Deref(in.ID, ""),
		location:           ptr.Deref(in.Location, ""),
		project:            ptr.Deref(in.Project, ""),
		providerConfigName: ptr.Deref(in.ProviderConfigName, "default"),
		managementPolicies: []string{"*"},
		kubernetesVersion:  string(ptr.Deref(in.Version, "1.34")),
		nodeCount:          ptr.Deref(nodes.Count, 2),
		machineType:        nodes.MachineType,
		uxpVersion:         ptr.Deref(ptr.Deref(in.Uxp, gcpv1alpha1.ControlPlaneSpecParametersUxp{}).Version, "2.2.1-up.1"),
	}
	if in.ManagementPolicies != nil {
		p.managementPolicies = nil
		for _, policy := range *in.ManagementPolicies {
			p.managementPolicies = append(p.managementPolicies, string(policy))
		}
	}

	b := ptr.Deref(in.Backup, gcpv1alpha1.ControlPlaneSpecParametersBackup{})
	p.backup = backupParameters{
		enabled:  isYes(b.Enabled),
		location: ptr.Deref(b.Location, ""),
		bucket:   bucketName(ptr.Deref(b.Location, "")),
		retain:   ptr.Deref(b.RetainOnDelete, "yes") != "no",
		schedule: ptr.Deref(b.Schedule, ""),
	}
	if from := b.InstallFrom; from != nil {
		p.backup.restoreBucket = bucketName(ptr.Deref(from.Location, ""))
		p.backup.restoreName = ptr.Deref(from.Name, "")
	}

	if in.License != nil && in.License.SecretRef != nil {
		p.license = &secretRef{
			name:      ptr.Deref(in.License.SecretRef.Name, ""),
			namespace: ptr.Deref(in.License.SecretRef.Namespace, defaultNamespace),
		}
	}
	if v := in.ProviderVerticalPodAutoscaling; isSet(v) {
		p.vpa = autoscalingParameters{
			feature:    feature{mentioned: true, enabled: isYes(v.Enabled)},
			minAllowed: quantities(v.MinCPU, v.MinMemory),
			maxAllowed: quantities(v.MaxCPU, v.MaxMemory),
		}
	}
	if k := in.Knative; isSet(k) {
		p.knative = feature{mentioned: true, enabled: isYes(k.Enabled)}
	}
	if k := in.K8Gb; isSet(k) {
		p.k8gb = k8gbParameters{
			feature:    feature{mentioned: true, enabled: isYes(k.Enabled)},
			dnsZone:    ptr.Deref(k.DNSZone, ""),
			parentZone: ptr.Deref(k.ParentZone, ""),
			geoTag:     k8gbGeoTag(ptr.Deref(k.ClusterGeoTag, ""), p.location, p.id),
		}
	}
	if a := in.Argocd; a != nil {
		p.argoCD = argoCDParameters{enabled: isYes(a.Enabled), hostname: ptr.Deref(a.Hostname, ""), url: ptr.Deref(a.URL, "")}
	}
	return p
}

// isSet reports whether an object has any field: an empty one says nothing.
func isSet[T comparable](v *T) bool {
	var empty T
	return v != nil && *v != empty
}

func isYes[T ~string](v *T) bool { return v != nil && *v == "yes" }

func yesOrNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// quantities are the ones that are set, by resource name.
func quantities(cpu, memory *string) map[string]any {
	out := map[string]any{}
	if q := ptr.Deref(cpu, ""); q != "" {
		out["cpu"] = q
	}
	if q := ptr.Deref(memory, ""); q != "" {
		out["memory"] = q
	}
	return out
}

var gcsBucket = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,61}[a-z0-9]$`)

// bucketName is a backup location when that is the name of a GCS bucket, or
// empty.
func bucketName(location string) string {
	if gcsBucket.MatchString(location) {
		return location
	}
	return ""
}

// k8gbGeoTag defaults to the location and the id: the location alone would be
// the same for two control planes in it.
func k8gbGeoTag(explicit, location, id string) string {
	if explicit != "" {
		return explicit
	}
	return strings.Join([]string{"gcp", location, id}, "-")
}

const (
	backupAccountSuffix = "-backup"
	accountIDLimit      = 30 // set by Google
)

var notInAccountID = regexp.MustCompile(`[^a-z0-9-]`)

// backupAccountID is the id of the Google service account that writes the
// backups, made from spec.parameters.id. Google wants 6 to 30 lowercase letters,
// digits and hyphens that begin with a letter.
//
// The account is known by this id only. Another one for the same control plane
// is another account, without access to the backups that are there.
func (p *parameters) backupAccountID() string {
	id := strings.Trim(notInAccountID.ReplaceAllString(strings.ToLower(p.id), "-"), "-")
	if id == "" || id[0] < 'a' || id[0] > 'z' {
		id = "g" + id
	}
	id = id[:min(len(id), accountIDLimit-len(backupAccountSuffix))]
	return strings.TrimRight(id, "-") + backupAccountSuffix
}

// backupAccountEmail is the address that Google gives the service account.
func (p *parameters) backupAccountEmail() string {
	return p.backupAccountID() + "@" + p.project + ".iam.gserviceaccount.com"
}

// needsGateway reports whether an add-on that needs Envoy Gateway is on.
func (p *parameters) needsGateway() bool { return p.k8gb.enabled || p.argoCD.enabled }
