package main

import (
	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	helmv1beta1 "dev.upbound.io/models/io/crossplane/m/helm/v1beta1"
)

const knativeServingNamespace = "knative-serving"

// knative is Knative Serving, on which UXP runs functions that scale to zero.
type knative struct{ noValidate }

func (knative) Build(in *input) (built, error) {
	if !in.knative.enabled {
		return built{}, nil
	}
	models := map[resource.Name]any{
		keyKnativeOperatorRelease: knativeOperatorRelease(in),
		// The operator doesn't create the namespace.
		keyKnativeServingNamespace: object(in, map[string]any{
			"apiVersion": "v1",
			"kind":       "Namespace",
			"metadata":   map[string]any{"name": knativeServingNamespace},
		}),
		keyKnativeServing: object(in, map[string]any{
			"apiVersion": "operator.knative.dev/v1beta1",
			"kind":       "KnativeServing",
			"metadata":   map[string]any{"name": "knative-serving", "namespace": knativeServingNamespace},
			"spec": map[string]any{
				"config": map[string]any{
					"network": map[string]any{"auto-tls": "Enabled", "http-protocol": "Redirected"},
				},
			},
		}),
	}
	var messages []string
	if !in.licensed {
		messages = gate(in, models, false, licenseReady,
			keyKnativeOperatorRelease, keyKnativeServingNamespace, keyKnativeServing)
	} else {
		messages = gate(in, models, in.knativeInstallable, deployment(keyCertManagerRelease, keyKnativeOperatorRelease),
			keyKnativeServingNamespace, keyKnativeServing)
	}
	resources, err := toComposedResources(in, models)
	return built{resources: resources, messages: messages}, err
}

// knativeOperatorRelease is installed once and then left alone.
//
// The chart has an empty Secret for the certificates of the operator's webhook,
// which the operator fills. provider-helm would see that as drift and upgrade the
// release, which empties the Secret, and so on every 25 seconds. Without Update
// it only observes. Without Delete the operator goes on running when the XR is
// gone. For another version of the chart, delete the Release and let it be created
// again.
func knativeOperatorRelease(in *input) *helmv1beta1.Release {
	r := release(in, readyOnceDeployed(in, keyKnativeOperatorRelease), &helmv1beta1.ReleaseSpecForProvider{
		Chart:               chart("knative-operator", "https://knative.github.io/operator", knativeOperatorVersion),
		Namespace:           ptr.To("default"),
		SkipCreateNamespace: ptr.To(false),
		Wait:                ptr.To(true),
	})
	r.Spec.ManagementPolicies = policyItems[helmv1beta1.ReleaseSpecManagementPoliciesItem]([]string{"Create", "Observe"})
	return r
}
