package main

import (
	"cmp"
	"fmt"
	"strings"

	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/errors"

	gcpv1alpha1 "dev.upbound.io/models/io/upbound/platform/gcp/v1alpha1"
)

// statusOf is the XR's status by field path. status.controlplane.license is
// read by licenseHolder on the other ControlPlanes, and status.controlplane.k8gb
// by whoever delegates the zone.
func statusOf(in *input) (map[string]any, error) {
	status := gcpv1alpha1.ControlPlaneStatusControlplane{
		Uxp:        &gcpv1alpha1.ControlPlaneStatusControlplaneUxp{Version: ptr.To(in.uxpVersion), Ready: ptr.To(in.deployed[keyUXPRelease])},
		Backup:     backupStatus(in),
		Resources:  resourcesStatus(in),
		Nodes:      &gcpv1alpha1.ControlPlaneStatusControlplaneNodes{MachineType: ptr.To(ptr.Deref(in.machineType, ""))},
		K8Gb:       k8gbStatus(in),
		Conditions: conditions(in),
	}
	if in.created != "" {
		status.Created = ptr.To(in.created)
	}
	if in.runningMachineType != "" {
		status.Nodes.CurrentMachineType = ptr.To(in.runningMachineType)
	}
	if l := in.installedLicense; l != nil {
		status.License = &gcpv1alpha1.ControlPlaneStatusControlplaneLicense{
			SecretRef: &gcpv1alpha1.ControlPlaneStatusControlplaneLicenseSecretRef{Name: ptr.To(l.name), Namespace: ptr.To(l.namespace)},
		}
	}
	if in.vpa.mentioned {
		status.ProviderVerticalPodAutoscaling = &gcpv1alpha1.ControlPlaneStatusControlplaneProviderVerticalPodAutoscaling{
			Enabled: ptr.To(yesOrNo(in.vpa.enabled)),
		}
	}
	if in.knative.mentioned {
		status.Knative = &gcpv1alpha1.ControlPlaneStatusControlplaneKnative{Enabled: ptr.To(yesOrNo(in.knative.enabled))}
	}

	var fields map[string]any
	if err := convertViaJSON(&fields, status); err != nil {
		return nil, errors.Wrap(err, "cannot convert status")
	}
	out := map[string]any{}
	for name, value := range fields {
		out["status.controlplane."+name] = value
	}
	return out, nil
}

func backupStatus(in *input) *gcpv1alpha1.ControlPlaneStatusControlplaneBackup {
	if !in.backup.enabled {
		return nil
	}
	s := &gcpv1alpha1.ControlPlaneStatusControlplaneBackup{Enabled: ptr.To("yes")}
	if in.backup.bucket != "" {
		s.BucketRef = ptr.To(in.backup.bucket)
	}
	if in.project != "" {
		s.ServiceAccountEmail = ptr.To(cmp.Or(in.createdAccountEmail, in.backupAccountEmail()))
	}
	// UXP's field is lastBackup, without "Time".
	if last := in.observedString(keyBackupSchedule, "status.atProvider.manifest.status.lastBackup"); last != "" {
		s.LastBackupTime = ptr.To(last)
	}
	return s
}

// resourcesStatus counts everything that is composed, the Usages included.
func resourcesStatus(in *input) *gcpv1alpha1.ControlPlaneStatusControlplaneResources {
	var synced, ready, both int
	for name, o := range in.observed {
		isSynced := hasTrueCondition(o.Resource.Object, "status.conditions", "Synced")
		if isSynced {
			synced++
		}
		if in.ready[name] {
			ready++
		}
		if isSynced && in.ready[name] {
			both++
		}
	}
	return &gcpv1alpha1.ControlPlaneStatusControlplaneResources{
		Total: ptr.To(len(in.observed)), Synced: &synced, Ready: &ready, SyncedAndReady: &both,
	}
}

func k8gbStatus(in *input) *gcpv1alpha1.ControlPlaneStatusControlplaneK8Gb {
	if !in.k8gb.mentioned {
		return nil
	}
	s := &gcpv1alpha1.ControlPlaneStatusControlplaneK8Gb{Enabled: ptr.To(yesOrNo(in.k8gb.enabled))}
	if !in.k8gb.enabled {
		return s
	}
	// The name server's name as k8gb itself builds it: the geo tag before the
	// zone, relative to its parent and with dashes for dots.
	zone := strings.ReplaceAll(strings.TrimSuffix(in.k8gb.dnsZone, "."+in.k8gb.parentZone), ".", "-")
	nameServer := fmt.Sprintf("gslb-ns-%s-%s.%s", in.k8gb.geoTag, zone, in.k8gb.parentZone)
	s.NsName = ptr.To(nameServer)
	if in.coreDNSEndpoint != "" {
		s.CoreDNSEndpoint = ptr.To(in.coreDNSEndpoint)
	}
	if in.k8gbAddress != "" {
		s.GlueAddresses = &[]string{in.k8gbAddress}
		s.DelegationRecord = ptr.To(fmt.Sprintf("%s. NS %s.\n%s. A %s", in.k8gb.dnsZone, nameServer, nameServer, in.k8gbAddress))
	}
	return s
}

// conditions are the function's own, for people to read. Crossplane has its own
// condition Ready at status.conditions.
func conditions(in *input) *[]gcpv1alpha1.ControlPlaneStatusControlplaneConditionsItem {
	resources := resourcesStatus(in)
	var out []gcpv1alpha1.ControlPlaneStatusControlplaneConditionsItem
	add := func(conditionType, status, reason, message string) {
		out = append(out, gcpv1alpha1.ControlPlaneStatusControlplaneConditionsItem{
			Type: &conditionType, Status: &status, Reason: &reason, Message: &message,
		})
	}

	if total, ready := *resources.Total, *resources.SyncedAndReady; total > 0 && ready == total {
		add("Ready", "True", "Available", "Control plane is ready")
	} else {
		add("Ready", "False", "Creating", fmt.Sprintf("Waiting for resources: %d/%d ready", ready, total))
	}
	if running, wanted := in.runningMachineType, ptr.Deref(in.machineType, ""); running != "" && running != wanted {
		add("NodePoolMachineTypeImmutable", "True", "ImmutableField", fmt.Sprintf(
			"GKE node pool machineType cannot be changed in place. Current: %s, Desired: %s. Changing machineType "+
				"recreates the node pool; to migrate without disruption, provision a new ControlPlane with "+
				"backup.installFrom pointing to this control plane's backup.", running, wanted))
	}
	if in.licenseHolder != "" {
		add("LicenseConflict", "True", "DuplicateSecret", fmt.Sprintf(
			"License secret is already claimed by ControlPlane '%s'. Each ControlPlane must use a unique license secret.", in.licenseHolder))
	}
	if in.backup.enabled && !in.backup.located() {
		message := "Backup is on, but spec.parameters.backup.location is missing or isn't the name of a GCS bucket"
		if bucket := in.backup.bucket; bucket != "" {
			message += fmt.Sprintf(". What is composed of the backup stays and uses the bucket %s, but a part that is missing "+
				"isn't composed. Set the location to %s to keep this bucket.", bucket, bucket)
		} else {
			message += ", so nothing is backed up. Set it to the name of the bucket for the backups."
		}
		add("BackupLocationMissing", "True", "MissingField", message)
	}
	return &out
}
