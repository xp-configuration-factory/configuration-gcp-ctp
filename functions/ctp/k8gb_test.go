package main

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

// Both load balancers have to be created with the address, so nothing that makes
// one is composed before it is reserved.
func TestK8gbWaitsForItsAddress(t *testing.T) {
	cases := map[string]struct {
		observed observations
		address  any
	}{
		"Reserved":   {settled(), "203.0.113.7"},
		"NotYet":     {settled().but(keyK8gbAddress, obj{"atProvider": obj{"id": "x"}}), nil},
		"NotCreated": {settled().but(keyK8gbAddress, nil), nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, everything(), options{observed: tc.observed})
			if got := at(rsp, keyK8gbRelease, "spec", "forProvider", "values", "coredns", "service", "loadBalancerIP"); got != tc.address {
				t.Errorf("address of the Service for UDP: want %v, got %v", tc.address, got)
			}
			if got := at(rsp, keyK8gbCoreDNSTCP, "spec", "forProvider", "manifest", "spec", "loadBalancerIP"); got != tc.address {
				t.Errorf("address of the Service for TCP: want %v, got %v", tc.address, got)
			}
			if composed := at(rsp, keyK8gbRelease, "kind") != nil || at(rsp, keyK8gbCoreDNSTCP, "kind") != nil; composed != (tc.address != nil) {
				t.Errorf("composed: want %v, got %v", tc.address != nil, composed)
			}
		})
	}
}

func TestK8gbPeers(t *testing.T) {
	peer := func(id string, k8gb obj) obj {
		return controlPlane("other", "xr-"+id, obj{"id": id, "location": "us-east1", "k8gb": k8gb})
	}
	zone := obj{"enabled": "yes", "dnsZone": "gslb.example.org"}
	rsp := run(t, everything(), options{observed: settled(), peers: []obj{
		peer("zulu", zone),
		peer("tagged", with(zone, obj{"clusterGeoTag": "eu-one"})),
		peer("alpha", zone),
		peer("alpha", zone),
		peer("off", with(zone, obj{"enabled": "no"})),
		peer("other-zone", with(zone, obj{"dnsZone": "gslb.example.com"})),
		peer("same-tag", with(zone, obj{"clusterGeoTag": "gcp-europe-west4-my-ctp"})),
		controlPlane("other", "no-k8gb", obj{"id": "no-k8gb"}),
		controlPlane("other", "no-id", obj{"k8gb": zone}),
		controlPlane("platform", "my-xr", everything()),
	}})
	values := []string{"spec", "forProvider", "values", "k8gb"}
	got := []any{
		at(rsp, keyK8gbRelease, append(values, "clusterGeoTag")...),
		at(rsp, keyK8gbRelease, append(values, "extGslbClustersGeoTags")...),
	}
	want := []any{"gcp-europe-west4-my-ctp", "eu-one,gcp-us-east1-alpha,gcp-us-east1-zulu"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("own geo tag, and those of the peers (-want +got):\n%s", diff)
	}
}

func TestK8gbGeoTagIsTheXRs(t *testing.T) {
	k8gb := with(everything()["k8gb"].(obj), obj{"clusterGeoTag": "eu-one"})
	rsp := run(t, with(everything(), obj{"k8gb": k8gb}), options{observed: settled()})
	if got := at(rsp, keyK8gbRelease, "spec", "forProvider", "values", "k8gb", "clusterGeoTag"); got != "eu-one" {
		t.Errorf("geo tag: want eu-one, got %v", got)
	}
	if got, want := status(rsp, "k8gb", "nsName"), "gslb-ns-eu-one-gslb.example.org"; got != want {
		t.Errorf("name server: want %v, got %v", want, got)
	}
}
