package main

// Everything that the XR with every add-on on composes: 55 resources, each written out whole with its name, annotations
// and spec. The cases that render it are in full.go.

import "fmt"

const fullNamespace = "platform"

// These reach the Network and the GKE, and nothing else.
var fullPolicies = list{"Observe", "Create", "Update", "LateInitialize"}

var fullParameters = obj{
	"id":                 "my-ctp",
	"location":           "europe-west4",
	"project":            "platform-prod",
	"providerConfigName": "gcp-platform",
	"version":            "1.33",
	"nodes":              obj{"count": 5, "machineType": "n2-standard-8"},
	"uxp":                obj{"version": "2.3.0-up.2"},
	"backup": obj{
		"enabled":        "yes",
		"location":       "my-ctp-backups",
		"retainOnDelete": "no",
		"schedule":       "0 4 * * *",
		"installFrom":    obj{"location": "old-ctp-backups", "name": "old-ctp-042"},
	},
	"license": obj{"secretRef": obj{"name": "uxp-license-my-ctp", "namespace": "licenses"}},
	"providerVerticalPodAutoscaling": obj{
		"enabled":   "yes",
		"minCpu":    "150m",
		"maxCpu":    "3",
		"minMemory": "120Mi",
		"maxMemory": "3500Mi",
	},
	"knative": obj{"enabled": "yes"},
	// The strategy reaches nothing.
	"k8gb": obj{
		"enabled":       "yes",
		"dnsZone":       "gslb.apps.example.org",
		"parentZone":    "example.org",
		"clusterGeoTag": "eu-one",
		"strategy":      "roundRobin",
	},
	"argocd": obj{
		"enabled":  "yes",
		"hostname": "argocd.example.org",
		"url":      "https://git.example.org/apps",
	},
	"managementPolicies": fullPolicies,
}

// composed is a composed resource. spec is what the function writes when every gate is open.
type composed struct {
	ref
	annotations obj
	spec        obj
}

// catalog is the composed resources by their composition resource names, in a fixed order.
type catalog struct {
	keys  []string
	byKey map[string]composed
}

// option changes one thing about a resource that differs from the others of its sort.
type option func(*composed)

// withSpec sets the field at a path in the spec, "a.b".
func withSpec(path string, value any) option {
	return func(r *composed) { r.spec = set(r.spec, path, value) }
}

func withExternalName(name string) option {
	return func(r *composed) { r.annotations = merge(r.annotations, obj{externalName: name}) }
}

func (c *catalog) add(key string, r ref, spec obj, opts ...option) {
	if _, ok := c.byKey[key]; ok {
		panic("resource " + key + " is there twice")
	}
	added := composed{ref: r, annotations: obj{resourceName: key}, spec: spec}
	for _, opt := range opts {
		opt(&added)
	}
	c.keys = append(c.keys, key)
	c.byKey[key] = added
}

func (c *catalog) get(key string) composed {
	r, ok := c.byKey[key]
	if !ok {
		panic("no resource " + key)
	}
	return r
}

// inGCP adds a managed resource.
func (c *catalog) inGCP(key string, r ref, provider obj, opts ...option) {
	c.add(key, r, obj{
		"providerConfigRef": obj{"kind": "ProviderConfig", "name": "gcp-platform"},
		"forProvider":       provider,
	}, opts...)
}

// inCluster adds an object in the new cluster.
func (c *catalog) inCluster(key, name string, m obj, opts ...option) {
	c.add(key, objectRef(name), obj{
		"providerConfigRef": obj{"kind": "ProviderConfig", "name": "my-ctp"},
		"forProvider":       obj{"manifest": m},
	}, opts...)
}

// chart adds a Helm release in the new cluster. provider has the rest of its forProvider.
func (c *catalog) chart(key, name, chartName, repository string, provider obj, opts ...option) {
	c.add(key, releaseRef(name), obj{
		"providerConfigRef": obj{"kind": "ProviderConfig", "name": "my-ctp"},
		"forProvider": merge(obj{
			"chart":               obj{"name": chartName, "repository": repository, "version": anyValue{}},
			"skipCreateNamespace": false,
			"wait":                true,
		}, provider),
	}, opts...)
}

