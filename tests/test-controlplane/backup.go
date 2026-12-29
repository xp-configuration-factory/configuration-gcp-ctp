package main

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

		// The account id has at most 30 characters, 7 of them the suffix. A cut that ends in a "-" loses it. A dot
		// becomes a "-"; other characters that need replacing, and upper case, can't be in an id, since no composed
		// resource could have it in its name.
		backupAccount("backup-account-of-a-long-id",
			"platform.eu.west-1-dev-cp", "platform-eu-west-1-dev-backup"),
		// It begins with a letter, and the letter counts.
		backupAccount("backup-account-of-an-id-with-a-digit-first",
			"1st-platform-eu-west-one", "g1st-platform-eu-west-o-backup"),
	}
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
