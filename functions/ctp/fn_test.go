package main

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/protobuf/testing/protocmp"

	"github.com/crossplane/function-sdk-go/logging"
	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/resource"
)

type obj = map[string]any

const secretName = "uxp-license"

// everything are parameters with every add-on on.
func everything() obj {
	return obj{
		"id": "my-ctp", "location": "europe-west4", "project": "my-project", "providerConfigName": "gcp",
		"nodes":                          obj{"count": 3, "machineType": "n2-standard-8"},
		"backup":                         obj{"enabled": "yes", "location": "my-ctp-backups", "schedule": "@daily", "installFrom": obj{"location": "old-backups", "name": "b1"}},
		"license":                        obj{"secretRef": obj{"name": secretName, "namespace": "licenses"}},
		"providerVerticalPodAutoscaling": obj{"enabled": "yes"},
		"knative":                        obj{"enabled": "yes"},
		"k8gb":                           obj{"enabled": "yes", "dnsZone": "gslb.example.org", "parentZone": "example.org"},
		"argocd":                         obj{"enabled": "yes", "hostname": "argocd.example.org", "url": "https://github.com/example/apps"},
	}
}

// with is parameters with some of them replaced; nil removes one.
func with(parameters obj, changes obj) obj {
	out := maps.Clone(parameters)
	for k, v := range changes {
		if v == nil {
			delete(out, k)
		} else {
			out[k] = v
		}
	}
	return out
}

func controlPlane(namespace, name string, parameters obj) obj {
	return obj{
		"apiVersion": "gcp.platform.upbound.io/v1alpha1",
		"kind":       "ControlPlane",
		"metadata":   obj{"name": name, "namespace": namespace},
		"spec":       obj{"parameters": parameters},
	}
}

func protoResource(t *testing.T, v any) *fnv1.Resource {
	t.Helper()
	bs, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return &fnv1.Resource{Resource: resource.MustStructJSON(string(bs))}
}

func condition(conditionType, status string) obj {
	return obj{"type": conditionType, "status": status}
}

// reports is what the function reads from an observed resource, in status.
func reports(key resource.Name) obj {
	manifest := func(m obj) obj { return obj{"atProvider": obj{"manifest": m}} }
	switch key {
	case keyCluster:
		return obj{"gke": obj{"nodePool": obj{"instanceType": "n2-standard-8"}}}
	case keyBackupRestore:
		return manifest(obj{"kind": "Restore", "status": obj{"phase": "Completed"}})
	case keyBackupBucketRole:
		return roleFor("my-ctp-backups")
	case keyBackupSourceRole:
		return roleFor("old-backups")
	case keyBackupConfig:
		return configFor("my-ctp-backups")
	case keyBackupSourceConfig:
		return configFor("old-backups")
	case keyKnativeServing:
		return manifest(obj{"status": obj{"conditions": []any{condition("Ready", "True")}}})
	case keyK8gbAddress:
		return obj{"atProvider": obj{"address": "203.0.113.7"}}
	case keyK8gbCoreDNS:
		return manifest(obj{"status": obj{"loadBalancer": obj{"ingress": []any{obj{"ip": "203.0.113.7"}}}}})
	}
	if identities[key].kind == "Release" {
		return obj{"atProvider": obj{"state": "deployed"}}
	}
	return obj{}
}

// roleFor is what the provider reports for a role on this bucket.
func roleFor(bucket string) obj { return obj{"atProvider": obj{"bucket": "b/" + bucket}} }

// configFor is what the provider reports for a BackupConfig of this bucket.
func configFor(bucket string) obj {
	return obj{"atProvider": obj{"manifest": obj{"spec": obj{"objectStorage": obj{"bucket": bucket}}}}}
}

type observations map[resource.Name]obj

// settled is every resource that isn't a Usage, there and ready.
func settled() observations {
	p := &parameters{id: "my-ctp", backup: backupParameters{bucket: "my-ctp-backups"}}
	out := observations{}
	for _, key := range append(slices.Collect(maps.Keys(identities)), keyBackupBucket) {
		id, _ := p.identityOf(key)
		status := reports(key)
		status["conditions"] = []any{condition("Synced", "True"), condition("Ready", "True")}
		out[key] = obj{
			"apiVersion": id.apiVersion,
			"kind":       id.kind,
			"metadata":   obj{"name": id.name, "namespace": "platform"},
			"status":     status,
		}
	}
	return out
}