// usage adds a Usage: `of` isn't deleted before `by` is gone.
func (c *catalog) usage(key string, of, by ref, reason string) {
	c.add(key, ref{usageType, "my-ctp-" + key}, obj{
		"of": obj{
			"apiVersion":  of.apiVersion,
			"kind":        of.kind,
			"resourceRef": obj{"name": of.name, "namespace": fullNamespace},
		},
		"by":             obj{"apiVersion": by.apiVersion, "kind": by.kind, "resourceRef": obj{"name": by.name}},
		"reason":         reason,
		"replayDeletion": true,
	})
}

func releaseRef(name string) ref { return ref{releaseType, name} }
func objectRef(name string) ref  { return ref{objectType, name} }

var (
	fullNetwork = ref{networkType, "my-ctp"}
	fullGKE     = ref{gkeType, "my-ctp"}
	fullAddress = ref{addressType, "my-ctp-k8gb-address"}
)

var fullResources = composeFull()

func composeFull() *catalog {
	c := &catalog{byKey: map[string]composed{}}
	addCluster(c)
	addBackup(c)
	addBackupAccess(c)
	addLicensedFeatures(c)
	addEnvoyGateway(c)
	addK8gb(c)
	addArgoCD(c)
	addUsages(c)
	if len(c.keys) != 55 {
		panic(fmt.Sprintf("%d resources, not 55", len(c.keys)))
	}
	return c
}

// The cluster, UXP and cert-manager.
func addCluster(c *catalog) {
	c.add("network", fullNetwork, parameters(obj{
		"id":                 "my-ctp",
		"region":             "europe-west4",
		"providerConfigName": "gcp-platform",
		"managementPolicies": fullPolicies,
	}))
	c.add("gke", fullGKE, parameters(obj{
		"id":                 "my-ctp",
		"project":            "platform-prod",
		"region":             "europe-west4",
		"providerConfigName": "gcp-platform",
		"managementPolicies": fullPolicies,
		"version":            "1.33",
		"workloadIdentity":   obj{"enabled": true},
		"nodes":              obj{"count": 5, "instanceType": "n2-standard-8"},
	}))
	c.chart("uxp-release", "my-ctp-uxp", "crossplane", "oci://xpkg.upbound.io/upbound", obj{
		"namespace":   "crossplane-system",
		"waitTimeout": "20m",
		"values": obj{"upbound": obj{"manager": obj{
			"metering":          uxpMetering,
			"customAnnotations": actsAs(fullBackupEmail),
		}}},
	}, withSpec("forProvider.chart.version", "2.3.0-up.2"))
	c.chart("certmanager-release", "my-ctp-certmanager", "cert-manager", "https://charts.jetstack.io", obj{
		"namespace": "cert-manager",
		"set":       list{obj{"name": "crds.enabled", "value": "true"}},
	})
}

