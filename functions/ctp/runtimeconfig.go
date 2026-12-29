package main

import (
	"slices"

	"github.com/crossplane/function-sdk-go/resource"
)

// runtimeConfig tells UXP which features its packages can use. There is one
// UpboundRuntimeConfig for all of them.
type runtimeConfig struct{ noValidate }

func (runtimeConfig) Build(in *input) (built, error) {
	if !in.vpa.enabled && !in.knative.enabled {
		return built{}, nil
	}
	// A feature that is on stays on until the user switches it off.
	on := in.observedStrings(keyRuntimeConfig, "spec.forProvider.manifest.spec.capabilities")
	var capabilities []any
	if in.vpa.enabled && (in.deployed[keyVPARelease] || slices.Contains(on, "ProviderVPA")) {
		capabilities = append(capabilities, "ProviderVPA")
	}
	if in.knative.enabled && (in.knativeServes || slices.Contains(on, "FunctionKnativeRuntime")) {
		capabilities = append(capabilities, "FunctionKnativeRuntime")
	}
	manifest := map[string]any{
		"apiVersion": "pkg.upbound.io/v1beta1",
		"kind":       "UpboundRuntimeConfig",
		"metadata":   map[string]any{"name": "default"},
	}
	// One that is there can be without a feature: the only one that was on is
	// switched off, and the other isn't installed yet. provider-kubernetes gets
	// stuck on a manifest with an empty spec.
	if len(capabilities) > 0 {
		manifest["spec"] = map[string]any{"capabilities": capabilities}
	}
	models := map[resource.Name]any{keyRuntimeConfig: object(in, manifest)}
	messages := gate(in, models, len(capabilities) > 0, "vpa-release is deployed or knative-serving-cr serves", keyRuntimeConfig)
	resources, err := toComposedResources(in, models)
	return built{resources: resources, messages: messages}, err
}
