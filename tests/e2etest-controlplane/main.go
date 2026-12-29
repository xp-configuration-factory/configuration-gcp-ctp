// Package main generates the E2ETest of the ControlPlane: one real GKE cluster with the whole stack, applied, waited for
// until it is Ready, and deleted.
//
// The one ControlPlane covers UXP with its GCS backup through GKE Workload Identity, k8gb (the operator and CoreDNS
// behind a UDP and a TCP load balancer that share one reserved address) and Argo CD (its UI behind a Gateway, and the
// root Application). These bring in cert-manager and Envoy Gateway. The XR is Ready only when every composed resource
// is, so Ready covers all of them.
//
// It is an installation test. DNS failover isn't tested: nothing delegates the zone to k8gb. No backup is taken: that
// needs a UXP license, and the test has none.
//
// An E2ETest waits for conditions and can't look at a status field or a Secret. To check by hand while it runs:
//   - status.controlplane.k8gb.coreDNSEndpoint of the ControlPlane has the address of k8gb's CoreDNS.
//   - The three connection secrets are in the XR's namespace, and the second command finds none of them in default:
//     kubectl get secret -n platform e2e-gcp-ctp-test-gkecluster e2e-gcp-ctp-test-sakey e2e-gcp-ctp-test-connection
//     kubectl get secret -n default | grep e2e-gcp-ctp-test
//
// It needs GCP quota in us-central1 for two e2-standard-2 nodes and the load balancers of the add-ons, and takes 40 to
// 70 minutes. The ProviderConfig authenticates by workload identity federation: the output holds no secret.
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"k8s.io/utils/ptr"
	"sigs.k8s.io/yaml"

	metav1 "dev.upbound.io/models/io/k8s/meta/v1"
	metav1alpha1 "dev.upbound.io/models/io/upbound/dev/meta/v1alpha1"
	gcpv1beta1 "dev.upbound.io/models/io/upbound/m/gcp/v1beta1"
	platformgcpv1alpha1 "dev.upbound.io/models/io/upbound/platform/gcp/v1alpha1"
)

const (
	xrName    = "e2e-test-cp"
	namespace = "platform"
	project   = "crossplane-playground"

	// The network, the subnetwork, the reserved address and two service accounts are named after the id: two runs at
	// the same time in one project would fight over them, and leftovers of a run are found by it.
	id = "e2e-gcp-ctp-test"
	// Bucket names are unique across all of GCS.
	backupBucket = id + "-backup"
)

func main() {
	manifests := resourcesToItems[metav1alpha1.E2ETestSpecManifestsItem](
		controlPlane(),
	)
	extraResources := resourcesToItems[metav1alpha1.E2ETestSpecExtraResourcesItem](
		map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": namespace}},
		providerConfig(),
	)
	test := metav1alpha1.E2ETest{
		APIVersion: ptr.To(metav1alpha1.E2ETestAPIVersionmetaDevUpboundIoV1Alpha1),
		Kind:       ptr.To(metav1alpha1.E2ETestKindE2ETest),
		Metadata:   &metav1.ObjectMeta{Name: ptr.To("controlplane")},
		Spec: &metav1alpha1.E2ETestSpec{
			Crossplane: &metav1alpha1.E2ETestSpecCrossplane{
				// Pinned to v2: the package has a ManagedResourceActivationPolicy, which Crossplane v1 doesn't know,
				// and a channel can resolve to v1.
				AutoUpgrade: &metav1alpha1.E2ETestSpecCrossplaneAutoUpgrade{
					Channel: ptr.To(metav1alpha1.E2ETestSpecCrossplaneAutoUpgradeChannelNone),
				},
				Version: ptr.To("2.5.0-up.2"),
			},
			DefaultConditions:     &[]string{"Ready"},
			Manifests:             &manifests,
			ExtraResources:        &extraResources,
			SkipDelete:            ptr.To(false),
			TimeoutSeconds:        ptr.To(5400),
			CleanupTimeoutSeconds: ptr.To(1800),
		},
	}
	// The test runner expects an "items" array, one entry per test.
	out, err := yaml.Marshal(map[string]any{"items": []any{test}})
	if err != nil {
		fmt.Fprintf(os.Stderr, "encoding YAML: %v\n", err)
		os.Exit(1)
	}
	fmt.Print(string(out))
}

