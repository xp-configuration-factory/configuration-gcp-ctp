package main

// The smallest XR, and the cluster.
func basicCases() []testCase {
	inCluster := obj{"kind": "ProviderConfig", "name": "test-cp"}
	return []testCase{
		// The smallest XR: what it composes, whole, with every default of the XRD.
		{
			name: "basic",
			xr:   smallestXR(nil),
			// The XR has no namespace, so the composed resources fall back to "default".
			expected: list{
				obj{
					"apiVersion": networkType.apiVersion,
					"kind":       networkType.kind,
					"metadata":   identity("test-cp", "default", obj{resourceName: "network"}),
					"spec": exact(parameters(obj{
						"id":                 "test-cp",
						"region":             "us-central1",
						"managementPolicies": list{"*"},
						"providerConfigName": "default",
					})),
				},
				obj{
					"apiVersion": gkeType.apiVersion,
					"kind":       gkeType.kind,
					"metadata":   identity("test-cp", "default", obj{resourceName: "gke"}),
					"spec": exact(parameters(obj{
						"id":                 "test-cp",
						"project":            "my-project",
						"region":             "us-central1",
						"version":            "1.34",
						"workloadIdentity":   obj{"enabled": true},
						"nodes":              obj{"count": 2, "instanceType": "e2-standard-2"},
						"managementPolicies": list{"*"},
						"providerConfigName": "default",
					})),
				},
				obj{
					"apiVersion": releaseType.apiVersion,
					"kind":       releaseType.kind,
					"metadata":   identity("test-cp-uxp", "default", obj{resourceName: "uxp-release"}),
					"spec": exact(obj{
						"providerConfigRef": inCluster,
						"forProvider": obj{
							"namespace": "crossplane-system",
							"chart": obj{
								"name":       "crossplane",
								"repository": "oci://xpkg.upbound.io/upbound",
								"version":    "2.2.1-up.1",
							},
							"skipCreateNamespace": false,
							"wait":                true,
							"waitTimeout":         "20m",
							"values": obj{"upbound": obj{"manager": obj{"metering": obj{"podSecurityContext": obj{
								"fsGroup":             65532,
								"fsGroupChangePolicy": "OnRootMismatch",
							}}}}},
						},
					}),
				},
				obj{
					"apiVersion": releaseType.apiVersion,
					"kind":       releaseType.kind,
					"metadata":   identity("test-cp-certmanager", "default", obj{resourceName: "certmanager-release"}),
					"spec": exact(obj{
						"providerConfigRef": inCluster,
						"forProvider": obj{
							"namespace": "cert-manager",
							"chart": obj{
								"name":       "cert-manager",
								"repository": "https://charts.jetstack.io",
								"version":    anyValue{},
							},
							"skipCreateNamespace": false,
							"wait":                true,
							"set":                 list{obj{"name": "crds.enabled", "value": "true"}},
						},
					}),
				},
				obj{
					"apiVersion": usageType.apiVersion,
					"kind":       usageType.kind,
					"metadata":   identity("test-cp-usage-release-gke", "default", obj{resourceName: "usage-release-gke"}),
					"spec": exact(obj{
						"of": obj{
							"apiVersion":  gkeType.apiVersion,
							"kind":        gkeType.kind,
							"resourceRef": obj{"name": "test-cp", "namespace": "default"},
						},
						"by": obj{
							"apiVersion":  releaseType.apiVersion,
							"kind":        releaseType.kind,
							"resourceRef": obj{"name": "test-cp-uxp"},
						},
						"reason":         "UXP Helm Release must finish uninstalling before the GKE cluster is deleted",
						"replayDeletion": true,
					}),
				},
				obj{
					"apiVersion": usageType.apiVersion,
					"kind":       usageType.kind,
					"metadata":   identity("test-cp-usage-gke-network", "default", obj{resourceName: "usage-gke-network"}),
					"spec": exact(obj{
						"of": obj{
							"apiVersion":  networkType.apiVersion,
							"kind":        networkType.kind,
							"resourceRef": obj{"name": "test-cp", "namespace": "default"},
						},
						"by": obj{
							"apiVersion":  gkeType.apiVersion,
							"kind":        gkeType.kind,
							"resourceRef": obj{"name": "test-cp"},
						},
						"reason":         "GKE cluster must be fully deleted before the network is removed",
						"replayDeletion": true,
					}),
				},
				// Nothing else, and the whole status.
				expectXR(merge(composes(smallest...), status(exact(obj{
					"created":   "",
					"uxp":       obj{"version": "2.2.1-up.1", "ready": false},
					"resources": obj{"total": 0, "synced": 0, "ready": 0, "syncedAndReady": 0},
					"nodes":     obj{"machineType": "e2-standard-2"},
					"conditions": list{obj{
						"type":    "Ready",
						"status":  "False",
						"reason":  "Creating",
						"message": "Waiting for resources: 0/0 ready",
					}},
				})))),
			},
		},

		// The node pool runs another machine type than the XR asks for.
		{
			name: "node-pool-machine-type-immutable",
			xr: smallestXR(obj{
				"nodes": obj{"count": 2, "machineType": "e2-standard-8"},
				// "no" is the default of every add-on.
				"backup":                         obj{},
				"providerVerticalPodAutoscaling": obj{},
				"knative":                        obj{},
				"k8gb":                           obj{},
				"argocd":                         obj{},
			}),
			observed: list{observed(gkeType, "test-cp", "gke", obj{
				"status": obj{"gke": obj{"nodePool": obj{"instanceType": "e2-standard-4"}}},
			})},
			expected: list{
				expect(gkeType, "test-cp", parameters(obj{"nodes": obj{"count": 2, "instanceType": "e2-standard-8"}})),
				expectXR(merge(composes(smallest...), status(exact(obj{
					"created":                        "",
					"uxp":                            obj{"version": "2.2.1-up.1", "ready": false},
					"resources":                      obj{"total": 1, "synced": 0, "ready": 0, "syncedAndReady": 0},
					"nodes":                          obj{"machineType": "e2-standard-8", "currentMachineType": "e2-standard-4"},
					"providerVerticalPodAutoscaling": obj{"enabled": "no"},
					"knative":                        obj{"enabled": "no"},
					"k8gb":                           obj{"enabled": "no"},
					"conditions": list{
						obj{
							"type":    "Ready",
							"status":  "False",
							"reason":  "Creating",
							"message": "Waiting for resources: 0/1 ready",
						},
						obj{
							"type":   "NodePoolMachineTypeImmutable",
							"status": "True",
							"reason": "ImmutableField",
							"message": "GKE node pool machineType cannot be changed in place. Current: e2-standard-4, " +
								"Desired: e2-standard-8. Changing machineType recreates the node pool; to migrate " +
								"without disruption, provision a new ControlPlane with backup.installFrom pointing to " +
								"this control plane's backup.",
						},
					},
				})))),
			},
		},
	}
}
