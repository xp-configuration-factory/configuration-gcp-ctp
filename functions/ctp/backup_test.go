package main

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/resource"
)

// needBucket are the resources that can't be without the name of the bucket.
var needBucket = []resource.Name{keyBackupBucket, keyBackupConfig, keyBackupSchedule, keyBackupBucketRole}

// withoutLocation are the parameters with backup.location taken out.
func withoutLocation(parameters obj) obj {
	return with(parameters, obj{"backup": with(parameters["backup"].(obj), obj{"location": nil})})
}

// locationMissing is the message of the condition BackupLocationMissing, or empty
// without one.
func locationMissing(t *testing.T, rsp *fnv1.RunFunctionResponse) string {
	t.Helper()
	conditions, _ := status(rsp, "conditions").([]any)
	for _, c := range conditions {
		if dig(c, "type") != "BackupLocationMissing" {
			continue
		}
		if diff := cmp.Diff(obj{"status": "True", "reason": "MissingField"}, obj{"status": dig(c, "status"), "reason": dig(c, "reason")}); diff != "" {
			t.Errorf("condition (-want +got):\n%s", diff)
		}
		message, _ := dig(c, "message").(string)
		if !strings.Contains(message, "spec.parameters.backup.location") {
			t.Errorf("the message doesn't name the field: %q", message)
		}
		return message
	}
	return ""
}

// Without a location nothing is composed that needs the bucket. The rest of the
// backup is, and so is a restore from another bucket.
func TestBackupWithoutLocation(t *testing.T) {
	there := installed(t)
	for _, key := range needBucket {
		there = there.but(key, nil)
	}
	noName := with(everything(), obj{"backup": with(everything()["backup"].(obj), obj{"location": "gs://backups"})})
	for name, parameters := range map[string]obj{"Missing": withoutLocation(everything()), "NoName": noName} {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, parameters, options{observed: there})
			for _, key := range needBucket {
				if isComposed(rsp, key) {
					t.Errorf("%s is composed", key)
				}
			}
			for key := range there {
				if !isComposed(rsp, key) {
					t.Errorf("%s isn't composed", key)
				}
			}
			bs, err := json.Marshal(rsp.GetDesired().GetResources())
			if err != nil {
				t.Fatal(err)
			}
			for _, empty := range []string{`"name":""`, `"bucket":""`, `"crossplane.io/external-name":""`} {
				if strings.Contains(string(bs), empty) {
					t.Errorf("a resource has %s", empty)
				}
			}
			if locationMissing(t, rsp) == "" {
				t.Error("no condition says that the location is missing")
			}
			if s, _ := status(rsp, "backup").(map[string]any); s["enabled"] != "yes" || slices.Contains(slices.Collect(maps.Keys(s)), "bucketRef") {
				t.Errorf("status.controlplane.backup: want it enabled and without a bucketRef, got %v", s)
			}
			want := []string{
				"backup-bucket, backup-config and backup-schedule: composed once backup.location names a GCS bucket",
				"backup-bucket-role: composed once backup.location names a GCS bucket",
			}
			if diff := cmp.Diff(want, messages(rsp, fnv1.Severity_SEVERITY_NORMAL)); diff != "" {
				t.Errorf("messages (-want +got):\n%s", diff)
			}
		})
	}
}

// identified is the metadata and the spec of everything that is composed.
func identified(rsp *fnv1.RunFunctionResponse) map[string]any {
	out := map[string]any{}
	for name := range rsp.GetDesired().GetResources() {
		key := resource.Name(name)
		out[name] = obj{"metadata": at(rsp, key, "metadata"), "spec": at(rsp, key, "spec")}
	}
	return out
}

// Crossplane deletes what is missing from the desired state. So a location that is
// taken out takes nothing with it: neither the bucket nor UXP's access to it. What
// isn't there waits for a location.
func TestLocationTakenOut(t *testing.T) {
	for source, parameters := range map[string]obj{"OtherSource": everything(), "OwnSource": fromOwnBucket()} {
		// It has a schedule in both cases.
		parameters = with(parameters, obj{"backup": with(parameters["backup"].(obj), obj{"schedule": "@daily"})})
		there := settled()
		if source == "OwnSource" {
			there = there.but(keyBackupSourceConfig, nil).but(keyBackupSourceRole, nil)
		}
		before := run(t, parameters, options{observed: there})
		for key, r := range there {
			r["spec"] = at(before, key, "spec")
		}
		for name, gone := range map[string][]resource.Name{
			"AllThere":      nil,
			"NoBucket":      {keyBackupBucket},
			"NoConfig":      {keyBackupConfig},
			"NoSchedule":    {keyBackupSchedule},
			"NoRole":        {keyBackupBucketRole},
			"OnlyTheRole":   {keyBackupBucket, keyBackupConfig, keyBackupSchedule},
			"OnlyTheConfig": {keyBackupBucket, keyBackupSchedule, keyBackupBucketRole},
			"OnlyTheBucket": {keyBackupConfig, keyBackupSchedule, keyBackupBucketRole},
		} {
			t.Run(source+"/"+name, func(t *testing.T) {
				observed := there
				want := identified(before)
				for _, key := range gone {
					observed = observed.but(key, nil)
					delete(want, string(key))
				}
				rsp := run(t, withoutLocation(parameters), options{observed: observed})
				if diff := cmp.Diff(want, identified(rsp)); diff != "" {
					t.Errorf("composed (-with the location +without):\n%s", diff)
				}
				if got := status(rsp, "backup", "bucketRef"); got != "my-ctp-backups" {
					t.Errorf("status.controlplane.backup.bucketRef: want the bucket in use, got %v", got)
				}
				if m := locationMissing(t, rsp); !strings.Contains(m, "my-ctp-backups") {
					t.Errorf("the message doesn't name the bucket in use: %q", m)
				}
			})
		}
	}
}