// but replaces the status of one resource; nil removes the resource.
func (o observations) but(key resource.Name, status obj) observations {
	out := maps.Clone(o)
	if status == nil {
		delete(out, key)
		return out
	}
	out[key] = maps.Clone(o[key])
	out[key]["status"] = status
	return out
}

type options struct {
	xr       obj // instead of one with the parameters
	observed observations
	peers    []obj
}

func requestFor(t *testing.T, parameters obj, o options) *fnv1.RunFunctionRequest {
	t.Helper()
	if o.xr == nil {
		o.xr = controlPlane("platform", "my-xr", parameters)
	}
	req := &fnv1.RunFunctionRequest{Observed: &fnv1.State{Composite: protoResource(t, o.xr), Resources: map[string]*fnv1.Resource{}}}
	for key, r := range o.observed {
		req.Observed.Resources[string(key)] = protoResource(t, r)
	}
	if o.peers != nil {
		found := &fnv1.Resources{}
		for _, p := range o.peers {
			found.Items = append(found.Items, protoResource(t, p))
		}
		req.RequiredResources = map[string]*fnv1.Resources{lookupControlPlanes: found}
	}
	return req
}

func runRequest(t *testing.T, req *fnv1.RunFunctionRequest) *fnv1.RunFunctionResponse {
	t.Helper()
	f := &Function{log: logging.NewNopLogger()}
	rsp, err := f.RunFunction(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	return rsp
}

func messages(rsp *fnv1.RunFunctionResponse, severity fnv1.Severity) []string {
	var out []string
	for _, r := range rsp.GetResults() {
		if r.GetSeverity() == severity {
			out = append(out, r.GetMessage())
		}
	}
	return out
}

// run fails on a Fatal result.
func run(t *testing.T, parameters obj, o options) *fnv1.RunFunctionResponse {
	t.Helper()
	rsp := runRequest(t, requestFor(t, parameters, o))
	if fatal := messages(rsp, fnv1.Severity_SEVERITY_FATAL); len(fatal) != 0 {
		t.Fatalf("fatal results: %q", fatal)
	}
	return rsp
}

func composedNames(rsp *fnv1.RunFunctionResponse) []string {
	return slices.Sorted(maps.Keys(rsp.GetDesired().GetResources()))
}

func isComposed(rsp *fnv1.RunFunctionResponse, key resource.Name) bool {
	return rsp.GetDesired().GetResources()[string(key)] != nil
}

// at reads a value of a composed resource, or nil.
func at(rsp *fnv1.RunFunctionResponse, key resource.Name, path ...string) any {
	return dig(rsp.GetDesired().GetResources()[string(key)].GetResource().AsMap(), path...)
}

func status(rsp *fnv1.RunFunctionResponse, path ...string) any {
	return dig(rsp.GetDesired().GetComposite().GetResource().AsMap(), append([]string{"status", "controlplane"}, path...)...)
}

func dig(v any, path ...string) any {
	for _, p := range path {
		m, _ := v.(map[string]any)
		v = m[p]
	}
	return v
}

func annotation(rsp *fnv1.RunFunctionResponse, key resource.Name, name string) any {
	return at(rsp, key, "metadata", "annotations", name)
}

// Every resource is composed, with the identity that names.go gives it, in the
// XR's namespace. The composition tests pin the names themselves.
func TestIdentity(t *testing.T) {
	in, err := newInput(requestFor(t, everything(), options{}))
	if err != nil {
		t.Fatal(err)
	}
	rsp := run(t, everything(), options{observed: settled()})
	want := map[string]bool{string(keyBackupBucket): true}
	for key := range identities {
		want[string(key)] = true
	}
	usages := 0
	for name, r := range rsp.GetDesired().GetResources() {
		got := r.GetResource().AsMap()
		id, err := in.identityOf(resource.Name(name))
		if err != nil {
			t.Error(err)
			continue
		}
		if diff := cmp.Diff(obj{"name": id.name, "namespace": "platform"}, obj{
			"name": dig(got, "metadata", "name"), "namespace": dig(got, "metadata", "namespace"),
		}); diff != "" {
			t.Errorf("%s (-want +got):\n%s", name, diff)
		}
		if got["kind"] == "Usage" {
			usages++
			if !strings.HasPrefix(name, "usage-") {
				t.Errorf("%s is a Usage", name)
			}
			continue
		}
		if !want[name] {
			t.Errorf("%s is composed, but isn't expected", name)
		}
		delete(want, name)
	}
	if len(want) != 0 {
		t.Errorf("not composed: %v", slices.Sorted(maps.Keys(want)))
	}
	if total := len(rsp.GetDesired().GetResources()); total != 55 || usages != 18 {
		t.Errorf("want 55 resources with 18 Usages, got %d with %d", total, usages)
	}
	if got := messages(rsp, fnv1.Severity_SEVERITY_NORMAL); len(got) != 0 {
		t.Errorf("nothing waits, but there are messages: %q", got)
	}
}

func TestNamespaceDefaults(t *testing.T) {
	xr := controlPlane("", "my-xr", everything())
	delete(xr["metadata"].(obj), "namespace")
	rsp := run(t, nil, options{xr: xr})
	if got := at(rsp, keyNetwork, "metadata", "namespace"); got != "default" {
		t.Errorf("namespace: want default, got %v", got)
	}
}

func TestExternalNames(t *testing.T) {
	want := map[string]any{
		string(keyArgoCDRelease):  "argocd",
		string(keyK8gbRelease):    "k8gb",
		string(keyBackupBucket):   "my-ctp-backups",
		string(keyBackupIdentity): "my-ctp-backup",
	}
	rsp := run(t, everything(), options{observed: settled()})
	got := map[string]any{}
	for name := range rsp.GetDesired().GetResources() {
		if external := annotation(rsp, resource.Name(name), externalNameAnnotation); external != nil {
			got[name] = external
		}
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("external names (-want +got):\n%s", diff)
	}
}

// A closed gate says what it waits for.
func TestGateMessages(t *testing.T) {
	const license = "vpa-release: composed once uxp-license is ready"
	backup := with(everything()["backup"].(obj), obj{"installFrom": nil})
	cases := map[string]struct {
		parameters obj
		o          options
		want       []string
	}{
		"NothingObserved": {
			parameters: everything(),
			want: []string{
				"envoy-proxy-config and gateway-class: composed once envoy-gateway-release is deployed",
				"k8gb-release and k8gb-coredns-tcp: composed once k8gb-address reports its IP address",
				"argocd-gateway and argocd-httproute: composed once envoy-gateway-release is deployed",
				"argocd-issuer and argocd-cert: composed once certmanager-release is deployed",
				"argocd-app: composed once argocd-release is deployed",
				"backup-identity, backup-wi-binding, backup-bucket-role, backup-source-role, backup-sa and controller-restart: composed once uxp-release is deployed",
				"backup-restore: composed once uxp-release is deployed with the backup's service account, backup-identity, backup-wi-binding, " +
					"backup-source-role and backup-source-config are ready, the last two for the bucket old-backups, and a requested license is installed",
				license,
				"knative-operator-release, knative-serving-ns and knative-serving-cr: composed once uxp-license is ready",
				"upbound-runtime-config: composed once vpa-release is deployed or knative-serving-cr serves",
			},
		},
		"NothingToRestore": {
			parameters: with(everything(), obj{"backup": backup}),
			o: options{observed: settled().but(keyUXPRelease, obj{}).
				but(keyBackupIdentity, nil).but(keyBackupWorkloadIdentity, nil).but(keyBackupBucketRole, nil).
				but(keyBackupServiceAccount, nil).but(keyControllerRestart, nil).but(keyBackupRestore, nil)},
			want: []string{"backup-identity, backup-wi-binding, backup-bucket-role, backup-sa and controller-restart: composed once uxp-release is deployed"},
		},
		"KnativeWaitsForItsOperator": {
			parameters: everything(),
			o: options{observed: settled().but(keyKnativeOperatorRelease, obj{}).
				but(keyKnativeServingNamespace, nil).but(keyKnativeServing, nil)},
			want: []string{"knative-serving-ns and knative-serving-cr: composed once certmanager-release and knative-operator-release are deployed"},
		},
		"LicenseWithheld": {
			parameters: with(everything(), obj{"knative": nil}),
			o: options{
				observed: settled().but(keyLicenseSecret, nil).but(keyLicense, nil).but(keyVPARelease, nil),
				peers:    []obj{claimant("a", "other", "2026-01-01T00:00:00Z", "licenses")},
			},
			want: []string{"uxp-license-secret and uxp-license: composed once ControlPlane a/other no longer claims the license Secret", license},
		},
		"NoAddOns": {
			parameters: obj{"id": "my-ctp", "location": "europe-west4", "project": "my-project", "nodes": obj{"count": 1}},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := messages(run(t, tc.parameters, tc.o), fnv1.Severity_SEVERITY_NORMAL)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("messages (-want +got):\n%s", diff)
			}
		})
	}
}

