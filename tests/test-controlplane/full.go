package main

// The control plane with every add-on on, in the states it goes through: with nothing observed, with every gate open,
// settled, and settled with one gate closed. What it composes is in fullresources.go.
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

// fullObserved is the resource with this status and these conditions, as Crossplane reads it back.
func fullObserved(key string, status obj, conditions ...any) obj {
	if len(conditions) > 0 {
		status = merge(status, obj{"conditions": list(conditions)})
	}
	r := fullResources.get(key)
	return observedIn(fullNamespace, r.resourceType, r.name, key, obj{"status": status})
}

// settled is everything there, synced and ready.
func settled() list {
	out := make(list, 0, len(fullResources.keys))
	for _, key := range fullResources.keys {
		out = append(out, fullObserved(key, statusOf(key), isReady(), isSynced()))
	}
	return out
}

// settledBut is settled, with this in place of what is observed of the resource key.
func settledBut(key string, changed obj) list {
	out := settled()
	out[slices.Index(fullResources.keys, key)] = changed
	return out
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

var withBothFeatures = withCapabilities("ProviderVPA", "FunctionKnativeRuntime")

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

// What waits for a release, the license or the address.
var (
	behindUXP = []string{
		"backup-identity", "backup-wi-binding", "backup-bucket-role", "backup-sa", "controller-restart",
		"backup-restore",
	}
	behindEnvoyGateway    = []string{"envoy-proxy-config", "gateway-class", "argocd-gateway", "argocd-httproute"}
	behindKnativeOperator = []string{"knative-serving-ns", "knative-serving-cr"}
	behindCertManager     = slices.Concat([]string{"argocd-issuer", "argocd-cert"}, behindKnativeOperator)
	behindArgoCD          = []string{"argocd-app"}
	behindLicense         = slices.Concat([]string{"vpa-release", "knative-operator-release"}, behindKnativeOperator)
	behindAddress         = []string{"k8gb-release", "k8gb-coredns-tcp"}

	atFirst = allWithout(slices.Concat(
		behindUXP, behindEnvoyGateway, behindCertManager, behindArgoCD, behindLicense, behindAddress,
		[]string{"upbound-runtime-config"},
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

const fullNSName = "gslb-ns-eu-one-gslb-apps.example.org"

var (
	noDelegation = obj{"enabled": "yes", "nsName": fullNSName}
	delegation   = merge(noDelegation, obj{
		"glueAddresses":    list{"203.0.113.10"},
		"delegationRecord": "gslb.apps.example.org. NS " + fullNSName + ".\n" + fullNSName + ". A 203.0.113.10",
	})
	coreDNSEndpoint = obj{"coreDNSEndpoint": "203.0.113.20"}

	firstStatus = obj{
		"created": "",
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
		"resources": obj{"total": 51, "synced": 51, "ready": 51, "syncedAndReady": 51},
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
		"resources":  obj{"total": 51, "synced": 51, "ready": 50, "syncedAndReady": 50},
		"conditions": waiting(50, 51),
	})
)

// --- The cases ---

func fullCase(name string, observed, expected list) testCase {
	return testCase{
		name:     name,
		xr:       controlPlane(obj{"name": "my-xr", "namespace": fullNamespace}, fullParameters),
		observed: observed,
		expected: expected,
	}
}

// releaseFailed is settled, then the release key fails: it is no longer marked as ready, and what waits for it drops
// out of the render, which deletes it.
func releaseFailed(name, key string, behind []string, expected ...any) testCase {
	failed := fullObserved(key, obj{"atProvider": obj{"state": "failed"}}, notReady(), isSynced())
	return fullCase(name, settledBut(key, failed), append(list{
		composesFull(allWithout(behind...), "False",
			merge(oneNotReady, obj{"uxp": uxpStatus(key != "uxp-release")})),
	}, expected...))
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
			list{
				composesFull(fullResources.keys, "True", settledStatus),
				whole("uxp-release", withUXPArgs(vpaArg, knativeArg), markedReady),
				whole("upbound-runtime-config", withBothFeatures),
			},
			wholeOf(allWithout("uxp-release", "upbound-runtime-config"), fullResources.keys)...,
		)),

		// What closes a gate. UXP's arguments and capabilities go one by one with the features.
		releaseFailed("full-uxp-failed", "uxp-release", behindUXP,
			whole("uxp-release", withUXPArgs(vpaArg, knativeArg))),
		releaseFailed("full-envoy-gateway-failed", "envoy-gateway-release", behindEnvoyGateway,
			whole("envoy-gateway-release")),
		releaseFailed("full-cert-manager-failed", "certmanager-release", behindCertManager,
			whole("certmanager-release"),
			whole("uxp-release", withUXPArgs(vpaArg), markedReady),
			whole("upbound-runtime-config")),
		releaseFailed("full-argocd-failed", "argocd-release", behindArgoCD,
			whole("argocd-release")),
		releaseFailed("full-knative-operator-failed", "knative-operator-release", behindKnativeOperator,
			whole("knative-operator-release"),
			whole("uxp-release", withUXPArgs(vpaArg), markedReady),
			whole("upbound-runtime-config")),
		// UXP loses the arguments of the licensed features, but its configuration keeps them.
		fullCase("full-license-not-ready",
			settledBut("uxp-license", fullObserved("uxp-license", nil, notReady(), isSynced())),
			list{
				composesFull(allWithout(behindLicense...), "False", oneNotReady),
				whole("uxp-release", markedReady),
				whole("upbound-runtime-config", withBothFeatures),
			}),
		// The parent zone loses its delegation too.
		fullCase("full-address-missing",
			settledBut("k8gb-address", fullObserved("k8gb-address", nil, isReady(), isSynced())),
			list{
				composesFull(allWithout(behindAddress...), "True",
					merge(settledStatus, obj{"k8gb": merge(noDelegation, coreDNSEndpoint)})),
			}),
	}
}

// gatesOpen has every resource, whole. Only what opens the gates is observed, so that the other names are the
// function's. Knative Serving isn't there yet, so UXP doesn't use it.
func gatesOpen() testCase {
	var observed list
	for _, key := range gates {
		observed = append(observed, fullObserved(key, statusOf(key)))
	}
	observed = append(observed, fullObserved("uxp-license", nil, isReady()))

	return fullCase("full-gates-open", observed, append(
		list{
			composesFull(fullResources.keys, "False", merge(firstStatus, obj{
				"uxp":        uxpStatus(true),
				"resources":  obj{"total": 8, "synced": 0, "ready": 1, "syncedAndReady": 0},
				"k8gb":       delegation,
				"conditions": waiting(0, 8),
			})),
			whole("uxp-release", withUXPArgs(vpaArg), markedReady),
		},
		wholeOf(allWithout("uxp-release"), gates)...,
	))
}
