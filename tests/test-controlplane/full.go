package main

// The control plane with every add-on on, in the states it goes through: with nothing observed, with every gate open,
// settled, settled with one gate closed again, and with everything switched off. What it composes is in fullresources.go.
//
// The XR's name, its id and its namespace differ, and so does every parameter from its default and from every other
// one. The names of the composed resources come from the id, their namespace from the XR.
//
// An observed resource keeps its observed name in the render, whatever the function calls it. So a name is only proven
// where the resource isn't observed: in the first render, or once the gates are open. The releases of the VPA and the
// Knative operator are missing in the first and observed in the second; the cases with-vpa and with-knative prove their
// names.

import (
	"fmt"
	"slices"
	"strings"
)

// --- What is observed ---

// What GCP answers for a project with a domain in its id. The status returns what is observed, not what the function
// would make of the project.
const fullObservedEmail = "my-ctp-backup@platform-prod.example.org.iam.gserviceaccount.com"

// What the function reads from observed resources that are no release: the status, by composition resource name.
var fullStatus = map[string]obj{
	"gke": {"gke": obj{
		"clusterName": "my-xr-0123456789ab",
		"nodePool":    obj{"instanceType": "n2-standard-8"},
	}},
	"k8gb-address":    {"atProvider": obj{"address": "203.0.113.10"}},
	"backup-identity": {"atProvider": obj{"email": fullObservedEmail}},
	"knative-serving-cr": {"atProvider": obj{"manifest": obj{"status": obj{
		"conditions": list{isReady()},
	}}}},
	"k8gb-coredns-observe": {"atProvider": obj{"manifest": obj{"status": obj{
		"loadBalancer": obj{"ingress": list{obj{"ip": "203.0.113.20"}}},
	}}}},
	"backup-restore": {"atProvider": obj{"manifest": obj{
		"kind":   "Restore",
		"status": obj{"phase": "Completed"},
	}}},
	"backup-schedule": {"atProvider": obj{"manifest": obj{"status": obj{
		"lastBackupTime": "2026-05-04T04:00:00Z",
	}}}},
}

// statusOf is the status of a resource that is there: what the function reads, if it reads anything.
func statusOf(key string) obj {
	if fullResources.get(key).resourceType == releaseType {
		return deployed
	}
	return fullStatus[key]
}

// fullObserved is the resource as Crossplane reads it back, with these fields besides its identity.
func fullObserved(key string, fields obj) obj {
	r := fullResources.get(key)
	return observedIn(fullNamespace, r.resourceType, r.name, key, fields)
}

// settled is everything there, with the spec that the function gave it, synced and ready.
func settled() list { return settledExcept("", nil) }

// settledExcept is settled, but for the resource closed: it has this status instead.
func settledExcept(closed string, closedStatus obj) list {
	out := make(list, 0, len(fullResources.keys))
	for _, key := range fullResources.keys {
		status := merge(statusOf(key), obj{"conditions": list{isReady(), isSynced()}})
		if key == closed {
			status = closedStatus
		}
		out = append(out, fullObserved(key, obj{"spec": settledSpec(key), "status": status}))
	}
	return out
}

// settledWithout is settled, but for the resource missing.
func settledWithout(missing string) list {
	return slices.DeleteFunc(settled(), func(r any) bool {
		return r.(obj)["metadata"].(obj)["annotations"].(obj)[resourceName] == missing
	})
}

// settledSpec is the spec that the function gave the resource.
func settledSpec(key string) obj {
	r := fullResources.get(key)
	for _, opt := range onceSettled[key] {
		opt(&r)
	}
	if r.resourceType == releaseType {
		withSpec("forProvider.chart.version", "1.2.3")(&r) // not anyValue
	}
	return r.spec
}

// --- What is expected ---

// set returns a copy of m with the field at path, "a.b", set. Every parent has to be there.
func set(m obj, path string, value any) obj {
	first, rest, nested := strings.Cut(path, ".")
	if nested {
		value = set(m[first].(obj), rest, value)
	}
	return merge(m, obj{first: value})
}

// whole expects the whole resource, with the options applied to what fullresources.go says.
func whole(key string, opts ...option) obj {
	r := fullResources.get(key)
	for _, opt := range opts {
		opt(&r)
	}
	return obj{
		"apiVersion": r.apiVersion,
		"kind":       r.kind,
		"metadata":   identity(r.name, fullNamespace, r.annotations),
		"spec":       exact(r.spec),
	}
}

