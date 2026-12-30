package main

// CoreDNS answers on one reserved address, over UDP on the Service of the k8gb release and over TCP on one of its own.
var (
	coreDNSValues = obj{
		"serviceType": "LoadBalancer",
		"servers": list{obj{
			"zones":       list{obj{"zone": ".", "use_tcp": false}},
			"port":        5353,
			"servicePort": 53,
			"plugins":     list{obj{"name": "prometheus", "parameters": "0.0.0.0:9153"}},
		}},
		"service": obj{
			"annotations":    obj{"cloud.google.com/l4-rbs": "enabled"},
			"loadBalancerIP": "203.0.113.10",
		},
	}

	coreDNSTCPService = obj{
		"apiVersion": "v1",
		"kind":       "Service",
		"metadata": obj{
			"name":        "k8gb-coredns-tcp",
			"namespace":   "k8gb",
			"annotations": obj{"cloud.google.com/l4-rbs": "enabled"},
		},
		"spec": obj{
			"type":           "LoadBalancer",
			"loadBalancerIP": "203.0.113.10",
			"selector": obj{
				"app.kubernetes.io/instance": "k8gb",
				"app.kubernetes.io/name":     "coredns",
			},
			"ports": list{obj{"name": "tcp-53", "protocol": "TCP", "port": 53, "targetPort": 5353}},
		},
	}

	coreDNSTCPReadiness = obj{
		"policy": "DeriveFromCelQuery",
		"celQuery": "has(object.status.loadBalancer.ingress) && " +
			`object.status.loadBalancer.ingress.exists(i, has(i.ip) && i.ip == "203.0.113.10")`,
	}
)

// k8gbPeer is a ControlPlane with k8gb on, as the function finds it among all ControlPlanes. k8gb has more of its
// parameters.
func k8gbPeer(name, id, location, dnsZone string, k8gb obj) obj {
	return controlPlane(obj{"name": name, "namespace": "default"}, obj{
		"id":       id,
		"location": location,
		"k8gb":     merge(obj{"enabled": "yes", "dnsZone": dnsZone}, k8gb),
	})
}

