package main

// What the cases share: the XR, the resources that are observed, and short forms for the expectations. A case spells
// out only what it is about.

import "maps"

type (
	obj  = map[string]any
	list = []any
)

type resourceType struct{ apiVersion, kind string }

// ref names a composed resource.
type ref struct {
	resourceType
	name string
}

var (
	controlPlaneType = resourceType{"gcp.platform.upbound.io/v1alpha1", "ControlPlane"}
	networkType      = resourceType{"gcp.platform.upbound.io/v1alpha1", "Network"}
	gkeType          = resourceType{"gcp.platform.upbound.io/v1alpha1", "GKE"}

	releaseType = resourceType{"helm.m.crossplane.io/v1beta1", "Release"}
	objectType  = resourceType{"kubernetes.m.crossplane.io/v1alpha1", "Object"}
	usageType   = resourceType{"protection.crossplane.io/v1beta1", "Usage"}

	addressType              = resourceType{"compute.gcp.m.upbound.io/v1beta1", "Address"}
	bucketType               = resourceType{"storage.gcp.m.upbound.io/v1beta1", "Bucket"}
	bucketMemberType         = resourceType{"storage.gcp.m.upbound.io/v1beta1", "BucketIAMMember"}
	serviceAccountType       = resourceType{"cloudplatform.gcp.m.upbound.io/v1beta1", "ServiceAccount"}
	serviceAccountMemberType = resourceType{"cloudplatform.gcp.m.upbound.io/v1beta1", "ServiceAccountIAMMember"}
)

const (
	resourceName = "crossplane.io/composition-resource-name"
	externalName = "crossplane.io/external-name"
)

// merge is the union of objects. A key of a later one replaces the same key of an earlier one, as a whole.
func merge(objs ...obj) obj {
	out := obj{}
	for _, o := range objs {
		maps.Copy(out, o)
	}
	return out
}

// --- The XR ---

func controlPlane(metadata, parameters obj) obj {
	return obj{
		"apiVersion": controlPlaneType.apiVersion,
		"kind":       controlPlaneType.kind,
		"metadata":   metadata,
		"spec":       obj{"parameters": parameters},
	}
}

// smallestXR has only what a ControlPlane needs, with the given parameters on top. Its name is its id, and it has no
// namespace.
func smallestXR(parameters obj) obj {
	return controlPlane(obj{"name": "test-cp"}, merge(obj{
		"id":       "test-cp",
		"location": "us-central1",
		"project":  "my-project",
		"nodes":    obj{"count": 2},
	}, parameters))
}

// xr is the smallest one with a Kubernetes version and a machine type, and the given parameters on top.
func xr(parameters obj) obj { return xrAs(obj{"name": "test-cp"}, parameters) }

func xrAs(metadata, parameters obj) obj {
	return controlPlane(metadata, merge(obj{
		"id":       "test-cp",
		"location": "us-central1",
		"project":  "my-project",
		"version":  "1.34",
		"nodes":    obj{"count": 2, "machineType": "e2-standard-2"},
	}, parameters))
}

// The add-ons, as most cases enable them.
var (
	backupOn = obj{"enabled": "yes", "location": "mybackup001"}
	k8gbOn   = obj{"enabled": "yes", "dnsZone": "gslb.example.com", "parentZone": "example.com"}
	argoCDOn = obj{"enabled": "yes", "hostname": "argocd.example.com", "url": "https://github.com/example/apps"}
)

// --- What is observed ---

// observed is a resource as Crossplane reads it back, found by the composition resource name key.
func observed(t resourceType, name, key string, fields obj) obj {
	return observedIn("default", t, name, key, fields)
}

// observedIn is observed in this namespace. Without its name and its namespace the resource would be ignored.
func observedIn(namespace string, t resourceType, name, key string, fields obj) obj {
	return merge(obj{
		"apiVersion": t.apiVersion,
		"kind":       t.kind,
		"metadata":   obj{"name": name, "namespace": namespace, "annotations": obj{resourceName: key}},
	}, fields)
}

