package main

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	helmv1beta1 "dev.upbound.io/models/io/crossplane/m/helm/v1beta1"
	kubernetesv1alpha1 "dev.upbound.io/models/io/crossplane/m/kubernetes/v1alpha1"
	computev1beta1 "dev.upbound.io/models/io/upbound/m/gcp/compute/v1beta1"
)

// The names that k8gb expects: its CoreDNS Service has to be k8gb-coredns in the
// namespace k8gb, so the Helm release has to be k8gb.
const (
	k8gbNamespace      = "k8gb"
	k8gbHelmRelease    = "k8gb"
	k8gbCoreDNSService = "k8gb-coredns"
)

// k8gbCoreDNSPort is the port that CoreDNS listens on, for UDP and TCP.
const k8gbCoreDNSPort = 5353

// readK8gb reads the state of k8gb and of the other clusters that serve its zone.
func (in *input) readK8gb(controlPlanes []*unstructured.Unstructured) {
	if !in.k8gb.enabled {
		return
	}
	in.k8gbPeerGeoTags = strings.Join(k8gbPeerGeoTags(in.parameters, controlPlanes), ",")
	reported := in.observedString(keyK8gbAddress, "status.atProvider.address")
	in.k8gbAddressReported = reported != ""
	in.k8gbAddress = cmp.Or(reported,
		in.observedString(keyK8gbRelease, "spec.forProvider.values.coredns.service.loadBalancerIP"),
		in.observedString(keyK8gbCoreDNSTCP, "spec.forProvider.manifest.spec.loadBalancerIP"))

	const ingress = "status.atProvider.manifest.status.loadBalancer.ingress[0]"
	in.coreDNSEndpoint = in.observedString(keyK8gbCoreDNS, ingress+".ip")
	if in.coreDNSEndpoint == "" {
		in.coreDNSEndpoint = in.observedString(keyK8gbCoreDNS, ingress+".hostname")
	}
}

// k8gbPeerGeoTags are the sorted geo tags of the other ControlPlanes that serve
// the same zone with k8gb. Peers in other clouds aren't visible here; the fleet's
// DNS layer adds them.
func k8gbPeerGeoTags(p *parameters, controlPlanes []*unstructured.Unstructured) []string {
	tags := map[string]bool{}
	for _, c := range controlPlanes {
		parameter := func(path string) string { return stringAt(c.Object, "spec.parameters."+path) }
		id := parameter("id")
		if id == "" || id == p.id || parameter("k8gb.enabled") != "yes" || parameter("k8gb.dnsZone") != p.k8gb.dnsZone {
			continue
		}
		if tag := k8gbGeoTag(parameter("k8gb.clusterGeoTag"), parameter("location"), id); tag != p.k8gb.geoTag {
			tags[tag] = true
		}
	}
	return slices.Sorted(maps.Keys(tags))
}

// k8gb is the global load balancer by DNS: its operator, and a CoreDNS that is
// exposed on port 53. It only serves its zone. The delegation in the parent zone
// is written by whoever reads the XR's status.
//
// CoreDNS needs port 53 for UDP and for TCP. One Service with both, the default
// of the chart, never got a load balancer on GKE 1.34. GKE has supported that
// since 1.34.1-gke.2190000, under conditions, but the XRD also offers older
// versions. So there are two Services, one for each protocol, with two load
// balancers on one reserved address, which GKE allows for different protocols.
type k8gb struct{ noValidate }

func (k8gb) Build(in *input) (built, error) {
	if !in.k8gb.enabled {
		return built{}, nil
	}
	observer := object(in, map[string]any{
		"apiVersion": "v1",
		"kind":       "Service",
		"metadata":   map[string]any{"name": k8gbCoreDNSService, "namespace": k8gbNamespace},
	})
	observer.Spec.ManagementPolicies = policyItems[kubernetesv1alpha1.ObjectSpecManagementPoliciesItem]([]string{"Observe"})
	models := map[resource.Name]any{
		keyK8gbAddress:    k8gbAddress(in),
		keyK8gbCoreDNS:    observer,
		keyK8gbRelease:    k8gbRelease(in),
		keyK8gbCoreDNSTCP: k8gbCoreDNSTCP(in),
	}
	// The load balancers have to be created with their address: another one on a
	// load balancer that runs makes GKE build it again.
	messages := gate(in, models, in.k8gbAddressReported, "k8gb-address reports its IP address",
		keyK8gbRelease, keyK8gbCoreDNSTCP)
	resources, err := toComposedResources(in, models)
	return built{
		resources: resources,
		messages:  messages,
		edges: []usageEdge{
			clusterOutlives("usage-k8gb-gke", keyK8gbRelease,
				"k8gb Release must finish uninstalling before the GKE cluster is deleted"),
			clusterOutlives("usage-k8gb-coredns-gke", keyK8gbCoreDNS,
				"k8gb CoreDNS observe Object must be removed before the GKE cluster is deleted"),
			clusterOutlives("usage-k8gb-coredns-tcp-gke", keyK8gbCoreDNSTCP,
				"k8gb CoreDNS TCP Service Object must be removed before the GKE cluster is deleted"),
			// GCP refuses to release an address that a load balancer still has.
			{
				Key: "usage-k8gb-address-release", Of: keyK8gbAddress, By: keyK8gbRelease,
				Reason: "CoreDNS reserved Address must be released only after the k8gb Release (and its LB) is gone",
			},
			{
				Key: "usage-k8gb-address-coredns-tcp", Of: keyK8gbAddress, By: keyK8gbCoreDNSTCP,
				Reason: "CoreDNS reserved Address must be released only after the TCP CoreDNS Service (and its LB) is gone",
			},
		},
	}, err
}

