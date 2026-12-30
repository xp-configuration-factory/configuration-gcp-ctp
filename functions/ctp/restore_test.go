package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/resource"
)

// beforeRestore is everything there but the Restore.
func beforeRestore(t *testing.T) observations {
	t.Helper()
	return installed(t).but(keyBackupRestore, nil)
}

// unready has this resource as it was, but not yet usable.
func (o observations) unready(key resource.Name) observations {
	return o.but(key, with(o[key]["status"].(obj), obj{"conditions": []any{condition("Ready", "False")}}))
}

// readyFor has this resource ready, with what the provider reports for it.
func (o observations) readyFor(key resource.Name, reported obj) observations {
	return o.but(key, with(reported, obj{"conditions": []any{condition("Ready", "True")}}))
}

// deleting has this resource as it was, but on its way out.
func (o observations) deleting(key resource.Name) observations {
	out := o.but(key, o[key]["status"].(obj))
	out[key]["metadata"] = with(o[key]["metadata"].(obj), obj{"deletionTimestamp": "2026-01-01T00:00:00Z"})
	return out
}

func fromOwnBucket() obj {
	return with(everything(), obj{"backup": obj{
		"enabled": "yes", "location": "my-ctp-backups", "installFrom": obj{"location": "my-ctp-backups", "name": "b1"},
	}})
}

// The Restore waits for everything that UXP needs to read the backup.
func TestRestoreGate(t *testing.T) {
	before := beforeRestore(t)
	uxpWith := func(account any) observations {
		o := before.but(keyUXPRelease, before[keyUXPRelease]["status"].(obj))
		o[keyUXPRelease]["spec"] = obj{"forProvider": obj{"values": obj{"upbound": obj{"manager": obj{
			"customAnnotations": obj{"iam.gke.io/gcp-service-account": account},
		}}}}}
		return o
	}
	noSource := before.but(keyBackupSourceConfig, nil).but(keyBackupSourceRole, nil)
	cases := map[string]struct {
		parameters obj
		observed   observations
		want       bool
	}{
		"Open":                 {everything(), before, true},
		"OpenForOwnBucket":     {fromOwnBucket(), noSource, true},
		"OwnBucketNoLocation":  {withoutLocation(fromOwnBucket()), noSource, true},
		"NoLicenseRequested":   {with(everything(), obj{"license": nil}), before.but(keyLicense, nil), true},
		"UXPNotDeployed":       {everything(), before.but(keyUXPRelease, obj{"atProvider": obj{"state": "pending-install"}}), false},
		"UXPWithAccount":       {everything(), uxpWith("my-ctp-backup@my-project.iam.gserviceaccount.com"), true},
		"UXPWithoutAccount":    {everything(), uxpWith(nil), false},
		"UXPWithOtherAccount":  {everything(), uxpWith("other@my-project.iam.gserviceaccount.com"), false},
		"IdentityNotReady":     {everything(), before.unready(keyBackupIdentity), false},
		"BindingNotReady":      {everything(), before.unready(keyBackupWorkloadIdentity), false},
		"SourceRoleNotReady":   {everything(), before.unready(keyBackupSourceRole), false},
		"SourceConfigNotReady": {everything(), before.unready(keyBackupSourceConfig), false},
		"SourceNotThere":       {everything(), noSource, false},
		"OwnRoleNotReady":      {fromOwnBucket(), noSource.unready(keyBackupBucketRole), false},
		"OwnConfigNotReady":    {fromOwnBucket(), noSource.unready(keyBackupConfig), false},
		"LicenseNotReady":      {everything(), before.unready(keyLicense), false},

		// Ready, but UXP can't read the bucket of the backup with it.
		"OwnRoleForOther":         {fromOwnBucket(), noSource.readyFor(keyBackupBucketRole, roleFor("before-backups")), false},
		"OwnRoleForUnknown":       {fromOwnBucket(), noSource.readyFor(keyBackupBucketRole, obj{}), false},
		"OwnRoleGoes":             {fromOwnBucket(), noSource.deleting(keyBackupBucketRole), false},
		"OwnConfigForOther":       {fromOwnBucket(), noSource.readyFor(keyBackupConfig, configFor("before-backups")), false},
		"OwnConfigForUnknown":     {fromOwnBucket(), noSource.readyFor(keyBackupConfig, obj{}), false},
		"SourceRoleForOther":      {everything(), before.readyFor(keyBackupSourceRole, roleFor("before-backups")), false},
		"SourceRoleGoes":          {everything(), before.deleting(keyBackupSourceRole), false},
		"SourceConfigForOther":    {everything(), before.readyFor(keyBackupSourceConfig, configFor("before-backups")), false},
		"OwnForOtherButNotNeeded": {everything(), before.readyFor(keyBackupBucketRole, roleFor("before-backups")), true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, tc.parameters, options{observed: tc.observed})
			if got := isComposed(rsp, keyBackupRestore); got != tc.want {
				t.Errorf("Restore composed: want %v, got %v", tc.want, got)
			}
			waits := slices.ContainsFunc(messages(rsp, fnv1.Severity_SEVERITY_NORMAL), func(m string) bool {
				return strings.HasPrefix(m, "backup-restore: ")
			})
			if waits == tc.want {
				t.Errorf("message about the Restore: want %v, got %v", !tc.want, waits)
			}
		})
	}
}

