package main

import (
	"strings"
	"testing"
)

// The id of the account that is there must not change: another one is another
// account, without access to the backups.
func TestBackupAccountID(t *testing.T) {
	cases := map[string]struct{ id, want string }{
		"AsItIs":                 {"my-ctp", "my-ctp-backup"},
		"Lowercase":              {"My-CTP", "my-ctp-backup"},
		"OtherCharacters":        {"my.ctp_1", "my-ctp-1-backup"},
		"NotASCII":               {"é1", "g1-backup"},
		"HyphensAtTheEnds":       {"--my-ctp-.", "my-ctp-backup"},
		"BeginsWithADigit":       {"1ctp", "g1ctp-backup"},
		"DigitAfterAHyphen":      {"-1ctp", "g1ctp-backup"},
		"Empty":                  {"", "g-backup"},
		"NothingLeft":            {"-.-", "g-backup"},
		"LongestThatFits":        {strings.Repeat("a", 23), strings.Repeat("a", 23) + "-backup"},
		"Cut":                    {strings.Repeat("a", 23) + "b", strings.Repeat("a", 23) + "-backup"},
		"CutAfterTheG":           {strings.Repeat("1", 23), "g" + strings.Repeat("1", 22) + "-backup"},
		"CutAtAHyphen":           {strings.Repeat("a", 22) + "-b", strings.Repeat("a", 22) + "-backup"},
		"CutAtHyphens":           {strings.Repeat("a", 20) + "----b", strings.Repeat("a", 20) + "-backup"},
		"HyphensInTheMiddleStay": {"my--ctp", "my--ctp-backup"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := (&parameters{id: tc.id}).backupAccountID()
			if got != tc.want {
				t.Errorf("account id of %q: want %q, got %q", tc.id, tc.want, got)
			}
			if len(got) > 30 {
				t.Errorf("account id %q has %d characters, more than Google's 30", got, len(got))
			}
		})
	}
}

// The status prefers what the account reports. Everything that is composed takes
// the address that follows from the parameters, which is there from the start.
func TestBackupAccountEmail(t *testing.T) {
	const derived = "my-ctp-backup@my-project.iam.gserviceaccount.com"
	cases := map[string]struct {
		observed observations
		project  string
		status   any
	}{
		"NotCreated": {settled(), "my-project", derived},
		"Created": {
			settled().but(keyBackupIdentity, obj{"atProvider": obj{"email": "seen@my-project.iam.gserviceaccount.com"}}),
			"my-project", "seen@my-project.iam.gserviceaccount.com",
		},
		"NoProject": {settled(), "", nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, with(everything(), obj{"project": tc.project}), options{observed: tc.observed})
			if got := status(rsp, "backup", "serviceAccountEmail"); got != tc.status {
				t.Errorf("status: want %v, got %v", tc.status, got)
			}
			want := "serviceAccount:my-ctp-backup@" + tc.project + ".iam.gserviceaccount.com"
			if got := at(rsp, keyBackupBucketRole, "spec", "forProvider", "member"); got != want {
				t.Errorf("member: want %v, got %v", want, got)
			}
		})
	}
}

// What is no name of a bucket is as good as none.
func TestBucketName(t *testing.T) {
	for location, want := range map[string]string{
		"my-ctp-backups":        "my-ctp-backups",
		"a_b.c":                 "a_b.c",
		"abc":                   "abc",
		strings.Repeat("a", 63): strings.Repeat("a", 63),
		strings.Repeat("a", 64): "",
		"ab":                    "",
		"":                      "",
		"-abc":                  "",
		"abc-":                  "",
		"My-Backups":            "",
		"gs://backups":          "",
	} {
		if got := bucketName(location); got != want {
			t.Errorf("bucket of %q: want %q, got %q", location, want, got)
		}
	}
}
