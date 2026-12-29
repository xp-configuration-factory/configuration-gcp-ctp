package main

import (
	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	helmv1beta1 "dev.upbound.io/models/io/crossplane/m/helm/v1beta1"
)

// The namespace in the new cluster that UXP runs in, and its controller there.
// The controller's service account is the one that writes the backups.
const (
	uxpNamespace  = "crossplane-system"
	uxpController = "upbound-controller-manager"
)

// uxp is Upbound Crossplane in the cluster.
type uxp struct{ noValidate }

func (uxp) Build(in *input) (built, error) {
	manager := map[string]any{
		"metering": map[string]any{
			"podSecurityContext": map[string]any{
				"fsGroup":             65532,
				"fsGroupChangePolicy": "OnRootMismatch",
			},
		},
	}
	if args := featureArgs(in); len(args) > 0 {
		manager["args"] = args
	}
	resources, err := toComposedResources(in, map[resource.Name]any{
		keyUXPRelease: release(in, readyOnceDeployed(in, keyUXPRelease), &helmv1beta1.ReleaseSpecForProvider{
			Chart:               chart("crossplane", "oci://xpkg.upbound.io/upbound", in.uxpVersion),
			Namespace:           ptr.To(uxpNamespace),
			SkipCreateNamespace: ptr.To(false),
			Wait:                ptr.To(true),
			WaitTimeout:         ptr.To("20m"),
			Values:              &map[string]any{"upbound": map[string]any{"manager": manager}},
		}),
	})
	return built{
		resources: resources,
		edges: []usageEdge{clusterOutlives("usage-release-gke", keyUXPRelease,
			"UXP Helm Release must finish uninstalling before the GKE cluster is deleted")},
	}, err
}

// featureArgs turn on the features of UXP that are installed and licensed.
func featureArgs(in *input) []string {
	var args []string
	if in.vpa.enabled && in.deployed[keyVPARelease] && in.licensed {
		args = append(args, "--enable-provider-vpa")
	}
	if in.knative.enabled && in.knativeServes && in.licensed {
		args = append(args, "--enable-knative-runtime")
	}
	return args
}