// k8gbAddress is the fixed address of CoreDNS, so that the parent zone can name
// it in an A record.
func k8gbAddress(in *input) *computev1beta1.Address {
	return &computev1beta1.Address{
		Spec: &computev1beta1.AddressSpec{
			ProviderConfigRef: gcpProviderConfig[computev1beta1.AddressSpecProviderConfigRef](in),
			ForProvider: &computev1beta1.AddressSpecForProvider{
				AddressType: ptr.To("EXTERNAL"),
				Region:      ptr.To(in.location),
				NetworkTier: ptr.To("PREMIUM"),
			},
		},
	}
}

// k8gbServiceAnnotations make the load balancer of a CoreDNS Service one that is
// based on a backend service, which can take a reserved address.
func k8gbServiceAnnotations() map[string]any {
	return map[string]any{"cloud.google.com/l4-rbs": "enabled"}
}

// withK8gbAddress gives a CoreDNS Service the reserved address. While that isn't
// known the field is left out: an empty one would be an update.
func withK8gbAddress(in *input, service map[string]any) map[string]any {
	if in.k8gbAddress != "" {
		service["loadBalancerIP"] = in.k8gbAddress
	}
	return service
}

func k8gbRelease(in *input) *helmv1beta1.Release {
	annotations := readyOnceDeployed(in, keyK8gbRelease)
	annotations[externalNameAnnotation] = k8gbHelmRelease
	r := release(in, annotations, &helmv1beta1.ReleaseSpecForProvider{
		Chart:               chart("k8gb", "https://www.k8gb.io", k8gbVersion),
		Namespace:           ptr.To(k8gbNamespace),
		SkipCreateNamespace: ptr.To(false),
		Wait:                ptr.To(true),
		Values: &map[string]any{
			"k8gb": map[string]any{
				"deployCrds":             true,
				"deployRbac":             true,
				"clusterGeoTag":          in.k8gb.geoTag,
				"extGslbClustersGeoTags": in.k8gbPeerGeoTags,
				"dnsZones": []any{
					map[string]any{"loadBalancedZone": in.k8gb.dnsZone, "parentZone": in.k8gb.parentZone},
				},
				"edgeDNSServers": []any{"1.1.1.1"},
			},
			"extdns": map[string]any{"enabled": false},
			"coredns": map[string]any{
				"serviceType": "LoadBalancer",
				// The chart's own servers, but for use_tcp: with false the Service
				// has UDP only. CoreDNS still listens for TCP.
				"servers": []any{
					map[string]any{
						"zones":       []any{map[string]any{"zone": ".", "use_tcp": false}},
						"port":        k8gbCoreDNSPort,
						"servicePort": 53,
						"plugins":     []any{map[string]any{"name": "prometheus", "parameters": "0.0.0.0:9153"}},
					},
				},
				"service": withK8gbAddress(in, map[string]any{"annotations": k8gbServiceAnnotations()}),
			},
		},
	})
	// Without a limit provider-helm leaves a failed installation as it is, such as
	// one that waited too long for the load balancer. With one it uninstalls and
	// tries again.
	r.Spec.RollbackLimit = ptr.To[int32](3)
	return r
}

// k8gbCoreDNSTCP is the Service for TCP, beside the chart's for UDP. It is ready
// once its load balancer has the reserved address, or any while that isn't known.
func k8gbCoreDNSTCP(in *input) *kubernetesv1alpha1.Object {
	hasAddress := "has(i.ip)"
	if in.k8gbAddress != "" {
		hasAddress += fmt.Sprintf(` && i.ip == "%s"`, in.k8gbAddress)
	}
	o := object(in, map[string]any{
		"apiVersion": "v1",
		"kind":       "Service",
		"metadata": map[string]any{
			"name":        "k8gb-coredns-tcp",
			"namespace":   k8gbNamespace,
			"annotations": k8gbServiceAnnotations(),
			// No label app.kubernetes.io/name=coredns: k8gb v0.20.0 takes the first
			// Service that has it for its own.
		},
		"spec": withK8gbAddress(in, map[string]any{
			"type": "LoadBalancer",
			// As in the chart's Service: check it when the chart changes.
			"selector": map[string]any{
				"app.kubernetes.io/instance": k8gbHelmRelease,
				"app.kubernetes.io/name":     "coredns",
			},
			"ports": []any{
				map[string]any{"name": "tcp-53", "protocol": "TCP", "port": 53, "targetPort": k8gbCoreDNSPort},
			},
		}),
	})
	o.Spec.Readiness = &kubernetesv1alpha1.ObjectSpecReadiness{
		Policy: ptr.To(kubernetesv1alpha1.ObjectSpecReadinessPolicy("DeriveFromCelQuery")),
		CelQuery: ptr.To("has(object.status.loadBalancer.ingress) && " +
			"object.status.loadBalancer.ingress.exists(i, " + hasAddress + ")"),
	}
	return o
}