// controlPlane is the ControlPlane under test, with the backup and every add-on that needs no license.
func controlPlane() platformgcpv1alpha1.ControlPlane {
	return platformgcpv1alpha1.ControlPlane{
		APIVersion: ptr.To(platformgcpv1alpha1.ControlPlaneAPIVersiongcpPlatformUpboundIoV1Alpha1),
		Kind:       ptr.To(platformgcpv1alpha1.ControlPlaneKindControlPlane),
		Metadata:   &metav1.ObjectMeta{Name: ptr.To(xrName), Namespace: ptr.To(namespace)},
		Spec: &platformgcpv1alpha1.ControlPlaneSpec{
			Parameters: &platformgcpv1alpha1.ControlPlaneSpecParameters{
				ID:       ptr.To(id),
				Location: ptr.To("us-central1"),
				Project:  ptr.To(project),
				Version:  ptr.To(platformgcpv1alpha1.ControlPlaneSpecParametersVersion134),
				Nodes: &platformgcpv1alpha1.ControlPlaneSpecParametersNodes{
					Count:       ptr.To(2),
					MachineType: ptr.To("e2-standard-2"),
				},
				Backup: &platformgcpv1alpha1.ControlPlaneSpecParametersBackup{
					Enabled:  ptr.To(platformgcpv1alpha1.ControlPlaneSpecParametersBackupEnabledyes),
					Location: ptr.To(backupBucket),
					// The bucket goes with the test's control plane.
					RetainOnDelete: ptr.To(platformgcpv1alpha1.ControlPlaneSpecParametersBackupRetainOnDeleteno),
				},
				K8Gb: &platformgcpv1alpha1.ControlPlaneSpecParametersK8Gb{
					Enabled:    ptr.To(platformgcpv1alpha1.ControlPlaneSpecParametersK8GbEnabledyes),
					DNSZone:    ptr.To("gslb.example.com"),
					ParentZone: ptr.To("example.com"),
					Strategy:   ptr.To(platformgcpv1alpha1.ControlPlaneSpecParametersK8GbStrategyfailover),
				},
				Argocd: &platformgcpv1alpha1.ControlPlaneSpecParametersArgocd{
					Enabled:  ptr.To(platformgcpv1alpha1.ControlPlaneSpecParametersArgocdEnabledyes),
					Hostname: ptr.To("argocd.example.com"),
					URL:      ptr.To("https://github.com/argoproj/argocd-example-apps"),
				},
			},
		},
	}
}

// providerConfig authenticates the GCP providers with the e2e service account, by workload identity federation.
func providerConfig() gcpv1beta1.ProviderConfig {
	return gcpv1beta1.ProviderConfig{
		APIVersion: ptr.To(gcpv1beta1.ProviderConfigAPIVersiongcpMUpboundIoV1Beta1),
		Kind:       ptr.To(gcpv1beta1.ProviderConfigKindProviderConfig),
		Metadata:   &metav1.ObjectMeta{Name: ptr.To("default"), Namespace: ptr.To(namespace)},
		Spec: &gcpv1beta1.ProviderConfigSpec{
			ProjectID: ptr.To(project),
			Credentials: &gcpv1beta1.ProviderConfigSpecCredentials{
				Source: ptr.To(gcpv1beta1.ProviderConfigSpecCredentialsSourceUpbound),
				Upbound: &gcpv1beta1.ProviderConfigSpecCredentialsUpbound{
					Federation: &gcpv1beta1.ProviderConfigSpecCredentialsUpboundFederation{
						ProviderID:     ptr.To("projects/283222062215/locations/global/workloadIdentityPools/solutions-upbound-oidc-pool/providers/solutions-u5d-oidc-pool"),
						ServiceAccount: ptr.To("solutions-u5d-service-account@crossplane-playground.iam.gserviceaccount.com"),
					},
				},
			},
		},
	}
}

// resourcesToItems converts typed resources and plain maps into the item type of a test field.
func resourcesToItems[T any](resources ...any) []T {
	items := make([]T, 0, len(resources))
	for _, r := range resources {
		var item T
		bs, err := json.Marshal(r)
		if err == nil {
			err = json.Unmarshal(bs, &item)
		}
		if err != nil {
			panic(fmt.Sprintf("converting item: %v", err))
		}
		items = append(items, item)
	}
	return items
}
