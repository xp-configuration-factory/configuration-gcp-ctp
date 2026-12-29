package main

import "fmt"

// sharedSecret is the license Secret that several ControlPlanes name.
var sharedSecret = secretIn("crossplane-system", "uxp-license-shared")

func secretIn(namespace, name string) obj { return obj{"name": name, "namespace": namespace} }

func license(secret obj) obj { return obj{"license": obj{"secretRef": secret}} }

func created(name, namespace, at string) obj {
	return obj{"name": name, "namespace": namespace, "creationTimestamp": at}
}

// terminating adds that the ControlPlane is being deleted.
func terminating(metadata obj) obj {
	return merge(metadata, obj{"deletionTimestamp": "2026-03-01T00:00:00Z"})
}

// naming is a ControlPlane that names this license Secret, as the function finds it among all ControlPlanes.
func naming(secret obj, id string, metadata obj) obj {
	return controlPlane(metadata, merge(obj{"id": id}, license(secret)))
}

// sharing is one that names the shared Secret. Its id is its name.
func sharing(metadata obj) obj { return naming(sharedSecret, metadata["name"].(string), metadata) }

// sharingXR is the XR that is rendered, naming the shared Secret.
func sharingXR(metadata obj) obj { return xrAs(metadata, license(sharedSecret)) }

// holding adds that the ControlPlane has the license of this Secret installed.
func holding(secret, cp obj) obj { return merge(cp, status(license(secret))) }

// conflict is the condition of an XR whose Secret is claimed by another one, "<namespace>/<name>".
func conflict(claimedBy string) obj {
	return obj{
		"type":   "LicenseConflict",
		"status": "True",
		"reason": "DuplicateSecret",
		"message": fmt.Sprintf("License secret is already claimed by ControlPlane '%s'. "+
			"Each ControlPlane must use a unique license secret.", claimedBy),
	}
}

// observedLicense is the Secret and the License that an XR in this namespace has installed from the Secret source.
func observedLicense(namespace string, source obj) list {
	installed := secretIn("crossplane-system", source["name"].(string))
	return list{
		observedIn(namespace, objectType, "test-cp-uxp-license-secret", "uxp-license-secret", obj{"spec": merge(
			manifest(obj{"apiVersion": "v1", "kind": "Secret", "metadata": installed, "type": "Opaque"}),
			copiedFrom(source),
		)}),
		observedIn(namespace, objectType, "test-cp-uxp-license", "uxp-license", obj{
			"spec": manifest(obj{
				"apiVersion": "licensing.upbound.io/v1alpha1",
				"kind":       "License",
				"metadata":   obj{"name": "uxp"},
				"spec":       obj{"secretRef": installed},
			}),
			"status": obj{"conditions": list{isReady()}},
		}),
	}
}

// copiedFrom is how the Object of the Secret gets its data.
func copiedFrom(source obj) obj {
	const field = `data["license.json"]`
	return obj{"references": list{obj{
		"patchesFrom": merge(obj{"apiVersion": "v1", "kind": "Secret", "fieldPath": field}, source),
		"toFieldPath": field,
	}}}
}

// licenseOf expects the License to use the Secret of this name.
func licenseOf(secret string) obj {
	return expect(objectType, "test-cp-uxp-license", manifest(obj{"spec": obj{"secretRef": obj{"name": secret}}}))
}