// markedReady is what the function adds to a release that is deployed.
func markedReady(r *composed) {
	r.annotations = merge(r.annotations, obj{"crossplane.io/ready": "True"})
}

// markedOnceDeployed are the releases that the function marks as ready once they are deployed: all but the VPA's.
var markedOnceDeployed = []string{
	"uxp-release", "certmanager-release", "envoy-gateway-release", "argocd-release", "knative-operator-release",
	"k8gb-release",
}

// wholeOf expects each of these resources, whole. Those in deployed are marked as ready, if they are ever.
func wholeOf(keys, deployed []string) list {
	out := make(list, 0, len(keys))
	for _, key := range keys {
		if slices.Contains(markedOnceDeployed, key) && slices.Contains(deployed, key) {
			out = append(out, whole(key, markedReady))
		} else {
			out = append(out, whole(key))
		}
	}
	return out
}

// The arguments of UXP, and the capabilities in its configuration, for the features that are on.
func withUXPArgs(args ...any) option {
	return withSpec("forProvider.values.upbound.manager.args", list(args))
}

func withCapabilities(capabilities ...any) option {
	return withSpec("forProvider.manifest.spec.capabilities", list(capabilities))
}

const (
	vpaArg     = "--enable-provider-vpa"
	knativeArg = "--enable-knative-runtime"
)

// onceSettled is what differs from fullresources.go once everything is there.
var onceSettled = map[string][]option{
	"uxp-release":            {withUXPArgs(vpaArg, knativeArg)},
	"upbound-runtime-config": {withCapabilities("ProviderVPA", "FunctionKnativeRuntime")},
	"backup-restore":         {withSpec("managementPolicies", list{"Observe"})}, // done: never again
}

// allOnceSettled expects every resource whole, as it is once everything is there. The release failed, if there is one,
// isn't marked as ready.
func allOnceSettled(failed string) list {
	out := make(list, 0, len(fullResources.keys))
	for _, key := range fullResources.keys {
		opts := slices.Clone(onceSettled[key])
		if key != failed && slices.Contains(markedOnceDeployed, key) {
			opts = append(opts, markedReady)
		}
		out = append(out, whole(key, opts...))
	}
	return out
}

// composesFull expects the XR to compose exactly these resources, to be Ready or not, and to have this status, whole.
func composesFull(keys []string, ready string, controlplane obj) obj {
	refs := make([]ref, 0, len(keys))
	for _, key := range keys {
		refs = append(refs, fullResources.get(key).ref)
	}
	return merge(
		obj{
			"apiVersion": controlPlaneType.apiVersion,
			"kind":       controlPlaneType.kind,
			"metadata":   obj{"name": "my-xr", "namespace": fullNamespace},
		},
		composes(refs...),
		obj{"status": obj{
			"(conditions[?type == 'Ready'] | [0].status)": ready,
			"controlplane": exact(controlplane),
		}},
	)
}

func allWithout(missing ...string) []string {
	for _, key := range missing {
		fullResources.get(key) // panics where there is none
	}
	return slices.DeleteFunc(slices.Clone(fullResources.keys), func(key string) bool {
		return slices.Contains(missing, key)
	})
}

// What waits for its first creation: for a release, the license or the address. The Restore also waits for what gives
// UXP's controller access to the backup.
var (
	behindUXP = []string{
		"backup-identity", "backup-wi-binding", "backup-bucket-role", "backup-source-role", "backup-sa",
		"controller-restart",
	}
	behindEnvoyGateway    = []string{"envoy-proxy-config", "gateway-class", "argocd-gateway", "argocd-httproute"}
	behindKnativeOperator = []string{"knative-serving-ns", "knative-serving-cr"}
	behindCertManager     = slices.Concat([]string{"argocd-issuer", "argocd-cert"}, behindKnativeOperator)
	behindArgoCD          = []string{"argocd-app"}
	behindLicense         = slices.Concat([]string{"vpa-release", "knative-operator-release"}, behindKnativeOperator)
	behindAddress         = []string{"k8gb-release", "k8gb-coredns-tcp"}

	atFirst = allWithout(slices.Concat(
		behindUXP, behindEnvoyGateway, behindCertManager, behindArgoCD, behindLicense, behindAddress,
		[]string{"upbound-runtime-config", "backup-restore"},
	)...)
)

