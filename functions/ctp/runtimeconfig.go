package main

import "github.com/crossplane/function-sdk-go/resource"

// runtimeConfig tells UXP which features its packages can use. There is one
// UpboundRuntimeConfig for all of them.
type runtimeConfig struct{ noValidate }

func (runtimeConfig) Build(in *input) (built, error) {
	if !in.vpa.enabled && !in.knative.enabled {
		return built{}, nil
	}
	var capabilities []any
	if in.vpa.enabled && in.deployed[keyVPARelease] {
		capabilities = append(capabilities, "ProviderVPA")
	}
	if in.knative.enabled && in.knativeServes {
		capabilities = append(capabilities, "FunctionKnativeRuntime")
	}
	if len(capabilities) == 0 {
		return built{messages: []string{"upbound-runtime-config: composed once vpa-release is deployed or knative-serving-cr serves"}}, nil
	}
	resources, err := toComposedResources(in, map[resource.Name]any{
		keyRuntimeConfig: object(in, map[string]any{
			"apiVersion": "pkg.upbound.io/v1beta1",
			"kind":       "UpboundRuntimeConfig",
			"metadata":   map[string]any{"name": "default"},
			"spec":       map[string]any{"capabilities": capabilities},
		}),
	})
	return built{resources: resources}, err
}