// The bucket is what its external name says, not its resource. Without an external
// name, which earlier versions left empty, it is named after its resource.
func TestBucketInUse(t *testing.T) {
	for name, tc := range map[string]struct {
		external any
		want     string
	}{
		"ExternalName": {"other-backups", "other-backups"},
		"Empty":        {"", "my-ctp-backups"},
		"None":         {nil, "my-ctp-backups"},
	} {
		t.Run(name, func(t *testing.T) {
			there := settled()
			if tc.external != nil {
				there[keyBackupBucket]["metadata"].(obj)["annotations"] = obj{externalNameAnnotation: tc.external}
			}
			rsp := run(t, withoutLocation(everything()), options{observed: there})
			got := []any{
				annotation(rsp, keyBackupBucket, externalNameAnnotation),
				at(rsp, keyBackupConfig, "spec", "forProvider", "manifest", "spec", "objectStorage", "bucket"),
				at(rsp, keyBackupBucketRole, "spec", "forProvider", "bucket"),
			}
			if diff := cmp.Diff([]any{tc.want, tc.want, tc.want}, got); diff != "" {
				t.Errorf("bucket of backup-bucket, backup-config and backup-bucket-role (-want +got):\n%s", diff)
			}
		})
	}
}

// The condition is there only while the location is missing, and the location that
// is set wins over the bucket that is there.
func TestLocationSet(t *testing.T) {
	there := settled()
	there[keyBackupBucket]["metadata"].(obj)["annotations"] = obj{externalNameAnnotation: "other-backups"}
	rsp := run(t, everything(), options{observed: there})
	if m := locationMissing(t, rsp); m != "" {
		t.Errorf("the location is set, but the condition says: %q", m)
	}
	if got := annotation(rsp, keyBackupBucket, externalNameAnnotation); got != "my-ctp-backups" {
		t.Errorf("external name: want the location, got %v", got)
	}
	off := with(everything(), obj{"backup": obj{"enabled": "no"}})
	if m := locationMissing(t, run(t, off, options{observed: there})); m != "" {
		t.Errorf("the backup is off, but the condition says: %q", m)
	}
}