func k8gbCases() []testCase {
	addressReserved := observed(addressType, "test-cp-k8gb-address", "k8gb-address", obj{
		"status": obj{"atProvider": obj{"address": "203.0.113.10"}},
	})
	expectAddress := expect(addressType, "test-cp-k8gb-address", forProvider(obj{
		"addressType": "EXTERNAL",
		"region":      "us-central1",
		"networkTier": "PREMIUM",
	}))
	const nsName = "gslb-ns-gcp-us-central1-test-cp-gslb.example.com"

	return []testCase{
		{
			name:     "with-k8gb",
			xr:       xr(obj{"k8gb": k8gbOn}),
			observed: list{addressReserved},
			expected: list{
				expectAddress,
				expectAs(releaseType, "test-cp-k8gb", "k8gb", obj{
					"rollbackLimit": 3,
					"forProvider": obj{
						"chart":     obj{"name": "k8gb", "repository": "https://www.k8gb.io"},
						"namespace": "k8gb",
						"values": obj{
							"k8gb": obj{
								"clusterGeoTag": "gcp-us-central1-test-cp",
								"dnsZones": list{obj{
									"loadBalancedZone": "gslb.example.com",
									"parentZone":       "example.com",
								}},
							},
							"extdns":  obj{"enabled": false},
							"coredns": coreDNSValues,
						},
					},
				}),
				expect(objectType, "test-cp-k8gb-coredns", merge(
					obj{"managementPolicies": list{"Observe"}},
					manifest(obj{"kind": "Service", "metadata": obj{"name": "k8gb-coredns", "namespace": "k8gb"}}),
				)),
				expect(releaseType, "test-cp-envoy-gateway", envoyGatewayChart),
				expect(usageType, "test-cp-usage-envoy-gateway-gke", between(obj{"kind": "GKE"}, obj{"kind": "Release"})),
				expect(usageType, "test-cp-usage-envoy-gateway-gateway-class", envoyGatewayOutlives("test-cp-gateway-class")),
				expect(usageType, "test-cp-usage-k8gb-gke", between(obj{"kind": "GKE"}, obj{"kind": "Release"})),
				expect(usageType, "test-cp-usage-k8gb-coredns-gke", between(obj{"kind": "GKE"}, obj{"kind": "Object"})),
				merge(
					expect(objectType, "test-cp-k8gb-coredns-tcp", merge(manifest(coreDNSTCPService), obj{
						"readiness":         coreDNSTCPReadiness,
						"providerConfigRef": obj{"name": "test-cp", "kind": "ProviderConfig"},
					})),
					obj{
						"(spec.forProvider.manifest.metadata.labels == null)": true,
						"(spec.managementPolicies == null)":                   true,
					},
				),
				expect(usageType, "test-cp-usage-k8gb-coredns-tcp-gke", between(obj{"kind": "GKE"}, obj{
					"apiVersion":  objectType.apiVersion,
					"kind":        objectType.kind,
					"resourceRef": obj{"name": "test-cp-k8gb-coredns-tcp"},
				})),
				expect(usageType, "test-cp-usage-k8gb-address-coredns-tcp", merge(between(
					obj{
						"apiVersion":  addressType.apiVersion,
						"kind":        addressType.kind,
						"resourceRef": obj{"name": "test-cp-k8gb-address"},
					},
					obj{
						"apiVersion":  objectType.apiVersion,
						"kind":        objectType.kind,
						"resourceRef": obj{"name": "test-cp-k8gb-coredns-tcp"},
					},
				), obj{"replayDeletion": true})),
				expect(usageType, "test-cp-usage-k8gb-address-release", between(
					obj{"kind": "Address", "resourceRef": obj{"name": "test-cp-k8gb-address"}},
					obj{"kind": "Release", "resourceRef": obj{"name": "test-cp-k8gb"}},
				)),
			},
		},

		// Same-cloud k8gb peers on the same dnsZone come from all ControlPlanes. A peer's geo tag derives from its id
		// (not its XR name) unless it names one, the XR itself is never its own peer, and the tags are sorted.
		{
			name: "k8gb-ext-geo-tags-from-peer-ids",
			xr:   xrAs(obj{"name": "test-cp-xr"}, obj{"k8gb": k8gbOn}),
			extra: list{
				k8gbPeer("test-cp-xr", "test-cp", "us-central1", "gslb.example.com", nil),
				k8gbPeer("peer-xr", "peer-cp", "europe-west1", "gslb.example.com", nil),
				k8gbPeer("other-zone-xr", "other-zone-cp", "europe-west1", "other.example.com", nil),
				k8gbPeer("tagged-peer-xr", "tagged-peer-cp", "asia-east1", "gslb.example.com",
					obj{"clusterGeoTag": "asia-one"}),
			},
			observed: list{addressReserved},
			expected: list{
				expect(releaseType, "test-cp-k8gb", forProvider(obj{"values": obj{"k8gb": obj{
					"clusterGeoTag":          "gcp-us-central1-test-cp",
					"extGslbClustersGeoTags": "asia-one,gcp-europe-west1-peer-cp",
				}}})),
			},
		},

		{
			name: "with-k8gb-address-pending",
			xr:   xr(obj{"k8gb": k8gbOn}),
			expected: list{
				expectAddress,
				// The exact list proves neither the k8gb Release nor the TCP Service Object is composed yet, and that
				// there is no Usage for the Gateway of Argo CD.
				expectXR(composesKinds(smallestAnd(
					ref{addressType, "test-cp-k8gb-address"},
					ref{releaseType, "test-cp-envoy-gateway"},
					ref{objectType, "test-cp-k8gb-coredns"},
					ref{usageType, "test-cp-usage-envoy-gateway-gke"},
					ref{usageType, "test-cp-usage-envoy-proxy-config-gke"},
					ref{usageType, "test-cp-usage-gateway-class-gke"},
					ref{usageType, "test-cp-usage-envoy-gateway-gateway-class"},
					ref{usageType, "test-cp-usage-k8gb-address-coredns-tcp"},
					ref{usageType, "test-cp-usage-k8gb-address-release"},
					ref{usageType, "test-cp-usage-k8gb-coredns-gke"},
					ref{usageType, "test-cp-usage-k8gb-coredns-tcp-gke"},
					ref{usageType, "test-cp-usage-k8gb-gke"},
				)...)),
			},
		},

		{
			name: "with-k8gb-endpoint",
			xr:   xr(obj{"k8gb": k8gbOn}),
			observed: list{
				observed(objectType, "test-cp-k8gb-coredns", "k8gb-coredns-observe", obj{
					"status": obj{"atProvider": obj{"manifest": obj{"status": obj{"loadBalancer": obj{
						"ingress": list{obj{"ip": "203.0.113.20"}},
					}}}}},
				}),
				addressReserved,
			},
			expected: list{
				expectXR(status(obj{"k8gb": obj{
					"enabled":         "yes",
					"coreDNSEndpoint": "203.0.113.20",
					"nsName":          nsName,
					"glueAddresses":   list{"203.0.113.10"},
					"delegationRecord": "gslb.example.com. NS " + nsName + ".\n" +
						nsName + ". A 203.0.113.10",
				}})),
			},
		},
	}
}
