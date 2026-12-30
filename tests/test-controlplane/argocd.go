package main

// envoyGatewayChart is the release of Envoy Gateway, which comes with Argo CD and with k8gb.
var envoyGatewayChart = forProvider(obj{
	"chart":     obj{"name": "gateway-helm", "repository": "oci://docker.io/envoyproxy"},
	"namespace": "envoy-gateway-system",
})

// envoyGatewayOutlives is the spec of a Usage that keeps the release of Envoy Gateway until this Object is gone.
func envoyGatewayOutlives(object string) obj {
	return merge(between(
		obj{
			"apiVersion":  releaseType.apiVersion,
			"kind":        releaseType.kind,
			"resourceRef": obj{"name": "test-cp-envoy-gateway"},
		},
		obj{
			"apiVersion":  objectType.apiVersion,
			"kind":        objectType.kind,
			"resourceRef": obj{"name": object},
		},
	), obj{"replayDeletion": true})
}

// Argo CD, and Envoy Gateway in front of it.
func argoCDCases() []testCase {
	envoyGatewayDeployed := deployedRelease("test-cp-envoy-gateway", "envoy-gateway-release")
	return []testCase{
		{
			name: "with-argocd",
			xr:   xr(obj{"argocd": argoCDOn}),
			expected: list{
				expectAs(releaseType, "test-cp-argocd", "argocd", forProvider(obj{
					"chart":     obj{"name": "argo-cd", "repository": "https://argoproj.github.io/argo-helm"},
					"namespace": "argocd",
					"values":    obj{"configs": obj{"params": obj{"server.insecure": true}}},
				})),
				exists(releaseType, "test-cp-envoy-gateway"),
				exists(usageType, "test-cp-usage-argocd-gke"),
				exists(usageType, "test-cp-usage-argocd-gateway-gke"),
				exists(usageType, "test-cp-usage-argocd-httproute-gke"),
				// Envoy Gateway stays until its controller has removed the finalizer of the GatewayClass and what it
				// made for the Gateway. Both Usages are there before the two objects are.
				expect(usageType, "test-cp-usage-envoy-gateway-gateway-class", envoyGatewayOutlives("test-cp-gateway-class")),
				expect(usageType, "test-cp-usage-envoy-gateway-argocd-gateway", envoyGatewayOutlives("test-cp-argocd-gateway")),
				// Envoy Gateway comes with Argo CD, nothing of k8gb does.
				expectXR(composes(smallestAnd(
					ref{releaseType, "test-cp-argocd"},
					ref{releaseType, "test-cp-envoy-gateway"},
					ref{usageType, "test-cp-usage-envoy-gateway-gke"},
					ref{usageType, "test-cp-usage-envoy-proxy-config-gke"},
					ref{usageType, "test-cp-usage-gateway-class-gke"},
					ref{usageType, "test-cp-usage-envoy-gateway-gateway-class"},
					ref{usageType, "test-cp-usage-envoy-gateway-argocd-gateway"},
					ref{usageType, "test-cp-usage-argocd-gke"},
					ref{usageType, "test-cp-usage-argocd-issuer-gke"},
					ref{usageType, "test-cp-usage-argocd-cert-gke"},
					ref{usageType, "test-cp-usage-argocd-gateway-gke"},
					ref{usageType, "test-cp-usage-argocd-httproute-gke"},
					ref{usageType, "test-cp-usage-argocd-app-gke"},
				)...)),
			},
		},

		{
			name: "with-argocd-deployed",
			xr:   xr(obj{"argocd": argoCDOn}),
			observed: list{
				deployedRelease("test-cp-certmanager", "certmanager-release"),
				deployedRelease("test-cp-argocd", "argocd-release"),
				envoyGatewayDeployed,
			},
			expected: list{
				expect(objectType, "test-cp-argocd-issuer", manifest(obj{
					"kind":     "ClusterIssuer",
					"metadata": obj{"name": "argocd-selfsigned"},
				})),
				expect(objectType, "test-cp-argocd-cert", manifest(obj{
					"kind": "Certificate",
					"spec": obj{
						"secretName": "argocd-server-tls",
						"issuerRef":  obj{"name": "argocd-selfsigned", "kind": "ClusterIssuer"},
					},
				})),
				expect(objectType, "test-cp-argocd-app", manifest(obj{
					"kind": "Application",
					"spec": obj{"source": obj{
						"repoURL":        "https://github.com/example/apps",
						"path":           ".",
						"targetRevision": "HEAD",
					}},
				})),
				expect(objectType, "test-cp-argocd-gateway", manifest(obj{
					"kind": "Gateway",
					"spec": obj{
						"gatewayClassName": "eg",
						"listeners": list{obj{
							"name":     "https",
							"protocol": "HTTPS",
							"port":     443,
							"hostname": "argocd.example.com",
							"tls": obj{
								"mode":            "Terminate",
								"certificateRefs": list{obj{"name": "argocd-server-tls"}},
							},
						}},
					},
				})),
				expect(objectType, "test-cp-argocd-httproute", manifest(obj{
					"kind": "HTTPRoute",
					"spec": obj{
						"parentRefs": list{obj{"name": "argocd", "sectionName": "https"}},
						"hostnames":  list{"argocd.example.com"},
						"rules":      list{obj{"backendRefs": list{obj{"name": "argocd-server", "port": 80}}}},
					},
				})),
			},
		},

		{
			name:     "with-envoy-gateway",
			xr:       xr(obj{"k8gb": k8gbOn}),
			observed: list{envoyGatewayDeployed},
			expected: list{
				expect(releaseType, "test-cp-envoy-gateway", envoyGatewayChart),
				expect(objectType, "test-cp-envoy-proxy-config", manifest(obj{
					"kind": "EnvoyProxy",
					"spec": obj{"provider": obj{"kubernetes": obj{"envoyService": obj{"type": "LoadBalancer"}}}},
				})),
				expect(objectType, "test-cp-gateway-class", manifest(obj{
					"kind": "GatewayClass",
					"spec": obj{"controllerName": "gateway.envoyproxy.io/gatewayclass-controller"},
				})),
			},
		},
	}
}
