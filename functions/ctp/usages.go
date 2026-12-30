package main

import (
	"maps"

	"github.com/crossplane/function-sdk-go/errors"
	"github.com/crossplane/function-sdk-go/resource"
)

// A usageEdge keeps the resource Of until the resource By is deleted. Of, By and
// Key, which is that of the Usage, are composition resource names.
//
// What runs in the cluster has to go before the cluster does, or it is left
// behind with its finalizers. The cluster has to go before the network, and the
// load balancers of k8gb's CoreDNS before their reserved address. Envoy Gateway
// stays until its controller has cleaned up after the GatewayClass and the
// Gateway.
type usageEdge struct {
	Key    resource.Name
	Of, By resource.Name
	Reason string
}

// clusterOutlives keeps the cluster until something in it is gone.
func clusterOutlives(key, by resource.Name, reason string) usageEdge {
	return usageEdge{Key: key, Of: keyCluster, By: by, Reason: reason}
}

// deletionOrderingUsages is a decorator that composes a Usage for every edge.
// All names are known up front, so a Usage is there before the resources that it
// orders, and also while one of them waits for something.
func deletionOrderingUsages(in *input, desired map[resource.Name]*resource.DesiredComposed, edges []usageEdge) error {
	usages := map[resource.Name]any{}
	for _, e := range edges {
		if _, ok := usages[e.Key]; ok {
			return errors.Errorf("more than one edge has the Usage %s", e.Key)
		}
		of, err := usageSide(in, e.Of)
		if err != nil {
			return err
		}
		of["resourceRef"].(map[string]any)["namespace"] = in.namespace
		by, err := usageSide(in, e.By)
		if err != nil {
			return err
		}
		usages[e.Key] = map[string]any{
			"spec": map[string]any{
				"of":             of,
				"by":             by,
				"reason":         e.Reason,
				"replayDeletion": true,
			},
		}
	}
	resources, err := toComposedResources(in, usages)
	maps.Copy(desired, resources)
	return err
}

func usageSide(in *input, key resource.Name) (map[string]any, error) {
	id, err := in.identityOf(key)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"apiVersion":  id.apiVersion,
		"kind":        id.kind,
		"resourceRef": map[string]any{"name": id.name},
	}, nil
}
