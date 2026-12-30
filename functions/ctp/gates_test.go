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

// installed is settled, with the specs that the function gave the resources.
func installed(t *testing.T) observations {
	t.Helper()
	out := settled()
	for key, spec := range specs(run(t, everything(), options{observed: out})) {
		if r, ok := out[key]; ok {
			r["spec"] = spec
		}
	}
	return out
}

// silent is without what any resource reports: every gate is closed.
func (o observations) silent() observations {
	out := maps.Clone(o)
	for key := range o {
		out = out.but(key, obj{})
	}
	return out
}

func specs(rsp *fnv1.RunFunctionResponse) map[resource.Name]any {
	out := map[resource.Name]any{}
	for name := range rsp.GetDesired().GetResources() {
		out[resource.Name(name)] = at(rsp, resource.Name(name), "spec")
	}
	return out
}

// Crossplane deletes what is missing from the desired state. So whatever a
// resource stops reporting, everything that is there stays, as it is.
func TestClosedGateChangesNothing(t *testing.T) {
	there := installed(t)
	want := specs(run(t, everything(), options{observed: there}))
	check := func(t *testing.T, o options, ignored ...resource.Name) {
		t.Helper()
		rsp := run(t, everything(), o)
		got, want := specs(rsp), maps.Clone(want)
		for _, key := range ignored {
			delete(got, key)
			delete(want, key)
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("specs (-everything reported +now):\n%s", diff)
		}
		if waiting := messages(rsp, fnv1.Severity_SEVERITY_NORMAL); len(ignored) == 0 && len(waiting) != 0 {
			t.Errorf("nothing waits for its first creation, but there are messages: %q", waiting)
		}
	}

	for key := range there {
		t.Run("Silent/"+string(key), func(t *testing.T) {
			check(t, options{observed: there.but(key, obj{})})
		})
		// It is composed again, or waits. What was built on it stays.
		t.Run("Gone/"+string(key), func(t *testing.T) {
			check(t, options{observed: there.but(key, nil)}, key)
		})
		if identities[key].kind == "Release" {
			t.Run("Failed/"+string(key), func(t *testing.T) {
				check(t, options{observed: there.but(key, obj{"atProvider": obj{"state": "failed"}})})
			})
		}
	}
	t.Run("LicenseClaimedByAnother", func(t *testing.T) {
		check(t, options{observed: there, peers: []obj{claimant("a", "other", january, "licenses")}})
	})
	t.Run("AllSilent", func(t *testing.T) {
		check(t, options{observed: there.silent()})
	})
}

