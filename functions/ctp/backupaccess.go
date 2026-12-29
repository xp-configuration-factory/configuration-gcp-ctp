package main

import (
	"fmt"
	"strings"

	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	cloudplatformv1beta1 "dev.upbound.io/models/io/upbound/m/gcp/cloudplatform/v1beta1"
	storagev1beta1 "dev.upbound.io/models/io/upbound/m/gcp/storage/v1beta1"
)

// backupAccess gives UXP's controller access to the bucket of its backups: a
// Google service account that its Kubernetes service account acts as, through GKE
// Workload Identity. It also restores a backup, which needs that access.
//
// The names of the account and of the workload identity pool follow from the
// parameters, so nothing here waits for what GCP reports.
type backupAccess struct{ noValidate }

func (backupAccess) Build(in *input) (built, error) {
	if !in.backup.enabled {
		return built{}, nil
	}
	restores := in.backup.restoreBucket != "" && in.backup.restoreName != ""
	if !in.deployed[keyUXPRelease] {
		waiting := []string{
			string(keyBackupIdentity), string(keyBackupWorkloadIdentity), string(keyBackupBucketRole),
			string(keyBackupServiceAccount), string(keyControllerRestart),
		}
		if restores {
			waiting = append(waiting, string(keyBackupRestore))
		}
		return built{messages: []string{waitsForDeployment(strings.Join(waiting, ", "), keyUXPRelease)}}, nil
	}
	models := map[resource.Name]any{
		keyBackupIdentity: &cloudplatformv1beta1.ServiceAccount{
			Metadata: annotated(map[string]string{externalNameAnnotation: in.backupAccountID()}),
			Spec: &cloudplatformv1beta1.ServiceAccountSpec{
				ProviderConfigRef: gcpProviderConfig[cloudplatformv1beta1.ServiceAccountSpecProviderConfigRef](in),
				ForProvider: &cloudplatformv1beta1.ServiceAccountSpecForProvider{
					Project:     ptr.To(in.project),
					DisplayName: ptr.To("UXP backup identity for " + in.id),
				},
			},
		},
		keyBackupWorkloadIdentity: &cloudplatformv1beta1.ServiceAccountIAMMember{
			Spec: &cloudplatformv1beta1.ServiceAccountIAMMemberSpec{
				ProviderConfigRef: gcpProviderConfig[cloudplatformv1beta1.ServiceAccountIAMMemberSpecProviderConfigRef](in),
				ForProvider: &cloudplatformv1beta1.ServiceAccountIAMMemberSpecForProvider{
					// The CRD wants the value itself: a reference alone is refused.
					// Until the account exists GCP refuses the binding, and the
					// provider tries again.
					ServiceAccountID: ptr.To(fmt.Sprintf("projects/%s/serviceAccounts/%s", in.project, in.backupAccountEmail())),
					Role:             ptr.To("roles/iam.workloadIdentityUser"),
					Member:           ptr.To(fmt.Sprintf("serviceAccount:%s.svc.id.goog[%s/%s]", in.project, uxpNamespace, uxpController)),
				},
			},
		},
		keyBackupBucketRole: &storagev1beta1.BucketIAMMember{
			Spec: &storagev1beta1.BucketIAMMemberSpec{
				ProviderConfigRef: gcpProviderConfig[storagev1beta1.BucketIAMMemberSpecProviderConfigRef](in),
				ForProvider: &storagev1beta1.BucketIAMMemberSpecForProvider{
					BucketRef: &storagev1beta1.BucketIAMMemberSpecForProviderBucketRef{Name: ptr.To(in.backup.bucket)},
					Role:      ptr.To("roles/storage.objectAdmin"),
					Member:    ptr.To("serviceAccount:" + in.backupAccountEmail()),
				},
			},
		},
		// These two patch what the chart of UXP installed: the first gives the
		// controller its Google service account, the second is meant to restart it,
		// so that its pod gets a token for that.
		keyBackupServiceAccount: object(in, map[string]any{
			"apiVersion": "v1",
			"kind":       "ServiceAccount",
			"metadata": map[string]any{
				"name":        uxpController,
				"namespace":   uxpNamespace,
				"annotations": map[string]any{"iam.gke.io/gcp-service-account": in.backupAccountEmail()},
			},
		}),
		keyControllerRestart: object(in, map[string]any{
			"apiVersion": "apps/v1",
			"kind":       "Deployment",
			"metadata": map[string]any{
				"name":      uxpController,
				"namespace": uxpNamespace,
				// Literal text: nothing evaluates it.
				"annotations": map[string]any{"kubectl.kubernetes.io/restartedAt": "{{ now }}"},
			},
		}),
	}
	if restores {
		models[keyBackupRestore] = object(in, map[string]any{
			"apiVersion": backupAPI,
			"kind":       "Restore",
			"metadata":   map[string]any{"name": in.id + "-restore"},
			"spec": map[string]any{
				"backupRef":      map[string]any{"name": in.backup.restoreName},
				"backupLocation": backupStorage(in.backup.restoreBucket),
			},
		})
	}
	resources, err := toComposedResources(in, models)
	return built{resources: resources}, err
}