// managementPolicies reaches the Network and the GKE, and nothing else. Six
// resources have policies of their own. The two that patch what UXP's chart
// installed never delete it.
func TestManagementPolicies(t *testing.T) {
	policies := func(p ...any) []any { return p }
	retained := policies("Observe", "Create", "Update", "LateInitialize")
	cases := map[string]struct {
		policies, retainOnDelete any // nil: not set
		all, bucket              []any
		forceDestroy             bool
	}{
		"Defaults":       {nil, nil, policies("*"), retained, false},
		"Set":            {policies("Observe", "Create"), "yes", policies("Observe", "Create"), retained, false},
		"None":           {[]any{}, nil, []any{}, retained, false},
		"BucketNotKept":  {policies("Observe"), "no", policies("Observe"), policies("*"), true},
		"OnlyBucketGoes": {nil, "no", policies("*"), policies("*"), true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			backup := with(everything()["backup"].(obj), obj{"retainOnDelete": tc.retainOnDelete})
			rsp := run(t, with(everything(), obj{"managementPolicies": tc.policies, "backup": backup}), options{observed: settled()})
			for name := range rsp.GetDesired().GetResources() {
				var want any
				path := []string{"spec", "managementPolicies"}
				switch key := resource.Name(name); key {
				case keyNetwork, keyCluster:
					want, path = tc.all, []string{"spec", "parameters", "managementPolicies"}
				case keyBackupBucket:
					want = tc.bucket
				case keyBackupServiceAccount, keyControllerRestart:
					want = policies("Observe", "Create", "Update", "LateInitialize")
				case keyK8gbCoreDNS, keyBackupRestore:
					want = policies("Observe")
				case keyKnativeOperatorRelease:
					want = policies("Create", "Observe")
				}
				if diff := cmp.Diff(want, at(rsp, resource.Name(name), path...)); diff != "" {
					t.Errorf("%s: management policies (-want +got):\n%s", name, diff)
				}
			}
			if got := at(rsp, keyBackupBucket, "spec", "forProvider", "forceDestroy"); got != tc.forceDestroy {
				t.Errorf("forceDestroy: want %v, got %v", tc.forceDestroy, got)
			}
		})
	}
}

