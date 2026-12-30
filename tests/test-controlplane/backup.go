package main

import "slices"

func backupCases() []testCase {
	return []testCase{
		{
			name: "backup-enabled",
			xr:   xr(obj{"backup": backupOn}),
			expected: list{
				expect(bucketType, "mybackup001", merge(
					obj{"managementPolicies": list{"Observe", "Create", "Update", "LateInitialize"}},
					forProvider(obj{"location": "us-central1", "forceDestroy": false}),
				)),
				expect(objectType, "test-cp-backup-config", manifest(obj{"spec": obj{"objectStorage": obj{
					"provider":    "GCP",
					"bucket":      "mybackup001",
					"credentials": obj{"source": "InjectedIdentity"},
				}}})),
				// Known before anything is there, so UXP is installed with it.
				uxpActsAs("test-cp-backup@my-project.iam.gserviceaccount.com"),
				exists(objectType, "test-cp-backup-rbac"),
				exists(objectType, "test-cp-backup-rbac-binding"),
				// No schedule, no installFrom, and nothing of what waits for UXP.
				expectXR(composes(smallestAnd(
					ref{bucketType, "mybackup001"},
					ref{objectType, "test-cp-backup-config"},
					ref{objectType, "test-cp-backup-rbac"},
					ref{objectType, "test-cp-backup-rbac-binding"},
				)...)),
			},
		},

		// The XRD doesn't ask for a location. Without one nothing is composed that needs the bucket, also not once UXP
		// runs, and a condition says what is missing. The rest of the backup is there.
		{
			name:     "backup-without-location",
			xr:       xr(obj{"backup": obj{"enabled": "yes", "schedule": "@daily"}}),
			observed: list{deployedRelease("test-cp-uxp", "uxp-release")},
			expected: list{
				expectXR(merge(
					composes(smallestAnd(
						ref{objectType, "test-cp-backup-rbac"},
						ref{objectType, "test-cp-backup-rbac-binding"},
						ref{serviceAccountType, "test-cp-backup-identity"},
						ref{serviceAccountMemberType, "test-cp-backup-wi-binding"},
						ref{objectType, "test-cp-backup-sa"},
						ref{objectType, "test-cp-controller-restart"},
					)...),
					status(obj{
						"backup": exact(obj{
							"enabled":             "yes",
							"serviceAccountEmail": "test-cp-backup@my-project.iam.gserviceaccount.com",
						}),
						"conditions": list{
							obj{"type": "Ready"},
							locationMissing("Backup is on, but spec.parameters.backup.location is missing or isn't the name of a " +
								"GCS bucket, so nothing is backed up. Set it to the name of the bucket for the backups."),
						},
					}),
				)),
			},
		},

		// UXP's own Backup, BackupSchedule and Restore objects can run again in the control plane that is restored
		// from a backup that has them.
		{
			name: "with-schedule",
			xr:   xr(obj{"backup": merge(backupOn, obj{"schedule": "@daily"})}),
			expected: list{
				expect(objectType, "test-cp-backup-schedule", manifest(exact(obj{
					"apiVersion": "admin.uxp.upbound.io/v1beta1",
					"kind":       "BackupSchedule",
					"metadata":   obj{"name": "test-cp-schedule"},
					"spec": obj{
						"schedule":  "@daily",
						"configRef": obj{"name": "test-cp-backup"},
						"excludedResources": list{
							"backups.admin.uxp.upbound.io",
							"backupschedules.admin.uxp.upbound.io",
							"restores.admin.uxp.upbound.io",
						},
					},
				}).(obj))),
			},
		},

		// The account id has at most 30 characters, 7 of them the suffix. A cut that ends in a "-" loses it. A dot
		// becomes a "-"; other characters that need replacing, and upper case, can't be in an id, since no composed
		// resource could have it in its name.
		backupAccount("backup-account-of-a-long-id",
			"platform.eu.west-1-dev-cp", "platform-eu-west-1-dev-backup"),
		// It begins with a letter, and the letter counts.
		backupAccount("backup-account-of-an-id-with-a-digit-first",
			"1st-platform-eu-west-one", "g1st-platform-eu-west-o-backup"),

		// Without installFrom UXP has its own bucket, and nothing else.
		{
			name:     "backup-own-bucket-only",
			xr:       xr(obj{"backup": backupOn}),
			observed: withBackupAccess(),
			expected: list{composesBackup()},
		},

		// A Bucket for which the provider hasn't found or created a bucket yet gets the new location in place. It keeps its
		// metadata.name, so that isn't the name of the bucket.
		{
			name:     "backup-location-changed",
			xr:       xr(obj{"backup": backupOn}),
			observed: list{deployedRelease("test-cp-uxp", "uxp-release"), renamedBucket},
			expected: list{
				existsAs(bucketType, "before001", "mybackup001"),
				ownBucketRole,
				composesBackupIn("before001", ownBucketRoleRef),
			},
		},

		// The role that is there can't move to another bucket. It goes, and once it is gone one for the new bucket is composed.
		{
			name: "backup-location-changed-role-there",
			xr:   xr(obj{"backup": backupOn}),
			observed: list{
				deployedRelease("test-cp-uxp", "uxp-release"), renamedBucket,
				observed(bucketMemberType, "test-cp-backup-bucket-role", "backup-bucket-role", obj{"spec": forProvider(obj{
					"bucket": "before001", "bucketRef": obj{"name": "mybackup001"},
				})}),
			},
			expected: list{composesBackupIn("before001")},
		},

		// The Bucket is for the old location's bucket. The provider can't move it to another, whatever its external name says. So
		// it goes, and the bucket stays with its backups, because the Bucket has no Delete in its policies. Once it is gone,
		// one is composed for the new location, as in backup-own-bucket-only.
		{
			name:     "backup-location-changed-bucket-there",
			xr:       xr(obj{"backup": backupOn}),
			observed: list{deployedRelease("test-cp-uxp", "uxp-release"), bucketOf("before001", "Observe", "Create", "Update", "LateInitialize")},
			expected: list{
				ownBucketRole,
				expect(objectType, "test-cp-backup-config", manifest(obj{"spec": obj{"objectStorage": obj{"bucket": "mybackup001"}}})),
				composesWithoutBucket(ownBucketRoleRef),
			},
		},

		// This one would delete the bucket with all its backups, so it doesn't go before it has lost Delete.
		{
			name:     "backup-location-changed-bucket-not-retained",
			xr:       xr(obj{"backup": merge(backupOn, obj{"retainOnDelete": "no"})}),
			observed: list{deployedRelease("test-cp-uxp", "uxp-release"), bucketOf("before001", "*")},
			expected: list{
				expectAs(bucketType, "before001", "before001", merge(
					obj{"managementPolicies": list{"Observe", "Create", "Update", "LateInitialize"}},
					forProvider(obj{"location": "us-central1", "forceDestroy": false}),
				)),
				ownBucketRole,
				composesBackupIn("before001", ownBucketRoleRef),
			},
		},

		// It has lost it, and goes.
		{
			name:     "backup-location-changed-bucket-now-retained",
			xr:       xr(obj{"backup": merge(backupOn, obj{"retainOnDelete": "no"})}),
			observed: list{deployedRelease("test-cp-uxp", "uxp-release"), bucketOf("before001", "Observe", "Create", "Update", "LateInitialize")},
			expected: list{composesWithoutBucket(ownBucketRoleRef)},
		},

		// The Bucket of a location that didn't change stays as it is.
		{
			name:     "backup-location-unchanged-not-retained",
			xr:       xr(obj{"backup": merge(backupOn, obj{"retainOnDelete": "no"})}),
			observed: list{deployedRelease("test-cp-uxp", "uxp-release"), bucketOf("mybackup001", "*")},
			expected: list{
				expectAs(bucketType, "mybackup001", "mybackup001", merge(
					obj{"managementPolicies": list{"*"}}, forProvider(obj{"forceDestroy": true}),
				)),
				composesBackup(),
			},
		},

		// A role that an earlier version gave a reference, on a control plane whose location never changed. It stays.
		{
			name: "backup-role-with-reference",
			xr:   xr(obj{"backup": backupOn}),
			observed: list{
				deployedRelease("test-cp-uxp", "uxp-release"),
				observed(bucketMemberType, "test-cp-backup-bucket-role", "backup-bucket-role", obj{"spec": forProvider(obj{
					"bucket": "mybackup001", "bucketRef": obj{"name": "mybackup001"},
				})}),
			},
			expected: list{ownBucketRole, composesBackup()},
		},

		// The backup of another control plane. Its bucket gets a BackupConfig of its own, and UXP may only read it. The
		// Restore waits until it can.
		{
			name:     "with-install-from",
			xr:       xr(obj{"backup": installFrom}),
			observed: withBackupAccess("backup-source-role"),
			expected: list{
				expect(objectType, "test-cp-backup-config", manifest(obj{"spec": obj{"objectStorage": obj{"bucket": "mybackup001"}}})),
				expect(objectType, "test-cp-backup-source-config", manifest(exact(sourceConfig).(obj))),
				ownBucketRole,
				expect(bucketMemberType, "test-cp-backup-source-role", forProvider(exact(obj{
					"bucket": "oldbackup001",
					"role":   "roles/storage.objectViewer",
					"member": "serviceAccount:test-cp-backup@my-project.iam.gserviceaccount.com",
				}).(obj))),
				composesBackup(sourceConfigRef, sourceRoleRef),
			},
		},

		// Nothing updates the Restore or deletes it with its Object.
		{
			name:     "install-from-restores",
			xr:       xr(obj{"backup": installFrom}),
			observed: withBackupAccess(),
			expected: list{
				expect(objectType, "test-cp-backup-restore", merge(
					obj{"managementPolicies": list{"Observe", "Create"}},
					manifest(exact(restoreOf("test-cp-backup-source", "old-cp-backup-002")).(obj)),
				)),
				composesBackup(sourceConfigRef, sourceRoleRef, restoreRef),
			},
		},

		// The backup is in the control plane's own bucket, which it can read already.
		{
			name:     "install-from-own-bucket",
			xr:       xr(obj{"backup": fromOwnBucket}),
			observed: withBackupAccess(),
			expected: list{
				expect(objectType, "test-cp-backup-restore",
					manifest(exact(restoreOf("test-cp-backup", "lost-cp-backup-007")).(obj))),
				composesBackup(restoreRef),
			},
		},

		// The control plane's own bucket is now the one to restore from. UXP's access is still that to the bucket before, so
		// there is no Restore yet: it happens only once. A role of an earlier version has a reference besides the bucket.
		{
			name: "install-from-own-bucket-role-for-other",
			xr:   xr(obj{"backup": fromOwnBucket}),
			observed: withBackupAccessBut("backup-bucket-role", obj{
				"spec":   forProvider(obj{"bucket": "before001", "bucketRef": obj{"name": "mybackup001"}}),
				"status": readyFor(roleFor("before001")),
			}),
			expected: list{composesBackupIn("mybackup001")},
		},

		// The BackupConfig in the cluster still names the bucket before.
		{
			name:     "install-from-own-bucket-config-for-other",
			xr:       xr(obj{"backup": fromOwnBucket}),
			observed: withBackupAccessBut("backup-config", obj{"status": readyFor(configFor("before001"))}),
			expected: list{
				expect(objectType, "test-cp-backup-config", manifest(obj{"spec": obj{"objectStorage": obj{"bucket": "mybackup001"}}})),
				composesBackup(),
			},
		},

		// The same for another source. Its role can't move to another bucket, whatever its spec says, so it goes, and once it is
		// gone one for the new bucket is composed, as in install-from-role-gone. Then the Restore follows.
		{
			name: "install-from-changed",
			xr:   xr(obj{"backup": installFrom}),
			observed: withBackupAccessBut("backup-source-role", obj{
				"spec":   forProvider(obj{"bucket": "oldbackup001"}),
				"status": readyFor(roleFor("before001")),
			}),
			expected: list{composesBackup(sourceConfigRef)},
		},
		{
			name:     "install-from-role-gone",
			xr:       xr(obj{"backup": installFrom}),
			observed: withBackupAccessBut("backup-source-role", nil),
			expected: list{
				expect(bucketMemberType, "test-cp-backup-source-role", forProvider(obj{"bucket": "oldbackup001"})),
				composesBackup(sourceConfigRef, sourceRoleRef),
			},
		},
		{
			name:     "install-from-config-for-other",
			xr:       xr(obj{"backup": installFrom}),
			observed: withBackupAccessBut("backup-source-config", obj{"status": readyFor(configFor("before001"))}),
			expected: list{
				expect(objectType, "test-cp-backup-source-config", manifest(exact(sourceConfig).(obj))),
				composesBackup(sourceConfigRef, sourceRoleRef),
			},
		},

		// Restored. From here on the Object only watches, also when UXP's release fails for a while.
		{
			name: "install-from-restored",
			xr:   xr(obj{"backup": installFrom}),
			observed: list{
				observed(releaseType, "test-cp-uxp", "uxp-release", obj{"status": obj{"atProvider": obj{"state": "failed"}}}),
				observed(objectType, "test-cp-backup-restore", "backup-restore", obj{
					"spec":   obj{"managementPolicies": list{"Observe", "Create"}},
					"status": obj{"atProvider": obj{"manifest": obj{"status": obj{"phase": "Completed"}}}},
				}),
			},
			expected: list{expect(objectType, "test-cp-backup-restore", obj{"managementPolicies": list{"Observe"}})},
		},

		// Someone deleted the finished Restore in the cluster. Another one would put the old state back.
		{
			name: "install-from-restore-deleted",
			xr:   xr(obj{"backup": installFrom}),
			observed: append(withBackupAccess(), observed(objectType, "test-cp-backup-restore", "backup-restore",
				obj{"spec": obj{"managementPolicies": list{"Observe"}}})),
			expected: list{expect(objectType, "test-cp-backup-restore", obj{"managementPolicies": list{"Observe"}})},
		},
	}
}