// The provider can't move a Bucket to another bucket. So the one that is there goes
// when the location names another, and then there is one for the location. It goes
// only once its deletion leaves the bucket, and the backups in it.
func TestBucketFollowsLocation(t *testing.T) {
	const old, new = "before-backups", "my-ctp-backups"
	everyPolicy := []any{"*"}
	noDelete := []any{"Observe", "Create", "Update", "LateInitialize"}
	retained := everything()
	thrownAway := with(retained, obj{"backup": with(retained["backup"].(obj), obj{"retainOnDelete": "no"})})
	moved := "backup-bucket: composed for the bucket my-ctp-backups once the one for before-backups is gone; the bucket before-backups stays, with its backups"
	for name, tc := range map[string]struct {
		parameters obj
		reports    any   // status.atProvider.id, nil without one
		policies   []any // that the one that is there has, nil without any
		want       any   // the bucket of the one that is composed, nil without one
		deletes    bool  // the one that is composed takes its bucket with it
		message    string
	}{
		"Same":                       {retained, new, noDelete, new, false, ""},
		"SameWithProject":            {retained, "my-project/" + new, noDelete, new, false, ""},
		"SameNotRetained":            {thrownAway, new, everyPolicy, new, true, ""},
		"SameRetainedFromNowOn":      {retained, new, everyPolicy, new, false, ""},
		"NoBucketYet":                {retained, nil, noDelete, new, false, ""},
		"NoBucketYetNotRetained":     {thrownAway, nil, everyPolicy, new, true, ""},
		"Other":                      {retained, old, noDelete, nil, false, moved},
		"OtherWithProject":           {retained, "my-project/" + old, noDelete, nil, false, moved},
		"OtherNotRetained":           {thrownAway, old, everyPolicy, old, false, moved},
		"OtherNamedDelete":           {thrownAway, old, append([]any{"Delete"}, noDelete...), old, false, moved},
		"OtherDefaultPolicies":       {thrownAway, old, nil, old, false, moved},
		"OtherNoLongerDeletes":       {thrownAway, old, noDelete, nil, false, moved},
		"OtherRetainedFromNowOn":     {retained, old, everyPolicy, old, false, moved},
		"OtherNoLocation":            {withoutLocation(retained), old, noDelete, old, false, ""},
		"OtherNoLocationNotRetained": {withoutLocation(thrownAway), old, everyPolicy, old, true, ""},
	} {
		t.Run(name, func(t *testing.T) {
			status := obj{}
			if tc.reports != nil {
				status = obj{"atProvider": obj{"id": tc.reports}}
			}
			there := settled().but(keyBackupBucket, status)
			// It can be the new one before the provider has looked at it.
			there[keyBackupBucket]["metadata"].(obj)["annotations"] = obj{externalNameAnnotation: new}
			there[keyBackupBucket]["spec"] = obj{}
			if tc.policies != nil {
				there[keyBackupBucket]["spec"] = obj{"managementPolicies": tc.policies}
			}
			rsp := run(t, tc.parameters, options{observed: there})
			if got := annotation(rsp, keyBackupBucket, externalNameAnnotation); got != tc.want {
				t.Errorf("bucket of backup-bucket: want %v, got %v", tc.want, got)
			}
			if tc.want == nil {
				if isComposed(rsp, keyBackupBucket) {
					t.Error("backup-bucket is composed")
				}
			} else {
				want := obj{"managementPolicies": noDelete, "forceDestroy": false}
				if tc.deletes {
					want = obj{"managementPolicies": everyPolicy, "forceDestroy": true}
				}
				if diff := cmp.Diff(want, obj{
					"managementPolicies": at(rsp, keyBackupBucket, "spec", "managementPolicies"),
					"forceDestroy":       at(rsp, keyBackupBucket, "spec", "forProvider", "forceDestroy"),
				}); diff != "" {
					t.Errorf("backup-bucket (-want +got):\n%s", diff)
				}
			}
			var want []string
			if tc.message != "" {
				want = []string{tc.message}
			}
			if diff := cmp.Diff(want, messages(rsp, fnv1.Severity_SEVERITY_NORMAL)); diff != "" {
				t.Errorf("messages (-want +got):\n%s", diff)
			}
		})
	}
}

// A Bucket that is being deleted without its bucket doesn't get Delete back when the
// location is changed back meanwhile. One that is deleted otherwise is composed as
// ever.
func TestDeletedBucketKeepsBackups(t *testing.T) {
	noDelete := []any{"Observe", "Create", "Update", "LateInitialize"}
	parameters := with(everything(), obj{"backup": with(everything()["backup"].(obj), obj{"retainOnDelete": "no"})})
	for name, tc := range map[string]struct {
		parameters obj
		deleted    any
		policies   []any
		want       []any
	}{
		"ChangedBack":     {parameters, "2026-01-01T00:00:00Z", noDelete, noDelete},
		"LocationGone":    {withoutLocation(parameters), "2026-01-01T00:00:00Z", noDelete, noDelete},
		"WithItsBucket":   {parameters, "2026-01-01T00:00:00Z", []any{"*"}, []any{"*"}},
		"NotBeingDeleted": {parameters, nil, noDelete, []any{"*"}},
	} {
		t.Run(name, func(t *testing.T) {
			there := settled().but(keyBackupBucket, obj{"atProvider": obj{"id": "my-ctp-backups"}})
			if tc.deleted != nil {
				there[keyBackupBucket]["metadata"].(obj)["deletionTimestamp"] = tc.deleted
			}
			there[keyBackupBucket]["spec"] = obj{"managementPolicies": tc.policies}
			rsp := run(t, tc.parameters, options{observed: there})
			if diff := cmp.Diff(any(tc.want), at(rsp, keyBackupBucket, "spec", "managementPolicies")); diff != "" {
				t.Errorf("managementPolicies (-want +got):\n%s", diff)
			}
		})
	}
}

