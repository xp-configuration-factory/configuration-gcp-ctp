package main

import (
	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	helmv1beta1 "dev.upbound.io/models/io/crossplane/m/helm/v1beta1"
)

const (
	gatewayClassName      = "eg"
	envoyProxyName        = "eg-proxy"
	envoyGatewayNamespace = "envoy-gateway-system"
)

// envoyGateway is the Gateway API data plane of the add-ons. It creates no load
// balancer in GCP before there is a Gateway. The chart brings the CRDs of the
// Gateway API and of the EnvoyProxy.
type envoyGateway struct{ noValidate }

func (envoyGateway) Build(in *input) (built, error) {
	if !in.needsGateway() {
		return built{}, nil
	}
	models := map[resource.Name]any{
		keyEnvoyGatewayRelease: release(in, nil, &helmv1beta1.ReleaseSpecForProvider{
			// There is only an OCI registry.
			Chart:               chart("gateway-helm", "oci://docker.io/envoyproxy", envoyGatewayVersion),
			Namespace:           ptr.To(envoyGatewayNamespace),
			SkipCreateNamespace: ptr.To(false),
			Wait:                ptr.To(true),
		}),
		keyEnvoyProxy:   object(in, envoyProxy()),
		keyGatewayClass: object(in, gatewayClass()),
	}
	messages := gate(in, models, in.deployed[keyEnvoyGatewayRelease], deployment(keyEnvoyGatewayRelease),
		keyEnvoyProxy, keyGatewayClass)
	resources, err := toComposedResources(in, models)
	return built{
		resources: resources,
		messages:  messages,
		edges: []usageEdge{
			clusterOutlives("usage-envoy-gateway-gke", keyEnvoyGatewayRelease,
				"Envoy Gateway Release must finish uninstalling before the GKE cluster is deleted"),
			clusterOutlives("usage-envoy-proxy-config-gke", keyEnvoyProxy,
				"Envoy Gateway envoy-proxy-config Object must be removed before the GKE cluster is deleted"),
			clusterOutlives("usage-gateway-class-gke", keyGatewayClass,
				"Envoy Gateway gateway-class Object must be removed before the GKE cluster is deleted"),
			// Only Envoy Gateway removes the finalizer of its GatewayClass.
			{
				Key: "usage-envoy-gateway-gateway-class", Of: keyEnvoyGatewayRelease, By: keyGatewayClass,
				Reason: "Envoy Gateway must outlive its gateway-class Object so it can finalize it",
			},
		},
	}, err
}

// envoyProxy gives every Gateway a Service of type LoadBalancer, for which GKE
// makes an external passthrough Network Load Balancer by itself.
func envoyProxy() map[string]any {
	return map[string]any{
		"apiVersion": "gateway.envoyproxy.io/v1alpha1",
		"kind":       "EnvoyProxy",
		"metadata":   map[string]any{"name": envoyProxyName, "namespace": envoyGatewayNamespace},
		"spec": map[string]any{
			"provider": map[string]any{
				"type": "Kubernetes",
				"kubernetes": map[string]any{
					"envoyService": map[string]any{"type": "LoadBalancer"},
				},
			},
		},
	}
}

func gatewayClass() map[string]any {
	return map[string]any{
		"apiVersion": "gateway.networking.k8s.io/v1",
		"kind":       "GatewayClass",
		"metadata":   map[string]any{"name": gatewayClassName},
		"spec": map[string]any{
			"controllerName": "gateway.envoyproxy.io/gatewayclass-controller",
			"parametersRef": map[string]any{
				"group":     "gateway.envoyproxy.io",
				"kind":      "EnvoyProxy",
				"name":      envoyProxyName,
				"namespace": envoyGatewayNamespace,
			},
		},
	}
}