// gates are what opens the gates, besides the license.
var gates = []string{
	"uxp-release", "certmanager-release", "envoy-gateway-release", "argocd-release", "vpa-release",
	"knative-operator-release", "k8gb-address",
}

// --- The status of the XR ---

func waiting(ready, total int) list {
	return list{obj{
		"type":    "Ready",
		"status":  "False",
		"reason":  "Creating",
		"message": fmt.Sprintf("Waiting for resources: %d/%d ready", ready, total),
	}}
}

func uxpStatus(ready bool) obj { return obj{"version": "2.3.0-up.2", "ready": ready} }

const (
	fullNSName  = "gslb-ns-eu-one-gslb-apps.example.org"
	fullCreated = "2026-04-30T09:15:42Z"
)

var (
	noDelegation = obj{"enabled": "yes", "nsName": fullNSName}
	delegation   = merge(noDelegation, obj{
		"glueAddresses":    list{"203.0.113.10"},
		"delegationRecord": "gslb.apps.example.org. NS " + fullNSName + ".\n" + fullNSName + ". A 203.0.113.10",
	})
	coreDNSEndpoint = obj{"coreDNSEndpoint": "203.0.113.20"}

	firstStatus = obj{
		"created": fullCreated,
		"uxp":     uxpStatus(false),
		"backup": obj{
			"enabled":             "yes",
			"bucketRef":           "my-ctp-backups",
			"serviceAccountEmail": fullBackupEmail,
		},
		"resources":                      obj{"total": 0, "synced": 0, "ready": 0, "syncedAndReady": 0},
		"nodes":                          obj{"machineType": "n2-standard-8"},
		"license":                        obj{"secretRef": obj{"name": "uxp-license-my-ctp", "namespace": "licenses"}},
		"providerVerticalPodAutoscaling": obj{"enabled": "yes"},
		"knative":                        obj{"enabled": "yes"},
		"k8gb":                           noDelegation,
		"conditions":                     waiting(0, 0),
	}
	settledStatus = merge(firstStatus, obj{
		"uxp": uxpStatus(true),
		"backup": obj{
			"enabled":             "yes",
			"bucketRef":           "my-ctp-backups",
			"serviceAccountEmail": fullObservedEmail,
			"lastBackupTime":      "2026-05-04T04:00:00Z",
		},
		"resources": obj{"total": 53, "synced": 53, "ready": 53, "syncedAndReady": 53},
		"nodes":     obj{"machineType": "n2-standard-8", "currentMachineType": "n2-standard-8"},
		"k8gb":      merge(delegation, coreDNSEndpoint),
		"conditions": list{obj{
			"type":    "Ready",
			"status":  "True",
			"reason":  "Available",
			"message": "Control plane is ready",
		}},
	})
	// Settled, but for one resource.
	oneNotReady = merge(settledStatus, obj{
		"resources":  obj{"total": 53, "synced": 53, "ready": 52, "syncedAndReady": 52},
		"conditions": waiting(52, 53),
	})
)

// --- The cases ---

func fullCase(name string, observed, expected list) testCase {
	return testCase{
		name:     name,
		xr:       controlPlane(created("my-xr", fullNamespace, fullCreated), fullParameters),
		observed: observed,
		expected: expected,
	}
}

// gateClosed is the settled control plane, of which then the resource key isn't ready and reports nothing else but
// this. Crossplane deletes what drops out of the render, so nothing may: every resource stays, as it is.
func gateClosed(name, key string, reported obj) testCase {
	return fullCase(name,
		settledExcept(key, merge(reported, obj{"conditions": list{notReady(), isSynced()}})),
		append(list{
			composesFull(fullResources.keys, "False",
				merge(oneNotReady, obj{"uxp": uxpStatus(key != "uxp-release")})),
		}, allOnceSettled(key)...))
}

// releaseFailed closes the gate of a release.
func releaseFailed(name, key string) testCase {
	return gateClosed(name, key, obj{"atProvider": obj{"state": "failed"}})
}

