package main

import (
	"fmt"

	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	kubernetesv1alpha1 "dev.upbound.io/models/io/crossplane/m/kubernetes/v1alpha1"
	storagev1beta1 "dev.upbound.io/models/io/upbound/m/gcp/storage/v1beta1"
)

const backupAPI = "admin.uxp.upbound.io/v1beta1"

// backup is the GCS bucket for UXP's backups and their configuration in the
// cluster. The Objects don't wait for UXP: they fail until it has installed its
// CRDs, and provider-kubernetes tries again.
type backup struct{ noValidate }

func (backup) Build(in *input) (built, error) {
	if !in.backup.enabled {
		return built{}, nil
	}
	models := map[resource.Name]any{
		keyBackupBucket:      backupBucket(in, in.backup.bucket, in.backup.retain || in.bucketGoesAlone()),
		keyBackupConfig:      backupConfig(in, backupConfigName(in), in.backup.bucket),
		keyBackupRBAC:        object(in, storeConfigsRole()),
		keyBackupRBACBinding: object(in, storeConfigsRoleBinding()),
	}
	if in.backup.schedule != "" {
		models[keyBackupSchedule] = object(in, map[string]any{
			"apiVersion": backupAPI,
			"kind":       "BackupSchedule",
			"metadata":   map[string]any{"name": in.id + "-schedule"},
			"spec": map[string]any{
				"schedule":  in.backup.schedule,
				"configRef": map[string]any{"name": backupConfigName(in)},
				// These can run again in the control plane that is restored from
				// the backup: a Restore puts an older state back, a Backup or a
				// BackupSchedule saves a snapshot of the half-restored state.
				"excludedResources": []any{
					"backups.admin.uxp.upbound.io",
					"backupschedules.admin.uxp.upbound.io",
					"restores.admin.uxp.upbound.io",
				},
			},
		})
	}
	messages := gate(in, models, in.backup.located(), locationSet, keyBackupBucket, keyBackupConfig, keyBackupSchedule)
	if in.movesBucket() {
		// Crossplane deletes what isn't composed. The old bucket has backups, so its
		// Bucket goes only once that leaves the bucket where it is.
		if in.forbids(keyBackupBucket, "Delete") {
			delete(models, keyBackupBucket)
		} else {
			models[keyBackupBucket] = backupBucket(in, in.reportedBucket, true)
		}
		messages = append(messages, fmt.Sprintf("%s: composed for the bucket %s once the one for %s is gone; the bucket %s stays, with its backups",
			keyBackupBucket, in.backup.bucket, in.reportedBucket, in.reportedBucket))
	}
	resources, err := toComposedResources(in, models)
	return built{resources: resources, messages: messages}, err
}

// locationSet is what a gate waits for that backup.location opens.
const locationSet = "backup.location names a GCS bucket"

func backupConfigName(in *input) string { return in.id + "-backup" }

// movesBucket reports whether the Bucket that is there is for another bucket than
// the location. The provider refuses to change the name of a bucket, and as long as
// it runs it goes on with the old one, whatever the external name says. So this
// Bucket has to go before there can be one for the location.
func (in *input) movesBucket() bool {
	return in.reportedBucket != "" && in.reportedBucket != in.backup.bucket && in.backup.located()
}

// bucketGoesAlone reports whether the Bucket is being deleted without its bucket. It
// must not get Delete back then, also not when the location is the old one again:
// the provider would delete the bucket with all backups.
func (in *input) bucketGoesAlone() bool {
	return in.observedString(keyBackupBucket, "metadata.deletionTimestamp") != "" && in.forbids(keyBackupBucket, "Delete")
}

// backupBucket is created when it is missing. Without Delete in its policies, which
// is what retain is for, the backups survive their Bucket.
func backupBucket(in *input, name string, retain bool) *storagev1beta1.Bucket {
	policies := allButDelete
	if !retain {
		policies = []string{"*"}
	}
	return &storagev1beta1.Bucket{
		Metadata: annotated(map[string]string{externalNameAnnotation: name}),
		Spec: &storagev1beta1.BucketSpec{
			ManagementPolicies: policyItems[storagev1beta1.BucketSpecManagementPoliciesItem](policies),
			ProviderConfigRef:  gcpProviderConfig[storagev1beta1.BucketSpecProviderConfigRef](in),
			ForProvider: &storagev1beta1.BucketSpecForProvider{
				Project:                  ptr.To(in.project),
				Location:                 ptr.To(in.location),
				UniformBucketLevelAccess: ptr.To(true),
				// A bucket that has objects can't be deleted without it.
				ForceDestroy: ptr.To(!retain),
			},
		},
	}
}

// backupConfig tells UXP where a bucket is. InjectedIdentity is the Google
// service account of UXP's controller.
func backupConfig(in *input, name, bucket string) *kubernetesv1alpha1.Object {
	return object(in, map[string]any{
		"apiVersion": backupAPI,
		"kind":       "BackupConfig",
		"metadata":   map[string]any{"name": name},
		"spec": map[string]any{
			"objectStorage": map[string]any{
				"provider":    "GCP",
				"bucket":      bucket,
				"credentials": map[string]any{"source": "InjectedIdentity"},
			},
		},
	})
}

const storeConfigsRoleName = "upbound-backup-storeconfigs"

// storeConfigsRole lets UXP's controller read StoreConfigs. A backup exports
// every Crossplane resource, and the role that the chart gives the controller
// leaves these out, so without it a backup fails.
func storeConfigsRole() map[string]any {
	return map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1",
		"kind":       "ClusterRole",
		"metadata":   map[string]any{"name": storeConfigsRoleName},
		"rules": []any{
			map[string]any{
				"apiGroups": []any{"secrets.crossplane.io"},
				"resources": []any{"storeconfigs"},
				"verbs":     []any{"get", "list"},
			},
		},
	}
}

func storeConfigsRoleBinding() map[string]any {
	return map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1",
		"kind":       "ClusterRoleBinding",
		"metadata":   map[string]any{"name": storeConfigsRoleName},
		"roleRef": map[string]any{
			"apiGroup": "rbac.authorization.k8s.io",
			"kind":     "ClusterRole",
			"name":     storeConfigsRoleName,
		},
		"subjects": []any{
			map[string]any{"kind": "ServiceAccount", "name": uxpController, "namespace": uxpNamespace},
		},
	}
}