// function-auto-ready decides what is ready, from the Ready condition of each
// resource. The function marks none, so a Release that is deployed but not ready,
// as after an upgrade that failed, holds the XR back.
func TestReadinessIsLeftToAutoReady(t *testing.T) {
	rsp := run(t, everything(), options{observed: settled()})
	for name, r := range rsp.GetDesired().GetResources() {
		if got := annotation(rsp, resource.Name(name), "crossplane.io/ready"); got != nil {
			t.Errorf("%s: annotation crossplane.io/ready: want none, got %v", name, got)
		}
		if r.GetReady() != fnv1.Ready_READY_UNSPECIFIED {
			t.Errorf("%s: ready is %v", name, r.GetReady())
		}
	}
}

// status.controlplane.created is the time the API server gave the XR. Before that
// there is no such key: an empty string is no time.
func TestStatusCreated(t *testing.T) {
	cases := map[string]struct {
		timestamp any
		want      any
	}{
		"Created":       {"2026-03-02T08:07:06Z", "2026-03-02T08:07:06Z"},
		"NoTimestamp":   {nil, nil},
		"NullTimestamp": {json.RawMessage("null"), nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			xr := controlPlane("platform", "my-xr", everything())
			if tc.timestamp != nil {
				xr["metadata"].(obj)["creationTimestamp"] = tc.timestamp
			}
			cp, _ := status(run(t, nil, options{xr: xr})).(map[string]any)
			got, there := cp["created"]
			if got != tc.want || there != (tc.want != nil) {
				t.Errorf("status.controlplane.created: want %v, got %v (there: %t)", tc.want, got, there)
			}
		})
	}
}