// The backup. The bucket goes with the XR, since retainOnDelete is "no".
func addBackup(c *catalog) {
	c.inGCP("backup-bucket", ref{bucketType, "my-ctp-backups"}, obj{
		"project":                  "platform-prod",
		"location":                 "europe-west4",
		"uniformBucketLevelAccess": true,
		"forceDestroy":             true,
	}, withExternalName("my-ctp-backups"), withSpec("managementPolicies", list{"*"}))
	c.inCluster("backup-config", "my-ctp-backup-config", obj{
		"apiVersion": "admin.uxp.upbound.io/v1beta1",
		"kind":       "BackupConfig",
		"metadata":   obj{"name": "my-ctp-backup"},
		"spec": obj{"objectStorage": obj{
			"provider":    "GCP",
			"bucket":      "my-ctp-backups",
			"credentials": obj{"source": "InjectedIdentity"},
		}},
	})
	c.inCluster("backup-rbac", "my-ctp-backup-rbac", obj{
		"apiVersion": "rbac.authorization.k8s.io/v1",
		"kind":       "ClusterRole",
		"metadata":   obj{"name": "upbound-backup-storeconfigs"},
		"rules": list{obj{
			"apiGroups": list{"secrets.crossplane.io"},
			"resources": list{"storeconfigs"},
			"verbs":     list{"get", "list"},
		}},
	})
	c.inCluster("backup-rbac-binding", "my-ctp-backup-rbac-binding", obj{
		"apiVersion": "rbac.authorization.k8s.io/v1",
		"kind":       "ClusterRoleBinding",
		"metadata":   obj{"name": "upbound-backup-storeconfigs"},
		"roleRef": obj{
			"apiGroup": "rbac.authorization.k8s.io",
			"kind":     "ClusterRole",
			"name":     "upbound-backup-storeconfigs",
		},
		"subjects": list{obj{
			"kind":      "ServiceAccount",
			"name":      "upbound-controller-manager",
			"namespace": "crossplane-system",
		}},
	})
	c.inCluster("backup-schedule", "my-ctp-backup-schedule", obj{
		"apiVersion": "admin.uxp.upbound.io/v1beta1",
		"kind":       "BackupSchedule",
		"metadata":   obj{"name": "my-ctp-schedule"},
		"spec": obj{
			"schedule":  "0 4 * * *",
			"configRef": obj{"name": "my-ctp-backup"},
			"excludedResources": list{
				"backups.admin.uxp.upbound.io",
				"backupschedules.admin.uxp.upbound.io",
				"restores.admin.uxp.upbound.io",
			},
		},
	})
	c.inCluster("backup-restore", "my-ctp-backup-restore", obj{
		"apiVersion": "admin.uxp.upbound.io/v1beta1",
		"kind":       "Restore",
		"metadata":   obj{"name": "my-ctp-restore"},
		"spec":       obj{"configRef": obj{"name": "my-ctp-backup-source"}, "backupName": "old-ctp-042"},
	}, withSpec("managementPolicies", list{"Observe", "Create"}))
	c.inCluster("backup-source-config", "my-ctp-backup-source-config", obj{
		"apiVersion": "admin.uxp.upbound.io/v1beta1",
		"kind":       "BackupConfig",
		"metadata":   obj{"name": "my-ctp-backup-source"},
		"spec": obj{"objectStorage": obj{
			"provider":    "GCP",
			"bucket":      "old-ctp-backups",
			"credentials": obj{"source": "InjectedIdentity"},
		}},
	})
}

const fullBackupEmail = "my-ctp-backup@platform-prod.iam.gserviceaccount.com"

// UXP's access to the bucket and to the one it restores from, through GKE Workload Identity.
func addBackupAccess(c *catalog) {
	c.inGCP("backup-identity", ref{serviceAccountType, "my-ctp-backup-identity"}, obj{
		"project":     "platform-prod",
		"displayName": "UXP backup identity for my-ctp",
	}, withExternalName("my-ctp-backup"))
	c.inGCP("backup-wi-binding", ref{serviceAccountMemberType, "my-ctp-backup-wi-binding"}, obj{
		"serviceAccountId": "projects/platform-prod/serviceAccounts/" + fullBackupEmail,
		"role":             "roles/iam.workloadIdentityUser",
		"member":           "serviceAccount:platform-prod.svc.id.goog[crossplane-system/upbound-controller-manager]",
	})
	c.inGCP("backup-bucket-role", ref{bucketMemberType, "my-ctp-backup-bucket-role"}, obj{
		"bucket": "my-ctp-backups",
		"role":   "roles/storage.objectAdmin",
		"member": "serviceAccount:" + fullBackupEmail,
	})
	// The bucket belongs to another control plane. It is only read.
	c.inGCP("backup-source-role", ref{bucketMemberType, "my-ctp-backup-source-role"}, obj{
		"bucket": "old-ctp-backups",
		"role":   "roles/storage.objectViewer",
		"member": "serviceAccount:" + fullBackupEmail,
	})
	// Both patch what the chart of UXP installed, so neither may delete it.
	neverDeleted := withSpec("managementPolicies", list{"Observe", "Create", "Update", "LateInitialize"})
	c.inCluster("backup-sa", "my-ctp-backup-sa", obj{
		"apiVersion": "v1",
		"kind":       "ServiceAccount",
		"metadata": obj{
			"name":        "upbound-controller-manager",
			"namespace":   "crossplane-system",
			"annotations": actsAs(fullBackupEmail),
		},
	}, neverDeleted)
	c.inCluster("controller-restart", "my-ctp-controller-restart", obj{
		"apiVersion": "apps/v1",
		"kind":       "Deployment",
		"metadata": obj{
			"name":        "upbound-controller-manager",
			"namespace":   "crossplane-system",
			"annotations": obj{"kubectl.kubernetes.io/restartedAt": "{{ now }}"},
		},
	}, neverDeleted)
}