// restoreObject is the Object of the Restore, as it is observed.
func restoreObject(o observations, policies []any, manifest, status obj) observations {
	out := settled().but(keyBackupRestore, status)[keyBackupRestore]
	out["spec"] = obj{"managementPolicies": policies, "forProvider": obj{"manifest": manifest}}
	o = o.but(keyBackupRestore, nil)
	o[keyBackupRestore] = out
	return o
}

// A second Restore would put an old state over the current one. So the Object
// never updates or deletes the Restore, and creates none once there was one.
func TestRestoreHappensOnce(t *testing.T) {
	create, observe := []any{"Observe", "Create"}, []any{"Observe"}
	there := reports(keyBackupRestore)
	before := beforeRestore(t)
	cases := map[string]struct {
		observed observations
		want     any
	}{
		"First": {before, create},
		// The Restore isn't there yet: UXP has refused it, or its CRD is missing.
		"NotCreatedYet":       {restoreObject(before, create, nil, obj{}), create},
		"FromEarlierVersion":  {restoreObject(before, []any{"*"}, nil, obj{}), create},
		"Created":             {restoreObject(before, create, nil, there), observe},
		"Watched":             {restoreObject(before, observe, nil, there), observe},
		"DeletedInTheCluster": {restoreObject(before, observe, nil, obj{}), observe},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, everything(), options{observed: tc.observed})
			if diff := cmp.Diff(tc.want, at(rsp, keyBackupRestore, "spec", "managementPolicies")); diff != "" {
				t.Errorf("management policies of the Restore (-want +got):\n%s", diff)
			}
		})
	}
}

// Once there is a Restore, a role or a BackupConfig for another bucket changes
// nothing about it.
func TestRestoreStays(t *testing.T) {
	there := installed(t)
	want := at(run(t, everything(), options{observed: there}), keyBackupRestore, "spec")
	if want == nil {
		t.Fatal("no Restore is composed")
	}
	for name, observed := range map[string]observations{
		"RoleForOther":   there.readyFor(keyBackupSourceRole, roleFor("before-backups")),
		"ConfigForOther": there.readyFor(keyBackupSourceConfig, configFor("before-backups")),
	} {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, everything(), options{observed: observed})
			if diff := cmp.Diff(want, at(rsp, keyBackupRestore, "spec")); diff != "" {
				t.Errorf("the Restore (-before +now):\n%s", diff)
			}
		})
	}
}

// Earlier versions composed a Restore that UXP refuses. Its Object stays, but it
// gets a Restore that UXP accepts only when that can work.
func TestRestoreFromEarlierVersion(t *testing.T) {
	refused := obj{
		"apiVersion": "admin.uxp.upbound.io/v1beta1", "kind": "Restore", "metadata": obj{"name": "my-ctp-restore"},
		"spec": obj{"backupRef": obj{"name": "b1"}, "backupLocation": obj{"provider": "GCP", "bucket": "old-backups"}},
	}
	valid := with(refused, obj{"spec": obj{"configRef": obj{"name": "my-ctp-backup-source"}, "backupName": "b1"}})
	before := beforeRestore(t)
	for name, tc := range map[string]struct {
		observed observations
		want     any
	}{
		"Waits":    {before.but(keyBackupSourceRole, nil), refused},
		"Restores": {before, valid},
	} {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, everything(), options{observed: restoreObject(tc.observed, []any{"*"}, refused, obj{})})
			if diff := cmp.Diff(tc.want, at(rsp, keyBackupRestore, "spec", "forProvider", "manifest")); diff != "" {
				t.Errorf("manifest (-want +got):\n%s", diff)
			}
		})
	}
}

// Nothing about a restore is there when it isn't asked for, and nothing about
// another bucket when the backup is in the control plane's own.
func TestNoRestore(t *testing.T) {
	source := []resource.Name{keyBackupSourceConfig, keyBackupSourceRole}
	for name, tc := range map[string]struct {
		parameters obj
		absent     []resource.Name
	}{
		"NoInstallFrom": {with(everything(), obj{"backup": obj{"enabled": "yes", "location": "my-ctp-backups"}}), append(source, keyBackupRestore)},
		"BackupOff": {
			with(everything(), obj{"backup": obj{"enabled": "no", "installFrom": obj{"location": "old-backups", "name": "b1"}}}),
			append(source, keyBackupRestore),
		},
		"OwnBucket": {fromOwnBucket(), source},
	} {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, tc.parameters, options{observed: settled()})
			for _, key := range tc.absent {
				if isComposed(rsp, key) {
					t.Errorf("%s is composed", key)
				}
			}
		})
	}
}