// The role is for the bucket of the location, whatever the Bucket is called. The
// provider can't move one that is there, so that goes before there is another. A
// role for the right bucket stays, and so does one that couldn't be composed again
// right away.
func TestRoleFollowsBucket(t *testing.T) {
	reference := obj{"name": "my-ctp-backups"}
	uxpFailed := settled().but(keyUXPRelease, obj{"atProvider": obj{"state": "failed"}})
	moved := "backup-bucket-role: composed for the bucket my-ctp-backups once the one for before-backups is deleted"
	for name, tc := range map[string]struct {
		parameters obj
		observed   observations
		role       obj // spec.forProvider of the one that is there, nil without one
		want       any // the bucket of the one that is composed, nil without one
		message    string
	}{
		"NoRole":              {everything(), settled(), nil, "my-ctp-backups", ""},
		"SameBucket":          {everything(), settled(), obj{"bucket": "my-ctp-backups"}, "my-ctp-backups", ""},
		"SameByReference":     {everything(), settled(), obj{"bucket": "my-ctp-backups", "bucketRef": reference}, "my-ctp-backups", ""},
		"UnresolvedReference": {everything(), settled(), obj{"bucketRef": reference}, "my-ctp-backups", ""},
		"OtherBucket":         {everything(), settled(), obj{"bucket": "before-backups"}, nil, moved},
		"OtherByReference":    {everything(), settled(), obj{"bucket": "before-backups", "bucketRef": reference}, nil, moved},
		"OtherUXPFailed":      {everything(), uxpFailed, obj{"bucket": "before-backups"}, "before-backups", ""},
		"OtherNoLocation":     {withoutLocation(everything()), settled(), obj{"bucket": "before-backups"}, "before-backups", ""},
		"OnlyAReference": {
			withoutLocation(everything()), settled().but(keyBackupBucket, nil).but(keyBackupConfig, nil),
			obj{"bucketRef": reference}, "my-ctp-backups", "",
		},
	} {
		t.Run(name, func(t *testing.T) {
			there := maps.Clone(tc.observed)
			if tc.role == nil {
				there = there.but(keyBackupBucketRole, nil)
			} else {
				there[keyBackupBucketRole]["spec"] = obj{"forProvider": tc.role}
			}
			rsp := run(t, tc.parameters, options{observed: there})
			if got := at(rsp, keyBackupBucketRole, "spec", "forProvider", "bucket"); got != tc.want {
				t.Errorf("bucket of backup-bucket-role: want %v, got %v", tc.want, got)
			}
			if tc.want == nil && isComposed(rsp, keyBackupBucketRole) {
				t.Error("backup-bucket-role is composed")
			}
			if at(rsp, keyBackupBucketRole, "spec", "forProvider", "bucketRef") != nil {
				t.Error("backup-bucket-role has a reference")
			}
			var got []string
			for _, m := range messages(rsp, fnv1.Severity_SEVERITY_NORMAL) {
				if strings.HasPrefix(m, string(keyBackupBucketRole)) {
					got = append(got, m)
				}
			}
			var want []string
			if tc.message != "" {
				want = []string{tc.message}
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("messages about the role (-want +got):\n%s", diff)
			}
		})
	}
}

// The role on the bucket to restore from can't move to another either. The function
// used to change its bucket in place, which the provider refuses, so only what that
// reports says which bucket the role is for.
func TestSourceRoleFollowsBucket(t *testing.T) {
	uxpFailed := settled().but(keyUXPRelease, obj{"atProvider": obj{"state": "failed"}})
	moved := "backup-source-role: composed for the bucket old-backups once the one for before-backups is deleted"
	for name, tc := range map[string]struct {
		observed observations
		reports  obj // the status of the role that is there, nil without one
		want     any // the bucket of the one that is composed, nil without one
		message  string
	}{
		"NoRole":         {settled(), nil, "old-backups", ""},
		"SameBucket":     {settled(), roleFor("old-backups"), "old-backups", ""},
		"NotCreatedYet":  {settled(), obj{}, "old-backups", ""},
		"OtherBucket":    {settled(), roleFor("before-backups"), nil, moved},
		"OtherUXPFailed": {uxpFailed, roleFor("before-backups"), "before-backups", ""},
	} {
		t.Run(name, func(t *testing.T) {
			there := tc.observed.but(keyBackupSourceRole, tc.reports)
			if tc.reports != nil {
				there[keyBackupSourceRole]["spec"] = obj{"forProvider": obj{"bucket": "old-backups"}}
			}
			rsp := run(t, everything(), options{observed: there})
			if got := at(rsp, keyBackupSourceRole, "spec", "forProvider", "bucket"); got != tc.want {
				t.Errorf("bucket of backup-source-role: want %v, got %v", tc.want, got)
			}
			if tc.want == nil && isComposed(rsp, keyBackupSourceRole) {
				t.Error("backup-source-role is composed")
			}
			var want []string
			if tc.message != "" {
				want = []string{tc.message}
			}
			if diff := cmp.Diff(want, messages(rsp, fnv1.Severity_SEVERITY_NORMAL)); diff != "" {
				t.Errorf("messages (-want +got):\n%s", diff)
			}
		})
	}
}
