package main

import (
	"encoding/json"
	"strings"

	"github.com/crossplane/function-sdk-go/errors"
	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/resource"
	"github.com/crossplane/function-sdk-go/resource/composed"
)

// A component builds the resources of one part of the control plane. It depends
// only on the input, never on another component or on the order they run in.
type component interface {
	// Validate checks the parameters only this component cares about. Every
	// component's runs before anything is built.
	Validate(in *input) error
	Build(in *input) (built, error)
}

// noValidate is embedded by a component that has nothing to validate.
type noValidate struct{}

func (noValidate) Validate(*input) error { return nil }

// built is what a component contributes.
type built struct {
	resources map[resource.Name]*resource.DesiredComposed
	edges     []usageEdge
	messages  []string // what a closed gate waits for
}

// gate holds back the first creation of the resources keys: unless it is open,
// it takes them out of models and returns a message that says what they wait for.
//
// One that is observed already stays. Crossplane deletes what is missing from the
// desired state, so a release that fails once would take everything down that was
// built on it. What such a resource needs from a status that no longer has it,
// it takes from its own observed spec.
func gate(in *input, models map[resource.Name]any, open bool, waitsFor string, keys ...resource.Name) []string {
	if open {
		return nil
	}
	var waiting []string
	for _, key := range keys {
		if _, ok := models[key]; ok && !in.exists(key) {
			delete(models, key)
			waiting = append(waiting, string(key))
		}
	}
	if len(waiting) == 0 {
		return nil
	}
	return []string{enumerate(waiting) + ": composed once " + waitsFor}
}

// deployment is what a gate waits for that Releases open.
func deployment(releases ...resource.Name) string {
	var names []string
	for _, r := range releases {
		names = append(names, string(r))
	}
	if len(names) == 1 {
		return names[0] + " is deployed"
	}
	return enumerate(names) + " are deployed"
}

// enumerate is "a", "a and b" or "a, b and c".
func enumerate(names []string) string {
	last := len(names) - 1
	if last < 1 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:last], ", ") + " and " + names[last]
}

// A decorator applies a rule to the whole desired set, once every component
// has built its resources.
type decorator func(in *input, desired map[resource.Name]*resource.DesiredComposed, edges []usageEdge) error

func defaultComponents() []component {
	return []component{
		network{},
		cluster{},
		uxp{},
		certManager{},
		envoyGateway{},
		k8gb{},
		argoCD{},
		backup{},
		backupAccess{},
		restore{},
		license{},
		podAutoscaler{},
		knative{},
		runtimeConfig{},
	}
}

func defaultDecorators() []decorator {
	return []decorator{deletionOrderingUsages}
}

// output is the result of a run: the composed resources, the XR's status by
// field path, the resources that Crossplane is to look up for the next run, and
// messages for the user.
type output struct {
	resources map[resource.Name]*resource.DesiredComposed
	status    map[string]any
	lookups   map[string]*fnv1.ResourceSelector
	messages  []string
}

func compose(in *input, components []component, decorators []decorator) (*output, error) {
	var invalid []error
	for _, c := range components {
		invalid = append(invalid, c.Validate(in))
	}
	if err := errors.Join(invalid...); err != nil {
		return nil, err
	}

	out := &output{resources: map[resource.Name]*resource.DesiredComposed{}, lookups: in.lookups}
	var edges []usageEdge
	for _, c := range components {
		b, err := c.Build(in)
		if err != nil {
			return nil, err
		}
		for name, r := range b.resources {
			if _, ok := out.resources[name]; ok {
				return nil, errors.Errorf("more than one component builds the resource %s", name)
			}
			out.resources[name] = r
		}
		edges = append(edges, b.edges...)
		out.messages = append(out.messages, b.messages...)
	}
	for _, d := range decorators {
		if err := d(in, out.resources, edges); err != nil {
			return nil, err
		}
	}
	var err error
	out.status, err = statusOf(in)
	return out, err
}

// toComposedResources converts models by composition resource name, and gives
// each its identity (names.go). The generated models are not runtime.Objects, so
// composed.From does not accept them: they go through JSON instead.
func toComposedResources(in *input, models map[resource.Name]any) (map[resource.Name]*resource.DesiredComposed, error) {
	out := make(map[resource.Name]*resource.DesiredComposed, len(models))
	for key, model := range models {
		c := composed.New()
		if err := convertViaJSON(&c.Object, model); err != nil {
			return nil, errors.Wrapf(err, "cannot convert %s", key)
		}
		id, err := in.identityOf(key)
		if err != nil {
			return nil, err
		}
		c.SetAPIVersion(id.apiVersion)
		c.SetKind(id.kind)
		c.SetName(id.name)
		c.SetNamespace(in.namespace)
		out[key] = &resource.DesiredComposed{Resource: c}
	}
	return out, nil
}

func convertViaJSON(to, from any) error {
	bs, err := json.Marshal(from)
	if err != nil {
		return err
	}
	return json.Unmarshal(bs, to)
}
