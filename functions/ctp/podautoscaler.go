package main

import (
	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	helmv1beta1 "dev.upbound.io/models/io/crossplane/m/helm/v1beta1"
)

// podAutoscaler is the Vertical Pod Autoscaler for UXP's providers. GKE brings
// the metrics-server that it needs. GKE's own autoscaler stays off: this chart is
// the one that UXP expects.
type podAutoscaler struct{ noValidate }

func (podAutoscaler) Build(in *input) (built, error) {
	if !in.vpa.enabled {
		return built{}, nil
	}
	if !in.licensed {
		return built{messages: []string{"vpa-release: " + waitsForLicense}}, nil
	}
	resources, err := toComposedResources(in, map[resource.Name]any{
		keyVPARelease: release(in, nil, &helmv1beta1.ReleaseSpecForProvider{
			Chart:               chart("vpa", "https://charts.fairwinds.com/stable", vpaVersion),
			Namespace:           ptr.To("kube-system"),
			SkipCreateNamespace: ptr.To(false),
			Wait:                ptr.To(true),
		}),
	})
	return built{resources: resources}, err
}
