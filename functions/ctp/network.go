package main

import (
	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	gcpv1alpha1 "dev.upbound.io/models/io/upbound/platform/gcp/v1alpha1"
)

// network is the VPC network and its subnetwork, with the secondary ranges that
// GKE needs.
type network struct{ noValidate }

func (network) Build(in *input) (built, error) {
	resources, err := toComposedResources(in, map[resource.Name]any{
		keyNetwork: &gcpv1alpha1.Network{Spec: &gcpv1alpha1.NetworkSpec{Parameters: &gcpv1alpha1.NetworkSpecParameters{
			ID:                 ptr.To(in.id),
			Region:             ptr.To(in.location),
			ProviderConfigName: ptr.To(in.providerConfigName),
			ManagementPolicies: policyItems[gcpv1alpha1.NetworkSpecParametersManagementPoliciesItem](in.managementPolicies),
		}}},
	})
	return built{resources: resources}, err
}
