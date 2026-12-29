package main

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

// The bounds of the autoscaling go to UXP with its capability, and only those
// that are set.
func TestRuntimeConfigSpec(t *testing.T) {
	const (
		autoscaling = "ProviderVPA"
		knative     = "FunctionKnativeRuntime"
	)
	both := []any{autoscaling, knative}
	bounded := func(policy obj) obj {
		policy["containerName"] = "*"
		return obj{"capabilities": both, "verticalPodAutoscalerTemplate": obj{"spec": obj{
			"targetRef":      obj{"apiVersion": "apps/v1", "kind": "Deployment", "name": "provider"},
			"resourcePolicy": obj{"containerPolicies": []any{policy}},
		}}}
	}
	failed := obj{"atProvider": obj{"state": "failed"}}
	never := settled().but(keyRuntimeConfig, nil)
	cases := map[string]struct {
		autoscaling obj
		observed    observations
		want        obj
	}{
		"AllBounds": {
			autoscaling: obj{"enabled": "yes", "minCpu": "150m", "maxCpu": "3", "minMemory": "120Mi", "maxMemory": "3500Mi"},
			observed:    never,
			want: bounded(obj{
				"minAllowed": obj{"cpu": "150m", "memory": "120Mi"},
				"maxAllowed": obj{"cpu": "3", "memory": "3500Mi"},
			}),
		},
		"MinCPU": {
			autoscaling: obj{"enabled": "yes", "minCpu": "150m"},
			observed:    never,
			want:        bounded(obj{"minAllowed": obj{"cpu": "150m"}}),
		},
		"MaxCPU": {
			autoscaling: obj{"enabled": "yes", "maxCpu": "3"},
			observed:    never,
			want:        bounded(obj{"maxAllowed": obj{"cpu": "3"}}),
		},
		"MinMemory": {
			autoscaling: obj{"enabled": "yes", "minMemory": "120Mi"},
			observed:    never,
			want:        bounded(obj{"minAllowed": obj{"memory": "120Mi"}}),
		},
		"MaxMemory": {
			autoscaling: obj{"enabled": "yes", "maxMemory": "3500Mi"},
			observed:    never,
			want:        bounded(obj{"maxAllowed": obj{"memory": "3500Mi"}}),
		},
		"NoBounds": {
			autoscaling: obj{"enabled": "yes"},
			observed:    never,
			want:        obj{"capabilities": both},
		},
		"EmptyBound": {
			autoscaling: obj{"enabled": "yes", "minCpu": ""},
			observed:    never,
			want:        obj{"capabilities": both},
		},
		"Off": {
			autoscaling: obj{"enabled": "no", "minCpu": "150m"},
			observed:    never,
			want:        obj{"capabilities": []any{knative}},
		},
		"AutoscalerNotDeployed": {
			autoscaling: obj{"enabled": "yes", "minCpu": "150m"},
			observed:    never.but(keyVPARelease, failed),
			want:        obj{"capabilities": []any{knative}},
		},
		// The feature is on, so its bounds stay with it.
		"AutoscalerFailedLater": {
			autoscaling: obj{"enabled": "yes", "minCpu": "150m"},
			observed:    installed(t).but(keyVPARelease, failed),
			want:        bounded(obj{"minAllowed": obj{"cpu": "150m"}}),
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, with(everything(), obj{"providerVerticalPodAutoscaling": tc.autoscaling}), options{observed: tc.observed})
			got := at(rsp, keyRuntimeConfig, "spec", "forProvider", "manifest", "spec")
			if diff := cmp.Diff(any(tc.want), got); diff != "" {
				t.Errorf("spec of the UpboundRuntimeConfig (-want +got):\n%s", diff)
			}
		})
	}
}
