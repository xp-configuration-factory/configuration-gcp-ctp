package main

import (
	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	helmv1beta1 "dev.upbound.io/models/io/crossplane/m/helm/v1beta1"
)

// certManager is installed on every control plane, with or without a license.
// Knative needs it, and Argo CD for the certificate of its UI.
type certManager struct{ noValidate }

func (certManager) Build(in *input) (built, error) {
	resources, err := toComposedResources(in, map[resource.Name]any{
		keyCertManagerRelease: release(in, readyOnceDeployed(in, keyCertManagerRelease), &helmv1beta1.ReleaseSpecForProvider{
			Chart:               chart("cert-manager", "https://charts.jetstack.io", certManagerVersion),
			Namespace:           ptr.To("cert-manager"),
			SkipCreateNamespace: ptr.To(false),
			Wait:                ptr.To(true),
			Set:                 &[]helmv1beta1.ReleaseSpecForProviderSetItem{{Name: ptr.To("crds.enabled"), Value: ptr.To("true")}},
		}),
	})
	return built{resources: resources}, err
}