func licenseCases() []testCase {
	return []testCase{
		// A peer holding a different Secret is no claimant.
		{
			name: "with-license",
			xr: xrAs(created("test-cp", "platform", "2026-02-01T00:00:00Z"),
				merge(obj{"backup": backupOn}, license(obj{"name": "uxp-license-test-cp"}))),
			extra: list{
				holding(secretIn("default", "uxp-license-older-cp"),
					naming(secretIn("default", "uxp-license-older-cp"), "older-cp",
						created("older-cp", "platform", "2026-01-01T00:00:00Z"))),
			},
			expected: list{
				merge(
					expect(objectType, "test-cp-uxp-license-secret", merge(
						manifest(obj{"metadata": obj{"namespace": "crossplane-system"}}),
						// The XRD's default: the XR names no namespace.
						obj{"references": list{obj{"patchesFrom": secretIn("default", "uxp-license-test-cp")}}},
					)),
					obj{"metadata": obj{"name": "test-cp-uxp-license-secret", "namespace": "platform"}},
				),
				expect(objectType, "test-cp-uxp-license", manifest(obj{
					"kind":     "License",
					"metadata": obj{"name": "uxp"},
				})),
				expectXR(status(license(secretIn("default", "uxp-license-test-cp")))),
			},
		},

		// Licenses may not be re-used across UXP clusters. The holder of a shared Secret (status.controlplane.license)
		// keeps it, even if a peer created in the same second sorts before it by name, and also over a newer holder.
		{
			name: "license-shared-secret-holder-keeps-license",
			xr:   holding(sharedSecret, sharingXR(created("test-cp-xr", "platform", "2026-01-01T00:00:00Z"))),
			extra: list{
				holding(sharedSecret,
					naming(sharedSecret, "test-cp", created("test-cp-xr", "platform", "2026-01-01T00:00:00Z"))),
				sharing(created("a-cp", "platform", "2026-01-01T00:00:00Z")),
				holding(sharedSecret, sharing(created("newer-cp", "platform", "2026-02-01T00:00:00Z"))),
			},
			expected: list{
				exists(objectType, "test-cp-uxp-license-secret"),
				exists(objectType, "test-cp-uxp-license"),
				merge(exists(controlPlaneType, "test-cp-xr"), conditions(obj{"type": "Ready"})),
			},
		},

		// Same-named XRs in different namespaces are different ControlPlanes. With equal creationTimestamps (e.g. one
		// GitOps apply) namespace/name decides the owner. If a same-second race let both install it (both hold), the
		// loser keeps its installed license but reports LicenseConflict.
		// The extra resources omit the XR itself: with a copy of it there, the render drops the observed resources.
		{
			name:     "license-shared-secret-conflict-across-namespaces-tie-break",
			xr:       holding(sharedSecret, sharingXR(created("test-cp", "team-b", "2026-01-01T00:00:00Z"))),
			extra:    list{holding(sharedSecret, sharing(created("test-cp", "platform", "2026-01-01T00:00:00Z")))},
			observed: observedLicense("team-b", sharedSecret),
			expected: list{
				expect(objectType, "test-cp-uxp-license-secret",
					obj{"references": list{obj{"patchesFrom": sharedSecret}}}),
				licenseOf("uxp-license-shared"),
				expectXR(conditions(obj{"type": "Ready"}, conflict("platform/test-cp"))),
			},
		},

		// A holder keeps its claim while it still has the license installed (its status), so an older XR claiming the
		// held Secret is refused and the message names the holder. newer-cp conflicts on its new Secret (other-cp holds
		// it), so it keeps its installed license and claim. It is listed before oldest-cp, so the owner is not the last
		// peer ahead of the XR.
		{
			name: "license-shared-secret-repointed-holder-outranks-older",
			xr:   sharingXR(created("test-cp", "platform", "2026-01-01T00:00:00Z")),
			extra: list{
				sharing(created("test-cp", "platform", "2026-01-01T00:00:00Z")),
				holding(sharedSecret, naming(secretIn("crossplane-system", "uxp-license-other"), "newer-cp",
					created("newer-cp", "platform", "2026-02-01T00:00:00Z"))),
				sharing(created("oldest-cp", "platform", "2025-12-01T00:00:00Z")),
				holding(secretIn("crossplane-system", "uxp-license-other"),
					naming(secretIn("crossplane-system", "uxp-license-other"), "other-cp",
						created("other-cp", "platform", "2025-11-01T00:00:00Z"))),
			},
			expected: list{
				// The exact list proves the license Objects are withheld.
				expectXR(merge(composesKinds(smallest...),
					conditions(obj{"type": "Ready"}, conflict("platform/newer-cp")))),
			},
		},

		// With three sharers and no holder of the shared Secret recorded (old-cp holds another), the message names the
		// oldest requester, not whichever older peer is listed first.
		{
			name: "license-shared-secret-three-sharers-names-oldest",
			xr:   sharingXR(created("test-cp", "platform", "2026-03-01T00:00:00Z")),
			extra: list{
				sharing(created("test-cp", "platform", "2026-03-01T00:00:00Z")),
				sharing(created("mid-cp", "platform", "2026-02-01T00:00:00Z")),
				holding(secretIn("crossplane-system", "uxp-license-old"),
					naming(sharedSecret, "old-id", created("old-cp", "platform", "2026-01-01T00:00:00Z"))),
			},
			expected: list{
				// The exact list proves the license Objects are withheld.
				expectXR(merge(composesKinds(smallest...),
					conditions(obj{"type": "Ready"}, conflict("platform/old-cp")),
					obj{"(status.controlplane.license == null)": true})),
			},
		},

		// A terminating ControlPlane holds no claim, whether or not it is the recorded holder, so its replacement
		// installs the license without waiting out the older one's teardown. It also covers the oldest live non-holder
		// winning against a newer sharer.
		{
			name: "license-shared-secret-terminating-peer-holds-no-claim",
			xr:   sharingXR(created("test-cp", "platform", "2026-02-01T00:00:00Z")),
			extra: list{
				sharing(created("test-cp", "platform", "2026-02-01T00:00:00Z")),
				holding(sharedSecret, sharing(terminating(created("older-cp", "platform", "2026-01-01T00:00:00Z")))),
				sharing(terminating(created("oldest-cp", "platform", "2025-12-01T00:00:00Z"))),
				sharing(created("newer-cp", "platform", "2026-03-01T00:00:00Z")),
			},
			expected: list{
				exists(objectType, "test-cp-uxp-license-secret"),
				exists(objectType, "test-cp-uxp-license"),
			},
		},

		// On conflict an XR keeps the license it already has installed, from the Secret it was installed from, so
		// re-pointing at a claimed Secret keeps the installed license and claim. The source namespace (default) differs
		// from the spec's and the child-side copy's, so the kept claim must come from patchesFrom.
		// The extra resources omit the XR itself: with a copy of it there, the render drops the observed resources.
		{
			name:     "license-conflict-keeps-installed-secret-not-new-spec",
			xr:       sharingXR(created("test-cp", "platform", "2026-02-01T00:00:00Z")),
			extra:    list{sharing(created("older-cp", "platform", "2026-01-01T00:00:00Z"))},
			observed: observedLicense("platform", secretIn("default", "uxp-license-test-cp")),
			expected: list{
				expect(objectType, "test-cp-uxp-license-secret", merge(
					manifest(obj{"metadata": obj{"name": "uxp-license-test-cp"}}),
					copiedFrom(secretIn("default", "uxp-license-test-cp")),
				)),
				licenseOf("uxp-license-test-cp"),
				expectXR(status(merge(
					license(secretIn("default", "uxp-license-test-cp")),
					obj{"conditions": list{
						obj{"type": "Ready"},
						obj{"type": "LicenseConflict", "status": "True", "reason": "DuplicateSecret"},
					}},
				))),
			},
		},
	}
}