// deployed is the status of a Helm release that is installed.
var deployed = obj{"atProvider": obj{"state": "deployed"}}

func deployedRelease(name, key string) obj {
	return observed(releaseType, name, key, obj{"status": deployed})
}

func deployedChart(name, key, chart, repository, version string) obj {
	return observed(releaseType, name, key, obj{
		"spec":   forProvider(obj{"chart": obj{"name": chart, "repository": repository, "version": version}}),
		"status": deployed,
	})
}

func isReady() obj  { return obj{"type": "Ready", "status": "True"} }
func notReady() obj { return obj{"type": "Ready", "status": "False"} }
func isSynced() obj { return obj{"type": "Synced", "status": "True"} }

// --- What is expected ---

// exists expects the resource, whatever is in it.
func exists(t resourceType, name string) obj {
	return obj{"apiVersion": t.apiVersion, "kind": t.kind, "metadata": obj{"name": name}}
}

// expect expects the resource with at least this spec.
func expect(t resourceType, name string, spec obj) obj {
	return merge(exists(t, name), obj{"spec": spec})
}

// existsAs expects the resource with this external name.
func existsAs(t resourceType, name, external string) obj {
	return merge(exists(t, name), obj{"metadata": obj{"name": name, "annotations": obj{externalName: external}}})
}

// expectAs expects the resource with this external name and at least this spec.
func expectAs(t resourceType, name, external string, spec obj) obj {
	return merge(existsAs(t, name, external), obj{"spec": spec})
}

// expectXR expects the XR itself. fields are its spec and its status.
func expectXR(fields obj) obj { return merge(exists(controlPlaneType, "test-cp"), fields) }

func parameters(p obj) obj    { return obj{"parameters": p} }
func forProvider(p obj) obj   { return obj{"forProvider": p} }
func manifest(m obj) obj      { return forProvider(obj{"manifest": m}) }
func status(cp any) obj       { return obj{"status": obj{"controlplane": cp}} }
func conditions(c ...any) obj { return status(obj{"conditions": list(c)}) }

func uxpManagerArgs(args ...any) obj {
	return forProvider(uxpManagerValues(obj{"args": list(args)}))
}

// uxpManagerValues are the values of UXP's release with these for its controller.
func uxpManagerValues(manager obj) obj {
	return obj{"values": obj{"upbound": obj{"manager": manager}}}
}

// uxpMetering is what every control plane sets for UXP's controller.
var uxpMetering = obj{"podSecurityContext": obj{"fsGroup": 65532, "fsGroupChangePolicy": "OnRootMismatch"}}

// actsAs is the annotation by which a Kubernetes service account acts as a Google one.
func actsAs(email string) obj { return obj{"iam.gke.io/gcp-service-account": email} }

// between is the spec of a Usage: `of` isn't deleted before `by` is gone.
func between(of, by obj) obj { return obj{"of": of, "by": by} }

// composes expects the XR to compose exactly these resources.
func composes(refs ...ref) obj {
	return obj{"spec": obj{"crossplane": obj{"resourceRefs": resourceRefs(refs)}}}
}

// composesKinds is composes without the API versions.
func composesKinds(refs ...ref) obj {
	kinds := make(list, 0, len(refs))
	for _, r := range resourceRefs(refs) {
		full := r.(obj)
		kinds = append(kinds, obj{"kind": full["kind"], "name": full["name"]})
	}
	return obj{"spec": obj{"crossplane": obj{"resourceRefs": kinds}}}
}

// smallest is what the smallest XR composes: with id test-cp and every add-on off.
var smallest = []ref{
	{networkType, "test-cp"},
	{gkeType, "test-cp"},
	{releaseType, "test-cp-uxp"},
	{releaseType, "test-cp-certmanager"},
	{usageType, "test-cp-usage-release-gke"},
	{usageType, "test-cp-usage-gke-network"},
}

// smallestAnd is what the smallest XR composes, and these.
func smallestAnd(refs ...ref) []ref { return append(refs, smallest...) }
