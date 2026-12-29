package main

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

const (
	january  = "2026-01-01T00:00:00Z"
	february = "2026-02-01T00:00:00Z"
	march    = "2026-03-01T00:00:00Z"
)

// claimant is a ControlPlane that asks for the license Secret in a namespace.
func claimant(namespace, name, created, secretNamespace string) obj {
	c := controlPlane(namespace, name, obj{"id": name, "license": obj{"secretRef": obj{"name": secretName, "namespace": secretNamespace}}})
	if created != "" {
		c["metadata"].(obj)["creationTimestamp"] = created
	}
	return c
}

// holding makes a ControlPlane report that it has the license installed.
func holding(c obj) obj {
	c["status"] = obj{"controlplane": obj{"license": obj{"secretRef": obj{"name": secretName, "namespace": "licenses"}}}}
	return c
}

func terminating(c obj) obj {
	c["metadata"].(obj)["deletionTimestamp"] = march
	return c
}

func TestLicenseGuard(t *testing.T) {
	me := func(created string) obj { return claimant("m", "me", created, "licenses") }
	moved := holding(claimant("a", "moved", march, "another"))
	noNamespace := claimant("a", "other", january, "")
	delete(noNamespace["spec"].(obj)["parameters"].(obj)["license"].(obj)["secretRef"].(obj), "namespace")
	inDefault := claimant("m", "me", february, "default")
	noLicense := controlPlane("a", "other", obj{"id": "other"})
	noLicense["metadata"].(obj)["creationTimestamp"] = january
	noName := claimant("m", "me", february, "default")
	noName["spec"].(obj)["parameters"].(obj)["license"].(obj)["secretRef"].(obj)["name"] = ""

	cases := map[string]struct {
		xr    obj
		peers []obj
		want  string // the other ControlPlane that has the license; empty: this one
	}{
		"Alone":               {me(february), nil, ""},
		"OnlyItself":          {me(february), []obj{me(february)}, ""},
		"OlderPeer":           {me(february), []obj{claimant("z", "other", january, "licenses")}, "z/other"},
		"NewerPeer":           {me(february), []obj{claimant("a", "other", march, "licenses")}, ""},
		"OlderWithoutLicense": {me(february), []obj{noLicense}, ""},
		"OlderOnAnotherSecret": {
			me(february), []obj{claimant("a", "other", january, "another")}, "",
		},
		// The namespace of the Secret defaults, on either side.
		"DefaultNamespace": {inDefault, []obj{noNamespace}, "a/other"},
		// An empty name claims nothing, so one without a license isn't in its way.
		"EmptyName": {noName, []obj{noLicense}, ""},
		// The same name in another namespace is another ControlPlane.
		"SameName": {me(february), []obj{claimant("a", "me", january, "licenses")}, "a/me"},

		// A holder goes before an older one that holds nothing.
		"HolderIsNewer":    {me(january), []obj{holding(claimant("z", "other", march, "licenses"))}, "z/other"},
		"HoldsItself":      {holding(me(march)), []obj{claimant("a", "other", january, "licenses")}, ""},
		"BothHoldOlder":    {holding(me(february)), []obj{holding(claimant("z", "other", january, "licenses"))}, "z/other"},
		"HolderHasMovedOn": {me(january), []obj{moved}, "a/moved"},

		// Within one second namespace and name decide.
		"TieByNamespace":     {me(february), []obj{claimant("a", "z", february, "licenses")}, "a/z"},
		"TieByName":          {me(february), []obj{claimant("m", "a", february, "licenses")}, "m/a"},
		"TieWon":             {me(february), []obj{claimant("m", "z", february, "licenses")}, ""},
		"PeerWithoutCreated": {me(february), []obj{claimant("a", "a", "", "licenses")}, ""},
		"SelfWithoutCreated": {me(""), []obj{claimant("z", "z", march, "licenses")}, "z/z"},

		// One that is being deleted holds nothing.
		"TerminatingHolder": {me(february), []obj{terminating(holding(claimant("a", "other", january, "licenses")))}, ""},

		// The message names the one that has it, not the first in the list.
		"OldestOfThree": {me(march), []obj{claimant("a", "b", february, "licenses"), claimant("z", "c", january, "licenses")}, "z/c"},
		"HolderOfThree": {me(march), []obj{claimant("a", "b", january, "licenses"), holding(claimant("z", "c", february, "licenses"))}, "z/c"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, nil, options{xr: tc.xr, peers: tc.peers})
			var got any
			conditions, _ := status(rsp, "conditions").([]any)
			for _, c := range conditions {
				if dig(c, "type") == "LicenseConflict" {
					got = dig(c, "message")
				}
			}
			var want any
			if tc.want != "" {
				want = "License secret is already claimed by ControlPlane '" + tc.want + "'. Each ControlPlane must use a unique license secret."
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("conflict (-want +got):\n%s", diff)
			}
			composed := at(rsp, keyLicense, "kind") != nil && at(rsp, keyLicenseSecret, "kind") != nil
			if composed != (tc.want == "") || (status(rsp, "license") != nil) != composed {
				t.Errorf("license composed: %v, in the status: %v, but the conflict is with %q", composed, status(rsp, "license"), tc.want)
			}
		})
	}
}

// In a conflict the license that is installed stays, from the Secret it was
// installed from, whatever the spec says now.
func TestInstalledLicenseStays(t *testing.T) {
	installedFrom := func(ref obj) observations {
		o := settled()
		o[keyLicenseSecret]["spec"] = obj{"references": []any{obj{"patchesFrom": ref}}}
		return o
	}
	cases := map[string]struct {
		observed observations
		want     any
	}{
		"Same":             {installedFrom(obj{"name": secretName, "namespace": "licenses"}), obj{"name": secretName, "namespace": "licenses"}},
		"Another":          {installedFrom(obj{"name": "before", "namespace": "old"}), obj{"name": "before", "namespace": "old"}},
		"DefaultNamespace": {installedFrom(obj{"name": "before"}), obj{"name": "before", "namespace": "default"}},
		"NoReference":      {settled(), nil},
		"NotInstalled":     {settled().but(keyLicenseSecret, nil), nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			xr := claimant("platform", "my-xr", february, "licenses")
			rsp := run(t, nil, options{xr: xr, observed: tc.observed, peers: []obj{claimant("a", "other", january, "licenses")}})
			if diff := cmp.Diff(tc.want, status(rsp, "license", "secretRef")); diff != "" {
				t.Errorf("license in the status (-want +got):\n%s", diff)
			}
			var got any
			if references, _ := at(rsp, keyLicenseSecret, "spec", "references").([]any); len(references) == 1 {
				got = obj{"name": dig(references[0], "patchesFrom", "name"), "namespace": dig(references[0], "patchesFrom", "namespace")}
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("copied from (-want +got):\n%s", diff)
			}
		})
	}
}
