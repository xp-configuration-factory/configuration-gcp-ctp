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
	spec := map[string]any{}
	if in.vpa.enabled && (in.deployed[keyVPARelease] || slices.Contains(on, "ProviderVPA")) {
		capabilities = append(capabilities, "ProviderVPA")
		if template := autoscalerTemplate(in.vpa); template != nil {
			spec["verticalPodAutoscalerTemplate"] = template
		}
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
		spec["capabilities"] = capabilities
		manifest["spec"] = spec
	}
	models := map[resource.Name]any{keyRuntimeConfig: object(in, manifest)}
	messages := gate(in, models, len(capabilities) > 0, "vpa-release is deployed or knative-serving-cr serves", keyRuntimeConfig)
	resources, err := toComposedResources(in, models)
	return built{resources: resources, messages: messages}, err
}

// autoscalerTemplate has the bounds for what UXP's VerticalPodAutoscalers give
// each container of a provider. It is nil without any.
func autoscalerTemplate(p autoscalingParameters) map[string]any {
	policy := map[string]any{}
	if len(p.minAllowed) > 0 {
		policy["minAllowed"] = p.minAllowed
	}
	if len(p.maxAllowed) > 0 {
		policy["maxAllowed"] = p.maxAllowed
	}
	if len(policy) == 0 {
		return nil
	}
	policy["containerName"] = "*"
	return map[string]any{"spec": map[string]any{
		// The CRD requires a target. This is the placeholder in UXP's documentation,
		// which shows an autoscaler per provider for it.
		"targetRef":      map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "name": "provider"},
		"resourcePolicy": map[string]any{"containerPolicies": []any{policy}},
	}}
}
