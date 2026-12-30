package main

import (
	"github.com/crossplane/function-sdk-go/resource"
)

// restore brings UXP back from the backup in backup.installFrom, once. A restore
// overwrites what is in the cluster, so a second one would put an old state over
// the current one.
type restore struct{ noValidate }

func (restore) Build(in *input) (built, error) {
	if !in.backup.restores() {
		return built{}, nil
	}
	manifest := map[string]any{
		"apiVersion": backupAPI,
		"kind":       "Restore",
		"metadata":   map[string]any{"name": in.id + "-restore"},
		"spec": map[string]any{
			"configRef":  map[string]any{"name": restoreConfigName(in)},
			"backupName": in.backup.restoreName,
		},
	}
	// Earlier versions of the package composed a Restore that UXP refuses. The Object
	// that is left of it must not create a valid one before the gate opens.
	if there := in.observedObject(keyBackupRestore, "spec.forProvider.manifest"); there != nil && !in.restorable {
		manifest = there
	}
	models := map[resource.Name]any{
		keyBackupRestore: objectWithPolicies(in, restorePolicies(in), manifest),
	}
	if source := in.backup.foreignSource(); source != "" {
		models[keyBackupSourceConfig] = backupConfig(in, restoreConfigName(in), source)
	}

	var needs []string
	for _, key := range restoreNeeds(in) {
		needs = append(needs, string(key))
	}
	messages := gate(in, models, in.restorable, "uxp-release is deployed with the backup's service account, "+
		enumerate(needs)+" are ready, the last two for the bucket "+in.backup.restoreBucket+", and a requested license is installed", keyBackupRestore)
	resources, err := toComposedResources(in, models)
	return built{resources: resources, messages: messages}, err
}

// restoreNeeds are the resources that let UXP's controller read the backup.
func restoreNeeds(in *input) []resource.Name {
	role, config := restoreAccess(in)
	return []resource.Name{keyBackupIdentity, keyBackupWorkloadIdentity, role, config}
}

// restoreAccess are the two of them that are for one bucket, the one to restore
// from: the role on it and its BackupConfig.
func restoreAccess(in *input) (role, config resource.Name) {
	if in.backup.foreignSource() != "" {
		return keyBackupSourceRole, keyBackupSourceConfig
	}
	return keyBackupBucketRole, keyBackupConfig
}

// restorePolicies let the Object create the Restore, but never change it or
// delete it, so that it is still there when the Object is composed again. Once
// there was one, the Object doesn't create another, also not when somebody
// deletes it in the cluster.
func restorePolicies(in *input) []string {
	if in.restored {
		return []string{"Observe"}
	}
	return []string{"Observe", "Create"}
}

// restoreConfigName is the BackupConfig that the Restore reads from.
func restoreConfigName(in *input) string {
	if in.backup.foreignSource() != "" {
		return in.id + "-backup-source"
	}
	return backupConfigName(in)
}
