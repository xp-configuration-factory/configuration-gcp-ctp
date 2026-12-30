package main

import (
	"cmp"
	"fmt"

	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	cloudplatformv1beta1 "dev.upbound.io/models/io/upbound/m/gcp/cloudplatform/v1beta1"
	storagev1beta1 "dev.upbound.io/models/io/upbound/m/gcp/storage/v1beta1"
)

// backupAccess gives UXP's controller access to the bucket of its backups, and to
// the one it restores from: a Google service account that its Kubernetes service
// account acts as, through GKE Workload Identity.
//
// The names of the account and of the workload identity pool follow from the
// parameters, so nothing here waits for what GCP reports.
type backupAccess struct{ noValidate }

func (backupAccess) Build(in *input) (built, error) {
	if !in.backup.enabled {
		return built{}, nil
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
		keyBackupBucketRole: bucketRole(in, "roles/storage.objectAdmin", &storagev1beta1.BucketIAMMemberSpecForProvider{
			// By name: the metadata.name of the Bucket can be another one than the
			// location, so a reference by the location could find nothing.
			Bucket: ptr.To(cmp.Or(in.roleBucket, in.backup.bucket)),
		}),
		// These two patch what the chart of UXP installed. Neither is needed any
		// more: the values of uxp-release give the controller its Google service
		// account and replace its pod, which the second never did. They stay
		// because an Object that still has Delete in its policies would delete its
		// target, UXP's controller, once it is no longer composed.
		keyBackupServiceAccount: patched(in, map[string]any{
			"apiVersion": "v1",
			"kind":       "ServiceAccount",
			"metadata": map[string]any{
				"name":        uxpController,
				"namespace":   uxpNamespace,
				"annotations": map[string]any{googleAccountAnnotation: in.backupAccountEmail()},
			},
		}),
		keyControllerRestart: patched(in, map[string]any{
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
	source := in.backup.foreignSource()
	if source != "" {
		// The bucket is no resource of this control plane. UXP lists and
		// gets objects for a restore, and has no business writing there.
		models[keyBackupSourceRole] = bucketRole(in, "roles/storage.objectViewer", &storagev1beta1.BucketIAMMemberSpecForProvider{
			Bucket: ptr.To(cmp.Or(in.sourceRoleBucket, source)),
		})
	}
	messages := gate(in, models, in.backup.located(), locationSet, keyBackupBucketRole)
	messages = append(messages, gate(in, models, in.deployed[keyUXPRelease], deployment(keyUXPRelease),
		keyBackupIdentity, keyBackupWorkloadIdentity, keyBackupBucketRole, keyBackupSourceRole, keyBackupServiceAccount,
		keyControllerRestart)...)
	if in.backup.located() {
		messages = append(messages, moveRole(in, models, keyBackupBucketRole, in.roleBucket, in.backup.bucket)...)
	}
	if source != "" {
		messages = append(messages, moveRole(in, models, keyBackupSourceRole, in.sourceRoleBucket, source)...)
	}
	resources, err := toComposedResources(in, models)
	return built{resources: resources, messages: messages}, err
}

// moveRole takes a role that is there for another bucket than it should be out of
// models, and returns a message that says so. The provider refuses to change the
// bucket of a BucketIAMMember, so this one has to go before there can be one for
// the right bucket. It stays while a gate would hold back the new one.
func moveRole(in *input, models map[resource.Name]any, role resource.Name, from, to string) []string {
	if from == "" || from == to || !in.deployed[keyUXPRelease] {
		return nil
	}
	delete(models, role)
	return []string{fmt.Sprintf("%s: composed for the bucket %s once the one for %s is deleted", role, to, from)}
}

// bucketRole gives the service account of UXP's controller this role on the
// bucket that forProvider names.
func bucketRole(in *input, role string, forProvider *storagev1beta1.BucketIAMMemberSpecForProvider) *storagev1beta1.BucketIAMMember {
	forProvider.Role = ptr.To(role)
	forProvider.Member = ptr.To("serviceAccount:" + in.backupAccountEmail())
	return &storagev1beta1.BucketIAMMember{
		Spec: &storagev1beta1.BucketIAMMemberSpec{
			ProviderConfigRef: gcpProviderConfig[storagev1beta1.BucketIAMMemberSpecProviderConfigRef](in),
			ForProvider:       forProvider,
		},
	}
}
