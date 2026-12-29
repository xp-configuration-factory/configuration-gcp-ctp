package main

// The features of UXP: provider autoscaling and Knative.
func addonCases() []testCase {
	vpaOn := obj{"providerVerticalPodAutoscaling": obj{
		"enabled":   "yes",
		"minCpu":    "500m",
		"maxCpu":    "2",
		"minMemory": "100Mi",
		"maxMemory": "4000Mi",
	}}
	vpaDeployed := deployedChart("test-cp-vpa", "vpa-release",
		"vpa", "https://charts.fairwinds.com/stable", "4.10.1")
	knativeServes := list{
		deployedChart("test-cp-certmanager", "certmanager-release",
			"cert-manager", "https://charts.jetstack.io", "v1.20.3"),
		deployedChart("test-cp-knative-operator", "knative-operator-release",
			"knative-operator", "https://knative.github.io/operator", "v1.21.1"),
		observed(objectType, "test-cp-knative-serving-cr", "knative-serving-cr", obj{
			"spec": obj{"providerConfigRef": obj{"name": "test-cp"}},
			"status": obj{"atProvider": obj{"manifest": obj{"status": obj{
				"conditions": list{isReady()},
			}}}},
		}),
	}
	return []testCase{
		// The XR's name isn't its id: the names of the VPA's and the Knative operator's release come from the id. So it
		// is in with-knative.
		{
			name: "with-vpa",
			xr:   xrAs(obj{"name": "test-cp-xr"}, vpaOn),
			expected: list{
				expect(releaseType, "test-cp-vpa", forProvider(obj{
					"chart":     obj{"name": "vpa", "repository": "https://charts.fairwinds.com/stable"},
					"namespace": "kube-system",
				})),
			},
		},

		{
			name:     "with-vpa-deployed",
			xr:       xr(vpaOn),
			observed: list{vpaDeployed},
			expected: list{
				expect(objectType, "test-cp-upbound-runtime-config", manifest(obj{
					"kind": "UpboundRuntimeConfig",
					"spec": exact(obj{
						"capabilities": list{"ProviderVPA"},
						"verticalPodAutoscalerTemplate": autoscalerTemplate(obj{
							"minAllowed": obj{"cpu": "500m", "memory": "100Mi"},
							"maxAllowed": obj{"cpu": "2", "memory": "4000Mi"},
						}),
					}),
				})),
				expect(releaseType, "test-cp-uxp", uxpManagerArgs("--enable-provider-vpa")),
			},
		},

		{
			name:     "with-vpa-one-bound",
			xr:       xr(obj{"providerVerticalPodAutoscaling": obj{"enabled": "yes", "maxMemory": "3Gi"}}),
			observed: list{vpaDeployed},
			expected: list{
				expect(objectType, "test-cp-upbound-runtime-config", manifest(obj{
					"spec": exact(obj{
						"capabilities":                  list{"ProviderVPA"},
						"verticalPodAutoscalerTemplate": autoscalerTemplate(obj{"maxAllowed": obj{"memory": "3Gi"}}),
					}),
				})),
			},
		},

		// The bounds are left in the XR, but nothing scales the providers.
		{
			name: "vpa-off-with-bounds",
			xr: xr(obj{
				"providerVerticalPodAutoscaling": obj{"enabled": "no", "minCpu": "250m", "maxMemory": "3Gi"},
				"knative":                        obj{"enabled": "yes"},
			}),
			observed: knativeServes,
			expected: list{
				expect(objectType, "test-cp-upbound-runtime-config", manifest(obj{
					"spec": exact(obj{"capabilities": list{"FunctionKnativeRuntime"}}),
				})),
			},
		},

		// Without bounds there is no template.
		{
			name: "vpa-and-knative-merged",
			xr: xr(obj{
				"providerVerticalPodAutoscaling": obj{"enabled": "yes"},
				"knative":                        obj{"enabled": "yes"},
			}),
			observed: append(list{vpaDeployed}, knativeServes...),
			expected: list{
				expect(objectType, "test-cp-upbound-runtime-config", manifest(obj{
					"spec": exact(obj{"capabilities": list{"ProviderVPA", "FunctionKnativeRuntime"}}),
				})),
				expect(releaseType, "test-cp-uxp",
					uxpManagerArgs("--enable-provider-vpa", "--enable-knative-runtime")),
			},
		},

		{
			name: "with-knative",
			xr:   xrAs(obj{"name": "test-cp-xr"}, obj{"knative": obj{"enabled": "yes"}}),
			expected: list{
				expect(releaseType, "test-cp-certmanager", forProvider(obj{
					"chart": obj{"name": "cert-manager", "repository": "https://charts.jetstack.io"},
				})),
				expect(releaseType, "test-cp-knative-operator", forProvider(obj{
					"chart": obj{"name": "knative-operator", "repository": "https://knative.github.io/operator"},
				})),
			},
		},
	}
}

// autoscalerTemplate is what UXP makes the VerticalPodAutoscaler of every provider from, with these bounds for each
// container. The target is a placeholder: the CRD requires one.
func autoscalerTemplate(bounds obj) obj {
	return obj{"spec": obj{
		"targetRef": obj{"apiVersion": "apps/v1", "kind": "Deployment", "name": "provider"},
		"resourcePolicy": obj{
			"containerPolicies": list{merge(obj{"containerName": "*"}, bounds)},
		},
	}}
}
