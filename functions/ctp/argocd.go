package main

import (
	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	helmv1beta1 "dev.upbound.io/models/io/crossplane/m/helm/v1beta1"
)

const (
	argoCDNamespace = "argocd"
	// argoCDHelmRelease is fixed, because the chart names the Service of the
	// server after it.
	argoCDHelmRelease   = "argocd"
	argoCDServerService = "argocd-server"
	argoCDGatewayName   = "argocd"
	argoCDListener      = "https"
	argoCDIssuerName    = "argocd-selfsigned"
	argoCDTLSSecret     = "argocd-server-tls"
)

// argoCD is Argo CD with its UI behind a Gateway, and a root Application that
// installs what a Git repository says.
type argoCD struct{ noValidate }

func (argoCD) Build(in *input) (built, error) {
	if !in.argoCD.enabled {
		return built{}, nil
	}
	models := map[resource.Name]any{keyArgoCDRelease: argoCDRelease(in)}
	var messages []string
	if in.deployed[keyEnvoyGatewayRelease] {
		models[keyArgoCDGateway] = object(in, argoCDGateway(in))
		models[keyArgoCDRoute] = object(in, argoCDRoute(in))
	} else {
		messages = append(messages, waitsForDeployment("argocd-gateway and argocd-httproute", keyEnvoyGatewayRelease))
	}
	if in.deployed[keyCertManagerRelease] {
		models[keyArgoCDIssuer] = object(in, argoCDIssuer())
		models[keyArgoCDCertificate] = object(in, argoCDCertificate(in))
	} else {
		messages = append(messages, waitsForDeployment("argocd-issuer and argocd-cert", keyCertManagerRelease))
	}
	if in.deployed[keyArgoCDRelease] {
		models[keyArgoCDApplication] = object(in, argoCDApplication(in))
	} else {
		messages = append(messages, waitsForDeployment(string(keyArgoCDApplication), keyArgoCDRelease))
	}
	resources, err := toComposedResources(in, models)

	edges := []usageEdge{clusterOutlives("usage-argocd-gke", keyArgoCDRelease,
		"ArgoCD Release must finish uninstalling before the GKE cluster is deleted")}
	for _, key := range []resource.Name{
		keyArgoCDIssuer, keyArgoCDCertificate, keyArgoCDGateway, keyArgoCDRoute, keyArgoCDApplication,
	} {
		edges = append(edges, clusterOutlives("usage-"+key+"-gke", key,
			"ArgoCD "+string(key)+" Object must be removed before the GKE cluster is deleted"))
	}
	return built{resources: resources, messages: messages, edges: edges}, err
}

func argoCDRelease(in *input) *helmv1beta1.Release {
	annotations := readyOnceDeployed(in, keyArgoCDRelease)
	annotations[externalNameAnnotation] = argoCDHelmRelease
	return release(in, annotations, &helmv1beta1.ReleaseSpecForProvider{
		Chart:               chart("argo-cd", "https://argoproj.github.io/argo-helm", argoCDVersion),
		Namespace:           ptr.To(argoCDNamespace),
		SkipCreateNamespace: ptr.To(false),
		Wait:                ptr.To(true),
		// TLS ends at the Gateway. A server that also wants TLS would redirect
		// for ever.
		Values: &map[string]any{"configs": map[string]any{"params": map[string]any{"server.insecure": true}}},
	})
}

func argoCDGateway(in *input) map[string]any {
	return map[string]any{
		"apiVersion": "gateway.networking.k8s.io/v1",
		"kind":       "Gateway",
		"metadata":   map[string]any{"name": argoCDGatewayName, "namespace": argoCDNamespace},
		"spec": map[string]any{
			"gatewayClassName": gatewayClassName,
			"listeners": []any{
				map[string]any{
					"name":          argoCDListener,
					"protocol":      "HTTPS",
					"port":          443,
					"hostname":      in.argoCD.hostname,
					"allowedRoutes": map[string]any{"namespaces": map[string]any{"from": "Same"}},
					"tls": map[string]any{
						"mode":            "Terminate",
						"certificateRefs": []any{map[string]any{"name": argoCDTLSSecret}},
					},
				},
			},
		},
	}
}

func argoCDRoute(in *input) map[string]any {
	return map[string]any{
		"apiVersion": "gateway.networking.k8s.io/v1",
		"kind":       "HTTPRoute",
		"metadata":   map[string]any{"name": argoCDServerService, "namespace": argoCDNamespace},
		"spec": map[string]any{
			"parentRefs": []any{map[string]any{"name": argoCDGatewayName, "sectionName": argoCDListener}},
			"hostnames":  []any{in.argoCD.hostname},
			"rules": []any{
				map[string]any{"backendRefs": []any{map[string]any{"name": argoCDServerService, "port": 80}}},
			},
		},
	}
}

// argoCDIssuer signs the certificate of the UI itself. A certificate for a public
// host name isn't issued here.
func argoCDIssuer() map[string]any {
	return map[string]any{
		"apiVersion": "cert-manager.io/v1",
		"kind":       "ClusterIssuer",
		"metadata":   map[string]any{"name": argoCDIssuerName},
		"spec":       map[string]any{"selfSigned": map[string]any{}},
	}
}

func argoCDCertificate(in *input) map[string]any {
	return map[string]any{
		"apiVersion": "cert-manager.io/v1",
		"kind":       "Certificate",
		"metadata":   map[string]any{"name": "argocd-server-cert", "namespace": argoCDNamespace},
		"spec": map[string]any{
			"secretName": argoCDTLSSecret,
			"dnsNames":   []any{in.argoCD.hostname},
			"issuerRef":  map[string]any{"name": argoCDIssuerName, "kind": "ClusterIssuer"},
		},
	}
}

func argoCDApplication(in *input) map[string]any {
	return map[string]any{
		"apiVersion": "argoproj.io/v1alpha1",
		"kind":       "Application",
		"metadata":   map[string]any{"name": "root", "namespace": argoCDNamespace},
		"spec": map[string]any{
			"project": "default",
			"source":  map[string]any{"repoURL": in.argoCD.url, "path": ".", "targetRevision": "HEAD"},
			"destination": map[string]any{
				"server":    "https://kubernetes.default.svc",
				"namespace": "default",
			},
			"syncPolicy": map[string]any{"automated": map[string]any{"prune": true, "selfHeal": true}},
		},
	}
}