// The lookup is asked for only where something reads it. Its set of labels is
// empty but there: without any criterion Crossplane refuses the selector.
func TestLookup(t *testing.T) {
	want := &fnv1.Requirements{Resources: map[string]*fnv1.ResourceSelector{"allControlPlanes": {
		ApiVersion: "gcp.platform.upbound.io/v1alpha1",
		Kind:       "ControlPlane",
		Match:      &fnv1.ResourceSelector_MatchLabels{MatchLabels: &fnv1.MatchLabels{}},
	}}}
	cases := map[string]struct {
		changes obj
		want    *fnv1.Requirements
	}{
		"LicenseAndK8gb": {obj{}, want},
		"License":        {obj{"k8gb": nil}, want},
		"K8gb":           {obj{"license": nil}, want},
		"K8gbOff":        {obj{"license": nil, "k8gb": obj{"enabled": "no"}}, nil},
		"Neither":        {obj{"license": nil, "k8gb": nil}, nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := run(t, with(everything(), tc.changes), options{}).GetRequirements()
			if diff := cmp.Diff(tc.want, got, protocmp.Transform()); diff != "" {
				t.Errorf("requirements (-want +got):\n%s", diff)
			}
		})
	}
}

// What earlier pipeline steps desire stays, also in the status.
func TestEarlierSteps(t *testing.T) {
	earlier := func(t *testing.T) *fnv1.State {
		return &fnv1.State{
			Composite: protoResource(t, obj{"status": obj{"other": "x", "controlplane": obj{"extra": "y"}}}),
			Resources: map[string]*fnv1.Resource{"earlier": protoResource(t, obj{"apiVersion": "v1", "kind": "ConfigMap"})},
		}
	}
	t.Run("Kept", func(t *testing.T) {
		req := requestFor(t, everything(), options{})
		req.Desired = earlier(t)
		rsp := runRequest(t, req)
		if !slices.Contains(composedNames(rsp), "earlier") || !slices.Contains(composedNames(rsp), string(keyNetwork)) {
			t.Errorf("desired resources: want the earlier one and ours, got %v", composedNames(rsp))
		}
		if got := dig(rsp.GetDesired().GetComposite().GetResource().AsMap(), "status", "other"); got != "x" {
			t.Errorf("status.other: want x, got %v", got)
		}
		if status(rsp, "extra") != "y" || status(rsp, "uxp", "ready") != false {
			t.Errorf("status.controlplane: want the earlier key and ours, got %v", status(rsp))
		}
	})
	t.Run("UntouchedOnAnError", func(t *testing.T) {
		req := requestFor(t, with(everything(), obj{"nodes": "three"}), options{})
		req.Desired = earlier(t)
		rsp := runRequest(t, req)
		if fatal := messages(rsp, fnv1.Severity_SEVERITY_FATAL); len(fatal) != 1 || !strings.HasPrefix(fatal[0], "cannot convert composite resource: ") {
			t.Errorf("fatal results: want one about the composite resource, got %q", fatal)
		}
		if diff := cmp.Diff(earlier(t), rsp.GetDesired(), protocmp.Transform()); diff != "" {
			t.Errorf("desired state (-want +got):\n%s", diff)
		}
	})
}

type configMap struct {
	noValidate
	name resource.Name
}

func (c configMap) Build(*input) (built, error) {
	return built{resources: map[resource.Name]*resource.DesiredComposed{c.name: resource.NewDesiredComposed()}}, nil
}

// Without the error one of the two resources would silently be missing.
func TestDuplicateResourceName(t *testing.T) {
	in, err := newInput(requestFor(t, everything(), options{}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := compose(in, []component{configMap{name: "a"}, configMap{name: "b"}}, nil); err != nil {
		t.Errorf("different names: %v", err)
	}
	_, err = compose(in, []component{configMap{name: "a"}, configMap{name: "a"}}, nil)
	if err == nil || err.Error() != "more than one component builds the resource a" {
		t.Errorf("same name: want an error naming it, got %v", err)
	}
}