// What the user switches off goes, whether or not its gates are open.
func TestSwitchedOffIsRemoved(t *testing.T) {
	off := obj{"enabled": "no"}
	argoCD := []resource.Name{
		keyArgoCDRelease, keyArgoCDGateway, keyArgoCDRoute, keyArgoCDIssuer, keyArgoCDCertificate, keyArgoCDApplication,
	}
	k8gb := []resource.Name{keyK8gbAddress, keyK8gbRelease, keyK8gbCoreDNSTCP, keyK8gbCoreDNS}
	envoyGateway := []resource.Name{keyEnvoyGatewayRelease, keyEnvoyProxy, keyGatewayClass}
	autoscaler := []resource.Name{keyVPARelease}
	knative := []resource.Name{keyKnativeOperatorRelease, keyKnativeServingNamespace, keyKnativeServing}
	both := []any{"--enable-provider-vpa", "--enable-knative-runtime"}
	capabilityOf := map[any]any{"--enable-provider-vpa": "ProviderVPA", "--enable-knative-runtime": "FunctionKnativeRuntime"}

	there := installed(t)
	backup := everything()["backup"].(obj)
	cases := map[string]struct {
		changes obj
		gone    []resource.Name
		on      []any // the features of UXP, by the argument of its controller
	}{
		"ArgoCD":        {obj{"argocd": off}, argoCD, both},
		"K8gb":          {obj{"k8gb": off}, k8gb, both},
		"ArgoCDAndK8gb": {obj{"argocd": off, "k8gb": nil}, slices.Concat(argoCD, k8gb, envoyGateway), both},
		"Backup": {obj{"backup": off}, []resource.Name{
			keyBackupBucket, keyBackupConfig, keyBackupRBAC, keyBackupRBACBinding, keyBackupSchedule, keyBackupIdentity,
			keyBackupWorkloadIdentity, keyBackupBucketRole, keyBackupServiceAccount, keyControllerRestart,
			keyBackupSourceConfig, keyBackupSourceRole, keyBackupRestore,
		}, both},
		"Restore": {obj{"backup": with(backup, obj{"installFrom": nil})}, []resource.Name{
			keyBackupSourceConfig, keyBackupSourceRole, keyBackupRestore,
		}, both},
		"License":    {obj{"license": nil}, []resource.Name{keyLicenseSecret, keyLicense}, both},
		"Autoscaler": {obj{"providerVerticalPodAutoscaling": off}, autoscaler, both[1:]},
		"Knative":    {obj{"knative": off}, knative, both[:1]},
		"AutoscalerAndKnative": {
			obj{"providerVerticalPodAutoscaling": off, "knative": off},
			slices.Concat(autoscaler, knative, []resource.Name{keyRuntimeConfig}), nil,
		},
	}
	for name, tc := range cases {
		for state, observed := range map[string]observations{"Settled": there, "Silent": there.silent()} {
			t.Run(name+"/"+state, func(t *testing.T) {
				rsp := run(t, with(everything(), tc.changes), options{observed: observed})
				var gone []resource.Name
				for key := range there {
					if !isComposed(rsp, key) {
						gone = append(gone, key)
					}
				}
				slices.Sort(gone)
				if diff := cmp.Diff(slices.Sorted(slices.Values(tc.gone)), gone); diff != "" {
					t.Errorf("no longer composed (-want +got):\n%s", diff)
				}
				args, _ := at(rsp, keyUXPRelease, "spec", "forProvider", "values", "upbound", "manager", "args").([]any)
				if diff := cmp.Diff(tc.on, args); diff != "" {
					t.Errorf("args of UXP's controller (-want +got):\n%s", diff)
				}
				var want []any
				for _, arg := range tc.on {
					want = append(want, capabilityOf[arg])
				}
				capabilities, _ := at(rsp, keyRuntimeConfig, "spec", "forProvider", "manifest", "spec", "capabilities").([]any)
				if diff := cmp.Diff(want, capabilities); diff != "" {
					t.Errorf("capabilities in the UpboundRuntimeConfig (-want +got):\n%s", diff)
				}
			})
		}
	}
}

// The configuration of UXP's packages stays while one of the features is
// wanted, also when none is on.
func TestRuntimeConfigWithoutFeatures(t *testing.T) {
	knativeOnly := with(everything(), obj{"providerVerticalPodAutoscaling": nil})
	autoscalerOnly := with(everything(), obj{"knative": nil})
	there := settled()
	there[keyRuntimeConfig]["spec"] = specs(run(t, knativeOnly, options{observed: settled()}))[keyRuntimeConfig]

	rsp := run(t, autoscalerOnly, options{observed: there.but(keyVPARelease, obj{})})
	want := obj{"apiVersion": "pkg.upbound.io/v1beta1", "kind": "UpboundRuntimeConfig", "metadata": obj{"name": "default"}}
	if diff := cmp.Diff(any(want), at(rsp, keyRuntimeConfig, "spec", "forProvider", "manifest")); diff != "" {
		t.Errorf("manifest (-want +got):\n%s", diff)
	}
}