// The license, and the UXP features that need one.
func addLicensedFeatures(c *catalog) {
	c.inCluster("uxp-license-secret", "my-ctp-uxp-license-secret", obj{
		"apiVersion": "v1",
		"kind":       "Secret",
		"metadata":   obj{"name": "uxp-license-my-ctp", "namespace": "crossplane-system"},
		"type":       "Opaque",
		"data":       obj{},
	}, withSpec("references", list{obj{
		"patchesFrom": obj{
			"apiVersion": "v1",
			"kind":       "Secret",
			"name":       "uxp-license-my-ctp",
			"namespace":  "licenses",
			"fieldPath":  `data["license.json"]`,
		},
		"toFieldPath": `data["license.json"]`,
	}}))
	c.inCluster("uxp-license", "my-ctp-uxp-license", obj{
		"apiVersion": "licensing.upbound.io/v1alpha1",
		"kind":       "License",
		"metadata":   obj{"name": "uxp"},
		"spec":       obj{"secretRef": obj{"name": "uxp-license-my-ctp", "namespace": "crossplane-system"}},
	})
	c.chart("vpa-release", "my-ctp-vpa", "vpa", "https://charts.fairwinds.com/stable",
		obj{"namespace": "kube-system"})
	c.chart("knative-operator-release", "my-ctp-knative-operator",
		"knative-operator", "https://knative.github.io/operator",
		obj{"namespace": "default"}, withSpec("managementPolicies", list{"Create", "Observe"}))
	c.inCluster("knative-serving-ns", "my-ctp-knative-serving-ns", obj{
		"apiVersion": "v1",
		"kind":       "Namespace",
		"metadata":   obj{"name": "knative-serving"},
	})
	c.inCluster("knative-serving-cr", "my-ctp-knative-serving-cr", obj{
		"apiVersion": "operator.knative.dev/v1beta1",
		"kind":       "KnativeServing",
		"metadata":   obj{"name": "knative-serving", "namespace": "knative-serving"},
		"spec": obj{"config": obj{"network": obj{
			"auto-tls":      "Enabled",
			"http-protocol": "Redirected",
		}}},
	})
	c.inCluster("upbound-runtime-config", "my-ctp-upbound-runtime-config", obj{
		"apiVersion": "pkg.upbound.io/v1beta1",
		"kind":       "UpboundRuntimeConfig",
		"metadata":   obj{"name": "default"},
		"spec": obj{
			"capabilities": list{"ProviderVPA"},
			"verticalPodAutoscalerTemplate": autoscalerTemplate(obj{
				"minAllowed": obj{"cpu": "150m", "memory": "120Mi"},
				"maxAllowed": obj{"cpu": "3", "memory": "3500Mi"},
			}),
		},
	})
}

func addEnvoyGateway(c *catalog) {
	c.chart("envoy-gateway-release", "my-ctp-envoy-gateway", "gateway-helm", "oci://docker.io/envoyproxy",
		obj{"namespace": "envoy-gateway-system"})
	c.inCluster("envoy-proxy-config", "my-ctp-envoy-proxy-config", obj{
		"apiVersion": "gateway.envoyproxy.io/v1alpha1",
		"kind":       "EnvoyProxy",
		"metadata":   obj{"name": "eg-proxy", "namespace": "envoy-gateway-system"},
		"spec": obj{"provider": obj{
			"type":       "Kubernetes",
			"kubernetes": obj{"envoyService": obj{"type": "LoadBalancer"}},
		}},
	})
	c.inCluster("gateway-class", "my-ctp-gateway-class", obj{
		"apiVersion": "gateway.networking.k8s.io/v1",
		"kind":       "GatewayClass",
		"metadata":   obj{"name": "eg"},
		"spec": obj{
			"controllerName": "gateway.envoyproxy.io/gatewayclass-controller",
			"parametersRef": obj{
				"group":     "gateway.envoyproxy.io",
				"kind":      "EnvoyProxy",
				"name":      "eg-proxy",
				"namespace": "envoy-gateway-system",
			},
		},
	})
}

