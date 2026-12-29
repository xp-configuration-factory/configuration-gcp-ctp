package main

import (
	"slices"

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

// googleAccountAnnotation on a Kubernetes service account is the email of the
// Google service account that it acts as, through GKE Workload Identity.
const googleAccountAnnotation = "iam.gke.io/gcp-service-account"

// uxpAccountPath is where uxp-release has the Google service account of UXP's
// controller.
const uxpAccountPath = "spec.forProvider.values.upbound.manager.customAnnotations[" + googleAccountAnnotation + "]"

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
	if in.backup.enabled {
		// The chart sets these on the controller's service account and on its pod
		// template, so a change replaces the pod. The email follows from the
		// parameters alone: UXP is installed with it, and it never comes and goes.
		manager["customAnnotations"] = map[string]any{googleAccountAnnotation: in.backupAccountEmail()}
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

// featureArgs turn on the features of UXP once they are installed and licensed.
// One that is on stays on until the user switches it off.
func featureArgs(in *input) []string {
	on := in.observedStrings(keyUXPRelease, "spec.forProvider.values.upbound.manager.args")
	var args []string
	add := func(arg string, enabled, installed bool) {
		if enabled && (installed && in.licensed || slices.Contains(on, arg)) {
			args = append(args, arg)
		}
	}
	add("--enable-provider-vpa", in.vpa.enabled, in.deployed[keyVPARelease])
	add("--enable-knative-runtime", in.knative.enabled, in.knativeServes)
	return args
}