// locationMissing is the condition of an XR whose backup is on without a usable location.
func locationMissing(message string) obj {
	return obj{"type": "BackupLocationMissing", "status": "True", "reason": "MissingField", "message": message}
}

// installFrom restores from another bucket than the control plane's own.
var installFrom = merge(backupOn, obj{
	"installFrom": obj{"location": "oldbackup001", "name": "old-cp-backup-002"},
})

// fromOwnBucket restores from the control plane's own.
var fromOwnBucket = merge(backupOn, obj{
	"installFrom": obj{"location": "mybackup001", "name": "lost-cp-backup-007"},
})

var sourceConfig = obj{
	"apiVersion": "admin.uxp.upbound.io/v1beta1",
	"kind":       "BackupConfig",
	"metadata":   obj{"name": "test-cp-backup-source"},
	"spec": obj{"objectStorage": obj{
		"provider":    "GCP",
		"bucket":      "oldbackup001",
		"credentials": obj{"source": "InjectedIdentity"},
	}},
}

func restoreOf(config, backup string) obj {
	return obj{
		"apiVersion": "admin.uxp.upbound.io/v1beta1",
		"kind":       "Restore",
		"metadata":   obj{"name": "test-cp-restore"},
		"spec":       obj{"configRef": obj{"name": config}, "backupName": backup},
	}
}