func fullCases() []testCase {
	return []testCase{
		// Nothing is observed. Every name here is the function's.
		fullCase("full-first-render", list{}, append(
			list{composesFull(atFirst, "False", firstStatus)},
			wholeOf(atFirst, nil)...,
		)),
		gatesOpen(),
		// All is there: every resource whole once more, and the status.
		fullCase("full-settled", settled(), append(
			list{composesFull(fullResources.keys, "True", settledStatus)},
			allOnceSettled("")...,
		)),

		// The Restore is the last to come.
		fullCase("full-restores", settledWithout("backup-restore"), list{whole("backup-restore")}),

		releaseFailed("full-uxp-failed", "uxp-release"),
		releaseFailed("full-envoy-gateway-failed", "envoy-gateway-release"),
		releaseFailed("full-cert-manager-failed", "certmanager-release"),
		releaseFailed("full-argocd-failed", "argocd-release"),
		releaseFailed("full-autoscaler-failed", "vpa-release"),
		releaseFailed("full-knative-operator-failed", "knative-operator-release"),
		gateClosed("full-knative-not-serving", "knative-serving-cr", nil),
		gateClosed("full-license-not-ready", "uxp-license", nil),
		// The load balancers keep their address, and the parent zone its delegation.
		fullCase("full-address-missing",
			settledExcept("k8gb-address", obj{"conditions": list{isReady(), isSynced()}}),
			append(
				list{composesFull(fullResources.keys, "True", settledStatus)},
				allOnceSettled("")...,
			)),

		locationTakenOut(),
		switchedOff(),
	}
}

// locationTakenOut has everything there, and an XR whose backup is still on but no longer has a location. The bucket,
// what uses it and UXP's access to it stay as they are.
func locationTakenOut() testCase {
	c := fullCase("full-location-taken-out", settled(), append(
		list{composesFull(fullResources.keys, "True", merge(settledStatus, obj{
			"conditions": append(slices.Clone(settledStatus["conditions"].(list)), locationMissing(
				"Backup is on, but spec.parameters.backup.location is missing or isn't the name of a GCS bucket. What is "+
					"composed of the backup stays and uses the bucket my-ctp-backups, but a part that is missing isn't "+
					"composed. Set the location to my-ctp-backups to keep this bucket.")),
		}))},
		allOnceSettled("")...,
	))
	backup := merge(fullParameters["backup"].(obj))
	delete(backup, "location")
	c.xr = controlPlane(created("my-xr", fullNamespace, fullCreated), merge(fullParameters, obj{"backup": backup}))
	return c
}

// switchedOff has everything there, and an XR that asks for none of the add-ons any more, nor for a license. What was
// theirs goes.
func switchedOff() testCase {
	off := obj{"enabled": "no"}
	status := merge(settledStatus, obj{
		"providerVerticalPodAutoscaling": off,
		"knative":                        off,
		"k8gb":                           off,
	})
	delete(status, "backup")
	delete(status, "license")
	c := fullCase("full-switched-off", settled(), list{
		composesFull([]string{
			"network", "gke", "uxp-release", "certmanager-release", "usage-gke-network", "usage-release-gke",
		}, "True", status),
		whole("uxp-release", markedReady, withSpec("forProvider.values.upbound.manager", obj{"metering": uxpMetering})),
	})
	switched := merge(fullParameters, obj{
		"backup": off, "providerVerticalPodAutoscaling": off, "knative": off, "k8gb": off, "argocd": off,
	})
	delete(switched, "license")
	c.xr = controlPlane(created("my-xr", fullNamespace, fullCreated), switched)
	return c
}

// gatesOpen has every resource but the Restore, whole. Only what opens the gates is observed, so that the other names are
// the function's. Knative Serving isn't there yet, so UXP doesn't use it.
func gatesOpen() testCase {
	var observed list
	for _, key := range gates {
		observed = append(observed, fullObserved(key, obj{"status": statusOf(key)}))
	}
	observed = append(observed, fullObserved("uxp-license", obj{"status": obj{"conditions": list{isReady()}}}))

	return fullCase("full-gates-open", observed, append(
		list{
			composesFull(allWithout("backup-restore"), "False", merge(firstStatus, obj{
				"uxp":        uxpStatus(true),
				"resources":  obj{"total": 8, "synced": 0, "ready": 1, "syncedAndReady": 0},
				"k8gb":       delegation,
				"conditions": waiting(0, 8),
			})),
			whole("uxp-release", withUXPArgs(vpaArg), markedReady),
		},
		wholeOf(allWithout("uxp-release", "backup-restore"), gates)...,
	))
}