// k8gb: one reserved address, on the load balancers of both CoreDNS Services.
func addK8gb(c *catalog) {
	c.inGCP("k8gb-address", fullAddress, obj{
		"addressType": "EXTERNAL",
		"region":      "europe-west4",
		"networkTier": "PREMIUM",
	})
	c.chart("k8gb-release", "my-ctp-k8gb", "k8gb", "https://www.k8gb.io", obj{
		"namespace": "k8gb",
		"values": obj{
			"k8gb": obj{
				"deployCrds":             true,
				"deployRbac":             true,
				"clusterGeoTag":          "eu-one",
				"extGslbClustersGeoTags": "",
				"dnsZones": list{obj{
					"loadBalancedZone": "gslb.apps.example.org",
					"parentZone":       "example.org",
				}},
				"edgeDNSServers": list{"1.1.1.1"},
			},
			"extdns":  obj{"enabled": false},
			"coredns": coreDNSValues,
		},
	}, withExternalName("k8gb"), withSpec("rollbackLimit", 3))
	// Without the label app.kubernetes.io/name: k8gb takes the first Service that has it for its own.
	c.inCluster("k8gb-coredns-tcp", "my-ctp-k8gb-coredns-tcp", coreDNSTCPService,
		withSpec("readiness", coreDNSTCPReadiness))
	c.inCluster("k8gb-coredns-observe", "my-ctp-k8gb-coredns", obj{
		"apiVersion": "v1",
		"kind":       "Service",
		"metadata":   obj{"name": "k8gb-coredns", "namespace": "k8gb"},
	}, withSpec("managementPolicies", list{"Observe"}))
}

func addArgoCD(c *catalog) {
	c.chart("argocd-release", "my-ctp-argocd", "argo-cd", "https://argoproj.github.io/argo-helm", obj{
		"namespace": "argocd",
		"values":    obj{"configs": obj{"params": obj{"server.insecure": true}}},
	}, withExternalName("argocd"))
	c.inCluster("argocd-gateway", "my-ctp-argocd-gateway", obj{
		"apiVersion": "gateway.networking.k8s.io/v1",
		"kind":       "Gateway",
		"metadata":   obj{"name": "argocd", "namespace": "argocd"},
		"spec": obj{
			"gatewayClassName": "eg",
			"listeners": list{obj{
				"name":          "https",
				"protocol":      "HTTPS",
				"port":          443,
				"hostname":      "argocd.example.org",
				"allowedRoutes": obj{"namespaces": obj{"from": "Same"}},
				"tls": obj{
					"mode":            "Terminate",
					"certificateRefs": list{obj{"name": "argocd-server-tls"}},
				},
			}},
		},
	})
	c.inCluster("argocd-httproute", "my-ctp-argocd-httproute", obj{
		"apiVersion": "gateway.networking.k8s.io/v1",
		"kind":       "HTTPRoute",
		"metadata":   obj{"name": "argocd-server", "namespace": "argocd"},
		"spec": obj{
			"parentRefs": list{obj{"name": "argocd", "sectionName": "https"}},
			"hostnames":  list{"argocd.example.org"},
			"rules":      list{obj{"backendRefs": list{obj{"name": "argocd-server", "port": 80}}}},
		},
	})
	c.inCluster("argocd-issuer", "my-ctp-argocd-issuer", obj{
		"apiVersion": "cert-manager.io/v1",
		"kind":       "ClusterIssuer",
		"metadata":   obj{"name": "argocd-selfsigned"},
		"spec":       obj{"selfSigned": obj{}},
	})
	c.inCluster("argocd-cert", "my-ctp-argocd-cert", obj{
		"apiVersion": "cert-manager.io/v1",
		"kind":       "Certificate",
		"metadata":   obj{"name": "argocd-server-cert", "namespace": "argocd"},
		"spec": obj{
			"secretName": "argocd-server-tls",
			"dnsNames":   list{"argocd.example.org"},
			"issuerRef":  obj{"name": "argocd-selfsigned", "kind": "ClusterIssuer"},
		},
	})
	c.inCluster("argocd-app", "my-ctp-argocd-app", obj{
		"apiVersion": "argoproj.io/v1alpha1",
		"kind":       "Application",
		"metadata":   obj{"name": "root", "namespace": "argocd"},
		"spec": obj{
			"project": "default",
			"source": obj{
				"repoURL":        "https://git.example.org/apps",
				"path":           ".",
				"targetRevision": "HEAD",
			},
			"destination": obj{"server": "https://kubernetes.default.svc", "namespace": "default"},
			"syncPolicy":  obj{"automated": obj{"prune": true, "selfHeal": true}},
		},
	})
}