var (
	sourceConfigRef = ref{objectType, "test-cp-backup-source-config"}
	sourceRoleRef   = ref{bucketMemberType, "test-cp-backup-source-role"}
	restoreRef      = ref{objectType, "test-cp-backup-restore"}
)

// withBackupAccess is a control plane whose UXP can read its own bucket and the one to restore from, but for the
// resources unready. The XR decides which of these are composed.
func withBackupAccess(unready ...string) list {
	out := list{observed(releaseType, "test-cp-uxp", "uxp-release", obj{
		"spec":   forProvider(uxpManagerValues(obj{"customAnnotations": actsAs("test-cp-backup@my-project.iam.gserviceaccount.com")})),
		"status": deployed,
	})}
	for _, r := range backupAccess {
		condition := isReady()
		if slices.Contains(unready, r.key) {
			condition = notReady()
		}
		out = append(out, observed(r.ref.resourceType, r.ref.name, r.key,
			obj{"status": merge(r.reported, obj{"conditions": list{condition}})}))
	}
	return out
}

// withBackupAccessBut is withBackupAccess with these fields of the resource key; nil removes it.
func withBackupAccessBut(key string, fields obj) list {
	out := withBackupAccess()
	i := slices.IndexFunc(out, func(r any) bool {
		return r.(obj)["metadata"].(obj)["annotations"].(obj)[resourceName] == key
	})
	if fields == nil {
		return slices.Delete(out, i, i+1)
	}
	out[i] = merge(out[i].(obj), fields)
	return out
}

