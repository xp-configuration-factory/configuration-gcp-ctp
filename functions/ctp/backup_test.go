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