// The order of deletion. Nothing in the cluster outlives it, and it doesn't outlive the network.
func addUsages(c *catalog) {
	k8gb, coreDNSTCP := releaseRef("my-ctp-k8gb"), objectRef("my-ctp-k8gb-coredns-tcp")

	c.usage("usage-gke-network", fullNetwork, fullGKE,
		"GKE cluster must be fully deleted before the network is removed")
	c.usage("usage-release-gke", fullGKE, releaseRef("my-ctp-uxp"),
		"UXP Helm Release must finish uninstalling before the GKE cluster is deleted")
	c.usage("usage-envoy-gateway-gke", fullGKE, releaseRef("my-ctp-envoy-gateway"),
		"Envoy Gateway Release must finish uninstalling before the GKE cluster is deleted")
	c.usage("usage-envoy-proxy-config-gke", fullGKE, objectRef("my-ctp-envoy-proxy-config"),
		"Envoy Gateway envoy-proxy-config Object must be removed before the GKE cluster is deleted")
	c.usage("usage-gateway-class-gke", fullGKE, objectRef("my-ctp-gateway-class"),
		"Envoy Gateway gateway-class Object must be removed before the GKE cluster is deleted")
	c.usage("usage-k8gb-gke", fullGKE, k8gb,
		"k8gb Release must finish uninstalling before the GKE cluster is deleted")
	c.usage("usage-k8gb-coredns-gke", fullGKE, objectRef("my-ctp-k8gb-coredns"),
		"k8gb CoreDNS observe Object must be removed before the GKE cluster is deleted")
	c.usage("usage-k8gb-coredns-tcp-gke", fullGKE, coreDNSTCP,
		"k8gb CoreDNS TCP Service Object must be removed before the GKE cluster is deleted")
	c.usage("usage-argocd-gke", fullGKE, releaseRef("my-ctp-argocd"),
		"ArgoCD Release must finish uninstalling before the GKE cluster is deleted")
	c.usage("usage-argocd-issuer-gke", fullGKE, objectRef("my-ctp-argocd-issuer"),
		"ArgoCD argocd-issuer Object must be removed before the GKE cluster is deleted")
	c.usage("usage-argocd-cert-gke", fullGKE, objectRef("my-ctp-argocd-cert"),
		"ArgoCD argocd-cert Object must be removed before the GKE cluster is deleted")
	c.usage("usage-argocd-gateway-gke", fullGKE, objectRef("my-ctp-argocd-gateway"),
		"ArgoCD argocd-gateway Object must be removed before the GKE cluster is deleted")
	c.usage("usage-argocd-httproute-gke", fullGKE, objectRef("my-ctp-argocd-httproute"),
		"ArgoCD argocd-httproute Object must be removed before the GKE cluster is deleted")
	c.usage("usage-argocd-app-gke", fullGKE, objectRef("my-ctp-argocd-app"),
		"ArgoCD argocd-app Object must be removed before the GKE cluster is deleted")
	// Envoy Gateway outlives what its controller cleans up.
	c.usage("usage-envoy-gateway-gateway-class", releaseRef("my-ctp-envoy-gateway"), objectRef("my-ctp-gateway-class"),
		"Envoy Gateway must outlive its gateway-class Object so it can finalize it")
	c.usage("usage-envoy-gateway-argocd-gateway", releaseRef("my-ctp-envoy-gateway"), objectRef("my-ctp-argocd-gateway"),
		"Envoy Gateway must outlive the argocd-gateway Object so it can remove the proxy and the load balancer of the Gateway")
	// The address outlives the two load balancers that have it.
	c.usage("usage-k8gb-address-release", fullAddress, k8gb,
		"CoreDNS reserved Address must be released only after the k8gb Release (and its LB) is gone")
	c.usage("usage-k8gb-address-coredns-tcp", fullAddress, coreDNSTCP,
		"CoreDNS reserved Address must be released only after the TCP CoreDNS Service (and its LB) is gone")
}