// backupAccess is what gives UXP access to the backups, with what the providers report for it.
var backupAccess = []struct {
	key      string
	ref      ref
	reported obj
}{
	{"backup-config", ref{objectType, "test-cp-backup-config"}, configFor("mybackup001")},
	{"backup-identity", ref{serviceAccountType, "test-cp-backup-identity"}, nil},
	{"backup-wi-binding", ref{serviceAccountMemberType, "test-cp-backup-wi-binding"}, nil},
	{"backup-bucket-role", ownBucketRoleRef, roleFor("mybackup001")},
	{"backup-source-config", sourceConfigRef, configFor("oldbackup001")},
	{"backup-source-role", sourceRoleRef, roleFor("oldbackup001")},
}

// roleFor is what the provider reports for a role on this bucket.
func roleFor(bucket string) obj { return obj{"atProvider": obj{"bucket": "b/" + bucket}} }

// configFor is what the provider reports for a BackupConfig of this bucket.
func configFor(bucket string) obj {
	return obj{"atProvider": obj{"manifest": obj{"spec": obj{"objectStorage": obj{"bucket": bucket}}}}}
}

// readyFor is the status of a resource that is ready, with what its provider reports.
func readyFor(reported obj) obj { return merge(reported, obj{"conditions": list{isReady()}}) }