// Of the resources behind a gate only those that aren't there wait for it, and
// the message names them alone.
func TestGateHoldsBackWhatIsMissing(t *testing.T) {
	failed := obj{"atProvider": obj{"state": "failed"}}
	there := installed(t)
	cases := map[string]struct {
		observed observations
		waiting  resource.Name
		waitsFor string
	}{
		"BackupIdentity": {there.but(keyUXPRelease, failed), keyBackupIdentity, "uxp-release is deployed"},
		"BackupRestore": {there.but(keyUXPRelease, failed), keyBackupRestore, "uxp-release is deployed with the backup's service account, " +
			"backup-identity, backup-wi-binding, backup-source-role and backup-source-config are ready, the last two for the bucket old-backups, and a requested license is installed"},
		"GatewayClass":      {there.but(keyEnvoyGatewayRelease, failed), keyGatewayClass, "envoy-gateway-release is deployed"},
		"ArgoCDRoute":       {there.but(keyEnvoyGatewayRelease, failed), keyArgoCDRoute, "envoy-gateway-release is deployed"},
		"ArgoCDCertificate": {there.but(keyCertManagerRelease, failed), keyArgoCDCertificate, "certmanager-release is deployed"},
		"ArgoCDApplication": {there.but(keyArgoCDRelease, failed), keyArgoCDApplication, "argocd-release is deployed"},
		"Autoscaler":        {there.but(keyLicense, obj{}), keyVPARelease, "uxp-license is ready"},
		"KnativeServing": {
			there.but(keyCertManagerRelease, failed), keyKnativeServing, "certmanager-release and knative-operator-release are deployed",
		},
		"KnativeServingUnlicensed": {there.but(keyLicense, obj{}), keyKnativeServing, "uxp-license is ready"},
		// The other Service still has the address, but it may be one that is gone.
		"K8gb":           {there.but(keyK8gbAddress, obj{}), keyK8gbRelease, "k8gb-address reports its IP address"},
		"K8gbCoreDNSTCP": {there.but(keyK8gbAddress, obj{}), keyK8gbCoreDNSTCP, "k8gb-address reports its IP address"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, everything(), options{observed: tc.observed.but(tc.waiting, nil)})
			for key := range there {
				if composed := isComposed(rsp, key); composed != (key != tc.waiting) {
					t.Errorf("%s composed: %v", key, composed)
				}
			}
			want := []string{string(tc.waiting) + ": composed once " + tc.waitsFor}
			if diff := cmp.Diff(want, messages(rsp, fnv1.Severity_SEVERITY_NORMAL)); diff != "" {
				t.Errorf("messages (-want +got):\n%s", diff)
			}
		})
	}
}

// The parent zone is fed from the status, so the delegation stays while any
// resource still has the address.
func TestDelegationStays(t *testing.T) {
	there := installed(t)
	want := status(run(t, everything(), options{observed: there}), "k8gb")
	if dig(want, "delegationRecord") == nil || dig(want, "glueAddresses") == nil {
		t.Fatalf("no delegation once the address is reserved: %v", want)
	}
	lost := there.but(keyK8gbAddress, obj{})
	for name, observed := range map[string]observations{
		"AddressSilent":       lost,
		"AddressGone":         there.but(keyK8gbAddress, nil),
		"OnlyInTheRelease":    lost.but(keyK8gbCoreDNSTCP, nil),
		"OnlyInTheTCPService": lost.but(keyK8gbRelease, nil),
		"ReleaseFailedToo":    lost.but(keyK8gbRelease, obj{"atProvider": obj{"state": "failed"}}),
	} {
		t.Run(name, func(t *testing.T) {
			if diff := cmp.Diff(want, status(run(t, everything(), options{observed: observed}), "k8gb")); diff != "" {
				t.Errorf("status.controlplane.k8gb (-reported +now):\n%s", diff)
			}
		})
	}
}

// An address that is nowhere to be found is left out. An empty one would be an
// update of the load balancers.
func TestUnknownAddressIsLeftOut(t *testing.T) {
	rsp := run(t, everything(), options{observed: settled().silent()})
	for key := range settled() {
		if !isComposed(rsp, key) {
			t.Errorf("%s isn't composed", key)
		}
	}
	for key, path := range map[resource.Name][]string{
		keyK8gbRelease:    {"values", "coredns", "service"},
		keyK8gbCoreDNSTCP: {"manifest", "spec"},
	} {
		service, _ := at(rsp, key, append([]string{"spec", "forProvider"}, path...)...).(map[string]any)
		if service == nil {
			t.Errorf("%s has no Service", key)
		}
		if got, ok := service["loadBalancerIP"]; ok {
			t.Errorf("%s: loadBalancerIP: want none, got %q", key, got)
		}
	}
	// It waits for any address then, not for an empty one.
	query, _ := at(rsp, keyK8gbCoreDNSTCP, "spec", "readiness", "celQuery").(string)
	if query == "" || strings.Contains(query, `""`) {
		t.Errorf("readiness of k8gb-coredns-tcp: %q", query)
	}
	for _, field := range []string{"glueAddresses", "delegationRecord"} {
		if got := status(rsp, "k8gb", field); got != nil {
			t.Errorf("status.controlplane.k8gb.%s: want none, got %v", field, got)
		}
	}
	bs, err := json.Marshal(specs(rsp))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(bs), `"loadBalancerIP":""`) {
		t.Errorf("an empty address: %s", bs)
	}
}
