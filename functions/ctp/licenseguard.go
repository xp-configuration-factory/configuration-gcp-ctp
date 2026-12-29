package main

import (
	"cmp"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/crossplane/crossplane-runtime/v2/pkg/fieldpath"
)

// readLicense decides which license is installed. A license must not be used by
// two control planes: of several ControlPlanes that name one Secret, one gets
// it.
func (in *input) readLicense(xr *unstructured.Unstructured, controlPlanes []*unstructured.Unstructured) {
	in.licensed = in.license == nil || in.ready[keyLicense]
	if in.license == nil {
		return
	}
	in.installedLicense = in.license
	if in.licenseHolder = licenseHolder(xr, *in.license, controlPlanes); in.licenseHolder != "" {
		// A license that is installed already stays, from the Secret it was
		// installed from. Only a new claim is withheld.
		in.installedLicense = in.observedLicense()
	}
}

// observedLicense is the Secret that the installed license was copied from, or
// nil.
func (in *input) observedLicense() *secretRef {
	if !in.exists(keyLicenseSecret) {
		return nil
	}
	v, _ := fieldpath.Pave(in.observed[keyLicenseSecret].Resource.Object).GetValue("spec.references")
	references, _ := v.([]any)
	for _, r := range references {
		reference, _ := r.(map[string]any)
		if ref := secretRefAt(reference, "patchesFrom"); ref.name != "" {
			return &ref
		}
	}
	return nil
}

func secretRefAt(object map[string]any, path string) secretRef {
	namespace, err := fieldpath.Pave(object).GetString(path + ".namespace")
	if err != nil {
		namespace = defaultNamespace
	}
	return secretRef{name: stringAt(object, path+".name"), namespace: namespace}
}

// licenseHolder is the namespace/name of the other ControlPlane that owns the
// license Secret this XR asks for, or empty if this XR owns it.
//
// A ControlPlane that holds the license, which its status says, goes before any
// that doesn't, so a tie within one second or a reset creationTimestamp never
// hands a held license to a second one. Otherwise the oldest that asks for it
// owns it. A ControlPlane that is being deleted holds nothing, so a replacement
// doesn't have to wait until it is gone.
func licenseHolder(xr *unstructured.Unstructured, license secretRef, controlPlanes []*unstructured.Unstructured) string {
	first := licenseClaimOf(xr, license)
	for _, c := range controlPlanes {
		if c.GetNamespace() == xr.GetNamespace() && c.GetName() == xr.GetName() {
			continue
		}
		if stringAt(c.Object, "metadata.deletionTimestamp") != "" {
			continue
		}
		claim := licenseClaimOf(c, license)
		if (claim.requests || claim.holds) && claim.compare(first) < 0 {
			first = claim
		}
	}
	if first.namespace == xr.GetNamespace() && first.name == xr.GetName() {
		return ""
	}
	return first.namespace + "/" + first.name
}

// A licenseClaim is what decides whose license a Secret is.
type licenseClaim struct {
	requests, holds bool
	created         string
	namespace, name string
}

func licenseClaimOf(c *unstructured.Unstructured, license secretRef) licenseClaim {
	names := func(path string) bool {
		ref := secretRefAt(c.Object, path)
		return ref.name != "" && ref == license
	}
	return licenseClaim{
		requests: names("spec.parameters.license.secretRef"),
		// The Secret its installed license comes from, see statusOf.
		holds:     names("status.controlplane.license.secretRef"),
		created:   stringAt(c.Object, "metadata.creationTimestamp"),
		namespace: c.GetNamespace(),
		name:      c.GetName(),
	}
}

// compare orders claims: holders first, then the oldest, one without a
// creationTimestamp last, then by namespace and name.
func (c licenseClaim) compare(other licenseClaim) int {
	return cmp.Or(
		falseLast(c.holds, other.holds),
		falseLast(c.created != "", other.created != ""),
		strings.Compare(c.created, other.created),
		strings.Compare(c.namespace, other.namespace),
		strings.Compare(c.name, other.name),
	)
}

func falseLast(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	default:
		return 1
	}
}
