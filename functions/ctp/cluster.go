package main

import (
	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	gcpv1alpha1 "dev.upbound.io/models/io/upbound/platform/gcp/v1alpha1"
)

// cluster is the GKE cluster, with the ProviderConfigs for what is installed in
// it.
type cluster struct{ noValidate }

func (cluster) Build(in *input) (built, error) {
	resources, err := toComposedResources(in, map[resource.Name]any{
		keyCluster: &gcpv1alpha1.GKE{Spec: &gcpv1alpha1.GKESpec{Parameters: &gcpv1alpha1.GKESpecParameters{
			ID:                 ptr.To(in.id),
			Project:            ptr.To(in.project),
			Region:             ptr.To(in.location),
			ProviderConfigName: ptr.To(in.providerConfigName),
			ManagementPolicies: policyItems[gcpv1alpha1.GKESpecParametersManagementPoliciesItem](in.managementPolicies),
			Version:            ptr.To(gcpv1alpha1.GKESpecParametersVersion(in.kubernetesVersion)),
			// The backups reach their bucket with it.
			WorkloadIdentity: &gcpv1alpha1.GKESpecParametersWorkloadIdentity{Enabled: ptr.To(true)},
			Nodes: &gcpv1alpha1.GKESpecParametersNodes{
				Count:        ptr.To(in.nodeCount),
				InstanceType: ptr.To(ptr.Deref(in.machineType, "e2-standard-2")),
			},
		}}},
	})
	return built{
		resources: resources,
		edges: []usageEdge{{
			Key: "usage-gke-network", Of: keyNetwork, By: keyCluster,
			Reason: "GKE cluster must be fully deleted before the network is removed",
		}},
	}, err
}