// renamedBucket is a Bucket that was composed for another location, before there is a bucket.
var renamedBucket = observed(bucketType, "before001", "backup-bucket", obj{})

// bucketOf is a Bucket for which the provider reports this bucket, while its external name is that of the new location
// already.
func bucketOf(bucket string, policies ...any) obj {
	return obj{
		"apiVersion": bucketType.apiVersion,
		"kind":       bucketType.kind,
		"metadata": obj{
			"name": bucket, "namespace": "default",
			"annotations": obj{resourceName: "backup-bucket", externalName: "mybackup001"},
		},
		"spec":   obj{"managementPolicies": list(policies)},
		"status": obj{"atProvider": obj{"id": bucket}},
	}
}

var ownBucketRoleRef = ref{bucketMemberType, "test-cp-backup-bucket-role"}

// ownBucketRole expects UXP's access to the bucket for its backups, by the name of the bucket.
var ownBucketRole = expect(ownBucketRoleRef.resourceType, ownBucketRoleRef.name, forProvider(exact(obj{
	"bucket": "mybackup001",
	"role":   "roles/storage.objectAdmin",
	"member": "serviceAccount:test-cp-backup@my-project.iam.gserviceaccount.com",
}).(obj)))

// composesBackup expects the XR to compose the smallest control plane, its backup with access to the bucket, and more.
func composesBackup(more ...ref) obj {
	return composesBackupIn("mybackup001", append([]ref{ownBucketRoleRef}, more...)...)
}

// composesBackupIn is composesBackup with this metadata.name of the Bucket, and without the access to it.
func composesBackupIn(bucket string, more ...ref) obj {
	return composesWithoutBucket(append([]ref{{bucketType, bucket}}, more...)...)
}

// composesWithoutBucket is composesBackup without the Bucket and the access to it.
func composesWithoutBucket(more ...ref) obj {
	return expectXR(composes(smallestAnd(append([]ref{
		{objectType, "test-cp-backup-config"},
		{objectType, "test-cp-backup-rbac"},
		{objectType, "test-cp-backup-rbac-binding"},
		{serviceAccountType, "test-cp-backup-identity"},
		{serviceAccountMemberType, "test-cp-backup-wi-binding"},
		{objectType, "test-cp-backup-sa"},
		{objectType, "test-cp-controller-restart"},
	}, more...)...)...))
}

// backupAccount expects the backup's service account of a ControlPlane with this id, everywhere it is named. UXP is
// deployed: the account waits for it.
func backupAccount(name, id, accountID string) testCase {
	email := accountID + "@my-project.iam.gserviceaccount.com"
	return testCase{
		name:     name,
		xr:       smallestXR(obj{"id": id, "backup": backupOn}),
		observed: list{deployedRelease("test-cp-uxp", "uxp-release")},
		expected: list{
			existsAs(serviceAccountType, id+"-backup-identity", accountID),
			expect(serviceAccountMemberType, id+"-backup-wi-binding",
				forProvider(obj{"serviceAccountId": "projects/my-project/serviceAccounts/" + email})),
			expect(bucketMemberType, id+"-backup-bucket-role", forProvider(obj{"member": "serviceAccount:" + email})),
			expect(objectType, id+"-backup-sa", manifest(obj{"metadata": obj{"annotations": actsAs(email)}})),
			uxpActsAs(email),
			expectXR(status(obj{"backup": obj{"serviceAccountEmail": email}})),
		},
	}
}

// uxpActsAs expects the values of UXP's release, whole: they give its controller the Google service account. The chart
// sets customAnnotations on the controller's service account and on its pods.
func uxpActsAs(email string) obj {
	values := uxpManagerValues(obj{"metering": uxpMetering, "customAnnotations": actsAs(email)})["values"]
	return expect(releaseType, "test-cp-uxp", forProvider(obj{"values": exact(values)}))
}
